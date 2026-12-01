package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testS3SHA = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func testS3Config(endpoint string) S3Config {
	return S3Config{
		Endpoint:        endpoint,
		PublicEndpoint:  endpoint,
		Bucket:          "test-bucket",
		Region:          "test-region-1",
		AccessKeyID:     "test-access-key",
		SecretAccessKey: "test-secret-access-key",
		UsePathStyle:    true,
	}
}

func TestObjectStoreConfig(t *testing.T) {
	t.Run("disabled", func(t *testing.T) {
		store, err := NewObjectStore(S3Config{})
		require.NoError(t, err)
		assert.Nil(t, store)
		assert.Empty(t, store.PublicOrigin())
	})

	t.Run("defaults", func(t *testing.T) {
		cfg := testS3Config("http://internal.example.com")
		cfg.Region = ""
		cfg.PresignTTL = 0
		cfg.GzipThreshold = 0
		cfg.Prefix = "/team//nanollm/"
		store, err := NewObjectStore(cfg)
		require.NoError(t, err)
		require.NotNil(t, store)
		assert.Equal(t, defaultS3Region, store.client.Options().Region)
		assert.Equal(t, defaultS3PresignTTL, store.presignTTL)
		assert.Zero(t, store.gzipThreshold)
		assert.Equal(t, "team/nanollm", store.prefix)
	})

	tests := []struct {
		name   string
		mutate func(*S3Config)
	}{
		{name: "empty bucket", mutate: func(cfg *S3Config) { cfg.Bucket = " " }},
		{name: "bucket slash", mutate: func(cfg *S3Config) { cfg.Bucket = "not/a-bucket" }},
		{name: "access key without secret", mutate: func(cfg *S3Config) { cfg.SecretAccessKey = "" }},
		{name: "secret without access key", mutate: func(cfg *S3Config) { cfg.AccessKeyID = "" }},
		{name: "invalid endpoint", mutate: func(cfg *S3Config) { cfg.Endpoint = "://" }},
		{name: "non HTTP endpoint", mutate: func(cfg *S3Config) { cfg.Endpoint = "ftp://internal.example.com" }},
		{name: "endpoint userinfo", mutate: func(cfg *S3Config) { cfg.Endpoint = "http://user:password@internal.example.com" }},
		{name: "endpoint query", mutate: func(cfg *S3Config) { cfg.Endpoint = "http://internal.example.com?a=b" }},
		{name: "invalid public endpoint", mutate: func(cfg *S3Config) { cfg.PublicEndpoint = "public.example.com" }},
		{name: "public base query", mutate: func(cfg *S3Config) { cfg.PublicBaseURL = "https://cdn.example.com/base?x=1" }},
		{name: "public base userinfo", mutate: func(cfg *S3Config) { cfg.PublicBaseURL = "https://user:password@cdn.example.com/base" }},
		{name: "parent prefix", mutate: func(cfg *S3Config) { cfg.Prefix = "team/../other" }},
		{name: "negative gzip threshold", mutate: func(cfg *S3Config) { cfg.GzipThreshold = -1 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testS3Config("http://internal.example.com")
			tt.mutate(&cfg)
			store, err := NewObjectStore(cfg)
			assert.Error(t, err)
			assert.Nil(t, store)
			if cfg.AccessKeyID != "" {
				assert.NotContains(t, err.Error(), cfg.AccessKeyID)
			}
			if cfg.SecretAccessKey != "" {
				assert.NotContains(t, err.Error(), cfg.SecretAccessKey)
			}
		})
	}
}

func TestObjectStoreFileURLUsesPublicEndpoint(t *testing.T) {
	for _, pathStyle := range []bool{true, false} {
		for _, publicRead := range []bool{true, false} {
			t.Run(fmt.Sprintf("pathStyle=%v/publicRead=%v", pathStyle, publicRead), func(t *testing.T) {
				cfg := testS3Config("http://internal.example.com:9000/internal-base")
				cfg.PublicEndpoint = "https://public.example.com:9443/public-base"
				cfg.UsePathStyle = pathStyle
				cfg.PublicRead = publicRead
				cfg.Prefix = "/team//nanollm/"
				store, err := NewObjectStore(cfg)
				require.NoError(t, err)

				rawURL, err := store.FileURL(context.Background(), testS3SHA)
				require.NoError(t, err)
				assert.NotContains(t, rawURL, "internal.example.com")
				parsed, err := url.Parse(rawURL)
				require.NoError(t, err)
				assert.Equal(t, "https", parsed.Scheme)
				assert.Equal(t, parsed.Scheme+"://"+parsed.Host, store.PublicOrigin())
				if pathStyle {
					assert.Equal(t, "public.example.com:9443", parsed.Host)
					assert.Equal(t, "/public-base/test-bucket/team/nanollm/files/"+testS3SHA, parsed.Path)
				} else {
					assert.Equal(t, "test-bucket.public.example.com:9443", parsed.Host)
					assert.Equal(t, "/public-base/team/nanollm/files/"+testS3SHA, parsed.Path)
				}
				if publicRead {
					assert.Empty(t, parsed.RawQuery)
				} else {
					assert.Equal(t, "604800", parsed.Query().Get("X-Amz-Expires"))
					assert.NotEmpty(t, parsed.Query().Get("X-Amz-Signature"))
				}
			})
		}
	}
}

