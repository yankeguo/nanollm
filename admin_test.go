package main

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func adminTestCfg() *Config {
	cfg := cfgFast(Provider{Name: "x", Model: "x", OpenAICompletions: ep("http://example.invalid")})
	cfg.Admin = AdminConfig{Username: "admin", PasswordScrypt: testAdminSecretScrypt, SecretKey: "test-admin-secret-key"}
	return cfg
}

func TestParseAdminWindow(t *testing.T) {
	now := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		q      string
		rng    string
		bucket string
		dur    time.Duration
	}{
		{"", "7d", "day", 7 * 24 * time.Hour},
		{"range=24h", "24h", "hour", 24 * time.Hour},
		{"range=30d", "30d", "day", 30 * 24 * time.Hour},
		{"range=90d", "90d", "week", 90 * 24 * time.Hour},
		// bucket is derived from the span; the bucket param is ignored
		{"range=7d&bucket=month", "7d", "day", 7 * 24 * time.Hour},
		{"range=nope&bucket=hour", "7d", "day", 7 * 24 * time.Hour},
		{"range=all", "7d", "day", 7 * 24 * time.Hour},
	}
	for _, tc := range tests {
		q, err := url.ParseQuery(tc.q)
		require.NoError(t, err)
		f := parseAdminFilter(q, now, "usage")
		require.Equal(t, tc.rng, f.Range, tc.q)
		require.Equal(t, tc.bucket, f.Bucket, tc.q)
		require.Equal(t, now, f.To)
		require.Equal(t, now.Add(-tc.dur), f.From)
	}
	require.Equal(t, "%Y-%m-%d %H:00", bucketSQLFormat("hour"))
	require.Equal(t, "%Y-%m-%d", bucketSQLFormat("day"))
	require.Equal(t, "%x-W%v", bucketSQLFormat("week"))
}

func TestAdminJWTCookieHMAC(t *testing.T) {
	key := newAdminSigningKey("secret")
	exp := time.Date(2026, 8, 20, 15, 0, 0, 0, time.UTC)
	val := signAdminCookie(key, "admin", exp)
	require.True(t, verifyAdminCookie(key, "admin", val, exp.Add(-time.Minute)))
	require.False(t, verifyAdminCookie(key, "admin", val, exp))
	require.False(t, verifyAdminCookie(key, "admin", val+"x", exp.Add(-time.Minute)))
	require.False(t, verifyAdminCookie(key, "other", val, exp.Add(-time.Minute)))
	require.False(t, verifyAdminCookie(newAdminSigningKey("other"), "admin", val, exp.Add(-time.Minute)))
}

func TestAdminLoginAndGuard(t *testing.T) {
	h := NewServer(adminTestCfg(), nil, nil).Handler()

	req := httptest.NewRequest(http.MethodGet, "/usage", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusFound, rec.Code)
	require.Equal(t, "/login", rec.Header().Get("Location"))

	req = httptest.NewRequest(http.MethodPost, "/login", strings.NewReader("username=admin&password=wrong"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	require.Equal(t, "text/html; charset=utf-8", rec.Result().Header.Get("Content-Type"))
	require.Contains(t, rec.Body.String(), "invalid username or password")
	require.Empty(t, rec.Result().Cookies())

	req = httptest.NewRequest(http.MethodPost, "/login", strings.NewReader("username=admin&password=secret"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusFound, rec.Code)
	require.Equal(t, "/usage", rec.Header().Get("Location"))
	var cookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == adminCookieName {
			cookie = c
		}
	}
	require.NotNil(t, cookie)
	require.True(t, cookie.HttpOnly)
	require.Equal(t, http.SameSiteLaxMode, cookie.SameSite)
	require.Equal(t, "/", cookie.Path)
	require.False(t, cookie.Secure)

	req = httptest.NewRequest(http.MethodGet, "/usage", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)

	req = httptest.NewRequest(http.MethodGet, "/usage", nil)
	req.AddCookie(&http.Cookie{Name: adminCookieName, Value: cookie.Value + "tamper"})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusFound, rec.Code)

	req = httptest.NewRequest(http.MethodPost, "/logout", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusFound, rec.Code)
	require.Equal(t, "/login", rec.Header().Get("Location"))
}

func TestAdminScryptVerificationIsSerialized(t *testing.T) {
	s := NewServer(adminTestCfg(), nil, nil)
	s.adminLoginScryptSlot <- struct{}{}
	locked := true
	defer func() {
		if locked {
			<-s.adminLoginScryptSlot
		}
	}()
	started := make(chan struct{})
	done := make(chan int, 1)
	go func() {
		close(started)
		req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader("username=admin&password=secret"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		done <- rec.Code
	}()
	<-started
	select {
	case code := <-done:
		t.Fatalf("login bypassed the occupied scrypt slot with status %d", code)
	case <-time.After(50 * time.Millisecond):
	}
	<-s.adminLoginScryptSlot
	locked = false
	select {
	case code := <-done:
		require.Equal(t, http.StatusFound, code)
	case <-time.After(2 * time.Second):
		t.Fatal("login did not resume after releasing the scrypt slot")
	}
}

func TestCookieSecureFromForwardedProto(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/login", nil)
	require.False(t, cookieSecure(req))
	req.Header.Set("X-Forwarded-Proto", "https")
	require.True(t, cookieSecure(req))
}

func TestAdminLoginPage(t *testing.T) {
	h := NewServer(adminTestCfg(), nil, nil).Handler()
	req := httptest.NewRequest(http.MethodGet, "/login", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `data-page="login"`)
	require.Contains(t, rec.Body.String(), `id="nanollm-data"`)
	require.Contains(t, rec.Body.String(), `"page":"login"`)
}

func TestAdminLogoutRequiresSessionAndSameOrigin(t *testing.T) {
	cfg := adminTestCfg()
	h := NewServer(cfg, nil, nil).Handler()

	// An unauthenticated POST is an idempotent navigation, not a Set-Cookie
	// endpoint that a cross-site response can use to clear a session.
	req := httptest.NewRequest(http.MethodPost, "/logout", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusFound, rec.Code)
	require.Equal(t, "/login", rec.Header().Get("Location"))
	require.Empty(t, rec.Result().Cookies())

	for _, tc := range []struct {
		name   string
		origin string
		site   string
	}{
		{name: "cross-site origin", origin: "https://attacker.example"},
		{name: "cross-site fetch metadata", site: "cross-site"},
		{name: "same-site is not same-origin", site: "same-site"},
		{name: "scheme mismatch", origin: "https://example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/logout", nil)
			addAdminTestCookie(req, cfg)
			req.Header.Set("Origin", tc.origin)
			req.Header.Set("Sec-Fetch-Site", tc.site)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			require.Equal(t, http.StatusForbidden, rec.Code)
			require.Empty(t, rec.Result().Cookies())
		})
	}

	req = httptest.NewRequest(http.MethodPost, "/logout", nil)
	addAdminTestCookie(req, cfg)
	req.Header.Set("Origin", "http://example.com")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusFound, rec.Code)
	require.Equal(t, "/login", rec.Header().Get("Location"))
	var cookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == adminCookieName {
			cookie = c
		}
	}
	require.NotNil(t, cookie)
	require.True(t, cookie.MaxAge < 0)
}

