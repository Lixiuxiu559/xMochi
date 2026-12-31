package main

import (
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/adapter"
	"github.com/Lixiuxiu559/xMochi/internal/core"
	"github.com/Lixiuxiu559/xMochi/internal/uninstall"
)

func parseUninstall(args []string) (bool, string) {
	purge := false
	for _, arg := range args {
		if arg != "--purge" {
			return false, "unknown uninstall argument: " + arg
		}
		if purge {
			return false, "duplicate --purge"
		}
		purge = true
	}
	return purge, ""
}

func runUninstall(env *adapter.Env, jsonMode bool, runID string, args []string) int {
	purge, errMsg := parseUninstall(args)
	if errMsg != "" {
		return usageError(jsonMode, "uninstall", runID, errMsg)
	}
	cfg := uninstall.Config{
		RunID: runID, Purge: purge,
		StateDir: env.StatePath(), CacheDir: env.CacheRoot(),
		AcquireLock: env.AcquireLock,
	}
	plan := uninstall.Build(cfg)
	if plan.PreflightFailed() {
		out := plan.Output()
		emitUninstall(out, jsonMode)
		return out.Exit
	}
	interactive := !jsonMode && isTerminalFile(os.Stdin) && isTerminalFile(os.Stdout)
	if !interactive {
		out := plan.RequireConfirmation()
		emitUninstall(out, jsonMode)
		return out.Exit
	}

	// Plain TTY only: display exact plan and shared impact before asking.
	fmt.Print(renderUninstallPlan(plan.Output()))
	fmt.Print("确认执行以上卸载计划？[y/N] ")
	cancel := make(chan struct{})
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	stop := make(chan struct{})
	go func() {
		select {
		case <-sigCh:
			close(cancel)
		case <-stop:
		}
	}()
	cleanupSignals := func() {
		signal.Stop(sigCh)
		close(stop)
	}
	choice, canceled, rerr := uninstall.ReadConfirmationChoice(os.Stdin, cancel)
	if canceled || waitCanceled(cancel, 20*time.Millisecond) {
		cleanupSignals()
		out := plan.Cancel()
		fmt.Print(renderUninstall(out))
		return out.Exit
	}
	if rerr != nil && waitCanceled(cancel, 80*time.Millisecond) {
		cleanupSignals()
		out := plan.Cancel()
		fmt.Print(renderUninstall(out))
		return out.Exit
	}
	if rerr != nil || choice != "yes" {
		cleanupSignals()
		out := plan.Refuse()
		fmt.Print(renderUninstall(out))
		return out.Exit
	}
	out := uninstall.Execute(plan, cancel)
	cleanupSignals()
	fmt.Print(renderUninstall(out))
	return out.Exit
}

func waitCanceled(cancel <-chan struct{}, d time.Duration) bool {
	select {
	case <-cancel:
		return true
	default:
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-cancel:
		return true
	case <-timer.C:
		return false
	}
}

func emitUninstall(out core.UninstallOutput, jsonMode bool) {
	if jsonMode {
		outJSON(out)
		return
	}
	fmt.Print(renderUninstall(out))
}

func renderUninstallPlan(o core.UninstallOutput) string {
	var b strings.Builder
	fmt.Fprintf(&b, "uninstall 计划 · %s · run %s · 尚未删除任何文件\n", purgeLabel(o.Purge), o.Run)
	writeUninstallDetails(&b, o)
	return b.String()
}

func renderUninstall(o core.UninstallOutput) string {
	var b strings.Builder
	fmt.Fprintf(&b, "uninstall %s · %s · %s · exit %d\n", purgeLabel(o.Purge), o.Result, o.Status, o.Exit)
	if len(o.Reasons) > 0 {
		fmt.Fprintf(&b, "reasons: %s\n", strings.Join(o.Reasons, ", "))
	}
	if o.Message != "" {
		fmt.Fprintf(&b, "message: %s\n", printableText(o.Message))
	}
	writeUninstallDetails(&b, o)
	if o.Recovery != "" {
		fmt.Fprintf(&b, "recovery: %s\n", printableText(o.Recovery))
	}
	fmt.Fprintf(&b, "%s · exit %d\n", o.Status, o.Exit)
	return b.String()
}

