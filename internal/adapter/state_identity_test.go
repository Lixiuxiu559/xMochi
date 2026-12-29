package adapter

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestR3StateDirIdentityChangeRejected simulates a parent component identity
// swap between directory verification and the permission change. The hook is a
// deterministic test-only substitute for a concurrent filesystem race.
func TestR3StateDirIdentityChangeRejected(t *testing.T) {
	base := canonicalTempBase(t)
	stateDir := filepath.Join(base, "work", "parent", "state")
	writeBoundaryFixture(t, filepath.Join(stateDir, "keep.txt"), "state\n", 0o644)
	if err := os.Chmod(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	victimParent := filepath.Join(base, "victim")
	victimState := filepath.Join(victimParent, "state")
	writeBoundaryFixture(t, filepath.Join(victimState, "victim.txt"), "victim\n", 0o644)
	if err := os.Chmod(victimState, 0o755); err != nil {
		t.Fatal(err)
	}

	env := &Env{Cwd: base, StateDir: stateDir, CacheDir: filepath.Join(base, "cache"), Clock: time.Now}
	hookCalled := false
	statePathTestHook = func(stage, path string) {
		if stage != "before-chmod" || path != stateDir {
			return
		}
		hookCalled = true
		// Simulated controlled parent identity swap: replace the original
		// parent directory with a symlink to the victim parent. The original
		// directory is moved aside so both objects can be checked afterwards.
		parent := filepath.Dir(stateDir)
		saved := parent + "-original"
		if err := os.Rename(parent, saved); err != nil {
			t.Errorf("rename parent: %v", err)
			return
		}
		if err := os.Symlink(victimParent, parent); err != nil {
			t.Errorf("symlink parent: %v", err)
			return
		}
	}
	defer func() { statePathTestHook = nil }()

	err := env.EnsureStateDir()
	if err == nil || errCodeOf(err) != "identity_changed" {
		t.Fatalf("identity change should be rejected with identity_changed, got %v", err)
	}
	if !hookCalled {
		t.Fatal("deterministic identity hook was not invoked")
	}
	// Victim target and original verified directory must both retain their
	// content, permissions and file lists (no chmod/creation happened after
	// the identity changed).
	for _, dir := range []string{victimState, filepath.Join(base, "work", "parent-original", "state")} {
		fi, err := os.Lstat(dir)
		if err != nil {
			t.Fatalf("lstat %s: %v", dir, err)
		}
		if fi.Mode().Perm() != 0o755 {
			t.Fatalf("directory %s mode changed to %o", dir, fi.Mode().Perm())
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read %s: %v", dir, err)
		}
		want := "keep.txt"
		if dir == victimState {
			want = "victim.txt"
		}
		if len(entries) != 1 || entries[0].Name() != want {
			t.Fatalf("directory %s entries changed: %v", dir, entries)
		}
		b, err := os.ReadFile(filepath.Join(dir, want))
		if err != nil || len(b) == 0 {
			t.Fatalf("content of %s changed: %q %v", dir, b, err)
		}
	}
}