// TestAdminLogoutSameOrigin pins the precedence between the two browser
// signals. A validated Origin already proves the exact origin that initiated
// the request, so Sec-Fetch-Site must not veto it; otherwise a browser that
// reports "same-site" for a form on the admin host cannot log out (production
// regression: "cross-site logout rejected"). Sec-Fetch-Site stays a strict
// fallback only when Origin is absent (old browsers, non-browser clients).
func TestAdminLogoutSameOrigin(t *testing.T) {
	const host = "llm.wea.vin"
	newRequest := func(origin, site, xfp string, useTLS bool) *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/logout", nil)
		req.Host = host
		if useTLS {
			req.TLS = &tls.ConnectionState{}
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		if xfp != "" {
			req.Header.Set("X-Forwarded-Proto", xfp)
		}
		return req
	}

	for _, tc := range []struct {
		name   string
		origin string
		site   string
		xfp    string
		tls    bool
		want   bool
	}{
		// Regression control: before the fix this returned false, so the
		// production browser could never log out.
		{
			name:   "matching origin wins over same-site fetch metadata",
			origin: "https://" + host, site: "same-site", xfp: "https",
			want: true,
		},
		// A contradictory Fetch Metadata header cannot override a validated
		// Origin: the browser attaches Origin itself for this POST.
		{
			name:   "matching origin wins over cross-site fetch metadata",
			origin: "https://" + host, site: "cross-site", xfp: "https",
			want: true,
		},
		{
			name:   "matching origin with direct TLS",
			origin: "https://" + host, site: "same-site", tls: true,
			want: true,
		},
		{
			name:   "origin host comparison is case-insensitive",
			origin: "https://LLM.WEA.VIN", xfp: "https",
			want: true,
		},
		{
			name:   "non-matching origin rejected despite same-origin fetch metadata",
			origin: "https://evil.example", site: "same-origin", xfp: "https",
			want: false,
		},
		{
			name:   "http origin rejected behind https forwarded proto",
			origin: "http://" + host, xfp: "https",
			want: false,
		},
		{
			name:   "https origin rejected on plain http request",
			origin: "https://" + host,
			want:   false,
		},
		{
			name: "same-site fetch metadata still rejected when origin is absent",
			site: "same-site", xfp: "https",
			want: false,
		},
		{
			name: "cross-site fetch metadata rejected when origin is absent",
			site: "cross-site", xfp: "https",
			want: false,
		},
		{
			name: "same-origin fetch metadata accepted when origin is absent",
			site: "same-origin", xfp: "https",
			want: true,
		},
		{
			name: "none fetch metadata accepted when origin is absent",
			site: "none",
			want: true,
		},
		{
			name: "no browser headers accepted for non-browser clients",
			want: true,
		},
		{
			name:   "origin with path rejected",
			origin: "https://" + host + "/x", xfp: "https",
			want: false,
		},
		{
			name:   "origin with query rejected",
			origin: "https://" + host + "?x=1", xfp: "https",
			want: false,
		},
		{
			name:   "origin with fragment rejected",
			origin: "https://" + host + "#x", xfp: "https",
			want: false,
		},
		{
			name:   "origin with explicit default port rejected by strict host compare",
			origin: "https://" + host + ":443", xfp: "https",
			want: false,
		},
		{
			name:   "origin with userinfo rejected",
			origin: "https://user@" + host, xfp: "https",
			want: false,
		},
		{
			name:   "malformed origin rejected",
			origin: "://", xfp: "https",
			want: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, adminLogoutSameOrigin(newRequest(tc.origin, tc.site, tc.xfp, tc.tls)))
		})
	}
}

