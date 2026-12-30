# xMochi (墨尺)

[简体中文](README.md) | English | [Usage guide](docs/usage.en.md)

xMochi is a local-first Go command-line tool: it reads the check configuration in a project, runs existing tools only through trusted entries recorded in a protected local policy, verifies `json-v1` reports and receipts, and classifies findings as new, existing, or fixed using rule versions and stable identities. It does not install analyzers, does not write a formal baseline, and is not a server or platform; the native report adapter currently supports only `json-v1`, and Sonar integration is optional and explicit. Published formal releases are `v0.1.0`, `v0.1.1`, `v0.2.0`, and `v0.3.0` (latest `v0.3.0`); see [Releases](https://github.com/Lixiuxiu559/xMochi/releases).

## First use: two paths

### Path A: your project already has maintainer-approved local trust

If a maintainer has already written `.xmochi/project.json` for the project and configured a protected `trust.json` plus producer registration outside the workspace, you normally do not need to edit configuration or redo setup:

1. Run the official installer below and confirm `xmochi version`.
2. From the project root, run `xmochi check --full` (or plain `xmochi check` for the default incremental range).
3. Decide whether a check really ran by inspecting `items[].source` and `items[].childExit` in the JSON, not just the overall `status`/exit code (see "How to verify check results" below).
4. If the command returns `untrusted_command`, `untrusted_receipt`, `missing_entry`, or similar, follow "Common error recovery and upgrades" to inspect the protected local state. Do not loosen permissions, fabricate trust, or copy the demo configuration.

### Path B: you are a maintainer onboarding a project for the first time

Before onboarding, review the actual `argv` that will run, the scripts/tools, the rule source and `ruleDigest`, and the project root boundary. Do not blindly grant trust in `trust.json` or copy the synthetic demo on this page into a real project.

1. Prepare a check tool and rule source that genuinely cover the project scope and emit `json-v1`, and decide the trusted entry `argv`.
2. From the project root, run `xmochi init --project <id>` to preview (read-only; `--preview` is also accepted). After checking `planDigest`, run `xmochi init --apply <digest> --project <id>` to write or normalize `.xmochi/project.json`.
3. `init` only discovers a skeleton and templates: a preview can return `status: "pass"`/exit 0 while still containing `gaps[].action: "missing_entry"` (a required entry is missing), which does not mean the project is ready to check. If required gaps remain after apply, the result is `status: "incomplete"`/exit 2 even when `applied: true` wrote the file. A digest mismatch returns `plan_mismatch`/exit 2 and writes no file.
4. Outside the project root, create the protected local `trust.json` and `registry/<project>/<producer>.json` (fields and permissions are in [docs/usage.en.md](docs/usage.en.md)). Complete `argv`/`report`/rule digest, then preview, apply, and check again.
5. To see one complete runnable flow first, run the "Isolated example scripts" below. It is a synthetic temporary demo and never touches existing state.

## Installation

The only official user installation entry is the one-click script at the repository root (no package-manager or direct-binary installation route is provided). Review the script before running it; do not use `curl | sh` or execute unreviewed remote scripts. The installer is published at fixed tag `v0.3.0`.

### Option 1: clone the repository

macOS / Linux (POSIX sh; requires `sh`, `awk`, `mktemp`, `tar`, `curl` or `wget`, and `sha256sum` or `shasum`):

```sh
git clone https://github.com/Lixiuxiu559/xMochi.git
cd xMochi
./install.sh
```

Windows (PowerShell 5.1+; no extra tools required):

```powershell
git clone https://github.com/Lixiuxiu559/xMochi.git
Set-Location xMochi
.\install.ps1
```

### Option 2: no checkout (single-file download into an empty directory)

macOS / Linux:

```sh
mkdir xmochi-install && cd xmochi-install
curl -fsSLo install.sh https://raw.githubusercontent.com/Lixiuxiu559/xMochi/v0.3.0/install.sh
less install.sh    # or cat install.sh to review the script
sh install.sh
```

Windows (PowerShell 5.1+):

```powershell
New-Item -ItemType Directory -Path xmochi-install | Out-Null
Set-Location xmochi-install
Invoke-WebRequest -UseBasicParsing -Uri https://raw.githubusercontent.com/Lixiuxiu559/xMochi/v0.3.0/install.ps1 -OutFile install.ps1
Get-Content .\install.ps1    # review the script
.\install.ps1
```

The installer script itself does not change with the examples; still follow its PATH hints and confirm the version.

The scripts download the matching asset and `checksums.txt` from the latest formal GitHub Release at `https://github.com/Lixiuxiu559/xMochi/releases/latest/download`, verify SHA-256, and install to a user-writable directory:

- macOS / Linux: `$HOME/.local/bin/xmochi`
- Windows: `%LOCALAPPDATA%\Programs\xmochi\bin\xmochi.exe`

No administrator/root privileges are required, and shell profiles, `PATH`, and the registry are never edited automatically. If the install directory is not in `PATH`, the script prints copyable session-level `export PATH=...` / `$env:PATH=...` commands and permanent setup hints. Override the install directory with `XMOCHI_INSTALL_DIR` or the download base URL with `XMOCHI_RELEASE_BASE_URL`. If download, verification, or replacement fails, the existing installation is preserved; re-run the script to upgrade/reinstall. On Windows, if an in-use `xmochi.exe` prevents removing the old backup, a `.xmochi-old-*` file is kept with a warning and can be deleted after exiting `xmochi` (`xmochi update` behaves the same way).

Confirm the version:

```sh
xmochi version
# expected for v0.3.0: xmochi v0.3.0
```

Supported targets are macOS/Linux/Windows on `amd64`/`arm64` (six assets: `.tar.gz` on Unix, `.zip` on Windows). Source builds, `go vet`/tests, and the release flow are covered in [CONTRIBUTING.md](CONTRIBUTING.md).

## Isolated example scripts (recommended shortest first path)

`examples/quickstart.sh` and `examples/quickstart.ps1` are new examples provided with this documentation update on `main`, **not in the `v0.3.0` tag**; example links and downloads point only to the current `main` paths, and `xmochi` must be installed first.

Run from the repository root (no need to assemble multiple files by hand):

- macOS / Linux: [examples/quickstart.sh](examples/quickstart.sh), run `sh examples/quickstart.sh`
- Windows: [examples/quickstart.ps1](examples/quickstart.ps1), run `powershell -NoProfile -ExecutionPolicy Bypass -File .\examples\quickstart.ps1` (PowerShell 5.1+; on PowerShell 7, invoke it with `pwsh -File .\examples\quickstart.ps1`; PowerShell 7 has not been natively verified)

No checkout (single-file download into an empty directory, review before running; the examples live on `main`, not in the `v0.3.0` tag):

macOS / Linux:

```sh
mkdir xmochi-quickstart && cd xmochi-quickstart
curl -fsSLo quickstart.sh https://raw.githubusercontent.com/Lixiuxiu559/xMochi/main/examples/quickstart.sh
less quickstart.sh    # or cat quickstart.sh to review
sh quickstart.sh
```

Windows (PowerShell 5.1+; PowerShell 7 can use `pwsh -File .\quickstart.ps1`):

```powershell
New-Item -ItemType Directory -Path xmochi-quickstart | Out-Null
Set-Location xmochi-quickstart
Invoke-WebRequest -UseBasicParsing -Uri https://raw.githubusercontent.com/Lixiuxiu559/xMochi/main/examples/quickstart.ps1 -OutFile quickstart.ps1
Get-Content .\quickstart.ps1    # review
powershell -NoProfile -ExecutionPolicy Bypass -File .\quickstart.ps1
```

These examples are on `main` with this documentation change (not in the `v0.3.0` tag); if they have not been pushed before this documentation is published, the `main` raw links take effect only after merge, and the local repository files can be run before that.

The script first resolves the installed `xmochi` executable, then creates an isolated demo workspace and isolated user environment in the system temporary directory (POSIX: separate `HOME`/`XDG_CONFIG_HOME`/`XDG_CACHE_HOME`/`TMPDIR`; Windows: separate `APPDATA`/`LOCALAPPDATA`/`TEMP`/`TMP`), sets `XMOCHI_NO_UPDATE_CHECK=1`, and writes a synthetic project (a small `json-v1` tool scanning only `src/order.txt`, a rule, and `.xmochi/project.json`), a permission-tightened `trust.json`, and producer registration. It downloads or installs nothing, does not elevate privileges, makes no network requests, does not read real credentials, and never creates trust, registry, cache, or receipts under the real HOME/config directories. By default it removes the temporary directory on exit (`XMOCHI_DEMO_KEEP=1` keeps it). The `trust.json` in the script is synthetic demo data and must not be copied into a real project.

The script asserts and prints key results in order:

1. First clean sample: overall exit `0` / `pass`, item `source="executed"`, `childExit=0`.
2. Same input checked again: overall exit `0` / `pass`, item `source="reused"` with a `receipt` reference (legally reuses the sealed receipt; the tool is not restarted).
3. A real violation appended (`refund(order)`): overall exit `1` / `violation` / `new_error`, item `source="executed"`, `childExit=1`, location `src/order.txt:3:1`, `counts.new=1`.
4. Fix (change the demo order number to `1002` so the safe input is new) and run `--recheck` against the original run: overall exit `0` / `pass`, item `source="executed"`, `childExit=0` (restoring only the identical first bytes can yield `reused` even with `--recheck`; it does not guarantee the tool restarts).

Excerpt from the actual v0.3.0 run (`run` and `receipt` values vary per run):

```text
xmochi v0.3.0
1. clean check: exit=0 status=pass source=executed childExit=0 run=<run-id>
2. same input again: exit=0 status=pass source=reused receipt=<run-id>/refund-guard
3. violation check: exit=1 status=violation reasons=["new_error"] source=executed childExit=1 issue=src/order.txt:3:1 new=1
4. fixed recheck: exit=0 status=pass source=executed childExit=0
quickstart passed: clean=executed, same-input=reused, violation=executed, fixed=executed
```

Cleanup: the script removes the temporary directory by default; if you set `XMOCHI_DEMO_KEEP=1` (on Windows: `$env:XMOCHI_DEMO_KEEP = '1'`), run `chmod -R u+w <path> && rm -rf <path>` on the printed temporary path (on Windows, clear read-only attributes on sealed files and remove the directory after exiting). The Windows script passed native testing on Windows x64 (PowerShell 5.1); PowerShell 7 has not been natively verified.

For manual configuration, only three layers matter: `.xmochi/project.json` in the project describes checks and the `json-v1` report contract; `<state>/trust.json` outside the workspace binds the project root, trusted entries, rule digest, etc.; and `<state>/registry/<project>/<producer>.json` registers the producer allowed to seal receipts. See [docs/usage.en.md](docs/usage.en.md) for fields, permissions, and state directory locations.

## Roles and operations

**Project users (daily)**: run `xmochi check` in an already trusted project. The default mode computes incremental impact from the common ancestor of `target` and `HEAD` (falling back to `full` with a reason in `scope.reason` when it cannot resolve); `--full` checks the whole scope, `--staged` reads only Git index objects, `--base REV` uses a specific commit as the base, `--recheck RUN` inherits the original run's plan and pinned objects (still subject to normal authorization/reuse checks and may return `reused`), and `--reuse PATH` is a lookup hint within the registered sealed root. `--json` makes stdout contain a single JSON object.

Exit codes and overall status:

| Exit code | Overall `status` | Meaning |
| --- | --- | --- |
| `0` | `pass` | Check passed (actual execution, legal reuse, or no checks required for the range) |
| `1` | `violation` | Blocking violations (for example `new_error`, `test_failed`, `threshold_failed`) or a real remote gate failure |
| `2` | `incomplete` | Incomplete: configuration/entry/authorization/tool/cleanup/remote issues, or usage errors |

**How to verify check results**: do not rely only on overall `pass`/exit `0`; inspect `items[].source` and `items[].childExit`:

| Scenario | Overall result | `items[].source` | `items[].childExit` | Other key fields |
| --- | --- | --- | --- | --- |
| First check of a clean sample | `0` / `pass` | `executed` | `0` | `state="clean"`; the tool really started this time |
| Same input checked again | `0` / `pass` | `reused` | `0` | Has a `receipt` reference; the tool was not restarted |
| Deliberate violation appended | `1` / `violation` | `executed` | `1` (listed in `findingExits`) | `reasons=["new_error"]`, `counts.new=1`, location/basis/fix |
| Fix produces new input and is checked (for example with `--recheck`) | `0` / `pass` | `executed` | `0` | `state="clean"` |
| Missing config/entry/trust or blocked | `2` / `incomplete` | `none` | `null` | Use `reason`/`next` to diagnose |

`pass` may come from reusing an old receipt; only `source="executed"` means the tool actually started during this run. `--recheck RUN` inherits the original run's plan/scope and pinned references, but still goes through normal authorization and reuse decisions and **may still return `source="reused"`; it does not guarantee restarting the tool**: for example, fixing a violation back to exactly the same bytes as the first clean run and then running `--recheck` or a plain check may return `reused` (a legal reuse of the old receipt, with `receipt`), which does not prove the tool ran this time. To make a post-fix check actually execute, produce new logical input (for example changed content) and run `xmochi --json check ...`, then confirm the target item's `items[].source == "executed"` and `childExit` (`0` or a configured `findingExits` value); do not rely only on overall `pass`/exit `0`. `reused` is legal reuse with a `receipt` reference and is suitable for passing results, but it does not prove new execution.

**Project maintainers (one-time setup and optional features)**:

- `init`: read-only preview and digest-bound apply (`--preview`, `--apply DIGEST`, `--project ID`); it only fills non-conflicting gaps, preserves existing entries/scopes/stricter thresholds, runs no project scripts, and writes no formal baseline. A preview can return `pass`/0 while still listing `missing_entry` gaps; after apply, required gaps can yield `applied:true` yet `incomplete`/2.
- Protected local state: `trust.json`, `registry/<project>/<producer>.json`, `sealed/` receipts, `plans/` recheck plans, `proposals/` candidates, `sonar/` registrations/authorizations/credentials, and `repos/` shared authorizations. Default state directory: macOS `~/Library/Application Support/xmochi`, Linux `${XDG_CONFIG_HOME:-~/.config}/xmochi`, Windows `%APPDATA%\xmochi`; cache directory: macOS `~/Library/Caches/xmochi`, Linux `${XDG_CACHE_HOME:-~/.cache}/xmochi`, Windows `%LOCALAPPDATA%\xmochi`. They must be outside the workspace, non-symlinks, and permission-protected (POSIX directories `0700`/files `0600`; Windows protected ACL). Do not overwrite entries for other projects.
- Optional historical baseline candidates: `xmochi baseline propose --history REV --check ID` only creates a local candidate in private state for human review; it does not write a formal baseline or take effect. It requires maintainer-declared `historyCommits` and `executionFiles` in `trust.json`. Ordinary `check` only reads the configured formal baseline (`baselinePath`) and never writes it.
- Optional Sonar and same-repository multi-worktree: see the dedicated sections below.

## Native dependencies

- The CLI itself is a single Go binary (source builds require Go 1.26+); it does not install analyzers. Interpreters/analyzers needed to run project-provided check tools are supplied by the project through `argv`.
- Git is used for range and object resolution: default incremental mode, `--staged`, `--base`, and Git object/ref pinning tied to recheck plans; `--full` does not require Git. Without Git, with shallow history, or when no common ancestor exists, default mode falls back or errors according to its rules.
- Sonar remote scanning requires a user-provided official SonarScanner CLI (absolute path), Java, and an HTTPS SonarQube service; see [docs/usage.en.md](docs/usage.en.md).

## Authorization and upload boundary

- Ordinary local checks do not upload project content or read credentials by default; checks run in a private cached copy of the input snapshot.
- In an interactive terminal, commands such as `init`/`check`/`baseline`/`sonar`/`version` query public Release metadata at most once every 24 hours for an update notice (cached in the user cache directory with only a timestamp and latest version); disable with `XMOCHI_NO_UPDATE_CHECK=1`. Explicit `xmochi update` also accesses public Release metadata and formal assets.
- Management commands such as `sonar trust`/`bind`/`authorize`/`map`, as well as `sonar list`/`status` and revocation, do not connect to services, scan, upload, or read credentials themselves; only explicit `check --remote-scan --scanner ...`, or an ordinary `check`/`--recheck` that satisfies the conditions after a valid `sonar authorize`, triggers Scanner and Sonar uploads (at most once per check).
- Credentials are read only from protected local files and never enter `argv`, ordinary logs, JSON output, or local check child environments; they are passed only via the `SONAR_TOKEN` environment variable of the Scanner child process for that run.

## Sonar integration and equivalence boundary (optional)

Complete local setup first, then integrate as needed:

1. Inspect registrations/status offline: `xmochi sonar list`, `xmochi sonar status` (with no binding, the top level may return `pass`/0 while `remote.state="unbound"`, which is not a remote pass).
2. Local registration order: `xmochi sonar trust <ID> https://<host>` → `xmochi sonar bind <ID> <PROJECT_KEY>` → `xmochi sonar status`; only then configure the protected credential file.
3. Explicit remote scan: `xmochi check --remote-scan --scanner /abs/path/sonar-scanner [--remote-timeout 15m]`.
4. Automatic upload authorization (changes later plain `check`/`--recheck` behavior): `xmochi sonar authorize /abs/path/sonar-scanner` binds the project root, service/key, binding/trust revisions, and Scanner path/content; `sonar unauthorize` immediately disables automatic upload and clears mappings. Plain checks upload at most once only while explicit automatic authorization is currently valid.

Equivalence boundary: only an independent "Sonar project-wide gate single metric" check declared with `projectMetric: true` and `scope: []` may be narrowly replaced when there is a full project analysis, the same CE task and gate evidence match exactly, and an explicit `sonar map` exists (then `source="sonar"`, `covered=[]`, with no file coverage claim). Checks requiring file coverage, rule semantics, historical baselines, or baseline comparison always run locally or legally reuse evidence; no general Sonar equivalence is claimed. A Project Analysis Token may receive 403 from the preflight `/api/components/show`; a project-scoped user token with `Browse` and `Execute Analysis` permissions on the target project is recommended. For 403/credential/authorization/evidence mismatches, fall back conservatively to local execution or exit `2` with a reason code; a real gate `ERROR` exits `1`. Full contract in [docs/usage.en.md](docs/usage.en.md).

## Same-repository multiple worktrees (optional)

Complete local setup and `trust.json` for the original trusted root first, then run `xmochi repo authorize` in the project root and inspect validity with `xmochi repo status`. The explicit authorization covers only registered Git worktrees of the same repository (verified through Git registration and common-directory real identity); independent clones, copied ordinary directories, fake `.git` pointers, or old single-root configs do not inherit it. Each worktree has its own snapshot, receipts, and recheck identity; using an original run with `--recheck` from another worktree returns `invalid_plan`; shared scope does not extend to `baseline propose`. `xmochi repo revoke` disables repository sharing and revokes automatic upload authorization; re-run `repo authorize` and `sonar authorize` when needed. Details in [docs/usage.en.md](docs/usage.en.md).

## Common error recovery and upgrades

| Reason code/symptom | Exit code | Next step |
| --- | --- | --- |
| `untrusted_command` | `2` | Missing or mismatched local `trust.json` policy, or unapproved project root/entry/rule digest. Inspect `trust.json` under the real state directory (macOS `~/Library/Application Support/xmochi/trust.json`; Linux `${XDG_CONFIG_HOME:-~/.config}/xmochi/trust.json`; Windows `%APPDATA%\xmochi\trust.json`): outside the workspace, permission-protected (POSIX `0700` directories/`0600` files, non-symlink; Windows protected ACL), `schema=1`, correct project ID, `root` is the normalized absolute original project root (not a subdirectory or another worktree; exception: registered worktrees of the same repository explicitly authorized by `repo authorize` are handled by the shared authorization), `checks.<id>.argv` exactly matches the project configuration, `ruleDigest` matches rule source bytes, and `tool`/`adapter`/`profile` are present. Have the maintainer fix it outside the workspace; do not loosen permissions or copy the demo configuration. |
| `missing_entry` / `missing_tool` | `2` | `missing_entry`: project configuration lacks `argv` or `report`; add the reviewed entry and `json-v1` contract. `missing_tool`: the entry is trusted but the executable/interpreter is unavailable in `PATH`; install or provide the tool and retry. |
| `config_missing` / `invalid_json` / `missing_field` / `duplicate_key` / `invalid_value` / `unsupported_schema` / `unsupported_adapter` | `2` | `.xmochi/project.json` is missing or its format/fields/adapter are invalid; fix config according to `reasons` in `--json`. The only supported adapter is `json-v1`. |
| `untrusted_receipt` | `2` | Do not always treat this as "missing registration". It can mean producer registration is missing/invalid/disabled/`profile` or `generation` mismatch, or the sealed receipt is outside the registered root or has directory/structure/digest/report/attachment binding problems, or registration drifted during final re-verification. Inspect `<state>/registry/<project>/<producer>.json` (project must match `trust.projects.<project>.producer`): `enabled:true`, matching `profile`, `checks` includes the check ID, sensible `generation`/`maxAgeSeconds`/`revokedRuns`; also verify state root, project root, trust producer/profile, project config consistency, non-symlink paths, and permission safety. Have the maintainer create or repair registration outside the workspace (use a new generation if needed), then rerun the check to produce a current receipt; do not copy unknown receipts or disable verification. |
| `plan_mismatch` | `2` | The `init` preview digest changed (for example files changed or normalization produced a new digest); preview again and apply the new `planDigest`. This error writes no file. |
| `history_unapproved` / `invalid_history` / `baseline_changed` | `2` | The historical starting point for `baseline propose` is not listed in `historyCommits` in `trust.json`, or the history commit is unresolvable/drifted; after maintainer review, add the full lowercase commit OID and regenerate the candidate. Candidates do not take effect and do not write a formal baseline. |
| `invalid_plan` / `base_unavailable` / `invalid_base` / `input_changed` | `2` | The original run plan is missing/untrusted, the base object is unavailable, or input changed during the check; run a fresh full check or retry after inputs stabilize; do not reuse old gates or receipts. |
| `cleanup_unconfirmed` / `process_leak` | `2` | The child process left unreaped descendants or snapshot/temporary directory cleanup was not confirmed; stop and clean up residue, then retry; related remote uploads are blocked. |
| Install/update failures: `no_release`, `asset_unavailable`, `download_failed`, `checksum_invalid`, `checksum_mismatch`, `invalid_asset`, `replace_failed`, `release_fetch_failed`, `incomparable_version`, `unsupported_platform` | `2` | Check network/proxy/platform assets; both install and update failures preserve the old installation. `dev` or non-semantic versions cannot compare for updates (`incomparable_version`); use a formal Release build or re-run the install script. |

Upgrades: re-run `install.sh`/`install.ps1` or run `xmochi update` (returns `up_to_date`/`local_newer` without downgrading when current equals/exceeds the latest formal release; a successful update atomically replaces the currently running executable). Interactive terminals also show a new-version notice when eligible; disable automatic notices with `XMOCHI_NO_UPDATE_CHECK=1`. On Windows, if the old executable is in use, a `.xmochi-old-*` backup is kept with a warning and should be deleted after exiting `xmochi`. Failures always preserve the old installation.

Uninstall/cleanup: remove only `xmochi`/`xmochi.exe` from the install directory (plus leftover `.xmochi-old-*` on Windows). Clean state and cache as needed: macOS `~/Library/Application Support/xmochi` and `~/Library/Caches/xmochi`; Linux `${XDG_CONFIG_HOME:-~/.config}/xmochi` and `${XDG_CACHE_HOME:-~/.cache}/xmochi`; Windows `%APPDATA%\xmochi` and `%LOCALAPPDATA%\xmochi`. The state directory may contain multiple projects, credentials, and read-only sealed receipts (POSIX requires `chmod -R u+w` first; Windows requires clearing read-only attributes first); to remove only a demo or one project, delete just its entries rather than other projects or the whole directory.

## Boundaries and verification scope

- The native report adapter supports only `json-v1`; xMochi does not install analyzers, does not implement formal baseline publishing/review/recovery, does not prove general Sonar equivalence, and provides no CI plugin or server.
- Repository CI runs build, `go vet`, tests, and six-target release asset verification on `ubuntu-latest`, `macos-26-intel`, and `windows-latest`; the release workflow builds and verifies six assets for macOS/Linux/Windows on `amd64`/`arm64`. The official installer scripts and both quickstart scripts passed native testing with the official v0.3.0 release on **macOS arm64, Ubuntu x86_64, and Windows x64 (PowerShell 5.1)**; **PowerShell 7, `darwin/amd64`, `linux/arm64`, `windows/arm64`**, and the real Sonar/Scanner/credentials/update-network paths were not natively verified. For other platforms/architectures, rely on the actual environment and CI/issue feedback.

## Documentation and community

- [Usage guide (English)](docs/usage.en.md) / [详细使用文档（简体中文）](docs/usage.md)
- [Contributing](CONTRIBUTING.md)
- [Code of Conduct](CODE_OF_CONDUCT.md)
- [Security reporting](SECURITY.md)
- [Changelog](CHANGELOG.md)
- [MIT License](LICENSE)