func purgeLabel(purge bool) string {
	if purge {
		return "--purge"
	}
	return ""
}

func writeUninstallDetails(b *strings.Builder, o core.UninstallOutput) {
	if o.Executable != "" {
		fmt.Fprintf(b, "executable: %s\n", printablePath(o.Executable))
	}
	if o.StateDir != "" {
		fmt.Fprintf(b, "stateDir: %s\n", printablePath(o.StateDir))
	}
	if o.CacheDir != "" {
		fmt.Fprintf(b, "cacheDir: %s\n", printablePath(o.CacheDir))
	}
	if len(o.Projects) > 0 {
		fmt.Fprintf(b, "projects: %s\n", strings.Join(o.Projects, ", "))
	}
	for _, line := range o.Impact {
		fmt.Fprintf(b, "impact: %s\n", printableText(line))
	}
	for _, it := range o.Items {
		fmt.Fprintf(b, "item %s [%s] action=%s status=%s", printablePath(it.Path), it.Kind, it.Action, it.Status)
		if it.Reason != "" {
			fmt.Fprintf(b, " reason=%s", it.Reason)
		}
		if it.Message != "" {
			fmt.Fprintf(b, " message=%s", printableText(it.Message))
		}
		b.WriteByte('\n')
	}
	for _, p := range o.Problems {
		fmt.Fprintf(b, "problem [%s] %s: %s\n", p.Code, printablePath(p.Path), printableText(p.Message))
	}
	if len(o.Retained) > 0 {
		escaped := make([]string, 0, len(o.Retained))
		for _, p := range o.Retained {
			escaped = append(escaped, printablePath(p))
		}
		fmt.Fprintf(b, "retained: %s\n", strings.Join(escaped, ", "))
	}
	if len(o.PendingCleanup) > 0 {
		escaped := make([]string, 0, len(o.PendingCleanup))
		for _, p := range o.PendingCleanup {
			escaped = append(escaped, printablePath(p))
		}
		fmt.Fprintf(b, "pendingCleanup: %s\n", strings.Join(escaped, ", "))
	}
}

func printableText(s string) string {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return strconv.Quote(s)
		}
	}
	return s
}

