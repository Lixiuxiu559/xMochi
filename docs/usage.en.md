# xMochi Usage Guide

[简体中文](usage.md) | [Back to README](../README.en.md)

This guide is for users and project maintainers who have seen the first-use paths. It covers installation and upgrades, protected configuration, daily checks, baseline candidates, Sonar integration, same-repository worktrees, error recovery, and platform boundaries. For first-run examples, see [README](../README.en.md) and [examples/quickstart.sh](../examples/quickstart.sh) / [examples/quickstart.ps1](../examples/quickstart.ps1).

## Installation, upgrades, and uninstall

### Release assets and installer scripts

Formal Releases provide six assets for macOS, Linux, and Windows on `amd64`/`arm64`:

| Platform | Architecture | Asset file |
| --- | --- | --- |
| macOS (`darwin`) | `amd64` | `xmochi_darwin_amd64.tar.gz` |
| macOS (`darwin`) | `arm64` | `xmochi_darwin_arm64.tar.gz` |
| Linux (`linux`) | `amd64` | `xmochi_linux_amd64.tar.gz` |
| Linux (`linux`) | `arm64` | `xmochi_linux_arm64.tar.gz` |
| Windows (`windows`) | `amd64` | `xmochi_windows_amd64.zip` |
| Windows (`windows`) | `arm64` | `xmochi_windows_arm64.zip` |

Each Release also includes `checksums.txt` (six lines of `<sha256>  <asset>`, sorted by filename). Each archive contains exactly one executable: `xmochi` on Unix, `xmochi.exe` on Windows.

The only official user installation entry is the script at the repository root (no package-manager or direct-binary installation route is provided). Review the script before running it; do not use `curl | sh` or execute unreviewed remote scripts. Clone the repository or download only the single script into an empty directory from fixed tag `v0.3.0`:

Clone the repository:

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

No checkout (single-file download into an empty directory; the script comes from fixed tag `v0.3.0`):

```sh
mkdir xmochi-install && cd xmochi-install
curl -fsSLo install.sh https://raw.githubusercontent.com/Lixiuxiu559/xMochi/v0.3.0/install.sh
less install.sh    # or cat install.sh to review the script
sh install.sh
```

```powershell
New-Item -ItemType Directory -Path xmochi-install | Out-Null
Set-Location xmochi-install
Invoke-WebRequest -UseBasicParsing -Uri https://raw.githubusercontent.com/Lixiuxiu559/xMochi/v0.3.0/install.ps1 -OutFile install.ps1
Get-Content .\install.ps1    # review the script
.\install.ps1
```

The installer script itself does not change with the examples; still follow its PATH hints and confirm the version.

- `install.sh` requires `sh`, `awk`, `mktemp`, `tar`, `curl` or `wget`, and `sha256sum` or `shasum`; it supports macOS/Linux.
- `install.ps1` requires PowerShell 5.1+ and supports Windows; no extra tools are needed.
- Both download the matching asset and `checksums.txt` from `https://github.com/Lixiuxiu559/xMochi/releases/latest/download`, strictly verify archive structure, SHA-256, and the staged executable, then atomically replace the target.
- Default install locations: macOS/Linux `$HOME/.local/bin/xmochi`; Windows `%LOCALAPPDATA%\Programs\xmochi\bin\xmochi.exe`. No administrator/root privileges are needed; `PATH`, shell profiles, and the registry are not modified. If the directory is not in `PATH`, the script prints copyable session-level setup commands and permanent setup hints.
- Any failure preserves the existing installation and exits non-zero; re-run the script to upgrade/reinstall. On Windows, if an in-use old file cannot be removed immediately, a `.xmochi-old-*` backup is kept with a warning and can be deleted after exiting `xmochi`.
- The scripts accept no extra arguments.

Install-related environment variables:

| Variable | Effect |
| --- | --- |
| `XMOCHI_INSTALL_DIR` | Override the install directory (POSIX: absolute path, not root; Windows: absolute drive/UNC path, not a device path or drive root; symlink/reparse-point targets or directories are rejected) |
| `XMOCHI_RELEASE_BASE_URL` | Override the installer download base URL (defaults to the public latest Release URL; the same asset naming, verification, and installation flow still applies) |

### Example script acquisition (on main, not in the v0.3.0 tag)

`examples/quickstart.sh` and `examples/quickstart.ps1` are new examples on `main` with this documentation change, **not in the `v0.3.0` tag**; example links and downloads point only to the current `main` paths, and `xmochi` must be installed first. Run from the repository root or download a single file into an empty directory, review it, and run it:

```sh
# repository root
sh examples/quickstart.sh
# or single-file download into an empty directory
mkdir xmochi-quickstart && cd xmochi-quickstart
curl -fsSLo quickstart.sh https://raw.githubusercontent.com/Lixiuxiu559/xMochi/main/examples/quickstart.sh
less quickstart.sh    # or cat quickstart.sh to review
sh quickstart.sh
```

```powershell
# repository root
powershell -NoProfile -ExecutionPolicy Bypass -File .\examples\quickstart.ps1
# or single-file download into an empty directory
New-Item -ItemType Directory -Path xmochi-quickstart | Out-Null
Set-Location xmochi-quickstart
Invoke-WebRequest -UseBasicParsing -Uri https://raw.githubusercontent.com/Lixiuxiu559/xMochi/main/examples/quickstart.ps1 -OutFile quickstart.ps1
Get-Content .\quickstart.ps1    # review
powershell -NoProfile -ExecutionPolicy Bypass -File .\quickstart.ps1
```

PowerShell 7 can use `pwsh -File .\quickstart.ps1`. These examples are on `main` with this documentation change (not in the `v0.3.0` tag); if they have not been pushed before this documentation is published, the `main` raw links take effect only after merge, and the local repository files can be run before that. See README for example behavior and cleanup.

### Explicit updates and automatic notices

```sh
xmochi update
xmochi --json update
xmochi version
xmochi --json version
```

`xmochi update` queries the latest formal Release, compares semantic versions, then downloads the matching asset and `checksums.txt` only from the resolved fixed tag, verifies them, and replaces the currently running executable (the real path after resolving symlinks):

- Current version equals the latest formal release: `result="up_to_date"`, exit 0, no download.
- Current version is newer: `result="local_newer"`, exit 0, no downgrade.
- `dev` or another non-semantic version: `incomparable_version`, exit 2, no network request and no file replacement (see [CONTRIBUTING.md](../CONTRIBUTING.md) for injecting a version in source builds).
- Unsupported platform: `unsupported_platform`; no formal Release: `no_release`; no matching asset: `asset_unavailable`; malformed checksums: `checksum_invalid`; SHA-256 mismatch: `checksum_mismatch`; download failure: `download_failed`; invalid archive: `invalid_asset`; replacement failure: `replace_failed`; metadata failure: `release_fetch_failed`/`invalid_release`. All failures exit 2; installer and pre-replacement failures leave the existing installation unchanged; post-replacement failure handling is platform-specific: see POSIX below, while Windows keeps its existing rename-backup/rollback behavior.
- Successful update JSON fields: `schema/command/run/status/exit/reasons/currentVersion/latestVersion/result/message`, plus `asset/installedPath/checksum`. On POSIX, backup cleanup failure returns `warning` based on a subsequent on-disk probe: confirmed residual names the retained path; an unconfirmable state says it cannot be confirmed and gives the path to check; confirmed removal returns no `warning`. Windows keeps its existing pending-cleanup `warning` on backup cleanup failure.
- On POSIX, the current executable is backed up and atomically renamed into place: content verification, post-replacement `Lstat` metadata check, or permission check failure all attempt rollback, and `previous binary restored` is reported only after rollback succeeds. On rollback failure, backup and target states are probed: only a confirmed valid backup is reported as `previous binary kept at <absolute path>`. When the target is a regular file or missing and the optional system `perl` tool (whose built-in `rename` is a single rename(2)) is available in PATH, the error provides a POSIX-shell single-quoted command that calls `perl`'s built-in `rename` directly on the exact target path; it does not use `mv` or any directory precheck, a target that is or becomes a directory fails the real rename without moving the backup, and failure is only the command's exit status and never exits the caller shell. A directory, non-regular, or unconfirmable target gets no direct restore command, and the error explains preserving the scene, checking backup/target types, and resolving the directory or target conflict first. If `perl` is unavailable or cannot be confirmed, there is no unsafe `mv` fallback: the backup is retained and the error gives its absolute path plus manual inspection/restoration steps that must use an exact-target single rename and never move the backup into a directory. A confirmed missing backup (ENOENT) is neither reported as kept nor offered as a restore source; an unknown state (e.g. EACCES) asserts neither retention nor deletion and only gives paths and inspection steps. Successful updates remove only the current backup once and probe the result: confirmed residual warns with the path, confirmed removal is silent, and an unknown state warns that it cannot be confirmed with the path to check, never claiming retained or deleted. Retries do not delete a retained backup, and re-updating works after restoring it manually. On Windows, the running old file is renamed to a backup first, rolled back on failure, and if success still cannot remove the old backup, `.xmochi-old-*` is kept with the existing pending-cleanup warning; Windows does not share the POSIX tri-state probing, absolute-path, or `perl`/exact-rename recovery contract.

Automatic update notice (different from explicit `xmochi update`):

- Only considered in an interactive terminal when the command is `init`/`check`/`baseline`/`sonar`/`version` (without `--json`); `update`, `help`, unknown commands, non-interactive pipes/redirects, non-empty CI environment variables, `dev`/non-semantic versions, and `XMOCHI_NO_UPDATE_CHECK=1` do not query. Plain TTY interactive `init` and `init --recover` explicitly suppress automatic update notices (avoiding implicit network requests/cache writes before consent/recovery); `init --preview`/`--apply`/`--help` and other eligible commands such as `check` keep the existing behavior.
- Queries public Release metadata at most once every 24 hours (short timeout, failures are silent); the cache is `xmochi/update-check.json` under the user cache directory, storing only `checkedAt` and optional `latestVersion` with restricted permissions; no project paths, configuration, or credentials are sent.
- Only when the latest formal release's semantic version is greater than the current version does it print a one-line notice to stderr suggesting `xmochi update`; it never installs automatically.
- Disable automatic notices with `XMOCHI_NO_UPDATE_CHECK=1`; for isolated testing, `XMOCHI_UPDATE_API_URL` overrides the Release metadata URL and `XMOCHI_RELEASE_DOWNLOAD_BASE_URL` overrides the fixed-tag download base URL. Defaults are `https://api.github.com/repos/Lixiuxiu559/xMochi/releases/latest` and `https://github.com/Lixiuxiu559/xMochi/releases/download`.

### Uninstall and cleanup

Native entry point (requires interactive confirmation; there is no `--yes`/`--force`, and non-TTY/`--json` never deletes):

```sh
xmochi uninstall
xmochi uninstall --purge
xmochi --json uninstall [--purge]
```

