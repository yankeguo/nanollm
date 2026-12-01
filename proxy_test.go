package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

const testAPIKey = "sk-test"

func testProxy(t *testing.T, cfg *Config) http.Handler {
	t.Helper()
	if len(cfg.APIKeys) == 0 {
		cfg.APIKeys = []APIKey{{Name: "test", Value: testAPIKey}}
	}
	return NewServer(cfg, nil, nil).Handler()
}

func cfgFast(providers ...Provider) *Config {
	return cfgWith("fast", providers...)
}

func cfgWith(model string, providers ...Provider) *Config {
	refs := make([]ProviderRef, len(providers))
	for i, p := range providers {
		refs[i] = providerRef(p)
	}
	return &Config{
		APIKeys:   []APIKey{{Name: "test", Value: testAPIKey}},
		Providers: providers,
		Models:    []ModelConfig{{Name: model, Providers: refs}},
	}
}

func providerRef(p Provider) ProviderRef {
	return ProviderRef{Name: p.Name, Model: p.Model, Protocols: providerProtocols(p)}
}

// providerProtocols lists the protocol blocks set on a vendor, so test
// configs can associate every block without repeating them.
func providerProtocols(p Provider) []string {
	out := make([]string, 0, 7)
	if p.OpenAICompletions != nil {
		out = append(out, protocolOpenAICompletions)
	}
	if p.OpenAIResponses != nil {
		out = append(out, protocolOpenAIResponses)
	}
	if p.OpenAIEmbeddings != nil {
		out = append(out, protocolOpenAIEmbeddings)
	}
	if p.AnthropicMessages != nil {
		out = append(out, protocolAnthropicMessages)
	}
	if p.BailianMultimodalEmbedding != nil {
		out = append(out, protocolBailianMultimodalEmbedding)
	}
	if p.OllamaChat != nil {
		out = append(out, protocolOllamaChat)
	}
	if p.TypeSafeSystemOne != nil {
		out = append(out, protocolTypeSafeSystemOne)
	}
	return out
}

func ep(url string) *ProviderEndpoint {
	return &ProviderEndpoint{URL: url}
}

func authed(req *http.Request) *http.Request {
	req.Header.Set("Authorization", "Bearer "+testAPIKey)
	return req
}

func TestProxyRewritesModelAndHeaders(t *testing.T) {
	var gotBody []byte
	var gotAuth string
	var gotExtra string
	var gotXAPIKey string
	var gotAPIKey string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		gotAuth = r.Header.Get("Authorization")
		gotExtra = r.Header.Get("X-Extra")
		gotXAPIKey = r.Header.Get("X-Api-Key")
		gotAPIKey = r.Header.Get("Api-Key")
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"1","model":"gpt-4o-mini","choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":5,"completion_tokens":1}}`)
	}))
	t.Cleanup(up.Close)

	h := testProxy(t, cfgFast(Provider{
		Name:              "primary",
		Model:             "gpt-4o-mini",
		OpenAICompletions: ep(up.URL + "/v1/chat/completions"),
		Headers: map[string]string{
			"Authorization": "Bearer sk-up",
			"X-Extra":       "yes",
		},
	}))

	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{
		"model":    "fast",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	}))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer client-token")
	req.Header.Set("X-Api-Key", "client-x")
	req.Header.Set("Api-Key", "client-api")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))

	require.Equal(t, http.StatusOK, rec.Code)
	var sent map[string]any
	require.NoError(t, json.Unmarshal(gotBody, &sent))
	require.Equal(t, "gpt-4o-mini", sent["model"])
	require.Equal(t, "Bearer sk-up", gotAuth)
	require.Equal(t, "yes", gotExtra)
	require.Empty(t, gotXAPIKey)
	require.Empty(t, gotAPIKey)
}

func TestProxyFailoversOnCatastrophicThenSucceeds(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	deadURL := "http://" + ln.Addr().String() + "/v1/chat/completions"
	require.NoError(t, ln.Close())

	var hits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"2","choices":[{"message":{"content":"backup"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
	}))
	t.Cleanup(up.Close)

	h := testProxy(t, cfgFast(
		Provider{Name: "primary", Model: "primary", OpenAICompletions: ep(deadURL)},
		Provider{Name: "backup", Model: "backup", OpenAICompletions: ep(up.URL + "/v1/chat/completions")},
	))

	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{
		"model": "fast",
	}))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, int32(1), hits.Load())
	require.Contains(t, rec.Body.String(), "backup")
}

func TestProxyDoesNotFailoverOnClientError(t *testing.T) {
	var secondHits atomic.Int32
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":{"message":"bad req"}}`)
	}))
	t.Cleanup(first.Close)
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondHits.Add(1)
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(second.Close)

	h := testProxy(t, cfgFast(
		Provider{Name: "a", Model: "a", OpenAICompletions: ep(first.URL)},
		Provider{Name: "b", Model: "b", OpenAICompletions: ep(second.URL)},
	))

	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{"model": "fast"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))

	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Equal(t, int32(0), secondHits.Load())
	require.Contains(t, rec.Body.String(), "bad req")
}

