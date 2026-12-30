# xMochi（墨尺）

[English](README.en.md) | 简体中文 | [详细使用文档](docs/usage.md)

xMochi 是一个本地优先的 Go 命令行工具：它读取项目内的检查配置，只按本机受保护策略中受信的入口执行已有工具，核验工具输出的 `json-v1` 报告与回执，并按规则版本和稳定身份区分新增、已有与已修复的问题。它不自动安装分析器、不写正式基线、不是服务端/平台；原生报告适配器目前只支持 `json-v1`，Sonar 集成是可选的显式能力。当前已发布正式 Release：`v0.1.0`、`v0.1.1`、`v0.2.0`、`v0.3.0`（最新 `v0.3.0`），见 [Releases](https://github.com/Lixiuxiu559/xMochi/releases)。

## 首次使用：两条路径

### 路径 A：项目已由维护者准备好本机信任

如果维护者已为当前项目写好 `.xmochi/project.json`，并在工作区外配置了受保护的 `trust.json` 与生产者登记，你通常不需要改配置或重新 setup：

1. 按下方“安装”执行官方脚本并确认 `xmochi version`。
2. 进入项目根，运行 `xmochi check --full`（日常可用不带参数的 `xmochi check` 走默认增量范围）。
3. 判断是否真的执行了检查：看 JSON 的 `items[].source` 与 `items[].childExit`，而不只看整体 `status`/退出码（见下方“检查结果怎么验收”）。
4. 若返回 `untrusted_command`、`untrusted_receipt`、`missing_entry` 等，先按“常见错误恢复与升级”核对本机受保护状态；不要放宽权限、伪造 trust 或照抄演示配置。

### 路径 B：首次接入的项目维护者

首次接入前请先审阅项目实际会执行的 `argv`、脚本/工具内容、规则源与 `ruleDigest`、项目根范围；不要在未审阅前给 `trust.json` 盲授信，也不要把本页的合成演示直接照抄到真实项目。

1. 准备能真实覆盖项目范围、输出 `json-v1` 的检查工具与规则源，并确定受信入口 `argv`。
2. 在项目根运行 `xmochi init --project <id>` 预览（只读，也可加 `--preview`）；确认输出中的 `planDigest` 后运行 `xmochi init --apply <digest> --project <id>` 写入或规范化 `.xmochi/project.json`。
3. `init` 只发现骨架和模板：预览返回 `status: "pass"`/退出 0 也可能同时带有 `gaps[].action: "missing_entry"`（必需入口缺失），这不代表项目已可检查；应用后若仍存在必需缺口，即使 `applied: true` 写出了文件，结果也会是 `status: "incomplete"`/退出 2。摘要不匹配会返回 `plan_mismatch`/退出 2 且不写文件。
4. 在项目根之外创建受保护的本机 `trust.json` 与 `registry/<project>/<producer>.json`（字段与权限见 [docs/usage.md](docs/usage.md)），补齐 `argv`/`report`/规则摘要后重新预览、应用并运行检查。
5. 若只是想先看一条可运行的完整流程，请运行下方“隔离示例脚本”；它是合成的临时演示，不会接触你已有状态。

## 安装

用户安装的官方入口只有仓库根的一键脚本（不提供包管理器或二进制直下方式）。请审阅脚本后再执行，不要使用 `curl | sh` 或未审阅的远程脚本；脚本来自已发布固定 tag `v0.3.0`。

### 方式一：克隆仓库

macOS / Linux（POSIX sh，需要 `sh`、`awk`、`mktemp`、`tar`、`curl` 或 `wget`、`sha256sum` 或 `shasum`）：

```sh
git clone https://github.com/Lixiuxiu559/xMochi.git
cd xMochi
./install.sh
```

Windows（PowerShell 5.1+，无需额外工具）：

```powershell
git clone https://github.com/Lixiuxiu559/xMochi.git
Set-Location xMochi
.\install.ps1
```

### 方式二：无 checkout（单文件下载到空目录）

macOS / Linux：

```sh
mkdir xmochi-install && cd xmochi-install
curl -fsSLo install.sh https://raw.githubusercontent.com/Lixiuxiu559/xMochi/v0.3.0/install.sh
less install.sh    # 或 cat install.sh 审阅脚本
sh install.sh
```

Windows（PowerShell 5.1+）：

```powershell
New-Item -ItemType Directory -Path xmochi-install | Out-Null
Set-Location xmochi-install
Invoke-WebRequest -UseBasicParsing -Uri https://raw.githubusercontent.com/Lixiuxiu559/xMochi/v0.3.0/install.ps1 -OutFile install.ps1
Get-Content .\install.ps1    # 审阅脚本
.\install.ps1
```

安装脚本本身不随示例变化；下载后仍需按脚本提示配置 `PATH` 并确认版本。

脚本从 `https://github.com/Lixiuxiu559/xMochi/releases/latest/download` 下载最新正式 Release 的匹配制品与 `checksums.txt`，校验 SHA-256 后安装到用户目录：

- macOS / Linux：`$HOME/.local/bin/xmochi`
- Windows：`%LOCALAPPDATA%\Programs\xmochi\bin\xmochi.exe`

脚本不需要管理员/root，不会自动修改 shell 配置、`PATH` 或注册表；若安装目录不在 `PATH`，会打印可直接复制的会话级 `export PATH=...` / `$env:PATH=...` 命令及永久配置提示。可用 `XMOCHI_INSTALL_DIR` 覆盖安装目录、用 `XMOCHI_RELEASE_BASE_URL` 覆盖下载基址。下载、校验或替换失败时保留旧安装；重复运行脚本即可升级/重装。Windows 上若旧 `xmochi.exe` 被占用而暂时无法删除备份，会保留 `.xmochi-old-*` 文件并给出 warning，退出 `xmochi` 后可删除（`xmochi update` 同理）。

确认版本：

```sh
xmochi version
# 预期输出（v0.3.0）：xmochi v0.3.0
```

支持的目标为 macOS/Linux/Windows 的 `amd64`/`arm64`（共六个制品：Unix 为 `.tar.gz`，Windows 为 `.zip`）。从源码构建、`go vet`/测试与发布流程见 [CONTRIBUTING.md](CONTRIBUTING.md)。

## 隔离示例脚本（推荐的最小首次路径）

`examples/quickstart.sh` 与 `examples/quickstart.ps1` 是本次文档更新随 `main` 提供的新示例，**不在 `v0.3.0` 标签内**；示例链接与下载只指向仓库当前 `main` 路径，运行前需先安装 `xmochi`。

仓库内运行（在仓库根目录；避免手工拼装多个文件）：

- macOS / Linux：[examples/quickstart.sh](examples/quickstart.sh)，运行 `sh examples/quickstart.sh`
- Windows：[examples/quickstart.ps1](examples/quickstart.ps1)，运行 `powershell -NoProfile -ExecutionPolicy Bypass -File .\examples\quickstart.ps1`（PowerShell 5.1+；若已安装 PowerShell 7，也可用 `pwsh -File .\examples\quickstart.ps1`）

无 checkout（单文件下载到空目录，先审阅再运行；示例位于 `main`，不在 `v0.3.0` 标签内）：

macOS / Linux：

```sh
mkdir xmochi-quickstart && cd xmochi-quickstart
curl -fsSLo quickstart.sh https://raw.githubusercontent.com/Lixiuxiu559/xMochi/main/examples/quickstart.sh
less quickstart.sh    # 或 cat quickstart.sh 审阅
sh quickstart.sh
```

Windows（PowerShell 5.1+；PowerShell 7 可用 `pwsh -File .\quickstart.ps1`）：

```powershell
New-Item -ItemType Directory -Path xmochi-quickstart | Out-Null
Set-Location xmochi-quickstart
Invoke-WebRequest -UseBasicParsing -Uri https://raw.githubusercontent.com/Lixiuxiu559/xMochi/main/examples/quickstart.ps1 -OutFile quickstart.ps1
Get-Content .\quickstart.ps1    # 审阅
powershell -NoProfile -ExecutionPolicy Bypass -File .\quickstart.ps1
```

该示例随本文件变更位于 `main`（不在 `v0.3.0` 标签内）；若文档发布前尚未推送，`main` raw 链接需等合并后才生效，合并前可运行本仓库中的本地文件。

脚本先解析已安装的 `xmochi` 可执行文件，再在系统临时目录创建隔离的演示工作区与独立用户环境（POSIX 用独立 `HOME`/`XDG_CONFIG_HOME`/`XDG_CACHE_HOME`/`TMPDIR`；Windows 用独立 `APPDATA`/`LOCALAPPDATA`/`TEMP`/`TMP`），设置 `XMOCHI_NO_UPDATE_CHECK=1`，写入合成项目（只扫描 `src/order.txt` 的小型 `json-v1` 工具、规则、`.xmochi/project.json`）、收紧权限的 `trust.json` 与生产者登记。它不下载或安装工具、不提权、不发起网络请求、不读取真实凭据，也不会在真实 HOME/配置目录中创建 trust、registry、cache 或回执；退出时默认清理临时目录（POSIX 设 `XMOCHI_DEMO_KEEP=1`、Windows 设 `$env:XMOCHI_DEMO_KEEP = '1'` 可保留现场）。脚本中的 `trust.json` 仅是合成演示，不能照抄到真实项目。

脚本依次断言并打印关键结果：

1. 首次干净样本：整体退出 `0` / `pass`，条目 `source="executed"`、`childExit=0`；
2. 同输入再次检查：整体退出 `0` / `pass`，条目 `source="reused"` 且带 `receipt` 引用（合法复用已封存回执，未重新启动工具）；
3. 追加违规 `refund(order)`：整体退出 `1` / `violation` / `new_error`，条目 `source="executed"`、`childExit=1`，定位到 `src/order.txt:3:1`，`counts.new=1`；
4. 修复（把演示样本订单号改为 `1002` 以产生新的干净输入）并按原 run 运行 `--recheck`：整体退出 `0` / `pass`，条目 `source="executed"`、`childExit=0`（若只恢复首次相同字节，即使使用 `--recheck` 也可能得到 `reused`，不保证重新启动工具）。

v0.3.0 实跑输出摘录（`run` 与 `receipt` 的具体值每次不同）：

```text
xmochi v0.3.0
1. clean check: exit=0 status=pass source=executed childExit=0 run=<run-id>
2. same input again: exit=0 status=pass source=reused receipt=<run-id>/refund-guard
3. violation check: exit=1 status=violation reasons=["new_error"] source=executed childExit=1 issue=src/order.txt:3:1 new=1
4. fixed recheck: exit=0 status=pass source=executed childExit=0
quickstart passed: clean=executed, same-input=reused, violation=executed, fixed=executed
```

清理：脚本默认已删除临时目录；若设置过 `XMOCHI_DEMO_KEEP=1`，按脚本最后打印的临时路径执行 `chmod -R u+w <路径> && rm -rf <路径>`（Windows 退出后清除临时目录及封存文件的只读属性再删除）。Windows 脚本已在 Windows x64（PowerShell 5.1）原生实测通过；PowerShell 7 未原生验证。

手工配置只需理解三层：项目内的 `.xmochi/project.json` 描述要运行的检查与 `json-v1` 报告契约；工作区外的 `<state>/trust.json` 绑定项目根、受信入口、规则摘要等；`<state>/registry/<project>/<producer>.json` 登记允许封存回执的生产者。字段、权限与状态目录位置见 [docs/usage.md](docs/usage.md)。

## 角色与操作分层

**项目使用者（日常）**：在已受信项目中运行 `xmochi check`。默认模式基于 `target` 与 `HEAD` 的共同祖先做增量影响分析（无法解析时回退 `full` 并在 `scope.reason` 说明）；`--full` 检查全部范围，`--staged` 只读取 Git 索引对象，`--base REV` 以指定提交为起点，`--recheck RUN` 继承原 run 的计划与固定对象（仍走正常授权/复用判断，可能 `reused`），`--reuse PATH` 提供受信封存目录内的查找线索。`--json` 让标准输出只输出一个 JSON 对象。

退出码与状态：

| 退出码 | 整体 `status` | 含义 |
| --- | --- | --- |
| `0` | `pass` | 检查通过（可能来自实际执行、合法复用，或无需检查的范围） |
| `1` | `violation` | 存在阻断性违规（如 `new_error`、`test_failed`、`threshold_failed`）或真实远端门禁失败 |
| `2` | `incomplete` | 未完成：配置/入口/授权/工具/清理/远端等等待修复，或用法错误 |

**检查结果怎么验收**：不要只看整体 `pass`/退出 `0`；检查 `items[].source` 与 `items[].childExit`：

| 场景 | 整体结果 | `items[].source` | `items[].childExit` | 其他关键字段 |
| --- | --- | --- | --- | --- |
| 干净样本首次检查 | `0` / `pass` | `executed` | `0` | `state="clean"`，本次实际启动工具 |
| 同一输入再次检查 | `0` / `pass` | `reused` | `0` | 带 `receipt` 引用，本次未重新启动工具 |
| 故意追加违规 | `1` / `violation` | `executed` | `1`（配置在 `findingExits`） | `reasons=["new_error"]`、`counts.new=1`、问题位置/依据/修复 |
| 修复产生新输入并检查（如 `--recheck`） | `0` / `pass` | `executed` | `0` | `state="clean"` |
| 配置/入口/授权缺失或被阻断 | `2` / `incomplete` | `none` | `null` | 配合 `reason`/`next` 定位 |

`pass` 可能来自复用旧回执；只有 `source="executed"` 才表示本次真正启动了工具。`--recheck RUN` 继承原 run 的计划/范围与固定引用，但仍走正常授权与复用判断，**仍可能返回 `source="reused"`，不保证重新启动工具**：例如把违规修复后恰好恢复为最初干净的完全相同字节，再执行 `--recheck` 或普通检查都可能得到 `reused`（合法复用旧回执，带 `receipt`），不能据此声称本次执行过工具。要让修复后的检查真正执行，需产生新的逻辑输入（例如内容有变化）并运行 `xmochi --json check ...`，确认目标条目的 `items[].source == "executed"` 以及 `childExit`（`0` 或配置的 `findingExits` 值）；不要只看整体 `pass`/退出 `0`。`reused` 是合法复用、有 `receipt` 引用，适合结果通过但不证明本次新执行。

**项目维护者（一次设置与可选能力）**：

- `init`：只读预览与摘要绑定应用（`--preview`、`--apply DIGEST`、`--project ID`）；只补无冲突缺项，保留已有入口/范围/更严阈值，不执行项目脚本、不写正式基线。预览 `pass`/0 可能仍带 `missing_entry` 缺口；应用后仍有必需缺口时可为 `applied:true` 但 `incomplete`/2。
- 受保护本机状态：`trust.json`、`registry/<project>/<producer>.json`、`sealed/` 回执、`plans/` 复检计划、`proposals/` 候选、`sonar/` 登记/授权/凭据与 `repos/` 共享授权。默认状态目录：macOS `~/Library/Application Support/xmochi`、Linux `${XDG_CONFIG_HOME:-~/.config}/xmochi`、Windows `%APPDATA%\xmochi`；缓存目录：macOS `~/Library/Caches/xmochi`、Linux `${XDG_CACHE_HOME:-~/.cache}/xmochi`、Windows `%LOCALAPPDATA%\xmochi`。它们必须在工作区外、非符号链接且权限受保护（POSIX 目录 `0700`/文件 `0600`；Windows 受保护 ACL）。不要覆盖其他项目的条目。
- 可选历史基线候选：`xmochi baseline propose --history REV --check ID` 只在私有状态目录生成本机候选供人工审核，不写正式基线、不生效；需要维护者在 `trust.json` 中声明 `historyCommits` 与 `executionFiles`。普通 `check` 只读配置的正式基线（`baselinePath`），从不写入。
- 可选 Sonar 与同仓多 Worktree：见下方独立小节。

## 原生依赖

- CLI 本身是单个 Go 二进制（源码构建需 Go 1.26+）；不自动安装分析器。运行用户自带检查工具所需的解释器/分析器由项目在 `argv` 中提供。
- Git 用于范围与对象解析：默认增量、`--staged`、`--base` 及复检计划相关的 Git 对象/引用固定；`--full` 不依赖 Git。无 Git、浅历史或缺少共同祖先时默认模式会按规则回退或报错。
- Sonar 远端扫描需要用户自行提供官方 SonarScanner CLI（绝对路径）、Java 与 HTTPS SonarQube 服务；详见 [docs/usage.md](docs/usage.md)。

## 授权与上传边界

- 普通本地检查默认不上传项目内容、不读取凭据；检查在私有缓存中的输入快照副本里运行。
- 交互终端下，`init`/`check`/`baseline`/`sonar`/`version` 等命令最多每 24 小时查询一次公开 Release 元数据做更新提示（缓存于用户缓存目录，仅保存时间戳与最近版本）；可用 `XMOCHI_NO_UPDATE_CHECK=1` 关闭。显式 `xmochi update` 也会访问公开 Release 元数据与正式制品。
- `sonar trust`/`bind`/`authorize`/`map` 等管理命令以及 `sonar list`/`status`、撤信本身不连接服务、不扫描、不上传、不读取凭据；只有显式 `check --remote-scan --scanner ...`，或已配置有效 `sonar authorize` 后满足条件的普通 `check`/`--recheck` 才会触发 Scanner 与 Sonar 上传（一次检查至多一次）。
- 凭据只从受保护本机文件读取，不进入 `argv`、普通日志、JSON 输出或本地检查子进程环境；仅通过本次 Scanner 子进程的 `SONAR_TOKEN` 环境变量传递。

## Sonar 集成与等价边界（可选）

先完成本地设置，再按需接入：

1. 离线查看登记与状态：`xmochi sonar list`、`xmochi sonar status`（无绑定时顶层可返回 `pass`/0，但 `remote.state="unbound"`，不是远端通过）。
2. 本机登记顺序：`xmochi sonar trust <ID> https://<host>` → `xmochi sonar bind <ID> <PROJECT_KEY>` → `xmochi sonar status`；之后才配置受保护凭据文件。
3. 显式远端扫描：`xmochi check --remote-scan --scanner /abs/path/sonar-scanner [--remote-timeout 15m]`。
4. 自动上传授权（会改变后续普通 `check`/`--recheck` 行为）：`xmochi sonar authorize /abs/path/sonar-scanner` 绑定项目根、服务/目标键、绑定/信任修订与 Scanner 路径/内容；`sonar unauthorize` 立即关闭自动上传并清空映射。只有显式自动授权当前有效时普通检查才会至多上传一次。

等价边界：只有声明 `projectMetric: true` 且 `scope: []` 的独立“Sonar 项目整体门禁单指标”分项，在完整项目分析、同次 CE 任务与门禁证据精确匹配且已显式 `sonar map` 时，才可窄等价替代该分项（`source="sonar"`、`covered=[]`，不产生文件覆盖声明）。需要文件覆盖、规则语义、历史基线或基线对比的检查永远本地执行或合法复用；不声称通用 Sonar 等价。Project Analysis Token 可能在预检 `/api/components/show` 返回 403，推荐使用在目标项目具备 `Browse` 与 `Execute Analysis` 权限的项目限定用户令牌；403/凭据/授权/证据不匹配时保守回退本地执行或按原因码退出 `2`，真实门禁 `ERROR` 退出 `1`。完整契约见 [docs/usage.md](docs/usage.md)。

## 同仓多 Worktree（可选）

先完成原受信根的本地设置与 `trust.json`，再在项目根执行 `xmochi repo authorize`，并用 `xmochi repo status` 查看有效性。显式授权只覆盖同一 Git 仓库的已注册 Worktree（按 Git 注册关系与公共目录真实身份核对）；独立 clone、复制出的普通目录、伪造 `.git` 指针或旧单根配置不会继承。各 Worktree 有独立快照、回执与复检身份，跨 Worktree 使用原 run `--recheck` 返回 `invalid_plan`；共享范围不扩展到 `baseline propose`。`xmochi repo revoke` 关闭仓库共享并撤销自动上传授权，需要时重新 `repo authorize` 与 `sonar authorize`。细节见 [docs/usage.md](docs/usage.md)。

## 常见错误恢复与升级

| 原因码/现象 | 退出码 | 下一步 |
| --- | --- | --- |
| `untrusted_command` | `2` | 缺少或不匹配本机 `trust.json` 策略、项目根/入口/规则摘要未获批准。核对真实状态目录下的 `trust.json`（macOS `~/Library/Application Support/xmochi/trust.json`；Linux `${XDG_CONFIG_HOME:-~/.config}/xmochi/trust.json`；Windows `%APPDATA%\xmochi\trust.json`）：在工作区外、权限受保护（POSIX `0700` 目录/`0600` 文件、非符号链接；Windows 受保护 ACL）、`schema=1`、项目 ID 正确、`root` 为项目原根的规范化绝对路径（不是子目录或其他 Worktree；例外：通过显式 `repo authorize` 授权的同仓注册 Worktree 按共享授权处理）、`checks.<id>.argv` 与项目配置完全一致、`ruleDigest` 与规则源字节一致、`tool`/`adapter`/`profile` 齐全。由维护者在工作区外修复，不要放宽权限或照抄演示配置。 |
| `missing_entry` / `missing_tool` | `2` | `missing_entry`：项目配置缺 `argv` 或 `report`，补齐已审阅入口与 `json-v1` 约定；`missing_tool`：入口已受信但可执行文件/解释器在 `PATH` 不可用，安装或提供工具后重试。 |
| `config_missing` / `invalid_json` / `missing_field` / `duplicate_key` / `invalid_value` / `unsupported_schema` / `unsupported_adapter` | `2` | 项目缺少 `.xmochi/project.json` 或配置格式/字段/适配器非法；按 `--json` 的 `reasons` 修正配置。当前支持的适配器只有 `json-v1`。 |
| `untrusted_receipt` | `2` | 不要一律当作“缺登记”。可能是生产者登记缺失/无效/未启用/`profile` 或 `generation` 不匹配，或封存回执不在登记根/目录结构与摘要/报告/附件绑定异常，或最终复核时登记发生漂移。核对 `<state>/registry/<project>/<producer>.json`（项目与 `trust.projects.<project>.producer` 一致）：`enabled:true`、`profile` 与 trust/请求一致、`checks` 包含检查 ID、`generation`/`maxAgeSeconds`/`revokedRuns` 合理，并确认 state 目录、项目根、trust 的 producer/profile 与项目配置一致及非符号链接/权限安全。由维护者在工作区外补齐或修复登记（必要时用新 generation）后重跑检查生成当前回执；不要复制来源不明回执或关闭校验。 |
| `plan_mismatch` | `2` | `init` 预览摘要已变化（例如文件被改动或规范化后摘要不同）；重新预览并应用新的 `planDigest`，该错误不会写文件。 |
| `history_unapproved` / `invalid_history` / `baseline_changed` | `2` | `baseline propose` 的历史起点未列入 `trust.json` 的 `historyCommits`，或历史提交不可解析/漂移；由维护者审阅后补齐完整小写提交 OID，重新生成候选。候选不生效、不写正式基线。 |
| `invalid_plan` / `base_unavailable` / `invalid_base` / `input_changed` | `2` | 原 run 计划缺失/不可信、基点对象不可用或输入在检查期间变化；重新运行一次完整检查，或在输入稳定后重新发起；不要沿用旧门禁或旧回执。 |
| `cleanup_unconfirmed` / `process_leak` | `2` | 子进程派生未回收后代或快照/临时目录清理未确认；停止并清理残留后重试，相关远端上传会被阻断。 |
| 安装/更新失败：`no_release`、`asset_unavailable`、`download_failed`、`checksum_invalid`、`checksum_mismatch`、`invalid_asset`、`replace_failed`、`release_fetch_failed`、`incomparable_version`、`unsupported_platform` | `2` | 检查网络/代理/目标平台资产；安装与更新失败都会保留旧安装。`dev` 或非语义版本不能比较更新（`incomparable_version`），请使用正式 Release 构建或重跑安装脚本。 |

升级：重跑 `install.sh`/`install.ps1`，或运行 `xmochi update`（当前版本等于/高于最新正式版时分别返回 `up_to_date`/`local_newer`，不降级；更新成功原子替换当前可执行文件）。交互终端还会在满足条件时提示新版本；可用 `XMOCHI_NO_UPDATE_CHECK=1` 关闭自动提示。Windows 上旧可执行文件被占用时保留 `.xmochi-old-*` 备份并给出 warning，退出 `xmochi` 后手动删除。失败均保留旧安装。

卸载/清理：只删除安装目录中的 `xmochi`/`xmochi.exe`（及 Windows 残留 `.xmochi-old-*`）。状态与缓存按需清理：macOS `~/Library/Application Support/xmochi` 与 `~/Library/Caches/xmochi`；Linux `${XDG_CONFIG_HOME:-~/.config}/xmochi` 与 `${XDG_CACHE_HOME:-~/.cache}/xmochi`；Windows `%APPDATA%\xmochi` 与 `%LOCALAPPDATA%\xmochi`。状态目录可能包含多个项目、凭据与只读封存回执（POSIX 需先 `chmod -R u+w`，Windows 需先清除只读属性）；若只需移除单个演示或项目，只删除对应条目，不要误删其他项目或整个目录。

## 边界与验证范围

- 原生报告适配器只支持 `json-v1`；不自动安装分析器、不实现正式基线发布/审核/恢复协议、不提供通用 Sonar 等价证明、不提供 CI 插件或服务端。
- 仓库 CI 在 `ubuntu-latest`、`macos-26-intel`、`windows-latest` 运行构建、`go vet`、测试与六目标发布制品校验；发布工作流为 macOS/Linux/Windows 的 `amd64`/`arm64` 生成并校验六个资产。官方安装脚本与两个 quickstart 脚本已使用官方 v0.3.0 正式版在 **macOS arm64、Ubuntu x86_64、Windows x64（PowerShell 5.1）** 原生实测通过；仍注明 **PowerShell 7、`darwin/amd64`、`linux/arm64`、`windows/arm64`** 以及真实 Sonar/Scanner/凭据/升级网络路径未原生验证；其他平台/架构请以实际环境和 CI/Issue 反馈为准。

## 文档与社区

- [详细使用文档（简体中文）](docs/usage.md) / [Usage guide (English)](docs/usage.en.md)
- [贡献指南](CONTRIBUTING.md)
- [行为准则](CODE_OF_CONDUCT.md)
- [安全报告说明](SECURITY.md)
- [变更记录](CHANGELOG.md)
- [MIT 许可证](LICENSE)
