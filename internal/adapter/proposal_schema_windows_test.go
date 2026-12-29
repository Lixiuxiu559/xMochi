//go:build windows

package adapter

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseTrustExecutionFilesWindowsDriveADSAndCollisions(t *testing.T) {
	hex := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	root := filepath.ToSlash(t.TempDir())
	makeTrust := func(exec map[string]string) []byte {
		m := map[string]any{"schema": 1, "projects": map[string]any{"p": map[string]any{
			"root": root, "checks": map[string]any{"c": map[string]any{
				"argv": []string{"C:/dir/tool.exe"}, "tool": "t@1", "adapter": "json@1", "executionFiles": exec,
			}},
		}}}
		b, _ := json.Marshal(m)
		return b
	}
	for _, k := range []string{"C:/dir/tool.exe", "c:/dir/tool.exe", "/usr/bin/example-tool", "tools/check"} {
		if _, xe := ParseTrust(makeTrust(map[string]string{k: hex})); xe != nil {
			t.Fatalf("valid Windows executionFiles key %q rejected: %+v", k, xe)
		}
	}
	invalidKeys := []string{
		"C:/dir/file.exe:stream",
		"c:/dir/file.exe:stream",
		"C:/dir/file.exe:$DATA",
		"tools/check:local.sh",
		"C:tool.exe",
		"CC:/dir/tool.exe",
		"C:/dir/a:b",
		"C:/dir/a:b:c",
		"C:/../escape",
		`C:\dir\tool.exe`,
		"a\x00b",
		"a\nb",
	}
	for _, k := range invalidKeys {
		if _, xe := ParseTrust(makeTrust(map[string]string{k: hex})); xe == nil {
			t.Fatalf("invalid Windows executionFiles key accepted: %q", k)
		}
	}
	// Normalized collisions: relative vs absolute under root, and drive-letter case.
	if _, xe := ParseTrust(makeTrust(map[string]string{
		"tools/x":         hex,
		root + "/tools/x": hex,
	})); xe == nil || xe.Code != "invalid_value" {
		t.Fatalf("normalized relative/absolute collision must be rejected: %+v", xe)
	}
	if _, xe := ParseTrust(makeTrust(map[string]string{
		"C:/dir/tool.exe": hex,
		"c:/dir/tool.exe": hex,
	})); xe == nil || xe.Code != "invalid_value" {
		t.Fatalf("drive-letter case collision must be rejected: %+v", xe)
	}
	if len(root) >= 2 && root[1] == ':' {
		flipped := root
		if flipped[0] >= 'A' && flipped[0] <= 'Z' {
			flipped = strings.ToLower(flipped[:1]) + flipped[1:]
		} else if flipped[0] >= 'a' && flipped[0] <= 'z' {
			flipped = strings.ToUpper(flipped[:1]) + flipped[1:]
		}
		if _, xe := ParseTrust(makeTrust(map[string]string{
			"tools/x":            hex,
			flipped + "/tools/x": hex,
		})); xe == nil || xe.Code != "invalid_value" {
			t.Fatalf("drive-case relative/absolute collision must be rejected: %+v", xe)
		}
	}
}
