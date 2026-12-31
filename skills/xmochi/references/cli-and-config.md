# xMochi CLI、配置与授权（v0.5.0 公开契约）

本文只记录本 Skill 首版用到的本地能力；完整背景见仓库 `README.md`、`docs/usage.md`、`docs/usage.en.md`。以下结论基于公开 v0.5.0（tag `v0.5.0`）源码、公开 CLI 帮助与隔离实测。

## 1. 公开命令与范围

```text
xmochi [--json] init [--preview] [--apply DIGEST] [--project ID] [--recover]
xmochi [--json] check [--full | --staged | --base REV | --recheck RUN] [--reuse PATH]...
xmochi [--json] check ... --remote-scan [--scanner ABS] [--remote-timeout DURATION]
xmochi [--json] version
xmochi help [command]            # 人类可读；`xmochi init --help`/`check --help` 也可
```

- `version` 输出 `xmochi v0.5.0`（`--json version` 为 `{"schema":1,"command":"version","run":"...","name":"xmochi","version":"v0.5.0"}`）。
- `init`、`check` 属于本 Skill 范围。`baseline propose`、`sonar ...`、`repo ...`、`update`、`uninstall`、`--remote-scan` 需要单独的用户请求与授权/确认流程，首版不自动做；不要自动 `xmochi update` 或 `xmochi uninstall`。
- `--json` 可放在子命令前；解析/用法错误也只输出一个 JSON 对象并带公共字段，退出码与 JSON `exit` 一致。

## 2. `init` 与授权生命周期

| 调用方式 | 行为 |
| --- | --- |
| `xmochi init`（stdin/stdout 都是 TTY，无 `--json/--preview/--apply`） | 交互式，分两条路径。**纯配置模板**（没有可授权执行项）：首屏精简为项目、配置文件路径/状态、清单汇总、“暂不能检查”和白话摘要，确认提示为 `生成配置模板？[y/N]（v 查看详情）`；`v`/`view`/`查看` 按需展示完整计划但不确认、不写文件，随后回到未确认提示；`y`/`yes`（及旧别名 `s`/`skeleton`）只生成配置模板，不写 trust/registry、不授权、不探测、不执行工具，生成后提示“尚未就绪”。**授权路径**（存在可授权检查或混合计划）：逐项展示精确 `argv`、scope、工具身份、输入绑定、写入路径与缺口（重复同类缺口可折叠）；只有完整一行 `y`/`yes`（带换行）才写入配置（如需）并原子写 `trust.json` 与 `registry/<project>/<producer>.json`，按需探测新的 `json-v1` 检查；`s`/`skeleton` 显式选择仅生成配置模板。默认 No；拒绝、空行、EOF、Ctrl-C 等不写文件、不执行工具。 |
| `xmochi init --json --preview --project ID` | 只读预览；不写文件、不探测工具、不执行检查。缺失配置时非交互必须带 `--project`，否则 `project_required`。预览 `status:"pass"` 只表示计划生成成功，且可能包含 `missing_entry` 占位；**不代表可执行**。没有可识别清单的仓库即使已手工声明模块与检查，预览也可能返回 `unknown_module`/退出 2；交互式 init 的硬冲突只有模块/身份冲突和待确认项目，手工模块配置仍可审阅授权（已实测）。 |
| `xmochi --json init --apply DIGEST --project ID` | 只写入/规范化 `.xmochi/project.json`（摘要必须匹配预览）；不写 trust/registry，不探测、不执行。仍有必需缺口时可能已写文件但返回 `status:"incomplete"`/退出 2。 |
| `xmochi init --recover` | 仅用于恢复上次中断的 `init` 事务；默认预览/拒绝遇到待恢复日志会返回 `state_busy` 并保持只读。 |

关键行为：

