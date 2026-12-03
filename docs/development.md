# Development

[中文](development.zh.md) · [Back to README](../README.md)

## Development and tests

```bash
(cd web && bun install --frozen-lockfile && bun run typecheck && bun test && bun run build)
go test -race ./...
gofmt -w .
```

Go 1.27.4+. The admin UI assets live in `web/` (bun + Preact/TypeScript; `web/dist` is git-ignored and embedded at build time), so run the frontend build before `go build` — the Dockerfile does it in an `oven/bun` stage. `bun test` runs the frontend component, partial-navigation, direct-body retry, and formatting tests with happy-dom. `config.yaml` holds secrets and is gitignored.

Ordinary Go unit tests need no external MySQL or object store. `NANOLLM_TEST_MYSQL_DSN` opts into the MySQL usage-series and distinct-plan tests (`TestUsageSeriesMetricAveragesMySQL`, `TestAdminDistinctPlanMySQL`) and must point to a **disposable MySQL 8.x** database because those tests truncate `llm_call_index`.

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

## Code structure

| Path | Responsibility |
|---|---|
| `main.go`, `server.go`, `config.go`, `auth.go` | Startup, graceful shutdown, HTTP mux, YAML validation, and incoming API keys |
| `proxy.go`, `failover.go`, `rewrite.go`, `usage.go`, `spool.go` | Ordered upstream attempts, raw request/response forwarding, usage inspection, and large-response spooling |
| `db.go`, `s3.go`, `s3_config.go`, `files.go` | Slim MySQL index, object storage, environment overrides, and content-addressed attachments |
| `admin*.go`, `admin_tmpl.go`, `web_static.go` | Cookie-authenticated admin pages, JSON/HTML page data, detail reads, and embedded static assets |
| `scripts/` | Operator CLIs: `gen-admin-password` (scrypt hash tool) and `decode-detail-text` (S3 detail text inspector/repairer) |
| `web/` | bun + Preact/TypeScript admin UI and its esbuild/PostCSS/Tailwind build |
