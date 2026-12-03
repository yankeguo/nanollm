# 存储

[English](storage.md) · [返回 README](../README.zh.md)

## MySQL slim 索引与 S3 详情归档

### `llm_call_index` 完整字段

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

### 升级前备份与旧表边界

> **部署前必须备份 MySQL，尤其是旧 `llm_calls`、`llm_files`、`llm_call_files`。当前版本不会把旧数据迁移到新表或 S3。**

当前实现的边界是：

1. 只对 `llm_call_index` 执行 AutoMigrate。
2. 旧 `llm_calls`、`llm_files`、`llm_call_files` **不 AutoMigrate、不读取、不迁移**。新管理端不会展示其中的历史 Usage、Calls、指标或详情。
3. 验证新版本且确认备份可用后，由用户自行 DROP 旧表。先停止所有旧实例；可参考顺序：`DROP TABLE llm_call_files; DROP TABLE llm_calls; DROP TABLE llm_files;`。
4. **回滚只能回滚镜像**，不能视为 schema/数据兼容回滚。旧代码不能读取新 `llm_call_index`，也不能读取 S3 详情，因此新版本产生的数据不会出现在旧管理端。需要用旧镜像检查时，必须保留旧表和备份。
5. 当前应用没有旧表迁移、历史指标回填或应用侧定期 prune；MySQL 索引和 S3 对象的保留策略由运维分别管理。

对**已存在的 `llm_call_index`**，`created_at datetime(3)` 与整数类型对齐需要 `ALTER TABLE`，修改 Go tag 本身不会回填或改写历史。AutoMigrate 可能在启动时执行这些 ALTER，但不保证零停机：具体取决于 MySQL 版本、表大小和原 schema，可能持有 metadata lock、重建/复制表、占用额外磁盘并阻塞写入。部署前必须备份，在受控维护窗口执行（或先手工执行等价 SQL），再用 `SHOW CREATE TABLE llm_call_index` 核对。既有秒级时间值会保留并显示 `.000` 毫秒；提高精度不会追溯消除旧数据在同一秒内的排序并列。

### 对象布局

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

- `request.txt` / `response.txt` 是 `text/plain; charset=utf-8` 的归档 transcript；空 body 不写对应对象。SSE/NDJSON 保留原始字节，不做 JSON 字符串编码或 delta 合并。历史 `request.json` / `response.json` 对象不再读取，对应详情面板显示友好的“不可用”提示；若早期 rc 版本遗留过 JSON 字符串编码的 `.txt` 对象，可使用 `scripts/decode-detail-text`（通过 `S3_*` 环境变量）进行检查与修复。
- 调用级 `files/{seq}-{sha}-{name}` 是 **JSON 描述符，不是附件字节**。描述符包含 `sha256`、`mime_type`、`size`、`name`、`key`、`file_key`。
- **真实附件字节只在内容寻址的 `files/{sha256}` 保存一份**，跨调用按 SHA256 去重；调用级描述符引用它。系统不维护引用计数，也没有应用侧附件 GC。
- `meta.json` 包含 slim `call` 和 `files` 描述符数组，最后写入，作为调用级 manifest/commit mark。之前任一步失败都可能留下部分对象。详情读取始终以该 manifest 为完整性边界，而不是以提示性的 `s3_missing` 标志为准。
- data URL、Anthropic base64 source、OpenAI audio / `b64_json`、System One 图片资源等可在归档副本中提取为附件，归档 JSON 原位置变为 `<file:{sha256}>`。
- 流式 `sse`/`ndjson` 响应以及大于 **16 MiB − 1 字节（16,777,215 字节）**（即达到 16 MiB）的归档体跳过附件提取；解码后小于 **32 字节**的 payload 不提取，单个解码后大于 16,777,215 字节的文件保留在归档 JSON 中。

### 流式上传、gzip 与透穿保证

request/response 文本通过 S3 `PutObject` 流式上传。未压缩大小达到 `gzip_threshold` 时压缩后上传。大于 **16 MiB − 1 字节**的响应会从内存日志落入专用 `nanollm-spool` 临时目录中权限为 0600 的文件，再**完整流式上传，不截断正文**。例外是可触发故障转移的灾难性 **502/503/504** 响应：为了及时尝试下一个供应商，最多只读取并归档 **256 KiB** 上游错误正文；启动时会在归档 worker 启动前 best-effort 清扫该目录的崩溃残留，正常清理及清理失败都会记录日志，代理响应不受影响。SSE/NDJSON 原始字节直接流向文本对象，不经过 JSON 字符串转换。slim 索引同步提交后，对象归档由单 worker、64 个调用容量的有界队列执行；队列满时施加背压，优雅关闭会在在途请求结束后 drain 已接收任务。worker 在归档尝试结束后删除临时文件。大 JSON 的 usage 字段通过增量扫描从文件提取，不把整个响应读回内存。

未知长度、不可 seek 的上传流会先通过临时文件测量，再携带 `Content-Length` 上传，以兼容 MinIO 等拒绝未知长度请求的 provider；该过程不把 body 整体读入内存，请求结束后删除文件。未知长度 JSON 也先测量再判断 gzip 阈值，小流不会被无条件压缩。

默认直连模式下，浏览器根据标准 HTTP `Content-Encoding` 透明解压 gzip；可选代理由对象存储 reader 透明解压 `gzip` / `x-gzip`，再流式写给浏览器，不缓冲整个正文；正文流式路由没有整包预览缓冲或预览大小上限。

- 默认阈值 **1 MiB（1048576 字节）**；
- `0` **禁用 gzip**；
- request/response 的 gzip 对象设置 `Content-Type: text/plain; charset=utf-8` 和正确的 `Content-Encoding: gzip`；内部 `meta.json` 与附件描述符仍为 `application/json`；
- 未压缩对象不会声明 gzip；
- 内容寻址附件不走 JSON gzip 逻辑。检测/客户端提供的 MIME 会收敛到安全 inline 媒体白名单（指定图片/视频类型、`audio/*`、PDF）；其他所有类型（包括 SVG、HTML、text、未知媒体）统一存为 `application/octet-stream`，并设置 `Content-Disposition: attachment`。

**这些操作只针对归档副本。上游响应字节向 LLM 客户端的 pass-through 不变，归档过程也不会把客户端响应改写成附件 URL。** public/presign URL 仅用于管理端存档展示和下载。

### 写入顺序与 S3 故障语义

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