- **Default scope**: removes only the exact, preflight-approved executable currently running, derived from the current process path rather than `PATH`, `XMOCHI_INSTALL_DIR`, or any installation environment variable. It never deletes the install parent directory, other installation copies, same-directory `.xmochi-old-*` / `.xmochi-update-*` / `.xmochi-install*` backups/residue, or unrelated files. State/cache roots, project `.xmochi` directories, external references, and remote data are all retained.
- **`--purge` additional scope**: removes only exact files and empty directories recognized by the v0.4.1 source layout under the current OS user's `os.UserConfigDir()/xmochi` and `os.UserCacheDir()/xmochi`; it never recursively removes a whole known directory tree: state `trust.json` (schema 1), `registry/<project>/<producer>.json`, the `receipt.json`/`inputs.bin`/report/artifacts declared by the receipt under `sealed/<project>/<producer>/<run>/<check>/`, `plans/<project>/<run>.json`, `proposals/<project>/<id>--<receiptDigest>.json`, `repos/<project>.json`, files declared by the receipt under `receipt-staging/<32hex>/`, `sonar/services.json`, `sonar/bindings/<project>.json`, `sonar/auto/<project>.json`, and `sonar/credentials/<project>/<service>/<key>.json` (credentials are checked only by exact path and permissions; their content/token is never read, parsed, or echoed); cache `update-check.json`, temporary files matching the exact Go `CreateTemp` name (`.update-check-<canonical decimal uint32 suffix>`) with valid cache schema content and owner-only permissions (other `.update-check-*` user files are retained), and empty recognized scratch directories under `runs/`. Directories are removed only by empty-only `rmdir` after all known children are deleted; nested unknown files/directories, entries with non-v0.4.1 schema/naming/permissions, non-empty scratch directories or unknown entries under `runs/` (including another installation copy placed there), `sonar/facts`, and concurrency lock files/directories (state `locks/`, cache `update-check.lock`) are retained and reported item by item and are never deleted merely because their parent directory name is known.
- **Shared impact**: state/cache roots are shared by all projects of the current OS user and all other xMochi installation copies on the machine; `--purge` clears all recognizable xMochi data there (including multi-project trust/registry/sealed/plans/proposals/sonar/repos/credentials). Before confirmation it displays exact absolute paths, readable shared project scope, delete/retain lists, and impact notes. Credential files are deleted by path only; their `token` is never read or echoed. Remote Sonar services, analyses, quality gates, and reports are unaffected, and uninstall never uses the network.
- **Confirmation and cancellation**: only when stdin/stdout are terminals and `--json` is absent does it show the plan and prompt `[y/N]` (default No); only a complete `y`/`yes` line confirms. Refusal, empty input, other input, EOF, no TTY, `--json` alone, `--purge` without confirmation, or Ctrl-C/signal cancellation never authorizes deletion: zero deletion, exit 2, distinguishing `confirmation_required`, `refused`, and `canceled`. Signals during execution use the cancellation channel; incomplete work is never reported as success.
- **Preflight and protection**: rejects before deleting anything when state/cache/executable paths or their parents contain symlinks/Windows reparse points/junctions, non-regular files, roots/drive roots, `.xmochi` path components, overlapping state/cache roots or executable inside either root, unsafe owner/permissions/ACL on state roots or known layout directories, a pending `init-transaction.json`, busy locks, unexpected executable name/type/mode, links/reparse points or wrong types at known layout paths, or reference paths overlapping/containing the planned deletion scope (including trust `root`/`baselinePath`, `repos/<project>.json` `root`/`repoCommonDir`, `sonar/auto` `root`/`scanner`/`repoCommonDir`, project `.xmochi`, and similar records). Any failure performs zero deletion, exits 2, and itemizes `problems`. Before confirmation it fixes the exact deletion manifest (each file/directory path, type, identity/digest); after confirmation, after locking, and before execution it revalidates every item without re-enumerating new entries into the manifest; objects added or replaced after confirmation are not deleted and are reported as `conflict`/retained. It never deletes project `.xmochi` directories, Git history/common directories, trust `baselinePath`, sonar scanner/auto references, other installations/programs/user files, or remote data.
- **Concurrency and deletion safety**: `--purge` serializes on the existing exclusive state-root lock and `sonar` lock before execution; lock conflicts perform zero deletion and exit 2. Lock files/directories are retained to avoid breaking live locks or Windows handles. Only the confirmed manifest is executed: if several files in one directory are deleted and a later item fails/is occupied/is replaced, every item's actual deleted/failed/retained/skipped status and the remaining list are reported with exit 2, and a retry revalidates current state without re-deleting missing items. On POSIX, final deletion of a file or empty directory creates a same-filesystem exclusive 0700 random private isolation directory (exclusive `Mkdir` semantics equivalent to mkdtemp), moves the planned object into it with an atomic no-overwrite rename, and pins the parent/private directory handles (`os.Root` dirfd-relative `openat`/`fstatat`/`unlinkat`/`rmdir`, no link following); every later identity/metadata/digest check and the final unlink/empty-only rmdir happen relative to that pinned handle. Credentials are metadata-only and their content is never opened, hashed, or read. On identity/digest mismatch, a replaced object, a concurrent object at the original/restore path, or an uncertain query, nothing is deleted or overwritten: the object is retained and the recovery path and incomplete status are reported; restore uses link/unlink or atomic no-replace rename, the private directory is removed only when empty, and failures/residue are retained and reported. POSIX has no generic unlink-by-fd primitive: exclusive private directory + pinned directory handle + no-overwrite move is the best isolation against same-UID non-cooperating processes, not an absolute atomicity guarantee. POSIX preflight runs in Build before any modification for every parent directory that will hold a private isolation directory (current executable install parent, each purge planned file/empty-directory parent, state/cache roots), checking owner/mode/sticky/type via an `O_DIRECTORY|O_NOFOLLOW` pinned parent handle and fstat. Parents where another UID could replace directory entries are rejected as a whole with zero modification and exit 2, reporting path/owner/euid/mode/sticky and why: non-sticky group/other-writable parents, non-sticky parents whose owner is not the current euid, sticky parents owned by another non-privileged UID, or uncertain attributes/extended ACLs; safe owner-only defaults/custom paths and sticky parents owned by the current euid or root pass. Before any first modification, locking, or purge deletion of state/cache, preflight also verifies source-executable and parent ownership plus the effective user (euid/egid/supplementary groups) write+execute permission on the parent and POSIX sticky source-entry removal/rename semantics: in a sticky parent only the source-entry owner, parent-directory owner, or root/privileged user may rename/remove a non-owned source entry; insufficient effective permission, sticky prohibition, or uncertain source/parent metadata/ACL rejects as a whole with zero modification and exit 2, reporting source and parent paths, source/parent owners, euid, mode, sticky, and why the source cannot be moved/removed; normal owned executables in euid-owned normal or safe sticky parents pass. Before closing a private isolation directory the pinned parent handle verifies the entry is still the exact object created for this operation (identity/type/no link) and removes it only when empty; replaced entries (including replacement empty directories), non-empty directories, query failures, or fixed-handle close failures are preserved and reported, never reported as success. Restoring the original path/cleaning staging links verifies both staging and restored names still match the approved object identity/metadata saved before restore; if both names were replaced by the same new object or either mismatches/is uncertain, both names/new objects are preserved without deletion or overwrite. Restore outcomes explicitly distinguish "restore link created" from "verified original restored": only when both restored and staging names are verified to still match the saved approved original identity/metadata/digest may the result claim restored; when both names point to the same replacement object, identity/metadata mismatch, query failure, or uncertainty occurs, it must not claim restored, must not claim helper takeover or write pendingCleanup, and must preserve involved objects/replacement and their real positions with incomplete/conflict status and exit 2; when the verified original is indeed restored to the original path but staging cleanup remains, per-item messages accurately state original restored plus the real staging residual path, without claiming full success. Regular files are never chmodded, so hard-linked siblings keep content, mode, and executable bits; only read-only layout directories are temporarily adjusted and restored when retained/failed, and read-only empty directories are isolated by approved identity without overwrite and removed only when empty, non-recursively. First-time relocation of the current executable uses atomic no-overwrite semantics on all platforms: POSIX `renameatx_np(RENAME_EXCL)` / `renameat2(RENAME_NOREPLACE)` and Windows `MoveFileExW` without `MOVEFILE_REPLACE_EXISTING`; on target conflict the target is left untouched and the original executable remains intact/usable at its path. On Windows all regular files (including credentials), empty directories, and the executable are deleted through handles bound to the exact reviewed object (`FileDispositionInfoEx`/POSIX semantics; read-only attributes ignored without modifying shared attributes), with no path-based `os.Remove` fast path; read-only empty layout directories are removed through a directory handle without recursion or touching other objects' attributes; restore uses no-replace semantics (link/unlink or `MoveFileEx` without replace flags) and preserves concurrent new objects. After a successful Windows restore, cleanup of the staging link likewise opens and verifies its exact handle (metadata-only rights `DELETE+FILE_READ_ATTRIBUTES`, no content read) and deletes by handle through `FileDispositionInfoEx` without clearing shared ReadOnly attributes; a replaced staging path or uncertain query is retained and reported, never path-deleted unverified. The executable is deleted last; prior cleanup failure retains it for retry.
- **Platform differences**: POSIX can safely unlink a running binary without changing file modes; the private isolation directory, pinned handles, and no-overwrite move above also apply to the executable and to post-restore staging-link cleanup, and shared read-only hardlink attributes are not modified. Windows distinguishes **synchronous success** and **asynchronous pending cleanup** for deleting the current executable and, after a synchronous handle mark, explicitly distinguishes four states: **gone** (confirmed deleted, `uninstalled`/`purged` exit 0; only this counts as success); **replaced** (a different-identity new object at the path, retained and reported as `replaced`/conflict, exit 2, never deleted/overwritten); **still present** (the same original object did not disappear, retained and reported as `still_present` with reason, exit 2, no helper takeover claim); and **query failed** (permission/IO prevents confirmation, retained as uncertainty and reported as `query_failed`/unknown, exit 2). The four states are distinguishable in per-item results/JSON fields and text. Non-helper retained/unknown paths such as synchronous `still_present`/`query_failed`, restore conflicts, and uncertain queries appear only in per-item `items`/`retained`/recovery diagnostics with the actual staging path, never in `pendingCleanup`, and never guide blind path deletion of unverified objects. Only after a short-lived cleanup helper actually starts successfully (process started and inherited the **exact file-object handle** plus the parent-process handle) does it report `pending_cleanup` with exact `pendingCleanup` paths and claim takeover; when a running `xmochi.exe` is image-locked, preflight first verifies DELETE access and no external occupancy (otherwise zero deletion and exit 2), after confirmation renames it to a same-directory pending name without overwrite, and the helper waits for this process to exit then applies native `FileDispositionInfoEx` only to the inherited exact object handle (no path retry and no risk of deleting a same-name replacement object; breakaway from the OpenSSH session job object lets cleanup continue after the session closes). At exit it truthfully reports `pending_cleanup` with exact `pendingCleanup` paths and exits 2, and the object disappears automatically after process exit (never claiming already deleted). If helper start fails, another process holds the file, or anything remains incomplete, it reports actual status and residual paths and exits 2 without claiming `pending_cleanup`; it never kills other processes, requires administrator rights, relies on reboot, or installs a persistent service. All text/JSON hints and recovery advice describe only verified state and retained objects and never guide users to delete unverified objects by path; to handle residue, verify object identity first or rerun `xmochi uninstall` for review/use the program's own safe path.
- **JSON and exit codes**: success (`uninstalled`/`purged`) exits 0; cancellation/refusal/incomplete/partial failure/conflict/preflight failure/Windows pending exits 2; exit code 1 remains reserved for check violations. In `--json`, failures also emit exactly one single-line object on stdout with empty stderr: common `schema/command/run/project/status/exit/reasons` plus `purge/result/message/executable/stateDir/cacheDir/projects/impact/items/retained/problems/pendingCleanup/recovery`; `items[]` gives path, kind, `action` (delete/retain), `status` (planned/deleted/pending_cleanup/failed/retained/skipped, etc.), reason (including `replaced`/`still_present`/`query_failed`/`identity_changed`), and recovery message;  Synchronous `still_present`/`query_failed` and restore-conflict retained items report the actual staging/isolation path and uncertainty notes; CLI text and single-object `--json` rendering agree and contain no path-deletion guidance for unverified objects. Text output escapes control characters in paths.
- **Idempotency, retry, and recovery**: absent state/cache roots mean nothing to remove and are not errors; repeated uninstall is idempotent. Partial failure reports actual deleted/failed/retained/skipped items item-by-item and exits 2; after fixing permissions, locks/occupancy, or conflicts, rerun to revalidate current state and finish remaining items without re-deleting missing ones. For Windows pending cleanup, a fresh isolated session verifies after exit whether both the original path and `pendingCleanup` path disappeared (even after the outer SSH session closes); if residue remains, do not delete unverified objects by path: rerun `xmochi uninstall` for review, or have a maintainer confirm exact object identity/ownership before using its safe path. Legacy cleanup cautions still apply: do not delete the whole install parent directory, other installations, or project `.xmochi`, and do not recursively `chmod` regular files that may share hard links; read-only sealed directories are adjusted as needed by uninstall and restored on failure. Example scripts use isolated temp directories and clean up automatically.

