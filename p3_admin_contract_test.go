package main

import (
	"bytes"
	"crypto/tls"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestP3AdminCorruptMetadataIsNotStorageFailure(t *testing.T) {
	s, store, call, _, _ := newAdminDetailTestServer(t, false)
	const corruptContent = "TRUNCATED-METADATA-CONTENT"
	store.objects[call.S3Prefix+"/meta.json"] = []byte(`{"files":[` + corruptContent)

	var logs bytes.Buffer
	oldLogWriter := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(oldLogWriter)

	for _, accept := range []string{"text/html", "application/json"} {
		req := httptest.NewRequest(http.MethodGet, "/calls/"+call.ID, nil)
		req.Header.Set("Accept", accept)
		addAdminTestCookie(req, s.Config)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)

		require.Equal(t, http.StatusInternalServerError, rec.Code, accept)
		require.NotContains(t, rec.Body.String(), corruptContent, accept)
		require.NotContains(t, rec.Body.String(), "object storage unavailable", accept)
		if accept == "application/json" {
			require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
			require.JSONEq(t, `{"error":"invalid metadata"}`, rec.Body.String())
		} else {
			require.Equal(t, "invalid metadata\n", rec.Body.String())
		}
	}
	require.Contains(t, logs.String(), "invalid/corrupt metadata")
	require.Contains(t, logs.String(), call.S3Prefix+"/meta.json")
	require.NotContains(t, logs.String(), corruptContent)
}

func TestP3AdminConditionalHSTS(t *testing.T) {
	h := NewServer(adminTestCfg(), nil, nil).Handler()
	tests := []struct {
		name string
		host string
		tls  bool
		xfp  []string
		want string
	}{
		{name: "direct TLS", host: "admin.example.com", tls: true, want: "max-age=31536000"},
		{name: "forwarded HTTPS", host: "admin.example.com", xfp: []string{"https"}, want: "max-age=31536000"},
		{name: "forwarded HTTPS case insensitive", host: "admin.example.com", xfp: []string{"HTTPS"}, want: "max-age=31536000"},
		{name: "plain HTTP", host: "admin.example.com"},
		{name: "ambiguous forwarded proto", host: "admin.example.com", xfp: []string{"https, http"}},
		{name: "duplicate forwarded proto headers", host: "admin.example.com", xfp: []string{"https", "http"}},
		{name: "localhost TLS", host: "localhost:8443", tls: true},
		{name: "localhost subdomain", host: "admin.localhost", xfp: []string{"https"}},
		{name: "IPv4 loopback", host: "127.0.0.1:8443", tls: true},
		{name: "IPv6 loopback", host: "[::1]:8443", xfp: []string{"https"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://"+tc.host+"/login", nil)
			if tc.tls {
				req.TLS = &tls.ConnectionState{}
			}
			for _, v := range tc.xfp {
				req.Header.Add("X-Forwarded-Proto", v)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			require.Equal(t, http.StatusOK, rec.Code)
			require.Equal(t, tc.want, rec.Header().Get("Strict-Transport-Security"))
			require.NotContains(t, rec.Header().Get("Strict-Transport-Security"), "includeSubDomains")
			require.NotContains(t, rec.Header().Get("Strict-Transport-Security"), "preload")
		})
	}
}

func TestP3AdminDetailProxyHEADShortCircuitsAfterAuth(t *testing.T) {
	s, store, call, _, _ := newAdminDetailTestServer(t, true)
	store.getErr = errors.New("HEAD must not read object storage")
	h := s.Handler()
	for _, kind := range []string{"request", "response"} {
		req := httptest.NewRequest(http.MethodHead, "/calls/"+call.ID+"/"+kind, nil)
		addAdminTestCookie(req, s.Config)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code, kind)
		require.Equal(t, "text/plain; charset=utf-8", rec.Header().Get("Content-Type"), kind)
		require.Empty(t, rec.Body.String(), kind)
		store.mu.Lock()
		require.Empty(t, store.getKeys, kind)
		store.mu.Unlock()
	}

	req := httptest.NewRequest(http.MethodHead, "/calls/"+call.ID+"/request", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusFound, rec.Code)
	require.Equal(t, "/login", rec.Header().Get("Location"))
	store.mu.Lock()
	require.Empty(t, store.getKeys)
	store.mu.Unlock()
}

