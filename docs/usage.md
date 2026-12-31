# xMochi 使用指南

[English](usage.en.md) | [返回 README](../README.md)

本文档面向已经了解首次路径的用户与项目维护者，说明安装与升级、受保护配置、日常检查、基线候选、Sonar 接入、同仓 Worktree、错误恢复和平台边界。首次执行示例见 [README](../README.md) 与 [examples/quickstart.sh](../examples/quickstart.sh) / [examples/quickstart.ps1](../examples/quickstart.ps1)。

## 安装、升级与卸载

### 发布制品与安装脚本

正式 Release 为 macOS、Linux、Windows 的 `amd64`/`arm64` 提供六个制品：

| 平台 | 架构 | 制品文件 |
| --- | --- | --- |
| macOS（`darwin`） | `amd64` | `xmochi_darwin_amd64.tar.gz` |
| macOS（`darwin`） | `arm64` | `xmochi_darwin_arm64.tar.gz` |
| Linux（`linux`） | `amd64` | `xmochi_linux_amd64.tar.gz` |
| Linux（`linux`） | `arm64` | `xmochi_linux_arm64.tar.gz` |
| Windows（`windows`） | `amd64` | `xmochi_windows_amd64.zip` |
| Windows（`windows`） | `arm64` | `xmochi_windows_arm64.zip` |

同一 Release 还包含 `checksums.txt`（六行 `<sha256>  <asset>`，按文件名排序）。归档只包含单一可执行文件：Unix 为 `xmochi`，Windows 为 `xmochi.exe`。

用户安装的官方入口只有仓库根脚本（不提供包管理器或二进制直下方式）。请先审阅脚本再执行，不要使用 `curl | sh` 或未审阅的远程脚本。可从已发布固定 tag `v0.3.0` 克隆仓库，或只下载单个脚本到空目录：

克隆仓库：

```sh
git clone https://github.com/Lixiuxiu559/xMochi.git
cd xMochi
./install.sh
```

```powershell
git clone https://github.com/Lixiuxiu559/xMochi.git
Set-Location xMochi
.\install.ps1
```

无 checkout（单文件下载到空目录；脚本来自固定 tag `v0.3.0`）：

```sh
mkdir xmochi-install && cd xmochi-install
curl -fsSLo install.sh https://raw.githubusercontent.com/Lixiuxiu559/xMochi/v0.3.0/install.sh
less install.sh    # 或 cat install.sh 审阅脚本
sh install.sh
```

```powershell
New-Item -ItemType Directory -Path xmochi-install | Out-Null
Set-Location xmochi-install
Invoke-WebRequest -UseBasicParsing -Uri https://raw.githubusercontent.com/Lixiuxiu559/xMochi/v0.3.0/install.ps1 -OutFile install.ps1
Get-Content .\install.ps1    # 审阅脚本
.\install.ps1
```

安装脚本本身不随示例变化；下载后仍需按脚本提示配置 `PATH` 并确认版本。

- `install.sh` 需要 `sh`、`awk`、`mktemp`、`tar`、`curl` 或 `wget`、`sha256sum` 或 `shasum`；支持 macOS/Linux。
- `install.ps1` 需要 PowerShell 5.1+，支持 Windows；不需要额外工具。
- 两者都从 `https://github.com/Lixiuxiu559/xMochi/releases/latest/download` 下载匹配制品与 `checksums.txt`，严格校验归档结构、SHA-256 与最终暂存文件，再原子替换目标。
- 默认安装目录：macOS/Linux 为 `$HOME/.local/bin/xmochi`；Windows 为 `%LOCALAPPDATA%\Programs\xmochi\bin\xmochi.exe`。不需要管理员/root，不修改 `PATH`、shell 配置或注册表；不在 `PATH` 时打印会话级配置命令和永久配置提示。
- 任一阶段失败都保留旧安装并以非零状态退出；重复运行脚本即可升级/重装。Windows 上若旧文件被运行中的进程占用无法立即删除，会保留 `.xmochi-old-*` 备份并给出 warning，退出 `xmochi` 后可手动删除。
- 脚本不接受额外参数。

安装相关环境变量：

| 变量 | 作用 |
| --- | --- |
| `XMOCHI_INSTALL_DIR` | 覆盖安装目录（POSIX 必须绝对路径、非根目录；Windows 必须绝对盘符/UNC 路径、非设备路径、非盘符根；目标为符号链接/重解析点或目录会被拒绝） |
| `XMOCHI_RELEASE_BASE_URL` | 覆盖安装脚本的下载基址（默认公开 latest Release 地址；仍执行相同命名、校验与安装流程） |

### 示例脚本获取（位于 main，不在 v0.3.0 标签内）

`examples/quickstart.sh` 与 `examples/quickstart.ps1` 是随本文件变更位于 `main` 的新示例，**不在 `v0.3.0` 标签内**；示例链接与下载只指向仓库当前 `main` 路径，运行前需先安装 `xmochi`。仓库内运行与无 checkout 单文件下载（保存到空目录，先审阅再运行）：

```sh
# 仓库根目录
sh examples/quickstart.sh
# 或单文件下载到空目录
mkdir xmochi-quickstart && cd xmochi-quickstart
curl -fsSLo quickstart.sh https://raw.githubusercontent.com/Lixiuxiu559/xMochi/main/examples/quickstart.sh
less quickstart.sh    # 或 cat quickstart.sh 审阅
sh quickstart.sh
```

```powershell
# 仓库根目录
powershell -NoProfile -ExecutionPolicy Bypass -File .\examples\quickstart.ps1
# 或单文件下载到空目录
New-Item -ItemType Directory -Path xmochi-quickstart | Out-Null
Set-Location xmochi-quickstart
Invoke-WebRequest -UseBasicParsing -Uri https://raw.githubusercontent.com/Lixiuxiu559/xMochi/main/examples/quickstart.ps1 -OutFile quickstart.ps1
Get-Content .\quickstart.ps1    # 审阅
powershell -NoProfile -ExecutionPolicy Bypass -File .\quickstart.ps1
```

PowerShell 7 可用 `pwsh -File .\quickstart.ps1`。该示例随本文件变更位于 `main`（不在 `v0.3.0` 标签内）；若文档发布前尚未推送，`main` raw 链接需等合并后才生效，合并前可运行本仓库中的本地文件。示例行为与清理见 README。

### 显式更新与自动提示

```sh
xmochi update
xmochi --json update
xmochi version
xmochi --json version
```

`xmochi update` 主动查询最新正式 Release，比较语义版本后只从已解析的固定 tag 下载对应制品与 `checksums.txt`，校验并替换当前实际运行的可执行文件（解析符号链接后的真实路径）：

- 当前版本等于最新正式版：`result="up_to_date"`，退出 0，不下载。
- 当前版本更高：`result="local_newer"`，退出 0，不降级。
- `dev` 或其他非语义版本：`incomparable_version`，退出 2，不发起网络请求也不替换文件（源码构建注入版本的方法见 [CONTRIBUTING.md](../CONTRIBUTING.md)）。
- 不支持平台：`unsupported_platform`；无正式 Release：`no_release`；无匹配资产：`asset_unavailable`；校验和格式错误：`checksum_invalid`；SHA-256 不匹配：`checksum_mismatch`；下载失败：`download_failed`；归档无效：`invalid_asset`；替换失败：`replace_failed`；元数据失败：`release_fetch_failed`/`invalid_release`。上述失败均退出 2；安装脚本与替换前失败保持旧安装不变；替换后失败的处理分平台：POSIX 见下条，Windows 保持既有改名备份/回滚行为。
- 更新成功 JSON 字段：`schema/command/run/status/exit/reasons/currentVersion/latestVersion/result/message`，并带 `asset/installedPath/checksum`。POSIX 备份清理失败时按随后磁盘探测结果返回 `warning`：确认残留给出实际保留路径；无法确认状态时说明无法确认并给出核对路径；确认已消失不返回 `warning`。Windows 备份清理失败时沿用既有 pending cleanup `warning`。
- POSIX 替换前备份并原子改名：替换后内容校验、`Lstat` 元数据检查或权限检查失败均尝试回滚，仅回滚成功才提示 `previous binary restored`。回滚失败时探测备份与目标状态：仅确认备份为有效文件时才提示 `previous binary kept at <绝对路径>`；目标为常规文件或已缺失且 PATH 中存在可选系统工具 `perl`（内建 `rename` 等价于单次 rename(2)）时，给出经 POSIX shell 单引号字面引用、直接调用 `perl` 内建 `rename` 的精确目标路径单次重命名命令——不依赖 `mv` 前置目录判断、不使用 `mv`；目标在执行前或执行期间变成目录时真实 `rename` 失败且不移动备份，失败只作为恢复命令的退出状态、不退出调用者 shell。目标为目录、非常规文件或无法确认时不提供直接恢复命令，错误说明保留现场、核对备份/目标类型并先解决目录或目标冲突。若 `perl` 不可用或无法确认，则不回退到不安全 `mv`，保留备份并在错误/指引中给出备份绝对路径及人工核对/处理步骤（须使用精确目标路径的单次重命名，不能把备份移入目录）。确认备份缺失（ENOENT）时不称已保留也不提供恢复源；状态未知（如 EACCES）时不断言保留或删除，仅给出核对路径与步骤。正常成功只调用一次清理并按探测结果区分确认残留/确认消失/未知状态：确认残留 warning 给出路径，确认消失无 warning，未知状态 warning 明确无法确认并给出核对路径，不写成已保留或已删除。重试不会删除该保留备份，按提示恢复旧件后可再次更新。Windows 先把运行中的旧文件改名备份，失败回滚，成功但旧备份无法删除时保留 `.xmochi-old-*` 并提示；Windows 不具备上述 POSIX 三态探测、绝对路径或 `perl`/精确 rename 恢复契约。

自动更新提示（不同于显式 `xmochi update`）：

- 仅在交互终端、且命令为 `init`/`check`/`baseline`/`sonar`/`version`（不带 `--json`）时考虑；`update`、`help`、未知命令、非交互管道/重定向、CI 环境变量非空、`dev`/非语义版本、`XMOCHI_NO_UPDATE_CHECK=1` 均不查询。普通 TTY 交互 `init` 与 `init --recover` 明确屏蔽自动更新提示（避免授权确认/恢复前隐式网络请求/缓存写入）；`init` 的 `--preview`/`--apply`/`--help` 及 `check` 等其它合格命令仍按既有规则处理。
- 每 24 小时最多查询一次公开 Release 元数据（短超时、失败静默）；缓存位于用户缓存目录的 `xmochi/update-check.json`，只保存 `checkedAt` 与可选 `latestVersion`，权限受限；不发送项目路径、配置或凭据。
- 只有最新正式版语义版本高于当前版本时向 stderr 打印一行提醒并建议运行 `xmochi update`；不自动安装。
- 可用 `XMOCHI_NO_UPDATE_CHECK=1` 关闭自动提示；测试/隔离环境可用 `XMOCHI_UPDATE_API_URL` 覆盖 Release 元数据地址、`XMOCHI_RELEASE_DOWNLOAD_BASE_URL` 覆盖固定 tag 下载基址。默认地址分别为 `https://api.github.com/repos/Lixiuxiu559/xMochi/releases/latest` 与 `https://github.com/Lixiuxiu559/xMochi/releases/download`。

### 卸载与清理

原生入口（需要交互确认，不提供 `--yes`/`--force`，非 TTY/`--json` 不执行删除）：

```sh
xmochi uninstall
xmochi uninstall --purge
xmochi --json uninstall [--purge]
```

