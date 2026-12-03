package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
)

type requestMeta struct {
	Model  string
	Stream bool
	Body   []byte
	raw    map[string]json.RawMessage
}

func parseRequest(body []byte) (*requestMeta, error) {
	raw, err := decodeJSONRawObject(body)
	if err != nil {
		return nil, fmt.Errorf("invalid json body: %w", err)
	}
	model, err := rawJSONString(raw["model"])
	if err != nil {
		return nil, fmt.Errorf("request body model must be a string")
	}
	if model == "" {
		return nil, fmt.Errorf("request body missing model")
	}
	stream, _ := rawJSONBool(raw["stream"])
	return &requestMeta{Model: model, Stream: stream, Body: body, raw: raw}, nil
}

func rewriteMetaRequest(meta *requestMeta, upstreamModel string, injectStreamUsage bool) ([]byte, error) {
	if meta == nil || meta.raw == nil {
		var body []byte
		var stream bool
		if meta != nil {
			body = meta.Body
			stream = meta.Stream
		}
		return rewriteRequest(body, upstreamModel, stream, injectStreamUsage)
	}
	return rewriteParsedRequest(maps.Clone(meta.raw), upstreamModel, meta.Stream, injectStreamUsage)
}

func rewriteRequest(body []byte, upstreamModel string, stream, injectStreamUsage bool) ([]byte, error) {
	raw, err := decodeJSONRawObject(body)
	if err != nil {
		return nil, err
	}
	return rewriteParsedRequest(raw, upstreamModel, stream, injectStreamUsage)
}

func rewriteParsedRequest(raw map[string]json.RawMessage, upstreamModel string, stream, injectStreamUsage bool) ([]byte, error) {
	if upstreamModel != "" {
		b, err := encodeJSONValue(upstreamModel)
		if err != nil {
			return nil, err
		}
		raw["model"] = b
	}
	// Chat Completions and Completions (legacy) document stream_options.include_usage.
	// Responses uses stream_options.include_obfuscation only; Anthropic has no such field;
	// embeddings does not stream. Never inject include_usage onto those bodies.
	if stream && injectStreamUsage {
		opts, err := ensureIncludeUsage(raw["stream_options"])
		if err != nil {
			return nil, err
		}
		raw["stream_options"] = opts
	}
	return encodeJSONRawObject(raw)
}

func ensureIncludeUsage(opts json.RawMessage) (json.RawMessage, error) {
	if jsonBlank(opts) {
		return json.RawMessage(`{"include_usage":true}`), nil
	}
	nested, err := decodeJSONRawObject(opts)
	if err != nil {
		return nil, err
	}
	if _, ok := nested["include_usage"]; ok {
		return opts, nil
	}
	nested["include_usage"] = json.RawMessage("true")
	return encodeJSONRawObject(nested)
}

func jsonBlank(raw json.RawMessage) bool {
	s := bytes.TrimSpace(raw)
	return len(s) == 0 || bytes.Equal(s, []byte("null"))
}

func decodeJSONRawObject(body []byte) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	var raw map[string]json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, fmt.Errorf("json object required")
	}
	if _, err := dec.Token(); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("trailing data")
		}
		return nil, err
	}
	return raw, nil
}

func encodeJSONRawObject(raw map[string]json.RawMessage) ([]byte, error) {
	return encodeJSONValue(raw)
}

func encodeJSONValue(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	out := buf.Bytes()
	if n := len(out); n > 0 && out[n-1] == '\n' {
		out = out[:n-1]
	}
	return out, nil
}

func rawJSONString(raw json.RawMessage) (string, error) {
	if jsonBlank(raw) {
		return "", nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", err
	}
	return s, nil
}

func rawJSONBool(raw json.RawMessage) (bool, error) {
	if jsonBlank(raw) {
		return false, nil
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return false, err
	}
	return b, nil
}