func TestProxyFailoversOn503(t *testing.T) {
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, `down`)
	}))
	t.Cleanup(first.Close)
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	t.Cleanup(second.Close)

	h := testProxy(t, cfgFast(
		Provider{Name: "a", Model: "a", OpenAICompletions: ep(first.URL)},
		Provider{Name: "b", Model: "b", OpenAICompletions: ep(second.URL)},
	))
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{"model": "fast"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"ok"`)
}

func TestProxyUnknownModel(t *testing.T) {
	h := testProxy(t, cfgFast(Provider{Name: "x", Model: "x", OpenAICompletions: ep("http://example.invalid")}))
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{"model": "missing"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestProxyStreamPassthrough(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n")
		io.WriteString(w, "data: {\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":1}}\n\n")
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(up.Close)

	h := testProxy(t, cfgFast(Provider{Name: "m", Model: "m", OpenAICompletions: ep(up.URL)}))
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{
		"model":  "fast",
		"stream": true,
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "[DONE]")
}

func TestProxyLogsCanceledAfter200(t *testing.T) {
	started := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		close(started)
		<-r.Context().Done()
	}))
	t.Cleanup(up.Close)

	logger := &memoryCallLogger{}
	h := NewServer(cfgFast(Provider{Name: "m", Model: "m", OpenAICompletions: ep(up.URL)}), logger, nil).Handler()

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{
		"model":  "fast",
		"stream": true,
	})).WithContext(ctx)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.ServeHTTP(rec, authed(req))
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("upstream did not start")
	}
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not return")
	}

	require.Len(t, logger.calls, 1)
	require.Equal(t, http.StatusOK, logger.calls[0].HTTPStatus)
	require.Equal(t, errCanceled, logger.calls[0].Error)
	require.Equal(t, responseModeSSE, logger.calls[0].ResponseMode)
	require.Positive(t, logger.calls[0].TTFBMs)
	require.Positive(t, logger.calls[0].FirstTokenMs)
	// No usage event ever arrived and the stream was incomplete, so speed stays unset.
	require.Equal(t, float64(0), logger.calls[0].OutputSpeed)
}

func TestProxyDoesNotLogSpeedForIncompleteStream(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Content-Length", "1024")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":8}}\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				_ = conn.Close()
			}
		}
	}))
	t.Cleanup(up.Close)

	logger := &memoryCallLogger{}
	h := NewServer(cfgFast(Provider{Name: "m", Model: "m", OpenAICompletions: ep(up.URL)}), logger, nil).Handler()
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{
		"model":  "fast",
		"stream": true,
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))

	require.Len(t, logger.calls, 1)
	got := logger.calls[0]
	require.Equal(t, responseModeSSE, got.ResponseMode)
	require.NotEmpty(t, got.Error)
	require.Positive(t, got.TTFBMs)
	require.Positive(t, got.FirstTokenMs)
	require.Equal(t, int64(8), got.OutputTokens)
	require.Zero(t, got.OutputSpeed)
}

func TestProxyDoesNotLogSpeedForSingleWriteStreams(t *testing.T) {
	tests := []struct {
		name        string
		path        string
		contentType string
		body        string
		provider    func(string) Provider
	}{
		{
			name:        "SSE",
			path:        "/api.openai.com/v1/chat/completions",
			contentType: "text/event-stream",
			body: "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n" +
				"data: {\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":1000}}\n\n" +
				"data: [DONE]\n\n",
			provider: func(url string) Provider {
				return Provider{Name: "m", Model: "m", OpenAICompletions: ep(url)}
			},
		},
		{
			name:        "NDJSON",
			path:        "/ollama.com/api/chat",
			contentType: "application/x-ndjson",
			body: "{\"message\":{\"role\":\"assistant\",\"content\":\"a\"},\"done\":false}\n" +
				"{\"message\":{\"role\":\"assistant\",\"content\":\"\"},\"done\":true,\"prompt_eval_count\":2,\"eval_count\":1000}\n",
			provider: func(url string) Provider {
				return Provider{Name: "m", Model: "m", OllamaChat: ep(url)}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(up.Close)

			logger := &memoryCallLogger{}
			h := NewServer(cfgFast(tc.provider(up.URL)), logger, nil).Handler()
			req := httptest.NewRequest(http.MethodPost, tc.path, jsonBody(map[string]any{
				"model":  "fast",
				"stream": true,
			}))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, authed(req))

			require.Equal(t, http.StatusOK, rec.Code)
			require.Equal(t, tc.body, rec.Body.String())
			require.Len(t, logger.calls, 1)
			got := logger.calls[0]
			require.Equal(t, int64(1000), got.OutputTokens)
			require.Positive(t, got.FirstTokenMs)
			require.Zero(t, got.OutputSpeed)
		})
	}
}

func TestProxyDoesNotLogSpeedForCleanEOFWithoutTerminator(t *testing.T) {
	tests := []struct {
		name        string
		path        string
		contentType string
		first       string
		last        string
		provider    func(string) Provider
	}{
		{
			name:        "SSE",
			path:        "/api.openai.com/v1/chat/completions",
			contentType: "text/event-stream",
			first:       "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n",
			last:        "data: {\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":1000}}\n\n",
			provider: func(url string) Provider {
				return Provider{Name: "m", Model: "m", OpenAICompletions: ep(url)}
			},
		},
		{
			name:        "NDJSON",
			path:        "/ollama.com/api/chat",
			contentType: "application/x-ndjson",
			first:       "{\"message\":{\"role\":\"assistant\",\"content\":\"a\"},\"done\":false}\n",
			last:        "{\"message\":{\"role\":\"assistant\",\"content\":\"\"},\"done\":false,\"prompt_eval_count\":2,\"eval_count\":1000}\n",
			provider: func(url string) Provider {
				return Provider{Name: "m", Model: "m", OllamaChat: ep(url)}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				_, _ = io.WriteString(w, tc.first)
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
				// Real throttling above the measurement window proves that the
				// missing terminator, not a short elapsed interval, gates speed.
				time.Sleep(4 * minOutputSpeedWindow)
				_, _ = io.WriteString(w, tc.last)
			}))
			t.Cleanup(up.Close)

			logger := &memoryCallLogger{}
			h := NewServer(cfgFast(tc.provider(up.URL)), logger, nil).Handler()
			req := httptest.NewRequest(http.MethodPost, tc.path, jsonBody(map[string]any{
				"model":  "fast",
				"stream": true,
			}))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, authed(req))

			require.Equal(t, http.StatusOK, rec.Code)
			require.Len(t, logger.calls, 1)
			got := logger.calls[0]
			require.Empty(t, got.Error)
			require.Equal(t, int64(1000), got.OutputTokens)
			require.Positive(t, got.FirstTokenMs)
			require.Zero(t, got.OutputSpeed)
		})
	}
}

// TestProxyDoesNotLogSpeedForInStreamError covers a stream that reports an
// error in-band and then still sends the protocol completion marker. The copy
// itself is clean (no transport error, usage present, marker present, long
// enough window), so only the sawError signal can reject output speed.
func TestProxyDoesNotLogSpeedForInStreamError(t *testing.T) {
	tests := []struct {
		name        string
		path        string
		contentType string
		mode        string
		first       string
		last        string
		provider    func(string) Provider
	}{
		{
			name:        "SSE error event",
			path:        "/api.openai.com/v1/chat/completions",
			contentType: "text/event-stream",
			mode:        responseModeSSE,
			first:       "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"a\"}}]}\n\n",
			last: "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":1000}}\n\n" +
				"event: error\ndata: {\"type\":\"error\",\"error\":{\"message\":\"upstream boom\"}}\n\n" +
				"data: [DONE]\n\n",
			provider: func(url string) Provider {
				return Provider{Name: "m", Model: "m", OpenAICompletions: ep(url)}
			},
		},
		{
			name:        "SSE inline error payload",
			path:        "/api.openai.com/v1/chat/completions",
			contentType: "text/event-stream",
			mode:        responseModeSSE,
			first:       "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"a\"}}]}\n\n",
			last: "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":1000}}\n\n" +
				"data: {\"error\":{\"message\":\"upstream boom\"}}\n\n" +
				"data: [DONE]\n\n",
			provider: func(url string) Provider {
				return Provider{Name: "m", Model: "m", OpenAICompletions: ep(url)}
			},
		},
		{
			// The Responses error-event shape without the `event: error` line:
			// only the data payload's `type` marks the stream as failed.
			name:        "SSE data-only type error",
			path:        "/api.openai.com/v1/chat/completions",
			contentType: "text/event-stream",
			mode:        responseModeSSE,
			first:       "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"a\"}}]}\n\n",
			last: "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":1000}}\n\n" +
				"data: {\"type\":\"error\",\"code\":\"upstream_error\",\"message\":\"upstream boom\"}\n\n" +
				"data: [DONE]\n\n",
			provider: func(url string) Provider {
				return Provider{Name: "m", Model: "m", OpenAICompletions: ep(url)}
			},
		},
		{
			// An error reported after the completion marker still invalidates
			// the observation window.
			name:        "SSE error after marker",
			path:        "/api.openai.com/v1/chat/completions",
			contentType: "text/event-stream",
			mode:        responseModeSSE,
			first:       "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"a\"}}]}\n\n",
			last: "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":1000}}\n\n" +
				"data: [DONE]\n\n" +
				"event: error\ndata: {\"type\":\"error\",\"error\":{\"message\":\"upstream boom\"}}\n\n",
			provider: func(url string) Provider {
				return Provider{Name: "m", Model: "m", OpenAICompletions: ep(url)}
			},
		},
		{
			name:        "NDJSON error then done",
			path:        "/ollama.com/api/chat",
			contentType: "application/x-ndjson",
			mode:        responseModeNDJSON,
			first:       "{\"message\":{\"role\":\"assistant\",\"content\":\"a\"},\"done\":false}\n",
			last: "{\"error\":\"upstream boom\"}\n" +
				"{\"message\":{\"role\":\"assistant\",\"content\":\"\"},\"done\":true,\"prompt_eval_count\":2,\"eval_count\":1000}\n",
			provider: func(url string) Provider {
				return Provider{Name: "m", Model: "m", OllamaChat: ep(url)}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				_, _ = io.WriteString(w, tc.first)
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
				// A real window above the floor: without the error signal the
				// marker 40ms after the first token would report speed.
				time.Sleep(4 * minOutputSpeedWindow)
				_, _ = io.WriteString(w, tc.last)
			}))
			t.Cleanup(up.Close)

			logger := &memoryCallLogger{}
			h := NewServer(cfgFast(tc.provider(up.URL)), logger, nil).Handler()
			req := httptest.NewRequest(http.MethodPost, tc.path, jsonBody(map[string]any{
				"model":  "fast",
				"stream": true,
			}))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, authed(req))

			require.Equal(t, http.StatusOK, rec.Code)
			// The error event is passed through untouched: only metrics change.
			require.Equal(t, tc.first+tc.last, rec.Body.String())
			require.Len(t, logger.calls, 1)
			got := logger.calls[0]
			require.Equal(t, tc.mode, got.ResponseMode)
			require.Empty(t, got.Error, "the copy is clean; only the in-band error is abnormal")
			require.Equal(t, int64(1000), got.OutputTokens)
			require.Positive(t, got.FirstTokenMs, "TTFT before the error stays measurable")
			require.Zero(t, got.OutputSpeed)
		})
	}
}

// TestProxyDoesNotLogSpeedForCopyWithErrorAfterMarker proves the marker alone
// cannot make a broken copy measurable: a transport error after [DONE] keeps
// speed at 0 even though the observation window is long enough.
func TestProxyDoesNotLogSpeedForCopyWithErrorAfterMarker(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Content-Length", "1024")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		time.Sleep(4 * minOutputSpeedWindow)
		_, _ = io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":1000}}\n\ndata: [DONE]\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				_ = conn.Close()
			}
		}
	}))
	t.Cleanup(up.Close)

	logger := &memoryCallLogger{}
	h := NewServer(cfgFast(Provider{Name: "m", Model: "m", OpenAICompletions: ep(up.URL)}), logger, nil).Handler()
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{
		"model":  "fast",
		"stream": true,
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))

	require.Len(t, logger.calls, 1)
	got := logger.calls[0]
	require.NotEmpty(t, got.Error)
	require.Equal(t, int64(1000), got.OutputTokens)
	require.Positive(t, got.FirstTokenMs)
	require.Zero(t, got.OutputSpeed)
}

func TestProxyLogsCanceledBeforeResponse(t *testing.T) {
	started := make(chan struct{})
	block := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		// Wait for test end instead of r.Context(): the server cannot detect
		// a client disconnect while the request body is unread.
		<-block
	}))
	t.Cleanup(up.Close)
	t.Cleanup(func() { close(block) })

	logger := &memoryCallLogger{}
	h := NewServer(cfgFast(
		Provider{Name: "m", Model: "m", OpenAICompletions: ep(up.URL)},
		Provider{Name: "m2", Model: "m", OpenAICompletions: ep(up.URL)},
	), logger, nil).Handler()

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{
		"model": "fast",
	})).WithContext(ctx)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.ServeHTTP(rec, authed(req))
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("upstream did not start")
	}
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not return")
	}

	// pre-response client cancel: logged as canceled, no failover attempt
	require.Len(t, logger.calls, 1)
	require.Equal(t, 0, logger.calls[0].HTTPStatus)
	require.Equal(t, errCanceled, logger.calls[0].Error)
	require.Equal(t, responseModeNone, logger.calls[0].ResponseMode)
	require.Zero(t, logger.calls[0].TTFBMs)
	require.Zero(t, logger.calls[0].FirstTokenMs)
	require.Zero(t, logger.calls[0].OutputSpeed)
}

func TestProxyLogsCanceledDuringJSONCopy(t *testing.T) {
	started := make(chan struct{})
	stop := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		// A partial body proves the row was canceled mid-copy, not before it.
		_, _ = io.WriteString(w, `{"choices":[`)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		close(started)
		select {
		case <-r.Context().Done():
		case <-stop:
		}
	}))
	t.Cleanup(up.Close)
	t.Cleanup(func() { close(stop) })

	logger := &memoryCallLogger{}
	h := NewServer(cfgFast(Provider{Name: "m", Model: "m", OpenAICompletions: ep(up.URL)}), logger, nil).Handler()

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{
		"model": "fast",
	})).WithContext(ctx)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.ServeHTTP(rec, authed(req))
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("upstream did not start")
	}
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not return")
	}

	require.Len(t, logger.calls, 1)
	got := logger.calls[0]
	require.Equal(t, http.StatusOK, got.HTTPStatus)
	require.Equal(t, responseModeJSON, got.ResponseMode)
	require.Equal(t, errCanceled, got.Error)
	require.Positive(t, got.TTFBMs)
	// Non-streaming copies never synthesize TTFT or speed.
	require.Zero(t, got.FirstTokenMs)
	require.Zero(t, got.OutputSpeed)
}

func TestProxyLogsNoneForRewriteFailure(t *testing.T) {
	logger := &memoryCallLogger{}
	h := NewServer(cfgFast(Provider{
		Name:              "m",
		Model:             "m",
		OpenAICompletions: ep("http://127.0.0.1:9"),
	}), logger, nil).Handler()
	// stream_options must be an object; a string makes the streaming
	// include_usage rewrite fail before any upstream request is sent.
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{
		"model":          "fast",
		"stream":         true,
		"stream_options": "not-an-object",
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))

	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Len(t, logger.calls, 1)
	got := logger.calls[0]
	require.Equal(t, responseModeNone, got.ResponseMode)
	require.Equal(t, http.StatusBadRequest, got.HTTPStatus)
	require.NotEmpty(t, got.Error)
	require.Zero(t, got.TTFBMs)
	require.Zero(t, got.FirstTokenMs)
	require.Zero(t, got.OutputSpeed)
}

func TestProxyLogsNoneForMissingEndpoint(t *testing.T) {
	logger := &memoryCallLogger{}
	p := &Proxy{
		Config:   &Config{APIKeys: []APIKey{{Name: "test", Value: testAPIKey}}},
		Logger:   logger,
		Protocol: protocolOpenAICompletions,
	}
	meta := &requestMeta{Model: "fast", Body: []byte(`{"model":"fast"}`)}
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", nil)
	rec := httptest.NewRecorder()

	err := p.forward(rec, req, meta, Provider{Name: "m", Model: "m"})
	require.Error(t, err)
	require.Len(t, logger.calls, 1)
	got := logger.calls[0]
	require.Equal(t, responseModeNone, got.ResponseMode)
	require.Contains(t, got.Error, "has no "+protocolOpenAICompletions+" endpoint")
	require.Zero(t, got.HTTPStatus)
	require.Zero(t, got.OutputSpeed)
}

func TestCopyErrText(t *testing.T) {
	require.Empty(t, copyErrText(nil))
	require.Equal(t, errCanceled, copyErrText(context.Canceled))
	require.Equal(t, errCanceled, copyErrText(fmt.Errorf("wrap: %w", context.Canceled)))
	require.Equal(t, "boom", copyErrText(errors.New("boom")))
}

func TestModelsEndpoint(t *testing.T) {
	x := Provider{Name: "x", Model: "x", OpenAICompletions: ep("http://example.invalid")}
	y := Provider{Name: "y", Model: "y", OpenAICompletions: ep("http://example.invalid")}
	h := testProxy(t, &Config{
		Providers: []Provider{x, y},
		Models: []ModelConfig{
			{Name: "fast", Providers: []ProviderRef{providerRef(x)}},
			{Name: "code", Providers: []ProviderRef{providerRef(y)}},
		},
	})
	req := httptest.NewRequest(http.MethodGet, "/api.openai.com/v1/models", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"fast"`)
	require.Contains(t, rec.Body.String(), `"code"`)
}

func TestProxyDoesNotFailoverOn500(t *testing.T) {
	var secondHits atomic.Int32
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		io.WriteString(w, `{"error":{"message":"boom"}}`)
	}))
	t.Cleanup(first.Close)
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondHits.Add(1)
	}))
	t.Cleanup(second.Close)

	h := testProxy(t, cfgFast(
		Provider{Name: "a", Model: "a", OpenAICompletions: ep(first.URL)},
		Provider{Name: "b", Model: "b", OpenAICompletions: ep(second.URL)},
	))
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{"model": "fast"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusInternalServerError, rec.Code)
	require.Equal(t, int32(0), secondHits.Load())
	require.Contains(t, rec.Body.String(), "boom")
}

