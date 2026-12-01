package main

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func decodeAdminInitialJSON(t *testing.T, body string) adminPageData {
	t.Helper()
	const open = `<script type="application/json" id="nanollm-data">`
	start := strings.Index(body, open)
	require.GreaterOrEqual(t, start, 0)
	start += len(open)
	end := strings.Index(body[start:], "</script>")
	require.GreaterOrEqual(t, end, 0)
	var page adminPageData
	require.NoError(t, json.Unmarshal([]byte(body[start:start+end]), &page))
	return page
}

func TestAdminHTMLShellContainsSafeInitialJSON(t *testing.T) {
	page := newAdminPageData("login", "nanollm admin — sign in", "", adminFilter{})
	page.LoginError = `</script><script>alert("x")</script>&`
	req := httptest.NewRequest(http.MethodGet, "/login", nil)
	rec := httptest.NewRecorder()
	NewServer(adminTestCfg(), nil, nil).renderAdmin(rec, req, page)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Header().Get("Content-Type"), "text/html")
	require.Contains(t, rec.Body.String(), `data-page="login"`)
	require.NotContains(t, rec.Body.String(), `</script><script>`)
	require.Contains(t, rec.Body.String(), `\u003c/script\u003e`)
	got := decodeAdminInitialJSON(t, rec.Body.String())
	require.Equal(t, page.LoginError, got.LoginError)
}

func TestAdminUsageJSONContract(t *testing.T) {
	f := parseAdminFilter(nil, time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC), "usage")
	filter := makeAdminFilterData(f, "usage", filterOptions{})
	page := newAdminPageData("usage", "nanollm admin — usage", "usage", f)
	page.Filter = &filter
	page.Totals = &usageTotals{Calls: 3, Input: 4, Output: 5, FirstToken: 123.5}
	page.Chart = &usageChart{Labels: []string{}, Calls: []int64{}, Input: []int64{}, Output: []int64{}, Cache: []int64{}, Uncached: []int64{}, FirstToken: []float64{}, OutputSpeed: []float64{}}
	req := httptest.NewRequest(http.MethodGet, "/usage", nil)
	req.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()
	NewServer(adminTestCfg(), nil, nil).renderAdmin(rec, req, page)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	require.Contains(t, rec.Body.String(), `"range_options"`)
	require.Contains(t, rec.Body.String(), `"tz_explicit"`)
	require.NotContains(t, rec.Body.String(), "RangeOpts")
	var got adminPageData
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.Equal(t, "usage", got.Page)
	require.Equal(t, "/usage", got.Filter.Action)
	require.NotNil(t, got.Filter.ModelOptions)
	require.Equal(t, int64(3), got.Totals.Calls)
	require.Equal(t, 123.5, got.Totals.FirstToken)
	require.Contains(t, rec.Body.String(), `"first_token":123.5`)
}

func TestAdminCallsJSONIncludesCursorAwareDetailURLs(t *testing.T) {
	db := openCallLoggerTestDB(t)
	for i := range 51 {
		call := LLMCallIndex{
			ID: testAdminCallULID(i), CreatedAt: time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC),
			Model: "fast", Provider: "primary", APIKeyName: "alice", S3Prefix: "calls/test",
		}
		require.NoError(t, db.Create(&call).Error)
	}
	server := NewServer(adminTestCfg(), nil, db)
	get := func(target string) adminPageData {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Accept", "application/json")
		rec := httptest.NewRecorder()
		server.handleAdminCalls(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var page adminPageData
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &page))
		return page
	}
	first := get("/calls?model=fast&range=all")
	require.Len(t, first.Calls.Rows, adminPageSize)
	require.NotEmpty(t, first.Calls.Next)
	filter := adminFilter{Range: "all", Model: "fast"}
	second := get(callsCursorURL(filter, first.Calls.Rows[len(first.Calls.Rows)-1].ID, ""))
	require.Len(t, second.Calls.Rows, 1)
	require.Equal(t, testAdminCallULID(0), second.Calls.Rows[0].ID)
	require.Equal(t, "/calls/"+testAdminCallULID(0)+"?before="+testAdminCallULID(1)+"&model=fast&range=all", second.Calls.Rows[0].DetailURL)
	require.True(t, second.Calls.Rows[0].HasDetail)
	require.Equal(t, "/calls?after="+testAdminCallULID(0)+"&model=fast&range=all", second.Calls.Prev)
}

func TestAdminCallsHTMLContainsNumericPaginationData(t *testing.T) {
	db := openCallLoggerTestDB(t)
	req := httptest.NewRequest(http.MethodGet, "/calls", nil)
	rec := httptest.NewRecorder()
	NewServer(adminTestCfg(), nil, db).handleAdminCalls(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	page := decodeAdminInitialJSON(t, rec.Body.String())
	require.NotNil(t, page.Calls)
	require.NotNil(t, page.Calls.Rows)
	const open = `<script type="application/json" id="nanollm-data">`
	start := strings.Index(rec.Body.String(), open)
	require.GreaterOrEqual(t, start, 0)
	start += len(open)
	end := strings.Index(rec.Body.String()[start:], "</script>")
	require.GreaterOrEqual(t, end, 0)
	var shape struct {
		Calls map[string]json.RawMessage `json:"calls"`
	}
	require.NoError(t, json.Unmarshal([]byte(rec.Body.String()[start:start+end]), &shape))
	for _, field := range []string{"total", "page", "total_pages", "page_size", "max_offset", "base_url"} {
		require.Contains(t, shape.Calls, field)
	}
	require.NotContains(t, shape.Calls, "pages")
}

func TestAdminEntryAssetsResolveEmbeddedBuild(t *testing.T) {
	files := []string{
		"calls-callsHash.js", "usage-usageHash.js", "detail-detailHash.js",
		"login-loginHash.js", "main-mainHash.css",
	}
	entries := []string{"calls", "usage", "detail", "login"}
	for _, entry := range entries {
		if matchAsset(staticFiles, entry, "js") == "" {
			t.Skipf("web/dist has no hashed %s JS asset; run `cd web && bun run build` before go test", entry)
		}
	}
	if matchAsset(staticFiles, "main", "css") == "" {
		t.Skip("web/dist has no hashed main CSS asset; run `cd web && bun run build` before go test")
	}
	for _, entry := range entries {
		expected := entry + "-" + entry + "Hash.js"
		require.Equal(t, expected, matchAsset(files, entry, "js"))
		asset := jsAsset(entry)
		require.Equal(t, "/static/"+matchAsset(staticFiles, entry, "js"), asset)
		require.NotEqual(t, "/static/"+entry+".js", asset, "current hashed build must be embedded")
		raw, err := fs.ReadFile(staticDir(), strings.TrimPrefix(asset, "/static/"))
		require.NoError(t, err, entry)
		require.NotEmpty(t, raw, entry)
	}
	require.Equal(t, "main-mainHash.css", matchAsset(files, "main", "css"))
	stylesheet := cssAsset("main")
	require.Equal(t, "/static/"+matchAsset(staticFiles, "main", "css"), stylesheet)
	require.NotEqual(t, "/static/main.css", stylesheet, "current hashed build must be embedded")
	raw, err := fs.ReadFile(staticDir(), strings.TrimPrefix(stylesheet, "/static/"))
	require.NoError(t, err)
	require.NotEmpty(t, raw)
}
