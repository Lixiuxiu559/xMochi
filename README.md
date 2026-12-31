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

无需安装 Go 或手动创建目录；若终端找不到 `xmochi`，按安装提示设置 PATH，运行 `xmochi version` 确认。安装器源码：[install.sh](install.sh) / [install.ps1](install.ps1)，审阅与安装步骤见[使用指南](docs/usage.md#安装升级与卸载)。

## 快速开始

在项目根目录的交互终端中：

1. `xmochi init`：审阅扫描结果、命令、范围、工具身份和写入计划，输入 `y`/`yes` 确认（默认 No；拒绝、EOF 或 Ctrl-C 不写文件）。它生成 `.xmochi/project.json`，并在本机受保护状态目录登记信任与授权。
2. `xmochi check --full`：首次完整体检，真实执行已授权检查。
3. `xmochi check`：日常增量检查；无增量变化时不执行工具。首次或改动配置后请用 `--full` 验证。

升级：`xmochi update`。卸载：`xmochi uninstall`（交互确认后只移除当前可执行文件并保留用户数据；确认共享影响后 `xmochi uninstall --purge` 还会清理当前用户可证明归属的本机 xmochi 状态与缓存），详见[卸载与清理](docs/usage.md#卸载与清理)。

## 检查项与提供方式

当前版本的内置检查只有 Go 格式检查；其他检查不自动发现或内置，需由项目已有工具/脚本输出 `json-v1` 报告：

| 检查内容 | 由谁提供 / 报告 | 如何启用与边界 |
| --- | --- | --- |
| Go 格式（`gofmt -l`） | 内置 `gofmt-v1` 适配器（`gofmt@1`） | 项目识别为 Go 模块、`scope` 内有 `.go` 文件且本机 `PATH` 有 `gofmt` 时，交互 `xmochi init` 会生成 `root-gofmt` 并请求授权；只检查 `.go` 文件，不代替测试或覆盖率。没有 `.go` 文件时不生成该检查，只提供可编辑骨架；缺少 `gofmt` 不会自动安装。 |
| 项目规则、Lint、测试、覆盖率 | 项目工具/脚本，输出 `json-v1` 报告 | 在 `.xmochi/project.json` 的 `checks[]` 配置 `argv`、`report:"json-v1"`、`scope`、`required`、`tests`、`findingExits` 等；规则/脚本依赖可声明 `source`、`inputs`；测试计数由报告 `tests` 提供，指标由 `metrics` 配置/报告提供，产物用 `attachments` 声明；不会自动运行未配置的命令，也不会自动生成测试/覆盖率。`xmochi init` 仅为 Checkstyle/ESLint 提供只读线索，不生成检查、不执行工具、不安装、不写授权。 |
| SonarQube | 可选外部集成：SonarScanner、受信服务/绑定、本机凭据文件与单独授权 | 先 `sonar trust ID ORIGIN`、`sonar bind ID KEY`，放入仅所有者可读的受保护凭据文件；再按需 `sonar authorize /abs/sonar-scanner` 允许普通 `check` 在每次符合条件的运行时自动上传（每次符合条件的运行至多一次），或 `check --remote-scan --scanner /abs/sonar-scanner` 显式扫描。上传后按 CE 任务与质量门禁回读；未信任、未授权或凭据无效时不会上传。详见 [Sonar 接入](docs/usage.md#sonar-接入)。 |

完整配置字段与 `json-v1` 报告格式见[配置字段](docs/usage.md#xmochiprojectjson-主要字段)。

## 检查模式

| 命令 | 行为 |
| --- | --- |
| `xmochi check` | 默认增量模式：使用配置的 `target` 与 `HEAD` 的共同祖先，按提交/暂存/未暂存/未跟踪四层净差和影响范围选择检查；无 Git、目标缺失或无法解析时回退完整检查并在 `scope.reason` 说明；无增量变化时不执行工具。 |
| `xmochi check --staged` | 只检查 Git 索引快照（相对 HEAD），不受未暂存修改影响；非 Git 返回 `git_unavailable`。 |
| `xmochi check --full` | 完整范围检查，不依赖 Git 增量；适合首次接入以及改动配置/授权后的验证。 |
| `xmochi check --base REV` | 以指定单个提交为基线检查。 |
| `xmochi check --recheck RUN` | 沿用已保存计划的固定范围，但仍重新校验授权与输入，可能合法复用回执。 |
| `xmochi check --full --reuse PATH` | 用封存回执路径作为复用线索，不绕过输入/授权校验。 |
| `xmochi check --remote-scan --scanner ABS [--remote-timeout D]` | 显式执行一次 Sonar Scanner 上传与门禁回读，需要已信任的服务与项目绑定。 |

`--json` 可放在命令任意位置，输出单行 JSON；退出码 `0` 通过、`1` 发现违规、`2` 未完成或用法/授权问题。详见[日常 check](docs/usage.md#日常-check)。

## 配置上手（`.xmochi/project.json`）

文件位于项目根的 `.xmochi/project.json`，是随项目版本管理的严格 JSON。下面是最小可运行示例：由 Go 项目的 `xmochi init` 生成结果，并把 `scope` 改为 `["src"]`、把 `target` 设为 `"HEAD"`（`init` 原始默认值为 `scope:["."]` 与 `target:null`）：

```json
{
  "schema": 1,
  "project": "demo",
  "target": "HEAD",
  "modules": [
    {
      "id": "root",
      "root": ".",
      "dependsOn": []
    }
  ],
  "checks": [
    {
      "id": "root-gofmt",
      "module": "root",
      "analysis": "Go",
      "rule": "gofmt",
      "version": "1",
      "required": true,
      "scope": [
        "src"
      ],
      "argv": [
        "gofmt",
        "-l"
      ],
      "report": "gofmt-v1",
      "tests": false,
      "findingExits": [],
      "severity": "error",
      "timeoutSeconds": 120
    }
  ]
}
```

前提：项目根有 `go.mod`、`src/` 中有 `.go` 文件，且本机 `PATH` 中有 `gofmt`。`scope` 改为 `["src"]` 后只检查 `src/` 下的 Go 文件，`main.go` 等其他目录不会被覆盖；`target` 设为 `"HEAD"` 后，日常 `check` 只检查相对 `HEAD` 的变更（未配置 `target`/无法解析时会回退完整检查并报告 `missing_target`）。需要接入自定义规则、Lint 或测试工具时，在 `checks` 中使用 `argv` 与 `"report": "json-v1"`，并配置 `scope`、`tests` 等字段。

修改配置后的实际流程：

```sh
xmochi init          # 审阅变更后的命令、范围、工具身份，输入 y/yes 更新授权与登记
xmochi check --full  # 验证实际执行（Go 格式检查运行 gofmt -l）
xmochi check         # 日常增量检查
```

如果 `xmochi init` 只生成骨架（例如项目没有可授权的内置检查，或你选择 `s`/`skeleton`），它不会授权任何检查，并以未完成退出 `2`；此时不能直接检查。补齐 `argv`、`report` 和规则/输入后，重新运行 `xmochi init` 审阅确认，再运行 `xmochi check --full`。更多字段、`json-v1` 报告结构、信任策略和 Sonar 配置见[维护者一次设置](docs/usage.md#维护者一次设置)。

## Agent Skill

仓库提供官方 Agent Skill。对 Agent 说“帮我接入 xMochi”即可：它会先只读盘点项目已有规则、构建/测试/覆盖率、CI 和脚本，汇总可复用、需最小适配、缺失和建议；经你确认后才增量生成 `.xmochi/project.json` 和最小适配脚本。授权仍由你在真实终端运行 `xmochi init` 审阅确认：纯配置模板的摘要与 `v`/`view`/`查看` 查看详情、生成配置模板均不等于授权确认（`y` 仅写模板时不授权不探测），存在可授权检查时完整输入 `y`/`yes` 才登记信任并按需探测；随后由 `xmochi check --full` 与复检验证实际执行和覆盖。Skill 不自动安装工具、不默认改 CI/阈值/业务代码、不绕过 CLI 确认，也不上传或读取凭据。

详细安装、宿主加载路径与使用说明见[使用指南](docs/usage.md#agent-skill)。

## 文档与社区

[使用指南](docs/usage.md) · [贡献指南](CONTRIBUTING.md) · [行为准则](CODE_OF_CONDUCT.md) · [安全报告](SECURITY.md) · [变更记录](CHANGELOG.md) · [Releases](https://github.com/Lixiuxiu559/xMochi/releases) · [MIT 许可证](LICENSE)
