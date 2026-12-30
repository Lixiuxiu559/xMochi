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

在已配置并在本机授权的项目根运行 `xmochi check`。首次接入见[维护者一次设置](docs/usage.md#维护者一次设置)，免克隆演示见[示例脚本](docs/usage.md#示例脚本获取位于-main不在-v030-标签内)。

支持可选的 SonarQube 集成与同仓多 Worktree，详见[使用指南](docs/usage.md)。

## 升级

运行 `xmochi update`。

## 文档与社区

[使用指南](docs/usage.md) · [贡献指南](CONTRIBUTING.md) · [行为准则](CODE_OF_CONDUCT.md) · [安全报告](SECURITY.md) · [变更记录](CHANGELOG.md) · [Releases](https://github.com/Lixiuxiu559/xMochi/releases) · [MIT 许可证](LICENSE)
