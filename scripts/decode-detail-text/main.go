// Command decode-detail-text repairs legacy nanollm call-detail objects.
//
// Version rc.7 and older archived streaming response bodies as a JSON-encoded
// string (JavaScript JSON.stringify of the raw text). rc.1 archives raw bytes.
// The one-off .json -> .txt object migration copied bytes verbatim, so legacy
// objects still contain that JSON string and the admin detail page renders the
// whole stream as one escaped string.
//
// This tool lists <prefix>/calls/**, inspects every request.txt / response.txt,
// and (with --apply) rewrites objects whose body is exactly one JSON string with
// the decoded raw text and Content-Type: text/plain; charset=utf-8. It is a
// dry-run by default, never deletes objects, never renames keys, and skips any
// object whose decode would not round-trip losslessly.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	smithy "github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

const (
	defaultConcurrency   = 8
	maxConcurrency       = 64
	defaultManifestPath  = "/tmp/nanollm-decode-manifest.jsonl"
	maxRetries           = 3 // retries, not attempts: 4 attempts at most per operation
	objectOpTimeout      = 2 * time.Minute
	contentTypePlainText = "text/plain; charset=utf-8"
	progressInterval     = 500
	logDetailLimit       = 100
)

func main() {
	applyMode := flag.Bool("apply", false, "rewrite JSON-encoded detail objects in place (default: dry-run)")
	concurrency := flag.Int("concurrency", defaultConcurrency, "concurrent object workers (1..64)")
	manifestPath := flag.String("manifest", defaultManifestPath, "JSONL manifest path for fixed objects (apply mode)")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "error: unexpected positional arguments")
		flag.Usage()
		os.Exit(2)
	}
	if *concurrency < 1 || *concurrency > maxConcurrency {
		fmt.Fprintf(os.Stderr, "error: -concurrency must be between 1 and %d\n", maxConcurrency)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Stdout, os.Stderr, *applyMode, *concurrency, *manifestPath, os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// processedObject is the outcome of inspecting (and optionally rewriting) one
// detail object.
type processedObject struct {
	Key      string
	Class    ContentClass
	Gzip     bool
	Fixed    bool
	Bytes    int64
	Reason   string
	Manifest *manifestEntry
	Err      error
}

// stats aggregates the run counters.
type stats struct {
	scanned    int
	needFix    int
	alreadyRaw int
	suspicious int
	gzip       int
	fixed      int
	failed     int
	bytesFixed int64
}

func (s *stats) add(result processedObject) {
	s.scanned++
	if result.Gzip {
		s.gzip++
	}
	if result.Err != nil {
		s.failed++
		// A failed write is still a detected legacy object; keep it visible in
		// the need-fix count so fixed+failed reconciles with the candidates.
		if result.Class == ContentJSONString {
			s.needFix++
		}
		return
	}
	switch result.Class {
	case ContentJSONString:
		s.needFix++
		if result.Fixed {
			s.fixed++
			s.bytesFixed += result.Bytes
		}
	case ContentSuspicious:
		s.suspicious++
	default:
		s.alreadyRaw++
	}
}

// manifestEntry is one JSONL line describing a rewritten object.
type manifestEntry struct {
	Key          string `json:"key"`
	BeforeSHA256 string `json:"before_sha256"` // sha256 of the stored object bytes as fetched (possibly gzip-compressed)
	AfterSHA256  string `json:"after_sha256"`  // sha256 of the decoded raw bytes written
	Bytes        int64  `json:"bytes"`         // decoded (written) byte length
	StoredBytes  int64  `json:"stored_bytes"`  // stored byte length before the fix
	Gzip         bool   `json:"gzip"`
	ContentType  string `json:"content_type"`
	FixedAt      string `json:"fixed_at"`
}

type manifestWriter struct {
	file *os.File
}

func openManifest(path string) (*manifestWriter, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	return &manifestWriter{file: file}, nil
}

func (w *manifestWriter) append(entry *manifestEntry) error {
	if w == nil || w.file == nil {
		return errors.New("manifest is not open")
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	_, err = w.file.Write(line)
	return err
}

// Close is safe to call multiple times and on a nil receiver.
func (w *manifestWriter) Close() error {
	if w == nil || w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

func run(ctx context.Context, stdout, stderr io.Writer, apply bool, concurrency int, manifestPath string, getenv func(string) string) error {
	started := time.Now()
	logf := func(format string, args ...any) {
		fmt.Fprintf(stderr, format+"\n", args...)
	}
	settings, err := loadS3Settings(getenv)
	if err != nil {
		return err
	}
	client, err := newS3Client(ctx, settings)
	if err != nil {
		return redactError(err, settings)
	}
	callsPrefix := callsPrefixFor(settings.Prefix)
	logf("listing s3://%s/%s ...", settings.Bucket, callsPrefix)
	keys, err := listDetailKeys(ctx, client, settings.Bucket, callsPrefix, logf)
	if err != nil {
		return redactError(err, settings)
	}
	logf("found %d detail objects", len(keys))

	var manifest *manifestWriter
	if apply {
		manifest, err = openManifest(manifestPath)
		if err != nil {
			return fmt.Errorf("open manifest: %w", err)
		}
	}
	defer func() { _ = manifest.Close() }()

	processor := &objectProcessor{client: client, settings: settings, apply: apply, logf: logf}
	total := &stats{}
	var manifestErr error
	detailLogs := 0
	logDetail := func(format string, args ...any) {
		switch {
		case detailLogs < logDetailLimit:
			logf(format, args...)
			detailLogs++
		case detailLogs == logDetailLimit:
			logf("... further per-object details suppressed")
			detailLogs++
		}
	}

	jobs := make(chan string)
	results := make(chan processedObject, concurrency)
	var workers sync.WaitGroup
	for i := 0; i < concurrency; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for key := range jobs {
				results <- processor.processObject(ctx, key)
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, key := range keys {
			select {
			case jobs <- key:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		workers.Wait()
		close(results)
	}()

	processed := 0
	for result := range results {
		processed++
		total.add(result)
		switch {
		case result.Err != nil:
			logDetail("FAILED %s: %s", result.Key, processor.safeError(result.Err))
		case result.Class == ContentSuspicious:
			logDetail("SUSPICIOUS %s: %s", result.Key, result.Reason)
		}
		if result.Manifest != nil {
			if err := manifest.append(result.Manifest); err != nil && manifestErr == nil {
				manifestErr = fmt.Errorf("write manifest: %w", err)
			}
		}
		if processed%progressInterval == 0 || processed == len(keys) {
			logf("progress %d/%d (need_fix=%d fixed=%d failed=%d)", processed, len(keys), total.needFix, total.fixed, total.failed)
		}
	}
	if err := manifest.Close(); err != nil && manifestErr == nil {
		manifestErr = fmt.Errorf("close manifest: %w", err)
	}
	if manifestErr != nil {
		return manifestErr
	}

	printSummary(stdout, apply, settings, callsPrefix, total, manifestPath, time.Since(started))
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("interrupted: %w", err)
	}
	return nil
}

func printSummary(w io.Writer, apply bool, settings s3Settings, callsPrefix string, total *stats, manifestPath string, elapsed time.Duration) {
	mode := "dry-run"
	if apply {
		mode = "apply"
	}
	fmt.Fprintf(w, "nanollm detail decode\n")
	fmt.Fprintf(w, "  mode                  %s\n", mode)
	fmt.Fprintf(w, "  prefix                s3://%s/%s\n", settings.Bucket, callsPrefix)
	fmt.Fprintf(w, "  scanned               %d\n", total.scanned)
	fmt.Fprintf(w, "  json_string(need fix) %d\n", total.needFix)
	fmt.Fprintf(w, "  already_raw           %d\n", total.alreadyRaw)
	fmt.Fprintf(w, "  skipped_suspicious    %d\n", total.suspicious)
	fmt.Fprintf(w, "  gzip_objects          %d\n", total.gzip)
	fmt.Fprintf(w, "  fixed                 %d\n", total.fixed)
	fmt.Fprintf(w, "  failed                %d\n", total.failed)
	fmt.Fprintf(w, "  bytes_fixed           %d\n", total.bytesFixed)
	fmt.Fprintf(w, "  elapsed               %s\n", elapsed.Round(time.Millisecond))
	if apply {
		fmt.Fprintf(w, "  manifest              %s\n", manifestPath)
	} else {
		fmt.Fprintln(w, "dry-run: no objects were written; re-run with --apply to rewrite the candidates")
	}
}

// objectProcessor inspects and rewrites detail objects.
type objectProcessor struct {
	client   *s3.Client
	settings s3Settings
	apply    bool
	logf     func(string, ...any)
}

func (p *objectProcessor) safeError(err error) string {
	if err == nil {
		return ""
	}
	text := err.Error()
	for _, secret := range []string{p.settings.SecretAccessKey, p.settings.AccessKeyID} {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "[REDACTED]")
		}
	}
	return text
}

func redactError(err error, settings s3Settings) error {
	if err == nil {
		return nil
	}
	processor := &objectProcessor{settings: settings}
	return errors.New(processor.safeError(err))
}

func newS3Client(ctx context.Context, settings s3Settings) (*s3.Client, error) {
	loadOptions := []func(*awsconfig.LoadOptions) error{
		awsconfig.WithRegion(settings.Region),
	}
	if settings.AccessKeyID != "" {
		loadOptions = append(loadOptions, awsconfig.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(settings.AccessKeyID, settings.SecretAccessKey, ""),
		))
	}
	awsConfig, err := awsconfig.LoadDefaultConfig(ctx, loadOptions...)
	if err != nil {
		return nil, fmt.Errorf("load AWS config: %w", err)
	}
	return s3.NewFromConfig(awsConfig, func(options *s3.Options) {
		options.UsePathStyle = settings.UsePathStyle
		// retryOp owns retry attempts/backoff for each S3 operation; disable the
		// SDK's built-in retryer to avoid multiplying attempts on transient errors.
		options.Retryer = aws.NopRetryer{}
		// Match the server: checksums are opt-in so plain-HTTP S3-compatible
		// stores (COS/MinIO) accept PutObject exactly like nanollm does.
		options.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		options.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
		if settings.Endpoint != "" {
			options.BaseEndpoint = aws.String(settings.Endpoint)
		}
	}), nil
}

func listDetailKeys(ctx context.Context, client *s3.Client, bucket, prefix string, logf func(string, ...any)) ([]string, error) {
	var keys []string
	var token *string
	for {
		var page *s3.ListObjectsV2Output
		err := retryOp(ctx, "list objects", logf, func() error {
			attemptCtx, cancel := context.WithTimeout(ctx, objectOpTimeout)
			defer cancel()
			output, err := client.ListObjectsV2(attemptCtx, &s3.ListObjectsV2Input{
				Bucket:            aws.String(bucket),
				Prefix:            aws.String(prefix),
				ContinuationToken: token,
			})
			if err != nil {
				return err
			}
			page = output
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("list objects: %w", err)
		}
		for _, object := range page.Contents {
			key := aws.ToString(object.Key)
			if isDetailKey(key) {
				keys = append(keys, key)
			}
		}
		if !aws.ToBool(page.IsTruncated) {
			break
		}
		token = page.NextContinuationToken
		if token == nil || *token == "" {
			break
		}
	}
	return keys, nil
}

func (p *objectProcessor) processObject(ctx context.Context, key string) processedObject {
	result := processedObject{Key: key}
	raw, contentEncoding, err := p.getObject(ctx, key)
	if err != nil {
		result.Err = err
		return result
	}
	body, gzipped, err := DecompressDetail(raw, contentEncoding)
	result.Gzip = gzipped
	if err != nil {
		result.Class = ContentSuspicious
		result.Reason = err.Error()
		return result
	}
	classification := ClassifyDetail(body)
	result.Class = classification.Class
	result.Reason = classification.Reason
	if classification.Class != ContentJSONString {
		return result
	}
	result.Bytes = int64(len(classification.Decoded))
	if !p.apply {
		return result
	}
	entry := &manifestEntry{
		Key:          key,
		BeforeSHA256: sha256Hex(raw),
		AfterSHA256:  sha256Hex(classification.Decoded),
		Bytes:        int64(len(classification.Decoded)),
		StoredBytes:  int64(len(raw)),
		Gzip:         gzipped,
		ContentType:  contentTypePlainText,
		FixedAt:      time.Now().UTC().Format(time.RFC3339),
	}
	if err := p.rewriteObject(ctx, key, classification.Decoded); err != nil {
		result.Err = fmt.Errorf("rewrite: %w", err)
		return result
	}
	result.Fixed = true
	result.Manifest = entry
	return result
}

func (p *objectProcessor) getObject(ctx context.Context, key string) ([]byte, string, error) {
	var body []byte
	var contentEncoding string
	err := retryOp(ctx, "get "+key, p.logf, func() error {
		attemptCtx, cancel := context.WithTimeout(ctx, objectOpTimeout)
		defer cancel()
		output, err := p.client.GetObject(attemptCtx, &s3.GetObjectInput{
			Bucket: aws.String(p.settings.Bucket),
			Key:    aws.String(key),
		})
		if err != nil {
			return err
		}
		defer output.Body.Close()
		raw, err := readAllLimited(output.Body, maxStoredDetailBytes)
		if err != nil {
			return err
		}
		body = raw
		contentEncoding = aws.ToString(output.ContentEncoding)
		return nil
	})
	if err != nil {
		return nil, "", fmt.Errorf("get object: %w", err)
	}
	return body, contentEncoding, nil
}

func (p *objectProcessor) rewriteObject(ctx context.Context, key string, decoded []byte) error {
	err := retryOp(ctx, "put "+key, p.logf, func() error {
		attemptCtx, cancel := context.WithTimeout(ctx, objectOpTimeout)
		defer cancel()
		_, err := p.client.PutObject(attemptCtx, &s3.PutObjectInput{
			Bucket:        aws.String(p.settings.Bucket),
			Key:           aws.String(key),
			Body:          bytes.NewReader(decoded),
			ContentLength: aws.Int64(int64(len(decoded))),
			ContentType:   aws.String(contentTypePlainText),
		})
		return err
	})
	if err != nil {
		return fmt.Errorf("put object: %w", err)
	}
	back, contentEncoding, err := p.getObject(ctx, key)
	if err != nil {
		return fmt.Errorf("read back object: %w", err)
	}
	if contentEncoding != "" {
		return fmt.Errorf("read back object: unexpected Content-Encoding %q", contentEncoding)
	}
	if !bytes.Equal(back, decoded) {
		return fmt.Errorf("read back object: content mismatch (wrote %d bytes, read %d bytes)", len(decoded), len(back))
	}
	return nil
}

// retryOp runs fn up to maxRetries extra times when the error is transient.
func retryOp(ctx context.Context, op string, logf func(string, ...any), fn func() error) error {
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			delay := time.Duration(1<<uint(attempt-1)) * 500 * time.Millisecond
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return fmt.Errorf("%s: %w", op, ctx.Err())
			case <-timer.C:
			}
		}
		lastErr = fn()
		if lastErr == nil {
			return nil
		}
		if !isRetryable(lastErr) {
			return lastErr
		}
		if attempt < maxRetries {
			logf("%s: retryable failure (attempt %d/%d), retrying", op, attempt+1, maxRetries+1)
		}
	}
	return lastErr
}

// isRetryable distinguishes transient S3/network failures from permanent ones
// (NoSuchKey, AccessDenied, malformed requests, ...).
func isRetryable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var responseErr *smithyhttp.ResponseError
	if errors.As(err, &responseErr) {
		status := responseErr.HTTPStatusCode()
		return status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	return errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF)
}

func sha256Hex(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}
