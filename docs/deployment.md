# Deployment

[中文](deployment.zh.md) · [Back to README](../README.md)

For container image registries and tag publishing, see the [release guide](release.md).

## Public URL selection and browser access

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

## Browser CORS for direct detail bodies

Default direct body delivery requires **both** a browser-reachable selected public endpoint/base and a CORS rule that allows the admin origin. A reachable presigned/public URL without CORS still cannot be read by the Preact detail page; CORS does not replace object ACLs, signing, TLS, or network access. Configure CORS on the endpoint that the browser actually calls—for a CDN/custom base that may be the CDN rather than the origin bucket.

Replace `https://admin.example.com` in every example with the admin UI's actual origin, including scheme and any non-default port, with no path. **Only `GET` is required** for the detail page's simple body fetch; `HEAD` and `ExposeHeaders` such as `Content-Length`, `Content-Range`, and `ETag` are optional conveniences for external tooling, not requirements of the Preact UI. The examples retain those optional entries for tooling compatibility. `AllowedHeaders` may be `*` as shown or narrowed to the headers the deployment requires.

### Tencent COS XML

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

### Aliyun OSS XML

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

### MinIO / S3 XML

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

### Cloudflare R2 JSON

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

If neither the provider nor the browser-facing CDN can supply the required CORS response, use the opt-in [streaming detail proxy](admin.md#admin-on-demand-reads-and-body-delivery); do not treat proxy enablement as a substitute for public endpoint configuration in the default mode.

## Production environment checklist

The following generic example uses placeholders only. MySQL, admin, incoming API keys, and upstream credentials remain in the mounted YAML file. The MySQL account needs connection/read/write privileges plus the `llm_call_index` **AutoMigrate/ALTER privileges**; an existing-table type/precision change is not zero-downtime (see the [upgrade and legacy-table boundary](storage.md#upgrade-and-legacy-table-boundary)). Create the bucket in advance and grant the runtime credentials **PutObject, GetObject, and HeadObject** on the configured prefix. The server must reach `S3_ENDPOINT`, while an admin browser must reach the selected public endpoint/base; direct bodies additionally require its CORS response. Lifecycle administration is a separate permission from runtime Put/Get/Head.

```bash
# Default in the official Docker image (ENV NANOLLM_CONFIG=/config.yaml)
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

## Typical deployment 1: local MinIO with one endpoint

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

## Typical deployment 2: Tencent COS internal access plus public signing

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

Replace both endpoints and the bucket with actual values. The public endpoint may differ in scheme, host, port, and path, but it must be browser-reachable, accept SigV4 for the exact public host/path and configured bucket-addressing mode, and return COS CORS headers for the admin origin on direct body GET requests. nanollm signs through this public client directly; it does not sign the internal URL and rewrite it. The internal-only endpoint does not need browser CORS because browsers use the public one.

## Typical deployment 3: Cloudflare R2 or Tencent CDN with an exact public base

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

## Aliyun OSS example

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

## Retention and bucket lifecycle

**nanollm has no application TTL or prune loop.** Expiration is executed by the object-storage provider's bucket lifecycle engine. It does not delete `llm_call_index` rows; after object expiration, indexes remain and detail reads become 404 `s3_missing`.

The following **30-day values are examples only**, not defaults or recommendations. Replace `nanollm/calls/` and `nanollm/files/` with the actual configured prefix. With an empty prefix, use `calls/` and `files/`. Test rules in a non-production bucket first.

> [!WARNING]
> `files/{sha256}` objects are shared by content hash and have no reference count. A file first uploaded for an old call may still be referenced by a newer call, and reuse does not refresh the object's creation time. Independent time-based deletion of `files/` can therefore break a newer call even when its `calls/` objects remain. Choose a longer attachment retention window or accept incomplete archives. Versioned buckets also need explicit noncurrent-version expiration and delete-marker cleanup; expiring only current versions can leave old versions and storage costs intact.

### Tencent COS XML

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

### Aliyun OSS XML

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

### MinIO `mc ilm rule add`

Official documentation: [automatic object expiration](https://docs.min.io/aistor/administration/object-lifecycle-management/create-lifecycle-management-expiration-rule/) and [`mc ilm rule add`](https://docs.min.io/aistor/reference/cli/mc-ilm-rule/mc-ilm-rule-add/).

```bash
# Configure the alias separately with REPLACE_ME credentials, then:
mc ilm rule add myminio/nanollm --prefix "nanollm/calls/" --expire-days 30
mc ilm rule add myminio/nanollm --prefix "nanollm/files/" --expire-days 30
```

On versioned MinIO buckets, also review `--noncurrent-expire-days` and `--expire-delete-marker` in the official command reference. Lifecycle configuration requires the provider's lifecycle permissions; runtime Put/Get credentials alone may not be sufficient.