- **模板摘要、查看与授权确认要分开（v0.5.0）**：纯模板首屏只给摘要和 `生成配置模板？[y/N]（v 查看详情）`；`v`/`view`/`查看` 仅展开完整计划，不确认、不写文件、返回提示时不重复查看提示；`y`/`yes`（及旧别名 `s`/`skeleton`）只写配置模板，不授权、不探测、不运行工具，生成后明确“尚未就绪”且不引导直接 check；必须补齐 `checks` 与规则/脚本后重新运行交互 `init` 进入授权确认。授权路径需完整一行 `y`/`yes` 才写授权并按需探测；探测仍不等同正式 check。
- **确认后已有 `json-v1` 检查的探测**：已有完整 `argv`/`report` 但本机没有 trust/registry 的配置，交互 `init` 在用户确认后会在隔离快照中运行一次命令做探测，校验完整报告、退出码与输入，然后写入受保护授权。**探测是授权流程的一次隔离校验，不是正式 `check` 结果**；正式验证仍需另行 `check --full`。探测不是 OS 安全沙箱：命令本身仍可能访问宿主或网络，因此必须让用户审阅精确命令与脚本。
- **配置写法与授权匹配（区分两类变化）**：`init` 会把配置中的检查与既有授权对比。
  - **受信配置字段变化**：例如同名检查修改 `argv`（以及同类与既有 trust 不匹配的受信配置字段）时，旧授权下 `check` 报 `untrusted_command` 且不启动工具；交互 `init` 在出现确认提示前返回 `trust_conflict`（退出 2），保留既有授权摘要、模式与 mtime，不写配置/信任/登记文件，也不探测。需要修正配置使其与既有信任一致（或按维护者流程处理）；当前 CLI 对尚未解决的同名配置不匹配会在确认提示前退出 2，不走普通确认更新。不要手改 `trust.json`/`registry`。
  - **仅绑定输入文件变化**：`argv` 等配置字段不变，只修改已绑定的适配脚本或输入文件内容/模式时，旧授权下 `check` 仍先报 `untrusted_command`（退出 2、不启动工具）；但交互 `init` 会显示“重新审阅工具/输入绑定”及输入绑定旧→新摘要，在用户输入 `y` 后更新 trust、退出 0（无重复工具探测），之后 `check` 才按新授权执行（实测）。这不属于确认前 `trust_conflict`。
- **自动模板**：交互 `init` 在 Go 模块含 `.go` 文件且无检查时可添加内置 `gofmt-v1`；只有 `go.mod`、无 `.go` 时不会生成无效的 Go 检查，而是按纯模板首屏说明“无适用 Go 格式检查”和“暂不能检查”，并按上述摘要/查看/配置模板路线处理。非交互 `--preview` 仍可能显示旧的 `*-tests` 占位（`argv`/`report` 为 null）与 `missing_entry` 缺口——不要把这些占位写入新配置。
- **重复运行与增量**：配置、trust、registry 已一致时，用户再次确认交互 `init` 只提示“已确认：配置与授权已存在且一致，未改写文件”，不重写配置/状态、不重复探测；已有合法登记的 `generation`/`revokedRuns` 保留。配置只追加批准的异名检查时，原有检查/字段不变，CLI 只合并新增授权并扩展现有 registry 的 `checks`。
- **事务与恢复**：`init` 写文件使用状态根锁和事务日志（`init-transaction.json`）。遇到 `state_busy`、`plan_mismatch`、`rollback_conflict` 时不要删除状态文件或并发重试；让用户按提示运行 `xmochi init --recover` 或重新审阅。`state_busy` 也用于并发写者冲突。
- **活动 Sonar 自动上传提示**：交互 `init` 若检测到本机已有有效的 Sonar 自动上传授权，会在审阅输出中提示后续普通 `check` 可能继续自动上传；此时先暂停并向用户报告，不要当作普通本地检查继续。
- **状态位置**：`trust.json`、`registry/`、回执与事务日志在工作区外的受保护目录（macOS `~/Library/Application Support/xmochi`；Linux `${XDG_CONFIG_HOME:-~/.config}/xmochi`；Windows `%APPDATA%\xmochi`）。不要把它们加入仓库或改权限绕过校验。

