# Changelog

Notable changes to xMochi. Dates are formal GitHub Release publication dates (UTC). Release notes for the published tags were minimal; the entries below summarize the corresponding tagged changes in this repository.

## Unreleased

### CLI

- Added interactive `xmochi init` in a plain TTY: it displays exact commands, scopes, tools/adapters and absolute output paths, requires explicit confirmation (default No), and writes project config plus protected trust/registry atomically with rollback; non-TTY/`--json`/`--preview`/`--apply` behavior is unchanged.
- Added the built-in Go format check (`report: "gofmt-v1"`, adapter `gofmt@1`): explicit Go files are passed to `gofmt -l` in bounded chunks, findings are reported with file paths and `gofmt -w -- <path>` hints, and coverage includes only actually checked `.go` files (never tests or coverage claims). Existing json-v1 checks and scopes are preserved.
- `check` now blocks missing, invalid or disabled producer registration before tool execution and gives actionable next steps for trust, registry, entry, tool and Go format errors; added subcommand help and root usage examples.

### Documentation

- Rewrote `README.md` and `README.en.md` for current formal Releases, with two first-use paths, isolated example scripts, `init`/`check` status semantics, authorization recovery, and discoverable Sonar/worktree sections.
- Added `docs/usage.md` and `docs/usage.en.md` as the detailed reference, plus `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`, `SECURITY.md`, `CHANGELOG.md`, issue forms, and a pull request template.
- Added `examples/quickstart.sh` and `examples/quickstart.ps1` as isolated, self-cleaning local demo scripts.

## v0.3.0 - 2026-12-30

- Added Sonar-first scheduling, explicit automatic upload authorization (`sonar authorize`/`unauthorize`), narrow project-wide single-metric equivalence mappings (`sonar map`/`unmap`), and same-snapshot coverage artifact handoff.
- Added explicit same-repository multi-worktree authorization (`repo authorize`/`revoke`/`status`) with registered-worktree trust sharing and worktree-scoped snapshots, receipts, plans, and rechecks.
- Optimized Windows worktree metadata probing and stabilized Windows/macOS CI test budgets and scanner timeout coverage.

## v0.2.0 - 2026-12-30

- Added SonarQube scan integration: local service trust/binding/status, protected credential files, explicit `check --remote-scan`, official Scanner execution with CE task and quality-gate readback, and staged receipt verification/re-verification safety.
- Fixed a Windows Job Object process accounting race.

## v0.1.1 - 2026-12-29

- Fixed staged checks to honor Git index and object selection.
- Stabilized staged relative-path tests on symlinked temporary roots.

## v0.1.0 - 2026-12-29

- Initial public release: local `init`, `check`, `baseline propose`, `version`, and `update` CLI; `json-v1` report adapter; protected local trust/registry state, sealed receipts, and stable-identity finding classification.
- Added macOS/Linux/Windows support with six release assets (`amd64`/`arm64`), `install.sh`/`install.ps1`, CI and release workflows, and bilingual README documentation.

Release pages: [v0.1.0](https://github.com/Lixiuxiu559/xMochi/releases/tag/v0.1.0), [v0.1.1](https://github.com/Lixiuxiu559/xMochi/releases/tag/v0.1.1), [v0.2.0](https://github.com/Lixiuxiu559/xMochi/releases/tag/v0.2.0), [v0.3.0](https://github.com/Lixiuxiu559/xMochi/releases/tag/v0.3.0).
