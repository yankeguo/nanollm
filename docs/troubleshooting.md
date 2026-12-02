# Troubleshooting

[中文](troubleshooting.zh.md) · [Back to README](../README.md)

## Common symptoms

### Admin and storage troubleshooting

- **Startup WARN with no details:** S3 is completely unconfigured; proxying and slim Usage/Calls indexes still work in index-only mode. A partially enabled S3 mapping instead fails fast—check bucket, region, both credentials, URLs, booleans, TTL, gzip threshold, and prefix.
- **Successful upstream call with `s3_missing=true`:** this does not change the upstream outcome. Check storage network, bucket/prefix, and Put/Get/Head permissions; the flag is advisory and `meta.json` remains the read-path commit mark.
- **Detail metadata 404 / 413 / 502:** respectively check for a missing/expired manifest, a `meta.json` over 4 MiB, or another read/signing failure. A corrupt manifest is invalid metadata, not proof that the object is absent.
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