- **默认范围**：只移除当前正在运行且通过预检的精确可执行文件，路径由当前进程路径推导；不按 `PATH`、`XMOCHI_INSTALL_DIR` 或任何安装环境变量猜测。不删除安装父目录、其他安装副本、同目录的 `.xmochi-old-*` / `.xmochi-update-*` / `.xmochi-install*` 备份/残留或无关文件；状态根、缓存根、项目仓库 `.xmochi`、外部引用路径与远端数据全部保留。
- **`--purge` 额外范围**：只按 v0.4.1 源码可识别布局逐项清理当前 OS 用户 `os.UserConfigDir()/xmochi` 与 `os.UserCacheDir()/xmochi` 下的精确文件和空目录，不再把已知目录整体递归删除：状态 `trust.json`（schema 1）、`registry/<project>/<producer>.json`、`sealed/<project>/<producer>/<run>/<check>/` 中回执声明的 `receipt.json`/`inputs.bin`/报告/附件、`plans/<project>/<run>.json`、`proposals/<project>/<id>--<receiptDigest>.json`、`repos/<project>.json`、`receipt-staging/<32hex>/` 中回执声明的文件、`sonar/services.json`、`sonar/bindings/<project>.json`、`sonar/auto/<project>.json`、`sonar/credentials/<project>/<service>/<key>.json`（凭据仅按精确路径与权限判断，不读取/解析内容，不回显 token）；缓存 `update-check.json`、符合 Go `CreateTemp` 精确命名（`.update-check-<规范十进制 uint32 后缀>`）且内容为有效缓存 schema、owner-only 权限的临时文件（其他 `.update-check-*` 用户文件保留），以及 `runs/` 下空的可识别临时目录。目录只在其所有已知子项删除后以仅空时 rmdir 移除；目录内嵌套未知文件/目录、非本版本 schema/命名/权限的条目、`runs/` 中非空临时目录或未知条目（包括有人放入的另一份安装）以及 `sonar/facts`、并发锁文件/目录（状态根 `locks/`、缓存 `update-check.lock`）一律保留并逐项报告，绝不因父目录名连带删除。
- **共享影响**：状态根与缓存根由当前 OS 用户的所有项目和同机其他 xmochi 安装副本共享；`--purge` 会清理其中的全部可确认 xmochi 数据（包括多项目 trust/registry/sealed/plans/proposals/sonar/repos/凭据），确认前会列出实际绝对路径、可读到的共享项目范围、删除/保留清单及影响说明。凭据文件仅按路径清理，不读取/不回显 `token`；远端 Sonar 服务、分析、门禁与报告不受影响且卸载不联网。
- **确认与取消**：仅当 stdin/stdout 都是终端且未使用 `--json` 时展示计划并提示 `[y/N]`（默认 No）；只有完整一行 `y`/`yes` 才确认。拒绝、空输入、其他输入、EOF、无 TTY、仅 `--json`、仅 `--purge` 未确认或 Ctrl-C/信号取消均不构成授权：零删除、退出 2，并区分 `confirmation_required`、`refused`、`canceled`。执行中信号沿用取消通道，不把未完成报成功。
- **预检与保护**：执行前拒绝状态根/缓存根/可执行路径或其父路径含符号链接/Windows 重解析点/junction、非普通文件、根目录/驱动器根、路径含 `.xmochi` 组件、状态/缓存根重叠或可执行文件位于其中、状态根或已知布局目录属主/权限/ACL 不安全、待恢复 `init-transaction.json`、锁忙、可执行文件名/类型/权限与预期不符、已知布局路径含链接/重解析点或错误类型、引用路径与拟删除范围重叠/包含（含 trust `root`/`baselinePath`、`repos/<project>.json` 的 `root`/`repoCommonDir`、`sonar/auto` 的 `root`/`scanner`/`repoCommonDir`、项目 `.xmochi` 等）；任一项失败均零删除、退出 2 并逐项说明 `problems`。确认前固定精确删除清单（每个文件/目录路径、类型、身份/摘要）；确认后、获取锁后及执行前逐项复核，不再重新枚举纳入新项；确认后新增/替换对象不删除并报 `conflict`/保留项。永不删除项目仓库 `.xmochi`、Git 历史/common dir、trust `baselinePath`、sonar scanner/auto 引用目标、其他安装/程序/用户文件或远端数据。
- **并发与删除安全**：`--purge` 执行前使用现有状态根独占锁和 `sonar` 锁序列化，锁冲突零删除退出 2；锁文件/目录保留不删，避免破坏并发锁或 Windows 句柄。仅执行确认清单：同一目录先删若干文件后某项失败/被占用/被替换时，逐项报告已删/失败/保留/跳过及剩余清单并退出 2，重试重新核实当前实际状态。POSIX 文件/空目录最终删除创建同文件系统、唯一随机的 0700 独占私有隔离目录（mkdtemp 等价的 `Mkdir` 独占语义），以原子不覆盖 rename 把计划对象移入，并固定父目录与私有目录句柄（`os.Root` 基于 dirfd 的 `openat`/`fstatat`/`unlinkat`/`rmdir`，不跟随链接），随后所有身份/元数据/摘要复核与最终 unlink/仅空 rmdir 都相对该固定句柄进行；凭据仅核对元数据，绝不打开/哈希/读取内容。对象身份/摘要不匹配、暂存对象被替换或并发新对象占用原路径/恢复目标时，不删除/不覆盖，保留对象并明确报告恢复路径与未完成原因；恢复使用 link/unlink 或原子不覆盖 rename，私有目录仅在空时清理，失败/残留保留并报告。POSIX 没有通用 unlink-by-fd 原语：独占私有目录＋固定目录句柄＋不覆盖移动是同一用户非协作进程场景下的最佳隔离，不是绝对原子性保证。POSIX 私有隔离父目录预检在 Build 阶段首次改动前完成：对当前可执行文件安装父目录、purge 每个计划删除项/空目录父目录及状态/缓存根等所有将创建私有隔离目录的父目录，以 `O_DIRECTORY|O_NOFOLLOW` 固定父句柄 fstat 核对 owner/mode/sticky/类型；无 sticky 且允许 group/other 写入、无 sticky 且 owner 非当前 euid、sticky 但 owner 为其他非特权 UID、属性/扩展 ACL 不确定等无法保障目录项归属的情形整体拒绝、零改动退出 2，并给出路径/owner/euid/mode/sticky 及可被其他 UID 替换目录项的原因；当前 euid 拥有且仅 owner 可写、sticky 且 owner 为当前 euid 或 root 等安全默认/自定义安装通过。同时在任何首次改动、拿锁或 purge 删除状态/缓存前，核对源可执行文件与父目录归属及有效用户（euid/egid/补充组）对父目录的写+进入权限与 POSIX sticky 源条目移除/改名语义：sticky 父目录中仅源条目 owner、父目录 owner 或 root/特权可移动/改名非己有源条目；有效权限不足、sticky 禁止，或源/父元数据/ACL 不确定时整体拒绝、零改动退出 2，并报告源与父路径、源/父 owner、euid、mode、sticky 及为何不能移位/移除；当前 euid 自有的普通或安全 sticky 父目录及其自有可执行文件等正常路径通过。关闭私有隔离目录前通过固定父目录句柄核对目录项仍为本次创建的对象（身份/类型/无链接）且仅空时移除；被替换（包括替代空目录）、非空、查询失败或固定句柄异常关闭时保留并报告，不误报成功。恢复原路径/暂存清理以恢复前确认/保存的原核准对象身份/元数据同时核对暂存与恢复两个名称仍指向原对象；若两名称同时被替换为同一新对象或任一不符/不确定，保留两个名称/新对象不删除不覆盖。恢复结果明确区分“恢复链接已创建”与“已核实原件恢复”：只有恢复路径与暂存名称均经核对仍指向保存的原核准对象身份/元数据/摘要时才可称已恢复；双名称同指替代新对象、身份/元数据不符、查询失败或无法核实等不得称已恢复、不得称助手接管或写 pendingCleanup，保留涉及对象/替代件及真实位置并报告未完成/冲突、退出 2；原件经核实确已恢复到原路径但暂存清理残留时，消息准确说明原件已恢复及暂存残留真实路径，不误称完全成功。绝不对普通文件执行 chmod（硬链接内容、模式、可执行位不变）；仅只读布局目录按需临时调整并在失败/保留时恢复，只读空目录只按核准身份以不覆盖方式隔离、仅空时移除，不递归。三端首次移动当前可执行文件均使用原子不覆盖语义：POSIX `renameatx_np(RENAME_EXCL)` / `renameat2(RENAME_NOREPLACE)`，Windows `MoveFileExW` 不带 `MOVEFILE_REPLACE_EXISTING`；目标已存在/并发出现时冲突失败，目标原样保留且原可执行文件仍在原路径可用。Windows 所有普通文件（含凭据）、空目录与可执行文件均通过精确对象句柄删除（`FileDispositionInfoEx`/POSIX 语义，忽略只读属性但不修改共享属性），不再用路径 `os.Remove` 快速删除；只读空布局目录通过目录句柄删除且不递归、不触碰其他对象属性；恢复原路径使用不覆盖语义（link/unlink 或 `MoveFileEx` 不带替换标志），并发新对象保留。Windows 恢复成功后清理暂存链接同样先打开并核对精确句柄（元数据权限 `DELETE+FILE_READ_ATTRIBUTES`，不读内容），再按句柄 `FileDispositionInfoEx` 删除，不清除共享 ReadOnly 属性；暂存路径已被替换或查询不确定则保留并报告，不按路径删除未核实对象。二进制最后删除；前置清理失败时保留当前二进制便于修复后重试。
- **平台差异**：POSIX 可安全 unlink 运行中的二进制（不改文件模式）；上述私有隔离目录/固定句柄/不覆盖移动同样适用于可执行文件及恢复后暂存链接清理，共享只读硬链接属性不被修改。Windows 删除当前可执行文件区分 **同步成功**（synchronous）与 **异步待清理**，并在同步按句柄标记删除后明确区分四种状态：**已消失**（确认删除成功，`uninstalled`/`purged` 退出 0，仅此状态算成功）；**已被替换**（原路径出现不同身份的新对象，保留并报告 `replaced`/冲突，退出 2，不删除/不覆盖）；**仍在**（同一原对象未消失，保留并报告 `still_present` 及原因，退出 2，不声称 helper 接管）；**查询失败**（权限/IO 无法确认，保留不确定性并报告 `query_failed`/unknown，退出 2）。四态在逐项结果/JSON 字段与文本中可区分。同步 `still_present`/`query_failed`、恢复冲突、查询不确定等非 helper 保留/未知路径只进入逐项 `items`/`retained`/恢复诊断并给出实际暂存路径，不写入 `pendingCleanup`，也不引导按路径盲删未核实对象。只有确实成功启动短生命周期清理 helper（进程启动成功、继承**精确文件对象句柄**与父进程句柄）后才报告 `pending_cleanup` 与 `pendingCleanup` 精确路径并称接管；运行中的 `xmochi.exe` 被映像占用时，预检先确认可取得删除访问且无外部占用（否则零删除退出 2），确认后在同一目录使用不覆盖改名到暂存名，helper 等待本进程退出后仅对继承的精确对象句柄执行 `FileDispositionInfoEx` 删除（不按路径重试，不误删同名替换对象；breakaway 脱离 OpenSSH 会话作业对象，关闭会话后仍能自动清理），退出后对象自动消失（不伪报已删除）。若 helper 启动失败、存在其他进程占用或其他未完成：报告实际状态与残留位置并退出 2，不称 `pending_cleanup`；不强杀其他进程、不要求管理员权限、不依赖重启或常驻服务。所有文本/JSON 提示与恢复建议只描述已核实状态与保留对象，不会引导用户按路径删除未核实对象；如需处理残留，请先核实对象身份，或重新运行 `xmochi uninstall` 审阅/使用程序自身安全路径。
- **JSON 与退出码**：成功（`uninstalled`/`purged`）退出 0；取消/拒绝/未完成/部分失败/冲突/预检失败/Windows 待清理退出 2；退出码 1 保留给检查违规。`--json` 失败也只在 stdout 输出单行单对象且 stderr 为空，公共字段 `schema/command/run/project/status/exit/reasons` 外加 `purge/result/message/executable/stateDir/cacheDir/projects/impact/items/retained/problems/pendingCleanup/recovery`；`items[]` 给出路径、类别、`action`（delete/retain）与 `status`（planned/deleted/pending_cleanup/failed/retained/skipped 等）以及原因（含 `replaced`/`still_present`/`query_failed`/`identity_changed` 等）与恢复提示，`pending_cleanup` 仅在 helper 确实启动接管时出现。同步 `still_present`/`query_failed` 与恢复冲突等保留项的逐项结果提供实际暂存/隔离路径与不确定说明；CLI 文本与 `--json` 单对象渲染一致，不出现未核实对象按路径删除指引。路径在文本输出中转义控制字符。
- **幂等、重试与恢复**：状态根/缓存根不存在视为无该项可删，不报错；重复卸载幂等。部分失败时按实际逐项报告已删除/失败/保留/跳过项并退出 2；修复权限、占用或冲突后重新运行会重新核实当前状态，继续清理剩余项（已删项不重复误删）。Windows pending 场景退出后由新的隔离会话核实原路径与 `pendingCleanup` 路径是否消失（即使外层 SSH 会话已关闭）；若仍残留，不要按路径删除未核实对象，请重新运行 `xmochi uninstall` 审阅核实，或由维护者按精确路径确认对象身份/归属后再按其安全路径处理。旧的清理注意事项仍适用：不要删除整个安装父目录、其他安装或项目 `.xmochi`，不要对可能共享硬链接的普通文件递归 `chmod`；只读封存目录由卸载按需调整并在失败时恢复。演示脚本使用独立临时目录并自动清理。

