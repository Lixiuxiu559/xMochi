//go:build windows

package adapter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runPlatformHelperMode(mode string, rest []string) (bool, int) {
	return false, 0
}

func TestResolveExecutableWindowsPATHEXTAndCase(t *testing.T) {
	base := canonicalTempBase(t)
	binDir := filepath.Join(base, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	toolPath := filepath.Join(binDir, "TOOL.EXE")
	if err := os.WriteFile(toolPath, []byte("fake"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATHEXT", ".COM;.EXE;.CMD")
	t.Setenv("PATH", strings.ToUpper(binDir))
	exe, reason := resolveExecutable(root, "tool")
	if reason != "" || !strings.EqualFold(exe, toolPath) {
		t.Fatalf("PATHEXT/case resolution failed: exe=%q reason=%q", exe, reason)
	}
}

func TestResolveExecutableWindowsRelativeAndDriveRules(t *testing.T) {
	base := canonicalTempBase(t)
	root := filepath.Join(base, "repo")
	if err := os.MkdirAll(filepath.Join(root, "tools"), 0o755); err != nil {
		t.Fatal(err)
	}
	toolPath := filepath.Join(root, "tools", "helper.exe")
	if err := os.WriteFile(toolPath, []byte("fake"), 0o644); err != nil {
		t.Fatal(err)
	}
	exe, reason := resolveExecutable(root, `tools\helper`)
	if reason != "" || !strings.EqualFold(exe, toolPath) {
		t.Fatalf("relative PATHEXT resolution failed: exe=%q reason=%q", exe, reason)
	}
	for _, bad := range []string{`C:helper.exe`, `\Windows\System32\cmd.exe`, `..\escape.exe`, `tools\..\..\escape.exe`, `tools/../../escape`} {
		if _, reason := resolveExecutable(root, bad); !strings.Contains(reason, "escape") {
			t.Fatalf("path %q should be rejected as escaping: %q", bad, reason)
		}
	}
	cmdPath := filepath.Join(root, "tools", "script.cmd")
	if err := os.WriteFile(cmdPath, []byte("echo hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, reason := resolveExecutable(root, `tools\script.cmd`); reason != "unsupported executable type" {
		t.Fatalf("cmd file should be unsupported, got %q", reason)
	}
}

func TestResolveExecutableWindowsRejectsJunction(t *testing.T) {
	base := canonicalTempBase(t)
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "tool.exe"), []byte("fake"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	makeDirLink(t, outside, filepath.Join(root, "linked"))
	if _, reason := resolveExecutable(root, `linked\tool.exe`); !strings.Contains(reason, "unsafe") && !strings.Contains(reason, "symlink") {
		t.Fatalf("junction path should be rejected: %q", reason)
	}
}
