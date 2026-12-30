package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/adapter"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func gitInternal(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func stagingFileCount(t *testing.T, state string) int {
	t.Helper()
	n := 0
	_ = filepath.Walk(filepath.Join(state, "receipt-staging"), func(p string, info os.FileInfo, err error) error {
		if err == nil && info != nil && !info.IsDir() {
			n++
		}
		return nil
	})
	return n
}

func TestR3StagedSnapshotBindingRejectsMismatch(t *testing.T) {
	requireInternalShGit(t)
	for _, tc := range []struct {
		name string
		argv []string
		mode os.FileMode
	}{
		{"relative entry script", []string{"tools/check.sh"}, 0o755},
		{"interpreter relative script", []string{"sh", "tools/check.sh"}, 0o755},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, _ := filepath.EvalSymlinks(t.TempDir())
			root := filepath.Join(base, "proj")
			state := filepath.Join(base, "state")
			cache := filepath.Join(base, "cache")
			marker := filepath.Join(base, "runs.log")
			scriptA := "#!/bin/sh\necho A >> " + shellSingleQuote(marker) + "\nprintf '%s\\n' '{\"schema\":1,\"complete\":true,\"analysis\":\"Text\",\"rule\":\"demo\",\"version\":\"1\",\"tool\":\"demo@1\",\"environment\":[],\"covered\":[\"src/a.txt\"],\"total\":0,\"findings\":[],\"metrics\":[]}'\n"
			scriptB := "#!/bin/sh\necho B >> " + shellSingleQuote(marker) + "\nprintf '%s\\n' '{\"schema\":1,\"complete\":true,\"analysis\":\"Text\",\"rule\":\"demo\",\"version\":\"1\",\"tool\":\"demo@1\",\"environment\":[],\"covered\":[\"src/a.txt\"],\"total\":0,\"findings\":[],\"metrics\":[]}'\n"
			writeTestFile(t, filepath.Join(root, "src", "a.txt"), "hello\n", 0o644)
			writeTestFile(t, filepath.Join(root, "rules", "rule.txt"), "# rule\n", 0o644)
			writeTestFile(t, filepath.Join(root, "tools", "check.sh"), scriptA, tc.mode)
			argvAny := make([]any, len(tc.argv))
			for i, a := range tc.argv {
				argvAny[i] = a
			}
			cfg := map[string]any{
				"schema": 1, "project": "staged", "target": nil,
				"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
				"checks": []any{map[string]any{
					"id": "a", "module": "root", "analysis": "Text", "rule": "demo", "version": "1",
					"source": "rules/rule.txt", "required": true, "scope": []any{"src"},
					"argv": argvAny, "inputs": []any{"tools/check.sh"},
					"report": "json-v1", "tests": false, "findingExits": []any{}, "severity": "error", "timeoutSeconds": 30,
				}},
			}
			cb, _ := json.MarshalIndent(cfg, "", "  ")
			writeTestFile(t, filepath.Join(root, ".xmochi", "project.json"), string(cb)+"\n", 0o644)
			gitInternal(t, root, "init", "-q", "--template=")
			gitInternal(t, root, "config", "user.name", "xmochi-test")
			gitInternal(t, root, "config", "user.email", "xmochi-test@example.invalid")
			gitInternal(t, root, "add", "-A")
			gitInternal(t, root, "commit", "-q", "-m", "approved workspace")
			realRoot, _ := filepath.EvalSymlinks(root)
			env := &adapter.Env{Cwd: realRoot, StateDir: state, CacheDir: cache, Clock: time.Now}
			a := New(env)
			t.Cleanup(func() {
				for _, d := range []string{state, cache} {
					_ = filepath.Walk(d, func(p string, info os.FileInfo, err error) error {
						if err == nil {
							if info.IsDir() {
								_ = os.Chmod(p, 0o700)
							} else {
								_ = os.Chmod(p, 0o600)
							}
						}
						return nil
					})
				}
			})
			var out bytes.Buffer
			if code := a.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out); code != 0 {
				t.Fatalf("init failed: %d %s", code, out.String())
			}
			if got := len(strings.Split(strings.TrimSpace(mustReadFileString(t, marker)), "\n")); got != 1 {
				t.Fatalf("probe should execute approved A once, got %d runs", got)
			}
			// Put script B in the Git index while keeping approved script A in
			// the live workspace.
			cmd := exec.Command("git", "hash-object", "-w", "--stdin")
			cmd.Dir = root
			cmd.Stdin = strings.NewReader(scriptB)
			hashOut, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("hash-object: %v %s", err, hashOut)
			}
			blob := strings.TrimSpace(string(hashOut))
			gitInternal(t, root, "update-index", "--cacheinfo", "100755,"+blob+",tools/check.sh")
			if string(mustReadFileApp(t, filepath.Join(root, "tools", "check.sh"))) != scriptA {
				t.Fatal("workspace script must remain approved A for staged divergence test")
			}
			res := a.RunCheck(CheckRequest{Mode: "staged"})
			if res.Exit != 2 || len(res.Items) != 1 || res.Items[0].Reason == nil || *res.Items[0].Reason != "untrusted_command" ||
				res.Items[0].Source != "none" {
				t.Fatalf("staged index script differing from approved binding must fail closed: %+v", res)
			}
			if got := len(strings.Split(strings.TrimSpace(mustReadFileString(t, marker)), "\n")); got != 1 {
				t.Fatalf("staged mismatch must not launch index script (runs=%d)", got)
			}
			if _, err := os.Stat(filepath.Join(state, "sealed")); !os.IsNotExist(err) {
				t.Fatalf("staged mismatch must not seal receipt: %v", err)
			}
			// Workspace mode still uses approved workspace bytes and stays usable.
			ws := a.RunCheck(CheckRequest{Mode: "full"})
			if ws.Exit != 0 || len(ws.Items) != 1 || ws.Items[0].Source != "executed" {
				t.Fatalf("workspace check with approved bytes should execute: %+v", ws)
			}
			if got := len(strings.Split(strings.TrimSpace(mustReadFileString(t, marker)), "\n")); got != 2 {
				t.Fatalf("workspace check should execute approved script A once (total 2, got %d)", got)
			}
		})
	}
}