## 维护者一次设置

### `init`：交互式接入、只读预览与摘要绑定应用

普通人的最短路径（Go 项目，已安装 Go 工具链并确保 `gofmt` 在 `PATH` 中）是在项目根运行三次以内的命令，且不需要手写 JSON 文件：

```sh
xmochi init         # 普通 TTY：扫描并展示计划与授权详情，确认为 y/yes 后一次写入配置与受保护信任/登记
xmochi check --full # 真实执行（Go 格式检查使用 gofmt -l）
xmochi update       # 需要时升级已安装的正式版二进制
xmochi init --recover  # 仅当上次 init 事务中断且提示需要恢复时显式恢复
```

- **空 Go 项目与显式模板选择**：已识别 Go 模块但 scope 内没有任何 `.go` 文件（例如只有 `go.mod`）时，交互 `init` 的纯模板首屏明确显示“无适用 Go 格式检查”和“暂不能检查”，不生成或授权 `root-gofmt`、不写 trust/registry、不执行工具；确认只生成配置模板（拒绝/EOF/Ctrl-C 不写）。含 `.go` 的 Go 项目默认交互 `init` 仍只询问是否授权执行 `root-gofmt`（保持两条命令路径），确认提示同时提供 `s`/`skeleton` 明确选择仅生成配置模板（不改变默认 `y`/`yes` 授权路径；模板不写 trust/registry、不授权、不执行）。纯模板提示还接受 `s`/`skeleton` 旧别名。
- **普通 TTY 交互引导**：当 stdin/stdout 都是 TTY，且未使用 `--json`、`--preview` 或 `--apply` 时，裸 `xmochi init` 进入交互模式（无项目配置时默认取目录名作为项目 ID，也可加 `--project ID`）。确认前只做纯静态工作区扫描、状态读取（trust/registry 反序列化及文件模式/摘要校验）和只读工具解析（PATH/真实路径/stat/SHA-256），不运行 Git、不启动检查工具、不执行探测、不写项目或状态文件、不联网下载或调用远端。纯模板场景（没有可授权执行项）默认首屏精简为项目、精确配置文件路径及状态、按清单类型汇总、“暂不能检查”、只生成配置模板且不运行工具/不授权/不上传的白话摘要，确认提示为 `生成配置模板？[y/N]（v 查看详情）`；输入 `v`/`view`/`查看` 可按需展示完整计划，但查看本身不确认、不写任何文件，结束后回到未确认提示且不重复查看提示；`s`/`skeleton` 等旧别名仍可确认生成模板。存在可授权执行项或混合项目时仍逐项展示精确 `argv`、scope、文件类别、`tool/adapter/profile/ruleDigest`、实际解析的工具身份（路径、真实路径、模式、大小、mtime、设备/inode、SHA-256）、输入绑定（规则/脚本/源文件/argv 工作区路径 → 相对路径、模式与内容摘要）、将写入的绝对路径与内容类别（`.xmochi/project.json`、状态目录 `trust.json`、`registry/<project>/<producer>.json`）、保留的既有 trust/registry/检查和其他项目、配置缺口、需探测的既有 `json-v1` 范围与依据、Sonar 自动上传既有授权提示、缺失工具与边界说明；重复的同类计划缺口可折叠汇总但保留实际命令、范围、授权与风险信息。只有完整一行 `y`/`yes`（必须以换行结束）才继续授权路径；默认 No，拒绝、空输入、未换行 EOF、Ctrl-C 或其他回答都不写任何项目/授权文件、不执行工具。交互引导的 `init` 不触发自动更新提示，也不显式查询版本；项目内既有命令的探测副作用见下。
- **只读工具线索（Checkstyle / ESLint）**：`init`（含交互摘要、`v` 详情与人类可读的 `--preview`/纯文本 `--apply` 输出；只读线索仅用于人类可读输出，不改变 `--json` 既有字段集或语义）复用 `Discover` 现有只读遍历（深度≤4，跳过隐藏目录及 `node_modules`/`target`/`build`/`dist`/`vendor` 等忽略目录）和现有只读入口查找，为相关项目提供 Checkstyle（Maven `pom.xml` 的 `maven-checkstyle-plugin`/Checkstyle 配置、Gradle `build.gradle(.kts)` 的 checkstyle 插件/任务/配置、常见 `checkstyle.xml` 路径、`mvnw`/`gradlew` wrapper 线索）与 ESLint（`package.json` 的依赖/脚本/`eslintConfig`、`.eslintrc*`/`eslint.config.*` 配置、`node_modules/.bin/eslint` 本地入口与 PATH `eslint`）线索。状态区分：`declared_only`（仅声明：有声明/配置但未发现可执行/可用入口）、`entry_found`（发现入口：项目本地优先，其次 PATH；注明来源、是否位于被忽略依赖目录、是否仅 wrapper、是否需要后续显式授权确认）、`not_found`（未找到：仅在已扫描范围内未发现，附范围说明）、`indeterminate`（无法判断：解析失败、不可读、仅 wrapper 无法确认插件/依赖、共享线索归属不清或深度等范围受限）。`mvnw`/`gradlew` 仅作为 wrapper 线索，不等于 Checkstyle 插件/依赖已装；`node_modules/.bin/eslint` 等被忽略依赖目录入口不保证进入快照或可执行；仅 PATH 入口不冒充项目已装。仅声明/未找到时给出补齐入口或依赖后重跑 `init` 的下一步，不会自动安装、执行、联网或写授权，也不表示检查通过或 complete。同一配置文件/线索被多个模块共享时按工具聚合去重并在详情列出覆盖模块与线索来源；同目录同时存在 `pom.xml` 与 `package.json` 时两类清单分别读取并同时给出线索，但不改变既有模块去重、检查计划、Changes/Gaps、`planDigest`/`--apply` 或确认流程；无相关项目（如仅 Go/Python）不增加工具行或提示噪声。简短首屏每种工具单独一句（保留来源、状态与下一步，不展示声明/入口/共享计数、路径或详细限制，也不逐模块逐文件刷屏）；`v` 详情和人类可读预览保留可审计信息，并将相同声明/共享线索聚合为少量行（保留全部路径、模块范围、来源、共享线索计数与范围限制）。
- **确认与漂移**：确认后，在状态根全局锁内重新读取配置、trust/registry 原始字节与模式、工作区静态快照（含文件模式）和工具身份，并与确认前摘要比较；确认前任何内容/模式/工具或授权文件变化返回 `plan_mismatch`，不修改项目配置、trust、registry 或回执（既有状态锁机制可能保留锁文件），并要求重新运行。旧 trust 中未在确认清单展示的检查只保留原样，不会自动并入 registry 或扩大授权；只合并本次逐项展示并确认的本地授权。
- **只读探测既有 `json-v1`**：已有完整 `argv/report` 但无本机 trust/registry 的 `json-v1` 检查，确认后才在隔离快照工作目录运行一次（不写回执、不改项目配置），验证完整报告、退出码、附件（缺失附件在授权前失败）以及真实执行工具身份/输入绑定；预览明确写出探测范围（该 scope 内由命令 `json-v1` `covered` 声明覆盖）、隔离边界及取消方式。隔离只是快照复制/独立工作目录/事后校验，**不是 OS 安全沙箱**，命令自身可能联网或访问主机其它路径，须在确认前审阅其 `argv`/脚本/规则；Ctrl-C 会取消并回收进程树与临时目录。`tool` 字段取验证后的报告自报值，但受保护授权另行绑定实际解析的工具身份与输入，不只信报告自报字符串。
- **一次写入与中断安全**：确认后写入在状态根独占锁内进行，并以 journal `init-transaction.json` 记录旧配置/状态前像、本事务预期新字节与模式以及写入前已存在目录，按配置 → registry → trust 顺序原子写入并做父目录 fsync；写入 API 明确回报是否已完成 rename 替换，rename 后目录 fsync 失败也会登记可回滚动作。任一步失败按逆序恢复原字节/模式/不存在状态并只清理真正新建的空目录，不留下“有 trust 但缺 registry”的半授权；保留其他项目与既有检查授权，已有受保护项幂等不重写。journal 编码后超过独立安全上限（16 MiB，低于受保护文件 64 MiB 读取上限）时在任何写入前明确拒绝且不改动其他项目/状态。`check` 等读者在 journal 存在且写者持锁时以 `state_busy` 失败关闭，不会观察半提交。
- **待恢复事务：只读检测、显式恢复与旧 apply 协调**：默认非交互预览（`--json`/`--preview`）、交互 `init` 的确认前/拒绝/EOF/Ctrl-C 以及旧 `--apply` 遇到共享状态根中的待恢复 journal 时只读检测、不写任何项目/trust/registry/日志，返回 `state_busy`（或解析错误）并提示 `xmochi init --recover` 或交互明确确认恢复。只有 `xmochi init --recover` 或交互 `init` 中明确回答 `y/yes` 才在状态根独占锁内恢复；交互提示会展示待恢复日志摘要，取得同意后在独占锁内重新读取并对比日志字节/摘要，日志消失、变化/被替换或不可读时拒绝恢复未审阅内容并要求重新运行；恢复执行只使用该已核准日志对象，不重新解析磁盘日志内容，并在恢复执行前及删除日志前复核当前日志仍与已核准对象字节/摘要一致（恢复后清理前发现替换则保留新日志并报告，不删除新日志）。日志路径为目录、权限/IO 读取失败或损坏时，`--recover`、默认预览、`--apply` 和 TTY 一律明确失败（非 0/报错并保留现场），不把读取失败当作“不存在”。恢复仅回滚当前字节/模式仍等于本事务写入结果的文件（已等于旧值/不存在则跳过；Windows 按平台可观测文件模式记录/比较，POSIX 保持精确权限位），任意外部修改/其他事务更新保留 journal、停止并返回 `rollback_conflict`，不覆盖外部新版本或后续项目更新；恢复完成才删除 journal。旧 `--apply` 使用同一共享状态根独占锁，锁内重读/校验摘要并写配置，与交互事务互不覆盖；干净状态下的 v0.3.0 计划摘要/输出/`--apply` 契约不变。交互与旧 apply 的写者会对短暂共享读锁做有限重试（上限 150ms），独占写者冲突立即失败，不会无限等待。
- **登记重建保留历史**：登记文件缺失时，若该 project/producer 的 sealed 历史为空，首次建登仍为 generation 1、空 revokedRuns（零手填）；若发现历史封存回执，自动重建读取其最大 generation 与 run，使用高于历史最大值的不可复用新 generation，并把发现的 run 记入 revokedRuns，使旧代次/旧撤销回执均不能复活；历史不可读/损坏/含异常条目时拒绝自动重建并提示维护者处理。已有合法登记仍保留 generation/revokedRuns/禁用状态与 metadata。`init` 本身不创建或修改 Sonar 自动上传/仓库授权记录或远端状态。
- **保留与拒绝**：已有禁用、profile 不匹配、文件名/身份不匹配、损坏或无法可靠读取的 registry 保留原字节与模式，不自动重启、不重置 `generation`/`revokedRuns`/`checks`、不重建空登记；返回明确原因与维护者修复/重新审阅提示。已有有效 registry 保留其 `generation`/`revokedRuns`/`maxAgeSeconds`/既有 checks，只并入本次确认的检查。已有受信但仅缺 registry 时只补登记，不重写 trust/配置。
- **Go 格式检查**：交互 `init` 审阅确认后，已识别 Go 项目且无既有检查时会生成可运行 `root-gofmt`（`report:"gofmt-v1"`、`argv:["gofmt","-l"]`、`analysis:"Go"`、`rule:"gofmt"`、`tests:false`、`findingExits:[]`），不生成旧 `argv=null` tests 占位模板，也不声称测试或覆盖率；仅检查 scope 内实际 `.go` 文件，不把非 Go 文件计为覆盖。既有检查（含 `json-v1`、必检测试/覆盖率、`scope`/`argv`/`report`）原样保留。缺少 `gofmt` 时不写文件并给出安装/PATH 下一步，不会自动安装或联网下载。
- **已有受支持配置的授权引导**：已有可运行 `gofmt-v1` 或完整 `json-v1` 但没有本机 trust/registry 时，交互 `init` 展示既有命令、范围、工具身份与输入绑定并征求意见；Go 格式检查按已知适配器授权，无需探测。已有完整受信检查及有效登记时幂等重入；已有 trust 但仅缺 registry 时只补登记；Sonar 自动上传既有启用授权会在预览中提示将继续按该既有记录自动上传，`init` 不创建/修改/撤销它。
- **配置模板路线（自定义项目/空 Go 项目）**：普通 TTY `init` 没有可授权内置入口/完整检查，或用户对 Go 项目显式选择 `s`/`skeleton` 时，只生成可编辑 `.xmochi/project.json` 配置模板（同样走状态锁/journal 事务），不执行工具、不生成 trust/registry、不授权；模板确认仅表示写入配置模板，不等同于授权确认。生成后明确提示 `尚未就绪`、当前不能直接检查、未授权且未运行工具，下一步为补齐 `checks`（`argv`/`report` 等）与规则/脚本后重新运行 `xmochi init` 审阅确认授权，并给出双语配置示例锚点（README/usage 的配置上手与维护者一次设置），不引导直接运行 `check`；模板不包含可运行 `root-gofmt`。维护者补齐后再次运行 `xmochi init`，逐项展示并确认后按需探测、写 trust/registry，再运行 `xmochi check --full`；除业务规则/脚本编辑外无需手填 trust/registry JSON，共至多三条 `xmochi` 命令。
- **旧非交互契约保留**：`--preview`（只读）、`--apply <planDigest>`（在共享状态根独占锁内仅写入/规范化 `.xmochi/project.json`，不写 trust/registry、不执行工具）、`--json`、管道/非 TTY 保持 v0.3.0 输出字段、顺序与退出码（含 Go 项目初始化计划摘要兼容），不读取 stdin、不提示；存在待恢复 journal 时默认预览/应用只读失败并提示 `init --recover`。非交互/`--json` 首次接入仍必须用 `--project ID`（缺失返回 `project_required`，非法返回 `invalid_project`，改写已有身份返回 `identity_conflict`）。`--preview` 与 `--apply` 互斥；摘要不匹配返回 `plan_mismatch`/退出 2，不修改项目配置、trust、registry 或回执（既有状态锁机制可能保留锁文件）。非交互/`--json` 初次接入的 `--apply` 仅生成带 `missing_entry` 的可编辑骨架，不会生成可运行的 `gofmt-v1`/`root-gofmt` 入口；可运行 `root-gofmt` 仅在交互 `init` 审阅确认后生成/授权，且无论何种路径仍需信任绑定后 `check` 才能执行。
- **状态语义**：非交互预览返回 `status:"pass"`/退出 0 只表示计划生成成功；非 Go 模板仍可能包含 `gaps[].action:"missing_entry"`（必需 `argv`/`report` 缺失），不代表可以检查。`--apply` 若仍有必需缺口，会返回 `status:"incomplete"`/退出 2，即使 `applied:true` 已写入文件。
- **帮助兼容**：人类文本子命令帮助（`xmochi help init`、`xmochi init --help`）可用且退出 0；`--json` 模式下的 `--help`/`help` 组合保持 v0.3.0 的单一 JSON 输出与退出码语义（例如 `--json init --help` 返回 `usage_error`/退出 2），便于既有调用方解析。
- 其他缺口动作可见 `conflict`（ID/根路径冲突）、`unknown_module`（未发现可识别项目清单）、`dependency_unknown`、`pending_project` 等；修复方向在每项的 `next` 中。未识别或无可用入口时不伪造检查、不自动授权。
- `init` 既有 JSON 输出字段不变：`schema/command/run/project/status/exit/reasons/planDigest/changes/gaps/applied`；只读工具线索仅用于人类可读输出，不新增 JSON 字段，也不参与 `planDigest`、`--apply` 或必需缺口/阻塞判定。

