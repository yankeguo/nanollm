# Architecture

[中文](architecture.zh.md) · [Back to README](../README.md)

## Provider and protocol selection

Providers for a model are tried **in order**, but only those whose `protocols` list matches the inbound API (`openai_completions`, `openai_responses`, `openai_embeddings`, `anthropic_messages`, `bailian_multimodal_embedding`, `ollama_chat`, or `typesafe_systemone`). The next provider is used only when the current one is catastrophically unavailable. Rate limits, 4xx, and ordinary 5xx stay on the same provider so prompt cache is not thrown away.

> [!WARNING]
> Protocol conversion is intentionally **not** supported: nanollm never rewrites a body between Chat Completions, Responses, Anthropic Messages, Ollama chat, and System One. This is a deliberate design choice to maximize field-level compatibility (every non-`model` field is forwarded untouched) and forwarding performance. If a model has no associated vendor listing the matching protocol, the request fails with `404` instead of being converted.

## Client endpoints

All LLM routes mirror the vendor's official URL shape: the vendor host is the first path segment, so clients only swap the endpoint host for this proxy. The host prefix also isolates vendor namespaces (OpenAI and Anthropic both have `/v1/files`, for example). No unprefixed legacy routes are served.

Point OpenAI clients at `http://127.0.0.1:8080/api.openai.com/v1` with `Authorization: Bearer <api_keys.value>` and `"model": "<models[].name>"`. Chat Completions uses the vendor `openai_completions` block; the Responses API (`POST /api.openai.com/v1/responses`) uses the `openai_responses` block; embeddings (`POST /api.openai.com/v1/embeddings`) uses the `openai_embeddings` block.

Point Anthropic clients at `http://127.0.0.1:8080/api.anthropic.com` with `x-api-key: <api_keys.value>` and the same `"model"` field. The model must list `anthropic_messages` on at least one associated provider.

For the Aliyun Bailian multimodal embedding API, POST to `http://127.0.0.1:8080/dashscope.aliyuncs.com/api/v1/services/embeddings/multimodal-embedding/multimodal-embedding` with `Authorization: Bearer <api_keys.value>`; the model must list `bailian_multimodal_embedding` on at least one associated provider.

Point Ollama clients at `http://127.0.0.1:8080/ollama.com` with `Authorization: Bearer <api_keys.value>` and the same `"model"` field; `POST /ollama.com/api/chat` uses the vendor `ollama_chat` block. Streaming answers are newline-delimited JSON (`application/x-ndjson`), passed through byte-for-byte.

For TypeSafe System One decision models, POST a `{model, state, questions}` JSON body to `http://127.0.0.1:8080/api.typesafe.ai/v1/systemone` with `Authorization: Bearer <api_keys.value>`; the model must list `typesafe_systemone` on at least one associated provider. The endpoint returns `{model, answers, usage}` in one plain-JSON pass (no streaming, no `stream_options`), and nanollm only rewrites the top-level `model`. The same wire protocol is served by other vendors, so only the upstream `url`/`model` under `typesafe_systemone` changes: Fireworks (`https://api.fireworks.ai/inference/v1/systemone`, model such as `accounts/<account>/models/rune`) and Aliyun Bailian's decision model (`https://{WorkspaceId}.{region}.maas.aliyuncs.com/compatible-mode/v1/systemone`, model `decision-model-preview`). Send images inline as base64 JSON assets; `multipart/form-data` request bodies are not supported.

## Authentication

LLM API routes except `GET /healthz` require a configured key:

- `Authorization: Bearer <value>` (OpenAI clients; `Bearer` is case-insensitive)
- `X-Api-Key: <value>`
- `Api-Key: <value>`

Incoming API-key headers and client `Cookie` headers are stripped before forwarding; upstream `Set-Cookie` headers are dropped from responses.

Unknown or missing keys return `401`. OpenAI routes (and 401 auth rejections on the Bailian route) use `{"error":{"type":"invalid_request_error","message":"invalid api key"}}`. Anthropic `POST /api.anthropic.com/v1/messages` uses `{"type":"error","error":{"type":"authentication_error","message":"invalid api key"}}`. Post-auth proxy errors on the Bailian multimodal embedding route use the DashScope shape `{"code":"...","message":"..."}`. Ollama `POST /ollama.com/api/chat` uses `{"error":"..."}`. The System One route uses `{"detail":{"error_type":"authentication_error","message":"invalid api key"}}`; other System One errors are `{"detail":"..."}`.

