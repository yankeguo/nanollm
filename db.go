package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/aws/smithy-go"
	"github.com/go-sql-driver/mysql"
	"github.com/oklog/ulid/v2"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// maxInlineDetailBytes bounds in-memory extraction/coalescing; larger responses
// spill to a temporary file and are uploaded in full.
const maxInlineDetailBytes = 1<<24 - 1
const maxErrorLen = 1024

type CallLogger interface {
	Record(CallRecord)
}

type CallRecord struct {
	Model            string
	Provider         string
	ProviderModel    string
	APIKeyName       string
	InputTokens      int64
	OutputTokens     int64
	CacheTokens      int64
	UncachedTokens   int64
	ResponseMode     string
	TTFBMs           int64
	FirstTokenMs     int64
	OutputSpeed      float64
	HTTPStatus       int
	Error            string
	RequestJSON      []byte
	ResponseJSON     []byte
	ResponseFile     string
	ResponseSize     int64
	ResponseLogError string
}

// LLMCallIndex is the complete MySQL call record. Detail JSON and attachment
// bytes live only in S3; this table intentionally contains no blob columns.
type LLMCallIndex struct {
	ID             string    `json:"id" gorm:"column:id;type:char(26);primaryKey"`
	CreatedAt      time.Time `json:"created_at" gorm:"column:created_at;type:datetime(3);not null;index;index:idx_llm_call_index_created_model,priority:1;index:idx_llm_call_index_created_provider,priority:1;index:idx_llm_call_index_created_api_key,priority:1"`
	Model          string    `json:"model" gorm:"column:model;type:varchar(255);not null;index;index:idx_llm_call_index_created_model,priority:2"`
	Provider       string    `json:"provider" gorm:"column:provider;type:varchar(255);not null;index;index:idx_llm_call_index_created_provider,priority:2"`
	ProviderModel  string    `json:"provider_model" gorm:"column:provider_model;type:varchar(255);not null"`
	APIKeyName     string    `json:"api_key_name" gorm:"column:api_key_name;type:varchar(255);not null;index;index:idx_llm_call_index_created_api_key,priority:2"`
	InputTokens    int64     `json:"input_tokens" gorm:"column:input_tokens;type:bigint;not null"`
	OutputTokens   int64     `json:"output_tokens" gorm:"column:output_tokens;type:bigint;not null"`
	CacheTokens    int64     `json:"cache_tokens" gorm:"column:cache_tokens;type:bigint;not null"`
	UncachedTokens int64     `json:"uncached_tokens" gorm:"column:uncached_tokens;type:bigint;not null"`
	ResponseMode   string    `json:"response_mode" gorm:"column:response_mode;type:varchar(16);not null;default:''"`
	TTFBMs         int64     `json:"ttfb_ms" gorm:"column:ttfb_ms;type:bigint;not null;default:0"`
	FirstTokenMs   int64     `json:"first_token_ms" gorm:"column:first_token_ms;type:bigint;not null"`
	OutputSpeed    float64   `json:"output_speed" gorm:"column:output_speed;type:double;not null"`
	HTTPStatus     int       `json:"http_status" gorm:"column:http_status;type:int;not null"`
	Error          string    `json:"error" gorm:"column:error;type:varchar(1024);not null"`
	S3Prefix       string    `json:"s3_prefix" gorm:"column:s3_prefix;type:varchar(1024);not null"`
	S3Missing      bool      `json:"s3_missing" gorm:"column:s3_missing;type:boolean;not null;default:false"`
	RequestBytes   int64     `json:"request_bytes" gorm:"column:request_bytes;type:bigint;not null"`
	ResponseBytes  int64     `json:"response_bytes" gorm:"column:response_bytes;type:bigint;not null"`
	FileCount      int       `json:"file_count" gorm:"column:file_count;type:int;not null"`
}

func (LLMCallIndex) TableName() string {
	return "llm_call_index"
}

// CallDetailStore is implemented by ObjectStore. Keeping the logger and admin
// handlers against this small interface makes outage behavior testable without
// requiring MySQL or a live S3 service in every unit test.
type CallDetailStore interface {
	Put(ctx context.Context, key, contentType string, body io.Reader, size int64) error
	PutJSON(ctx context.Context, key string, body []byte) (storedBytes int64, err error)
	PutJSONReader(ctx context.Context, key string, body io.Reader, size int64) (storedBytes int64, err error)
	PutText(ctx context.Context, key string, body []byte) (storedBytes int64, err error)
	PutTextReader(ctx context.Context, key string, body io.Reader, size int64) (storedBytes int64, err error)
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	PutFile(ctx context.Context, sha, mime string, body io.Reader, size int64) error
	FileURL(ctx context.Context, sha string) (string, error)
	DetailURL(ctx context.Context, key string) (string, error)
}

