//go:build !windows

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

func stateFIFORejection(t *testing.T, base string) {
	t.Helper()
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
}