## 3. `.xmochi/project.json`

严格 JSON，拒绝未知字段、重复键、错误类型。配置随项目版本管理；包含凭据或未知字段会导致失败。

最小可运行结构（以 Go 内置格式检查为例）：

```json
{
  "schema": 1,
  "project": "my-project",
  "target": null,
  "modules": [
    {"id": "root", "root": ".", "dependsOn": []}
  ],
  "checks": [
    {
      "id": "root-gofmt",
      "module": "root",
      "analysis": "Go",
      "rule": "gofmt",
      "version": "1",
      "required": true,
      "scope": ["."],
      "argv": ["gofmt", "-l"],
      "report": "gofmt-v1",
      "tests": false,
      "findingExits": [],
      "severity": "error",
      "timeoutSeconds": 120
    }
  ]
}
```

### 顶层字段

| 字段 | 说明 |
| --- | --- |
| `schema` | 必须为 `1` |
| `project` | 项目 ID，安全路径段（非空、非 `.`/`..`、≤128、无路径分隔符/控制字符、无首尾空白）。已有配置不得改写；非交互 `init` 未带 `--project` 会返回 `project_required`。 |
| `target` | 可选；默认/`null` 时增量范围用 `HEAD` 共同祖先，缺失或不可解析时回退 `full` 并在 `scope.reason` 说明。首次检查请直接 `check --full`。 |
| `modules[]` | 每个 `{id, root, dependsOn}`；`id` 安全段且唯一，`root` 为项目相对斜杠路径（`.` 表示根），`dependsOn` 必须存在：字符串数组（引用已知模块、不得自依赖/重复）或 `null` 表示依赖未知。 |
| `checks[]` | 见下表；没有运行入口的检查不要写。 |
| `sonar` | 可选公开 `{service,key}`，不含凭据；不授权上传。首版不要主动填写。 |

### `checks[]` 字段

| 字段 | 必填 | 说明 |
| --- | --- | --- |
| `id` | 是 | 安全段且唯一 |
| `module` | 是 | 必须引用已有模块 ID |
| `analysis` | 是 | 非空字符串，与报告一致 |
| `rule` | 是 | 非空字符串，与报告一致 |
| `version` | 是 | 非空字符串，与报告一致 |
| `required` | 是 | 必检为 `true`；无证据时为 `incomplete` 退出 2，阻断通过 |
| `scope` | 是 | 项目相对路径数组；普通检查必须非空；适配器必须覆盖其中全部快照文件（`gofmt-v1` 只匹配 `.go`）。`.` 会匹配全仓文件，别把未分析的文件包含进来。 |
| `argv` | 是 | 非空字符串数组且 `argv[0]` 非空；从隔离快照根目录执行，不经过 shell。可运行检查必须给出真实值，不能为 null。 |
| `report` | 是 | `"json-v1"` 或 `"gofmt-v1"`；不支持的适配器报错。 |
| `tests` | 是 | 是否要求测试计数证据。`true` 时报告必须带 `tests{executed,skipped,failed}` 且执行到有效测试；未真实运行测试就填 `false`。 |
| `findingExits` | 是 | 允许表示“正常发现问题”的正整数退出码数组（建议升序、无重复）；工具/解析错误退出码不应放这里。 |
| `severity` | 是 | `error` / `warning` / `info`；只在 `error` 的新 finding 形成阻断（见 `json-v1` 参考）。 |
| `timeoutSeconds` | 是 | 正整数 |
| `source` | 否 | 规则源文件相对路径；存在则进入规则摘要与输入绑定，缺失会报错。仅在有真实规则/配置文件时填写，否则省略。 |
| `inputs` | 否 | 适配器依赖的文件路径（如脚本、配置）；进入输入绑定，变更需重新交互授权。 |
| `requires` | 否 | 报告 `environment` 需证明的环境项；不需要时不填，避免虚假声明。 |
| `metrics` | 否 | `[{name, required, unit, op?, limit?}]`；`op` 只能 `gte`/`lte`，`op` 与 `limit` 必须同时出现，`limit` 为十进制字符串/数字；仅在适配器能真实测量且与现有门禁一致时声明。 |
| `attachments` | 否 | `[{kind,name}]`；首版不接入文件附件/覆盖率交接。 |
| `remoteRequired` | 否 | 需要远端证据；首版不使用。 |
| `projectMetric` | 否 | 仅用于项目整体门禁的纯单指标分项，要求 `scope: []` 等严格条件；首版不使用。 |

