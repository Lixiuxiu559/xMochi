package adapter

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func TestParseTrustProjectMetricPreservesToolIdentityExactInt64(t *testing.T) {
	pm := true
	rootDir := filepath.Join(t.TempDir(), "demo")
	toolPath := filepath.Join(t.TempDir(), "python3")
	want := core.TrustCheck{
		Argv: []string{"python3", "tools/metric.py"}, Tool: "metric@1", Adapter: "json@1",
		RuleDigest: strings.Repeat("a", 64),
		Scope:      []string{}, ProjectMetric: &pm,
		ToolIdentity: &core.ToolIdentity{
			Path: toolPath, RealPath: toolPath,
			Mode: 0o100755, Size: 3414017, ModTimeNanos: 1796421087123456368,
			Dev: "16777234", Ino: "97326670", Digest: strings.Repeat("b", 64),
		},
		InputBinding: map[string]string{"tools/metric.py": "100644:" + strings.Repeat("c", 64)},
	}
	tf := core.TrustFile{Schema: 1, Projects: map[string]core.TrustProject{
		"demo": {Root: rootDir, Producer: "p", Profile: "prof", IdentityVersion: "1", Checks: map[string]core.TrustCheck{"coverage": want}},
	}}
	raw, err := json.Marshal(tf)
	if err != nil {
		t.Fatal(err)
	}
	parsed, xe := ParseTrust(raw)
	if xe != nil {
		t.Fatalf("ParseTrust failed: %v raw=%s", xe, raw)
	}
	got := parsed.Projects["demo"].Checks["coverage"]
	if got.ToolIdentity == nil || !reflect.DeepEqual(*want.ToolIdentity, *got.ToolIdentity) {
		t.Fatalf("ParseTrust ToolIdentity mismatch: want=%+v got=%+v", want.ToolIdentity, got.ToolIdentity)
	}
	if got.ToolIdentity.ModTimeNanos != 1796421087123456368 {
		t.Fatalf("ModTimeNanos lost precision: %d", got.ToolIdentity.ModTimeNanos)
	}
	if !reflect.DeepEqual(got.Argv, want.Argv) || got.Tool != want.Tool || got.Adapter != want.Adapter ||
		got.RuleDigest != want.RuleDigest || got.ProjectMetric == nil || !*got.ProjectMetric ||
		got.Scope == nil || len(got.Scope) != 0 || !reflect.DeepEqual(got.InputBinding, want.InputBinding) {
		t.Fatalf("ParseTrust fields mismatch: want=%+v got=%+v", want, got)
	}
}
