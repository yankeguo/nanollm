package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const testAdminCallID = "01J4ZQ7K6N4W8F3R2T5Y8M9P0A"

func newAdminDetailTestServer(t *testing.T, proxy bool) (*Server, *fakeCallDetailStore, LLMCallIndex, []byte, []byte) {
	t.Helper()
	db := openCallLoggerTestDB(t)
	store := newFakeCallDetailStore()
	call := LLMCallIndex{
		ID: testAdminCallID, CreatedAt: time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC),
		Model: "fast", Provider: "primary", ProviderModel: "upstream", APIKeyName: "alice",
		S3Prefix: "calls/2026/08/20/" + testAdminCallID, FileCount: 1,
	}
	requestBody := bytes.Repeat([]byte("LARGE-REQUEST-MARKER"), 16<<10)
	responseBody := bytes.Repeat([]byte("LARGE-RESPONSE-MARKER"), 12<<10)
	call.RequestBytes = int64(len(requestBody))
	call.ResponseBytes = int64(len(responseBody))
	require.NoError(t, db.Create(&call).Error)
	sha := strings.Repeat("a", 64)
	rawMeta, err := json.Marshal(callMeta{Files: []storedCallFile{{
		SHA256: sha, Name: "attachment.png", MimeType: "image/png", Size: 70, FileKey: "files/" + sha,
	}}})
	require.NoError(t, err)
	store.objects[call.S3Prefix+"/meta.json"] = rawMeta
	store.objects[call.S3Prefix+"/request.txt"] = requestBody
	store.objects[call.S3Prefix+"/response.txt"] = responseBody
	cfg := adminTestCfg()
	cfg.S3.DetailProxy = proxy
	return NewServer(cfg, nil, db, store), store, call, requestBody, responseBody
}

func detailRequest(accept string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/calls/"+testAdminCallID+"?model=fast&page=2", nil)
	req.SetPathValue("id", testAdminCallID)
	req.Header.Set("Accept", accept)
	return req
}

func assertOnlyMetaRead(t *testing.T, store *fakeCallDetailStore, call LLMCallIndex) {
	t.Helper()
	store.mu.Lock()
	defer store.mu.Unlock()
	require.Equal(t, []string{call.S3Prefix + "/meta.json"}, store.getKeys)
}

func TestAdminDetailJSONHasOnlyMetadataAndURLs(t *testing.T) {
	s, store, call, requestBody, responseBody := newAdminDetailTestServer(t, false)
	rec := httptest.NewRecorder()
	s.handleAdminCall(rec, detailRequest("application/json"))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	t.Logf("detail JSON metadata response: %d bytes", rec.Body.Len())
	require.Less(t, rec.Body.Len(), 8<<10)
	require.NotContains(t, rec.Body.String(), "LARGE-REQUEST-MARKER")
	require.NotContains(t, rec.Body.String(), "LARGE-RESPONSE-MARKER")
	assertOnlyMetaRead(t, store, call)
	store.mu.Lock()
	require.Equal(t, []string{call.S3Prefix + "/request.txt", call.S3Prefix + "/response.txt"}, store.detailKeys)
	store.mu.Unlock()
	var page adminPageData
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &page))
	require.Equal(t, "detail", page.Page)
	require.NotNil(t, page.Detail)
	detail := page.Detail
	require.Equal(t, call.ID, detail.Call.ID)
	require.Equal(t, int64(len(requestBody)), detail.Call.RequestBytes)
	require.Equal(t, int64(len(responseBody)), detail.Call.ResponseBytes)
	require.Equal(t, "/calls?model=fast&page=2", detail.BackURL)
	require.True(t, detail.Direct)
	require.Equal(t, "https://public.example.com", detail.PublicOrigin)
	require.Contains(t, detail.RequestURL, "/request.txt")
	require.Contains(t, detail.ResponseURL, "/response.txt")
	require.Len(t, detail.Files, 1)
	require.Equal(t, "image/png", detail.Files[0].MimeType)
	require.Equal(t, "image", detail.Files[0].Kind)
	require.NotContains(t, rec.Body.String(), "request_pretty")
}

func TestAdminDetailHTMLHasInertJSONButNoBodies(t *testing.T) {
	s, store, call, _, _ := newAdminDetailTestServer(t, false)
	rec := httptest.NewRecorder()
	s.handleAdminCall(rec, detailRequest("text/html"))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	t.Logf("detail HTML metadata response: %d bytes", rec.Body.Len())
	require.Less(t, rec.Body.Len(), 8<<10)
	require.Contains(t, rec.Body.String(), `data-page="detail"`)
	require.Contains(t, rec.Body.String(), `id="nanollm-data"`)
	require.NotContains(t, rec.Body.String(), "LARGE-REQUEST-MARKER")
	require.NotContains(t, rec.Body.String(), "LARGE-RESPONSE-MARKER")
	page := decodeAdminInitialJSON(t, rec.Body.String())
	require.Equal(t, "detail", page.Page)
	require.Contains(t, page.Detail.RequestURL, "/request.txt")
	assertOnlyMetaRead(t, store, call)
}

type endlessTestReader struct{}

func (endlessTestReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	return len(p), nil
}

func addAdminTestCookie(req *http.Request, cfg *Config) {
	req.AddCookie(&http.Cookie{
		Name:  adminCookieName,
		Value: signAdminCookie(newAdminSigningKey(cfg.Admin.SecretKey), cfg.Admin.Username, time.Now().Add(time.Hour)),
	})
}

