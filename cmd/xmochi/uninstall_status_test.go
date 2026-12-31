package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lixiuxiu559/xMochi/internal/core"
	"github.com/Lixiuxiu559/xMochi/internal/uninstall"
)

type statusFixture struct {
	base  string
	exe   string
	state string
	cache string
	cfg   uninstall.Config
}

func newStatusFixture(t *testing.T) *statusFixture {
	t.Helper()
	base := t.TempDir()
	real, err := filepath.EvalSymlinks(base)
	if err != nil {
		t.Fatal(err)
	}
	base = real
	installDir := filepath.Join(base, "bin")
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(installDir, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(installDir, testExeName())
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n# status-fixture\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(exe, 0o755); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(base, "state")
	cache := filepath.Join(base, "cache")
	for _, d := range []string{state, cache} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cfg := uninstall.Config{
		RunID: "test-run", Purge: false,
		Executable: exe, StateDir: state, CacheDir: cache,
	}
	t.Cleanup(func() { _ = os.Chmod(installDir, 0o755) })
	return &statusFixture{base: base, exe: exe, state: state, cache: cache, cfg: cfg}
}

func captureStdoutForTest(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	defer func() { os.Stdout = old }()
	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	fn()
	_ = w.Close()
	out := <-done
	_ = r.Close()
	return out
}

type renderedOutput struct {
	text string
	json string
	obj  map[string]any
}

func renderUninstallOutputsForTest(t *testing.T, out core.UninstallOutput) renderedOutput {
	t.Helper()
	text := renderUninstall(out)
	js := captureStdoutForTest(t, func() { emitUninstall(out, true) })
	lines := strings.Split(strings.TrimSuffix(js, "\n"), "\n")
	if len(lines) != 1 || strings.TrimSpace(lines[0]) == "" {
		t.Fatalf("--json renderer must emit one single-line object, got %d lines: %q", len(lines), js)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &obj); err != nil {
		t.Fatalf("--json renderer invalid object: %v: %s", err, js)
	}
	return renderedOutput{text: text, json: js, obj: obj}
}

func assertNoPendingCleanupRender(t *testing.T, ro renderedOutput, forbiddenPaths ...string) {
	t.Helper()
	if strings.Contains(ro.text, "pendingCleanup") || strings.Contains(ro.json, `"pendingCleanup"`) || strings.Contains(ro.json, `"pending_cleanup"`) {
		t.Fatalf("non-helper output mentions pending cleaning:\ntext=%s\njson=%s", ro.text, ro.json)
	}
	if pc, ok := ro.obj["pendingCleanup"]; ok {
		t.Fatalf("pendingCleanup field present for non-helper path: %#v", pc)
	}
	for _, forbidden := range []string{"手动删除", "按路径删除", "delete it manually"} {
		if strings.Contains(ro.text, forbidden) || strings.Contains(ro.json, forbidden) {
			t.Fatalf("output guides path deletion (%s):\ntext=%s\njson=%s", forbidden, ro.text, ro.json)
		}
	}
	for _, p := range forbiddenPaths {
		if p == "" {
			continue
		}
		if !strings.Contains(ro.text, p) && !strings.Contains(ro.json, p) {
			t.Fatalf("actual residual path %s not reported in text/json", p)
		}
	}
}

func TestUninstallRenderedEarlyReturnsNoPendingCleanup(t *testing.T) {
	t.Run("restored-but-staging-residual", func(t *testing.T) {
		f := newStatusFixture(t)
		plan := uninstall.Build(f.cfg)
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		changed := "#!/bin/sh\n# changed-before-rename\n"
		stagingReplacement := "#!/bin/sh\n# changed-after-link\n"
		var quarantine string
		uninstall.BeforeExecutableMoveHook = func(q string) { quarantine = q }
		uninstall.BeforeExecutableRenameHook = func() {
			uninstall.BeforeExecutableRenameHook = nil
			tmp := filepath.Join(filepath.Dir(f.exe), "changed-before.tmp")
			if err := os.WriteFile(tmp, []byte(changed), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(tmp, f.exe); err != nil {
				t.Fatal(err)
			}
		}
		uninstall.AfterRestoreLinkHook = func(s, d string) {
			if s != quarantine || d != f.exe {
				return
			}
			uninstall.AfterRestoreLinkHook = nil
			if err := os.Remove(s); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(s, []byte(stagingReplacement), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		t.Cleanup(func() {
			uninstall.BeforeExecutableRenameHook = nil
			uninstall.BeforeExecutableMoveHook = nil
			uninstall.AfterRestoreLinkHook = nil
		})
		out := uninstall.Execute(plan, nil)
		ro := renderUninstallOutputsForTest(t, out)
		assertNoPendingCleanupRender(t, ro, quarantine)
		if out.Exit != 2 || out.Result != "conflict" {
			t.Fatalf("execute result wrong: %+v", out)
		}
		if !strings.Contains(ro.text, "reason=plan_mismatch") || !strings.Contains(ro.text, "retained") {
			t.Fatalf("text missing retained/plan_mismatch: %s", ro.text)
		}
		if got := ro.obj["result"]; got != "conflict" {
			t.Fatalf("json result wrong: %#v", got)
		}
	})

	t.Run("unable-to-restore-changed-object", func(t *testing.T) {
		f := newStatusFixture(t)
		plan := uninstall.Build(f.cfg)
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		changed := "#!/bin/sh\n# changed-before-rename-conflict\n"
		concurrent := "#!/bin/sh\n# concurrent-original\n"
		var quarantine string
		uninstall.BeforeExecutableRenameHook = func() {
			uninstall.BeforeExecutableRenameHook = nil
			tmp := filepath.Join(filepath.Dir(f.exe), "changed-before.tmp")
			if err := os.WriteFile(tmp, []byte(changed), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(tmp, f.exe); err != nil {
				t.Fatal(err)
			}
		}
		uninstall.BeforeRestoreHook = func(original, moved string) {
			if original == f.exe {
				uninstall.BeforeRestoreHook = nil
				quarantine = moved
				if err := os.WriteFile(f.exe, []byte(concurrent), 0o755); err != nil {
					t.Fatal(err)
				}
			}
		}
		t.Cleanup(func() { uninstall.BeforeExecutableRenameHook = nil; uninstall.BeforeRestoreHook = nil })
		out := uninstall.Execute(plan, nil)
		ro := renderUninstallOutputsForTest(t, out)
		assertNoPendingCleanupRender(t, ro, quarantine)
		if out.Exit != 2 || out.Result != "conflict" {
			t.Fatalf("execute result wrong: %+v", out)
		}
	})

	t.Run("original-path-query-error", func(t *testing.T) {
		f := newStatusFixture(t)
		original, err := os.ReadFile(f.exe)
		if err != nil {
			t.Fatal(err)
		}
		plan := uninstall.Build(f.cfg)
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		var quarantine string
		uninstall.BeforeExecutableMoveHook = func(q string) { quarantine = q }
		uninstall.ExecutableOriginalLstatHook = func(path string) (os.FileInfo, error) {
			if path == f.exe {
				return nil, os.ErrPermission
			}
			return os.Lstat(path)
		}
		t.Cleanup(func() { uninstall.BeforeExecutableMoveHook = nil; uninstall.ExecutableOriginalLstatHook = nil })
		out := uninstall.Execute(plan, nil)
		ro := renderUninstallOutputsForTest(t, out)
		assertNoPendingCleanupRender(t, ro, quarantine)
		if out.Exit != 2 || out.Result != "conflict" {
			t.Fatalf("execute result wrong: %+v", out)
		}
		if b, err := os.ReadFile(quarantine); err != nil || string(b) != string(original) {
			t.Fatalf("quarantine object not preserved: %q err=%v", b, err)
		}
	})
}

func TestUninstallRenderedRestoreOutcomeDistinction(t *testing.T) {
	findItemMessage := func(t *testing.T, ro renderedOutput, path string) string {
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
				msg, _ := it["message"].(string)
				return msg
			}
		}
		t.Fatalf("item path %s missing from rendered JSON: %s", path, ro.json)
		return ""
	}
	t.Run("double-name-replaced-same-new-object", func(t *testing.T) {
		f := newStatusFixture(t)
		plan := uninstall.Build(f.cfg)
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		changed := "#!/bin/sh\n# changed-before-render\n"
		newObject := "#!/bin/sh\n# rendered-replacement-new\n"
		var quarantine string
		uninstall.BeforeExecutableMoveHook = func(q string) { quarantine = q }
		uninstall.BeforeExecutableRenameHook = func() {
			uninstall.BeforeExecutableRenameHook = nil
			tmp := filepath.Join(filepath.Dir(f.exe), "changed-before.tmp")
			if err := os.WriteFile(tmp, []byte(changed), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(tmp, f.exe); err != nil {
				t.Fatal(err)
			}
		}
		uninstall.AfterRestoreLinkHook = func(s, d string) {
			if s != quarantine || d != f.exe {
				return
			}
			uninstall.AfterRestoreLinkHook = nil
			if err := os.Remove(d); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(s); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(d, []byte(newObject), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(d, s); err != nil {
				t.Fatal(err)
			}
		}
		t.Cleanup(func() {
			uninstall.BeforeExecutableMoveHook = nil
			uninstall.BeforeExecutableRenameHook = nil
			uninstall.AfterRestoreLinkHook = nil
		})
		out := uninstall.Execute(plan, nil)
		ro := renderUninstallOutputsForTest(t, out)
		assertNoPendingCleanupRender(t, ro, quarantine)
		if out.Exit != 2 || out.Result != "conflict" {
			t.Fatalf("double-name replacement result wrong: %+v", out)
		}
		if strings.Contains(ro.text, "已恢复") || strings.Contains(ro.json, "已恢复") {
			t.Fatalf("double-name replacement must not claim restored:\ntext=%s\njson=%s", ro.text, ro.json)
		}
		msg := findItemMessage(t, ro, f.exe)
		if !strings.Contains(msg, "未核实") || !strings.Contains(msg, f.exe) || !strings.Contains(msg, quarantine) {
			t.Fatalf("executable item message inaccurate: %s", msg)
		}
		mustContain := func(path, want string) {
			b, err := os.ReadFile(path)
			if err != nil || string(b) != want {
				t.Fatalf("%s content=%q err=%v want=%q", path, b, err, want)
			}
		}
		mustContain(f.exe, newObject)
		mustContain(quarantine, newObject)
	})

	t.Run("verified-original-restored-staging-residual", func(t *testing.T) {
		f := newStatusFixture(t)
		plan := uninstall.Build(f.cfg)
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		changed := "#!/bin/sh\n# render-verified-restored\n"
		var quarantine string
		uninstall.BeforeExecutableMoveHook = func(q string) { quarantine = q }
		uninstall.BeforeExecutableRenameHook = func() {
			uninstall.BeforeExecutableRenameHook = nil
			tmp := filepath.Join(filepath.Dir(f.exe), "changed-before.tmp")
			if err := os.WriteFile(tmp, []byte(changed), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(tmp, f.exe); err != nil {
				t.Fatal(err)
			}
		}
		uninstall.RestoreCleanupAfterVerifyHook = func(s, d string) error {
			if s == quarantine && d == f.exe {
				uninstall.RestoreCleanupAfterVerifyHook = nil
				return errors.New("injected staging cleanup residual")
			}
			return nil
		}
		t.Cleanup(func() {
			uninstall.BeforeExecutableMoveHook = nil
			uninstall.BeforeExecutableRenameHook = nil
			uninstall.RestoreCleanupAfterVerifyHook = nil
		})
		out := uninstall.Execute(plan, nil)
		ro := renderUninstallOutputsForTest(t, out)
		assertNoPendingCleanupRender(t, ro, quarantine)
		if out.Exit != 2 || out.Result != "conflict" {
			t.Fatalf("cleanup residual result wrong: %+v", out)
		}
		msg := findItemMessage(t, ro, f.exe)
		if !strings.Contains(msg, "原件已恢复") || !strings.Contains(msg, "暂存副本残留于") || !strings.Contains(msg, quarantine) {
			t.Fatalf("positive cleanup residual item message inaccurate: %s", msg)
		}
		if !strings.Contains(ro.text, "原件已恢复") || !strings.Contains(ro.text, quarantine) || !strings.Contains(ro.json, "原件已恢复") {
			t.Fatalf("text/json missing accurate restored+residual message: %s\n%s", ro.text, ro.json)
		}
	})

	t.Run("destination-occupied-link-not-created", func(t *testing.T) {
		f := newStatusFixture(t)
		plan := uninstall.Build(f.cfg)
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		changed := "#!/bin/sh\n# render-changed\n"
		concurrent := "#!/bin/sh\n# render-concurrent\n"
		var quarantine string
		uninstall.BeforeExecutableMoveHook = func(q string) { quarantine = q }
		uninstall.BeforeExecutableRenameHook = func() {
			uninstall.BeforeExecutableRenameHook = nil
			tmp := filepath.Join(filepath.Dir(f.exe), "changed-before.tmp")
			if err := os.WriteFile(tmp, []byte(changed), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(tmp, f.exe); err != nil {
				t.Fatal(err)
			}
		}
		uninstall.BeforeRestoreHook = func(original, moved string) {
			if original == f.exe {
				uninstall.BeforeRestoreHook = nil
				quarantine = moved
				if err := os.WriteFile(f.exe, []byte(concurrent), 0o755); err != nil {
					t.Fatal(err)
				}
			}
		}
		t.Cleanup(func() {
			uninstall.BeforeExecutableMoveHook = nil
			uninstall.BeforeExecutableRenameHook = nil
			uninstall.BeforeRestoreHook = nil
		})
		out := uninstall.Execute(plan, nil)
		ro := renderUninstallOutputsForTest(t, out)
		assertNoPendingCleanupRender(t, ro, quarantine)
		if out.Exit != 2 || out.Result != "conflict" {
			t.Fatalf("destination occupied result wrong: %+v", out)
		}
		if strings.Contains(ro.text, "已恢复") || strings.Contains(ro.json, "已恢复") {
			t.Fatalf("uncreated-link conflict must not claim restored: %s\n%s", ro.text, ro.json)
		}
		msg := findItemMessage(t, ro, f.exe)
		if !strings.Contains(msg, "无法恢复原路径") || !strings.Contains(msg, quarantine) {
			t.Fatalf("uncreated-link message inaccurate: %s", msg)
		}
	})
}