func TestObjectStorePublicBaseURL(t *testing.T) {
	for _, publicRead := range []bool{true, false} {
		t.Run(fmt.Sprintf("publicRead=%v", publicRead), func(t *testing.T) {
			cfg := testS3Config("http://internal.example.com:9000/private")
			cfg.PublicEndpoint = "https://public.example.com:9443/ignored"
			cfg.PublicBaseURL = "https://cdn.example.com/custom/base/"
			cfg.Prefix = "team/nanollm"
			cfg.PublicRead = publicRead
			store, err := NewObjectStore(cfg)
			require.NoError(t, err)
			signingTime := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
			store.now = func() time.Time { return signingTime }

			rawURL, err := store.FileURL(context.Background(), testS3SHA)
			require.NoError(t, err)
			assert.NotContains(t, rawURL, "internal.example.com")
			assert.NotContains(t, rawURL, "public.example.com")
			assert.NotContains(t, rawURL, "test-bucket")
			parsed, err := url.Parse(rawURL)
			require.NoError(t, err)
			assert.Equal(t, "https", parsed.Scheme)
			assert.Equal(t, "cdn.example.com", parsed.Host)
			assert.Equal(t, "/custom/base/team/nanollm/files/"+testS3SHA, parsed.Path)
			assert.Equal(t, "https://cdn.example.com", store.PublicOrigin())
			if publicRead {
				assert.Empty(t, parsed.RawQuery)
			} else {
				assert.Equal(t, "604800", parsed.Query().Get("X-Amz-Expires"))
				assert.NotEmpty(t, parsed.Query().Get("X-Amz-Signature"))

				// Independently sign the exact expected base+key URL. Any host/path
				// rewrite after signing makes the URLs differ and fails this test.
				unsigned := "https://cdn.example.com/custom/base/team/nanollm/files/" + testS3SHA
				req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, unsigned, nil)
				require.NoError(t, err)
				query := req.URL.Query()
				query.Set("X-Amz-Expires", "604800")
				req.URL.RawQuery = query.Encode()
				credentials, err := store.credentials.Retrieve(context.Background())
				require.NoError(t, err)
				expected, _, err := v4.NewSigner().PresignHTTP(context.Background(), credentials, req, "UNSIGNED-PAYLOAD", "s3", cfg.Region, signingTime)
				require.NoError(t, err)
				assert.Equal(t, expected, rawURL)

				// Negative control: an internal host is never accepted for this URL.
				bad := *parsed
				bad.Host = "internal.example.com:9000"
				assert.Error(t, store.assertPublicURL(&bad))
			}
		})
	}
}

func TestObjectStoreRejectsAmbiguousPublicURLs(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*S3Config)
	}{
		{name: "IDN public endpoint", mutate: func(cfg *S3Config) { cfg.PublicEndpoint = "https://例子.example/archive" }},
		{name: "IDN public base URL", mutate: func(cfg *S3Config) { cfg.PublicBaseURL = "https://例子.example/archive" }},
		{name: "endpoint RawPath", mutate: func(cfg *S3Config) { cfg.PublicEndpoint = "https://public.example.com/archive%2Fprivate" }},
		{name: "base RawPath", mutate: func(cfg *S3Config) { cfg.PublicBaseURL = "https://cdn.example.com/archive%2Fprivate" }},
		{name: "endpoint dot segment", mutate: func(cfg *S3Config) { cfg.PublicEndpoint = "https://public.example.com/archive/./private" }},
		{name: "base parent segment", mutate: func(cfg *S3Config) { cfg.PublicBaseURL = "https://cdn.example.com/archive/../private" }},
		{name: "base encoded dot segment", mutate: func(cfg *S3Config) { cfg.PublicBaseURL = "https://cdn.example.com/archive/%2e/private" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testS3Config("http://internal.example.com")
			cfg.PublicEndpoint = "https://public.example.com"
			tt.mutate(&cfg)
			store, err := NewObjectStore(cfg)
			require.Error(t, err)
			assert.Nil(t, store)
		})
	}
}

