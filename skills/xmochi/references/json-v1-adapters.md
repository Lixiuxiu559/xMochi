# `json-v1` 报告契约与最小适配器

`json-v1` 是 xMochi 对**自定义检查命令**的严格报告协议。工具的原生输出（如 ESLint JSON、ShellCheck JSON、JUnit、SARIF、文本日志）**不能直接当报告**；必须由适配器执行真实检查并转换成下面的单个 JSON 对象，写到 stdout（日志/错误写 stderr）。适配器运行在项目根的隔离快照中，报告不能凭空声明通过、覆盖或测试数量。

完整背景见 `docs/usage.md`；以下基于公开 v0.5.0 的 `internal/adapter/schema.go` 严格解析器。

## 1. 报告 JSON（严格模式）

- stdout 必须**只有**一个 JSON 对象；拒绝重复键、未知字段、错误类型。
- `schema` 必须为 `1`；`complete` 为 `true` 才表示本次检查完成；`false`、缺失或解析错误都导致 `incomplete_report`/`invalid_report`，整体未完成（退出 2）。
- `analysis`、`rule`、`version` 必须与 `project.json` 中该检查完全一致；`tool` 在首次交互 `init` 探测时绑定为受信工具标识，之后报告必须保持一致（变化会导致 `report_mismatch`）。
- `covered` 是实际检查过的文件（项目相对、`/` 分隔、不重复、安全相对路径）。它必须包含 scope 计算出的全部 `expected` 文件，否则 `scope_incomplete`。不要把未实际检查的文件塞进去，也不要漏掉 scope 内文件。
- `total` 必须等于 `findings` 数组长度。
- `findings` 与 `environment` 必须为数组（`environment` 无内容时写 `[]`）；`metrics` 可选，出现时也必须是数组（可省略；提供时可为空数组 `[]`）。

最小示例：

```json
{
  "schema": 1,
  "complete": true,
  "analysis": "Shell",
  "rule": "shellcheck",
  "version": "1",
  "tool": "shellcheck-adapter@1",
  "environment": [],
  "covered": ["scripts/clean.sh"],
  "total": 0,
  "findings": [],
  "metrics": []
}
```

允许的顶层字段只有：`schema`、`complete`、`analysis`、`rule`、`version`、`tool`、`environment`、`covered`、`tests`、`total`、`findings`、`metrics`。必需字段：除 `tests`、`metrics` 外均必需（`tests`/`metrics` 可选；有 `metrics` 就按下面格式）。

### `findings[]`

必需：`path`（安全相对路径）、`severity`（`error` / `warning` / `info`）、`basis`（非空问题依据）、`fix`（非空修复提示）。可选：`line`/`column`（≥1 或 null）、`object`、`expression` 及兼容名 `signature`/`anchor`、`context`/`controlPath`、`syntaxEvidence`、`identityVersion`、`identityAmbiguous`；未知字段会被拒绝。

- **严重级别与门禁**：v0.5.0 只在 finding 的 `severity:"error"` 且被分类为 `new` 时设置阻断（`new_error`）；`warning`/`info` 会显示与计数但不阻断。若原项目 CI 把某工具的任何 finding 都视为失败（例如默认 ShellCheck 退出 1），适配器应保持原门禁语义，把这些 finding 映射为 `error`；不要悄悄降级为不阻断。
- 可选身份字段（`object`/`expression`/`controlPath`/`syntaxEvidence` 等）用于稳定身份与基线比较；首版无基线时可以不填或用工具真实稳定的标识。不要编造控制路径或不稳定行号来假装可比较。
- 不输出原生工具字段名（如 ShellCheck 的 `file`/`level`/`code`/`message`），必须映射到上述字段。

### `tests`

仅当配置 `tests: true` 时需要；`tests` 对象三个必填整数 `executed`、`skipped`、`failed` 且满足 `skipped <= executed`、`failed <= executed`、`skipped + failed <= executed`。要求测试时 `executed > 0` 且 `skipped < executed`；`failed > 0` 会触发 `test_failed` 违规。没有真实运行测试时，配置 `tests: false` 并省略 `tests`（不要伪造计数）。必需测试缺失 (`tests_missing`)、全部跳过/零有效测试 (`zero_tests`) 都属于未完成，不能算测试通过；构建/编译成功或适配器自己写出的记录不能冒充原生测试结果。覆盖率不是测试；需要覆盖率指标时另看 `metrics`。

