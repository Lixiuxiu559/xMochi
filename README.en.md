# xMochi (墨尺) Local MVP

English | [简体中文](README.md)

`xmochi` is a standalone Go command-line tool that reads project check configuration, executes native tools only through trusted entry points, validates `json-v1` evidence, and classifies historical ownership by rule version and stable identity. This first version implements local offline capabilities only: there is no server component, no analyzer installation, no network probing or upload, and it never writes a formal baseline.

## Installation

> **Online installation is unavailable until the first GitHub Release is published.** The installer scripts ship with the source, but until the first formal Release (not draft, not prerelease) with prebuilt assets and `checksums.txt` exists, they report that no Release/asset is available and exit non-zero; they never fall back to untrusted downloads and never modify an existing installation. Once the first formal tag is released, the `releases/latest/download` path becomes available automatically.

### User installation (Go not required)

The only supported user installation entry point is the one-click script at the repository root. It downloads the prebuilt asset and `checksums.txt` matching the current platform/architecture from the **latest formal GitHub Release** of `Lixiuxiu559/xMochi`, verifies SHA-256, and installs into a user-writable directory (no administrator/root privileges required):

- macOS / Linux: `./install.sh` (requires `sh`, `curl` or `wget`, `tar`, `sha256sum` or `shasum`, `mktemp`, and `awk`; on Windows use the PowerShell script)
- Windows: `.\install.ps1` (PowerShell 5.1+, no extra tools required)

By default it downloads `<asset>` and `checksums.txt` from `https://github.com/Lixiuxiu559/xMochi/releases/latest/download`. Default install locations:

- macOS / Linux: `$HOME/.local/bin/xmochi` (override with `XMOCHI_INSTALL_DIR`)
- Windows: `%LOCALAPPDATA%\Programs\xmochi\bin\xmochi.exe` (override with `XMOCHI_INSTALL_DIR`)

Installer behavior: downloads and verification happen in a temporary staging directory inside the user directory. `install.sh` first checks that the archive contains only the single root file `xmochi` and extracts only that member; `install.ps1` directly inspects the zip for the single root entry `xmochi.exe` and extracts only that entry. Both strictly reject duplicate or malformed `checksums.txt` entries. Only after verification does the script create the target directory, stage a temp file in the same directory, and atomically replace the target (on Windows the old file is renamed aside first and restored on failure; if the old file cannot be removed because a running `xmochi.exe` is still using it, the backup is kept and a clear `warning` is printed so you can delete it after exiting `xmochi`). Any download, checksum, archive, or replacement failure leaves the existing installation untouched and exits non-zero. Reinstalling/upgrading is supported. On success the script prints the install path and `sha256`, and when the install directory is not in the current `PATH` prints copy-pasteable instructions: for macOS/Linux a session-level `export PATH=...` plus how to add it permanently to a shell profile; for Windows a session-level `$env:PATH=...` plus how to add the directory to the persistent user PATH. The scripts never edit shell profiles, system `PATH`, or the Windows registry, and never elevate privileges. After following the hint, reopen the terminal (or run the session-level command) and verify with `xmochi version`. The scripts accept no extra arguments.

For isolated local tests or a self-hosted mirror, `XMOCHI_RELEASE_BASE_URL` overrides only the download base URL (default remains the public Releases URL); the script still enforces the same asset naming, SHA-256 verification, and installation flow.

### Supported platforms, architectures, and asset naming

The current source supports six formal build targets (`tar.gz` for macOS/Linux, `zip` for Windows). Unified names and verification status:

| Platform (`<os>`) | Architecture (`<arch>`) | Asset | Status |
| --- | --- | --- | --- |
| macOS (`darwin`) | `arm64` | `xmochi_darwin_arm64.tar.gz` | Built, Go-tested, and CLI/installer/self-update verified natively on macOS arm64 |
| macOS (`darwin`) | `amd64` | `xmochi_darwin_amd64.tar.gz` | Six-target cross-build verified, not run natively on an Intel Mac |
| Linux (`linux`) | `amd64` | `xmochi_linux_amd64.tar.gz` | Cross-build verified, and CLI, `install.sh`, and self-update verified natively on Ubuntu 22.04 x86_64 |
| Linux (`linux`) | `arm64` | `xmochi_linux_arm64.tar.gz` | Six-target cross-build verified, not run natively on Linux arm64 |
| Windows (`windows`) | `amd64` | `xmochi_windows_amd64.zip` | Built, Go-tested (native process tree, file lock, path/reparse, self-update, and cache tests), and CLI/installer/self-update verified natively on Windows x64 |
| Windows (`windows`) | `arm64` | `xmochi_windows_arm64.zip` | Six-target cross-build verified, not run natively on Windows arm64 |

Archives contain a single executable at the archive root (`xmochi` with its executable bit on Unix, `xmochi.exe` on Windows). `checksums.txt` contains exactly the six asset entries in filename order, one per line:

```text
<64-char lowercase hex SHA-256>  <asset filename>
```

(Parsing accepts uppercase/lowercase hex for SHA-256 and an optional leading `*` before the filename, but rejects duplicate filenames and invalid filenames containing path separators.) Both installers clearly report unsupported OS/architecture, missing Release, missing matching asset, missing checksum entry, or checksum mismatch with a non-zero exit code while leaving any existing installation unchanged.

### Quick Start: initialization and a first real check

Run these steps from a terminal where `xmochi` is installed and found in `PATH` (if the installer reported that its directory is not in `PATH`, run the `export PATH=...` or `$env:PATH=...` command it printed first and confirm `xmochi version` works). The example creates a `xmochi-demo` project in the user home directory with a real project configuration, a protected trust policy and producer registration, and a small check tool; the tool scans files under `src` and reports lines containing `refund(order)` in a `json-v1` report. The example writes `trust.json` and `registry/demo/local-demo.json` in the user state directory: if you already have other xMochi projects, back up `trust.json` or merge the `demo` entries manually instead of overwriting existing projects, and make sure `~/xmochi-demo` does not already exist.

macOS / Linux (POSIX sh):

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

Expected results: `xmochi version` prints `xmochi <version>`; the `init` preview returns `status: "pass"` with a stable `planDigest`, and `--apply` exits 0 (`applied` is `false` when the configuration is already identical); the first `check --full` exits `0` with report status `pass` and check `state` `clean`; after appending `refund(order)`, the second `check --full` exits `1` with status `violation`, reason `new_error`, and an `issues` entry showing the location, basis, and fix. `check` exit codes: `0` pass, `1` blocking violations, `2` incomplete/usage or configuration error. Clean up the demo project with `rm -rf "$HOME/xmochi-demo"`; to remove demo state, delete only `$STATE/registry/demo` and the `demo` entry in `trust.json` (do not delete the whole state directory if other projects exist).

Windows (PowerShell 5.1+):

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

