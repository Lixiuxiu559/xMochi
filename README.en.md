# xMochi (墨尺) Local MVP

English | [简体中文](README.md)

`xmochi` is a standalone Go command-line tool that reads project check configuration, executes native tools only through trusted entry points, validates `json-v1` evidence, and classifies historical ownership by rule version and stable identity. This first version implements local offline capabilities only: there is no server component, no analyzer installation, no network probing or upload, and it never writes a formal baseline.

## Installation

> **Online installation is unavailable until the first GitHub Release is published.** The installer scripts are included with the source, but until the first formal Release (non-draft, non-prerelease) with prebuilt assets and `checksums.txt` is published, the scripts clearly report that no Release/asset is available and exit non-zero. They never fall back to untrusted downloads and never modify an existing installation on failure.

### User installation (Go not required)

The only user installation method is the one-click script from the repository root. It downloads the prebuilt artifact matching the current platform/architecture and `checksums.txt` from the **latest formal Release** of `Lixiuxiu559/xMochi` on GitHub Releases, verifies SHA-256, and installs into a user directory without administrator/root privileges:

- macOS / Linux: `./install.sh` (requires `sh`, `curl` or `wget`, `tar`, `sha256sum` or `shasum`, and `mktemp`)
- Windows: `.\install.ps1` (PowerShell 5.1+)

By default it downloads `<asset>` and `checksums.txt` from `https://github.com/Lixiuxiu559/xMochi/releases/latest/download`. Default install locations:

- macOS / Linux: `$HOME/.local/bin/xmochi` (override with `XMOCHI_INSTALL_DIR`)
- Windows: `%LOCALAPPDATA%\Programs\xmochi\bin\xmochi.exe` (override with `XMOCHI_INSTALL_DIR`)

Installer behavior: downloads and verification happen in a temporary staging directory inside the user directory. The target directory is created only after verification, then the new executable is staged in the same target directory and atomically replaces the old one (on Windows the old file is renamed aside and restored on failure). Any download or verification failure leaves the existing installation untouched and exits non-zero. Reinstalling/upgrading is supported. After installation, if the target directory is not in the current `PATH`, the script prints a clear PATH hint; it never edits shell profiles, the system `PATH`, or the Windows registry, and never elevates privileges. The scripts accept no extra arguments.

For isolated local testing or a self-hosted mirror, `XMOCHI_RELEASE_BASE_URL` overrides the download base URL (the default remains the public Releases URL above). This environment variable only changes the base URL; asset naming, SHA-256 verification, and installation behavior stay the same.

### Supported platforms, architectures, and asset naming

The build targets actually supported by the current source are macOS/Linux `amd64` and `arm64` (Linux is cross-build verified only, not runtime tested in this environment; Windows is currently not a buildable target). Unified asset naming:

| Platform (`<os>`) | Architecture (`<arch>`) | Asset file | Status |
| --- | --- | --- | --- |
| macOS (`darwin`) | `arm64` | `xmochi_darwin_arm64.tar.gz` | Built and verified locally on macOS arm64 |
| macOS (`darwin`) | `amd64` | `xmochi_darwin_amd64.tar.gz` | Cross-build verified; not runtime tested on Intel Mac |
| Linux (`linux`) | `arm64` | `xmochi_linux_arm64.tar.gz` | Cross-build verified; not runtime tested on Linux |
| Linux (`linux`) | `amd64` | `xmochi_linux_amd64.tar.gz` | Cross-build verified; not runtime tested on Linux |
| Windows (`windows`) | — | Reserved naming `xmochi_windows_<arch>.zip` | **Not currently supported**: the source uses POSIX process/filesystem APIs and does not build on Windows, so the first Release will not include Windows assets. `install.ps1` provides the Windows installation flow with the same naming/verification rules, but with no Windows asset available it exits with a clear error and leaves existing installations unchanged; it has not been runtime tested on Windows |

Archives contain a single executable named `xmochi` at the archive root (reserved as `xmochi.exe` for Windows). Each line of `checksums.txt` has this format:

```text
<64-hex SHA-256>  <asset filename>
```

(SHA-256 accepts upper/lowercase hex; an optional `*` before the filename is accepted; each file must appear exactly once.) On an unsupported OS/architecture, missing formal Release, missing platform asset, or missing/mismatched checksum, both installers report a clear error, exit non-zero, and leave any existing installation unchanged.

### Building from source (developers)

Requires Go 1.26 or newer (`go.mod` declares `go 1.26`; this candidate was verified with `go1.26.6 darwin/arm64`). The project uses only the Go standard library, has no third-party Go module dependencies, and therefore has no `go.sum`. Run from the repository root:

```sh
go build -o xmochi ./cmd/xmochi
go vet ./...
go test ./...
```

The version can be injected with Go ldflags as a semantic version (the default development build version is `dev`):

```sh
go build -ldflags "-X github.com/Lixiuxiu559/xMochi/internal/core.Version=v1.2.3" -o xmochi ./cmd/xmochi
./xmochi version
# output: xmochi v1.2.3
```

