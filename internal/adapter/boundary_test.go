package adapter

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func canonicalTempBase(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	if real, err := filepath.EvalSymlinks(base); err == nil {
		return real
	}
	return base
}

func writeBoundaryFixture(t *testing.T, p, data string, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), perm); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, perm); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotRegularDeletedAndMode(t *testing.T) {
	base := canonicalTempBase(t)
	root := filepath.Join(base, "repo")
	writeBoundaryFixture(t, filepath.Join(root, "src", "Refund.java"), "class Refund {}\n", 0o644)
	writeBoundaryFixture(t, filepath.Join(root, "中文 目录", "a.txt"), "中文内容\n", 0o644)
	runRel := "tools/" + exeNameForTest("run")
	writeBoundaryFixture(t, filepath.Join(root, "tools", exeNameForTest("run")), "#!/bin/sh\n", 0o755)
	snap, err := captureWorkspace(root, false)
	if err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]string{
		"src/Refund.java": "class Refund {}\n",
		"中文 目录/a.txt":     "中文内容\n",
		runRel:            "#!/bin/sh\n",
	} {
		f := snap.Files[p]
		if f == nil || string(f.Content) != want || f.Digest != core.DigestBytes([]byte(want)) {
			t.Fatalf("regular file %s wrong: %+v", p, f)
		}
	}
	if snap.Files[runRel].Mode != "100755" || snap.Files["src/Refund.java"].Mode != "100644" {
		t.Fatalf("modes wrong: %+v %+v", snap.Files[runRel], snap.Files["src/Refund.java"])
	}

	// Git-aware capture: tracked-but-deleted stays out of Files/Unsafe; untracked regular included.
	gitRoot := filepath.Join(base, "gitrepo")
	if err := os.MkdirAll(gitRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := runGit(context.Background(), gitRoot, nil, "init", "-q", "--template="); err != nil {
		t.Fatal(err)
	}
	out, code, stderr, err := runGit(context.Background(), gitRoot, []byte("deleted content"), "hash-object", "-w", "--stdin")
	if err != nil || code != 0 {
		t.Fatalf("hash-object: %v %d %s", err, code, stderr)
	}
	oid := strings.TrimSpace(string(out))
	if _, code, stderr, err := runGit(context.Background(), gitRoot, nil, "update-index", "--add", "--cacheinfo", "100644,"+oid+",gone.txt"); err != nil || code != 0 {
		t.Fatalf("update-index: %v %d %s", err, code, stderr)
	}
	writeBoundaryFixture(t, filepath.Join(gitRoot, "present.txt"), "ok\n", 0o644)
	snap, err = captureWorkspace(gitRoot, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.Files["gone.txt"]; ok {
		t.Fatalf("deleted tracked file must not be in Files: %+v", snap.Files["gone.txt"])
	}
	if _, ok := snap.Unsafe["gone.txt"]; ok {
		t.Fatalf("deleted tracked file must not be marked unsafe: %v", snap.Unsafe["gone.txt"])
	}
	if snap.Files["present.txt"] == nil {
		t.Fatalf("untracked present file missing: %+v", snap.Unsafe)
	}
}

func TestSnapshotParentAndFinalSymlinkRejected(t *testing.T) {
	base := canonicalTempBase(t)
	outside := filepath.Join(base, "outside")
	writeBoundaryFixture(t, filepath.Join(outside, "Refund.java"), "OUTSIDE_SECRET\n", 0o644)

	root := filepath.Join(base, "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	makeDirLink(t, outside, filepath.Join(root, "src"))
	writeBoundaryFixture(t, filepath.Join(root, "normal.txt"), "normal\n", 0o644)
	snap, err := captureWorkspace(root, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.Files["src/Refund.java"]; ok {
		t.Fatalf("parent symlink escaped root into Files: %+v", snap.Files["src/Refund.java"])
	}
	if snap.Unsafe["src"] != "unsafe_link" {
		t.Fatalf("parent symlink should be unsafe_link: %+v", snap.Unsafe)
	}
	for _, f := range snap.Files {
		if strings.Contains(string(f.Content), "OUTSIDE_SECRET") {
			t.Fatal("outside content leaked into snapshot")
		}
	}
	if snap.Files["normal.txt"] == nil {
		t.Fatal("normal file missing")
	}

	// Git-aware: index tracks src/Refund.java while worktree replaces src with a symlink outside.
	gitRoot := filepath.Join(base, "gitrepo")
	if err := os.MkdirAll(gitRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := runGit(context.Background(), gitRoot, nil, "init", "-q", "--template="); err != nil {
		t.Fatal(err)
	}
	out, code, stderr, err := runGit(context.Background(), gitRoot, []byte("INDEX_CONTENT"), "hash-object", "-w", "--stdin")
	if err != nil || code != 0 {
		t.Fatalf("hash-object: %v %d %s", err, code, stderr)
	}
	oid := strings.TrimSpace(string(out))
	if _, code, stderr, err := runGit(context.Background(), gitRoot, nil, "update-index", "--add", "--cacheinfo", "100644,"+oid+",src/Refund.java"); err != nil || code != 0 {
		t.Fatalf("update-index: %v %d %s", err, code, stderr)
	}
	makeDirLink(t, outside, filepath.Join(gitRoot, "src"))
	snap, err = captureWorkspace(gitRoot, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.Files["src/Refund.java"]; ok {
		t.Fatalf("git-aware parent symlink escaped: %+v", snap.Files["src/Refund.java"])
	}
	if snap.Unsafe["src/Refund.java"] != "unsafe_link" {
		t.Fatalf("git-aware parent symlink reason wrong: %+v", snap.Unsafe)
	}

	// Final symlink, absolute target and link loop are never followed.
	// Windows file symlinks need SeCreateSymbolicLinkPrivilege; when that is
	// unavailable the directory junction cases above still cover reparse
	// rejection on Windows.
	finalRoot := filepath.Join(base, "final")
	if err := os.MkdirAll(finalRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	linkErr := tryFileSymlink(filepath.Join(outside, "Refund.java"), filepath.Join(finalRoot, "file-link"))
	if linkErr == nil {
		linkErr = tryFileSymlink("loop-b", filepath.Join(finalRoot, "loop-a"))
	}
	if linkErr == nil {
		linkErr = tryFileSymlink("loop-a", filepath.Join(finalRoot, "loop-b"))
	}
	if linkErr != nil {
		t.Logf("file symlink unavailable: %v", linkErr)
		return
	}
	snap, err = captureWorkspace(finalRoot, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"file-link", "loop-a", "loop-b"} {
		if snap.Files[p] != nil {
			t.Fatalf("symlink %s must not enter Files", p)
		}
		if snap.Unsafe[p] != "unsafe_link" {
			t.Fatalf("symlink %s reason = %q", p, snap.Unsafe[p])
		}
	}
}

func TestStateDirSymlinkAndFIFORejectedBeforeMutation(t *testing.T) {
	base := canonicalTempBase(t)
	victim := filepath.Join(base, "victim")
	writeBoundaryFixture(t, filepath.Join(victim, "keep.txt"), "keep\n", 0o644)
	if err := os.Chmod(victim, 0o755); err != nil {
		t.Fatal(err)
	}
	linkState := filepath.Join(base, "state-link")
	makeDirLink(t, victim, linkState)
	env := &Env{Cwd: base, StateDir: linkState, CacheDir: filepath.Join(base, "cache"), Clock: time.Now}
	if err := env.EnsureStateDir(); err == nil || errCodeOf(err) != "unsafe_link" {
		t.Fatalf("EnsureStateDir should reject state symlink: %v", err)
	}
	if fi, err := os.Lstat(victim); err != nil || !dirModeEquals(fi, 0o755) {
		t.Fatalf("victim permissions changed: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(victim, "keep.txt")); err != nil || string(b) != "keep\n" {
		t.Fatalf("victim content changed: %q %v", b, err)
	}
	if entries, _ := os.ReadDir(victim); len(entries) != 1 {
		t.Fatalf("victim was written through state symlink: %v", entries)
	}
	if _, err := env.AcquireLock("x"); err == nil || errCodeOf(err) != "unsafe_link" {
		t.Fatalf("AcquireLock should reject tomeless symlink: %v", err)
	}
	if err := env.WriteServices(&core.ServiceRegistry{Schema: 1}); err == nil {
		t.Fatal("WriteServices should reject state symlink")
	}
	if _, _, _, err := env.ReadTrust(); err == nil || errCodeOf(err) != "unsafe_link" {
		t.Fatalf("ReadTrust should reject state symlink: %v", err)
	}
	if entries, _ := os.ReadDir(victim); len(entries) != 1 {
		t.Fatalf("state symlink target gained files: %v", entries)
	}

	// Parent directory symlink.
	parentLink := filepath.Join(base, "parent-link")
	makeDirLink(t, victim, parentLink)
	envParent := &Env{Cwd: base, StateDir: filepath.Join(parentLink, "xmochi"), CacheDir: filepath.Join(base, "cache")}
	if err := envParent.EnsureStateDir(); err == nil || errCodeOf(err) != "unsafe_link" {
		t.Fatalf("parent symlink should be rejected: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(victim, "xmochi")); !os.IsNotExist(err) {
		t.Fatal("parent symlink target was mutated")
	}

	// State path is a FIFO: must reject quickly and never block (POSIX only).
	stateFIFORejection(t, base)

	// NewEnv must not resolve a state symlink to its target.
	home := filepath.Join(base, "home")
	cfgDir, _ := setTestUserDirs(t, home)
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	newState := filepath.Join(cfgDir, "xmochi")
	makeDirLink(t, victim, newState)
	_, err := NewEnv()
	if err == nil || errCodeOf(err) != "unsafe_link" {
		t.Fatalf("NewEnv state symlink should be rejected without resolving target: %v", err)
	}
	if fi, err := os.Lstat(victim); err != nil || !dirModeEquals(fi, 0o755) {
		t.Fatalf("victim permissions changed via NewEnv/defer: %v %v", err, fi)
	}
	if entries, _ := os.ReadDir(victim); len(entries) != 1 {
		t.Fatalf("victim mutated via NewEnv: %v", entries)
	}

	// Cache symlink is rejected as well.
	cacheLink := filepath.Join(base, "cache-link")
	makeDirLink(t, victim, cacheLink)
	envCache := &Env{Cwd: base, StateDir: filepath.Join(base, "state-ok"), CacheDir: cacheLink}
	if err := envCache.EnsureCacheDir(); err == nil || errCodeOf(err) != "unsafe_link" {
		t.Fatalf("cache symlink should be rejected: %v", err)
	}
	if fi, err := os.Lstat(victim); err != nil || !dirModeEquals(fi, 0o755) {
		t.Fatalf("victim permissions changed via cache: %v %v", err, fi)
	}

	// Normal nested state directory creation still works with 0700.
	normal := filepath.Join(base, "normal", "deep", "state")
	envOK := &Env{Cwd: base, StateDir: normal, CacheDir: filepath.Join(base, "cache-ok")}
	if err := envOK.EnsureStateDir(); err != nil {
		t.Fatalf("normal EnsureStateDir failed: %v", err)
	}
	fi, err := os.Lstat(normal)
	if err != nil || !fi.IsDir() || !dirModeEquals(fi, 0o700) {
		t.Fatalf("normal state dir mode wrong: %v %v", err, fi)
	}
	unlock, err := envOK.AcquireLock("x")
	if err != nil {
		t.Fatalf("normal AcquireLock failed: %v", err)
	}
	unlock()
}

func errCodeOf(err error) string {
	if err == nil {
		return ""
	}
	var xe *XError
	if errors.As(err, &xe) {
		return xe.Code
	}
	return ""
}
