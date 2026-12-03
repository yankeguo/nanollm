# 部署

[English](deployment.md) · [返回 README](../README.zh.md)

容器镜像仓库与 tag 发布流程见[发布文档](release.zh.md)。

## 运行前提

- MySQL 8.x，数据库账号需要连接、读写以及 `llm_call_index` 的 AutoMigrate 权限；
- 如需详情归档，准备一个 S3 兼容 bucket 及具有 Put/Get/Head 权限的凭据；默认正文直连模式还要求浏览器可达 public endpoint，并为管理端 origin 配置 CORS；

## 生产部署配置示例

以下均为示例占位符，不含真实 secret。MySQL DSN、管理端密码、入站 API Key 和上游密钥仍放在挂载的 YAML 中。

### 通用生产 env 清单

```bash
# 官方镜像已默认设置 ENV NANOLLM_CONFIG=/config.yaml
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

### 典型部署一：本地 MinIO 单 endpoint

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

### 典型部署二：腾讯 COS 内网直连 + 公网签名双 endpoint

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

将两个 endpoint 和 bucket 替换为实际值。public endpoint 的 scheme、host、port、path 均可与内部 endpoint 完全不同，但必须能从浏览器访问，接受精确公网 host/path 及所选 bucket 寻址方式的 SigV4，并对正文 GET 请求返回允许管理端 origin 的 COS CORS 头。nanollm 直接通过 public client 签名，不会先签内网 URL 再改写。纯内网 endpoint 不需要浏览器 CORS，因为浏览器只访问 public endpoint。

### 典型部署三：Cloudflare R2 或腾讯 CDN + public base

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

### 阿里云 OSS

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

### publicBaseURL、publicEndpoint、publicRead 与签名语义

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

### 正文直连所需的浏览器 CORS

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

如果 provider 和浏览器侧 CDN 都无法提供所需 CORS 响应，再启用[可选流式正文代理](admin.zh.md#管理端按需读取与正文投递)；默认直连模式下，开启代理不能替代 public endpoint 配置。

## 对象生命周期与保留策略

**生命周期由对象存储 provider 执行，nanollm 应用没有 TTL、定期清理或 prune。** bucket lifecycle 也不会删除 MySQL `llm_call_index`；对象到期后索引仍在，详情读取会变为 404 `s3_missing`。

以下示例使用 `s3.prefix: nanollm`，所以规则前缀是：

```text
nanollm/calls/
nanollm/files/
```

必须替换为实际 prefix。若 prefix 为空，则分别使用 `calls/` 和 `files/`。**30 天仅为示例，不是应用默认值或合规建议**；请按审计、隐私和成本要求选择，并先在测试 bucket 验证。

### 去重附件与版本控制警告

- `files/{sha256}` 跨调用共享且没有引用计数。旧调用首次上传的附件可能被新调用继续引用；复用时不会刷新对象创建时间。
- 因此独立按时间清理 `files/` 可能使仍保留 `calls/` 详情的新调用丢失附件。可让附件保留期长于调用详情，或接受归档不完整；不要把生命周期规则理解为引用感知 GC。
- 开启版本控制后，仅过期 current version 可能只产生删除标记并保留 historical/noncurrent versions，存储不会按预期释放。需要同时配置非当前版本过期和删除标记清理，并核对 provider 语义。

### 腾讯云 COS XML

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

### 阿里云 OSS XML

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

### MinIO `mc ilm rule add`

官方文档：

- [Automatic Object Expiration](https://docs.min.io/aistor/administration/object-lifecycle-management/create-lifecycle-management-expiration-rule/)
- [`mc ilm rule add` 命令参考](https://docs.min.io/aistor/reference/cli/mc-ilm-rule/mc-ilm-rule-add/)

先使用 `REPLACE_ME` 凭据配置 `myminio` alias，再执行：

```bash
mc ilm rule add myminio/nanollm --prefix "nanollm/calls/" --expire-days 30
mc ilm rule add myminio/nanollm --prefix "nanollm/files/" --expire-days 30
```

版本控制场景请继续查阅官方 `--noncurrent-expire-days`、`--expire-delete-marker` 等参数。配置 lifecycle 的账号需要 provider 的生命周期管理权限；仅有运行时 Put/Get 权限不一定足够。