func normalizeMySQLDSN(dsn string) (string, error) {
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		return "", err
	}
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	if err := cfg.Apply(mysql.Charset("utf8mb4", "")); err != nil {
		return "", err
	}
	if cfg.Params == nil {
		cfg.Params = make(map[string]string)
	}
	delete(cfg.Params, "charset")
	cfg.Params["time_zone"] = "'UTC'"
	return cfg.FormatDSN(), nil
}

func openDB(cfg MySQLConfig) (*gorm.DB, func() error, error) {
	dsn, err := normalizeMySQLDSN(cfg.DSN)
	if err != nil {
		return nil, nil, fmt.Errorf("mysql dsn: %w", err)
	}
	db, err := gorm.Open(gormmysql.Open(dsn), &gorm.Config{
		NowFunc: func() time.Time { return time.Now().UTC() },
		Logger:  logger.Default.LogMode(logger.Warn),
	})
	if err != nil {
		return nil, nil, err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, nil, err
	}
	sqlDB.SetMaxOpenConns(32)
	sqlDB.SetMaxIdleConns(8)
	sqlDB.SetConnMaxLifetime(30 * time.Minute)
	// No legacy table is migrated or read. Operators can drop llm_calls,
	// llm_files, and llm_call_files independently after deploying this version.
	if err := db.AutoMigrate(&LLMCallIndex{}); err != nil {
		_ = sqlDB.Close()
		return nil, nil, err
	}
	return db, sqlDB.Close, nil
}

type gormCallLogger struct {
	db    *gorm.DB
	store CallDetailStore
	now   func() time.Time
}

func newGormCallLogger(db *gorm.DB, store CallDetailStore) *gormCallLogger {
	return &gormCallLogger{db: db, store: store, now: time.Now}
}

type storedCallFile struct {
	SHA256   string `json:"sha256"`
	MimeType string `json:"mime_type"`
	Size     int    `json:"size"`
	Name     string `json:"name"`
	Key      string `json:"key"`
	FileKey  string `json:"file_key"`
}

type callMeta struct {
	Call  LLMCallIndex     `json:"call"`
	Files []storedCallFile `json:"files"`
}

func callObjectPrefix(createdAt time.Time, id string) string {
	createdAt = createdAt.UTC()
	return fmt.Sprintf("calls/%04d/%02d/%02d/%s", createdAt.Year(), createdAt.Month(), createdAt.Day(), id)
}

// responseFileOwner transfers cleanup of CallRecord.ResponseFile from the
// proxy's per-request spool to the logger. Only the asynchronous production
// logger implements it; synchronous test loggers keep the old ownership model.
type responseFileOwner interface {
	OwnsResponseFile() bool
}

const callArchiveQueueSize = 64

type callArchiveJob struct {
	call  LLMCallIndex
	rec   CallRecord
	req   []byte
	resp  []byte
	files []extractedFile
}

type asyncCallLogger struct {
	logger *gormCallLogger
	queue  chan callArchiveJob
	wg     sync.WaitGroup
	mu     sync.RWMutex
	closed bool
}

func newAsyncGormCallLogger(db *gorm.DB, store CallDetailStore) *asyncCallLogger {
	return newAsyncGormCallLoggerQueue(db, store, callArchiveQueueSize)
}

func newAsyncGormCallLoggerQueue(db *gorm.DB, store CallDetailStore, capacity int) *asyncCallLogger {
	if capacity < 1 {
		capacity = 1
	}
	l := &asyncCallLogger{
		logger: newGormCallLogger(db, store),
		queue:  make(chan callArchiveJob, capacity),
	}
	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		for job := range l.queue {
			l.logger.archive(job)
			removeArchivedResponseFile(job.rec.ResponseFile)
		}
	}()
	return l
}

