//go:build windows

package uninstall

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func testFileExpectation(t *testing.T, path string) fileExpectation {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := hashFileNoFollow(path)
	if err != nil {
		t.Fatal(err)
	}
	return fileExpectation{
		identity: fileIdentity(path, fi), size: fi.Size(), mtime: fi.ModTime().UnixNano(),
		mode: fi.Mode().Perm(), digest: digest,
	}
}

func clearWindowsHooks() {
	WindowsBeforeSyncMarkHook = nil
	WindowsAfterSyncCloseHook = nil
	WindowsSyncPathQueryHook = nil
	WindowsMarkDeleteOnCloseHook = nil
	StartHandleCleanupHelperHook = nil
}

func TestWindowsSyncDeleteFourStates(t *testing.T) {
	for _, mode := range []string{"file", "claimed-executable"} {
		for _, tc := range []struct {
			name   string
			status string
			reason string
		}{
			{"gone", "deleted", ""},
			{"replaced", "retained", "replaced"},
			{"still_present", "retained", "still_present"},
			{"query_failed", "retained", "query_failed"},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				defer clearWindowsHooks()
				clearWindowsHooks()
				dir := t.TempDir()
				path := filepath.Join(dir, "target.bin")
				content := "approved-content-for-sync-state\n"
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
				var expected fileExpectation
				var snap fileSnapshot
				var err error
				if mode == "file" {
					expected = testFileExpectation(t, path)
				} else {
					fi, serr := os.Lstat(path)
					if serr != nil {
						t.Fatal(serr)
					}
					snap, err = snapshotExecutable(path, fi)
					if err != nil {
						t.Fatal(err)
					}
				}
				switch tc.name {
				case "replaced":
					WindowsAfterSyncCloseHook = func(p string) {
						if p == path {
							if werr := os.WriteFile(path, []byte("concurrent-replacement\n"), 0o600); werr != nil {
								t.Fatalf("create replacement: %v", werr)
							}
						}
					}
				case "still_present":
					backup := path + ".held-link"
					if lerr := os.Link(path, backup); lerr != nil {
						t.Fatalf("create held hardlink: %v", lerr)
					}
					WindowsAfterSyncCloseHook = func(p string) {
						if p != path {
							return
						}
						if _, serr := os.Lstat(backup); serr == nil {
							if rerr := os.Rename(backup, path); rerr != nil {
								t.Fatalf("restore held hardlink: %v", rerr)
							}
						}
					}
				case "query_failed":
					WindowsSyncPathQueryHook = func(p string) (os.FileInfo, error) {
						if p == path {
							return nil, os.ErrPermission
						}
						return os.Lstat(p)
					}
				}
				var gotStatus, gotReason, gotMsg string
				if mode == "file" {
					res := removeFilePlatform(path, expected)
					gotStatus, gotReason, gotMsg = res.status, res.reason, res.msg
				} else {
					res := removeClaimedPlatform(path, snap)
					gotStatus, gotReason, gotMsg = res.status, res.reason, res.msg
				}
				if gotStatus != tc.status || gotReason != tc.reason {
					t.Fatalf("state %s: got status=%q reason=%q msg=%q want %q/%q", tc.name, gotStatus, gotReason, gotMsg, tc.status, tc.reason)
				}
				for _, forbidden := range []string{"手动删除", "按路径删除", "delete it manually"} {
					if strings.Contains(gotMsg, forbidden) {
						t.Fatalf("message guides path deletion (%s): %s", forbidden, gotMsg)
					}
				}
				if gotStatus == "retained" && tc.name == "replaced" {
					b, rerr := os.ReadFile(path)
					if rerr != nil || string(b) != "concurrent-replacement\n" {
						t.Fatalf("replacement not preserved: content=%q err=%v", b, rerr)
					}
				}
				if tc.name == "gone" {
					if _, serr := os.Lstat(path); !errors.Is(serr, os.ErrNotExist) {
						t.Fatalf("gone path still exists: %v", serr)
					}
				}
			})
		}
	}
}