// TestAdminLogoutAcceptsSameSiteFetchMetadataWithMatchingOrigin is the
// end-to-end regression for the production 403: a valid session plus a form
// POST whose Origin matches the admin host must clear the cookie even when the
// browser labels the request "same-site".
func TestAdminLogoutAcceptsSameSiteFetchMetadataWithMatchingOrigin(t *testing.T) {
	cfg := adminTestCfg()
	h := NewServer(cfg, nil, nil).Handler()

	req := httptest.NewRequest(http.MethodPost, "/logout", nil)
	req.Host = "llm.wea.vin"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Origin", "https://llm.wea.vin")
	req.Header.Set("Sec-Fetch-Site", "same-site")
	addAdminTestCookie(req, cfg)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	require.Equal(t, http.StatusFound, rec.Code)
	require.Equal(t, "/login", rec.Header().Get("Location"))
	var cleared *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == adminCookieName {
			cleared = c
		}
	}
	require.NotNil(t, cleared, "logout must clear the admin cookie")
	require.True(t, cleared.MaxAge < 0)
	require.True(t, cleared.Secure)
}

func TestAdminExpiredSessionJSONGets401(t *testing.T) {
	h := NewServer(adminTestCfg(), nil, nil).Handler()
	req := httptest.NewRequest(http.MethodGet, "/usage", nil)
	req.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	require.Empty(t, rec.Header().Get("Location"))
	require.JSONEq(t, `{"error":"admin session required"}`, rec.Body.String())
}

func TestAdminPagePathBoundaries(t *testing.T) {
	for _, path := range []string{"/", "/usage", "/calls", "/calls/01J4ZQ7K6N4W8F3R2T5Y8M9P0A", "/files/abc", "/login", "/logout"} {
		require.True(t, isAdminPage(path), path)
	}
	for _, path := range []string{"/usageevil", "/callsx", "/filesevil", "/loginevil", "/logoutx", "/healthz", "/static/main.js"} {
		require.False(t, isAdminPage(path), path)
	}
}

func TestAdminCSPRejectsHostilePublicOrigins(t *testing.T) {
	hostile := []string{
		"https://public.example.com;script-src-elem *",
		"https://public.example.com,script-src-elem *",
		"https://public.example.com/script",
		" https://public.example.com",
		"https://public.example.com\t",
		"https://public.example.com'",
		"https://public.example.com\"",
		`https://public.example.com\script-src-elem *`,
		"javascript:alert(1)",
	}
	for _, origin := range hostile {
		t.Run(origin, func(t *testing.T) {
			h := withSecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			}), origin, func(*http.Request) bool { return true })
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/login", nil))
			csp := rec.Header().Get("Content-Security-Policy")
			require.NotContains(t, csp, "public.example.com")
			require.NotContains(t, csp, "script-src-elem")
			require.Contains(t, csp, "connect-src 'self';")
		})
	}
	require.True(t, validCSPOrigin("https://public.example.com"))
}

func TestAdminSecurityHeaders(t *testing.T) {
	h := NewServer(adminTestCfg(), nil, nil).Handler()
	req := httptest.NewRequest(http.MethodGet, "/login", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	require.Equal(t, "DENY", rec.Header().Get("X-Frame-Options"))
	require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	require.Contains(t, rec.Header().Get("Content-Security-Policy"), "script-src 'self'")
	require.Contains(t, rec.Header().Get("Content-Security-Policy"), "connect-src 'self'")
	require.Contains(t, rec.Header().Get("Content-Security-Policy"), "style-src 'self' 'unsafe-inline'")
	require.Contains(t, rec.Header().Get("Content-Security-Policy"), "media-src 'self'")
}

func TestAdminRootRedirect(t *testing.T) {
	h := NewServer(adminTestCfg(), nil, nil).Handler()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusFound, rec.Code)
	require.Equal(t, "/usage", rec.Header().Get("Location"))
}

func TestParseAdminFilterCustom(t *testing.T) {
	now := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	from := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC)
	q := url.Values{
		"range": []string{"custom"},
		"from":  []string{from.Format(time.RFC3339)},
		"to":    []string{to.Format(time.RFC3339)},
		"model": []string{"fast"},
	}
	f := parseAdminFilter(q, now, "usage")
	require.Equal(t, "custom", f.Range)
	require.Equal(t, "day", f.Bucket) // derived from the 9-day span
	require.True(t, f.Bounded)
	require.True(t, from.Equal(f.From))
	require.True(t, to.Equal(f.To))
	require.Equal(t, "fast", f.Model)

	q.Set("from", to.Format(time.RFC3339))
	q.Set("to", from.Format(time.RFC3339))
	f = parseAdminFilter(q, now, "usage")
	require.Equal(t, "7d", f.Range)
	require.True(t, f.Bounded)
	require.Equal(t, now.Add(-7*24*time.Hour), f.From)
	require.Equal(t, now, f.To)

	q.Set("from", now.Add(-400*24*time.Hour).Format(time.RFC3339))
	q.Set("to", now.Format(time.RFC3339))
	f = parseAdminFilter(q, now, "usage")
	require.Equal(t, "7d", f.Range)

	q.Set("from", "not-a-time")
	q.Set("to", to.Format(time.RFC3339))
	f = parseAdminFilter(q, now, "calls")
	require.Equal(t, "7d", f.Range)
	require.True(t, f.Bounded)

	q = url.Values{"range": []string{"custom"}, "from": []string{"2026-08-01T00:00"}, "to": []string{"2026-08-02T00:00"}}
	f = parseAdminFilter(q, now, "usage")
	require.Equal(t, "custom", f.Range)
	require.Equal(t, time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC), f.From)

	// naive endpoints are interpreted in the selected tz
	q.Set("tz", "Asia/Shanghai")
	f = parseAdminFilter(q, now, "usage")
	require.Equal(t, "Asia/Shanghai", f.TZ)
	require.Equal(t, time.Date(2026, 7, 31, 16, 0, 0, 0, time.UTC), f.From)
	// invalid tz falls back to UTC
	q.Set("tz", "Mars/Olympus")
	f = parseAdminFilter(q, now, "usage")
	require.Empty(t, f.TZ)
	require.Equal(t, time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC), f.From)
}