### `.xmochi/project.json` 主要字段

严格 JSON，拒绝未知字段/重复键；配置随项目版本管理。

| 字段 | 说明 |
| --- | --- |
| `schema` | 必须为 `1` |
| `project` | 项目 ID（安全路径段，与 `trust.projects` 键一致） |
| `target` | 可选参考提交/引用（默认增量范围与 `HEAD` 的共同祖先；为空或不可解析时回退 `full` 并在 `scope.reason` 报告 `missing_target` 等原因） |
| `modules[]` | `{id, root, dependsOn}`；`root` 为项目相对路径；`dependsOn` 为模块 ID 数组，`null` 表示依赖未知 |
| `checks[]` | 检查项，见下 |
| `sonar` | 可选公开目标 `{service, key}`；只携带公开选择，不含凭据/令牌/身份字段，本身不授权上传，也不能覆盖本机绑定 |

`checks[]` 字段：`id`、`module`、`analysis`、`rule`、`version`、`source`（可选规则源路径）、`required`、`scope`、`requires`、`argv`、`inputs`、`report`、`tests`、`findingExits`、`severity`（`error`/`warning`/`info`）、`timeoutSeconds`，以及可选 `metrics[]`、`attachments[]`、`remoteRequired`、`projectMetric`。

- `report` 支持 `"json-v1"` 与内置 Go 格式检查 `"gofmt-v1"`；`argv` 必须为非空数组且首元素非空；普通检查的 `scope` 必须非空。
- `"gofmt-v1"`（内置 `gofmt@1` 适配器）：`argv` 必须为 `["gofmt","-l"]`（或指向 `gofmt` 的路径加 `-l`），`tests` 必须为 `false`，不得声明 `metrics`/`attachments`/`projectMetric`；仅 `.go` 文件属于应检/覆盖集合，不包含非 Go 文件，不产生测试计数或覆盖率。工具由适配器显式传入 scope 内实际 `.go` 文件（`--` 分隔并按参数上限分块），只接受相对或映射回快照内的输出路径；未格式化文件报为 findings 并给出 `gofmt -w -- <路径>` 修复提示，整体退出 1；工具非零退出、语法/IO 错误、无法解析输出、空范围均为 incomplete/退出 2，绝不当作通过。`gofmt -l` 本身检查成功时子进程 `childExit=0`，整体退出 1 来自 xMochi 对新发现的判定。
- `projectMetric: true` 的独立项目整体门禁分项必须使用 `scope: []`，且不得有 `source`、`inputs`、`requires`、`tests`、附件、`findingExits`；必须恰有一个必填、带单位和阈值的指标。该标记不表示文件覆盖，也不自行授权上传。
- `attachments[]` 为 `{kind, name}`，用于要求工具产物（如覆盖率报告）；`name` 为单段安全文件名。
- `metrics[]` 为 `{name, unit, required, op?, limit?}`；`op` 仅支持 `gte`/`lte`，`limit` 为规范十进制字符串。

检查工具从隔离快照根目录运行，把 `json-v1` 报告写到标准输出。报告必需/可选字段：`schema:1`、`complete`、`analysis`、`rule`、`version`、`tool`、`environment[]`、`covered[]`、`total`、`findings[]`，可选 `tests{executed,skipped,failed}`、`metrics[]`。`total` 必须等于 `findings` 长度；`covered` 不能有重复/越界路径；`findings[]` 至少包含 `path`、`severity`、`basis`、`fix`，可带 `line`/`column`、`object`/`expression`（或兼容 `signature`/`anchor`）、`controlPath`/`context`、`syntaxEvidence`、`identityVersion` 等身份证据；工具退出码落在 `findingExits` 中表示正常发现了问题。任何重复 JSON 键、缺失字段、无效完成标记、测试计数不一致或范围不完整都不会被当作通过证据。

### `trust.json`

受信策略位于工作区外的受保护状态目录。结构为 `{"schema":1,"projects":{...}}`；每个项目主要字段：

| 字段 | 说明 |
| --- | --- |
| `root` | 项目根绝对路径；必须与实际运行的项目根规范化后一致，不能是子目录或另一个 Worktree |
| `producer` | 可选生产者 ID；与 `registry/<project>/<producer>.json` 对应 |
| `profile` | 受信配置文件名（与登记/profile 一致） |
| `identityVersion` | 问题稳定身份规则版本 |
| `baselinePath` | 可选只读正式基线路径；CLI 从不写入 |
| `historyCommits` | 可选维护者背书的完整小写提交 OID 数组（40/64 位十六进制），仅 `baseline propose` 使用；普通 `check` 不依赖 |
| `checks.<id>` | 受信检查入口绑定：`argv`、`tool`、`adapter`、`ruleDigest`、可选 `toolIdentity`、`inputBinding`、`executionFiles`、`environment`、`dependencies` 以及更严的 `severity`/`required`/`tests`/`timeoutSeconds`/`findingExits`/`attachments`/`metrics` |
| `checks.<id>.toolIdentity` | 可选实际可执行文件身份：`path`/`realPath`/`mode`/`size`/`modTimeNanos`/`dev`/`ino`/`digest`（SHA-256）；`gofmt-v1` 与交互确认的 `json-v1` 写入，每次启动及每个 Go 分块前重新解析比对，路径/内容/模式替换返回 `untrusted_command` |
| `checks.<id>.inputBinding` | 可选工作区输入绑定映射：项目相对路径 → `"<mode>:<sha256>"`（规则源、`source`、`inputs`、`argv` 中工作区相对路径）；确认前漂移返回 `plan_mismatch`，运行时按实际物化快照校验（staged 用索引物化字节，不用现场工作区）；内容/执行位/快照不一致返回 `untrusted_command` |
| `checks.<id>.scope` / `projectMetric` | 新写入的 `json-v1` 受信条目明确保存配置 `scope` 与 `projectMetric` 标志（项目级指标保存 `projectMetric:true` 与空 `scope:[]`）且 `adapter` 必须为内置 `json@1`；`check` 校验配置 scope/标志漂移并拒绝旧授权；普通业务文件内容变化不改变授权；旧手写 `json-v1` trust 缺少新绑定字段时保持 v0.3.0 兼容语义（`adapter` 只需非空稳定标签，如 `custom-json@1`）；内置 `gofmt-v1` 仍严格要求 `gofmt@1` |