func TestProxyDoesNotFailoverOn429(t *testing.T) {
	var secondHits atomic.Int32
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"error":{"message":"rate limited"}}`)
	}))
	t.Cleanup(first.Close)
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondHits.Add(1)
	}))
	t.Cleanup(second.Close)

	h := testProxy(t, cfgFast(
		Provider{Name: "a", Model: "a", OpenAICompletions: ep(first.URL)},
		Provider{Name: "b", Model: "b", OpenAICompletions: ep(second.URL)},
	))
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{"model": "fast"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusTooManyRequests, rec.Code)
	require.Equal(t, int32(0), secondHits.Load())
}

func TestProxyAllUpstreamsUnavailable(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	deadURL := "http://" + ln.Addr().String() + "/v1/chat/completions"
	require.NoError(t, ln.Close())

	h := testProxy(t, cfgFast(Provider{Name: "a", Model: "a", OpenAICompletions: ep(deadURL)}))
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{"model": "fast"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusBadGateway, rec.Code)
	require.Contains(t, rec.Body.String(), "all upstreams unavailable")
}

func TestProxyBodyTooLarge(t *testing.T) {
	orig := maxRequestBody
	maxRequestBody = 8
	t.Cleanup(func() { maxRequestBody = orig })

	h := testProxy(t, cfgFast(Provider{Name: "x", Model: "x", OpenAICompletions: ep("http://example.invalid")}))
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", bytes.NewReader(bytes.Repeat([]byte("x"), 64)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
	require.Contains(t, rec.Body.String(), "request body too large")
}

func TestModelEndpoint(t *testing.T) {
	x := Provider{Name: "x", Model: "x", OpenAICompletions: ep("http://example.invalid")}
	y := Provider{Name: "y", Model: "y", OpenAICompletions: ep("http://example.invalid")}
	h := testProxy(t, &Config{
		Providers: []Provider{x, y},
		Models: []ModelConfig{
			{Name: "fast", Providers: []ProviderRef{providerRef(x)}},
			{Name: "org/code", Providers: []ProviderRef{providerRef(y)}},
		},
	})

	req := httptest.NewRequest(http.MethodGet, "/api.openai.com/v1/models/fast", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"fast"`)

	req = httptest.NewRequest(http.MethodGet, "/api.openai.com/v1/models/org/code", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"org/code"`)

	req = httptest.NewRequest(http.MethodGet, "/api.openai.com/v1/models/missing", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestCopyRequestHeadersStripsSecretsAndHopByHop(t *testing.T) {
	src := make(http.Header)
	src.Set("Authorization", "Bearer client")
	src.Set("X-Api-Key", "client-x")
	src.Set("Api-Key", "client-api")
	src.Set("Cookie", "nanollm_admin=abc; other=1")
	src.Set("X-Extra", "keep")
	src.Set("Connection", "X-Tmp")
	src.Set("X-Tmp", "drop")
	src.Set("Trailer", "X-After")
	src.Set("Accept-Encoding", "gzip")
	dst := make(http.Header)
	copyRequestHeaders(dst, src)
	require.Empty(t, dst.Get("Authorization"))
	require.Empty(t, dst.Get("X-Api-Key"))
	require.Empty(t, dst.Get("Api-Key"))
	require.Empty(t, dst.Get("Cookie"))
	require.Empty(t, dst.Get("X-Tmp"))
	require.Empty(t, dst.Get("Trailer"))
	require.Empty(t, dst.Get("Accept-Encoding"))
	require.Equal(t, "keep", dst.Get("X-Extra"))
}

func TestCopyResponseHeadersStripsHopByHop(t *testing.T) {
	src := make(http.Header)
	src.Set("Content-Type", "application/json")
	src.Set("Connection", "close, X-Tmp")
	src.Set("X-Tmp", "drop")
	src.Set("Keep-Alive", "timeout=5")
	src.Set("Set-Cookie", "session=x")
	dst := make(http.Header)
	copyResponseHeaders(dst, src)
	require.Equal(t, "application/json", dst.Get("Content-Type"))
	require.Empty(t, dst.Get("Connection"))
	require.Empty(t, dst.Get("X-Tmp"))
	require.Empty(t, dst.Get("Keep-Alive"))
	require.Empty(t, dst.Get("Set-Cookie"))
}

func TestProxyCatastrophicStatusReturnsError(t *testing.T) {
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, `{"error":"down"}`)
	}))
	t.Cleanup(first.Close)
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(second.Close)

	logger := &memoryCallLogger{}
	h := NewServer(cfgFast(
		Provider{Name: "a", OpenAICompletions: ep(first.URL)},
		Provider{Name: "b", OpenAICompletions: ep(second.URL)},
	), logger, nil).Handler()

	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{"model": "fast"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Len(t, logger.calls, 2)
	require.Equal(t, http.StatusServiceUnavailable, logger.calls[0].HTTPStatus)
	require.Contains(t, logger.calls[0].Error, "503")
	require.Equal(t, responseModeJSON, logger.calls[0].ResponseMode)
	require.Positive(t, logger.calls[0].TTFBMs)
	require.Zero(t, logger.calls[0].FirstTokenMs)
	require.Zero(t, logger.calls[0].OutputSpeed)
	require.Equal(t, http.StatusOK, logger.calls[1].HTTPStatus)
}

func TestProxyCatastrophicStatusModeClassification(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		wantMode    string
	}{
		{name: "JSON", contentType: "application/json", wantMode: responseModeJSON},
		{name: "SSE", contentType: "text/event-stream", wantMode: responseModeSSE},
		{name: "NDJSON", contentType: "application/x-ndjson", wantMode: responseModeNDJSON},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = io.WriteString(w, `{"error":"down"}`)
			}))
			t.Cleanup(up.Close)

			logger := &memoryCallLogger{}
			h := NewServer(cfgFast(Provider{Name: "m", Model: "m", OpenAICompletions: ep(up.URL)}), logger, nil).Handler()
			req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{
				"model":  "fast",
				"stream": true,
			}))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, authed(req))

			// The catastrophic response is classified but never copied to the
			// client; the client gets the proxy-generated 502.
			require.Equal(t, http.StatusBadGateway, rec.Code)
			require.Len(t, logger.calls, 1)
			got := logger.calls[0]
			require.Equal(t, http.StatusServiceUnavailable, got.HTTPStatus)
			require.Equal(t, tc.wantMode, got.ResponseMode)
			require.Contains(t, got.Error, "503")
			require.Positive(t, got.TTFBMs)
			require.Zero(t, got.FirstTokenMs)
			require.Zero(t, got.OutputSpeed)
		})
	}
}

func jsonBody(v any) io.Reader {
	b, _ := json.Marshal(v)
	return bytes.NewReader(b)
}

func gzipBytes(t *testing.T, body []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, err := zw.Write(body)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func zstdBytes(t *testing.T, body []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw, err := zstd.NewWriter(&buf)
	require.NoError(t, err)
	_, err = zw.Write(body)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

type memoryCallLogger struct {
	calls []CallRecord
}

func (m *memoryCallLogger) Record(rec CallRecord) {
	m.calls = append(m.calls, rec)
}

func TestProxyLogsSuccess(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(5 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"1","choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":5,"completion_tokens":2,"prompt_tokens_details":{"cached_tokens":3}}}`)
	}))
	t.Cleanup(up.Close)

	logger := &memoryCallLogger{}
	cfg := cfgFast(Provider{Name: "primary", Model: "gpt-4o-mini", OpenAICompletions: ep(up.URL)})
	h := NewServer(cfg, logger, nil).Handler()

	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{
		"model":    "fast",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Len(t, logger.calls, 1)
	got := logger.calls[0]
	require.Equal(t, "fast", got.Model)
	require.Equal(t, "primary", got.Provider)
	require.Equal(t, "gpt-4o-mini", got.ProviderModel)
	require.Equal(t, "test", got.APIKeyName)
	require.Equal(t, int64(5), got.InputTokens)
	require.Equal(t, int64(2), got.OutputTokens)
	require.Equal(t, int64(3), got.CacheTokens)
	require.Equal(t, int64(2), got.UncachedTokens)
	require.Equal(t, responseModeJSON, got.ResponseMode)
	require.GreaterOrEqual(t, got.TTFBMs, int64(4))
	// Negative control: a fast non-streaming response must not synthesize TTFT
	// or divide output tokens by a near-zero TTFB interval.
	require.Zero(t, got.FirstTokenMs)
	require.Zero(t, got.OutputSpeed)
	require.Equal(t, http.StatusOK, got.HTTPStatus)
	require.Empty(t, got.Error)
	require.Contains(t, string(got.RequestJSON), `"model":"gpt-4o-mini"`)
	require.Contains(t, string(got.ResponseJSON), `"ok"`)
}