## Maintainer one-time setup

### `init`: interactive onboarding, read-only preview, and digest-bound apply

The shortest path for a Go project (with Go installed and `gofmt` on `PATH`) uses at most three commands from the project root and requires no hand-written JSON files:

```sh
xmochi init         # plain TTY: scan, display the plan and authorization details, then y/yes writes config plus protected trust/registry
xmochi check --full # real execution (Go format checks use gofmt -l)
xmochi update       # upgrade the installed release binary when needed
xmochi init --recover  # explicit recovery only when a previous init transaction was interrupted
```

- **Empty Go modules and explicit template choice**: for a recognized Go module whose scope contains no `.go` file (for example only `go.mod`), the pure-template interactive `init` first screen explicitly says there is no applicable Go format check and that checking is not yet possible, generates/authorizes no `root-gofmt`, writes no trust/registry, runs no tool, and confirms only writing a config template (decline/EOF/Ctrl-C writes nothing). Go projects with `.go` files keep the default `root-gofmt` authorization prompt (two-command path), and also accept explicit `s`/`skeleton` input to write only a config template without changing the default `y`/`yes` authorization path (no trust/registry/authorization/execution). The pure-template prompt also accepts the legacy `s`/`skeleton` aliases.
- **Plain TTY interactive onboarding**: when stdin/stdout are terminals and `--json`/`--preview`/`--apply` are absent, bare `xmochi init` runs interactively (it derives the project ID from the directory name when no config exists; `--project ID` is also accepted). Before confirmation it performs only pure static workspace scanning, state reads (trust/registry parsing and file mode/digest checks), and read-only tool resolution (PATH/real path/stat/SHA-256); it runs no Git, starts no check tool, executes no probe, writes no project or state file, and downloads/calls no remote. For a pure-template plan (no authorizable executable entries) the default first screen is a compact plain-language summary of the project, exact config file path/status, manifest-type counts, “not yet checkable”, and that only a config template is written with no tools run, no authorization, and no upload; the prompt is `生成配置模板？[y/N]（v 查看详情）`. Entering `v`/`view`/`查看` displays the complete plan on demand without confirming or writing anything, then returns to the unconfirmed prompt without repeating the view hint; legacy aliases such as `s`/`skeleton` still confirm template generation. When authorizable checks or mixed projects exist, the screen still shows exact `argv`, scope, file category, `tool/adapter/profile/ruleDigest`, resolved tool identity (path, real path, mode, size, mtime, device/inode, SHA-256), input binding (rule/script/source/argv workspace paths mapped to relative path, mode, and content digest), target absolute paths and content classes (`.xmochi/project.json`, state `trust.json`, `registry/<project>/<producer>.json`), preserved existing trust/registry/checks and other projects, config gaps, the scope/basis of any `json-v1` probe, active Sonar automatic-upload notice, missing tools, and boundary notes; repeated same-kind plan gaps may be folded while retaining actual commands, scope, authorization, and risk details. Only a complete single line `y`/`yes` terminated by a newline proceeds on authorization paths; the default is No. Declining, empty input, unterminated EOF, Ctrl-C, or any other answer writes no project/authorization file and runs no tool. Interactive onboarding `init` triggers no automatic update notice and no explicit version query; probe side effects of project commands are described below.
- **Confirmation and drift**: after confirmation, inside a state-root global lock, init re-reads config, raw trust/registry bytes and modes, the static workspace snapshot (including file modes), and tool identities, and compares them with the pre-confirmation digest; any content/mode/tool/authorization change returns `plan_mismatch`, writes nothing, and requires re-running. Existing trust checks not shown in the confirmation list are only preserved as-is, never automatically merged into the registry or expanded into new authorization; only locally reviewed and displayed checks are merged.
- **Read-only probe of existing `json-v1`**: for complete existing `argv/report` `json-v1` checks without local trust/registry, only after consent does init run the command once in an isolated snapshot working directory (no receipt written, project config untouched), validating the full report, exit code, attachments (missing attachments fail before authorization), and real execution tool identity/input binding; the preview states the probe scope (all files in that scope covered according to the command's `json-v1` `covered` declaration), isolation boundary, and cancel method. Isolation is snapshot copying/independent working directory/post-hoc validation only, **not an OS security sandbox**; the command itself may access the network or other host paths, so review its `argv`/script/rules before confirming. Ctrl-C cancels, reaps the process tree, and cleans the temporary directory. The `tool` field uses the validated report's self-declared value, but protected authorization also binds the actual resolved tool identity and inputs rather than trusting only that string.
- **Single-session write and interruption safety**: after confirmation, writes run inside the exclusive state-root lock with a journal `init-transaction.json` recording prior config/state images, this transaction's expected new bytes/modes, and pre-existing directories written through; config → registry → trust are atomically written with parent-directory fsync. The write API reports whether rename replacement occurred, and a post-rename directory fsync failure is registered as a rollback action. Any step failure restores original bytes/modes/absence in reverse order and removes only truly new empty directories, never leaving half authorization (such as trust without the required registry). Other projects and existing check authorizations are preserved; existing protected entries remain idempotent. An encoded journal exceeding an independent safety cap (16 MiB, below the 64 MiB protected-file read limit) is rejected before any write without changing other projects/state. `check` and other readers fail closed with `state_busy` when the journal exists while the writer holds the lock instead of observing an intermediate state.
- **Pending transaction: read-only detection, explicit recovery, legacy apply coordination**: default non-interactive previews (`--json`/`--preview`), interactive `init` before confirmation/rejection/EOF/Ctrl-C, and legacy `--apply` encountering a pending journal in the shared state root only detect it read-only, write no project/trust/registry/log files, and return `state_busy` (or a parse error) with guidance to use `xmochi init --recover` or confirm interactive recovery. Only `xmochi init --recover` or an explicit interactive `y/yes` acquires the exclusive state-root lock and recovers; the interactive prompt shows the pending journal digest, and after consent the journal is re-read under the exclusive lock and compared by bytes/digest so a missing, changed/replaced, or unreadable journal is never recovered as unreviewed content; recovery execution uses only that approved journal object (never re-parses on-disk bytes as recovery input), re-verifies the current journal still matches the approved bytes/digest before applying targets and again before deleting the journal, and preserves/reports a newly replaced journal on a cleanup conflict without deleting it. When the journal path is a directory, unreadable due to permissions/IO, or corrupt, `--recover`, default preview, `--apply`, and TTY all fail explicitly (non-zero/error, preserving the on-disk state) instead of treating read failure as absent. Recovery rolls back only files whose current bytes/mode still equal this transaction's written result (skipping files already matching old/absent; Windows records/compares platform-observable file modes while POSIX keeps exact permission bits), and on any external modification/newer transaction keeps the journal, stops, and returns `rollback_conflict` without overwriting external or later updates; the journal is removed only after successful recovery. Legacy `--apply` uses the same exclusive state-root lock, re-reading/checking the digest and writing config inside the lock so it cannot race interactive commits; clean v0.3.0 plan digest/output/`--apply` contracts remain unchanged. Writers retry briefly (up to 150ms) for short-lived shared readers while exclusive writer conflicts fail immediately without unbounded waiting.
- **Registration rebuild preserves history**: when a registration file is missing and the project/producer has no sealed history, first onboarding still creates generation 1 with empty revokedRuns (zero hand-written files); when sealed history exists, automatic rebuild reads the maximum historical generation and run IDs, uses a higher non-reusable generation, and records discovered runs in revokedRuns so old-generation/revoked receipts cannot revive; unreadable/corrupt/unsafe history refuses automatic rebuild and asks the maintainer to repair. Existing valid registrations keep generation/revokedRuns/disabled state and metadata. `init` itself does not create or modify Sonar automatic-upload/repository authorization records or remote state.
- **Preserve and refuse**: disabled, profile-mismatched, wrong-name/identity-mismatched, corrupt, or unreadable registries preserve original bytes and modes; init does not auto-re-enable them, reset `generation`/`revokedRuns`/`checks`, or rebuild an empty registration, and returns an explicit reason plus maintainer repair/re-review guidance. Existing valid registrations keep `generation`/`revokedRuns`/`maxAgeSeconds` and existing checks; only reviewed checks are merged. Existing trust with only a missing registry only repairs the registration without rewriting trust/config.
- **Go format check**: a recognized Go project with no existing checks gets an executable `root-gofmt` (`report:"gofmt-v1"`, `argv:["gofmt","-l"]`, `analysis:"Go"`, `rule:"gofmt"`, `tests:false`, `findingExits:[]`), not the old `argv=null` tests placeholder, and never claims tests or coverage; it checks only actual `.go` files in scope and never counts non-Go files as covered. Existing checks (`json-v1`, required tests/coverage, `scope`/`argv`/`report`) are preserved unchanged. Missing `gofmt` writes nothing and gives an install/PATH next step; nothing is auto-installed or downloaded.
- **Authorization guidance for existing supported config**: existing runnable `gofmt-v1` or complete `json-v1` checks without local trust/registry display the existing command, scope, tool identity, and input binding for consent; Go format checks need no probe. Existing complete trusted checks plus valid registration are idempotent; existing trust with only a missing registry repairs only the registration. An active existing Sonar automatic-upload authorization is shown in the preview as continuing automatic uploads under that existing record; `init` does not create/modify/revoke it.
- **Config-template route (custom/empty Go projects)**: plain TTY `init` without an authorizable built-in entry/complete check, or a Go project where the user explicitly chooses `s`/`skeleton`, writes only an editable `.xmochi/project.json` config template (same state lock/journal transaction), runs no tool, creates no trust/registry, and authorizes nothing; template confirmation is distinct from authorization confirmation. After writing, it clearly states `尚未就绪` (not ready), that checking cannot run directly, and that nothing was authorized or executed; the next step is to fill in `checks` (`argv`/`report`, etc.) and rules/scripts, then rerun `xmochi init` to review and confirm authorization, with bilingual config-example anchors (README/usage configuration quick start and maintainer setup) and no direct instruction to run `check`. The template contains no runnable `root-gofmt`. After the maintainer fills custom rules/scripts/config, running `xmochi init` again displays and confirms items, probes only as needed, and writes trust/registry; then run `xmochi check --full`. Apart from editing business rules/scripts, no hand-written trust/registry JSON is needed and at most three `xmochi` commands are used.
- **Legacy non-interactive contract preserved**: `--preview` (read-only), `--apply <planDigest>` (inside the shared exclusive state-root lock writes/normalizes only `.xmochi/project.json`; never writes trust/registry or runs tools), `--json`, pipes and non-TTY keep v0.3.0 output fields, order and exit codes (including Go project init plan digest compatibility), never read stdin and never prompt; a pending journal makes default preview/apply fail read-only with `init --recover` guidance. Non-interactive/`--json` first onboarding still requires `--project ID` (missing returns `project_required`, invalid returns `invalid_project`, changing identity returns `identity_conflict`). `--preview` and `--apply` are mutually exclusive; digest mismatch returns `plan_mismatch`/exit 2 without writes. For Go projects, `--apply` leaves a runnable `gofmt-v1` config entry, but trust still has to be established via interactive `init` or protected policy before `check` can run it.
- **Status semantics**: a non-interactive preview returning `status:"pass"`/exit 0 only means the plan was generated; non-Go templates can still contain `gaps[].action:"missing_entry"` (required `argv`/`report` missing) and do not mean the project is ready. If required gaps remain, `--apply` returns `status:"incomplete"`/exit 2 even when `applied:true` wrote the file.
- **Help compatibility**: human text subcommand help (`xmochi help init`, `xmochi init --help`) exits 0 with content; `--help`/`help` in `--json` mode keeps v0.3.0 single-JSON output and exit semantics (for example `--json init --help` returns `usage_error`/exit 2) for existing parsers.
- Other gap actions include `conflict` (ID/root conflict), `unknown_module` (no recognized project manifest), `dependency_unknown`, and `pending_project`; each item's `next` gives the recovery direction. Unknown or unusable entries never get a fake check or automatic authorization.
- `init` legacy JSON output fields are unchanged: `schema/command/run/project/status/exit/reasons/planDigest/changes/gaps/applied`.

### Main `.xmochi/project.json` fields

Strict JSON; unknown fields/duplicate keys are rejected; the file is versioned with the project.

| Field | Description |
| --- | --- |
| `schema` | Must be `1` |
| `project` | Project ID (safe path segment, matches a key under `trust.projects`) |
| `target` | Optional reference commit/ref (default incremental scope uses its common ancestor with `HEAD`; when empty or unresolvable, falls back to `full` with reasons such as `missing_target` in `scope.reason`) |
| `modules[]` | `{id, root, dependsOn}`; `root` is project-relative; `dependsOn` is a module ID array, with `null` meaning unknown dependencies |
| `checks[]` | Check definitions, see below |
| `sonar` | Optional public target `{service, key}`; carries only public selection, never credentials/tokens/identity fields, does not authorize uploads by itself, and cannot override the local binding |

`checks[]` fields: `id`, `module`, `analysis`, `rule`, `version`, `source` (optional rule source path), `required`, `scope`, `requires`, `argv`, `inputs`, `report`, `tests`, `findingExits`, `severity` (`error`/`warning`/`info`), `timeoutSeconds`, plus optional `metrics[]`, `attachments[]`, `remoteRequired`, `projectMetric`.

- `report` supports `"json-v1"` and the built-in Go format check `"gofmt-v1"`; `argv` must be a non-empty array with a non-empty first element; ordinary checks must have a non-empty `scope`.
- `"gofmt-v1"` (built-in `gofmt@1` adapter): `argv` must be `["gofmt","-l"]` (or a path to `gofmt` plus `-l`), `tests` must be `false`, and `metrics`/`attachments`/`projectMetric` must not be declared. Only `.go` files are expected/covered, never non-Go files, and no test counts or coverage are produced. The adapter passes explicit `.go` files from scope to `gofmt -l -- <files>` in bounded chunks; stdout paths must be relative or map back inside the snapshot. Unformatted files become file-level findings with `gofmt -w -- <path>` fix hints and overall exit 1; nonzero tool exit, syntax/IO errors, unparsable output or an empty Go scope are incomplete/exit 2 and never pass. When the tool itself exits normally, `childExit` is 0; exit 1 comes from xMochi's finding classification.
- A `projectMetric: true` independent project-wide gate item must use `scope: []` and must not declare `source`, `inputs`, `requires`, `tests`, attachments, or `findingExits`; it must have exactly one required metric with a unit and threshold. This marker does not represent file coverage and does not authorize uploads by itself.
- `attachments[]` are `{kind, name}` and declare required tool artifacts (such as coverage reports); `name` is a single safe filename.
- `metrics[]` are `{name, unit, required, op?, limit?}`; `op` supports only `gte`/`lte`, and `limit` is a canonical decimal string.

Check tools run from the isolated snapshot root and write the `json-v1` report to stdout. Required/optional report fields: `schema:1`, `complete`, `analysis`, `rule`, `version`, `tool`, `environment[]`, `covered[]`, `total`, `findings[]`, optional `tests{executed,skipped,failed}` and `metrics[]`. `total` must equal the length of `findings`; `covered` must not contain duplicates or out-of-scope paths; each `findings[]` entry has at least `path`, `severity`, `basis`, `fix`, and may carry `line`/`column`, `object`/`expression` (or compatible `signature`/`anchor`), `controlPath`/`context`, `syntaxEvidence`, `identityVersion`, and other identity evidence. A tool exit code listed in `findingExits` means a normal finding. Duplicate JSON keys, missing fields, invalid completeness markers, inconsistent test counts, or incomplete scope are never accepted as passing evidence.

### `trust.json`

The trusted policy lives in the protected state directory outside the workspace. Its shape is `{"schema":1,"projects":{...}}`; main fields per project:

| Field | Description |
| --- | --- |
| `root` | Absolute project root; must match the actual project root after normalization, not a subdirectory or another worktree |
| `producer` | Optional producer ID corresponding to `registry/<project>/<producer>.json` |
| `profile` | Trusted profile name (consistent with registration/profile) |
| `identityVersion` | Finding stable-identity rule version |
| `baselinePath` | Optional read-only formal baseline path; the CLI never writes it |
| `historyCommits` | Optional maintainer-approved array of full lowercase commit OIDs (40/64 hex); used only by `baseline propose`, not required by ordinary `check` |
| `checks.<id>` | Trusted check entry binding: `argv`, `tool`, `adapter`, `ruleDigest`, optional `toolIdentity`, `inputBinding`, `executionFiles`, `environment`, `dependencies`, plus stricter `severity`/`required`/`tests`/`timeoutSeconds`/`findingExits`/`attachments`/`metrics` |
| `checks.<id>.toolIdentity` | Optional actual executable identity: `path`/`realPath`/`mode`/`size`/`modTimeNanos`/`dev`/`ino`/`digest` (SHA-256); written for `gofmt-v1` and interactively confirmed `json-v1`, re-resolved and compared at every launch and before every Go chunk; path/content/mode replacement returns `untrusted_command` |
| `checks.<id>.inputBinding` | Optional workspace input binding map: project-relative path → `"<mode>:<sha256>"` (rule source, `source`, `inputs`, workspace-relative `argv` paths); pre-confirmation drift returns `plan_mismatch`, runtime checks use the actual materialized snapshot (staged mode uses index bytes, never live workspace); content/exec-bit/snapshot mismatch returns `untrusted_command` |
| `checks.<id>.scope` / `projectMetric` | New `json-v1` trust entries explicitly store config `scope` and `projectMetric` flag (project-level metrics store `projectMetric:true` and empty `scope:[]`) and require built-in `adapter` `json@1`; `check` rejects scope/flag drift; ordinary business-file content changes do not change authorization; old hand-written `json-v1` trust entries without new binding fields keep v0.3.0 legacy semantics (`adapter` may be any stable non-empty label such as `custom-json@1`); built-in `gofmt-v1` still strictly requires `gofmt@1` |

- The project configuration's `argv` must exactly match the trusted `argv`; the trusted policy can only tighten requirements, never weaken them.
- `adapter` is the trusted adapter identifier: `json@1` with `report:"json-v1"`, or `gofmt@1` with `report:"gofmt-v1"`; `ruleDigest` is a 64-character lowercase SHA-256 (interactive `init` uses the built-in rule digest for Go format checks and the rule source digest for `json-v1` when a source file exists); `tool` is the tool identifier (generated Go format checks use `gofmt@1`; existing `json-v1` checks bind the `tool` from their isolated report verification after consent).
- `scope` is an optional trusted-scope field (relative path array); `gofmt@1` checks require it to be non-empty and exactly match the project config `scope` set (drift triggers `untrusted_command`). Existing `json-v1` trust entries need no scope field and keep their original semantics.
- `executionFiles` is the protected execution manifest (keys are project-relative slash paths or absolute paths; values are 64-character lowercase SHA-256 of complete file bytes); it is **required only for `baseline propose`**, not for ordinary `check`. The manifest must cover the actual executable/interpreter/scripts/configuration dependencies and every path operand in `argv`; missing entries, digest drift, unknown roles, or directory operands return `untrusted_command` and stop execution. The manifest and file contents are re-verified before execution, reuse, and saving.
- `toolIdentity`/`inputBinding`/`scope`/`projectMetric` are optional additive fields: old hand-written `json-v1` trust entries without them remain compatible under v0.3.0 semantics; entries generated or re-confirmed by interactive `init` include them and re-check them at `check` launch, reuse decisions, and before Go chunks. Relative entry scripts are checked against the actual snapshot mode/digest (including staged index materialization, preserving explicit `./` root/subdirectory relative semantics; only bare tool names without path separators use PATH; Windows uses platform object/extension plus snapshot mode instead of POSIX 0111 bits, so matching `.exe` entries are accepted) and started from the snapshot path; the launch critical section fixes the resolved executable path/identity and re-verifies it before process start, and every startup early-return/error/cancel/success path releases the shared read lock exactly once. A latest trust producer differing from the frozen value or a missing/invalid corresponding registration rejects launch with `xmochi init` guidance. Tool identity or rule/script/entry mode/scope drift requires re-review via `xmochi init`; old authorization/receipts cannot be reused. Missing tools preserve existing trust/registry bytes and provide PATH guidance (a valid old receipt still reuses under the receipt contract even if the local tool is missing; a stale receipt reports `missing_tool` instead of a misleading generic `stale_report`).
- The read-only formal baseline (`baselinePath`) normally contains `schema/project/revision/checks[]`; entry identity uses path, object, expression, full control path, `identityVersion`, etc. `check` only reads it and never writes it; candidate files never take effect automatically.

`trust.json` example (replace root with the actual absolute path):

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

### Producer registration

Path: `<state>/registry/<project>/<producer>.json`; the structure is fixed and every field is required:

```json
{"schema":1,"project":"shop","producer":"local-runner","generation":1,"enabled":true,"checks":["refund"],"profile":"shop-v1","maxAgeSeconds":3600,"revokedRuns":[]}
```

- `generation` and `maxAgeSeconds` must be positive integers; `profile` is non-empty; `checks` lists the check IDs this producer may produce; `revokedRuns` lists revoked runs whose receipts cannot be reused.
- In plain TTY interactive `init`, confirming authorization creates/merges trust and this registration (defaults: producer `local-runner`, profile `xmochi-local-v1`, `generation: 1`, `maxAgeSeconds: 3600`). Valid existing entries are preserved idempotently with `generation`/`revokedRuns`/`maxAgeSeconds` and existing `checks`; only reviewed checks are merged. Disabled, profile-mismatched, wrong-name/identity-mismatched, corrupt, or unreadable registrations preserve original bytes/modes and are not auto-repaired (never auto-re-enabled, generation-reset, or rebuilt as an empty registration). Permissions are never loosened and other projects/checks are never removed.
- Receipts are sealed under `<state>/sealed/<project>/<producer>/<run>/<check>/` (containing `receipt.json`, `inputs.bin`, report, and artifacts; files are read-only).
- Receipt verification/reuse depends on registration `enabled`/`profile`/`generation`/`checks`/`maxAgeSeconds`/`revokedRuns`, receipt directory structure, digests, and input binding; any mismatch may return `untrusted_receipt` (do not always treat it as missing registration).
- Before scheduling any trusted check, `check` validates the current producer registration and `generation`/baseline consistency. Missing, unreadable, malformed, disabled, profile-, generation-, or checks-mismatched registrations block tool launch with the corresponding reason (`untrusted_receipt`, a parse reason, or `stale_report`) and an `items[].next` that shows the actual `<state>/registry/<project>/<producer>.json` path, the specific cause, and how to re-authorize with `xmochi init`; it does not execute first and report later, and never suggests loosening permissions. Valid receipts issued by another producer can be verified and reused first even without a local execution registration, while local producer execution still requires a valid registration.

### Protected state directories and permissions

Default locations (system environment variables can override the user config/cache roots):

| Purpose | macOS | Linux | Windows |
| --- | --- | --- | --- |
| State | `~/Library/Application Support/xmochi` | `${XDG_CONFIG_HOME:-~/.config}/xmochi` | `%APPDATA%\xmochi` |
| Cache | `~/Library/Caches/xmochi` | `${XDG_CACHE_HOME:-~/.cache}/xmochi` | `%LOCALAPPDATA%\xmochi` |

State layout: `trust.json`, `registry/<project>/<producer>.json`, `init-transaction.json` (in-flight init pre-images and rollback journal, normally absent), `sealed/...`, `plans/<project>/<run>.json`, `proposals/<project>/<id>.json` (and `<id>--<receiptDigest>.json`), `sonar/services.json`, `sonar/bindings/<project>.json`, `sonar/auto/<project>.json`, `sonar/facts/{ops,cred}/<project>/<service>/<key>/status.json` (optional read-only facts), `sonar/credentials/<project>/<service>/<key>.json`, `repos/<project>.json`, `locks/`, and `receipt-staging/`. The cache directory contains `runs/` scratch and `update-check.json` (automatic update cache).

Protection requirements:

- State and cache must be outside the workspace; path components must not be symlinks/reparse points; directories must not be writable by other users.
- On POSIX, directories are `0700` and files `0600` (credential files owner-only read/write); sealed receipt files are read-only `0444`. Do not `chmod 777` or put state inside the repository.
- On Windows, reparse points are rejected, protected ACLs are enforced (only the current user/SYSTEM/Administrators may write; credential files also require other principals cannot read), and child process trees are constrained. Do not place state in shared/public-writable directories.
- One state directory can contain multiple projects; when editing `trust.json` by hand, merge by project ID and do not overwrite other projects. Example scripts operate only inside their own isolated temporary HOME/state roots.

## Daily `check`

```sh
xmochi check                                  # default incremental
xmochi check --full
xmochi check --staged
xmochi check --base <REV>
xmochi check --recheck <RUN>
xmochi check --full --reuse <PATH>
xmochi --json check --full
xmochi check --remote-scan --scanner /abs/path/sonar-scanner [--remote-timeout 15m]
```

| Mode/option | Behavior |
| --- | --- |
| Default (incremental) | Uses the unique common ancestor of `target` and `HEAD` and computes net changes and conservative impact across committed/staged/unstaged/untracked layers; falls back to `full` with `scope.reason` for no Git (`no_git`), unborn branch (`unborn`), missing target (`missing_target`), shallow history (`shallow_history`), or multiple common ancestors (`no_unique_base`) |
| `--full` | Checks all expected objects and test requirements; does not require Git |
| `--staged` | Reads only Git index-object snapshots (plus HEAD; unborn branches use the empty tree), unaffected by unstaged workspace changes; non-Git returns `git_unavailable` |
| `--base REV` | Accepts only a single commit as base; resolution failure returns `invalid_base` with a scope object |
| `--recheck RUN` | Inherits the saved plan scope and pinned references, but still goes through normal authorization and reuse decisions and may return `source="reused"`; it does not guarantee restarting the tool. Missing/untrusted plan, changed trust digest, cross-worktree use, or project mismatch returns `invalid_plan`; missing base object returns `base_unavailable`; input changes during the check return `input_changed` |
| `--reuse PATH` | A lookup hint within the registered sealed root; does not bypass input/authorization/structure verification |
| `--remote-scan` | Explicitly authorizes one remote Scanner upload and gate readback; requires explicit trusted binding and service trust; `--scanner` is an absolute path and `--remote-timeout` is positive (default 15 minutes); unbound projects only run local checks |
| `--json` | Stdout contains exactly one JSON object; parse/usage errors emit only minimal public fields; process exit code matches JSON `exit` |

Range options (`--full`/`--staged`/`--base`/`--recheck`) are mutually exclusive; `--scanner`/`--remote-timeout` require `--remote-scan`.

Exit codes: `0` = `pass`; `1` = `violation`; `2` = `incomplete` (incomplete work, usage/configuration/authorization/cleanup/remote issues). Top-level `check` JSON fields: `schema/command/run/project/status/exit/reasons/scope/snapshot/baseline/remote/remoteRun/items` (usage errors without scope contain only public fields). `scope` has `requested/actual/baseArg/base/target/reason/changes/modules/impact`; `remote` has fixed eight fields `state/service/key/bindingRevision/trustRevision/reasons/observedAt/validUntil`; `remoteRun` has `state/gate/reasons/next/scannerVersion`.

When incremental mode has no changes or checkable objects, no tool runs: text output prints a notice that there are no incremental changes and suggests `xmochi check --full` for the first full check, JSON may include an optional top-level `notice` field, and items are `not_applicable`/`none`; `status:"pass"`/exit 0 here only means no incremental check ran, not that the first full check succeeded. Use `xmochi check --full` for the first full check.

- A running `check` reads `trust.json` and the relevant producer registration from one committed snapshot at initial preflight, every launch (including each `gofmt` chunk), reuse candidate verification, and before staging a receipt. The final short commit boundary holds the shared state-root read lock while confirming no active transaction/journal, re-checking latest trust and each pending/reused item's own producer registration (enabled/profile/generation/checks/revokedRuns and current-run revocation) and sealing staged receipts, fixing the authorization snapshot used for the final exit code. If a writer acquired the exclusive lock first, `check` returns `state_busy`, discards unpublished staging, seals nothing and cleans up; if `check` acquired the shared lock first it completes sealing under committed valid authorization and the writer enters afterwards. Late revocation before sealing cannot pass/seal; after sealing the next reuse is rejected by current registration. The shared lock coordinates cooperating writers only; direct external manual edits are not promised to be blocked by the lock, but later checks/recovery still verify bytes and permissions.

Built-in Go format checks (`report:"gofmt-v1"`):

- The adapter passes the actual `.go` files in scope to `gofmt -l -- <files>` in bounded chunks (never reads stdin, never invokes with no files, does not guess recursion), so `expected`/`covered` contain only those `.go` files and never non-Go files.
- Unformatted files become file-level findings (`path`, `severity:"error"`, `basis`, `fix` such as `gofmt -w -- main.go` or a safely escaped path); overall `status:"violation"`/exit 1 with `reason:"new_error"`. When `gofmt` itself exits normally `childExit=0`; exit 1 comes from xMochi's classification.
- Missing tool (`missing_tool`, with install/PATH next step), empty Go scope (`no_applicable_objects`), nonzero syntax/IO exit (`unexpected_exit` with a sanitized stderr summary), and unparsable or out-of-snapshot output (`invalid_report`) are all incomplete/exit 2 and never produce a pass.
- Valid executions are sealed and reused exactly like existing checks (`source:"reused"` + `receipt`); authorization, pre/post-launch rechecks, `validateReport` and `finalizeEvidence` are not bypassed.

Key `items[]` fields: `id/module/analysis/rule/version/required/tool/environment/expected/covered/input/state/source/receipt/producer/generation/childExit/tests/reason/next/counts/issues/metrics`.

- `state`: `clean`, `findings`, `incomplete`, `not_run`, `not_applicable`.
- `source`: `executed` (started the trusted tool this run), `reused` (legally reused a sealed receipt, with `receipt`), `none` (not executed; use `reason`/`next`), `sonar` (narrow equivalent remote evidence).
- `childExit`: tool process exit code; `counts`: `{existing,new,fixed,uncertain}`; `issues[]` contain `class/severity/path/line/column/object/basis/fix`.
- Overall `pass` may come from reuse; verify real execution via `source="executed"` and `childExit` (see the acceptance table in README).
- `--recheck RUN` inherits the original plan/scope and pinned references, but still goes through normal authorization and reuse decisions and **may still return `source="reused"`; it does not guarantee restarting the tool**: for example, fixing a violation back to exactly the same bytes as the first clean run and then running `--recheck` or a plain check may return `reused` (a legal reuse of the old receipt, with `receipt`), which does not prove the tool ran this time. To make a post-fix check actually execute, produce new logical input (for example changed content) and run `xmochi --json check ...`, then confirm the target item's `items[].source == "executed"` and `childExit` (`0` or a configured `findingExits` value); do not rely only on overall `pass`/exit `0`. `reused` is legal reuse with a `receipt` reference and is suitable for passing results, but it does not prove new execution.

Sealing, reuse, and read-only semantics:

- Each check copies the input snapshot into a private cache run area; it never runs in place and never brings `.git` into the copy; trusted tools run in an independent process group/tree with bounds on timeout, output, and JSON depth; timeout, cancellation, output limits, descendant leaks, and unconfirmed cleanup are incomplete (`timeout`/`output_limit`/`canceled`/`process_leak`/`cleanup_unconfirmed`).
- Valid executions atomically publish receipts under the registered root; the same project, environment, and input may be legally reused (`--reuse` is only a hint). Changes to input, HEAD/target/index during a run yield `input_changed` and discard affected conclusions.
- Historical classification uses rule version and stable identity (path, object, expression, control path, `identityVersion`) to distinguish `new`/`existing`/`fixed`/`uncertain`; missing identity evidence or control context returns `identity_uncertain` rather than guessing. The `baseline` field only reads the configured formal baseline; the CLI never writes a formal baseline.
- Common incomplete check reasons: `missing_entry` (configuration lacks entry), `missing_tool` (tool unavailable), `untrusted_command` (trust/root/entry/rule digest mismatch), `untrusted_receipt` (registration/receipt verification issue), `config_missing`/`no_checks`/config parse errors, `scope_incomplete`, `zero_tests`, `tests_missing`, `incomplete_report`, `missing_attachment`, `stale_report`, `duplicate_key`, `metric_missing`, `metric_unit_mismatch`, `metric_invalid_limit`, `baseline_unverified`, `remote_required`.

## `baseline propose`

```sh
xmochi baseline propose --history <REV> --check <ID>
xmochi --json baseline propose --history <REV> --check <ID>
```

- Only creates a **local candidate** for human review in private state `proposals/<project>/<id>.json` (evidence-bound versions are saved as `<id>--<receiptDigest>.json`); it does not write a formal baseline, candidates do not take effect, and ordinary `check` is unaffected.
- `--history` is resolved once and pinned to a full commit object ID; invalid/ambiguous/non-commit/unavailable objects return `invalid_history`. Historical commit snapshots are read only; configuration or code in history is never executed.
- The maintainer must declare `historyCommits` in the current project in `trust.json` (full lowercase 40/64-hex commit OIDs); an unlisted commit returns `history_unapproved`. This is the maintainer's endorsement of a verified earlier starting point; the CLI never infers it from time or diffs.
- Positive cases must provide `executionFiles` in the trusted policy for the check; missing/invalid/drifted entries or uncovered argv execution-file paths return `untrusted_command` and stop without starting the tool, reusing evidence, or writing a candidate.
- Re-collects evidence in an isolated copy through the current trusted entry (full `mode=full`), reusing the same report/metric/identity contracts; missing inputs return `missing_input`, missing required metrics return `metric_missing`, below-threshold returns `threshold_failed`, unprovable stable identity returns `identity_uncertain`, and source/parent drift returns `baseline_changed`.
- Candidate entries are aggregated by stable identity into one entry with `count`/`locations` (stable order, preserving duplicate positions), old/new partition digests, and workspace `changes[]`; failures return `problems[]` (`{code,module,check,path,next}`, with only redacted relative paths).
- Limitations: there is no formal baseline publishing, review, or recovery protocol; `check` only reads the configured formal baseline file and never uses a candidate in place of it; sharing across same-repository worktrees is not extended automatically.

## Sonar integration

Command overview:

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

### Offline registration and status

- `sonar list` shows locally registered services; `sonar status` computes fixed `remote` status and `auto` info. Registration, binding, revocation, status queries, and mapping themselves do not connect to services, read credentials, probe/scan, or upload.
- Recommended order: `sonar trust ID ORIGIN` → `sonar bind ID KEY` → `sonar status`. `ORIGIN` must be an HTTPS origin without embedded credentials/query/fragment (an optional path prefix is allowed); changing the address of an existing ID returns `origin_conflict`; after revocation, `revoked=true` and the revision increments.
- Bindings are unique per project; `bind` rejects sharing the same `(service,key)` across projects (`ambiguous_target`); `unbind` clears the binding and increments the revision; unknown service/project returns `unknown_target`/`config_missing`.
- `sonar status` may return top-level `pass`/0 while `remote.state="unbound"` or `auto.valid=false` (it only means the status query completed, not a remote pass). `remote` state priority and reasons: `ambiguous` (`ambiguous_target`) → `untrusted` (`trust_revoked`/`trust_missing`, with change reasons when provable) → `changed` (`binding_changed`/`trust_changed`/`identity_changed`) → `unbound` (`unbound`) → `unverified` (`binding_unverified`/`trust_unverified`/`clock_unverified`/`fact_conflict`/`fact_missing`/fact errors) → `unavailable`/`credential_missing`/`credential_invalid` (valid facts) → other unavailable facts. Output times are UTC.

### Credential files

Read only from the protected local path `<state>/sonar/credentials/<project>/<service>/<key>.json`, exactly matching the authoritative bound project/service/target key; no environment-variable search, adjacent identities, or other project/service records are used.

```json
{"schema":1,"project":"demo","service":"s1","key":"demo-key","identity":"<sonar-login>","scopes":["gate","scan"],"token":"<secret>"}
```

- Fields are fixed and parsed strictly (unknown/duplicate fields, symlinks/reparse points rejected); `schema` must be `1`; `scopes` must contain both `scan` (upload and run analysis; requires SonarQube project Execute Analysis permission) and `gate` (read tasks/gates; requires Browse permission); `identity` must equal the SonarQube submitter login.
- POSIX permissions are owner-only read/write (directories `0700`/files `0600`); Windows uses protected ACLs, rejecting ACEs that allow other principals to read, and conservatively rejects when it cannot safely parse. Missing, invalid, wrong-project, or insufficient-permission credentials fail immediately with bounds; no stdin reads, browser launches, or borrowed identities.
- Tokens never enter `argv`, URLs, terminal/JSON, diagnostics, ordinary logs, plans/receipts/caches, or local check child environments; they are passed only as `SONAR_TOKEN` in the environment of the Scanner child process for that run.

### Explicit scans and automatic upload authorization

**Explicit entry**: `check --remote-scan --scanner ABS [--remote-timeout DURATION]` keeps explicit authorization semantics; unbound projects run only local checks even with `--remote-scan` (`remoteRun.state="unbound"`); checks configured with `remoteRequired` exit 2 without a qualified remote result while preserving local items. `--scanner` must be the absolute path of the official SonarScanner CLI and its version is checked with `--version` before launch; `--remote-timeout` defaults to 15 minutes.

**Automatic upload authorization**: `sonar authorize ABS` requires the current project configuration, trusted project root, a valid binding, and a trusted service (no administrator privileges and no project-configuration change needed). It binds the project root, service/target key, binding/trust revisions, Scanner absolute real path and content SHA-256, and authorization revision in `<state>/sonar/auto/<project>.json`. Afterwards, ordinary `check` and `--recheck` upload automatically at most once per eligible run while the authorization is currently valid (record, binding/trust revisions, Scanner path/content, local trust policy, and shared worktree scope all match); the authorization stays enabled and can be reused by later eligible runs. When unconfigured, only project configuration/environment variables are present, or target/Scanner mismatch, there are zero credential reads, zero Scanner probes, and zero remote requests/uploads. `sonar unauthorize` increments the revision, disables automatic upload, and clears mappings; explicit `--remote-scan` is not invalidated by revoking automatic authorization. Automatic receipts are bound to the authorization digest, so old automatic receipts cannot be reused for current input after revocation or reauthorization.

**Scan and readback flow**: First perform a credential-free connectivity/routing probe to the trusted HTTPS origin (do not follow 301/302/303/307/308, do not change paths, do not follow logins), then verify the project key on the fixed origin with credentials; then start Scanner with the fixed project key in an independent snapshot/fresh working directory, trusting only `projectKey`/`serverUrl`/`ceTaskId` from this run's report; poll `/api/ce/task` only by that `ceTaskId`, requiring matching task/project/submitter, `SUCCESS`, and an `analysisId`; query `/api/qualitygates/project_status` only by that `analysisId`, never falling back to `latest` or querying the gate by `projectKey` alone. Task failure/cancellation/timeout, mismatched responses, missing `analysisId`, or unknown gate status block and exit 2; a real gate `ERROR` exits 1.

**Authorization and security boundaries**: When local authorization is invalid, bounded failure occurs before reading credentials, starting Scanner, or networking (`untrusted_command` etc.); input snapshot, local authorization, binding/trust/authorization/mappings, and credential reference are re-verified before/after scan, polling, readback, sealing, and final judgment; changes cancel old tasks, do not publish staged receipts, clear old gates, and exit 2. `remoteRun` contains only fixed status enums and safe reason codes, never server diagnostics/identities/tokens. Common remote reasons: `scanner_missing`/`scanner_invalid`/`scanner_version_failed`/`scanner_failed`/`scanner_timeout`/`scanner_report_missing`/`scanner_report_invalid`/`scanner_report_mismatch`, `credential_missing`/`credential_invalid`/`credential_forbidden`/`credential_changed`, `portal_redirect`/`portal_auth_required`/`portal_login_page`, `connection_failed`/`remote_timeout`, `project_unverified`, `task_failed`/`task_canceled`/`task_timeout`, `analysis_missing`/`gate_unknown`, `remote_gate_failed`, `authorization_changed`/`remote_authorization_missing`/`remote_authorization_invalid`/`scanner_changed`/`binding_changed`/`trust_changed`/`trust_revoked`/`untrusted_command`/`input_changed`/`cleanup_unconfirmed`/`process_leak`/`unsupported_coverage_format`, `remote_required`.

**Project Analysis Token limitation**: A Project Analysis Token alone may receive 403 during project preflight (`/api/components/show`); this version does not bypass 403, switch identities, or fall back to lower-permission probes. A project-scoped user token with `Browse` + `Execute Analysis` permissions on the target project is recommended (non-administrator is sufficient). Local `scopes` is a local declaration and does not replace server-side authorization.

### Narrow equivalence mappings and coverage handoff

`sonar map CHECK SONAR_METRIC_KEY UNIT` accepts only an independent project-wide gate single-metric item declared with `projectMetric: true` and `scope: []` (no `source`/`inputs`/`requires`/tests/attachments/`findingExits`, exactly one required metric with unit and threshold); the mapping binds the check semantic digest, local metric name, Sonar metric key, unit, threshold precision, `scope=project`, and authorization revision, and requires an enabled automatic authorization. `sonar unmap CHECK` removes the mapping. Ineligible shape returns `ineligible_check`; mismatched unit/invalid metric key returns `invalid_target`; missing automatic authorization returns `remote_authorization_missing`.

At runtime, Sonar evidence replaces that item only when all of the following hold:

- This is a full project run (`scope.actual="full"` with no incremental or historical baseline), and there is a unique CE task → `analysisId` → quality gate condition for this run (not ignored, no duplicates/ambiguity);
- That condition's `metricKey`, comparator direction (local `gte` maps to Sonar `LT`; local `lte` maps to `GT`), `errorThreshold`, and exact decimal comparison result for `actualValue` match the condition and gate state;
- When matched, `source="sonar"`, `metrics[].source="sonar:<metricKey>"`, `expected=[]`, `covered=[]` (never copied into file coverage), zero local tool invocations, and no local receipt.

For any missing condition, mismatch, ignored condition, duplicate/ambiguity, unselected/changed mapping/authorization, or incomparable value, the conservative path applies: execute locally or legally reuse under the existing receipt contract. Checks requiring file coverage, rule semantics, historical baselines, findings, mixed/multi metrics, custom analysis, artifact producers, or dependent artifacts always run locally or legally reuse; they are never skipped because a project-wide gate matched; no general Sonar equivalence is claimed. A real gate `ERROR` exits 1 even if local checks are green; missing required evidence exits 2.

**Same-snapshot coverage artifact handoff**: Local build/test/coverage items with declared attachment `kind` run or legally reuse before the scan; their verified current-run artifact bytes are written to the sibling directory `coverage-handoff/` under the same private run directory (outside the source tree and Scanner working directory, cleaned with the run scratch); only the actual materialized file list from this snapshot and the handoff digest are used, never old workspace files or previous residue. Supported explicit `kind` values:

- Generic XML: `coverage`, `coverage-generic`, `coverage-generic-xml`, `coverage-xml` → `-Dsonar.coverageReportPaths=`
- JaCoCo XML: `coverage-jacoco`, `coverage-jacoco-xml`, `jacoco`, `jacoco-xml` → `-Dsonar.coverage.jacoco.xmlReportPaths=`
- JS/TS LCOV: `coverage-lcov`, `lcov`, `coverage-javascript-lcov`, `javascript-lcov`, `coverage-js-lcov`, `js-lcov` → `-Dsonar.javascript.lcov.reportPaths=`

Multiple files of the same format are comma-joined; any other format starting with `coverage`/`jacoco`/`lcov` that is not listed must return `unsupported_coverage_format` and block the upload (zero Scanner/remote requests); never silently pass it as generic XML.

## Same-repository multiple worktrees

```sh
xmochi repo authorize
xmochi repo status
xmochi repo revoke
```

- Complete local `trust.json` and one local check at the original trusted root first; `.xmochi/project.json` is shared through Git; optional public `sonar: {service, key}` carries only the public target, never credentials, and does not authorize anything by itself.
- `repo authorize` explicitly grants sharing in a Git repository where the current project configuration exists, writing protected `<state>/repos/<project>.json` bound to the project, original trusted root, normalized real path and real directory identity of the Git common directory (device+inode on Linux/macOS; normalized common-directory identity on Windows), enabled state, and revision. Both current root and trusted root must be Git-registered worktrees of the same repository (verified via Git top-level and bidirectional `.git`/`worktrees/.../gitdir`/`commondir` registration).
- After authorization, every registered worktree of the same repository containing the same project configuration (including `git worktree add` worktrees created later) can run `check` directly, sharing the trusted check execution boundary and automatic upload authorization (requires explicit `sonar authorize`); each worktree has its own workspace snapshot, index/artifacts, receipts, and plans; receipts are not discovered/reused across worktrees, and `--recheck` across worktrees returns `invalid_plan`. Shared scope does not extend to `baseline propose`, formal baseline, or remote history writes.
- Not inherited: independent clones (different common-directory identity), copied ordinary directories/non-Git configurations, fake `.git` pointers, or old single-root configurations without `repo authorize`; in a worktree, a public `sonar` target not matching the authoritative binding, changed check command/rule digest, or mismatched trust policy returns `untrusted_command` without running local tools, reading credentials, probing Scanner, or making network requests/uploads.
- When a repository authorization record exists, automatic upload authorization must bind the current repository's real identity and non-reusable revision; re-running `repo authorize` increments the revision and invalidates old automatic authorization (same for the main root and sibling roots), requiring a fresh `sonar authorize`. `repo revoke` first atomically disables the authoritative record and increments its revision, then revokes the automatic authorization record (clears mappings/increments revision); even if secondary cleanup fails, the authority is disabled and no root can use old automatic uploads (output `authorityRevoked`/`autoRevoked`/`cleanupError` reports the result). The original trusted root's single-root local trust remains valid and can still use explicit `check --remote-scan` if its local authorization is valid.
- Errors: non-Git/no registered worktree/unavailable returns `repo_unavailable`; current and trusted roots in different repositories return `repo_mismatch`; `repo revoke` without a repo authorization record returns `repo_authorization_missing`; invalid shared target etc. returns `untrusted_command`; top-level `repo status` `pass`/0 only means the query completed, so inspect `authorization.valid`/`currentWorktree.valid`/`auto.valid`.

## Error recovery (additional detail)

In addition to the common table in README, the following lists more reason codes and recovery directions by stage. Prefer `xmochi --json ...` for stable fields. Do not "fix" issues by loosening permissions, forging trust/registry, copying unknown receipts, or disabling verification.

| Stage/reason code | Meaning and recovery |
| --- | --- |
| `usage_error` (2) | Wrong arguments/subcommand/mutually exclusive options; fix according to `xmochi help` and the command forms in this guide. |
| `invalid_project` / `project_required` / `identity_conflict` / `plan_mismatch` / `write_failed` | `init` project ID invalid/missing/attempting to rewrite an existing identity/digest mismatch/write failed; fix and preview/apply again; `plan_mismatch` and conflicts write no file. |
| `config_missing` / `no_checks` / `invalid_json` / `invalid_value` / `missing_field` / `duplicate_key` / `unsupported_schema` / `unsupported_adapter` | `.xmochi/project.json` or policy/report JSON missing, failing strict parsing, invalid values, or unsupported schema/adapter; fix per `reasons`; supported report adapters are `json-v1` and built-in `gofmt-v1`. |
| `missing_entry` / `missing_tool` / `untrusted_command` | Project configuration lacks an entry, the tool is not executable, or the protected policy outside the workspace/root/argv/rule digest mismatches. `next` names the missing fields, the actual protected `trust.json` path, the argv/scope to approve, and the `xmochi init` guidance; missing tools name the tool/PATH and are never auto-installed. Have the maintainer repair/complete it outside the workspace; do not loosen permissions or copy the demo. For shared worktrees, confirm `repo authorize` at the original trusted root. |
| `untrusted_receipt` / `stale_report` / `baseline_unverified` | Receipt or formal baseline structure/digest/input binding untrusted, stale, or registration mismatch (see `untrusted_receipt` in README). Missing/invalid/disabled registrations block before execution and show the actual `registry/<project>/<producer>.json` path and cause; check consistency with trust/project configuration, permissions, and path safety, or run interactive `xmochi init` to re-authorize; re-run through the current trusted entry to obtain a fresh receipt; do not copy receipts or disable verification. |
| `no_applicable_objects` / `unexpected_exit` / `invalid_report` (Go format checks) | The Go format scope has no `.go` files, `gofmt` exits nonzero (for example syntax/IO errors), or output is unparsable/out of snapshot; follow `next` to fix scope, Go files, or the tool entry; never treat it as a pass. |
| `state_busy` | A concurrent `init` transaction/exclusive lock or pending journal exists in the state root; a `check` failing at the final boundary discards unpublished staging, seals nothing and stops later tools; default `init` preview/refusal detects it read-only and suggests `xmochi init --recover` or explicit interactive recovery; no half-authorized state is observed or executed. |
| `rollback_conflict` | Recovery found a journal target whose current bytes/mode match neither this transaction's old value nor its written new value (external modification or newer transaction); the journal is kept and recovery stops without overwriting external updates; maintainers should review and retry `xmochi init --recover`. |
| `timeout` / `output_limit` / `process_leak` / `cleanup_unconfirmed` / `canceled` | Tool timeout, output limit, unreaped descendant processes, unconfirmed run-copy cleanup, or cancellation; fix hangs/descendants and retry; cleanup issues block remote uploads. |
| `scope_incomplete` / `zero_tests` / `tests_missing` / `incomplete_report` / `missing_attachment` / `metric_missing` / `metric_unit_mismatch` / `metric_invalid_limit` / `threshold_failed` | Coverage/tests/completeness/attachments/metric controls unsatisfied; provide real execution evidence and correct units/thresholds; `threshold_failed` is a blocking violation (exit 1), the others are typically incomplete (exit 2). |
| `input_changed` / `invalid_plan` / `base_unavailable` / `invalid_base` / `git_unavailable` / `git_error` / `index_invalid` / `index_conflict` | Input or references changed during the check, original plan/base unavailable, staged mode without Git, or Git object/index errors; re-check after inputs stabilize, regenerate the plan when needed; do not reuse old gates. |
| `invalid_history` / `history_unapproved` / `missing_input` / `identity_uncertain` / `baseline_changed` | `baseline propose` history starting point invalid/unapproved, historical input missing, identity evidence insufficient, or source drift; after maintainer review, complete `historyCommits`/`executionFiles` or fix diagnostics and regenerate the candidate. |
| `ambiguous_target` / `binding_unverified` / `trust_missing` / `trust_revoked` / `untrusted` / `unverified` / `unavailable` / `credential_missing` / `credential_invalid` / `credential_forbidden` / `credential_changed` | Sonar local binding/trust/fact/credential issues; use `sonar list`/`sonar status` and the order above to repair registration, credential scope/permissions/ACL, or re-register; on 403 switch to a project-scoped user token; do not bypass or borrow identities. |
| `portal_redirect` / `portal_auth_required` / `portal_login_page` / `connection_failed` / `remote_timeout` / `project_unverified` / `invalid_response` / `sonar_unavailable` | Origin/path prefix is not SonarQube itself, network failure, timeout, project key/credential mismatch, or invalid response; verify trusted origin, routing, and network and explicitly retry; no redirects are followed and no credentials are forwarded. |
| `scanner_missing` / `scanner_invalid` / `scanner_version_failed` / `scanner_version_unverified` / `scanner_start_failed` / `scanner_failed` / `scanner_timeout` / `scanner_report_missing` / `scanner_report_invalid` / `scanner_report_mismatch` / `scanner_changed` | Scanner path/configuration/version/run/report issues; provide the official SonarScanner CLI absolute path via `--scanner` and a Java environment, verify permissions/output and retry; in-flight changes cancel the run and require a fresh initiation. |
| `task_failed` / `task_canceled` / `task_timeout` / `analysis_missing` / `gate_unknown` / `remote_gate_failed` / `submission_mismatch` / `submission_unverified` / `task_unverified` | Sonar server task/analysis/gate could not be verified or failed; task failure/unknown gate/timeout exit 2; a real gate `ERROR` exits 1 (`remote_gate_failed`); fix and re-run. |
| `remote_authorization_missing` / `remote_authorization_invalid` / `authorization_changed` / `binding_changed` / `trust_changed` / `trust_revoked` / `identity_changed` / `unsupported_coverage_format` | Automatic authorization/mapping/binding/trust became invalid during the run, or coverage attachment format unknown; check `sonar status`/`auto.valid`, re-run `sonar authorize`/`sonar map`, or use a supported coverage kind; unknown formats block upload. |
| `remote_required` | Configuration requires a remote result but this run did not obtain qualified remote evidence; check binding/credentials/Scanner/remote status and retry; do not treat local results as satisfying remote-required checks. |
| `repo_unavailable` / `repo_mismatch` / `repo_authorization_missing` | Current directory is not a usable registered worktree, not the same repository as the trusted root, or `repo authorize` has not been run; confirm Git registration at the original trusted root and run `repo authorize`; independent clones/copied directories do not inherit. |
| `incomparable_version` / `unsupported_platform` / `no_release` / `release_fetch_failed` / `invalid_release` / `asset_unavailable` / `download_failed` / `checksum_invalid` / `checksum_mismatch` / `invalid_asset` / `replace_failed` / `update_failed` | Explicit `update` cannot compare versions/unsupported platform/no formal Release/download or checksum failure/replacement failure; pre-replacement failure preserves the old installation; POSIX post-replacement failure attempts rollback and reports restored only after success, while rollback failure distinguishes confirmed valid backup, confirmed missing backup, and unknown state (only a confirmed valid backup gets its absolute path and safe recovery steps: an exact-target single-rename command via `perl` when available, or backup retention with manual inspection steps and no unsafe `mv` fallback when unavailable; directory/unknown target gets no direct restore), and Windows keeps its existing rollback and old-backup-path wording; check network or use a formal Release build and retry; installer failures also preserve the old installation. |

## Upgrade details

- Installer scripts: re-run `install.sh`/`install.ps1` to upgrade to the latest formal Release; replacement happens only after checksum and archive verification. Failure (download/checksum/archive/permissions/in-use) preserves the existing binary.
- Explicit update: `xmochi update` replaces the currently running executable path only when the latest formal version is newer and verification passes. On POSIX it keeps a backup and attempts rollback on post-replacement content/metadata/permission verification failure, reporting restored only when rollback succeeds. On rollback failure it distinguishes confirmed valid, confirmed missing, and unknown backup state: only a confirmed valid file gets its absolute path; when the target is regular or missing and `perl` is in PATH, it gets a POSIX-shell single-quoted command that calls `perl`'s built-in `rename` on the exact target path (a target that becomes a directory makes the real rename fail without moving the backup, and failure does not exit the caller shell; when `perl` is unavailable there is no unsafe `mv` fallback and the backup is kept with manual inspection/restoration steps); a missing backup is not reported as kept and has no restore source; an unknown state gives only paths and inspection steps; a directory or unconfirmable target gets no direct restore. Successful updates call cleanup once and return no warning on confirmed removal, a path-bearing warning on confirmed residue, or an unknown-state warning that says it cannot be confirmed with the path to check (never claiming retained or deleted). Retries do not delete a retained backup, and re-updating succeeds after manual restore. **Version boundary: the first update initiated by a v0.4.0 binary still runs the old v0.4.0 logic; this fix takes effect only after a fixed binary is running.** On Windows, updating a running self keeps the existing rename-backup/rollback behavior; if success leaves an in-use old backup that cannot be deleted, it returns the existing pending-cleanup `warning` and keeps `.xmochi-old-*` for manual deletion after exiting `xmochi` (the POSIX tri-state probing, absolute paths, and `perl`/exact-rename guidance do not apply).
- Automatic notices: interactive mode queries public Release metadata at most once every 24 hours and never auto-installs; disable with `XMOCHI_NO_UPDATE_CHECK=1`. Cache corruption, permission problems, or network failures are silently skipped and do not alter the original command's exit code or stdout.
- State compatibility: upgrades do not rewrite existing `trust.json`/`registry`/sealed receipts; if old rules or receipt bindings are stale, re-run per error recovery to obtain current evidence.

## Platform native verification boundary

Facts verifiable from the public repository:

- CI (`.github/workflows/ci.yml`) runs `go build ./...`, `go vet ./...`, and `go test ./... -count=1` on `ubuntu-latest`, `macos-26-intel`, and `windows-latest` (15m test timeout on macOS/Windows), checks `install.sh` syntax and `install.ps1` parsing, and cross-builds/verifies six release assets with `scripts/release`.
- The release workflow (`.github/workflows/release.yml`) builds and verifies the six assets on a formal `vX.Y.Z` tag, then publishes a formal Release with `checksums.txt`; it refuses to modify an existing Release and cleans up the draft on failure.
- The official installer scripts and [examples/quickstart.sh](../examples/quickstart.sh) / [examples/quickstart.ps1](../examples/quickstart.ps1) passed native testing with the official v0.3.0 release on **macOS arm64, Ubuntu x86_64, and Windows x64 (PowerShell 5.1)**; **PowerShell 7, `darwin/amd64`, `linux/arm64`, `windows/arm64`**, and the real Sonar/Scanner/credentials/update-network paths were not natively verified. This guide does not claim that all platforms were natively verified.
- Go format checks rely on an executable `gofmt` on the host `PATH` (Go toolchain); nothing is auto-installed or downloaded. It checks only Go formatting and does not claim tests or coverage; other languages/test/coverage checks still use existing `json-v1` checks or manual configuration.
- Other build targets (`darwin/amd64`, `linux/arm64`, `windows/arm64`) are built and verified for archive/checksum/embedded version by the release flow; this update did not run them natively. Windows behaviors such as read-only backup cleanup, credential ACLs, paths/reparse points, and Job Objects are outside quickstart coverage; check actual Windows output and CI/boundary tests; report issues with minimal redacted information per [CONTRIBUTING.md](../CONTRIBUTING.md).

## Agent Skill

This repository ships an official Agent Skill at `skills/xmochi/` (entry [`skills/xmochi/SKILL.md`](../skills/xmochi/SKILL.md), on-demand references in `references/`, minimal adapter example in [`examples/shellcheck/`](../skills/xmochi/examples/shellcheck/README.md)). It is independent of other projects and ships no automatic installer; install the `xmochi` CLI first as described in [Installation, upgrades, and uninstall](#installation-upgrades-and-uninstall).

### Install for an Agent

Copy or symlink the complete `skills/xmochi/` directory to the target location, keeping the skill directory name and `SKILL.md` intact (copy or create the link yourself; the first version provides no automatic installation command):

| Agent | Project location | User location | Notes |
| --- | --- | --- | --- |
| Pi | `.agents/skills/xmochi/` or `.pi/skills/xmochi/` | `~/.agents/skills/xmochi/` or `~/.pi/agent/skills/xmochi/` | Alternatively load explicitly with `pi --skill <path to skills/xmochi>`. The Pi 1.12.0 isolated loader was verified to discover it; project `.agents/skills` is searched upward to the repository root. |
| Codex CLI | Repository `.agents/skills/xmochi/` (searched from the current directory up to the repository root) | `$HOME/.agents/skills/xmochi/` | Codex CLI 0.180.0 was verified to discover and list the project skill. The default list may show only names; use `$xmochi` explicitly if needed. |
| Claude Code | `.claude/skills/xmochi/` | `~/.claude/skills/xmochi/` | Symlinked skill directories are supported. A Claude Code 2.1.358 startup loader log was verified to discover the project skill. Claude Code's documentation does not list `.agents/skills` as a loading location, so do not use that path instead of `.claude/skills`. |

Loading was verified only in isolated loaders on macOS arm64 with the versions above; skill discovery, selection, and automatic triggering may differ across hosts and versions, and this version does not claim that all hosts trigger automatically; automatic triggering in real model conversations, other host versions, and Windows/Linux were not verified. Copy or link the whole directory (including `references/` and `examples/`); if not loaded automatically, use the host's explicit skill entry point.

### Invocation and behavior

Once loaded, ask your agent “帮我接入 xMochi” (or “help me integrate xMochi”). The Skill will:

1. **Statically inventory the whole repository first**: existing lint/format/test/coverage rules, build/test commands, CI, scripts, and ignored directories, with relative-path evidence and actual coverage boundaries, summarized as “reusable / needs minimal adapter / missing / recommendations”. This phase runs no project commands and writes no files.
2. **Wait for your explicit approval**, then incrementally write `.xmochi/project.json` and minimal adapter scripts without overwriting existing configuration, changing CI, thresholds, or business code by default, or installing dependencies.
3. Have you run `xmochi init` in a real terminal to review. For a pure config-template plan the first screen shows a summary and the prompt `生成配置模板？[y/N]（v 查看详情）`: `v`/`view`/`查看` only displays the full plan without confirming or writing, and `y`/`yes` (or legacy aliases `s`/`skeleton`) only generates a config template without authorization, probing, or running tools; it then reports “not ready”, and you must complete the configuration and rerun `init` to review authorization. With authorizable checks or mixed plans, the detailed review still applies and only a complete `y`/`yes` line writes/updates configuration and trust registration and probes as needed; the agent does not type confirmation for you or hand-edit trust/registry, and any probe is kept separate from the formal check.
4. Verify actual execution/reuse, `expected`/`covered`, test and coverage evidence, and gaps using `xmochi --json check --full` and rechecks; if an active Sonar auto-upload authorization is found or cannot be ruled out, it pauses and reports instead of uploading or reading credentials.

See [`skills/xmochi/examples/shellcheck/README.md`](../skills/xmochi/examples/shellcheck/README.md) for the minimal adapter example and measured results.

## Related documents

- [README (English)](../README.en.md) / [README（简体中文）](../README.md)
- [Contributing](../CONTRIBUTING.md)
- [Code of Conduct](../CODE_OF_CONDUCT.md)
- [Security reporting](../SECURITY.md)
- [Changelog](../CHANGELOG.md)
