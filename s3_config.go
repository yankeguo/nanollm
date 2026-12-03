package main

import (
	"fmt"
	"math"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	minS3PresignTTL         = time.Second
	maxS3PresignTTL         = 168 * time.Hour
	defaultS3PresignTTL     = maxS3PresignTTL
	defaultS3GzipThreshold  = int64(1 << 20)
	defaultS3RequestTimeout = 30 * time.Second
)

// S3Config enables call-detail object storage when an s3 YAML block or any
// generic/vendor-specific S3 environment variable is present. Environment
// variables are applied after YAML and take precedence over it.
type S3Config struct {
	Endpoint        string        `yaml:"endpoint"`
	PublicEndpoint  string        `yaml:"public_endpoint"`
	PublicBaseURL   string        `yaml:"public_base_url"`
	Bucket          string        `yaml:"bucket"`
	Region          string        `yaml:"region"`
	AccessKeyID     string        `yaml:"access_key_id"`
	SecretAccessKey string        `yaml:"secret_access_key"`
	UsePathStyle    bool          `yaml:"use_path_style"`
	PublicRead      bool          `yaml:"public_read"`
	DetailProxy     bool          `yaml:"detail_proxy"`
	PresignTTL      time.Duration `yaml:"-"`
	GzipThreshold   int64         `yaml:"-"`
	Prefix          string        `yaml:"prefix"`

	configured       bool
	presignTTLSet    bool
	gzipThresholdSet bool
}

// UnmarshalYAML accepts human-readable durations for presign_ttl (including a
// d day suffix) and a byte count for gzip_threshold. A zero threshold disables
// gzip; omitted values use the defaults.
func (c *S3Config) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode && node.Tag == "!!null" {
		return nil
	}
	type rawS3Config struct {
		Endpoint        string `yaml:"endpoint"`
		PublicEndpoint  string `yaml:"public_endpoint"`
		PublicBaseURL   string `yaml:"public_base_url"`
		Bucket          string `yaml:"bucket"`
		Region          string `yaml:"region"`
		AccessKeyID     string `yaml:"access_key_id"`
		SecretAccessKey string `yaml:"secret_access_key"`
		UsePathStyle    bool   `yaml:"use_path_style"`
		PublicRead      bool   `yaml:"public_read"`
		DetailProxy     bool   `yaml:"detail_proxy"`
		PresignTTL      string `yaml:"presign_ttl"`
		GzipThreshold   *int64 `yaml:"gzip_threshold"`
		Prefix          string `yaml:"prefix"`
	}
	var raw rawS3Config
	if err := node.Decode(&raw); err != nil {
		return fmt.Errorf("config: s3: %w", err)
	}
	*c = S3Config{
		Endpoint:        strings.TrimSpace(raw.Endpoint),
		PublicEndpoint:  strings.TrimSpace(raw.PublicEndpoint),
		PublicBaseURL:   strings.TrimSpace(raw.PublicBaseURL),
		Bucket:          strings.TrimSpace(raw.Bucket),
		Region:          strings.TrimSpace(raw.Region),
		AccessKeyID:     raw.AccessKeyID,
		SecretAccessKey: raw.SecretAccessKey,
		UsePathStyle:    raw.UsePathStyle,
		PublicRead:      raw.PublicRead,
		DetailProxy:     raw.DetailProxy,
		Prefix:          strings.TrimSpace(raw.Prefix),
		configured:      true,
	}
	if strings.TrimSpace(raw.PresignTTL) != "" {
		d, err := parseS3PresignTTL(raw.PresignTTL)
		if err != nil {
			return fmt.Errorf("config: s3.presign_ttl %w", err)
		}
		c.PresignTTL = d
		c.presignTTLSet = true
	}
	if raw.GzipThreshold != nil {
		if *raw.GzipThreshold < 0 {
			return fmt.Errorf("config: s3.gzip_threshold must be >= 0")
		}
		c.GzipThreshold = *raw.GzipThreshold
		c.gzipThresholdSet = true
	}
	return nil
}

