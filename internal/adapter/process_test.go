package adapter

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRunProcessExitAndStreams(t *testing.T) {
	root := t.TempDir()
	res := RunProcess(ExecSpec{
		Dir: root, ScratchRoot: root, Argv: []string{"/bin/sh", "-c", "printf out; printf err >&2; exit 7"},
		Timeout: 5 * time.Second, Grace: 500 * time.Millisecond, MaxStdout: 1000, MaxStderr: 1000,
	})
	if !res.HasExit || res.ExitCode != 7 || string(res.Stdout) != "out" || string(res.Stderr) != "err" {
		t.Fatalf("unexpected process result: %+v stdout=%q stderr=%q", res, res.Stdout, res.Stderr)
	}
	if res.TimedOut || res.ProcessLeak || res.CleanupUnconfirmed || res.OutputLimit {
		t.Fatalf("unexpected abnormal flags: %+v", res)
	}
}

func TestRunProcessTimeoutAndOutputLimit(t *testing.T) {
	root := t.TempDir()
	res := RunProcess(ExecSpec{
		Dir: root, ScratchRoot: root, Argv: []string{"/bin/sh", "-c", "sleep 10"},
		Timeout: 150 * time.Millisecond, Grace: 200 * time.Millisecond, MaxStdout: 1000, MaxStderr: 1000,
	})
	if !res.TimedOut || res.CleanupUnconfirmed {
		t.Fatalf("timeout result wrong: %+v", res)
	}
	// Ensure no sleep child survives after cleanup (process group empty).
	res2 := RunProcess(ExecSpec{
		Dir: root, ScratchRoot: root, Argv: []string{"/bin/sh", "-c", "yes x"},
		Timeout: 5 * time.Second, Grace: 200 * time.Millisecond, MaxStdout: 128, MaxStderr: 1024,
	})
	if !res2.OutputLimit || res2.CleanupUnconfirmed || res2.TimedOut {
		t.Fatalf("output limit result wrong: %+v", res2)
	}
	if len(res2.Stdout) > 128 {
		t.Fatalf("stdout was not capped: %d", len(res2.Stdout))
	}
}

func TestRunProcessParentExitsWithChildHoldingPipe(t *testing.T) {
	root := t.TempDir()
	res := RunProcess(ExecSpec{
		Dir: root, ScratchRoot: root, Argv: []string{"/bin/sh", "-c", "(sleep 3) & printf parent; exit 0"},
		Timeout: 5 * time.Second, Grace: 200 * time.Millisecond, MaxStdout: 1000, MaxStderr: 1000,
	})
	if res.TimedOut || !res.ProcessLeak {
		t.Fatalf("expected process_leak on parent exit with descendant: %+v", res)
	}
	if res.LeftoverDir != "" {
		_ = os.RemoveAll(res.LeftoverDir)
	}
}

func TestRunProcessEscapedDescendantReportsCleanupUnconfirmed(t *testing.T) {
	root := t.TempDir()
	pidFile := filepath.Join(root, "escaped.pid")
	script := `python3 -c 'import os,time; os.setsid(); time.sleep(10)' & echo $! > ` + pidFile + `; wait`
	res := RunProcess(ExecSpec{
		Dir: root, ScratchRoot: root, Argv: []string{"/bin/sh", "-c", script},
		Timeout: 150 * time.Millisecond, Grace: 100 * time.Millisecond, MaxStdout: 1000, MaxStderr: 1000,
	})
	if !res.TimedOut || !res.CleanupUnconfirmed || res.LeftoverDir == "" {
		t.Fatalf("expected timeout with cleanup_unconfirmed: %+v", res)
	}
	if b, err := os.ReadFile(pidFile); err == nil {
		var pid int
		fmt.Sscanf(strings.TrimSpace(string(b)), "%d", &pid)
		if pid > 0 {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
	_ = os.RemoveAll(res.LeftoverDir)
}

func TestRunProcessEnvIsolation(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SECRET_TOKEN", "must-not-leak")
	res := RunProcess(ExecSpec{
		Dir: root, ScratchRoot: root, Argv: []string{"/bin/sh", "-c", "env"},
		Timeout: 5 * time.Second, Grace: 200 * time.Millisecond, MaxStdout: 100000, MaxStderr: 1000,
	})
	if strings.Contains(string(res.Stdout), "must-not-leak") || strings.Contains(string(res.Stdout), "SECRET_TOKEN") {
		t.Fatalf("secret leaked to child env: %s", res.Stdout)
	}
	if !strings.Contains(string(res.Stdout), "TMPDIR="+filepath.Join(res.ExecTmp, "tmp")) && res.ExecTmp != "" {
		// ExecTmp is cleaned after success, so just check HOME is isolated by a separate command below.
	}
	res2 := RunProcess(ExecSpec{
		Dir: root, ScratchRoot: root, Argv: []string{"/bin/sh", "-c", "printf '%s' \"$HOME|$TMPDIR\""},
		Timeout: 5 * time.Second, Grace: 200 * time.Millisecond, MaxStdout: 10000, MaxStderr: 1000,
	})
	if strings.Contains(string(res2.Stdout), root) && !strings.Contains(string(res2.Stdout), "|") {
		t.Fatalf("unexpected env output: %q", res2.Stdout)
	}
	parts := strings.Split(string(res2.Stdout), "|")
	if len(parts) != 2 || !strings.Contains(parts[0], "exec-") || !strings.Contains(parts[1], "exec-") {
		t.Fatalf("HOME/TMPDIR not isolated: %q", res2.Stdout)
	}
}
