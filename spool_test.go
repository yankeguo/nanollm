package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWriteJSONStringMatchesMarshal(t *testing.T) {
	raw := []byte("data: \"quote\" \\ slash <tag>&\n\t\x00 世界 \u2028")
	raw = append(raw, 0xff, 0xfe)
	expected, err := json.Marshal(string(raw))
	require.NoError(t, err)
	for _, chunk := range []int{1, 2, 3, 7, 64} {
		var out bytes.Buffer
		_, err := writeJSONString(&out, &testChunkReader{data: raw, size: chunk})
		require.NoError(t, err)
		require.Equal(t, expected, out.Bytes(), "chunk reader size %d", chunk)
	}
}

type testChunkReader struct {
	data []byte
	size int
}

func (r *testChunkReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	if len(p) > r.size {
		p = p[:r.size]
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

func useTestSpoolDir(t *testing.T) string {
	t.Helper()
	previous := spoolTempDir
	spoolTempDir = t.TempDir()
	t.Cleanup(func() { spoolTempDir = previous })
	return spoolTempDir
}

func TestCallLogSpoolRoundTripAndCleanup(t *testing.T) {
	dir := useTestSpoolDir(t)
	spool := newCallLogSpool(4)
	_, err := spool.Write([]byte("abcd"))
	require.NoError(t, err)
	_, err = spool.Write([]byte("ef"))
	require.NoError(t, err)
	require.NotEmpty(t, spool.path)
	require.Equal(t, dir, filepath.Dir(spool.path))
	require.Equal(t, int64(6), spool.size)
	require.Nil(t, spool.Bytes())
	spool.finish()
	raw, err := os.ReadFile(spool.path)
	require.NoError(t, err)
	require.Equal(t, []byte("abcdef"), raw)
	path := spool.path
	spool.remove()
	_, err = os.Stat(path)
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestSpoolS3ReaderUsesDedicatedDirectory(t *testing.T) {
	dir := useTestSpoolDir(t)
	file, size, err := spoolS3Reader(strings.NewReader("streamed body"))
	require.NoError(t, err)
	require.Equal(t, int64(len("streamed body")), size)
	require.Equal(t, dir, filepath.Dir(file.Name()))
	require.NoError(t, file.Close())
	removeSpoolFile(file.Name())
}

func TestCleanupSpoolDirectoryBestEffort(t *testing.T) {
	dir := useTestSpoolDir(t)
	stale := filepath.Join(dir, "nanollm-call-log-stale.json")
	require.NoError(t, os.WriteFile(stale, []byte("stale"), 0o600))
	blocked := filepath.Join(dir, "non-empty-directory")
	require.NoError(t, os.Mkdir(blocked, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(blocked, "entry"), []byte("x"), 0o600))
	outside := filepath.Join(t.TempDir(), "unrelated.tmp")
	require.NoError(t, os.WriteFile(outside, []byte("keep"), 0o600))

	var logs bytes.Buffer
	previousLogWriter := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previousLogWriter) })
	cleanupSpoolDirectory()

	_, err := os.Stat(stale)
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = os.Stat(outside)
	require.NoError(t, err, "startup cleanup must not scan the parent temp directory")
	require.Contains(t, logs.String(), "spool cleanup remove")
	require.Contains(t, logs.String(), blocked)
}

func TestCallLogSpoolRemoveLogsFailure(t *testing.T) {
	blocked := filepath.Join(useTestSpoolDir(t), "non-empty-directory")
	require.NoError(t, os.Mkdir(blocked, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(blocked, "entry"), []byte("x"), 0o600))
	var logs bytes.Buffer
	previousLogWriter := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previousLogWriter) })

	spool := &callLogSpool{path: blocked}
	spool.remove()
	require.Contains(t, logs.String(), "spool remove")
	require.Contains(t, logs.String(), blocked)
}

