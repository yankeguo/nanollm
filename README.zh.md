# nanollm 中文文档

[English README](README.md)

nanollm 是一个小型 OpenAI / Anthropic 兼容 LLM 反向代理。它把一个对外模型名映射到有序上游供应商，不在不同 API 协议之间转换请求体。

## 功能

- 支持 OpenAI Chat Completions、Completions、Embeddings、Responses，Anthropic Messages，百炼多模态 Embedding，Ollama Chat 和 TypeSafe System One
- 路由以供应商 host 为前缀，供应商关联按协议匹配；不做跨协议请求体转换
- 仅在传输失败或 HTTP `502`/`503`/`504` 时故障转移，保留 prompt cache
- SSE 与 Ollama NDJSON 逐字节透传，SSE 空闲时发送注释 keepalive
- YAML 配置与入站 API Key 认证，客户端凭据不会转发给上游
- MySQL slim 调用索引，可选 S3 兼容 request/response 归档和内容寻址附件
- Preact 管理端提供 Usage 图表、Calls 筛选和按需详情查看
- SIGINT/SIGTERM 优雅关闭会无限期等待在途请求；第二次信号可终止进程

## 快速启动

前提：一个可访问的 MySQL 8.x 数据库。源码构建和密码生成器需要 Go 1.27.4+。

从 stdin 生成管理密码哈希，避免密码进入 shell history：

```bash
read -rs PASSWORD && printf '%s\n' "$PASSWORD" | go run ./scripts/gen-admin-password
```

### 配置

把下面的最小仅索引配置保存为 `config.yaml`，替换所有 `REPLACE_ME` 和示例密码哈希：

```yaml
mysql:
  dsn: nanollm:REPLACE_ME@tcp(127.0.0.1:3306)/nanollm
admin:
  username: admin
  # 示例哈希对应密码 REPLACE_ME；请用上面的命令生成自己的哈希。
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

`config.yaml` 含密钥且已被 gitignore。全部字段、S3 设置、环境变量覆盖、校验规则和更多供应商示例见[配置文档](docs/configuration.zh.md)。

运行容器：

```bash
docker run --rm -p 8080:8080 -v "$PWD/config.yaml:/config.yaml:ro" ghcr.io/yankeguo/nanollm:latest
```

也可以在完成前端构建后从源码运行：

```bash
go run . -config config.yaml -listen :8080
```

启动后：

- 将 OpenAI 客户端指向 `http://127.0.0.1:8080/api.openai.com/v1`，使用 `Authorization: Bearer sk-REPLACE_ME` 和 `"model": "gpt-4o"`。
- 打开 `http://127.0.0.1:8080/` 进入管理端，会跳转到 `/usage`。
- 使用无需认证的 `GET /healthz` 做健康检查。

全部客户端 endpoint 见[架构与请求处理](docs/architecture.zh.md)；浏览器侧 S3 URL 与 CORS 见[部署文档](docs/deployment.zh.md)。

## 文档

保留的英文兼容入口：[完整通用 YAML 字段表](README.md#config)与[发布凭据细节](README.md#release-credentials)；完整内容已移入下表对应文档。

| 主题 | English | 中文 |
|---|---|---|
| 架构、协议、故障转移和流式处理 | [Architecture](docs/architecture.md) | [架构与请求处理](docs/architecture.zh.md) |
| YAML 字段、启动参数、环境变量和优先级 | [Configuration](docs/configuration.md) | [配置](docs/configuration.zh.md) |
| MySQL 索引、S3 对象、归档和降级 | [Storage](docs/storage.md) | [存储](docs/storage.zh.md) |
| 管理端认证、分页、渲染和正文投递 | [Administration](docs/admin.md) | [管理端](docs/admin.zh.md) |
| Docker 部署、公开 URL、CORS 和保留策略 | [Deployment](docs/deployment.md) | [部署](docs/deployment.zh.md) |
| 运维现象与诊断 | [Troubleshooting](docs/troubleshooting.md) | [排障](docs/troubleshooting.zh.md) |
| 构建、测试、前端工具和代码结构 | [Development](docs/development.md) | [开发](docs/development.zh.md) |
| 镜像仓库、semver tag、CI 和凭据 | [Release](docs/release.md) | [发布](docs/release.zh.md) |

### 发布凭据

发布凭据与 tag 发布流程见[发布文档](docs/release.zh.md#发布凭据)；英文对应标题保留原 README 兼容锚点。

## 相关链接

- [完整配置示例](config.example.yaml)
- [贡献者与 agent 指南](AGENTS.md)
- [发布工作流](.github/workflows/release.yml)

## License

MIT, GUO YANKE
