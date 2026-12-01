package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func signAdminTestToken(key []byte, header, payload string) string {
	return signAdminTestSegments(key,
		base64.RawURLEncoding.EncodeToString([]byte(header)),
		base64.RawURLEncoding.EncodeToString([]byte(payload)))
}

func signAdminTestSegments(key []byte, header, payload string) string {
	signingInput := header + "." + payload
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(signingInput))
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func TestAdminJWTValidationAndAttacks(t *testing.T) {
	key := newAdminSigningKey("test-signing-key")
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	valid := signAdminJWT(key, "admin", now, now.Add(time.Hour))
	parts := strings.Split(valid, ".")
	require.Len(t, parts, 3)
	headerRaw, err := base64.RawURLEncoding.Strict().DecodeString(parts[0])
	require.NoError(t, err)
	require.JSONEq(t, `{"alg":"HS256","typ":"JWT"}`, string(headerRaw))
	payloadRaw, err := base64.RawURLEncoding.Strict().DecodeString(parts[1])
	require.NoError(t, err)
	var issued adminJWTClaims
	require.NoError(t, json.Unmarshal(payloadRaw, &issued))
	require.NotNil(t, issued.Iat)
	require.NotNil(t, issued.Exp)
	require.Equal(t, int64(time.Hour/time.Second), *issued.Exp-*issued.Iat)

	tamperedSubPayload := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"other","iat":` + jsonNumber(*issued.Iat) + `,"exp":` + jsonNumber(*issued.Exp) + `}`))
	tamperedExpPayload := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"admin","iat":` + jsonNumber(*issued.Iat) + `,"exp":` + jsonNumber(*issued.Exp+3600) + `}`))
	signature, err := base64.RawURLEncoding.Strict().DecodeString(parts[2])
	require.NoError(t, err)
	signature[0] ^= 0xff

	for _, tc := range []struct {
		name  string
		token string
	}{
		{name: "alg none with otherwise valid HMAC", token: signAdminTestToken(key, `{"alg":"none","typ":"JWT"}`, string(payloadRaw))},
		{name: "alg RS256", token: signAdminTestToken(key, `{"alg":"RS256","typ":"JWT"}`, string(payloadRaw))},
		{name: "missing alg", token: signAdminTestToken(key, `{"typ":"JWT"}`, string(payloadRaw))},
		{name: "uppercase alg is not the required field", token: signAdminTestToken(key, `{"ALG":"HS256","typ":"JWT"}`, string(payloadRaw))},
		{name: "tampered sub payload", token: parts[0] + "." + tamperedSubPayload + "." + parts[2]},
		{name: "tampered exp payload", token: parts[0] + "." + tamperedExpPayload + "." + parts[2]},
		{name: "tampered signature", token: parts[0] + "." + parts[1] + "." + base64.RawURLEncoding.EncodeToString(signature)},
		{name: "short signature", token: parts[0] + "." + parts[1] + ".AA"},
		{name: "expired", token: signAdminJWT(key, "admin", now.Add(-2*time.Hour), now.Add(-time.Hour))},
		{name: "exp equals now", token: signAdminJWT(key, "admin", now.Add(-time.Hour), now)},
		{name: "future iat beyond tolerance", token: signAdminJWT(key, "admin", now.Add(2*time.Minute), now.Add(time.Hour))},
		{name: "missing exp", token: signAdminTestToken(key, `{"alg":"HS256"}`, `{"sub":"admin"}`)},
		{name: "null exp", token: signAdminTestToken(key, `{"alg":"HS256"}`, `{"sub":"admin","exp":null}`)},
		{name: "uppercase exp is not the required field", token: signAdminTestToken(key, `{"alg":"HS256"}`, `{"sub":"admin","EXP":`+jsonNumber(now.Add(time.Hour).Unix())+`}`)},
		{name: "null iat", token: signAdminTestToken(key, `{"alg":"HS256"}`, `{"sub":"admin","iat":null,"exp":`+jsonNumber(now.Add(time.Hour).Unix())+`}`)},
		{name: "wrong sub", token: signAdminJWT(key, "other", now, now.Add(time.Hour))},
		{name: "invalid header base64", token: "%%%." + parts[1] + "." + parts[2]},
		{name: "invalid payload base64 with valid HMAC", token: signAdminTestSegments(key, parts[0], "%%%")},
		{name: "invalid signature base64", token: parts[0] + "." + parts[1] + ".%%%"},
		{name: "padded header", token: parts[0] + "=." + parts[1] + "." + parts[2]},
		{name: "padded payload", token: parts[0] + "." + parts[1] + "=." + parts[2]},
		{name: "padded signature", token: parts[0] + "." + parts[1] + "." + parts[2] + "="},
		{name: "empty header", token: "." + parts[1] + "." + parts[2]},
		{name: "empty payload", token: parts[0] + ".." + parts[2]},
		{name: "empty signature alg none", token: base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`)) + "." + parts[1] + "."},
		{name: "two segments", token: parts[0] + "." + parts[1]},
		{name: "four segments", token: valid + ".extra"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.False(t, verifyAdminCookie(key, "admin", tc.token, now))
			h := NewServer(adminTestCfg(), nil, nil).Handler()
			req := httptest.NewRequest(http.MethodGet, "/usage", nil)
			req.Header.Set("Accept", "application/json")
			req.AddCookie(&http.Cookie{Name: adminCookieName, Value: tc.token})
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			require.Equal(t, http.StatusUnauthorized, rec.Code)
		})
	}

	withoutIat := signAdminTestToken(key, `{"alg":"HS256"}`, `{"sub":"admin","exp":`+jsonNumber(now.Add(time.Hour).Unix())+`}`)
	require.True(t, verifyAdminCookie(key, "admin", withoutIat, now), "iat is optional")
	atTolerance := signAdminJWT(key, "admin", now.Add(adminJWTClockSkew), now.Add(time.Hour))
	require.True(t, verifyAdminCookie(key, "admin", atTolerance, now))
}

func jsonNumber(value int64) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}

func TestAdminJWTUsesConstantTimeSignatureCompare(t *testing.T) {
	raw, err := os.ReadFile("admin_auth.go")
	require.NoError(t, err)
	require.Contains(t, string(raw), "hmac.Equal(got, mac.Sum(nil))")
}

func adminLoginTestCookie(t *testing.T, handler http.Handler, secure bool) *http.Cookie {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader("username=admin&password=secret"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if secure {
		req.TLS = &tls.ConnectionState{}
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusFound, rec.Code, rec.Body.String())
	require.Equal(t, "/usage", rec.Header().Get("Location"))
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == adminCookieName {
			return cookie
		}
	}
	t.Fatal("admin cookie not set")
	return nil
}

func TestAdminJWTCookieAttributes(t *testing.T) {
	cookie := adminLoginTestCookie(t, NewServer(adminTestCfg(), nil, nil).Handler(), true)
	require.True(t, cookie.HttpOnly)
	require.Equal(t, http.SameSiteLaxMode, cookie.SameSite)
	require.True(t, cookie.Secure)
	require.Equal(t, "/", cookie.Path)
	require.Equal(t, int(adminCookieTTL.Seconds()), cookie.MaxAge)
	require.Len(t, strings.Split(cookie.Value, "."), 3)
}

func TestAdminJWTEphemeralSecretExpiresSessionsOnRestart(t *testing.T) {
	var logs bytes.Buffer
	oldLogWriter := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(oldLogWriter)

	cfg := adminTestCfg()
	cfg.Admin.SecretKey = ""
	first := NewServer(cfg, nil, nil)
	second := NewServer(cfg, nil, nil)
	require.Len(t, first.adminKey, adminSecretKeyLength)
	require.Len(t, second.adminKey, adminSecretKeyLength)
	require.NotEqual(t, first.adminKey, second.adminKey)
	cookie := adminLoginTestCookie(t, first.Handler(), false)
	require.True(t, verifyAdminCookie(first.adminKey, "admin", cookie.Value, time.Now()))
	require.False(t, verifyAdminCookie(second.adminKey, "admin", cookie.Value, time.Now()))

	req := httptest.NewRequest(http.MethodGet, "/usage", nil)
	req.Header.Set("Accept", "application/json")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	second.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	require.Contains(t, logs.String(), "admin secret key generated in memory; sessions will not survive a restart")
	require.NotContains(t, logs.String(), cookie.Value)
	require.NotContains(t, logs.String(), base64.RawStdEncoding.EncodeToString(first.adminKey))
}

func TestAdminJWTConfiguredSecretSurvivesRestart(t *testing.T) {
	cfg := adminTestCfg()
	cfg.Admin.SecretKey = "stable-production-secret"
	first := NewServer(cfg, nil, nil)
	second := NewServer(cfg, nil, nil)
	require.Equal(t, first.adminKey, second.adminKey)
	cookie := adminLoginTestCookie(t, first.Handler(), false)
	require.True(t, verifyAdminCookie(second.adminKey, "admin", cookie.Value, time.Now()))

	req := httptest.NewRequest(http.MethodGet, "/usage", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	second.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusServiceUnavailable, rec.Code, "a valid session reaches the nil-DB handler")

	rotated := NewServer(func() *Config {
		next := *cfg
		next.Admin.SecretKey = "rotated-production-secret"
		return &next
	}(), nil, nil)
	require.False(t, verifyAdminCookie(rotated.adminKey, "admin", cookie.Value, time.Now()))
}