func TestWindowsHelperFailureDoesNotClaimPending(t *testing.T) {
	defer clearWindowsHooks()
	clearWindowsHooks()
	dir := t.TempDir()
	path := filepath.Join(dir, "staged.exe")
	if err := os.WriteFile(path, []byte("approved-binary\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := snapshotExecutable(path, fi)
	if err != nil {
		t.Fatal(err)
	}
	WindowsMarkDeleteOnCloseHook = func(handle syscall.Handle) error {
		return syscall.Errno(32)
	}
	t.Setenv("SystemRoot", filepath.Join(dir, "missing-system-root"))
	got := removeClaimedPlatform(path, snap)
	if got.status != "failed" || got.reason != "delete_failed" || got.leftover != path {
		t.Fatalf("helper failure must be failed residual, not pending_cleanup: %+v", got)
	}
	if !strings.Contains(got.msg, "未启动异步接管") {
		t.Fatalf("unexpected helper-failure message: %s", got.msg)
	}
	for _, forbidden := range []string{"手动删除", "按路径删除", "delete it manually"} {
		if strings.Contains(got.msg, forbidden) {
			t.Fatalf("helper-failure message guides path deletion (%s): %s", forbidden, got.msg)
		}
	}
	if b, rerr := os.ReadFile(path); rerr != nil || string(b) != "approved-binary\n" {
		t.Fatalf("staged object should remain preserved: %q err=%v", b, rerr)
	}
}

func windowsReadonly(path string) bool {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	attrs, err := syscall.GetFileAttributes(p)
	if err != nil {
		return false
	}
	return attrs&syscall.FILE_ATTRIBUTE_READONLY != 0
}

func TestWindowsRestoreReadonlyHardlinkHandleCleanup(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "staged-link.exe")
	dst := filepath.Join(dir, "restored-original.exe")
	other := filepath.Join(dir, "other-hardlink.exe")
	content := "#!/bin/sh\n# windows-readonly-hardlink\n"
	if err := os.WriteFile(src, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(src, other); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(src, 0o444); err != nil {
		t.Fatal(err)
	}
	if !windowsReadonly(other) {
		t.Skip("filesystem did not apply FILE_ATTRIBUTE_READONLY to hardlink")
	}
	restored, rerr := restoreNoReplace(src, dst)
	if !restored || rerr != nil {
		t.Fatalf("readonly hardlink restore failed: restored=%v err=%v", restored, rerr)
	}
	if _, serr := os.Lstat(src); !errors.Is(serr, os.ErrNotExist) {
		t.Fatalf("staging link was not cleaned by handle: %v", serr)
	}
	for _, p := range []string{dst, other} {
		b, er := os.ReadFile(p)
		if er != nil || string(b) != content {
			t.Fatalf("%s content changed: %q err=%v", p, b, er)
		}
		if !windowsReadonly(p) {
			t.Fatalf("%s lost ReadOnly attribute; shared inode attributes were modified", p)
		}
	}
}

func TestWindowsExecuteSyncStatesPendingCleanupAndPaths(t *testing.T) {
	assertNoPending := func(t *testing.T, got core.UninstallOutput) {
		t.Helper()
		if len(got.PendingCleanup) != 0 {
			t.Fatalf("unexpected PendingCleanup: %+v", got)
		}
		joined, _ := json.Marshal(got)
		if strings.Contains(string(joined), "pendingCleanup") || strings.Contains(string(joined), "pending_cleanup") {
			t.Fatalf("non-helper state mentions pending cleanup: %s", joined)
		}
		for _, forbidden := range []string{"手动删除", "按路径删除"} {
			if strings.Contains(string(joined), forbidden) {
				t.Fatalf("output guides path deletion (%s): %s", forbidden, joined)
			}
		}
	}
	findItem := func(items []core.UninstallItem, path string) *core.UninstallItem {
		for i := range items {
			if items[i].Path == path {
				return &items[i]
			}
		}
		return nil
	}

	t.Run("gone", func(t *testing.T) {
		defer clearWindowsHooks()
		clearWindowsHooks()
		f := newUninstallFixture(t)
		plan := Build(f.config(false))
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		got := Execute(plan, nil)
		if got.Exit != 0 || got.Result != "uninstalled" {
			t.Fatalf("gone state should succeed: %+v", got)
		}
		assertNoPending(t, got)
		if len(got.Items) == 0 || got.Items[0].Status != "deleted" {
			t.Fatalf("gone executable item wrong: %+v", got.Items)
		}
	})

	t.Run("replaced", func(t *testing.T) {
		defer clearWindowsHooks()
		clearWindowsHooks()
		f := newUninstallFixture(t)
		plan := Build(f.config(false))
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		var quarantine string
		BeforeExecutableMoveHook = func(q string) { quarantine = q }
		WindowsAfterSyncCloseHook = func(p string) {
			if p == quarantine {
				if err := os.WriteFile(p, []byte("concurrent-replacement\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		t.Cleanup(func() { BeforeExecutableMoveHook = nil })
		got := Execute(plan, nil)
		BeforeExecutableMoveHook = nil
		if got.Exit != 2 || got.Result != "conflict" {
			t.Fatalf("replaced state result wrong: %+v", got)
		}
		assertNoPending(t, got)
		if quarantine == "" {
			t.Fatal("missing quarantine path")
		}
		if it := findItem(got.Items, quarantine); it == nil || it.Status != "retained" || it.Reason != "replaced" {
			t.Fatalf("actual staging path/replaced not reported: %+v", got.Items)
		}
		mustContent(t, quarantine, "concurrent-replacement\n")
	})

	t.Run("still_present", func(t *testing.T) {
		defer clearWindowsHooks()
		clearWindowsHooks()
		f := newUninstallFixture(t)
		orig, err := os.ReadFile(f.exe)
		if err != nil {
			t.Fatal(err)
		}
		plan := Build(f.config(false))
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		var quarantine, backup string
		BeforeExecutableMoveHook = func(q string) { quarantine = q }
		WindowsBeforeSyncMarkHook = func(p string) func() {
			if p != quarantine {
				return nil
			}
			backup = p + ".held-link"
			if err := os.Link(p, backup); err != nil {
				t.Fatalf("create held hardlink: %v", err)
			}
			return nil
		}
		WindowsAfterSyncCloseHook = func(p string) {
			if p == quarantine && backup != "" {
				if _, err := os.Lstat(backup); err == nil {
					if err := os.Rename(backup, p); err != nil {
						t.Fatalf("restore held hardlink: %v", err)
					}
				}
			}
		}
		t.Cleanup(func() { BeforeExecutableMoveHook = nil })
		got := Execute(plan, nil)
		BeforeExecutableMoveHook = nil
		if got.Exit != 2 || got.Result != "failed" {
			t.Fatalf("still_present state result wrong: %+v", got)
		}
		assertNoPending(t, got)
		if it := findItem(got.Items, quarantine); it == nil || it.Status != "retained" || it.Reason != "still_present" {
			t.Fatalf("actual staging path/still_present not reported: %+v", got.Items)
		}
		mustContent(t, quarantine, string(orig))
	})

	t.Run("query_failed", func(t *testing.T) {
		defer clearWindowsHooks()
		clearWindowsHooks()
		f := newUninstallFixture(t)
		plan := Build(f.config(false))
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		var quarantine string
		BeforeExecutableMoveHook = func(q string) { quarantine = q }
		WindowsSyncPathQueryHook = func(p string) (os.FileInfo, error) {
			if p == quarantine {
				return nil, os.ErrPermission
			}
			return os.Lstat(p)
		}
		t.Cleanup(func() { BeforeExecutableMoveHook = nil })
		got := Execute(plan, nil)
		BeforeExecutableMoveHook = nil
		if got.Exit != 2 || got.Result != "failed" {
			t.Fatalf("query_failed state result wrong: %+v", got)
		}
		assertNoPending(t, got)
		if it := findItem(got.Items, quarantine); it == nil || it.Status != "retained" || it.Reason != "query_failed" {
			t.Fatalf("actual staging path/query_failed not reported: %+v", got.Items)
		}
		joined, _ := json.Marshal(got)
		quoted, _ := json.Marshal(quarantine)
		if !strings.Contains(string(joined), string(quoted)) || !strings.Contains(string(joined), "查询") {
			t.Fatalf("query uncertainty/path not described: %s", joined)
		}
	})

	t.Run("helper_failure_no_pending_cleanup", func(t *testing.T) {
		defer clearWindowsHooks()
		clearWindowsHooks()
		f := newUninstallFixture(t)
		orig, err := os.ReadFile(f.exe)
		if err != nil {
			t.Fatal(err)
		}
		plan := Build(f.config(false))
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		var quarantine string
		BeforeExecutableMoveHook = func(q string) { quarantine = q }
		WindowsMarkDeleteOnCloseHook = func(handle syscall.Handle) error { return syscall.Errno(32) }
		t.Setenv("SystemRoot", filepath.Join(f.base, "missing-system-root"))
		t.Cleanup(func() { BeforeExecutableMoveHook = nil })
		got := Execute(plan, nil)
		BeforeExecutableMoveHook = nil
		if got.Exit != 2 || got.Result != "failed" {
			t.Fatalf("helper failure result wrong: %+v", got)
		}
		assertNoPending(t, got)
		if len(got.Items) == 0 || got.Items[0].Status != "failed" || got.Items[0].Reason != "delete_failed" {
			t.Fatalf("helper failure item wrong: %+v", got.Items)
		}
		if it := findItem(got.Items, quarantine); it == nil || it.Status != "retained" || it.Reason != "delete_failed" {
			t.Fatalf("helper failure residual path/reason not reported: %+v", got.Items)
		}
		mustContent(t, quarantine, string(orig))
		joined, _ := json.Marshal(got)
		if !strings.Contains(string(joined), "未启动异步接管") {
			t.Fatalf("helper failure message not truthful: %s", joined)
		}
	})

	t.Run("helper_takeover_success_injected", func(t *testing.T) {
		defer clearWindowsHooks()
		clearWindowsHooks()
		f := newUninstallFixture(t)
		plan := Build(f.config(false))
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		var quarantine string
		BeforeExecutableMoveHook = func(q string) { quarantine = q }
		WindowsMarkDeleteOnCloseHook = func(handle syscall.Handle) error { return syscall.Errno(32) }
		StartHandleCleanupHelperHook = func(f *os.File) error { return nil }
		t.Cleanup(func() { BeforeExecutableMoveHook = nil })
		got := Execute(plan, nil)
		BeforeExecutableMoveHook = nil
		if got.Exit != 2 || got.Result != "pending_cleanup" {
			t.Fatalf("helper takeover result wrong: %+v", got)
		}
		if len(got.PendingCleanup) != 1 || got.PendingCleanup[0] != quarantine {
			t.Fatalf("helper takeover pendingCleanup mismatch: %+v want %s", got.PendingCleanup, quarantine)
		}
		if len(got.Items) == 0 || got.Items[0].Status != "pending_cleanup" || got.Items[0].Reason != "windows_running" {
			t.Fatalf("helper takeover item wrong: %+v", got.Items)
		}
		joined, _ := json.Marshal(got)
		if !strings.Contains(string(joined), `"pendingCleanup":["`+strings.ReplaceAll(quarantine, `\`, `\\`)+`"]`) {
			t.Fatalf("single-line JSON pendingCleanup mismatch: %s", joined)
		}
	})
}