- 项目配置中的 `argv` 必须与受信 `argv` 完全一致；受信策略只能加严要求，不能削弱。
- `adapter` 为受信适配器标识：`json@1` 配合 `report:"json-v1"`，或 `gofmt@1` 配合 `report:"gofmt-v1"`；`ruleDigest` 为 64 位小写 SHA-256（交互 `init` 对 Go 格式检查使用内置规则摘要，对 `json-v1` 有规则源时取源文件摘要）；`tool` 为工具标识（生成 Go 格式检查为 `gofmt@1`，既有 `json-v1` 在确认后由隔离校验报告的 `tool` 绑定）。
- `scope` 为可选受信范围字段（相对路径数组）；`gofmt@1` 检查要求其非空且与项目配置 `scope` 集合完全一致，变化会触发 `untrusted_command`；既有 `json-v1` 信任条目无需该字段，保持原语义。
- `executionFiles` 是受保护执行清单（键为项目相对斜杠路径或绝对路径，值为完整文件字节的 64 位小写 SHA-256）；**只对 `baseline propose` 必需**，普通 `check` 不要求。清单必须覆盖实际可执行文件/解释器/脚本/配置依赖及 `argv` 中所有路径操作数；缺失、漂移、角色不明、目录操作数等会返回 `untrusted_command` 并停止执行。执行前、复用和保存前都会复核清单与文件内容。
- `toolIdentity`/`inputBinding`/`scope`/`projectMetric` 为新增可选字段：旧手写 `json-v1` trust 条目缺少它们仍按 v0.3.0 语义兼容；交互 `init` 生成或重新确认的条目会写入并在 `check` 启动、复用判定及 Go 分块执行前复核。相对入口脚本按实际快照模式/摘要（含 staged 索引物化快照，保留 `./` 根目录/子目录显式相对语义，仅无路径分隔符的裸工具名走 PATH；Windows 按平台对象/扩展名与快照模式判定可执行，不用 POSIX 0111 位误拒 `.exe`）校验并从快照路径启动；启动临界段固定已解析可执行路径与身份，进程启动前再次核对，所有启动早退/错误/取消/正常成功路径均恰好一次释放共享读锁。最新 trust 的 producer 与本次冻结值不一致或对应登记缺失/无效时拒绝启动并给出 `xmochi init` 提示。工具身份或规则/脚本/入口模式/scope 漂移必须以 `xmochi init` 重新审阅授权，不能沿用旧授权或旧回执；缺工具时保留原 trust/registry 字节并给出 PATH 提示（有效旧回执在本地工具缺失时仍按回执契约复用，过期回执报 `missing_tool` 而非误报普通 `stale_report`）。
- 只读正式基线（`baselinePath`）通常包含 `schema/project/revision/checks[]`，条目身份由路径、对象、表达式、完整控制路径、`identityVersion` 等组成；`check` 只读它，从不写入，候选文件不会自动生效。

`trust.json` 示例（根路径需替换为实际绝对路径）：

```json
{
  "schema": 1,
  "projects": {
    "shop": {
      "root": "/abs/path/to/shop",
      "producer": "local-runner",
      "profile": "shop-v1",
      "identityVersion": "1",
      "baselinePath": "/abs/path/to/readonly-baseline.json",
      "historyCommits": ["<40-or-64-lowercase-hex-commit-oid>"],
      "checks": {
        "refund": {
          "argv": ["sh", "tools/refund-check.sh"],
          "tool": "refund-check@1",
          "adapter": "json@1",
          "ruleDigest": "<64-lowercase-hex-sha256-of-rule-source>",
          "executionFiles": {
            "tools/refund-check.sh": "<64-lowercase-hex-sha256>"
          }
        }
      }
    }
  }
}
```

### 生产者登记

路径为 `<state>/registry/<project>/<producer>.json`，结构固定，所有字段必须存在：

```json
{"schema":1,"project":"shop","producer":"local-runner","generation":1,"enabled":true,"checks":["refund"],"profile":"shop-v1","maxAgeSeconds":3600,"revokedRuns":[]}
```

- `generation` 与 `maxAgeSeconds` 必须为正整数；`profile` 非空；`checks` 列出允许该生产者产出的检查 ID；`revokedRuns` 列出撤销的 run，撤销后对应回执不可复用。
- 普通 TTY 的 `init` 在确认授权后会自动创建/合并 trust 与该登记（默认 `producer: local-runner`、`profile: xmochi-local-v1`、`generation: 1`、`maxAgeSeconds: 3600`）；已有有效条目幂等保留其 `generation`/`revokedRuns`/`maxAgeSeconds` 与既有 `checks`，只并入本次确认的检查；禁用、profile 不匹配、文件名/身份不匹配、损坏或无法可靠读取的登记保留原字节/模式并拒绝自动修复（不会自动重新启用、重置 generation 或重建空登记）。不会自动放宽权限或删除其他项目/检查。
- 回执封存在 `<state>/sealed/<project>/<producer>/<run>/<check>/`（包含 `receipt.json`、`inputs.bin`、报告与附件，文件只读）。
- 回执验证/复用同时依赖登记的 `enabled`/`profile`/`generation`/`checks`/`maxAgeSeconds`/`revokedRuns` 与回执目录结构、摘要和输入绑定；任一项不匹配都可能返回 `untrusted_receipt`（不要一律当作缺登记）。
- `check` 在调度任何已信任检查前先校验当前 producer 登记与 `generation`/基线一致性：缺失/无法读取/格式无效/禁用/profile、generation 或 checks 不匹配都会在启动工具前以对应原因（`untrusted_receipt`、解析原因或 `stale_report`）阻止执行，并在 `items[].next` 显示实际 `<state>/registry/<project>/<producer>.json` 路径、具体原因与 `xmochi init` 重新授权提示；不先执行再报错，不建议放宽权限。其他生产者签发的有效回执可在本机无对应执行登记时优先验证并复用，避免无谓阻断合法旧证据；本地生产者的执行仍必须有有效登记。

### 受保护状态目录与权限

默认位置（可用系统环境变量覆盖用户配置/缓存根目录）：

| 用途 | macOS | Linux | Windows |
| --- | --- | --- | --- |
| 状态 | `~/Library/Application Support/xmochi` | `${XDG_CONFIG_HOME:-~/.config}/xmochi` | `%APPDATA%\xmochi` |
| 缓存 | `~/Library/Caches/xmochi` | `${XDG_CACHE_HOME:-~/.cache}/xmochi` | `%LOCALAPPDATA%\xmochi` |

状态目录内布局：`trust.json`、`registry/<project>/<producer>.json`、`init-transaction.json`（进行中的 init 事务前像与回滚日志，通常不存在）、`sealed/...`、`plans/<project>/<run>.json`、`proposals/<project>/<id>.json`（及 `<id>--<receiptDigest>.json`）、`sonar/services.json`、`sonar/bindings/<project>.json`、`sonar/auto/<project>.json`、`sonar/facts/{ops,cred}/<project>/<service>/<key>/status.json`（可选只读事实）、`sonar/credentials/<project>/<service>/<key>.json`、`repos/<project>.json`、`locks/`、`receipt-staging/`。缓存目录包含 `runs/` 临时运行区与 `update-check.json`（自动更新缓存）。

保护要求：

- 状态与缓存必须位于工作区之外，路径及组件不得是符号链接/重解析点，必须是目录且不能被其他用户写入。
- POSIX 上目录权限为 `0700`、普通文件 `0600`（凭据文件仅属主可读写）；封存回执文件为只读 `0444`。不要用 `chmod 777` 或把状态放到仓库内。
- Windows 上拒绝重解析点，使用受保护 ACL（仅当前用户/系统/管理员可写；凭据文件还要求其他主体不可读），并限制子进程树。不要把状态目录放到共享/公共可写目录。
- 同一状态目录可包含多个项目；手工修改 `trust.json` 时按项目 ID 合并，不要覆盖其他项目。演示脚本只在自己创建的隔离临时 HOME/状态根内操作。

## 日常 `check`

```sh
xmochi check                                  # 默认增量
xmochi check --full
xmochi check --staged
xmochi check --base <REV>
xmochi check --recheck <RUN>
xmochi check --full --reuse <PATH>
xmochi --json check --full
xmochi check --remote-scan --scanner /abs/path/sonar-scanner [--remote-timeout 15m]
```

| 模式/选项 | 行为 |
| --- | --- |
| 默认（增量） | 取 `target` 与 `HEAD` 唯一共同祖先，按提交/暂存/未暂存/未跟踪四层计算净差与保守影响；无 Git（`no_git`）、未出生分支（`unborn`）、缺目标（`missing_target`）、浅历史（`shallow_history`）或多共同祖先（`no_unique_base`）时回退 `full` 并在 `scope.reason` 报告 |
| `--full` | 检查全部应检对象与测试要求；不要求 Git |
| `--staged` | 只读取 Git 索引对象快照（与 HEAD，未出生分支按空树），不受未暂存工作区修改影响；非 Git 返回 `git_unavailable` |
| `--base REV` | 只接受单个提交为起点；解析失败返回 `invalid_base` 与范围对象 |
| `--recheck RUN` | 继承保存的原计划范围与固定引用，但仍走正常授权与复用判断，可能返回 `source="reused"`，不保证重新启动工具；原计划缺失/不可信、信任摘要变化、跨 Worktree 或当前项目不匹配返回 `invalid_plan`；原基点对象丢失返回 `base_unavailable`；输入在检查期间变化返回 `input_changed` |
| `--reuse PATH` | 受信封存目录内的复用查找线索，不绕过输入/授权/结构验证 |
| `--remote-scan` | 显式授权一次远端 Scanner 上传与门禁回读；需要显式受信绑定与服务信任；`--scanner` 为绝对路径，`--remote-timeout` 为正时长（默认 15 分钟）；未绑定项目仅做本地检查 |
| `--json` | 标准输出只有一个 JSON 对象；解析/用法错误也输出最小公共字段，退出码与 JSON `exit` 一致 |

范围选项（`--full`/`--staged`/`--base`/`--recheck`）互斥；`--scanner`/`--remote-timeout` 必须与 `--remote-scan` 同用。

退出码：`0` = `pass`；`1` = `violation`；`2` = `incomplete`（未完成、用法/配置/授权/清理/远端问题）。`check` JSON 顶层字段：`schema/command/run/project/status/exit/reasons/scope/snapshot/baseline/remote/remoteRun/items`（无 scope 的用法错误只有公共字段）。`scope` 包含 `requested/actual/baseArg/base/target/reason/changes/modules/impact`；`remote` 固定八字段 `state/service/key/bindingRevision/trustRevision/reasons/observedAt/validUntil`；`remoteRun` 包含 `state/gate/reasons/next/scannerVersion`。

增量模式没有任何变化或可检对象时，不执行任何工具：文本输出会提示“无增量变化，未执行任何检查…首次完整体检请运行 `xmochi check --full`”，JSON 顶层可带可选 `notice` 字段，分项为 `not_applicable`/`none`；此时的 `status:"pass"`/退出 0 只表示本次没有增量检查，不代表首次完整体检已执行，首次完整体检请运行 `xmochi check --full`。

- 运行中的 `check` 在初始预检、每次启动（含 `gofmt` 每个分块）、复用候选验证及写回执前读取同一已提交快照的 `trust.json` 与该 producer 登记；最终短提交边界在同一状态根共享读锁内再次确认无活动事务/journal、复核最新 trust、每个待提交/已复用项自身 producer 登记的启用/profile/generation/checks/revokedRuns 及本次 run 撤销状态、以及待提交回执的 sealed rename，固定结果所依据的授权快照后再计算最终退出码。写者先取得独占锁时 `check` 返回 `state_busy`、丢弃未发布 staging、不封存并清理；`check` 先取得共享锁时允许按已提交有效授权完成封存，写者随后进入。封存前晚撤销不误通过/不封存；封存后下一次复用仍按最新登记拒绝。共享锁只约束遵循协议的协作写者，外部手工直接编辑状态文件不承诺被锁拦截，但后续检查/恢复仍校验内容与权限。

Go 格式检查（`report:"gofmt-v1"`）的条目行为：

