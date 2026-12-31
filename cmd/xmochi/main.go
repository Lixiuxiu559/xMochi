package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/adapter"
	"github.com/Lixiuxiu559/xMochi/internal/app"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func main() {
	args := os.Args[1:]
	suppressAutoNotify := interactiveInitInvocation(args)
	code := run(args)
	if !suppressAutoNotify {
		maybeAutoUpdateNotify(args)
	}
	os.Exit(code)
}

// interactiveInitInvocation reports whether this invocation is an interactive
// or explicit-recovery init flow that must not trigger the unrelated automatic
// update network/cache side effect, even on rejection or recovery.
func interactiveInitInvocation(args []string) bool {
	jsonMode := false
	filtered := make([]string, 0, len(args))
	for _, a := range args {
		if a == "--json" {
			jsonMode = true
			continue
		}
		filtered = append(filtered, a)
	}
	if jsonMode || len(filtered) == 0 || filtered[0] != "init" {
		return false
	}
	for _, a := range filtered[1:] {
		if a == "--preview" || a == "--help" || a == "-h" || a == "--apply" || strings.HasPrefix(a, "--apply=") {
			return false
		}
	}
	return isTerminalFile(os.Stdin) && isTerminalFile(os.Stdout)
}

func outJSON(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		b, _ = json.Marshal(core.PublicError{Schema: 1, Command: "xmochi", Run: "r0", Project: nil, Status: "incomplete", Exit: 2, Reasons: []string{"output_error"}})
	}
	os.Stdout.Write(append(b, '\n'))
}

func run(args []string) int {
	jsonMode := false
	filtered := make([]string, 0, len(args))
	for _, a := range args {
		if a == "--json" {
			jsonMode = true
			continue
		}
		filtered = append(filtered, a)
	}
	args = filtered
	env, envErr := adapter.NewEnv()
	if envErr != nil {
		runID := "r0"
		reason := "env_error"
		var xe *core.Error
		if errors.As(envErr, &xe) && xe.Code != "" {
			reason = xe.Code
		}
		if jsonMode {
			outJSON(core.PublicError{Schema: 1, Command: "xmochi", Run: runID, Project: nil, Status: "incomplete", Exit: 2, Reasons: []string{reason}})
		} else {
			fmt.Fprintln(os.Stderr, reason+":", envErr)
		}
		return 2
	}
	runID := env.NewRunID()
	if len(args) == 0 {
		return usageError(jsonMode, "xmochi", runID, "missing command")
	}
	cmd := args[0]
	rest := args[1:]
	a := app.New(env)
	if !jsonMode && len(rest) == 1 && (rest[0] == "--help" || rest[0] == "-h") {
		if txt, ok := commandHelp(cmd); ok {
			fmt.Print(txt)
			return 0
		}
	}
	switch cmd {
	case "init":
		req, errMsg := parseInit(rest)
		if errMsg != "" {
			return usageError(jsonMode, "init", runID, errMsg)
		}
		if !jsonMode && !req.PreviewSet && req.ApplyDigest == "" && !req.Recover && isTerminalFile(os.Stdin) && isTerminalFile(os.Stdout) {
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
			req.Cancel = cancel
			code := a.RunInitInteractive(req, os.Stdin, os.Stdout)
			signal.Stop(sigCh)
			close(stop)
			return code
		}
		out := a.RunInit(req)
		if jsonMode {
			outJSON(out)
		} else {
			fmt.Print(renderInit(out))
		}
		return out.Exit
	case "check":
		req, errMsg := parseCheck(rest)
		if errMsg != "" {
			return usageError(jsonMode, "check", runID, errMsg)
		}
		cancel := make(chan struct{})
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
		go func() {
			<-sigCh
			select {
			case <-cancel:
			default:
				close(cancel)
			}
		}()
		req.Cancel = cancel
		out := a.RunCheck(req)
		signal.Stop(sigCh)
		if jsonMode {
			outJSON(out)
		} else {
			fmt.Print(renderCheck(out))
		}
		return out.Exit
	case "baseline":
		return runBaseline(a, env, jsonMode, runID, rest)
	case "sonar":
		return runSonar(a, env, jsonMode, runID, rest)
	case "repo":
		return runRepo(a, env, jsonMode, runID, rest)
	case "update":
		return runUpdate(jsonMode, runID, rest)
	case "uninstall":
		return runUninstall(env, jsonMode, runID, rest)
	case "version", "--version", "-version":
		if jsonMode {
			outJSON(map[string]any{"schema": 1, "command": "version", "run": runID, "name": "xmochi", "version": core.Version})
		} else {
			fmt.Printf("xmochi %s\n", core.Version)
		}
		return 0
	case "help", "--help", "-h":
		if !jsonMode && len(rest) > 0 {
			if txt, ok := commandHelp(rest[0]); ok {
				fmt.Print(txt)
				return 0
			}
		}
		fmt.Print(usageText())
		return 0
	default:
		cmdName := cmd
		if cmdName == "" {
			cmdName = "xmochi"
		}
		return usageError(jsonMode, cmdName, runID, "unknown command")
	}
}

