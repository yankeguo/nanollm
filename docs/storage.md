# Storage

[中文](storage.zh.md) · [Back to README](../README.md)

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

- `request.txt` and `response.txt` are plain-text archived transcripts with `text/plain; charset=utf-8`; empty bodies have no corresponding object. SSE/NDJSON transcripts retain their original bytes without JSON-string encoding or delta coalescing. Historical `request.json` / `response.json` objects are not read; their detail panels show a friendly unavailable state (if older objects contain JSON-string-encoded `.txt` transcripts from early rc builds, `scripts/decode-detail-text` can inspect and repair them via `S3_*` env vars).
- Each per-call `files/{seq}-{sha}-{name}` object is a **JSON descriptor**, not attachment bytes. It records `sha256`, `mime_type`, `size`, `name`, `key`, and `file_key`.
- Real attachment bytes exist only at content-addressed **`files/{sha256}`** and are deduplicated across calls. The per-call descriptor points to that object. There is no reference count or application garbage collector.
- `meta.json` contains the slim `call` plus its `files` descriptors and is written last as the call-level manifest/commit mark. A failed earlier write can leave partial objects. Detail reads always treat this manifest—not the advisory `s3_missing` flag—as the completeness boundary.
- Multimodal base64 is replaced by `<file:{sha256}>` only in the archived JSON copy. Data URLs, Anthropic base64 sources, OpenAI audio/`b64_json`, and System One image assets are supported. Streaming `sse`/`ndjson` responses and bodies larger than **16 MiB − 1 byte (16,777,215 bytes)**—that is, bodies of 16 MiB or more—skip extraction. Decoded payloads smaller than **32 bytes** are not extracted; an individual decoded file larger than 16,777,215 bytes remains inline in the archive.

### Streaming uploads, gzip, and pass-through guarantees

Uploads use S3 `PutObject` streaming. Request/response text at or above `gzip_threshold` is compressed; the default threshold is **1 MiB**, and **0 disables gzip**. Responses larger than **16 MiB − 1 byte** spill from the in-memory log to a mode-0600 temporary file under the dedicated `nanollm-spool` temporary directory and are uploaded **in full**, not truncated. The exception is a failover-eligible catastrophic **502/503/504** response: nanollm reads and archives at most **256 KiB** of that upstream error body so it can try the next provider promptly. Startup best-effort cleans stale entries in that directory before archive workers start; normal cleanup and cleanup failures are logged without changing proxy responses. Raw SSE/NDJSON bytes stream directly to the text object without a JSON-string conversion pass. The slim index is committed synchronously, then object archiving runs on a single worker with a 64-call bounded queue; a full queue applies backpressure, and graceful shutdown drains accepted jobs after in-flight requests finish. The worker removes the spool file after its archive attempt. Large JSON usage fields are scanned incrementally from the file rather than reading the whole response back into memory.

Unknown-length, non-seekable upload streams are measured through a temporary file so providers that require `Content-Length` (including MinIO) accept them; this does not buffer the body in memory and the file is removed after the request. Unknown-length JSON is measured before applying the gzip threshold, so small streams are not compressed unconditionally.

Compressed request/response text has `Content-Type: text/plain; charset=utf-8` and `Content-Encoding: gzip`; uncompressed text has the same content type without gzip encoding. Internal `meta.json` and attachment descriptors remain `application/json`. In the default direct mode, the browser transparently decompresses gzip responses from object storage. The optional proxy transparently decompresses `gzip`/`x-gzip` in the object-store reader and streams the result. Content-addressed attachment bytes do not use JSON gzip processing. Their detected/client-supplied MIME is reduced to a safe inline media allowlist (selected image/video types, `audio/*`, and PDF); every other type—including SVG, HTML, text, and unknown media—is stored as `application/octet-stream` with `Content-Disposition: attachment`.

**Pass-through is unchanged:** archiving never rewrites upstream response bytes sent to an LLM client. Public/presigned attachment URLs are for admin archive display/download only; nanollm does not rewrite an LLM client response to contain those URLs.

### Write order, degradation, and read errors

1. The slim index insert is attempted first so object storage cannot erase evidence of an upstream attempt. This INSERT is **synchronous and best-effort**: a MySQL failure is logged, that attempt is not enqueued for S3 archiving, and the proxy response is unaffected. There is no retry queue or unbounded in-memory retry amplification during a database outage.
2. After a successful insert, the bounded asynchronous archive worker writes attachments and detail objects, with `meta.json` last.
3. Any S3 write failure logs the operation, object key, and a sanitized error category (never the raw SDK message or a presigned URL) and attempts to set `s3_missing=true`. It does **not** populate or replace the upstream `error`, does not change `http_status` or Usage outcome filters, and does not change the LLM client response. There is no application-level backfill after a failed archive.

`s3_missing` is an operational hint, not a transactional completeness guarantee. A kill between the index insert/archive and flag update, or a failed `s3_missing` UPDATE, can leave it false with no committed manifest; conversely, an acknowledged object write followed by a lost response can leave it true even though all objects exist. Admin reads therefore use `meta.json` as the commit mark and return 404 when it is absent rather than trusting the flag.

If S3 is completely unconfigured, startup logs a WARN and nanollm remains available: proxying, Usage, and Calls indexes work, but only slim rows are written and details/attachments are unavailable. MySQL is still required. In contrast, a partially configured or invalid enabled S3 block fails fast at startup.
