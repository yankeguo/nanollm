# 开发

[English](development.md) · [返回 README](../README.zh.md)

## 运行要求

- Go 1.27.4+（源码运行或构建时）；
- 如从源码构建管理端，先完成 `web/` 下的 bun/TypeScript 前端构建；官方 Dockerfile 已包含该步骤。

## 开发与测试

```bash
(cd web && bun install --frozen-lockfile && bun run typecheck && bun test && bun run build)
go test -race ./...
gofmt -w .
```

`bun test` 使用 happy-dom 运行 Preact 组件、局部导航、详情正文直连/403 重试和格式化测试；前端仍由 esbuild + PostCSS Tailwind 4 构建，并在 Go 构建前嵌入。普通 Go 单元测试不需要外部 MySQL 或对象存储。`NANOLLM_TEST_MYSQL_DSN` 可启用 MySQL Usage series 与 distinct-plan 测试（`TestUsageSeriesMetricAveragesMySQL`、`TestAdminDistinctPlanMySQL`），但 DSN 必须指向**可销毁的 MySQL 8.x 测试库**，因为测试会清空 `llm_call_index`。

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

## 代码结构

| 路径 | 职责 |
|---|---|
| `main.go`、`server.go`、`config.go`、`auth.go` | 启动、优雅关闭、HTTP mux、YAML 校验和入站 API Key |
| `proxy.go`、`failover.go`、`rewrite.go`、`usage.go`、`spool.go` | 有序上游尝试、原始请求/响应转发、usage 检查和大响应落盘 |
| `db.go`、`s3.go`、`s3_config.go`、`files.go` | MySQL slim 索引、对象存储、环境变量覆盖和内容寻址附件 |
| `admin*.go`、`admin_tmpl.go`、`web_static.go` | Cookie 认证管理端、JSON/HTML 页面数据、详情读取和嵌入静态资源 |
| `scripts/` | 运维 CLI：`gen-admin-password`（scrypt 哈希工具）与 `decode-detail-text`（S3 详情文本检查/修复工具） |
| `web/` | bun + Preact/TypeScript 管理端，以及 esbuild/PostCSS/Tailwind 构建 |