func usageError(jsonMode bool, cmd, runID, msg string) int {
	if jsonMode {
		outJSON(core.PublicError{Schema: 1, Command: cmd, Run: runID, Project: nil, Status: "incomplete", Exit: 2, Reasons: []string{"usage_error"}})
	} else {
		fmt.Fprintln(os.Stderr, "usage_error:", msg)
		fmt.Fprint(os.Stderr, usageText())
	}
	return 2
}

func parseInit(args []string) (app.InitRequest, string) {
	var req app.InitRequest
	preview := false
	applySet := false
	recover := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--recover":
			recover = true
			req.Recover = true
		case arg == "--preview":
			preview = true
			req.PreviewSet = true
		case arg == "--apply":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") {
				return req, "--apply requires a digest argument"
			}
			i++
			applySet = true
			req.ApplyDigest = args[i]
		case strings.HasPrefix(arg, "--apply="):
			applySet = true
			req.ApplyDigest = strings.TrimPrefix(arg, "--apply=")
			if req.ApplyDigest == "" {
				return req, "--apply requires a digest argument"
			}
		case arg == "--project":
			if i+1 >= len(args) {
				return req, "--project requires an ID argument"
			}
			i++
			req.ProjectSet = true
			req.ProjectID = args[i]
		case strings.HasPrefix(arg, "--project="):
			req.ProjectSet = true
			req.ProjectID = strings.TrimPrefix(arg, "--project=")
		default:
			return req, "unknown init argument: " + arg
		}
	}
	if preview && applySet {
		return req, "--preview and --apply are mutually exclusive"
	}
	if recover && (preview || applySet) {
		return req, "--recover cannot be combined with --preview or --apply"
	}
	return req, ""
}

func parseCheck(args []string) (app.CheckRequest, string) {
	var req app.CheckRequest
	modeSet := false
	recheckSet := false
	baseFlag := false
	scannerSet := false
	timeoutSet := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--full":
			if modeSet || recheckSet {
				return req, "range options are mutually exclusive"
			}
			req.Mode = "full"
			modeSet = true
		case arg == "--staged":
			if modeSet || recheckSet {
				return req, "range options are mutually exclusive"
			}
			req.Mode = "staged"
			modeSet = true
		case arg == "--base":
			if i+1 >= len(args) {
				return req, "--base requires a revision argument"
			}
			if strings.HasPrefix(args[i+1], "--") {
				return req, "--base requires a revision argument"
			}
			if modeSet || recheckSet {
				return req, "range options are mutually exclusive"
			}
			i++
			v := args[i]
			req.Mode = "base"
			req.BaseArg = &v
			modeSet = true
			baseFlag = true
		case strings.HasPrefix(arg, "--base="):
			if modeSet || recheckSet {
				return req, "range options are mutually exclusive"
			}
			v := strings.TrimPrefix(arg, "--base=")
			req.Mode = "base"
			req.BaseArg = &v
			modeSet = true
			baseFlag = true
		case arg == "--reuse":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") {
				return req, "--reuse requires a path argument"
			}
			i++
			req.Reuse = append(req.Reuse, args[i])
		case strings.HasPrefix(arg, "--reuse="):
			v := strings.TrimPrefix(arg, "--reuse=")
			if v == "" {
				return req, "--reuse requires a path argument"
			}
			req.Reuse = append(req.Reuse, v)
		case arg == "--recheck":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") {
				return req, "--recheck requires a run id argument"
			}
			if modeSet || recheckSet {
				return req, "--recheck is mutually exclusive with range options"
			}
			i++
			req.RecheckRun = args[i]
			recheckSet = true
		case strings.HasPrefix(arg, "--recheck="):
			if modeSet || recheckSet {
				return req, "--recheck is mutually exclusive with range options"
			}
			req.RecheckRun = strings.TrimPrefix(arg, "--recheck=")
			if req.RecheckRun == "" {
				return req, "--recheck requires a run id argument"
			}
			recheckSet = true
		case arg == "--remote-scan":
			req.RemoteScan = true
		case arg == "--scanner":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") || args[i+1] == "" {
				return req, "--scanner requires an absolute path"
			}
			i++
			req.Scanner = args[i]
			scannerSet = true
		case strings.HasPrefix(arg, "--scanner="):
			v := strings.TrimPrefix(arg, "--scanner=")
			if v == "" {
				return req, "--scanner requires an absolute path"
			}
			req.Scanner = v
			scannerSet = true
		case arg == "--remote-timeout":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") {
				return req, "--remote-timeout requires a duration"
			}
			i++
			d, derr := time.ParseDuration(args[i])
			if derr != nil || d <= 0 {
				return req, "--remote-timeout requires a positive duration"
			}
			req.RemoteTimeout = d
			timeoutSet = true
		case strings.HasPrefix(arg, "--remote-timeout="):
			d, derr := time.ParseDuration(strings.TrimPrefix(arg, "--remote-timeout="))
			if derr != nil || d <= 0 {
				return req, "--remote-timeout requires a positive duration"
			}
			req.RemoteTimeout = d
			timeoutSet = true
		default:
			return req, "unknown check argument: " + arg
		}
	}
	_ = baseFlag
	if (scannerSet || timeoutSet) && !req.RemoteScan {
		return req, "--scanner and --remote-timeout require --remote-scan"
	}
	return req, ""
}

