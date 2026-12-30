# Changelog

Notable changes to xMochi. Dates are formal GitHub Release publication dates (UTC). Release notes for the published tags were minimal; the entries below summarize the corresponding tagged changes in this repository.

## Unreleased

### CLI

- Added interactive `xmochi init` in a plain TTY: before confirmation it performs only static scanning, state reads, and read-only tool resolution (no Git, check tools, probes, writes, or downloads); it shows exact argv, scopes, resolved tool identity, input mode/digest bindings, absolute output paths, preserved state, probe boundaries, and active Sonar automatic-upload notices. Only a newline-terminated `y`/`yes` confirms; rejection, EOF, or Ctrl-C writes nothing, and signal cancellation during probes reaps the process tree and scratch.
- Hardened interactive init transactions with a state-root lock, pre-image journal (`init-transaction.json`), config → registry → trust atomic writes with directory fsync, rollback (including post-rename fsync failure) and crash recovery; readers fail closed with `state_busy` during an active transaction. Disabled, corrupt, profile-mismatched, or identity-mismatched registrations preserve original bytes/modes and are not auto-reenabled or reset; only displayed/confirmed checks are merged into trust/registry, while hidden existing checks and other projects are preserved.
- Added the built-in Go format check (`report: "gofmt-v1"`, adapter `gofmt@1`): explicit Go files are passed to `gofmt -l` in bounded chunks, findings are reported with file paths and `gofmt -w -- <path>` hints, and coverage includes only actually checked `.go` files (never tests or coverage claims). Existing json-v1 checks and scopes are preserved.
- Bound trusted checks to actual executable tool identity (`toolIdentity`) and workspace input content/mode (`inputBinding`): `check` re-verifies trust, registration, profile/generation/scope, tool identity, and input drift before every launch, every Go chunk, and reuse/final publication; changes stop execution and return `untrusted_command`/`input_changed`/`missing_tool` with actionable next steps. Valid other-producer receipts can be reused before local registration preflight; missing tools preserve existing trust/registry bytes and valid old-receipt reuse while stale receipts report `missing_tool` with PATH guidance.
- `init` supports existing `json-v1` configs with a consent-gated isolated snapshot probe (full report/exit/attachment validation and tool binding before writing trust/registry), handles `projectMetric: true` with `scope: []`, rejects missing attachments before authorization, and offers an explicit editable-skeleton route for custom projects (write skeleton with no trust/registry, edit, re-run init to authorize, then `check --full`).
- `check` now blocks missing, invalid, disabled, or drifted producer registration before tool execution and gives actionable next steps for trust, registry, entry, tool and Go format errors; incremental runs with no executable changes print a no-increment notice and suggest `check --full` (JSON includes optional `notice`). `check --full` is the explicit first full check.
- Preserved v0.3.0 non-interactive compatibility: `--preview`/`--apply` plan digests and outputs, `--json` help responses (`usage_error` where previously emitted), pipes/non-TTY no-prompt behavior, and existing `json-v1` semantics; human subcommand help exits 0.

- Fixed external `--json check` output to include the no-increment `notice` field and made no-increment behavior explicit in subprocess JSON/text expectations; a recognized Go module with no `.go` files no longer generates/authorizes an inapplicable `root-gofmt` and offers an editable skeleton, while Go projects with `.go` files keep the default two-command path and accept explicit `s`/`skeleton` choice.
- Bound authorization to the actual materialized snapshot (staged index bytes, relative entry scripts, probe static/Git-aware comparison), added explicit `scope`/`projectMetric` binding for new `json-v1` trust entries with legacy compatibility, fixed launch executable identity across the start critical section, and rejected frozen/latest producer mismatches.
- Unified final authorization and receipt sealing under the shared state-root read lock (late revocation/disable/generation/run-revoke fail closed before sealing, discarded staging on `state_busy`, next reuse rechecked), and preserved state-root lock coordination for legacy `--apply`.
- Added history-aware missing-registration rebuild (non-reusable generation + retained revoked runs), read-only pending-journal preview/refusal with explicit `xmochi init --recover`/interactive recovery, expected-new-bytes/mode recovery conflict detection, pre-write journal size cap, and updated bilingual documentation.

- Fixed explicit root-relative `./entry` resolution so it stays inside the materialized snapshot (never PATH fallback), added Windows platform-observable executable/mode semantics for trust and journal recovery, restored legacy hand-written `json-v1` custom adapter labels while keeping new bindings/gofmt strict, distinguished journal absent/present/unreadable states and bound interactive recovery consent to the shown journal digest, and made process startup release callbacks exactly-once on every early-error/cancel/start path.
- Fixed POSIX self-update rollback retention and recovery guidance: content-verification, post-replacement `Lstat`, and permission-check failures all attempt restore; rollback failure now probes backup and target state (confirmed valid backup; when target is safe and optional system `perl` is in PATH, a POSIX-shell single-quoted command invokes `perl`'s built-in `rename` on the exact target path so a directory target fails without moving the backup and failure never exits the caller shell; when `perl` is unavailable no unsafe `mv` fallback is emitted and the backup is retained with its path plus manual inspection steps; confirmed missing backup has no kept claim or restore source; unknown state has inspection-only steps; directory/unconfirmable target gets no direct command), successful cleanup calls removal once and probes confirmed residue, confirmed removal, or an unknown state for accurate warnings, and initial replace failure cleans only the current staging/backup; retries preserve retained backups and re-updating works after manual restore. Added POSIX regression tests covering both directory timing windows, caller-shell survival, and tool-unavailable handling. **Version boundary: the first update initiated by a v0.4.0 binary still runs the old v0.4.0 logic; the fix takes effect only after a fixed binary is running.** Windows behavior is unchanged and does not share the POSIX tri-state probing, absolute-path, or `perl`/exact-rename recovery contract.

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
