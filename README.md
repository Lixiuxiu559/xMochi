# xMochi（墨尺）本地 MVP

[English](README.en.md) | 简体中文

`xmochi` 是一个独立的 Go 命令行工具，用于读取项目内的检查配置、按受信入口执行原生工具、核验 `json-v1` 证据，并按规则版本与稳定身份做历史归属判定。首版仅实现本地离线能力：不建设服务端、不安装分析器、不联网探测或上传，也不会写入正式基线。

## 安装

> **首个 GitHub Release 发布前，在线安装不可用。** 安装脚本已随源码提供，但在首个正式 Release（非 draft、非 prerelease）及其预编译制品和 `checksums.txt` 发布之前，脚本会明确提示没有可用 Release/资产并以非零状态退出；不会降级下载不可信内容，也不会改动既有安装。首个正式 tag 发布后，`releases/latest/download` 路径会自动生效。

### 用户安装（无需安装 Go）

用户安装的唯一方式是从仓库根运行一键脚本，脚本从 `Lixiuxiu559/xMochi` 的 GitHub Releases 下载**最新正式 Release** 中匹配当前平台/架构的预编译制品和 `checksums.txt`，校验 SHA-256 后安装到用户目录（无需管理员/root 权限）：

- macOS / Linux：`./install.sh`（需要系统提供 `sh`、`curl` 或 `wget`、`tar`、`sha256sum` 或 `shasum`、`mktemp`、`awk`；Windows 请使用 PowerShell 脚本）
- Windows：`.\install.ps1`（PowerShell 5.1+，无需额外工具）

默认从 `https://github.com/Lixiuxiu559/xMochi/releases/latest/download` 下载 `<asset>` 与 `checksums.txt`。默认安装位置：

- macOS / Linux：`$HOME/.local/bin/xmochi`（可用 `XMOCHI_INSTALL_DIR` 覆盖）
- Windows：`%LOCALAPPDATA%\Programs\xmochi\bin\xmochi.exe`（可用 `XMOCHI_INSTALL_DIR` 覆盖）

脚本行为：下载和校验均在用户目录内的临时暂存区完成；`install.sh` 先检查归档只包含单一根文件 `xmochi` 并只提取该成员，`install.ps1` 直接检查 zip 只包含单一根文件 `xmochi.exe` 并只提取该条目，两者都严格拒绝校验和文件中的重复或非法规格条目。校验通过后才创建目标目录、暂存同目录临时文件并原子替换（Windows 上旧文件先改名备份、失败回滚；若旧文件正被运行中的 `xmochi.exe` 占用而无法立即删除，会保留备份并输出明确的 `warning`，退出 `xmochi` 后可手动清理）。下载、校验、归档或替换任一失败都会保留既有安装并以非零状态退出。支持重复安装/覆盖升级。安装成功后脚本会输出安装路径与 `sha256`，并在目标目录不在当前 `PATH` 时给出可直接复制的提示：macOS/Linux 的临时 `export PATH=...` 与写入 shell 配置的永久设置说明，Windows 会话级 `$env:PATH=...` 与永久用户 PATH 设置说明；脚本不会自动修改 shell 配置、系统 `PATH` 或注册表，也不会提权。按提示配置后请重开终端（或执行会话级命令）并运行 `xmochi version` 确认。脚本不接受额外参数。

本地隔离测试或自托管镜像可用 `XMOCHI_RELEASE_BASE_URL` 覆盖下载基址（默认仍为上面的公开 Releases 地址），该环境变量只改变基础 URL，脚本仍执行相同的资产命名、SHA-256 校验与安装流程。

### 支持的平台、架构与制品命名

当前源码支持以下六个正式构建目标（macOS/Linux 为 `tar.gz`，Windows 为 `zip`）。统一制品命名与验证状态：

| 平台（`<os>`） | 架构（`<arch>`） | 制品文件 | 状态 |
| --- | --- | --- | --- |
| macOS（`darwin`） | `arm64` | `xmochi_darwin_arm64.tar.gz` | 构建、Go 测试与 CLI/安装/自更新在 macOS arm64 原生验证 |
| macOS（`darwin`） | `amd64` | `xmochi_darwin_amd64.tar.gz` | 六目标交叉构建验证，未在 Intel Mac 上原生运行 |
| Linux（`linux`） | `amd64` | `xmochi_linux_amd64.tar.gz` | 交叉构建验证，并在 Ubuntu 22.04 x86_64 原生运行 CLI、安装脚本与自更新验证 |
| Linux（`linux`） | `arm64` | `xmochi_linux_arm64.tar.gz` | 六目标交叉构建验证，未在 Linux arm64 上原生运行 |
| Windows（`windows`） | `amd64` | `xmochi_windows_amd64.zip` | 构建、Go 测试（含进程树、文件锁、路径/重解析点、自更新与缓存原生测试）及 CLI/安装/自更新在 Windows x64 原生验证 |
| Windows（`windows`） | `arm64` | `xmochi_windows_arm64.zip` | 六目标交叉构建验证，未在 Windows arm64 上原生运行 |

归档根仅包含单一可执行文件（Unix 为 `xmochi` 并保留可执行位，Windows 为 `xmochi.exe`）。`checksums.txt` 恰好包含六个制品条目，按文件名排序，每行格式为：

```text
<64位小写十六进制SHA-256>  <制品文件名>
```

（解析时 SHA-256 支持大小写十六进制、文件名前的 `*` 可选，但同一文件名不得重复，不接受带路径分隔符或非法的文件名。）遇到不支持的操作系统/架构、无正式 Release、无匹配平台/架构资产或校验和缺失/不匹配时，两个安装脚本都会明确报错并以非零状态退出，已有安装保持不变。

### 快速开始：初始化与首个真实检查

以下步骤在已安装 `xmochi` 且命令可在 `PATH` 找到的终端运行（若安装脚本提示目录不在 `PATH`，先执行它输出的 `export PATH=...` 或 `$env:PATH=...` 命令，并确认 `xmochi version` 成功）。示例在用户主目录创建 `xmochi-demo` 项目，包含真实项目配置、受保护策略与生产者登记，以及一个小型检查工具；工具扫描 `src` 下的文件并在 `json-v1` 报告中列出包含 `refund(order)` 的行。示例会写入用户状态目录的 `trust.json` 与 `registry/demo/local-demo.json`：若你已有其他 xMochi 项目，请先备份 `trust.json` 或手动把 `demo` 条目合并进去，不要覆盖已有项目；同时确保 `~/xmochi-demo` 尚不存在。

