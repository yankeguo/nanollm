# Configuration

[中文](configuration.zh.md) · [Back to README](../README.md)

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

- See [config.example.yaml](../config.example.yaml) for additional provider examples.
- `public_base_url`, `public_endpoint`, and `endpoint` must be complete `http`/`https` URLs without embedded credentials, query/fragment components, non-ASCII hosts (use IDNA), alternate `RawPath` encodings, or `.`/`..` path segments.

### Admin password hashes

`admin.password_scrypt` stores only a self-describing scrypt hash; nanollm does not store or compare a plaintext admin password. Generate one from stdin so the password does not enter shell history:

```bash
read -rs PASSWORD && printf '%s\n' "$PASSWORD" | go run ./scripts/gen-admin-password
# Pipeline form (the password may be retained by your shell history):
echo 'my-password' | go run ./scripts/gen-admin-password
# Operational self-check: exit 0 for a match, 1 for a mismatch or invalid input.
echo 'my-password' | go run ./scripts/gen-admin-password -verify '$scrypt$ln=15,r=8,p=1$<salt>$<hash>'
```

The output format is `$scrypt$ln=15,r=8,p=1$<salt-base64>$<hash-base64>`, using unpadded standard base64, a 16-byte random salt, and a 32-byte derived key. Empty passwords and passwords over 1024 bytes are rejected. Parsing is strict and rejects malformed encodings plus `ln < 1` or `ln > 20`, `r < 1` or `r > 32`, or `p < 1` or `p > 16` before key derivation. The legacy `admin.password` key fails startup with migration instructions, even when empty.

The generator defaults to `N=2^15` (`ln=15`), `r=8`, `p=1`, which uses about 32 MiB per derivation. OWASP recommends the stronger `N=2^17` for new password storage; the lower default is a deliberate memory/CPU balance for this single-admin login endpoint. A separate global scrypt slot serializes password verification to at most one derivation per server. After verification, failed responses use the existing 1-second global failure slot and immediately throttle additional failures; successful logins can still complete while a failure sleeps.

A successful login issues an HS256 JWT in the same HttpOnly, SameSite=Lax, 12-hour cookie. Its claims are `sub`, `iat`, and `exp`; verification requires exactly `alg=HS256`, a valid constant-time HMAC comparison, a matching `sub`, and an unexpired `exp`. Tokens use unpadded base64url segments. `iat` is optional during verification and may not be more than one minute in the future.

`admin.secret_key` is the JWT signing key, independent of the password hash. **Configure a stable random secret (at least 32 bytes) in production.** If it is empty, nanollm generates a random 32-byte key in memory at startup and logs only that fact; sessions then stop validating after a restart, and separate replicas cannot validate one another's cookies. Rotating `secret_key` invalidates every existing admin session. Changing only the password hash does not revoke already-issued JWTs. The frontend login form and session flow are unchanged.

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

Among generic `S3_*` and vendor (`COS_*`/`OSS_*`/`MINIO_*`) variables, only the **`S3_DETAIL_PROXY` environment variable** is non-enabling by itself (`AWS_*` ambient variables are also non-enabling on their own; see below). In contrast, any non-null YAML **`s3:` mapping enables S3**, including a mapping containing only `detail_proxy: true`; such an incomplete mapping fails startup validation rather than selecting index-only mode.

Vendor aliases are:

| Tier | Endpoint | Bucket | Region | Access key ID | Secret access key | Other |
|---|---|---|---|---|---|---|
| AWS standard | `AWS_ENDPOINT_URL_S3` > `AWS_ENDPOINT_URL` | **none** | `AWS_REGION` > `AWS_DEFAULT_REGION` | `AWS_ACCESS_KEY_ID` | `AWS_SECRET_ACCESS_KEY` | `AWS_S3_USE_PATH_STYLE` |
| Tencent COS | `COS_ENDPOINT` | `COS_BUCKET` | `COS_REGION` | `COS_SECRET_ID` | `COS_SECRET_KEY` | none |
| Aliyun OSS | `OSS_ENDPOINT` | `OSS_BUCKET` | `OSS_REGION` | `OSS_ACCESS_KEY_ID` | `OSS_ACCESS_KEY_SECRET` | none |
| MinIO | `MINIO_ENDPOINT` | `MINIO_BUCKET` | **none; use `S3_REGION` or YAML** | `MINIO_ACCESS_KEY` | `MINIO_SECRET_KEY` | none |

AWS standard variables have no bucket alias. Use YAML `s3.bucket` or `S3_BUCKET` to enable the AWS family. **Ambient AWS credentials/region alone do not enable S3** and are ignored when no YAML `s3` block or other recognized enabling variable exists. Once enabled, `bucket`, `region`, `access_key_id`, and `secret_access_key` are all mandatory; `endpoint` may be empty to use the AWS default. A missing bucket, incomplete credentials, invalid boolean/duration/threshold/prefix, or malformed endpoint fails startup rather than silently degrading.
