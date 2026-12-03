# nanollm

[中文 README](README.zh.md)

A small OpenAI- and Anthropic-compatible LLM reverse proxy. Map one client-facing model name to ordered upstream providers without converting between API protocols.

## Features

- OpenAI Chat Completions, Completions, Embeddings, and Responses; Anthropic Messages; Bailian multimodal embeddings; Ollama Chat; and TypeSafe System One
- Vendor-host-prefixed routes and protocol-specific provider associations; no cross-protocol body conversion
- Cache-preserving failover only on transport failure or HTTP `502`/`503`/`504`
- Byte-for-byte SSE and Ollama NDJSON streaming, with SSE keepalive comments
- YAML configuration and incoming API-key authentication without forwarding client credentials upstream
- Slim MySQL call indexes, with optional S3-compatible request/response archives and content-addressed attachments
- Preact admin UI for usage charts, call filtering, and on-demand detail viewing
- Graceful SIGINT/SIGTERM shutdown that waits indefinitely for in-flight requests; a second signal terminates

## Quick start

Prerequisites: a reachable MySQL 8.x database. Source builds and the password generator require Go 1.27.4+.

Generate an admin password hash without putting the password in shell history:

```bash
read -rs PASSWORD && printf '%s\n' "$PASSWORD" | go run ./scripts/gen-admin-password
```

### Config

Save this minimal index-only configuration as `config.yaml`, replacing every `REPLACE_ME` value and the example password hash:

```yaml
mysql:
  dsn: nanollm:REPLACE_ME@tcp(127.0.0.1:3306)/nanollm
admin:
  username: admin
  # Example hash for REPLACE_ME; generate your own with the command above.
  password_scrypt: $scrypt$ln=15,r=8,p=1$p4ZkkEnbaLrg9W2WeG9V0w$L3AGlLF/mmjVa/qp0WoAh9e8mXHkvOYAaOnkcRTYOMM
  secret_key: REPLACE_ME
api_keys:
  - name: default
    value: sk-REPLACE_ME
providers:
  - name: openai
    headers:
      Authorization: Bearer sk-REPLACE_ME
    openai_completions:
      url: https://api.openai.com/v1/chat/completions
models:
  - name: gpt-4o
    providers:
      - name: openai
        model: gpt-4o
        protocols: [openai_completions]
```

`config.yaml` contains secrets and is git-ignored. See the [configuration guide](docs/configuration.md) for all fields, S3 settings, environment overrides, validation rules, and more provider examples.

Run the container:

```bash
docker run --rm -p 8080:8080 -v "$PWD/config.yaml:/config.yaml:ro" ghcr.io/yankeguo/nanollm:latest
```

Or run from source after building the frontend:

```bash
go run . -config config.yaml -listen :8080
```

Then:

- Point OpenAI clients at `http://127.0.0.1:8080/api.openai.com/v1` using `Authorization: Bearer sk-REPLACE_ME` and `"model": "gpt-4o"`.
- Open `http://127.0.0.1:8080/` for the admin UI; it redirects to `/usage`.
- Use `GET /healthz` for an unauthenticated health check.

See [Architecture](docs/architecture.md) for all client endpoints and [Deployment](docs/deployment.md) for browser-facing S3 URLs and CORS.

## Documentation

| Topic | English | 中文 |
|---|---|---|
| Architecture, protocols, failover, and streaming | [Architecture](docs/architecture.md) | [架构与请求处理](docs/architecture.zh.md) |
| YAML fields, flags, environment variables, and precedence | [Configuration](docs/configuration.md) | [配置](docs/configuration.zh.md) |
| MySQL index, S3 objects, archiving, and degradation | [Storage](docs/storage.md) | [存储](docs/storage.zh.md) |
| Admin authentication, pagination, rendering, and body delivery | [Administration](docs/admin.md) | [管理端](docs/admin.zh.md) |
| Docker deployment, public URLs, CORS, and retention | [Deployment](docs/deployment.md) | [部署](docs/deployment.zh.md) |
| Operational symptoms and diagnostics | [Troubleshooting](docs/troubleshooting.md) | [排障](docs/troubleshooting.zh.md) |
| Builds, tests, frontend tooling, and code layout | [Development](docs/development.md) | [开发](docs/development.zh.md) |
| Image registries, semver tags, CI, and credentials | [Release](docs/release.md) | [发布](docs/release.zh.md) |

### Release credentials

Release credentials and the tag-publishing workflow are documented in the [release guide](docs/release.md#release-credentials); this heading preserves the former README anchor.

## Related links

- [Complete example configuration](config.example.yaml)
- [Contributor and agent guide](AGENTS.md)
- [Release workflow](.github/workflows/release.yml)

## License

MIT, GUO YANKE
