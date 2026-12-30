# Security Policy / 安全报告说明

## English

### Current reporting status

- GitHub private vulnerability reporting is currently **not enabled** for this repository, and there is **no dedicated security email address or private vulnerability form**.
- Do **not** paste vulnerability details, credentials, tokens, secrets, or sensitive exploit code into a public Issue or Pull Request.

### How to report

Use GitHub account [@Lixiuxiu559](https://github.com/Lixiuxiu559) as the only current public contact path: open a minimal Issue that mentions the maintainer and asks for a private follow-up channel, without disclosing sensitive details, and wait for the maintainer to arrange a safe next step. If a private channel is later configured, this file will be updated; until then, do not send secrets through public channels.

### Scope

In scope: the xMochi CLI source and official release binaries, `install.sh` and `install.ps1`, release assets and `checksums.txt`, the explicit/automatic update path and update-check cache, and local protected state/credential handling.

Out of scope: third-party SonarQube/SonarScanner or analyzer tools and services, and deployment/network environments you operate. Report those to their respective maintainers.

### What to include (without secrets)

When a private follow-up is arranged, provide the xMochi version (`xmochi version`), OS/architecture, minimal reproduction steps, observed behavior, and redacted logs or paths. Replace tokens, credentials, and private data with placeholders before sharing.

This document describes the current channel and scope only; it does not promise a response time, SLA, or that every report will receive a particular outcome. The latest published formal release is `v0.3.0`. See [CONTRIBUTING.md](CONTRIBUTING.md) and the [Code of Conduct](CODE_OF_CONDUCT.md) for other project interactions.

## 简体中文

### 当前报告入口状况

- 本仓库当前**未启用** GitHub 私密漏洞报告，且**没有专用安全邮箱或私密漏洞表单**。
- 请勿在公开 Issue 或 Pull Request 中粘贴漏洞细节、凭据、令牌、密钥或敏感利用代码。

### 如何报告

当前唯一公开联系途径是通过 GitHub 账号 [@Lixiuxiu559](https://github.com/Lixiuxiu559)：可开启一个不含敏感细节的最小 Issue，提及维护者并请求后续私下方式，等待维护者安排安全的后续步骤。若以后配置了私密渠道，本文件会更新；在此之前不要通过公开渠道发送秘密。

### 覆盖范围

范围内：xMochi CLI 源码与官方发布二进制、`install.sh` 与 `install.ps1`、发布制品与 `checksums.txt`、显式/自动更新路径与更新检查缓存、本机受保护状态与凭据处理。

范围外：第三方 SonarQube/SonarScanner 或分析器工具与服务，以及你自行部署和运营的网络环境；请向相应维护者报告。

### 提供信息（不要包含秘密）

在私下沟通建立后，请提供 xMochi 版本（`xmochi version`）、操作系统/架构、最小复现步骤、实际行为，以及脱敏后的日志或路径。分享前把令牌、凭据与私人数据替换为占位符。

本文件只说明当前入口与范围，不承诺响应时限、SLA，也不承诺每份报告都会得到某种特定结果。当前最新正式 Release 为 `v0.3.0`。其他项目互动见 [CONTRIBUTING.md](CONTRIBUTING.md) 与 [Code of Conduct](CODE_OF_CONDUCT.md)。
