package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

// maxSSEScan caps an incomplete SSE line held for usage parsing. Responses
// `response.completed` embeds the full output object on one data line, so this
// matches the in-memory call-log spool threshold rather than a 1MiB thinking-delta guess.
var maxSSEScan = maxInlineDetailBytes

type tokenUsage struct {
	Input         int64
	Output        int64
	CacheRead     int64
	CacheCreation int64
	Uncached      int64
	ResponseModel string
}

func (u tokenUsage) empty() bool {
	return u.Input == 0 && u.Output == 0 && u.CacheRead == 0 && u.CacheCreation == 0 && u.Uncached == 0
}

func mergeUsage(dst *tokenUsage, src tokenUsage) {
	if src.empty() && src.ResponseModel == "" {
		return
	}
	if src.Input != 0 {
		dst.Input = src.Input
	}
	if src.Output != 0 {
		dst.Output = src.Output
	}
	if src.CacheRead != 0 {
		dst.CacheRead = src.CacheRead
	}
	if src.CacheCreation != 0 {
		dst.CacheCreation = src.CacheCreation
	}
	if src.ResponseModel != "" {
		dst.ResponseModel = src.ResponseModel
	}
	if src.Uncached != 0 {
		dst.Uncached = src.Uncached
	} else {
		dst.fillUncached()
	}
}

func (u *tokenUsage) fillUncached() {
	if u.Input == 0 {
		return
	}
	left := u.Input - u.CacheRead - u.CacheCreation
	if left < 0 {
		left = 0
	}
	u.Uncached = left
}

// jsonInt64 accepts JSON integers, integer-valued floats, and numeric strings.
// Some compatible gateways serialize usage counts as 1.0 or "11".
type jsonInt64 int64

func (n *jsonInt64) UnmarshalJSON(b []byte) error {
	if jsonBlank(b) {
		*n = 0
		return nil
	}
	b = bytes.TrimSpace(b)
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		b = bytes.TrimSpace([]byte(s))
		if len(b) == 0 {
			*n = 0
			return nil
		}
	}
	var i int64
	if err := json.Unmarshal(b, &i); err == nil {
		*n = jsonInt64(i)
		return nil
	}
	var f float64
	if err := json.Unmarshal(b, &f); err != nil {
		return err
	}
	*n = jsonInt64(f)
	return nil
}