```sh
DEMO="$HOME/xmochi-demo"
mkdir "$DEMO"
mkdir -p "$DEMO/src" "$DEMO/rules" "$DEMO/tools" "$DEMO/.xmochi"
cd "$DEMO"
cat > go.mod <<'EOF'
module example.com/xmochi-demo

go 1.26
EOF
cat > src/order.txt <<'EOF'
order 1001: paid=true
action: apply discount
EOF
cat > rules/rule.txt <<'EOF'
# refund-guard
Lines containing refund(order) must be guarded by a paid-order check.
EOF
cat > tools/check.sh <<'SCRIPT'
#!/bin/sh
set -eu
find src -type f -print | LC_ALL=C sort | awk '
function esc(s) { gsub(/\\/, "\\\\", s); gsub(/"/, "\\\"", s); return s }
{
  path = $0
  covered = covered (covered == "" ? "" : ",") "\"" esc(path) "\""
  n = 0
  while ((getline line < path) > 0) {
    n++
    pos = index(line, "refund(order)")
    if (pos > 0) {
      count++
      if (findings != "") findings = findings ","
      findings = findings "{\"path\":\"" esc(path) "\",\"line\":" n ",\"column\":" pos ",\"severity\":\"error\",\"object\":\"Order.refund()\",\"anchor\":\"refund(order)\",\"context\":\"unconditional\",\"syntaxEvidence\":true,\"basis\":\"refund(order) without a paid guard\",\"fix\":\"guard the refund with a paid-order check or remove the call\"}"
    }
  }
  close(path)
}
END {
  printf "{\"schema\":1,\"complete\":true,\"analysis\":\"Text\",\"rule\":\"refund-guard\",\"version\":\"1\",\"tool\":\"demo-check@1\",\"environment\":[],\"covered\":[%s],\"total\":%d,\"findings\":[%s],\"metrics\":[]}\n", covered, count, findings
  exit (count > 0 ? 1 : 0)
}'
SCRIPT
chmod 755 tools/check.sh
cat > .xmochi/project.json <<'JSON'
{
  "schema": 1,
  "project": "demo",
  "target": null,
  "modules": [{"id": "root", "root": ".", "dependsOn": []}],
  "checks": [{
    "id": "refund-guard",
    "module": "root",
    "analysis": "Text",
    "rule": "refund-guard",
    "version": "1",
    "source": "rules/rule.txt",
    "required": true,
    "scope": ["src"],
    "argv": ["sh", "tools/check.sh"],
    "inputs": ["rules/rule.txt", "tools/check.sh"],
    "report": "json-v1",
    "tests": false,
    "findingExits": [1],
    "severity": "error",
    "timeoutSeconds": 30
  }]
}
JSON
xmochi version
xmochi --json init --project demo > init.json
DIGEST=$(sed -n 's/.*"planDigest":"\([^"]*\)".*/\1/p' init.json)
printf 'planDigest: %s\n' "$DIGEST"
xmochi --json init --apply "$DIGEST" --project demo
ROOT=$(pwd -P)
if command -v sha256sum >/dev/null 2>&1; then
  RULE_DIGEST=$(sha256sum rules/rule.txt | awk '{print $1}')
else
  RULE_DIGEST=$(shasum -a 256 rules/rule.txt | awk '{print $1}')
fi
case "$(uname -s)" in
  Darwin) STATE="$HOME/Library/Application Support/xmochi" ;;
  *) STATE="${XDG_CONFIG_HOME:-$HOME/.config}/xmochi" ;;
esac
mkdir -p "$STATE/registry/demo"
chmod 700 "$STATE" "$STATE/registry" "$STATE/registry/demo"
cat > "$STATE/trust.json" <<JSON
{
  "schema": 1,
  "projects": {
    "demo": {
      "root": "$ROOT",
      "producer": "local-demo",
      "profile": "demo-v1",
      "identityVersion": "1",
      "checks": {
        "refund-guard": {
          "argv": ["sh", "tools/check.sh"],
          "tool": "demo-check@1",
          "adapter": "json@1",
          "ruleDigest": "$RULE_DIGEST"
        }
      }
    }
  }
}
JSON
cat > "$STATE/registry/demo/local-demo.json" <<'JSON'
{"schema":1,"project":"demo","producer":"local-demo","generation":1,"enabled":true,"checks":["refund-guard"],"profile":"demo-v1","maxAgeSeconds":3600,"revokedRuns":[]}
JSON
chmod 600 "$STATE/trust.json" "$STATE/registry/demo/local-demo.json"
xmochi --json check --full
printf 'check clean exit: %s\n' "$?"
printf 'refund(order)\n' >> src/order.txt
xmochi --json check --full
printf 'check violation exit: %s\n' "$?"
rm -f init.json
```

预期结果：`xmochi version` 输出 `xmochi <version>`；`init` 预览返回 `status: "pass"` 与稳定的 `planDigest`，`--apply` 退出 0（配置已一致时 `applied` 为 `false`）；第一次 `check --full` 退出码为 `0`，报告状态 `pass` 且检查项 `state` 为 `clean`；追加 `refund(order)` 后第二次 `check --full` 退出码为 `1`，状态 `violation`、原因 `new_error`，并给出 `issues` 中的违规位置、依据与修复建议。`check` 退出码含义：`0` 通过、`1` 存在阻断性违规、`2` 未完成/用法或配置问题。清理演示项目：`rm -rf "$HOME/xmochi-demo"`；如需移除演示状态，只删除 `$STATE/registry/demo` 与 `trust.json` 中的 `demo` 条目（不要删除整个状态目录，可能包含其他项目）。

Windows（PowerShell 5.1+）：

