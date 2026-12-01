package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

const defaultS3Region = "us-east-1"

// ErrS3Missing identifies a missing S3 object. Other S3 failures, including a
// missing bucket or an authentication failure, are not mapped to this error.
var ErrS3Missing = errors.New("s3 object missing")

// ObjectStore stores call details and content-addressed attachments in S3.
// The data client and the presign client intentionally use separate endpoints.
type ObjectStore struct {
	client         *s3.Client
	presign        *s3.PresignClient
	bucket         string
	prefix         string
	publicEndpoint url.URL
	publicBaseURL  *url.URL
	credentials    aws.CredentialsProvider
	region         string
	now            func() time.Time
	publicRead     bool
	usePathStyle   bool
	presignTTL     time.Duration
	gzipThreshold  int64
	secrets        []string
}

// NewObjectStore constructs an S3 object store. An empty bucket disables S3
// and returns (nil, nil). Empty endpoints use AWS S3; an empty public endpoint
// inherits the internal endpoint. Empty static credentials use the AWS default
// credential chain.
func NewObjectStore(cfg S3Config) (*ObjectStore, error) {
	if cfg.Bucket == "" {
		return nil, nil
	}

	fail := func(err error) (*ObjectStore, error) {
		return nil, errors.New(redactS3Secrets(err.Error(), cfg.AccessKeyID, cfg.SecretAccessKey))
	}
	cfg.Bucket = strings.TrimSpace(cfg.Bucket)
	if cfg.Bucket == "" || strings.Contains(cfg.Bucket, "/") || strings.ContainsAny(cfg.Bucket, "\r\n\t ") {
		return fail(errors.New("s3: bucket must be a non-empty bucket name"))
	}
	if (cfg.AccessKeyID == "") != (cfg.SecretAccessKey == "") {
		return fail(errors.New("s3: access key id and secret access key must be set together"))
	}
	if cfg.PresignTTL <= 0 {
		cfg.PresignTTL = defaultS3PresignTTL
	}
	if cfg.GzipThreshold < 0 {
		return fail(errors.New("s3: gzip threshold must be non-negative"))
	}
	prefix, err := normalizeS3Prefix(cfg.Prefix)
	if err != nil {
		return fail(err)
	}
	region := strings.TrimSpace(cfg.Region)
	if region == "" {
		region = defaultS3Region
	}

	endpoint, err := parseS3Endpoint("endpoint", cfg.Endpoint)
	if err != nil {
		return fail(err)
	}
	publicRaw := cfg.PublicEndpoint
	if strings.TrimSpace(publicRaw) == "" {
		publicRaw = cfg.Endpoint
	}
	publicEndpoint, err := parseS3Endpoint("public endpoint", publicRaw)
	if err != nil {
		return fail(err)
	}
	if publicEndpoint == nil {
		publicEndpoint = &url.URL{
			Scheme: "https",
			Host:   fmt.Sprintf("s3.%s.amazonaws.com", region),
		}
	}
	// public_endpoint is a service endpoint: the SDK prepends the bucket for
	// virtual-host addressing. A host that already starts with "<bucket>." would
	// produce "<bucket>.<bucket>.<endpoint>" and fail TLS name validation, so
	// reject it at startup instead of emitting unusable presigned URLs. This is
	// still enforced when public_base_url wins URL construction, because
	// public_endpoint always builds the public presign client.
	if publicEndpoint != nil && !cfg.UsePathStyle {
		if host := strings.ToLower(publicEndpoint.Hostname()); strings.HasPrefix(host, strings.ToLower(cfg.Bucket)+".") {
			return fail(fmt.Errorf("s3: public endpoint %q already includes bucket %q; set public_endpoint to the service endpoint (e.g. https://cos.<region>.myqcloud.com) or use public_base_url for an exact prefix", publicEndpoint.Host, cfg.Bucket))
		}
	}
	publicBaseURL, err := parseS3Endpoint("public base URL", cfg.PublicBaseURL)
	if err != nil {
		return fail(err)
	}

	loadOptions := []func(*awsconfig.LoadOptions) error{
		awsconfig.WithRegion(region),
	}
	if cfg.AccessKeyID != "" {
		loadOptions = append(loadOptions, awsconfig.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(cfg.AccessKeyID, cfg.SecretAccessKey, ""),
		))
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(context.Background(), loadOptions...)
	if err != nil {
		return fail(fmt.Errorf("s3: load AWS config: %w", err))
	}

	newClient := func(ep *url.URL) *s3.Client {
		return s3.NewFromConfig(awsCfg, func(options *s3.Options) {
			options.UsePathStyle = cfg.UsePathStyle
			// Automatic header checksums require rewinding an unseekable stream;
			// trailing checksums are HTTPS-only. PutObject does not require a
			// checksum, so leave it opt-in to support plain-HTTP MinIO streaming.
			options.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
			options.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
			if ep != nil {
				options.BaseEndpoint = aws.String(ep.String())
			}
		})
	}
	client := newClient(endpoint)
	publicClient := newClient(publicEndpoint)

	return &ObjectStore{
		client:         client,
		presign:        s3.NewPresignClient(publicClient),
		bucket:         cfg.Bucket,
		prefix:         prefix,
		publicEndpoint: *publicEndpoint,
		publicBaseURL:  publicBaseURL,
		credentials:    awsCfg.Credentials,
		region:         region,
		now:            time.Now,
		publicRead:     cfg.PublicRead,
		usePathStyle:   cfg.UsePathStyle,
		presignTTL:     cfg.PresignTTL,
		gzipThreshold:  cfg.GzipThreshold,
		secrets:        []string{cfg.AccessKeyID, cfg.SecretAccessKey},
	}, nil
}