func TestProxyNonStreamingSpeedIsNotMeasurable(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":1,"completion_tokens":64}}`)
	}))
	t.Cleanup(up.Close)

	logger := &memoryCallLogger{}
	h := NewServer(cfgFast(Provider{Name: "m", Model: "m", OpenAICompletions: ep(up.URL)}), logger, nil).Handler()
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{"model": "fast"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))

	require.Equal(t, http.StatusOK, rec.Code)
	require.Len(t, logger.calls, 1)
	require.Zero(t, logger.calls[0].OutputSpeed)
	require.Zero(t, logger.calls[0].FirstTokenMs)
}

func TestProxyLogsFailoverAttempts(t *testing.T) {
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		io.WriteString(w, `{"error":"bad gateway"}`)
	}))
	t.Cleanup(first.Close)
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
	}))
	t.Cleanup(second.Close)

	logger := &memoryCallLogger{}
	cfg := cfgFast(
		Provider{Name: "a", Model: "a", OpenAICompletions: ep(first.URL)},
		Provider{Name: "b", Model: "b", OpenAICompletions: ep(second.URL)},
	)
	h := NewServer(cfg, logger, nil).Handler()
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{"model": "fast"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Len(t, logger.calls, 2)
	require.Equal(t, "a", logger.calls[0].Provider)
	require.Equal(t, http.StatusBadGateway, logger.calls[0].HTTPStatus)
	require.Contains(t, logger.calls[0].Error, "502")
	require.Contains(t, string(logger.calls[0].ResponseJSON), "bad gateway")
	require.Equal(t, "b", logger.calls[1].Provider)
	require.Equal(t, http.StatusOK, logger.calls[1].HTTPStatus)
	require.Empty(t, logger.calls[1].Error)
}

func TestProxyLogsDialFailure(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	deadURL := "http://" + ln.Addr().String() + "/v1/chat/completions"
	require.NoError(t, ln.Close())

	logger := &memoryCallLogger{}
	h := NewServer(cfgFast(Provider{Name: "a", Model: "a", OpenAICompletions: ep(deadURL)}), logger, nil).Handler()
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{"model": "fast"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusBadGateway, rec.Code)
	require.Len(t, logger.calls, 1)
	require.Equal(t, 0, logger.calls[0].HTTPStatus)
	require.NotEmpty(t, logger.calls[0].Error)
	require.Equal(t, responseModeNone, logger.calls[0].ResponseMode)
	require.Zero(t, logger.calls[0].TTFBMs)
	require.Zero(t, logger.calls[0].FirstTokenMs)
	require.Zero(t, logger.calls[0].OutputSpeed)
	require.Contains(t, string(logger.calls[0].RequestJSON), `"model":"a"`)
}

func TestProxyDoesNotFailoverAfterResponseStarted(t *testing.T) {
	var secondHits atomic.Int32
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, `{"partial":true}`)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				_ = conn.Close()
			}
		}
	}))
	t.Cleanup(first.Close)
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondHits.Add(1)
		io.WriteString(w, `{"choices":[{"message":{"content":"backup"}}]}`)
	}))
	t.Cleanup(second.Close)

	logger := &memoryCallLogger{}
	h := NewServer(cfgFast(
		Provider{Name: "a", Model: "a", OpenAICompletions: ep(first.URL)},
		Provider{Name: "b", Model: "b", OpenAICompletions: ep(second.URL)},
	), logger, nil).Handler()
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{"model": "fast"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, int32(0), secondHits.Load())
	require.Contains(t, rec.Body.String(), `"partial":true`)
	require.NotContains(t, rec.Body.String(), "backup")
	require.Len(t, logger.calls, 1)
	require.Equal(t, "a", logger.calls[0].Provider)
}

func TestProxyLogsStreamUsage(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		time.Sleep(5 * time.Millisecond)
		io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"\"}}]}\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		// Metadata must not move TTFT earlier than the actual output delta.
		time.Sleep(2 * minOutputSpeedWindow)
		io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"a\"}}]}\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		// Real throttling well above the minimum measurable window.
		time.Sleep(4 * minOutputSpeedWindow)
		io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
		io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":4,\"completion_tokens\":1}}\n\n")
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(up.Close)

	logger := &memoryCallLogger{}
	h := NewServer(cfgFast(Provider{Name: "m", Model: "m", OpenAICompletions: ep(up.URL)}), logger, nil).Handler()
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{
		"model":  "fast",
		"stream": true,
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Len(t, logger.calls, 1)
	require.Equal(t, int64(4), logger.calls[0].InputTokens)
	require.Equal(t, int64(1), logger.calls[0].OutputTokens)
	require.Equal(t, responseModeSSE, logger.calls[0].ResponseMode)
	require.GreaterOrEqual(t, logger.calls[0].TTFBMs, int64(4))
	require.GreaterOrEqual(t, logger.calls[0].FirstTokenMs, (2 * minOutputSpeedWindow).Milliseconds())
	require.Greater(t, logger.calls[0].OutputSpeed, float64(0))
	require.Less(t, logger.calls[0].OutputSpeed, float64(1000))
	require.Contains(t, rec.Body.String(), "[DONE]")
}

func TestProxyResponseModeAndUnmeasurableMetrics(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		status      int
		body        string
		stream      bool
		wantMode    string
		wantTTFB    bool
		wantTTFT    bool
	}{
		{
			name:        "stream request returns JSON error",
			contentType: "application/json; charset=utf-8",
			status:      http.StatusBadRequest,
			body:        `{"error":{"message":"bad request"}}`,
			stream:      true,
			wantMode:    responseModeJSON,
			wantTTFB:    true,
		},
		{
			name:        "SSE without usage",
			contentType: "text/event-stream",
			body:        "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\ndata: [DONE]\n\n",
			stream:      true,
			wantMode:    responseModeSSE,
			wantTTFB:    true,
			wantTTFT:    true,
		},
		{
			name:        "SSE HTTP error with usage",
			contentType: "text/event-stream",
			status:      http.StatusInternalServerError,
			body:        "data: {\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":64}}\n\n",
			stream:      true,
			wantMode:    responseModeSSE,
			wantTTFB:    true,
			wantTTFT:    false,
		},
		{
			name:        "SSE without data lines",
			contentType: "text/event-stream",
			body:        ": upstream comment\n\n",
			stream:      true,
			wantMode:    responseModeSSE,
			wantTTFB:    true,
		},
		{
			name:        "NDJSON without usage",
			contentType: "application/x-ndjson",
			body:        "{\"message\":{\"content\":\"a\"},\"done\":false}\n",
			wantMode:    responseModeNDJSON,
			wantTTFB:    true,
			wantTTFT:    true,
		},
		{
			name:     "stream fallback without content type",
			body:     "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n",
			stream:   true,
			wantMode: responseModeSSE,
			wantTTFB: true,
			wantTTFT: true,
		},
		{
			name:        "empty JSON response",
			contentType: "application/json",
			wantMode:    responseModeJSON,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.contentType != "" {
					w.Header().Set("Content-Type", tc.contentType)
				}
				if tc.status != 0 {
					w.WriteHeader(tc.status)
				}
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(up.Close)

			logger := &memoryCallLogger{}
			h := NewServer(cfgFast(Provider{Name: "m", Model: "m", OpenAICompletions: ep(up.URL)}), logger, nil).Handler()
			req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{
				"model":  "fast",
				"stream": tc.stream,
			}))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, authed(req))

			require.Equal(t, tc.body, rec.Body.String())
			require.Len(t, logger.calls, 1)
			got := logger.calls[0]
			require.Equal(t, tc.wantMode, got.ResponseMode)
			require.Equal(t, tc.wantTTFB, got.TTFBMs > 0)
			require.Equal(t, tc.wantTTFT, got.FirstTokenMs > 0)
			require.Zero(t, got.OutputSpeed)
		})
	}
}

