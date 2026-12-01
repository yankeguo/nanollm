package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func gzipBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := gzip.NewWriter(&buf)
	_, err := writer.Write(raw)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	return buf.Bytes()
}

func jsonString(t *testing.T, raw string) []byte {
	t.Helper()
	encoded, err := json.Marshal(raw)
	require.NoError(t, err)
	return encoded
}

func TestClassifyDetail(t *testing.T) {
	rawSSE := []byte("event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\"}}\n\nevent: response.completed\ndata: {\"type\":\"response.completed\"}\n\n")
	invalidUTF8JSON := append([]byte{'"'}, []byte("bad ")...)
	invalidUTF8JSON = append(invalidUTF8JSON, 0xff, 0xfe)
	invalidUTF8JSON = append(invalidUTF8JSON, []byte(" bytes\"")...)

	cases := []struct {
		name      string
		raw       []byte
		wantClass ContentClass
		wantBytes []byte
	}{
		{
			name:      "raw sse is untouched",
			raw:       rawSSE,
			wantClass: ContentRaw,
		},
		{
			name:      "json encoded sse is decoded",
			raw:       jsonString(t, string(rawSSE)),
			wantClass: ContentJSONString,
			wantBytes: rawSSE,
		},
		{
			name:      "json encoded plain text is decoded",
			raw:       jsonString(t, "hello\nworld"),
			wantClass: ContentJSONString,
			wantBytes: []byte("hello\nworld"),
		},
		{
			name:      "json object is untouched",
			raw:       []byte(`{"type":"response.created","response":{"id":"resp_1"}}`),
			wantClass: ContentRaw,
		},
		{
			name:      "json array is untouched",
			raw:       []byte(`[{"type":"response.created"}]`),
			wantClass: ContentRaw,
		},
		{
			name:      "json number is untouched",
			raw:       []byte(`42`),
			wantClass: ContentRaw,
		},
		{
			name:      "json literal is untouched",
			raw:       []byte(`true`),
			wantClass: ContentRaw,
		},
		{
			name:      "unterminated quote is untouched",
			raw:       []byte(`"unterminated`),
			wantClass: ContentRaw,
		},
		{
			name:      "empty content is untouched",
			raw:       nil,
			wantClass: ContentRaw,
		},
		{
			name:      "whitespace only is untouched",
			raw:       []byte(" \n\t "),
			wantClass: ContentRaw,
		},
		{
			name:      "bom prefixed json string is decoded",
			raw:       append([]byte("\xef\xbb\xbf"), jsonString(t, string(rawSSE))...),
			wantClass: ContentJSONString,
			wantBytes: rawSSE,
		},
		{
			name:      "bom prefixed raw text is untouched",
			raw:       append([]byte("\xef\xbb\xbf"), rawSSE...),
			wantClass: ContentRaw,
		},
		{
			name:      "trailing newline outside json string is tolerated",
			raw:       append(jsonString(t, "hello"), '\n'),
			wantClass: ContentJSONString,
			wantBytes: []byte("hello"),
		},
		{
			name:      "escaped newlines and quotes decode",
			raw:       []byte(`"line1\nline2 \"quoted\""`),
			wantClass: ContentJSONString,
			wantBytes: []byte("line1\nline2 \"quoted\""),
		},
		{
			name:      "unicode content decodes",
			raw:       []byte(`"héllo 世界"`),
			wantClass: ContentJSONString,
			wantBytes: []byte("héllo 世界"),
		},
		{
			name:      "javascript html escaping is representational only",
			raw:       []byte(`"a < b & c > d"`),
			wantClass: ContentJSONString,
			wantBytes: []byte("a < b & c > d"),
		},
		{
			name:      "invalid utf8 inside json string is suspicious",
			raw:       invalidUTF8JSON,
			wantClass: ContentSuspicious,
		},
		{
			name:      "lone surrogate is suspicious",
			raw:       []byte(`"lone \ud800 surrogate"`),
			wantClass: ContentSuspicious,
		},
		{
			name:      "raw non utf8 text is untouched",
			raw:       []byte{0xff, 0xfe, 'a', 'b'},
			wantClass: ContentRaw,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyDetail(tc.raw)
			require.Equal(t, tc.wantClass, got.Class)
			if tc.wantClass == ContentJSONString {
				require.Equal(t, tc.wantBytes, got.Decoded)
				require.Empty(t, got.Reason)
				return
			}
			require.Nil(t, got.Decoded)
			if tc.wantClass == ContentSuspicious {
				require.NotEmpty(t, got.Reason)
			} else {
				require.Empty(t, got.Reason)
			}
		})
	}
}