func parseS3Duration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("empty duration")
	}
	if strings.HasSuffix(s, "d") {
		days, err := strconv.ParseFloat(strings.TrimSuffix(s, "d"), 64)
		if err != nil || math.IsNaN(days) || math.IsInf(days, 0) {
			return 0, fmt.Errorf("invalid duration %q", s)
		}
		return time.Duration(days * 24 * float64(time.Hour)), nil
	}
	return time.ParseDuration(s)
}

func parseS3PresignTTL(raw string) (time.Duration, error) {
	d, err := parseS3Duration(raw)
	if err != nil {
		return 0, fmt.Errorf("must be a valid duration")
	}
	if err := validateS3PresignTTL(d); err != nil {
		return 0, err
	}
	return d, nil
}

func validateS3PresignTTL(d time.Duration) error {
	if d < minS3PresignTTL || d > maxS3PresignTTL {
		return fmt.Errorf("must be between 1s and 168h inclusive")
	}
	return nil
}

type envLookup func(string) (string, bool)

func (c *S3Config) applyEnv(lookup envLookup) error {
	boolField := func(dst *bool, keys ...string) error {
		for _, key := range keys {
			v, ok := lookup(key)
			if !ok || strings.TrimSpace(v) == "" {
				continue
			}
			parsed, err := strconv.ParseBool(strings.TrimSpace(v))
			if err != nil {
				return fmt.Errorf("config: %s must be a boolean", key)
			}
			*dst = parsed
			return nil
		}
		return nil
	}
	// DetailProxy does not enable object storage by itself, so parse it before
	// the disabled-S3 early return while still allowing the environment to
	// override YAML.
	if err := boolField(&c.DetailProxy, "S3_DETAIL_PROXY"); err != nil {
		return err
	}

	vendorSet := false
	for _, key := range []string{
		"S3_ENDPOINT", "S3_PUBLIC_ENDPOINT", "S3_PUBLIC_BASE_URL", "S3_BUCKET", "S3_REGION",
		"S3_ACCESS_KEY_ID", "S3_SECRET_ACCESS_KEY", "S3_USE_PATH_STYLE",
		"S3_PUBLIC_READ", "S3_PRESIGN_TTL", "S3_PREFIX", "S3_GZIP_THRESHOLD",
		"COS_SECRET_ID", "COS_SECRET_KEY", "COS_REGION", "COS_BUCKET", "COS_ENDPOINT",
		"OSS_ACCESS_KEY_ID", "OSS_ACCESS_KEY_SECRET", "OSS_REGION", "OSS_BUCKET", "OSS_ENDPOINT",
		"MINIO_ENDPOINT", "MINIO_ACCESS_KEY", "MINIO_SECRET_KEY", "MINIO_BUCKET",
	} {
		if v, ok := lookup(key); ok && strings.TrimSpace(v) != "" {
			vendorSet = true
			break
		}
	}
	if !c.configured && !vendorSet {
		return nil
	}
	c.configured = true

	// Within the vendor tier the order is COS, OSS, then MinIO. Generic S3
	// settings outrank AWS, which in turn outranks every vendor alias.
	stringField := func(dst *string, generic string, aws []string, vendors ...string) {
		keys := make([]string, 0, 1+len(aws)+len(vendors))
		if generic != "" {
			keys = append(keys, generic)
		}
		keys = append(keys, aws...)
		keys = append(keys, vendors...)
		for _, key := range keys {
			if v, ok := lookup(key); ok && strings.TrimSpace(v) != "" {
				*dst = strings.TrimSpace(v)
				return
			}
		}
	}
	stringField(&c.Endpoint, "S3_ENDPOINT", []string{"AWS_ENDPOINT_URL_S3", "AWS_ENDPOINT_URL"}, "COS_ENDPOINT", "OSS_ENDPOINT", "MINIO_ENDPOINT")
	stringField(&c.PublicEndpoint, "S3_PUBLIC_ENDPOINT", nil)
	stringField(&c.PublicBaseURL, "S3_PUBLIC_BASE_URL", nil)
	stringField(&c.Bucket, "S3_BUCKET", nil, "COS_BUCKET", "OSS_BUCKET", "MINIO_BUCKET")
	stringField(&c.Region, "S3_REGION", []string{"AWS_REGION", "AWS_DEFAULT_REGION"}, "COS_REGION", "OSS_REGION")
	stringField(&c.AccessKeyID, "S3_ACCESS_KEY_ID", []string{"AWS_ACCESS_KEY_ID"}, "COS_SECRET_ID", "OSS_ACCESS_KEY_ID", "MINIO_ACCESS_KEY")
	stringField(&c.SecretAccessKey, "S3_SECRET_ACCESS_KEY", []string{"AWS_SECRET_ACCESS_KEY"}, "COS_SECRET_KEY", "OSS_ACCESS_KEY_SECRET", "MINIO_SECRET_KEY")
	stringField(&c.Prefix, "S3_PREFIX", nil)

	if err := boolField(&c.UsePathStyle, "S3_USE_PATH_STYLE", "AWS_S3_USE_PATH_STYLE"); err != nil {
		return err
	}
	if err := boolField(&c.PublicRead, "S3_PUBLIC_READ"); err != nil {
		return err
	}
	if v, ok := lookup("S3_PRESIGN_TTL"); ok && strings.TrimSpace(v) != "" {
		d, err := parseS3PresignTTL(v)
		if err != nil {
			return fmt.Errorf("config: S3_PRESIGN_TTL %w", err)
		}
		c.PresignTTL = d
		c.presignTTLSet = true
	}
	if v, ok := lookup("S3_GZIP_THRESHOLD"); ok && strings.TrimSpace(v) != "" {
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil || n < 0 {
			return fmt.Errorf("config: S3_GZIP_THRESHOLD must be a non-negative byte count")
		}
		c.GzipThreshold = n
		c.gzipThresholdSet = true
	}
	return c.normalize()
}

