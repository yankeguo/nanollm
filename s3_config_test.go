package main

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func lookupFrom(values map[string]string) envLookup {
	return func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
}

func TestS3ConfigDisabledIgnoresAmbientAWSCredentials(t *testing.T) {
	var cfg S3Config
	require.NoError(t, cfg.applyEnv(lookupFrom(map[string]string{
		"AWS_ACCESS_KEY_ID":     "ambient-access",
		"AWS_SECRET_ACCESS_KEY": "ambient-secret",
		"AWS_REGION":            "ambient-region-1",
	})))
	require.False(t, cfg.enabled())
	require.NoError(t, cfg.validate())
}

func TestS3ConfigPrecedenceAllTiers(t *testing.T) {
	cfg := S3Config{
		Endpoint:        "http://yaml-internal.example.com",
		PublicEndpoint:  "http://yaml-public.example.com",
		Bucket:          "yaml-bucket",
		Region:          "yaml-region-1",
		AccessKeyID:     "yaml-access",
		SecretAccessKey: "yaml-secret",
		Prefix:          "yaml-prefix",
		configured:      true,
	}
	env := map[string]string{
		"COS_ENDPOINT":          "http://cos.example.com",
		"COS_BUCKET":            "cos-bucket",
		"COS_REGION":            "cos-region-1",
		"COS_SECRET_ID":         "cos-access",
		"COS_SECRET_KEY":        "cos-secret",
		"OSS_ENDPOINT":          "http://oss.example.com",
		"OSS_BUCKET":            "oss-bucket",
		"OSS_REGION":            "oss-region-1",
		"OSS_ACCESS_KEY_ID":     "oss-access",
		"OSS_ACCESS_KEY_SECRET": "oss-secret",
		"MINIO_ENDPOINT":        "http://minio.example.com",
		"MINIO_BUCKET":          "minio-bucket",
		"MINIO_ACCESS_KEY":      "minio-access",
		"MINIO_SECRET_KEY":      "minio-secret",
		"AWS_ENDPOINT_URL":      "http://aws-global.example.com",
		"AWS_ENDPOINT_URL_S3":   "http://aws-s3.example.com",
		"AWS_REGION":            "aws-region-1",
		"AWS_ACCESS_KEY_ID":     "aws-access",
		"AWS_SECRET_ACCESS_KEY": "aws-secret",
		"AWS_S3_USE_PATH_STYLE": "false",
		"S3_ENDPOINT":           "http://generic.example.com",
		"S3_PUBLIC_ENDPOINT":    "https://public.example.com",
		"S3_PUBLIC_BASE_URL":    "https://cdn.example.com/custom/base",
		"S3_BUCKET":             "generic-bucket",
		"S3_REGION":             "generic-region-1",
		"S3_ACCESS_KEY_ID":      "generic-access",
		"S3_SECRET_ACCESS_KEY":  "generic-secret",
		"S3_USE_PATH_STYLE":     "true",
		"S3_PUBLIC_READ":        "true",
		"S3_DETAIL_PROXY":       "true",
		"S3_PRESIGN_TTL":        "2h",
		"S3_GZIP_THRESHOLD":     "2048",
		"S3_PREFIX":             "/generic/prefix/",
	}
	require.NoError(t, cfg.applyEnv(lookupFrom(env)))
	require.Equal(t, "http://generic.example.com", cfg.Endpoint)
	require.Equal(t, "https://public.example.com", cfg.PublicEndpoint)
	require.Equal(t, "https://cdn.example.com/custom/base", cfg.PublicBaseURL)
	require.Equal(t, "generic-bucket", cfg.Bucket)
	require.Equal(t, "generic-region-1", cfg.Region)
	require.Equal(t, "generic-access", cfg.AccessKeyID)
	require.Equal(t, "generic-secret", cfg.SecretAccessKey)
	require.True(t, cfg.UsePathStyle)
	require.True(t, cfg.PublicRead)
	require.True(t, cfg.DetailProxy)
	require.Equal(t, 2*time.Hour, cfg.PresignTTL)
	require.Equal(t, int64(2048), cfg.GzipThreshold)
	require.Equal(t, "generic/prefix", cfg.Prefix)
	require.NoError(t, cfg.validate())
}