`dev` and other non-semantic versions are development/incomparable versions: `xmochi version` reports `dev` as-is, automatic update checks are disabled, and explicit `xmochi update` fails clearly with `incomparable_version` without replacing the current executable. Developer tests also require Git, the Go compiler (tests build synthetic fixture tools), a POSIX `/bin/sh`, and `python3` (external interpreter/process fixtures). All tests use temporary directories and synthetic Git repositories under `t.TempDir()` with local Git configuration; they do not access the external internet (update/script tests use only local loopback mock sources) and do not depend on the workspace repository or the user's global Git config. Tests have currently been run and verified only on macOS arm64.

## Commands

```sh
xmochi [--json] init [--preview | --apply DIGEST] [--project ID]
xmochi [--json] check [--full | --staged | --base REV | --recheck RUN] [--reuse PATH]...
xmochi [--json] baseline propose --history REV --check ID
xmochi [--json] sonar list|status|trust ID ORIGIN|revoke ID|bind ID KEY|unbind
xmochi [--json] update
xmochi [--json] version
xmochi help | --help | -h
```

All commands except `help` support `--json`. In JSON mode stdout contains exactly one JSON object, and exit codes are `0` (pass/completed/successful update or no update needed), `1` (violation), and `2` (incomplete, usage, configuration, or update failure). Parse/mutually-exclusive-option failures emit only public fields; a first `--base` resolution failure emits an `invalid_base` scope object; a missing/untrusted `--recheck` plan emits `invalid_plan` without executing checks; if the original base object disappears during recheck, it emits `base_unavailable` while retaining the original six scope fields.

### version and update

- `xmochi version`: prints `xmochi <version>` (default `dev` for development source builds); JSON mode returns `{"schema":1,"command":"version","run":"...","name":"xmochi","version":"<version>"}`.
- Versions are compared as semantic versions (SemVer): an optional `v` prefix, numeric comparison of numeric components, prerelease identifier comparison (prerelease is lower than the corresponding normal release), and build metadata `+...` is ignored. `dev` or any other non-semantic version is not comparable.
- `xmochi update [--json]`: skips the 24-hour cache and actively queries the **latest formal Release** of GitHub `Lixiuxiu559/xMochi` (official latest release metadata; draft/prerelease entries are explicitly rejected), then compares semantic versions with the current version:
  - Current version equals latest formal Release: result `up_to_date`, exit 0, no download.
  - Current version is higher: result `local_newer`, exit 0, no downgrade.
  - Current version is incomparable (such as `dev`): reason `incomparable_version`, exit 2, no network request and no file replacement.
  - Unsupported platform: reason `unsupported_platform`, exit 2, no file replacement.
  - No formal Release (including draft/prerelease or 404): `no_release`; no matching platform asset/checksum: `asset_unavailable`; malformed checksum file: `checksum_invalid`; SHA-256 mismatch: `checksum_mismatch`; download failure: `download_failed`; invalid archive: `invalid_asset`; replacement failure: `replace_failed`. All of these exit 2 and preserve the existing installation.
  - When an update is needed, it downloads `xmochi_<os>_<arch>.tar.gz` and `checksums.txt` from the **resolved fixed version tag only**, verifies SHA-256, extracts the executable, and locates and replaces the **currently running executable path** (the real path after resolving symlinks), never a different copy in another directory. Before replacement it stages and verifies a temp file in the same directory as the target; on Unix it uses an atomic same-directory rename and preserves executable permissions, then re-reads the target to verify SHA-256 and permissions after replacement, rolling back the old binary on failure. The Windows logic renames the old file aside, installs the new file, rolls back on failure, and reports a clear pending-cleanup warning if the old file cannot be deleted while in use (not tested on Windows). It never elevates privileges, never executes remote scripts, and never installs via `curl | sh`.
  - JSON output includes `schema/command/run/status/exit/reasons/currentVersion/latestVersion/result/message`; successful updates also include `asset/installedPath/checksum` (`checksum` is the verified downloaded asset SHA-256), and cleanup warnings include `warning`. `result` is `updated`, `up_to_date`, `local_newer`, or `failed`.

### Automatic update notification

Enabled by default only in ordinary interactive terminals, with the following boundaries:

- Queries at most once every **24 hours**; the timestamp and latest version are cached at `os.UserCacheDir()/xmochi/update-check.json` (mode `0600`; stores only `checkedAt` and optional `latestVersion`, never project or business data).
- Uses a short timeout (2 seconds) and runs best-effort after the command; any query, cache read/write, or display failure is **silently ignored** and never changes the command's exit code or stdout.
- Only when the latest formal Release semantic version is **greater than** the current version does it print a one-line reminder to **stderr** pointing to `xmochi update`; it never installs automatically.
- Automatic queries are **disabled** when: in a CI environment (non-empty `CI`, `GITHUB_ACTIONS`, `GITLAB_CI`, `TRAVIS`, `CIRCLECI`, `BUILDKITE`, `JENKINS_URL`, `TEAMCITY_VERSION`, `TF_BUILD`, `APPVEYOR`, `CODEBUILD_BUILD_ID`, etc.), on a non-interactive terminal (both stdout and stderr are not interactive terminals, including pipes, redirected files, or `/dev/null`), when `--json` appears anywhere, for development/non-semantic versions, when `XMOCHI_NO_UPDATE_CHECK=1`, and on `update`, `help`/`--help`/`-h`, unknown commands, and similar paths.
- Queries only access the public Release metadata endpoint and carry no project path, configuration, token, or other project/business data. Tests/isolated environments may override the endpoints with `XMOCHI_UPDATE_API_URL` (release metadata JSON URL) and `XMOCHI_RELEASE_DOWNLOAD_BASE_URL` (fixed-tag asset download base, default `https://github.com/Lixiuxiu559/xMochi/releases/download`); defaults remain the public GitHub URLs.