### `gofmt-v1`（内置 Go 格式检查）

- `argv` 只能是 `["gofmt","-l"]`（或指向 `gofmt` 的路径 + `-l`；适配器会显式传入 scope 内 `.go` 文件）；`tests:false`；不能声明 `metrics`/`attachments`/`projectMetric`。
- 只覆盖 scope 内实际 `.go` 文件，不覆盖其他文件，不代表测试或覆盖率；不要用它声明测试/覆盖率证据。
- 未格式化文件是 `severity:"error"` 的 finding（`state:"findings"`、`childExit:0`、`reason:"new_error"`、退出 1）；缺 `gofmt` 是 `missing_tool`，空 `.go` scope 是 `no_applicable_objects`，工具异常是 `unexpected_exit`/`invalid_report`，均为未完成退出 2。

## 4. 快照范围、scope 与绑定（容易踩坑）

- **隔离快照**：Git 仓库中快照来自已跟踪文件加未被 `.gitignore` 的未跟踪文件；`.git` 不进入副本；非 Git 目录递归复制（跳过 `.git`，符号链接记录为不安全）。每次检查在私有缓存副本运行，不写回项目。被忽略的依赖目录（`node_modules`、`.venv`、`target` 等）不会出现在快照中，因此依赖这些目录的既有命令可能不可执行；需要网络/凭据/外部宿主路径的工具默认不适合接入。
- **scope 与 covered**：扫描 scope 后，xMochi 计算快照中文档集合（`expected`，`gofmt-v1` 只取 `.go`）。`json-v1` 报告的 `covered` 必须包含全部 `expected`；适配器不能声明未看过的文件，也不能漏掉 scope 内的文件（否则 `scope_incomplete`）。目录 scope 会包含目录内所有文件，所以宁可缩小 scope 或让适配器覆盖全部文件。
- **输入绑定**：`source`、`inputs`，以及 `argv` 中出现的已存在工作区文件路径，会变成受保护的输入摘要（内容+模式）。修改这些文件后旧 `check` 返回 `untrusted_command`（退出 2、不启动工具），必须让用户重新运行交互 `xmochi init` 审阅授权。若仅绑定输入文件内容/模式变化而配置字段（如 `argv`）未变，交互 `init` 会展示旧→新输入绑定并允许用户确认更新（退出 0、无重复探测），之后 `check` 按新授权执行；只有配置字段与旧授权不匹配时才会在确认前遇到 `trust_conflict`。业务源文件应通过 `scope` 进入检查，不要把源文件逐一作为 `argv` 参数（除非确实希望每次改动都要求重新授权）；传目录给适配器不会绑定目录内文件。
- **快照中的配置文件**：如果适配器读取 `.shellcheckrc`、`eslint.config.*` 等项目规则文件，且希望其变化受审查，可放进 `inputs` 或 `source`；普通源文件放在 scope 即可。`.xmochi/adapters/...` 脚本自身也在快照中，既会被 `argv` 文件路径也会被 `inputs` 绑定。
- **多模块**：`modules` 表达真实模块边界；每个检查绑定一个 `module`。xMochi 自动发现会按清单文件（`package.json`、`go.mod` 等）识别模块，无法识别的项目可手工写 `modules`；没有真实入口的模块标为缺失，不要添加空检查。多模块示例：根 Go 模块用 `root-gofmt`（`scope:["."]`），子目录 `scripts` 模块用 Shell 检查（`scope:["scripts"]`），两者可同时授权与执行。