### `metrics`

格式 `{"name":"...","value":<number|null>,"unit":"...","source":<string|null>}`（四个键都必须存在，`name` 非空且不重复）。当配置声明了 `metrics`，报告必须提供对应真实度量值；单位与配置不符或必填缺失会未完成，阈值不满足会 `threshold_failed`。只在工具真实产生该数值且与原项目门禁阈值一致时接入，不要估算或填假值；没有真实覆盖率产物时不要声明覆盖率 metric，首版不接入覆盖率附件交接，缺少必需附件应报告 `missing_attachment`/缺口而不是伪造或忽略。阈值必须沿用原项目，不能为通过而调整。

## 2. 退出码与失败处理

- 正常完成且没有 findings：退出 `0`，输出 `complete:true` 报告。
- 正常完成但发现问题：输出报告（`findings` 非空），退出 `1`（配置的 `findingExits` 包含 `1`）；工具本身也可以返回其 finding 退出码，适配器可透传或用 1，但必须与 `findingExits` 匹配。若退出码在 `findingExits` 但 `findings` 为空，会 `exit_report_mismatch`。
- 工具缺失、命令失败、输出无法解析、范围为空、findings 指向覆盖外路径、必需依赖/产物缺失等：**不要输出 `complete:true` 报告**；把原因写到 stderr，并以未列入 `findingExits` 的非零码（如 `2`）退出，让 xMochi 报 `missing_tool`/`unexpected_exit`/`invalid_report`/`invalid_json` 等未完成。绝不能伪造通过报告或吞掉工具错误。适配器内部的子依赖缺失（如 PATH 中找不到 ShellCheck）会让 stdout 无有效 JSON，CLI 可能返回 `invalid_json`/`incomplete`/2（实测），与 `argv[0]` launcher 缺失的 `missing_tool` 原因码不同，但同样不能算通过。
- 被取消、超时、被信号终止或清理未确认时同样不能输出完成报告或计作通过；保留 stderr 原因并以非零退出，让 xMochi 记录未完成（如 `canceled`/`timeout`）。适配器不得捕获取消后输出空的 `findings:[]` 冒充干净。
- `complete` 只能在所有目标对象都完成检查且报告字段真实时设为 `true`。

## 3. 写适配器前的约束

- **只用已有工具**：优先复用项目现有 lint/test/format/coverage 命令及其配置，不实现新规则、不安装依赖、不联网、不读取凭据。确认已安装工具的真实命令行参数与本机输出格式（不同版本可能不同）；不要照抄未经验证的参数或字段。
- **快照限制**：适配器从快照根目录运行；Git 快照不包含 `.git` 与被忽略目录，所以依赖 `node_modules/`、`.venv/` 等被忽略依赖、Git 历史、网络、凭据或原工作区绝对路径的命令无法直接复用（会缺失或未完成）。优先使用 PATH 中可用的可执行文件或快照内的受跟踪脚本。
- **scope 对齐**：`scope` 是配置里的检查范围；适配器覆盖的文件集合必须等于/覆盖 scope 计算出的全部文件（通常把目录传给适配器，由适配器按与 scope 一致的文件过滤规则发现文件）。不要把目录里不检查的文件留在 scope 中；需要排除时改用更窄的 scope 或显式文件列表。
- **argv 与绑定**：`argv` 是数组（非 shell 字符串），从快照根运行。`source`、`inputs` 和 `argv` 中已存在的工作区文件路径会进入输入绑定；修改绑定文件后旧 `check` 报 `untrusted_command` 并停止执行，需用户重新交互 `xmochi init` 审阅。仅绑定脚本/输入文件内容或模式变化而配置字段（如 `argv`）不变时，`init` 会显示“重新审阅工具/输入绑定”及旧→新摘要，用户确认后更新 trust 并退出 0（无重复探测），之后 `check` 才可执行；修改 `argv` 等受信配置字段则会在 `init` 确认前报 `trust_conflict`。业务源文件通过 `scope` 纳入，不要逐个作为 `argv` 操作数传入；传目录（如 `scripts`）不会绑定目录内的业务文件。适配器脚本自身建议放在 `.xmochi/adapters/` 并列入 `inputs`，变更会被要求重新审阅授权。
- **最小实现**：脚本尽量短、只用项目已有运行时（如已有 Python/Node/Shell）；处理路径空格、非 UTF-8/退出码/空输出，保证排序输出稳定。跨平台未实测时明确标注，例如 Windows 上 `python3` 可能需改为 `python` 或使用 PowerShell/Node 适配器，并以目标平台实测为准。
- **产物与依赖**：测试/覆盖率/告警计数必须来自工具真实运行产物并验证其覆盖范围；构建输出、适配器自己生成的统计文件或硬编码数字不能当测试/覆盖率证据。缺工具/依赖/附件时如实报缺口，不安装依赖、不降低要求、不写占位检查。