// Put stores an object. A negative size means unknown length and lets the SDK
// stream the body without buffering it in memory.
func (o *ObjectStore) Put(ctx context.Context, key, contentType string, body io.Reader, size int64) error {
	if o == nil {
		return errors.New("s3: object store is disabled")
	}
	if body == nil {
		return errors.New("s3: put body is required")
	}
	objectKey, err := o.objectKey(key)
	if err != nil {
		return err
	}
	input := &s3.PutObjectInput{
		Bucket: aws.String(o.bucket),
		Key:    aws.String(objectKey),
		Body:   body,
	}
	if contentType != "" {
		input.ContentType = aws.String(contentType)
	}
	if size >= 0 {
		input.ContentLength = aws.Int64(size)
	}
	return o.put(ctx, input)
}

func (o *ObjectStore) put(ctx context.Context, input *s3.PutObjectInput) error {
	if input.ContentLength == nil {
		cleanup, err := makeS3BodySeekable(input)
		if err != nil {
			return o.wrapError("spool", aws.ToString(input.Key), err)
		}
		defer cleanup()
	}
	_, err := o.client.PutObject(ctx, input, func(options *s3.Options) {
		if _, seekable := input.Body.(io.Seeker); !seekable {
			// SigV4 otherwise tries to rewind the pipe to hash its payload. A
			// known ContentLength does not make a one-pass reader seekable.
			options.APIOptions = append(options.APIOptions, v4.SwapComputePayloadSHA256ForUnsignedPayloadMiddleware)
		}
	})
	if err != nil {
		return o.wrapError("put", aws.ToString(input.Key), err)
	}
	return nil
}

// makeS3BodySeekable determines an unknown stream length without a full-memory
// buffer. Seekable inputs are measured in place; one-pass inputs are copied to a
// mode-0600 temporary file. MinIO and other S3-compatible providers reject some
// unknown-length unsigned uploads with 411 MissingContentLength.
func makeS3BodySeekable(input *s3.PutObjectInput) (func(), error) {
	if seeker, ok := input.Body.(io.Seeker); ok {
		current, err := seeker.Seek(0, io.SeekCurrent)
		if err != nil {
			return nil, err
		}
		end, err := seeker.Seek(0, io.SeekEnd)
		if err != nil {
			return nil, err
		}
		if _, err := seeker.Seek(current, io.SeekStart); err != nil {
			return nil, err
		}
		input.ContentLength = aws.Int64(end - current)
		return func() {}, nil
	}
	file, size, err := spoolS3Reader(input.Body)
	if err != nil {
		return nil, err
	}
	input.Body = file
	input.ContentLength = aws.Int64(size)
	return func() {
		_ = file.Close()
		removeSpoolFile(file.Name())
	}, nil
}

