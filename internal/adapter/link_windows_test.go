//go:build windows

package adapter

import (
	"os"
	"os/exec"
	"testing"
)

func makeDirLink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err == nil {
		return
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "New-Item -ItemType Junction -Path $env:X_LINK -Target $env:X_TARGET | Out-Null")
	cmd.Env = append(os.Environ(), "X_LINK="+link, "X_TARGET="+target)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create junction %s -> %s: %v: %s", link, target, err, out)
	}
}

func tryFileSymlink(target, link string) error {
	return os.Symlink(target, link)
}
