# Release

[中文](release.zh.md) · [Back to README](../README.md)

## Docker / releases

The same image is published to all three registries:

- `docker.io/yankeguo/nanollm`
- `ghcr.io/yankeguo/nanollm`
- `quay.io/yankeguo/nanollm`

Both Docker Hub and Quay use `yankeguo` as the login username and image namespace. Quay may create `quay.io/yankeguo/nanollm` as **private** on the first push; to allow anonymous pulls, change the repository visibility to **public** in its Quay settings, or use an authenticated pull. Changing visibility does not affect existing tags.

Pushing a tag matching `v*.*.*` triggers `.github/workflows/release.yml`; branch pushes and other tag shapes never publish images. Matching tags must still be valid semantic versions. Each registry receives the following tags:

| Git tag | Image tags |
|---|---|
| `v0.2.0` | `0.2.0`, `0.2`, `latest` |
| `v0.2.0-rc.1` | `0.2.0-rc.1` |
| `v1.2.3` | `1.2.3`, `1.2`, `1`, `latest` |
| `v1.2.3-rc.1` | `1.2.3-rc.1` |
| `v2.0.0-beta.2` | `2.0.0-beta.2` |

Prereleases never move the minor, major, or `latest` aliases. Non-prereleases from v1 onward also move the major alias; v0.x releases do not. The early v0.1.0 release published a `0` alias, which remains published as a historical tag; v0.x releases after this workflow fix no longer generate `0`. Images currently target `linux/amd64`.

```bash
git tag vX.Y.Z
git push origin vX.Y.Z
```

### Release credentials

Only two repository Actions secrets are required (each command prompts for the value, so it is not saved in shell history):

```bash
gh secret set DOCKERHUB_TOKEN -R yankeguo/nanollm
gh secret set QUAY_TOKEN -R yankeguo/nanollm
```

| Secret | Purpose |
|---|---|
| `DOCKERHUB_TOKEN` | Docker Hub personal access token with permission to push as `yankeguo` |
| `QUAY_TOKEN` | Quay token with permission to push to `yankeguo/nanollm` |

GHCR uses the workflow's automatic `GITHUB_TOKEN`; no additional PAT is required. The release job explicitly grants that token `contents: read` and `packages: write`, which are sufficient for GHCR pushes without changing the repository-wide default workflow permission. Only if GitHub rejects the GHCR push should you check **Settings → Actions → General → Workflow permissions**, or alternatively store a PAT with `write:packages` as a repository secret and use it for the GHCR login.

Reproducibility note: the workflow currently references Actions by floating major versions rather than immutable commit SHAs. Pinning them to SHAs would provide stricter supply-chain reproducibility, but is not done here.