func spoolS3Reader(body io.Reader) (*os.File, int64, error) {
	file, err := createSpoolFile("nanollm-s3-put-*")
	if err != nil {
		return nil, 0, err
	}
	size, err := io.Copy(file, body)
	if err != nil {
		_ = file.Close()
		removeSpoolFile(file.Name())
		return nil, 0, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		_ = file.Close()
		removeSpoolFile(file.Name())
		return nil, 0, err
	}
	return file, size, nil
}

// PutJSON stores JSON, compressing it when its uncompressed size reaches the
// configured positive threshold. The returned size is the number of bytes sent
// to S3 after any compression.
func (o *ObjectStore) PutJSON(ctx context.Context, key string, body []byte) (storedBytes int64, err error) {
	return o.PutJSONReader(ctx, key, bytes.NewReader(body), int64(len(body)))
}

// PutText stores a request/response body as plain text. The bytes are not JSON
// encoded, parsed, or otherwise transformed before the shared gzip threshold.
func (o *ObjectStore) PutText(ctx context.Context, key string, body []byte) (storedBytes int64, err error) {
	return o.PutTextReader(ctx, key, bytes.NewReader(body), int64(len(body)))
}

func (o *ObjectStore) PutTextReader(ctx context.Context, key string, body io.Reader, size int64) (storedBytes int64, err error) {
	return o.putDetailReader(ctx, key, "text/plain; charset=utf-8", body, size)
}

// PutJSONReader is the streaming form of PutJSON. size is the uncompressed
// source size, or -1 when unknown. Neither the source nor the compressed stream
// is buffered in full by the object store.
func (o *ObjectStore) PutJSONReader(ctx context.Context, key string, body io.Reader, size int64) (storedBytes int64, err error) {
	return o.putDetailReader(ctx, key, "application/json", body, size)
}

func (o *ObjectStore) putDetailReader(ctx context.Context, key, contentType string, body io.Reader, size int64) (storedBytes int64, err error) {
	if o == nil {
		return 0, errors.New("s3: object store is disabled")
	}
	if body == nil {
		return 0, errors.New("s3: JSON body is required")
	}
	if size < 0 {
		file, measured, err := spoolS3Reader(body)
		if err != nil {
			return 0, o.wrapError("spool", key, err)
		}
		defer func() {
			_ = file.Close()
			removeSpoolFile(file.Name())
		}()
		body = file
		size = measured
	}
	if o.gzipThreshold <= 0 || size < o.gzipThreshold {
		counter := &s3CountingReader{reader: body}
		if err := o.Put(ctx, key, contentType, counter, size); err != nil {
			return 0, err
		}
		return counter.n, nil
	}
	objectKey, err := o.objectKey(key)
	if err != nil {
		return 0, err
	}

	reader, writer := io.Pipe()
	counter := &s3CountingWriter{writer: writer}
	done := make(chan struct{})
	var compressErr error
	go func() {
		defer close(done)
		gzipWriter := gzip.NewWriter(counter)
		if _, err := io.Copy(gzipWriter, body); err != nil {
			compressErr = err
		}
		if err := gzipWriter.Close(); compressErr == nil {
			compressErr = err
		}
		writer.CloseWithError(compressErr)
	}()

	input := &s3.PutObjectInput{
		Bucket:          aws.String(o.bucket),
		Key:             aws.String(objectKey),
		Body:            reader,
		ContentType:     aws.String(contentType),
		ContentEncoding: aws.String("gzip"),
	}
	putErr := o.put(ctx, input)
	if putErr != nil {
		reader.CloseWithError(putErr)
	} else {
		reader.Close()
	}
	<-done
	if putErr != nil {
		return 0, putErr
	}
	if compressErr != nil {
		return 0, o.wrapError("compress", objectKey, compressErr)
	}
	return counter.n, nil
}

