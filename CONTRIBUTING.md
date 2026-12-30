# Contributing to xMochi

Thanks for helping improve xMochi. Please follow the [Code of Conduct](CODE_OF_CONDUCT.md) and report security issues as described in [SECURITY.md](SECURITY.md), not in public issues with sensitive details.

## Development environment

- Go 1.26 or newer (`go.mod` declares `go 1.26`; the project uses only the Go standard library and has no third-party module dependencies or `go.sum`).
- Git for the Git integration tests and normal repository work.
- Optional `python3` for some external-interpreter test fixtures; those fixtures skip where a real `python3` is unavailable, and Windows has native PowerShell fixture coverage for equivalent paths.

## Build, vet, and test

From the repository root:

```sh
go build ./...
go vet ./...
go test ./... -count=1
```

CI (`.github/workflows/ci.yml`) runs on `ubuntu-latest`, `macos-26-intel`, and `windows-latest`:

- `go build ./...` and `go vet ./...` on all three runners;
- `go test ./... -count=1` on Linux (default timeout), and `go test ./... -count=1 -timeout 15m` on macOS and Windows;
- `sh -n install.sh` on non-Windows runners and PowerShell parser validation of `install.ps1` on Windows;
- on Linux, `go run ./scripts/release check-tag v0.0.0`, then `build --tag v0.0.0 --out <dir>` and `verify --tag v0.0.0 --dir <dir>` for six-target release asset verification.

Use `go test ./cmd/xmochi ./internal/... -run <pattern> -count=1` for focused work while iterating, then run the full suite before submitting a PR.

## Making changes

- Keep changes focused and include tests that correspond to the behavior change. Tests must use `t.TempDir()` and isolated temporary directories/synthetic Git repositories; do not read the real `HOME`, real user configuration/cache directories, real keys/credentials, or external networks. Update or service tests use loopback or `file://` fixtures.
- Do not include internals or private materials such as local `docs/requirements` files, private service names, credentials, tokens, or real user paths in public commits, issues, or PRs. The public repository does not accept private materials or real credentials.
- User-facing documentation lives in `README.md`, `README.en.md`, `docs/usage.md`, `docs/usage.en.md`, and `CHANGELOG.md`; keep Chinese and English structure, commands, versions, exit codes, and links consistent when behavior changes. Example scripts live in `examples/quickstart.sh` and `examples/quickstart.ps1` and must remain isolated from real user state.
- Keep changes aligned with the current Go-standard-library and local-first boundaries; do not claim workflows, release channels, or automation that do not exist in this repository.

## Before opening an issue or PR

- Search existing issues and PRs first; use the provided issue forms for reproducible bugs and focused feature requests. For security issues, follow [SECURITY.md](SECURITY.md) and do not paste vulnerability details, credentials, tokens, or sensitive paths into a public issue.
- In a PR, fill in the summary, related issue, exact verification commands and results, and any unverified scope or platform limitations (for example, a Windows PowerShell change not natively executed in your environment). Note documentation or changelog updates and confirm that no secrets/credentials/private data are included.
- Keep PRs reviewable; explain any deliberately unchanged boundaries or follow-ups.

## Maintainer release checklist

Formal versions follow `vX.Y.Z` tags. Pushing a formal tag triggers `.github/workflows/release.yml`: the verify job validates the tag, builds and verifies all six assets and `checksums.txt`; the publish job creates a draft Release, uploads assets, verifies the draft has the expected seven files, and only then publishes the formal Release. A failure after draft creation deletes the draft; an existing Release for the tag is refused rather than modified.

Local release tooling uses the same script (run from the repository root; tags must be formal `vX.Y.Z` without prerelease/build metadata):

```sh
go run ./scripts/release check-tag vX.Y.Z
go run ./scripts/release build --tag vX.Y.Z --out dist
go run ./scripts/release verify --tag vX.Y.Z --dir dist
```

## 中文摘要

- 开发环境：Go 1.26+、Git，部分测试夹具可选 `python3`；项目仅使用 Go 标准库。
- 常用命令：`go build ./...`、`go vet ./...`、`go test ./... -count=1`；CI 在 `ubuntu-latest`、`macos-26-intel`、`windows-latest` 运行，macOS/Windows 测试超时设为 15m。
- 测试须使用 `t.TempDir()` 与隔离临时目录/合成 Git 仓库，不读取真实 HOME、配置/缓存、密钥或外网；改动应配套对应测试。
- 不要在公开 Issue/PR 中包含 `docs/requirements` 等内部资料、私有信息、真实凭据或令牌；安全报告按 [SECURITY.md](SECURITY.md) 处理。
- 行为变化时同步更新中英文 README/使用文档与 `CHANGELOG.md`，并保持两份文档的命令、版本、退出码和链接一致。
- 正式 `vX.Y.Z` tag 触发 Release 工作流（先构建校验，再发布；失败清理 draft）；本地可用 `go run ./scripts/release check-tag|build|verify` 校验。