- 适配器只把当前 scope 内实际 `.go` 文件按参数上限分块传给 `gofmt -l -- <files>`（不读 stdin、不调用空参数、不递归猜测），`expected`/`covered` 仅包含这些 `.go` 文件；非 Go 文件不在覆盖声明中。
- 未格式化文件以文件级 finding 报出（`path`、`severity:"error"`、`basis`、`fix` 如 `gofmt -w -- main.go` 或安全转义后的路径），整体 `status:"violation"`/退出 1、`reason:"new_error"`；`gofmt` 本身正常退出时 `childExit=0`。
- 缺工具（`missing_tool`，含安装/PATH 下一步）、空 Go 范围（`no_applicable_objects`）、语法/IO 等非零退出（`unexpected_exit`，带脱敏 stderr 摘要）、无法解析或越界输出（`invalid_report`）均为 incomplete/退出 2，不产生通过结论。
- 有效执行同样封存回执，同输入合法复用（`source:"reused"` + `receipt`）；授权、执行前/后复核与 `json-v1` 一致，不绕过 `validateReport`/`finalizeEvidence`/信任边界。

条目 `items[]` 关键字段：`id/module/analysis/rule/version/required/tool/environment/expected/covered/input/state/source/receipt/producer/generation/childExit/tests/reason/next/counts/issues/metrics`。

- `state`：`clean`、`findings`、`incomplete`、`not_run`、`not_applicable`。
- `source`：`executed`（本次启动受信工具）、`reused`（合法复用已封存回执，带 `receipt`）、`none`（未执行，配合 `reason`/`next`）、`sonar`（窄等价远端证据替代）。
- `childExit`：工具进程退出码；`counts`：`{existing,new,fixed,uncertain}`；`issues[]` 含 `class/severity/path/line/column/object/basis/fix`。
- 整体 `pass` 可能来自复用；验收实际执行请看 `source="executed"` 与 `childExit`（见 README 验收表）。
- `--recheck RUN` 继承原计划/范围与固定引用，但仍走正常授权与复用判断，**仍可能返回 `source="reused"`，不保证重新启动工具**：例如把违规修复后恰好恢复为最初干净的完全相同字节，再执行 `--recheck` 或普通检查都可能得到 `reused`（合法复用旧回执，带 `receipt`），不能据此声称本次执行过工具。要让修复后的检查真正执行，需产生新的逻辑输入（例如内容有变化）并运行 `xmochi --json check ...`，确认目标条目的 `items[].source == "executed"` 以及 `childExit`（`0` 或配置的 `findingExits` 值）；不要只看整体 `pass`/退出 `0`。`reused` 是合法复用、有 `receipt` 引用，适合结果通过但不证明本次新执行。

封存、复用与只读语义：

- 每次检查把输入快照复制到私有缓存运行区，不原地运行，不把 `.git` 带入副本；受信工具在独立进程组/进程树中运行，受限超时、输出上限与 JSON 深度；超时、取消、输出超限、后代泄漏、清理未确认均按未完成处理（`timeout`/`output_limit`/`canceled`/`process_leak`/`cleanup_unconfirmed`）。
- 有效执行在登记根下原子发布回执；同项目、同受控环境、同输入可合法复用（`--reuse` 只是线索）。输入、HEAD/目标/索引等在运行中变化会产生 `input_changed` 并丢弃受影响结论。
- 历史归属按规则版本、稳定身份（路径、对象、表达式、控制路径、`identityVersion`）区分 `new`/`existing`/`fixed`/`uncertain`；缺失身份证据或控制上下文时返回 `identity_uncertain` 而非猜测。`baseline` 字段只读配置的正式基线，CLI 从不写正式基线。
- 常见检查未完成原因：`missing_entry`（配置缺入口）、`missing_tool`（工具不可用）、`untrusted_command`（trust/根/入口/规则摘要不匹配）、`untrusted_receipt`（登记/回执验证问题）、`config_missing`/`no_checks`/配置解析错误、`scope_incomplete`、`zero_tests`、`tests_missing`、`incomplete_report`、`missing_attachment`、`stale_report`、`duplicate_key`、`metric_missing`、`metric_unit_mismatch`、`metric_invalid_limit`、`baseline_unverified`、`remote_required`。

## `baseline propose`

```sh
xmochi baseline propose --history <REV> --check <ID>
xmochi --json baseline propose --history <REV> --check <ID>
```

- 只生成供人工审核的**本机候选**，写入私有状态目录 `proposals/<project>/<id>.json`（证据绑定版本另存为 `<id>--<receiptDigest>.json`）；不写正式基线，候选不生效、不影响普通 `check`。
- `--history` 解析一次并固定到完整提交对象 ID；非法/歧义/非提交/对象不可用返回 `invalid_history`。只读使用历史提交文件快照，不执行历史提交中的配置或代码。
- 必须在 `trust.json` 当前项目中由维护者声明 `historyCommits`（完整小写 40/64 位十六进制提交 OID）；合法提交未列入返回 `history_unapproved`。这是维护者对“已核实早于改动的允许起点”的背书，CLI 不按时间或差异推断。
- 正例必须在对应检查的受信策略中提供 `executionFiles`；缺失/非法/漂移/未覆盖 argv 执行文件路径返回 `untrusted_command` 并停止，不启动工具、不复用、不写候选。
- 在隔离副本中按当前受信入口重新取证（完整范围 `mode=full`），复用相同报告/指标/身份契约；缺输入返回 `missing_input`，缺必需指标返回 `metric_missing`，低于门槛返回 `threshold_failed`，无法证明稳定身份返回 `identity_uncertain`，来源/父基线在途变化返回 `baseline_changed`。
- 候选条目按稳定身份聚合为一个条目，包含 `count`/`locations`（稳定排序并保留重复位置）与旧/新分区摘要、与当前工作区的差异 `changes[]`；失败时返回 `problems[]`（`{code,module,check,path,next}`，仅脱敏相对路径）。
- 限制：没有正式基线发布、审核或恢复流程；`check` 只读配置的正式基线文件，不读取候选替代正式基线；不自动扩大同仓 Worktree 共享范围。

## Sonar 接入

命令总览：

```sh
xmochi sonar list
xmochi sonar status
xmochi sonar trust <ID> https://<host>[/path]
xmochi sonar revoke <ID>
xmochi sonar bind <ID> <PROJECT_KEY>
xmochi sonar unbind
xmochi sonar authorize /abs/path/sonar-scanner
xmochi sonar unauthorize
xmochi sonar map <CHECK> <SONAR_METRIC_KEY> <UNIT>
xmochi sonar unmap <CHECK>
xmochi check --remote-scan --scanner /abs/path/sonar-scanner [--remote-timeout 15m]
```

### 离线登记与状态

- `sonar list` 展示本机登记服务；`sonar status` 计算 `remote` 固定状态与 `auto` 信息。登记、绑定、撤信、查询与映射本身不连接服务、不读取凭据、不探测/扫描/上传。
- 推荐顺序：`sonar trust ID ORIGIN` → `sonar bind ID KEY` → `sonar status`。`ORIGIN` 必须是不含内嵌凭据/查询/片段的 HTTPS 来源（可带路径前缀）；同一 ID 换地址返回 `origin_conflict`；撤销后 `revoked=true` 且修订递增。
- 绑定按项目唯一；`bind` 拒绝跨项目复用同一 `(service,key)`（`ambiguous_target`）；`unbind` 清除绑定并递增修订；未知服务/项目返回 `unknown_target`/`config_missing`。
- `sonar status` 顶层可返回 `pass`/0 即使 `remote.state="unbound"` 或 `auto.valid=false`（它只表示状态查询完成，不是远端通过）。`remote` 状态优先级与原因：`ambiguous`（`ambiguous_target`）→ `untrusted`（`trust_revoked`/`trust_missing`，可附变更原因）→ `changed`（`binding_changed`/`trust_changed`/`identity_changed`）→ `unbound`（`unbound`）→ `unverified`（`binding_unverified`/`trust_unverified`/`clock_unverified`/`fact_conflict`/`fact_missing`/事实错误）→ `unavailable`/`credential_missing`/`credential_invalid`（有效事实）→ 其他事实不可用。状态输出时间为 UTC。

### 凭据文件

仅从受保护本机路径 `<state>/sonar/credentials/<project>/<service>/<key>.json` 读取，与权威绑定项目/服务/目标键完全一致；不搜索环境变量、相邻身份或其他项目/服务记录。

```json
{"schema":1,"project":"demo","service":"s1","key":"demo-key","identity":"<sonar-login>","scopes":["gate","scan"],"token":"<secret>"}
```

- 字段固定且严格解析（拒绝未知/重复字段、符号链接/重解析点）；`schema` 必须为 `1`；`scopes` 必须同时包含 `scan`（上传并执行分析，需要 SonarQube 项目 Execute Analysis 权限）与 `gate`（读取任务/门禁，需要 Browse 权限）；`identity` 必须与 SonarQube 返回的提交者登录名一致。
- POSIX 权限仅属主可读写（目录 `0700`/文件 `0600`）；Windows 使用受保护 ACL，拒绝其他主体可读的 ACE，无法安全解析时保守拒绝。缺失、失效、错项目、权限不足均立即有界失败，不读取 stdin、不弹浏览器、不借用其他身份。
- 令牌不进入 `argv`、URL、终端/JSON、诊断、普通日志、计划/回执/缓存或本地检查子进程环境；仅在本次独立 Scanner 子进程环境中以 `SONAR_TOKEN` 传递。

### 显式扫描与自动上传授权

**显式入口**：`check --remote-scan --scanner ABS [--remote-timeout DURATION]` 保留显式授权语义；未绑定项目即使带 `--remote-scan` 也只做本地检查（`remoteRun.state="unbound"`）；配置 `remoteRequired` 的检查缺少合格远端结果时退出 2 并保留本地分项。`--scanner` 必须是官方 SonarScanner CLI 的绝对路径，启动前用 `--version` 核对版本；`--remote-timeout` 默认 15 分钟。

**自动上传授权**：`sonar authorize ABS` 要求当前项目配置、受信项目根、有效绑定与受信服务（不需要管理员权限，也不需要修改项目配置）；它把项目根、服务/目标键、绑定/信任修订、Scanner 绝对真实路径与内容 SHA-256、授权修订号绑定到 `<state>/sonar/auto/<project>.json`。之后普通 `check` 与 `--recheck` 只在授权当前有效（记录、绑定/信任修订、Scanner 路径/内容、本地 trust 策略与共享 Worktree 范围均匹配）时，在每次符合条件的运行中自动上传至多一次（授权为持久启用，可在后续符合条件的运行再次使用）；未配置、仅项目配置/环境变量、目标或 Scanner 不匹配时零凭据读取、零 Scanner 探测、零远端请求/上传。`sonar unauthorize` 递增修订、关闭自动上传并清空映射；显式 `--remote-scan` 不因撤销自动授权而失效。自动回执与授权摘要绑定，撤销或重新授权后旧自动回执不可按当前输入复用。

**扫描与回读流程**：先对受信 HTTPS 来源做无凭据连接/路由探测（不跟随 301/302/303/307/308，不改路径，不跟随登录），再携带凭据核验固定来源上的项目键；随后以固定项目键与独立快照/全新工作目录启动 Scanner，只采信本次回执中的 `projectKey`/`serverUrl`/`ceTaskId`；只按该 `ceTaskId` 轮询 `/api/ce/task`，要求任务/项目/提交者匹配且 `SUCCESS` 并给出 `analysisId`；只按该 `analysisId` 请求 `/api/qualitygates/project_status`，禁止回退 `latest` 或仅凭 `projectKey` 查询。任务失败/取消/超时、响应不归属、缺少 `analysisId`、未知门禁均阻断并退出 2；真实门禁 `ERROR` 退出 1。