func TestObjectStoreRejectsPublicEndpointWithBucketPrefix(t *testing.T) {
	const bucket = "nanollm-1254424054"
	bucketEndpoint := "https://" + bucket + ".cos.ap-guangzhou.myqcloud.com"
	tests := []struct {
		name   string
		mutate func(*S3Config)
	}{
		{name: "virtual-host bucket prefix", mutate: func(cfg *S3Config) {
			cfg.PublicEndpoint = bucketEndpoint
		}},
		{name: "bucket prefix with port", mutate: func(cfg *S3Config) {
			cfg.PublicEndpoint = bucketEndpoint + ":9443"
		}},
		{name: "bucket prefix with base path", mutate: func(cfg *S3Config) {
			cfg.PublicEndpoint = bucketEndpoint + "/archive"
		}},
		{name: "uppercase bucket", mutate: func(cfg *S3Config) {
			cfg.Bucket = "Nanollm-1254424054"
			cfg.PublicEndpoint = bucketEndpoint
		}},
		{name: "uppercase public endpoint host", mutate: func(cfg *S3Config) {
			cfg.PublicEndpoint = "https://NANOLLM-1254424054.cos.ap-guangzhou.myqcloud.com"
		}},
		{name: "inherited internal endpoint", mutate: func(cfg *S3Config) {
			cfg.Endpoint = bucketEndpoint
			cfg.PublicEndpoint = ""
		}},
		{name: "public base URL does not exempt public endpoint", mutate: func(cfg *S3Config) {
			// public_base_url wins URL construction, but public_endpoint still
			// builds the public presign client, so a bucket-prefixed host is
			// ambiguous configuration and fails fast.
			cfg.PublicEndpoint = bucketEndpoint
			cfg.PublicBaseURL = bucketEndpoint
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testS3Config("http://internal.example.com")
			cfg.Bucket = bucket
			cfg.UsePathStyle = false
			tt.mutate(&cfg)
			store, err := NewObjectStore(cfg)
			require.Error(t, err)
			assert.Nil(t, store)
			assert.Contains(t, err.Error(), "already includes bucket")
			assert.Contains(t, err.Error(), "service endpoint")
			assert.Contains(t, err.Error(), "public_base_url")
			assert.NotContains(t, err.Error(), cfg.AccessKeyID)
			assert.NotContains(t, err.Error(), cfg.SecretAccessKey)
		})
	}
}

func TestObjectStoreNormalizesPublicDefaultPorts(t *testing.T) {
	for _, baseURL := range []bool{false, true} {
		for _, publicRead := range []bool{false, true} {
			t.Run(fmt.Sprintf("baseURL=%v/publicRead=%v", baseURL, publicRead), func(t *testing.T) {
				cfg := testS3Config("http://internal.example.com:80/private")
				cfg.PublicEndpoint = "https://public.example.com:443/archive"
				cfg.PublicRead = publicRead
				wantHost := "public.example.com"
				if baseURL {
					cfg.PublicBaseURL = "https://cdn.example.com:443/archive"
					wantHost = "cdn.example.com"
				}
				store, err := NewObjectStore(cfg)
				require.NoError(t, err)
				rawURL, err := store.FileURL(context.Background(), testS3SHA)
				require.NoError(t, err)
				parsed, err := url.Parse(rawURL)
				require.NoError(t, err)
				assert.Equal(t, wantHost, parsed.Host)
				assert.Equal(t, "https://"+wantHost, store.PublicOrigin())
				assert.NotContains(t, rawURL, ":443")
			})
		}
	}
}

func TestObjectStorePublicEndpointAddsBucketExactlyOnce(t *testing.T) {
	const bucket = "nanollm-1254424054"
	for _, publicRead := range []bool{true, false} {
		t.Run(fmt.Sprintf("publicRead=%v", publicRead), func(t *testing.T) {
			cfg := testS3Config("http://cos.ap-guangzhou.myqcloud.com")
			cfg.PublicEndpoint = "https://cos.ap-guangzhou.myqcloud.com"
			cfg.Bucket = bucket
			cfg.Region = "ap-guangzhou"
			cfg.UsePathStyle = false
			cfg.PublicRead = publicRead
			store, err := NewObjectStore(cfg)
			require.NoError(t, err)
			require.NotNil(t, store)

			rawURL, err := store.DetailURL(context.Background(), "calls/123/request.json")
			require.NoError(t, err)
			parsed, err := url.Parse(rawURL)
			require.NoError(t, err)
			assert.Equal(t, "https", parsed.Scheme)
			assert.Equal(t, bucket+".cos.ap-guangzhou.myqcloud.com", parsed.Host)
			assert.Equal(t, "/calls/123/request.json", parsed.Path)
			assert.Equal(t, 1, strings.Count(parsed.Host, bucket), "virtual-host public endpoint must prepend the bucket exactly once")
			assert.NotContains(t, parsed.Host, bucket+"."+bucket)
			assert.Equal(t, "https://"+bucket+".cos.ap-guangzhou.myqcloud.com", store.PublicOrigin())
			assert.Equal(t, publicRead, parsed.Query().Get("X-Amz-Signature") == "")
		})
	}
}

