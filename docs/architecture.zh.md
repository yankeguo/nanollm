# 架构与请求处理

[English](architecture.md) · [返回 README](../README.zh.md)

## 客户端协议、认证与故障转移

### 路由

所有 LLM 路由都保留供应商官方 URL 形状，并把供应商 host 作为第一个路径段；不提供无前缀兼容路由。

| 方法与路径 | 所需协议关联 |
|---|---|
| `GET /api.openai.com/v1/models`、`GET /api.openai.com/v1/models/{model}` | 配置模型查询 |
| `POST /api.openai.com/v1/chat/completions` | `openai_completions` |
| `POST /api.openai.com/v1/completions` | `openai_completions` |
| `POST /api.openai.com/v1/embeddings` | `openai_embeddings` |
| `POST /api.openai.com/v1/responses` | `openai_responses` |
| `POST /api.anthropic.com/v1/messages` | `anthropic_messages` |
| `POST /dashscope.aliyuncs.com/api/v1/services/embeddings/multimodal-embedding/multimodal-embedding` | `bailian_multimodal_embedding` |
| `POST /ollama.com/api/chat` | `ollama_chat` |
| `POST /api.typesafe.ai/v1/systemone` | `typesafe_systemone` |

没有匹配协议关联时返回 404，不做跨协议转换。

### 认证与请求改写

LLM 客户端可使用以下任一方式携带 `api_keys[].value`：

- `Authorization: Bearer <value>`；
- `X-Api-Key: <value>`；
- `Api-Key: <value>`。

缺失或错误返回 401。客户端认证头不会转发给上游；客户端 `Cookie` 会被移除，上游 `Set-Cookie` 也不会返回给客户端。


nanollm 只改写顶层 `model`，并在 OpenAI Chat Completions / Completions 流式请求中按需补充 `stream_options.include_usage`。其他 JSON 字段按原始 JSON 值复制。Responses、Anthropic、Embeddings、Ollama 和 System One 不会被注入该字段。

请求体可带一层 `Content-Encoding: gzip` / `x-gzip` / `zstd`；解码后改写模型，再以未压缩形式转发。编码或解码后的 64 MiB 上限均适用：超限 413，不支持或多层编码 415，压缩数据损坏 400。

SSE 空闲期间会注入注释 keepalive，并移除该响应的 `Content-Length`；NDJSON 没有注释语法，因此不注入 keepalive，也不改变其 `Content-Length`。keepalive 不进入归档 transcript。`.txt` 归档保留上游原始流字节，不做 delta 合并或 JSON 字符串编码，客户端仍收到原始流。

### 故障转移边界

仅在以下情况尝试下一个供应商：

- TCP 拨号、DNS、TLS 或其他得到可用响应前的传输失败；
- 上游 HTTP 502、503、504。

以下情况不切换：429、其他 4xx、普通 500、已连接上游后的超时、客户端取消、客户端响应已经开始后的任何错误。这样可避免无意义地破坏前缀/prompt cache。