func TestProxySkipsOtherFormatProviders(t *testing.T) {
	var openaiHits, anthHits atomic.Int32
	openaiUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		openaiHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"oai"}}]}`)
	}))
	t.Cleanup(openaiUp.Close)
	anthUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		anthHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"type":"message","content":[{"type":"text","text":"anth"}]}`)
	}))
	t.Cleanup(anthUp.Close)

	cfg := cfgWith("claude",
		Provider{Name: "anthropic", Model: "claude-sonnet-4-5", AnthropicMessages: ep(anthUp.URL)},
		Provider{Name: "openrouter", Model: "anthropic/claude-sonnet-4-5", OpenAICompletions: ep(openaiUp.URL)},
	)
	h := NewServer(cfg, nil, nil).Handler()

	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{"model": "claude"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "oai")
	require.Equal(t, int32(1), openaiHits.Load())
	require.Equal(t, int32(0), anthHits.Load())

	req = httptest.NewRequest(http.MethodPost, "/api.anthropic.com/v1/messages", jsonBody(map[string]any{
		"model": "claude",
		"messages": []any{
			map[string]any{"role": "user", "content": "hi"},
		},
	}))
	req.Header.Set("X-Api-Key", testAPIKey)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "anth")
	require.Equal(t, int32(1), openaiHits.Load())
	require.Equal(t, int32(1), anthHits.Load())
}

func TestProxyNestedProviderFormats(t *testing.T) {
	var openaiHits, anthHits atomic.Int32
	openaiUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		openaiHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"oai"}}]}`)
	}))
	t.Cleanup(openaiUp.Close)
	anthUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		anthHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"type":"message","content":[{"type":"text","text":"anth"}]}`)
	}))
	t.Cleanup(anthUp.Close)

	logger := &memoryCallLogger{}
	cfg := cfgWith("claude", Provider{
		Name:              "openrouter",
		Model:             "anthropic/claude-sonnet-4-5",
		OpenAICompletions: ep(openaiUp.URL),
		AnthropicMessages: ep(anthUp.URL),
	})
	h := NewServer(cfg, logger, nil).Handler()

	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{"model": "claude"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "oai")
	require.Equal(t, int32(1), openaiHits.Load())
	require.Equal(t, int32(0), anthHits.Load())

	req = httptest.NewRequest(http.MethodPost, "/api.anthropic.com/v1/messages", jsonBody(map[string]any{
		"model": "claude",
		"messages": []any{
			map[string]any{"role": "user", "content": "hi"},
		},
	}))
	req.Header.Set("X-Api-Key", testAPIKey)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "anth")
	require.Equal(t, int32(1), openaiHits.Load())
	require.Equal(t, int32(1), anthHits.Load())
	require.Len(t, logger.calls, 2)
	require.Equal(t, "openrouter", logger.calls[0].Provider)
	require.Equal(t, "openrouter", logger.calls[1].Provider)
}

func TestProxySkipsProviderWithoutMatchingBlock(t *testing.T) {
	var anthHits atomic.Int32
	anthUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		anthHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"type":"message","content":[{"type":"text","text":"anth"}]}`)
	}))
	t.Cleanup(anthUp.Close)

	cfg := cfgWith("claude", Provider{
		Name:              "anthropic",
		AnthropicMessages: &ProviderEndpoint{URL: anthUp.URL, Model: "claude-sonnet-4-5"},
	})
	h := NewServer(cfg, nil, nil).Handler()

	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{"model": "claude"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.Contains(t, rec.Body.String(), "has no openai_completions providers")
	require.Equal(t, int32(0), anthHits.Load())
}

func TestProxyAnthropicMissingProviders(t *testing.T) {
	h := testProxy(t, cfgFast(Provider{Name: "x", Model: "x", OpenAICompletions: ep("http://example.invalid")}))
	req := httptest.NewRequest(http.MethodPost, "/api.anthropic.com/v1/messages", jsonBody(map[string]any{"model": "fast"}))
	req.Header.Set("X-Api-Key", testAPIKey)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.Contains(t, rec.Body.String(), `"type":"error"`)
	require.Contains(t, rec.Body.String(), "has no anthropic_messages providers")
	require.NotContains(t, rec.Body.String(), "invalid_request_error")
}

func TestProxyOpenAIMissingProviders(t *testing.T) {
	h := testProxy(t, cfgWith("claude", Provider{Name: "anthropic", Model: "claude-sonnet-4-5", AnthropicMessages: ep("http://example.invalid")}))
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{"model": "claude"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.Contains(t, rec.Body.String(), "has no openai_completions providers")
}

func TestProxyAnthropicRewritesModelAndStripsClientKey(t *testing.T) {
	var gotBody []byte
	var gotKey string
	var gotVersion string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		gotKey = r.Header.Get("X-Api-Key")
		gotVersion = r.Header.Get("Anthropic-Version")
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"msg_1","type":"message","model":"claude-sonnet-4-5","usage":{"input_tokens":4,"output_tokens":2}}`)
	}))
	t.Cleanup(up.Close)

	logger := &memoryCallLogger{}
	cfg := cfgWith("claude", Provider{
		Name:              "anthropic",
		Model:             "claude-sonnet-4-5",
		AnthropicMessages: ep(up.URL),
		Headers: map[string]string{
			"x-api-key":         "sk-up",
			"anthropic-version": "2023-06-01",
		},
	})
	h := NewServer(cfg, logger, nil).Handler()
	req := httptest.NewRequest(http.MethodPost, "/api.anthropic.com/v1/messages", jsonBody(map[string]any{
		"model":  "claude",
		"stream": true,
		"messages": []any{
			map[string]any{"role": "user", "content": "hi"},
		},
	}))
	req.Header.Set("X-Api-Key", testAPIKey)
	req.Header.Set("Anthropic-Version", "2023-01-01")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var sent map[string]any
	require.NoError(t, json.Unmarshal(gotBody, &sent))
	require.Equal(t, "claude-sonnet-4-5", sent["model"])
	_, hasStreamOpts := sent["stream_options"]
	require.False(t, hasStreamOpts)
	require.Equal(t, "sk-up", gotKey)
	require.Equal(t, "2023-06-01", gotVersion)
	require.Len(t, logger.calls, 1)
}

func TestProxyAnthropicStreamUsage(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":6}}}\n\n")
		io.WriteString(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		time.Sleep(2 * minOutputSpeedWindow)
		io.WriteString(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"hi\"}}\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		time.Sleep(4 * minOutputSpeedWindow)
		io.WriteString(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":2}}\n\n")
		io.WriteString(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	t.Cleanup(up.Close)

	logger := &memoryCallLogger{}
	cfg := cfgWith("claude", Provider{Name: "anthropic", Model: "claude-sonnet-4-5", AnthropicMessages: ep(up.URL)})
	h := NewServer(cfg, logger, nil).Handler()
	req := httptest.NewRequest(http.MethodPost, "/api.anthropic.com/v1/messages", jsonBody(map[string]any{
		"model":  "claude",
		"stream": true,
		"messages": []any{
			map[string]any{"role": "user", "content": "hi"},
		},
	}))
	req.Header.Set("X-Api-Key", testAPIKey)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Len(t, logger.calls, 1)
	got := logger.calls[0]
	require.Equal(t, int64(6), got.InputTokens)
	require.Equal(t, int64(2), got.OutputTokens)
	require.Positive(t, got.FirstTokenMs)
	require.Greater(t, got.OutputSpeed, float64(0))
	require.Less(t, got.OutputSpeed, float64(1000))
}

func TestProxyPassesResponseBytesUnchanged(t *testing.T) {
	upstream := []byte(`{"id":"1","choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":5,"completion_tokens":2},"extra":{"n":9007199254740993,"html":"<x>"}}`)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(upstream)
	}))
	t.Cleanup(up.Close)

	logger := &memoryCallLogger{}
	h := NewServer(cfgFast(Provider{Name: "primary", Model: "gpt-4o-mini", OpenAICompletions: ep(up.URL)}), logger, nil).Handler()
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{"model": "fast"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, upstream, rec.Body.Bytes())
	require.Len(t, logger.calls, 1)
	require.Equal(t, int64(5), logger.calls[0].InputTokens)
	require.Equal(t, int64(2), logger.calls[0].OutputTokens)
}

func TestProxyPassesSSEBytesUnchanged(t *testing.T) {
	upstream := []byte("data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}],\"extra\":1}\n\n" +
		"data: {\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":1},\"html\":\"<x>\"}\n\n" +
		"data: [DONE]\n\n")
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write(upstream)
	}))
	t.Cleanup(up.Close)

	logger := &memoryCallLogger{}
	h := NewServer(cfgFast(Provider{Name: "m", Model: "m", OpenAICompletions: ep(up.URL)}), logger, nil).Handler()
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{
		"model":  "fast",
		"stream": true,
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, upstream, rec.Body.Bytes())
	require.Len(t, logger.calls, 1)
	require.Equal(t, int64(3), logger.calls[0].InputTokens)
	require.Equal(t, int64(1), logger.calls[0].OutputTokens)
	require.Equal(t, upstream, logger.calls[0].ResponseJSON)
}