func TestObjectStorePublicBaseURLKeepsBucketExactlyOnce(t *testing.T) {
	const bucket = "nanollm-1254424054"
	baseURL := "https://" + bucket + ".cos.ap-guangzhou.myqcloud.com"
	for _, publicRead := range []bool{true, false} {
		t.Run(fmt.Sprintf("publicRead=%v", publicRead), func(t *testing.T) {
			cfg := testS3Config("http://cos.ap-guangzhou.myqcloud.com")
			cfg.PublicEndpoint = "https://cos.ap-guangzhou.myqcloud.com"
			cfg.PublicBaseURL = baseURL
			cfg.Bucket = bucket
			cfg.Region = "ap-guangzhou"
			cfg.UsePathStyle = false
			cfg.PublicRead = publicRead
			store, err := NewObjectStore(cfg)
			require.NoError(t, err)
			require.NotNil(t, store)

			rawURL, err := store.DetailURL(context.Background(), "calls/123/request.json")
			require.NoError(t, err)
			parsed, err := url.Parse(rawURL)
			require.NoError(t, err)
			assert.Equal(t, "https", parsed.Scheme)
			assert.Equal(t, bucket+".cos.ap-guangzhou.myqcloud.com", parsed.Host)
			assert.Equal(t, "/calls/123/request.json", parsed.Path)
			assert.Equal(t, 1, strings.Count(parsed.Host, bucket), "exact public base URL must include the bucket exactly once")
			assert.NotContains(t, parsed.Host, bucket+"."+bucket)
			assert.Equal(t, baseURL, store.PublicOrigin())
			assert.Equal(t, publicRead, parsed.Query().Get("X-Amz-Signature") == "")
		})
	}
}

func TestObjectStorePathStyleDoesNotPrependBucketToPublicEndpoint(t *testing.T) {
	const bucket = "nanollm-1254424054"
	endpointHost := bucket + ".cos.ap-guangzhou.myqcloud.com"
	for _, publicRead := range []bool{true, false} {
		t.Run(fmt.Sprintf("publicRead=%v", publicRead), func(t *testing.T) {
			cfg := testS3Config("http://internal.example.com")
			// Path-style addressing never prepends the bucket to the host, so an
			// endpoint host that already starts with "<bucket>." is not rejected.
			cfg.PublicEndpoint = "https://" + endpointHost
			cfg.Bucket = bucket
			cfg.Region = "ap-guangzhou"
			cfg.UsePathStyle = true
			cfg.PublicRead = publicRead
			store, err := NewObjectStore(cfg)
			require.NoError(t, err)
			require.NotNil(t, store)

			rawURL, err := store.DetailURL(context.Background(), "calls/123/request.json")
			require.NoError(t, err)
			parsed, err := url.Parse(rawURL)
			require.NoError(t, err)
			assert.Equal(t, endpointHost, parsed.Host)
			assert.Equal(t, "/"+bucket+"/calls/123/request.json", parsed.Path)
			assert.Equal(t, 1, strings.Count(parsed.Host, bucket))
		})
	}
}

func TestObjectStoreFileURLTTL(t *testing.T) {
	cfg := testS3Config("http://internal.example.com")
	cfg.PublicEndpoint = "https://public.example.com"
	cfg.PresignTTL = time.Hour
	store, err := NewObjectStore(cfg)
	require.NoError(t, err)
	rawURL, err := store.FileURL(context.Background(), testS3SHA)
	require.NoError(t, err)
	parsed, err := url.Parse(rawURL)
	require.NoError(t, err)
	assert.Equal(t, "3600", parsed.Query().Get("X-Amz-Expires"))
}

func TestObjectStoreFileURLRejectsInternalPresignHost(t *testing.T) {
	cfg := testS3Config("http://internal.example.com:9000")
	cfg.PublicEndpoint = "https://public.example.com:9443"
	store, err := NewObjectStore(cfg)
	require.NoError(t, err)

	// Negative control: accidentally using the data client for signing must not
	// silently return an unreachable or internally addressed URL.
	store.presign = s3.NewPresignClient(store.client)
	rawURL, err := store.FileURL(context.Background(), testS3SHA)
	require.Error(t, err)
	assert.Empty(t, rawURL)
	assert.Contains(t, err.Error(), "public endpoint host")
	assert.NotContains(t, err.Error(), cfg.AccessKeyID)
	assert.NotContains(t, err.Error(), cfg.SecretAccessKey)
}

