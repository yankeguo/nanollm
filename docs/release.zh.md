# 发布

[English](release.md) · [返回 README](../README.zh.md)

## Docker 镜像与发布

镜像发布到：

- `docker.io/yankeguo/nanollm`
- `ghcr.io/yankeguo/nanollm`
- `quay.io/yankeguo/nanollm`

Docker Hub 和 Quay 使用 `yankeguo` 命名空间，分别通过 Actions secrets `DOCKERHUB_TOKEN`、`QUAY_TOKEN` 登录；GHCR 使用工作流自动提供的 `GITHUB_TOKEN`。Quay 首次创建的仓库可能是 private，需要匿名拉取时应在 Quay 设置中改为 public。也可以使用认证拉取；修改可见性不会影响已有 tag。

只有符合 `v*.*.*` 且为有效 semver 的 tag push 会触发 `.github/workflows/release.yml`。分支 push 和其他形状的 tag 不会发布镜像。每个仓库收到的 tag 如下：

| Git tag | 镜像 tag |
|---|---|
| `v0.2.0` | `0.2.0`、`0.2`、`latest` |
| `v0.2.0-rc.1` | `0.2.0-rc.1` |
| `v1.2.3` | `1.2.3`、`1.2`、`1`、`latest` |
| `v1.2.3-rc.1` | `1.2.3-rc.1` |
| `v2.0.0-beta.2` | `2.0.0-beta.2` |

正式版生成完整版本、major.minor 和 `latest`，v1 起还生成 major；预发布版只生成完整预发布 tag，不移动别名。早期 v0.1.0 发布过的 `0` 别名作为历史 tag 保留；修复工作流之后，v0.x 不再生成 `0`。当前镜像目标为 `linux/amd64`。

```bash
git tag vX.Y.Z
git push origin vX.Y.Z
```

### 发布凭据

只需要两个仓库 Actions secrets；每条命令都会交互提示输入值，因此 secret 不会进入 shell history：

```bash
gh secret set DOCKERHUB_TOKEN -R yankeguo/nanollm
gh secret set QUAY_TOKEN -R yankeguo/nanollm
```

| Secret | 用途 |
|---|---|
| `DOCKERHUB_TOKEN` | 有权以 `yankeguo` 身份推送的 Docker Hub personal access token |
| `QUAY_TOKEN` | 有权推送到 `yankeguo/nanollm` 的 Quay token |

GHCR 使用工作流自动提供的 `GITHUB_TOKEN`，不需要额外 PAT。发布 job 显式授予该 token `contents: read` 和 `packages: write`，足以推送 GHCR，无需修改仓库级默认 workflow 权限。只有 GitHub 拒绝 GHCR push 时，才需要检查 **Settings → Actions → General → Workflow permissions**；也可以把具有 `write:packages` 的 PAT 存为仓库 secret，并用它登录 GHCR。

可复现性说明：当前工作流按浮动 major 版本引用 Actions，而不是不可变 commit SHA。固定为 SHA 能提供更严格的供应链可复现性，但当前尚未这样做。