func TestR3LatestProducerMismatchRejectsLaunch(t *testing.T) {
	fix := newAuthConsistencyFixture(t, 65)
	fix.initProject(t, fix.appA, "projA")
	done := startBlockedCheck(t, fix.appA, fix)
	trustPath := filepath.Join(fix.state, "trust.json")
	var doc map[string]any
	if err := json.Unmarshal(mustReadFileApp(t, trustPath), &doc); err != nil {
		t.Fatal(err)
	}
	proj := doc["projects"].(map[string]any)["projA"].(map[string]any)
	proj["producer"] = "changed-producer"
	b, _ := json.MarshalIndent(doc, "", "  ")
	writeTestFile(t, trustPath, string(b)+"\n", 0o600)
	releaseGate(fix)
	var res core.CheckOutput
	select {
	case res = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("check did not finish")
	}
	if res.Exit != 2 || len(res.Items) != 1 || res.Items[0].Reason == nil || *res.Items[0].Reason != "untrusted_command" {
		t.Fatalf("latest trust producer differing from frozen producer must reject next launch: %+v", res)
	}
	if calls := fix.wrapperCalls(t); calls != 1 {
		t.Fatalf("next chunk must not launch after producer change: calls=%d", calls)
	}
	if got := fix.sealedReceipts(t, "projA"); got != 0 {
		t.Fatalf("producer mismatch must not seal receipt: %d", got)
	}
}