func TestObjectStoreDetailURLUsesPublicHostWithoutReading(t *testing.T) {
	cfg := testS3Config("http://internal.example.com:9000/internal-base")
	cfg.PublicEndpoint = "https://public.example.com:9443/public-base"
	cfg.Prefix = "team/nanollm"
	store, err := NewObjectStore(cfg)
	require.NoError(t, err)

	rawURL, err := store.DetailURL(context.Background(), "calls/42/request.json")
	require.NoError(t, err)
	assert.NotContains(t, rawURL, "internal.example.com")
	parsed, err := url.Parse(rawURL)
	require.NoError(t, err)
	assert.Equal(t, "public.example.com:9443", parsed.Host)
	assert.Equal(t, "/public-base/test-bucket/team/nanollm/calls/42/request.json", parsed.Path)
	assert.NotEmpty(t, parsed.Query().Get("X-Amz-Signature"))

	// Signing through the internal data client is a hard error, not a silently
	// unreachable browser URL. DetailURL itself performs no object GET.
	store.presign = s3.NewPresignClient(store.client)
	rawURL, err = store.DetailURL(context.Background(), "calls/42/request.json")
	require.Error(t, err)
	assert.Empty(t, rawURL)
	assert.Contains(t, err.Error(), "public endpoint host")
}

func TestObjectStorePublicURLIPv4UsesPathStyle(t *testing.T) {
	cfg := testS3Config("http://127.0.0.1:9000")
	cfg.UsePathStyle = false
	cfg.PublicRead = true
	store, err := NewObjectStore(cfg)
	require.NoError(t, err)
	rawURL, err := store.FileURL(context.Background(), testS3SHA)
	require.NoError(t, err)
	parsed, err := url.Parse(rawURL)
	require.NoError(t, err)
	assert.Equal(t, "127.0.0.1:9000", parsed.Host)
	assert.Equal(t, "/test-bucket/files/"+testS3SHA, parsed.Path)
}

func TestObjectStoreLocalhostAddressingUsesConfiguredStyle(t *testing.T) {
	for _, pathStyle := range []bool{false, true} {
		for _, publicRead := range []bool{false, true} {
			t.Run(fmt.Sprintf("pathStyle=%v/publicRead=%v", pathStyle, publicRead), func(t *testing.T) {
				cfg := testS3Config("http://localhost:9000")
				cfg.UsePathStyle = pathStyle
				cfg.PublicRead = publicRead
				store, err := NewObjectStore(cfg)
				require.NoError(t, err)
				rawURL, err := store.FileURL(context.Background(), testS3SHA)
				require.NoError(t, err)
				parsed, err := url.Parse(rawURL)
				require.NoError(t, err)
				wantHost := "test-bucket.localhost:9000"
				wantPath := "/files/" + testS3SHA
				if pathStyle {
					wantHost = "localhost:9000"
					wantPath = "/test-bucket/files/" + testS3SHA
				}
				assert.Equal(t, wantHost, parsed.Host)
				assert.Equal(t, wantPath, parsed.Path)
				assert.Equal(t, "http://"+wantHost, store.PublicOrigin())
				assert.Equal(t, publicRead, parsed.Query().Get("X-Amz-Signature") == "")
			})
		}
	}
}

func TestObjectStorePutJSONAndGet(t *testing.T) {
	useTestSpoolDir(t)
	backend := newTestS3Backend("test-bucket")
	server := httptest.NewServer(backend)
	defer server.Close()
	cfg := testS3Config(server.URL)
	cfg.Prefix = "/team//nanollm/"
	cfg.GzipThreshold = 128
	store, err := NewObjectStore(cfg)
	require.NoError(t, err)

	body := bytes.Repeat([]byte(`{"message":"a repetitive call detail"}`), 100)
	storedBytes, err := store.PutJSON(context.Background(), "/calls//42/./response.json", body)
	require.NoError(t, err)
	assert.Positive(t, storedBytes)
	assert.Less(t, storedBytes, int64(len(body)))

	object := backend.object(t, "team/nanollm/calls/42/response.json")
	assert.Equal(t, "application/json", object.contentType)
	assert.Equal(t, "gzip", object.contentEncoding)
	assert.Equal(t, storedBytes, int64(len(object.body)))
	assert.False(t, object.streamed, "one-pass gzip is measured on disk for S3 providers requiring Content-Length")
	gzipReader, err := gzip.NewReader(bytes.NewReader(object.body))
	require.NoError(t, err)
	uncompressed, err := io.ReadAll(gzipReader)
	require.NoError(t, err)
	require.NoError(t, gzipReader.Close())
	assert.Equal(t, body, uncompressed)

	reader, err := store.Get(context.Background(), "calls/42/response.json")
	require.NoError(t, err)
	got, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.NoError(t, reader.Close())
	assert.Equal(t, body, got)
}