## 5. `check` 输出与退出语义

```sh
xmochi check --full               # 首次完整体检（不要求 Git）
xmochi --json check --full
xmochi --json check --recheck <RUN>
xmochi check --staged             # 仅 Git 索引；非 Git 返回 git_unavailable
xmochi check --base REV           # 单个提交起点
```

- 默认 `check` 是增量模式，需要 Git；没有变化/可检对象时不执行任何工具，文本会提示，JSON 可带 `notice`，分项为 `not_run`/`not_applicable`。**首次验证必须用 `--full`**；无增量/全跳过/占位/缺口不能算首次通过验收。
- **Sonar 自动上传防护**：`sonar status` 是只读查询（不连接服务、不读取凭据、不探测/上传），完整输出包含 `auto:{configured,enabled,valid}` 与 `remote:{state,...}`；实测未配置项目返回 `auto:{configured:false,enabled:false,valid:false}`、`remote.state:"unbound"`、退出 0。普通 `check`/`--recheck` 在存在有效自动上传授权时可能自动上传（无需 `--remote-scan`）：正式 check 前运行 `xmochi --json sonar status`，仅当 `auto.configured/enabled/valid` 全为 false 且无异常时继续；任一为 true、命令失败或无法确认时暂停 check 并报告阻塞，不执行修改 Sonar 状态的命令（不 `trust`/`bind`/`authorize`/`revoke`/`unauthorize`/`map`），不继续上传。`sonar status` 顶层 `pass` 只表示查询完成，必须看 `auto.*`。
- 退出码：`0` = `pass`；`1` = `violation`；`2` = `incomplete`（配置/授权/工具/范围/取消/清理等未完成）。
- `check` JSON 顶层包含公共字段与（有 scope 时）`scope/snapshot/baseline/remote/remoteRun/items`。`items[]` 关键字段：`id/module/analysis/rule/version/required/tool/environment/expected/covered/input/state/source/receipt/producer/generation/childExit/tests/reason/next/counts/issues/metrics`。
  - `state`：`clean`、`findings`、`incomplete`、`not_run`、`not_applicable`。
  - `source`：`executed`（本次启动受信工具）、`reused`（合法复用封存回执，有 `receipt`）、`none`（未执行）、`sonar`（远端替代，本 Skill 不涉及）。
  - `counts`：`{existing,new,fixed,uncertain}`；`issues[]` 含分类、严重级别、位置、依据和修复提示。
  - `childExit`：实际子进程退出码（如 `gofmt -l` 发现未格式化文件时仍可能为 0；adapter 通常为 1）。
- **`pass` 可能是 `reused`**：`--recheck` 和普通检查在相同受控输入下可复用旧回执；不能仅凭 `status:"pass"` 声称本次执行过工具。要确认实际执行，看目标条目的 `source=="executed"` 和 `childExit`（以及对应 finding 结果）。同输入立即再查通常是 `reused`；改动逻辑输入后再查/复检才通常 `executed`。
- 常见顶层/分项原因：`new_error`、`test_failed`、`threshold_failed`、`missing_entry`、`missing_tool`、`untrusted_command`、`scope_incomplete`、`incomplete_report`、`tests_missing`、`zero_tests`、`unexpected_exit`、`exit_report_mismatch`、`input_changed`、`invalid_plan`、`state_busy`、`cleanup_unconfirmed`、`timeout` 等。按 `next` 修复；不要通过伪造报告、手改 trust、降低 scope 或关闭校验来“修好”。

### 常见排错

