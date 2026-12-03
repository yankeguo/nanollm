package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	adminCookieName      = "nanollm_admin"
	adminCookieTTL       = 12 * time.Hour
	adminJWTClockSkew    = time.Minute
	adminSecretKeyLength = 32
)

func newAdminSigningKey(configured string) []byte {
	if configured != "" {
		return []byte(configured)
	}
	key := make([]byte, adminSecretKeyLength)
	if _, err := rand.Read(key); err != nil {
		panic(fmt.Errorf("generate admin secret key: %w", err))
	}
	log.Print("admin secret key generated in memory; sessions will not survive a restart")
	return key
}

func constEqSHA256(a, b string) bool {
	aa := sha256.Sum256([]byte(a))
	bb := sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(aa[:], bb[:]) == 1
}

type adminJWTClaims struct {
	Sub string `json:"sub"`
	Iat *int64 `json:"iat,omitempty"`
	Exp *int64 `json:"exp"`
}

func signAdminCookie(key []byte, username string, exp time.Time) string {
	return signAdminJWT(key, username, exp.Add(-adminCookieTTL), exp)
}

func signAdminJWT(key []byte, username string, iat, exp time.Time) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	iatUnix, expUnix := iat.Unix(), exp.Unix()
	payload, _ := json.Marshal(adminJWTClaims{Sub: username, Iat: &iatUnix, Exp: &expUnix})
	signingInput := header + "." + base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(signingInput))
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func verifyAdminCookie(key []byte, username, value string, now time.Time) bool {
	parts := strings.Split(value, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return false
	}
	headerRaw, err := base64.RawURLEncoding.Strict().DecodeString(parts[0])
	if err != nil {
		return false
	}
	var header map[string]json.RawMessage
	if err := json.Unmarshal(headerRaw, &header); err != nil {
		return false
	}
	algRaw, found := header["alg"]
	if !found {
		return false
	}
	var alg string
	if err := json.Unmarshal(algRaw, &alg); err != nil || alg != "HS256" {
		return false
	}
	got, err := base64.RawURLEncoding.Strict().DecodeString(parts[2])
	if err != nil || len(got) != sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(parts[0] + "." + parts[1]))
	if !hmac.Equal(got, mac.Sum(nil)) {
		return false
	}
	payload, err := base64.RawURLEncoding.Strict().DecodeString(parts[1])
	if err != nil {
		return false
	}
	var claims map[string]json.RawMessage
	if err := json.Unmarshal(payload, &claims); err != nil {
		return false
	}
	subRaw, subFound := claims["sub"]
	expRaw, expFound := claims["exp"]
	if !subFound || !expFound {
		return false
	}
	var sub string
	var exp *int64
	if err := json.Unmarshal(subRaw, &sub); err != nil || sub != username {
		return false
	}
	if err := json.Unmarshal(expRaw, &exp); err != nil || exp == nil || now.Unix() >= *exp {
		return false
	}
	if iatRaw, found := claims["iat"]; found {
		var iat *int64
		if err := json.Unmarshal(iatRaw, &iat); err != nil || iat == nil || *iat > now.Add(adminJWTClockSkew).Unix() {
			return false
		}
	}
	return true
}

func cookieSecure(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	vals := r.Header.Values("X-Forwarded-Proto")
	return len(vals) == 1 && strings.EqualFold(vals[0], "https")
}

func (s *Server) setAdminCookie(w http.ResponseWriter, r *http.Request) {
	exp := time.Now().UTC().Add(adminCookieTTL)
	http.SetCookie(w, &http.Cookie{
		Name:     adminCookieName,
		Value:    signAdminCookie(s.adminKey, s.Config.Admin.Username, exp),
		Path:     "/",
		MaxAge:   int(adminCookieTTL.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   cookieSecure(r),
	})
}

func (s *Server) clearAdminCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     adminCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   cookieSecure(r),
	})
}

func (s *Server) adminCookieValid(r *http.Request) bool {
	c, err := r.Cookie(adminCookieName)
	if err != nil || c.Value == "" || s.Config == nil {
		return false
	}
	return verifyAdminCookie(s.adminKey, s.Config.Admin.Username, c.Value, time.Now().UTC())
}

func (s *Server) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.adminCookieValid(r) {
			if acceptsAdminJSON(r) {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "admin session required"})
				return
			}
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// adminLogoutSameOrigin rejects browser cross-site POSTs while allowing
// non-browser clients that send neither Origin nor Fetch Metadata headers.
// A matching Origin is decisive: it already proves the exact origin that
// initiated the request, so Sec-Fetch-Site adds nothing and must not veto it.
// Browsers can report "same-site" for a form POST to this very origin (and
// synthetic clients can send anything), and rejecting that breaks logout.
// Sec-Fetch-Site remains a fallback only for requests that carry no Origin.
func adminLogoutSameOrigin(r *http.Request) bool {
	if origin := r.Header.Get("Origin"); origin != "" {
		parsed, err := url.Parse(origin)
		if err != nil || parsed.User != nil || parsed.Host == "" || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" ||
			!strings.EqualFold(parsed.Host, r.Host) {
			return false
		}
		scheme := "http"
		if cookieSecure(r) {
			scheme = "https"
		}
		return parsed.Scheme == scheme
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
		return true
	default:
		return false
	}
}

func (s *Server) checkAdminLogin(user, pass string) bool {
	if s.Config == nil {
		return false
	}
	userOK := constEqSHA256(user, s.Config.Admin.Username)
	passOK := verifyAdminPassword(s.Config.Admin.PasswordScrypt, pass)
	return userOK && passOK
}
