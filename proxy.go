package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/klauspost/compress/zstd"
)

var maxRequestBody int64 = 64 << 20

const (
	responseModeNone   = "none"
	responseModeSSE    = "sse"
	responseModeNDJSON = "ndjson"
	responseModeJSON   = "json"
)

// minOutputSpeedWindow is the shortest first-token→completion-marker window
// treated as a throughput measurement. A whole buffered stream copied in one
// read spans microseconds to a couple of milliseconds, and a millisecond-scale
// window is dominated by scheduler/timer jitter, so both are unmeasurable: the
// speed stays 0 rather than becoming millions of tokens/sec or a capped guess.
// 10ms keeps that jitter below ~10-20% of the denominator while still
// measuring every genuinely streamed completion.
const minOutputSpeedWindow = 10 * time.Millisecond

// Request bodies may arrive compressed (TypeSafe System One documents gzip and
// zstd). nanollm has to decode the JSON to rewrite `model`, so it decodes one
// compression layer and forwards the rewritten request uncompressed.
var (
	errUnsupportedContentEncoding = errors.New("unsupported content-encoding")
	errDecodedBodyTooLarge        = errors.New("decoded request body too large")
)

// contentEncoding returns the single non-identity encoding applied to a
// request body, or "" when the body is not encoded. More than one layer is
// rejected: one layer is all the vendors document, and nested decoding buys
// nothing for a proxy that only needs the JSON.
func contentEncoding(h http.Header) (string, error) {
	var encodings []string
	for _, v := range h.Values("Content-Encoding") {
		for _, part := range strings.Split(v, ",") {
			part = strings.ToLower(strings.TrimSpace(part))
			if part == "" || part == "identity" {
				continue
			}
			encodings = append(encodings, part)
		}
	}
	if len(encodings) == 0 {
		return "", nil
	}
	if len(encodings) > 1 {
		return "", fmt.Errorf("%w: only one compression layer is supported", errUnsupportedContentEncoding)
	}
	return encodings[0], nil
}

// decodeRequestBody undoes the request body's Content-Encoding. The decoded
// body is capped at maxRequestBody so a small compressed body cannot expand
// into an unbounded allocation.
func decodeRequestBody(body []byte, h http.Header) ([]byte, error) {
	enc, err := contentEncoding(h)
	if err != nil {
		return nil, err
	}
	if enc == "" {
		return body, nil
	}
	var r io.Reader
	switch enc {
	case "gzip", "x-gzip":
		gz, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return nil, fmt.Errorf("invalid gzip request body: %w", err)
		}
		defer gz.Close()
		r = gz
	case "zstd":
		zs, err := zstd.NewReader(
			bytes.NewReader(body),
			zstd.WithDecoderConcurrency(1),
			zstd.WithDecoderMaxMemory(uint64(maxRequestBody)),
		)
		if err != nil {
			return nil, fmt.Errorf("invalid zstd request body: %w", err)
		}
		defer zs.Close()
		r = zs
	default:
		return nil, fmt.Errorf("%w %q", errUnsupportedContentEncoding, enc)
	}
	decoded, err := io.ReadAll(io.LimitReader(r, maxRequestBody+1))
	if err != nil {
		return nil, fmt.Errorf("invalid %s request body: %w", enc, err)
	}
	if int64(len(decoded)) > maxRequestBody {
		return nil, errDecodedBodyTooLarge
	}
	return decoded, nil
}

// maxStatusBlob caps how much of an upstream error body is read (and stored)
// before failing over on a catastrophic status; the full body is not worth
// waiting for when the next provider should be tried promptly.
const maxStatusBlob = 256 << 10

var hopHeaders = map[string]bool{
	"Connection":          true,
	"Keep-Alive":          true,
	"Proxy-Authenticate":  true,
	"Proxy-Authorization": true,
	"Te":                  true,
	"Trailer":             true,
	"Transfer-Encoding":   true,
	"Upgrade":             true,
	"Proxy-Connection":    true,
}