### init

- `init` is read-only preview by default; `--apply DIGEST` writes `.xmochi/project.json` only after verifying the plan digest; `--preview` and `--apply` are mutually exclusive. If required gaps remain after applying the plan (for example, missing executable entry points), the configuration is written as planned but the result is `incomplete`, exit code 2, with gaps reported in `gaps`.
- First-time setup requires `--project ID` to confirm the project identity; preview/cancel/digest mismatch/identity conflict never write project files. Repeated previews have a stable digest, and applying identical content neither rewrites the file nor changes its mtime.
- Initialization fills only non-conflicting gaps and preserves existing entry points, manual configuration, custom scopes, and stricter thresholds; checks with missing entry points are stored as `argv: null` / `report: null` in configuration and gaps, and later checks block with `missing_entry`.
- Initialization never executes project scripts, never writes a formal baseline, and never marks generated configuration as "verified".

### check

- Default mode takes the unique common ancestor of the configured `target` and `HEAD`, computing net changes and conservative impact across four layers: committed/staged/unstaged/untracked. New repos, missing targets, insufficient shallow history, or multiple merge-base candidates automatically fall back to `full` and report why in `scope.reason`. `--base REV` accepts only one commit; `--staged` reads only Git index objects.
- Every check copies the input snapshot into a private cache directory to execute; it never runs in place and never copies the repository `.git` into the copy. Native commands run in isolated process groups with limits on timeout, stdout/stderr, and JSON depth; timeout, cancellation, output overflow, leaked descendants, or unconfirmed cleanup are treated as incomplete.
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
- `plans/<project>/<run>.json`: recheck plan and integrity digest, private permissions.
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

Project configuration `.xmochi/project.json` fields: `schema`, `project`, `target`, `modules` (`id/root/dependsOn`; `dependsOn: null` means unknown dependencies), `checks` (`id/module/analysis/rule/version/source/required/scope/requires/argv/inputs/report/tests/findingExits/severity/timeoutSeconds`, plus optional `metrics`, `attachments`). Checks run as declared by the project; tools run from the snapshot root and write `json-v1` reports to stdout.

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

### sonar (offline status)

- `sonar trust ID ORIGIN` registers/updates local trust in an HTTPS service (rejects embedded credentials and same-name address changes); `revoke ID` increments trust revision and revokes; `bind ID KEY` / `unbind` manage the current project's unique binding and reject cross-project reuse of the same service and target key.
- `sonar list` lists registered services; `sonar status` computes the fixed eight-field `remote` status from binding, trust revision, and optional read-only fact files `sonar/facts/{ops,cred}/<project>/<service>/<key>/status.json`. This first version never connects to services, reads tokens, probes, scans, or uploads.
- Status priority and `remote.reasons` ordering are fixed as: `ambiguous` → `untrusted` → `changed` → `unbound` → `unverified` → fact conflict/unavailable/credential failure/no valid facts; timestamps are UTC without trailing fractional zeros.

## Known limitations and unimplemented items

- **The first GitHub Release is not published yet**: online one-click installation and the update source are unavailable until the first formal Release publishes prebuilt assets and `checksums.txt`; install/update scripts fail clearly and preserve existing installations. This document does not claim any released version number or working download URL.
- `baseline propose` only generates local candidates for manual review (in the private state directory); formal baseline publishing, maintainer review, or restore protocols are not implemented; `check` reads only the formal baseline and candidates have no exemption effect.
- SonarQube remote scanning/upload, in-flight revocation, CI integration, and `baseline` publish/restore facilities are not implemented; `sonar` provides only local offline registration, binding, and status evaluation.
- The native report adapter currently supports `json-v1` only; adapters for native external analyzer formats are not implemented, and analyzers are never installed automatically.
- Build, tests, and CLI smoke tests have currently been verified only on macOS arm64; Linux amd64/arm64 is cross-build verified only and not runtime tested on a Linux host; Windows cannot currently be built (POSIX process/filesystem API dependencies), and the Windows file-in-use branches of `install.ps1` and `xmochi update` have not been verified on a real Windows machine.
- Trust policy, producer registration, and baseline use local file layout and rely on OS file permissions; the MVP does not implement a formal publishing host, lock recovery, independent audit chain, or Windows/Linux runtime verification.
- Automatic update notification and explicit update access only public GitHub Release metadata/formal assets; prereleases are unsupported; no project data is sent, nothing is installed automatically, user shell profiles/system `PATH` are never modified, and privileges are never elevated.
