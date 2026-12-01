package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func envFunc(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestLoadS3Settings(t *testing.T) {
	full := map[string]string{
		"S3_ENDPOINT":          "https://cos.ap-guangzhou.myqcloud.com",
		"S3_BUCKET":            "nanollm-1250000000",
		"S3_REGION":            "ap-guangzhou",
		"S3_ACCESS_KEY_ID":     "AKIDREPLACE",
		"S3_SECRET_ACCESS_KEY": "SECRETREPLACE",
		"S3_PREFIX":            "/nanollm/",
		"S3_USE_PATH_STYLE":    "true",
	}

	cases := []struct {
		name    string
		env     map[string]string
		want    s3Settings
		wantErr string
	}{
		{
			name: "full settings",
			env:  full,
			want: s3Settings{
				Endpoint:        "https://cos.ap-guangzhou.myqcloud.com",
				Bucket:          "nanollm-1250000000",
				Region:          "ap-guangzhou",
				AccessKeyID:     "AKIDREPLACE",
				SecretAccessKey: "SECRETREPLACE",
				Prefix:          "nanollm",
				UsePathStyle:    true,
			},
		},
		{
			name: "credentials are optional",
			env: map[string]string{
				"S3_BUCKET": "bucket",
			},
			want: s3Settings{
				Bucket: "bucket",
				Region: defaultS3Region,
			},
		},
		{
			name:    "bucket is required",
			env:     map[string]string{},
			wantErr: "S3_BUCKET is required",
		},
		{
			name:    "bucket must not contain a path",
			env:     map[string]string{"S3_BUCKET": "bucket/path"},
			wantErr: "S3_BUCKET must be a bucket name without a path",
		},
		{
			name: "credentials must be set together",
			env: map[string]string{
				"S3_BUCKET":        "bucket",
				"S3_ACCESS_KEY_ID": "only-id",
			},
			wantErr: "must be set together",
		},
		{
			name: "invalid path style flag",
			env: map[string]string{
				"S3_BUCKET":         "bucket",
				"S3_USE_PATH_STYLE": "maybe",
			},
			wantErr: "S3_USE_PATH_STYLE must be a boolean",
		},
		{
			name: "endpoint must be absolute",
			env: map[string]string{
				"S3_BUCKET":   "bucket",
				"S3_ENDPOINT": "cos.ap-guangzhou.myqcloud.com",
			},
			wantErr: "S3_ENDPOINT must be an absolute HTTP or HTTPS URL",
		},
		{
			name: "endpoint must not contain user info",
			env: map[string]string{
				"S3_BUCKET":   "bucket",
				"S3_ENDPOINT": "https://user:pass@cos.example.com",
			},
			wantErr: "S3_ENDPOINT must not contain user information",
		},
		{
			name: "prefix is normalized",
			env: map[string]string{
				"S3_BUCKET": "bucket",
				"S3_PREFIX": "//nanollm//prod//",
			},
			want: s3Settings{
				Bucket: "bucket",
				Region: defaultS3Region,
				Prefix: "nanollm/prod",
			},
		},
		{
			name: "parent path prefix is rejected",
			env: map[string]string{
				"S3_BUCKET": "bucket",
				"S3_PREFIX": "a/../b",
			},
			wantErr: "S3_PREFIX must not contain parent path segments",
		},
		{
			name: "empty prefix is allowed",
			env: map[string]string{
				"S3_BUCKET": "bucket",
			},
			want: s3Settings{
				Bucket: "bucket",
				Region: defaultS3Region,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := loadS3Settings(envFunc(tc.env))
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestCallsPrefixFor(t *testing.T) {
	cases := map[string]string{
		"":        "calls/",
		"nanollm": "nanollm/calls/",
		"a/b":     "a/b/calls/",
	}
	for prefix, want := range cases {
		require.Equal(t, want, callsPrefixFor(prefix), "prefix %q", prefix)
	}
}

func TestIsDetailKey(t *testing.T) {
	cases := map[string]bool{
		"nanollm/calls/01J/request.txt":   true,
		"nanollm/calls/01J/response.txt":  true,
		"nanollm/calls/01J/meta.json":     false,
		"nanollm/calls/01J/response.json": false,
		"nanollm/calls/01J/request.json":  false,
		"notresponse.txt":                 false,
	}
	for key, want := range cases {
		require.Equal(t, want, isDetailKey(key), "key %q", key)
	}
}