type Proxy struct {
	Config   *Config
	Client   *http.Client
	Logger   CallLogger
	Protocol string
	// InjectStreamUsage adds stream_options.include_usage for OpenAI Chat
	// Completions and Completions (legacy) streaming. Responses, Anthropic,
	// and embeddings must not receive that field.
	InjectStreamUsage bool
}

func (p *Proxy) writeError(w http.ResponseWriter, status int, typ, message string) {
	writeProtocolError(w, p.Protocol, status, typ, message)
}

func (p *Proxy) clientErrorType(notFound bool) string {
	if p.Protocol != protocolAnthropicMessages {
		return "invalid_request_error"
	}
	if notFound {
		return "not_found_error"
	}
	return "invalid_request_error"
}

func (p *Proxy) upstreamErrorType() string {
	if p.Protocol == protocolAnthropicMessages {
		return "api_error"
	}
	return "upstream_error"
}

// defaultClient is shared by all proxies so upstream connections pool together.
var defaultClient = &http.Client{
	Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		// No ResponseHeaderTimeout: thinking models may not send headers until
		// the first token. Wait as long as the client stays connected.
	},
	// No total Timeout: streaming responses stay open as long as the upstream
	// keeps sending. SSE comments keep the client from idle-timing out.
}

func (p *Proxy) client() *http.Client {
	if p.Client != nil {
		return p.Client
	}
	return defaultClient
}

func (p *Proxy) logCall(rec CallRecord) {
	if p.Logger == nil {
		return
	}
	p.Logger.Record(rec)
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			p.writeError(w, http.StatusRequestEntityTooLarge, p.clientErrorType(false), "request body too large")
			return
		}
		p.writeError(w, http.StatusBadRequest, p.clientErrorType(false), "failed to read request body")
		return
	}

	body, err = decodeRequestBody(body, r.Header)
	if err != nil {
		switch {
		case errors.Is(err, errUnsupportedContentEncoding):
			p.writeError(w, http.StatusUnsupportedMediaType, p.clientErrorType(false), err.Error())
		case errors.Is(err, errDecodedBodyTooLarge):
			p.writeError(w, http.StatusRequestEntityTooLarge, p.clientErrorType(false), "request body too large")
		default:
			p.writeError(w, http.StatusBadRequest, p.clientErrorType(false), err.Error())
		}
		return
	}

	meta, err := parseRequest(body)
	if err != nil {
		p.writeError(w, http.StatusBadRequest, p.clientErrorType(false), err.Error())
		return
	}

	if p.Config.model(meta.Model) == nil {
		p.writeError(w, http.StatusNotFound, p.clientErrorType(true), "the model `"+meta.Model+"` does not exist")
		return
	}
	providers := p.Config.providersFor(meta.Model, p.Protocol)
	if len(providers) == 0 {
		p.writeError(w, http.StatusNotFound, p.clientErrorType(true), "the model `"+meta.Model+"` has no "+p.Protocol+" providers")
		return
	}

	tw := &writeTracker{ResponseWriter: w}
	var lastErr error

	for _, provider := range providers {
		err := p.forward(tw, r, meta, provider)
		if tw.wrote {
			return
		}
		if err == nil || errors.Is(err, context.Canceled) || errors.Is(r.Context().Err(), context.Canceled) {
			return
		}
		if isCatastrophic(err, 0) {
			log.Printf("model %q provider %q catastrophically unavailable (%v), trying next", meta.Model, provider.Name, err)
			lastErr = err
			continue
		}
		p.writeError(w, statusFromErr(err), p.upstreamErrorType(), err.Error())
		return
	}

	p.writeError(w, http.StatusBadGateway, p.upstreamErrorType(), "all upstreams unavailable: "+lastErr.Error())
}