// Get retrieves an object and transparently decompresses gzip content.
func (o *ObjectStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if o == nil {
		return nil, errors.New("s3: object store is disabled")
	}
	objectKey, err := o.objectKey(key)
	if err != nil {
		return nil, err
	}
	output, err := o.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(o.bucket),
		Key:    aws.String(objectKey),
	})
	if err != nil {
		if isS3NotFound(err) {
			return nil, fmt.Errorf("%w: %s", ErrS3Missing, objectKey)
		}
		return nil, o.wrapError("get", objectKey, err)
	}
	if output.Body == nil {
		return nil, fmt.Errorf("s3: get %q returned an empty body", objectKey)
	}
	encoding := strings.ToLower(strings.TrimSpace(aws.ToString(output.ContentEncoding)))
	if encoding != "gzip" && encoding != "x-gzip" {
		return output.Body, nil
	}
	gzipReader, err := gzip.NewReader(output.Body)
	if err != nil {
		output.Body.Close()
		return nil, o.wrapError("decompress", objectKey, err)
	}
	return &s3GzipReadCloser{Reader: gzipReader, gzip: gzipReader, body: output.Body}, nil
}

// PublicOrigin returns the origin used by file URLs for CSP source lists. It
// never includes the endpoint's base path or an object key.
func (o *ObjectStore) PublicOrigin() string {
	if o == nil {
		return ""
	}
	if o.publicBaseURL != nil {
		return (&url.URL{Scheme: o.publicBaseURL.Scheme, Host: o.publicBaseURL.Host}).String()
	}
	host := o.publicEndpoint.Host
	if !o.publicUsesPathStyle() {
		host = o.bucket + "." + host
	}
	return (&url.URL{Scheme: o.publicEndpoint.Scheme, Host: host}).String()
}

// FileURL returns an attachment's unauthenticated public URL when publicRead
// is enabled, and otherwise returns a URL signed with the public client.
func (o *ObjectStore) FileURL(ctx context.Context, sha string) (string, error) {
	if o == nil {
		return "", errors.New("s3: object store is disabled")
	}
	if !validS3FileSHA256(sha) {
		return "", errors.New("s3: invalid file SHA256")
	}
	return o.DetailURL(ctx, path.Join("files", sha))
}

// DetailURL returns a public or presigned GET URL without reading the object.
// The handler supplies fixed request/response keys derived from the call row.
func (o *ObjectStore) DetailURL(ctx context.Context, key string) (string, error) {
	if o == nil {
		return "", errors.New("s3: object store is disabled")
	}
	objectKey, err := o.objectKey(key)
	if err != nil {
		return "", err
	}
	var rawURL string
	if o.publicBaseURL != nil {
		rawURL = o.publicObjectURL(objectKey)
		if o.publicRead {
			return rawURL, nil
		}
		rawURL, err = o.presignBaseURL(ctx, rawURL)
	} else if o.publicRead {
		return o.publicObjectURL(objectKey), nil
	} else {
		var request *v4.PresignedHTTPRequest
		request, err = o.presign.PresignGetObject(ctx, &s3.GetObjectInput{
			Bucket: aws.String(o.bucket),
			Key:    aws.String(objectKey),
		}, func(options *s3.PresignOptions) {
			options.Expires = o.presignTTL
		})
		if request != nil {
			rawURL = request.URL
		}
	}
	if err != nil {
		return "", o.wrapError("presign", objectKey, err)
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return "", o.wrapError("parse presigned URL", objectKey, err)
	}
	if err := o.assertPublicURL(parsed); err != nil {
		return "", err
	}
	return rawURL, nil
}

func (o *ObjectStore) presignBaseURL(ctx context.Context, rawURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	query := req.URL.Query()
	query.Set("X-Amz-Expires", fmt.Sprint(int64(o.presignTTL/time.Second)))
	req.URL.RawQuery = query.Encode()
	credentials, err := o.credentials.Retrieve(ctx)
	if err != nil {
		return "", err
	}
	signed, _, err := v4.NewSigner().PresignHTTP(
		ctx, credentials, req, "UNSIGNED-PAYLOAD", "s3", o.region, o.now(),
	)
	if err != nil {
		return "", err
	}
	parsed, err := url.Parse(signed)
	if err != nil {
		return "", err
	}
	if parsed.Scheme != o.publicBaseURL.Scheme || parsed.Host != o.publicBaseURL.Host || parsed.Path != req.URL.Path {
		return "", fmt.Errorf("s3: public base URL changed during signing")
	}
	return signed, nil
}

