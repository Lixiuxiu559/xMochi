# xMochi (墨尺)

[简体中文](README.md) | English | [Usage guide](docs/usage.en.md)

xMochi runs your project's existing code checks locally and helps you find problems introduced or fixed by this change.

## Installation

macOS / Linux:

```sh
curl -fsSL https://raw.githubusercontent.com/Lixiuxiu559/xMochi/main/install.sh | sh
```

Windows (PowerShell 5.1+):

```powershell
powershell -c "irm https://raw.githubusercontent.com/Lixiuxiu559/xMochi/main/install.ps1 | iex"
```

Go and manual directory creation are not required; if your terminal cannot find `xmochi`, follow the installer's PATH hint and run `xmochi version` to confirm. Installer sources: [install.sh](install.sh) / [install.ps1](install.ps1); see [Installation, upgrades, and uninstall](docs/usage.en.md#installation-upgrades-and-uninstall) for review and installation steps.

## Quick start

In an interactive terminal at the project root:

1. Run `xmochi init`: review the scan results, command, scope, tool identity, and write plan, then enter `y`/`yes` (default No; rejection, EOF, or Ctrl-C writes nothing). It creates `.xmochi/project.json` and registers trust/authorization in the protected local state directory.
2. Run `xmochi check --full` for the first full check, which actually runs the authorized checks.
3. Run `xmochi check` for daily incremental checks; with no incremental changes it runs no tools. Use `--full` for the first check or after changing configuration.