func TestParseAdminFilterCallsDefault7Days(t *testing.T) {
	now := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	f := parseAdminFilter(url.Values{}, now, "calls")
	require.Equal(t, "7d", f.Range)
	require.True(t, f.Bounded)
	require.Equal(t, now.Add(-7*24*time.Hour), f.From)
	require.Equal(t, now, f.To)

	f = parseAdminFilter(url.Values{"range": []string{"7d"}, "api_key": []string{"alice"}}, now, "calls")
	require.Equal(t, "7d", f.Range)
	require.True(t, f.Bounded)
	require.Equal(t, "alice", f.APIKey)
	require.Equal(t, now.Add(-7*24*time.Hour), f.From)
}

func TestDeriveAdminBucket(t *testing.T) {
	now := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	// presets: 24h → hour, 7d/30d → day, 90d → week
	for rng, bucket := range map[string]string{"24h": "hour", "7d": "day", "30d": "day", "90d": "week"} {
		f := parseAdminFilter(url.Values{"range": []string{rng}}, now, "usage")
		require.Equal(t, bucket, f.Bucket, rng)
	}
	// the bucket param is ignored entirely
	f := parseAdminFilter(url.Values{"range": []string{"90d"}, "bucket": []string{"hour"}}, now, "usage")
	require.Equal(t, "week", f.Bucket)
	// custom spans: ≤48h → hour, ≤62d → day, beyond → week
	custom := func(dur time.Duration) string {
		return parseAdminFilter(url.Values{
			"range": []string{"custom"},
			"from":  []string{now.Add(-dur).Format(time.RFC3339)},
			"to":    []string{now.Format(time.RFC3339)},
		}, now, "usage").Bucket
	}
	require.Equal(t, "hour", custom(36*time.Hour))
	require.Equal(t, "day", custom(60*24*time.Hour))
	require.Equal(t, "week", custom(200*24*time.Hour))
}

func TestAdminFilterRoundTrip(t *testing.T) {
	now := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	from := time.Date(2026, 7, 1, 8, 30, 0, 0, time.UTC)
	to := time.Date(2026, 7, 15, 18, 0, 0, 0, time.UTC)
	orig := adminFilter{
		Range:    "custom",
		From:     from,
		To:       to,
		Bounded:  true,
		TZ:       "Asia/Shanghai",
		Model:    "fast",
		Provider: "openai",
		APIKey:   "alice",
		Outcome:  "error",
	}
	q := orig.values()
	got := parseAdminFilter(q, now, "usage")
	require.Equal(t, orig.Range, got.Range)
	require.Equal(t, "day", got.Bucket) // derived from the 14-day span
	require.Equal(t, orig.TZ, got.TZ)
	require.Equal(t, orig.Model, got.Model)
	require.Equal(t, orig.Provider, got.Provider)
	require.Equal(t, orig.APIKey, got.APIKey)
	require.Equal(t, orig.Outcome, got.Outcome)
	require.True(t, orig.From.Equal(got.From))
	require.True(t, orig.To.Equal(got.To))

	empty := parseAdminFilter(url.Values{}, now, "usage")
	require.Empty(t, empty.values().Encode())
}

func TestAdminFilterCrossLinks(t *testing.T) {
	now := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	f := parseAdminFilter(url.Values{"range": []string{"30d"}, "model": []string{"fast"}, "page": []string{"3"}}, now, "usage")
	usage := f.path("/usage")
	calls := f.path("/calls")
	require.Contains(t, usage, "range=30d")
	require.Contains(t, usage, "model=fast")
	require.NotContains(t, usage, "page=")
	require.Contains(t, calls, "range=30d", "non-default windows remain explicit across both pages")
	require.Contains(t, calls, "model=fast")
	require.NotContains(t, calls, "page=")
	require.NotContains(t, calls, "bucket=")

	fromCalls := parseAdminFilter(url.Values{"model": []string{"fast"}}, now, "calls")
	require.Equal(t, "7d", fromCalls.Range)
	usageFromCalls := fromCalls.forUsage().path("/usage")
	require.Equal(t, "/usage?model=fast", usageFromCalls)

	require.Equal(t, "/calls?model=fast", callsCursorURL(fromCalls, "", ""))
	require.Equal(t, "/calls?before=01J4ZQ7K6N4W8F3R2T5Y8M9P0A&model=fast", callsCursorURL(fromCalls, "01J4ZQ7K6N4W8F3R2T5Y8M9P0A", ""))
	require.Equal(t, "/calls?after=01J4ZQ7K6N4W8F3R2T5Y8M9P0A&model=fast", callsCursorURL(fromCalls, "", "01J4ZQ7K6N4W8F3R2T5Y8M9P0A"))
}

