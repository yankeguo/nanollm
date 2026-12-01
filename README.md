# nanollm

[中文运维文档](README.zh.md)

OpenAI- and Anthropic-compatible reverse proxy for LLM APIs. Point coding tools at nanollm and map one client-facing model name to one or more upstream providers.

Providers for a model are tried **in order**, but only those whose `protocols` list matches the inbound API (`openai_completions`, `openai_responses`, `openai_embeddings`, `anthropic_messages`, `bailian_multimodal_embedding`, `ollama_chat`, or `typesafe_systemone`). The next provider is used only when the current one is catastrophically unavailable. Rate limits, 4xx, and ordinary 5xx stay on the same provider so prompt cache is not thrown away.

> [!WARNING]
> Protocol conversion is intentionally **not** supported: nanollm never rewrites a body between Chat Completions, Responses, Anthropic Messages, Ollama chat, and System One. This is a deliberate design choice to maximize field-level compatibility (every non-`model` field is forwarded untouched) and forwarding performance. If a model has no associated vendor listing the matching protocol, the request fails with `404` instead of being converted.

## Features

- Standard `net/http` server: OpenAI chat/completions, embeddings, and Responses under `/api.openai.com/...`, Anthropic Messages under `/api.anthropic.com/...` (vendor host as the first path segment)
- YAML config: top-level named vendors, named models that associate vendors plus a `protocols` subset, auth merged into `headers`
- No body conversion between protocols; each inbound API only uses matching providers
- Incoming API keys (`api_keys[].{name,value}`)
- Streaming SSE and Ollama NDJSON pass-through
- SIGINT/SIGTERM stops accepting connections and waits indefinitely for in-flight requests (including long LLM streams); a second signal terminates
- Failover only on dial/DNS/TLS failure or HTTP 502/503/504
- Every upstream attempt (including failures) is indexed in slim MySQL `llm_call_index` rows
- Optional S3-compatible storage for request/response details and content-addressed attachments; without S3, the proxy remains available in index-only mode
- Preact admin UI at the root (cookie login): `/usage` for charts, `/calls` (default 7 days, numbered pages with first/last jumps and legacy keyset deep navigation) for indexes and on-demand S3 detail viewing, with direct browser reads of archived bodies by default

## Quick start

```bash
cp config.example.yaml config.yaml
# Generate admin.password_scrypt without putting the password in shell history:
read -rs PASSWORD && printf '%s\n' "$PASSWORD" | go run ./scripts/gen-admin-password
# edit mysql.dsn, admin.password_scrypt, admin.secret_key, api_keys, providers, and models
# optionally enable s3 for archived details and attachments
go run . -config config.yaml -listen :8080
```

Or with Docker:

```bash
docker run --rm -p 8080:8080 \
  -v "$PWD/config.yaml:/config.yaml:ro" \
  ghcr.io/yankeguo/nanollm:latest
```

All LLM routes mirror the vendor's official URL shape: the vendor host is the first path segment, so clients only swap the endpoint host for this proxy. The host prefix also isolates vendor namespaces (OpenAI and Anthropic both have `/v1/files`, for example). No unprefixed legacy routes are served.

Point OpenAI clients at `http://127.0.0.1:8080/api.openai.com/v1` with `Authorization: Bearer <api_keys.value>` and `"model": "<models[].name>"`. Chat Completions uses the vendor `openai_completions` block; the Responses API (`POST /api.openai.com/v1/responses`) uses the `openai_responses` block; embeddings (`POST /api.openai.com/v1/embeddings`) uses the `openai_embeddings` block.

Point Anthropic clients at `http://127.0.0.1:8080/api.anthropic.com` with `x-api-key: <api_keys.value>` and the same `"model"` field. The model must list `anthropic_messages` on at least one associated provider.

For the Aliyun Bailian multimodal embedding API, POST to `http://127.0.0.1:8080/dashscope.aliyuncs.com/api/v1/services/embeddings/multimodal-embedding/multimodal-embedding` with `Authorization: Bearer <api_keys.value>`; the model must list `bailian_multimodal_embedding` on at least one associated provider.

Point Ollama clients at `http://127.0.0.1:8080/ollama.com` with `Authorization: Bearer <api_keys.value>` and the same `"model"` field; `POST /ollama.com/api/chat` uses the vendor `ollama_chat` block. Streaming answers are newline-delimited JSON (`application/x-ndjson`), passed through byte-for-byte.

For TypeSafe System One decision models, POST a `{model, state, questions}` JSON body to `http://127.0.0.1:8080/api.typesafe.ai/v1/systemone` with `Authorization: Bearer <api_keys.value>`; the model must list `typesafe_systemone` on at least one associated provider. The endpoint returns `{model, answers, usage}` in one plain-JSON pass (no streaming, no `stream_options`), and nanollm only rewrites the top-level `model`. The same wire protocol is served by other vendors, so only the upstream `url`/`model` under `typesafe_systemone` changes: Fireworks (`https://api.fireworks.ai/inference/v1/systemone`, model such as `accounts/<account>/models/rune`) and Aliyun Bailian's decision model (`https://{WorkspaceId}.{region}.maas.aliyuncs.com/compatible-mode/v1/systemone`, model `decision-model-preview`). The JSON body may be sent with `Content-Encoding: gzip` (or `x-gzip`) or `zstd`; nanollm decodes one compression layer so it can rewrite `model`, then forwards the request uncompressed. Send images inline as base64 JSON assets; `multipart/form-data` request bodies are not supported.