func (p *Proxy) forward(w http.ResponseWriter, r *http.Request, meta *requestMeta, provider Provider) error {
	upstreamURL, providerModel, headers, ok := provider.resolve(p.Protocol)
	if !ok {
		err := fmt.Errorf("provider %q has no %s endpoint", provider.Name, p.Protocol)
		rec := CallRecord{
			Model:        meta.Model,
			Provider:     provider.Name,
			APIKeyName:   apiKeyNameFrom(r.Context()),
			ResponseMode: responseModeNone,
			RequestJSON:  meta.Body,
			Error:        err.Error(),
		}
		p.logCall(rec)
		return err
	}

	rec := CallRecord{
		Model:         meta.Model,
		Provider:      provider.Name,
		ProviderModel: providerModel,
		APIKeyName:    apiKeyNameFrom(r.Context()),
		ResponseMode:  responseModeNone,
		RequestJSON:   meta.Body,
	}
	if rec.ProviderModel == "" {
		rec.ProviderModel = meta.Model
	}

	payload, err := rewriteMetaRequest(meta, providerModel, p.InjectStreamUsage)
	if err != nil {
		rec.HTTPStatus = http.StatusBadRequest
		rec.Error = err.Error()
		p.logCall(rec)
		p.writeError(w, http.StatusBadRequest, p.clientErrorType(false), err.Error())
		return err
	}
	rec.RequestJSON = payload

	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, upstreamURL, bytes.NewReader(payload))
	if err != nil {
		rec.Error = err.Error()
		p.logCall(rec)
		return err
	}
	copyRequestHeaders(req.Header, r.Header)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Del("Accept-Encoding")
	// The rewritten payload is always plain JSON: the client's encoding was
	// decoded above, so forwarding the header would make the upstream try to
	// decode an identity body.
	req.Header.Del("Content-Encoding")
	req.ContentLength = int64(len(payload))

	sentAt := time.Now()
	resp, err := p.client().Do(req)
	if err != nil {
		if errors.Is(r.Context().Err(), context.Canceled) {
			err = context.Canceled
		}
		rec.Error = copyErrText(err)
		p.logCall(rec)
		return err
	}
	defer resp.Body.Close()
	rec.HTTPStatus = resp.StatusCode
	contentType := resp.Header.Get("Content-Type")
	sse := responseIsSSE(meta.Stream, contentType)
	ndjson := !sse && isNDJSON(contentType)
	rec.ResponseMode = responseModeJSON
	if sse {
		rec.ResponseMode = responseModeSSE
	} else if ndjson {
		rec.ResponseMode = responseModeNDJSON
	}
	bodyReader := &firstReadReader{r: resp.Body}

	if isCatastrophic(nil, resp.StatusCode) {
		body, readErr := io.ReadAll(io.LimitReader(bodyReader, maxStatusBlob))
		first, size := bodyReader.snapshot()
		if !first.IsZero() {
			rec.TTFBMs = max(1, first.Sub(sentAt).Milliseconds())
		}
		rec.ResponseJSON = body
		rec.ResponseSize = size
		if errors.Is(r.Context().Err(), context.Canceled) || isClientDisconnect(readErr) {
			rec.Error = errCanceled
			p.logCall(rec)
			return context.Canceled
		}
		rec.Error = "upstream status " + resp.Status
		p.logCall(rec)
		return fmt.Errorf("upstream status %s", resp.Status)
	}

	copyResponseHeaders(w.Header(), resp.Header)
	keepalive := time.Duration(0)
	if sse {
		// Keepalives append SSE comments, so a forwarded Content-Length would
		// desync HTTP/1.1 clients. Go then chunk-encodes the modified body.
		w.Header().Del("Content-Length")
		if !isCompressedEncoding(resp.Header.Get("Content-Encoding")) {
			keepalive = sseKeepaliveInterval
		}
	}
	w.WriteHeader(resp.StatusCode)

	buf := newCallLogSpool(maxInlineDetailBytes)
	defer buf.remove()
	var usage tokenUsage
	var firstToken, completedAt time.Time
	// streamError is an in-band error event (SSE `event: error` / data `error`,
	// or NDJSON `{"error":...}`). It is independent of the copy error because a
	// stream can report an error and still deliver a completion marker cleanly.
	var streamError bool
	if sse {
		fw := newFlushWriter(w)
		usage, firstToken, completedAt, streamError, err = copySSE(io.MultiWriter(fw, buf), fw, bodyReader, keepalive)
	} else if ndjson {
		// NDJSON is copied raw with no keepalive comments, matching the archive.
		fw := newFlushWriter(w)
		usage, firstToken, completedAt, streamError, err = copyNDJSON(io.MultiWriter(fw, buf), bodyReader)
	} else {
		_, err = io.Copy(io.MultiWriter(w, buf), bodyReader)
	}
	buf.finish()
	// A keepalive/write failure may have interrupted the copy. Closing the body
	// is idempotent and pumpStream has already joined any asynchronous read.
	_ = resp.Body.Close()
	if !sse && !ndjson {
		if buf.path == "" {
			usage = parseUsageJSON(buf.Bytes())
		} else if file, openErr := os.Open(buf.path); openErr == nil {
			usage = parseUsageJSONReader(file)
			_ = file.Close()
		}
	}
	first, size := bodyReader.snapshot()
	if !first.IsZero() {
		rec.TTFBMs = max(1, first.Sub(sentAt).Milliseconds())
	}
	if (sse || ndjson) && !firstToken.IsZero() {
		rec.FirstTokenMs = max(1, firstToken.Sub(sentAt).Milliseconds())
		// Speed needs both ends of a meaningful observation window: the first
		// output token and the protocol completion marker. A clean EOF without
		// the marker is incomplete, an in-band error event invalidates the
		// window even when the upstream still emits the marker, and a window
		// shorter than minOutputSpeedWindow is dominated by buffering,
		// scheduler, and timer granularity. All are unmeasurable (0), never
		// capped or truncated.
		elapsed := completedAt.Sub(firstToken)
		if err == nil && !streamError && resp.StatusCode >= 200 && resp.StatusCode < 300 &&
			usage.Output > 0 && !completedAt.IsZero() && elapsed >= minOutputSpeedWindow {
			rec.OutputSpeed = float64(usage.Output) / elapsed.Seconds()
		}
	}
	rec.ResponseSize = size
	if buf.err != nil {
		rec.ResponseLogError = buf.err.Error()
	}
	if buf.path != "" {
		rec.ResponseFile = buf.path
	} else {
		rec.ResponseJSON = buf.Bytes()
	}
	rec.InputTokens = usage.Input
	rec.OutputTokens = usage.Output
	rec.CacheTokens = usage.CacheRead
	rec.UncachedTokens = usage.Uncached
	if err != nil {
		rec.Error = copyErrText(err)
	}
	p.logCall(rec)
	if owner, ok := p.Logger.(interface{ OwnsResponseFile() bool }); ok && owner.OwnsResponseFile() {
		buf.release()
	}
	return err
}