func TestR3FinalBoundaryDeterministicOrderingAndLateChanges(t *testing.T) {
	t.Run("init writer acquires exclusive lock first", func(t *testing.T) {
		fix := newAuthConsistencyFixture(t, 1)
		fix.initProject(t, fix.appA, "projA")
		beforeEntered := make(chan struct{})
		beforeRelease := make(chan struct{})
		initEntered := make(chan struct{})
		initRelease := make(chan struct{})
		var once sync.Once
		var initOnce sync.Once
		checkFinalBoundaryHook = func(stage, project, runID string) {
			if stage == "before_lock" {
				once.Do(func() { close(beforeEntered) })
				<-beforeRelease
			}
		}
		initInteractiveAfterWriteHook = func(rel string) error {
			if strings.HasPrefix(rel, "registry/") {
				initOnce.Do(func() { close(initEntered) })
				<-initRelease
			}
			return nil
		}
		t.Cleanup(func() {
			checkFinalBoundaryHook = nil
			initInteractiveAfterWriteHook = nil
			initStateLockAttemptHook = nil
		})
		checkDone := make(chan core.CheckOutput, 1)
		go func() { checkDone <- fix.appA.RunCheck(CheckRequest{Mode: "full"}) }()
		select {
		case <-beforeEntered:
		case <-time.After(8 * time.Second):
			t.Fatal("check did not reach final boundary before lock")
		}
		var initOut bytes.Buffer
		initDone := make(chan int, 1)
		go func() {
			initDone <- fix.appB.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: "projB"}, strings.NewReader("y\n"), &initOut)
		}()
		select {
		case <-initEntered:
		case <-time.After(8 * time.Second):
			t.Fatalf("writer did not acquire exclusive lock first: %s", initOut.String())
		}
		close(beforeRelease)
		var res core.CheckOutput
		select {
		case res = <-checkDone:
		case <-time.After(10 * time.Second):
			t.Fatal("check did not finish")
		}
		if res.Exit != 2 || res.Status != "incomplete" || !hasReason(res.Reasons, "state_busy") || len(res.Items) != 1 ||
			res.Items[0].State != "incomplete" || res.Items[0].Reason == nil || *res.Items[0].Reason != "state_busy" {
			t.Fatalf("check must fail closed state_busy when init writes first: %+v", res)
		}
		if got := fix.sealedReceipts(t, "projA"); got != 0 {
			t.Fatalf("state_busy boundary must not seal receipts: %d", got)
		}
		if got := stagingFileCount(t, fix.state); got != 0 {
			t.Fatalf("state_busy boundary must leave no staged receipts: %d", got)
		}
		close(initRelease)
		select {
		case code := <-initDone:
			if code != 0 {
				t.Fatalf("writer init should complete: %d %s", code, initOut.String())
			}
		case <-time.After(10 * time.Second):
			t.Fatal("writer init did not finish")
		}
		checkFinalBoundaryHook = nil
		initInteractiveAfterWriteHook = nil
		after := fix.appA.RunCheck(CheckRequest{Mode: "full"})
		if after.Exit != 0 || len(after.Items) != 1 || after.Items[0].Source == "none" {
			t.Fatalf("new check after transaction should work: %+v", after)
		}
	})

	t.Run("check shared lock first then writer enters", func(t *testing.T) {
		fix := newAuthConsistencyFixture(t, 1)
		fix.initProject(t, fix.appA, "projA")
		lockedEntered := make(chan struct{})
		lockedRelease := make(chan struct{})
		attemptSeen := make(chan struct{})
		var once sync.Once
		var attemptOnce sync.Once
		checkFinalBoundaryHook = func(stage, project, runID string) {
			if stage == "locked" {
				once.Do(func() { close(lockedEntered) })
				<-lockedRelease
			}
		}
		initStateLockAttemptHook = func(attempt int, busy bool) {
			if busy {
				attemptOnce.Do(func() { close(attemptSeen) })
			}
		}
		t.Cleanup(func() {
			checkFinalBoundaryHook = nil
			initStateLockAttemptHook = nil
		})
		checkDone := make(chan core.CheckOutput, 1)
		go func() { checkDone <- fix.appA.RunCheck(CheckRequest{Mode: "full"}) }()
		select {
		case <-lockedEntered:
		case <-time.After(8 * time.Second):
			t.Fatal("check did not acquire boundary shared lock")
		}
		var initOut bytes.Buffer
		initDone := make(chan int, 1)
		go func() {
			initDone <- fix.appB.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: "projB"}, strings.NewReader("y\n"), &initOut)
		}()
		select {
		case <-attemptSeen:
		case <-time.After(8 * time.Second):
			t.Fatal("writer did not contend for exclusive lock while check held shared lock")
		}
		close(lockedRelease)
		var res core.CheckOutput
		select {
		case res = <-checkDone:
		case <-time.After(10 * time.Second):
			t.Fatal("check did not finish")
		}
		if res.Exit != 0 || res.Status != "pass" || len(res.Items) != 1 || res.Items[0].Source != "executed" {
			t.Fatalf("check holding shared lock first should commit normally: %+v", res)
		}
		if got := fix.sealedReceipts(t, "projA"); got != 1 {
			t.Fatalf("check holding shared lock first should seal one receipt: %d", got)
		}
		select {
		case code := <-initDone:
			if code != 0 {
				t.Fatalf("writer should enter after check releases shared lock: %d %s", code, initOut.String())
			}
		case <-time.After(10 * time.Second):
			t.Fatal("writer did not finish after check released lock")
		}
		tf, xe := adapter.ParseTrust(mustReadFileApp(t, filepath.Join(fix.state, "trust.json")))
		if xe != nil || len(tf.Projects) != 2 {
			t.Fatalf("writer should observe committed trust plus its update: %v %+v", xe, tf)
		}
		checkFinalBoundaryHook = nil
		initStateLockAttemptHandlerCleanup()
	})

	for _, tc := range []struct {
		name    string
		mutate  func(t *testing.T, regPath, runID string)
		nextOK  bool
		nextRun bool
	}{
		{"disabled before seal", func(t *testing.T, regPath, _ string) {
			reg, xe := adapter.ParseRegistration(mustReadFileApp(t, regPath))
			if xe != nil {
				t.Fatal(xe)
			}
			reg.Enabled = false
			b, _ := json.MarshalIndent(reg, "", "  ")
			writeTestFile(t, regPath, string(b)+"\n", 0o600)
		}, false, false},
		{"generation changed before seal", func(t *testing.T, regPath, _ string) {
			reg, xe := adapter.ParseRegistration(mustReadFileApp(t, regPath))
			if xe != nil {
				t.Fatal(xe)
			}
			reg.Generation = 2
			b, _ := json.MarshalIndent(reg, "", "  ")
			writeTestFile(t, regPath, string(b)+"\n", 0o600)
		}, true, true},
		{"current run revoked before seal", func(t *testing.T, regPath, runID string) {
			reg, xe := adapter.ParseRegistration(mustReadFileApp(t, regPath))
			if xe != nil {
				t.Fatal(xe)
			}
			reg.RevokedRuns = append(reg.RevokedRuns, runID)
			b, _ := json.MarshalIndent(reg, "", "  ")
			writeTestFile(t, regPath, string(b)+"\n", 0o600)
		}, true, true},
	} {
		t.Run("late "+tc.name, func(t *testing.T) {
			fix := newAuthConsistencyFixture(t, 1)
			fix.initProject(t, fix.appA, "projA")
			regPath := filepath.Join(fix.state, "registry", "projA", "local-runner.json")
			var hookOnce sync.Once
			checkFinalBoundaryHook = func(stage, project, runID string) {
				if stage == "locked" {
					hookOnce.Do(func() { tc.mutate(t, regPath, runID) })
				}
			}
			t.Cleanup(func() { checkFinalBoundaryHook = nil })
			res := fix.appA.RunCheck(CheckRequest{Mode: "full"})
			if res.Exit != 2 || res.Status != "incomplete" || len(res.Items) != 1 || res.Items[0].State != "incomplete" ||
				res.Items[0].Reason == nil || *res.Items[0].Reason != "stale_report" || res.Items[0].Source != "none" {
				t.Fatalf("late registration change before seal must fail closed stale_report: %+v", res)
			}
			if !hasReason(res.Reasons, "stale_report") {
				t.Fatalf("top-level reasons should contain stale_report: %v", res.Reasons)
			}
			if got := fix.sealedReceipts(t, "projA"); got != 0 {
				t.Fatalf("late change before seal must not seal receipts: %d", got)
			}
			if got := stagingFileCount(t, fix.state); got != 0 {
				t.Fatalf("late change must not leave staged receipts: %d", got)
			}
			checkFinalBoundaryHook = nil
			callsBefore := fix.wrapperCalls(t)
			next := fix.appA.RunCheck(CheckRequest{Mode: "full"})
			if tc.nextOK {
				if !tc.nextRun || next.Exit != 0 || len(next.Items) != 1 || next.Items[0].Source != "executed" {
					t.Fatalf("next check with new generation/run should execute and pass: %+v", next)
				}
			} else {
				if next.Exit != 2 || len(next.Items) != 1 || next.Items[0].Reason == nil || *next.Items[0].Reason != "stale_report" {
					t.Fatalf("disabled registration must keep failing closed next check: %+v", next)
				}
				if fix.wrapperCalls(t) != callsBefore {
					t.Fatalf("disabled registration must not launch tool on next check")
				}
			}
		})
	}

	t.Run("reused item revoked at final boundary", func(t *testing.T) {
		fix := newAuthConsistencyFixture(t, 1)
		fix.initProject(t, fix.appA, "projA")
		first := fix.appA.RunCheck(CheckRequest{Mode: "full"})
		if first.Exit != 0 || len(first.Items) != 1 || first.Items[0].Source != "executed" {
			t.Fatalf("seed check failed: %+v", first)
		}
		if got := fix.sealedReceipts(t, "projA"); got != 1 {
			t.Fatalf("seed check seal count=%d", got)
		}
		calls := fix.wrapperCalls(t)
		regPath := filepath.Join(fix.state, "registry", "projA", "local-runner.json")
		var once sync.Once
		checkFinalBoundaryHook = func(stage, project, runID string) {
			if stage == "locked" {
				once.Do(func() {
					reg, xe := adapter.ParseRegistration(mustReadFileApp(t, regPath))
					if xe != nil {
						t.Fatal(xe)
					}
					reg.Enabled = false
					b, _ := json.MarshalIndent(reg, "", "  ")
					writeTestFile(t, regPath, string(b)+"\n", 0o600)
				})
			}
		}
		t.Cleanup(func() { checkFinalBoundaryHook = nil })
		res := fix.appA.RunCheck(CheckRequest{Mode: "full"})
		if res.Exit != 2 || len(res.Items) != 1 || res.Items[0].Source != "none" || res.Items[0].Reason == nil ||
			*res.Items[0].Reason != "stale_report" {
			t.Fatalf("reused item revoked before final boundary must not pass: %+v", res)
		}
		if fix.wrapperCalls(t) != calls {
			t.Fatalf("reused item revocation must not launch tool")
		}
		if got := fix.sealedReceipts(t, "projA"); got != 1 {
			t.Fatalf("reused revocation must not add receipts: %d", got)
		}
		checkFinalBoundaryHook = nil
		// Restore enabled: next check may legally reuse the valid existing receipt.
		reg, xe := adapter.ParseRegistration(mustReadFileApp(t, regPath))
		if xe != nil {
			t.Fatal(xe)
		}
		reg.Enabled = true
		b, _ := json.MarshalIndent(reg, "", "  ")
		writeTestFile(t, regPath, string(b)+"\n", 0o600)
		again := fix.appA.RunCheck(CheckRequest{Mode: "full"})
		if again.Exit != 0 || again.Items[0].Source != "reused" {
			t.Fatalf("restored valid registration should reuse valid receipt: %+v", again)
		}
		if fix.wrapperCalls(t) != calls {
			t.Fatalf("valid reuse must not execute tool")
		}
	})

	t.Run("post seal revocation rejects next reuse", func(t *testing.T) {
		fix := newAuthConsistencyFixture(t, 1)
		fix.initProject(t, fix.appA, "projA")
		first := fix.appA.RunCheck(CheckRequest{Mode: "full"})
		if first.Exit != 0 || first.Items[0].Source != "executed" {
			t.Fatalf("seed check failed: %+v", first)
		}
		calls := fix.wrapperCalls(t)
		regPath := filepath.Join(fix.state, "registry", "projA", "local-runner.json")
		// Disable after seal: next check must not pass by reuse or execute.
		reg, xe := adapter.ParseRegistration(mustReadFileApp(t, regPath))
		if xe != nil {
			t.Fatal(xe)
		}
		reg.Enabled = false
		b, _ := json.MarshalIndent(reg, "", "  ")
		writeTestFile(t, regPath, string(b)+"\n", 0o600)
		second := fix.appA.RunCheck(CheckRequest{Mode: "full"})
		if second.Exit != 2 || len(second.Items) != 1 || second.Items[0].Source != "none" ||
			second.Items[0].Reason == nil || *second.Items[0].Reason != "stale_report" {
			t.Fatalf("disabled registration after seal must reject reuse and execution: %+v", second)
		}
		if fix.wrapperCalls(t) != calls {
			t.Fatal("disabled registration must not execute tool after seal")
		}
		// Re-enable and revoke the existing receipt run: old receipt must not be reused.
		reg.Enabled = true
		oldRun := first.Run
		reg.RevokedRuns = append(reg.RevokedRuns, oldRun)
		b, _ = json.MarshalIndent(reg, "", "  ")
		writeTestFile(t, regPath, string(b)+"\n", 0o600)
		third := fix.appA.RunCheck(CheckRequest{Mode: "full"})
		if third.Exit != 0 || len(third.Items) != 1 || third.Items[0].Source != "executed" {
			t.Fatalf("revoked old receipt must not be reused; fresh execution expected: %+v", third)
		}
		if fix.wrapperCalls(t) != calls+1 {
			t.Fatalf("fresh execution expected once, calls=%d", fix.wrapperCalls(t))
		}
	})
}