func usageText() string {
	return "xmochi " + core.Version + `

Usage:
  xmochi [--json] init [--preview] [--apply DIGEST] [--project ID] [--recover]
  xmochi [--json] check [--full | --staged | --base REV | --recheck RUN] [--reuse PATH]...
  xmochi [--json] check ... --remote-scan [--scanner ABS] [--remote-timeout DURATION]
  xmochi [--json] baseline propose --history REV --check ID
  xmochi [--json] sonar list|status|trust ID ORIGIN|revoke ID|bind ID KEY|unbind
  xmochi [--json] sonar authorize ABS | unauthorize | map CHECK SONAR_METRIC_KEY UNIT | unmap CHECK
  xmochi [--json] repo authorize|revoke|status
  xmochi [--json] update
  xmochi [--json] uninstall [--purge]
  xmochi [--json] version

Examples:
  xmochi init                         # interactive onboarding in a terminal (confirm to write config/trust/registry)
  xmochi init --project demo          # preview in non-interactive/--json/--preview modes
  xmochi --json init --apply DIGEST --project demo
  xmochi init --recover               # explicitly recover a pending init transaction journal
  xmochi check --full                 # run trusted checks (Go format checks use gofmt -l)
  xmochi update                       # upgrade the installed release binary
  xmochi uninstall                    # confirm, then remove only the current binary
  xmochi uninstall --purge            # also purge known xmochi local state/cache after confirmation

Run 'xmochi help <command>' or 'xmochi <command> --help' for details.
`
}

