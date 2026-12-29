//go:build !windows

package adapter

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestParseTrustExecutionFilesPOSIXColonPaths(t *testing.T) {
	hex := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	root := filepath.ToSlash(t.TempDir())
	makeTrust := func(exec map[string]string) []byte {
		m := map[string]any{"schema": 1, "projects": map[string]any{"p": map[string]any{
			"root": root, "checks": map[string]any{"c": map[string]any{
				"argv": []string{"tools/check:local.sh"}, "tool": "t@1", "adapter": "json@1", "executionFiles": exec,
			}},
		}}}
		b, _ := json.Marshal(m)
		return b
	}
	valid := map[string]string{
		"tools/check:local.sh":    hex,
		"tools/dir/a:b":           hex,
		"/tmp/dir/check:local.sh": hex,
		"/abs/with:colon/tool.sh": hex,
	}
	if _, xe := ParseTrust(makeTrust(valid)); xe != nil {
		t.Fatalf("POSIX colon executionFiles keys rejected: %+v", xe)
	}
	// Relative and absolute forms of a colon path still collide after normalization.
	if _, xe := ParseTrust(makeTrust(map[string]string{
		"tools/check:local.sh":         hex,
		root + "/tools/check:local.sh": hex,
	})); xe == nil || xe.Code != "invalid_value" {
		t.Fatalf("colon path normalized collision must be rejected: %+v", xe)
	}
	for _, k := range []string{"../escape:name", "tools/../check:local.sh", `tools\check:local.sh`, "tools/check:local.sh\n", "tools/check:local.sh/"} {
		if _, xe := ParseTrust(makeTrust(map[string]string{k: hex})); xe == nil {
			t.Fatalf("invalid POSIX colon key accepted: %q", k)
		}
	}
}