func TestAdminFilterCrossLinkWindowMatrix(t *testing.T) {
	now := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	custom := url.Values{
		"range": []string{"custom"},
		"from":  []string{"2026-08-01T00:00:00Z"},
		"to":    []string{"2026-08-08T00:00:00Z"},
		"tz":    []string{"Asia/Shanghai"},
	}
	customURLs := "from=2026-08-01T00%3A00%3A00Z&range=custom&to=2026-08-08T00%3A00%3A00Z&tz=Asia%2FShanghai"
	tests := []struct {
		name       string
		query      url.Values
		usageURL   string
		callsURL   string
		rangeParam string
	}{
		{name: "default", usageURL: "/usage", callsURL: "/calls"},
		{name: "24h", query: url.Values{"range": []string{"24h"}}, usageURL: "/usage?range=24h", callsURL: "/calls?range=24h", rangeParam: "24h"},
		{name: "7d", query: url.Values{"range": []string{"7d"}}, usageURL: "/usage", callsURL: "/calls"},
		{name: "30d", query: url.Values{"range": []string{"30d"}}, usageURL: "/usage?range=30d", callsURL: "/calls?range=30d", rangeParam: "30d"},
		{name: "90d", query: url.Values{"range": []string{"90d"}}, usageURL: "/usage?range=90d", callsURL: "/calls?range=90d", rangeParam: "90d"},
		{name: "custom", query: custom, usageURL: "/usage?" + customURLs, callsURL: "/calls?" + customURLs, rangeParam: "custom"},
	}
	for _, tc := range tests {
		for _, kind := range []string{"usage", "calls"} {
			t.Run(tc.name+"/"+kind, func(t *testing.T) {
				f := parseAdminFilter(tc.query, now, kind)
				page := newAdminPageData(kind, "title", kind, f)
				require.Equal(t, tc.usageURL, page.UsageURL)
				require.Equal(t, tc.callsURL, page.CallsURL)
				require.Equal(t, tc.rangeParam, makeAdminFilterData(f, kind, filterOptions{}).RangeParam)
			})
		}
	}

	t.Run("all from calls falls back to the shared Usage default", func(t *testing.T) {
		f := parseAdminFilter(url.Values{"range": []string{"all"}}, now, "calls")
		page := newAdminPageData("calls", "title", "calls", f)
		require.Equal(t, "/usage", page.UsageURL)
		require.Equal(t, "/calls?range=all", page.CallsURL)
		require.Equal(t, "all", makeAdminFilterData(f, "calls", filterOptions{}).RangeParam)
	})
	t.Run("all remains invalid for Usage", func(t *testing.T) {
		f := parseAdminFilter(url.Values{"range": []string{"all"}}, now, "usage")
		page := newAdminPageData("usage", "title", "usage", f)
		require.Equal(t, "7d", f.Range)
		require.Equal(t, "/usage", page.UsageURL)
		require.Equal(t, "/calls", page.CallsURL)
		require.Empty(t, makeAdminFilterData(f, "usage", filterOptions{}).RangeParam)
	})
}

func TestOutcomeSQL(t *testing.T) {
	clause, args := outcomeSQL("ok")
	require.Contains(t, clause, "http_status >= ?")
	require.Equal(t, []any{200, 300}, args)
	clause, args = outcomeSQL("canceled")
	require.Equal(t, "error = ?", clause)
	require.Equal(t, []any{errCanceled}, args)
	clause, args = outcomeSQL("no_response")
	require.Contains(t, clause, "http_status = ?")
	require.Contains(t, clause, "error != ?")
	require.Equal(t, []any{0, errCanceled}, args)
	clause, args = outcomeSQL("error")
	require.Contains(t, clause, "http_status != ?")
	require.Contains(t, clause, "error != ?")
	require.Equal(t, []any{0, errCanceled, 200, 300}, args)
	clause, args = outcomeSQL("")
	require.Empty(t, clause)
	require.Nil(t, args)
	require.Equal(t, "", parseOutcome("nope"))
	require.Equal(t, "ok", parseOutcome("ok"))
	require.Equal(t, "ok", parseOutcome(" ok "))

	db := openCallLoggerTestDB(t)
	now := time.Now().UTC()
	rows := []LLMCallIndex{
		{ID: testAdminCallULID(0), CreatedAt: now, Model: "m", Provider: "p", APIKeyName: "k", HTTPStatus: 200},
		{ID: testAdminCallULID(1), CreatedAt: now, Model: "m", Provider: "p", APIKeyName: "k", HTTPStatus: 500},
		{ID: testAdminCallULID(2), CreatedAt: now, Model: "m", Provider: "p", APIKeyName: "k", HTTPStatus: 200, Error: "stream copy failed"},
		{ID: testAdminCallULID(3), CreatedAt: now, Model: "m", Provider: "p", APIKeyName: "k", HTTPStatus: 500, Error: errCanceled},
		{ID: testAdminCallULID(4), CreatedAt: now, Model: "m", Provider: "p", APIKeyName: "k", HTTPStatus: 0, Error: "dial failed"},
		{ID: testAdminCallULID(5), CreatedAt: now, Model: "m", Provider: "p", APIKeyName: "k", HTTPStatus: 0, Error: errCanceled},
	}
	require.NoError(t, db.Create(&rows).Error)
	countOutcome := func(outcome string) []string {
		var ids []string
		clause, args := outcomeSQL(outcome)
		require.NoError(t, db.Model(&LLMCallIndex{}).Where(clause, args...).Order("id ASC").Pluck("id", &ids).Error)
		return ids
	}
	require.Equal(t, []string{testAdminCallULID(0)}, countOutcome("ok"))
	require.Equal(t, []string{testAdminCallULID(1), testAdminCallULID(2)}, countOutcome("error"))
	require.Equal(t, []string{testAdminCallULID(3), testAdminCallULID(5)}, countOutcome("canceled"))
	require.Equal(t, []string{testAdminCallULID(4)}, countOutcome("no_response"))
}

