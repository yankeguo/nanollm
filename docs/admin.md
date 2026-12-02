# Administration

[中文](admin.zh.md) · [Back to README](../README.md)

## Overview

Open `http://127.0.0.1:8080/` (redirects to `/usage`) to review token usage and call indexes. Detail pages require configured, readable S3 objects. By default the admin browser must also reach the selected public/presigned endpoint and that endpoint must allow the admin origin through CORS; see [Browser CORS for direct detail bodies](deployment.md#browser-cors-for-direct-detail-bodies).

## Authentication and transport security

The admin UI (`/usage`, `/calls`, `/calls/{id}`, `/calls/{id}/request`, `/calls/{id}/response`, `/files/{sha}`) uses `admin.username` / `admin.password_scrypt` for login and an HS256 JWT in an HttpOnly cookie (`nanollm_admin`, 12h, SameSite=Lax). `Secure` is set when the request is TLS or `X-Forwarded-Proto: https`. `/login` is unauthenticated. Failed logins use one global failure slot per server: the slot holder sleeps 1s before returning 401, while additional failed attempts during that delay immediately receive **429 `too many failed login attempts`**. Successful logins are not limited, at most one failed-login goroutine sleeps, and the limiter does not read `RemoteAddr`, `X-Forwarded-For`, or any other client-IP header; it deliberately does not trust spoofable forwarding headers. With a missing/expired session, HTML navigation redirects to `/login`, while `Accept: application/json` receives **401 JSON** so partial navigation never parses the login page as data. `POST /logout` requires a valid session and checks the browser origin: a present `Origin` must exactly match the request host and the expected scheme (TLS, or `X-Forwarded-Proto: https`), and that check is decisive—`Sec-Fetch-Site: same-site` cannot veto a validated `Origin`; when `Origin` is absent (old browsers, non-browser clients), `Sec-Fetch-Site` is the fallback and only `same-origin`, `none`, or a missing header is accepted, so `same-site`/`cross-site` requests without `Origin` are still rejected. The two body routes exist only for the opt-in detail proxy. Direct attachment/body URLs are object-storage URLs, not API-key-authenticated LLM endpoints, and cross-origin body fetches omit admin cookies. Only authenticated admin responses add the selected S3 public origin to CSP `img-src`, `media-src`, and `connect-src`; `/login` and unauthenticated redirects expose only `'self'`. Origins containing CSP delimiters, whitespace, quotes, commas, semicolons, or backslashes are rejected rather than interpolated into a response header.

For HTTPS deployments, nanollm sets **`Strict-Transport-Security: max-age=31536000`** only when the request uses TLS or `X-Forwarded-Proto` is the single value `https` (case-insensitive), and the request host is not `localhost`, a `.localhost` subdomain, or a loopback IP. Plain HTTP and localhost/loopback requests do not receive HSTS; `includeSubDomains` and `preload` are not set. Behind a reverse proxy, allow only a trusted proxy to set or overwrite `X-Forwarded-Proto` and pass the original request host through—this is the same trust boundary used for the Secure cookie decision. Do not forward an arbitrary client-supplied XFP value.

## Admin routes

| Method | Path | Auth | Notes |
|---|---|---|---|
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

## Admin rendering and partial navigation

> [!IMPORTANT]
> **Calls pagination:** the default window is the rolling last **7 days**. Numbered `page=N` navigation runs one filtered `COUNT` and uses `LIMIT/OFFSET` near either end (at most 10,000 rows); first/last pages stay directly accessible. Deep-middle numeric jumps return a clear 400, while legacy `before`/`after` ULID cursor URLs continue to provide bounded keyset navigation without `COUNT` or `OFFSET`.

The Go template renders only `web/view/app.html`: the HTML skeleton, an initially empty `#app` mount point, and inert `<script type="application/json" id="nanollm-data">` initial `PageData`. Per-page Preact entries `login`, `calls`, `usage`, and `detail` **client-render (CSR)** that data into the empty mount point; there is no server-rendered page markup to hydrate. Pages and reusable views live in `web/src/pages/` and `web/src/components/`. Normal browser navigations receive this shell, while requests with `Accept: application/json` receive the same page data without HTML. Because the shell embeds `PageData`, its HTML byte size is data-dependent; a fixture's HTML byte count is not a universal size limit.

Usage/Calls filter and pagination navigation fetches the current path with that Accept header, updates state in place, and uses `history.pushState` plus `popstate` for history navigation—no full-page refresh. esbuild bundles the TypeScript/TSX entries as browser IIFEs, PostCSS compiles Tailwind 4 for `main.css`, and both use content-hashed `[name]-[hash]` output under `web/dist`, which remains embedded into the Go binary and served from `/static/`.

## Admin on-demand reads and body delivery

Usage and Calls list queries never load S3 blobs. Opening `/calls/{id}` reads only the small `meta.json` manifest; the admin HTML/JSON response contains slim call metadata, attachment descriptors, and request/response/attachment URLs—not request/response bodies. A missing manifest (or detail storage not configured for that row) returns **404 `s3_missing`**; a stored `meta.json` larger than the **4 MiB** admin read limit returns **413 `stored object exceeds admin read limit`**; corrupt manifest JSON returns **500 `invalid metadata`**; other metadata reads or URL-signing failures return **502 `object storage unavailable`**.

By default (`s3.detail_proxy=false`), `request_url` and `response_url` are public/presigned object-storage URLs. The browser fetches request and response independently, each with its own loading/error state and `credentials: "omit"`, so no admin cookie is sent cross-origin. Standard browser HTTP handling transparently decompresses archived gzip. If a direct body GET returns **403**, that body refetches `/calls/{id}` with `Accept: application/json` to obtain fresh metadata/URLs and retries **exactly once**; concurrent request/response refreshes share one in-flight metadata request, and body fetches are aborted on component unload. A persistent provider error or CORS failure is shown only in that body's panel. The frontend always renders request JSON structurally and independently sniffs response content as JSON, SSE event blocks, NDJSON lines, or plain text (with `response_mode` only as a hint). Malformed events fall back to their raw text. Previews use a shared **4 MiB** threshold with full-body copy and explicit expansion; JSON uses two-level lazy expansion and 100-entry collection batches, long strings and plain text use virtualized rows, and streams render 100 events per batch so large bodies do not create one giant DOM or one giant text-layout job.

Attachments are not fetched into JavaScript memory: images, video, and audio use direct `<img>`/`<video>`/`<audio>` URLs, while other files use `<a download>` links. `/files/{sha}` remains a cookie-authenticated 302 redirect to the same kind of object-storage URL; nanollm does not proxy attachment bytes.

`S3_DETAIL_PROXY=true` or YAML `s3.detail_proxy: true` is an optional fallback for environments where browser CORS cannot be configured. It changes the body URLs to the cookie-authenticated **root** routes `GET /calls/{id}/request` and `GET /calls/{id}/response` (not `/admin/api/...`). nanollm reads and transparently decompresses the selected object, then streams it with `Content-Type: text/plain; charset=utf-8` to the browser without buffering the whole body; the streaming body route has no full-body preview buffer or preview-size cap. Missing objects are 404 and other object-store failures are 502 on these routes. The proxy is **disabled by default**: when enabled, request/response bytes pass through nanollm again, consuming server bandwidth and connection resources, so direct object-storage delivery remains the preferred mode.