**授权与安全边界**：本地授权无效时在读取凭据、启动 Scanner 或联网前按 `untrusted_command` 等语义有界失败；扫描/轮询/回读/封存/裁决前后复核输入快照、本地授权、绑定/信任/授权/映射与凭据引用，变化时取消旧任务、不发布暂存回执、清空旧门禁并退出 2。`remoteRun` 只包含固定状态枚举与安全原因码，不回显服务端诊断/身份/令牌。常见远端原因：`scanner_missing`/`scanner_invalid`/`scanner_version_failed`/`scanner_failed`/`scanner_timeout`/`scanner_report_missing`/`scanner_report_invalid`/`scanner_report_mismatch`、`credential_missing`/`credential_invalid`/`credential_forbidden`/`credential_changed`、`portal_redirect`/`portal_auth_required`/`portal_login_page`、`connection_failed`/`remote_timeout`、`project_unverified`、`task_failed`/`task_canceled`/`task_timeout`、`analysis_missing`/`gate_unknown`、`remote_gate_failed`、`authorization_changed`/`remote_authorization_missing`/`remote_authorization_invalid`/`scanner_changed`/`binding_changed`/`trust_changed`/`trust_revoked`/`untrusted_command`/`input_changed`/`cleanup_unconfirmed`/`process_leak`/`unsupported_coverage_format`、`remote_required`。

**Project Analysis Token 限制**：仅项目分析令牌可能在项目预检（`/api/components/show`）返回 403；首版不绕过 403、不改用其他身份或降级探测。推荐使用在目标项目具备 `Browse` + `Execute Analysis` 权限的项目限定用户令牌（非管理员即可）。凭据中的 `scopes` 字段是本机声明，不替代服务端实际授权。

### 窄等价映射与覆盖率交接

`sonar map CHECK SONAR_METRIC_KEY UNIT` 只接受显式声明 `projectMetric: true` 且 `scope: []` 的独立项目整体门禁单指标分项（无 `source`/`inputs`/`requires`/测试/附件/`findingExits`，恰一个必填带阈值指标）；映射绑定检查语义摘要、本地指标名、Sonar 指标键、单位、阈值精度、`scope=project` 与授权修订，需已有启用的自动授权；`sonar unmap CHECK` 移除映射。形状不符返回 `ineligible_check`，单位不匹配/非法指标键返回 `invalid_target`，无自动授权返回 `remote_authorization_missing`。

运行时仅在以下条件全部满足时以 Sonar 证据窄等价替代该分项：

- 本次为完整项目执行（`scope.actual="full"` 且无增量/历史基线），且存在本次唯一 CE 任务 → `analysisId` → 质量门禁条件（未被忽略、无重复/歧义）；
- 该条件的 `metricKey`、比较方向（本地 `gte` 对应 Sonar `LT`；本地 `lte` 对应 `GT`）、`errorThreshold`、`actualValue` 精确十进制比较结果与条件/门禁状态一致；
- 匹配时 `source="sonar"`、`metrics[].source="sonar:<metricKey>"`、`expected=[]`、`covered=[]`（不复制成文件覆盖），本地工具调用 0 次且不产生本地回执。

任何缺条件、不匹配、被忽略、重复/歧义、映射未选/已改/授权变更或不可比时走保守路径：本地执行或按既有回执契约合法复用。需要文件覆盖、规则语义、历史基线、findings、混合/多指标、自定义分析、产物生产者或依赖其产物的检查永远本地执行/合法复用，不因项目整体门禁匹配而跳过；不声称通用 Sonar 等价。真实门禁 `ERROR` 即使本地全绿仍退出 1；必检证据缺失退出 2。

**同快照覆盖率产物交接**：声明附件 `kind` 的本地构建/测试/覆盖率项在扫描前执行或合法复用，其通过校验的本次产物字节写入同一私有运行目录下的兄弟目录 `coverage-handoff/`（位于源码树与 Scanner 工作目录之外，随运行临时区清理）；只使用本次快照物化并复核的实际文件清单与该 handoff 摘要，不读工作区旧文件或上次残留。支持的显式 `kind`：

- 通用 XML：`coverage`、`coverage-generic`、`coverage-generic-xml`、`coverage-xml` → `-Dsonar.coverageReportPaths=`
- JaCoCo XML：`coverage-jacoco`、`coverage-jacoco-xml`、`jacoco`、`jacoco-xml` → `-Dsonar.coverage.jacoco.xmlReportPaths=`
- JS/TS LCOV：`coverage-lcov`、`lcov`、`coverage-javascript-lcov`、`javascript-lcov`、`coverage-js-lcov`、`js-lcov` → `-Dsonar.javascript.lcov.reportPaths=`

同格式多文件用逗号连接；任何其他以 `coverage`/`jacoco`/`lcov` 开头但未列出的格式必须返回 `unsupported_coverage_format` 并阻断本次上传（零 Scanner/零远端请求），不得默默按通用 XML 传入。

## 同仓多 Worktree

```sh
xmochi repo authorize
xmochi repo status
xmochi repo revoke
```

- 先完成原受信根的本地 `trust.json` 与一次本地检查；项目配置 `.xmochi/project.json` 随 Git 共享；可选公开 `sonar: {service, key}` 只携带公开目标，不含凭据，不自行授权。
- `repo authorize` 在当前项目配置存在的 Git 仓库显式授予共享范围，写入受保护 `<state>/repos/<project>.json`，绑定项目、原始受信根、Git 公共目录规范化真实路径与目录真实身份（Linux/macOS 使用设备号+inode；Windows 使用规范化公共目录身份）、启用状态与修订。当前根与受信根都必须是同一仓库的 Git 注册 Worktree（按 Git top-level 与双向 `.git`/`worktrees/.../gitdir`/`commondir` 登记核对）。
- 授权后，每个含同一项目配置的同仓注册 Worktree（包括授权后新建的 `git worktree add`）可直接 `check`，共享本机受信项目检查执行边界与自动上传授权（需显式 `sonar authorize`）；每个 Worktree 使用独立工作区快照、索引/产物、回执与计划，跨 Worktree 不互相发现/复用回执，跨 Worktree `--recheck` 返回 `invalid_plan`。共享范围不扩展到 `baseline propose`、正式基线或远端历史写入。
- 不继承：独立 clone（公共目录身份不同）、复制出的普通目录/非 Git 配置、伪造 `.git` 指针、未执行 `repo authorize` 的旧单根配置；Worktree 中公开 `sonar` 目标与权威绑定不符、检查命令/规则摘要改变、信任策略不匹配时返回 `untrusted_command`，不执行本地工具、不读凭据、不探测 Scanner、不发起网络请求或上传。
- 自动上传授权在存在仓库授权记录时必须绑定当前仓库真实身份与非重用修订；重新 `repo authorize` 递增修订会使旧自动授权失效（主根与兄弟根一致），需要重新 `sonar authorize`。`repo revoke` 先原子禁用权威记录并递增修订，再撤销自动授权记录（清空映射/递增修订）；即使辅助清理失败，权威记录已禁用且任何根都不能再使用旧自动上传（输出 `authorityRevoked`/`autoRevoked`/`cleanupError` 反映结果）。原始受信根的本地单根信任仍有效时，可继续显式 `check --remote-scan`（若其本地授权有效）。
- 错误：非 Git/无注册 Worktree/不可用返回 `repo_unavailable`；当前根与受信根非同一仓库返回 `repo_mismatch`；无仓库授权记录时 `repo revoke` 返回 `repo_authorization_missing`；无效共享目标等返回 `untrusted_command`；`repo status` 顶层 `pass`/0 只表示查询完成，需看 `authorization.valid`/`currentWorktree.valid`/`auto.valid`。

## 错误恢复（补充）

除 README 的常见表外，以下按阶段列出更完整的原因码与恢复方向。所有诊断优先用 `xmochi --json ...` 获取稳定字段；不要通过放宽权限、伪造 trust/registry、复制不明回执或关闭校验来“修好”。

| 阶段/原因码 | 含义与恢复 |
| --- | --- |
| `usage_error`（2） | 参数/子命令/互斥选项错误；按 `xmochi help` 与本文命令格式修正。 |
| `invalid_project` / `project_required` / `identity_conflict` / `plan_mismatch` / `write_failed` | `init` 项目标识非法/缺失/试图改写已有身份/摘要不匹配/写入失败；修正后重新预览并应用；`plan_mismatch` 与冲突不修改项目配置、trust、registry 或回执（既有状态锁机制可能保留锁文件）。 |
| `config_missing` / `no_checks` / `invalid_json` / `invalid_value` / `missing_field` / `duplicate_key` / `unsupported_schema` / `unsupported_adapter` | `.xmochi/project.json` 或策略/报告 JSON 缺失、严格解析失败、字段值非法或不支持的 schema/适配器；按 `reasons` 修正，当前报告适配器为 `json-v1` 与内置 `gofmt-v1`。 |
| `missing_entry` / `missing_tool` / `untrusted_command` | 项目配置缺入口、工具不可执行、或工作区外受保护策略/根/argv/规则摘要不匹配。`next` 会给出缺口、受保护 `trust.json` 实际路径、应批准的 argv/scope 及 `xmochi init` 引导；缺工具会指出工具名/PATH 且不会自动安装。由维护者在工作区外修复/补齐；不要放宽权限或照抄演示。共享 Worktree 先确认原受信根已 `repo authorize`。 |
| `untrusted_receipt` / `stale_report` / `baseline_unverified` | 回执或正式基线结构/摘要/输入绑定不可信、过期或登记不匹配（见 README `untrusted_receipt` 说明）。缺/无效/禁用登记会在执行前阻止并显示实际 `registry/<project>/<producer>.json` 路径与原因；核对 trust/项目配置一致性、权限与路径安全，或运行交互 `xmochi init` 重新授权；用当前受信入口重新执行取得新回执，不要复制回执或关闭校验。 |
| `no_applicable_objects` / `unexpected_exit` / `invalid_report`（Go 格式检查） | Go 格式检查 scope 内没有 `.go` 文件、`gofmt` 非零退出（如语法/IO 错误）或输出无法解析/越界；按 `next` 调整 scope、修复 Go 文件或工具入口后重试，不得到通过结论。 |
| `state_busy` | 状态根有并发 `init` 事务/独占锁或待恢复 journal；`check` 在最终边界失败时清理未发布 staging、不封存/不启动后续工具；`init` 默认预览/拒绝只读提示恢复，可运行 `xmochi init --recover` 或交互确认恢复；不会观察/执行半授权状态。 |
| `rollback_conflict` | 恢复事务时发现 journal 目标当前字节/模式既不是本事务旧值也已不是本事务写入的新值（外部修改或其他事务更新）；保留 journal、停止且不覆盖外部新版本，需维护者核对后重试 `xmochi init --recover`。 |
| `timeout` / `output_limit` / `process_leak` / `cleanup_unconfirmed` / `canceled` | 工具超时、输出超限、派生子进程未回收、运行副本清理未确认或取消；修复挂起/子进程问题后重试；清理异常会阻断远端上传。 |
| `scope_incomplete` / `zero_tests` / `tests_missing` / `incomplete_report` / `missing_attachment` / `metric_missing` / `metric_unit_mismatch` / `metric_invalid_limit` / `threshold_failed` | 覆盖/测试/完成标记/附件/指标控件不满足；补齐真实执行证据与正确单位/阈值；`threshold_failed` 为阻断性违规（退出 1），其余通常未完成（退出 2）。 |
| `input_changed` / `invalid_plan` / `base_unavailable` / `invalid_base` / `git_unavailable` / `git_error` / `index_invalid` / `index_conflict` | 输入或引用在检查期间变化、原计划/基点不可用、非 Git 暂存模式、Git 对象/索引错误；在输入稳定后重新检查，必要时重新生成计划；不要沿用旧门禁。 |
| `invalid_history` / `history_unapproved` / `missing_input` / `identity_uncertain` / `baseline_changed` | `baseline propose` 历史起点非法/未批准、历史输入缺失、身份证据不足或来源漂移；维护者审阅后补齐 `historyCommits`/`executionFiles` 或修复诊断，重新生成候选。 |
| `ambiguous_target` / `binding_unverified` / `trust_missing` / `trust_revoked` / `untrusted` / `unverified` / `unavailable` / `credential_missing` / `credential_invalid` / `credential_forbidden` / `credential_changed` | Sonar 本地绑定/信任/事实/凭据问题；按 `sonar list`/`sonar status` 与上文顺序修复登记、凭据作用域/权限/ACL 或重新登记；403 改用项目限定用户令牌；不绕过/借用身份。 |
| `portal_redirect` / `portal_auth_required` / `portal_login_page` / `connection_failed` / `remote_timeout` / `project_unverified` / `invalid_response` / `sonar_unavailable` | 来源/路径前缀不是 SonarQube 本身、网络失败、超时、项目键/凭据不匹配或响应无效；核对受信来源、路由与网络后重新显式发起；不会跟随跳转或转发凭据。 |
| `scanner_missing` / `scanner_invalid` / `scanner_version_failed` / `scanner_version_unverified` / `scanner_start_failed` / `scanner_failed` / `scanner_timeout` / `scanner_report_missing` / `scanner_report_invalid` / `scanner_report_mismatch` / `scanner_changed` | Scanner 路径/配置/版本/运行/回执问题；通过 `--scanner` 提供官方 SonarScanner CLI 绝对路径与 Java 环境，核对权限与输出后重试；运行中变化会取消并需重新发起。 |
| `task_failed` / `task_canceled` / `task_timeout` / `analysis_missing` / `gate_unknown` / `remote_gate_failed` / `submission_mismatch` / `submission_unverified` / `task_unverified` | Sonar 服务端任务/分析/门禁无法核验或失败；任务失败/门禁未知/超时退出 2；真实门禁 `ERROR` 退出 1（`remote_gate_failed`）；修复后重新执行。 |
| `remote_authorization_missing` / `remote_authorization_invalid` / `authorization_changed` / `binding_changed` / `trust_changed` / `trust_revoked` / `identity_changed` / `unsupported_coverage_format` | 自动授权/映射/绑定/信任在运行中失效或覆盖率附件格式未知；核对 `sonar status`/`auto.valid`、重新 `sonar authorize`/`sonar map` 或改用受支持的覆盖率 kind；未知格式阻断上传。 |
| `remote_required` | 配置要求远端结果但本次未取得合格远端证据；检查绑定/凭据/Scanner/远端状态后重试，不把本地结果当作满足远端必检。 |
| `repo_unavailable` / `repo_mismatch` / `repo_authorization_missing` | 当前目录不是可用注册 Worktree、与受信根不是同一仓库、或尚未 `repo authorize`；在原受信根确认 Git 注册关系并执行 `repo authorize`；独立 clone/复制目录不继承。 |
| `incomparable_version` / `unsupported_platform` / `no_release` / `release_fetch_failed` / `invalid_release` / `asset_unavailable` / `download_failed` / `checksum_invalid` / `checksum_mismatch` / `invalid_asset` / `replace_failed` / `update_failed` | 显式 `update` 的版本不可比较/平台不支持/无正式 Release/下载或校验失败/替换失败；替换前失败保持旧安装；POSIX 替换后失败尝试回滚，仅回滚成功提示已恢复；回滚失败按备份确认有效/缺失/未知三态提示（仅确认有效文件给出绝对路径与安全恢复步骤：PATH 有 `perl` 时给精确目标路径单次 rename 命令，缺少时保留备份并给人工核对/处理步骤而不回退不安全 `mv`；目标目录/未知不指导直接恢复），Windows 保持既有回滚与旧件路径提示；检查网络或使用正式 Release 构建后重试；安装脚本失败同样保留旧安装。 |

