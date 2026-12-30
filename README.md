# xMochi（墨尺）

[English](README.en.md) | 简体中文 | [使用指南](docs/usage.md)

xMochi（墨尺）在本地运行项目已有的代码检查，帮你找出这次改动新增和修复的问题。

## 安装

macOS / Linux：

```sh
curl -fsSL https://raw.githubusercontent.com/Lixiuxiu559/xMochi/main/install.sh | sh
```

Windows（PowerShell 5.1+）：

```powershell
powershell -c "irm https://raw.githubusercontent.com/Lixiuxiu559/xMochi/main/install.ps1 | iex"
```

无需安装 Go 或手动创建目录。若终端找不到 `xmochi`，按安装提示设置 PATH，在当前终端运行 `xmochi version` 确认。安装器源码：[install.sh](install.sh) / [install.ps1](install.ps1)，审阅与安装说明见[使用指南](docs/usage.md)。

## 使用

在项目根运行 `xmochi init`（交互终端）：确认前只做静态扫描，不运行 Git/检查工具、不写文件；审阅精确 argv、工具身份、输入范围与写入计划后输入 `y`/`yes`（默认 No）才在一次事务中写入配置与受保护信任/登记；随后运行 `xmochi check --full`。Go 项目含 `.go` 文件时内置 `gofmt -l` 格式检查（仅检查 Go 文件，不代替测试或覆盖率）；只有 `go.mod` 而无 `.go` 文件时会说明无适用 Go 格式检查并提供“仅生成可编辑骨架”选择；含 `.go` 的 Go 项目也可输入 `s`/`skeleton` 明确选择只写骨架（不授权/不执行）。自定义项目/骨架补齐规则/脚本后再次 `init` 授权，再运行 `check --full`。若上次事务中断，默认预览/拒绝不会写入，按提示运行 `xmochi init --recover` 或交互确认恢复。

在已配置并在本机授权的项目根也可直接运行 `xmochi check`；无增量变化时不会执行工具并会提示（文本与 `--json` 的 `notice` 字段），首次完整体检请用 `xmochi check --full`。首次接入与授权边界见[维护者一次设置](docs/usage.md#维护者一次设置)，免克隆演示见[示例脚本](docs/usage.md#示例脚本获取位于-main不在-v030-标签内)。

支持可选的 SonarQube 集成与同仓多 Worktree，详见[使用指南](docs/usage.md)。

## 升级

运行 `xmochi update`。

## 文档与社区

[使用指南](docs/usage.md) · [贡献指南](CONTRIBUTING.md) · [行为准则](CODE_OF_CONDUCT.md) · [安全报告](SECURITY.md) · [变更记录](CHANGELOG.md) · [Releases](https://github.com/Lixiuxiu559/xMochi/releases) · [MIT 许可证](LICENSE)