func TestP3AdminUnknownAndInvalidULIDUseUnknownCallMarker(t *testing.T) {
	s, store, _, _, _ := newAdminDetailTestServer(t, true)
	for _, id := range []string{"not-a-ulid", "01ARZ3NDEKTSV4RRFFQ69G5FAV"} {
		for _, accept := range []string{"text/html", "application/json"} {
			req := httptest.NewRequest(http.MethodGet, "/calls/"+id, nil)
			req.Header.Set("Accept", accept)
			addAdminTestCookie(req, s.Config)
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, req)

			require.Equal(t, http.StatusNotFound, rec.Code, id)
			require.NotContains(t, rec.Body.String(), "s3_missing", id)
			if accept == "application/json" {
				require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
				require.JSONEq(t, `{"error":"unknown_call"}`, rec.Body.String(), id)
			} else {
				require.Equal(t, "unknown_call\n", rec.Body.String(), id)
			}
		}
	}
	store.mu.Lock()
	require.Empty(t, store.getKeys)
	store.mu.Unlock()
}

func TestP3AdminFailedLoginsHaveOneGlobalDelaySlot(t *testing.T) {
	h := NewServer(adminTestCfg(), nil, nil).Handler()
	const attempts = 6
	start := make(chan struct{})
	type result struct {
		status int
		body   string
	}
	results := make(chan result, attempts+1)
	serveLogin := func(form string, xff string) {
		<-start
		req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Forwarded-For", xff)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		results <- result{status: rec.Code, body: rec.Body.String()}
	}
	for i := 0; i < attempts; i++ {
		go serveLogin("username=admin&password=wrong", "203.0.113."+strconv.Itoa(i+1))
	}
	go serveLogin("username=admin&password=secret", "198.51.100.20")
	close(start)

	unauthorized, throttled, succeeded := 0, 0, 0
	for i := 0; i < attempts+1; i++ {
		result := <-results
		switch result.status {
		case http.StatusUnauthorized:
			unauthorized++
		case http.StatusTooManyRequests:
			throttled++
			require.Contains(t, result.body, "too many failed login attempts")
		case http.StatusFound:
			succeeded++
		default:
			t.Fatalf("unexpected login status %d: %s", result.status, result.body)
		}
	}
	require.Equal(t, 1, unauthorized, "only one failed request may hold the global delay slot")
	require.Equal(t, attempts-1, throttled)
	require.Equal(t, 1, succeeded, "failed-attempt damping must not block valid credentials")
}

func TestP3AdminStorageFailureRemainsBadGateway(t *testing.T) {
	s, store, call, _, _ := newAdminDetailTestServer(t, false)
	const storageDetail = "PRIVATE-STORAGE-DETAIL"
	store.getErr = errors.New(storageDetail)

	var logs bytes.Buffer
	oldLogWriter := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(oldLogWriter)

	req := httptest.NewRequest(http.MethodGet, "/calls/"+call.ID, nil)
	req.Header.Set("Accept", "application/json")
	addAdminTestCookie(req, s.Config)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)

	require.Equal(t, http.StatusBadGateway, rec.Code)
	require.JSONEq(t, `{"error":"object storage unavailable"}`, rec.Body.String())
	require.NotContains(t, rec.Body.String(), storageDetail)
	require.Contains(t, logs.String(), "admin s3 read failed:")
	require.NotContains(t, logs.String(), "invalid/corrupt metadata")
	require.NotContains(t, logs.String(), storageDetail)
}
