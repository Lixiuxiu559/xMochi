# 最小适配示例：ShellCheck → xMochi `json-v1`

把一个**已有** ShellCheck 检查通过薄适配脚本接入 xMochi，不实现新规则、不改业务代码、不安装依赖。示例仅作模板：复制到自己的隔离临时项目验证后再考虑用于真实仓库。

## 前提

- 已安装 `xmochi` v0.5.0（本示例实测版本）；先用 `xmochi version` 确认。
- `python3` 与 `shellcheck` 在 `PATH` 中；本示例在 macOS arm64、Python 3.9.6、ShellCheck 0.12.0 实测。其他版本/平台请先确认 ShellCheck 参数 `--format=json` 与输出字段（`file/line/column/level/code/message`），不要假设兼容。
- 若项目有 `.shellcheckrc`/`.editorconfig` 等 ShellCheck 规则配置，请确认它们会随快照进入并考虑加入 `inputs`（或 `source`），让规则变更触发重新授权。

## 文件

```text
.xmochi/project.json                  # 检查配置（project id 可按需调整）
.xmochi/adapters/shellcheck_json.py  # 薄适配器：列出 *.sh → shellcheck --format=json → json-v1
scripts/clean.sh                      # 干净样本
scripts/bad.sh                        # 违规样本（SC2086 / SC2154）
```

`scope` 为 `["scripts"]`，该目录只有 `.sh` 文件；适配器的 `covered` 必须覆盖 scope 内全部文件。若真实目录混有非 `.sh` 文件，应缩小 scope 或调整覆盖范围，否则 xMochi 会报 `scope_incomplete`。

## 验证步骤

先在隔离临时副本中操作，并建议使用隔离的 `HOME`/XDG 状态目录（参考仓库 `examples/quickstart.sh` 的隔离方式），避免改动真实用户状态：

```sh
DEMO_DIR=$(mktemp -d "${TMPDIR:-/tmp}/xmochi-shellcheck-demo.XXXXXX")
cp -R skills/xmochi/examples/shellcheck "$DEMO_DIR/project"
cd "$DEMO_DIR/project"

# 1. 只读预览（非交互）
# 示例没有清单文件，预览会以 unknown_module/退出 2 提示未发现可识别清单；
# 这不阻塞交互 init 授权（已实测），配置中已手工声明 root 模块与检查。
xmochi --json init --preview --project shellcheck-demo

# 2. 在你的真实终端中交互审阅并确认授权（默认 No；不要在管道里喂 y）
#    本示例配置已有完整检查，会进入逐项审阅与授权确认（不是纯模板摘要）。
#    若只出现“生成配置模板？[y/N]（v 查看详情）”，说明当前缺少可授权入口：
#    v/view/查看 仅看详情，y 仅生成配置模板、不授权不探测，不能直接 check。
xmochi init

# 3. 首次完整体检：应发现 scripts/bad.sh 的 2 个 finding
xmochi --json check --full

# 4. 修复 scripts/bad.sh 为干净脚本后，复检并观察 source
#    把 scripts/bad.sh 改成与 scripts/clean.sh 相同的干净内容或删除违规行
xmochi --json check --recheck <第 3 步返回的 run>
```

验证完成后可删除 `$DEMO_DIR`。预期结果（已按上述环境实测）：

- 第 3 步退出码 `1`，`status:"violation"`，`reasons:["new_error"]`；`items[0]` 为 `state:"findings"`、`source:"executed"`、`childExit:1`、`counts.new:2`，`expected` 与 `covered` 均为 `["scripts/bad.sh","scripts/clean.sh"]`。
- 同一输入再次 `check --full` 会合法复用回执（`source:"reused"`），仍保留 violation；这不代表重新执行了工具。
- 修复后 `--recheck <RUN>` 应执行工具并 `status:"pass"`、`source:"executed"`、`childExit:0`、`state:"clean"`（已实测）。
- 修改适配器脚本或其绑定文件后，再检查会因输入绑定漂移报 `untrusted_command`，需要重新交互 `xmochi init` 审阅授权（已实测）；不要手改 trust/registry。
- 已授权后再次运行交互 `xmochi init` 且配置无变化时，会提示配置与授权已存在且一致、不改写文件（已实测）；确认前输入 `n`、空行、EOF 或 Ctrl-C 退出 2，不写配置/授权、不探测（已实测）。

## 边界

- 适配器把 ShellCheck 任何 finding 都映射为 `severity:"error"`，因为默认 ShellCheck 对任意 finding 退出 1；若原项目门禁不同，请按原门禁调整映射，不能悄悄降级。
- 只检查 `scripts/**/*.sh`；不覆盖测试、覆盖率、其他语言文件。未声明任何 metric/tests。
- 适配器在 xMochi 的快照中运行，不联网、不读凭据、不依赖被忽略目录；仅用 Bash/Python 标准库与 PATH 中的 `shellcheck`。