## 升级细则

- 安装脚本：重跑 `install.sh`/`install.ps1` 即升级到最新正式 Release；校验和与归档校验通过后才替换。失败（下载/校验/归档/权限/占用）保留现有二进制。
- 显式更新：`xmochi update` 只在最新正式版更高且校验通过时替换当前实际可执行路径。POSIX 同步保存旧文件备份，替换后内容/元数据/权限检查失败会尝试回滚，仅回滚成功提示已恢复旧件；回滚失败区分备份确认有效/确认缺失/无法确认：仅确认有效文件时给出备份绝对路径；目标为常规文件或已缺失且 PATH 中有 `perl` 时给出经 POSIX shell 单引号字面引用、调用 `perl` 内建 `rename` 的精确目标路径单次重命名命令（目标变为目录时真实 `rename` 失败、不移动备份，失败不退出调用者 shell；缺少 `perl` 时不提供不安全 `mv` 回退，保留备份并给人工核对/处理步骤），缺失时不提已保留且不给恢复源，未知时只给核对路径与步骤；目标为目录或目标状态无法确认时不引导直接恢复。正常成功仅清理本次备份一次，warning 按探测结果区分确认残留、确认消失（无 warning）与未知状态（说明无法确认并给核对路径，不写成已保留或已删除）。重试不会删除保留备份，按提示恢复旧件后可再次更新。**版本边界：由 v0.4.0 二进制发起的首次更新仍由 v0.4.0 内置旧逻辑执行，本修复仅在带修复版本已运行后生效。** Windows 更新运行中的自身时保持既有改名备份/回滚行为；成功但旧备份被占用无法删除时返回既有 pending cleanup `warning` 并保留 `.xmochi-old-*`，退出 `xmochi` 后手动删除（不适用上述 POSIX 三态探测、绝对路径或 `perl`/精确 rename 指引）。
- 自动提示：交互模式每 24 小时最多查询一次公开 Release 元数据，不自动安装；关闭用 `XMOCHI_NO_UPDATE_CHECK=1`。缓存损坏/权限异常/网络失败均静默跳过，不影响原命令退出码与 stdout。
- 状态兼容：升级不会改写已有 `trust.json`/`registry`/封存回执；若旧规则或旧回执绑定过时，按错误恢复重新执行取得当前证据。

## 平台原生验证边界

公开仓库可核实的事实：

- CI（`.github/workflows/ci.yml`）在 `ubuntu-latest`、`macos-26-intel`、`windows-latest` 运行 `go build ./...`、`go vet ./...` 与 `go test ./... -count=1`（macOS/Windows 测试超时为 15m），并检查 `install.sh` 语法与 `install.ps1` 解析，以及用 `scripts/release` 交叉构建/校验六个发布制品。
- 发布工作流（`.github/workflows/release.yml`）在正式 `vX.Y.Z` tag 上先构建并校验六个资产，再发布含 `checksums.txt` 的正式 Release；发布前不会修改既有 Release，失败清理 draft。
- 官方安装脚本与 [examples/quickstart.sh](../examples/quickstart.sh) / [examples/quickstart.ps1](../examples/quickstart.ps1) 已使用官方 v0.3.0 正式版在 **macOS arm64、Ubuntu x86_64、Windows x64（PowerShell 5.1）** 原生实测通过；**PowerShell 7、`darwin/amd64`、`linux/arm64`、`windows/arm64`** 等未原生验证，真实 Sonar/Scanner/凭据/升级网络路径也未验证。文档不声称所有平台均已原生通过。
- Go 格式检查依赖宿主 `PATH` 中可执行的 `gofmt`（Go 工具链）；不会自动安装或联网。它只检查 Go 文件格式，不代表测试通过或覆盖率；其他语言/测试/覆盖率仍通过既有 `json-v1` 检查或手工配置。
- 其他构建目标（`darwin/amd64`、`linux/arm64`、`windows/arm64`）由发布流程构建并校验归档/校验和/内嵌版本；本次未在对应平台原生运行。Windows 的只读备份清理、凭据 ACL、路径/重解析点与作业对象等行为不在 quickstart 覆盖范围，请以 Windows 实际输出和 CI/边界测试为准；遇到问题请按 [CONTRIBUTING.md](../CONTRIBUTING.md) 提交最小脱敏信息。

## Agent Skill

仓库在 `skills/xmochi/` 提供官方 Agent Skill（入口 [`skills/xmochi/SKILL.md`](../skills/xmochi/SKILL.md)，按需引用 `references/`，最小适配示例在 [`examples/shellcheck/`](../skills/xmochi/examples/shellcheck/README.md)）。它独立于其他项目，不附带自动安装脚本；使用前请先按[安装、升级与卸载](#安装升级与卸载)安装 `xmochi` CLI。

### 安装到 Agent

将完整的 `skills/xmochi/` 目录复制或符号链接到目标位置，保持文件名与 `SKILL.md` 不变（请自行复制或创建链接；首版没有自动安装命令）：

| Agent | 项目级位置 | 用户级位置 | 附加方式与说明 |
| --- | --- | --- | --- |
| Pi | `.agents/skills/xmochi/` 或 `.pi/skills/xmochi/` | `~/.agents/skills/xmochi/` 或 `~/.pi/agent/skills/xmochi/` | 也可用 `pi --skill <skills/xmochi 路径>` 显式加载。Pi 1.12.0 的隔离加载器已验证可发现；项目 `.agents/skills` 从当前目录向上查找至仓库根。 |
| Codex CLI | 仓库内 `.agents/skills/xmochi/`（从当前目录向上查找至仓库根） | `$HOME/.agents/skills/xmochi/` | Codex CLI 0.180.0 已验证项目发现并列出技能；默认列表可能只显示名称，必要时用 `$xmochi` 显式指定。 |
| Claude Code | `.claude/skills/xmochi/` | `~/.claude/skills/xmochi/` | 支持将技能目录做成符号链接；Claude Code 2.1.358 的启动加载日志已验证项目技能被发现。其官方文档未把 `.agents/skills` 列为加载位置，因此不要用该路径代替 `.claude/skills`。 |

以上加载验证仅在 macOS arm64、上述版本的隔离加载环境完成；不同宿主/版本的技能发现、选择与自动触发行为可能不同，本版不宣称所有宿主都会自动触发，真实模型对话中的自动触发、其他版本/宿主和 Windows/Linux 未验证。目录须整体复制或链接（包含 `references/` 与 `examples/`）；未自动加载时请使用宿主的显式技能入口。

### 调用与行为

加载后，直接对 Agent 说“帮我接入 xMochi”。Skill 会：

1. **先只读静态盘点整仓**：已有 lint/format/test/coverage 规则、构建/测试命令、CI、脚本与忽略目录，带相对路径证据与真实覆盖边界，汇总为“可复用 / 需最小适配 / 缺失 / 建议”；此阶段不运行项目命令、不写文件。
2. **等待你明确批准**后再增量编写 `.xmochi/project.json` 和最少适配脚本，不覆盖既有配置，不默认改 CI、阈值或业务代码，不安装依赖。
3. 由你在真实终端运行 `xmochi init` 审阅。纯配置模板场景首屏给摘要和提示 `生成配置模板？[y/N]（v 查看详情）`：`v`/`view`/`查看` 仅展示完整计划、不确认不写入，`y`/`yes`（及旧别名 `s`/`skeleton`）只生成配置模板，不授权、不探测、不运行工具，生成后提示“尚未就绪”，需补齐配置后重新运行 `init` 审阅授权。存在可授权检查或混合计划时仍逐项审阅，只有完整一行 `y`/`yes` 才写入/更新配置与信任登记并按需探测；Agent 不代你输入确认、不手改 trust/registry；探测与正式检查分开对待。
4. 用 `xmochi --json check --full` 与复检验证实际执行/复用、`expected`/`covered`、测试与覆盖率证据及缺口；发现活动 Sonar 自动上传授权或无法确认时会暂停并报告，不上传、不读取凭据。

最小适配示例及实测说明见 [`skills/xmochi/examples/shellcheck/README.md`](../skills/xmochi/examples/shellcheck/README.md)。

## 相关文档

- [README（简体中文）](../README.md) / [README (English)](../README.en.md)
- [贡献指南](../CONTRIBUTING.md)
- [行为准则](../CODE_OF_CONDUCT.md)
- [安全报告说明](../SECURITY.md)
- [变更记录](../CHANGELOG.md)