func TestAdminFilterSQL(t *testing.T) {
	from := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 8, 8, 0, 0, 0, 0, time.UTC)
	f := adminFilter{
		Bounded:  true,
		From:     from,
		To:       to,
		Model:    "fast",
		Provider: "openai",
		APIKey:   "alice",
		Outcome:  "ok",
	}
	sql, args := adminFilterSQL(f, "")
	require.Contains(t, sql, "created_at >= ?")
	require.Contains(t, sql, "model = ?")
	require.Contains(t, sql, "provider = ?")
	require.Contains(t, sql, "api_key_name = ?")
	require.Contains(t, sql, "http_status >= ?")
	require.Equal(t, []any{from, to, "fast", "openai", "alice", 200, 300}, args)

	sql, args = adminFilterSQL(f, "model")
	require.NotContains(t, sql, "model =")
	require.Contains(t, sql, "provider = ?")
	require.Equal(t, []any{from, to, "openai", "alice", 200, 300}, args)

	sql, args = adminFilterSQL(adminFilter{Range: "all"}, "")
	require.Empty(t, sql)
	require.Nil(t, args)
}

func TestUsageMetricSQLContract(t *testing.T) {
	// The chart averages must only include measurable streaming samples. Assert
	// the rendered statement (not just fragments) so a refactor cannot silently
	// drop a condition.
	require.Contains(t, usageSeriesSQL, "FROM llm_call_index")
	require.Contains(t, usageSeriesSQL, usageTTFTAvgSQL)
	require.Contains(t, usageSeriesSQL, usageSpeedAvgSQL)
	require.Contains(t, usageSeriesSQL, "output_tokens > 0")
	require.Contains(t, usageSeriesSQL, `response_mode IN ('sse', 'ndjson')`)
	// Both metric averages filter non-zero samples and non-streaming rows.
	require.Equal(t, 2, strings.Count(usageSeriesSQL, "response_mode IN ('sse', 'ndjson')"))
	require.Equal(t, 2, strings.Count(usageSeriesSQL, "NULLIF("))
	// Only TTFT requires output tokens; speed is already 0 without them.
	require.Contains(t, usageTTFTAvgSQL, "output_tokens > 0")
	require.NotContains(t, usageSpeedAvgSQL, "output_tokens")

	// Totals reuse the exact sample predicate but aggregate the whole filtered
	// window directly, without averaging per-bucket averages.
	require.Contains(t, usageTotalsSQL, "FROM llm_call_index")
	require.Contains(t, usageTotalsSQL, usageTTFTAvgSQL)
	require.Contains(t, usageTotalsSQL, "AS first_token")
	require.NotContains(t, usageTotalsSQL, "GROUP BY")
	require.NotContains(t, usageTotalsSQL, "DATE_FORMAT")
}

func TestQueryUsageTotalsWeightedAcrossBuckets(t *testing.T) {
	db := openCallLoggerTestDB(t)
	base := time.Date(2026, 8, 20, 0, 0, 0, 0, time.UTC)
	rows := []LLMCallIndex{
		// One measurable sample in the first day.
		{CreatedAt: base.Add(time.Hour), Model: "m", Provider: "p", APIKeyName: "k", ResponseMode: responseModeSSE, FirstTokenMs: 100, OutputTokens: 1, HTTPStatus: 200},
		// Two measurable samples in the second day. A per-bucket unweighted mean
		// would be (100 + (300+900)/2) / 2 = 350, not the required 1300/3.
		{CreatedAt: base.Add(25 * time.Hour), Model: "m", Provider: "p", APIKeyName: "k", ResponseMode: responseModeSSE, FirstTokenMs: 300, OutputTokens: 2, HTTPStatus: 200},
		{CreatedAt: base.Add(26 * time.Hour), Model: "m", Provider: "p", APIKeyName: "k", ResponseMode: responseModeNDJSON, FirstTokenMs: 900, OutputTokens: 3, HTTPStatus: 200},
		// Unmeasurable rows still contribute to calls/token totals, never TTFT.
		{CreatedAt: base.Add(2 * time.Hour), Model: "m", Provider: "p", APIKeyName: "k", ResponseMode: responseModeSSE, FirstTokenMs: 0, OutputTokens: 5, HTTPStatus: 200},
		{CreatedAt: base.Add(3 * time.Hour), Model: "m", Provider: "p", APIKeyName: "k", ResponseMode: responseModeSSE, FirstTokenMs: 5000, OutputTokens: 0, HTTPStatus: 200},
		{CreatedAt: base.Add(4 * time.Hour), Model: "m", Provider: "p", APIKeyName: "k", ResponseMode: responseModeJSON, FirstTokenMs: 7000, OutputTokens: 1, HTTPStatus: 200},
		{CreatedAt: base.Add(-time.Hour), Model: "m", Provider: "p", APIKeyName: "k", ResponseMode: responseModeSSE, FirstTokenMs: 11000, OutputTokens: 8, HTTPStatus: 200},
	}
	for i := range rows {
		rows[i].ID = testAdminCallULID(i)
	}
	require.NoError(t, db.Create(&rows).Error)

	f := adminFilter{
		Bounded:  true,
		From:     base,
		To:       base.Add(48 * time.Hour),
		Model:    "m",
		Provider: "p",
		APIKey:   "k",
		Outcome:  "ok",
	}
	totals, err := queryUsageTotals(db, f)
	require.NoError(t, err)
	require.Equal(t, int64(6), totals.Calls)
	require.Equal(t, int64(12), totals.Output)
	require.InDelta(t, 1300.0/3, totals.FirstToken, 0.001)
	require.NotEqual(t, 350.0, totals.FirstToken)

	empty, err := queryUsageTotals(db, adminFilter{Bounded: true, From: base.Add(72 * time.Hour), To: base.Add(96 * time.Hour)})
	require.NoError(t, err)
	require.Zero(t, empty)
}