func TestProxyLogsRawSSEDeltas(t *testing.T) {
	upstream := []byte("data: {\"choices\":[{\"delta\":{\"content\":\"Hel\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"lo\"}}]}\n\n" +
		"data: {\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":2}}\n\n" +
		"data: [DONE]\n\n")
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write(upstream)
	}))
	t.Cleanup(up.Close)

	logger := &memoryCallLogger{}
	h := NewServer(cfgFast(Provider{Name: "m", Model: "m", OpenAICompletions: ep(up.URL)}), logger, nil).Handler()
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{
		"model":  "fast",
		"stream": true,
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, upstream, rec.Body.Bytes())
	require.Len(t, logger.calls, 1)
	require.Equal(t, int64(3), logger.calls[0].InputTokens)
	require.Equal(t, int64(2), logger.calls[0].OutputTokens)

	logged := logger.calls[0].ResponseJSON
	require.Equal(t, upstream, logged)
	events := splitSSEEvents(logged)
	require.Len(t, events, 4)
	require.Equal(t, []string{"Hel"}, openaiDeltaStrings(t, events[0], "content"))
	require.Equal(t, []string{"lo"}, openaiDeltaStrings(t, events[1], "content"))
	require.Contains(t, string(logged), "[DONE]")
}

func TestProxyResponsesRewritesModelWithoutStreamOptions(t *testing.T) {
	var gotBody []byte
	var gotAuth string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		gotAuth = r.Header.Get("Authorization")
		require.Equal(t, "/v1/responses", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"resp_1","object":"response","model":"gpt-4o","usage":{"input_tokens":5,"output_tokens":2,"input_tokens_details":{"cached_tokens":1}}}`)
	}))
	t.Cleanup(up.Close)

	logger := &memoryCallLogger{}
	cfg := cfgFast(Provider{
		Name:  "openai",
		Model: "gpt-4o",
		Headers: map[string]string{
			"Authorization": "Bearer sk-up",
		},
		OpenAICompletions: ep(up.URL + "/v1/chat/completions"),
		OpenAIResponses:   ep(up.URL + "/v1/responses"),
	})
	h := NewServer(cfg, logger, nil).Handler()
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/responses", jsonBody(map[string]any{
		"model":  "fast",
		"stream": true,
		"input":  "hi",
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)

	var sent map[string]any
	require.NoError(t, json.Unmarshal(gotBody, &sent))
	require.Equal(t, "gpt-4o", sent["model"])
	require.Equal(t, "hi", sent["input"])
	_, hasStreamOpts := sent["stream_options"]
	require.False(t, hasStreamOpts)
	require.Equal(t, "Bearer sk-up", gotAuth)
	require.Len(t, logger.calls, 1)
	require.Equal(t, "openai", logger.calls[0].Provider)
	require.Equal(t, "gpt-4o", logger.calls[0].ProviderModel)
}

func TestProxyResponsesStreamUsage(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"model\":\"gpt-4o\",\"usage\":null}}\n\n")
		io.WriteString(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"hi\"}\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		time.Sleep(4 * minOutputSpeedWindow)
		io.WriteString(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"model\":\"gpt-4o\",\"usage\":{\"input_tokens\":6,\"output_tokens\":2}}}\n\n")
	}))
	t.Cleanup(up.Close)

	logger := &memoryCallLogger{}
	cfg := cfgFast(Provider{
		Name:            "openai",
		OpenAIResponses: &ProviderEndpoint{URL: up.URL, Model: "gpt-4o"},
	})
	h := NewServer(cfg, logger, nil).Handler()
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/responses", jsonBody(map[string]any{
		"model":  "fast",
		"stream": true,
		"input":  "hi",
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Len(t, logger.calls, 1)
	got := logger.calls[0]
	require.Equal(t, int64(6), got.InputTokens)
	require.Equal(t, int64(2), got.OutputTokens)
	require.Positive(t, got.FirstTokenMs)
	require.Greater(t, got.OutputSpeed, float64(0))
	require.Less(t, got.OutputSpeed, float64(1000))
	require.Contains(t, rec.Body.String(), "response.completed")
}

func TestProxyResponsesMissingProviders(t *testing.T) {
	h := testProxy(t, cfgFast(Provider{Name: "x", Model: "x", OpenAICompletions: ep("http://example.invalid")}))
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/responses", jsonBody(map[string]any{"model": "fast", "input": "hi"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.Contains(t, rec.Body.String(), "has no openai_responses providers")
	require.Contains(t, rec.Body.String(), "invalid_request_error")
}

func TestProxyResponsesDoesNotUseOpenAIURL(t *testing.T) {
	var openaiHits atomic.Int32
	openaiUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		openaiHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"oai"}}]}`)
	}))
	t.Cleanup(openaiUp.Close)

	cfg := cfgFast(Provider{
		Name:              "openai",
		OpenAICompletions: &ProviderEndpoint{URL: openaiUp.URL, Model: "gpt-4o"},
	})
	h := NewServer(cfg, nil, nil).Handler()
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/responses", jsonBody(map[string]any{"model": "fast", "input": "hi"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.Equal(t, int32(0), openaiHits.Load())
}

func TestProxyEmbeddingsDoesNotUseCompletionsURL(t *testing.T) {
	var openaiHits atomic.Int32
	openaiUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		openaiHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"oai"}}]}`)
	}))
	t.Cleanup(openaiUp.Close)

	h := testProxy(t, cfgFast(Provider{
		Name:              "openai",
		OpenAICompletions: &ProviderEndpoint{URL: openaiUp.URL, Model: "gpt-4o"},
	}))
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/embeddings", jsonBody(map[string]any{"model": "fast", "input": "hi"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.Contains(t, rec.Body.String(), "has no openai_embeddings providers")
	require.Equal(t, int32(0), openaiHits.Load())
}

func TestResponseIsSSE(t *testing.T) {
	require.True(t, responseIsSSE(false, "text/event-stream"))
	require.True(t, responseIsSSE(true, "text/event-stream; charset=utf-8"))
	require.True(t, responseIsSSE(true, ""))
	require.False(t, responseIsSSE(false, "application/json"))
	require.False(t, responseIsSSE(true, "application/json"))
	require.False(t, responseIsSSE(true, "application/json; charset=utf-8"))
	require.False(t, responseIsSSE(false, ""))
}

func TestProxyCompletionsInjectsStreamOptions(t *testing.T) {
	var gotBody []byte
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"cmpl_1","object":"text_completion","choices":[{"text":"hi"}],"usage":{"prompt_tokens":2,"completion_tokens":1}}`)
	}))
	t.Cleanup(up.Close)

	h := testProxy(t, cfgFast(Provider{Name: "m", Model: "instruct", OpenAICompletions: ep(up.URL)}))
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/completions", jsonBody(map[string]any{
		"model":  "fast",
		"prompt": "hi",
		"stream": true,
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)
	var sent map[string]any
	require.NoError(t, json.Unmarshal(gotBody, &sent))
	require.Equal(t, "instruct", sent["model"])
	opts := sent["stream_options"].(map[string]any)
	require.Equal(t, true, opts["include_usage"])
}

func TestProxyEmbeddingsRewritesModelAndLogsUsage(t *testing.T) {
	var gotBody []byte
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"object":"list","model":"text-embedding-3-small","data":[{"embedding":[0.1],"index":0}],"usage":{"prompt_tokens":2,"total_tokens":2}}`)
	}))
	t.Cleanup(up.Close)

	logger := &memoryCallLogger{}
	h := NewServer(cfgFast(Provider{Name: "m", Model: "text-embedding-3-small", OpenAIEmbeddings: ep(up.URL)}), logger, nil).Handler()
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/embeddings", jsonBody(map[string]any{
		"model":  "fast",
		"input":  "hi",
		"stream": true,
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)

	var sent map[string]any
	require.NoError(t, json.Unmarshal(gotBody, &sent))
	require.Equal(t, "text-embedding-3-small", sent["model"])
	require.Equal(t, "hi", sent["input"])
	_, has := sent["stream_options"]
	require.False(t, has)

	require.Len(t, logger.calls, 1)
	got := logger.calls[0]
	require.Equal(t, "fast", got.Model)
	require.Equal(t, "text-embedding-3-small", got.ProviderModel)
	require.Equal(t, int64(2), got.InputTokens)
	require.Equal(t, int64(0), got.OutputTokens)
	require.Equal(t, int64(2), got.UncachedTokens)
	require.Equal(t, int64(0), got.CacheTokens)
	require.Equal(t, responseModeJSON, got.ResponseMode)
	require.Positive(t, got.TTFBMs)
	require.Zero(t, got.FirstTokenMs)
	require.Zero(t, got.OutputSpeed)
	require.Contains(t, string(got.RequestJSON), `"model":"text-embedding-3-small"`)
	require.Contains(t, string(got.ResponseJSON), `"prompt_tokens":2`)
}

func TestProxyBailianMultimodalEmbedding(t *testing.T) {
	var gotBody []byte
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"output":{"embeddings":[{"index":0,"embedding":[-0.02,0.05],"type":"text"},{"index":1,"embedding":[0.01,0.03],"type":"image"}]},"usage":{"input_tokens":903,"input_tokens_details":{"image_tokens":896,"text_tokens":7},"output_tokens":2,"total_tokens":905},"request_id":"req-1"}`)
	}))
	t.Cleanup(up.Close)

	logger := &memoryCallLogger{}
	h := NewServer(cfgFast(Provider{
		Name:  "bailian",
		Model: "tongyi-embedding-vision-plus",
		BailianMultimodalEmbedding: &ProviderEndpoint{
			URL:     up.URL + "/api/v1/services/embeddings/multimodal-embedding/multimodal-embedding",
			Headers: map[string]string{"Authorization": "Bearer sk-upstream"},
		},
	}), logger, nil).Handler()

	respBody := `{"output":{"embeddings":[{"index":0,"embedding":[-0.02,0.05],"type":"text"},{"index":1,"embedding":[0.01,0.03],"type":"image"}]},"usage":{"input_tokens":903,"input_tokens_details":{"image_tokens":896,"text_tokens":7},"output_tokens":2,"total_tokens":905},"request_id":"req-1"}`
	req := httptest.NewRequest(http.MethodPost, "/dashscope.aliyuncs.com/api/v1/services/embeddings/multimodal-embedding/multimodal-embedding", jsonBody(map[string]any{
		"model": "fast",
		"input": map[string]any{
			"contents": []any{
				map[string]any{"text": "多模态向量模型"},
				map[string]any{"image": "https://example.com/a.jpg"},
			},
		},
		"parameters": map[string]any{"dimension": 1152},
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)
	// The upstream response is passed through byte-for-byte.
	require.JSONEq(t, respBody, rec.Body.String())

	// model is rewritten; every other field is passed through untouched.
	var sent map[string]any
	require.NoError(t, json.Unmarshal(gotBody, &sent))
	require.Equal(t, "tongyi-embedding-vision-plus", sent["model"])
	require.Equal(t, map[string]any{"dimension": float64(1152)}, sent["parameters"])
	contents, ok := sent["input"].(map[string]any)["contents"].([]any)
	require.True(t, ok)
	require.Len(t, contents, 2)
	_, has := sent["stream_options"]
	require.False(t, has)

	require.Len(t, logger.calls, 1)
	got := logger.calls[0]
	require.Equal(t, "fast", got.Model)
	require.Equal(t, "bailian", got.Provider)
	require.Equal(t, "tongyi-embedding-vision-plus", got.ProviderModel)
	require.Equal(t, int64(903), got.InputTokens)
	require.Equal(t, int64(2), got.OutputTokens)
	require.Equal(t, int64(903), got.UncachedTokens)
	require.Contains(t, string(got.RequestJSON), `"model":"tongyi-embedding-vision-plus"`)
	require.Contains(t, string(got.ResponseJSON), `"request_id":"req-1"`)
}

func TestProxyBailianMultimodalEmbeddingMissingProviders(t *testing.T) {
	h := testProxy(t, cfgFast(Provider{Name: "m", OpenAIEmbeddings: ep("http://127.0.0.1:0")}))
	req := httptest.NewRequest(http.MethodPost, "/dashscope.aliyuncs.com/api/v1/services/embeddings/multimodal-embedding/multimodal-embedding", jsonBody(map[string]any{
		"model": "fast",
		"input": map[string]any{"contents": []any{map[string]any{"text": "hi"}}},
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusNotFound, rec.Code)
	// DashScope-style error shape.
	require.JSONEq(t, `{"code":"invalid_request_error","message":"the model `+"`fast`"+` has no bailian_multimodal_embedding providers"}`, rec.Body.String())
}

func TestProxyStreamJSONErrorIsNotSSE(t *testing.T) {
	errBody := []byte(`{"error":{"message":"bad req","type":"invalid_request_error"}}`)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write(errBody)
	}))
	t.Cleanup(up.Close)

	logger := &memoryCallLogger{}
	h := NewServer(cfgFast(Provider{Name: "m", Model: "m", OpenAICompletions: ep(up.URL)}), logger, nil).Handler()
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{
		"model":  "fast",
		"stream": true,
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Equal(t, errBody, rec.Body.Bytes())
	require.NotContains(t, rec.Body.String(), sseComment)
	require.Len(t, logger.calls, 1)
	require.Equal(t, errBody, logger.calls[0].ResponseJSON)
}

func TestProxySSEDropsContentLength(t *testing.T) {
	upstream := []byte("data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\ndata: [DONE]\n\n")
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(upstream)))
		_, _ = w.Write(upstream)
	}))
	t.Cleanup(up.Close)

	h := testProxy(t, cfgFast(Provider{Name: "m", Model: "m", OpenAICompletions: ep(up.URL)}))
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", jsonBody(map[string]any{
		"model":  "fast",
		"stream": true,
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Empty(t, rec.Header().Get("Content-Length"))
	require.Equal(t, upstream, rec.Body.Bytes())
}

