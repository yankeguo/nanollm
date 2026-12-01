package main

import (
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/scrypt"
)

const (
	adminScryptSaltLength = 16
	adminScryptKeyLength  = 32
	adminPasswordMaxBytes = 1024
)

type adminScryptHash struct {
	ln   int
	r    int
	p    int
	salt []byte
	key  []byte
}

// parseAdminScryptHash parses $scrypt$ln=15,r=8,p=1$<salt>$<hash>.
// Bounds are checked before scrypt.Key so a malformed configuration cannot
// request unbounded memory or CPU during a login attempt.
func parseAdminScryptHash(encoded string) (*adminScryptHash, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 5 || parts[0] != "" || parts[1] != "scrypt" {
		return nil, fmt.Errorf("expected $scrypt$ln=15,r=8,p=1$<salt>$<hash>")
	}
	params := strings.Split(parts[2], ",")
	if len(params) != 3 {
		return nil, fmt.Errorf("expected exactly ln, r, and p parameters")
	}
	ln, err := parseAdminScryptParam(params[0], "ln=", 1, 20)
	if err != nil {
		return nil, err
	}
	r, err := parseAdminScryptParam(params[1], "r=", 1, 32)
	if err != nil {
		return nil, err
	}
	p, err := parseAdminScryptParam(params[2], "p=", 1, 16)
	if err != nil {
		return nil, err
	}
	salt, err := base64.RawStdEncoding.Strict().DecodeString(parts[3])
	if err != nil {
		return nil, fmt.Errorf("salt is not valid raw base64: %w", err)
	}
	if len(salt) != adminScryptSaltLength {
		return nil, fmt.Errorf("salt must decode to %d bytes", adminScryptSaltLength)
	}
	key, err := base64.RawStdEncoding.Strict().DecodeString(parts[4])
	if err != nil {
		return nil, fmt.Errorf("hash is not valid raw base64: %w", err)
	}
	if len(key) != adminScryptKeyLength {
		return nil, fmt.Errorf("hash must decode to %d bytes", adminScryptKeyLength)
	}
	return &adminScryptHash{ln: ln, r: r, p: p, salt: salt, key: key}, nil
}

func parseAdminScryptParam(part, prefix string, min, max int) (int, error) {
	name := strings.TrimSuffix(prefix, "=")
	if !strings.HasPrefix(part, prefix) {
		return 0, fmt.Errorf("expected %s parameter", name)
	}
	raw := strings.TrimPrefix(part, prefix)
	if raw == "" {
		return 0, fmt.Errorf("%s is empty", name)
	}
	for _, c := range raw {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("%s must be a decimal integer", name)
		}
	}
	value, err := strconv.ParseUint(raw, 10, 8)
	if err != nil || value < uint64(min) || value > uint64(max) {
		return 0, fmt.Errorf("%s must be between %d and %d", name, min, max)
	}
	return int(value), nil
}

// verifyAdminPassword verifies a plaintext password against the configured
// scrypt hash. Parse failures, out-of-range parameters, and length mismatches
// all return false without exposing the reason at the login endpoint.
func verifyAdminPassword(encoded, password string) bool {
	if encoded == "" || password == "" || len(password) > adminPasswordMaxBytes {
		return false
	}
	h, err := parseAdminScryptHash(encoded)
	if err != nil {
		return false
	}
	key, err := scrypt.Key([]byte(password), h.salt, 1<<h.ln, h.r, h.p, adminScryptKeyLength)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(key, h.key) == 1
}