func TestFillUsageBuckets(t *testing.T) {
	win := adminWindow{
		Bucket: "hour",
		From:   time.Date(2026, 8, 20, 10, 0, 0, 0, time.UTC),
		To:     time.Date(2026, 8, 20, 14, 0, 0, 0, time.UTC),
	}
	got := fillUsageBuckets(win, []usageBucket{{Bucket: "2026-08-20 11:00", Calls: 5, Input: 10}})
	require.Equal(t, []usageBucket{
		{Bucket: "2026-08-20 10:00"},
		{Bucket: "2026-08-20 11:00", Calls: 5, Input: 10},
		{Bucket: "2026-08-20 12:00"},
		{Bucket: "2026-08-20 13:00"},
	}, got)

	dayWin := adminWindow{
		Bucket: "day",
		From:   time.Date(2026, 8, 18, 12, 0, 0, 0, time.UTC),
		To:     time.Date(2026, 8, 21, 12, 0, 0, 0, time.UTC),
	}
	got = fillUsageBuckets(dayWin, nil)
	require.Equal(t, []string{"2026-08-18", "2026-08-19", "2026-08-20", "2026-08-21"}, bucketNames(got))

	weekWin := adminWindow{
		Bucket: "week",
		From:   time.Date(2026, 8, 19, 0, 0, 0, 0, time.UTC),
		To:     time.Date(2026, 8, 26, 0, 0, 0, 0, time.UTC),
	}
	got = fillUsageBuckets(weekWin, nil)
	require.Equal(t, []string{"2026-W34", "2026-W35"}, bucketNames(got))
}

func bucketNames(rows []usageBucket) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Bucket
	}
	return out
}

func testAdminCallULID(sequence int) string {
	return ulid.MustNew(ulid.Timestamp(time.UnixMilli(int64(sequence+1))), bytes.NewReader(make([]byte, 10))).String()
}

func TestAdminCallsKeysetTraversalHasNoCountOffsetAndDefaultsTo7Days(t *testing.T) {
	db := openCallLoggerTestDB(t)
	now := time.Now().UTC()
	for i := range 123 {
		require.NoError(t, db.Create(&LLMCallIndex{
			ID: testAdminCallULID(i), CreatedAt: now.Add(-time.Minute), Model: "fast",
			Provider: "primary", APIKeyName: "alice", HTTPStatus: 200, S3Prefix: "calls/test",
		}).Error)
	}
	// A row just outside the default window proves the public handler is bounded,
	// while parseAdminFilter's fixed-clock test pins the exact 7-day duration.
	require.NoError(t, db.Create(&LLMCallIndex{
		ID: testAdminCallULID(123), CreatedAt: now.Add(-8 * 24 * time.Hour), Model: "fast",
		Provider: "primary", APIKeyName: "alice", HTTPStatus: 200, S3Prefix: "calls/old",
	}).Error)

	var statements bytes.Buffer
	db = db.Session(&gorm.Session{Logger: gormlogger.New(log.New(&statements, "", 0), gormlogger.Config{LogLevel: gormlogger.Info})})
	server := NewServer(adminTestCfg(), nil, db)
	type callsResponse struct {
		page adminPageData
		raw  string
	}
	get := func(rawURL string) callsResponse {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, rawURL, nil)
		req.Header.Set("Accept", "application/json")
		rec := httptest.NewRecorder()
		server.handleAdminCalls(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var page adminPageData
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &page))
		require.NotNil(t, page.Calls)
		return callsResponse{page: page, raw: rec.Body.String()}
	}
	ids := func(page adminPageData) []string {
		out := make([]string, len(page.Calls.Rows))
		for i := range page.Calls.Rows {
			out[i] = page.Calls.Rows[i].ID
		}
		return out
	}

	first := get("/calls?model=fast&outcome=ok")
	require.Len(t, first.page.Calls.Rows, adminPageSize)
	require.Empty(t, first.page.Calls.Prev)
	require.NotEmpty(t, first.page.Calls.Next)
	filter := parseAdminFilter(url.Values{"model": []string{"fast"}, "outcome": []string{"ok"}}, now, "calls")
	second := get(callsCursorURL(filter, first.page.Calls.Rows[len(first.page.Calls.Rows)-1].ID, ""))
	require.Len(t, second.page.Calls.Rows, adminPageSize)
	require.Zero(t, second.page.Calls.Page)
	require.NotEmpty(t, second.page.Calls.Prev)
	require.NotEmpty(t, second.page.Calls.Next)
	require.Contains(t, second.page.Calls.Next, "model=fast")
	require.Contains(t, second.page.Calls.Next, "outcome=ok")
	statements.Reset()
	third := get(second.page.Calls.Next)
	require.Len(t, third.page.Calls.Rows, 23)
	require.NotEmpty(t, third.page.Calls.Prev)
	require.Empty(t, third.page.Calls.Next)

	var forward []string
	for _, page := range []adminPageData{first.page, second.page, third.page} {
		forward = append(forward, ids(page)...)
	}
	require.Len(t, forward, 123)
	require.NotContains(t, forward, testAdminCallULID(123), "the 8-day-old row is outside the default window")
	seen := make(map[string]bool, len(forward))
	for i, id := range forward {
		require.False(t, seen[id], "forward cursor traversal duplicated %s", id)
		seen[id] = true
		require.Equal(t, testAdminCallULID(122-i), id)
	}

	backSecond := get(third.page.Calls.Prev)
	require.Equal(t, ids(second.page), ids(backSecond.page), "reverse cursor must not skip or repeat a row")
	backFirst := get(backSecond.page.Calls.Prev)
	require.Equal(t, ids(first.page), ids(backFirst.page), "reverse cursor must return to the newest page")
	require.Empty(t, backFirst.page.Calls.Prev)

	sql := strings.ToUpper(statements.String())
	require.NotContains(t, sql, "COUNT(", "Calls must not run a total-row COUNT")
	require.NotContains(t, sql, "OFFSET", "cursor navigation must never degrade to deep OFFSET")
	require.Contains(t, sql, "CREATED_AT >= ")
	require.Contains(t, sql, "CREATED_AT < ")
	require.Contains(t, sql, "ID < ")
	require.Contains(t, sql, "ID > ")
}

