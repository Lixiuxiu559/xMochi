//go:build !windows

package core

import "testing"

func TestValidExecutionFilePathPOSIXColonPaths(t *testing.T) {
	valid := []string{
		"tools/check:local.sh",
		"tools/check:local.sh",
		"tools/dir/a:b:c",
		"/tmp/dir/check:local.sh",
		"/abs/a:b:c",
		"a:b",
	}
	for _, k := range valid {
		if !ValidExecutionFilePath(k) {
			t.Fatalf("valid POSIX colon path rejected: %q", k)
		}
	}
	if IsAbsoluteExecutionPath("tools/check:local.sh") || IsAbsoluteExecutionPath("C:/dir/tool.exe") {
		t.Fatal("relative colon path must not be treated as absolute on POSIX")
	}
	if !IsAbsoluteExecutionPath("/tmp/check:local.sh") {
		t.Fatal("absolute POSIX colon path must be absolute")
	}
	for _, k := range []string{"tools/check:local.sh", "C:/dir/tool.exe"} {
		if got := NormalizeExecutionPathKey(k); got != k {
			t.Fatalf("POSIX key must not be normalized differently: %q -> %q", k, got)
		}
	}
	invalid := []string{
		"../tools/check:local.sh",
		"tools/../check:local.sh",
		"tools/check:local.sh/",
		`tools\check:local.sh`,
		"tools/check:local.sh\x00",
		"tools/check:local.sh\n",
		" /tmp/check:local.sh",
		"/tmp/../check:local.sh",
		"/tmp/check:local.sh/",
	}
	for _, k := range invalid {
		if ValidExecutionFilePath(k) {
			t.Fatalf("invalid POSIX colon path accepted: %q", k)
		}
	}
}