func uninstallHelp() string {
	return `xmochi ` + core.Version + ` uninstall

Usage:
  xmochi [--json] uninstall [--purge]

Removes only the exact currently running xmochi executable derived from the
current process path. It never guesses from PATH or installation environment
variables, never deletes parent directories, other installations, or any
install-directory backup/residue (such as .xmochi-old-*, .xmochi-update-*, or
.xmochi-install*).

--purge additionally removes only exact v0.4.1-recognized files and empty
directories under the current OS user's config/cache roots
(os.UserConfigDir()/xmochi and os.UserCacheDir()/xmochi): trust.json,
registry/<project>/<producer>.json, sealed/<project>/<producer>/<run>/<check>
receipt-declared files, plans, proposals, repos, receipt-staging,
sonar services/bindings/auto/credentials (credentials by exact path only; token
content is never read or echoed), update-check.json, .update-check-<canonical
decimal CreateTemp suffix> files with valid cache schema/owner-only permissions,
and empty recognized scratch directories under runs. Nested unknown
entries, non-v0.4.1 layouts, non-empty/unknown runs entries, sonar/facts, and
concurrency lock files/directories are retained and reported item by item.
Never deletes project .xmochi directories, Git history/common directories,
trust baselinePath, repo/scanner references, other installations/programs, or
remote Sonar data; it never uses the network.

Interactive confirmation is required on a plain TTY (stdin and stdout both
terminals and no --json). The exact paths, retained items, and (for --purge)
the shared multi-project/multi-install impact are displayed first; only a full
line y/yes confirms, default is No. Refusal, EOF, Ctrl-C, no TTY, --json, or
--purge without confirmation deletes nothing and exits 2. There is no
--yes/--force flag.

Before deletion the fixed file/directory manifest (path, type, identity and
digest; credentials metadata only without reading content) is revalidated;
newly added or replaced objects after confirmation are not deleted and are
reported as conflicts/retained. --purge serializes with the existing state-root
and sonar locks. POSIX creates a same-filesystem exclusive 0700 private
isolation directory, moves each approved file/empty directory into it with an
atomic no-overwrite rename, pins directory handles (dirfd relative
openat/fstatat/unlinkat/rmdir, no link following), verifies the moved object
through that handle, then unlinks it or removes it only if empty; regular
files are never chmodded (hard-linked siblings keep content/mode/executable
bits), and a mismatch/replaced/uncertain object is restored without overwrite
or preserved at a reported recovery path. Build preflight checks every parent
that will hold a private isolation directory (executable parent, each purge
item/empty-dir parent, state/cache roots) using an O_DIRECTORY|O_NOFOLLOW
pinned fstat: non-sticky group/other-writable parents, non-sticky parents
owned by another euid, sticky parents owned by another non-privileged UID, or
uncertain attributes/extended ACLs are rejected with zero modification and
exit 2, reporting owner/euid/mode/sticky and why; owner-only euid parents and
sticky parents owned by euid or root are accepted. Preflight also verifies source-executable/parent ownership and effective user (euid/egid/groups) parent write+execute and POSIX sticky source-entry rename/remove rights before any modification, lock, or purge state/cache deletion: in a sticky parent only the source-entry owner, parent owner, or root/privileged user may move a non-owned source; insufficient effective permission, sticky prohibition, or uncertain metadata/ACL rejects with zero modification and exit 2, reporting source/parent paths, owners, euid, mode, sticky, and why. Closing a private isolation
directory verifies through the pinned parent handle that the entry is still
the exact object created (identity/type/no link) and empty before removal;
replacement empty directories, non-empty dirs, query/close failures are preserved
and reported. Restore/cleanup verifies both staging and destination names still
match the approved original identity/metadata saved before restore; two names
replaced by the same new object or any mismatch keeps both names/new object
without deletion. Restore outcomes distinguish restore-link-created from verified-original-restored: only verified original at both names may claim restored; replacement/uncertain/query-failure/conflict keeps objects and real paths without claiming restored, helper takeover, or pendingCleanup, exiting 2; verified original restored with staging residual reports original restored and the real residual path accurately. POSIX has no generic unlink-by-fd primitive: this is best
isolation against same-UID non-cooperating processes, not absolute atomicity.
First executable relocation uses atomic no-overwrite
semantics on all platforms (POSIX RENAME_EXCL/RENAME_NOREPLACE, Windows
MoveFileExW without replace); target conflicts keep the target and original
executable intact. Windows deletes files, read-only empty directories and the
executable only through handles bound to the exact approved objects (no
path-based fast delete, no attribute clearing of shared files; restore uses
no-replace semantics (read-only empty directories removed by handle) and post-restore staging cleanup uses a verified
metadata-only handle without clearing shared read-only attributes). After a
synchronous Windows handle mark (synchronously removable executables complete
with uninstalled/purged exit 0) the result distinguishes gone (success),
replaced (retain/conflict), still_present (same object remains, retained) and
query_failed (uncertain, retained), exiting 2 unless confirmed gone. Only when
a short-lived cleanup helper actually starts and inherits the exact handle and
parent-process handle does it write pendingCleanup and report pending_cleanup/2
(surviving OpenSSH session close and deleting only the exact handle after
exit); helper start failure reports failed residual without claiming
pending_cleanup or writing pendingCleanup. Early restore conflicts/uncertain
queries and synchronous still_present/query_failed keep their actual staging
path only in items/retained/recovery diagnostics, never in pendingCleanup;
CLI text and single-object JSON agree. Recovery guidance never tells users to
delete unverified objects by path.

Exit codes: 0 removed/purged; 2 refused, canceled, confirmation_required,
preflight_failed, conflict, failed/partial_failed, or Windows pending_cleanup.
JSON mode emits exactly one object on stdout (errors included; stderr empty)
with schema/command/run/project/status/exit/reasons plus purge/result/items/
impact/retained/problems/pendingCleanup/recovery fields; item reasons include
replaced/still_present/query_failed/identity_changed.

Examples:
  xmochi uninstall
  xmochi uninstall --purge
  xmochi --json uninstall --purge
`
}