Upgrade with `xmochi update`. Uninstall with `xmochi uninstall` (after interactive confirmation it removes only the current executable and keeps user data; after confirming the shared impact, `xmochi uninstall --purge` also removes provably xMochi-owned local state and cache). See [Uninstall and cleanup](docs/usage.en.md#uninstall-and-cleanup).

## Checks and how they are provided

The only built-in check in this version is Go formatting. Other checks are not auto-discovered or built in; project tools/scripts must emit a `json-v1` report:

| Check | Provided by / report | How to enable and boundaries |
| --- | --- | --- |
| Go formatting (`gofmt -l`) | Built-in `gofmt-v1` adapter (`gofmt@1`) | When the project is recognized as a Go module, `scope` contains `.go` files, and `gofmt` is on local `PATH`, interactive `xmochi init` generates `root-gofmt` and asks for authorization; it checks only `.go` files and does not replace tests or coverage. With no `.go` files it generates no such check and offers only an editable skeleton; missing `gofmt` is not installed automatically. |
| Project rules, lint, tests, coverage | A project tool/script emitting a `json-v1` report | Configure a `checks[]` entry in `.xmochi/project.json` with `argv`, `report:"json-v1"`, `scope`, `required`, `tests`, `findingExits`, etc.; declare rule/script dependencies with `source`/`inputs`; test counts come from the report's `tests`, metrics from `metrics`, and artifacts from `attachments`. Unconfigured commands are never run, and tools or tests/coverage are not automatically configured as checks or generated. `xmochi init` only shows read-only Checkstyle/ESLint clues; it generates no checks, runs no tools, installs nothing, and writes no authorization. |
| SonarQube | Optional external integration: SonarScanner, trusted service/binding, local credential file, and separate authorization | First run `sonar trust ID ORIGIN` and `sonar bind ID KEY` and place an owner-only protected credential file; then `sonar authorize /abs/sonar-scanner` to allow ordinary `check` to upload automatically on each eligible run (at most once per eligible run), or run `check --remote-scan --scanner /abs/sonar-scanner` explicitly. It uploads and reads back the CE task and quality gate; without trust, authorization, or a valid credential it does not upload. See [Sonar integration](docs/usage.en.md#sonar-integration). |

See [Main `.xmochi/project.json` fields](docs/usage.en.md#main-xmochiprojectjson-fields) for all configuration fields and the `json-v1` report contract.

## Check modes

| Command | Behavior |
| --- | --- |
| `xmochi check` | Default incremental mode: uses the merge base of configured `target` and `HEAD`, selecting checks from the four layers of committed/staged/unstaged/untracked net changes and impact; falls back to a full check with `scope.reason` when Git or the target is missing/unresolvable; runs no tools when there are no incremental changes. |
| `xmochi check --staged` | Checks only the Git index snapshot relative to `HEAD`, unaffected by unstaged worktree edits; returns `git_unavailable` outside Git. |
| `xmochi check --full` | Full-scope check independent of Git increments; use it for first-time setup and to verify changed configuration/authorization. |
| `xmochi check --base REV` | Checks against one specified commit as the base. |
| `xmochi check --recheck RUN` | Reuses the saved plan's fixed range, but still revalidates authorization/input and may legally reuse receipts. |
| `xmochi check --full --reuse PATH` | Uses a sealed receipt path as a reuse hint without bypassing input/authorization validation. |
| `xmochi check --remote-scan --scanner ABS [--remote-timeout D]` | Explicitly runs one Sonar Scanner upload and quality-gate readback; requires a trusted service and project binding. |

`--json` may appear anywhere in the command line and emits one single-line JSON object; exit codes are `0` pass, `1` violations, `2` incomplete or usage/authorization problems. See [Daily `check`](docs/usage.en.md#daily-check).

## Configuration quick start (`.xmochi/project.json`)

The file lives at `.xmochi/project.json` in the project root and is strict JSON managed with the project. This minimal runnable example is what `xmochi init` generates for a Go project, with `scope` changed to `["src"]` and `target` set to `"HEAD"` (the original generated defaults are `scope:["."]` and `target:null`):

```json
{
  "schema": 1,
  "project": "demo",
  "target": "HEAD",
  "modules": [
    {
      "id": "root",
      "root": ".",
      "dependsOn": []
    }
  ],
  "checks": [
    {
      "id": "root-gofmt",
      "module": "root",
      "analysis": "Go",
      "rule": "gofmt",
      "version": "1",
      "required": true,
      "scope": [
        "src"
      ],
      "argv": [
        "gofmt",
        "-l"
      ],
      "report": "gofmt-v1",
      "tests": false,
      "findingExits": [],
      "severity": "error",
      "timeoutSeconds": 120
    }
  ]
}
```

Prerequisites: a `go.mod` at the project root, `.go` files under `src/`, and `gofmt` on local `PATH`. With `scope` set to `["src"]`, only Go files under `src/` are checked; `main.go` and other directories are not covered. With `target` set to `"HEAD"`, daily `check` examines changes relative to `HEAD` (when `target` is absent or unresolvable, it falls back to a full check and reports `missing_target`). To connect custom rules, lint, or test tools, add a `checks` entry with `argv` and `"report": "json-v1"` plus `scope`, `tests`, etc.

Actual flow after editing configuration:

```sh
xmochi init          # review updated command, scope, tool identity; enter y/yes to update authorization/registration
xmochi check --full  # verify actual execution (Go formatting runs gofmt -l)
xmochi check         # daily incremental checks
```

If `xmochi init` only generates a skeleton (for example, the project has no authorizable built-in check, or you choose `s`/`skeleton`), it authorizes no checks and exits `2` as incomplete; you cannot check directly yet. Fill in `argv`, `report`, and rule/input details, rerun `xmochi init` to review and confirm, then run `xmochi check --full`. See [Maintainer one-time setup](docs/usage.en.md#maintainer-one-time-setup) for more fields, the `json-v1` report contract, trust policy, and Sonar configuration.

## Agent Skill

This repository ships an official Agent Skill. Ask your agent “帮我接入 xMochi” (or “help me integrate xMochi”): it first performs a read-only inventory of the project's existing rules, build/test/coverage setup, CI, and scripts, then summarizes what is reusable, what needs a minimal adapter, what is missing, and recommendations. Only after your approval does it incrementally create `.xmochi/project.json` and minimal adapter scripts. You still review and confirm authorization by running `xmochi init` in a real terminal: the pure config-template summary and detail view (`v`/`view`/`查看`) or config-template generation are not authorization confirmation (`y` only writes a template without authorization or probing); with authorizable checks, only a complete `y`/`yes` line registers trust and probes as needed. The agent then verifies actual execution and coverage with `xmochi check --full` and rechecks. It does not auto-install tools, change CI/thresholds/business code by default, bypass CLI confirmation, upload data, or read credentials.

See the [Usage guide](docs/usage.en.md#agent-skill) for detailed installation, host loading paths, and usage instructions.

## Documentation and community

[Usage guide](docs/usage.en.md) · [Contributing](CONTRIBUTING.md) · [Code of Conduct](CODE_OF_CONDUCT.md) · [Security reporting](SECURITY.md) · [Changelog](CHANGELOG.md) · [Releases](https://github.com/Lixiuxiu559/xMochi/releases) · [MIT License](LICENSE)