// PutFile stores an attachment at files/<sha>, using a conditional PUT to
// deduplicate writes when the content-addressed object already exists.
func (o *ObjectStore) PutFile(ctx context.Context, sha, mime string, body io.Reader, size int64) error {
	if o == nil {
		return errors.New("s3: object store is disabled")
	}
	if !validS3FileSHA256(sha) {
		return errors.New("s3: invalid file SHA256")
	}
	if body == nil {
		return errors.New("s3: put file body is required")
	}
	key := path.Join("files", sha)
	objectKey, err := o.objectKey(key)
	if err != nil {
		return err
	}
	contentType, contentDisposition := attachmentObjectHeaders(mime)
	input := &s3.PutObjectInput{
		Bucket:        aws.String(o.bucket),
		Key:           aws.String(objectKey),
		Body:          body,
		ContentType:   aws.String(contentType),
		ContentLength: aws.Int64(size),
		IfNoneMatch:   aws.String("*"),
	}
	if size < 0 {
		input.ContentLength = nil
	}
	if contentDisposition != "" {
		input.ContentDisposition = aws.String(contentDisposition)
	}
	err = o.put(ctx, input)
	if isS3PreconditionFailed(err) {
		// The SHA256 key already exists, so another writer stored the same
		// content-addressed object first. No second HEAD or overwrite is needed.
		return nil
	}
	return err
}

// attachmentObjectHeaders prevents a client-supplied active MIME type from
// becoming executable browser content on the public/presigned S3 origin.
func attachmentObjectHeaders(mime string) (contentType, contentDisposition string) {
	mime = strings.ToLower(strings.TrimSpace(mime))
	if inlineFileMime(mime) {
		return mime, ""
	}
	return "application/octet-stream", "attachment"
}

func (o *ObjectStore) objectKey(key string) (string, error) {
	key = strings.TrimLeft(key, "/")
	if key == "" {
		return "", errors.New("s3: object key is required")
	}
	for _, part := range strings.Split(key, "/") {
		if part == ".." {
			return "", errors.New("s3: object key must not contain parent path segments")
		}
	}
	key = path.Clean(key)
	if key == "." || key == ".." || strings.HasPrefix(key, "../") {
		return "", errors.New("s3: invalid object key")
	}
	if o.prefix == "" {
		return key, nil
	}
	return o.prefix + "/" + key, nil
}

