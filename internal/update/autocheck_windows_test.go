//go:build windows

package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func makeJunction(t *testing.T, target, link string) {
	t.Helper()
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "New-Item -ItemType Junction -Path $env:X_LINK -Target $env:X_TARGET | Out-Null")
	cmd.Env = append(os.Environ(), "X_LINK="+link, "X_TARGET="+target)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create junction %s -> %s: %v: %s", link, target, err, out)
	}
}

func TestAutoCheckWindowsRejectsJunctionCacheAndLockPaths(t *testing.T) {
	base := evalTemp(t)
	victim := filepath.Join(base, "victim")
	if err := os.MkdirAll(victim, 0o700); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(base, "parent")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	linkedCache := filepath.Join(parent, "xmochi")
	makeJunction(t, victim, linkedCache)
	if unlock, ok := acquireCheckLock(linkedCache); ok {
		unlock()
		t.Fatal("acquireCheckLock must reject a junction cache directory")
	}
	if err := writeCheckCache(linkedCache, time.Now(), "v1.2.0"); err == nil {
		t.Fatal("writeCheckCache must reject a junction cache directory")
	}
	if entries, _ := os.ReadDir(victim); len(entries) != 0 {
		t.Fatalf("junction cache target was mutated: %v", entries)
	}
	cacheDir := filepath.Join(base, "cache")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	makeJunction(t, victim, filepath.Join(cacheDir, checkLockFileName))
	if unlock, ok := acquireCheckLock(cacheDir); ok {
		unlock()
		t.Fatal("acquireCheckLock must reject a junction lock path")
	}
	if entries, _ := os.ReadDir(victim); len(entries) != 0 {
		t.Fatalf("junction lock target was mutated: %v", entries)
	}
}
