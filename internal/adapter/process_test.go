package adapter

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func exeNameForTest(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

func TestProcessHelper(t *testing.T) {
	idx := -1
	for i, a := range os.Args {
		if a == "--" {
			idx = i
			break
		}
	}
	if idx < 0 || idx+1 >= len(os.Args) {
		return
	}
	mode := os.Args[idx+1]
	rest := os.Args[idx+2:]
	if handled, code := runPlatformHelperMode(mode, rest); handled {
		os.Exit(code)
	}
	os.Exit(runHelperMode(mode, rest))
}

func helperArgs(mode string, rest ...string) []string {
	exe, err := os.Executable()
	if err != nil {
		panic(err)
	}
	args := []string{exe, "-test.run=TestProcessHelper", "--", mode}
	return append(args, rest...)
}

func spawnHelper(mode string, rest ...string) *exec.Cmd {
	args := helperArgs(mode, rest...)
	return exec.Command(args[0], args[1:]...)
}

func runHelperMode(mode string, rest []string) int {
	switch mode {
	case "echo_exit":
		_, _ = os.Stdout.WriteString("out")
		_, _ = os.Stderr.WriteString("err")
		return 7
	case "sleep", "cancel_sleep":
		time.Sleep(60 * time.Second)
		return 0
	case "flood":
		buf := make([]byte, 32*1024)
		for i := range buf {
			buf[i] = 'x'
		}
		for {
			if _, err := os.Stdout.Write(buf); err != nil {
				return 0
			}
		}
	case "hold_pid":
		if len(rest) < 1 {
			return 2
		}
		if err := os.WriteFile(rest[0], []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
			return 2
		}
		time.Sleep(60 * time.Second)
		return 0
	case "leak_parent":
		if len(rest) < 1 {
			return 2
		}
		child := spawnHelper("hold_pid", rest[0])
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			return 2
		}
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(rest[0]); err == nil {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		_, _ = os.Stdout.WriteString("parent")
		return 0
	case "tree":
		if len(rest) < 1 {
			return 2
		}
		child := spawnHelper("tree_child", rest[0])
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			return 2
		}
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(rest[0]); err == nil {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		time.Sleep(60 * time.Second)
		return 0
	case "tree_child":
		if len(rest) < 1 {
			return 2
		}
		grandFile := rest[0] + ".grand"
		grand := spawnHelper("hold_pid", grandFile)
		grand.Stdout = os.Stdout
		grand.Stderr = os.Stderr
		if err := grand.Start(); err != nil {
			return 2
		}
		deadline := time.Now().Add(3 * time.Second)
		var grandPid string
		for time.Now().Before(deadline) {
			if b, err := os.ReadFile(grandFile); err == nil {
				grandPid = strings.TrimSpace(string(b))
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if grandPid == "" {
			return 2
		}
		if err := os.WriteFile(rest[0], []byte(fmt.Sprintf("%d %s", os.Getpid(), grandPid)), 0o600); err != nil {
			return 2
		}
		time.Sleep(60 * time.Second)
		return 0
	case "env_dump":
		for _, kv := range os.Environ() {
			_, _ = os.Stdout.WriteString(kv + "\n")
		}
		return 0
	default:
		return 2
	}
}

func runHelperProcess(t *testing.T, root, scratch, mode string, rest []string, timeout, grace time.Duration, maxOut, maxErr int64, cancel <-chan struct{}) ExecResult {
	t.Helper()
	return RunProcess(ExecSpec{
		Dir: root, ScratchRoot: scratch, Argv: helperArgs(mode, rest...),
		Timeout: timeout, Grace: grace, MaxStdout: maxOut, MaxStderr: maxErr, Cancel: cancel,
	})
}

func waitProcessGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !pidAlive(pid) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("process %d is still alive after cleanup", pid)
}

func TestRunProcessExitAndStreams(t *testing.T) {
	root := t.TempDir()
	res := runHelperProcess(t, root, root, "echo_exit", nil, 10*time.Second, 500*time.Millisecond, 1000, 1000, nil)
	if !res.HasExit || res.ExitCode != 7 || string(res.Stdout) != "out" || string(res.Stderr) != "err" {
		t.Fatalf("unexpected process result: %+v stdout=%q stderr=%q", res, res.Stdout, res.Stderr)
	}
	if res.TimedOut || res.ProcessLeak || res.CleanupUnconfirmed || res.OutputLimit {
		t.Fatalf("unexpected abnormal flags: %+v", res)
	}
}

func TestRunProcessTimeoutAndOutputLimit(t *testing.T) {
	root := t.TempDir()
	res := runHelperProcess(t, root, root, "sleep", nil, 150*time.Millisecond, 200*time.Millisecond, 1000, 1000, nil)
	if !res.TimedOut || res.CleanupUnconfirmed {
		t.Fatalf("timeout result wrong: %+v", res)
	}
	res2 := runHelperProcess(t, root, root, "flood", nil, 5*time.Second, 200*time.Millisecond, 128, 1024, nil)
	if !res2.OutputLimit || res2.CleanupUnconfirmed || res2.TimedOut {
		t.Fatalf("output limit result wrong: %+v", res2)
	}
	if len(res2.Stdout) > 128 {
		t.Fatalf("stdout was not capped: %d", len(res2.Stdout))
	}
}

func TestRunProcessCancel(t *testing.T) {
	root := t.TempDir()
	cancel := make(chan struct{})
	done := make(chan ExecResult, 1)
	go func() {
		done <- runHelperProcess(t, root, root, "cancel_sleep", nil, 5*time.Second, 200*time.Millisecond, 1000, 1000, cancel)
	}()
	time.Sleep(150 * time.Millisecond)
	close(cancel)
	select {
	case res := <-done:
		if !res.Canceled || res.CleanupUnconfirmed {
			t.Fatalf("cancel result wrong: %+v", res)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled process did not finish")
	}
}

func TestRunProcessParentExitsWithChildHoldingPipe(t *testing.T) {
	root := t.TempDir()
	pidFile := filepath.Join(root, "leak.pid")
	res := runHelperProcess(t, root, root, "leak_parent", []string{pidFile}, 5*time.Second, 200*time.Millisecond, 1000, 1000, nil)
	if res.TimedOut || !res.ProcessLeak {
		t.Fatalf("expected process_leak on parent exit with descendant: %+v", res)
	}
	if res.LeftoverDir != "" {
		_ = os.RemoveAll(res.LeftoverDir)
	}
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("child pid file missing: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatalf("bad child pid: %q", b)
	}
	waitProcessGone(t, pid)
}

func TestRunProcessTimeoutKillsProcessTree(t *testing.T) {
	root := t.TempDir()
	pidFile := filepath.Join(root, "tree.pids")
	res := runHelperProcess(t, root, root, "tree", []string{pidFile}, 1*time.Second, 250*time.Millisecond, 1000, 1000, nil)
	if !res.TimedOut || res.CleanupUnconfirmed {
		t.Fatalf("timeout result wrong: %+v", res)
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("tree pid file missing (timeout fired before descendants started?): %v", err)
	}
	fields := strings.Fields(string(raw))
	if len(fields) != 2 {
		t.Fatalf("unexpected pid file content: %q", raw)
	}
	for _, f := range fields {
		pid, err := strconv.Atoi(f)
		if err != nil {
			t.Fatalf("bad pid %q", f)
		}
		waitProcessGone(t, pid)
	}
}

func TestRunProcessEnvIsolation(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SECRET_TOKEN", "must-not-leak")
	res := runHelperProcess(t, root, root, "env_dump", nil, 10*time.Second, 200*time.Millisecond, 100000, 1000, nil)
	if !res.HasExit || res.ExitCode != 0 {
		t.Fatalf("env dump failed: %+v", res)
	}
	out := string(res.Stdout)
	if strings.Contains(out, "must-not-leak") || strings.Contains(out, "SECRET_TOKEN") {
		t.Fatalf("secret leaked to child env: %s", out)
	}
	values := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if i := strings.IndexByte(line, '='); i > 0 {
			values[strings.ToUpper(line[:i])] = line[i+1:]
		}
	}
	homeKey := "HOME"
	if runtime.GOOS == "windows" {
		homeKey = "USERPROFILE"
	}
	home := values[homeKey]
	if !strings.Contains(home, root) || !strings.Contains(home, "exec-") {
		t.Fatalf("%s not isolated: %q", homeKey, home)
	}
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		v := values[key]
		if v != "" && (!strings.Contains(v, root) || !strings.Contains(v, "exec-")) {
			t.Fatalf("%s not isolated: %q", key, v)
		}
	}
	if values["TMPDIR"] == "" && values["TMP"] == "" && values["TEMP"] == "" {
		t.Fatal("no temporary directory variable set for child")
	}
}

func TestRunProcessMissingAndRelativePathSafety(t *testing.T) {
	root := t.TempDir()
	res := RunProcess(ExecSpec{Dir: root, ScratchRoot: root, Argv: []string{"definitely-missing-tool-xyz"}})
	if !res.MissingTool || res.StartError != "" {
		t.Fatalf("missing tool result wrong: %+v", res)
	}
	res = RunProcess(ExecSpec{Dir: root, ScratchRoot: root, Argv: []string{"../escape-tool"}})
	if res.MissingTool || !strings.Contains(res.StartError, "escape") {
		t.Fatalf("relative escape should be rejected: %+v", res)
	}
	res = RunProcess(ExecSpec{Dir: root, ScratchRoot: root, Argv: []string{filepath.Join(root, "missing-abs-tool")}})
	if !res.MissingTool {
		t.Fatalf("absolute missing should be MissingTool: %+v", res)
	}
	res = RunProcess(ExecSpec{Dir: root, ScratchRoot: root, Argv: []string{"bad\x00tool"}})
	if res.StartError == "" || !strings.Contains(res.StartError, "NUL") {
		t.Fatalf("NUL argv0 should be rejected: %+v", res)
	}
}

func TestRunProcessRejectsLinkedExecutable(t *testing.T) {
	base := canonicalTempBase(t)
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	toolName := exeNameForTest("tool")
	if err := os.WriteFile(filepath.Join(outside, toolName), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	makeDirLink(t, outside, filepath.Join(root, "linked"))
	res := RunProcess(ExecSpec{Dir: root, ScratchRoot: root, Argv: []string{"linked/" + toolName}})
	if res.StartError == "" || (!strings.Contains(res.StartError, "unsafe") && !strings.Contains(res.StartError, "symlink")) {
		t.Fatalf("linked directory executable should be rejected: %+v", res)
	}
}