type usageFields struct {
	PromptTokens             jsonInt64 `json:"prompt_tokens"`
	CompletionTokens         jsonInt64 `json:"completion_tokens"`
	TotalTokens              jsonInt64 `json:"total_tokens"`
	InputTokens              jsonInt64 `json:"input_tokens"`
	OutputTokens             jsonInt64 `json:"output_tokens"`
	CachedTokens             jsonInt64 `json:"cached_tokens"`
	CacheReadInputTokens     jsonInt64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens jsonInt64 `json:"cache_creation_input_tokens"`
	PromptCacheHitTokens     jsonInt64 `json:"prompt_cache_hit_tokens"`
	PromptCacheMissTokens    jsonInt64 `json:"prompt_cache_miss_tokens"`
	// PromptEvalCount/EvalCount are Ollama /api/chat's flat top-level usage
	// fields (prompt and completion token counts).
	PromptEvalCount jsonInt64 `json:"prompt_eval_count"`
	EvalCount       jsonInt64 `json:"eval_count"`
	// ImageTokens is a top-level field only on DashScope multimodal embedding
	// responses (qwen*-vl-embedding, multimodal-embedding-v1), where
	// input_tokens excludes visual tokens.
	ImageTokens         jsonInt64 `json:"image_tokens"`
	PromptTokensDetails *struct {
		CachedTokens jsonInt64 `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	InputTokensDetails *struct {
		CachedTokens jsonInt64 `json:"cached_tokens"`
		// DashScope tongyi-embedding-vision-* breaks down input_tokens here;
		// those tokens are already counted in input_tokens, so these fields
		// are parsed for completeness but never added.
		ImageTokens jsonInt64 `json:"image_tokens"`
		TextTokens  jsonInt64 `json:"text_tokens"`
	} `json:"input_tokens_details"`
	CacheCreation *struct {
		Ephemeral5mInputTokens jsonInt64 `json:"ephemeral_5m_input_tokens"`
		Ephemeral1hInputTokens jsonInt64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
}

func (u usageFields) asTokenUsage() tokenUsage {
	cacheRead := int64(u.CacheReadInputTokens)
	if cacheRead == 0 {
		cacheRead = int64(u.PromptCacheHitTokens)
	}
	if cacheRead == 0 && u.PromptTokensDetails != nil {
		cacheRead = int64(u.PromptTokensDetails.CachedTokens)
	}
	if cacheRead == 0 && u.InputTokensDetails != nil {
		cacheRead = int64(u.InputTokensDetails.CachedTokens)
	}
	if cacheRead == 0 {
		cacheRead = int64(u.CachedTokens)
	}

	cacheCreation := int64(u.CacheCreationInputTokens)
	if cacheCreation == 0 && u.CacheCreation != nil {
		cacheCreation = int64(u.CacheCreation.Ephemeral5mInputTokens + u.CacheCreation.Ephemeral1hInputTokens)
	}

	in := int64(u.PromptTokens)
	if in == 0 {
		in = int64(u.InputTokens)
		// Anthropic input_tokens is tokens after the last cache breakpoint
		// (not the full prompt). OpenAI prompt_tokens / Responses
		// input_tokens already include cached tokens and use *tokens_details
		// instead of cache_read_input_tokens, so this add is a no-op there.
		in += int64(u.CacheReadInputTokens) + cacheCreation
	}
	if in == 0 {
		// Ollama /api/chat reports a flat prompt_eval_count.
		in = int64(u.PromptEvalCount)
	}
	// DashScope qwen multimodal embeddings report visual tokens as a
	// top-level image_tokens not included in input_tokens. The tongyi
	// series puts them in input_tokens_details instead and already counts
	// them in input_tokens, so only the top-level field is added here.
	in += int64(u.ImageTokens)
	out := int64(u.CompletionTokens)
	if out == 0 {
		out = int64(u.OutputTokens)
	}
	if out == 0 {
		// Ollama /api/chat reports a flat eval_count.
		out = int64(u.EvalCount)
	}
	// Embeddings (and some gateways) report only total_tokens, or omit
	// prompt_tokens. Do not let total_tokens override an already-parsed input.
	if in == 0 {
		total := int64(u.TotalTokens)
		if total > 0 {
			in = total - out
			if in < 0 {
				in = 0
			}
		}
	}

	usage := tokenUsage{
		Input:         in,
		Output:        out,
		CacheRead:     cacheRead,
		CacheCreation: cacheCreation,
		Uncached:      int64(u.PromptCacheMissTokens),
	}
	if usage.Uncached == 0 {
		usage.fillUncached()
	}
	return usage
}

type nestedUsage struct {
	Model string       `json:"model"`
	Usage *usageFields `json:"usage"`
}

type usageEnvelope struct {
	usageFields
	Model    string       `json:"model"`
	Usage    *usageFields `json:"usage"`
	Message  *nestedUsage `json:"message"`
	Response *nestedUsage `json:"response"`
}

func mergeNestedUsage(out *tokenUsage, nested *nestedUsage) {
	if nested == nil {
		return
	}
	if nested.Model != "" {
		out.ResponseModel = nested.Model
	}
	if nested.Usage != nil {
		u := nested.Usage.asTokenUsage()
		u.ResponseModel = nested.Model
		if u.ResponseModel == "" {
			u.ResponseModel = out.ResponseModel
		}
		mergeUsage(out, u)
	}
}

func parseUsageJSON(body []byte) tokenUsage {
	var resp usageEnvelope
	if err := json.Unmarshal(body, &resp); err != nil {
		return tokenUsage{}
	}
	return resp.tokenUsage()
}

const (
	maxUsageJSONValueBytes = 1 << 20
	maxUsageJSONKeyBytes   = 256
	maxUsageJSONDepth      = 128
)

var errInvalidUsageJSON = errors.New("invalid usage JSON")

// usageJSONScanner is a small, allocation-bounded JSON lexer. Unknown values
// are validated and skipped without being accumulated; only usage-bearing
// values are captured, with a hard cap, for encoding/json to decode.
type usageJSONScanner struct {
	r       io.Reader
	buf     []byte
	off     int
	pending error
	value   []byte
	key     []byte
}

func (s *usageJSONScanner) readByte() (byte, error) {
	for s.off >= len(s.buf) {
		if s.pending != nil {
			return 0, s.pending
		}
		n, err := s.r.Read(s.buf[:cap(s.buf)])
		if n > 0 {
			s.buf = s.buf[:n]
			s.off = 0
			s.pending = err
			break
		}
		if err != nil {
			return 0, err
		}
		return 0, io.ErrNoProgress
	}
	c := s.buf[s.off]
	s.off++
	return c, nil
}

func (s *usageJSONScanner) unreadByte() {
	s.off--
}

func (s *usageJSONScanner) nextNonSpace() (byte, error) {
	for {
		c, err := s.readByte()
		if err != nil {
			return 0, err
		}
		switch c {
		case ' ', '\t', '\r', '\n':
			continue
		}
		return c, nil
	}
}

func appendUsageJSONByte(dst []byte, c byte, collect bool, limit int) ([]byte, error) {
	if !collect {
		return dst, nil
	}
	if len(dst) >= limit {
		return nil, errInvalidUsageJSON
	}
	return append(dst, c), nil
}

// scanString scans the bytes after an opening quote. When collect is true the
// returned bytes include both quotes, ready for json.Unmarshal.
func (s *usageJSONScanner) scanString(dst []byte, collect bool, limit int) ([]byte, error) {
	var err error
	for {
		c, readErr := s.readByte()
		if readErr != nil {
			return nil, readErr
		}
		dst, err = appendUsageJSONByte(dst, c, collect, limit)
		if err != nil {
			return nil, err
		}
		switch c {
		case '"':
			return dst, nil
		case '\\':
			escape, readErr := s.readByte()
			if readErr != nil {
				return nil, readErr
			}
			dst, err = appendUsageJSONByte(dst, escape, collect, limit)
			if err != nil {
				return nil, err
			}
			switch escape {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			case 'u':
				for i := 0; i < 4; i++ {
					hex, readErr := s.readByte()
					if readErr != nil {
						return nil, readErr
					}
					if !((hex >= '0' && hex <= '9') || (hex >= 'a' && hex <= 'f') || (hex >= 'A' && hex <= 'F')) {
						return nil, errInvalidUsageJSON
					}
					dst, err = appendUsageJSONByte(dst, hex, collect, limit)
					if err != nil {
						return nil, err
					}
				}
			default:
				return nil, errInvalidUsageJSON
			}
		default:
			if c < 0x20 {
				return nil, errInvalidUsageJSON
			}
		}
	}
}

func (s *usageJSONScanner) scanPrimitive(first byte, dst []byte, collect bool, limit int) ([]byte, error) {
	var err error
	dst, err = appendUsageJSONByte(dst, first, collect, limit)
	if err != nil {
		return nil, err
	}
	for {
		c, readErr := s.readByte()
		if readErr == io.EOF {
			return dst, nil
		}
		if readErr != nil {
			return nil, readErr
		}
		switch c {
		case ' ', '\t', '\r', '\n', ',', '}', ']':
			s.unreadByte()
			return dst, nil
		}
		dst, err = appendUsageJSONByte(dst, c, collect, limit)
		if err != nil {
			return nil, err
		}
	}
}

// scanValue validates one complete JSON value. If collect is false, strings and
// containers occupy no additional memory and only a small primitive buffer is
// used to validate numbers and literals.
func (s *usageJSONScanner) scanValue(depth int, dst []byte, collect bool, limit int) ([]byte, error) {
	if depth > maxUsageJSONDepth {
		return nil, errInvalidUsageJSON
	}
	c, err := s.nextNonSpace()
	if err != nil {
		return nil, err
	}
	dst, err = appendUsageJSONByte(dst, c, collect, limit)
	if err != nil {
		return nil, err
	}
	switch c {
	case '"':
		return s.scanString(dst, collect, limit)
	case '{':
		for {
			c, err = s.nextNonSpace()
			if err != nil {
				return nil, err
			}
			dst, err = appendUsageJSONByte(dst, c, collect, limit)
			if err != nil {
				return nil, err
			}
			if c == '}' {
				return dst, nil
			}
			if c != '"' {
				return nil, errInvalidUsageJSON
			}
			dst, err = s.scanString(dst, collect, limit)
			if err != nil {
				return nil, err
			}
			c, err = s.nextNonSpace()
			if err != nil || c != ':' {
				return nil, errInvalidUsageJSON
			}
			dst, err = appendUsageJSONByte(dst, c, collect, limit)
			if err != nil {
				return nil, err
			}
			dst, err = s.scanValue(depth+1, dst, collect, limit)
			if err != nil {
				return nil, err
			}
			c, err = s.nextNonSpace()
			if err != nil {
				return nil, err
			}
			dst, err = appendUsageJSONByte(dst, c, collect, limit)
			if err != nil {
				return nil, err
			}
			if c == '}' {
				return dst, nil
			}
			if c != ',' {
				return nil, errInvalidUsageJSON
			}
		}
	case '[':
		for {
			c, err = s.nextNonSpace()
			if err != nil {
				return nil, err
			}
			if c == ']' {
				dst, err = appendUsageJSONByte(dst, c, collect, limit)
				return dst, err
			}
			s.unreadByte()
			dst, err = s.scanValue(depth+1, dst, collect, limit)
			if err != nil {
				return nil, err
			}
			c, err = s.nextNonSpace()
			if err != nil {
				return nil, err
			}
			dst, err = appendUsageJSONByte(dst, c, collect, limit)
			if err != nil {
				return nil, err
			}
			if c == ']' {
				return dst, nil
			}
			if c != ',' {
				return nil, errInvalidUsageJSON
			}
		}
	default:
		if collect {
			return s.scanPrimitive(c, dst[:len(dst)-1], true, limit)
		}
		// Even an unknown primitive needs syntax validation. JSON numbers and
		// literals are tiny in real responses; cap pathological values rather
		// than allowing an unbounded scratch buffer.
		s.value = s.value[:0]
		s.value, err = s.scanPrimitive(c, s.value, true, 128)
		if err != nil || !json.Valid(s.value) {
			return nil, errInvalidUsageJSON
		}
		return dst, nil
	}
}

func (s *usageJSONScanner) decodeValue(dst any) error {
	var err error
	s.value = s.value[:0]
	s.value, err = s.scanValue(0, s.value, true, maxUsageJSONValueBytes)
	if err != nil || !json.Valid(s.value) {
		return errInvalidUsageJSON
	}
	return json.Unmarshal(s.value, dst)
}

// scanKey scans a JSON object key after its opening quote. Keys exceeding
// maxUsageJSONKeyBytes are still syntax-validated and skipped, returning "" so
// oversized unknown keys never break usage parsing.
func (s *usageJSONScanner) scanKey() (string, error) {
	s.key = s.key[:0]
	s.key = append(s.key, '"')
	collect := true
	for {
		c, readErr := s.readByte()
		if readErr != nil {
			return "", readErr
		}
		if collect {
			if len(s.key) >= maxUsageJSONKeyBytes {
				collect = false
			} else {
				s.key = append(s.key, c)
			}
		}
		switch c {
		case '"':
			if !collect {
				return "", nil
			}
			var key string
			if json.Unmarshal(s.key, &key) != nil {
				return "", errInvalidUsageJSON
			}
			return key, nil
		case '\\':
			escape, readErr := s.readByte()
			if readErr != nil {
				return "", readErr
			}
			if collect {
				if len(s.key) >= maxUsageJSONKeyBytes {
					collect = false
				} else {
					s.key = append(s.key, escape)
				}
			}
			switch escape {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			case 'u':
				for i := 0; i < 4; i++ {
					hex, readErr := s.readByte()
					if readErr != nil {
						return "", readErr
					}
					if !((hex >= '0' && hex <= '9') || (hex >= 'a' && hex <= 'f') || (hex >= 'A' && hex <= 'F')) {
						return "", errInvalidUsageJSON
					}
					if collect {
						if len(s.key) >= maxUsageJSONKeyBytes {
							collect = false
						} else {
							s.key = append(s.key, hex)
						}
					}
				}
			default:
				return "", errInvalidUsageJSON
			}
		default:
			if c < 0x20 {
				return "", errInvalidUsageJSON
			}
		}
	}
}

// scanNestedUsage incrementally scans message/response. Their output/content
// fields can be arbitrarily large, so only model and usage are decoded; every
// other value is validated and skipped just like an unknown top-level field.
func (s *usageJSONScanner) scanNestedUsage(dst **nestedUsage) error {
	c, err := s.nextNonSpace()
	if err != nil {
		return err
	}
	if c == 'n' {
		s.value = s.value[:0]
		s.value, err = s.scanPrimitive(c, s.value, true, 4)
		if err != nil || string(s.value) != "null" {
			return errInvalidUsageJSON
		}
		*dst = nil
		return nil
	}
	if c != '{' {
		return errInvalidUsageJSON
	}
	nested := *dst
	if nested == nil {
		nested = new(nestedUsage)
		*dst = nested
	}
	for {
		c, err = s.nextNonSpace()
		if err != nil {
			return err
		}
		if c == '}' {
			return nil
		}
		if c != '"' {
			return errInvalidUsageJSON
		}
		key, err := s.scanKey()
		if err != nil {
			return err
		}
		c, err = s.nextNonSpace()
		if err != nil || c != ':' {
			return errInvalidUsageJSON
		}

		switch key {
		case "model":
			err = s.decodeValue(&nested.Model)
		case "usage":
			err = s.decodeValue(&nested.Usage)
		default:
			s.value = s.value[:0]
			_, err = s.scanValue(0, nil, false, 0)
		}
		if err != nil {
			return err
		}

		c, err = s.nextNonSpace()
		if err != nil {
			return err
		}
		if c == '}' {
			return nil
		}
		if c != ',' {
			return errInvalidUsageJSON
		}
	}
}

func (s *usageJSONScanner) scanEnvelope(resp *usageEnvelope) error {
	for {
		c, err := s.nextNonSpace()
		if err != nil {
			return err
		}
		if c == '}' {
			return nil
		}
		if c != '"' {
			return errInvalidUsageJSON
		}
		key, err := s.scanKey()
		if err != nil {
			return err
		}
		c, err = s.nextNonSpace()
		if err != nil || c != ':' {
			return errInvalidUsageJSON
		}

		var dst any
		var nested **nestedUsage
		switch key {
		case "model":
			dst = &resp.Model
		case "usage":
			dst = &resp.Usage
		case "message":
			nested = &resp.Message
		case "response":
			nested = &resp.Response
		case "prompt_tokens":
			dst = &resp.PromptTokens
		case "completion_tokens":
			dst = &resp.CompletionTokens
		case "total_tokens":
			dst = &resp.TotalTokens
		case "input_tokens":
			dst = &resp.InputTokens
		case "output_tokens":
			dst = &resp.OutputTokens
		case "cached_tokens":
			dst = &resp.CachedTokens
		case "cache_read_input_tokens":
			dst = &resp.CacheReadInputTokens
		case "cache_creation_input_tokens":
			dst = &resp.CacheCreationInputTokens
		case "prompt_cache_hit_tokens":
			dst = &resp.PromptCacheHitTokens
		case "prompt_cache_miss_tokens":
			dst = &resp.PromptCacheMissTokens
		case "prompt_eval_count":
			dst = &resp.PromptEvalCount
		case "eval_count":
			dst = &resp.EvalCount
		case "image_tokens":
			dst = &resp.ImageTokens
		case "prompt_tokens_details":
			dst = &resp.PromptTokensDetails
		case "input_tokens_details":
			dst = &resp.InputTokensDetails
		case "cache_creation":
			dst = &resp.CacheCreation
		}
		if nested != nil {
			if err := s.scanNestedUsage(nested); err != nil {
				return err
			}
		} else if dst != nil {
			if err := s.decodeValue(dst); err != nil {
				return err
			}
		} else {
			s.value = s.value[:0]
			if _, err := s.scanValue(0, nil, false, 0); err != nil {
				return err
			}
		}

		c, err = s.nextNonSpace()
		if err != nil {
			return err
		}
		if c == '}' {
			return nil
		}
		if c != ',' {
			return errInvalidUsageJSON
		}
	}
}

// parseUsageJSONReader incrementally inspects a spooled JSON response. Its
// read buffer and captured usage values are bounded independently of the body
// size, so a huge unknown string never becomes a Go string or decoder buffer.
func parseUsageJSONReader(body io.Reader) tokenUsage {
	s := usageJSONScanner{r: body, buf: make([]byte, 0, 32*1024)}
	var resp usageEnvelope
	c, err := s.nextNonSpace()
	if err != nil {
		return tokenUsage{}
	}
	if c == '{' {
		err = s.scanEnvelope(&resp)
	} else if c == 'n' {
		s.value = s.value[:0]
		s.value, err = s.scanPrimitive(c, s.value, true, 4)
		if err == nil && string(s.value) != "null" {
			err = errInvalidUsageJSON
		}
	} else {
		err = errInvalidUsageJSON
	}
	if err != nil {
		return tokenUsage{}
	}
	if _, err := s.nextNonSpace(); err != io.EOF {
		return tokenUsage{}
	}
	return resp.tokenUsage()
}

func (resp usageEnvelope) tokenUsage() tokenUsage {
	var out tokenUsage
	// Ollama /api/chat has no usage object: prompt_eval_count/eval_count sit
	// flat at the top level. Other protocols leave these fields zero, so this
	// merge is a no-op for them.
	mergeUsage(&out, resp.usageFields.asTokenUsage())
	// Anthropic-style {"type":"message_start","message":{"model":...,"usage":...}}
	mergeNestedUsage(&out, resp.Message)
	// OpenAI Responses SSE {"type":"response.completed","response":{"model":...,"usage":...}}
	mergeNestedUsage(&out, resp.Response)
	if resp.Model != "" {
		out.ResponseModel = resp.Model
	}
	if resp.Usage != nil {
		mergeUsage(&out, resp.Usage.asTokenUsage())
	}
	return out
}

const sseComment = ":\n\n"

// sseKeepaliveInterval is how often to emit an SSE comment while the upstream
// body is idle. Thinking models can sit silent for minutes after HTTP 200;
// without comments, clients and middle proxies idle-timeout and cancel us.
const sseKeepaliveInterval = 15 * time.Second

func parseUsageSSELine(line []byte) tokenUsage {
	line = bytes.TrimSpace(line)
	if !bytes.HasPrefix(line, []byte("data:")) {
		return tokenUsage{}
	}
	payload := bytes.TrimSpace(line[len("data:"):])
	if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
		return tokenUsage{}
	}
	return parseUsageJSON(payload)
}

type sseLineEnvelope struct {
	usageFields
	Model    string          `json:"model"`
	Message  json.RawMessage `json:"message"`
	Response json.RawMessage `json:"response"`
	Type     string          `json:"type"`
	Choices  json.RawMessage `json:"choices"`
	Error    json.RawMessage `json:"error"`
	Usage    json.RawMessage `json:"usage"`
}

func unmarshalNestedUsage(raw json.RawMessage) *nestedUsage {
	s := bytes.TrimSpace(raw)
	if len(s) == 0 || s[0] != '{' {
		return nil
	}
	var nested nestedUsage
	if json.Unmarshal(s, &nested) != nil {
		return nil
	}
	return &nested
}

func unmarshalUsageFields(raw json.RawMessage) *usageFields {
	if jsonBlank(raw) {
		return nil
	}
	var u usageFields
	if json.Unmarshal(raw, &u) != nil {
		return nil
	}
	return &u
}

func (ev sseLineEnvelope) tokenUsage() tokenUsage {
	return usageEnvelope{
		usageFields: ev.usageFields,
		Model:       ev.Model,
		Usage:       unmarshalUsageFields(ev.Usage),
		Message:     unmarshalNestedUsage(ev.Message),
		Response:    unmarshalNestedUsage(ev.Response),
	}.tokenUsage()
}

type ndjsonLineEnvelope struct {
	usageFields
	Model    string          `json:"model"`
	Usage    json.RawMessage `json:"usage"`
	Message  json.RawMessage `json:"message"`
	Response json.RawMessage `json:"response"`
	Done     *bool           `json:"done"`
	Error    json.RawMessage `json:"error"`
}

func (ev ndjsonLineEnvelope) tokenUsage() tokenUsage {
	return usageEnvelope{
		usageFields: ev.usageFields,
		Model:       ev.Model,
		Usage:       unmarshalUsageFields(ev.Usage),
		Message:     unmarshalNestedUsage(ev.Message),
		Response:    unmarshalNestedUsage(ev.Response),
	}.tokenUsage()
}

// copySSE returns the parsed usage, the first output-eligible line time, the
// protocol completion-marker time, and whether the stream carried an in-band
// error event. The error return is only the copy error: a stream that reports
// an error event and then a completion marker copies cleanly, so sawError is
// the separate signal callers use to reject the measurement window.
func copySSE(dst, ping io.Writer, src io.Reader, keepalive time.Duration) (tokenUsage, time.Time, time.Time, bool, error) {
	var usage tokenUsage
	var firstToken, completedAt time.Time
	var sawError bool
	var eventName string
	err := pumpStream(dst, ping, src, keepalive, func(line []byte) {
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			eventName = ""
			return
		}
		if bytes.HasPrefix(trimmed, []byte("event:")) {
			eventName = string(bytes.TrimSpace(trimmed[len("event:"):]))
			if eventName == "error" {
				sawError = true
			}
			if completedAt.IsZero() && (eventName == "message_stop" || eventName == "response.completed") {
				completedAt = time.Now()
			}
			return
		}
		payload, ok := sseDataPayload(trimmed)
		if !ok {
			return
		}
		if bytes.Equal(payload, []byte("[DONE]")) {
			if completedAt.IsZero() {
				completedAt = time.Now()
			}
			return
		}
		var ev sseLineEnvelope
		if json.Unmarshal(payload, &ev) != nil {
			if firstToken.IsZero() && eventName != "error" {
				firstToken = time.Now()
			}
			return
		}
		isErr := eventName == "error" || ev.Type == "error" || streamErrorValue(ev.Error)
		if isErr {
			sawError = true
		}
		if firstToken.IsZero() && !isErr && sseEnvelopeCarriesOutput(ev.Type, ev.Choices, ev.Usage) {
			firstToken = time.Now()
		}
		if completedAt.IsZero() && (ev.Type == "message_stop" || ev.Type == "response.completed") {
			completedAt = time.Now()
		}
		mergeUsage(&usage, ev.tokenUsage())
	})
	return usage, firstToken, completedAt, sawError, err
}

// copyNDJSON copies an Ollama-style newline-delimited JSON stream. NDJSON has
// no comment syntax, so no keepalive can be injected; the first output-bearing
// line is the TTFT signal and `"done":true` is the completion marker. Like
// copySSE, it reports an in-band error separately from the copy error.
func copyNDJSON(dst io.Writer, src io.Reader) (tokenUsage, time.Time, time.Time, bool, error) {
	var usage tokenUsage
	var firstToken, completedAt time.Time
	var sawError bool
	err := pumpStream(dst, dst, src, 0, func(line []byte) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			return
		}
		var ev ndjsonLineEnvelope
		if json.Unmarshal(line, &ev) != nil {
			if firstToken.IsZero() {
				firstToken = time.Now()
			}
			return
		}
		isErr := streamErrorValue(ev.Error)
		if isErr {
			sawError = true
		}
		// Ollama sends role-only/empty message chunks before real output and a
		// final "done":true object; neither is a token.
		if firstToken.IsZero() && !isErr && ndjsonEnvelopeCarriesOutput(ev.Done, ev.Message, ev.Response) {
			firstToken = time.Now()
		}
		if completedAt.IsZero() && ev.Done != nil && *ev.Done {
			completedAt = time.Now()
		}
		mergeUsage(&usage, ev.tokenUsage())
	})
	return usage, firstToken, completedAt, sawError, err
}

// pumpStream copies src to dst while feeding each completed line to scan.
// While keepalive > 0 and src is idle, SSE comments are written to ping.
func pumpStream(dst, ping io.Writer, src io.Reader, keepalive time.Duration, scan func(line []byte)) error {
	if ping == nil {
		ping = dst
	}
	var carry []byte
	buf := make([]byte, 32*1024)

	consume := func(chunk []byte) error {
		if _, err := dst.Write(chunk); err != nil {
			return err
		}
		carry = append(carry, chunk...)
		pos := 0
		for {
			i := bytes.IndexByte(carry[pos:], '\n')
			if i < 0 {
				break
			}
			line := bytes.TrimRight(carry[pos:pos+i], "\r")
			pos += i + 1
			scan(line)
		}
		if pos > 0 {
			n := copy(carry, carry[pos:])
			carry = carry[:n]
		}
		if len(carry) > maxSSEScan {
			scan(carry)
			carry = carry[:0]
		}
		return nil
	}

	finish := func(err error) error {
		if err == nil || errors.Is(err, io.EOF) {
			if len(carry) > 0 {
				scan(carry)
			}
			return nil
		}
		return err
	}

	if keepalive <= 0 {
		for {
			n, err := src.Read(buf)
			if n > 0 {
				if werr := consume(buf[:n]); werr != nil {
					return werr
				}
			}
			if err != nil {
				return finish(err)
			}
		}
	}

	type readOp struct {
		n   int
		err error
	}
	readc := make(chan readOp, 1)
	startRead := func() {
		go func() {
			n, err := src.Read(buf)
			readc <- readOp{n, err}
		}()
	}

	ticker := time.NewTicker(keepalive)
	defer ticker.Stop()
	startRead()
	for {
		select {
		case op := <-readc:
			ticker.Reset(keepalive)
			if op.n > 0 {
				if err := consume(buf[:op.n]); err != nil {
					return err
				}
			}
			if op.err != nil {
				return finish(op.err)
			}
			startRead()
		case <-ticker.C:
			if _, err := ping.Write([]byte(sseComment)); err != nil {
				// A read goroutine is outstanding. Close the upstream body to
				// unblock it, then join it before the caller inspects counters or
				// returns the body to net/http. For a non-closer, waiting is the
				// only way to avoid abandoning the goroutine.
				if closer, ok := src.(io.Closer); ok {
					_ = closer.Close()
				}
				<-readc
				return err
			}
		}
	}
}

// sseDataPayload extracts a non-empty data payload and reports whether the
// line was an SSE data line. [DONE] remains a payload so the caller can
// recognize it as a terminal sentinel rather than streamed output.
func sseDataPayload(line []byte) ([]byte, bool) {
	line = bytes.TrimSpace(line)
	if !bytes.HasPrefix(line, []byte("data:")) {
		return nil, false
	}
	payload := bytes.TrimSpace(line[len("data:"):])
	return payload, len(payload) > 0
}

func sseEnvelopeCarriesOutput(typ string, choices, usage json.RawMessage) bool {
	if !jsonBlank(choices) {
		// OpenAI Chat Completions (choices[].delta) and Completions
		// (choices[].text).
		return choicesCarryOutput(choices)
	}
	if typ != "" {
		return sseEventTypeCarriesOutput(typ)
	}
	// A data line without choices/type is output only if it is not a
	// usage-only terminal chunk.
	return jsonBlank(usage)
}

// choicesCarryOutput reports whether an OpenAI choices array contains generated
// output: legacy Completions `text`, a Chat Completions delta with a
// non-empty output field (content, reasoning_content, tool_calls, ...), or a
// non-standard choice shape that is not clearly metadata. Role-only and
// finish_reason-only deltas are metadata, not output.
func choicesCarryOutput(raw json.RawMessage) bool {
	var choices []json.RawMessage
	if json.Unmarshal(raw, &choices) != nil {
		return true
	}
	for _, choice := range choices {
		if choiceCarriesOutput(choice) {
			return true
		}
	}
	return false
}

func choiceCarriesOutput(choice json.RawMessage) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(choice, &fields) != nil {
		return true
	}
	if text, ok := fields["text"]; ok && !jsonZeroValue(text) {
		return true
	}
	if delta, ok := fields["delta"]; ok {
		return deltaCarriesOutput(delta)
	}
	// No delta: a non-standard wrapper (for example a per-chunk `message`)
	// counts as output; finish_reason/index/logprobs-only chunks do not.
	for key, value := range fields {
		switch key {
		case "index", "finish_reason", "logprobs":
			continue
		}
		if !jsonZeroValue(value) {
			return true
		}
	}
	return false
}

func deltaCarriesOutput(raw json.RawMessage) bool {
	if jsonBlank(raw) {
		return false
	}
	var delta map[string]json.RawMessage
	if json.Unmarshal(raw, &delta) != nil {
		return true
	}
	for key, value := range delta {
		if key == "role" || key == "finish_reason" {
			continue
		}
		if !jsonZeroValue(value) {
			return true
		}
	}
	return false
}

// sseEventTypeCarriesOutput reports whether a typed SSE event can carry output.
// Anthropic Messages emits output only in content_block_delta; OpenAI Responses
// emits it only in *.delta events (output_text.delta,
// function_call_arguments.delta, reasoning_summary_text.delta, ...). Lifecycle,
// metadata, error, and terminal events return false.
func sseEventTypeCarriesOutput(typ string) bool {
	switch typ {
	case "error", "ping", "message_start", "message_delta", "message_stop",
		"content_block_start", "content_block_stop":
		return false
	}
	if strings.HasPrefix(typ, "content_block_") {
		return typ == "content_block_delta"
	}
	if strings.HasPrefix(typ, "response.") {
		return strings.HasSuffix(typ, ".delta")
	}
	return true
}

// isSSEErrorLine reports whether an SSE line announces an in-stream error:
// the SSE `event: error` field, a JSON data payload with a non-empty top-level
// `error` member, or a data payload whose top-level `type` is `"error"` (the
// Responses error-event shape, which some compatible gateways send without the
// `event:` line). Such a stream may still end with a completion marker (and a
// clean copy), but it is not a successful measurement window.
func isSSEErrorLine(line []byte) bool {
	line = bytes.TrimSpace(line)
	if bytes.HasPrefix(line, []byte("event:")) {
		return string(bytes.TrimSpace(line[len("event:"):])) == "error"
	}
	payload, ok := sseDataPayload(line)
	if !ok || bytes.Equal(payload, []byte("[DONE]")) {
		return false
	}
	var event struct {
		Type  string          `json:"type"`
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(payload, &event) != nil {
		return false
	}
	if event.Type == "error" {
		return true
	}
	return streamErrorValue(event.Error)
}

func ndjsonEnvelopeCarriesOutput(done *bool, messageRaw, responseRaw json.RawMessage) bool {
	if done != nil && *done {
		return false
	}
	if !jsonBlank(messageRaw) {
		var message struct {
			Content   json.RawMessage `json:"content"`
			Thinking  json.RawMessage `json:"thinking"`
			ToolCalls json.RawMessage `json:"tool_calls"`
		}
		if json.Unmarshal(messageRaw, &message) != nil {
			return true
		}
		return !jsonZeroValue(message.Content) ||
			!jsonZeroValue(message.Thinking) ||
			!jsonZeroValue(message.ToolCalls)
	}
	if !jsonBlank(responseRaw) {
		// Ollama /api/generate uses a flat "response" string.
		return !jsonZeroValue(responseRaw)
	}
	// No recognized field: a done:false metadata object is not output, but an
	// unknown envelope keeps the historical behavior for compatible vendors.
	return done == nil
}

// isNDJSONErrorLine reports whether an NDJSON line is an in-band error object
// (`{"error":"..."}`). A later `"done":true` line makes the copy look clean, so
// callers need this separate signal to reject the measurement window.
func isNDJSONErrorLine(line []byte) bool {
	var event struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(line, &event) != nil {
		return false
	}
	return streamErrorValue(event.Error)
}

// streamErrorValue reports whether a streamed `error` field carries content.
// Healthy chunks usually omit the field or send an empty placeholder. Emptiness
// is decided by JSON semantics rather than string comparison, so formatting
// variants such as `{ }` and `0.0` are placeholders too: null, "", {}, [], false,
// 0 (and numeric spellings of zero) mean no error, while a non-empty
// object/array/string, a non-zero number, or true means error. This is the
// single placeholder rule used by both the in-band-error detection and the
// first-token eligibility checks.
func streamErrorValue(raw json.RawMessage) bool {
	s := bytes.TrimSpace(raw)
	if len(s) == 0 {
		return false
	}
	var value any
	if err := json.Unmarshal(s, &value); err != nil {
		// Unreachable through the object payloads above (they must already be
		// valid JSON); treat unparseable content as an error rather than a
		// placeholder.
		return true
	}
	switch value := value.(type) {
	case nil:
		return false
	case bool:
		return value
	case string:
		return value != ""
	case float64:
		return value != 0
	case []any:
		return len(value) > 0
	case map[string]any:
		return len(value) > 0
	default:
		return true
	}
}

// jsonZeroValue reports whether raw is absent or an empty JSON value (null,
// "", {}, []). Streaming metadata deltas use these placeholder values.
func jsonZeroValue(raw json.RawMessage) bool {
	switch string(bytes.TrimSpace(raw)) {
	case "", "null", `""`, "{}", "[]":
		return true
	}
	return false
}

func encodeResponseBlob(body []byte, sse bool) []byte {
	if len(body) == 0 {
		return nil
	}
	if !sse {
		return body
	}
	b, err := json.Marshal(string(body))
	if err != nil {
		return nil
	}
	return b
}