Expected results are the same as on macOS/Linux: `xmochi version` prints the version; both `init` calls exit 0 and show `planDigest`; the first `check --full` exits `0` (`status: "pass"`), and after appending `refund(order)` the second exits `1` (`status: "violation"`, `reasons: ["new_error"]`). Clean up the demo project with `Remove-Item -Recurse -Force (Join-Path $env:USERPROFILE 'xmochi-demo')`; to remove demo state, delete only `$env:APPDATA\xmochi\registry\demo` and the `demo` entry in `$env:APPDATA\xmochi\trust.json` rather than the whole state directory.

### Building from source (developers)

Requires Go 1.26 or newer (`go.mod` declares `go 1.26`; this candidate was verified with `go1.26.6` natively on macOS arm64 and Windows x64). The project uses only the Go standard library and has no third-party Go module dependencies, so there is no `go.sum`. From the repository root:

```sh
go build -o xmochi ./cmd/xmochi        # Windows PowerShell: go build -o xmochi.exe ./cmd/xmochi
go vet ./...
go test ./...
```

A semantic version can be injected with Go ldflags (default development builds report `dev`):

```sh
go build -ldflags "-X github.com/Lixiuxiu559/xMochi/internal/core.Version=v1.2.3" -o xmochi ./cmd/xmochi
./xmochi version
# output: xmochi v1.2.3
```

