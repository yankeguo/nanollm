# Troubleshooting

[中文](troubleshooting.zh.md) · [Back to README](../README.md)

## Common symptoms

### Admin and storage troubleshooting

- **Startup WARN with no details:** S3 is completely unconfigured; proxying and slim Usage/Calls indexes still work in index-only mode. A partially enabled S3 mapping instead fails fast—check bucket, region, both credentials, URLs, booleans, TTL, gzip threshold, and prefix.
- **Successful upstream call with `s3_missing=true`:** this does not change the upstream outcome. Check storage network, bucket/prefix, and Put/Get/Head permissions; the flag is advisory and `meta.json` remains the read-path commit mark.
- **Detail metadata 404 / 413 / 500 / 502:** respectively check for a missing/expired manifest (`404 s3_missing`), a `meta.json` over 4 MiB (`413`), corrupt manifest JSON (`500 invalid metadata`), or another read/signing failure (`502`). A corrupt manifest is invalid metadata, not proof that the object is absent.
- **Public direct link 403:** `public_read=true` does not automatically open the bucket or CDN; public-endpoint URLs require a public-read bucket policy and CDN URLs require CDN public access and origin permissions.
- **Repeated direct-body 403 or CORS failure:** the UI refreshes metadata and retries only once. Check TTL/signature/policy and configure CORS on the actual browser-facing endpoint/CDN; network reachability, authorization, and CORS are separate requirements.
- **Concurrent failed logins return 429:** one failed attempt already holds the global one-second failure slot; this is intentional and is not derived from XFF/client IP.
- **`cross-site logout rejected` (403) on logout:** a present `Origin` did not match the request host and expected scheme, or `Origin` was absent and `Sec-Fetch-Site` was `same-site`/`cross-site`. A validated `Origin` takes precedence and is sufficient: browsers may label a same-site form POST to the admin host `Sec-Fetch-Site: same-site`, which is accepted. Check that the reverse proxy preserves the original `Host` and supplies the trusted `X-Forwarded-Proto` value (must be `https` for HTTPS deployments).
- **No HSTS on local HTTP:** expected. HSTS requires TLS or trusted single-value XFP=https (case-insensitive) and a non-localhost/non-loopback host.
- **MySQL rows remain after object lifecycle expiry:** expected; provider lifecycle deletes objects, not slim index rows.

### Browser-facing URLs

Troubleshooting browser-facing URLs:

- **Signature mismatch:** confirm the host/path sent to the browser is exactly the host/path signed; do not rewrite either after signing.
- **Direct body 403:** the browser refreshes detail metadata and retries once to handle an expired presigned URL. A repeated 403 still requires checking object policy, signature, CDN behavior, or TTL; it is not automatically retried forever.
- **403 from an ordinary CDN with `public_read=false`:** use `public_read=true` with correct CDN public/origin access, or point the base to an S3-compatible SigV4 endpoint instead.
- **CORS/preflight failure:** configure CORS on the actual browser-facing bucket, CDN, or custom domain, not only on the internal endpoint. Browser reachability and object authorization remain separately necessary.
- **Missing or duplicated bucket path:** remember that base-URL mode adds no bucket, while public-endpoint mode applies normal bucket addressing. Check the configured base path and CDN origin/path mapping. A virtual-host `public_endpoint` that already starts with `<bucket>.` is rejected at startup; keep the bucket only in `public_base_url`, or omit it there and in `public_endpoint` in path-style mode.
- **`ERR_CERT_COMMON_NAME_INVALID` with a doubled bucket in the host:** the browser URL contained `<bucket>.<bucket>.<endpoint>`. Set `public_endpoint` to the service endpoint (for Tencent COS, `https://cos.<region>.myqcloud.com`) or move the complete bucket host into `public_base_url`; the startup validation rejects the misconfiguration.
- **Browser cannot reach an inherited URL:** set a complete independent `S3_PUBLIC_ENDPOINT` or `S3_PUBLIC_BASE_URL`; do not rely on an internal-only `S3_ENDPOINT`.

### Proxy and metrics troubleshooting

- **404 on a configured model:** verify the client path matches the vendor protocol and that the model's `providers[].protocols` lists that protocol (nanollm never converts between protocols). See [Architecture](architecture.md).
- **415 / 400 / 413 on compressed requests:** only one `Content-Encoding` layer of `gzip`/`x-gzip`/`zstd` is accepted (`415` otherwise), malformed compressed payloads return `400`, and encoded or decoded bodies over 64 MiB return `413`.
- **429 or 500 does not fail over:** intentional cache-preserving failover only switches on transport errors before a usable response or HTTP `502`/`503`/`504`.
- **`output_speed` is 0 on a streaming call:** requires HTTP 2xx, an error-free copy, `output_tokens > 0`, a first output token, no in-band error event, a standard completion marker (`[DONE]`, `message_stop`, `response.completed`, or `"done":true`), and at least 10 ms between the first token and completion marker. See [Storage](storage.md) and [Configuration](configuration.md).