func TestObjectStorePutTextContentTypeWithAndWithoutGzip(t *testing.T) {
	useTestSpoolDir(t)
	backend := newTestS3Backend("test-bucket")
	server := httptest.NewServer(backend)
	defer server.Close()
	cfg := testS3Config(server.URL)
	cfg.GzipThreshold = 128
	store, err := NewObjectStore(cfg)
	require.NoError(t, err)

	small := []byte("data: {\"ok\":true}\n\n")
	_, err = store.PutText(context.Background(), "calls/1/response.txt", small)
	require.NoError(t, err)
	assert.Equal(t, small, backend.object(t, "calls/1/response.txt").body)
	assert.Equal(t, "text/plain; charset=utf-8", backend.object(t, "calls/1/response.txt").contentType)
	assert.Empty(t, backend.object(t, "calls/1/response.txt").contentEncoding)

	large := bytes.Repeat([]byte("data: {\"text\":\"repeat\"}\n\n"), 20)
	_, err = store.PutTextReader(context.Background(), "calls/2/response.txt", bytes.NewReader(large), int64(len(large)))
	require.NoError(t, err)
	object := backend.object(t, "calls/2/response.txt")
	assert.Equal(t, "text/plain; charset=utf-8", object.contentType)
	assert.Equal(t, "gzip", object.contentEncoding)
	reader, err := store.Get(context.Background(), "calls/2/response.txt")
	require.NoError(t, err)
	got, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.NoError(t, reader.Close())
	assert.Equal(t, large, got)
}

func TestObjectStorePutJSONBelowThreshold(t *testing.T) {
	backend := newTestS3Backend("test-bucket")
	server := httptest.NewServer(backend)
	defer server.Close()
	cfg := testS3Config(server.URL)
	cfg.GzipThreshold = 1024
	store, err := NewObjectStore(cfg)
	require.NoError(t, err)

	body := []byte(`{"ok":true}`)
	storedBytes, err := store.PutJSON(context.Background(), "calls/1/request.json", body)
	require.NoError(t, err)
	assert.Equal(t, int64(len(body)), storedBytes)
	object := backend.object(t, "calls/1/request.json")
	assert.Equal(t, body, object.body)
	assert.Empty(t, object.contentEncoding)
	assert.False(t, object.streamed)

	reader, err := store.Get(context.Background(), "calls/1/request.json")
	require.NoError(t, err)
	got, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.NoError(t, reader.Close())
	assert.Equal(t, body, got)
}

func TestObjectStorePutJSONReaderUnknownLengthHonorsThreshold(t *testing.T) {
	useTestSpoolDir(t)
	backend := newTestS3Backend("test-bucket")
	server := httptest.NewServer(backend)
	defer server.Close()
	cfg := testS3Config(server.URL)
	cfg.GzipThreshold = 128
	store, err := NewObjectStore(cfg)
	require.NoError(t, err)

	small := []byte(`{"ok":true}`)
	storedBytes, err := store.PutJSONReader(context.Background(), "calls/small.json", io.LimitReader(bytes.NewReader(small), int64(len(small))), -1)
	require.NoError(t, err)
	assert.Equal(t, int64(len(small)), storedBytes)
	assert.Empty(t, backend.object(t, "calls/small.json").contentEncoding)

	large := bytes.Repeat([]byte(`{"message":"repeat"}`), 20)
	storedBytes, err = store.PutJSONReader(context.Background(), "calls/large.json", io.LimitReader(bytes.NewReader(large), int64(len(large))), -1)
	require.NoError(t, err)
	assert.Positive(t, storedBytes)
	object := backend.object(t, "calls/large.json")
	assert.Equal(t, "gzip", object.contentEncoding)
	reader, err := store.Get(context.Background(), "calls/large.json")
	require.NoError(t, err)
	got, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.NoError(t, reader.Close())
	assert.Equal(t, large, got)
}