| 现象 | 处理 |
| --- | --- |
| `project_required` / `invalid_project` / `identity_conflict` | 非交互预览首次需 `--project ID`；不要改写已有项目的 `project`。 |
| `missing_entry` | 检查的 `argv`/`report` 缺失（常见于自动占位）；补上真实可执行入口和 `report`，或删除未接入占位。 |
| `untrusted_command`（旧授权下的 check） | 配置/受信 argv/工具身份/规则源/输入绑定不一致，或绑定脚本被修改；先停下核对命令、scope 和脚本。若只是绑定输入文件内容/模式漂移而配置字段未变，可由用户重新交互运行 `xmochi init` 审阅并确认更新；若为 `argv` 等受信配置字段不匹配，随后 `init` 会在确认前报 `trust_conflict`，需先解决配置/信任不一致（不要手改 trust/registry）。 |
| `untrusted_receipt` / `stale_report` | 登记/回执无效或过期；按 `next` 或重新交互授权/新输入执行，不要复制回执。 |
| `missing_tool` | 工具不在 PATH 或不可执行；提示用户安装/配置 PATH（不自动装），并验证工具可在快照中运行。 |
| `scope_incomplete` / `incomplete_report` / `invalid_report` | 报告未覆盖 scope 内全部对象、`complete` 非 true、字段/类型错误等；修适配器覆盖与严格 JSON，不伪造通过。 |
| `tests_missing` / `zero_tests` | 声明了 `tests:true` 但报告缺真实测试计数或未执行有效测试；要么真实执行并报告次数，要么不要把未运行的测试声称为测试检查。 |
| `unexpected_exit` / `exit_report_mismatch` | 工具异常退出的码未列入 `findingExits`，或 finding exit 未带 findings；检查适配器错误处理，不要盲目把错误码加入 `findingExits`。 |
| `state_busy` / `plan_mismatch` / `rollback_conflict` | 有并发写者/待恢复事务，或确认前内容/工具变化；按提示让用户运行 `xmochi init --recover` 或重新审阅；不要删日志/状态文件。 |
| `trust_conflict`（init，确认提示前） | 配置受信字段（实测同名检查改 `argv`；以及同类与既有 trust 不匹配的配置字段）与既有 trust 不一致；保留既有授权、不写文件、不探测、不启动工具；需修正配置使其与既有信任一致（或按维护者流程处理），不能用旧授权执行。不要手改 trust/registry。 |
| `invalid_plan`（recheck） | 原 check 的计划/信任/范围已变（如重新授权或跨 Worktree）；重新审阅后发起新的检查，不把新 `--full` 当作原 `--recheck`。 |

## 6. 重复接入、缺依赖与取消（首版要点）

### 重复接入与增量合并

- 重复执行同一接入请求或再次运行交互 `xmochi init` 时，先读取现有 `.xmochi/project.json` 并保留 project id、模块与检查。内容/授权已一致时，用户确认后 CLI 报告“配置与授权已存在且一致，未改写文件”，配置、trust、registry 的字节与可观测 mtime 均不变（已实测）；不需要重写或重新探测。
- 仅新增经批准的异名检查时，旧检查对象保持原样，trust 只并入新检查授权，registry 保留既有 `generation`/`revokedRuns` 并扩展 `checks`（已实测 generation 1/revokedRuns [] 不变）。不得覆盖同 id 检查；同名检查修改受信配置字段（实测改 `argv`）时，旧 `check` 返回 `untrusted_command` 且不执行，交互 `init` 在出现确认提示前返回 `trust_conflict` 且不写状态、不探测（已实测）；仅绑定脚本/输入文件内容或模式变化而配置不变时，旧 `check` 同样报 `untrusted_command` 且不启动，但交互 `init` 会显示“重新审阅工具/输入绑定”并可由用户确认更新 trust，退出 0、不重复探测，之后 `check` 才能按新授权执行（实测）。
- 新文件/覆盖已有文件/删除检查/改 scope、阈值或 CI 属于原审批范围外变更，需重新展示差异并取得审阅；不接受“同一次口头同意”覆盖未展示的变更。