`dev` and other non-semantic versions are development/incomparable versions: `xmochi version` reports `dev` as-is, automatic update checks are disabled, and explicit `xmochi update` fails clearly with `incomparable_version` without replacing the current executable. Development tests require the Go compiler and Git (Git integration tests create synthetic repositories in temporary directories with isolated local Git configuration and never read the user's global Git config); some external interpreter fixtures require `python3` and are skipped on platforms without a real `python3` (Windows has a native PowerShell fixture covering the same execution manifest/script paths). All tests use temporary directories and synthetic Git repositories under `t.TempDir()`, do not access the external internet (update/installer tests use local loopback or `file://` mock sources), and do not depend on the workspace repository. `.github/workflows/ci.yml` runs `go build ./...`, `go vet ./...`, `go test ./... -count=1`, the `install.sh` syntax check, the `install.ps1` parse check, and the six-target cross-build/package verification on Linux, macOS, and Windows.

Maintainers can verify formal release packaging locally (the same script used by `.github/workflows/release.yml`; only formal `vX.Y.Z` tags are accepted):

```sh
go run ./scripts/release check-tag v0.1.0
go run ./scripts/release build --tag v0.1.0 --out dist
go run ./scripts/release verify --tag v0.1.0 --dir dist
```

`build` creates the output directory only after all six targets build, package, checksum, and pass native-platform `version` injection verification; failures leave no partial output. `verify` independently checks names, archive layout, checksums, and embedded version. The tag-triggered release workflow builds and verifies first, then in a `contents: write` publish job creates a draft, uploads all assets and verifies the draft asset set, and only then publishes the formal Release; failures clean up the draft.

## Commands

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

All commands except `help` support `--json`. In JSON mode stdout contains exactly one JSON object, and exit codes are `0` (pass/completed/successful update or no update needed), `1` (violation), and `2` (incomplete, usage, configuration, or update failure). Parse/mutually-exclusive-option failures emit only public fields; a first `--base` resolution failure emits an `invalid_base` scope object; a missing/untrusted `--recheck` plan emits `invalid_plan` without executing checks; if the original base object disappears during recheck, it emits `base_unavailable` while retaining the original six scope fields.

### version and update

- `xmochi version`: prints `xmochi <version>` in the terminal (source builds default to `dev`); in JSON mode it returns `{"schema":1,"command":"version","run":"...","name":"xmochi","version":"<version>"}`.
- Versions are compared as SemVer: optional `v` prefix, numeric comparison of numeric fields, pre-release precedence (a pre-release sorts below its corresponding formal release), and build metadata `+...` ignored; `dev` and other non-semantic versions are not numerically compared.
- `xmochi update [--json]`: bypasses the 24-hour cache, actively queries the **latest formal Release** of `Lixiuxiu559/xMochi` (using the official latest release metadata and explicitly rejecting draft/prerelease), and first compares the semantic version with the current version:
  - Equal to the latest formal release: result `up_to_date`, exit 0, no download.
  - Current version is newer: result `local_newer`, exit 0, no downgrade.
  - Current version is incomparable (e.g. `dev`): reason `incomparable_version`, exit 2, no network request and no file replacement.
  - Unsupported platform: reason `unsupported_platform`, exit 2, no replacement (supported platforms are `darwin`/`linux`/`windows` on `amd64`/`arm64`).
  - No formal Release (draft/prerelease or 404): `no_release`; missing matching platform asset/checksum: `asset_unavailable`; malformed checksums: `checksum_invalid`; SHA-256 mismatch: `checksum_mismatch`; download failure: `download_failed`; invalid archive: `invalid_asset`; replacement failure: `replace_failed`. All exit 2 and preserve the existing installation.
  - When an update is needed, it downloads `xmochi_<os>_<arch>.tar.gz` (or `xmochi_windows_<arch>.zip` on Windows) and `checksums.txt` from the **resolved fixed version tag only**, verifies SHA-256, and safely extracts the executable; it locates and replaces the **currently running executable path** (the real path after resolving symlinks; on Windows drive letters, case, and symlinks are handled), never a different copy in another directory. Before replacement it stages and verifies a temp file in the same directory as the target; on Unix it uses an atomic same-directory rename and preserves executable permissions, then re-reads the target to verify SHA-256 and permissions after replacement, rolling back the old binary on failure. On Windows it renames the running old `xmochi.exe` aside, installs and re-verifies the new file, and rolls back on failure; if the old file cannot be deleted because the running process still holds it, the result includes a clear `warning` (JSON `warning` field / stderr message in terminal mode) and keeps the `.xmochi-old-*` backup file so it can be deleted after exiting `xmochi`. It never elevates privileges, never executes remote scripts, and never installs via `curl | sh`.
  - JSON output fields include `schema/command/run/status/exit/reasons/currentVersion/latestVersion/result/message`; successful updates add `asset/installedPath/checksum` (`checksum` is the verified downloaded asset SHA-256), and cleanup hints add `warning`; `result` is `updated`, `up_to_date`, `local_newer`, or `failed`.

### Automatic update notification

Enabled by default only for ordinary interactive terminals (character-device terminals on macOS/Linux, and real console/ConPTY console handles on Windows; pipes, redirected files, and `NUL`/`/dev/null` are non-interactive), with these boundaries:

- Queries at most once per **24 hours**; the timestamp and latest version are cached in `os.UserCacheDir()/xmochi/update-check.json` (`%LocalAppData%\xmochi` on Windows; `0700` directory and `0600` file on Unix; on Windows the directory is tightened/verified to a protected ACL writable only by the current user plus SYSTEM/Administrators). Only `checkedAt` and optional `latestVersion` are stored; no project or business data.
- Concurrent invocations are coordinated with a non-blocking exclusive cross-process file lock (`flock` on macOS/Linux, `LockFileEx` on Windows) on `update-check.lock` inside the cache directory; lock failure or contention silently skips. After acquiring the lock it re-reads the 24-hour cache and persists the check time **before** any network request; cache write/replace failures silently skip (zero requests, zero reminders), and post-request cache write failure also suppresses the reminder. On Windows cache replacement uses the same atomic write plus retry for a busy target, and symlink/reparse-point paths are rejected.
- A short timeout (2 seconds) applies and the check is best-effort after the command finishes; any query, cache, lock, or display failure is **silently ignored** and never changes the original command's exit code or stdout.
- Only when the latest formal Release semantic version is **greater than** the current version does it print one reminder line to **stderr** suggesting `xmochi update`; it never auto-installs.
- Automatic checks are **disabled** for CI environments (`CI`, `GITHUB_ACTIONS`, `GITLAB_CI`, `TRAVIS`, `CIRCLECI`, `BUILDKITE`, `JENKINS_URL`, `TEAMCITY_VERSION`, `TF_BUILD`, `APPVEYOR`, `CODEBUILD_BUILD_ID`, etc. non-empty), non-interactive terminals, any invocation containing `--json`, development/non-semantic versions, `XMOCHI_NO_UPDATE_CHECK=1`, and `update`, `help`/`--help`/`-h`, or unknown commands. Explicit `xmochi update` completely bypasses the automatic-check cache and lock. Other platforms (not macOS/Linux/Windows) silently skip.
- The query only accesses the public Release metadata URL and sends no project path, configuration, token, or other project/business data. Test/isolated environments can override these URLs with `XMOCHI_UPDATE_API_URL` (release metadata JSON URL) and `XMOCHI_RELEASE_DOWNLOAD_BASE_URL` (fixed-tag asset download base, default `https://github.com/Lixiuxiu559/xMochi/releases/download`); defaults remain the public GitHub URLs.

### init

- `init` is read-only preview by default; `--apply DIGEST` writes `.xmochi/project.json` only after verifying the plan digest; `--preview` and `--apply` are mutually exclusive. If required gaps remain after applying the plan (for example, missing executable entry points), the configuration is written as planned but the result is `incomplete`, exit code 2, with gaps reported in `gaps`.
- First-time setup requires `--project ID` to confirm the project identity; preview/cancel/digest mismatch/identity conflict never write project files. Repeated previews have a stable digest, and applying identical content neither rewrites the file nor changes its mtime.
- Initialization fills only non-conflicting gaps and preserves existing entry points, manual configuration, custom scopes, and stricter thresholds; checks with missing entry points are stored as `argv: null` / `report: null` in configuration and gaps, and later checks block with `missing_entry`.
- Initialization never executes project scripts, never writes a formal baseline, and never marks generated configuration as "verified".

### check

- Default mode takes the unique common ancestor of the configured `target` and `HEAD`, computing net changes and conservative impact across four layers: committed/staged/unstaged/untracked. New repos, missing targets, insufficient shallow history, or multiple merge-base candidates automatically fall back to `full` and report why in `scope.reason`. `--base REV` accepts only one commit; `--staged` reads only Git index objects.
- Every check copies the input snapshot into a private cache directory to execute; it never runs in place and never copies the repository `.git` into the copy. Native commands run in isolated process groups with limits on timeout, stdout/stderr, and JSON depth; timeout, cancellation, output overflow, leaked descendants, or unconfirmed cleanup are treated as incomplete.
- **Pre-launch local safety preconditions**: every local check not eligible for narrow Sonar substitution (ordinary file/custom/mixed checks and coverage artifact producers) executes or legitimately reuses before the remote scan; any unconfirmed necessary local cleanup/safety precondition (such as `cleanup_unconfirmed` or `process_leak`) blocks this Scanner upload and rejects corresponding receipts on both explicit and automatic paths, and no substitutable item may mask that precondition. Only an independent `projectMetric` item with a valid narrow mapping and matching shape may be deferred until after the scan and substituted by this same-analysis evidence; without matching evidence it still executes locally. Explicit timing contract: all pre-determinable non-substitutable cleanup failures must block any upload (zero upload); only a mapped independent `projectMetric` item whose same-analysis gate condition is missing/mismatched falls back to local execution after the scan, so at most that one earlier upload may have occurred but it is never resubmitted. If that deferred fallback produces `cleanup_unconfirmed`/`process_leak`, both automatic and same-Scanner explicit paths immediately stop further scheduling, clear the remote result from `ok` together with the gate and related Sonar-derived metrics/reuse evidence through the unified invalidation path, preserve the upload fact (such as `remoteRun.scannerVersion`), cleanup reason, and unrelated real local results, seal or reuse no new receipt from this run, and exit 2.
- Before execution and reuse, trusted policy and producer registration outside the workspace are checked, verifying `inputs.bin` (`input/v1` canonical encoding), report `reportDigest`, required attachments, completion markers, coverage, test counts, exit values, and timeout. Missing trusted policy, incomplete evidence, duplicate JSON keys, stale input receipts, etc. are never allowed through.
- Successful execution atomically publishes a receipt under the registered sealed root (`run/check/receipt.json`, `inputs.bin`, report, and attachments); identical project, controlled environment, and input may be reused without re-execution. `--reuse PATH` is only a lookup hint within the trusted sealed directory.
- Historical ownership classifies by rule version, source object, signature, expression, control path, and `identityVersion`; it supports pure moves, same-identity count increases, separate fixed/new reporting, branch swaps, missing-context `uncertain`, and incomparable baselines. It reads the formal baseline read-only and never writes it.
- Each plan persists the original six `scope` fields into the protected state directory; `--recheck RUN` inherits the original arguments and pinned commit object rather than re-resolving a moved ref with the same name, and preserves the original intent across consecutive rechecks.

### baseline propose

- `baseline propose --history REV --check ID` generates a historical baseline candidate and **does not write the formal baseline**, nor treat the candidate as active. `--history` is resolved once and pinned to a full commit object ID; nonexistent, ambiguous, non-commit, or unavailable objects return `invalid_history` without executing, reusing, or writing a candidate.
- **Trusted historical starting points**: only the maintainer-declared `historyCommits` array in the current project object of the protected out-of-workspace `trust.json` is read. Each entry accepts only a full lowercase commit OID (40/64 hex digits); this is the maintainer's endorsement of "a starting point verified to predate this change". Git only verifies object identity; the CLI never writes it or infers approval from commit time or content differences. A legal commit not in the list (including cross-project declarations) returns `history_unapproved`, exit 2; approval is rechecked at entry, reuse paths, before/after execution, and before saving. Ordinary `check` does not depend on this field.
- Current workspace configuration plus protected trusted policy/producer registration are used to verify the check definition, rule definition digest, command, environment, and registration authorization; a historical commit provides only a read-only file snapshot and never reads or executes `.xmochi/project.json` or commands from historical code. Missing historical rule source or declared input returns `missing_input` (with sanitized relative paths); untrusted historical entries or missing/revoked policy, disabled registration, or command mismatch return `untrusted_command` and similar canonical failures.
- **Protected execution manifest**: every positive case of `baseline propose` must provide `executionFiles` in the corresponding check of protected `trust.json` (see below); absolute paths outside the project get no exemption. Missing manifest, invalid paths/values, normalized path conflicts, missing manifest files or digest drift, argv program/interpreter script/configuration operands not covered by the manifest, embedded paths with unknown roles, or directory operands all return `untrusted_command` prompting to complete/verify `executionFiles`, exit 2, and neither launch, reuse, nor write candidates. Manifest and file contents are rechecked before execution, on reuse, and before saving; declared relative execution files are rechecked against current actual bytes before launch (not merely the initial workspace snapshot; changes/missing files reject launch), and the execution copy uses only verified cached bytes. The manifest version becomes part of evidence input binding; old unbound evidence is not reusable. Ordinary `check` does not require this field.
- Re-collects evidence in an isolated copy for the historical snapshot using the current trusted entry point (`mode=full`, full coverage of historically applicable objects and test requirements), strictly decoding and applying the normal report/exit/required-metric-completeness/threshold contract: missing required metrics/unit mismatch return `metric_missing` etc. (same as ordinary checks), and historical metrics below thresholds return distinguishable `threshold_failed`; findings lacking provable stable identity or control context return `identity_uncertain` and are never guessed into history.
- Candidate entries are aggregated by unified identity (path, object, expression, full control path, `identityVersion`): one entry per identity, `count` is a positive integer equal to `locations` length, `locations` is stably sorted by line/column preserving multiplicity/duplicates, and the first location matches `line`/`column`; old baseline records without `locations` remain readable and are neither fabricated nor rewritten. `entriesDigest`/`newPartitionDigest`/candidate `id` are deterministically recomputed for the new structure.
- Outputs `proposal` (candidate logical ID, target partition, historical commit and object, rule digest, receipt reference `run/check`, input/report/receipt digests, old/new partition digests, and historical entries), `parent`/`parentDigest` (read-only loaded formal baseline revision and raw digest; null if no formal baseline), and `changes` (per-path add/delete/modify differences between historical object and current workspace, including modes/digests or unsafe reasons on both sides). The candidate logical `id` contains no receipt path/digest; evidence binding is distinguished by `receipt`/`receiptDigest`.
- Candidates are written only to the protected private state directory: the first original candidate for a logical ID is saved at `proposals/<project>/<id>.json`; when the original receipt expires or its run is individually revoked while authorization remains valid, newly collected evidence binding is saved as `proposals/<project>/<id>--<receiptDigest>.json` without overwriting the old original; valid repeated generation still reuses an equivalent receipt idempotently. Before writing a candidate, current protected formal source (`BaselinePath`), parent raw digest, producer mapping, configuration/workspace, and evidence are rechecked for drift; in-flight source/parent changes return `baseline_changed`; no-parent starting points also recheck the source. Candidates do not affect ordinary `check`, and the formal baseline path remains read-only and unchanged before/after.
- Candidate failures (exit 2) retain all existing fields and reason codes and add a top-level `problems` array: each item is `{code,module,check,path,next}` with unknown fields null, never fabricated; `path` is only a sanitized project-relative declared path and never echoes absolute temp paths, tool output, environment, or secrets; `next` gives an actionable remediation direction for the reason, shown in both JSON and terminal output; metric problems use actual metric names from real diagnostics (for example only `z_missing` missing points to `z_missing`; multiple missing/unit errors/low thresholds list actual names in deterministic order), never guessing from the first configured name; a single metric produces a threshold diagnostic only when units and values are comparable (a low value with wrong unit reports only unit mismatch, while other same-unit metrics in the same batch still independently evaluate thresholds).

### executionFiles protected execution manifest

`trust.json`'s `projects.<project>.checks.<id>` may declare `executionFiles` (an object mapping cleaned absolute paths or project-relative slash paths to SHA-256 of full file bytes as 64 lowercase hex digits):

```json
{
  "argv": ["/usr/bin/python3", "tools/check.py", "--config", "tools/check.json"],
  "tool": "check@1",
  "adapter": "json@1",
  "ruleDigest": "<64-lowercase-hex rule definition digest>",
  "executionFiles": {
    "/usr/bin/python3": "<64-lowercase-hex SHA-256>",
    "tools/check.py": "<64-lowercase-hex SHA-256>",
    "tools/check.json": "<64-lowercase-hex SHA-256>"
  }
}
```

- Strict parsing: rejects invalid/duplicate JSON keys, empty/unnormalized/escaping/backslash/control-character path keys, non-64-lowercase-hex digests, and normalized conflicts between a project-relative path and an equivalent absolute path under the root; different files with identical contents may share a digest.
- Coverage and proof: the manifest must cover the resolved executable/argv[0] (including absolute path resolved through PATH), interpreter scripts, executable configuration, and actual dependency files, and all path operands pointing to files/directories in argv (including `--flag=value` embedded paths); it cannot guess from argv[0], extension, or file existence alone. `scope` only treats historical analysis objects as pure data input; directories, implicit loads, embedded parameter paths, or unknown roles are not auto-exempted and are rejected if they cannot be constrained. Relative entry points, scripts, and configuration dependencies must be proven in both the current workspace and the historical tree (manifest files missing historically may only be injected into the independent execution area with verified current bytes, without writing back or changing the historical snapshot, input digest, or diff; same-name historical content that differs is rejected directly).
- Execution area and other inputs: the propose isolated copy contains only check scope objects, declared `inputs`/`source` historical data, and manifest-verified execution files; manifest relative files are overlaid with verified current bytes into the independent execution copy, and other historical files do not automatically appear in the execution context.
- Support boundaries (avoiding over-defense): the manifest only needs to declare the actual program entry, explicit scripts, executable configuration, and known execution dependencies; it need not enumerate system libraries, runtime transitive dependencies, or infer arbitrary command syntax. Currently recognizes obvious path operands (absolute paths, relative paths containing `/`, `.`/`..`/`./`/`../` prefixes, simple `--flag=value` embedded paths) as well as existing/declared root-level slashless ordinary filenames (such as an interpreter's explicit script, validated as a relative path even if it matches scope/inputs/source and cannot bypass the manifest); other complex/short-option-attached embedded paths, directory operands, implicit loads, and unknown roles are rejected as unsupported with a prompt to complete the manifest; no general shell parsing or sandbox is provided.
- Migration example: existing `trust.json` checks with only `argv/ruleDigest` need the maintainer to fill in `executionFiles` digests for each actual execution path outside the workspace before `baseline propose` can run; `xmochi check` continues to work without this field, but once a check declares it, its evidence input digest includes the manifest version (sorted by name, merging `xmochi.executionFiles:<path>` → `<digest>` into the `dependencies` `dependencyDigest` encoding), and old unbound or old-version receipts are not reused by propose.

### Protected state and configuration

Local state defaults to `xmochi/` under the system user configuration directory (cache under the user cache directory). Directories and files must be outside the workspace, non-symlink, and not group/other writable. The MVP uses these files:

- `trust.json`: trusted policy. Structure is shown in the example below; includes the absolute project root, `profile`, optional `producer` and read-only `baselinePath`, optional maintainer endorsement `historyCommits` (full commit OID array, used only by `baseline propose` to verify historical starting points; `check` does not depend on it), and per-check bindings `argv`, `tool`, `adapter`, `ruleDigest`, `executionFiles` (required execution manifest for propose), `environment`, `dependencies`, etc. Configuration `argv` must exactly match trusted `argv`; trusted policy can only tighten, never weaken.
- `registry/<project>/<producer>.json`: producer registration with fields `schema/project/producer/generation/enabled/checks/profile/maxAgeSeconds/revokedRuns`.
- `sealed/<project>/<producer>/<run>/<check>/`: sealed receipt directory; files are read-only and directories are not writable.
- `plans/<project>/<run>.json`: recheck plan and integrity digest, private permissions; shared-worktree runs carry a worktree scope marker for recheck isolation.
- `sonar/auto/<project>.json`: explicit automatic-upload authorization and narrow equivalence mappings, binding project trusted root, service/target key, binding/trust revisions, Scanner path/content digest, authorization revision, and per-check mappings, private permissions.
- `repos/<project>.json`: explicit repository-level sharing authorization binding project, original trusted root, Git common-directory real identity, and revocation revision, private permissions.
- `proposals/<project>/<id>.json` (and evidence-binding versions `<id>--<receiptDigest>.json`): historical baseline candidates for review only, private permissions, never active as a formal baseline.
- `xmochi/update-check.json` under the user cache directory: 24-hour query cache for automatic update notifications; stores only a timestamp and latest version, never project data.

Trusted example (`trust.json`; `executionFiles` is required for `baseline propose`, not for ordinary `check`):

```json
{
  "schema": 1,
  "projects": {
    "shop": {
      "root": "/abs/path/to/shop",
      "producer": "approved-local-runner",
      "profile": "shop-refund-v1",
      "identityVersion": "1",
      "historyCommits": ["<full commit object ID verified to predate this change>"],
      "checks": {
        "refund": {
          "argv": ["tools/refund-check", "--json"],
          "tool": "refund-check@1",
          "adapter": "json@1",
          "ruleDigest": "<64-lowercase-hex rule definition digest>",
          "executionFiles": {
            "tools/refund-check": "<64-lowercase-hex SHA-256>"
          },
          "environment": {"JDK": "17.0.18"},
          "dependencies": {}
        }
      }
    }
  }
}
```

Project configuration `.xmochi/project.json` fields: `schema`, `project`, `target`, `modules` (`id/root/dependsOn`; `dependsOn: null` means unknown dependencies), `checks` (`id/module/analysis/rule/version/source/required/scope/requires/argv/inputs/report/tests/findingExits/severity/timeoutSeconds`, plus optional `metrics`, `attachments`, `projectMetric`, `remoteRequired`), and an optional public `sonar` block (only public `service` and `key` fields; credential/token/unknown fields are strictly rejected). Ordinary checks require non-empty `scope`; an independent Sonar project overall-metric item declaring `projectMetric: true` must use empty `scope: []`, with no rule source file, `inputs`, `requires`, tests, attachments, or finding exit codes, and exactly one required metric with a threshold. That marker only defines the "current Sonar project gate overall single metric" item, claims no file coverage, and never authorizes upload by itself (explicit automatic authorization and per-check mapping are still required). Checks run as declared by the project; tools run from the snapshot root and write `json-v1` reports to stdout.

Read-only baseline file (`baselinePath`, supplied by an external protected path; the CLI never writes it) example:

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

`controlPath` null or missing means branch evidence is missing; the string `unconditional` normalizes to unconditional `[]` only when `syntaxVerified: true`. Entries may include an optional `locations` array listing all original locations for the identity in line/column order (length matches `count`, first location matches `line`/`column`); old baselines without this field still read under the old rules and are neither fabricated nor rewritten. Ordinary `check` reports fixed entries one-by-one using `locations` (preserving duplicate locations in order) for new-format entries, while legacy entries still repeat the old `line`/`column`.

### sonar (registration, automatic authorization, equivalence dedup, offline status, and explicit remote scan)

- `sonar trust ID ORIGIN` registers/updates local trust in an HTTPS service (rejects embedded credentials and same-name address changes); `revoke ID` increments trust revision and revokes; `bind ID KEY` / `unbind` manage the current project's unique binding and reject cross-project reuse of the same service and target key.
- `sonar list` lists registered services; `sonar status` computes the fixed eight-field `remote` status from binding, trust revision, and optional read-only fact files `sonar/facts/{ops,cred}/<project>/<service>/<key>/status.json`. Registration, binding, and offline status commands themselves never connect to services, read credentials, probe, scan, or upload.
- Status priority and `remote.reasons` ordering are fixed as: `ambiguous` → `untrusted` → `changed` → `unbound` → `unverified` → fact conflict/unavailable/credential failure/no valid facts; timestamps are UTC without trailing fractional zeros.
- **Tool selection and automatic authorization**: `sonar authorize ABS` writes the protected record `sonar/auto/<project>.json`, binding the project's original trusted root, service and target key, binding/trust revisions, the Scanner's resolved absolute path and full content SHA-256, and an authorization revision. Its output shows the actual project, service, key, Scanner, and the meaning that ordinary `check`/`--recheck` will upload once. Ordinary `check` and `--recheck` share one automatic decision: only when this explicit, protected local authorization is currently valid (record, binding/trust revisions, Scanner path/content, local trust policy, and shared-worktree scope all match) does the run perform one upload. With no authorization, only a legacy binding, only repository config/declarations or environment variables, or any target/project/service/Scanner/trust mismatch, there are zero credential reads (including credential-reference digests), zero Scanner probes (including `--version`), and zero remote requests/uploads; local checks, exit codes, and receipts remain unchanged. A run uploads at most once even when automatic and explicit `--remote-scan` conditions both hold. `sonar unauthorize` bumps the revision, clears mappings, and immediately disables automatic upload; automatic runs fold the authorization digest into the logical-input dependency binding, so old automatic receipts cannot be reused under a new current input after revocation/re-authorization, while the explicit `--remote-scan` entry remains available.
- **Explicit-entry compatibility and remote-required**: `check --remote-scan --scanner ABS [--remote-timeout DURATION]` keeps its parameters and `remoteRun` contract. An unbound project stays local even with `--remote-scan` and never selects a default remote; a check marked `remoteRequired` still exits 2 while preserving local items when no qualifying remote result exists. Offline `remote.state=selected` is not evidence of a current scan or per-item proof and never bypasses the `remote_required` aggregate block.
- **Narrow Sonar-first equivalence dedup**: `sonar map CHECK SONAR_METRIC_KEY UNIT` / `sonar unmap CHECK` explicitly selects a per-check mapping inside the enabled automatic-authorization record, binding check identity, full effective semantic digest, local metric name, Sonar metric key, unit, threshold precision, `scope=project`, and the authorization revision. Mapping accepts only an explicitly declared independent "Sonar project gate overall single metric" item: the configured check must set `projectMetric: true` with empty `scope: []` (never declaring file scope), no rule source file, inputs, requires, tests, attachments, or finding exit codes, and exactly one required metric carrying a threshold. That item's definition is the Sonar project's overall gate metric itself and never claims local file coverage. Runtime requires full project execution (`actual=full`, no incremental/historical baseline) and the unique non-ignored condition for this same CE→`analysisId`, matching `metricKey`, `comparator` (local `gte` ↔ `LT`, `lte` ↔ `GT`), `errorThreshold`, exact-decimal `actualValue` comparison result, condition status, and gate status. On a match the item has `source="sonar"`, `metrics[].source="sonar:<metricKey>"`, `expected=[]`, and `covered=[]` (never copying expected into covered or fabricating file coverage), the local tool is invoked zero times, and no local receipt is produced; on any mismatch, missing/ignored/duplicate/ambiguous condition, unmapped/changed mapping, changed authorization, or incomparable value, the conservative path executes locally or legitimately reuses a prior receipt. Ordinary checks that need file coverage, a specific denominator, or independent file-scope proof (without `projectMetric`, with non-empty scope, or any file-analysis declaration) always execute locally or reuse legally, even when the overall project gate condition matches; when server-side analyzed scope/exclusions are unproven the client manifest is never treated as coverage proof. `new_*`, incremental/historical baselines, findings, mixed/multi-metric or custom analyses, artifact producers and items depending on their artifacts are never substituted. A real gate `ERROR` stays violation/1 even if all local checks are green, and missing required evidence stays exit 2. Official Sonar APIs do not provide complete per-rule semantic, file-scope, and baseline equivalence evidence for arbitrary custom rules, so this version does not generalize dedup.
- **Same-snapshot coverage/artifact handoff**: local build/test/coverage items declaring the relevant attachment kind execute or legitimately reuse before the scan; their validated bytes for this run are written into the sibling directory `coverage-handoff/` under the same private run scratch (outside both the source tree and the Scanner working directory, so Scanner working-directory cleanup cannot delete/misparse them, and removed with the run scratch). Only the materialized input manifest re-verified for this snapshot and this handoff digest are bound; stale workspace files or previous residuals are never used. If the producing item is invalidated or re-executed after the scan and the manifest changes, remote evidence and dedup results are rejected. Explicit attachment kinds dispatch to official properties: generic XML (`coverage` / `coverage-generic` / `coverage-generic-xml` / `coverage-xml`) → `-Dsonar.coverageReportPaths=`; JaCoCo XML (`coverage-jacoco` / `coverage-jacoco-xml` / `jacoco` / `jacoco-xml`) → `-Dsonar.coverage.jacoco.xmlReportPaths=`; JS/TS LCOV (`coverage-lcov` / `lcov` / `coverage-javascript-lcov` / `javascript-lcov` / `coverage-js-lcov` / `js-lcov`) → `-Dsonar.javascript.lcov.reportPaths=` (multiple files of one format joined with commas). Any other coverage/jacoco/lcov-like unknown kind must explicitly fail with `unsupported_coverage_format` and block this upload (zero Scanner/zero remote requests); it is never silently passed as generic XML.
- `check --remote-scan --scanner ABS [--remote-timeout DURATION]` remains the explicit upload entry; it does not reuse a revoked automatic authorization, and automatic authorization never replaces explicit parameters. An unbound project never selects a default remote.
- **Credentials and permissions**: only the record at the protected local path `sonar/credentials/<project>/<service>/<key>.json` (owner-only read/write on POSIX; Windows additionally applies a dedicated ACL read check rejecting any untrusted principal granted read through read-only, inherited, or other ACEs, and conservatively rejecting callback-allow, compound/object variants, and unknown or unparseable potential-grant ACEs with `ErrUnsafeACL`, while ordinary protected paths keep the existing write-only restriction; strictly parsed JSON rejecting unknown/duplicate fields and symlinks) whose project, service, and target key exactly match the authoritative binding is resolved. Fields are `schema:1`, `project`, `service`, `key`, `identity`, `scopes`, and `token`. `scopes` must include both `scan` (upload and execute analysis; SonarQube project Execute Analysis permission) and `gate` (read tasks and quality gate; project Browse permission); `identity` must match the submitter login returned by SonarQube. Missing, invalid, wrong-project, or insufficient-scope records fail immediately and boundedly: stdin is never read, no browser is opened, and environment variables or adjacent identities are never probed or borrowed. The token never appears in argv, URLs, terminal/JSON output, diagnostics, ordinary logs, plans/receipts/caches, or local check child environments; it is passed only via `SONAR_TOKEN` in the isolated Scanner child environment, while version checks and local check children carry no credentials.
- **First-version identity and permissions**: supports **non-admin, project-limited SonarQube user tokens**; the token only needs `Browse` and `Execute Analysis` on the target project (`gate` reading tasks and quality gate needs Browse; `scan` uploading analysis needs Execute Analysis), with no system-administrator permission required. `.scopes` declares the locally required permission scope and does not replace server-side grants. Local synthetic validation covers permission scopes, 403 mapping, and no fallback identity; the real end-to-end chain with a non-admin, project-scoped user token has been validated by the formal HTTPS integration described below.
- **Project Analysis Token limitation**: a Project Analysis Token alone may be unable to complete project preflight (`/api/components/show` may return 403); the first version does not bypass 403, switch identities automatically, or fall back to lower-permission probing. 403 remains a bounded failure with an actionable hint to use a project-limited user token holding Browse + Execute Analysis on the target project.
- **Authorization and post-wait revalidation**: before any remote request, the existing local trusted policy is reused to approve the workspace root and project command authorization; authorization failure (for example an unauthorized root reusing a project ID, or missing/invalid policy) fails boundedly with existing semantics such as `untrusted_command` before reading credentials, starting the Scanner, or making network requests. Once local authorization fails it short-circuits every later path: no credential read (including credential-reference digest reads), no Scanner launch, and no network request. After remote task/gate waiting, before sealing, and again before the final decision, the run revalidates this input snapshot and its fixed references, local authorization, Sonar binding/trust, authorization/mapping, and credential reference (comparing only an in-memory safe digest, never writing the token). Every final invalidation branch routes through one unified failure path that clears related `source="sonar"` items together with their metrics/reuse evidence and the old gate while preserving real local executed/reused results, yielding `incomplete`/exit 2, publishing no staged receipts, never resubmitting, and never treating the old remote pass as current; this covers credential rotation during sealing after gate/dedup, final remote-fact blocks, rebind, revocation, authorization/mapping changes, and drift.
- **Per-mode input and fixed references**: `full` fixes the workspace snapshot plus, in Git repositories, the HEAD commit and index state; `staged` fixes the index-object snapshot, index state, and HEAD (empty tree for unborn branches) and ignores unstaged worktree changes; `base` fixes the workspace snapshot, the resolved baseArg value and fixed base commit, HEAD, and index state; `incremental` fixes the workspace snapshot, HEAD, target-reference resolution value/unresolvable state, merge base, and index state (even when degraded to `actual=full`, target resolution state is retained so an initially unresolvable target becoming resolvable, a resolvable target becoming unresolvable, or a value change reports drift); `recheck` retains the original plan scope (original baseArg text and fixed base) for range calculation while fixing the current HEAD/target/baseArg resolution/index state at the start of that run as its drift baseline (HEAD movement before a staged recheck starts does not false-drift; further changes during the run report `input_changed`); reuse follows the same rules. Besides path/content changes, movement of HEAD/target/baseArg references or index state (even with identical file lists and contents) and new untracked files are reported as `input_changed`; existing semantics discard affected conclusions and never carry old gates or valid receipts forward.
- **Staged sealing, final recheck, and atomic publication**: receipts are first fully written and verified in the non-discoverable private `state/receipt-staging/` area, followed by the final recheck of input/references, local authorization, Sonar binding/trust, and credential reference. Only after all checks pass is the staged directory atomically renamed into the existing discoverable/reusable location under `state/sealed/`; if recheck fails or staging cleanup fails, nothing is published and any residual remains only in the non-discoverable staging area, invisible and inadmissible to `ScanSealedCandidates`, `LocateCandidate`, and later runs. Staging cleanup rejects symlink/reparse components without chmodding link targets, and cleanup failure never relies on successful deletion to stay invisible.
- **Final post-seal recheck and pre-launch synchronous confirmation**: after snapshot materialization and immediately before actually launching the Scanner process, the client synchronously confirms local authorization, binding/trust, and credential reference; on failure the Scanner is not started and credentials are not placed in any child environment. After staging completion and before atomic publication/final decision, the same input/reference, local authorization, Sonar binding/trust, and credential-reference checks run again; any change invalidates affected local items under existing semantics, publishes no staged receipt, clears the old gate, and exits 2 so an unverified result is never treated as currently valid.
- **Scan and readback**: `--scanner` must be an absolute path to the official SonarScanner CLI; its version is checked with `--version` before scanning. Every run uses an isolated snapshot copy and a fresh working directory and never adopts preexisting or stale `report-task.txt` files; after materialization and before launch it synchronously rechecks authorization, binding/trust, and credential reference and does not launch on failure. The flow is fixed: an unauthenticated connection/route probe first (never following 301/302/303/307/308, never rewriting paths, never following login), then credential-authenticated verification of the project key on the fixed HTTPS origin including port and path prefix; the Scanner is then started with the fixed project key, and only the new run's `projectKey`, `serverUrl`, and `ceTaskId` are accepted; `/api/ce/task?id=...` is polled only for that `ceTaskId` and requires matching task ID, project key, and submitter plus `SUCCESS` with an `analysisId`; finally only that `analysisId` is queried at `/api/qualitygates/project_status?analysisId=...`. Falling back to `latest` or querying the gate by `projectKey` alone is forbidden. Waiting/failed/canceled/timed-out tasks, mismatched ownership, missing `analysisId`, and unknown gate statuses block with exit 2; a real gate `ERROR` remains a failure with exit 1.
- **In-flight changes and blocks**: if binding or trust revisions change during scanning, polling, or readback, the old task's client activity is canceled immediately (the current Scanner process group is terminated and requests are canceled), subsequent sends stop, the original target and revisions are retained with `changed`/`untrusted`, and the work is never redirected to the new target. Portal/routing authentication blocks (302/308, 401 prompting Feishu login, 200 login HTML, etc.) emit fixed reason codes and an actionable `next`, stop the remote action with no submission receipt, never follow redirects, never forward credentials to a portal, never guess alternate paths, and never launch a browser.
- **Output**: both automatic and explicit scan results use the `remoteRun` object on `check` (`state`, `gate`, `reasons`, `next`, `scannerVersion`) separate from the fixed eight-field `remote` object. It contains fixed status enums and safe reason codes only, never server diagnostics, identities, tokens, secret references, or internal paths. Terminal and JSON views are generated from the same result, and exit codes remain 0/1/2. Deduped items use `source="sonar"` and `metrics[].source="sonar:<metricKey>"` to identify same-analysis evidence; failures, revocation, or drift never carry old gates or old automatic receipts forward.
- Isolated real scanning has been verified with Community Build 26.12.0.136340 and official Scanner CLI 4.8.1.3023 (using system Java 25 for the 26.12 Java 21+ requirement, disabling the legacy bundled JRE 11), where `check --remote-scan` drove two new task → analysis → quality-gate chains (violating sample `ERROR` → clean sample `OK`) inside an isolated container/network and loopback TLS proxy. In addition, a real end-to-end integration was performed with a standalone SonarQube Community Build deployment over formal HTTPS, the official Scanner CLI, and a non-admin, project-scoped user token against a synthetic sample via one explicit remote scan: the same CE task → `analysisId` → quality gate readback returned `OK`, the CLI returned `pass` with exit code `0`, and the product's default remote timeout remained unchanged at 15 minutes. No live 26.12 portal/SSO entry was contacted.

### repo (same-repository multi-worktree configuration and authorization)

- A project is `init`ed once; `.xmochi/project.json` is shared through Git. The optional public `"sonar": {"service": "s1", "key": "a"}` block carries only public service/target selection, rejects credential/token/identity fields, never authorizes remote actions by itself, and cannot override the authoritative binding.
- `repo authorize` explicitly grants repository-level sharing for a Git repository whose configuration exists for this project. It writes protected `repos/<project>.json`, binding the project, original trusted root (`trust.json` root), the Git common directory's canonical real path and directory real identity (device+inode on Linux/macOS), and an authorization revision. Both the current root and trusted root must be Git-registered worktrees of the same repository, verified through Git's own top-level and bidirectional `.git`/`worktrees/<name>/gitdir`/`commondir` registration. After authorization, every registered worktree containing the same project configuration can directly run `check`, reusing local credential identity, Scanner, binding, trusted project execution boundary, and automatic-upload authorization without per-directory `init`; a worktree registered by a later `git worktree add` also works.
- Independent clones (different common-directory identity), copied plain/non-Git directories with config, forged `.git` pointers, and old single-root `trust.json` entries without `repo authorize` do not inherit: they fail with `untrusted_command` and neither execute local tools nor read credentials, probe the Scanner, or contact/upload to the remote. A worktree whose public `sonar` target disagrees with the authoritative binding, whose command/rule digest changed, or whose trust policy no longer matches also does not inherit. Shared scope does not extend to `baseline propose`, formal baseline writes, or remote history writes.
- Each worktree uses its own workspace snapshot, staged index, execution artifacts, and receipts: shared-mode logical inputs include a worktree scope digest, so receipts are never discovered/reused across worktrees; plans persist the worktree scope marker, cross-worktree `--recheck` of a run returns `invalid_plan`, and same-worktree recheck re-evidences under current authorization and snapshot.
- The `repo authorize` revision is the single authority for repository sharing: whenever a repository authorization record exists (including for the original trusted root), automatic upload authorization must bind and verify the current real repository identity and that non-reused revision, with reads under the state lock; legacy-format automatic authorization records (zero `repoAuthRevision` or missing `repoCommonDir`/`repoIdentity`) have no repository binding and are invalid as soon as any repository authorization record exists, so they are neither promoted/inherited when repository sharing is granted nor revived for any root (including the original primary root) by `repo authorize` after `repo revoke` (even if secondary cleanup failed); only an explicit new `sonar authorize` restores automatic upload; legal single-root scenarios without a repository authorization record retain the original single-root scope and explicit-entry semantics without widening. Re-running `repo authorize` bumps the revision and invalidates older automatic authorization consistently on primary and sibling roots. `repo revoke` atomically writes the authoritative repository revocation/revision bump first, then cleans the automatic authorization record (clearing mappings and bumping revisions); a secondary cleanup/read failure returns a non-success result with accurate `authorityRevoked`/`autoRevoked`/cleanup error while the disabled authority already blocks every root from old automatic upload; an authoritative write failure attempts to disable the secondary automatic record as best effort and reports the failure rather than claiming success. The original trusted root's local single-root trust remains governed by `trust.json` and can still use explicit `check --remote-scan` when locally authorized. `repo status` reports repository authorization, current worktree Git identity/validity, and automatic authorization state.

## Known limitations and unimplemented items

- **The first GitHub Release has not been published yet**: online one-click installation and update sources are unavailable until the first formal Release publishes prebuilt assets and `checksums.txt`; installers and updates fail clearly and preserve existing installations. This document makes no claim of a published version number or downloadable URL. Real GitHub Releases/API network paths were not executed in this local validation (local loopback/`file://` mock sources were used instead); the GitHub Actions workflows are included in the source and passed local YAML/static checks and equivalent local commands, but have not yet run on GitHub, so first post-push results remain to be verified.
- Platform verification scope: macOS arm64 natively passed build, Go tests, CLI/installer/self-update, and auto-notification verification; Windows x64 natively passed build, Go tests, CLI/installer/self-update, and real interactive-console auto-notification verification; Linux amd64 was cross-built and natively ran CLI, `install.sh`, and `xmochi update` verification on Ubuntu 22.04 x86_64 (the full Go test suite was not run on the Linux host; the CI workflow will run it on the Ubuntu runner); `darwin/amd64`, `linux/arm64`, and `windows/arm64` completed six-target cross-build plus archive/checksum/embedded-version checks only and were not run natively on those architectures. On Windows, a few external interpreter test fixtures requiring real `python3` are skipped when Python is not installed, with a native Windows PowerShell fixture covering the same paths.
- `baseline propose` only produces local candidates for manual review (in the private state directory); formal baseline publication, maintainer approval/recovery protocols are not implemented, and `check` only reads the formal baseline; candidates grant no exemption.
- The SonarQube client supports explicitly authorized and protected-local automatic isolated scanning, task/gate readback, in-flight revocation, and narrow equivalence dedup. Narrow mappings rely on protected local per-item selection plus this analysis's condition/gate evidence; the product does not claim official server-side proof of per-rule semantics, actual analyzed file scope, or historical baseline equivalence for arbitrary rules, and unmapped/unprovable items always execute locally or legitimately reuse receipts; file-covering checks always remain local/reused and narrow-deduped items report no file coverage. Same-snapshot coverage handoff lives in a sibling directory outside the Scanner working directory and dispatches explicit kinds to the three official properties for generic XML, JaCoCo XML, and JS/TS LCOV, with unknown formats explicitly unsupported. Server deployment, portal/SSO login proxying, automatic token issuance, Scanner installation, dedicated CI integration, and `baseline` publishing/recovery facilities remain out of scope. Non-admin project-limited user tokens are a required supported credential type, and a real non-admin token chain (preflight → scan → same-submitter polling → gate readback) has been validated through the formal HTTPS integration described above. For Windows credential read ACLs, independent acceptance verified rejection of regular explicit/inherited read-only ACEs in a native Windows fixture; callback/unclassifiable potential-grant ACEs are conservatively rejected in this version, while the current round covers the decision logic and parser branches only through synthetic principal/mask unit tests plus Windows cross-build/test-binary compilation, and the **full Windows adapter file-read chain and receipt recovery remain unverified**; all earlier unverified boundaries remain.
- The native report adapter currently supports `json-v1`; adapters for external analyzer-native formats are not implemented, and analyzers are never installed automatically. Same-repository worktree sharing covers only Git-registered worktrees whose common-directory real identity matches and for which `repo authorize` was explicitly granted; Windows currently represents repository directory identity by the canonical common-directory path (device+inode on Linux/macOS). Independent clones, copied configuration, and old single-root authorization do not inherit; shared configuration does not widen formal history/baseline writes and never creates remote projects or pushes automatically.
- This version's automatic authorization, narrow equivalence dedup, same-snapshot coverage handoff, and same-repository worktree sharing were validated with native macOS synthetic fixtures, a Linux-container synthetic CLI/loopback fake service, Windows/Linux cross-builds, and an isolated Linux-container official SonarQube Community Build 26.12.0.136340 + official Scanner CLI 8.5.0.16571 run (`network=none`, loopback only, synthetic project/identity): the candidate CLI's automatic scan handed off generic XML `coverage`, the server confirmed `lines_to_cover=2`, `uncovered_lines=1`, `line_coverage=50.0`, and narrow mapping deduped against this analysis's gate condition (zero local metric invocations, `covered=[]`); the same isolated instance also imported JaCoCo XML via the official parameter with the same 2/1/50.0 metrics. JS/TS LCOV parameter dispatch is covered by candidate-CLI/fake-Scanner regression tests; its native JS analyzer was not run because the isolated image lacks Node.js and network installation is forbidden. Native Windows worktree/authorization end-to-end remains unverified.
- Trust policies, producer registrations, and baselines use a local file layout and rely on OS file permissions; Linux/macOS use `O_NOFOLLOW`, directory identity verification, and POSIX permission bits, while Windows uses reparse-point rejection, root-relative handles, directory identity verification, and a protected ACL writable only by the current user plus SYSTEM/Administrators, with a Job Object for child process trees. On Windows, updating a running `xmochi.exe` may leave an `.xmochi-old-*` backup with a `warning` when the old file cannot be deleted yet; delete it after exiting. The MVP does not implement a formal publishing host, lock recovery, or an independent audit chain.
- Automatic update notifications and explicit updates only access public GitHub Release metadata/formal assets; pre-releases are unsupported, no project data is sent, nothing is auto-installed, user shell configuration and system `PATH` are never modified, and privileges are never elevated.
- The test suite requires the Go compiler and Git; a few historical fixtures use optional `python3` and skip when unavailable; the one-click installer scripts are the only user installation entry point, and developers can build directly from source.