func TestProxyOllamaChat(t *testing.T) {
	var gotBody []byte
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"model":"qwen3:8b","created_at":"2026-09-02T00:00:00Z","message":{"role":"assistant","content":"ok"},"done":true,"done_reason":"stop","prompt_eval_count":26,"eval_count":7}`)
	}))
	t.Cleanup(up.Close)

	logger := &memoryCallLogger{}
	h := NewServer(cfgFast(Provider{
		Name:  "ollama",
		Model: "qwen3:8b",
		OllamaChat: &ProviderEndpoint{
			URL:     up.URL + "/api/chat",
			Headers: map[string]string{"Authorization": "Bearer ollama"},
		},
	}), logger, nil).Handler()

	respBody := `{"model":"qwen3:8b","created_at":"2026-09-02T00:00:00Z","message":{"role":"assistant","content":"ok"},"done":true,"done_reason":"stop","prompt_eval_count":26,"eval_count":7}`
	req := httptest.NewRequest(http.MethodPost, "/ollama.com/api/chat", jsonBody(map[string]any{
		"model":    "fast",
		"stream":   false,
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)
	// The upstream response is passed through byte-for-byte.
	require.JSONEq(t, respBody, rec.Body.String())

	// model is rewritten; stream_options is never injected on Ollama bodies.
	var sent map[string]any
	require.NoError(t, json.Unmarshal(gotBody, &sent))
	require.Equal(t, "qwen3:8b", sent["model"])
	_, has := sent["stream_options"]
	require.False(t, has)

	require.Len(t, logger.calls, 1)
	got := logger.calls[0]
	require.Equal(t, "fast", got.Model)
	require.Equal(t, "ollama", got.Provider)
	require.Equal(t, "qwen3:8b", got.ProviderModel)
	require.Equal(t, int64(26), got.InputTokens)
	require.Equal(t, int64(7), got.OutputTokens)
	require.Equal(t, int64(26), got.UncachedTokens)
}

func TestProxyOllamaChatStream(t *testing.T) {
	upstream := []byte("{\"model\":\"qwen3:8b\",\"message\":{\"role\":\"assistant\",\"content\":\"Hel\"},\"done\":false}\n" +
		"{\"model\":\"qwen3:8b\",\"message\":{\"role\":\"assistant\",\"content\":\"lo\"},\"done\":false}\n" +
		"{\"model\":\"qwen3:8b\",\"message\":{\"role\":\"assistant\",\"content\":\"\"},\"done\":true,\"done_reason\":\"stop\",\"prompt_eval_count\":26,\"eval_count\":7}\n")
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		time.Sleep(5 * time.Millisecond)
		firstLine := bytes.IndexByte(upstream, '\n') + 1
		_, _ = w.Write(upstream[:firstLine])
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		// Real throttling well above the minimum measurable window.
		time.Sleep(4 * minOutputSpeedWindow)
		_, _ = w.Write(upstream[firstLine:])
	}))
	t.Cleanup(up.Close)

	logger := &memoryCallLogger{}
	h := NewServer(cfgFast(Provider{
		Name:       "ollama",
		Model:      "qwen3:8b",
		OllamaChat: ep(up.URL + "/api/chat"),
	}), logger, nil).Handler()

	// Ollama streams by default: the client omits stream and the upstream
	// still answers NDJSON, detected by Content-Type.
	req := httptest.NewRequest(http.MethodPost, "/ollama.com/api/chat", jsonBody(map[string]any{
		"model":    "fast",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "application/x-ndjson", rec.Header().Get("Content-Type"))
	// The NDJSON stream is passed through byte-for-byte.
	require.Equal(t, upstream, rec.Body.Bytes())

	require.Len(t, logger.calls, 1)
	got := logger.calls[0]
	require.Equal(t, int64(26), got.InputTokens)
	require.Equal(t, int64(7), got.OutputTokens)
	require.Equal(t, responseModeNDJSON, got.ResponseMode)
	require.GreaterOrEqual(t, got.TTFBMs, int64(4))
	require.GreaterOrEqual(t, got.FirstTokenMs, int64(4))
	require.Greater(t, got.OutputSpeed, float64(0))
	require.Less(t, got.OutputSpeed, float64(5000))
	// The archive candidate retains the exact NDJSON transcript bytes.
	require.Equal(t, upstream, got.ResponseJSON)
}

func TestProxyOllamaChatMissingProviders(t *testing.T) {
	h := testProxy(t, cfgFast(Provider{Name: "m", OpenAICompletions: ep("http://127.0.0.1:0")}))
	req := httptest.NewRequest(http.MethodPost, "/ollama.com/api/chat", jsonBody(map[string]any{
		"model":    "fast",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusNotFound, rec.Code)
	// Ollama-style error shape: a plain string.
	require.JSONEq(t, `{"error":"the model `+"`fast`"+` has no ollama_chat providers"}`, rec.Body.String())
}

func TestProxyTypeSafeSystemOne(t *testing.T) {
	respBody := `{"model":"jev-latest","answers":{"task_complete":{"type":"noul","noul":0.98},"next_action":{"type":"choice","choice":"rerun_tests","confidence":0.4,"probabilities":{"rerun_tests":0.7,"finish":0.3}}},"usage":{"input_tokens":120,"output_tokens":12}}`
	var gotBody []byte
	var gotAuth, gotDangerZone string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		gotAuth = r.Header.Get("Authorization")
		gotDangerZone = r.Header.Get("TypeSafe-Danger-Zone-Images")
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, respBody)
	}))
	t.Cleanup(up.Close)

	logger := &memoryCallLogger{}
	h := NewServer(cfgFast(Provider{
		Name:  "typesafe",
		Model: "jev-latest",
		TypeSafeSystemOne: &ProviderEndpoint{
			URL:     up.URL + "/v1/systemone",
			Headers: map[string]string{"Authorization": "Bearer sk-upstream"},
		},
	}), logger, nil).Handler()

	req := httptest.NewRequest(http.MethodPost, "/api.typesafe.ai/v1/systemone", jsonBody(map[string]any{
		"model": "fast",
		"state": map[string]any{"test_output": "FAIL retry.test.ts"},
		"questions": map[string]any{
			"task_complete": map[string]any{"type": "noul", "instructions": "Is the request done?"},
			"next_action": map[string]any{
				"type":         "choice",
				"instructions": "What should the agent do next?",
				"criteria":     map[string]any{"rerun_tests": "Run the tests again", "finish": "Report done"},
			},
		},
	}))
	req.Header.Set("TypeSafe-Danger-Zone-Images", "true")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusOK, rec.Code)
	// The upstream response is passed through byte-for-byte.
	require.JSONEq(t, respBody, rec.Body.String())

	// model is rewritten; every other field is passed through untouched.
	var sent map[string]any
	require.NoError(t, json.Unmarshal(gotBody, &sent))
	require.Equal(t, "jev-latest", sent["model"])
	require.Equal(t, map[string]any{"test_output": "FAIL retry.test.ts"}, sent["state"])
	questions, ok := sent["questions"].(map[string]any)
	require.True(t, ok)
	require.Len(t, questions, 2)
	_, has := sent["stream_options"]
	require.False(t, has)
	// Custom protocol headers reach the upstream; the client key does not.
	require.Equal(t, "Bearer sk-upstream", gotAuth)
	require.Equal(t, "true", gotDangerZone)

	require.Len(t, logger.calls, 1)
	got := logger.calls[0]
	require.Equal(t, "fast", got.Model)
	require.Equal(t, "typesafe", got.Provider)
	require.Equal(t, "jev-latest", got.ProviderModel)
	require.Equal(t, int64(120), got.InputTokens)
	require.Equal(t, int64(12), got.OutputTokens)
	require.Equal(t, int64(120), got.UncachedTokens)
	require.Contains(t, string(got.RequestJSON), `"model":"jev-latest"`)
	require.Contains(t, string(got.ResponseJSON), `"noul":0.98`)
}

func TestProxyTypeSafeSystemOneMissingProviders(t *testing.T) {
	h := testProxy(t, cfgFast(Provider{Name: "m", OpenAICompletions: ep("http://127.0.0.1:0")}))
	req := httptest.NewRequest(http.MethodPost, "/api.typesafe.ai/v1/systemone", jsonBody(map[string]any{
		"model":     "fast",
		"state":     "hi",
		"questions": map[string]any{"q": map[string]any{"type": "noul"}},
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusNotFound, rec.Code)
	// TypeSafe-style error shape: {"detail": ...}.
	require.JSONEq(t, `{"detail":"the model `+"`fast`"+` has no typesafe_systemone providers"}`, rec.Body.String())
}

func TestProxyTypeSafeSystemOneAuthError(t *testing.T) {
	h := testProxy(t, cfgFast(Provider{Name: "m", TypeSafeSystemOne: ep("http://127.0.0.1:0")}))
	req := httptest.NewRequest(http.MethodPost, "/api.typesafe.ai/v1/systemone", jsonBody(map[string]any{
		"model":     "fast",
		"state":     "hi",
		"questions": map[string]any{"q": map[string]any{"type": "noul"}},
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	// TypeSafe authentication errors carry an error_type object under detail.
	require.JSONEq(t, `{"detail":{"error_type":"authentication_error","message":"invalid api key"}}`, rec.Body.String())
}

func TestProxyDecodesCompressedRequestBodies(t *testing.T) {
	for _, tc := range []struct {
		name     string
		encoding string
		encode   func(*testing.T, []byte) []byte
	}{
		{name: "gzip", encoding: "gzip", encode: gzipBytes},
		{name: "x-gzip", encoding: "x-gzip", encode: gzipBytes},
		{name: "zstd", encoding: "zstd", encode: zstdBytes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gotBody []byte
			var gotEncoding string
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotBody, _ = io.ReadAll(r.Body)
				gotEncoding = r.Header.Get("Content-Encoding")
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, `{"id":"1","model":"m","choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":5,"completion_tokens":1}}`)
			}))
			t.Cleanup(up.Close)

			h := testProxy(t, cfgFast(Provider{Name: "m", Model: "m", OpenAICompletions: ep(up.URL)}))
			payload, err := json.Marshal(map[string]any{
				"model":    "fast",
				"messages": []any{map[string]any{"role": "user", "content": "hi"}},
			})
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", bytes.NewReader(tc.encode(t, payload)))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Content-Encoding", tc.encoding)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, authed(req))
			require.Equal(t, http.StatusOK, rec.Code)

			// The body is decoded, its model rewritten, and sent upstream as
			// plain JSON without the client's Content-Encoding.
			var sent map[string]any
			require.NoError(t, json.Unmarshal(gotBody, &sent))
			require.Equal(t, "m", sent["model"])
			require.Len(t, sent["messages"], 1)
			require.Empty(t, gotEncoding)
		})
	}
}

func TestProxyRejectsUnsupportedRequestEncoding(t *testing.T) {
	h := testProxy(t, cfgFast(Provider{Name: "m", Model: "m", OpenAICompletions: ep("http://127.0.0.1:0")}))
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", bytes.NewReader([]byte(`{"model":"fast"}`)))
	req.Header.Set("Content-Encoding", "br")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusUnsupportedMediaType, rec.Code)
	require.Contains(t, rec.Body.String(), "unsupported content-encoding")
}

func TestProxyRejectsMultipleRequestEncodings(t *testing.T) {
	h := testProxy(t, cfgFast(Provider{Name: "m", Model: "m", OpenAICompletions: ep("http://127.0.0.1:0")}))
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", bytes.NewReader([]byte(`{"model":"fast"}`)))
	req.Header.Set("Content-Encoding", "gzip, zstd")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusUnsupportedMediaType, rec.Code)
	require.Contains(t, rec.Body.String(), "one compression layer")
}

func TestProxyRejectsMalformedCompressedBody(t *testing.T) {
	h := testProxy(t, cfgFast(Provider{Name: "m", Model: "m", OpenAICompletions: ep("http://127.0.0.1:0")}))
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", bytes.NewReader([]byte(`{"model":"fast"}`)))
	req.Header.Set("Content-Encoding", "gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "invalid gzip request body")
}

func TestProxyRejectsOversizedDecodedBody(t *testing.T) {
	orig := maxRequestBody
	maxRequestBody = 64
	t.Cleanup(func() { maxRequestBody = orig })

	h := testProxy(t, cfgFast(Provider{Name: "m", Model: "m", OpenAICompletions: ep("http://127.0.0.1:0")}))
	payload := bytes.Repeat([]byte("a"), 256)
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", bytes.NewReader(gzipBytes(t, payload)))
	req.Header.Set("Content-Encoding", "gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(req))
	require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
}

type controlledReadCloser struct {
	started  chan struct{}
	release  chan struct{}
	finished chan struct{}
	start    sync.Once
	unblock  sync.Once
	finish   sync.Once
}

func newControlledReadCloser() *controlledReadCloser {
	return &controlledReadCloser{
		started:  make(chan struct{}),
		release:  make(chan struct{}),
		finished: make(chan struct{}),
	}
}

func (r *controlledReadCloser) Read(p []byte) (int, error) {
	r.start.Do(func() { close(r.started) })
	<-r.release
	p[0] = 'x'
	r.finish.Do(func() { close(r.finished) })
	return 1, nil
}

func (r *controlledReadCloser) Close() error {
	r.unblock.Do(func() { close(r.release) })
	return nil
}

type stubErrorWriter struct {
	err error
}

func (w stubErrorWriter) Write([]byte) (int, error) {
	return 0, w.err
}

func TestPumpStreamKeepaliveFailureClosesAndJoinsRead(t *testing.T) {
	src := newControlledReadCloser()
	t.Cleanup(func() { _ = src.Close() })
	body := &firstReadReader{r: src}
	boom := errors.New("client disconnected")

	err := pumpStream(io.Discard, stubErrorWriter{err: boom}, body, time.Millisecond, nil)
	require.ErrorIs(t, err, boom)

	select {
	case <-src.started:
	default:
		t.Error("the upstream read never started")
	}
	select {
	case <-src.release:
	default:
		t.Error("keepalive failure returned without closing the in-flight read")
	}

	// The old implementation returns with firstReadReader.Read still blocked.
	// Release it here and access the same counters as forward does; under -race
	// this is the original counter-vs-in-flight-read negative control.
	_ = src.Close()
	var size int64
	var first time.Time
	for i := 0; i < 10000; i++ {
		size = body.size
		first = body.first
		if i%10 == 0 {
			runtime.Gosched()
		}
	}
	require.Equal(t, int64(1), size)
	require.False(t, first.IsZero())
	select {
	case <-src.finished:
	default:
		t.Error("keepalive failure returned before the in-flight read finished")
	}
}

type ownershipCallLogger struct {
	calls []CallRecord
	owns  bool
}

func (l *ownershipCallLogger) Record(rec CallRecord) {
	l.calls = append(l.calls, rec)
}

func (l *ownershipCallLogger) OwnsResponseFile() bool {
	return l.owns
}

func TestProxyResponseFileOwnershipHandoff(t *testing.T) {
	for _, owns := range []bool{false, true} {
		t.Run(fmt.Sprintf("owns=%t", owns), func(t *testing.T) {
			largeText := bytes.Repeat([]byte("x"), maxInlineDetailBytes+1024)
			response := make([]byte, 0, len(largeText)+96)
			response = append(response, `{"data":"`...)
			response = append(response, largeText...)
			response = append(response, `","usage":{"prompt_tokens":11,"completion_tokens":2}}`...)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(response)
			}))
			t.Cleanup(upstream.Close)

			logger := &ownershipCallLogger{owns: owns}
			provider := Provider{Name: "primary", OpenAICompletions: ep(upstream.URL)}
			p := &Proxy{Logger: logger, Protocol: protocolOpenAICompletions}
			req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", nil)
			meta := &requestMeta{Model: "fast", Body: []byte(`{"model":"fast"}`)}
			err := p.forward(httptest.NewRecorder(), req, meta, provider)
			require.NoError(t, err)
			require.Len(t, logger.calls, 1)
			path := logger.calls[0].ResponseFile
			require.NotEmpty(t, path)
			if owns {
				t.Cleanup(func() { _ = os.Remove(path) })
				_, err = os.Stat(path)
				require.NoError(t, err, "the response owner must receive a live spool path")
			} else {
				_, err = os.Stat(path)
				require.ErrorIs(t, err, os.ErrNotExist, "proxy retains cleanup when the logger declines ownership")
			}
		})
	}
}