func commandHelp(cmd string) (string, bool) {
	switch cmd {
	case "init":
		return "xmochi " + core.Version + ` init

Usage:
  xmochi [--json] init [--preview] [--apply DIGEST] [--project ID] [--recover]

In a terminal (stdin/stdout TTY), plain ` + "`xmochi init`" + ` scans the project, shows the
configuration and authorization plan (exact argv, scope, tool, adapter, absolute
paths), asks for explicit confirmation (default No), and then writes
.xmochi/project.json plus protected trust.json and registry files. EOF,
Ctrl-C or any answer other than y/yes writes nothing and runs no tool.
Go projects get an executable Go format check using gofmt -l (only .go files;
not tests or coverage). Existing checks and authorization entries are preserved.
Relevant Java/JS projects also get read-only Checkstyle/ESLint clues (status,
evidence, project-local/PATH source, scope limits, next steps); clues never
execute tools, install anything, authorize, or change planDigest/apply.

Non-interactive, --json and --preview keep the existing read-only preview.
--apply DIGEST writes only .xmochi/project.json; it never writes trust/registry
and never runs checks. Missing gofmt is reported with a next step; nothing is
installed automatically.

When a pending init transaction journal exists, preview/rejection/--json/--apply
are read-only and report state_busy with a recovery hint; run
` + "`xmochi init --recover`" + ` (or confirm recovery interactively in a TTY) to restore
only files still matching that transaction's expected bytes/modes. A recognized
Go module without any .go files does not get an inapplicable root-gofmt entry;
plain interactive init offers an editable skeleton instead. Normal Go projects
with .go files keep the default two-command path and also accept explicit
skeleton input to write only an editable config skeleton without authorization.

Examples:
  xmochi init
  xmochi init --recover
  xmochi init --project demo
  xmochi --json init --preview --project demo
  xmochi --json init --apply <planDigest> --project demo
`, true
	case "check":
		return "xmochi " + core.Version + ` check

Usage:
  xmochi [--json] check [--full | --staged | --base REV | --recheck RUN] [--reuse PATH]...
  xmochi [--json] check ... --remote-scan [--scanner ABS] [--remote-timeout DURATION]

Runs trusted checks in an isolated snapshot. Existing json-v1 checks keep their
strict report contract. Built-in Go format checks use the gofmt -l adapter:
explicit .go files in scope are passed to gofmt; unformatted files produce file
findings with fix hints and exit 1 (not tests or coverage). Missing entry,
trust, registration, tool, empty scope or tool errors return actionable next
steps and exit 2; they never pass or silently run. A configured producer
registration is checked before any tool launch.

Exit codes: 0 pass, 1 violation, 2 incomplete.

Examples:
  xmochi check --full
  xmochi --json check --full
  xmochi check --recheck <RUN>
`, true
	case "update":
		return "xmochi " + core.Version + ` update

Usage:
  xmochi [--json] update

Checks the latest formal Release, verifies checksums, and atomically replaces
the running executable when a newer semantic version is available. It does not
change project configuration or trust/registry files. Failures keep the old
binary and exit 2; dev/non-semantic builds fail with incomparable_version
without network access.

Examples:
  xmochi update
  xmochi --json update
`, true
	case "baseline":
		return "xmochi baseline propose --history REV --check ID\nSee docs/usage.md for baseline candidate review.\n", true
	case "sonar":
		return "xmochi sonar list|status|trust ID ORIGIN|revoke ID|bind ID KEY|unbind\n  xmochi sonar authorize ABS | unauthorize | map CHECK SONAR_METRIC_KEY UNIT | unmap CHECK\nSee docs/usage.md for Sonar authorization boundaries.\n", true
	case "repo":
		return "xmochi repo authorize|revoke|status\nSee docs/usage.md for same-repository worktree authorization.\n", true
	case "uninstall":
		return uninstallHelp(), true
	case "version":
		return "xmochi [--json] version\n", true
	default:
		return "", false
	}
}

func jsonVal(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func printablePath(p string) string {
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return strconv.Quote(p)
		}
	}
	return p
}

func renderInit(o core.InitOutput) string {
	var b strings.Builder
	fmt.Fprintf(&b, "init %s · project %s · %s · exit %d\n", o.Run, jsonVal(o.Project), o.Status, o.Exit)
	fmt.Fprintf(&b, "planDigest %s · applied %v\n", jsonVal(o.PlanDigest), o.Applied)
	if o.Recovered {
		fmt.Fprintln(&b, "recovered: 已恢复待处理的 init 事务并清理事务日志")
	}
	if len(o.Reasons) > 0 {
		fmt.Fprintf(&b, "reasons: %s\n", strings.Join(o.Reasons, ", "))
	}
	for _, line := range app.ToolHintDetailLines(o.ToolHints) {
		fmt.Fprintln(&b, line)
	}
	for _, c := range o.Changes {
		fmt.Fprintf(&b, "change %s/%s [%s] required=%v: %s; next: %s\n", c.Module, c.ID, c.Action, c.Required, c.Reason, c.Next)
	}
	for _, g := range o.Gaps {
		fmt.Fprintf(&b, "gap %s/%s [%s] required=%v: %s; next: %s\n", g.Module, g.ID, g.Action, g.Required, g.Reason, g.Next)
	}
	return b.String()
}

