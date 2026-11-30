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

	miniogo "github.com/minio/minio-go/v7"
	miniocreds "github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/stretchr/testify/require"
)

const (
	testMinIORootUser     = "nanollm-test-root"
	testMinIORootPassword = "nanollm-test-only-password"
)

// TestMinIORealEndToEnd is opt-in because it starts a disposable Docker
// container. Set NANOLLM_TEST_MINIO=1. NANOLLM_TEST_MINIO_IMAGE can select a
// mirrored image; the container is always forcibly removed by t.Cleanup.
func TestMinIORealEndToEnd(t *testing.T) {
	if os.Getenv("NANOLLM_TEST_MINIO") == "" {
		t.Skip("set NANOLLM_TEST_MINIO=1 to start a disposable MinIO container")
	}
	ctx := context.Background()
	endpoint, minioClient, bucket := startTestMinIO(t, ctx)
	cfg := testS3Config(endpoint)
	cfg.Bucket = bucket
	cfg.Region = "us-east-1"
	cfg.AccessKeyID = testMinIORootUser
	cfg.SecretAccessKey = testMinIORootPassword
	cfg.Prefix = "integration"
	cfg.GzipThreshold = 128
	store, err := NewObjectStore(cfg)
	require.NoError(t, err)

	t.Run("put get presign dedup and stream", func(t *testing.T) {
		raw := bytes.Repeat([]byte(`{"message":"compressible detail"}`), 100)
		_, err := store.PutJSON(ctx, "calls/check/response.json", raw)
		require.NoError(t, err)
		reader, err := store.Get(ctx, "calls/check/response.json")
		require.NoError(t, err)
		got, err := io.ReadAll(reader)
		require.NoError(t, err)
		require.NoError(t, reader.Close())
		require.Equal(t, raw, got)

		png, _, sha := testPNG()
		require.NoError(t, store.PutFile(ctx, sha, "image/png", bytes.NewReader(png), int64(len(png))))
		require.NoError(t, store.PutFile(ctx, sha, "image/png", bytes.NewReader(png), int64(len(png))))
		require.Equal(t, 1, countMinIOObjects(ctx, t, minioClient, bucket, "integration/files/"+sha))
		fileURL, err := store.FileURL(ctx, sha)
		require.NoError(t, err)
		assertHTTPBody(t, fileURL, http.StatusOK, png)

		large := bytes.Repeat([]byte("streamed-large-body"), 8<<20/len("streamed-large-body")+1)
		reader = io.NopCloser(io.LimitReader(bytes.NewReader(large), int64(len(large))))
		require.NoError(t, store.Put(ctx, "calls/check/large.json", "application/json", reader, -1))
		info, err := minioClient.StatObject(ctx, bucket, "integration/calls/check/large.json", miniogo.StatObjectOptions{})
		require.NoError(t, err)
		require.Equal(t, int64(len(large)), info.Size)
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
		cfg.Admin = AdminConfig{Username: "admin", Password: "secret"}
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
		for _, suffix := range []string{"/request.json", "/response.json", "/meta.json"} {
			require.Equal(t, 1, countMinIOObjects(ctx, t, minioClient, bucket, "integration/"+call.S3Prefix+suffix))
		}
		require.Equal(t, 1, countMinIOObjects(ctx, t, minioClient, bucket, "integration/files/"+sha))

		adminReq, err := http.NewRequest(http.MethodGet, proxy.URL+"/calls/"+call.ID, nil)
		require.NoError(t, err)
		addAdminTestCookie(adminReq, cfg)
		adminResp, err := http.DefaultClient.Do(adminReq)
		require.NoError(t, err)
		adminBody, err := io.ReadAll(adminResp.Body)
		require.NoError(t, err)
		require.NoError(t, adminResp.Body.Close())
		require.Equal(t, http.StatusOK, adminResp.StatusCode, string(adminBody))
		t.Logf("real MinIO detail HTML metadata response: %d bytes", len(adminBody))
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

func startTestMinIO(t *testing.T, ctx context.Context) (endpoint string, client *miniogo.Client, bucket string) {
	t.Helper()
	var port string
	if binary := os.Getenv("NANOLLM_TEST_MINIO_BINARY"); binary != "" {
		// Registry-less alternative for local verification. The caller supplies
		// an official binary; the test owns its process and temporary data dir.
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		port = fmt.Sprintf("%d", listener.Addr().(*net.TCPAddr).Port)
		require.NoError(t, listener.Close())
		dataDir, err := os.MkdirTemp("", "nanollm-minio-e2e-data-")
		require.NoError(t, err)
		cmd := exec.Command(binary, "server", dataDir, "--address", "127.0.0.1:"+port)
		cmd.Env = append(os.Environ(),
			"MINIO_ROOT_USER="+testMinIORootUser,
			"MINIO_ROOT_PASSWORD="+testMinIORootPassword,
			"MINIO_DOMAIN=localhost",
		)
		cmd.Stdout = io.Discard
		cmd.Stderr = io.Discard
		t.Cleanup(func() {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
			_ = os.RemoveAll(dataDir)
		})
		require.NoError(t, cmd.Start())
	} else {
		docker, err := exec.LookPath("docker")
		require.NoError(t, err)
		image := os.Getenv("NANOLLM_TEST_MINIO_IMAGE")
		if image == "" {
			image = "minio/minio:latest"
		}
		name := fmt.Sprintf("nanollm-minio-e2e-%d", os.Getpid())
		t.Cleanup(func() {
			_ = exec.Command(docker, "rm", "-f", name).Run()
		})
		runCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		args := []string{"run", "--rm", "-d",
			"--name", name, "-p", "127.0.0.1::9000",
			"-e", "MINIO_ROOT_USER=" + testMinIORootUser,
			"-e", "MINIO_ROOT_PASSWORD=" + testMinIORootPassword,
			"-e", "MINIO_DOMAIN=localhost",
			image,
		}
		if !strings.Contains(strings.ToLower(image), "bitnami") {
			args = append(args, "server", "/data")
		}
		// Bitnami images provide their own run.sh CMD and data directory. The
		// official MinIO image instead accepts the explicit server arguments.
		cmd := exec.CommandContext(runCtx, docker, args...)
		output, err := cmd.CombinedOutput()
		require.NoError(t, err, strings.TrimSpace(string(output)))
		portOutput, err := exec.Command(docker, "port", name, "9000/tcp").Output()
		require.NoError(t, err)
		for _, line := range strings.Split(strings.TrimSpace(string(portOutput)), "\n") {
			if host, p, err := net.SplitHostPort(strings.TrimSpace(line)); err == nil && host == "127.0.0.1" {
				port = p
				break
			}
		}
	}
	require.NotEmpty(t, port)
	endpoint = "http://127.0.0.1:" + port
	var err error
	client, err = miniogo.New("127.0.0.1:"+port, &miniogo.Options{
		Creds:  miniocreds.NewStaticV4(testMinIORootUser, testMinIORootPassword, ""),
		Region: "us-east-1",
	})
	require.NoError(t, err)
	deadline := time.Now().Add(time.Minute)
	for {
		_, err = client.ListBuckets(ctx)
		if err == nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	bucket = fmt.Sprintf("nanollm-e2e-%d", time.Now().UnixNano())
	require.NoError(t, client.MakeBucket(ctx, bucket, miniogo.MakeBucketOptions{Region: "us-east-1"}))
	return endpoint, client, bucket
}

func countMinIOObjects(ctx context.Context, t *testing.T, client *miniogo.Client, bucket, prefix string) int {
	t.Helper()
	count := 0
	for object := range client.ListObjects(ctx, bucket, miniogo.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
		require.NoError(t, object.Err)
		if object.Key == prefix || strings.HasSuffix(prefix, "/") || strings.HasPrefix(object.Key, strings.TrimSuffix(prefix, "/")+"/") {
			count++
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
