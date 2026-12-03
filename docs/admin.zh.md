# 管理端

[English](admin.md) · [返回 README](../README.zh.md)

## 认证与传输安全

登录失败限流是**每个 Server 一个全局失败槽（容量 1）**：错误凭据持槽并等待 1 秒后返回 401，持槽期间的额外错误登录立即返回 **429 `too many failed login attempts`**；成功登录不受限，失败路径最多只有一个睡眠 goroutine。该限流完全不读取 `RemoteAddr`、`X-Forwarded-For` 或其他客户端 IP 头，不信任可伪造的 XFF。

管理端会话缺失或过期时，普通 HTML 导航 302 到 `/login`，`Accept: application/json` 请求则返回 **401 JSON**，前端会跳转登录页，不会把登录 HTML 当 JSON 或正文。`POST /logout` 需要有效会话并校验浏览器来源：请求带 `Origin` 时，其 host 与 scheme 必须精确匹配请求 Host 与预期协议（TLS，或可信的 `X-Forwarded-Proto: https`），且该校验是决定性的——`Sec-Fetch-Site: same-site` 不能否决已通过校验的 `Origin`；`Origin` 缺失时（老浏览器、非浏览器客户端）才回退到 `Sec-Fetch-Site` 严格白名单，只接受 `same-origin`、`none` 或缺失该头，因此无 `Origin` 的 `same-site`/`cross-site` 请求仍被拒绝。只有已认证管理端响应才把选用的 S3 public origin 加入 CSP 的 `img-src`、`media-src`、`connect-src`；`/login` 和未登录跳转不暴露该 origin。包含分号、逗号、空白、引号或反斜杠的 origin 会被拒绝，不会插值进 CSP。

HTTPS 部署中，仅当请求使用 TLS，或 `X-Forwarded-Proto` 是单值 `https`（**大小写不敏感**），且请求 Host 不是 `localhost`、`.localhost` 子域或 loopback IP 时，nanollm 才设置 **`Strict-Transport-Security: max-age=31536000`**。明文 HTTP 与 localhost/loopback 不设置 HSTS，也不添加 `includeSubDomains` 或 `preload`。反向代理后只允许可信代理设置或覆盖 `X-Forwarded-Proto` 并透传原始请求 Host；这与 Secure Cookie 判定共享同一信任边界，不能把客户端任意提供的 XFP 直接转发给 nanollm。

## 管理端路由与渲染

| 路径 | 认证 | 行为 |
|---|---|---|
| `GET /` | 无 | 302 到 `/usage` |
| `GET /login`、`POST /login` | 登录页公开 | 管理员登录；全局失败槽持槽 1 秒，期间额外错误登录立即 429 |
| `POST /logout` | Cookie | 清除会话 |
| `GET /usage` | Cookie | Usage 表格与 Chart.js 图表；`Accept: application/json` 返回与 HTML 初始数据相同的 `PageData` |
| `GET /calls` | Cookie | 默认最近 **7 天**；slim 索引数字 `page=N` 分页及旧 `before`/`after` 游标，支持 `Accept: application/json` 局部导航 |
| `GET /calls/{id}` | Cookie | 只读 `meta.json`，返回元数据与正文/附件 URL，不返回 request/response 正文 |
| `GET`/`HEAD /calls/{id}/request` | Cookie | 可选 `s3.detail_proxy` 根路径流式 request 正文（`HEAD` 直接返回 200 与头信息，不读取 S3）；代理关闭时为 404 |
| `GET`/`HEAD /calls/{id}/response` | Cookie | 可选 `s3.detail_proxy` 根路径流式 response 正文（`HEAD` 直接返回 200 与头信息，不读取 S3）；代理关闭时为 404 |
| `GET /files/{sha}` | Cookie | 302 到 public/presign 附件 URL |
| `GET /static/` | 无 | 自托管、内容哈希的静态资源，不含 secret；仅哈希文件使用 immutable 缓存，目录与缺失回退资源 404 且不缓存为 immutable |

> **Calls 分页与筛选语义：默认滚动最近 7 天。Usage 与 Calls 共用 `range`（`24h`、`7d`、`30d`、`90d`、`custom`，`/calls` 额外支持 `all`）、`from`/`to`、`tz`（IANA 时区，默认 `UTC`）、`model`、`provider`、`api_key` 和 `outcome`（`ok`、`error`、`canceled`、`no_response`）。无偏移量的 `from`/`to` 按 `tz` 解析，而 SQL 图表分桶（≤48h 按小时、≤62 天按天、更长按周）始终按 UTC 分组；`/usage` 自定义跨度上限为 366 天，筛选下拉最多返回 200 个去重项。Calls 每页 50 条：数字 `page=N` 分页执行一次筛选后的 COUNT，并只在距首端或末端 10,000 行以内使用 LIMIT/OFFSET，因此首页和末页始终可直达。显式 `?offset=` 与极深中段的数字跳页返回明确 400；旧 `before`/`after` ULID 游标继续提供无 COUNT、无 OFFSET 的 keyset 深翻页。**

