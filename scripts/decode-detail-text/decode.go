package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

const (
	// maxDecodedDetailBytes is the maximum decompressed detail body this tool
	// is willing to hold in memory. The proxy caps archived response bodies at
	// 16 MiB, so 64 MiB covers any legacy object without allowing unbounded
	// gzip bombs.
	maxDecodedDetailBytes = int64(64 << 20)
	// maxStoredDetailBytes is the maximum object size read from S3, measured
	// before any gzip decompression.
	maxStoredDetailBytes = int64(64 << 20)
)

// ContentClass is the classification of a detail object body, after any gzip
// decompression.
type ContentClass int

const (
	// ContentRaw means the body is already the raw archived text: SSE, NDJSON,
	// plain text, or a JSON object. It must not be rewritten.
	ContentRaw ContentClass = iota
	// ContentJSONString means the body is a JSON-encoded string, as written by
	// version rc.7 and older. It is a repair candidate.
	ContentJSONString
	// ContentSuspicious means the body begins with a JSON string but decoding
	// it would not reproduce the source bytes exactly (invalid UTF-8, lone
	// surrogates, ...). It must never be rewritten.
	ContentSuspicious
)

func (c ContentClass) String() string {
	switch c {
	case ContentRaw:
		return "raw"
	case ContentJSONString:
		return "json_string"
	case ContentSuspicious:
		return "suspicious"
	default:
		return "unknown"
	}
}

// Classification is the result of ClassifyDetail.
type Classification struct {
	Class   ContentClass
	Decoded []byte // set only when Class is ContentJSONString
	Reason  string // set when Class is ContentSuspicious
}

// normalizeJSONDocument strips a leading UTF-8 BOM and surrounding whitespace.
// The legacy objects were written by JSON.stringify, which never emits either,
// but object stores and migration scripts can add a BOM or a trailing newline.
func normalizeJSONDocument(raw []byte) []byte {
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	return bytes.TrimSpace(raw)
}

// ClassifyDetail decides whether a decompressed detail body is a legacy
// JSON-encoded string. The rule is deliberately narrow: the normalized document
// must start with a double quote and parse as exactly one JSON string. A JSON
// object, array, number, or malformed text is raw content.
//
// A candidate is accepted only when re-encoding the decoded string reproduces
// the JSON document losslessly; otherwise decoding was lossy (invalid UTF-8 or
// lone surrogates are replaced with U+FFFD) and rewriting would corrupt data.
func ClassifyDetail(raw []byte) Classification {
	doc := normalizeJSONDocument(raw)
	if len(doc) == 0 || doc[0] != '"' {
		return Classification{Class: ContentRaw}
	}
	var decoded string
	if err := json.Unmarshal(doc, &decoded); err != nil {
		return Classification{Class: ContentRaw}
	}
	if !reencodesLosslessly(doc, decoded) {
		return Classification{
			Class:  ContentSuspicious,
			Reason: "JSON string does not re-encode losslessly",
		}
	}
	return Classification{Class: ContentJSONString, Decoded: []byte(decoded)}
}

// reencodesLosslessly reports whether marshal(decoded) reproduces the JSON
// document byte-for-byte. The primary check is exactly json.Marshal.
//
// A second, equivalent check covers legacy JavaScript encoding: JSON.stringify
// leaves '<', '>', and '&' unescaped, while encoding/json escapes them by
// default. That difference is representational only, so a re-encode with HTML
// escaping disabled is accepted after confirming it still decodes to the same
// string. Invalid UTF-8 and lone surrogate escapes stay lossy under both
// encoders because decoding substitutes U+FFFD.
func reencodesLosslessly(jsonDoc []byte, decoded string) bool {
	canonical, err := json.Marshal(decoded)
	if err != nil {
		return false
	}
	if bytes.Equal(canonical, jsonDoc) {
		return true
	}
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(decoded); err != nil {
		return false
	}
	equivalent := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	if !bytes.Equal(equivalent, jsonDoc) {
		return false
	}
	var check string
	if err := json.Unmarshal(equivalent, &check); err != nil {
		return false
	}
	return check == decoded
}

// DecompressDetail returns the decompressed body of a detail object.
//
// The body is decompressed when the object advertises Content-Encoding: gzip
// (or x-gzip) or when it starts with the gzip magic bytes. A gzip header without
// the magic is treated as stale metadata and the bytes are returned untouched;
// some S3-compatible stores and migration tools leave a decompressed body under
// an old Content-Encoding header.
func DecompressDetail(raw []byte, contentEncoding string) (body []byte, gzipped bool, err error) {
	headerGzip := strings.Contains(strings.ToLower(contentEncoding), "gzip")
	magicGzip := len(raw) >= 2 && raw[0] == 0x1f && raw[1] == 0x8b
	if !headerGzip && !magicGzip {
		return raw, false, nil
	}
	if !magicGzip {
		return raw, false, nil
	}
	reader, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, true, fmt.Errorf("gzip: %w", err)
	}
	defer reader.Close()
	body, err = readAllLimited(reader, maxDecodedDetailBytes)
	if err != nil {
		return nil, true, fmt.Errorf("gzip: %w", err)
	}
	return body, true, nil
}

// readAllLimited reads r fully and fails if it yields more than limit bytes, so
// a corrupt object cannot exhaust memory.
func readAllLimited(r io.Reader, limit int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("content exceeds %d bytes", limit)
	}
	return body, nil
}
