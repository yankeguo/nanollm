package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"golang.org/x/crypto/scrypt"
)

const (
	defaultLogN      = 15
	defaultR         = 8
	defaultP         = 1
	saltLength       = 16
	keyLength        = 32
	passwordMaxBytes = 1024
)

var errPasswordMismatch = errors.New("password verification failed")

type scryptHash struct {
	ln   int
	r    int
	p    int
	salt []byte
	key  []byte
}

func main() {
	verifyHash := flag.String("verify", "", "verify the stdin password against this scrypt hash")
	flag.Parse()
	verifyMode := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "verify" {
			verifyMode = true
		}
	})
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "error: unexpected positional arguments")
		os.Exit(1)
	}
	if err := run(os.Stdin, os.Stdout, *verifyHash, verifyMode); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(stdin io.Reader, stdout io.Writer, verifyHash string, verifyMode bool) error {
	password, err := readPassword(stdin)
	if err != nil {
		return err
	}
	if verifyMode {
		if verifyHash == "" {
			return errors.New("-verify requires a non-empty hash")
		}
		if !verifyScryptPassword(verifyHash, password) {
			return errPasswordMismatch
		}
		return nil
	}
	salt := make([]byte, saltLength)
	if _, err := rand.Read(salt); err != nil {
		return fmt.Errorf("generate salt: %w", err)
	}
	encoded, err := generateScryptHash(password, salt)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, encoded)
	return err
}

func readPassword(r io.Reader) (string, error) {
	// Permit a trailing CRLF in addition to the password limit, while keeping
	// stdin bounded for accidentally or maliciously oversized input.
	raw, err := io.ReadAll(io.LimitReader(r, passwordMaxBytes+3))
	if err != nil {
		return "", fmt.Errorf("read password: %w", err)
	}
	if len(raw) > passwordMaxBytes+2 {
		return "", fmt.Errorf("password must be at most %d bytes", passwordMaxBytes)
	}
	password := strings.Trim(string(raw), "\r\n")
	if err := validatePassword(password); err != nil {
		return "", err
	}
	return password, nil
}

func validatePassword(password string) error {
	if password == "" {
		return errors.New("password must not be empty")
	}
	if len(password) > passwordMaxBytes {
		return fmt.Errorf("password must be at most %d bytes", passwordMaxBytes)
	}
	return nil
}

func generateScryptHash(password string, salt []byte) (string, error) {
	if err := validatePassword(password); err != nil {
		return "", err
	}
	if len(salt) != saltLength {
		return "", fmt.Errorf("salt must be %d bytes", saltLength)
	}
	key, err := scrypt.Key([]byte(password), salt, 1<<defaultLogN, defaultR, defaultP, keyLength)
	if err != nil {
		return "", fmt.Errorf("derive scrypt key: %w", err)
	}
	return fmt.Sprintf("$scrypt$ln=%d,r=%d,p=%d$%s$%s",
		defaultLogN, defaultR, defaultP,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

func verifyScryptPassword(encoded, password string) bool {
	if encoded == "" || validatePassword(password) != nil {
		return false
	}
	h, err := parseScryptHash(encoded)
	if err != nil {
		return false
	}
	key, err := scrypt.Key([]byte(password), h.salt, 1<<h.ln, h.r, h.p, keyLength)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(key, h.key) == 1
}

func parseScryptHash(encoded string) (*scryptHash, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 5 || parts[0] != "" || parts[1] != "scrypt" {
		return nil, fmt.Errorf("expected $scrypt$ln=15,r=8,p=1$<salt>$<hash>")
	}
	params := strings.Split(parts[2], ",")
	if len(params) != 3 {
		return nil, fmt.Errorf("expected exactly ln, r, and p parameters")
	}
	ln, err := parseScryptParam(params[0], "ln=", 1, 20)
	if err != nil {
		return nil, err
	}
	r, err := parseScryptParam(params[1], "r=", 1, 32)
	if err != nil {
		return nil, err
	}
	p, err := parseScryptParam(params[2], "p=", 1, 16)
	if err != nil {
		return nil, err
	}
	salt, err := base64.RawStdEncoding.Strict().DecodeString(parts[3])
	if err != nil {
		return nil, fmt.Errorf("salt is not valid raw base64: %w", err)
	}
	if len(salt) != saltLength {
		return nil, fmt.Errorf("salt must decode to %d bytes", saltLength)
	}
	key, err := base64.RawStdEncoding.Strict().DecodeString(parts[4])
	if err != nil {
		return nil, fmt.Errorf("hash is not valid raw base64: %w", err)
	}
	if len(key) != keyLength {
		return nil, fmt.Errorf("hash must decode to %d bytes", keyLength)
	}
	return &scryptHash{ln: ln, r: r, p: p, salt: salt, key: key}, nil
}

func parseScryptParam(part, prefix string, min, max int) (int, error) {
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
