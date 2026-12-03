package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"
)

type ctxKey int

const apiKeyNameCtxKey ctxKey = 1

func withAPIKeyName(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, apiKeyNameCtxKey, name)
}

func apiKeyNameFrom(ctx context.Context) string {
	name, _ := ctx.Value(apiKeyNameCtxKey).(string)
	return name
}

func extractAPIKey(r *http.Request) string {
	if v := r.Header.Get("Authorization"); v != "" {
		if token, ok := cutBearer(v); ok {
			return token
		}
		return strings.TrimSpace(v)
	}
	if v := r.Header.Get("X-Api-Key"); v != "" {
		return strings.TrimSpace(v)
	}
	if v := r.Header.Get("Api-Key"); v != "" {
		return strings.TrimSpace(v)
	}
	return ""
}

func cutBearer(v string) (string, bool) {
	const prefix = "bearer"
	if len(v) < len(prefix) || !strings.EqualFold(v[:len(prefix)], prefix) {
		return "", false
	}
	rest := v[len(prefix):]
	if rest == "" {
		return "", true
	}
	if rest[0] != ' ' && rest[0] != '\t' {
		return "", false
	}
	return strings.TrimSpace(rest), true
}

func (c *Config) lookupAPIKey(value string) *APIKey {
	if c == nil || value == "" {
		return nil
	}
	sum := sha256.Sum256([]byte(value))
	var found *APIKey
	for i := range c.APIKeys {
		want := c.APIKeys[i].digest
		if !c.APIKeys[i].digestDone {
			want = sha256.Sum256([]byte(c.APIKeys[i].Value))
		}
		if subtle.ConstantTimeCompare(sum[:], want[:]) == 1 {
			found = &c.APIKeys[i]
		}
	}
	return found
}

func (s *Server) requireAPIKey(next http.Handler, protocol string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := s.Config.lookupAPIKey(extractAPIKey(r))
		if key == nil {
			typ := "invalid_request_error"
			if protocol == protocolAnthropicMessages || protocol == protocolTypeSafeSystemOne {
				typ = "authentication_error"
			} else {
				w.Header().Set("WWW-Authenticate", `Bearer realm="nanollm"`)
			}
			writeProtocolError(w, protocol, http.StatusUnauthorized, typ, "invalid api key")
			return
		}
		next.ServeHTTP(w, r.WithContext(withAPIKeyName(r.Context(), key.Name)))
	})
}
