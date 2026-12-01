package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/stretchr/testify/require"
)

const (
	testRustFSRootUser     = "nanollm-test-root"
	testRustFSRootPassword = "nanollm-test-only-password"
)

// TestRustFSRealEndToEnd is opt-in because it starts a disposable Docker
// container and volume. NANOLLM_TEST_S3_IMAGE can select a RustFS mirror.
func TestRustFSRealEndToEnd(t *testing.T) {
	if os.Getenv("NANOLLM_TEST_S3") != "1" {
		t.Skip("set NANOLLM_TEST_S3=1 to start a disposable RustFS container")
	}
	ctx := context.Background()
	endpoint, s3Client, bucket := startTestRustFS(t, ctx)
	cfg := testS3Config(endpoint)
	cfg.Bucket = bucket
	cfg.Region = "us-east-1"
	cfg.AccessKeyID = testRustFSRootUser
	cfg.SecretAccessKey = testRustFSRootPassword
	cfg.Prefix = "integration"
	cfg.GzipThreshold = 128
	store, err := NewObjectStore(cfg)
	require.NoError(t, err)

	t.Run("put get presign dedup and stream", func(t *testing.T) {
		raw := bytes.Repeat([]byte(`{"message":"compressible detail"}`), 100)
		_, err := store.PutText(ctx, "calls/check/response.txt", raw)
		require.NoError(t, err)
		reader, err := store.Get(ctx, "calls/check/response.txt")
		require.NoError(t, err)
		got, err := io.ReadAll(reader)
		require.NoError(t, err)
		require.NoError(t, reader.Close())
		require.Equal(t, raw, got)
		info, err := s3Client.HeadObject(ctx, &awss3.HeadObjectInput{
			Bucket: aws.String(bucket), Key: aws.String("integration/calls/check/response.txt"),
		})
		require.NoError(t, err)
		require.Equal(t, "text/plain; charset=utf-8", aws.ToString(info.ContentType))
		require.Equal(t, "gzip", aws.ToString(info.ContentEncoding))

		png, _, sha := testPNG()
		require.NoError(t, store.PutFile(ctx, sha, "image/png", bytes.NewReader(png), int64(len(png))))
		require.NoError(t, store.PutFile(ctx, sha, "image/png", bytes.NewReader(png), int64(len(png))))
		require.Equal(t, 1, countRustFSObjects(ctx, t, s3Client, bucket, "integration/files/"+sha))
		fileURL, err := store.FileURL(ctx, sha)
		require.NoError(t, err)
		assertHTTPBody(t, fileURL, http.StatusOK, png)

		large := bytes.Repeat([]byte("streamed-large-body"), 8<<20/len("streamed-large-body")+1)
		reader = io.NopCloser(io.LimitReader(bytes.NewReader(large), int64(len(large))))
		require.NoError(t, store.Put(ctx, "calls/check/large.json", "application/json", reader, -1))
		info, err = s3Client.HeadObject(ctx, &awss3.HeadObjectInput{
			Bucket: aws.String(bucket),
			Key:    aws.String("integration/calls/check/large.json"),
		})
		require.NoError(t, err)
		require.Equal(t, int64(len(large)), aws.ToInt64(info.ContentLength))
	})

	t.Run("public base URL presign without bucket path", func(t *testing.T) {
		parsedEndpoint, err := url.Parse(endpoint)
		require.NoError(t, err)
		baseStore := *store
		baseStore.publicBaseURL = &url.URL{Scheme: "http", Host: bucket + ".localhost:" + parsedEndpoint.Port()}
		baseStore.publicRead = false
		_, _, sha := testPNG()
		rawURL, err := baseStore.FileURL(ctx, sha)
		require.NoError(t, err)
		parsed, err := url.Parse(rawURL)
		require.NoError(t, err)
		require.Equal(t, bucket+".localhost:"+parsedEndpoint.Port(), parsed.Host)
		require.Equal(t, "/integration/files/"+sha, parsed.Path)
		require.NotContains(t, parsed.Path, bucket)
		png, _, _ := testPNG()
		assertHTTPBodyViaEndpoint(t, rawURL, parsedEndpoint.Host, http.StatusOK, png)
	})

	t.Run("real proxy slim index admin and public image", func(t *testing.T) {
		_, b64, sha := testPNG()
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"data":[{"b64_json":%q}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`, b64)
		}))
		defer upstream.Close()
		db := openCallLoggerTestDB(t)
		logger := newAsyncGormCallLogger(db, store)
		t.Cleanup(logger.Close)
		cfg := cfgFast(Provider{Name: "primary", Model: "upstream-model", OpenAICompletions: ep(upstream.URL)})
		cfg.Admin = AdminConfig{Username: "admin", PasswordScrypt: testAdminSecretScrypt, SecretKey: "test-admin-secret-key"}
		handler := NewServer(cfg, logger, db, store).Handler()
		proxy := httptest.NewServer(handler)
		defer proxy.Close()

		req, err := http.NewRequest(http.MethodPost, proxy.URL+"/api.openai.com/v1/chat/completions", strings.NewReader(`{"model":"fast","messages":[]}`))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+testAPIKey)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		clientBody, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, http.StatusOK, resp.StatusCode)
		require.Contains(t, string(clientBody), b64, "proxy pass-through must remain byte-compatible")
		logger.Close() // production shutdown drains accepted archive jobs

		var call LLMCallIndex
		require.NoError(t, db.First(&call).Error)
		require.NotEmpty(t, call.ID)
		require.Equal(t, "fast", call.Model)
		require.Equal(t, "upstream-model", call.ProviderModel)
		require.Equal(t, int64(3), call.InputTokens)
		require.Equal(t, int64(1), call.OutputTokens)
		require.Equal(t, 1, call.FileCount)
		require.False(t, call.S3Missing)
		require.Equal(t, callObjectPrefix(call.CreatedAt, call.ID), call.S3Prefix)
		for _, suffix := range []string{"/request.txt", "/response.txt", "/meta.json"} {
			require.Equal(t, 1, countRustFSObjects(ctx, t, s3Client, bucket, "integration/"+call.S3Prefix+suffix))
		}
		require.Equal(t, 1, countRustFSObjects(ctx, t, s3Client, bucket, "integration/files/"+sha))

		adminReq, err := http.NewRequest(http.MethodGet, proxy.URL+"/calls/"+call.ID, nil)
		require.NoError(t, err)
		addAdminTestCookie(adminReq, cfg)
		adminResp, err := http.DefaultClient.Do(adminReq)
		require.NoError(t, err)
		adminBody, err := io.ReadAll(adminResp.Body)
		require.NoError(t, err)
		require.NoError(t, adminResp.Body.Close())
		require.Equal(t, http.StatusOK, adminResp.StatusCode, string(adminBody))
		t.Logf("real RustFS detail HTML metadata response: %d bytes", len(adminBody))
		require.Less(t, len(adminBody), 8<<10)
		require.NotContains(t, string(adminBody), b64, "admin HTML must not contain response bytes")
		require.NotContains(t, string(adminBody), `"messages"`, "admin HTML must not contain request bytes")
		require.Contains(t, string(adminBody), sha)
		require.Contains(t, string(adminBody), "127.0.0.1")
		require.Contains(t, adminResp.Header.Get("Content-Security-Policy"), "connect-src 'self' http://127.0.0.1:")
		page := decodeAdminInitialJSON(t, string(adminBody))
		require.Equal(t, "detail", page.Page)
		require.True(t, page.Detail.Direct)
		require.NotEmpty(t, page.Detail.RequestURL)
		require.NotEmpty(t, page.Detail.ResponseURL)
		require.Len(t, page.Detail.Files, 1)

		// Simulate the browser's direct object-storage fetches. Go's default
		// transport transparently decompresses archived gzip JSON as fetch does.
		detailResp, err := http.DefaultClient.Get(page.Detail.RequestURL)
		require.NoError(t, err)
		archivedRequest, err := io.ReadAll(detailResp.Body)
		require.NoError(t, err)
		require.NoError(t, detailResp.Body.Close())
		require.Equal(t, http.StatusOK, detailResp.StatusCode)
		require.JSONEq(t, `{"model":"upstream-model","messages":[]}`, string(archivedRequest))
		detailResp, err = http.DefaultClient.Get(page.Detail.ResponseURL)
		require.NoError(t, err)
		archivedResponse, err := io.ReadAll(detailResp.Body)
		require.NoError(t, err)
		require.NoError(t, detailResp.Body.Close())
		require.Equal(t, http.StatusOK, detailResp.StatusCode)
		require.Contains(t, string(archivedResponse), filePlaceholder(sha))
		require.NotContains(t, string(archivedResponse), b64)

		parsed, err := url.Parse(page.Detail.Files[0].URL)
		require.NoError(t, err)
		require.Equal(t, strings.TrimPrefix(endpoint, "http://"), parsed.Host)
		png, _, _ := testPNG()
		assertHTTPBody(t, page.Detail.Files[0].URL, http.StatusOK, png)
	})

	for _, tc := range []struct {
		mode string
		raw  string
	}{
		{mode: responseModeSSE, raw: "data: {\"choices\":[{\"delta\":{\"content\":\"raw sse\"}}]}\n\ndata: [DONE]\n\n"},
		{mode: responseModeNDJSON, raw: "{\"message\":{\"content\":\"raw ndjson\"},\"done\":false}\n{\"done\":true}\n"},
	} {
		t.Run("real raw "+tc.mode+" text archive", func(t *testing.T) {
			db := openCallLoggerTestDB(t)
			logger := newGormCallLogger(db, store)
			logger.Record(CallRecord{
				Model: "fast", ResponseMode: tc.mode, HTTPStatus: http.StatusOK,
				RequestJSON:  []byte(`{"model":"fast","stream":true}`),
				ResponseJSON: []byte(tc.raw), ResponseSize: int64(len(tc.raw)),
			})

			var call LLMCallIndex
			require.NoError(t, db.First(&call).Error)
			require.Equal(t, tc.mode, call.ResponseMode)
			reader, err := store.Get(ctx, call.S3Prefix+"/response.txt")
			require.NoError(t, err)
			archived, err := io.ReadAll(reader)
			require.NoError(t, err)
			require.NoError(t, reader.Close())
			require.Equal(t, tc.raw, string(archived), "archive must preserve every raw stream byte")
			require.Equal(t, 0, countRustFSObjects(ctx, t, s3Client, bucket, "integration/"+call.S3Prefix+"/response.json"))
			info, err := s3Client.HeadObject(ctx, &awss3.HeadObjectInput{
				Bucket: aws.String(bucket), Key: aws.String("integration/" + call.S3Prefix + "/response.txt"),
			})
			require.NoError(t, err)
			require.Equal(t, "text/plain; charset=utf-8", aws.ToString(info.ContentType))
		})
	}
}

func TestProxyRealS3OutageStillSucceeds(t *testing.T) {
	dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	deadEndpoint := dead.URL
	dead.Close()
	store, err := NewObjectStore(testS3Config(deadEndpoint))
	require.NoError(t, err)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true,"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
	}))
	defer upstream.Close()
	db := openCallLoggerTestDB(t)
	logger := newAsyncGormCallLogger(db, store)
	t.Cleanup(logger.Close)
	cfg := cfgFast(Provider{Name: "primary", OpenAICompletions: ep(upstream.URL)})
	req := httptest.NewRequest(http.MethodPost, "/api.openai.com/v1/chat/completions", strings.NewReader(`{"model":"fast"}`))
	req.Header.Set("Authorization", "Bearer "+testAPIKey)
	rec := httptest.NewRecorder()
	NewServer(cfg, logger, db, store).Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.JSONEq(t, `{"ok":true,"usage":{"prompt_tokens":1,"completion_tokens":1}}`, rec.Body.String())
	logger.Close()
	var call LLMCallIndex
	require.NoError(t, db.First(&call).Error)
	require.True(t, call.S3Missing)
	require.Empty(t, call.Error)

	adminReq := httptest.NewRequest(http.MethodGet, "/calls/"+call.ID, nil)
	adminReq.SetPathValue("id", call.ID)
	adminRec := httptest.NewRecorder()
	NewServer(adminTestCfg(), nil, db, store).handleAdminCall(adminRec, adminReq)
	require.Equal(t, http.StatusBadGateway, adminRec.Code)
	require.Contains(t, adminRec.Body.String(), "object storage unavailable")
}

func startTestRustFS(t *testing.T, ctx context.Context) (endpoint string, client *awss3.Client, bucket string) {
	t.Helper()
	docker, err := exec.LookPath("docker")
	require.NoError(t, err)
	image := os.Getenv("NANOLLM_TEST_S3_IMAGE")
	if image == "" {
		image = "127.0.0.1:5001/superhive/rustfs:1.0.0"
	}
	name := fmt.Sprintf("nanollm-rustfs-e2e-%d-%d", os.Getpid(), time.Now().UnixNano())
	volume := name + "-data"
	t.Cleanup(func() {
		_ = exec.Command(docker, "rm", "-f", name).Run()
		_ = exec.Command(docker, "volume", "rm", volume).Run()
	})
	require.NoError(t, exec.Command(docker, "volume", "create", volume).Run())
	runCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	args := []string{"run", "--rm", "-d",
		"--name", name,
		"--mount", "type=volume,source=" + volume + ",destination=/data",
		"-p", "127.0.0.1::9000",
		"-e", "RUSTFS_ACCESS_KEY=" + testRustFSRootUser,
		"-e", "RUSTFS_SECRET_KEY=" + testRustFSRootPassword,
		"-e", "RUSTFS_ADDRESS=:9000",
		"-e", "RUSTFS_CONSOLE_ENABLE=false",
		"-e", "RUSTFS_SERVER_DOMAINS=localhost",
		"-e", "RUSTFS_OBS_LOGGER_LEVEL=error",
		image,
		"/data",
	}
	cmd := exec.CommandContext(runCtx, docker, args...)
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, strings.TrimSpace(string(output)))
	portOutput, err := exec.Command(docker, "port", name, "9000/tcp").Output()
	require.NoError(t, err)
	var port string
	for _, line := range strings.Split(strings.TrimSpace(string(portOutput)), "\n") {
		if host, p, err := net.SplitHostPort(strings.TrimSpace(line)); err == nil && host == "127.0.0.1" {
			port = p
			break
		}
	}
	require.NotEmpty(t, port)
	endpoint = "http://127.0.0.1:" + port

	// RustFS reports readiness only after storage and IAM are available. The
	// probe is unauthenticated and does not substitute an S3 success response.
	httpClient := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(time.Minute)
	for {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/health/ready", nil)
		require.NoError(t, reqErr)
		resp, healthErr := httpClient.Do(req)
		if healthErr == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
			healthErr = fmt.Errorf("RustFS readiness returned HTTP %d", resp.StatusCode)
		}
		if time.Now().After(deadline) {
			require.NoError(t, healthErr, "RustFS did not become ready")
		}
		time.Sleep(200 * time.Millisecond)
	}
	client = awss3.NewFromConfig(aws.Config{
		Credentials:  credentials.NewStaticCredentialsProvider(testRustFSRootUser, testRustFSRootPassword, ""),
		Region:       "us-east-1",
		BaseEndpoint: aws.String(endpoint),
	}, func(options *awss3.Options) {
		options.UsePathStyle = true
	})
	bucket = fmt.Sprintf("nanollm-e2e-%d", time.Now().UnixNano())
	_, err = client.CreateBucket(ctx, &awss3.CreateBucketInput{Bucket: aws.String(bucket)})
	require.NoError(t, err)
	return endpoint, client, bucket
}

func countRustFSObjects(ctx context.Context, t *testing.T, client *awss3.Client, bucket, prefix string) int {
	t.Helper()
	count := 0
	paginator := awss3.NewListObjectsV2Paginator(client, &awss3.ListObjectsV2Input{
		Bucket: aws.String(bucket),
		Prefix: aws.String(prefix),
	})
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		require.NoError(t, err)
		for _, object := range page.Contents {
			key := aws.ToString(object.Key)
			if key == prefix || strings.HasSuffix(prefix, "/") || strings.HasPrefix(key, strings.TrimSuffix(prefix, "/")+"/") {
				count++
			}
		}
	}
	return count
}

func assertHTTPBody(t *testing.T, rawURL string, status int, expected []byte) {
	t.Helper()
	resp, err := http.DefaultClient.Get(rawURL)
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, status, resp.StatusCode)
	require.Equal(t, expected, body)
}

func assertHTTPBodyViaEndpoint(t *testing.T, rawURL, endpoint string, status int, expected []byte) {
	t.Helper()
	dialer := &net.Dialer{}
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, endpoint)
		},
	}}
	resp, err := client.Get(rawURL)
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, status, resp.StatusCode, string(body))
	require.Equal(t, expected, body)
}

func TestCallMetaJSONShape(t *testing.T) {
	// Guard the manifest contract consumed by the admin viewer independently of
	// the Docker integration test.
	raw, err := json.Marshal(callMeta{Call: LLMCallIndex{ID: "01J4ZQ7K6N4W8F3R2T5Y8M9P0A"}, Files: []storedCallFile{}})
	require.NoError(t, err)
	require.Contains(t, string(raw), `"call"`)
	require.Contains(t, string(raw), `"files"`)
}
