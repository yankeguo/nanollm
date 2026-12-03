package main

import (
	"errors"
	"net/url"
	"path"
	"strconv"
	"strings"
)

const defaultS3Region = "us-east-1"

// s3Settings is the minimal object-store configuration this one-off tool needs.
// It deliberately reads only the documented S3_* environment variables (not the
// server's vendor aliases or YAML) so it can never require the server's
// MySQL/admin/proxy configuration. The S3_* variable names match s3_config.go,
// but the server's S3Config lives in package main and cannot be imported from a
// script.
type s3Settings struct {
	Endpoint        string
	Bucket          string
	Region          string
	AccessKeyID     string
	SecretAccessKey string
	Prefix          string
	UsePathStyle    bool
}

// loadS3Settings reads the S3 settings from environment variables. Credentials
// are optional: without them the AWS SDK default credential chain is used.
func loadS3Settings(getenv func(string) string) (s3Settings, error) {
	trim := func(name string) string {
		return strings.TrimSpace(getenv(name))
	}
	settings := s3Settings{
		Endpoint:        trim("S3_ENDPOINT"),
		Bucket:          trim("S3_BUCKET"),
		Region:          trim("S3_REGION"),
		AccessKeyID:     trim("S3_ACCESS_KEY_ID"),
		SecretAccessKey: trim("S3_SECRET_ACCESS_KEY"),
		Prefix:          trim("S3_PREFIX"),
	}
	if settings.Bucket == "" {
		return s3Settings{}, errors.New("S3_BUCKET is required")
	}
	if strings.Contains(settings.Bucket, "/") || strings.ContainsAny(settings.Bucket, "\r\n\t ") {
		return s3Settings{}, errors.New("S3_BUCKET must be a bucket name without a path")
	}
	if (settings.AccessKeyID == "") != (settings.SecretAccessKey == "") {
		return s3Settings{}, errors.New("S3_ACCESS_KEY_ID and S3_SECRET_ACCESS_KEY must be set together")
	}
	if settings.Endpoint != "" {
		if err := validateS3Endpoint(settings.Endpoint); err != nil {
			return s3Settings{}, err
		}
	}
	if settings.Region == "" {
		settings.Region = defaultS3Region
	}
	if raw := trim("S3_USE_PATH_STYLE"); raw != "" {
		value, err := strconv.ParseBool(raw)
		if err != nil {
			return s3Settings{}, errors.New("S3_USE_PATH_STYLE must be a boolean")
		}
		settings.UsePathStyle = value
	}
	prefix, err := normalizeS3Prefix(settings.Prefix)
	if err != nil {
		return s3Settings{}, err
	}
	settings.Prefix = prefix
	return settings, nil
}

func validateS3Endpoint(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return errors.New("S3_ENDPOINT must be a valid HTTP or HTTPS URL")
	}
	if (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return errors.New("S3_ENDPOINT must be an absolute HTTP or HTTPS URL")
	}
	if parsed.User != nil {
		return errors.New("S3_ENDPOINT must not contain user information")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("S3_ENDPOINT must not contain a query or fragment")
	}
	return nil
}

// normalizeS3Prefix mirrors the server's prefix normalization: trim spaces and
// slashes, reject parent path segments, then clean.
func normalizeS3Prefix(prefix string) (string, error) {
	prefix = strings.Trim(strings.TrimSpace(prefix), "/")
	if prefix == "" {
		return "", nil
	}
	for _, part := range strings.Split(prefix, "/") {
		if part == ".." {
			return "", errors.New("S3_PREFIX must not contain parent path segments")
		}
	}
	prefix = path.Clean(prefix)
	if prefix == "." || prefix == ".." || strings.HasPrefix(prefix, "../") {
		return "", errors.New("S3_PREFIX is invalid")
	}
	return prefix, nil
}

// callsPrefixFor returns the S3 key prefix that contains all call details.
func callsPrefixFor(prefix string) string {
	if prefix == "" {
		return "calls/"
	}
	return prefix + "/calls/"
}

// isDetailKey reports whether an object is a call-detail body this tool scans.
func isDetailKey(key string) bool {
	return strings.HasSuffix(key, "/request.txt") || strings.HasSuffix(key, "/response.txt")
}
