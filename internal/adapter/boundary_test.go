package adapter

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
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
	writeBoundaryFixture(t, filepath.Join(root, "tools", "run"), "#!/bin/sh\n", 0o755)
	snap, err := captureWorkspace(root, false)
	if err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]string{
		"src/Refund.java": "class Refund {}\n",
		"中文 目录/a.txt":     "中文内容\n",
		"tools/run":       "#!/bin/sh\n",
	} {
		f := snap.Files[p]
		if f == nil || string(f.Content) != want || f.Digest != core.DigestBytes([]byte(want)) {
			t.Fatalf("regular file %s wrong: %+v", p, f)
		}
	}
	if snap.Files["tools/run"].Mode != "100755" || snap.Files["src/Refund.java"].Mode != "100644" {
		t.Fatalf("modes wrong: %+v %+v", snap.Files["tools/run"], snap.Files["src/Refund.java"])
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
	if err := os.Symlink(outside, filepath.Join(root, "src")); err != nil {
		t.Fatal(err)
	}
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
	if err := os.Symlink(outside, filepath.Join(gitRoot, "src")); err != nil {
		t.Fatal(err)
	}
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
	finalRoot := filepath.Join(base, "final")
	if err := os.MkdirAll(finalRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "Refund.java"), filepath.Join(finalRoot, "file-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("loop-b", filepath.Join(finalRoot, "loop-a")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("loop-a", filepath.Join(finalRoot, "loop-b")); err != nil {
		t.Fatal(err)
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

func TestSnapshotFIFODoesNotBlock(t *testing.T) {
	base := canonicalTempBase(t)
	root := filepath.Join(base, "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(root, "pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct {
		snap *core.Snapshot
		err  error
	}, 1)
	go func() {
		snap, err := captureWorkspace(root, false)
		done <- struct {
			snap *core.Snapshot
			err  error
		}{snap, err}
	}()
	select {
	case res := <-done:
		if res.err != nil {
			t.Fatal(res.err)
		}
		if res.snap.Files["pipe"] != nil {
			t.Fatalf("FIFO must not enter Files: %+v", res.snap.Files["pipe"])
		}
		if res.snap.Unsafe["pipe"] != "unsupported_type" {
			t.Fatalf("FIFO reason = %q", res.snap.Unsafe["pipe"])
		}
	case <-time.After(2 * time.Second):
		t.Fatal("captureWorkspace blocked on FIFO")
	}

	// Git-aware capture must also not hang on a FIFO (tracked or untracked).
	gitRoot := filepath.Join(base, "gitrepo")
	if err := os.MkdirAll(gitRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := runGit(context.Background(), gitRoot, nil, "init", "-q", "--template="); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(gitRoot, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	done2 := make(chan error, 1)
	go func() {
		snap, err := captureWorkspace(gitRoot, true)
		if err == nil {
			if snap.Files["pipe"] != nil {
				err = errors.New("FIFO entered Files")
			}
		}
		done2 <- err
	}()
	select {
	case err := <-done2:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("git-aware capture blocked on FIFO")
	}
}

func TestSnapshotRaceSwapSymlinkOrFIFOCannotEscapeOrBlock(t *testing.T) {
	base := canonicalTempBase(t)
	root := filepath.Join(base, "repo")
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	insidePath := filepath.Join(root, "src", "Refund.java")
	writeBoundaryFixture(t, insidePath, "INSIDE_OK\n", 0o644)
	outsideFile := filepath.Join(base, "outside-secret.txt")
	writeBoundaryFixture(t, outsideFile, "OUTSIDE_SECRET\n", 0o644)
	linkTmp := filepath.Join(root, "src", ".swap-link")
	fifoTmp := filepath.Join(root, "src", ".swap-fifo")
	regularTmp := filepath.Join(root, "src", ".swap-regular")
	writeBoundaryFixture(t, regularTmp, "INSIDE_OK\n", 0o644)
	if err := os.Symlink(outsideFile, linkTmp); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(fifoTmp, 0o600); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	swapped := make(chan struct{})
	go func() {
		defer close(swapped)
		i := 0
		for {
			select {
			case <-stop:
				return
			default:
			}
			switch i % 3 {
			case 0:
				_ = os.Rename(linkTmp, insidePath)
				_ = os.Symlink(outsideFile, linkTmp)
			case 1:
				_ = os.Rename(fifoTmp, insidePath)
				_ = syscall.Mkfifo(fifoTmp, 0o600)
			case 2:
				_ = os.Rename(regularTmp, insidePath)
				_ = os.WriteFile(regularTmp, []byte("INSIDE_OK\n"), 0o644)
			}
			i++
		}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for i := 0; i < 40 && time.Now().Before(deadline); i++ {
		done := make(chan struct {
			snap *core.Snapshot
			err  error
		}, 1)
		go func() {
			snap, err := captureWorkspace(root, false)
			done <- struct {
				snap *core.Snapshot
				err  error
			}{snap, err}
		}()
		select {
		case res := <-done:
			if res.err != nil {
				continue
			}
			if f := res.snap.Files["src/Refund.java"]; f != nil && strings.Contains(string(f.Content), "OUTSIDE_SECRET") {
				close(stop)
				<-swapped
				t.Fatal("race swap leaked outside file content into snapshot")
			}
		case <-time.After(2 * time.Second):
			close(stop)
			<-swapped
			t.Fatal("race swap caused capture to block (FIFO/link)")
		}
	}
	close(stop)
	<-swapped
	_ = os.Remove(linkTmp)
	_ = os.Remove(fifoTmp)
	_ = os.Remove(regularTmp)
}

func TestStateDirSymlinkAndFIFORejectedBeforeMutation(t *testing.T) {
	base := canonicalTempBase(t)
	victim := filepath.Join(base, "victim")
	writeBoundaryFixture(t, filepath.Join(victim, "keep.txt"), "keep\n", 0o644)
	if err := os.Chmod(victim, 0o755); err != nil {
		t.Fatal(err)
	}
	linkState := filepath.Join(base, "state-link")
	if err := os.Symlink(victim, linkState); err != nil {
		t.Fatal(err)
	}
	env := &Env{Cwd: base, StateDir: linkState, CacheDir: filepath.Join(base, "cache"), Clock: time.Now}
	if err := env.EnsureStateDir(); err == nil || errCodeOf(err) != "unsafe_link" {
		t.Fatalf("EnsureStateDir should reject state symlink: %v", err)
	}
	if fi, err := os.Lstat(victim); err != nil || fi.Mode().Perm() != 0o755 {
		t.Fatalf("victim permissions changed: %v %o", err, fi.Mode().Perm())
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
	if err := os.Symlink(victim, parentLink); err != nil {
		t.Fatal(err)
	}
	envParent := &Env{Cwd: base, StateDir: filepath.Join(parentLink, "xmochi"), CacheDir: filepath.Join(base, "cache")}
	if err := envParent.EnsureStateDir(); err == nil || errCodeOf(err) != "unsafe_link" {
		t.Fatalf("parent symlink should be rejected: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(victim, "xmochi")); !os.IsNotExist(err) {
		t.Fatal("parent symlink target was mutated")
	}

	// State path is a FIFO: must reject quickly and never block.
	fifoState := filepath.Join(base, "state-fifo")
	if err := syscall.Mkfifo(fifoState, 0o600); err != nil {
		t.Fatal(err)
	}
	envFIFO := &Env{Cwd: base, StateDir: fifoState, CacheDir: filepath.Join(base, "cache")}
	done := make(chan error, 1)
	go func() { done <- envFIFO.EnsureStateDir() }()
	select {
	case err := <-done:
		if err == nil || errCodeOf(err) != "invalid_file" {
			t.Fatalf("FIFO state dir should be invalid_file: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("EnsureStateDir blocked on FIFO state path")
	}
	if fi, err := os.Lstat(fifoState); err != nil || fi.Mode()&os.ModeNamedPipe == 0 {
		t.Fatalf("FIFO state path was altered: %v %v", err, fi)
	}

	// NewEnv must not resolve a state symlink to its target.
	home := filepath.Join(base, "home")
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		t.Skip("UserConfigDir unavailable")
	}
	oldHome := os.Getenv("HOME")
	_ = oldHome
	t.Setenv("HOME", home)
	cfgDir, _ = os.UserConfigDir()
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	newState := filepath.Join(cfgDir, "xmochi")
	if err := os.Symlink(victim, newState); err != nil {
		t.Fatal(err)
	}
	_, err = NewEnv()
	if err == nil || errCodeOf(err) != "unsafe_link" {
		t.Fatalf("NewEnv state symlink should be rejected without resolving target: %v", err)
	}
	if fi, err := os.Lstat(victim); err != nil || fi.Mode().Perm() != 0o755 {
		t.Fatalf("victim permissions changed via NewEnv/defer: %v %v", err, fi)
	}
	if entries, _ := os.ReadDir(victim); len(entries) != 1 {
		t.Fatalf("victim mutated via NewEnv: %v", entries)
	}

	// Cache symlink is rejected as well.
	cacheLink := filepath.Join(base, "cache-link")
	if err := os.Symlink(victim, cacheLink); err != nil {
		t.Fatal(err)
	}
	envCache := &Env{Cwd: base, StateDir: filepath.Join(base, "state-ok"), CacheDir: cacheLink}
	if err := envCache.EnsureCacheDir(); err == nil || errCodeOf(err) != "unsafe_link" {
		t.Fatalf("cache symlink should be rejected: %v", err)
	}
	if fi, err := os.Lstat(victim); err != nil || fi.Mode().Perm() != 0o755 {
		t.Fatalf("victim permissions changed via cache: %v %v", err, fi)
	}

	// Normal nested state directory creation still works with 0700.
	normal := filepath.Join(base, "normal", "deep", "state")
	envOK := &Env{Cwd: base, StateDir: normal, CacheDir: filepath.Join(base, "cache-ok")}
	if err := envOK.EnsureStateDir(); err != nil {
		t.Fatalf("normal EnsureStateDir failed: %v", err)
	}
	fi, err := os.Lstat(normal)
	if err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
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