func (c *S3Config) normalize() error {
	if !c.presignTTLSet {
		c.PresignTTL = defaultS3PresignTTL
	}
	if !c.gzipThresholdSet {
		c.GzipThreshold = defaultS3GzipThreshold
	}
	prefix, err := normalizeS3Prefix(c.Prefix)
	if err != nil {
		return fmt.Errorf("config: s3.prefix: %w", err)
	}
	c.Prefix = prefix
	if c.PublicEndpoint == "" {
		c.PublicEndpoint = c.Endpoint
	}
	return nil
}

func (c S3Config) enabled() bool {
	return c.configured || c.Bucket != "" || c.Endpoint != ""
}

func (c S3Config) validate() error {
	if !c.enabled() {
		return nil
	}
	missing := make([]string, 0, 5)
	for _, item := range []struct {
		name  string
		value string
	}{
		{"bucket (s3.bucket or S3_BUCKET)", c.Bucket},
		{"region (s3.region or S3_REGION)", c.Region},
		{"access key id (s3.access_key_id or S3_ACCESS_KEY_ID)", c.AccessKeyID},
		{"secret access key (s3.secret_access_key or S3_SECRET_ACCESS_KEY)", c.SecretAccessKey},
	} {
		if strings.TrimSpace(item.value) == "" {
			missing = append(missing, item.name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("config: s3 is enabled but missing %s", strings.Join(missing, ", "))
	}
	for _, item := range []struct {
		name string
		raw  string
	}{
		{"endpoint", c.Endpoint},
		{"public_endpoint", c.PublicEndpoint},
		{"public_base_url", c.PublicBaseURL},
	} {
		if item.raw == "" {
			continue
		}
		u, err := url.Parse(item.raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			return fmt.Errorf("config: s3.%s must be an http(s) URL without embedded credentials", item.name)
		}
	}
	if err := validateS3PresignTTL(c.PresignTTL); err != nil {
		return fmt.Errorf("config: s3.presign_ttl %w", err)
	}
	if c.GzipThreshold < 0 {
		return fmt.Errorf("config: s3.gzip_threshold must be >= 0")
	}
	return nil
}

func (c *S3Config) applyProcessEnv() error {
	return c.applyEnv(os.LookupEnv)
}
