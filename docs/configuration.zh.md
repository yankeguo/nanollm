# 配置

[English](configuration.md) · [返回 README](../README.zh.md)

## 启动参数与基础环境变量

| 启动参数 | 环境变量 | 默认值 | 说明 |
|---|---|---|---|
| `-config` | `NANOLLM_CONFIG` | `config.yaml` | YAML 配置路径 |
| `-listen` | `NANOLLM_LISTEN` | `:8080` | HTTP 监听地址 |

收到 SIGINT/SIGTERM 后，服务停止接收新连接，并无超时上限地等待进行中的请求和长流结束；第二次信号可直接终止进程。

## YAML 配置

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

### 基础配置约束

- `mysql.dsn`、`admin.username`、`admin.password_scrypt` 必填；至少配置一个 API Key、一个供应商、一个模型。
- MySQL DSN 会强制使用 `charset=utf8mb4`、`parseTime=true`、`loc=UTC`、`time_zone='UTC'`；数据库时间统一为 UTC。
- API Key 的 name 和 value 分别唯一；供应商 name 全局唯一；模型 name 唯一；模型内供应商关联 name 唯一。
- 每个供应商至少定义一个协议块。协议块的 `url` 是完整上游 URL，不是 base URL；上游认证放入 `headers`。
- `models[].providers` 的顺序就是故障转移顺序；每项的 `protocols` 必须是非空子集，且只能引用该供应商已经定义的协议块。
- `providers[].model` 是供应商默认上游模型；关联的 `model` 可覆盖它；协议块内的 `model` 优先级更高。二者均为空时保留客户端模型名。
- `public_base_url`、`public_endpoint`、`endpoint` 必须是完整的 HTTP/HTTPS URL，不能内嵌用户名密码，也不能带 query 或 fragment。
- `presign_ttl` 必须符合 SigV4 的 **1 秒至 168 小时（7 天），含边界**，可写 Go duration（如 `2h`、`168h`）或天数（如 `7d`）；默认 `168h`。
- `gzip_threshold` 必须是非负整数，默认 `1048576`；`prefix` 必须是干净的相对 key 前缀，不能含父目录跳转。

### 通用 YAML 字段表