func TestObjectStorePutLargeOnePassStream(t *testing.T) {
	useTestSpoolDir(t)
	backend := newTestS3Backend("test-bucket")
	server := httptest.NewServer(backend)
	defer server.Close()
	store, err := NewObjectStore(testS3Config(server.URL))
	require.NoError(t, err)

	body := bytes.Repeat([]byte("0123456789abcdef"), (8<<20)/16+1)
	// Hide both the concrete bytes.Reader and its length from Put: the SDK sees
	// only a one-pass stream and must not buffer or seek it.
	bodyReader := io.LimitReader(bytes.NewReader(body), int64(len(body)))
	require.NoError(t, store.Put(context.Background(), "calls/large/request.bin", "application/octet-stream", bodyReader, -1))
	object := backend.object(t, "calls/large/request.bin")
	assert.False(t, object.streamed, "the one-pass source is spooled and uploaded with Content-Length")
	assert.GreaterOrEqual(t, len(object.body), 8<<20)
	assert.Equal(t, body, object.body)
}

func TestObjectStorePutFileDeduplicates(t *testing.T) {
	backend := newTestS3Backend("test-bucket")
	server := httptest.NewServer(backend)
	defer server.Close()
	store, err := NewObjectStore(testS3Config(server.URL))
	require.NoError(t, err)

	body := []byte("a content-addressed attachment")
	sha := fmt.Sprintf("%x", sha256.Sum256(body))
	require.NoError(t, store.PutFile(context.Background(), sha, "image/png", bytes.NewReader(body), int64(len(body))))
	require.NoError(t, store.PutFile(context.Background(), sha, "text/html", bytes.NewReader(body), int64(len(body))))
	assert.Equal(t, 2, backend.methodCount("PUT"))
	assert.Equal(t, 2, backend.methodCount("conditional PUT"))
	assert.Zero(t, backend.methodCount("HEAD"), "content addressing uses If-None-Match instead of HEAD+PUT")
	object := backend.object(t, "files/"+sha)
	assert.Equal(t, body, object.body)
	assert.Equal(t, "image/png", object.contentType)
	assert.Empty(t, object.contentDisposition)
}

func TestObjectStorePutFileForcesUnsafeMIMEAttachment(t *testing.T) {
	for _, mime := range []string{"image/svg+xml", "text/html", "text/plain", "application/json", "image/tiff", ""} {
		t.Run(mime, func(t *testing.T) {
			backend := newTestS3Backend("test-bucket")
			server := httptest.NewServer(backend)
			defer server.Close()
			store, err := NewObjectStore(testS3Config(server.URL))
			require.NoError(t, err)

			body := []byte("client supplied bytes for " + mime)
			sha := fmt.Sprintf("%x", sha256.Sum256(body))
			require.NoError(t, store.PutFile(context.Background(), sha, mime, bytes.NewReader(body), int64(len(body))))
			object := backend.object(t, "files/"+sha)
			assert.Equal(t, "application/octet-stream", object.contentType)
			assert.Equal(t, "attachment", object.contentDisposition)
		})
	}
}

func TestObjectStoreGetMissing(t *testing.T) {
	backend := newTestS3Backend("test-bucket")
	server := httptest.NewServer(backend)
	defer server.Close()
	store, err := NewObjectStore(testS3Config(server.URL))
	require.NoError(t, err)

	reader, err := store.Get(context.Background(), "calls/missing/response.json")
	assert.Nil(t, reader)
	require.ErrorIs(t, err, ErrS3Missing)
}

func TestObjectStoreRejectsParentKeys(t *testing.T) {
	store, err := NewObjectStore(testS3Config("http://internal.example.com"))
	require.NoError(t, err)
	assert.Error(t, store.Put(context.Background(), "../escape", "text/plain", strings.NewReader("x"), 1))
	reader, err := store.Get(context.Background(), "calls/../../escape")
	assert.Nil(t, reader)
	assert.Error(t, err)
	assert.Error(t, store.PutFile(context.Background(), "invalid", "text/plain", strings.NewReader("x"), 1))
	_, err = store.FileURL(context.Background(), "../escape")
	assert.Error(t, err)
	_, err = store.DetailURL(context.Background(), "calls/../../escape")
	assert.Error(t, err)
}

func TestObjectStoreErrorsRedactCredentials(t *testing.T) {
	cfg := testS3Config("")
	cfg.AccessKeyID = "visible-access-key"
	cfg.SecretAccessKey = "visible-secret-key"
	backend := newTestS3Backend("test-bucket")
	backend.failPutMessage = "failed for visible-access-key and visible-secret-key"
	server := httptest.NewServer(backend)
	defer server.Close()
	cfg.Endpoint = server.URL
	cfg.PublicEndpoint = server.URL
	store, err := NewObjectStore(cfg)
	require.NoError(t, err)

	err = store.Put(context.Background(), "calls/1/request.json", "application/json", strings.NewReader("{}"), 2)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), cfg.AccessKeyID)
	assert.NotContains(t, err.Error(), cfg.SecretAccessKey)
	assert.Contains(t, err.Error(), "[REDACTED]")
}