Go template 只执行 `web/view/app.html`，输出 HTML 骨架、**初始为空的 `#app`** 挂载点和 inert `<script type="application/json" id="nanollm-data">` 初始 `PageData`。`login`、`calls`、`usage`、`detail` 四个 Preact entry 分别把数据**客户端渲染（CSR）**到空挂载点；服务端没有已渲染页面 markup 可供 hydrate。页面和复用视图位于 `web/src/pages/`、`web/src/components/`。普通导航得到 HTML，带 `Accept: application/json` 的请求得到同一份页面 JSON。由于 HTML 内嵌 `PageData`，其字节数随数据变化；某个 fixture 的 HTML 字节数不是通用大小上限。

Usage/Calls 的筛选和 Calls 分页使用局部 fetch 更新当前页面，配合 `history.pushState` / `popstate` 保留前进后退行为，**不进行全页刷新**。esbuild 将 TS/TSX entry 打包为浏览器 IIFE，PostCSS 编译 Tailwind 4 的 `main.css`，JS/CSS 都输出为 `web/dist` 下的 `[name]-[hash]` 文件，并继续通过 `go:embed` 嵌入 Go 二进制、由 `/static/` 提供。

管理 Cookie 名为 `nanollm_admin`，内容是 HS256 JWT，HttpOnly、SameSite=Lax、有效期 12 小时；TLS 或 `X-Forwarded-Proto: https` 时设置 Secure。签名密钥来自 `admin.secret_key`；为空时使用启动时生成的内存随机 key，重启后旧会话失效，生产环境应显式配置稳定随机值。

## 管理端按需读取与正文投递

- `/usage` 和 `/calls` 列表只查 MySQL，不批量读取 S3。
- 打开 `/calls/{id}` 时，服务端只读取小型 `meta.json` manifest。管理端 HTML 中的初始 JSON 和 `Accept: application/json` 响应都只包含 slim 元数据、附件描述符以及 request/response/附件 URL，**不包含 request/response 正文**。
- manifest 不存在，或该记录没有可用详情存储时，返回 **404 `s3_missing`**；存储的 `meta.json` 大于管理端 **4 MiB** 读取上限时返回 **413 `stored object exceeds admin read limit`**；manifest JSON 损坏返回 **500 `invalid metadata`**；其他元数据读取或 URL 签名失败返回 **502 `object storage unavailable`**。
- 默认 `s3.detail_proxy=false`：`request_url`、`response_url` 是 public/presign 对象存储 URL。浏览器分别获取 request 和 response，各自维护独立 loading/error 状态，跨域 fetch 使用 `credentials: "omit"`，不会携带管理端 Cookie；gzip 由浏览器按标准 HTTP 行为透明解压。
- 某个正文直连 GET 返回 **403** 时，该正文会使用 `Accept: application/json` 重新请求 `/calls/{id}`，取得刷新后的元数据和 URL，并且**仅重试一次**；request/response 并发刷新共享同一个 in-flight 元数据请求，组件卸载会 abort 正文 fetch。持续的对象存储错误或 CORS 失败只显示在对应正文面板。前端始终结构化展示 request JSON，并独立按内容把 response 探测为 JSON、SSE 事件块、NDJSON 行或纯文本（`response_mode` 仅作提示）；畸形事件保留原始文本。预览统一采用 **4 MiB** 阈值，复制始终保留完整正文，超限可显式展开；阈值内（或展开后）的有效 JSON 使用带语法高亮的虚拟行渲染，超长字符串和纯文本使用虚拟行，流视图自动合并连续 delta、展示 5 类事件统计并每批渲染 **100 个显示块**，避免大正文一次生成巨额 DOM 或整段文字布局任务。
- 附件不会被 JavaScript fetch 进内存：图片、视频、音频分别通过 `<img>`、`<video>`、`<audio>` 直链加载（图片支持点击打开灯箱大图），所有附件均提供 `<a download>` 打开/保存直链。
- `/files/{sha}` 是**登录后的 302 redirect**，跳转到同一类对象存储 URL；nanollm 不代理附件字节。浏览器最终能否读取还取决于对象存在性、URL 有效期和 bucket 策略。

`S3_DETAIL_PROXY=true` 或 YAML `s3.detail_proxy: true` 是仅在无法配置浏览器 CORS 时使用的可选回退。启用后，正文 URL 改为 Cookie 认证的**根路径** `GET /calls/{id}/request` 和 `GET /calls/{id}/response`，不是 `/admin/api/...`。nanollm 读取并透明解压对象后以 `Content-Type: text/plain; charset=utf-8` 流式返回，不缓冲整个正文，也没有整包预览缓冲或预览大小上限；这些路由上的对象缺失为 404，其他对象存储失败为 502。

代理**默认关闭**。启用后 request/response 正文会再次经过 nanollm，消耗服务器带宽和连接资源；能够配置 public endpoint 与 CORS 时，应优先使用默认的对象存储直连。