Open `http://127.0.0.1:8080/` (redirects to `/usage`) to review token usage and call indexes. Detail pages require configured, readable S3 objects. By default the admin browser must also reach the selected public/presigned endpoint and that endpoint must allow the admin origin through CORS; see [Browser CORS for direct detail bodies](#browser-cors-for-direct-detail-bodies).

## Flags and environment

| Flag | Environment | Default | Meaning |
|---|---|---|---|
| `-config` | `NANOLLM_CONFIG` | `config.yaml` | YAML config path |
| `-listen` | `NANOLLM_LISTEN` | `:8080` | HTTP listen address |

The container image sets `NANOLLM_CONFIG=/config.yaml`. S3-compatible storage additionally supports the environment overrides documented under [S3 configuration](#s3-configuration).

## Config

```yaml
mysql:
  dsn: nanollm:REPLACE_ME@tcp(127.0.0.1:3306)/nanollm
# Optional. Omit the block and all enabling S3 environment variables for
# index-only mode. Non-empty environment values override YAML.
s3:
  endpoint: http://minio.internal.example.com:9000
  # Browser-facing S3 *service* endpoint WITHOUT the bucket. For virtual-host
  # addressing nanollm prepends "<bucket>." exactly once; for Tencent COS use
  # https://cos.<region>.myqcloud.com, not https://<bucket>.cos.<region>...
  # A host that already starts with "<bucket>." fails startup unless
  # use_path_style is true.
  public_endpoint: https://s3.example.com
  # Optional exact URL prefix: <base>/<objectKey>, with no bucket segment added.
  # Include the bucket when it belongs to the public host, e.g.
  # https://<bucket>.cos.<region>.myqcloud.com. Takes priority over
  # public_endpoint. Use public_read=true for a public CDN.
  # public_base_url: https://cdn.example.com/archive
  bucket: nanollm
  region: us-east-1
  access_key_id: REPLACE_ME
  secret_access_key: REPLACE_ME
  use_path_style: true
  public_read: false
  # Optional streaming fallback for request/response bodies when the object
  # store's browser CORS cannot be configured. Default false uses direct URLs.
  detail_proxy: false
  presign_ttl: 168h
  gzip_threshold: 1048576
  prefix: nanollm
admin:
  username: admin
  # Example only: the hash of the placeholder password REPLACE_ME.
  password_scrypt: $scrypt$ln=15,r=8,p=1$p4ZkkEnbaLrg9W2WeG9V0w$L3AGlLF/mmjVa/qp0WoAh9e8mXHkvOYAaOnkcRTYOMM
  # Recommended for persistent sessions across restarts and replicas.
  secret_key: REPLACE_ME
api_keys:
  - name: alice
    value: sk-REPLACE_ME
providers:
  - name: openai
    headers:
      Authorization: Bearer sk-REPLACE_ME
    openai_completions:
      url: https://api.openai.com/v1/chat/completions
    openai_responses:
      url: https://api.openai.com/v1/responses
    openai_embeddings:
      url: https://api.openai.com/v1/embeddings
  - name: openrouter
    headers:
      Authorization: Bearer sk-or-REPLACE_ME
    openai_completions:
      url: https://openrouter.ai/api/v1/chat/completions
    openai_responses:
      url: https://openrouter.ai/api/v1/responses
    anthropic_messages:
      url: https://openrouter.ai/api/v1/messages
      headers:
        anthropic-version: "2023-06-01"
  - name: typesafe
    headers:
      Authorization: Bearer sk-REPLACE_ME
    typesafe_systemone:
      url: https://api.typesafe.ai/v1/systemone
      model: jev-latest
models:
  - name: gpt-4o
    providers:
      - name: openai
        model: gpt-4o
        protocols: [openai_completions, openai_responses]
      - name: openrouter
        model: openai/gpt-4o
        protocols: [openai_completions]
  - name: text-embedding-3-small
    providers:
      - name: openai
        model: text-embedding-3-small
        protocols: [openai_embeddings]
  - name: claude
    providers:
      - name: openrouter
        model: anthropic/claude-sonnet-4-5
        protocols: [openai_completions, openai_responses, anthropic_messages]
  - name: decision
    providers:
      - name: typesafe
        protocols: [typesafe_systemone]
```

| Field | Required | Meaning |
|---|---|---|
| `mysql.dsn` | yes | MySQL DSN (`user:pass@tcp(host:3306)/dbname`). Connection params are forced: `charset=utf8mb4`, `parseTime=true`, `loc=UTC`, `time_zone='UTC'` |
| `s3` | no | Enables S3 detail storage when present. If enabled, `bucket`, `region`, `access_key_id`, and `secret_access_key` are required |
| `s3.endpoint` | no | Full internal/programmatic `http(s)` endpoint. Empty selects the AWS S3 default endpoint |
| `s3.public_endpoint` | no | Full independent browser-reachable S3 **service** endpoint **without the bucket**, used when `public_base_url` is unset; defaults to `s3.endpoint`. For virtual-host addressing nanollm prepends `<bucket>.`; a host already starting with `<bucket>.` is a startup error unless `use_path_style` is `true` |
| `s3.public_base_url` | no | Exact HTTP(S) URL prefix for `<base>/<objectKey>`; objectKey includes `s3.prefix`, and no bucket segment is added. **Include the bucket in this prefix when it belongs to the public host** (e.g. `https://<bucket>.cos.<region>.myqcloud.com`). Takes priority over `public_endpoint` |
| `s3.bucket` | when S3 is enabled | Bucket name |
| `s3.region` | when S3 is enabled | Signing region, including for MinIO |
| `s3.access_key_id` / `s3.secret_access_key` | when S3 is enabled | Static object-storage credentials |
| `s3.use_path_style` | no | Path-style bucket addressing; normally `true` for MinIO, default `false` |
| `s3.public_read` | no | `true` emits unsigned public attachment/body URLs (public CDN or public-read object policy required); `false` presigns GET URLs (default) |
| `s3.detail_proxy` | no | `false` (default) gives browsers direct request/response URLs; `true` streams bodies through cookie-authenticated root `/calls/{id}/request` and `/calls/{id}/response`. Use only when CORS cannot be configured |
| `s3.presign_ttl` | no | Go duration or `Nd` in the SigV4 range **1s through 168h (7 days), inclusive**; default `168h` |
| `s3.gzip_threshold` | no | Uncompressed JSON byte count at which gzip is used; default `1048576` (1 MiB), `0` disables gzip |
| `s3.prefix` | no | Clean relative key prefix prepended to every object; empty stores at `calls/...` and `files/...` |
| `admin.username` | yes | Admin UI login name |
| `admin.password_scrypt` | yes | Self-describing scrypt hash of the admin UI login password; plaintext `admin.password` is rejected at startup |
| `admin.secret_key` | no | HS256 signing key for admin JWT sessions. Empty generates a random 32-byte in-memory key, so restarts/replicas invalidate sessions; configure an independent stable random secret in production |
| `api_keys[].name` | yes | Identifier for this key (must be unique) |
| `api_keys[].value` | yes | Secret the client must send |
| `providers[].name` | yes | Vendor name (globally unique). Used for `llm_call_index.provider` |
| `providers[].model` | no | Default upstream model for associations that omit `model` |
| `providers[].headers` | no | Default extra headers (including upstream auth); a protocol block may override keys |
| `providers[].openai_completions` / `providers[].openai_responses` / `providers[].openai_embeddings` / `providers[].anthropic_messages` / `providers[].bailian_multimodal_embedding` / `providers[].ollama_chat` / `providers[].typesafe_systemone` | at least one | Protocol endpoint URLs. A model only uses a vendor for an inbound API when that protocol is listed on the association |
| `openai_completions.url` / `openai_responses.url` / `openai_embeddings.url` / `anthropic_messages.url` / `bailian_multimodal_embedding.url` / `ollama_chat.url` / `typesafe_systemone.url` | yes (when the block is present) | Full `http`/`https` upstream URL (not a base URL) |
| `openai_completions.model` / `openai_responses.model` / `openai_embeddings.model` / `anthropic_messages.model` / `bailian_multimodal_embedding.model` / `ollama_chat.model` / `typesafe_systemone.model` | no | Overrides the bound `model` for that protocol |
| `openai_completions.headers` / `openai_responses.headers` / `openai_embeddings.headers` / `anthropic_messages.headers` / `bailian_multimodal_embedding.headers` / `ollama_chat.headers` / `typesafe_systemone.headers` | no | Overlay on vendor-level `headers` (`Set` per key) |
| `models[].name` | yes | Client-facing model id |
| `models[].providers` | yes | Ordered vendor associations (failover order) |
| `models[].providers[].name` | yes | References a top-level `providers[].name` (unique within the model) |
| `models[].providers[].model` | no | Upstream model for this association; overrides `providers[].model`. If both are empty, the client model is kept |
| `models[].providers[].protocols` | yes | Non-empty subset of the vendor's protocol blocks. Each inbound route only uses associations listing its matching protocol |

Rules:

- Admin username and scrypt password hash are required.
- MySQL DSN is required; timestamps are stored in UTC.
- At least one API key, one provider, and one model are required.
- Provider names are unique globally; model names are unique; association names are unique **within** a model.
- Each vendor **must** set at least one protocol block. Inference and embeddings blocks may coexist on the same vendor; unused top-level vendors are allowed.
- Each association's `protocols` must be a non-empty subset of that vendor's defined blocks.
- API key names and values are unique.
- Incoming `Authorization` / `X-Api-Key` / `Api-Key` are **not** forwarded; client `Cookie` is stripped from upstream requests and upstream `Set-Cookie` is dropped from responses.
- Request bodies larger than 64 MiB return `413`.
- Request bodies may be compressed with `Content-Encoding: gzip` (or `x-gzip`) or `zstd`. nanollm decodes one compression layer so it can rewrite `model`, then sends the request upstream uncompressed (the header is dropped). Unsupported encodings or more than one layer return `415`; malformed compressed bodies return `400`; the 64 MiB cap applies to both the encoded and the decoded body.
- nanollm does **not** convert bodies between protocols. If a model has no association listing the matching protocol, the request fails with `404`.
- A partially enabled or invalid S3 configuration is a startup error, not index-only mode; see [S3 configuration](#s3-configuration).
- `config.yaml` is gitignored; commit `config.example.yaml` only.

See `config.example.yaml` for additional provider examples.

### Admin password hashes

`admin.password_scrypt` stores only a self-describing scrypt hash; nanollm does not store or compare a plaintext admin password. Generate one from stdin so the password does not enter shell history:

```bash
read -rs PASSWORD && printf '%s\n' "$PASSWORD" | go run ./scripts/gen-admin-password
# Pipeline form (the password may be retained by your shell history):
echo 'my-password' | go run ./scripts/gen-admin-password
# Operational self-check: exit 0 for a match, 1 for a mismatch or invalid input.
echo 'my-password' | go run ./scripts/gen-admin-password -verify '$scrypt$ln=15,r=8,p=1$<salt>$<hash>'
```

The output format is `$scrypt$ln=15,r=8,p=1$<salt-base64>$<hash-base64>`, using unpadded standard base64, a 16-byte random salt, and a 32-byte derived key. Empty passwords and passwords over 1024 bytes are rejected. Parsing is strict and rejects malformed encodings plus `ln > 20`, `r > 32`, or `p > 16` before key derivation. The legacy `admin.password` key fails startup with migration instructions, even when empty.

The generator defaults to `N=2^15` (`ln=15`), `r=8`, `p=1`, which uses about 32 MiB per derivation. OWASP recommends the stronger `N=2^17` for new password storage; the lower default is a deliberate memory/CPU balance for this single-admin login endpoint. A separate global scrypt slot serializes password verification to at most one derivation per server. After verification, failed responses use the existing 1-second global failure slot and immediately throttle additional failures; successful logins can still complete while a failure sleeps.

A successful login issues an HS256 JWT in the same HttpOnly, SameSite=Lax, 12-hour cookie. Its claims are `sub`, `iat`, and `exp`; verification requires exactly `alg=HS256`, a valid constant-time HMAC comparison, a matching `sub`, and an unexpired `exp`. Tokens use unpadded base64url segments. `iat` is optional during verification and may not be more than one minute in the future.

`admin.secret_key` is the JWT signing key, independent of the password hash. **Configure a stable random secret (at least 32 bytes) in production.** If it is empty, nanollm generates a random 32-byte key in memory at startup and logs only that fact; sessions then stop validating after a restart, and separate replicas cannot validate one another's cookies. Rotating `secret_key` invalidates every existing admin session. Changing only the password hash does not revoke already-issued JWTs. The frontend login form and session flow are unchanged.

## Authentication

LLM API routes except `GET /healthz` require a configured key:

- `Authorization: Bearer <value>` (OpenAI clients; `Bearer` is case-insensitive)
- `X-Api-Key: <value>`
- `Api-Key: <value>`

Unknown or missing keys return `401`. OpenAI routes use `{"error":{"type":"invalid_request_error","message":"invalid api key"}}`. Anthropic `POST /api.anthropic.com/v1/messages` uses `{"type":"error","error":{"type":"authentication_error","message":"invalid api key"}}`. The Bailian multimodal embedding route uses the DashScope shape `{"code":"...","message":"..."}`. The System One route uses `{"detail":{"error_type":"authentication_error","message":"invalid api key"}}`; other System One errors are `{"detail":"..."}`.

The admin UI (`/usage`, `/calls`, `/calls/{id}`, `/calls/{id}/request`, `/calls/{id}/response`, `/files/{sha}`) uses `admin.username` / `admin.password_scrypt` for login and an HS256 JWT in an HttpOnly cookie (`nanollm_admin`, 12h, SameSite=Lax). `Secure` is set when the request is TLS or `X-Forwarded-Proto: https`. `/login` is unauthenticated. Failed logins use one global failure slot per server: the slot holder sleeps 1s before returning 401, while additional failed attempts during that delay immediately receive **429 `too many failed login attempts`**. Successful logins are not limited, at most one failed-login goroutine sleeps, and the limiter does not read `RemoteAddr`, `X-Forwarded-For`, or any other client-IP header; it deliberately does not trust spoofable forwarding headers. With a missing/expired session, HTML navigation redirects to `/login`, while `Accept: application/json` receives **401 JSON** so partial navigation never parses the login page as data. `POST /logout` requires a valid session and checks the browser origin: a present `Origin` must exactly match the request host and the expected scheme (TLS, or `X-Forwarded-Proto: https`), and that check is decisive—`Sec-Fetch-Site: same-site` cannot veto a validated `Origin`; when `Origin` is absent (old browsers, non-browser clients), `Sec-Fetch-Site` is the fallback and only `same-origin`, `none`, or a missing header is accepted, so `same-site`/`cross-site` requests without `Origin` are still rejected. The two body routes exist only for the opt-in detail proxy. Direct attachment/body URLs are object-storage URLs, not API-key-authenticated LLM endpoints, and cross-origin body fetches omit admin cookies. Only authenticated admin responses add the selected S3 public origin to CSP `img-src`, `media-src`, and `connect-src`; `/login` and unauthenticated redirects expose only `'self'`. Origins containing CSP delimiters, whitespace, quotes, commas, semicolons, or backslashes are rejected rather than interpolated into a response header.

For HTTPS deployments, nanollm sets **`Strict-Transport-Security: max-age=31536000`** only when the request uses TLS or `X-Forwarded-Proto` is the single value `https` (case-insensitive), and the request host is not `localhost`, a `.localhost` subdomain, or a loopback IP. Plain HTTP and localhost/loopback requests do not receive HSTS; `includeSubDomains` and `preload` are not set. Behind a reverse proxy, allow only a trusted proxy to set or overwrite `X-Forwarded-Proto` and pass the original request host through—this is the same trust boundary used for the Secure cookie decision. Do not forward an arbitrary client-supplied XFP value.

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
| `GET` | `/` | no | 302 redirect to `/usage` |
| `GET` | `/usage` | cookie | Usage tables and Chart.js graphs from `llm_call_index`; `Accept: application/json` returns the same `PageData` used by the HTML shell |
| `GET` | `/calls` | cookie | Defaults to the last **7 days**; numbered `page=N` pagination plus legacy `before`/`after` cursors over the slim index, with `Accept: application/json` partial navigation |
| `GET` | `/calls/{id}` | cookie | Reads only `meta.json`; returns metadata plus request/response/attachment URLs, never the request/response body bytes |
| `GET` | `/calls/{id}/request` | cookie | Opt-in `s3.detail_proxy` streaming request-body route at the root path; 404 when the proxy is disabled |
| `GET` | `/calls/{id}/response` | cookie | Opt-in `s3.detail_proxy` streaming response-body route at the root path; 404 when the proxy is disabled |
| `GET` | `/files/{sha}` | cookie | 302 redirect to the attachment's public or presigned object-storage URL; nanollm does not proxy the bytes |
| `GET`/`POST` | `/login` | no | Admin sign-in |
| `POST` | `/logout` | cookie | Clear admin cookie |
| `GET` | `/static/` | no | Self-hosted content-hashed JS/CSS bundles embedded with `go:embed`; immutable cache for hashed files only; directory requests and missing fallback assets are 404 without immutable caching |

### Admin rendering and partial navigation

> [!IMPORTANT]
> **Calls pagination:** the default window is the rolling last **7 days**. Numbered `page=N` navigation runs one filtered `COUNT` and uses `LIMIT/OFFSET` near either end (at most 10,000 rows); first/last pages stay directly accessible. Deep-middle numeric jumps return a clear 400, while legacy `before`/`after` ULID cursor URLs continue to provide bounded keyset navigation without `COUNT` or `OFFSET`.

The Go template renders only `web/view/app.html`: the HTML skeleton, an initially empty `#app` mount point, and inert `<script type="application/json" id="nanollm-data">` initial `PageData`. Per-page Preact entries `login`, `calls`, `usage`, and `detail` **client-render (CSR)** that data into the empty mount point; there is no server-rendered page markup to hydrate. Pages and reusable views live in `web/src/pages/` and `web/src/components/`. Normal browser navigations receive this shell, while requests with `Accept: application/json` receive the same page data without HTML. Because the shell embeds `PageData`, its HTML byte size is data-dependent; a fixture's HTML byte count is not a universal size limit.

Usage/Calls filter and pagination navigation fetches the current path with that Accept header, updates state in place, and uses `history.pushState` plus `popstate` for history navigation—no full-page refresh. esbuild bundles the TypeScript/TSX entries as browser IIFEs, PostCSS compiles Tailwind 4 for `main.css`, and both use content-hashed `[name]-[hash]` output under `web/dist`, which remains embedded into the Go binary and served from `/static/`.

The JSON body `model` field selects `models[].name`. nanollm rewrites only the top-level `model` (and, for OpenAI Chat Completions and Completions streaming, injects `stream_options.include_usage` when missing). Responses `stream_options` only documents `include_obfuscation`; Anthropic has no `stream_options`; embeddings and Ollama are not given that field, and System One is passed through as plain JSON (no streaming, no `stream_options`). Other JSON fields are copied as raw values and are not decoded into a typed tree. Each inbound path only uses associations that list the matching protocol.

Streaming (`"stream": true` with `Content-Type: text/event-stream`) is copied through as SSE. JSON error bodies on a `stream: true` request stay JSON (no SSE comments). While the upstream SSE body is silent, nanollm writes SSE comments (`:` lines) so the client and any idle proxy do not time out; `Content-Length` is dropped on that path so the extra comments cannot desync HTTP/1.1 clients. Usage is parsed from a copy of the upstream body. Keepalive comments are not stored in the archived response transcript. The `.txt` archive retains the original upstream stream bytes without delta coalescing or JSON-string encoding; the client receives that same stream. Anthropic and Responses bodies are not rewritten beyond `model`.

Ollama `/api/chat` streams newline-delimited JSON (`application/x-ndjson`; `stream` defaults to true upstream when the field is omitted). NDJSON has no comment syntax, so no keepalive bytes can be injected; its original transcript is archived as plain text. Usage comes from the final `done` chunk's flat `prompt_eval_count` / `eval_count` (also present on non-streaming responses).

## Call index and S3 detail archive

Each provider attempt attempts one slim-row INSERT into **`llm_call_index`** (best-effort under MySQL outage, as detailed below). Request/response JSON and attachment bytes are not MySQL columns. With S3 configured, those details are uploaded after a successful index insert. The synthetic “all upstreams unavailable” client error is not an extra row.

### Slim MySQL schema

Only `LLMCallIndex` / `llm_call_index` is AutoMigrated. Its fields are:

| Column | Meaning |
|---|---|
| `id` | `char(26)` ULID primary key |
| `created_at` | UTC `datetime(3)` (millisecond precision), indexed |
| `model` | Client-facing model, indexed |
| `provider` | Configured vendor name, indexed |
| `provider_model` | Upstream model sent to that vendor |
| `api_key_name` | Incoming API-key identifier, indexed |
| `input_tokens`, `output_tokens`, `cache_tokens`, `uncached_tokens` | Parsed usage; zero when unavailable |
| `response_mode` | Upstream classification: `sse`, `ndjson`, `json`, or `none` without an upstream HTTP response |
| `ttfb_ms` | Request sent to first upstream response body byte; zero without a body byte |
| `first_token_ms` | First output-eligible streaming token latency; zero when not measurable |
| `output_speed` | Output tokens/sec between the first token and protocol completion marker; zero when not measurable |
| `http_status` | Upstream HTTP status; zero when no upstream HTTP response arrived, except a local request-rewrite failure, which records **400** with `response_mode=none` |
| `error` | Upstream/transport/rewrite/copy error, including `canceled`; never replaced by an S3 error |
| `s3_prefix` | Per-call relative object prefix `calls/yyyy/mm/dd/ULID`; empty in index-only mode |
| `s3_missing` | Set when any detail-archive write step fails; does not reclassify the upstream outcome |
| `request_bytes`, `response_bytes` | Rewritten request bytes before extraction, and raw upstream response transcript bytes before extraction/JSON-string encoding; never compressed S3 object sizes. For a failover-eligible 502/503/504, `response_bytes` counts only the capped **256 KiB maximum** read/archived portion |
| `file_count` | Number of extracted attachment descriptors for the call—not a count of all inline payloads and not proof that uploads or the manifest completed; zero when extraction is skipped or no descriptor is extracted |

There are intentionally no `request_json`, `response_json`, or attachment blob columns. All Usage and Calls SQL reads use this table. S3 lifecycle expiration does not delete these indexes.

`output_speed` requires a 2xx response, an error-free copy, usage/output tokens, a first token, no in-band stream error, and a **≥10ms** first-token-to-marker window. Completion markers are OpenAI `[DONE]`, Anthropic `message_stop`, Responses `response.completed`, and Ollama `"done":true`. A clean EOF without a marker is incomplete. The 10ms floor is a measurability gate, not a cap: buffering or pseudo-streaming just above the gate can still produce extreme values. TTFT and output-speed chart averages include only non-zero samples from `sse`/`ndjson`; TTFT additionally requires `output_tokens > 0`.

### Upgrade and legacy-table boundary

> [!IMPORTANT]
> Back up MySQL, especially the old detail tables, before deploying this version. There is no automatic data migration.

- Old **`llm_calls`, `llm_files`, and `llm_call_files` are not AutoMigrated, not read, and not migrated**. Historical Usage, Calls, metrics, and details from those tables do not appear in the new UI.
- After verifying the new version and preserving a backup, operators may drop those old tables themselves. Stop old instances first. For example: `DROP TABLE llm_call_files; DROP TABLE llm_calls; DROP TABLE llm_files;`.
- Rollback is an **image rollback only**, not a compatible schema/data rollback. Old code cannot read `llm_call_index` or the S3 archive, so calls written by the new version will not appear in the old UI. Keep the old tables and backups if old-image inspection is required.
- nanollm has no legacy metric backfill and no application prune job for old tables, new indexes, or S3 objects.

For an **existing `llm_call_index`**, the `created_at datetime(3)` and aligned integer column definitions require an `ALTER TABLE`; changing the Go tags does not backfill or rewrite history. AutoMigrate may issue those alters at startup, but they are not a zero-downtime migration guarantee: depending on MySQL version, table size, and current schema they can hold metadata locks, rebuild/copy the table, consume additional disk, and stall writes. Back up first, run the alter in a controlled maintenance window (or apply the equivalent explicit SQL yourself), and verify `SHOW CREATE TABLE llm_call_index`. Existing second-precision values remain valid with `.000` milliseconds; the precision change does not retroactively make same-second rows unique.

### Object layout

For `s3.prefix: nanollm`, a call created in UTC has this layout (omit `nanollm/` when the configured prefix is empty):

```text
nanollm/calls/2026/11/30/01J4ZQ7K6N4W8F3R2T5Y8M9P0A/request.txt
nanollm/calls/2026/11/30/01J4ZQ7K6N4W8F3R2T5Y8M9P0A/response.txt
nanollm/calls/2026/11/30/01J4ZQ7K6N4W8F3R2T5Y8M9P0A/meta.json
nanollm/calls/2026/11/30/01J4ZQ7K6N4W8F3R2T5Y8M9P0A/files/000-<sha256>-attachment-00.png
nanollm/files/<sha256>
```

The general forms are `<prefix>/calls/yyyy/mm/dd/ULID/{request.txt,response.txt,meta.json}`, `<prefix>/calls/yyyy/mm/dd/ULID/files/{seq:03d}-{sha256}-{attachment-name}`, and `<prefix>/files/{sha256}`.

- `request.txt` and `response.txt` are plain-text archived transcripts with `text/plain; charset=utf-8`; empty bodies have no corresponding object. SSE/NDJSON transcripts retain their original bytes without JSON-string encoding or delta coalescing. Historical `request.json` / `response.json` objects are not read; their detail panels show a friendly unavailable state. The backfill script was considered and intentionally not added.
- Each per-call `files/{seq}-{sha}-{name}` object is a **JSON descriptor**, not attachment bytes. It records `sha256`, `mime_type`, `size`, `name`, `key`, and `file_key`.
- Real attachment bytes exist only at content-addressed **`files/{sha256}`** and are deduplicated across calls. The per-call descriptor points to that object. There is no reference count or application garbage collector.
- `meta.json` contains the slim `call` plus its `files` descriptors and is written last as the call-level manifest/commit mark. A failed earlier write can leave partial objects. Detail reads always treat this manifest—not the advisory `s3_missing` flag—as the completeness boundary.
- Multimodal base64 is replaced by `<file:{sha256}>` only in the archived JSON copy. Data URLs, Anthropic base64 sources, OpenAI audio/`b64_json`, and System One image assets are supported. Bodies larger than **16 MiB − 1 byte (16,777,215 bytes)**—that is, bodies of 16 MiB or more—skip extraction. Decoded payloads smaller than **32 bytes** are not extracted; an individual decoded file larger than 16,777,215 bytes remains inline in the archive.

Uploads use S3 `PutObject` streaming. Request/response text at or above `gzip_threshold` is compressed through a streaming pipe; the default threshold is **1 MiB**, and **0 disables gzip**. Responses larger than **16 MiB − 1 byte** spill from the in-memory log to a mode-0600 temporary file under the dedicated `nanollm-spool` temporary directory and are uploaded **in full**, not truncated. The exception is a failover-eligible catastrophic **502/503/504** response: nanollm reads and archives at most **256 KiB** of that upstream error body so it can try the next provider promptly. Startup best-effort cleans stale entries in that directory before archive workers start; normal cleanup and cleanup failures are logged without changing proxy responses. Raw SSE/NDJSON bytes stream directly to the text object without a JSON-string conversion pass. The slim index is committed synchronously, then object archiving runs on a single worker with a 64-call bounded queue; a full queue applies backpressure, and graceful shutdown drains accepted jobs after in-flight requests finish. The worker removes the spool file after its archive attempt. Large JSON usage fields are scanned incrementally from the file rather than reading the whole response back into memory.

Unknown-length, non-seekable upload streams are measured through a temporary file so providers that require `Content-Length` (including MinIO) accept them; this does not buffer the body in memory and the file is removed after the request. Unknown-length JSON is measured before applying the gzip threshold, so small streams are not compressed unconditionally.

Compressed request/response text has `Content-Type: text/plain; charset=utf-8` and `Content-Encoding: gzip`; uncompressed text has the same content type without gzip encoding. Internal `meta.json` and attachment descriptors remain `application/json`. In the default direct mode, the browser transparently decompresses gzip responses from object storage. The optional proxy transparently decompresses `gzip`/`x-gzip` in the object-store reader and streams the result. Content-addressed attachment bytes do not use JSON gzip processing. Their detected/client-supplied MIME is reduced to a safe inline media allowlist (selected image/video types, `audio/*`, and PDF); every other type—including SVG, HTML, text, and unknown media—is stored as `application/octet-stream` with `Content-Disposition: attachment`.

**Pass-through is unchanged:** archiving never rewrites upstream response bytes sent to an LLM client. Public/presigned attachment URLs are for admin archive display/download only; nanollm does not rewrite an LLM client response to contain those URLs.

### Write order, degradation, and read errors

1. The slim index insert is attempted first so object storage cannot erase evidence of an upstream attempt. This INSERT is **synchronous and best-effort**: a MySQL failure is logged, that attempt is not enqueued for S3 archiving, and the proxy response is unaffected. There is no retry queue or unbounded in-memory retry amplification during a database outage.
2. After a successful insert, the bounded asynchronous archive worker writes attachments and detail objects, with `meta.json` last.
3. Any S3 write failure logs the operation, object key, and a sanitized error category (never the raw SDK message or a presigned URL) and attempts to set `s3_missing=true`. It does **not** populate or replace the upstream `error`, does not change `http_status` or Usage outcome filters, and does not change the LLM client response. There is no application-level backfill after a failed archive.

`s3_missing` is an operational hint, not a transactional completeness guarantee. A kill between the index insert/archive and flag update, or a failed `s3_missing` UPDATE, can leave it false with no committed manifest; conversely, an acknowledged object write followed by a lost response can leave it true even though all objects exist. Admin reads therefore use `meta.json` as the commit mark and return 404 when it is absent rather than trusting the flag.

If S3 is completely unconfigured, startup logs a WARN and nanollm remains available: proxying, Usage, and Calls indexes work, but only slim rows are written and details/attachments are unavailable. MySQL is still required. In contrast, a partially configured or invalid enabled S3 block fails fast at startup.

### Admin on-demand reads and body delivery

Usage and Calls list queries never load S3 blobs. Opening `/calls/{id}` reads only the small `meta.json` manifest; the admin HTML/JSON response contains slim call metadata, attachment descriptors, and request/response/attachment URLs—not request/response bodies. A missing manifest (or detail storage not configured for that row) returns **404 `s3_missing`**; a stored `meta.json` larger than the **4 MiB** admin read limit returns **413 `stored object exceeds admin read limit`**; corrupt manifest JSON returns **500 `invalid metadata`**; other metadata reads or URL-signing failures return **502 `object storage unavailable`**.

By default (`s3.detail_proxy=false`), `request_url` and `response_url` are public/presigned object-storage URLs. The browser fetches request and response independently, each with its own loading/error state and `credentials: "omit"`, so no admin cookie is sent cross-origin. Standard browser HTTP handling transparently decompresses archived gzip. If a direct body GET returns **403**, that body refetches `/calls/{id}` with `Accept: application/json` to obtain fresh metadata/URLs and retries **exactly once**; concurrent request/response refreshes share one in-flight metadata request, and body fetches are aborted on component unload. A persistent provider error or CORS failure is shown only in that body's panel. The frontend always renders request JSON structurally and independently sniffs response content as JSON, SSE event blocks, NDJSON lines, or plain text (with `response_mode` only as a hint). Malformed events fall back to their raw text. Previews use a shared **4 MiB** threshold with full-body copy and explicit expansion; JSON uses two-level lazy expansion and 100-entry collection batches, long strings and plain text use virtualized rows, and streams render 100 events per batch so large bodies do not create one giant DOM or one giant text-layout job.

Attachments are not fetched into JavaScript memory: images, video, and audio use direct `<img>`/`<video>`/`<audio>` URLs, while other files use `<a download>` links. `/files/{sha}` remains a cookie-authenticated 302 redirect to the same kind of object-storage URL; nanollm does not proxy attachment bytes.

`S3_DETAIL_PROXY=true` or YAML `s3.detail_proxy: true` is an optional fallback for environments where browser CORS cannot be configured. It changes the body URLs to the cookie-authenticated **root** routes `GET /calls/{id}/request` and `GET /calls/{id}/response` (not `/admin/api/...`). nanollm reads and transparently decompresses the selected object, then streams it with `Content-Type: text/plain; charset=utf-8` to the browser without buffering the whole body; the streaming body route has no full-body preview buffer or preview-size cap. Missing objects are 404 and other object-store failures are 502 on these routes. The proxy is **disabled by default**: when enabled, request/response bytes pass through nanollm again, consuming server bandwidth and connection resources, so direct object-storage delivery remains the preferred mode.

### Admin and storage troubleshooting

- **Startup WARN with no details:** S3 is completely unconfigured; proxying and slim Usage/Calls indexes still work in index-only mode. A partially enabled S3 mapping instead fails fast—check bucket, region, both credentials, URLs, booleans, TTL, gzip threshold, and prefix.
- **Successful upstream call with `s3_missing=true`:** this does not change the upstream outcome. Check storage network, bucket/prefix, and Put/Get/Head permissions; the flag is advisory and `meta.json` remains the read-path commit mark.
- **Detail metadata 404 / 413 / 502:** respectively check for a missing/expired manifest, a `meta.json` over 4 MiB, or another read/signing failure. A corrupt manifest is invalid metadata, not proof that the object is absent.
- **Repeated direct-body 403 or CORS failure:** the UI refreshes metadata and retries only once. Check TTL/signature/policy and configure CORS on the actual browser-facing endpoint/CDN; network reachability, authorization, and CORS are separate requirements.
- **Concurrent failed logins return 429:** one failed attempt already holds the global one-second failure slot; this is intentional and is not derived from XFF/client IP.
- **`cross-site logout rejected` (403) on logout:** a present `Origin` did not match the request host and expected scheme, or `Origin` was absent and `Sec-Fetch-Site` was `same-site`/`cross-site`. A validated `Origin` takes precedence and is sufficient: browsers may label a same-site form POST to the admin host `Sec-Fetch-Site: same-site`, which is accepted. Check that the reverse proxy preserves the original `Host` and supplies the trusted `X-Forwarded-Proto` value (must be `https` for HTTPS deployments).
- **No HSTS on local HTTP:** expected. HSTS requires TLS or trusted single-value XFP=https (case-insensitive) and a non-localhost/non-loopback host.
- **MySQL rows remain after object lifecycle expiry:** expected; provider lifecycle deletes objects, not slim index rows.

## S3 configuration

### Precedence and enablement

Non-empty, whitespace-trimmed environment values override YAML **per field** in this order:

```text
S3_* > AWS_* > COS_* > OSS_* > MINIO_* > YAML
```

Within the vendor tier the order is **COS > OSS > MinIO**. Empty environment variables do not override lower tiers.

Generic variables (including the two S3-only additions `S3_PREFIX` and `S3_GZIP_THRESHOLD`) are:

| Variable | YAML equivalent / meaning |
|---|---|
| `S3_ENDPOINT` | `s3.endpoint` |
| `S3_PUBLIC_ENDPOINT` | `s3.public_endpoint`; S3 **service** endpoint without the bucket (virtual-host mode prepends `<bucket>.`) |
| `S3_PUBLIC_BASE_URL` | `s3.public_base_url`; exact `<base>/<objectKey>` prefix, no bucket added; overrides public-endpoint addressing |
| `S3_BUCKET` | `s3.bucket` |
| `S3_REGION` | `s3.region` |
| `S3_ACCESS_KEY_ID` | `s3.access_key_id` |
| `S3_SECRET_ACCESS_KEY` | `s3.secret_access_key` |
| `S3_USE_PATH_STYLE` | `s3.use_path_style`; boolean |
| `S3_PUBLIC_READ` | `s3.public_read`; boolean |
| `S3_DETAIL_PROXY` | `s3.detail_proxy`; boolean, default `false`; opt-in streaming request/response proxy. This variable alone does not enable S3 |
| `S3_PRESIGN_TTL` | `s3.presign_ttl`; Go duration or `Nd`, from 1s through 168h inclusive |
| `S3_PREFIX` | `s3.prefix` |
| `S3_GZIP_THRESHOLD` | `s3.gzip_threshold`; non-negative byte count |

Only the **`S3_DETAIL_PROXY` environment variable** is non-enabling by itself. In contrast, any non-null YAML **`s3:` mapping enables S3**, including a mapping containing only `detail_proxy: true`; such an incomplete mapping fails startup validation rather than selecting index-only mode.

Vendor aliases are:

| Tier | Endpoint | Bucket | Region | Access key ID | Secret access key | Other |
|---|---|---|---|---|---|---|
| AWS standard | `AWS_ENDPOINT_URL_S3` > `AWS_ENDPOINT_URL` | **none** | `AWS_REGION` > `AWS_DEFAULT_REGION` | `AWS_ACCESS_KEY_ID` | `AWS_SECRET_ACCESS_KEY` | `AWS_S3_USE_PATH_STYLE` |
| Tencent COS | `COS_ENDPOINT` | `COS_BUCKET` | `COS_REGION` | `COS_SECRET_ID` | `COS_SECRET_KEY` | none |
| Aliyun OSS | `OSS_ENDPOINT` | `OSS_BUCKET` | `OSS_REGION` | `OSS_ACCESS_KEY_ID` | `OSS_ACCESS_KEY_SECRET` | none |
| MinIO | `MINIO_ENDPOINT` | `MINIO_BUCKET` | **none; use `S3_REGION` or YAML** | `MINIO_ACCESS_KEY` | `MINIO_SECRET_KEY` | none |

AWS standard variables have no bucket alias. Use YAML `s3.bucket` or `S3_BUCKET` to enable the AWS family. **Ambient AWS credentials/region alone do not enable S3** and are ignored when no YAML `s3` block or other recognized enabling variable exists. Once enabled, `bucket`, `region`, `access_key_id`, and `secret_access_key` are all mandatory; `endpoint` may be empty to use the AWS default. A missing bucket, incomplete credentials, invalid boolean/duration/threshold/prefix, or malformed endpoint fails startup rather than silently degrading.

### Public URL selection and browser access

`endpoint` is used by the server for Put/Get/Head operations and may be internal. For attachment URLs and default direct request/response body URLs, `objectKey` already includes `s3.prefix` (for example `nanollm/files/<sha256>`). URL selection is:

```text
PUBLIC_BASE_URL > PUBLIC_ENDPOINT + bucket addressing > ENDPOINT + bucket addressing
```

| Priority | Configuration | Browser-facing attachment/body URL construction |
|---|---|---|
| 1 | `S3_PUBLIC_BASE_URL` / `s3.public_base_url` | Exact **`<base>/<objectKey>`**. No bucket segment or virtual-host bucket is added; this mode wins even when `public_endpoint` is also set |
| 2 | `S3_PUBLIC_ENDPOINT` / `s3.public_endpoint`, without a base URL | Public endpoint plus normal S3 bucket addressing (path-style or virtual-host) |
| 3 | Only `S3_ENDPOINT` / `s3.endpoint` | `public_endpoint` inherits the internal endpoint, then uses normal bucket addressing |

For public-endpoint bucket addressing, nanollm's explicit switch is **`use_path_style`**: `localhost` is **not** forced to path-style by a hostname special case. The AWS SDK automatically uses path-style for IP-literal endpoints; set `use_path_style` explicitly for the addressing your S3-compatible deployment requires and verify the resulting browser URL, especially for `localhost` versus an IP such as `127.0.0.1`. Exact `public_base_url` mode remains separate and never adds a bucket.

If both endpoints are empty for AWS, the fallback public endpoint is `https://s3.<region>.amazonaws.com`. `public_endpoint` is otherwise a **complete, independent browser-facing S3 endpoint**: its scheme, host, port, and base path may all differ from the internal endpoint. nanollm does not derive it by string replacement; set the full public URL explicitly when inheritance is not appropriate.

`public_endpoint` is a **service endpoint and must not include the bucket**. In virtual-host mode (`use_path_style: false`, the default) nanollm prepends `<bucket>.` exactly once, so a host that already starts with `<bucket>.` would become `<bucket>.<bucket>.<endpoint>` and fail TLS name validation; such configuration is rejected at startup unless `use_path_style: true`. `public_base_url` is the opposite: it is used verbatim, so it **must** include the bucket when the bucket belongs to the public host. `public_endpoint` is still validated when `public_base_url` wins URL construction, because it always builds the public presign client.

Tencent COS example (virtual-host addressing, bucket `nanollm-1254424054`, region `ap-guangzhou`):

```yaml
s3:
  endpoint: https://cos.ap-guangzhou.myqcloud.com
  # Browser-facing service endpoint WITHOUT the bucket.
  public_endpoint: https://cos.ap-guangzhou.myqcloud.com
  # Alternative exact prefix WITH the bucket; takes priority when set.
  # public_base_url: https://nanollm-1254424054.cos.ap-guangzhou.myqcloud.com
  bucket: nanollm-1254424054
  region: ap-guangzhou
  use_path_style: false
```

Either configuration produces exactly one `nanollm-1254424054` label in the browser-facing host. Setting `public_endpoint: https://nanollm-1254424054.cos.ap-guangzhou.myqcloud.com` fails startup: it would produce `https://nanollm-1254424054.nanollm-1254424054.cos.ap-guangzhou.myqcloud.com` and `ERR_CERT_COMMON_NAME_INVALID` in the browser.

Signing and public access depend on the selected mode:

- `public_read=false` (default) uses presigned GET URLs with `presign_ttl`, default **7 days**; values must be between **1 second and 7 days inclusive** to satisfy SigV4. Treat them as temporary bearer credentials.
- Without a base URL, the independent public S3 client presigns `GetObject` for the bucket/key against `public_endpoint`. **Never sign through the internal endpoint and replace the host afterward**; SigV4 covers the host.
- With `public_base_url` and `public_read=false`, nanollm applies AWS SigV4 directly to the exact **`<base>/<objectKey>`** request. Scheme, host, port, and path remain unchanged during and after signing, and **no bucket is added**. Use this only when the base itself is an S3-compatible endpoint that accepts SigV4 for that precise host/path; an ordinary CDN will not validate this signature.
- With `public_base_url` and `public_read=true`, nanollm returns an unsigned direct URL, intended for a public CDN/custom domain. Configure the CDN to make `<base>/<objectKey>` resolve to the same bucket key; the bucket itself need not be public when the CDN uses authenticated origin access.
- With `public_read=true` and no base URL, the direct public-endpoint URL requires an anonymous-read bucket/object policy. This flag never changes provider ACLs or CDN configuration by itself.

`public_base_url` may contain a path, but must be a full HTTP(S) URL without embedded credentials, query, or fragment. If an S3 path-style deployment requires a bucket path, any such path must be represented by the base/gateway route itself—the application never appends the bucket.

Troubleshooting browser-facing URLs:

- **Signature mismatch:** confirm the host/path sent to the browser is exactly the host/path signed; do not rewrite either after signing.
- **Direct body 403:** the browser refreshes detail metadata and retries once to handle an expired presigned URL. A repeated 403 still requires checking object policy, signature, CDN behavior, or TTL; it is not automatically retried forever.
- **403 from an ordinary CDN with `public_read=false`:** use `public_read=true` with correct CDN public/origin access, or point the base to an S3-compatible SigV4 endpoint instead.
- **CORS/preflight failure:** configure CORS on the actual browser-facing bucket, CDN, or custom domain, not only on the internal endpoint. Browser reachability and object authorization remain separately necessary.
- **Missing or duplicated bucket path:** remember that base-URL mode adds no bucket, while public-endpoint mode applies normal bucket addressing. Check the configured base path and CDN origin/path mapping. A virtual-host `public_endpoint` that already starts with `<bucket>.` is rejected at startup; keep the bucket only in `public_base_url`, or omit it there and in `public_endpoint` in path-style mode.
- **`ERR_CERT_COMMON_NAME_INVALID` with a doubled bucket in the host:** the browser URL contained `<bucket>.<bucket>.<endpoint>`. Set `public_endpoint` to the service endpoint (for Tencent COS, `https://cos.<region>.myqcloud.com`) or move the complete bucket host into `public_base_url`; the startup validation rejects the misconfiguration.
- **Browser cannot reach an inherited URL:** set a complete independent `S3_PUBLIC_ENDPOINT` or `S3_PUBLIC_BASE_URL`; do not rely on an internal-only `S3_ENDPOINT`.

### Browser CORS for direct detail bodies

Default direct body delivery requires **both** a browser-reachable selected public endpoint/base and a CORS rule that allows the admin origin. A reachable presigned/public URL without CORS still cannot be read by the Preact detail page; CORS does not replace object ACLs, signing, TLS, or network access. Configure CORS on the endpoint that the browser actually calls—for a CDN/custom base that may be the CDN rather than the origin bucket.

Replace `https://admin.example.com` in every example with the admin UI's actual origin, including scheme and any non-default port, with no path. **Only `GET` is required** for the detail page's simple body fetch; `HEAD` and `ExposeHeaders` such as `Content-Length`, `Content-Range`, and `ETag` are optional conveniences for external tooling, not requirements of the Preact UI. The examples retain those optional entries for tooling compatibility. `AllowedHeaders` may be `*` as shown or narrowed to the headers the deployment requires.

#### Tencent COS XML

Apply this bucket CORS rule in the COS console or through the COS `PutBucketCors` API. When a separate public endpoint or CDN terminates browser requests, apply the equivalent rule there as well.

```xml
<CORSConfiguration>
  <CORSRule>
    <AllowedOrigin>https://admin.example.com</AllowedOrigin>
    <AllowedMethod>GET</AllowedMethod>
    <AllowedMethod>HEAD</AllowedMethod>
    <AllowedHeader>*</AllowedHeader>
    <ExposeHeader>Content-Length</ExposeHeader>
    <ExposeHeader>Content-Range</ExposeHeader>
    <ExposeHeader>ETag</ExposeHeader>
  </CORSRule>
</CORSConfiguration>
```

#### Aliyun OSS XML

Use the OSS bucket's CORS configuration (console or `PutBucketCors`); replace the origin placeholder before applying it.

```xml
<CORSConfiguration>
  <CORSRule>
    <AllowedOrigin>https://admin.example.com</AllowedOrigin>
    <AllowedMethod>GET</AllowedMethod>
    <AllowedMethod>HEAD</AllowedMethod>
    <AllowedHeader>*</AllowedHeader>
    <ExposeHeader>Content-Length</ExposeHeader>
    <ExposeHeader>Content-Range</ExposeHeader>
    <ExposeHeader>ETag</ExposeHeader>
  </CORSRule>
</CORSConfiguration>
```

#### MinIO / S3 XML

Apply the standard S3 CORS document to the MinIO bucket with `PutBucketCors` or an equivalent MinIO administration workflow. The public endpoint inherited from `S3_ENDPOINT` must itself be reachable by the browser.

```xml
<CORSConfiguration>
  <CORSRule>
    <AllowedOrigin>https://admin.example.com</AllowedOrigin>
    <AllowedMethod>GET</AllowedMethod>
    <AllowedMethod>HEAD</AllowedMethod>
    <AllowedHeader>*</AllowedHeader>
    <ExposeHeader>Content-Length</ExposeHeader>
    <ExposeHeader>Content-Range</ExposeHeader>
    <ExposeHeader>ETag</ExposeHeader>
  </CORSRule>
</CORSConfiguration>
```

#### Cloudflare R2 JSON

Use this R2 bucket CORS array in the Cloudflare dashboard or R2 CORS API. If browsers use a CDN/custom public base instead of the R2 endpoint, ensure that public response also emits equivalent CORS headers.

```json
[
  {
    "AllowedOrigins": ["https://admin.example.com"],
    "AllowedMethods": ["GET", "HEAD"],
    "AllowedHeaders": ["*"],
    "ExposeHeaders": ["Content-Length", "Content-Range", "ETag"]
  }
]
```

If neither the provider nor the browser-facing CDN can supply the required CORS response, use the opt-in [streaming detail proxy](#admin-on-demand-reads-and-body-delivery); do not treat proxy enablement as a substitute for public endpoint configuration in the default mode.

### Production environment checklist

The following generic example uses placeholders only. MySQL, admin, incoming API keys, and upstream credentials remain in the mounted YAML file. The MySQL account needs connection/read/write privileges plus the `llm_call_index` **AutoMigrate/ALTER privileges**; an existing-table type/precision change is not zero-downtime (see the migration warning above). Create the bucket in advance and grant the runtime credentials **PutObject, GetObject, and HeadObject** on the configured prefix. The server must reach `S3_ENDPOINT`, while an admin browser must reach the selected public endpoint/base; direct bodies additionally require its CORS response. Lifecycle administration is a separate permission from runtime Put/Get/Head.

```bash
NANOLLM_CONFIG=/config.yaml
NANOLLM_LISTEN=:8080

S3_ENDPOINT=https://s3-internal.example.com
S3_PUBLIC_ENDPOINT=https://s3.example.com
# Optional CDN/custom-domain override; takes priority over S3_PUBLIC_ENDPOINT.
# S3_PUBLIC_BASE_URL=https://cdn.example.com/archive
S3_BUCKET=nanollm-prod
S3_REGION=example-region-1
S3_ACCESS_KEY_ID=REPLACE_ME
S3_SECRET_ACCESS_KEY=REPLACE_ME
S3_USE_PATH_STYLE=false
S3_PUBLIC_READ=false
# Optional CORS fallback; default false keeps direct browser body reads.
S3_DETAIL_PROXY=false
S3_PRESIGN_TTL=168h
S3_GZIP_THRESHOLD=1048576
S3_PREFIX=nanollm-prod
```

For AWS S3, `S3_BUCKET` plus `AWS_REGION` / `AWS_ACCESS_KEY_ID` / `AWS_SECRET_ACCESS_KEY` is sufficient; omit the endpoint to use AWS's default. For a custom S3-compatible service, set the endpoints and path-style mode required by that service. Set `S3_PUBLIC_BASE_URL` only when you want exact base-plus-key CDN/custom-domain addressing; it overrides `S3_PUBLIC_ENDPOINT` for attachment URLs.

### Typical deployment 1: local MinIO with one endpoint

For a local single-endpoint deployment, set **only `S3_ENDPOINT`** as the URL setting: do not set `S3_PUBLIC_ENDPOINT` or `S3_PUBLIC_BASE_URL`. Public attachment and default direct request/response body addressing inherits the same endpoint and adds the bucket in path-style form.

```bash
S3_ENDPOINT=http://127.0.0.1:9000
S3_BUCKET=nanollm
S3_REGION=us-east-1
S3_ACCESS_KEY_ID=REPLACE_ME
S3_SECRET_ACCESS_KEY=REPLACE_ME
S3_USE_PATH_STYLE=true
S3_PUBLIC_READ=false
S3_PRESIGN_TTL=168h
S3_GZIP_THRESHOLD=1048576
S3_PREFIX=nanollm
```

This works when the admin browser can reach that same address (for example, browser and MinIO are on the same machine). The MinIO CORS rule must also allow the actual admin origin before direct request/response bodies can load; presigning alone does not bypass CORS. For a remote browser, use a browser-reachable MinIO address or configure a separate full public endpoint with equivalent CORS. MinIO has no region alias; `S3_REGION` or YAML `s3.region` is mandatory.

### Typical deployment 2: Tencent COS internal access plus public signing

Use the COS endpoint for server-side internal access and a complete independent public S3 endpoint for browser-facing presigned attachments and default direct request/response bodies. Do not set a public base URL in this dual-endpoint mode.

```bash
COS_ENDPOINT=https://cos-internal.example.com
S3_PUBLIC_ENDPOINT=https://cos-public.example.com
COS_BUCKET=nanollm-REPLACE_ME
COS_REGION=ap-guangzhou
COS_SECRET_ID=REPLACE_ME
COS_SECRET_KEY=REPLACE_ME
S3_USE_PATH_STYLE=false
S3_PUBLIC_READ=false
S3_PRESIGN_TTL=168h
S3_GZIP_THRESHOLD=1048576
S3_PREFIX=nanollm
```

Replace both endpoints and the bucket with actual values. The public endpoint may differ in scheme, host, port, and path, but it must be browser-reachable, accept SigV4 for the exact public host/path and configured bucket-addressing mode, and return COS CORS headers for the admin origin on direct body GET/HEAD requests. nanollm signs through this public client directly; it does not sign the internal URL and rewrite it. The internal-only endpoint does not need browser CORS because browsers use the public one.

### Typical deployment 3: Cloudflare R2 or Tencent CDN with an exact public base

Use the S3 API endpoint for uploads/reads and a CDN/custom-domain base for unsigned public attachment and default direct request/response body URLs:

```bash
S3_ENDPOINT=https://r2-api.example.com
S3_PUBLIC_BASE_URL=https://cdn.example.com/archive
S3_BUCKET=nanollm
S3_REGION=auto
S3_ACCESS_KEY_ID=REPLACE_ME
S3_SECRET_ACCESS_KEY=REPLACE_ME
S3_USE_PATH_STYLE=false
S3_PUBLIC_READ=true
S3_GZIP_THRESHOLD=1048576
S3_PREFIX=nanollm
```

With this example, an attachment URL is `https://cdn.example.com/archive/nanollm/files/<sha256>`: `nanollm/files/<sha256>` is the objectKey (including `s3.prefix`) and no bucket segment is appended. Direct body URLs use the same exact-base rule for `nanollm/calls/.../request.txt` and `response.txt`. Configure the CDN origin and `/archive` path mapping so those exact URLs resolve to the same R2 objects. `S3_PUBLIC_READ=true` disables signing; the CDN must permit public reads and may use authenticated origin access to a private bucket. The browser-facing `https://cdn.example.com` responses must also allow the admin origin through CORS (and preserve text/gzip response headers), even if R2's own bucket CORS is already configured.

For a Tencent CDN in front of COS, use the COS S3 endpoint as `S3_ENDPOINT` and keep the same `S3_PUBLIC_BASE_URL` / `S3_PUBLIC_READ=true` pattern. Conversely, if the base itself is an S3-compatible endpoint that accepts SigV4 on the exact base-plus-key URL, set `S3_PUBLIC_READ=false` to presign it directly with the configured TTL; no bucket is added and the signed host/path must not be rewritten.

### Aliyun OSS example

```bash
OSS_ENDPOINT=https://oss.example.com
OSS_BUCKET=nanollm-prod
OSS_REGION=cn-hangzhou
OSS_ACCESS_KEY_ID=REPLACE_ME
OSS_ACCESS_KEY_SECRET=REPLACE_ME
S3_PUBLIC_ENDPOINT=https://oss-public.example.com
S3_USE_PATH_STYLE=false
S3_PUBLIC_READ=false
S3_PRESIGN_TTL=168h
S3_GZIP_THRESHOLD=1048576
S3_PREFIX=nanollm
```

### Retention and bucket lifecycle

**nanollm has no application TTL or prune loop.** Expiration is executed by the object-storage provider's bucket lifecycle engine. It does not delete `llm_call_index` rows; after object expiration, indexes remain and detail reads become 404 `s3_missing`.

The following **30-day values are examples only**, not defaults or recommendations. Replace `nanollm/calls/` and `nanollm/files/` with the actual configured prefix. With an empty prefix, use `calls/` and `files/`. Test rules in a non-production bucket first.

> [!WARNING]
> `files/{sha256}` objects are shared by content hash and have no reference count. A file first uploaded for an old call may still be referenced by a newer call, and reuse does not refresh the object's creation time. Independent time-based deletion of `files/` can therefore break a newer call even when its `calls/` objects remain. Choose a longer attachment retention window or accept incomplete archives. Versioned buckets also need explicit noncurrent-version expiration and delete-marker cleanup; expiring only current versions can leave old versions and storage costs intact.

#### Tencent COS XML

Official documentation: [configure lifecycle](https://cloud.tencent.com/document/product/436/17031) and [lifecycle configuration elements](https://cloud.tencent.com/document/product/436/17029).

```xml
<LifecycleConfiguration>
  <Rule>
    <ID>expire-nanollm-calls-30d</ID>
    <Filter><Prefix>nanollm/calls/</Prefix></Filter>
    <Status>Enabled</Status>
    <Expiration><Days>30</Days></Expiration>
  </Rule>
  <Rule>
    <ID>expire-nanollm-files-30d</ID>
    <Filter><Prefix>nanollm/files/</Prefix></Filter>
    <Status>Enabled</Status>
    <Expiration><Days>30</Days></Expiration>
  </Rule>
</LifecycleConfiguration>
```

For versioned COS buckets, separately configure historical-version expiration and deletion-marker cleanup according to the official element documentation.

#### Aliyun OSS XML

Official documentation: [lifecycle rules based on last modified time](https://help.aliyun.com/zh/oss/user-guide/lifecycle-rules-based-on-the-last-modified-time).

```xml
<LifecycleConfiguration>
  <Rule>
    <ID>expire-nanollm-calls-30d</ID>
    <Prefix>nanollm/calls/</Prefix>
    <Status>Enabled</Status>
    <Expiration><Days>30</Days></Expiration>
  </Rule>
  <Rule>
    <ID>expire-nanollm-files-30d</ID>
    <Prefix>nanollm/files/</Prefix>
    <Status>Enabled</Status>
    <Expiration><Days>30</Days></Expiration>
  </Rule>
</LifecycleConfiguration>
```

For versioned OSS buckets, add appropriate historical-version and delete-marker rules rather than assuming the current-version `Expiration` removes all copies.

#### MinIO `mc ilm rule add`

Official documentation: [automatic object expiration](https://docs.min.io/aistor/administration/object-lifecycle-management/create-lifecycle-management-expiration-rule/) and [`mc ilm rule add`](https://docs.min.io/aistor/reference/cli/mc-ilm-rule/mc-ilm-rule-add/).

```bash
# Configure the alias separately with REPLACE_ME credentials, then:
mc ilm rule add myminio/nanollm --prefix "nanollm/calls/" --expire-days 30
mc ilm rule add myminio/nanollm --prefix "nanollm/files/" --expire-days 30
```

On versioned MinIO buckets, also review `--noncurrent-expire-days` and `--expire-delete-marker` in the official command reference. Lifecycle configuration requires the provider's lifecycle permissions; runtime Put/Get credentials alone may not be sufficient.

## Docker / releases

The same image is published to all three registries:

- `docker.io/yankeguo/nanollm`
- `ghcr.io/yankeguo/nanollm`
- `quay.io/yankeguo/nanollm`

Both Docker Hub and Quay use `yankeguo` as the login username and image namespace. Quay may create `quay.io/yankeguo/nanollm` as **private** on the first push; to allow anonymous pulls, change the repository visibility to **public** in its Quay settings, or use an authenticated pull. Changing visibility does not affect existing tags.

Pushing a tag matching `v*.*.*` triggers `.github/workflows/release.yml`; branch pushes and other tag shapes never publish images. Matching tags must still be valid semantic versions. Each registry receives the following tags:

| Git tag | Image tags |
|---|---|
| `v0.2.0` | `0.2.0`, `0.2`, `latest` |
| `v0.2.0-rc.1` | `0.2.0-rc.1` |
| `v1.2.3` | `1.2.3`, `1.2`, `1`, `latest` |
| `v1.2.3-rc.1` | `1.2.3-rc.1` |
| `v2.0.0-beta.2` | `2.0.0-beta.2` |

Prereleases never move the minor, major, or `latest` aliases. Non-prereleases from v1 onward also move the major alias; v0.x releases do not. The early v0.1.0 release published a `0` alias, which remains published as a historical tag; v0.x releases after this workflow fix no longer generate `0`. Images currently target `linux/amd64`.

```bash
git tag vX.Y.Z
git push origin vX.Y.Z
```

### Release credentials

Only two repository Actions secrets are required (each command prompts for the value, so it is not saved in shell history):

```bash
gh secret set DOCKERHUB_TOKEN -R yankeguo/nanollm
gh secret set QUAY_TOKEN -R yankeguo/nanollm
```

| Secret | Purpose |
|---|---|
| `DOCKERHUB_TOKEN` | Docker Hub personal access token with permission to push as `yankeguo` |
| `QUAY_TOKEN` | Quay token with permission to push to `yankeguo/nanollm` |

GHCR uses the workflow's automatic `GITHUB_TOKEN`; no additional PAT is required. The release job explicitly grants that token `contents: read` and `packages: write`, which are sufficient for GHCR pushes without changing the repository-wide default workflow permission. Only if GitHub rejects the GHCR push should you check **Settings → Actions → General → Workflow permissions**, or alternatively store a PAT with `write:packages` as a repository secret and use it for the GHCR login.

Reproducibility note: the workflow currently references Actions by floating major versions rather than immutable commit SHAs. Pinning them to SHAs would provide stricter supply-chain reproducibility, but is not done here.

## Development and tests

```bash
(cd web && bun install && bun run typecheck && bun test && bun run build)
go test ./...
```

Go 1.27.4+. The admin UI assets live in `web/` (bun + Preact/TypeScript; `web/dist` is git-ignored and embedded at build time), so run the frontend build before `go build` — the Dockerfile does it in an `oven/bun` stage. `bun test` runs the frontend component, partial-navigation, direct-body retry, and formatting tests with happy-dom. `config.yaml` holds secrets and is gitignored.

Ordinary Go unit tests need no external MySQL or object store. `NANOLLM_TEST_MYSQL_DSN` opts into the MySQL usage-series test and must point to a **disposable MySQL 8.x** database because that test truncates `llm_call_index`.

`TestRustFSRealEndToEnd` is opt-in and starts a disposable Docker container plus named volume, both removed by test cleanup:

```bash
# Uses the default local registry image 127.0.0.1:5001/superhive/rustfs:1.0.0.
NANOLLM_TEST_S3=1 go test -run '^TestRustFSRealEndToEnd$' -v .

# Select another RustFS image explicitly.
NANOLLM_TEST_S3=1 \
NANOLLM_TEST_S3_IMAGE=registry.example.com/superhive/rustfs:1.0.0 \
  go test -run '^TestRustFSRealEndToEnd$' -v .
```

`NANOLLM_TEST_S3=1` enables the real RustFS test and `NANOLLM_TEST_S3_IMAGE` selects its image. There is no MinIO/Bitnami or local-binary compatibility path. Do not point this test at a persistent RustFS deployment or production bucket.

## License

MIT, GUO YANKE