type writeTracker struct {
	http.ResponseWriter
	wrote bool
}

func (w *writeTracker) WriteHeader(status int) {
	w.wrote = true
	w.ResponseWriter.WriteHeader(status)
}

func (w *writeTracker) Write(p []byte) (int, error) {
	w.wrote = true
	return w.ResponseWriter.Write(p)
}

func (w *writeTracker) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

type flushWriter struct {
	w  http.ResponseWriter
	rc *http.ResponseController
}

func newFlushWriter(w http.ResponseWriter) flushWriter {
	return flushWriter{w: w, rc: http.NewResponseController(w)}
}

func (w flushWriter) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	_ = w.rc.Flush()
	return n, err
}

// firstReadReader records when the first upstream response body byte arrives.
// It measures TTFB independently of the streaming first-token signal.
type firstReadReader struct {
	r     io.Reader
	mu    sync.Mutex
	first time.Time
	size  int64
}

func (f *firstReadReader) Read(p []byte) (int, error) {
	n, err := f.r.Read(p)
	if n > 0 {
		f.mu.Lock()
		f.size += int64(n)
		if f.first.IsZero() {
			f.first = time.Now()
		}
		f.mu.Unlock()
	}
	return n, err
}

func (f *firstReadReader) snapshot() (time.Time, int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.first, f.size
}

