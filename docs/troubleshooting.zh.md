# 排障

[English](troubleshooting.md) · [返回 README](../README.zh.md)

## 管理端与存储

常见现象：

- **启动 WARN 且没有详情**：检查是否完全未配置 S3；这是可用的仅索引降级。
- **启动直接退出**：检查启用 S3 后四个必填值、URL、布尔值、TTL、gzip 阈值和 prefix；部分配置是 fail-fast。
- **调用成功但 `s3_missing=true`**：上游调用仍按自身状态归类；检查对象存储网络、权限和 bucket，不要把该标记当作上游失败。
- **详情初始请求 404**：索引存在但 `meta.json` 不存在，或该记录没有配置详情存储；也可能是 provider lifecycle 已删除对象。代理正文路由的对象缺失同样为 404；默认直连正文则由浏览器直接显示 provider 状态。
- **详情初始请求 413**：存储的 `meta.json` 大于 4 MiB 管理端读取上限；这不是正文大小限制。
- **详情初始请求 500 `invalid metadata`**：`meta.json` 读取成功但 JSON 损坏，不代表对象不存在。
- **详情初始请求/代理 502**：对象存储读取或 presign 失败，不等同于对象不存在；默认直连正文失败不会由 nanollm 改写成 502。
- **并发错误登录返回 429**：已有一个错误登录持有全局 1 秒失败槽，这是预期行为；限流不根据 XFF/客户端 IP 分桶。
- **登出返回 403 `cross-site logout rejected`**：带 `Origin` 时其 host/scheme 与请求 Host、预期协议不一致；或没有 `Origin` 且 `Sec-Fetch-Site` 为 `same-site`/`cross-site`。已通过校验的 `Origin` 优先且已足够；浏览器把同站表单 POST 标成 `Sec-Fetch-Site: same-site` 时不再拦截。反向代理场景检查是否透传原始 `Host`，以及可信代理提供的 `X-Forwarded-Proto` 是否为 `https`。
- **本地 HTTP 没有 HSTS**：预期行为；需要 TLS 或可信的单值 XFP=https（大小写不敏感），且 Host 不能是 localhost/.localhost/loopback。
- **正文直连 403**：浏览器会重新获取详情元数据并仅重试一次，以处理过期 presign；重复 403 仍需检查对象策略、签名、CDN 行为或 TTL，不会无限重试。
- **正文 CORS/preflight 失败**：在浏览器实际访问的 bucket、CDN 或自定义域名上配置 CORS，而不是只配置内部 endpoint；public endpoint 可达、对象授权与 CORS 缺一不可。
- **附件签名失效**：确认浏览器收到的 host/path 与签名时完全一致，不要签后替换 host 或改写 path；同时检查 TTL。public base 模式签名的是精确 base+key，不会补 bucket。
- **普通 CDN 返回 403 且 `public_read=false`**：普通 CDN 不会验证 SigV4；公开 CDN 应改为 `public_read=true` 并正确配置公开访问与 origin，或将 base 换成支持精确 URL 签名的 S3 兼容端点。
- **公开直链 403**：`public_read=true` 不会自动开放 bucket 或 CDN；public endpoint 直链需公开读策略，CDN 直链需 CDN 公开访问及正确的 origin 权限。
- **bucket 路径缺失或重复**：base 模式不自动添加 bucket，public endpoint 模式才按 path-style/virtual-host 做 bucket 寻址；检查 base 路径及 CDN origin/path 映射。virtual-host 的 `public_endpoint` 若已以 `<bucket>.` 开头，会在启动时被拒绝；需要 bucket host 时应把完整 host 放进 `public_base_url`，而 `public_endpoint` 始终保持服务 endpoint。path-style 下 bucket 由 SDK 加入对象 URL 路径，不是要求把 bucket 手工写进 endpoint。
- **host 中 bucket 重复并报 `ERR_CERT_COMMON_NAME_INVALID`**：浏览器 URL 出现了 `<bucket>.<bucket>.<endpoint>`。把 `public_endpoint` 改为服务 endpoint（腾讯云 COS 为 `https://cos.<region>.myqcloud.com`），或把完整 bucket host 放进 `public_base_url`；启动校验会拒绝该错误配置。
- **浏览器无法访问继承的附件 URL**：不要依赖仅内网可达的 `S3_ENDPOINT`，显式设置完整独立的 `S3_PUBLIC_ENDPOINT` 或 `S3_PUBLIC_BASE_URL`。
- **lifecycle 后 MySQL 行仍在**：这是预期行为，provider 只清理对象，不清理索引。

## 代理与指标排障

- **已配置的模型返回 404**：检查请求路径与该模型 `providers[].protocols` 是否匹配对应协议（nanollm 不做跨协议转换），参见[架构与请求处理](architecture.zh.md)。
- **压缩请求返回 415 / 400 / 413**：仅支持单层 `gzip`/`x-gzip`/`zstd`（否则 `415`），压缩数据损坏返回 `400`，编码或解码后超过 64 MiB 返回 `413`。
- **429 或 500 未故障转移**：符合预期的 cache-preserving 策略；仅在取得可用响应前的传输失败或 HTTP `502`/`503`/`504` 时切换供应商。
- **流式调用的 `output_speed` 为 0**：要求 HTTP 2xx、复制无错误、`output_tokens > 0`、存在首 token、无流内错误事件、存在标准完成标记（`[DONE]`、`message_stop`、`response.completed` 或 `"done":true`），且首 token 到完成标记间隔不少于 10 ms。参见[存储](storage.zh.md)与[配置](configuration.zh.md)。