## Failover

For each request, associated vendors that list the matching protocol are attempted from first to last. An association that does not list that protocol is skipped; nanollm does not switch protocols on the same vendor.

**Switch to the next provider only when the current one is catastrophically unavailable:**

- TCP dial failure, DNS failure, other transport errors before a usable response
- HTTP `502` / `503` / `504`

**Do not switch** (return the upstream response / error as-is):

- `429` rate limit
- `4xx` client errors
- ordinary `5xx` such as `500`
- timeouts after the provider was reached
- client cancellation
- any error after the response status has already been written to the client

This keeps prefix / prompt cache on the first healthy provider.

## HTTP API

| Method | Path | Auth | Notes |
|---|---|---|---|
| `GET` | `/healthz` | no | `OK` |
| `GET` | `/api.openai.com/v1/models` | yes | Lists configured `models[].name` |
| `GET` | `/api.openai.com/v1/models/{model}` | yes | Single configured model (ids may contain `/`) |
| `POST` | `/api.openai.com/v1/chat/completions` | yes | Only associations that list `openai_completions` |
| `POST` | `/api.openai.com/v1/completions` | yes | Legacy Completions; only associations that list `openai_completions` |
| `POST` | `/api.openai.com/v1/embeddings` | yes | Only associations that list `openai_embeddings` |
| `POST` | `/api.openai.com/v1/responses` | yes | Only associations that list `openai_responses` |
| `POST` | `/api.anthropic.com/v1/messages` | yes | Anthropic Messages; only associations that list `anthropic_messages` |
| `POST` | `/dashscope.aliyuncs.com/api/v1/services/embeddings/multimodal-embedding/multimodal-embedding` | yes | Aliyun Bailian multimodal embedding; only associations that list `bailian_multimodal_embedding` |
| `POST` | `/ollama.com/api/chat` | yes | Ollama chat; only associations that list `ollama_chat` |
| `POST` | `/api.typesafe.ai/v1/systemone` | yes | TypeSafe System One; only associations that list `typesafe_systemone` |

## Request rewrite and streaming

Any `POST` proxy request may carry one `Content-Encoding` layer of `gzip`, `x-gzip`, or `zstd`; nanollm decodes it before parsing JSON and forwards the rewritten request uncompressed with `Content-Encoding` and `Accept-Encoding` stripped (so upstreams return plain bodies for usage/stream inspection). Unsupported or multi-layer encodings return `415`, malformed compressed bodies return `400`, and encoded or decoded bodies larger than **64 MiB** return `413`.

The JSON body `model` field selects `models[].name`. nanollm rewrites only the top-level `model` (and, for OpenAI Chat Completions and Completions streaming, injects `stream_options.include_usage` when missing). Responses `stream_options` only documents `include_obfuscation`; Anthropic has no `stream_options`; embeddings and Ollama are not given that field, and System One is passed through as plain JSON (no streaming, no `stream_options`). Other JSON fields are copied as raw values and are not decoded into a typed tree. Each inbound path only uses associations that list the matching protocol.

Responses are treated as SSE when `Content-Type` contains `text/event-stream`, or when `stream: true` and `Content-Type` does not contain `json` (JSON error bodies on a `stream: true` request stay JSON without SSE comments). While an uncompressed upstream SSE body is silent, nanollm writes `:\n\n` keepalive comments every **15 seconds** so the client and any idle proxy do not time out (suppressed if the upstream response carries a compressed `Content-Encoding`); `Content-Length` is dropped on the SSE path so the extra comments cannot desync HTTP/1.1 clients. Measured `ttfb_ms` and `first_token_ms` are clamped to at least `1` ms (`0` means unmeasured). Usage is parsed from a copy of the upstream body. Keepalive comments are not stored in the archived response transcript. The `.txt` archive retains the original upstream stream bytes without delta coalescing or JSON-string encoding; the client receives that same stream. Anthropic and Responses bodies are not rewritten beyond `model`.

Ollama `/api/chat` streams newline-delimited JSON (`application/x-ndjson`; `stream` defaults to true upstream when the field is omitted). NDJSON has no comment syntax, so no keepalive bytes can be injected; its original transcript is archived as plain text. Usage comes from the final `done` chunk's flat `prompt_eval_count` / `eval_count` (also present on non-streaming responses).