func TestCallLogSpoolReleaseLeavesWorkerOwnership(t *testing.T) {
	useTestSpoolDir(t)
	spool := newCallLogSpool(0)
	_, err := spool.Write([]byte("worker owned"))
	require.NoError(t, err)
	path := spool.path
	require.NotEmpty(t, path)
	spool.release()
	require.Empty(t, spool.path)
	spool.remove()
	_, err = os.Stat(path)
	require.NoError(t, err, "the request side must not remove a released worker-owned file")
	removeArchivedResponseFile(path)
	_, err = os.Stat(path)
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestPutResponseFileStreamsSSEAsJSONString(t *testing.T) {
	db := openCallLoggerTestDB(t)
	store := newFakeCallDetailStore()
	logger := newGormCallLogger(db, store)
	raw := []byte("data: {\"text\":\"<hello>& \\\"world\\\"\"}\n\ndata: [DONE]\n\n")
	file, err := os.CreateTemp(t.TempDir(), "response-*.json")
	require.NoError(t, err)
	_, err = file.Write(raw)
	require.NoError(t, err)
	require.NoError(t, file.Close())
	call := LLMCallIndex{ID: "01J4ZQ7K6N4W8F3R2T5Y8M9P0A", S3Prefix: "calls/test"}
	rec := CallRecord{ResponseMode: responseModeSSE, ResponseFile: file.Name(), ResponseSize: int64(len(raw))}
	require.NoError(t, logger.putResponseFile(t.Context(), call.S3Prefix+"/response.json", rec))
	expected, err := json.Marshal(string(raw))
	require.NoError(t, err)
	require.Equal(t, expected, store.objects[call.S3Prefix+"/response.json"])
}

func TestProxySSEResponseBytesUseRawUpstreamTranscript(t *testing.T) {
	raw := "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"b\"}}]}\n\n" +
		"data: [DONE]\n\n"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, raw)
	}))
	defer upstream.Close()
	logger := &memoryCallLogger{}
	cfg := cfgFast(Provider{Name: "primary", OpenAICompletions: ep(upstream.URL)})
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", strings.NewReader(`{"model":"fast","stream":true}`))
	req.Header.Set("Authorization", "Bearer "+testAPIKey)
	rec := httptest.NewRecorder()
	NewServer(cfg, logger, nil, nil).Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Len(t, logger.calls, 1)
	call := logger.calls[0]
	require.Equal(t, int64(len(raw)), call.ResponseSize)
	var archived string
	require.NoError(t, json.Unmarshal(call.ResponseJSON, &archived))
	require.Less(t, len(archived), len(raw), "logging-only coalescing must not reduce the raw byte count")
}

func TestProxyLargeJSONResponseSpoolsWithoutTruncation(t *testing.T) {
	useTestSpoolDir(t)
	largeText := bytes.Repeat([]byte("x"), maxInlineDetailBytes+1024)
	response := make([]byte, 0, len(largeText)+96)
	response = append(response, `{"data":"`...)
	response = append(response, largeText...)
	response = append(response, `","usage":{"prompt_tokens":11,"completion_tokens":2}}`...)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(response)
	}))
	defer upstream.Close()
	db := openCallLoggerTestDB(t)
	store := newFakeCallDetailStore()
	logger := newGormCallLogger(db, store)
	cfg := cfgFast(Provider{Name: "primary", OpenAICompletions: ep(upstream.URL)})
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", strings.NewReader(`{"model":"fast"}`))
	req.Header.Set("Authorization", "Bearer "+testAPIKey)
	rec := httptest.NewRecorder()
	NewServer(cfg, logger, db, store).Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, response, rec.Body.Bytes())
	var call LLMCallIndex
	require.NoError(t, db.First(&call).Error)
	require.Equal(t, int64(len(response)), call.ResponseBytes)
	require.Equal(t, int64(11), call.InputTokens)
	require.Equal(t, int64(2), call.OutputTokens)
	require.False(t, call.S3Missing)
	require.Equal(t, response, store.objects[call.S3Prefix+"/response.json"])
}
