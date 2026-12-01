# nanollm 中文运维文档

[English README](README.md)

nanollm 是一个 OpenAI / Anthropic 兼容的 LLM 反向代理。客户端使用一个对外模型名，nanollm 按配置顺序尝试该模型关联的上游供应商。不同协议之间不做请求体转换；只有关联中声明了当前协议的供应商才会参与请求。

本文面向部署和运维人员，重点说明 MySQL slim 索引、S3 详情归档、升级边界、对象生命周期以及故障行为。项目代码是实现事实来源；完整配置示例见 `config.example.yaml`。英文版另含[完整通用 YAML 字段表](README.md#config)与[发布凭据细节](README.md#release-credentials)，本文第 4/11 节给出对应中文要点；两版通过页首链接互相跳转。

## 1. 功能与运行前提

- 使用 Go 标准库 `net/http`，支持 OpenAI Chat Completions、Completions、Embeddings、Responses，Anthropic Messages，阿里云百炼多模态 Embedding，Ollama Chat 和 TypeSafe System One。
- 每个模型可配置多个供应商，仅在拨号、DNS、TLS 等传输失败或上游返回 HTTP 502/503/504 时故障转移。
- SSE 和 Ollama NDJSON 原样透传；日志解析、归档提取不会改变发给 LLM 客户端的上游响应字节。
- MySQL **必须可用**。每次上游尝试写入 slim `llm_call_index`，Usage 和 Calls 均只查询该表。
- S3 兼容对象存储是**可选的详情存储**。配置后保存 request/response、manifest 和附件；完全不配置时进入仅索引降级模式，代理服务仍可用。
- 管理端使用 Cookie 登录，不使用 LLM API Key；Go 只输出 `app.html` 骨架、空 `#app` 与初始 JSON，Preact 按页面进行 CSR 客户端渲染，筛选时局部获取 JSON，不整页刷新。

运行要求：

- Go 1.27.4+（源码运行或构建时）；
- MySQL 8.x，数据库账号需要连接、读写以及 `llm_call_index` 的 AutoMigrate 权限；
- 如需详情归档，准备一个 S3 兼容 bucket 及具有 Put/Get/Head 权限的凭据；默认正文直连模式还要求浏览器可达 public endpoint，并为管理端 origin 配置 CORS；
- 如从源码构建管理端，先完成 `web/` 下的 bun/TypeScript 前端构建；官方 Dockerfile 已包含该步骤。

## 2. 快速启动

```bash
cp config.example.yaml config.yaml
# 从 stdin 生成 admin.password_scrypt，密码不进入 shell history：
read -rs PASSWORD && printf '%s\n' "$PASSWORD" | go run ./scripts/gen-admin-password
# 修改 mysql.dsn、admin.password_scrypt、admin.secret_key、api_keys、providers、models。
# 如需 request/response 和附件归档，再启用 s3。
go run . -config config.yaml -listen :8080
```

Docker：

```bash
docker run --rm -p 8080:8080 \
  -v "$PWD/config.yaml:/config.yaml:ro" \
  ghcr.io/yankeguo/nanollm:latest
```

容器镜像内默认 `NANOLLM_CONFIG=/config.yaml`。

启动后：

- 健康检查：`GET http://127.0.0.1:8080/healthz`，返回 `OK`，无需认证；
- 管理端：`http://127.0.0.1:8080/`，302 到 `/usage`；
- OpenAI 客户端基础地址：`http://127.0.0.1:8080/api.openai.com/v1`；
- Anthropic 客户端基础地址：`http://127.0.0.1:8080/api.anthropic.com`。

`config.yaml` 含密钥且已被 gitignore，不要提交。

## 3. 启动参数与基础环境变量

| 启动参数 | 环境变量 | 默认值 | 说明 |
|---|---|---|---|
| `-config` | `NANOLLM_CONFIG` | `config.yaml` | YAML 配置路径 |
| `-listen` | `NANOLLM_LISTEN` | `:8080` | HTTP 监听地址 |

收到 SIGINT/SIGTERM 后，服务停止接收新连接，并无超时上限地等待进行中的请求和长流结束；第二次信号可直接终止进程。

## 4. YAML 配置

下面是与存储相关的完整骨架以及最小供应商示例。更多供应商写法见 `config.example.yaml`。

```yaml
mysql:
  dsn: nanollm:REPLACE_ME@tcp(127.0.0.1:3306)/nanollm

# 可选。完全不配置 s3 时仅写 slim 索引；一旦启用，必填项缺失会启动失败。
s3:
  # 服务端访问对象存储的 endpoint，可为内网地址；留空则走 AWS 默认 endpoint。
  endpoint: http://minio.internal.example.com:9000
  # 未设置 public_base_url 时，管理端浏览器使用的独立 S3 **服务** endpoint；
  # 省略时继承 endpoint。该值**不含 bucket**：virtual-host 模式下 nanollm 只前置一次
  # `<bucket>.`；腾讯云 COS 应填 https://cos.<region>.myqcloud.com，
  # 而不是 https://<bucket>.cos.<region>...。若 host 已以 `<bucket>.` 开头，
  # 除非 use_path_style=true，否则启动直接失败。
  public_endpoint: https://s3.example.com
  # 可选精确 URL 前缀：<base>/<objectKey>，不会自动添加 bucket 段。
  # 若 bucket 属于公开 host，必须写进该前缀，例如
  # https://<bucket>.cos.<region>.myqcloud.com。
  # 优先级高于 public_endpoint；公开 CDN 应配合 public_read=true。
  # public_base_url: https://cdn.example.com/archive
  bucket: nanollm
  region: us-east-1
  access_key_id: REPLACE_ME
  secret_access_key: REPLACE_ME
  use_path_style: true
  # false：默认生成 7 天 presign URL；true：使用公开直链，需另行配置公开读策略。
  public_read: false
  # 可选正文流式代理回退，默认 false：浏览器直接读取 public/presign URL。
  # 仅在无法配置浏览器 CORS 时设 true；正文会再次经过 nanollm。
  detail_proxy: false
  presign_ttl: 168h
  # 未压缩 JSON 达到该字节数时 gzip；默认 1 MiB，0 禁用。
  gzip_threshold: 1048576
  # 所有对象 key 的前缀；可为空。
  prefix: nanollm

admin:
  username: admin
  # 仅为示例：占位密码 REPLACE_ME 的哈希。
  password_scrypt: $scrypt$ln=15,r=8,p=1$p4ZkkEnbaLrg9W2WeG9V0w$L3AGlLF/mmjVa/qp0WoAh9e8mXHkvOYAaOnkcRTYOMM
  # 生产环境建议配置，保证重启及多副本间会话有效。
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
    openai_responses:
      url: https://api.openai.com/v1/responses
    openai_embeddings:
      url: https://api.openai.com/v1/embeddings
  - name: anthropic
    headers:
      x-api-key: REPLACE_ME
      anthropic-version: "2023-06-01"
    anthropic_messages:
      url: https://api.anthropic.com/v1/messages

models:
  - name: gpt-4o
    providers:
      - name: openai
        model: gpt-4o
        protocols: [openai_completions, openai_responses]
  - name: claude
    providers:
      - name: anthropic
        model: claude-sonnet-4-5
        protocols: [anthropic_messages]
```

### 4.1 基础配置约束

- `mysql.dsn`、`admin.username`、`admin.password_scrypt` 必填；至少配置一个 API Key、一个供应商、一个模型。
- MySQL DSN 会强制使用 `charset=utf8mb4`、`parseTime=true`、`loc=UTC`、`time_zone='UTC'`；数据库时间统一为 UTC。
- API Key 的 name 和 value 分别唯一；供应商 name 全局唯一；模型 name 唯一；模型内供应商关联 name 唯一。
- 每个供应商至少定义一个协议块。协议块的 `url` 是完整上游 URL，不是 base URL；上游认证放入 `headers`。
- `models[].providers` 的顺序就是故障转移顺序；每项的 `protocols` 必须是非空子集，且只能引用该供应商已经定义的协议块。
- `providers[].model` 是供应商默认上游模型；关联的 `model` 可覆盖它；协议块内的 `model` 优先级更高。二者均为空时保留客户端模型名。
- `public_base_url`、`public_endpoint`、`endpoint` 必须是完整的 HTTP/HTTPS URL，不能内嵌用户名密码，也不能带 query 或 fragment。
- `presign_ttl` 必须符合 SigV4 的 **1 秒至 168 小时（7 天），含边界**，可写 Go duration（如 `2h`、`168h`）或天数（如 `7d`）；默认 `168h`。
- `gzip_threshold` 必须是非负整数，默认 `1048576`；`prefix` 必须是干净的相对 key 前缀，不能含父目录跳转。

### 4.2 管理密码哈希

配置只保存 `admin.password_scrypt`，不再保存或比较明文管理密码。从 stdin 生成哈希，避免密码进入 shell history：

```bash
read -rs PASSWORD && printf '%s\n' "$PASSWORD" | go run ./scripts/gen-admin-password
# 也可使用管道，但密码可能被 shell history 记录：
echo 'my-password' | go run ./scripts/gen-admin-password
# 运维自检：匹配退出码为 0，不匹配或输入非法为 1。
echo 'my-password' | go run ./scripts/gen-admin-password -verify '$scrypt$ln=15,r=8,p=1$<salt>$<hash>'
```

格式为 `$scrypt$ln=15,r=8,p=1$<salt-base64>$<hash-base64>`，使用无 padding 的标准 base64、16 字节随机 salt 和 32 字节派生 key。空密码和超过 1024 字节的密码会被拒绝。解析严格检查格式，并在派生前拒绝 `ln > 20`、`r > 32`、`p > 16`。旧 `admin.password` 键即使为空也会触发启动失败，错误中包含迁移命令。

默认 `N=2^15`（`ln=15`）、`r=8`、`p=1`，单次派生约需 32 MiB。OWASP 对新密码存储推荐更强的 `N=2^17`；这里针对单管理员登录端点选择较低的内存/CPU 开销作为平衡。独立的全局 scrypt 槽把每个 Server 的密码校验串行化为最多一次派生。校验后，失败响应沿用 1 秒全局失败槽并立即限流额外失败；成功登录仍可在失败响应等待期间完成。

登录成功后签发 HS256 JWT，写入原有 HttpOnly、SameSite=Lax、12 小时 Cookie。claims 为 `sub`、`iat`、`exp`；校验要求 `alg` 严格等于 `HS256`、HMAC 常量时间比较通过、`sub` 匹配且 `exp` 未过期。各段使用无 padding 的 base64url。`iat` 在校验时可选，但不得比当前时间晚超过 1 分钟。

`admin.secret_key` 是独立于密码哈希的 JWT 签名密钥，**生产环境建议配置至少 32 字节的稳定随机 secret**。为空时，nanollm 启动时在内存生成随机 32 字节 key，只记录生成事件而不打印 key；重启后旧会话失效，不同副本也无法互认 Cookie。轮换 `secret_key` 会使所有既有管理会话失效；仅修改密码哈希不会撤销已经签发的 JWT。前端登录表单和会话流程不变。

### 4.3 S3 字段表

| 字段 | 是否必填 | 说明 |
|---|---|---|
| `s3.bucket` | 启用 S3 时必填 | bucket 名 |
| `s3.region` | 启用 S3 时必填 | 签名 region；MinIO 也必须提供 |
| `s3.access_key_id` | 启用 S3 时必填 | 静态访问凭据 ID |
| `s3.secret_access_key` | 启用 S3 时必填 | 静态访问凭据 secret |
| `s3.endpoint` | 否 | 服务端 Put/Get/Head 使用的 endpoint；空值走 AWS 默认 |
| `s3.public_endpoint` | 否 | 未设置 `public_base_url` 时，浏览器直链及独立 presign 客户端使用的完整 S3 **服务** endpoint，**不含 bucket**；默认继承 `endpoint`。virtual-host 模式下由 nanollm 前置一次 `<bucket>.`；若 host 已以 `<bucket>.` 开头，除非 `use_path_style=true`，否则启动报错 |
| `s3.public_base_url` | 否 | 精确 `<base>/<objectKey>` URL 前缀；objectKey 包含 `s3.prefix`，不自动添加 bucket；**bucket 属于公开 host 时必须写进该前缀**（如 `https://<bucket>.cos.<region>.myqcloud.com`）；优先于 `public_endpoint` |
| `s3.use_path_style` | 否 | 是否 path-style；MinIO 通常设 `true`，默认 `false` |
| `s3.public_read` | 否 | `true` 不签名公开直链（公开 CDN 或公开读对象策略）；`false` presign，默认 `false`；同时用于附件和默认正文直链 |
| `s3.detail_proxy` | 否 | 默认 `false`，浏览器直连 request/response URL；`true` 改用根路径 `GET /calls/{id}/request`、`/calls/{id}/response` 流式代理，仅用于无法配置 CORS 的环境 |
| `s3.presign_ttl` | 否 | presign GET 有效期；1 秒至 7 天（含边界），默认 7 天 |
| `s3.gzip_threshold` | 否 | JSON gzip 阈值；默认 1 MiB，0 禁用 |
| `s3.prefix` | 否 | 所有对象统一前缀；空值时直接从 `calls/`、`files/` 开始 |

## 5. 客户端协议、认证与故障转移

### 5.1 路由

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

### 5.2 认证与请求改写

LLM 客户端可使用以下任一方式携带 `api_keys[].value`：

- `Authorization: Bearer <value>`；
- `X-Api-Key: <value>`；
- `Api-Key: <value>`。

缺失或错误返回 401。客户端认证头不会转发给上游；客户端 `Cookie` 会被移除，上游 `Set-Cookie` 也不会返回给客户端。

登录失败限流是**每个 Server 一个全局失败槽（容量 1）**：错误凭据持槽并等待 1 秒后返回 401，持槽期间的额外错误登录立即返回 **429 `too many failed login attempts`**；成功登录不受限，失败路径最多只有一个睡眠 goroutine。该限流完全不读取 `RemoteAddr`、`X-Forwarded-For` 或其他客户端 IP 头，不信任可伪造的 XFF。

管理端会话缺失或过期时，普通 HTML 导航 302 到 `/login`，`Accept: application/json` 请求则返回 **401 JSON**，前端会跳转登录页，不会把登录 HTML 当 JSON 或正文。`POST /logout` 需要有效会话并校验浏览器来源：请求带 `Origin` 时，其 host 与 scheme 必须精确匹配请求 Host 与预期协议（TLS，或可信的 `X-Forwarded-Proto: https`），且该校验是决定性的——`Sec-Fetch-Site: same-site` 不能否决已通过校验的 `Origin`；`Origin` 缺失时（老浏览器、非浏览器客户端）才回退到 `Sec-Fetch-Site` 严格白名单，只接受 `same-origin`、`none` 或缺失该头，因此无 `Origin` 的 `same-site`/`cross-site` 请求仍被拒绝。只有已认证管理端响应才把选用的 S3 public origin 加入 CSP 的 `img-src`、`media-src`、`connect-src`；`/login` 和未登录跳转不暴露该 origin。包含分号、逗号、空白、引号或反斜杠的 origin 会被拒绝，不会插值进 CSP。

HTTPS 部署中，仅当请求使用 TLS，或 `X-Forwarded-Proto` 是单值 `https`（**大小写不敏感**），且请求 Host 不是 `localhost`、`.localhost` 子域或 loopback IP 时，nanollm 才设置 **`Strict-Transport-Security: max-age=31536000`**。明文 HTTP 与 localhost/loopback 不设置 HSTS，也不添加 `includeSubDomains` 或 `preload`。反向代理后只允许可信代理设置或覆盖 `X-Forwarded-Proto` 并透传原始请求 Host；这与 Secure Cookie 判定共享同一信任边界，不能把客户端任意提供的 XFP 直接转发给 nanollm。

nanollm 只改写顶层 `model`，并在 OpenAI Chat Completions / Completions 流式请求中按需补充 `stream_options.include_usage`。其他 JSON 字段按原始 JSON 值复制。Responses、Anthropic、Embeddings、Ollama 和 System One 不会被注入该字段。

请求体可带一层 `Content-Encoding: gzip` / `x-gzip` / `zstd`；解码后改写模型，再以未压缩形式转发。编码或解码后的 64 MiB 上限均适用：超限 413，不支持或多层编码 415，压缩数据损坏 400。

SSE 空闲期间会注入注释 keepalive，并移除该响应的 `Content-Length`；NDJSON 没有注释语法，因此不注入 keepalive，也不改变其 `Content-Length`。keepalive 不进入归档 transcript。`.txt` 归档保留上游原始流字节，不做 delta 合并或 JSON 字符串编码，客户端仍收到原始流。

### 5.3 故障转移边界

仅在以下情况尝试下一个供应商：

- TCP 拨号、DNS、TLS 或其他得到可用响应前的传输失败；
- 上游 HTTP 502、503、504。

以下情况不切换：429、其他 4xx、普通 500、已连接上游后的超时、客户端取消、客户端响应已经开始后的任何错误。这样可避免无意义地破坏前缀/prompt cache。

## 6. MySQL slim 索引与 S3 详情归档

### 6.1 `llm_call_index` 完整字段

每次上游尝试（成功、4xx/5xx、故障转移、拨号失败、改写错误、客户端取消）都写入一行 `llm_call_index`。该表是唯一 AutoMigrate 的调用表，不包含 request/response 或附件大字段。

| 列 | 含义 |
|---|---|
| `id` | `char(26)` ULID 主键 |
| `created_at` | UTC `datetime(3)`（毫秒精度），有索引 |
| `model` | 客户端模型名，有索引 |
| `provider` | 配置中的供应商名，有索引 |
| `provider_model` | 实际发给上游的模型名 |
| `api_key_name` | 入站 API Key 名称，有索引 |
| `input_tokens` | 输入 token，缺失时为 0 |
| `output_tokens` | 输出 token，缺失时为 0 |
| `cache_tokens` | 缓存 token，缺失时为 0 |
| `uncached_tokens` | 未缓存 token，缺失时为 0 |
| `response_mode` | 上游响应分类：`sse`、`ndjson`、`json`；无上游 HTTP 响应时为 `none` |
| `ttfb_ms` | 请求发出至首个上游响应体字节；没有响应体字节时为 0 |
| `first_token_ms` | 首个有效流式输出 token 的延迟；不可测量时为 0 |
| `output_speed` | 首 token 至协议完成标记之间的输出 token/s；不可测量时为 0 |
| `http_status` | 上游 HTTP 状态；没有收到上游 HTTP 响应时为 0，但本地 request rewrite 失败例外，记录 **400** 且 `response_mode=none` |
| `error` | 上游、传输、改写或复制错误；客户端取消为 `canceled`；不会被 S3 错误覆盖 |
| `s3_prefix` | 本次调用相对对象前缀 `calls/yyyy/mm/dd/ULID`；仅索引模式为空 |
| `s3_missing` | 任一 S3 详情写入步骤失败时置真；不参与上游 outcome 判定 |
| `request_bytes` | 提取附件前、待归档 request JSON 的原始字节数，不是 gzip 后对象大小 |
| `response_bytes` | 提取附件前的上游原始响应字节数，不是 gzip 后对象大小；可故障转移的 502/503/504 只计最多 **256 KiB** 的已读取/归档部分 |
| `file_count` | 本次调用**已提取的附件描述符数量**，不是所有 inline payload 的数量，也不证明对象上传或 manifest 已完成；跳过提取或未提取到描述符时为 0 |

Usage 和 Calls 的所有 SQL 查询都只读 `llm_call_index`。Usage outcome 仅由 `http_status` 和 `error` 得出，`s3_missing` 不会把成功上游调用改判为失败。

`output_speed` 只在 2xx、复制无错误、存在 usage/output token、存在首 token、无流内错误且首 token 到完成标记至少 10ms 时记录。完成标记为 OpenAI `[DONE]`、Anthropic `message_stop`、Responses `response.completed`、Ollama `"done":true`。没有完成标记的干净 EOF 仍是不完整流。10ms 是可测量性门槛，不是速度上限；刚高于门槛的缓冲/伪流式响应仍可能出现极端速度。Usage 的 TTFT 和速度均值只纳入 `sse`/`ndjson` 的非零样本，TTFT 还要求 `output_tokens > 0`。

### 6.2 升级前备份与旧表边界

> **部署前必须备份 MySQL，尤其是旧 `llm_calls`、`llm_files`、`llm_call_files`。当前版本不会把旧数据迁移到新表或 S3。**

当前实现的边界是：

1. 只对 `llm_call_index` 执行 AutoMigrate。
2. 旧 `llm_calls`、`llm_files`、`llm_call_files` **不 AutoMigrate、不读取、不迁移**。新管理端不会展示其中的历史 Usage、Calls、指标或详情。
3. 验证新版本且确认备份可用后，由用户自行 DROP 旧表。先停止所有旧实例；可参考顺序：`DROP TABLE llm_call_files; DROP TABLE llm_calls; DROP TABLE llm_files;`。
4. **回滚只能回滚镜像**，不能视为 schema/数据兼容回滚。旧代码不能读取新 `llm_call_index`，也不能读取 S3 详情，因此新版本产生的数据不会出现在旧管理端。需要用旧镜像检查时，必须保留旧表和备份。
5. 当前应用没有旧表迁移、历史指标回填或应用侧定期 prune；MySQL 索引和 S3 对象的保留策略由运维分别管理。

对**已存在的 `llm_call_index`**，`created_at datetime(3)` 与整数类型对齐需要 `ALTER TABLE`，修改 Go tag 本身不会回填或改写历史。AutoMigrate 可能在启动时执行这些 ALTER，但不保证零停机：具体取决于 MySQL 版本、表大小和原 schema，可能持有 metadata lock、重建/复制表、占用额外磁盘并阻塞写入。部署前必须备份，在受控维护窗口执行（或先手工执行等价 SQL），再用 `SHOW CREATE TABLE llm_call_index` 核对。既有秒级时间值会保留并显示 `.000` 毫秒；提高精度不会追溯消除旧数据在同一秒内的排序并列。

### 6.3 对象布局

假设 `s3.prefix: nanollm`，UTC 时间为 2026-11-30 的一次调用布局如下；若 prefix 为空，去掉开头的 `nanollm/`：

```text
nanollm/calls/2026/11/30/01J4ZQ7K6N4W8F3R2T5Y8M9P0A/request.txt
nanollm/calls/2026/11/30/01J4ZQ7K6N4W8F3R2T5Y8M9P0A/response.txt
nanollm/calls/2026/11/30/01J4ZQ7K6N4W8F3R2T5Y8M9P0A/meta.json
nanollm/calls/2026/11/30/01J4ZQ7K6N4W8F3R2T5Y8M9P0A/files/000-<sha256>-attachment-00.png
nanollm/files/<sha256>
```

通用格式：

```text
<prefix>/calls/yyyy/mm/dd/ULID/request.txt
<prefix>/calls/yyyy/mm/dd/ULID/response.txt
<prefix>/calls/yyyy/mm/dd/ULID/meta.json
<prefix>/calls/yyyy/mm/dd/ULID/files/{seq:03d}-{sha256}-{attachment-name}
<prefix>/files/{sha256}
```

对象语义：

- `request.txt` / `response.txt` 是 `text/plain; charset=utf-8` 的归档 transcript；空 body 不写对应对象。SSE/NDJSON 保留原始字节，不做 JSON 字符串编码或 delta 合并。历史 `request.json` / `response.json` 对象不再读取，对应详情面板显示友好的“不可用”提示；按用户决定不提供回填脚本。
- 调用级 `files/{seq}-{sha}-{name}` 是 **JSON 描述符，不是附件字节**。描述符包含 `sha256`、`mime_type`、`size`、`name`、`key`、`file_key`。
- **真实附件字节只在内容寻址的 `files/{sha256}` 保存一份**，跨调用按 SHA256 去重；调用级描述符引用它。系统不维护引用计数，也没有应用侧附件 GC。
- `meta.json` 包含 slim `call` 和 `files` 描述符数组，最后写入，作为调用级 manifest/commit mark。之前任一步失败都可能留下部分对象。详情读取始终以该 manifest 为完整性边界，而不是以提示性的 `s3_missing` 标志为准。
- data URL、Anthropic base64 source、OpenAI audio / `b64_json`、System One 图片资源等可在归档副本中提取为附件，归档 JSON 原位置变为 `<file:{sha256}>`。
- request/response 归档体大于 **16 MiB − 1 字节（16,777,215 字节）**时跳过附件提取，也就是达到 16 MiB 即跳过；解码后小于 **32 字节**的 payload 不提取，单个解码后大于 16,777,215 字节的文件保留在归档 JSON 中。

### 6.4 流式上传、gzip 与透穿保证

request/response 文本通过 S3 `PutObject` 流式上传。未压缩大小达到 `gzip_threshold` 时，通过流式 pipe 压缩并上传。大于 **16 MiB − 1 字节**的响应会从内存日志落入专用 `nanollm-spool` 临时目录中权限为 0600 的文件，再**完整流式上传，不截断正文**。例外是可触发故障转移的灾难性 **502/503/504** 响应：为了及时尝试下一个供应商，最多只读取并归档 **256 KiB** 上游错误正文；启动时会在归档 worker 启动前 best-effort 清扫该目录的崩溃残留，正常清理及清理失败都会记录日志，代理响应不受影响。SSE/NDJSON 原始字节直接流向文本对象，不经过 JSON 字符串转换。slim 索引同步提交后，对象归档由单 worker、64 个调用容量的有界队列执行；队列满时施加背压，优雅关闭会在在途请求结束后 drain 已接收任务。worker 在归档尝试结束后删除临时文件。大 JSON 的 usage 字段通过增量扫描从文件提取，不把整个响应读回内存。

未知长度、不可 seek 的上传流会先通过临时文件测量，再携带 `Content-Length` 上传，以兼容 MinIO 等拒绝未知长度请求的 provider；该过程不把 body 整体读入内存，请求结束后删除文件。未知长度 JSON 也先测量再判断 gzip 阈值，小流不会被无条件压缩。

默认直连模式下，浏览器根据标准 HTTP `Content-Encoding` 透明解压 gzip；可选代理由对象存储 reader 透明解压 `gzip` / `x-gzip`，再流式写给浏览器，不缓冲整个正文；正文流式路由没有整包预览缓冲或预览大小上限。

- 默认阈值 **1 MiB（1048576 字节）**；
- `0` **禁用 gzip**；
- request/response 的 gzip 对象设置 `Content-Type: text/plain; charset=utf-8` 和正确的 `Content-Encoding: gzip`；内部 `meta.json` 与附件描述符仍为 `application/json`；
- 未压缩对象不会声明 gzip；
- 内容寻址附件不走 JSON gzip 逻辑。检测/客户端提供的 MIME 会收敛到安全 inline 媒体白名单（指定图片/视频类型、`audio/*`、PDF）；其他所有类型（包括 SVG、HTML、text、未知媒体）统一存为 `application/octet-stream`，并设置 `Content-Disposition: attachment`。

**这些操作只针对归档副本。上游响应字节向 LLM 客户端的 pass-through 不变，归档过程也不会把客户端响应改写成附件 URL。** public/presign URL 仅用于管理端存档展示和下载。

### 6.5 写入顺序与 S3 故障语义

1. 先尝试写入 slim `llm_call_index`，避免对象存储故障抹掉这次上游尝试的可查询记录。INSERT 是**同步 best-effort**：MySQL 失败会记录日志，该尝试不进入 S3 归档队列，代理响应不受影响；没有重试队列，也不会在数据库故障期制造无界内存重试。
2. INSERT 成功后，有界异步归档 worker 再写附件、request/response、描述符，最后写 `meta.json`。
3. 任一 S3 写入失败会记录操作、对象 key 和脱敏错误类别（不记录 SDK 原始消息或 presign URL），并尝试把该行 `s3_missing` 置为 `true`。
4. S3 失败**不修改上游 `error`，不修改 `http_status`，不改变 outcome，不改变 LLM 客户端响应**。应用不会在事后自动补档失败对象。

`s3_missing` 是运维提示，不是事务性的完整性保证。索引写入后、归档或标志 UPDATE 前发生 kill，或 `s3_missing` UPDATE 失败，都可能留下“标志为 false 但没有已提交 manifest”的行；反过来，对象写入成功但响应丢失，也可能让完整归档仍被标为 true。因此管理端读取以 `meta.json` 为 commit mark，manifest 缺失返回 404，而不是信任该标志。

#### 完全未配置 S3：可用降级

没有 `s3` YAML 块，也没有可启用 S3 的非空环境变量时：

- 启动日志输出 WARN；
- 代理、Usage、Calls 索引继续可用；
- 只写 slim MySQL 索引，不写 request/response 和附件；
- 详情页和附件不可用，但 MySQL 仍是必需组件。

#### 部分配置或配置非法：fail-fast

只要启用了 S3，缺少 `bucket`、`region`、`access_key_id`、`secret_access_key` 中任意一项都会启动失败。非法布尔值、非正 presign TTL、负 gzip 阈值、非法 prefix 或 endpoint 也会启动失败。**部分配置不会静默退化为仅索引模式。**

#### 管理端按需读取与正文投递

- `/usage` 和 `/calls` 列表只查 MySQL，不批量读取 S3。
- 打开 `/calls/{id}` 时，服务端只读取小型 `meta.json` manifest。管理端 HTML 中的初始 JSON 和 `Accept: application/json` 响应都只包含 slim 元数据、附件描述符以及 request/response/附件 URL，**不包含 request/response 正文**。
- manifest 不存在，或该记录没有可用详情存储时，返回 **404 `s3_missing`**；存储的 `meta.json` 大于管理端 **4 MiB** 读取上限时返回 **413 `stored object exceeds admin read limit`**；manifest JSON 损坏返回 **500 `invalid metadata`**；其他元数据读取或 URL 签名失败返回 **502 `object storage unavailable`**。
- 默认 `s3.detail_proxy=false`：`request_url`、`response_url` 是 public/presign 对象存储 URL。浏览器分别获取 request 和 response，各自维护独立 loading/error 状态，跨域 fetch 使用 `credentials: "omit"`，不会携带管理端 Cookie；gzip 由浏览器按标准 HTTP 行为透明解压。
- 某个正文直连 GET 返回 **403** 时，该正文会使用 `Accept: application/json` 重新请求 `/calls/{id}`，取得刷新后的元数据和 URL，并且**仅重试一次**；request/response 并发刷新共享同一个 in-flight 元数据请求，组件卸载会 abort 正文 fetch。持续的对象存储错误或 CORS 失败只显示在对应正文面板。前端始终结构化展示 request JSON，并独立按内容把 response 探测为 JSON、SSE 事件块、NDJSON 行或纯文本（`response_mode` 仅作提示）；畸形事件保留原始文本。预览统一采用 **4 MiB** 阈值，复制始终保留完整正文，超限可显式展开；JSON 默认展开两层、集合每批 100 项，超长字符串和纯文本使用虚拟行，流每批渲染 100 个事件，避免大正文一次生成巨额 DOM 或整段文字布局任务。
- 附件不会被 JavaScript fetch 进内存：图片、视频、音频分别通过 `<img>`、`<video>`、`<audio>` 直链加载，其他文件使用 `<a download>` 下载直链。
- `/files/{sha}` 是**登录后的 302 redirect**，跳转到同一类对象存储 URL；nanollm 不代理附件字节。浏览器最终能否读取还取决于对象存在性、URL 有效期和 bucket 策略。

`S3_DETAIL_PROXY=true` 或 YAML `s3.detail_proxy: true` 是仅在无法配置浏览器 CORS 时使用的可选回退。启用后，正文 URL 改为 Cookie 认证的**根路径** `GET /calls/{id}/request` 和 `GET /calls/{id}/response`，不是 `/admin/api/...`。nanollm 读取并透明解压对象后以 `Content-Type: text/plain; charset=utf-8` 流式返回，不缓冲整个正文，也没有整包预览缓冲或预览大小上限；这些路由上的对象缺失为 404，其他对象存储失败为 502。

代理**默认关闭**。启用后 request/response 正文会再次经过 nanollm，消耗服务器带宽和连接资源；能够配置 public endpoint 与 CORS 时，应优先使用默认的对象存储直连。

## 7. S3 环境变量完整说明

### 7.1 总优先级

环境变量按字段覆盖 YAML，只处理非空且去除首尾空白后的值；空字符串不会覆盖低优先级配置：

```text
非空 S3_* > AWS_* > COS_* > OSS_* > MINIO_* > YAML
```

同一 vendor 层内的顺序固定为：

```text
COS > OSS > MINIO
```

这不是“选择一个完整 family 后忽略其他 family”，而是每个字段按上述顺序取第一个非空值。生产环境建议只配置一个主 family，并用通用 `S3_*` 显式设置公共参数，避免混合配置难以排查。

### 7.2 通用 `S3_*` 项（逐项）

| 环境变量 | 对应 YAML / 说明 |
|---|---|
| `S3_ENDPOINT` | `s3.endpoint` |
| `S3_PUBLIC_ENDPOINT` | `s3.public_endpoint`；S3 **服务** endpoint，**不含 bucket**（virtual-host 模式由代码前置 `<bucket>.`） |
| `S3_PUBLIC_BASE_URL` | `s3.public_base_url`；精确 `<base>/<objectKey>` 前缀，不添加 bucket，优先于 public endpoint 寻址 |
| `S3_BUCKET` | `s3.bucket` |
| `S3_REGION` | `s3.region` |
| `S3_ACCESS_KEY_ID` | `s3.access_key_id` |
| `S3_SECRET_ACCESS_KEY` | `s3.secret_access_key` |
| `S3_USE_PATH_STYLE` | `s3.use_path_style`，布尔值 |
| `S3_PUBLIC_READ` | `s3.public_read`，布尔值 |
| `S3_DETAIL_PROXY` | `s3.detail_proxy`，布尔值，默认 `false`；可选 request/response 流式代理，单独设置此变量不会启用 S3 |
| `S3_PRESIGN_TTL` | `s3.presign_ttl`，Go duration 或 `Nd`，1 秒至 168 小时（含边界） |
| `S3_PREFIX` | `s3.prefix`；S3 通用层额外支持 |
| `S3_GZIP_THRESHOLD` | `s3.gzip_threshold`，非负字节数；S3 通用层额外支持 |

只有 **`S3_DETAIL_PROXY` 环境变量**单独出现时不会启用 S3。相反，任何非 null 的 YAML **`s3:` 映射都会启用 S3**，即使只写 `detail_proxy: true`；这种不完整映射会在启动校验时 fail-fast，不会进入仅索引模式。

### 7.3 AWS / COS / OSS / MinIO 别名（逐项）

| Family | Endpoint | Bucket | Region | Access key ID | Secret access key | 其他 |
|---|---|---|---|---|---|---|
| AWS standard | `AWS_ENDPOINT_URL_S3` 优先于 `AWS_ENDPOINT_URL` | **无标准 bucket 变量** | `AWS_REGION` 优先于 `AWS_DEFAULT_REGION` | `AWS_ACCESS_KEY_ID` | `AWS_SECRET_ACCESS_KEY` | `AWS_S3_USE_PATH_STYLE` |
| 腾讯云 COS | `COS_ENDPOINT` | `COS_BUCKET` | `COS_REGION` | `COS_SECRET_ID` | `COS_SECRET_KEY` | 无 |
| 阿里云 OSS | `OSS_ENDPOINT` | `OSS_BUCKET` | `OSS_REGION` | `OSS_ACCESS_KEY_ID` | `OSS_ACCESS_KEY_SECRET` | 无 |
| MinIO | `MINIO_ENDPOINT` | `MINIO_BUCKET` | **无别名，使用 `S3_REGION` 或 YAML** | `MINIO_ACCESS_KEY` | `MINIO_SECRET_KEY` | 无 |

AWS 特别注意事项：

- AWS standard **没有 bucket 环境别名**，必须通过 YAML `s3.bucket` 或 `S3_BUCKET` 提供 bucket 并启用 AWS family。
- 仅存在 ambient `AWS_ACCESS_KEY_ID`、`AWS_SECRET_ACCESS_KEY`、`AWS_REGION` 等环境凭据时，**不会自动启用 S3**；没有 YAML `s3` 块或其他可启用 S3 的变量时，这些 ambient 值被忽略。
- 一旦启用，`region`、`access_key_id`、`secret_access_key`、`bucket` 均为必填；`endpoint` 可留空，走 AWS 默认 S3 endpoint。
- `S3_PUBLIC_ENDPOINT`、`S3_PUBLIC_BASE_URL`、`S3_PUBLIC_READ`、`S3_DETAIL_PROXY`、`S3_PRESIGN_TTL`、`S3_PREFIX`、`S3_GZIP_THRESHOLD` 等没有 AWS/COS/OSS/MinIO 同名别名，使用通用 `S3_*` 或 YAML。

## 8. 生产部署配置示例

以下均为示例占位符，不含真实 secret。MySQL DSN、管理端密码、入站 API Key 和上游密钥仍放在挂载的 YAML 中。

### 8.1 通用生产 env 清单

```bash
NANOLLM_CONFIG=/config.yaml
NANOLLM_LISTEN=:8080

S3_ENDPOINT=https://s3-internal.example.com
S3_PUBLIC_ENDPOINT=https://s3.example.com
# 可选 CDN/自定义域名精确前缀；设置后优先于 S3_PUBLIC_ENDPOINT。
# S3_PUBLIC_BASE_URL=https://cdn.example.com/archive
S3_BUCKET=nanollm-prod
S3_REGION=example-region-1
S3_ACCESS_KEY_ID=REPLACE_ME
S3_SECRET_ACCESS_KEY=REPLACE_ME
S3_USE_PATH_STYLE=false
S3_PUBLIC_READ=false
# 可选 CORS 回退；默认 false 保持浏览器正文直连。
S3_DETAIL_PROXY=false
S3_PRESIGN_TTL=168h
S3_GZIP_THRESHOLD=1048576
S3_PREFIX=nanollm-prod
```

检查要点：

- `S3_ENDPOINT` 从 nanollm 容器/主机可达；
- `S3_PUBLIC_ENDPOINT` 从管理员浏览器可达；省略时继承内部 endpoint，因此内网 endpoint 不一定适合作为附件和默认正文 URL；浏览器直连正文时，该 public endpoint 还必须允许管理端 origin 的 CORS；
- 仅在需要 CDN/自定义域名的精确 `<base>/<objectKey>` 寻址时设置 `S3_PUBLIC_BASE_URL`；它优先于 `S3_PUBLIC_ENDPOINT`，且不会自动添加 bucket；
- bucket 已存在，凭据具有对应 prefix 的 Put/Get/Head 权限；
- 默认 `public_read=false` 使用 presign，无需为了附件展示把整个 bucket 公开；
- 使用 AWS 默认 endpoint 时可不设置 `S3_ENDPOINT`，但仍必须设置 bucket、region 和完整凭据。

### 8.2 典型部署一：本地 MinIO 单 endpoint

本地单 endpoint 场景中，URL 类配置**只设置 `S3_ENDPOINT`**，不要设置 `S3_PUBLIC_ENDPOINT` 或 `S3_PUBLIC_BASE_URL`。附件和默认 request/response 正文直链继承同一 endpoint，并按 path-style 加入 bucket：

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

这要求管理员浏览器也能访问该地址，例如浏览器和 MinIO 在同一台机器；MinIO 还必须通过 CORS 允许实际管理端 origin，presign 本身不会绕过浏览器 CORS。远程浏览器应使用可访问的 MinIO 地址，或另设完整 public endpoint 并配置等价 CORS。MinIO 没有 region 别名，必须通过 `S3_REGION` 或 YAML `s3.region` 提供 region。

### 8.3 典型部署二：腾讯 COS 内网直连 + 公网签名双 endpoint

服务端通过 COS 内网 endpoint 读写，浏览器附件和默认 request/response 正文则使用完整独立的公网 S3 endpoint 直接签名；此模式不要设置 public base URL：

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

将两个 endpoint 和 bucket 替换为实际值。public endpoint 的 scheme、host、port、path 均可与内部 endpoint 完全不同，但必须能从浏览器访问，接受精确公网 host/path 及所选 bucket 寻址方式的 SigV4，并对正文 GET/HEAD 返回允许管理端 origin 的 COS CORS 头。nanollm 直接通过 public client 签名，不会先签内网 URL 再改写。纯内网 endpoint 不需要浏览器 CORS，因为浏览器只访问 public endpoint。

### 8.4 典型部署三：Cloudflare R2 或腾讯 CDN + public base

S3 API endpoint 负责上传和读取，CDN/自定义域名 base 负责不签名的公开附件和默认 request/response 正文直链：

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

此例附件 URL 为 `https://cdn.example.com/archive/nanollm/files/<sha256>`。其中 `nanollm/files/<sha256>` 是包含 `s3.prefix` 的 objectKey，应用不会追加 bucket 段。正文 URL 也按同一精确 base 规则指向 `nanollm/calls/.../request.txt` 和 `response.txt`。CDN 必须配置 origin 和 `/archive` 路径映射，使这些精确 URL 对应相同的 R2 对象。`S3_PUBLIC_READ=true` 表示不签名；CDN 需允许公开读取，同时可通过 authenticated origin access 访问私有 bucket。浏览器实际访问的 `https://cdn.example.com` 响应还必须允许管理端 origin 的 CORS，并保留 text/gzip 响应头，即使 R2 bucket 自身已配置 CORS 也不能省略这一步。

腾讯 CDN 前置 COS 时，将 COS 的 S3 endpoint 设为 `S3_ENDPOINT`，沿用相同的 `S3_PUBLIC_BASE_URL` 和 `S3_PUBLIC_READ=true`。反之，如果 base 本身是接受 SigV4 的 S3 兼容端点，可设 `S3_PUBLIC_READ=false`，直接对精确 base+key URL 按配置 TTL 签名；仍不会添加 bucket，且签名后的 host/path 不能改写。

### 8.5 阿里云 OSS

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

### 8.6 publicBaseURL、publicEndpoint、publicRead 与签名语义

`endpoint` 用于服务端 Put/Get/Head，可以是内网地址。附件和默认正文直链的 objectKey 已包含 `s3.prefix`，例如 `nanollm/files/<sha256>`。URL 选择优先级为：

```text
PUBLIC_BASE_URL > PUBLIC_ENDPOINT + bucket 寻址 > ENDPOINT + bucket 寻址
```

| 优先级 | 配置 | URL 构造 |
|---|---|---|
| 1 | `S3_PUBLIC_BASE_URL` / `s3.public_base_url` | 精确 **`<base>/<objectKey>`**；不添加 bucket 段或 virtual-host bucket，即使同时设置 public endpoint 也优先使用 base |
| 2 | 未设 base，设置 `S3_PUBLIC_ENDPOINT` / `s3.public_endpoint` | public endpoint 加正常 S3 bucket 寻址（path-style 或 virtual-host） |
| 3 | 仅设置 `S3_ENDPOINT` / `s3.endpoint` | public endpoint 继承内部 endpoint，再加正常 bucket 寻址 |

public endpoint 的 bucket 寻址以显式 **`use_path_style`** 配置为准：**不会仅因 hostname 是 `localhost` 就强制 path-style**。AWS SDK 对 IP 字面量 endpoint 自动使用 path-style；请按 S3 兼容部署的实际要求显式设置 `use_path_style` 并核验浏览器 URL，尤其注意 `localhost` 与 `127.0.0.1` 等 IP 的差异。精确 `public_base_url` 模式仍独立处理，绝不自动添加 bucket。

AWS 两个 endpoint 均为空时，public fallback 是 `https://s3.<region>.amazonaws.com`。`public_endpoint` 是**完整独立的浏览器侧 S3 endpoint**，scheme、host、port、base path 都可与内部 endpoint 不同；nanollm 不会通过字符串替换从内网地址推导它，需要公网分离时必须显式填写完整 URL。

`public_endpoint` 是**服务 endpoint，不得包含 bucket**。virtual-host 模式（`use_path_style: false`，默认）下 nanollm 只前置一次 `<bucket>.`；若 host 已以 `<bucket>.` 开头，会得到 `<bucket>.<bucket>.<endpoint>`，浏览器因 TLS 名称校验失败而报 `ERR_CERT_COMMON_NAME_INVALID`，因此该配置在启动时直接报错（`use_path_style: true` 除外）。`public_base_url` 相反：它按原样使用，bucket 属于公开 host 时**必须**写进前缀。即使设置了 `public_base_url`、URL 构建优先使用 base，`public_endpoint` 仍会被校验，因为它始终用于构造 public presign client。

腾讯云 COS 示例（virtual-host 寻址，bucket 为 `nanollm-1254424054`，region 为 `ap-guangzhou`）：

```yaml
s3:
  endpoint: https://cos.ap-guangzhou.myqcloud.com
  # 浏览器侧服务 endpoint，不含 bucket。
  public_endpoint: https://cos.ap-guangzhou.myqcloud.com
  # 另一种写法：精确前缀，含 bucket；设置后优先。
  # public_base_url: https://nanollm-1254424054.cos.ap-guangzhou.myqcloud.com
  bucket: nanollm-1254424054
  region: ap-guangzhou
  use_path_style: false
```

两种配置生成的浏览器 host 中都只出现一次 `nanollm-1254424054`。若把 `public_endpoint` 写成 `https://nanollm-1254424054.cos.ap-guangzhou.myqcloud.com`，启动会失败：实际 URL 会变成 `https://nanollm-1254424054.nanollm-1254424054.cos.ap-guangzhou.myqcloud.com`，浏览器报 `ERR_CERT_COMMON_NAME_INVALID`。

签名与公开访问规则：

- `public_read=false`（默认）生成 presign GET URL，默认有效期 **7 天**，可用 `S3_PRESIGN_TTL` / `s3.presign_ttl` 调整，但必须符合 SigV4 的 **1 秒至 7 天（含边界）**。presign URL 相当于临时访问凭据。
- 未设置 base 时，独立 public S3 client 针对 public endpoint 上的 bucket/key 生成 `GetObject` 签名。**不能先通过内部 endpoint 签名再替换 host**，SigV4 覆盖 host。
- 设置 `public_base_url` 且 `public_read=false` 时，直接对精确 **`<base>/<objectKey>`** 请求执行 AWS SigV4；scheme、host、port、path 在签名前后均不改变，**不添加 bucket**。只有 base 本身是接受该精确 host/path 签名的 S3 兼容端点时才可使用，普通 CDN 不会验证此签名。
- 设置 `public_base_url` 且 `public_read=true` 时，返回不签名直链，适用于公开 CDN/自定义域名。CDN 必须把 `<base>/<objectKey>` 映射到相同 bucket key；CDN 使用 authenticated origin access 时，bucket 本身无需公开。
- 未设置 base 且 `public_read=true` 时，public endpoint 直链要求 bucket/object 允许匿名公开读。此开关本身不会修改云厂商 ACL 或 CDN 配置。
- `public_base_url` 可包含路径，但必须是完整 HTTP(S) URL，不能内嵌凭据，也不能带 query/fragment。若 S3 path-style 部署需要 bucket 路径，应由 base 自身路径或网关路由表达，应用绝不会自动追加 bucket。
- 只有已认证管理端响应的 CSP `img-src`、`media-src`、`connect-src` 才加入实际选用且通过字符校验的 public origin；登录页和未登录响应不包含它。网络可达性、CORS、TLS 证书、CDN/bucket 策略和 URL 有效期仍由运维保证。

### 8.7 正文直连所需的浏览器 CORS

默认正文直连必须同时满足两个条件：**浏览器能够访问所选 public endpoint/base**，以及该端点的 CORS 允许管理端 origin。只有 presign/公开读权限而没有 CORS 时，Preact 详情页仍无法读取正文；CORS 也不会替代对象 ACL、签名、TLS 或网络可达性。CORS 要配置在浏览器实际调用的端点上；使用 CDN/自定义 public base 时，可能需要配置 CDN 响应而不只是源站 bucket。

以下每个示例中的 `https://admin.example.com` 都必须替换为管理端实际 origin，包含 scheme 和非默认端口，不带路径。详情页的简单正文 fetch **只必需 `GET`**；`HEAD` 以及 `Content-Length`、`Content-Range`、`ETag` 等 `ExposeHeaders` 只是供外部工具使用的可选项，不是 Preact UI 的要求。示例保留这些可选条目以兼容工具。`AllowedHeaders` 可按示例使用 `*`，也可按部署需要收窄。

#### 腾讯云 COS XML

可通过 COS 控制台或 `PutBucketCors` API 应用 bucket CORS。若独立 public endpoint 或 CDN 终结浏览器请求，还要在该层配置等价规则。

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

#### 阿里云 OSS XML

在 OSS bucket 的 CORS 配置中（控制台或 `PutBucketCors`）使用以下规则，并先替换 origin 占位符。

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

#### MinIO / S3 XML

通过 `PutBucketCors` 或等价的 MinIO 管理工作流，将标准 S3 CORS 文档应用到 bucket。继承自 `S3_ENDPOINT` 的 public endpoint 本身也必须能被浏览器访问。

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

#### Cloudflare R2 JSON

可在 Cloudflare 控制台或 R2 CORS API 中使用以下 bucket CORS 数组。如果浏览器使用 CDN/自定义 public base 而不是 R2 endpoint，还要确保该 public 响应发出等价 CORS 头。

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

如果 provider 和浏览器侧 CDN 都无法提供所需 CORS 响应，再启用[可选流式正文代理](#管理端按需读取与正文投递)；默认直连模式下，开启代理不能替代 public endpoint 配置。

## 9. 对象生命周期与保留策略

**生命周期由对象存储 provider 执行，nanollm 应用没有 TTL、定期清理或 prune。** bucket lifecycle 也不会删除 MySQL `llm_call_index`；对象到期后索引仍在，详情读取会变为 404 `s3_missing`。

以下示例使用 `s3.prefix: nanollm`，所以规则前缀是：

```text
nanollm/calls/
nanollm/files/
```

必须替换为实际 prefix。若 prefix 为空，则分别使用 `calls/` 和 `files/`。**30 天仅为示例，不是应用默认值或合规建议**；请按审计、隐私和成本要求选择，并先在测试 bucket 验证。

### 9.1 去重附件与版本控制警告

- `files/{sha256}` 跨调用共享且没有引用计数。旧调用首次上传的附件可能被新调用继续引用；复用时不会刷新对象创建时间。
- 因此独立按时间清理 `files/` 可能使仍保留 `calls/` 详情的新调用丢失附件。可让附件保留期长于调用详情，或接受归档不完整；不要把生命周期规则理解为引用感知 GC。
- 开启版本控制后，仅过期 current version 可能只产生删除标记并保留 historical/noncurrent versions，存储不会按预期释放。需要同时配置非当前版本过期和删除标记清理，并核对 provider 语义。

### 9.2 腾讯云 COS XML

官方文档：

- [配置生命周期](https://cloud.tencent.com/document/product/436/17031)
- [生命周期配置元素](https://cloud.tencent.com/document/product/436/17029)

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

COS 版本控制 bucket 需按官方“管理历史版本文件”和“清理无历史版本的删除标记”说明另行配置，不能只依赖上述当前版本 `Expiration`。

### 9.3 阿里云 OSS XML

官方文档：[基于最后一次修改时间配置生命周期规则](https://help.aliyun.com/zh/oss/user-guide/lifecycle-rules-based-on-the-last-modified-time)。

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

版本控制 bucket 需另外配置历史版本和删除标记规则；上述配置不代表所有版本都会被删除。

### 9.4 MinIO `mc ilm rule add`

官方文档：

- [Automatic Object Expiration](https://docs.min.io/aistor/administration/object-lifecycle-management/create-lifecycle-management-expiration-rule/)
- [`mc ilm rule add` 命令参考](https://docs.min.io/aistor/reference/cli/mc-ilm-rule/mc-ilm-rule-add/)

先使用 `REPLACE_ME` 凭据配置 `myminio` alias，再执行：

```bash
mc ilm rule add myminio/nanollm --prefix "nanollm/calls/" --expire-days 30
mc ilm rule add myminio/nanollm --prefix "nanollm/files/" --expire-days 30
```

版本控制场景请继续查阅官方 `--noncurrent-expire-days`、`--expire-delete-marker` 等参数。配置 lifecycle 的账号需要 provider 的生命周期管理权限；仅有运行时 Put/Get 权限不一定足够。

## 10. 管理端与日常排障

| 路径 | 认证 | 行为 |
|---|---|---|
| `GET /` | 无 | 302 到 `/usage` |
| `GET /login`、`POST /login` | 登录页公开 | 管理员登录；全局失败槽持槽 1 秒，期间额外错误登录立即 429 |
| `POST /logout` | Cookie | 清除会话 |
| `GET /usage` | Cookie | Usage 表格与 Chart.js 图表；`Accept: application/json` 返回与 HTML 初始数据相同的 `PageData` |
| `GET /calls` | Cookie | 默认最近 **7 天**；slim 索引数字 `page=N` 分页及旧 `before`/`after` 游标，支持 `Accept: application/json` 局部导航 |
| `GET /calls/{id}` | Cookie | 只读 `meta.json`，返回元数据与正文/附件 URL，不返回 request/response 正文 |
| `GET /calls/{id}/request` | Cookie | 可选 `s3.detail_proxy` 根路径流式 request 正文；代理关闭时为 404 |
| `GET /calls/{id}/response` | Cookie | 可选 `s3.detail_proxy` 根路径流式 response 正文；代理关闭时为 404 |
| `GET /files/{sha}` | Cookie | 302 到 public/presign 附件 URL |
| `GET /static/` | 无 | 自托管、内容哈希的静态资源，不含 secret；仅哈希文件使用 immutable 缓存，目录与缺失回退资源 404 且不缓存为 immutable |

> **Calls 分页语义：默认滚动最近 7 天。数字 `page=N` 分页执行一次筛选后的 COUNT，并只在距首端或末端 10,000 行以内使用 LIMIT/OFFSET，因此首页和末页始终可直达。极深中段的数字跳页返回明确 400；旧 `before`/`after` ULID 游标继续提供无 COUNT、无 OFFSET 的 keyset 深翻页。**

Go template 只执行 `web/view/app.html`，输出 HTML 骨架、**初始为空的 `#app`** 挂载点和 inert `<script type="application/json" id="nanollm-data">` 初始 `PageData`。`login`、`calls`、`usage`、`detail` 四个 Preact entry 分别把数据**客户端渲染（CSR）**到空挂载点；服务端没有已渲染页面 markup 可供 hydrate。页面和复用视图位于 `web/src/pages/`、`web/src/components/`。普通导航得到 HTML，带 `Accept: application/json` 的请求得到同一份页面 JSON。由于 HTML 内嵌 `PageData`，其字节数随数据变化；某个 fixture 的 HTML 字节数不是通用大小上限。

Usage/Calls 的筛选和 Calls 分页使用局部 fetch 更新当前页面，配合 `history.pushState` / `popstate` 保留前进后退行为，**不进行全页刷新**。esbuild 将 TS/TSX entry 打包为浏览器 IIFE，PostCSS 编译 Tailwind 4 的 `main.css`，JS/CSS 都输出为 `web/dist` 下的 `[name]-[hash]` 文件，并继续通过 `go:embed` 嵌入 Go 二进制、由 `/static/` 提供。

管理 Cookie 名为 `nanollm_admin`，内容是 HS256 JWT，HttpOnly、SameSite=Lax、有效期 12 小时；TLS 或 `X-Forwarded-Proto: https` 时设置 Secure。签名密钥来自 `admin.secret_key`；为空时使用启动时生成的内存随机 key，重启后旧会话失效，生产环境应显式配置稳定随机值。

常见现象：

- **启动 WARN 且没有详情**：检查是否完全未配置 S3；这是可用的仅索引降级。
- **启动直接退出**：检查启用 S3 后四个必填值、URL、布尔值、TTL、gzip 阈值和 prefix；部分配置是 fail-fast。
- **调用成功但 `s3_missing=true`**：上游调用仍按自身状态归类；检查对象存储网络、权限和 bucket，不要把该标记当作上游失败。
- **详情初始请求 404**：索引存在但 `meta.json` 不存在，或该记录没有配置详情存储；也可能是 provider lifecycle 已删除对象。代理正文路由的对象缺失同样为 404；默认直连正文则由浏览器直接显示 provider 状态。
- **详情初始请求 413**：存储的 `meta.json` 大于 4 MiB 管理端读取上限；这不是正文大小限制。
- **详情初始请求/代理 502**：对象存储读取或 presign 失败，不等同于对象不存在；默认直连正文失败不会由 nanollm 改写成 502。
- **并发错误登录返回 429**：已有一个错误登录持有全局 1 秒失败槽，这是预期行为；限流不根据 XFF/客户端 IP 分桶。
- **登出返回 403 `cross-site logout rejected`**：带 `Origin` 时其 host/scheme 与请求 Host、预期协议不一致；或没有 `Origin` 且 `Sec-Fetch-Site` 为 `same-site`/`cross-site`。已通过校验的 `Origin` 优先且已足够；浏览器把同站表单 POST 标成 `Sec-Fetch-Site: same-site` 时不再拦截。反向代理场景检查是否透传原始 `Host`，以及可信代理提供的 `X-Forwarded-Proto` 是否为 `https`。
- **本地 HTTP 没有 HSTS**：预期行为；需要 TLS 或可信的单值 XFP=https（大小写不敏感），且 Host 不能是 localhost/.localhost/loopback。
- **正文直连 403**：浏览器会重新获取详情元数据并仅重试一次，以处理过期 presign；重复 403 仍需检查对象策略、签名、CDN 行为或 TTL，不会无限重试。
- **正文 CORS/preflight 失败**：在浏览器实际访问的 bucket、CDN 或自定义域名上配置 CORS，而不是只配置内部 endpoint；public endpoint 可达、对象授权与 CORS 缺一不可。
- **附件签名失效**：确认浏览器收到的 host/path 与签名时完全一致，不要签后替换 host 或改写 path；同时检查 TTL。public base 模式签名的是精确 base+key，不会补 bucket。
- **普通 CDN 返回 403 且 `public_read=false`**：普通 CDN 不会验证 SigV4；公开 CDN 应改为 `public_read=true` 并正确配置公开访问与 origin，或将 base 换成支持精确 URL 签名的 S3 兼容端点。
- **公开直链 403**：`public_read=true` 不会自动开放 bucket 或 CDN；public endpoint 直链需公开读策略，CDN 直链需 CDN 公开访问及正确的 origin 权限。
- **bucket 路径缺失或重复**：base 模式不自动添加 bucket，public endpoint 模式才按 path-style/virtual-host 做 bucket 寻址；检查 base 路径及 CDN origin/path 映射。virtual-host 的 `public_endpoint` 若已以 `<bucket>.` 开头，会在启动时被拒绝；bucket 只应出现在 `public_base_url` 中，path-style 模式才需要把 bucket 保留在 endpoint（通常体现在路径而非 host）。
- **host 中 bucket 重复并报 `ERR_CERT_COMMON_NAME_INVALID`**：浏览器 URL 出现了 `<bucket>.<bucket>.<endpoint>`。把 `public_endpoint` 改为服务 endpoint（腾讯云 COS 为 `https://cos.<region>.myqcloud.com`），或把完整 bucket host 放进 `public_base_url`；启动校验会拒绝该错误配置。
- **浏览器无法访问继承的附件 URL**：不要依赖仅内网可达的 `S3_ENDPOINT`，显式设置完整独立的 `S3_PUBLIC_ENDPOINT` 或 `S3_PUBLIC_BASE_URL`。
- **lifecycle 后 MySQL 行仍在**：这是预期行为，provider 只清理对象，不清理索引。

## 11. Docker 镜像与发布

镜像发布到：

- `docker.io/yankeguo/nanollm`
- `ghcr.io/yankeguo/nanollm`
- `quay.io/yankeguo/nanollm`

只有符合 `v*.*.*` 且为有效 semver 的 tag push 会触发 `.github/workflows/release.yml`。正式版生成完整版本、major.minor 和 `latest`，v1 起还生成 major；预发布版只生成完整预发布 tag，不移动别名。当前镜像目标为 `linux/amd64`。

Docker Hub 和 Quay 使用 `yankeguo` 命名空间，分别通过 Actions secrets `DOCKERHUB_TOKEN`、`QUAY_TOKEN` 登录；GHCR 使用工作流自动提供的 `GITHUB_TOKEN`。Quay 首次创建的仓库可能是 private，需要匿名拉取时应在 Quay 设置中改为 public。

## 12. 开发与测试

```bash
(cd web && bun install && bun run typecheck && bun test && bun run build)
go test ./...
```

`bun test` 使用 happy-dom 运行 Preact 组件、局部导航、详情正文直连/403 重试和格式化测试；前端仍由 esbuild + PostCSS Tailwind 4 构建，并在 Go 构建前嵌入。普通 Go 单元测试不需要外部 MySQL 或对象存储。`NANOLLM_TEST_MYSQL_DSN` 可启用 MySQL Usage series 测试，但 DSN 必须指向**可销毁的 MySQL 8.x 测试库**，因为测试会清空 `llm_call_index`。

真实 `TestRustFSRealEndToEnd` 默认跳过，通过以下变量显式启用；测试创建的一次性 Docker 命名容器和命名卷均由 cleanup 删除：

| 变量 | 作用 |
|---|---|
| `NANOLLM_TEST_S3=1` | 启用真实 RustFS 端到端测试 |
| `NANOLLM_TEST_S3_IMAGE` | 指定 RustFS Docker 镜像，默认 `127.0.0.1:5001/superhive/rustfs:1.0.0` |

示例：

```bash
# 使用默认本地 registry 镜像，并在测试结束时清理容器与命名卷。
NANOLLM_TEST_S3=1 go test -run '^TestRustFSRealEndToEnd$' -v .

# 显式选择另一个 RustFS 镜像。
NANOLLM_TEST_S3=1 \
NANOLLM_TEST_S3_IMAGE=registry.example.com/superhive/rustfs:1.0.0 \
  go test -run '^TestRustFSRealEndToEnd$' -v .
```

没有 MinIO/Bitnami 或本地 binary 兼容分支。不要把这些测试指向持久化 RustFS 实例或正式 bucket。

## 13. License

MIT, GUO YANKE