type testS3Object struct {
	body               []byte
	contentType        string
	contentEncoding    string
	contentDisposition string
	streamed           bool
}

type testS3Backend struct {
	bucket         string
	mu             sync.Mutex
	objects        map[string]testS3Object
	counts         map[string]int
	failPutMessage string
}

func newTestS3Backend(bucket string) *testS3Backend {
	return &testS3Backend{
		bucket:  bucket,
		objects: make(map[string]testS3Object),
		counts:  make(map[string]int),
	}
}

func (b *testS3Backend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	b.counts[r.Method]++
	if r.Method == http.MethodPut && r.Header.Get("If-None-Match") == "*" {
		b.counts["conditional PUT"]++
	}
	b.mu.Unlock()
	prefix := "/" + b.bucket + "/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		http.Error(w, "unexpected path", http.StatusNotFound)
		return
	}
	key := strings.TrimPrefix(r.URL.Path, prefix)
	switch r.Method {
	case http.MethodHead:
		b.mu.Lock()
		_, ok := b.objects[key]
		b.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("ETag", `"test-etag"`)
		w.WriteHeader(http.StatusOK)
	case http.MethodPut:
		if r.Header.Get("If-None-Match") == "*" {
			b.mu.Lock()
			_, exists := b.objects[key]
			b.mu.Unlock()
			if exists {
				w.Header().Set("Content-Type", "application/xml")
				w.WriteHeader(http.StatusPreconditionFailed)
				_, _ = io.WriteString(w, `<Error><Code>PreconditionFailed</Code><Message>object exists</Message></Error>`)
				return
			}
		}
		b.mu.Lock()
		failMessage := b.failPutMessage
		b.mu.Unlock()
		if failMessage != "" {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprintf(w, `<Error><Code>InvalidRequest</Code><Message>%s</Message></Error>`, failMessage)
			return
		}
		rawBody, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		body := rawBody
		if strings.Contains(strings.ToLower(r.Header.Get("Content-Encoding")), "aws-chunked") {
			body, err = decodeTestAWSChunked(rawBody)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		encodings := strings.Split(r.Header.Get("Content-Encoding"), ",")
		kept := encodings[:0]
		for _, encoding := range encodings {
			encoding = strings.TrimSpace(encoding)
			if encoding != "" && !strings.EqualFold(encoding, "aws-chunked") {
				kept = append(kept, encoding)
			}
		}
		b.mu.Lock()
		b.objects[key] = testS3Object{
			body:               body,
			contentType:        r.Header.Get("Content-Type"),
			contentEncoding:    strings.Join(kept, ","),
			contentDisposition: r.Header.Get("Content-Disposition"),
			streamed:           r.ContentLength < 0,
		}
		b.mu.Unlock()
		w.Header().Set("ETag", `"test-etag"`)
		w.WriteHeader(http.StatusOK)
	case http.MethodGet:
		b.mu.Lock()
		object, ok := b.objects[key]
		b.mu.Unlock()
		if !ok {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `<Error><Code>NoSuchKey</Code><Message>missing</Message></Error>`)
			return
		}
		w.Header().Set("Content-Type", object.contentType)
		if object.contentEncoding != "" {
			w.Header().Set("Content-Encoding", object.contentEncoding)
		}
		if object.contentDisposition != "" {
			w.Header().Set("Content-Disposition", object.contentDisposition)
		}
		w.Header().Set("ETag", `"test-etag"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(object.body)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (b *testS3Backend) object(t *testing.T, key string) testS3Object {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	object, ok := b.objects[key]
	require.True(t, ok, "object %q was not stored", key)
	return object
}

func (b *testS3Backend) methodCount(method string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.counts[method]
}

func decodeTestAWSChunked(body []byte) ([]byte, error) {
	reader := bufio.NewReader(bytes.NewReader(body))
	var decoded bytes.Buffer
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return nil, err
		}
		sizeText := strings.TrimSpace(strings.SplitN(line, ";", 2)[0])
		size, err := strconv.ParseUint(sizeText, 16, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid aws-chunked size %q: %w", sizeText, err)
		}
		if size == 0 {
			for {
				line, err = reader.ReadString('\n')
				if err != nil {
					return nil, err
				}
				if strings.TrimSpace(line) == "" {
					return decoded.Bytes(), nil
				}
			}
		}
		if _, err := io.CopyN(&decoded, reader, int64(size)); err != nil {
			return nil, err
		}
		crlf := make([]byte, 2)
		if _, err := io.ReadFull(reader, crlf); err != nil {
			return nil, err
		}
		if string(crlf) != "\r\n" {
			return nil, fmt.Errorf("invalid aws-chunked terminator %q", crlf)
		}
	}
}