```powershell
$Demo = Join-Path $env:USERPROFILE 'xmochi-demo'
New-Item -ItemType Directory -Path $Demo -ErrorAction Stop | Out-Null
New-Item -ItemType Directory -Path (Join-Path $Demo 'src'), (Join-Path $Demo 'rules'), (Join-Path $Demo 'tools'), (Join-Path $Demo '.xmochi') -Force | Out-Null
Set-Location $Demo
$Utf8 = New-Object System.Text.UTF8Encoding($false)
[IO.File]::WriteAllText((Join-Path $Demo 'go.mod'), "module example.com/xmochi-demo`n`ngo 1.26`n", $Utf8)
[IO.File]::WriteAllText((Join-Path $Demo 'src\order.txt'), "order 1001: paid=true`naction: apply discount`n", $Utf8)
[IO.File]::WriteAllText((Join-Path $Demo 'rules\rule.txt'), "# refund-guard`nLines containing refund(order) must be guarded by a paid-order check.`n", $Utf8)
[IO.File]::WriteAllText((Join-Path $Demo 'tools\check.ps1'), @'
$ErrorActionPreference = 'Stop'
$files = @(Get-ChildItem -LiteralPath 'src' -Recurse -File | Sort-Object FullName)
$root = (Get-Location).Path
$covered = @()
$findings = @()
foreach ($f in $files) {
    $rel = $f.FullName.Substring($root.Length + 1).Replace('\', '/')
    $covered += $rel
    $lines = @(Get-Content -LiteralPath $f.FullName)
    for ($i = 0; $i -lt $lines.Count; $i++) {
        $line = [string]$lines[$i]
        $idx = $line.IndexOf('refund(order)', [System.StringComparison]::Ordinal)
        if ($idx -ge 0) {
            $findings += [ordered]@{ path = $rel; line = $i + 1; column = $idx + 1; severity = 'error'; object = 'Order.refund()'; anchor = 'refund(order)'; context = 'unconditional'; syntaxEvidence = $true; basis = 'refund(order) without a paid guard'; fix = 'guard the refund with a paid-order check or remove the call' }
        }
    }
}
$report = [ordered]@{ schema = 1; complete = $true; analysis = 'Text'; rule = 'refund-guard'; version = '1'; tool = 'demo-check@1'; environment = @(); covered = @($covered); total = $findings.Count; findings = @($findings); metrics = @() }
$json = $report | ConvertTo-Json -Depth 8 -Compress
[Console]::Out.Write($json + [Environment]::NewLine)
if ($findings.Count -gt 0) { exit 1 }
exit 0
'@, $Utf8)
[IO.File]::WriteAllText((Join-Path $Demo '.xmochi\project.json'), @'
{
  "schema": 1,
  "project": "demo",
  "target": null,
  "modules": [{"id": "root", "root": ".", "dependsOn": []}],
  "checks": [{
    "id": "refund-guard",
    "module": "root",
    "analysis": "Text",
    "rule": "refund-guard",
    "version": "1",
    "source": "rules/rule.txt",
    "required": true,
    "scope": ["src"],
    "argv": ["powershell.exe", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", "tools/check.ps1"],
    "inputs": ["rules/rule.txt", "tools/check.ps1"],
    "report": "json-v1",
    "tests": false,
    "findingExits": [1],
    "severity": "error",
    "timeoutSeconds": 30
  }]
}
'@, $Utf8)
xmochi version
cmd /c "xmochi --json init --project demo > init.json"
$Digest = (Get-Content -Raw -Encoding UTF8 -LiteralPath init.json | ConvertFrom-Json).planDigest
Write-Output "planDigest: $Digest"
xmochi --json init --apply $Digest --project demo
$Root = (Get-Location).Path
$RuleDigest = (Get-FileHash -Algorithm SHA256 -LiteralPath (Join-Path $Demo 'rules\rule.txt')).Hash.ToLowerInvariant()
$State = Join-Path $env:APPDATA 'xmochi'
$Registry = Join-Path $State 'registry\demo'
New-Item -ItemType Directory -Path $Registry -Force | Out-Null
$Trust = [ordered]@{
  schema = 1
  projects = [ordered]@{
    demo = [ordered]@{
      root = $Root
      producer = 'local-demo'
      profile = 'demo-v1'
      identityVersion = '1'
      checks = [ordered]@{
        'refund-guard' = [ordered]@{
          argv = @('powershell.exe', '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', 'tools/check.ps1')
          tool = 'demo-check@1'
          adapter = 'json@1'
          ruleDigest = $RuleDigest
        }
      }
    }
  }
}
[IO.File]::WriteAllText((Join-Path $State 'trust.json'), (($Trust | ConvertTo-Json -Depth 8) + "`n"), $Utf8)
[IO.File]::WriteAllText((Join-Path $Registry 'local-demo.json'), @'
{"schema":1,"project":"demo","producer":"local-demo","generation":1,"enabled":true,"checks":["refund-guard"],"profile":"demo-v1","maxAgeSeconds":3600,"revokedRuns":[]}
'@ + "`n", $Utf8)
xmochi --json check --full
Write-Output "check clean exit: $LASTEXITCODE"
Add-Content -LiteralPath (Join-Path $Demo 'src\order.txt') -Value 'refund(order)' -Encoding Ascii
xmochi --json check --full
Write-Output "check violation exit: $LASTEXITCODE"
Remove-Item -LiteralPath (Join-Path $Demo 'init.json') -Force
```

预期结果与 macOS/Linux 相同：`xmochi version` 输出版本；两次 `init` 退出 0 并显示 `planDigest`；第一次 `check --full` 退出码 `0`（`status: "pass"`），追加 `refund(order)` 后第二次退出码 `1`（`status: "violation"`、`reasons: ["new_error"]`）。清理演示项目：`Remove-Item -Recurse -Force (Join-Path $env:USERPROFILE 'xmochi-demo')`；如需移除演示状态，只删除 `$env:APPDATA\xmochi\registry\demo` 与 `$env:APPDATA\xmochi\trust.json` 中的 `demo` 条目，不要删除整个状态目录。

### 从源码构建（开发者）

需要 Go 1.26 或更高版本（`go.mod` 声明 `go 1.26`；本候选使用 `go1.26.6` 在 macOS arm64 与 Windows x64 原生验证）。项目只使用 Go 标准库，没有第三方 Go 模块依赖，因此没有 `go.sum`。在仓库根执行：

```sh
go build -o xmochi ./cmd/xmochi        # Windows PowerShell: go build -o xmochi.exe ./cmd/xmochi
go vet ./...
go test ./...
```

版本可通过 Go ldflags 注入语义版本（默认开发构建版本为 `dev`）：

```sh
go build -ldflags "-X github.com/Lixiuxiu559/xMochi/internal/core.Version=v1.2.3" -o xmochi ./cmd/xmochi
./xmochi version
# 输出：xmochi v1.2.3
```

`dev` 或其他非语义版本属于开发/不可比较版本：`xmochi version` 会如实显示 `dev`，自动更新检查不会发起查询，显式 `xmochi update` 会以 `incomparable_version` 明确失败且不替换当前可执行文件。开发测试需要 Go 编译器与 Git（Git 集成测试在临时目录创建合成仓库并使用隔离的本地 Git 配置，不读取用户全局 Git 配置）；部分外部解释器夹具需要 `python3`，在缺少真实 `python3` 的平台会跳过（Windows 另有 PowerShell 原生夹具覆盖同一执行清单/脚本路径）。所有测试使用 `t.TempDir()` 内的临时目录/合成 Git 仓库，不访问外网（更新/安装脚本测试使用本地回环或 `file://` 模拟源），不依赖工作区内部仓库。`.github/workflows/ci.yml` 在 Linux、macOS、Windows 上执行 `go build ./...`、`go vet ./...`、`go test ./... -count=1`、`install.sh` 语法检查、`install.ps1` 解析检查及六目标交叉打包校验。

维护者可在本地校验正式版打包（与 `.github/workflows/release.yml` 使用同一脚本，仅接受正式 `vX.Y.Z` tag）：

```sh
go run ./scripts/release check-tag v0.1.0
go run ./scripts/release build --tag v0.1.0 --out dist
go run ./scripts/release verify --tag v0.1.0 --dir dist
```

`build` 只在全部六目标构建、打包、校验和与原生平台 `version` 注入验证通过后生成输出目录；失败不会留下半成品。`verify` 可独立检查命名、归档布局、校验和与版本注入。标签推送触发的发布工作流会先构建校验，再在 `contents: write` 权限的发布 job 中创建 draft、上传全部资产并核对外，最后才发布正式 Release；失败会清理 draft。

## 命令

```sh
xmochi [--json] init [--preview | --apply DIGEST] [--project ID]
xmochi [--json] check [--full | --staged | --base REV | --recheck RUN] [--reuse PATH]...
xmochi [--json] check ... --remote-scan [--scanner ABS] [--remote-timeout DURATION]
xmochi [--json] baseline propose --history REV --check ID
xmochi [--json] sonar list|status|trust ID ORIGIN|revoke ID|bind ID KEY|unbind
xmochi [--json] sonar authorize ABS|unauthorize|map CHECK SONAR_METRIC_KEY UNIT|unmap CHECK
xmochi [--json] repo authorize|revoke|status
xmochi [--json] update
xmochi [--json] version
xmochi help | --help | -h
```

除 `help` 外所有命令支持 `--json`；JSON 模式的标准输出只有一个 JSON 对象，退出码为 `0`（通过/完成/成功更新或无需更新）、`1`（违规）、`2`（未完成、用法、配置或更新失败）。解析或选项互斥失败只输出公共字段；第一次 `--base` 解析失败输出 `invalid_base` 范围对象；`--recheck` 原计划缺失或不可信输出 `invalid_plan` 且不执行检查；复检时原基点对象丢失输出 `base_unavailable` 并保留原六个范围字段。

### version 与 update

- `xmochi version`：终端输出 `xmochi <version>`（开发源码构建默认 `dev`）；JSON 模式返回 `{"schema":1,"command":"version","run":"...","name":"xmochi","version":"<version>"}`。
- 版本按语义版本（SemVer）比较：支持可选 `v` 前缀、数字段数值比较、预发布标识比较（预发布低于对应正式版）并忽略构建元数据 `+...`；`dev` 或其他非语义版本不参与数值比较。
- `xmochi update [--json]`：跳过 24 小时缓存，主动查询 GitHub `Lixiuxiu559/xMochi` 的**最新正式 Release**（通过官方 latest release 元数据，并显式拒绝 draft/prerelease），先将语义版本与当前版本比较：
  - 当前版本等于最新正式版：结果 `up_to_date`，退出 0，不下载。
  - 当前版本更高：结果 `local_newer`，退出 0，不降级。
  - 当前版本不可比较（如 `dev`）：原因码 `incomparable_version`，退出 2，不发起网络请求也不替换文件。
  - 当前平台不受支持：原因码 `unsupported_platform`，退出 2，不替换文件（支持平台为 `darwin`/`linux`/`windows` 的 `amd64`/`arm64`）。
  - 无正式 Release（含 draft/prerelease 或 404）：原因码 `no_release`；无匹配平台资产/校验和：`asset_unavailable`；校验和格式错误：`checksum_invalid`；SHA-256 不匹配：`checksum_mismatch`；下载失败：`download_failed`；归档无效：`invalid_asset`；替换失败：`replace_failed`。以上均退出 2，保留现有安装。
  - 需要更新时只从**已解析的固定版本 tag** 下载 `xmochi_<os>_<arch>.tar.gz`（Windows 为 `xmochi_windows_<arch>.zip`）与该 tag 对应的 `checksums.txt`，校验 SHA-256 后安全解出可执行文件；定位并替换**当前实际运行的可执行文件路径**（解析符号链接后的真实路径；Windows 同时处理盘符/大小写/符号链接），不会改错到其他目录的副本。替换前先在目标同目录暂存并校验；Unix 使用同目录原子改名替换并保留原可执行权限，替换后重新读取目标文件核对 SHA-256 与权限，失败则回滚旧文件。Windows 上先将运行中的旧 `xmochi.exe` 改名备份、放入新文件并重新校验，失败则回滚；成功时若旧文件仍被运行中的进程占用而无法删除，会在结果中返回明确的 `warning`（JSON 的 `warning` 字段 / 终端 stderr 提示）并保留 `.xmochi-old-*` 备份文件，退出 `xmochi` 后可手动删除该备份。全程不提权、不执行远程脚本、不通过 `curl | sh` 安装。
  - JSON 输出字段包括 `schema/command/run/status/exit/reasons/currentVersion/latestVersion/result/message`，更新成功时附加 `asset/installedPath/checksum`（`checksum` 为已校验的下载制品 SHA-256），有清理提示时附加 `warning`；`result` 为 `updated`、`up_to_date`、`local_newer` 或 `failed`。

### 自动更新提示

仅面向普通交互终端默认启用（macOS/Linux 的字符设备终端，以及 Windows 的真实控制台/ConPTY 控制台句柄；管道、重定向文件与 `NUL`/`/dev/null` 均视为非交互），并满足以下边界：

- 每 **24 小时最多查询一次**；时间戳与最近版本缓存在用户缓存目录 `os.UserCacheDir()/xmochi/update-check.json`（Windows 为 `%LocalAppData%\xmochi`；Unix 目录权限 `0700`、文件 `0600`，Windows 验证并收紧为仅当前用户与系统/管理员可写的受保护 ACL），仅保存 `checkedAt` 与可选 `latestVersion`，不保存任何项目或业务数据。
- 使用跨进程非阻塞排他文件锁协调并发调用：macOS/Linux 使用 `flock`，Windows 使用 `LockFileEx`，锁文件为缓存目录内的 `update-check.lock`；取锁失败或争用会静默跳过。取得锁后复读 24 小时缓存，并在发起网络请求**之前**先持久记录本次检测时间；缓存写入或替换失败时静默跳过（零请求、零提醒），请求后写缓存失败也不提醒。Windows 上缓存替换使用同类原子写入与目标占用重试，循环/重解析点路径会被拒绝。
- 使用短超时（2 秒）且在命令执行后尽力尝试；查询、缓存读写、锁或展示任何失败都**静默忽略**，不改变原命令退出码和标准输出。
- 仅当最新正式 Release 的语义版本**高于**当前版本时，向 **stderr** 输出一行提醒并提示运行 `xmochi update`；不自动安装。
- 以下情况**禁止**自动查询：CI 环境（`CI`、`GITHUB_ACTIONS`、`GITLAB_CI`、`TRAVIS`、`CIRCLECI`、`BUILDKITE`、`JENKINS_URL`、`TEAMCITY_VERSION`、`TF_BUILD`、`APPVEYOR`、`CODEBUILD_BUILD_ID` 等非空）、非交互终端、任意位置带 `--json` 的调用、开发/非语义版本、`XMOCHI_NO_UPDATE_CHECK=1`，以及 `update`、`help`/`--help`/`-h`、未知命令等路径。显式 `xmochi update` 完全绕过自动检查缓存与锁。非 macOS/Linux/Windows 平台静默跳过。
- 查询只访问公开 Release 元数据地址，不携带项目路径、配置、令牌或其他项目/业务信息。测试/隔离环境可用 `XMOCHI_UPDATE_API_URL`（release 元数据 JSON 地址）与 `XMOCHI_RELEASE_DOWNLOAD_BASE_URL`（固定 tag 制品下载基址，默认 `https://github.com/Lixiuxiu559/xMochi/releases/download`）覆盖上述地址；默认仍为公开 GitHub 地址。

### init

- `init` 默认只读预览；`--apply DIGEST` 核对计划摘要后才写入 `.xmochi/project.json`；`--preview` 与 `--apply` 互斥。应用计划后如仍存在必需缺口（例如缺少可执行入口），配置按计划写入但结果为 `incomplete`、退出码 2，并在 `gaps` 中报告缺口。
- 首次接入需用 `--project ID` 确认项目标识；预览/取消/摘要不匹配/身份冲突都不写项目文件。重复预览摘要稳定，相同内容应用时不写入、不改时间。
- 初始化只补无冲突缺项，保留已有入口、手工配置、自定义范围和更严阈值；缺入口的检查以 `argv: null` / `report: null` 保存在配置和缺口里，后续检查会阻断为 `missing_entry`。
- 初始化不执行项目脚本，不写正式基线，也不会把配置生成标为“已验证”。

### check

- 默认模式取配置 `target` 与 `HEAD` 的唯一共同祖先，按提交/暂存/未暂存/未跟踪四层计算净差与保守影响；新仓、缺目标、浅历史不足或多候选共同祖先时自动回退 `full`，并在 `scope.reason` 报告原因。`--base REV` 只接受唯一提交，`--staged` 只读取 Git 索引对象。
- 每次检查把输入快照复制到私有缓存目录执行，不原地运行，不把仓库 `.git` 带入副本；原生命令在独立进程组中运行，限制超时、标准输出/错误和 JSON 深度，超时、取消、输出超限、后代泄漏、清理未确认都按未完成处理。
- **调用前本地安全前置**：所有不可由窄 Sonar 等价分项替代的本地检查（普通文件/自定义/混合/覆盖率产物生产者等）都在远端扫描前执行或合法复用；任何必要本地清理/安全前置未确认（如 `cleanup_unconfirmed` 或 `process_leak`）会阻止本次 Scanner 上传并拒绝对应回执，显式与自动路径一致，任何可替代项也不能绕过该前置。仅已配置有效窄映射且满足形状的独立 `projectMetric` 分项可延迟到扫描后由本次同分析证据替代；缺证据/不匹配时仍保留本地执行。明确时序：所有预先可判的非替代项清理异常必须零上传；只有已映射的独立 `projectMetric` 因本次门禁缺条件/不匹配才延后回退本地执行，该回退发生前允许本次已上传一次但绝不重投；若该延后回退出现 `cleanup_unconfirmed`/`process_leak`，自动与同 Scanner 显式均立即停止后续调度，远端结果不得为 `ok` 并清除门禁、相关 Sonar 派生指标与复用证据（走统一失效路径），保留已上传事实（如 `remoteRun.scannerVersion`）、清理原因与无关的真实本地结果，本次任何新回执均不得封存或复用并退出 2。
- 执行与复用前核对工作区外的受信策略与生产者登记，校验 `inputs.bin`（`input/v1` 规范编码）、报告 `reportDigest`、必需附件、完成标记、覆盖范围、测试计数、退出值与超时。没有受信策略、证据不完整、重复 JSON 键、旧输入回执等都不会放行。
- 有效执行会在已登记的封存根下原子发布回执（`run/check/receipt.json`、`inputs.bin`、报告与附件）；同一项目、同一受控环境、同一输入可直接复用，不重复执行。`--reuse PATH` 只是受信封存目录内的查找线索。
- 历史归属按规则版本、源码对象、签名、表达式、控制路径和 `identityVersion` 计数差分，支持纯移行、同键增次、修复/新增分别列出、分支互换、缺上下文 `uncertain` 和不可比基线；只读正式基线，从不写入正式基线。
- 每次规划持久化原始 `scope` 六字段到受保护状态目录；`--recheck RUN` 继承原参数与固定提交对象，不按移动后的同名引用重新解析，并保存连续复检的原始意图。

### baseline propose

- `baseline propose --history REV --check ID` 生成历史基线候选，**不写正式基线**，也不把候选当作正式基线生效。`--history` 解析一次并固定到完整提交对象 ID；不存在、歧义、非提交或对象不可用返回 `invalid_history`，不执行、不复用、不写候选。
- **可信历史起点**：只在工作区外受保护的 `trust.json` 当前项目对象中读取维护者声明的 `historyCommits` 数组。每项只接受完整小写 commit OID（40/64 位十六进制）；这是维护者对“已核实早于本次改动的允许起点”的背书，Git 只核对对象身份，CLI 不写入、不按提交时间或内容差异推断。合法提交未列入（含跨项目声明）返回 `history_unapproved`，退出 2；入口、复用路径、执行前后及保存前均复核批准仍有效。普通 `check` 不依赖该字段。
- 使用当前工作区的配置与受保护的受信策略/生产者登记核验检查定义、规则定义摘要、命令、环境与登记授权；历史提交只提供只读文件快照，不读取或执行历史提交里 `.xmochi/project.json` 或其他历史代码自带的命令。历史规则源或声明输入缺失返回 `missing_input`（带脱敏相对路径）；历史不可执行项或策略缺失/撤销、登记禁用、命令不匹配返回 `untrusted_command` 等规范失败。
- **受保护执行清单**：`baseline propose` 所有正例都必须在受保护 `trust.json` 的对应检查项中提供 `executionFiles`（见下节）；项目外绝对路径没有豁免。缺少清单、路径/值非法、规范化路径冲突、清单文件缺失或摘要漂移、argv 中程序/解释器脚本/配置路径操作数未被清单覆盖、参数内嵌路径角色不明或目录操作数，均返回 `untrusted_command` 并提示补齐/核对 `executionFiles`，退出 2，不启动、不复用、不写候选。执行前、复用、保存前都复核清单与文件内容；已声明的相对执行文件在启动前按当前实际字节重新核对（不只依赖初始工作区快照，改动/缺失即拒绝启动），待执行副本只使用已验证缓存；清单版本进入证据 input 绑定，旧的无绑定证据不可复用。普通 `check` 不要求该字段。
- 在隔离副本中按当前受信入口对历史快照重新取证（`mode=full`，完整覆盖历史应检对象与测试要求），严格解码并复用普通检查的报告、退出值、必需指标完整性与门槛合同：缺必需指标/单位不符等返回 `metric_missing` 等（与普通检查一致），历史指标低于门槛返回可辨的 `threshold_failed`；问题缺少可证稳定身份或控制上下文时返回 `identity_uncertain`，不猜测写入历史。
- 候选条目按统一身份（路径、对象、表达式、完整控制路径、`identityVersion`）聚合：同一身份仅一条，`count` 为与 `locations` 长度一致的正整数，`locations` 按行列稳定排序并保留重数/重复位置，首位置与 `line`/`column` 一致；旧基线记录无 `locations` 时仍可读取且不补造或重写原件。`entriesDigest`/`newPartitionDigest`/候选 `id` 按新结构确定性重算。
- 输出 `proposal`（候选逻辑 ID、目标分区、历史提交与对象、规则摘要、回执引用 `run/check`、input/report/receipt 摘要、旧新分区摘要与历史条目）、`parent`/`parentDigest`（只读加载已配置正式基线的版本与原文摘要，无正式基线时为 null）和 `changes`（历史对象与当前工作区的逐路径增删改差异，含两侧模式/摘要或 unsafe 原因）。候选逻辑 `id` 不含回执路径/摘要，证据绑定由 `receipt`/`receiptDigest` 区分。
- 候选仅写入受保护私有状态目录：同一逻辑 ID 的首个候选原件保存在 `proposals/<project>/<id>.json`；原回执过期或原 run 被单独撤销但授权仍有效时，重新取证产生的新证据绑定版本另存为 `proposals/<project>/<id>--<receiptDigest>.json`，不覆盖旧原件；有效重复生成仍复用等价回执并保持幂等。写候选前复核当前受保护正式来源（`BaselinePath`）、父值原文摘要、生产者映射、配置/工作区与证据未漂移；来源或父值在途变化返回 `baseline_changed`，无父值起点也复核来源。候选不影响普通 `check`，正式基线路径保持只读且前后不变。
- 候选失败（退出 2）保留所有既有字段和原因码，并新增顶层 `problems` 数组：每项 `{code,module,check,path,next}`，未知字段为 null、不臆造；`path` 仅为脱敏的项目相对声明路径，不回显绝对临时路径、工具输出、环境或秘密；`next` 给出针对原因的可执行补救方向，JSON 与终端同步展示；指标类问题按真实诊断的实际指标名称生成（如仅缺 `z_missing` 时指向 `z_missing`，多项缺失/单位错误/低门槛按确定性顺序列出实际名称），不按配置名称首项臆造；单个指标仅在单位与数值可比较时才生成门槛诊断（单位错误的低数值只报单位不符，同批其他同单位指标仍独立判定门槛）。

### executionFiles 受保护执行清单

`trust.json` 的 `projects.<project>.checks.<id>` 可声明 `executionFiles`（对象，键为清理后的绝对路径或项目相对斜杠路径，值为完整文件字节的 64 位小写 SHA-256）：

```json
{
  "argv": ["/usr/bin/python3", "tools/check.py", "--config", "tools/check.json"],
  "tool": "check@1",
  "adapter": "json@1",
  "ruleDigest": "<64位小写十六进制规则定义摘要>",
  "executionFiles": {
    "/usr/bin/python3": "<64位小写十六进制SHA-256>",
    "tools/check.py": "<64位小写十六进制SHA-256>",
    "tools/check.json": "<64位小写十六进制SHA-256>"
  }
}
```

- 严格解析：拒绝非法/重复 JSON 键、空/未规范化/越界/带反斜杠或控制字符的路径键、非 64 位小写十六进制摘要，以及项目相对路径与根下等价绝对路径的规范化冲突；不同文件内容相同可共享同一摘要。
- 覆盖与证明：清单必须覆盖解析后的 executable/argv[0]（含 PATH 解析所得绝对路径）、解释器脚本、可执行配置及实际依赖文件，并覆盖 argv 中所有指向文件/目录的路径操作数（含 `--flag=value` 内嵌路径）；不能仅凭 argv[0] 或扩展名或文件是否存在猜测。`scope` 只用于把历史分析对象当纯数据输入；目录、隐式加载、参数内嵌路径或角色不明均不自动豁免，无法约束即拒绝。相对入口、脚本、配置依赖需同时在当前工作区和历史树证明（历史缺失的清单文件只可在独立执行区注入已核验的当前字节，不写回、不改变历史快照、input 摘要或差异；同名历史内容不同直接拒绝）。
- 执行区与其他输入：propose 的隔离副本只放入检查 scope 对象、声明的 `inputs`/`source` 历史数据以及清单中已核验的执行文件；清单相对文件使用当前已核验字节覆盖到独立执行副本，其他历史文件不会自动出现在执行上下文。
- 支持边界（避免过度防御）：清单只需声明实际程序入口、明确脚本、可执行配置及已知执行依赖，不要求穷举系统库、运行时传递依赖或推断任意命令语法；当前识别明显的路径操作数（绝对路径、含 `/` 的相对路径、`.`/`..`/`./`/`../` 前缀、`--flag=value` 简单内嵌路径）以及存在/已声明的无斜杠项目根普通文件名（如解释器明确脚本，按相对路径校验，命中 scope/inputs/source 也不能绕过清单）；其余复杂/附着在短选项上的内嵌路径、目录操作数、隐式加载和角色不明用法按不支持拒绝并提示补齐清单，不提供通用 shell 解析或沙箱。
- 迁移示例：已有 `trust.json` 检查若只有 `argv/ruleDigest`，需由维护者在工作区外为每个实际执行路径补齐 `executionFiles` 摘要后才能运行 `baseline propose`；`xmochi check` 可继续在无该字段时工作，但同一检查一旦声明该字段，其证据 input 摘要会包含清单版本（按名称排序将 `xmochi.executionFiles:<路径>` → `<摘要>` 合并进 `dependencies` 的 `dependencyDigest` 编码），旧的无绑定或旧版本回执不会被 propose 复用。

### 受保护状态与配置

本机状态默认位于系统用户配置目录下的 `xmochi/`（缓存位于用户缓存目录的 `xmochi/`）。目录与文件须位于工作区外、非符号链接且不可被组/其他用户写。MVP 使用以下文件：

- `trust.json`：受信策略。结构见下文示例；包含项目根绝对路径、`profile`、可选 `producer` 与只读 `baselinePath`、可选维护者背书 `historyCommits`（完整 commit OID 数组，仅供 `baseline propose` 核验历史起点，`check` 不依赖），以及按检查 ID 绑定的 `argv`、`tool`、`adapter`、`ruleDigest`、`executionFiles`（propose 必需的执行清单）、`environment`、`dependencies` 等。项目配置的 `argv` 必须与受信 `argv` 完全一致，受信策略只能加严要求，不能削弱。
- `registry/<project>/<producer>.json`：生产者登记，字段为 `schema/project/producer/generation/enabled/checks/profile/maxAgeSeconds/revokedRuns`。
- `sealed/<project>/<producer>/<run>/<check>/`：封存回执目录，文件只读、目录不可写。
- `plans/<project>/<run>.json`：复检计划与完整性摘要，私有权限；共享 Worktree 运行附带 Worktree 范围标识以隔离复检身份。
- `sonar/auto/<project>.json`：显式自动上传授权与窄等价映射记录，绑定项目受信根、服务/目标键、绑定/信任修订、Scanner 路径与内容摘要、授权修订号及逐项映射，私有权限。
- `repos/<project>.json`：显式仓库级共享授权，绑定项目、原始受信根、Git 公共目录真实身份与撤销修订，私有权限。
- `proposals/<project>/<id>.json`（及证据绑定版本 `<id>--<receiptDigest>.json`）：仅供审核的历史基线候选，私有权限，不作为正式基线生效。
- 用户缓存目录下的 `xmochi/update-check.json`：自动更新提示的 24 小时查询缓存，仅保存时间戳与最近版本，不保存项目数据。

受信示例（`trust.json`，`executionFiles` 为 `baseline propose` 所需；普通 `check` 不要求）：

```json
{
  "schema": 1,
  "projects": {
    "shop": {
      "root": "/abs/path/to/shop",
      "producer": "approved-local-runner",
      "profile": "shop-refund-v1",
      "identityVersion": "1",
      "historyCommits": ["<已核实早于本次改动的完整提交对象ID>"],
      "checks": {
        "refund": {
          "argv": ["tools/refund-check", "--json"],
          "tool": "refund-check@1",
          "adapter": "json@1",
          "ruleDigest": "<64位小写十六进制规则定义字节摘要>",
          "executionFiles": {
            "tools/refund-check": "<64位小写十六进制SHA-256>"
          },
          "environment": {"JDK": "17.0.18"},
          "dependencies": {}
        }
      }
    }
  }
}
```

项目接入配置 `.xmochi/project.json` 字段：`schema`、`project`、`target`、`modules`（`id/root/dependsOn`，`dependsOn: null` 表示依赖未知）、`checks`（含 `id/module/analysis/rule/version/source/required/scope/requires/argv/inputs/report/tests/findingExits/severity/timeoutSeconds` 及可选 `metrics`、`attachments`、`projectMetric`、`remoteRequired`），以及可选公开 `sonar`（仅 `service` 与 `key` 两个公开字段，严格拒绝凭据/令牌/未知字段）。普通检查项的 `scope` 必须非空；声明 `projectMetric: true` 的独立 Sonar 项目整体指标分项必须使用空 `scope: []`，且不得有规则源文件、`inputs`、`requires`、测试、附件、findings 退出码，并恰有一个必填带阈值指标；该标记只表达“本次 Sonar 项目门禁整体单指标”的定义，不表示文件覆盖，也不自行授权上传（仍需显式自动授权与逐项映射）。检查项按项目声明执行，工具从快照根目录运行并把 `json-v1` 报告写到标准输出。

只读基线文件（`baselinePath`，由外部受保护路径提供，CLI 从不写入）示例：

```json
{
  "schema": 1,
  "project": "shop",
  "revision": 7,
  "checks": [{
    "id": "refund", "module": "root", "analysis": "Java", "rule": "paid-only", "version": "1",
    "identityVersion": "1", "scope": ["src"],
    "entries": [{
      "path": "src/Refund.java", "line": 20, "column": 5,
      "object": "Refund.apply(Order)", "expression": "refund(order)",
      "controlPath": [["conditional", "x > 0", "then"]],
      "count": 1, "severity": "error", "basis": "未校验支付状态", "fix": "拒绝未支付订单的退款请求，复跑原用例"
    }]
  }]
}
```

`controlPath` 为 `null` 或缺失表示缺少分支证据；字符串 `unconditional` 只有在 `syntaxVerified: true` 时才归一为无条件 `[]`。条目可选 `locations` 数组按行列顺序列出该身份的全部原始位置（长度与 `count` 一致，首位置与 `line`/`column` 一致）；旧基线无该字段仍按原规则读取，不自动补造或改写旧原件。普通 `check` 对新格式条目逐次使用 `locations` 位置报告已修复项（按顺序保留重复位置），旧格式仍重复旧条目 `line`/`column`。

### sonar（登记、自动授权、等价去重、离线状态与显式远端扫描）

- `sonar trust ID ORIGIN` 登记/更新本机对 HTTPS 服务的信任（拒绝内嵌凭据与同名换址）；`revoke ID` 递增信任修订并撤销；`bind ID KEY` / `unbind` 管理当前项目唯一绑定，拒绝跨项目复用同一服务与目标键。
- `sonar list` 展示登记服务；`sonar status` 按绑定、信任修订和可选只读事实文件 `sonar/facts/{ops,cred}/<project>/<service>/<key>/status.json` 计算固定八字段 `remote` 状态；登记、绑定与离线状态命令本身不连接服务、不读取凭据、不探测、不扫描、不上传。
- 状态优先级与 `remote.reasons` 次序固定为：`ambiguous` → `untrusted` → `changed` → `unbound` → `unverified` → 事实冲突/不可用/凭据故障/无可用事实；输出时间统一为 UTC 并去掉小数尾零。
- **工具选择与自动授权**：`sonar authorize ABS` 在受保护状态目录写入 `sonar/auto/<project>.json`，把当前受信项目的原始受信根、绑定服务与目标键、绑定/信任修订、Scanner 绝对真实路径与完整内容 SHA-256、授权修订号绑定在一起；输出会展示实际项目、服务、key、Scanner 及“普通 `check`/`--recheck` 将上传一次”的含义。普通 `check` 与 `--recheck` 统一自动决策：只有该明确可信的本机授权当前有效（含受保护记录、服务绑定/信任修订、Scanner 路径与内容、本地 trust 策略及共享 Worktree 范围都匹配）才自动执行一次上传；未配置、仅有旧绑定、仅仓内配置/项目声明或环境变量、以及目标/项目/服务/Scanner/信任不匹配时，零凭据读取（含凭据引用摘要）、零 Scanner 探测（含 `--version`）、零远端请求/上传，本地检查、退出码与回执保持原样。一次检查至多上传一次，自动条件与显式 `--remote-scan` 同时满足也不会双上传。`sonar unauthorize` 递增修订并立即关闭自动上传，同时清空映射；自动运行把授权摘要并入逻辑输入依赖绑定，因此撤销或重新授权后旧自动回执不可按当前输入复用，显式 `--remote-scan` 入口不因撤销自动授权而失效。
- **显式入口兼容与远端必检**：`check --remote-scan --scanner ABS [--remote-timeout DURATION]` 保留既有参数与 `remoteRun` 契约；未绑定项目即使带 `--remote-scan` 也不选择默认远端，本地检查照常裁决；配置了 `remoteRequired` 的检查缺少合格远端结果时仍退出 2 并保留本地分项。离线 `remote.state=selected` 不是本次扫描或逐项取证依据，不能绕过 `remote_required` 汇总阻断。
- **Sonar 优先的窄等价去重**：`sonar map CHECK SONAR_METRIC_KEY UNIT` / `sonar unmap CHECK` 在已启用的自动授权记录中逐项显式选择映射，绑定检查身份、完整有效语义摘要、本地指标名、Sonar 指标键、单位、阈值精度、`scope=project` 与授权修订号。映射只接受显式声明的独立“Sonar 项目门禁整体单指标”分项：配置检查项必须设 `projectMetric: true` 且 `scope: []`（不得声明文件范围），无规则源文件、`inputs`、`requires`、测试、附件、findings 退出码，且只有 1 个必填带阈值指标；该分项的定义就是本次 Sonar 项目门禁整体指标本身，不声称、也不得声称本地文件覆盖。运行时要求完整项目执行（`actual=full` 且无增量/历史基线）及同次 CE→`analysisId` 的唯一未被忽略条件，其 `metricKey`、`comparator`（本地 `gte` 对应 `LT`，`lte` 对应 `GT`）、`errorThreshold`、`actualValue` 精确十进制比较结果与条件状态/门禁状态一致。匹配时该分项 `source="sonar"`、`metrics[].source="sonar:<metricKey>"`、`expected=[]`、`covered=[]`（绝不把 `expected` 复制为 `covered`，不虚报文件覆盖），本地工具调用 0 次且不产生本地回执；不匹配、缺条件、被忽略、重复/歧义、映射未选/已改/授权变更或不可比时一律走保守路径，本地执行或按既有回执契约合法复用。需要文件覆盖、特定分母或独立文件范围证明的普通检查（未声明 `projectMetric`、带非空 `scope` 或任何文件分析声明）永远保留本地执行/合法复用，不因项目整体门禁条件匹配而跳过；服务端实际分析范围/排除项缺证时也不把客户端清单当作覆盖证明。`new_*`、增量/历史基线、findings、混合/多指标、自定义分析、产物生产者及依赖其产物的项均不得替代；本次真实门禁 `ERROR` 即使本地全绿仍为违规退出 1，必检缺证仍退出 2。官方 Sonar API 对任意自定义规则不提供逐规则语义、文件范围与基线等价的完整证明，因此本版不扩大为通用去重。
- **同快照覆盖率等产物交接**：声明附件 kind 的本地构建/测试/覆盖率项在扫描前执行或合法复用，其通过校验的本次产物字节写入同一私有运行目录下的兄弟目录 `coverage-handoff/`（位于源码树与 Scanner 工作目录之外，不会被 Scanner 清理工作目录时删除/误解析，随本次 scratch 一起清理）；只使用本次快照物化并重新核对的实际文件清单与该 handoff 摘要，不取工作区旧文件或上次残留；扫描后若产物来源项被失效/重跑导致清单变化则拒绝远端证据与去重结果。格式按显式 kind 分派官方参数：通用 XML（`coverage` / `coverage-generic` / `coverage-generic-xml` / `coverage-xml`）→ `-Dsonar.coverageReportPaths=`；JaCoCo XML（`coverage-jacoco` / `coverage-jacoco-xml` / `jacoco` / `jacoco-xml`）→ `-Dsonar.coverage.jacoco.xmlReportPaths=`；JS/TS LCOV（`coverage-lcov` / `lcov` / `coverage-javascript-lcov` / `javascript-lcov` / `coverage-js-lcov` / `js-lcov`）→ `-Dsonar.javascript.lcov.reportPaths=`；每种参数可逗号连接多个同格式文件。任何其他 coverage/jacoco/lcov 前缀的未知格式必须明示 `unsupported_coverage_format` 并阻断本次上传（零 Scanner/零远端请求），不得默默按通用 XML 传入。
- `check --remote-scan --scanner ABS [--remote-timeout DURATION]` 仍是显式上传入口；它不读取已撤销的自动授权，自动授权也不替代显式参数。未绑定项目不会选择默认远端。
- **凭据与权限**：仅解析本机受保护目录 `sonar/credentials/<project>/<service>/<key>.json`（POSIX 仅属主可读写；Windows 另做专用 ACL 读取权限校验，拒绝任何非受信主体通过只读、继承等 ACE 读取该文件，对 callback allow、compound/对象变体及未知/无法安全解析的潜在授权 ACE 保守拒绝 `ErrUnsafeACL`，普通受保护路径仍保持原有仅写限制语义；严格解析 JSON、拒绝未知/重复字段与符号链接）中与权威绑定项目/服务/目标键完全一致的记录，字段为 `schema:1`、`project`、`service`、`key`、`identity`、`scopes`、`token`。`scopes` 必须同时包含 `scan`（上传并执行分析，需 SonarQube 项目 Execute Analysis 权限）与 `gate`（读取任务与质量门禁，需项目 Browse 权限）；`identity` 必须与 SonarQube 返回的提交者登录名一致。缺失、失效、错项目、权限不足均立即有界失败：不读取 stdin、不打开浏览器、不探测环境变量或相邻身份，不借用其他项目/服务的可用身份。令牌不进入 argv、URL、终端/JSON、诊断、普通日志、计划/回执/缓存或本地检查子进程环境；只通过本次独立 Scanner 子进程的环境变量 `SONAR_TOKEN` 传递，版本核对与本地检查子进程均不携带凭据。
- **首版身份与权限**：支持**非管理员、按项目限定的 SonarQube 用户令牌**；该令牌只需在目标项目具备 `Browse` 与 `Execute Analysis` 权限（`gate` 读取任务/门禁需 Browse，`scan` 上传分析需 Execute Analysis），无需系统管理员权限。`.scopes` 是本机声明的所需权限范围，不替代服务端实际授权。本地合成验证覆盖权限范围、403 映射与不借旁路身份；真实非管理员、按项目限定的用户令牌端到端链已通过下方所述正式 HTTPS 联调验证。
- **Project Analysis Token 限制**：仅项目分析令牌（Project Analysis Token）可能无法完成项目预检（`/api/components/show` 可能返回 403）；首版不绕过 403、不自动改用其他身份或回退到更低权限探测，403 保持有界失败并提示改用具备目标项目 Browse + Execute Analysis 的项目限定用户令牌。
- **授权与等待后复核**：远端请求前先复用本机受信策略核准工作区根与项目命令授权；授权不通过（如未授权根目录复用项目 ID、策略缺失/失效）在读取凭据、启动 Scanner 或联网前按 `untrusted_command` 等既有语义有界失败。本地授权一旦失效即短路，后续不读取凭据（含凭据引用摘要）、不启动 Scanner、不联网。远端任务/门禁等待结束后、封存前与最终裁决前均再次复核本次输入快照及其固定引用、本地授权、Sonar 绑定/信任、授权复核/映射与凭据引用（仅比较内存中的安全摘要，不写 token）。所有最终作废分支统一通过同一失效路径：同步清除相关 `source="sonar"` 分项及其指标/复用证据并清空旧门禁，保留真实本地执行/复用结果（整体输出 `incomplete`/退出 2、不发布暂存回执、不自动重投，也不把旧远端通过当作当前通过）；覆盖门禁返回并完成去重后封存期轮换凭据、最终远端事实阻断、改绑、撤信、授权/映射变更与漂移。
- **各模式输入与固定引用**：`full` 固定工作区快照，并在 Git 仓库中固定 HEAD 提交与索引状态；`staged` 固定索引对象快照、索引状态与 HEAD（未出生分支按空树），不受未暂存工作区变化影响；`base` 固定工作区快照、原 baseArg 的解析值与固定起点提交、HEAD 与索引状态；`incremental` 固定工作区快照、HEAD、目标引用解析值/不可解析状态、共同起点与索引状态（即使降级为 `actual=full` 也保留目标引用解析状态，运行中目标从不可解析变为可解析、可解析变为不可解析或解析值变化均报漂移）；`recheck` 保留原计划 scope（原 baseArg 文本与固定起点）用于范围计算，在本次开始时重新固定当前 HEAD/目标/baseArg 解析值/索引状态作为漂移基线（staged 复检开始前已移动的 HEAD 不误报，运行中再变化才报 `input_changed`）；复用同样适用。除文件路径与内容变化外，HEAD/目标/baseArg 引用或索引状态变化（即使文件清单与内容完全相同）以及新增未跟踪文件均判定 `input_changed` 并按既有语义丢弃受影响结论，不沿用旧门禁或有效回执。
- **暂存封存、最终复核与原子发布**：回执先在 `state/receipt-staging/` 私有不可发现暂存区完整写入并校验全部文件/摘要；随后执行最终输入引用、本地授权、Sonar 绑定/信任与凭据引用复核。只有复核全部通过后才用原子重命名发布到 `state/sealed/` 的既有发现/复用位置；复核变化或暂存清理失败时不得发布，残留只可能留在不可发现的暂存区，常规发现（`ScanSealedCandidates`）、显式复用（`LocateCandidate`）和后续运行均不可见、不可采纳。暂存清理逐项拒绝符号链接/重解析点且不对链接目标调用权限调整；清理失败不依赖删除成功来保证不可见性。
- **封存后最终复核与启动前同步确认**：快照物化完成后、实际启动 Scanner 进程前再做一次同步的本地授权、绑定/信任与凭据引用确认，失效时不启动 Scanner 且不把凭据放入子进程环境。暂存封存结束后、原子发布与最终裁决前再次复核上述输入/引用、本地授权、Sonar 绑定/信任与凭据引用；变化时按既有语义失效相关本地项、不发布暂存回执、清空旧门禁并退出 2，不把未通过复核的结果当作当前有效结果。
- **扫描与回读**：`--scanner` 必须是官方 SonarScanner CLI 的绝对路径，启动前用 `--version` 核对 Scanner 版本；每次运行使用独立输入快照副本与全新工作目录，不采用项目内预置或旧的 `report-task.txt`；物化后、启动前同步复核授权/绑定信任/凭据引用，失效则不启动。流程固定为：先对受信来源做无凭据连接/路由探测（不跟随 301/302/303/307/308、不改路径、不跟随登录），再携带凭据核验固定 HTTPS 来源（含端口与路径前缀）上的项目键；随后以固定项目键启动 Scanner，只采信本次回执中的 `projectKey`、`serverUrl`、`ceTaskId`；只按该 `ceTaskId` 轮询 `/api/ce/task?id=...`，要求任务 ID、项目键、提交者匹配且 `SUCCESS` 并给出 `analysisId`；最后只按该 `analysisId` 请求 `/api/qualitygates/project_status?analysisId=...`，禁止回退 `latest` 或仅凭 `projectKey` 查询门禁。任务等待/失败/取消/超时、响应归属不符、缺少 `analysisId`、未知门禁均阻断并退出 2；真实门禁 `ERROR` 保留失败判定并退出 1。
- **在途变化与阻断**：扫描、轮询或门禁回读期间绑定或信任修订变化时，立即取消旧任务客户端活动（终止本次 Scanner 进程组并取消请求）、停止后续发送、保留原目标与修订并输出 `changed`/`untrusted`，不改投新目标。门户/路由认证阻断（302/308、401 提示飞书登录、200 登录 HTML 页面等）输出固定原因码与可执行 `next`，停止该远端动作且无提交回执；不跟随跳转、不向门户转发凭据、不修改路径猜测、不弹浏览器。
- **输出**：自动与显式扫描结果均写入 `check` 的 `remoteRun` 对象（`state`、`gate`、`reasons`、`next`、`scannerVersion`），与固定八字段 `remote` 分开；包含固定状态枚举与安全原因码，不回显服务端诊断、身份、令牌、秘密引用或内部路径。终端与 JSON 由同一结果生成，退出码仍为 0/1/2。等价去重分项使用 `source="sonar"` 与 `metrics[].source="sonar:<metricKey>"` 标识本次同分析证据；失败/撤销/漂移不得沿用旧门禁或旧自动回执。
- 隔离真扫描已验证 Community Build 26.12.0.136340 与官方 Scanner CLI 4.8.1.3023（本机为 26.12 的 Java 21+ 要求使用系统 Java 25，关闭旧版自带 JRE 11），在独立容器/网络与回环 TLS 代理下由 `check --remote-scan` 触发两条新任务→分析→门禁链（违规样本 `ERROR` → 合规样本 `OK`）。另已使用独立部署的 SonarQube Community Build（正式 HTTPS）、官方 Scanner CLI 与非管理员、按项目限定的用户令牌，对合成样本完成一次显式远端扫描的真实端到端联调：同次 CE 任务 → `analysisId` → 质量门禁回读 `OK`，CLI 返回 `pass`、退出码 `0`；产品默认远端超时保持 15 分钟。未连接现场 26.12 门户/SSO 入口。

### repo（同仓多 Worktree 共享配置与授权）

- 项目只需 `init` 一次，`.xmochi/project.json` 随 Git 共享；可选公开字段 `"sonar": {"service": "s1", "key": "a"}` 只携带公开服务与目标键，不允许凭据/令牌/身份字段，不自行授权，也不能覆盖权威绑定。
- `repo authorize` 在当前项目配置存在的 Git 仓库显式授予仓库级共享范围，写入受保护 `repos/<project>.json`，绑定项目、原始受信根（`trust.json` 的 root）、Git 公共目录（common dir）规范化真实路径与目录真实身份（Linux/macOS 使用设备号+inode）、授权修订号；要求当前根与受信根都是同一仓库的 Git 注册 Worktree（Git 自身 top-level、双向 `.git`/`worktrees/<name>/gitdir`/`commondir` 登记核对）。授权后，每个含同一项目配置的同仓注册 Worktree 可直接 `check`，复用本机凭据身份、Scanner、绑定、受信项目检查执行边界与自动上传授权，无需逐目录 `init`；授权后新 `git worktree add` 的注册 Worktree 也可用。
- 独立 clone（不同公共目录身份）、复制出的普通目录/非 Git 配置、伪造 `.git` 指针、旧单根 `trust.json` 未执行 `repo authorize` 时均不继承，按 `untrusted_command` 拒绝且不执行本地工具、不读凭据、不探测 Scanner、不联网/上传；Worktree 中公开 `sonar` 目标与权威绑定不符、检查命令/规则摘要改变、信任策略不匹配时同样不继承。共享范围不扩展到 `baseline propose` 或正式基线/远端历史写入。
- 每个 Worktree 使用自己的工作区快照、暂存索引、执行产物与回执：共享模式的逻辑输入加入 Worktree 范围摘要，跨 Worktree 不互相发现/复用回执；计划保存 Worktree 范围标识，`--recheck` 跨 Worktree 使用原 run 返回 `invalid_plan`，同 Worktree 复检按当前授权与快照重新取证。
- `repo authorize` 的修订是仓库共享的单一权威点：存在仓库授权记录时（包括原始受信根）自动上传授权必须绑定并校验当前仓库真实身份与该非重用修订，校验/读取在状态锁内执行；旧格式自动授权记录（零 `repoAuthRevision` 或缺少 `repoCommonDir`/`repoIdentity`）不具备仓库绑定，只要存在仓库授权记录即失效，既不会在授予仓库共享时被自动提升/继承，也不会在 `repo revoke`（即使辅助清理失败）后再 `repo authorize` 时恢复任何根（含原主根）的自动上传，必须显式重新执行 `sonar authorize` 后才恢复；没有仓库授权记录的合法单根场景保留原单根授权范围与原显式入口语义，不扩大。重新 `repo authorize` 递增修订会使旧自动授权失效，主根与兄弟根行为一致。`repo revoke` 先原子写入权威仓库授权的禁用与修订递增，再清理自动授权记录（清空映射、递增修订）；二次清理失败或读取失败必须非成功退出并准确报告 `authorityRevoked`/`autoRevoked`/清理错误，但权威点已禁用时任何根都不能再使用旧自动上传；权威写失败时尽力关闭辅助自动记录并报错，绝不误报成功。原始受信根的本地单根信任仍由 `trust.json` 治理且可继续显式 `check --remote-scan`（若其本地授权有效）。`repo status` 展示仓库授权与当前 Worktree 的 Git 身份、有效性及自动授权状态。

## 已知边界与未实现项

- **首个 GitHub Release 尚未发布**：在线一键安装与更新源在首个正式 Release 发布预编译制品和 `checksums.txt` 前不可用；安装与更新脚本会明确失败并保留既有安装。本文档不声明任何已发布版本号或可用下载地址。真实 GitHub Releases/API 网络路径未在本次本地验证中执行（以本地回环/`file://` 模拟源替代）；GitHub Actions 工作流已随源码提供并通过本地 YAML/静态检查与等价命令校验，但尚未在 GitHub 上实际运行，首次推送后的真实运行结果待验证。
- 平台验证范围：macOS arm64 原生通过构建、Go 测试、CLI/安装/自更新与自动提示验证；Windows x64 原生通过构建、Go 测试、CLI/安装/自更新与真实交互控制台自动提示验证；Linux amd64 通过交叉构建并在 Ubuntu 22.04 x86_64 原生运行 CLI、`install.sh` 与 `xmochi update` 验证（未在 Linux 主机运行完整 Go 测试套件，CI 工作流将在 Ubuntu runner 上执行）；`darwin/amd64`、`linux/arm64`、`windows/arm64` 仅完成六目标交叉构建与归档/校验和/内嵌版本检查，未在对应架构原生运行。Windows 上依赖真实 `python3` 的少数外部解释器测试夹具在未安装 Python 时跳过，另有 Windows 原生 PowerShell 等价夹具覆盖。
- `baseline propose` 只生成供人工审核的本机候选（私有状态目录内），未实现正式基线发布、维护者审核或恢复协议；`check` 只读正式基线，候选无豁免效力。
- SonarQube 客户端支持显式授权与受保护本机自动授权的隔离扫描、任务/门禁回读、在途撤销与窄等价去重；窄映射依赖受保护本机逐项选择及本次分析的条件/门禁证据，不声称能证明官方服务端逐规则语义、实际分析文件范围或历史基线等价，未映射或无法证明时始终本地执行或合法复用；需要文件覆盖的检查永远本地执行/合法复用，窄去重项不输出文件覆盖。同快照覆盖率交接位于 Scanner 工作目录外兄弟目录并按显式 kind 分派通用 XML、JaCoCo XML、JS/TS LCOV 三个官方参数，未知格式明示不支持。服务端部署、门户/SSO 登录代理、令牌自动签发、Scanner 自动安装、专门 CI 集成与 `baseline` 发布/恢复设施不在当前范围内。非管理员项目限定用户令牌为要求支持的凭据类型，真实非管理员令牌完成预检→扫描→同提交者轮询→门禁回读的端到端链已按上文通过正式 HTTPS 联调验证。Windows 凭据读取 ACL：独立验收已在原生 Windows 夹具验证常规显式/继承只读 ACE 的拒绝；callback/不可判定潜在授权 ACE 在本版改为保守拒绝，当前轮仅以合成主体/权限掩码单测与 Windows 交叉构建/测试二进制编译验证判定逻辑与解析分支，**完整 Windows 适配器读文件链与回执回收未验证**；其余原有未验边界保留。
- 原生报告适配器目前支持 `json-v1`；未实现依赖外部分析器原生格式的适配器，也不自动安装分析器。同仓 Worktree 共享仅覆盖 Git 注册 Worktree 与公共目录真实身份匹配且显式 `repo authorize` 的项目；Windows 的仓库目录身份当前以规范化公共目录路径表示（Linux/macOS 使用设备号+inode），独立 clone、复制配置与旧单根授权不继承；共享配置不扩大正式历史/基线写入范围，不自动新建远端项目或推送。
- 本版新增的自动授权、窄等价去重、同快照覆盖率交接与同仓 Worktree 共享在 macOS 原生合成夹具、Linux 容器合成 CLI/回环假服务、Windows/Linux 交叉编译，以及隔离 Linux 容器内官方 SonarQube Community Build 26.12.0.136340 + 官方 Scanner CLI 8.5.0.16571（`network=none`、仅回环、合成项目/身份）中验证：候选 CLI 自动扫描以通用 XML `coverage` 交接并真实导入，服务端确认 `lines_to_cover=2`、`uncovered_lines=1`、`line_coverage=50.0`，按本次 `analysisId` 门禁条件完成窄映射去重（本地指标 0 次调用、`covered=[]`）；同一隔离实例另以官方 Scanner 对 JaCoCo XML 参数导入得到相同 2/1/50.0 指标；JS/TS LCOV 参数分派由候选 CLI 参数/假 Scanner 回归覆盖，其原生 JS 分析器因隔离镜像缺少 Node.js 且禁止联网安装而未原生实跑；Windows 原生 Worktree/授权端到端未验证。
- 受信策略、生产者登记和基线采用本地文件布局，依赖操作系统文件权限；Linux/macOS 使用 `O_NOFOLLOW`/目录身份核验与 POSIX 权限位，Windows 使用重解析点拒绝、相对根句柄打开、目录身份核验与仅当前用户/系统/管理员可写的受保护 ACL，并用 Job Object 约束子进程树。Windows 上更新正在运行的 `xmochi.exe` 后若旧备份暂时无法删除，会保留 `.xmochi-old-*` 文件并给出 `warning`，需在退出后手动清理。MVP 未实现正式发布主机、锁恢复、独立审计链。
- 自动更新提示与显式更新只访问公开 GitHub Release 元数据/正式制品；不支持预发布版本，不发送项目数据，不自动安装，不修改用户 shell 配置或系统 `PATH`，不提权。
- 项目测试需要 Go 编译器与 Git；部分历史夹具使用可选的 `python3`，在缺少时会按平台跳过；用户安装入口仅为一键安装脚本，开发者可直接从源码构建。
