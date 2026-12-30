package adapter

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAcquireLockContentionAndRelease(t *testing.T) {
	base := canonicalTempBase(t)
	env := &Env{Cwd: base, StateDir: filepath.Join(base, "state"), CacheDir: filepath.Join(base, "cache"), Clock: time.Now}
	unlock, err := env.AcquireLock("proj")
	if err != nil {
		t.Fatalf("first AcquireLock: %v", err)
	}
	env2 := &Env{Cwd: base, StateDir: filepath.Join(base, "state"), CacheDir: filepath.Join(base, "cache"), Clock: time.Now}
	if unlock2, err := env2.AcquireLock("proj"); err == nil {
		unlock2()
		t.Fatal("second AcquireLock must fail while first is held")
	} else if errCodeOf(err) != "lock_busy" {
		t.Fatalf("second AcquireLock error = %v, want lock_busy", err)
	}
	unlock()
	unlock3, err := env2.AcquireLock("proj")
	if err != nil {
		t.Fatalf("AcquireLock after release: %v", err)
	}
	unlock3()
}

func TestAcquireLockRejectsLinkedLockPath(t *testing.T) {
	base := canonicalTempBase(t)
	env := &Env{Cwd: base, StateDir: filepath.Join(base, "state"), CacheDir: filepath.Join(base, "cache"), Clock: time.Now}
	if err := env.EnsureStateDir(); err != nil {
		t.Fatal(err)
	}
	locks := filepath.Join(env.StateDir, "locks")
	if err := os.MkdirAll(locks, 0o700); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(base, "victim")
	if err := os.MkdirAll(victim, 0o700); err != nil {
		t.Fatal(err)
	}
	makeDirLink(t, victim, filepath.Join(locks, "linked.lock"))
	if unlock, err := env.AcquireLock("linked"); err == nil {
		unlock()
		t.Fatal("AcquireLock must reject reparse/symlink lock path")
	} else if errCodeOf(err) != "unsafe_link" {
		t.Fatalf("linked lock path error = %v, want unsafe_link", err)
	}
	if entries, _ := os.ReadDir(victim); len(entries) != 0 {
		t.Fatalf("lock through link mutated target: %v", entries)
	}
}

func TestWriteFileAtomicRejectsLinkedParentAndPreservesOld(t *testing.T) {
	base := canonicalTempBase(t)
	root := filepath.Join(base, "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	old := []byte("old-state\n")
	if _, err := WriteFileAtomic(root, "state.json", old, 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	makeDirLink(t, outside, filepath.Join(root, "linkdir"))
	if _, err := WriteFileAtomic(root, "linkdir/escape.json", []byte("new"), 0o600); err == nil || errCodeOf(err) != "unsafe_link" {
		t.Fatalf("WriteFileAtomic through linked dir should reject with unsafe_link: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "escape.json")); !os.IsNotExist(err) {
		t.Fatal("WriteFileAtomic wrote through linked directory")
	}
	got, err := os.ReadFile(filepath.Join(root, "state.json"))
	if err != nil || string(got) != string(old) {
		t.Fatalf("existing state changed: %q %v", got, err)
	}
	entries, _ := os.ReadDir(root)
	for _, ent := range entries {
		if len(ent.Name()) > 0 && ent.Name()[0] == '.' {
			t.Fatalf("temp file left behind: %s", ent.Name())
		}
	}
	// Replacing an existing file with a directory target must fail and preserve it.
	if _, err := WriteFileAtomic(root, "targetdir", []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "targetdir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "targetdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteFileAtomic(root, "targetdir", []byte("x"), 0o600); err == nil {
		t.Fatal("WriteFileAtomic should reject directory target")
	}
	if fi, err := os.Lstat(filepath.Join(root, "targetdir")); err != nil || !fi.IsDir() {
		t.Fatalf("directory target was altered: %v %v", fi, err)
	}
}

func TestWriteFileAtomicStatusReportsReplacedOnPostRenameSyncFailure(t *testing.T) {
	base := canonicalTempBase(t)
	root := filepath.Join(base, "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteFileAtomic(root, "state.json", []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	atomicSyncDirHook = func(dir string) error {
		if dir == root {
			return errors.New("simulated dir fsync failure")
		}
		return nil
	}
	defer func() { atomicSyncDirHook = nil }()
	created, replaced, err := WriteFileAtomicStatus(root, "state.json", []byte("new\n"), 0o600)
	if err == nil || !replaced || len(created) != 0 {
		t.Fatalf("post-rename sync failure should report replaced=true/error: created=%v replaced=%v err=%v", created, replaced, err)
	}
	got, rerr := os.ReadFile(filepath.Join(root, "state.json"))
	if rerr != nil || string(got) != "new\n" {
		t.Fatalf("rename should have replaced content before sync failure: %q %v", got, rerr)
	}
}

func TestSharedAndExclusiveLockCompatibility(t *testing.T) {
	base := canonicalTempBase(t)
	env1 := &Env{Cwd: base, StateDir: filepath.Join(base, "state"), CacheDir: filepath.Join(base, "cache"), Clock: time.Now}
	env2 := &Env{Cwd: base, StateDir: filepath.Join(base, "state"), CacheDir: filepath.Join(base, "cache"), Clock: time.Now}
	sh1, err := env1.AcquireSharedLock("shared-test")
	if err != nil {
		t.Fatalf("first shared lock: %v", err)
	}
	sh2, err := env2.AcquireSharedLock("shared-test")
	if err != nil {
		sh1()
		t.Fatalf("second shared lock must coexist: %v", err)
	}
	if ex, err := env1.AcquireLock("shared-test"); err == nil {
		ex()
		sh2()
		sh1()
		t.Fatal("exclusive lock must fail while shared locks held")
	} else if errCodeOf(err) != "lock_busy" {
		sh2()
		sh1()
		t.Fatalf("exclusive contention error=%v want lock_busy", err)
	}
	sh2()
	sh1()
	ex, err := env1.AcquireLock("shared-test")
	if err != nil {
		t.Fatalf("exclusive lock after shared release: %v", err)
	}
	if sh, err := env2.AcquireSharedLock("shared-test"); err == nil {
		sh()
		ex()
		t.Fatal("shared lock must fail while exclusive lock held")
	} else if errCodeOf(err) != "lock_busy" {
		ex()
		t.Fatalf("shared contention error=%v want lock_busy", err)
	}
	ex()
	sh3, err := env2.AcquireSharedLock("shared-test")
	if err != nil {
		t.Fatalf("shared lock after exclusive release: %v", err)
	}
	sh3()
}
