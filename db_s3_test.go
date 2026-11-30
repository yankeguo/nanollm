package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type fakeCallDetailStore struct {
	mu         sync.Mutex
	objects    map[string][]byte
	files      map[string][]byte
	fileMimes  map[string]string
	putJSONErr error
	putErr     error
	getErr     error
	onPutJSON  func(key string)
	getHook    func(key string) (io.ReadCloser, bool)
	getKeys    []string
	detailKeys []string
}

func newFakeCallDetailStore() *fakeCallDetailStore {
	return &fakeCallDetailStore{
		objects:   make(map[string][]byte),
		files:     make(map[string][]byte),
		fileMimes: make(map[string]string),
	}
}

func (s *fakeCallDetailStore) Put(_ context.Context, key, _ string, body io.Reader, _ int64) error {
	if s.putErr != nil {
		return s.putErr
	}
	raw, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.objects[key] = raw
	s.mu.Unlock()
	return nil
}

func (s *fakeCallDetailStore) PutJSON(ctx context.Context, key string, body []byte) (int64, error) {
	return s.PutJSONReader(ctx, key, bytes.NewReader(body), int64(len(body)))
}

func (s *fakeCallDetailStore) PutJSONReader(_ context.Context, key string, body io.Reader, _ int64) (int64, error) {
	if s.onPutJSON != nil {
		s.onPutJSON(key)
	}
	if s.putJSONErr != nil {
		return 0, s.putJSONErr
	}
	raw, err := io.ReadAll(body)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	s.objects[key] = raw
	s.mu.Unlock()
	return int64(len(raw)), nil
}

func (s *fakeCallDetailStore) Get(_ context.Context, key string) (io.ReadCloser, error) {
	s.mu.Lock()
	s.getKeys = append(s.getKeys, key)
	s.mu.Unlock()
	if s.getErr != nil {
		return nil, s.getErr
	}
	if s.getHook != nil {
		if body, ok := s.getHook(key); ok {
			return body, nil
		}
	}
	s.mu.Lock()
	raw, ok := s.objects[key]
	s.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrS3Missing, key)
	}
	return io.NopCloser(bytes.NewReader(raw)), nil
}

func (s *fakeCallDetailStore) PutFile(_ context.Context, sha, mime string, body io.Reader, _ int64) error {
	if s.putErr != nil {
		return s.putErr
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.files[sha]; ok {
		return nil
	}
	raw, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	s.files[sha] = raw
	s.fileMimes[sha] = mime
	return nil
}

func (s *fakeCallDetailStore) FileURL(_ context.Context, sha string) (string, error) {
	if !validFileSHA256(sha) {
		return "", fmt.Errorf("invalid sha")
	}
	return "https://public.example.com/nanollm/files/" + sha + "?signature=test", nil
}

func (s *fakeCallDetailStore) DetailURL(_ context.Context, key string) (string, error) {
	s.mu.Lock()
	s.detailKeys = append(s.detailKeys, key)
	s.mu.Unlock()
	if key == "" {
		return "", fmt.Errorf("invalid key")
	}
	return "https://public.example.com/nanollm/" + key + "?signature=test", nil
}

func (s *fakeCallDetailStore) PublicOrigin() string {
	return "https://public.example.com"
}

func openCallLoggerTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&LLMCallIndex{}))
	return db
}