func renderCheck(o core.CheckOutput) string {
	var b strings.Builder
	proj := "null"
	if o.Project != nil {
		proj = *o.Project
	}
	fmt.Fprintf(&b, "%s · check %s · %s · exit %d\n", proj, o.Run, o.Status, o.Exit)
	if len(o.Reasons) > 0 {
		fmt.Fprintf(&b, "reasons: %s\n", strings.Join(o.Reasons, ", "))
	}
	if o.Notice != "" {
		fmt.Fprintf(&b, "notice: %s\n", o.Notice)
	}
	if o.Scope != nil {
		sc := o.Scope
		fmt.Fprintf(&b, "scope: requested=%s actual=%s baseArg=%s base=%s target=%s reason=%s\n",
			jsonVal(sc.Requested), jsonVal(sc.Actual), jsonVal(sc.BaseArg), jsonVal(sc.Base), jsonVal(sc.Target), jsonVal(sc.Reason))
		fmt.Fprintf(&b, "changes: %s\n", jsonVal(sc.Changes))
		fmt.Fprintf(&b, "modules: %s\n", jsonVal(sc.Modules))
		for _, im := range sc.Impact {
			fmt.Fprintf(&b, "impact %s %s [%s] via=%s", im.Module, im.Path, im.Reason, jsonVal(im.Via))
			if im.Layers != nil {
				fmt.Fprintf(&b, " layers=%s", jsonVal(im.Layers))
			}
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "snapshot=%s baseline=%s\n", jsonVal(o.Snapshot), jsonVal(o.Baseline))
		if o.Remote != nil {
			fmt.Fprintf(&b, "remote: state=%s service=%s key=%s bindingRevision=%s trustRevision=%s reasons=%s observedAt=%s validUntil=%s\n",
				o.Remote.State, jsonVal(o.Remote.Service), jsonVal(o.Remote.Key), jsonVal(o.Remote.BindingRevision),
				jsonVal(o.Remote.TrustRevision), jsonVal(o.Remote.Reasons), jsonVal(o.Remote.ObservedAt), jsonVal(o.Remote.ValidUntil))
		}
		if o.RemoteRun != nil {
			fmt.Fprintf(&b, "remoteRun: state=%s gate=%s reasons=%s scannerVersion=%s\n",
				o.RemoteRun.State, jsonVal(o.RemoteRun.Gate), jsonVal(o.RemoteRun.Reasons), jsonVal(o.RemoteRun.ScannerVersion))
			if o.RemoteRun.Next != "" {
				fmt.Fprintf(&b, "  next: %s\n", o.RemoteRun.Next)
			}
		}
	}
	for _, it := range o.Items {
		fmt.Fprintf(&b, "item %s / %s / %s / %s@%s · required=%v · state=%s · source=%s · reason=%s\n",
			it.ID, it.Module, it.Analysis, it.Rule, it.Version, it.Required, it.State, it.Source, jsonVal(it.Reason))
		fmt.Fprintf(&b, "  tool=%s input=%s childExit=%s tests=%s counts=%s\n",
			jsonVal(it.Tool), jsonVal(it.Input), jsonVal(it.ChildExit), jsonVal(it.Tests), jsonVal(it.Counts))
		if len(it.Expected) > 0 || len(it.Covered) > 0 {
			fmt.Fprintf(&b, "  expected=%s covered=%s\n", jsonVal(it.Expected), jsonVal(it.Covered))
		}
		if it.Receipt != nil {
			fmt.Fprintf(&b, "  receipt=%s producer=%s generation=%s\n", *it.Receipt, jsonVal(it.Producer), jsonVal(it.Generation))
		}
		for _, is := range it.Issues {
			loc := printablePath(is.Path)
			if is.Line != nil {
				loc += fmt.Sprintf(":%d", *is.Line)
				if is.Column != nil {
					loc += fmt.Sprintf(":%d", *is.Column)
				}
			}
			fmt.Fprintf(&b, "  issue [%s %s] %s object=%s basis=%s fix=%s\n", is.Class, is.Severity, loc, is.Object, is.Basis, is.Fix)
		}
		for _, mt := range it.Metrics {
			fmt.Fprintf(&b, "  metric %s=%s %s source=%s reason=%s\n", mt.Name, jsonVal(mt.Value), mt.Unit, jsonVal(mt.Source), jsonVal(mt.Reason))
		}
		if it.Next != "" {
			fmt.Fprintf(&b, "  next: %s\n", it.Next)
		}
	}
	fmt.Fprintf(&b, "%s · exit %d\n", o.Status, o.Exit)
	return b.String()
}