func TestS3ConfigAliasFamiliesIndependently(t *testing.T) {
	tests := []struct {
		name      string
		env       map[string]string
		endpoint  string
		bucket    string
		region    string
		accessKey string
		secretKey string
	}{
		{
			name: "AWS standard",
			env: map[string]string{
				"AWS_ENDPOINT_URL_S3":   "http://aws-s3.example.com",
				"AWS_ENDPOINT_URL":      "http://aws-global.example.com",
				"AWS_REGION":            "aws-region-1",
				"AWS_ACCESS_KEY_ID":     "aws-access",
				"AWS_SECRET_ACCESS_KEY": "aws-secret",
			},
			endpoint: "http://aws-s3.example.com", bucket: "yaml-bucket", region: "aws-region-1",
			accessKey: "aws-access", secretKey: "aws-secret",
		},
		{
			name: "Tencent COS",
			env: map[string]string{
				"COS_ENDPOINT": "http://cos.example.com", "COS_BUCKET": "cos-bucket",
				"COS_REGION": "cos-region-1", "COS_SECRET_ID": "cos-access", "COS_SECRET_KEY": "cos-secret",
			},
			endpoint: "http://cos.example.com", bucket: "cos-bucket", region: "cos-region-1",
			accessKey: "cos-access", secretKey: "cos-secret",
		},
		{
			name: "Aliyun OSS",
			env: map[string]string{
				"OSS_ENDPOINT": "http://oss.example.com", "OSS_BUCKET": "oss-bucket",
				"OSS_REGION": "oss-region-1", "OSS_ACCESS_KEY_ID": "oss-access", "OSS_ACCESS_KEY_SECRET": "oss-secret",
			},
			endpoint: "http://oss.example.com", bucket: "oss-bucket", region: "oss-region-1",
			accessKey: "oss-access", secretKey: "oss-secret",
		},
		{
			name: "MinIO",
			env: map[string]string{
				"MINIO_ENDPOINT": "http://minio.example.com", "MINIO_BUCKET": "minio-bucket",
				"MINIO_ACCESS_KEY": "minio-access", "MINIO_SECRET_KEY": "minio-secret",
			},
			endpoint: "http://minio.example.com", bucket: "minio-bucket", region: "yaml-region-1",
			accessKey: "minio-access", secretKey: "minio-secret",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// AWS has no standard bucket variable; an explicit generic bucket
			// enables the AWS family without becoming an ambient-credential trap.
			cfg := S3Config{Bucket: "yaml-bucket", Region: "yaml-region-1", configured: true}
			require.NoError(t, cfg.applyEnv(lookupFrom(tc.env)))
			require.Equal(t, tc.endpoint, cfg.Endpoint)
			require.Equal(t, tc.endpoint, cfg.PublicEndpoint)
			require.Equal(t, tc.bucket, cfg.Bucket)
			require.Equal(t, tc.region, cfg.Region)
			require.Equal(t, tc.accessKey, cfg.AccessKeyID)
			require.Equal(t, tc.secretKey, cfg.SecretAccessKey)
			require.NoError(t, cfg.validate())
		})
	}
}

func TestS3ConfigVendorTierOrder(t *testing.T) {
	cfg := S3Config{configured: true}
	require.NoError(t, cfg.applyEnv(lookupFrom(map[string]string{
		"COS_BUCKET":   "cos-bucket",
		"OSS_BUCKET":   "oss-bucket",
		"MINIO_BUCKET": "minio-bucket",
	})))
	require.Equal(t, "cos-bucket", cfg.Bucket)
}

func TestS3ConfigYAMLDefaultsAndZeroGzip(t *testing.T) {
	var cfg S3Config
	require.NoError(t, yaml.Unmarshal([]byte(`
endpoint: http://internal.example.com
public_base_url: https://cdn.example.com/archive
bucket: example-bucket
region: example-region-1
access_key_id: example-access
secret_access_key: example-secret
presign_ttl: 7d
gzip_threshold: 0
`), &cfg))
	require.NoError(t, cfg.applyEnv(lookupFrom(nil)))
	require.Equal(t, 7*24*time.Hour, cfg.PresignTTL)
	require.Zero(t, cfg.GzipThreshold)
	require.Equal(t, cfg.Endpoint, cfg.PublicEndpoint)
	require.Equal(t, "https://cdn.example.com/archive", cfg.PublicBaseURL)
	require.NoError(t, cfg.validate())

	var defaults S3Config
	require.NoError(t, yaml.Unmarshal([]byte(`bucket: example-bucket`), &defaults))
	require.NoError(t, defaults.applyEnv(lookupFrom(nil)))
	require.Equal(t, defaultS3PresignTTL, defaults.PresignTTL)
	require.Equal(t, defaultS3GzipThreshold, defaults.GzipThreshold)
}