func TestDecompressDetail(t *testing.T) {
	rawSSE := []byte("event: response.created\ndata: {\"type\":\"response.created\"}\n\n")
	compressed := gzipBytes(t, rawSSE)

	cases := []struct {
		name            string
		raw             []byte
		contentEncoding string
		want            []byte
		wantGzip        bool
		wantErr         bool
	}{
		{
			name: "plain body is returned as is",
			raw:  rawSSE,
			want: rawSSE,
		},
		{
			name:            "stale gzip header on a plain body is ignored",
			raw:             rawSSE,
			contentEncoding: "gzip",
			want:            rawSSE,
		},
		{
			name:     "gzip magic without header is decompressed",
			raw:      compressed,
			want:     rawSSE,
			wantGzip: true,
		},
		{
			name:            "gzip body with gzip header is decompressed",
			raw:             compressed,
			contentEncoding: "gzip",
			want:            rawSSE,
			wantGzip:        true,
		},
		{
			name:            "uppercase x-gzip header is accepted",
			raw:             compressed,
			contentEncoding: "X-GZIP",
			want:            rawSSE,
			wantGzip:        true,
		},
		{
			name:            "malformed gzip body fails",
			raw:             []byte{0x1f, 0x8b, 0x08, 0x00, 0x00},
			contentEncoding: "gzip",
			wantGzip:        true,
			wantErr:         true,
		},
		{
			name:     "gzip of empty body decompresses to empty",
			raw:      gzipBytes(t, nil),
			want:     []byte{},
			wantGzip: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, gzipped, err := DecompressDetail(tc.raw, tc.contentEncoding)
			if tc.wantErr {
				require.Error(t, err)
				require.True(t, gzipped)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantGzip, gzipped)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestGzipEncodedJSONStringIsDecoded(t *testing.T) {
	rawSSE := []byte("event: response.created\ndata: {\"type\":\"response.created\"}\n\n")
	compressed := gzipBytes(t, jsonString(t, string(rawSSE)))

	body, gzipped, err := DecompressDetail(compressed, "gzip")
	require.NoError(t, err)
	require.True(t, gzipped)

	got := ClassifyDetail(body)
	require.Equal(t, ContentJSONString, got.Class)
	require.Equal(t, rawSSE, got.Decoded)
}

func TestReadAllLimited(t *testing.T) {
	body, err := readAllLimited(bytes.NewReader([]byte("hello")), 5)
	require.NoError(t, err)
	require.Equal(t, []byte("hello"), body)

	_, err = readAllLimited(bytes.NewReader([]byte("hello")), 4)
	require.Error(t, err)
}

func TestNegativeControlRelaxedAnyJSONRuleWouldMisfire(t *testing.T) {
	// Negative control 1: the repair predicate must be "is exactly one JSON
	// string", not "is any JSON". If the predicate were relaxed to
	// json.Valid, JSON-object detail bodies (legacy request archives) would be
	// classified as repair candidates, and the "json object is untouched" table
	// case above fails.
	objectDetail := []byte(`{"type":"response.created","response":{"id":"resp_1"}}`)
	relaxedNeedsRepair := func(raw []byte) bool {
		doc := normalizeJSONDocument(raw)
		return len(doc) > 0 && json.Valid(doc)
	}

	require.Equal(t, ContentRaw, ClassifyDetail(objectDetail).Class,
		"production rule must leave JSON objects untouched")
	require.True(t, relaxedNeedsRepair(objectDetail),
		"relaxed 'any JSON' rule would wrongly flag the JSON object; the table case guards this regression")
	t.Logf("production classifier: %s; relaxed json.Valid rule: needs repair=%v", ClassifyDetail(objectDetail).Class, relaxedNeedsRepair(objectDetail))
}

func TestNegativeControlLosslessCheckRemovalWouldCorrupt(t *testing.T) {
	// Negative control 2: construct a JSON string whose payload contains
	// invalid UTF-8. encoding/json still decodes it, silently replacing the bad
	// bytes with U+FFFD. Without the re-encode guard the tool would write the
	// replacement characters and corrupt the archived body; with the guard the
	// object is reported suspicious and never written.
	payload := append([]byte("bad "), 0xff, 0xfe)
	payload = append(payload, []byte(" bytes")...)
	doc := append([]byte{'"'}, payload...)
	doc = append(doc, '"')

	got := ClassifyDetail(doc)
	require.Equal(t, ContentSuspicious, got.Class)
	require.Nil(t, got.Decoded)

	// Simulate the guard being removed: the decode that would have been written.
	var decoded string
	require.NoError(t, json.Unmarshal(doc, &decoded))
	wouldWrite := []byte(decoded)
	require.False(t, bytes.Equal(payload, wouldWrite), "lossy decode must differ from the source payload")
	require.Contains(t, decoded, "\uFFFD")
	require.False(t, reencodesLosslessly(doc, decoded))

	t.Logf("source payload bytes:  % x", payload)
	t.Logf("decoded payload bytes: % x", wouldWrite)
	t.Logf("would-write equals source: %v (a writer without the guard corrupts the object)", bytes.Equal(payload, wouldWrite))
}
