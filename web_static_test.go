package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStaticHandlerRejectsDirectoriesAndDoesNotCache404(t *testing.T) {
	h := staticHandler()
	for _, target := range []string{"/static/", "/static/missing/", "/static/not-built.js"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		require.Equal(t, http.StatusNotFound, rec.Code, target)
		require.NotContains(t, rec.Header().Get("Cache-Control"), "immutable", target)
	}
}

func TestStaticHandlerCachesOnlyHashedRegularAssets(t *testing.T) {
	require.True(t, hashedStaticAsset("login-A1B2C3D4.js"))
	require.True(t, hashedStaticAsset("main-A1B2C3D4.css"))
	for _, name := range []string{"login.js", "login-short.js", "login-A1B2C3D4.txt", "login-A1B2C3D?.js"} {
		require.False(t, hashedStaticAsset(name), name)
	}

	asset := jsAsset("login")
	if matchAsset(staticFiles, "login", "js") == "" {
		t.Skip("web/dist has no hashed login JS asset; run `cd web && bun run build` before go test")
	}
	rec := httptest.NewRecorder()
	staticHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, asset, nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "public, max-age=31536000, immutable", rec.Header().Get("Cache-Control"))

	rec = httptest.NewRecorder()
	staticHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/static/.gitkeep", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.NotContains(t, strings.ToLower(rec.Header().Get("Cache-Control")), "immutable")
}