func TestGormCallLoggerWritesSlimIndexAndS3Objects(t *testing.T) {
	db := openCallLoggerTestDB(t)
	store := newFakeCallDetailStore()
	now := time.Date(2026, 11, 30, 1, 2, 3, 4_000_000, time.UTC)
	logger := newGormCallLogger(db, store)
	logger.now = func() time.Time { return now }
	var firstCall LLMCallIndex
	store.onPutJSON = func(key string) {
		if strings.HasSuffix(key, "/request.json") {
			// Negative control for the required ordering: the very first object
			// write must observe an already committed slim index row.
			require.NoError(t, db.Where("s3_prefix <> ''").First(&firstCall).Error)
			require.NotEmpty(t, firstCall.ID)
		}
	}
	_, b64, sha := testPNG()
	request := []byte(`{"model":"fast","image":"data:image/png;base64,` + b64 + `"}`)
	response := []byte(`{"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":2}}`)
	logger.Record(CallRecord{
		Model: "fast", Provider: "primary", ProviderModel: "upstream-model", APIKeyName: "alice",
		InputTokens: 3, OutputTokens: 2, ResponseMode: responseModeJSON, HTTPStatus: 200,
		RequestJSON: request, ResponseJSON: response,
	})
	require.NotEmpty(t, firstCall.ID)
	_, err := ulid.ParseStrict(firstCall.ID)
	require.NoError(t, err)
	require.Equal(t, "calls/2026/11/30/"+firstCall.ID, firstCall.S3Prefix)
	require.Equal(t, int64(len(request)), firstCall.RequestBytes)
	require.Equal(t, int64(len(response)), firstCall.ResponseBytes)
	require.Equal(t, 1, firstCall.FileCount)
	require.False(t, firstCall.S3Missing)
	require.Empty(t, firstCall.Error)

	store.mu.Lock()
	requestObject := store.objects[firstCall.S3Prefix+"/request.json"]
	metaObject := store.objects[firstCall.S3Prefix+"/meta.json"]
	fileObject := store.files[sha]
	store.mu.Unlock()
	require.Contains(t, string(requestObject), filePlaceholder(sha))
	require.NotContains(t, string(requestObject), b64)
	rawPNG, _, _ := testPNG()
	require.Equal(t, rawPNG, fileObject)
	var meta callMeta
	require.NoError(t, json.Unmarshal(metaObject, &meta))
	require.Equal(t, firstCall.ID, meta.Call.ID)
	require.Len(t, meta.Files, 1)
	require.Equal(t, "files/"+sha, meta.Files[0].FileKey)
	require.Contains(t, meta.Files[0].Key, "/files/000-"+sha+"-attachment-00.png")
	require.NoError(t, json.Unmarshal(store.objects[meta.Files[0].Key], &storedCallFile{}))

	// A second call with the same bytes reuses files/<sha> instead of storing
	// another content-addressed copy.
	logger.Record(CallRecord{Model: "fast", RequestJSON: request})
	store.mu.Lock()
	require.Len(t, store.files, 1)
	store.mu.Unlock()
}

func TestGormCallLoggerS3FailureKeepsIndexAndOutcome(t *testing.T) {
	db := openCallLoggerTestDB(t)
	store := newFakeCallDetailStore()
	store.putJSONErr = fmt.Errorf("simulated outage")
	logger := newGormCallLogger(db, store)
	logger.now = func() time.Time { return time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC) }
	logger.Record(CallRecord{
		Model: "fast", Provider: "primary", ResponseMode: responseModeJSON,
		HTTPStatus: 200, RequestJSON: []byte(`{"model":"fast"}`), ResponseJSON: []byte(`{"ok":true}`),
	})
	var call LLMCallIndex
	require.NoError(t, db.First(&call).Error)
	require.True(t, call.S3Missing)
	require.Empty(t, call.Error, "storage failure must not reclassify a successful upstream call")
	clause, args := outcomeSQL("ok")
	var okCount int64
	require.NoError(t, db.Model(&LLMCallIndex{}).Where(clause, args...).Count(&okCount).Error)
	require.Equal(t, int64(1), okCount)

	// The record remains visible and a subsequent missing-object read is an
	// explicit 404, never a generic 500.
	s := NewServer(adminTestCfg(), nil, db, store)
	req := httptest.NewRequest(http.MethodGet, "/calls/"+call.ID, nil)
	req.SetPathValue("id", call.ID)
	rec := httptest.NewRecorder()
	s.handleAdminCall(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.Contains(t, rec.Body.String(), "s3_missing")
}

func TestGormCallLoggerWithoutS3WritesOnlyIndex(t *testing.T) {
	db := openCallLoggerTestDB(t)
	logger := newGormCallLogger(db, nil)
	logger.Record(CallRecord{Model: "fast", ResponseMode: responseModeNone, RequestJSON: []byte(`{"model":"fast"}`)})
	var call LLMCallIndex
	require.NoError(t, db.First(&call).Error)
	require.Empty(t, call.S3Prefix)
	require.False(t, call.S3Missing)
	require.Zero(t, call.FileCount)
}