### 缺 CLI、工具或依赖

- 缺 `xmochi` CLI：仍可做静态盘点并给出方案与缺口，但不调用任何 `xmochi` 命令（包括 preview/version/init/check）、不安装；由用户按公开文档安装后继续。
- 缺内置工具（如 Go 缺 `gofmt`）：交互 `init` 在授权前报 `missing_tool`、退出 2，不写项目/授权状态、不执行工具（已实测）；不要手填 trust 或安装工具。只有 `go.mod` 没有 `.go` 文件时无适用 Go 检查，不生成 `root-gofmt`、不声明 Go 覆盖。
- 已授权检查的 `argv[0]` 工具缺失（如 PATH 中没有解释器/launcher）：`check --full` 返回 `incomplete`/退出 2、`reasons:["missing_tool"]`，对应 item `state:"incomplete"`/`source:"none"`，不启动工具且既有 trust/registry 字节不变（已实测）；报告缺失依赖，不自动安装，不伪造通过。
- 适配器内部的嵌套子依赖缺失（如 ShellCheck 适配器找不到 `shellcheck`）与 launcher 缺失原因码不同：适配器向 stderr 报错并退出 2、stdout 无有效 JSON，CLI 返回 `invalid_json`/`incomplete`/退出 2（实测）；仍是未完成而非通过，不要混同为 `missing_tool` 或伪造报告。需要被忽略目录中的依赖（`node_modules`、`.venv` 等）默认同样视为不可执行缺口。
- 缺少覆盖率附件/真实测试产物时检查不能通过：`tests_missing`/`zero_tests`/`missing_attachment` 等属于未完成或缺口；首版不接入附件/覆盖率交接，只报告缺口。

### 取消、拒绝与中断

- 交互 `init` 确认前输入 `n`、空行、Ctrl-D EOF、Ctrl-C 等均退出 2，不写配置/trust/registry、不执行探测（已实测）；未换行输入/EOF 按公开源码与文档也只拒绝，不写入。不要用管道喂 `y` 或脚本自动确认。
- 纯模板首屏输入 `v`/`view`/`查看` 只展示完整计划，不确认、不写入并返回未确认提示（不是取消或确认）；输入 `y`/`yes`（及旧别名 `s`/`skeleton`）只生成配置模板，不授权、不探测、不执行工具，并以“尚未就绪”退出 2；补齐配置后再运行交互 `init` 才进入授权路径。
- 用户确认后、探测运行中按 Ctrl-C：取消并回收探测进程树/快照临时目录，不写授权；若提示计划漂移/待恢复事务则停下重新审阅。
- `check` 被用户中断、超时、取消或清理未确认（`canceled`/`timeout`/`cleanup_unconfirmed` 等）属于未完成退出 2，不计通过；只清理本次自己的异常子进程和临时文件，不终止无关进程，不丢弃用户修改。用户拒绝或未回答时 Skill 直接停止，不继续任何写入或执行。

## 7. 首版范围外

- Sonar 绑定/上传/扫描（除 `sonar status` 只读核对外的 `sonar ...` 操作、`check --remote-scan`）、正式基线（`baseline propose`）、同仓多 Worktree（`repo ...`）、自动更新检查、附件/覆盖率交接、项目级 `projectMetric` 与远端必检：除非用户明确要求并另行审阅授权，否则不执行、不声称支持。
- CLI 生命周期操作（`xmochi update`、`xmochi uninstall [--purge]`）由用户按 README/使用指南自行决定；本 Skill 不自动调用或清理用户安装。
- 需要凭据、联网、修改业务代码、自动装依赖或修改 CI/阈值才能跑通的检查：只报告缺口，不自行改造。