| 字段 | 是否必填 | 说明 |
|---|---|---|
| `mysql.dsn` | 是 | MySQL DSN（`user:pass@tcp(host:3306)/dbname`）。强制参数：`charset=utf8mb4`、`parseTime=true`、`loc=UTC`、`time_zone='UTC'` |
| `s3` | 否 | 存在该映射时启用 S3 详情存储；启用后 `bucket`、`region`、`access_key_id`、`secret_access_key` 必填 |
| `s3.endpoint` | 否 | 内部/程序访问的完整 `http(s)` endpoint；空值使用 AWS S3 默认 endpoint |
| `s3.public_endpoint` | 否 | 未设置 `public_base_url` 时使用的、浏览器可达的完整独立 S3 **服务** endpoint，**不含 bucket**；默认继承 `s3.endpoint`。virtual-host 模式下前置 `<bucket>.`；host 已以 `<bucket>.` 开头时，除非 `use_path_style` 为 `true`，否则启动失败 |
| `s3.public_base_url` | 否 | 精确 `<base>/<objectKey>` HTTP(S) URL 前缀；objectKey 包含 `s3.prefix`，不自动添加 bucket。**bucket 属于公开 host 时必须写进该前缀**；优先于 `public_endpoint` |
| `s3.bucket` | 启用 S3 时 | bucket 名 |
| `s3.region` | 启用 S3 时 | 签名 region，MinIO 也需要 |
| `s3.access_key_id` / `s3.secret_access_key` | 启用 S3 时 | 静态对象存储凭据 |
| `s3.use_path_style` | 否 | path-style bucket 寻址；MinIO 通常为 `true`，默认 `false` |
| `s3.public_read` | 否 | `true` 生成不签名的公开附件/正文 URL（需要公开 CDN 或公开读策略）；`false` 默认生成 presign GET URL |
| `s3.detail_proxy` | 否 | 默认 `false`，浏览器直接读取 request/response URL；`true` 通过 Cookie 认证的根路径 `/calls/{id}/request`、`/calls/{id}/response` 流式传输正文，仅在无法配置 CORS 时使用 |
| `s3.presign_ttl` | 否 | Go duration 或 `Nd`，必须符合 SigV4 的 **1 秒至 168 小时（7 天），含边界**；默认 `168h` |
| `s3.gzip_threshold` | 否 | 未压缩 JSON 达到该字节数时使用 gzip；默认 `1048576`（1 MiB），`0` 禁用 gzip |
| `s3.prefix` | 否 | 添加到每个对象前的干净相对 key 前缀；空值直接从 `calls/...`、`files/...` 开始 |
| `admin.username` | 是 | 管理端登录名 |
| `admin.password_scrypt` | 是 | 管理端登录密码的自描述 scrypt 哈希；明文 `admin.password` 会导致启动失败 |
| `admin.secret_key` | 否 | 管理端 JWT 会话的 HS256 签名 key。空值会在内存生成随机 32 字节 key，重启/多副本会使会话失效；生产环境应配置独立、稳定的随机 secret |
| `api_keys[].name` | 是 | API Key 标识，必须唯一 |
| `api_keys[].value` | 是 | 客户端必须发送的 secret |
| `providers[].name` | 是 | 供应商名，全局唯一；用于 `llm_call_index.provider` |
| `providers[].model` | 否 | 关联未指定 `model` 时使用的默认上游模型 |
| `providers[].headers` | 否 | 默认额外请求头（包括上游认证）；协议块可按键覆盖 |
| `providers[].openai_completions` / `providers[].openai_responses` / `providers[].openai_embeddings` / `providers[].anthropic_messages` / `providers[].bailian_multimodal_embedding` / `providers[].ollama_chat` / `providers[].typesafe_systemone` | 至少一个 | 协议 endpoint 配置。只有关联声明了匹配协议时，模型才会把该供应商用于对应入站 API |
| `openai_completions.url` / `openai_responses.url` / `openai_embeddings.url` / `anthropic_messages.url` / `bailian_multimodal_embedding.url` / `ollama_chat.url` / `typesafe_systemone.url` | 协议块存在时必填 | 完整 `http`/`https` 上游 URL，不是 base URL |
| `openai_completions.model` / `openai_responses.model` / `openai_embeddings.model` / `anthropic_messages.model` / `bailian_multimodal_embedding.model` / `ollama_chat.model` / `typesafe_systemone.model` | 否 | 覆盖该协议绑定的 `model` |
| `openai_completions.headers` / `openai_responses.headers` / `openai_embeddings.headers` / `anthropic_messages.headers` / `bailian_multimodal_embedding.headers` / `ollama_chat.headers` / `typesafe_systemone.headers` | 否 | 按键覆盖供应商级 `headers` |
| `models[].name` | 是 | 对客户端公开的模型 ID |
| `models[].providers` | 是 | 有序供应商关联，即故障转移顺序 |
| `models[].providers[].name` | 是 | 引用顶层 `providers[].name`，在同一模型内唯一 |
| `models[].providers[].model` | 否 | 该关联的上游模型，覆盖 `providers[].model`；两者均为空时保留客户端模型 |
| `models[].providers[].protocols` | 是 | 该供应商协议块的非空子集；每条入站路由只使用声明了匹配协议的关联 |

### 管理密码哈希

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

### S3 字段表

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

## S3 环境变量完整说明

### 总优先级

环境变量按字段覆盖 YAML，只处理非空且去除首尾空白后的值；空字符串不会覆盖低优先级配置：

```text
非空 S3_* > AWS_* > COS_* > OSS_* > MINIO_* > YAML
```

同一 vendor 层内的顺序固定为：

```text
COS > OSS > MINIO
```

这不是“选择一个完整 family 后忽略其他 family”，而是每个字段按上述顺序取第一个非空值。生产环境建议只配置一个主 family，并用通用 `S3_*` 显式设置公共参数，避免混合配置难以排查。

### 通用 `S3_*` 项（逐项）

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

### AWS / COS / OSS / MinIO 别名（逐项）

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