## 4. 最小适配示例（ShellCheck）

仓库 Skill 附带的示例：`examples/shellcheck/`。

- 现有工具：ShellCheck 0.12.0 已原生提供 JSON 输出；实测命令为 `shellcheck --format=json -- <files...>`（对目录参数会报错，所以由适配器列出 `.sh` 文件再传给 ShellCheck）。
- 适配器 `shellcheck_json.py`：遍历传入目录/文件中的 `*.sh`，运行 ShellCheck，映射 `file`→`path`、`line/column`、`message`→`basis`、`code`→`object:"SC<code>"`，修复提示写入 `fix`；`covered` 为实际传入的文件。ShellCheck 对任意 finding 退出 1，因此示例把所有 finding 映射为 `severity:"error"` 并配置 `findingExits:[1]`，保持原门禁。工具缺失/非 0/1 退出/JSON 解析失败/路径越界时退出 2 且不输出报告。
- 配置片段（完整文件见示例目录）：

```json
{
  "id": "shellcheck",
  "module": "root",
  "analysis": "Shell",
  "rule": "shellcheck",
  "version": "1",
  "required": true,
  "scope": ["scripts"],
  "argv": ["python3", ".xmochi/adapters/shellcheck_json.py", "scripts"],
  "inputs": [".xmochi/adapters/shellcheck_json.py"],
  "report": "json-v1",
  "tests": false,
  "findingExits": [1],
  "severity": "error",
  "timeoutSeconds": 60
}
```

- 示例中 `scripts/` 只放 `.sh` 文件，因此 `scope:["scripts"]` 与适配器覆盖集合一致；真实项目若目录混有其他文件，应收窄 scope 或让适配器覆盖全部 scope 文件。若项目有 `.shellcheckrc`/`.editorconfig` 等规则配置，确认适配器使用的规则与列在 `inputs`（必要时 `source`）中的文件一致，以便变更触发重新授权。
- 该示例只在 macOS arm64、Python 3.9.6、ShellCheck 0.12.0、xMochi v0.5.0 隔离验证；其他平台/版本需自行确认工具参数与输出结构，不能直接声称兼容。

## 5. 适配器交付前自检

1. 工具在原项目实际可用、离线、无需凭据；在快照可见范围内（不含被忽略依赖）。
2. 在合成/隔离样本上验证：无问题输出 `complete:true`+空 findings+覆盖完整；有问题输出 findings 非空+`findingExits` 允许的退出码；工具失败/解析失败返回未完成错误。
3. 报告严格字段与配置 `analysis/rule/version` 一致；`total == findings.length`；`covered` 无重复、无越界、覆盖 scope 全部对象；测试/覆盖率只来自真实产物，缺失或全跳过时输出未完成/缺口而不是通过。
4. 批准后写入；由用户交互运行 `xmochi init` 完成探测与授权（探测不等同正式 check），再运行 `xmochi --json check --full` 验证执行/覆盖，并区分 `executed`/`reused` 与取消/超时未完成；用新逻辑输入的复检确认修复路径。