func (l *asyncCallLogger) Record(rec CallRecord) {
	if l == nil || l.logger == nil {
		return
	}
	job := l.logger.indexRecord(rec)
	if job == nil || job.call.S3Prefix == "" {
		if l.OwnsResponseFile() {
			removeArchivedResponseFile(rec.ResponseFile)
		}
		return
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.closed {
		removeArchivedResponseFile(rec.ResponseFile)
		log.Printf("WARN: llm_call_index %s s3 archive dropped: logger is closed", job.call.ID)
		return
	}
	// Sending while holding the read lock deliberately applies backpressure.
	// Close waits for this send, so the channel cannot close underneath it.
	l.queue <- *job
}

func (l *asyncCallLogger) OwnsResponseFile() bool {
	return l != nil && l.logger != nil && l.logger.db != nil && l.logger.store != nil
}

// Close stops accepting new archive jobs and drains every accepted job. It is
// called only after http.Server.Shutdown has finished all request goroutines.
func (l *asyncCallLogger) Close() {
	if l == nil {
		return
	}
	l.mu.Lock()
	if !l.closed {
		l.closed = true
		close(l.queue)
	}
	l.mu.Unlock()
	l.wg.Wait()
}

func removeArchivedResponseFile(path string) {
	removeSpoolFile(path)
}

func (l *gormCallLogger) Record(rec CallRecord) {
	job := l.indexRecord(rec)
	if job != nil && job.call.S3Prefix != "" {
		l.archive(*job)
	}
}

// indexRecord extracts inline attachment descriptors and commits their count
// with the slim row before any object write. The returned job owns the already
// rewritten request/response blobs, so archiving never repeats extraction.
func (l *gormCallLogger) indexRecord(rec CallRecord) *callArchiveJob {
	if l == nil || l.db == nil {
		return nil
	}
	now := l.now().UTC()
	responseSize := rec.ResponseSize
	if responseSize == 0 {
		responseSize = int64(len(rec.ResponseJSON))
	}
	call := LLMCallIndex{
		ID:             ulid.MustNew(ulid.Timestamp(now), rand.Reader).String(),
		CreatedAt:      now,
		Model:          rec.Model,
		Provider:       rec.Provider,
		ProviderModel:  rec.ProviderModel,
		APIKeyName:     rec.APIKeyName,
		InputTokens:    rec.InputTokens,
		OutputTokens:   rec.OutputTokens,
		CacheTokens:    rec.CacheTokens,
		UncachedTokens: rec.UncachedTokens,
		ResponseMode:   rec.ResponseMode,
		TTFBMs:         rec.TTFBMs,
		FirstTokenMs:   rec.FirstTokenMs,
		OutputSpeed:    rec.OutputSpeed,
		HTTPStatus:     rec.HTTPStatus,
		Error:          clipError(rec.Error),
		RequestBytes:   int64(len(rec.RequestJSON)),
		ResponseBytes:  responseSize,
	}
	if l.store == nil {
		if err := l.db.Create(&call).Error; err != nil {
			log.Println("llm_call_index insert:", err)
			return nil
		}
		return &callArchiveJob{call: call, rec: rec}
	}
	call.S3Prefix = callObjectPrefix(now, call.ID)
	req, resp := rec.RequestJSON, rec.ResponseJSON
	var reqFiles, respFiles []extractedFile
	// Extraction still parses a complete JSON value. Very large transcripts are
	// uploaded unchanged; Put/PutJSON themselves always stream to S3.
	if retainableBlob(req) {
		req, reqFiles = extractFiles(req)
	}
	// A single NDJSON line can itself be a complete JSON object. Never rewrite
	// stream payloads into attachment placeholders: response.txt must retain the
	// exact upstream transcript, unlike ordinary JSON response archives.
	if rec.ResponseFile == "" && rec.ResponseMode != responseModeSSE && rec.ResponseMode != responseModeNDJSON && retainableBlob(resp) {
		resp, respFiles = extractFiles(resp)
	}
	files := mergeExtracted(reqFiles, respFiles)
	call.FileCount = len(files)
	if err := l.db.Create(&call).Error; err != nil {
		log.Println("llm_call_index insert:", err)
		return nil
	}
	return &callArchiveJob{call: call, rec: rec, req: req, resp: resp, files: files}
}

func (l *gormCallLogger) archive(job callArchiveJob) {
	call, rec := &job.call, job.rec
	ctx, cancel := context.WithTimeout(context.Background(), defaultS3RequestTimeout)
	defer cancel()
	if err := l.storeCall(ctx, call, rec, job.req, job.resp, job.files); err != nil {
		op, key, category := s3ArchiveErrorSummary(err)
		log.Printf("WARN: llm_call_index %s s3 archive failed op=%s key=%q category=%s; marked s3_missing", call.ID, op, key, category)
		if updateErr := l.db.Model(&LLMCallIndex{}).Where("id = ?", call.ID).UpdateColumn("s3_missing", true).Error; updateErr != nil {
			log.Println("llm_call_index s3_missing update:", updateErr)
		}
	}
}

// s3ArchiveErrorSummary intentionally discards provider error messages. The
// operation, internally generated key and coarse category are enough to triage
// failures without logging credentials, presigned URLs or request metadata.
func s3ArchiveErrorSummary(err error) (op, key, category string) {
	op, key = "archive", "unknown"
	var operationErr *s3OperationError
	if errors.As(err, &operationErr) {
		op, key = operationErr.op, operationErr.key
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		category = "timeout"
	case errors.Is(err, context.Canceled):
		category = "canceled"
	default:
		var apiErr smithy.APIError
		var netErr net.Error
		if errors.As(err, &apiErr) {
			category = "api:" + safeS3LogToken(apiErr.ErrorCode())
		} else if errors.As(err, &netErr) {
			category = "network"
		} else {
			category = "storage"
		}
	}
	return op, key, category
}

func safeS3LogToken(s string) string {
	const maxTokenLen = 64
	if len(s) > maxTokenLen {
		s = s[:maxTokenLen]
	}
	var b strings.Builder
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}

func (l *gormCallLogger) storeCall(ctx context.Context, call *LLMCallIndex, rec CallRecord, req, resp []byte, files []extractedFile) error {
	if rec.ResponseLogError != "" {
		return errors.New("response spool failed: " + rec.ResponseLogError)
	}
	stored := make([]storedCallFile, 0, len(files))
	for i, f := range files {
		if err := l.store.PutFile(ctx, f.SHA256, f.MimeType, bytes.NewReader(f.Data), int64(len(f.Data))); err != nil {
			return err
		}
		name := fmt.Sprintf("%03d-%s-%s", i, f.SHA256, attachmentName(i, f.MimeType))
		key := call.S3Prefix + "/files/" + name
		stored = append(stored, storedCallFile{
			SHA256: f.SHA256, MimeType: f.MimeType, Size: len(f.Data), Name: name,
			Key: key, FileKey: "files/" + f.SHA256,
		})
	}
	if len(req) > 0 {
		if _, err := l.store.PutText(ctx, call.S3Prefix+"/request.txt", req); err != nil {
			return err
		}
	}
	if rec.ResponseFile != "" {
		if err := l.putResponseFile(ctx, call.S3Prefix+"/response.txt", rec); err != nil {
			return err
		}
	} else if len(resp) > 0 {
		if _, err := l.store.PutText(ctx, call.S3Prefix+"/response.txt", resp); err != nil {
			return err
		}
	}
	for i := range stored {
		raw, err := json.Marshal(stored[i])
		if err != nil {
			return err
		}
		if _, err := l.store.PutJSON(ctx, stored[i].Key, raw); err != nil {
			return err
		}
	}
	// meta.json is written last and acts as the call-level manifest/commit mark.
	raw, err := json.Marshal(callMeta{Call: *call, Files: stored})
	if err != nil {
		return err
	}
	_, err = l.store.PutJSON(ctx, call.S3Prefix+"/meta.json", raw)
	return err
}

func (l *gormCallLogger) putResponseFile(ctx context.Context, key string, rec CallRecord) error {
	file, err := os.Open(rec.ResponseFile)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	_, err = l.store.PutTextReader(ctx, key, file, info.Size())
	return err
}

func attachmentName(seq int, mimeType string) string {
	ext := map[string]string{
		"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif",
		"image/webp": ".webp", "image/avif": ".avif", "image/svg+xml": ".svg",
		"audio/wav": ".wav", "audio/mpeg": ".mp3", "audio/ogg": ".ogg",
		"video/mp4": ".mp4", "video/webm": ".webm", "application/pdf": ".pdf",
	}[strings.ToLower(strings.TrimSpace(mimeType))]
	return fmt.Sprintf("attachment-%02d%s", seq, ext)
}

func clipError(s string) string {
	if len(s) <= maxErrorLen {
		return s
	}
	s = s[:maxErrorLen]
	for !utf8.ValidString(s) && len(s) > 0 {
		s = s[:len(s)-1]
	}
	return s
}

func retainableBlob(b []byte) bool {
	return len(b) > 0 && len(b) <= maxInlineDetailBytes
}
