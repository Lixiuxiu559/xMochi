# Changelog

Notable changes to xMochi. Dates are formal GitHub Release publication dates (UTC). Release notes for the published tags were minimal; the entries below summarize the corresponding tagged changes in this repository.

## Unreleased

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
