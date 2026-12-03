# 架构与请求处理

[English](architecture.md) · [返回 README](../README.zh.md)

## 客户端协议、认证与故障转移

### 路由与健康检查

所有 LLM 路由都保留供应商官方 URL 形状，并把供应商 host 作为第一个路径段（例如隔离 OpenAI 与 Anthropic 的同名路径）；不提供无前缀兼容路由。

> [!WARNING]
> **刻意不做跨协议转换：** nanollm 永远不会在 Chat Completions、Responses、Anthropic Messages、Ollama Chat 与 System One 之间改写请求体结构，以保证最大字段兼容性与转发性能。没有匹配协议关联时直接返回 `404`。

| 方法与路径 | 认证 | 所需协议关联 / 说明 |
|---|---|---|
| `GET /healthz` | 否 | 健康检查，返回 `OK` |
| `GET /api.openai.com/v1/models`、`GET /api.openai.com/v1/models/{model}` | 是 | 配置模型查询（model ID 可包含 `/`） |
| `POST /api.openai.com/v1/chat/completions` | 是 | `openai_completions` |
| `POST /api.openai.com/v1/completions` | 是 | `openai_completions` |
| `POST /api.openai.com/v1/embeddings` | 是 | `openai_embeddings` |
| `POST /api.openai.com/v1/responses` | 是 | `openai_responses` |
| `POST /api.anthropic.com/v1/messages` | 是 | `anthropic_messages` |
| `POST /dashscope.aliyuncs.com/api/v1/services/embeddings/multimodal-embedding/multimodal-embedding` | 是 | `bailian_multimodal_embedding` |
| `POST /ollama.com/api/chat` | 是 | `ollama_chat` |
| `POST /api.typesafe.ai/v1/systemone` | 是 | `typesafe_systemone`（如 Fireworks、阿里云百炼决策模型等兼容接口；图片需使用 base64 JSON，不支持 `multipart/form-data`） |

### 认证、错误格式与请求改写

LLM 客户端可使用以下任一方式携带 `api_keys[].value`：

- `Authorization: Bearer <value>`（`Bearer` 大小写不敏感）；
- `X-Api-Key: <value>`；
- `Api-Key: <value>`。

缺失或错误返回 `401`。客户端认证头、`Cookie` 与 `Accept-Encoding` 都会在转发上游前移除（确保上游返回未压缩响应以便解析 usage/流），上游 `Set-Cookie` 也不会返回给客户端。

代理自身生成的错误体匹配各协议形状：OpenAI 路由（以及百炼路由的 401 鉴权错误）使用 `{"error":{"type":"invalid_request_error","message":"invalid api key"}}`；Anthropic 使用 `{"type":"error","error":{"type":...,"message":...}}`；百炼鉴权后的代理错误使用 `{"code":...,"message":...}`；Ollama 使用 `{"error":"..."}`；System One 鉴权失败使用 `{"detail":{"error_type":"authentication_error","message":"..."}}`，其余错误使用 `{"detail":"..."}`。

nanollm 只改写顶层 `model`，并在 OpenAI Chat Completions / Completions 流式请求中按需补充 `stream_options.include_usage`。其他 JSON 字段按原始 JSON 值复制。Responses、Anthropic、Embeddings、Ollama 和 System One 不会被注入该字段。

请求体可带一层 `Content-Encoding: gzip` / `x-gzip` / `zstd`；解码后改写模型，再以未压缩形式转发（移除 `Content-Encoding`）。编码或解码后的 **64 MiB** 上限均适用：超限 `413`，不支持或多层编码 `415`，压缩数据损坏 `400`。

`Content-Type` 含 `text/event-stream`，或 `stream: true` 且 `Content-Type` 不含 `json` 时按 SSE 处理（`stream: true` 下的 JSON 错误响应保持 JSON）。对于未压缩的上游 SSE 响应，空闲每 **15 秒** 会注入 `:\n\n` 注释 keepalive，并移除 `Content-Length`；NDJSON（`application/x-ndjson`，Ollama 默认流格式）没有注释语法，因此不注入 keepalive，也不改变其 `Content-Length`。keepalive 不进入归档 transcript。`.txt` 归档保留上游原始流字节，不做 delta 合并或 JSON 字符串编码，客户端仍收到原始流。实测的 `ttfb_ms` 和 `first_token_ms` 最小钳位到 `1` ms（`0` 表示未测量）。

### 故障转移边界

仅在以下情况尝试下一个供应商：

- TCP 拨号、DNS、TLS 或其他得到可用响应前的传输失败；
- 上游 HTTP 502、503、504。

以下情况不切换：429、其他 4xx、普通 500、已连接上游后的超时、客户端取消、客户端响应已经开始后的任何错误。这样可避免无意义地破坏前缀/prompt cache。
