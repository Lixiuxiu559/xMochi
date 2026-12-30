//go:build windows

package adapter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func TestClassifyJobMembersPostWaitStates(t *testing.T) {
	cases := []struct {
		name   string
		ok     bool
		total  uint32
		active uint32
		want   jobMemberState
	}{
		{"normal empty after direct exit", true, 1, 0, jobMembersNone},
		{"all exited with history", true, 2, 0, jobMembersNone},
		{"direct child accounting transient", true, 1, 1, jobMembersDirectExitedTransient},
		{"real descendant risk", true, 2, 1, jobMembersLive},
		{"active exceeds direct child", true, 1, 2, jobMembersLive},
		{"inconsistent total zero", true, 0, 1, jobMembersLive},
		{"query failure conservative", false, 0, 0, jobMembersLive},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyJobMembers(tc.ok, tc.total, tc.active); got != tc.want {
				t.Fatalf("classifyJobMembers(%v, %d, %d) = %v, want %v", tc.ok, tc.total, tc.active, got, tc.want)
			}
		})
	}
}

func TestLiveMembersAfterDirectWaitTransientSettles(t *testing.T) {
	if jobExitAccountingGrace <= 0 || jobExitAccountingGrace > 100*time.Millisecond {
		t.Fatalf("job exit accounting grace out of bounds: %v", jobExitAccountingGrace)
	}
	queryCalls := 0
	waitCalls := 0
	var waited time.Duration
	leak := liveMembersAfterDirectWait(
		func() (bool, uint32, uint32) {
			queryCalls++
			return true, 1, 1
		},
		func(d time.Duration) bool {
			waitCalls++
			waited = d
			return true
		},
	)
	if leak {
		t.Fatal("settled direct-child accounting transient must not report a leak")
	}
	if queryCalls != 1 || waitCalls != 1 || waited != jobExitAccountingGrace {
		t.Fatalf("queries=%d waits=%d grace=%v, want 1/1/%v", queryCalls, waitCalls, waited, jobExitAccountingGrace)
	}
}

func TestLiveMembersAfterDirectWaitConservativeAndNoWaitCases(t *testing.T) {
	cases := []struct {
		name          string
		ok            bool
		total         uint32
		active        uint32
		waitResult    bool
		wantLeak      bool
		wantWaitCalls int
	}{
		{"real descendant risk is not settled", true, 2, 1, true, true, 0},
		{"query failure is conservative", false, 0, 0, true, true, 0},
		{"window ends still active", true, 1, 1, false, true, 1},
		{"normal child exit has no wait", true, 1, 0, true, false, 0},
		{"all exited history has no wait", true, 2, 0, true, false, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			queryCalls := 0
			waitCalls := 0
			leak := liveMembersAfterDirectWait(
				func() (bool, uint32, uint32) {
					queryCalls++
					return tc.ok, tc.total, tc.active
				},
				func(d time.Duration) bool {
					waitCalls++
					if d != jobExitAccountingGrace {
						t.Fatalf("grace=%v, want %v", d, jobExitAccountingGrace)
					}
					return tc.waitResult
				},
			)
			if leak != tc.wantLeak || queryCalls != 1 || waitCalls != tc.wantWaitCalls {
				t.Fatalf("leak=%v queries=%d waits=%d, want %v/1/%d", leak, queryCalls, waitCalls, tc.wantLeak, tc.wantWaitCalls)
			}
		})
	}
}

func TestLiveMembersAfterDirectWaitNormalPathSkipsWait(t *testing.T) {
	leak := liveMembersAfterDirectWait(
		func() (bool, uint32, uint32) { return true, 1, 0 },
		func(time.Duration) bool {
			t.Fatal("waitEmpty must not be called when Job accounting is already empty")
			return false
		},
	)
	if leak {
		t.Fatal("empty Job accounting must not report a leak")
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