func TestAdminCallsNumericPagesTotalsFiltersAndBounds(t *testing.T) {
	db := openCallLoggerTestDB(t)
	now := time.Now().UTC()
	for i := range 123 {
		require.NoError(t, db.Create(&LLMCallIndex{
			ID: testAdminCallULID(i), CreatedAt: now.Add(-time.Minute), Model: "fast",
			Provider: "primary", APIKeyName: "alice", HTTPStatus: 200, S3Prefix: "calls/test",
		}).Error)
	}
	server := NewServer(adminTestCfg(), nil, db)
	get := func(target string, status int) adminPageData {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Accept", "application/json")
		rec := httptest.NewRecorder()
		server.handleAdminCalls(rec, req)
		require.Equal(t, status, rec.Code, rec.Body.String())
		var page adminPageData
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &page))
		return page
	}
	first := get("/calls?page=1&model=fast&outcome=ok", http.StatusOK)
	require.Equal(t, int64(123), first.Calls.Total)
	require.Equal(t, int64(3), first.Calls.TotalPages)
	require.Equal(t, int64(1), first.Calls.Page)
	require.Len(t, first.Calls.Rows, 50)
	require.Empty(t, first.Calls.Prev)
	require.Contains(t, first.Calls.Next, "page=2")
	require.Contains(t, first.Calls.Next, "model=fast")
	require.Contains(t, first.Calls.Next, "outcome=ok")
	require.Contains(t, first.Calls.Rows[0].DetailURL, "page=1")
	require.Equal(t, testAdminCallULID(122), first.Calls.Rows[0].ID)

	second := get(first.Calls.Next, http.StatusOK)
	require.Equal(t, int64(2), second.Calls.Page)
	require.Len(t, second.Calls.Rows, 50)
	require.Equal(t, testAdminCallULID(72), second.Calls.Rows[0].ID)
	last := get(second.Calls.Next, http.StatusOK)
	require.Equal(t, int64(3), last.Calls.Page)
	require.Len(t, last.Calls.Rows, 23)
	require.Equal(t, testAdminCallULID(22), last.Calls.Rows[0].ID)
	require.Equal(t, testAdminCallULID(0), last.Calls.Rows[22].ID)
	require.Empty(t, last.Calls.Next)

	empty := get("/calls?page=1&model=missing", http.StatusOK)
	require.Zero(t, empty.Calls.Total)
	require.Zero(t, empty.Calls.TotalPages)
	require.Empty(t, empty.Calls.Rows)

	// Empty cursor traversal after a cursor must not ping-pong back to before=.
	afterEmpty := get("/calls?after="+testAdminCallULID(999)+"&model=missing", http.StatusOK)
	require.Empty(t, afterEmpty.Calls.Rows)
	require.Empty(t, afterEmpty.Calls.Prev)
	require.Empty(t, afterEmpty.Calls.Next)

	for _, target := range []string{
		"/calls?page=0", "/calls?page=-1", "/calls?page=nope", "/calls?page=4",
		"/calls?page=1000000", "/calls?offset=50000000",
		"/calls?page=2&before=01J4ZQ7K6N4W8F3R2T5Y8M9P0A",
		"/calls?before=not-a-ulid", "/calls?before=01J4ZQ7K6N4W8F3R2T5Y8M9P0A&after=01J4ZQ7K6N4W8F3R2T5Y8M9P0A",
	} {
		get(target, http.StatusBadRequest)
	}
}

func TestAdminNumericPagePlanCapsDeepMiddleButKeepsBothEnds(t *testing.T) {
	const total = int64(1_000_000)
	for _, page := range []int64{1, 2, 200, 19_999, 20_000} {
		plan, err := planAdminNumericPage(total, page, adminPageSize)
		require.NoError(t, err, page)
		require.Less(t, int64(plan.Offset), maxAdminNumericOffset)
		require.Equal(t, int64(20_000), plan.TotalPages)
	}
	for _, page := range []int64{201, 500, 10_000, 19_800} {
		_, err := planAdminNumericPage(total, page, adminPageSize)
		require.ErrorIs(t, err, errAdminPageTooDeep, page)
	}
	plan, err := planAdminNumericPage(total, 20_000, adminPageSize)
	require.NoError(t, err)
	require.True(t, plan.Ascending)
	require.Zero(t, plan.Offset, "last page must not perform a deep OFFSET")
	_, err = planAdminNumericPage(123, 4, adminPageSize)
	require.ErrorIs(t, err, errAdminPageOutOfRange)
}
