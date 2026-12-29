package adapter

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// TestR3StateDirIdentityChangeRejected simulates a parent component identity
// swap between directory verification and the permission change. The hook is a
// deterministic test-only substitute for a concurrent filesystem race.
func TestR3StateDirIdentityChangeRejected(t *testing.T) {
	if runtime.GOOS == "windows" {
		// Open directory handles on Windows do not share delete access, so the
		// concurrent-rename hook cannot rename an ancestor while it is open.
		// Verify the identity chain check directly instead: capture the chain,
		// replace the final directory object, and require rejection.
		base := canonicalTempBase(t)
		stateDir := filepath.Join(base, "work", "parent", "state")
		writeBoundaryFixture(t, filepath.Join(stateDir, "keep.txt"), "state\n", 0o644)
		if err := os.Chmod(stateDir, 0o755); err != nil {
			t.Fatal(err)
		}
		abs, err := absClean(stateDir)
		if err != nil {
			t.Fatal(err)
		}
		root, parts := splitStatePath(abs)
		cur, err := os.OpenRoot(root)
		if err != nil {
			t.Fatal(err)
		}
		var chain []stateDirStep
		for _, part := range parts {
			fi, err := cur.Lstat(part)
			if err != nil {
				cur.Close()
				t.Fatal(err)
			}
			child, err := cur.OpenRoot(part)
			if err != nil {
				cur.Close()
				t.Fatal(err)
			}
			cinfo, err := child.Stat(".")
			if err != nil {
				child.Close()
				cur.Close()
				t.Fatal(err)
			}
			cur.Close()
			cur = child
			chain = append(chain, stateDirStep{name: part, info: cinfo})
			_ = fi
		}
		cur.Close()
		saved := stateDir + "-original"
		if err := os.Rename(stateDir, saved); err != nil {
			t.Fatalf("rename state dir: %v", err)
		}
		victim := filepath.Join(base, "victim-state")
		writeBoundaryFixture(t, filepath.Join(victim, "victim.txt"), "victim\n", 0o644)
		if err := os.Chmod(victim, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(victim, stateDir); err != nil {
			t.Fatalf("replace state dir: %v", err)
		}
		err = verifyStateChain(root, parts, chain)
		if err == nil || errCodeOf(err) != "identity_changed" {
			t.Fatalf("identity swap must be rejected with identity_changed, got %v", err)
		}
		if fi, err := os.Lstat(stateDir); err != nil || !dirModeEquals(fi, 0o755) {
			t.Fatalf("replacement directory changed: %v %v", fi, err)
		}
		if b, err := os.ReadFile(filepath.Join(stateDir, "victim.txt")); err != nil || string(b) != "victim\n" {
			t.Fatalf("replacement directory content changed: %q %v", b, err)
		}
		if b, err := os.ReadFile(filepath.Join(saved, "keep.txt")); err != nil || string(b) != "state\n" {
			t.Fatalf("original directory content changed: %q %v", b, err)
		}
		return
	}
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
		makeDirLink(t, victimParent, parent)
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
		if !dirModeEquals(fi, 0o755) {
			t.Fatalf("directory %s mode changed: %v", dir, fi.Mode())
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
