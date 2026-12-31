//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/Lixiuxiu559/xMochi/internal/core"
	"github.com/Lixiuxiu559/xMochi/internal/uninstall"
)

func findRenderedItem(t *testing.T, ro renderedOutput, path string) map[string]any {
	t.Helper()
	items, ok := ro.obj["items"].([]any)
	if !ok {
		t.Fatalf("json items missing: %s", ro.json)
	}
	for _, raw := range items {
		it, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if p, _ := it["path"].(string); p == path {
			return it
		}
	}
	t.Fatalf("item path %s not present in rendered JSON: %s", path, ro.json)
	return nil
}

func clearStatusWindowsHooks() {
	uninstall.WindowsBeforeSyncMarkHook = nil
	uninstall.WindowsAfterSyncCloseHook = nil
	uninstall.WindowsSyncPathQueryHook = nil
	uninstall.WindowsMarkDeleteOnCloseHook = nil
	uninstall.StartHandleCleanupHelperHook = nil
	uninstall.BeforeExecutableMoveHook = nil
}

func TestWindowsUninstallRenderedFourStatesHelperAndPaths(t *testing.T) {
	t.Run("gone", func(t *testing.T) {
		defer clearStatusWindowsHooks()
		clearStatusWindowsHooks()
		f := newStatusFixture(t)
		plan := uninstall.Build(f.cfg)
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		out := uninstall.Execute(plan, nil)
		ro := renderUninstallOutputsForTest(t, out)
		assertNoPendingCleanupRender(t, ro)
		if out.Exit != 0 || out.Result != "uninstalled" {
			t.Fatalf("gone wrong: %+v", out)
		}
		it := findRenderedItem(t, ro, f.exe)
		if it["status"] != "deleted" {
			t.Fatalf("gone item wrong: %#v", it)
		}
	})

	t.Run("replaced", func(t *testing.T) {
		defer clearStatusWindowsHooks()
		clearStatusWindowsHooks()
		f := newStatusFixture(t)
		plan := uninstall.Build(f.cfg)
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		var quarantine string
		uninstall.BeforeExecutableMoveHook = func(q string) { quarantine = q }
		uninstall.WindowsAfterSyncCloseHook = func(p string) {
			if p == quarantine {
				if err := os.WriteFile(p, []byte("concurrent-replacement\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		out := uninstall.Execute(plan, nil)
		ro := renderUninstallOutputsForTest(t, out)
		assertNoPendingCleanupRender(t, ro, quarantine)
		if out.Exit != 2 || out.Result != "conflict" {
			t.Fatalf("replaced wrong: %+v", out)
		}
		it := findRenderedItem(t, ro, quarantine)
		if it["status"] != "retained" || it["reason"] != "replaced" {
			t.Fatalf("replaced item wrong: %#v", it)
		}
		if !strings.Contains(ro.text, "reason=replaced") {
			t.Fatalf("text missing replaced reason: %s", ro.text)
		}
	})

	t.Run("still_present", func(t *testing.T) {
		defer clearStatusWindowsHooks()
		clearStatusWindowsHooks()
		f := newStatusFixture(t)
		orig, err := os.ReadFile(f.exe)
		if err != nil {
			t.Fatal(err)
		}
		plan := uninstall.Build(f.cfg)
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		var quarantine, backup string
		uninstall.BeforeExecutableMoveHook = func(q string) { quarantine = q }
		uninstall.WindowsBeforeSyncMarkHook = func(p string) func() {
			if p != quarantine {
				return nil
			}
			backup = p + ".held-link"
			if err := os.Link(p, backup); err != nil {
				t.Fatalf("create held hardlink: %v", err)
			}
			return nil
		}
		uninstall.WindowsAfterSyncCloseHook = func(p string) {
			if p == quarantine && backup != "" {
				if _, err := os.Lstat(backup); err == nil {
					if err := os.Rename(backup, p); err != nil {
						t.Fatalf("restore held hardlink: %v", err)
					}
				}
			}
		}
		out := uninstall.Execute(plan, nil)
		ro := renderUninstallOutputsForTest(t, out)
		assertNoPendingCleanupRender(t, ro, quarantine)
		if out.Exit != 2 || out.Result != "failed" {
			t.Fatalf("still_present wrong: %+v", out)
		}
		it := findRenderedItem(t, ro, quarantine)
		if it["status"] != "retained" || it["reason"] != "still_present" {
			t.Fatalf("still_present item wrong: %#v", it)
		}
		if b, err := os.ReadFile(quarantine); err != nil || string(b) != string(orig) {
			t.Fatalf("still_present object lost: %q err=%v", b, err)
		}
	})

	t.Run("query_failed", func(t *testing.T) {
		defer clearStatusWindowsHooks()
		clearStatusWindowsHooks()
		f := newStatusFixture(t)
		plan := uninstall.Build(f.cfg)
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		var quarantine string
		uninstall.BeforeExecutableMoveHook = func(q string) { quarantine = q }
		uninstall.WindowsSyncPathQueryHook = func(p string) (os.FileInfo, error) {
			if p == quarantine {
				return nil, os.ErrPermission
			}
			return os.Lstat(p)
		}
		out := uninstall.Execute(plan, nil)
		ro := renderUninstallOutputsForTest(t, out)
		assertNoPendingCleanupRender(t, ro, quarantine)
		if out.Exit != 2 || out.Result != "failed" {
			t.Fatalf("query_failed wrong: %+v", out)
		}
		it := findRenderedItem(t, ro, quarantine)
		if it["status"] != "retained" || it["reason"] != "query_failed" {
			t.Fatalf("query_failed item wrong: %#v", it)
		}
	})

	t.Run("helper_failure", func(t *testing.T) {
		defer clearStatusWindowsHooks()
		clearStatusWindowsHooks()
		f := newStatusFixture(t)
		orig, err := os.ReadFile(f.exe)
		if err != nil {
			t.Fatal(err)
		}
		plan := uninstall.Build(f.cfg)
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		var quarantine string
		uninstall.BeforeExecutableMoveHook = func(q string) { quarantine = q }
		uninstall.WindowsMarkDeleteOnCloseHook = func(handle syscall.Handle) error { return syscall.Errno(32) }
		t.Setenv("SystemRoot", filepath.Join(f.base, "missing-system-root"))
		out := uninstall.Execute(plan, nil)
		ro := renderUninstallOutputsForTest(t, out)
		assertNoPendingCleanupRender(t, ro, quarantine)
		if out.Exit != 2 || out.Result != "failed" {
			t.Fatalf("helper failure wrong: %+v", out)
		}
		exeItem := findRenderedItem(t, ro, f.exe)
		if exeItem["status"] != "failed" || exeItem["reason"] != "delete_failed" {
			t.Fatalf("helper failure executable item wrong: %#v", exeItem)
		}
		resItem := findRenderedItem(t, ro, quarantine)
		if resItem["status"] != "retained" || resItem["reason"] != "delete_failed" {
			t.Fatalf("helper failure residual item wrong: %#v", resItem)
		}
		if !strings.Contains(ro.text, "未启动异步接管") || !strings.Contains(ro.json, "未启动异步接管") {
			t.Fatalf("helper failure text/json missing truthful status: %s\n%s", ro.text, ro.json)
		}
		if b, err := os.ReadFile(quarantine); err != nil || string(b) != string(orig) {
			t.Fatalf("helper failure object lost: %q err=%v", b, err)
		}
	})

	t.Run("helper_takeover", func(t *testing.T) {
		defer clearStatusWindowsHooks()
		clearStatusWindowsHooks()
		f := newStatusFixture(t)
		plan := uninstall.Build(f.cfg)
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		var quarantine string
		uninstall.BeforeExecutableMoveHook = func(q string) { quarantine = q }
		uninstall.WindowsMarkDeleteOnCloseHook = func(handle syscall.Handle) error { return syscall.Errno(32) }
		uninstall.StartHandleCleanupHelperHook = func(f *os.File) error { return nil }
		out := uninstall.Execute(plan, nil)
		ro := renderUninstallOutputsForTest(t, out)
		if out.Exit != 2 || out.Result != "pending_cleanup" {
			t.Fatalf("helper takeover wrong: %+v", out)
		}
		if len(out.PendingCleanup) != 1 || out.PendingCleanup[0] != quarantine {
			t.Fatalf("PendingCleanup wrong: %+v want %s", out.PendingCleanup, quarantine)
		}
		pc, ok := ro.obj["pendingCleanup"].([]any)
		if !ok || len(pc) != 1 || pc[0] != quarantine {
			t.Fatalf("JSON pendingCleanup wrong: %#v", ro.obj["pendingCleanup"])
		}
		if !strings.Contains(ro.text, "pendingCleanup: "+quarantine) {
			t.Fatalf("text pendingCleanup missing path: %s", ro.text)
		}
		exeItem := findRenderedItem(t, ro, f.exe)
		if exeItem["status"] != "pending_cleanup" || exeItem["reason"] != "windows_running" {
			t.Fatalf("helper takeover item wrong: %#v", exeItem)
		}
		for _, forbidden := range []string{"手动删除", "按路径删除"} {
			if strings.Contains(ro.text, forbidden) || strings.Contains(ro.json, forbidden) {
				t.Fatalf("pending output guides path deletion (%s)", forbidden)
			}
		}
	})
}

var _ core.UninstallOutput