// Close lets pumpStream cancel and join an in-flight read when a downstream
// keepalive write fails. The wrapped upstream body is an io.ReadCloser.
func (f *firstReadReader) Close() error {
	if closer, ok := f.r.(io.Closer); ok {
		return closer.Close()
	}
	return nil
}

func hopByHop(h http.Header) map[string]bool {
	skip := make(map[string]bool, len(hopHeaders)+8)
	for k := range hopHeaders {
		skip[k] = true
	}
	for _, f := range h.Values("Connection") {
		for _, tok := range strings.Split(f, ",") {
			if name := http.CanonicalHeaderKey(strings.TrimSpace(tok)); name != "" {
				skip[name] = true
			}
		}
	}
	return skip
}

func copyRequestHeaders(dst, src http.Header) {
	skip := hopByHop(src)
	skip["Authorization"] = true
	skip["X-Api-Key"] = true
	skip["Api-Key"] = true
	// Never leak client cookies (e.g. nanollm_admin) to third-party upstreams.
	skip["Cookie"] = true
	skip["Host"] = true
	skip["Content-Length"] = true
	skip["Accept-Encoding"] = true
	for k, vs := range src {
		if skip[http.CanonicalHeaderKey(k)] {
			continue
		}
		dst[k] = append([]string(nil), vs...)
	}
}

func copyResponseHeaders(dst, src http.Header) {
	skip := hopByHop(src)
	// Do not let an upstream plant cookies on this proxy's origin.
	skip["Set-Cookie"] = true
	for k, vs := range src {
		if skip[http.CanonicalHeaderKey(k)] {
			continue
		}
		dst[k] = append([]string(nil), vs...)
	}
}

func isSSE(contentType string) bool {
	return strings.Contains(strings.ToLower(contentType), "text/event-stream")
}

// isNDJSON reports an Ollama-style newline-delimited JSON stream
// (application/x-ndjson). It is checked after responseIsSSE: the "json"
// substring would otherwise never classify it as SSE anyway.
func isNDJSON(contentType string) bool {
	return strings.Contains(strings.ToLower(contentType), "x-ndjson")
}

// responseIsSSE reports whether the upstream body should be copied as SSE
// (keepalive comments, line-scanned usage, raw transcript archive).
// stream=true JSON errors must stay JSON: comments would corrupt them.
func responseIsSSE(stream bool, contentType string) bool {
	if isSSE(contentType) {
		return true
	}
	if !stream {
		return false
	}
	ct := strings.ToLower(contentType)
	return !strings.Contains(ct, "json")
}

func isCompressedEncoding(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return v != "" && v != "identity"
}

const errCanceled = "canceled"

func copyErrText(err error) string {
	if err == nil {
		return ""
	}
	if isClientDisconnect(err) {
		return errCanceled
	}
	return err.Error()
}

func isClientDisconnect(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, net.ErrClosed) || errors.Is(err, io.ErrClosedPipe) {
		return true
	}
	var op *net.OpError
	if errors.As(err, &op) {
		if errors.Is(op.Err, syscall.EPIPE) || errors.Is(op.Err, syscall.ECONNRESET) {
			return true
		}
	}
	s := err.Error()
	return strings.Contains(s, "broken pipe") || strings.Contains(s, "connection reset by peer") || strings.Contains(s, "use of closed network connection")
}

func statusFromErr(err error) int {
	var ne net.Error
	if (errors.As(err, &ne) && ne.Timeout()) || errors.Is(err, context.DeadlineExceeded) {
		return http.StatusGatewayTimeout
	}
	return http.StatusBadGateway
}