func TestS3DetailProxyConfig(t *testing.T) {
	var cfg S3Config
	require.NoError(t, yaml.Unmarshal([]byte(`
bucket: example-bucket
region: example-region-1
access_key_id: example-access
secret_access_key: example-secret
detail_proxy: true
`), &cfg))
	require.True(t, cfg.DetailProxy)
	require.NoError(t, cfg.applyEnv(lookupFrom(map[string]string{"S3_DETAIL_PROXY": "false"})))
	require.False(t, cfg.DetailProxy)

	var envOnly S3Config
	require.NoError(t, envOnly.applyEnv(lookupFrom(map[string]string{"S3_DETAIL_PROXY": "true"})))
	require.True(t, envOnly.DetailProxy)
	require.False(t, envOnly.enabled(), "the proxy switch alone must not enable S3")
	require.NoError(t, envOnly.validate())

	var defaults S3Config
	require.NoError(t, defaults.applyEnv(lookupFrom(nil)))
	require.False(t, defaults.DetailProxy)
}

func TestS3ConfigValidationFailFast(t *testing.T) {
	cfg := S3Config{configured: true}
	err := cfg.validate()
	require.Error(t, err)
	require.Contains(t, err.Error(), "S3_BUCKET")
	require.Contains(t, err.Error(), "S3_REGION")
	require.Contains(t, err.Error(), "S3_ACCESS_KEY_ID")
	require.Contains(t, err.Error(), "S3_SECRET_ACCESS_KEY")

	valid := S3Config{
		Endpoint: "http://internal.example.com", Bucket: "bucket", Region: "region-1",
		AccessKeyID: "access", SecretAccessKey: "secret", PresignTTL: time.Hour,
	}
	require.NoError(t, valid.validate())
	for _, endpoint := range []string{"://", "ftp://example.com", "http://user:password@example.com"} {
		bad := valid
		bad.PublicEndpoint = endpoint
		require.Error(t, bad.validate(), endpoint)
	}
}

func TestS3ConfigPresignTTLRange(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		ttl     time.Duration
		wantErr bool
	}{
		{name: "minimum", value: "1s", ttl: time.Second},
		{name: "maximum", value: "168h", ttl: 168 * time.Hour},
		{name: "below minimum", value: "500ms", ttl: 500 * time.Millisecond, wantErr: true},
		{name: "above maximum", value: "14d", ttl: 14 * 24 * time.Hour, wantErr: true},
		{name: "overflow", value: "200000d", ttl: time.Duration(1<<63 - 1), wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("YAML", func(t *testing.T) {
				var cfg S3Config
				err := yaml.Unmarshal([]byte("presign_ttl: "+tc.value), &cfg)
				if tc.wantErr {
					require.Error(t, err)
					require.Contains(t, err.Error(), "s3.presign_ttl")
					return
				}
				require.NoError(t, err)
				require.Equal(t, tc.ttl, cfg.PresignTTL)
			})
			t.Run("env", func(t *testing.T) {
				var cfg S3Config
				err := cfg.applyEnv(lookupFrom(map[string]string{"S3_PRESIGN_TTL": tc.value}))
				if tc.wantErr {
					require.Error(t, err)
					require.Contains(t, err.Error(), "S3_PRESIGN_TTL")
					return
				}
				require.NoError(t, err)
				require.Equal(t, tc.ttl, cfg.PresignTTL)
			})
			t.Run("validate", func(t *testing.T) {
				cfg := S3Config{
					Bucket: "bucket", Region: "region-1", AccessKeyID: "access",
					SecretAccessKey: "secret", PresignTTL: tc.ttl,
				}
				err := cfg.validate()
				if tc.wantErr {
					require.Error(t, err)
					require.Contains(t, err.Error(), "s3.presign_ttl")
					return
				}
				require.NoError(t, err)
			})
		})
	}
}

func TestS3ConfigRejectsInvalidEnvValues(t *testing.T) {
	for key, value := range map[string]string{
		"S3_USE_PATH_STYLE": "sometimes",
		"S3_PUBLIC_READ":    "perhaps",
		"S3_DETAIL_PROXY":   "perhaps",
		"S3_PRESIGN_TTL":    "forever",
		"S3_GZIP_THRESHOLD": "-1",
	} {
		cfg := S3Config{configured: true}
		err := cfg.applyEnv(lookupFrom(map[string]string{key: value}))
		require.Error(t, err, key)
		require.Contains(t, err.Error(), key)
	}
}
