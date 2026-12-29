//go:build windows

package core

import "testing"

func TestValidExecutionFilePathWindowsDriveAndADS(t *testing.T) {
	valid := []string{
		"C:/dir/tool.exe",
		"c:/dir/tool.exe",
		"D:/Program Files/tool.exe",
		"/usr/bin/example-tool",
		"tools/check",
		"tools/sub/config.json",
	}
	for _, k := range valid {
		if !ValidExecutionFilePath(k) {
			t.Fatalf("valid Windows execution path rejected: %q", k)
		}
	}
	if !IsAbsoluteExecutionPath("C:/dir/tool.exe") || !IsAbsoluteExecutionPath("c:/dir/tool.exe") || !IsAbsoluteExecutionPath("/usr/bin/x") {
		t.Fatal("Windows absolute execution paths not recognized")
	}
	if IsAbsoluteExecutionPath("tools/check") {
		t.Fatal("relative path must not be absolute on Windows")
	}
	if got := NormalizeExecutionPathKey("c:/dir/tool.exe"); got != "C:/dir/tool.exe" {
		t.Fatalf("drive letter not normalized: %q", got)
	}
	if got := NormalizeExecutionPathKey("C:/dir/tool.exe"); got != "C:/dir/tool.exe" {
		t.Fatalf("uppercase drive changed: %q", got)
	}
	invalid := []string{
		"C:/dir/file.exe:stream",
		"c:/dir/file.exe:stream",
		"C:/dir/file.exe:$DATA",
		"tools/check:local.sh",
		"tools/dir:file",
		"C:tool.exe",
		"C:dir/tool.exe",
		"CC:/dir/tool.exe",
		"1:/dir/tool.exe",
		":/dir/tool.exe",
		"C:/dir/a:b",
		"C:/dir/a:b:c",
		"C:/dir/../escape",
		"C:/../escape",
		"/a:b",
		"../escape",
		`C:\dir\tool.exe`,
		`tools\check:local.sh`,
		"a\x00b",
		"a\nb",
		"C:/dir/file:",
		"C:/",
		"/",
		"/a/../b",
	}
	for _, k := range invalid {
		if ValidExecutionFilePath(k) {
			t.Fatalf("invalid Windows execution path accepted: %q", k)
		}
	}
}