func TestAdminDetailProxyDisabledEnabledAndStreaming(t *testing.T) {
	s, store, call, _, responseBody := newAdminDetailTestServer(t, false)
	handler := s.Handler()

	req := httptest.NewRequest(http.MethodGet, "/calls/"+call.ID+"/request", nil)
	addAdminTestCookie(req, s.Config)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code)
	store.mu.Lock()
	require.Empty(t, store.getKeys)
	store.mu.Unlock()

	s.Config.S3.DetailProxy = true
	rec = httptest.NewRecorder()
	s.handleAdminCall(rec, detailRequest("application/json"))
	require.Equal(t, http.StatusOK, rec.Code)
	var page adminPageData
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &page))
	require.False(t, page.Detail.Direct)
	require.Equal(t, "/calls/"+call.ID+"/request", page.Detail.RequestURL)
	require.Equal(t, "/calls/"+call.ID+"/response", page.Detail.ResponseURL)
	assertOnlyMetaRead(t, store, call)
	store.mu.Lock()
	require.Empty(t, store.detailKeys)
	store.getKeys = nil
	store.mu.Unlock()

	store.getHook = func(key string) (io.ReadCloser, bool) {
		if key != call.S3Prefix+"/request.txt" {
			return nil, false
		}
		return io.NopCloser(io.LimitReader(endlessTestReader{}, maxRequestBody+123)), true
	}
	proxy := httptest.NewServer(handler)
	defer proxy.Close()
	req, err := http.NewRequest(http.MethodGet, proxy.URL+"/calls/"+call.ID+"/request", nil)
	require.NoError(t, err)
	addAdminTestCookie(req, s.Config)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, "text/plain; charset=utf-8", resp.Header.Get("Content-Type"))
	n, err := io.Copy(io.Discard, resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, int64(maxRequestBody+123), n)

	req, err = http.NewRequest(http.MethodGet, proxy.URL+"/calls/"+call.ID+"/response", nil)
	require.NoError(t, err)
	addAdminTestCookie(req, s.Config)
	resp, err = http.DefaultClient.Do(req)
	require.NoError(t, err)
	gotResponse, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, "text/plain; charset=utf-8", resp.Header.Get("Content-Type"))
	require.Equal(t, responseBody, gotResponse)

	store.mu.Lock()
	store.getKeys = nil
	store.mu.Unlock()
	req, err = http.NewRequest(http.MethodGet, proxy.URL+"/calls/"+call.ID+"/response", nil)
	require.NoError(t, err)
	noRedirect := &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err = noRedirect.Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusFound, resp.StatusCode)
	store.mu.Lock()
	require.Empty(t, store.getKeys)
	store.mu.Unlock()
}

func TestAdminDetailDoesNotReadLegacyJSONObjects(t *testing.T) {
	s, store, call, requestBody, responseBody := newAdminDetailTestServer(t, true)
	store.objects[call.S3Prefix+"/request.json"] = requestBody
	store.objects[call.S3Prefix+"/response.json"] = responseBody
	delete(store.objects, call.S3Prefix+"/request.txt")
	delete(store.objects, call.S3Prefix+"/response.txt")

	req := httptest.NewRequest(http.MethodGet, "/calls/"+call.ID+"/response", nil)
	req.SetPathValue("id", call.ID)
	rec := httptest.NewRecorder()
	s.handleAdminDetailProxy(rec, req, "response")
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.Contains(t, rec.Body.String(), "s3_missing")
	store.mu.Lock()
	require.Equal(t, []string{call.S3Prefix + "/response.txt"}, store.getKeys)
	store.mu.Unlock()
}

func TestAdminDetailUsesManifestInsteadOfS3MissingAsCommitMark(t *testing.T) {
	s, store, call, _, _ := newAdminDetailTestServer(t, false)

	// A lost error response/UPDATE may leave the advisory flag true even when
	// the complete manifest exists; the committed manifest remains readable.
	require.NoError(t, s.DB.Model(&LLMCallIndex{}).Where("id = ?", call.ID).UpdateColumn("s3_missing", true).Error)
	rec := httptest.NewRecorder()
	s.handleAdminCall(rec, detailRequest("application/json"))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// A kill before meta.json/the flag UPDATE can produce the opposite shape.
	// Missing meta is still 404 even though s3_missing is false.
	store.mu.Lock()
	delete(store.objects, call.S3Prefix+"/meta.json")
	store.mu.Unlock()
	require.NoError(t, s.DB.Model(&LLMCallIndex{}).Where("id = ?", call.ID).UpdateColumn("s3_missing", false).Error)
	rec = httptest.NewRecorder()
	s.handleAdminCall(rec, detailRequest("application/json"))
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.Contains(t, rec.Body.String(), "s3_missing")
}

func TestAdminCSPIncludesPublicOriginOnlyAfterAuthentication(t *testing.T) {
	s, _, _, _, _ := newAdminDetailTestServer(t, false)
	handler := s.Handler()
	req := httptest.NewRequest(http.MethodGet, "/login", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	csp := rec.Header().Get("Content-Security-Policy")
	require.NotContains(t, csp, "public.example.com")
	require.Contains(t, csp, "connect-src 'self'")

	req = httptest.NewRequest(http.MethodGet, "/usage", nil)
	addAdminTestCookie(req, s.Config)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	csp = rec.Header().Get("Content-Security-Policy")
	require.Contains(t, csp, "connect-src 'self' https://public.example.com")
	require.Contains(t, csp, "img-src 'self' data: https://public.example.com")
	require.Contains(t, csp, "media-src 'self' https://public.example.com")
}
