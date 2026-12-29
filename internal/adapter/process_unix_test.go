//go:build !windows

package adapter

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func runPlatformHelperMode(mode string, rest []string) (bool, int) {
	if mode != "escaped_parent" {
		return false, 0
	}
	if len(rest) < 1 {
		return true, 2
	}
	pidFile := rest[0]
	child := spawnHelper("hold_pid", pidFile)
	child.Stdout = os.Stdout
	child.Stderr = os.Stderr
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := child.Start(); err != nil {
		return true, 2
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(pidFile); err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(60 * time.Second)
	return true, 0
}

func TestRunProcessEscapedDescendantReportsCleanupUnconfirmed(t *testing.T) {
	root := t.TempDir()
	pidFile := filepath.Join(root, "escaped.pid")
	res := runHelperProcess(t, root, root, "escaped_parent", []string{pidFile}, 400*time.Millisecond, 150*time.Millisecond, 1000, 1000, nil)
	if !res.TimedOut || !res.CleanupUnconfirmed || res.LeftoverDir == "" {
		t.Fatalf("expected timeout with cleanup_unconfirmed: %+v", res)
	}
	if b, err := os.ReadFile(pidFile); err == nil {
		if pid, perr := strconv.Atoi(strings.TrimSpace(string(b))); perr == nil && pid > 0 {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
	_ = os.RemoveAll(res.LeftoverDir)
	// Ensure the helper's own escaped child is gone before returning.
	if b, err := os.ReadFile(pidFile); err == nil {
		if pid, perr := strconv.Atoi(strings.TrimSpace(string(b))); perr == nil && pid > 0 {
			waitProcessGone(t, pid)
		}
	}
}