func validS3FileSHA256(sha string) bool {
	if len(sha) != 64 {
		return false
	}
	for i := range len(sha) {
		c := sha[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func normalizeS3Prefix(prefix string) (string, error) {
	prefix = strings.Trim(strings.TrimSpace(prefix), "/")
	if prefix == "" {
		return "", nil
	}
	for _, part := range strings.Split(prefix, "/") {
		if part == ".." {
			return "", errors.New("s3: prefix must not contain parent path segments")
		}
	}
	prefix = path.Clean(prefix)
	if prefix == "." || prefix == ".." || strings.HasPrefix(prefix, "../") {
		return "", errors.New("s3: invalid prefix")
	}
	return prefix, nil
}

func parseS3Endpoint(name, raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("s3: %s is invalid: %w", name, err)
	}
	if (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("s3: %s must be an absolute HTTP or HTTPS URL", name)
	}
	if parsed.User != nil {
		return nil, fmt.Errorf("s3: %s must not contain user information", name)
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, fmt.Errorf("s3: %s must not contain a query or fragment", name)
	}
	hostname := parsed.Hostname()
	for _, r := range hostname {
		if r > 127 {
			return nil, fmt.Errorf("s3: %s host must be ASCII; use an IDNA-encoded hostname", name)
		}
	}
	if parsed.RawPath != "" {
		return nil, fmt.Errorf("s3: %s path must not contain an alternate RawPath encoding", name)
	}
	for _, segment := range strings.Split(parsed.Path, "/") {
		if segment == "." || segment == ".." {
			return nil, fmt.Errorf("s3: %s path must not contain dot segments", name)
		}
	}
	hostname = strings.ToLower(hostname)
	port := parsed.Port()
	if (parsed.Scheme == "http" && port == "80") || (parsed.Scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		parsed.Host = net.JoinHostPort(hostname, port)
	} else if strings.Contains(hostname, ":") {
		parsed.Host = "[" + hostname + "]"
	} else {
		parsed.Host = hostname
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	return parsed, nil
}

func (o *ObjectStore) publicUsesPathStyle() bool {
	// The SDK also forces path-style for IP-literal endpoints. localhost follows
	// use_path_style alone so manual public URLs and SDK presigning agree.
	return o.usePathStyle || net.ParseIP(o.publicEndpoint.Hostname()) != nil
}

func (o *ObjectStore) publicObjectURL(objectKey string) string {
	if o.publicBaseURL != nil {
		result := *o.publicBaseURL
		result.Path = path.Join(result.Path, objectKey)
		if !strings.HasPrefix(result.Path, "/") {
			result.Path = "/" + result.Path
		}
		result.RawPath = ""
		result.RawQuery = ""
		result.Fragment = ""
		return result.String()
	}
	result := o.publicEndpoint
	parts := []string{result.Path}
	if o.publicUsesPathStyle() {
		parts = append(parts, o.bucket)
	} else {
		result.Host = o.bucket + "." + result.Host
	}
	parts = append(parts, objectKey)
	result.Path = path.Join(parts...)
	if !strings.HasPrefix(result.Path, "/") {
		result.Path = "/" + result.Path
	}
	result.RawPath = ""
	result.RawQuery = ""
	result.Fragment = ""
	return result.String()
}

func (o *ObjectStore) assertPublicURL(parsed *url.URL) error {
	if o.publicBaseURL != nil {
		if parsed.Host != o.publicBaseURL.Host {
			return fmt.Errorf("s3: presigned URL host %q is not the public base URL host", parsed.Host)
		}
		if parsed.Scheme != o.publicBaseURL.Scheme {
			return fmt.Errorf("s3: presigned URL scheme %q is not the public base URL scheme", parsed.Scheme)
		}
		return nil
	}
	pathStyleHost := parsed.Host == o.publicEndpoint.Host
	virtualHost := parsed.Host == o.bucket+"."+o.publicEndpoint.Host
	if !pathStyleHost && !virtualHost {
		return fmt.Errorf("s3: presigned URL host %q is not the public endpoint host", parsed.Host)
	}
	if parsed.Scheme != o.publicEndpoint.Scheme {
		return fmt.Errorf("s3: presigned URL scheme %q is not the public endpoint scheme", parsed.Scheme)
	}
	return nil
}

func isS3PreconditionFailed(err error) bool {
	var apiErr smithy.APIError
	return errors.As(err, &apiErr) && apiErr.ErrorCode() == "PreconditionFailed"
}

func isS3NotFound(err error) bool {
	var noSuchKey *types.NoSuchKey
	if errors.As(err, &noSuchKey) {
		return true
	}
	var notFound *types.NotFound
	if errors.As(err, &notFound) {
		return true
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "NoSuchKey", "NotFound", "404":
			return true
		}
	}
	return false
}

type s3CountingReader struct {
	reader io.Reader
	n      int64
}

func (r *s3CountingReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	r.n += int64(n)
	return n, err
}

type s3CountingWriter struct {
	writer io.Writer
	n      int64
}

func (w *s3CountingWriter) Write(p []byte) (int, error) {
	n, err := w.writer.Write(p)
	w.n += int64(n)
	return n, err
}

type s3GzipReadCloser struct {
	io.Reader
	gzip io.Closer
	body io.Closer
}

func (r *s3GzipReadCloser) Close() error {
	gzipErr := r.gzip.Close()
	bodyErr := r.body.Close()
	return errors.Join(gzipErr, bodyErr)
}

type s3OperationError struct {
	op      string
	key     string
	err     error
	secrets []string
}

func (e *s3OperationError) Error() string {
	message := redactS3Secrets(e.err.Error(), e.secrets...)
	return fmt.Sprintf("s3: %s %q: %s", e.op, e.key, message)
}

func (e *s3OperationError) Unwrap() error {
	return e.err
}

func (o *ObjectStore) wrapError(op, key string, err error) error {
	return &s3OperationError{op: op, key: key, err: err, secrets: o.secrets}
}

func redactS3Secrets(message string, secrets ...string) string {
	for _, secret := range secrets {
		if secret != "" {
			message = strings.ReplaceAll(message, secret, "[REDACTED]")
		}
	}
	return message
}