func initStateLockAttemptHandlerCleanup() {
	initStateLockAttemptHook = nil
}

func TestR3JournalSizeCapRejectsBeforeWrites(t *testing.T) {
	needGofmtInternal(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "big")
	state := filepath.Join(base, "state")
	cache := filepath.Join(base, "cache")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(root, "go.mod"), "module example.com/big\n\ngo 1.24\n", 0o644)
	writeTestFile(t, filepath.Join(root, "main.go"), "package main\n\nfunc main() {}\n", 0o644)
	otherRoot := filepath.Join(base, "other")
	if err := os.MkdirAll(otherRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	trustDoc := map[string]any{
		"schema": 1,
		"projects": map[string]any{
			"other": map[string]any{
				"root": otherRoot, "producer": "p", "profile": "other-v1", "identityVersion": "1",
				"checks": map[string]any{"lint": map[string]any{"argv": []string{"true"}, "tool": "lint@1", "adapter": "json@1", "ruleDigest": strings.Repeat("a", 64)}},
			},
		},
	}
	tb, _ := json.MarshalIndent(trustDoc, "", "  ")
	trustPath := filepath.Join(state, "trust.json")
	writeTestFile(t, trustPath, string(tb)+"\n", 0o600)
	beforeTrust := mustReadFileApp(t, trustPath)
	// Valid JSON config with 13 MiB of leading whitespace; journal base64 would
	// exceed the independent 16 MiB safety cap.
	bigWhitespace := strings.Repeat(" ", 13<<20)
	cfgBody := `{"schema":1,"project":"big","target":null,"modules":[{"id":"root","root":".","dependsOn":[]}],"checks":[]}`
	cfgPath := filepath.Join(root, ".xmochi", "project.json")
	writeTestFile(t, cfgPath, bigWhitespace+cfgBody+"\n", 0o644)
	beforeCfg := mustReadFileApp(t, cfgPath)
	realRoot, _ := filepath.EvalSymlinks(root)
	env := &adapter.Env{Cwd: realRoot, StateDir: state, CacheDir: cache, Clock: time.Now}
	a := New(env)
	t.Cleanup(func() {
		for _, d := range []string{state, cache, root, otherRoot} {
			_ = filepath.Walk(d, func(p string, info os.FileInfo, err error) error {
				if err == nil {
					if info.IsDir() {
						_ = os.Chmod(p, 0o700)
					} else {
						_ = os.Chmod(p, 0o600)
					}
				}
				return nil
			})
		}
	})
	var out bytes.Buffer
	code := a.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: "big"}, strings.NewReader("y\n"), &out)
	if code != 2 || !strings.Contains(out.String(), "安全上限") {
		t.Fatalf("oversize journal must be rejected before writes: code=%d out=%s", code, out.String())
	}
	if !bytes.Equal(beforeTrust, mustReadFileApp(t, trustPath)) {
		t.Fatal("oversize journal rejection must not modify other project trust")
	}
	if !bytes.Equal(beforeCfg, mustReadFileApp(t, cfgPath)) {
		t.Fatal("oversize journal rejection must not modify config")
	}
	if _, err := os.Stat(filepath.Join(state, "registry", "big")); !os.IsNotExist(err) {
		t.Fatalf("oversize journal rejection must not write registry: %v", err)
	}
	if _, err := os.Stat(filepath.Join(state, "init-transaction.json")); !os.IsNotExist(err) {
		t.Fatalf("oversize journal rejection must not write journal: %v", err)
	}
}

// keep fmt imported for debugging helpers used by adjacent tests
var _ = fmt.Sprintf
