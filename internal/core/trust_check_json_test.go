package core

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestTrustCheckProjectMetricMarshalPreservesExactInts(t *testing.T) {
	pm := true
	tc := TrustCheck{
		Argv: []string{"python3", "tools/metric.py"}, Tool: "metric@1", Adapter: "json@1",
		RuleDigest:    strings.Repeat("a", 64),
		Scope:         []string{},
		ProjectMetric: &pm,
		ToolIdentity: &ToolIdentity{
			Path: "/synthetic/bin/python3", RealPath: "/synthetic/bin/python3",
			Mode: 0o100755, Size: 3414017, ModTimeNanos: 1796421087123456368,
			Dev: "16777234", Ino: "97326670", Digest: strings.Repeat("b", 64),
		},
		InputBinding: map[string]string{"tools/metric.py": "100644:" + strings.Repeat("c", 64)},
		Environment:  map[string]string{"PYTHONHASHSEED": "0"},
		Dependencies: map[string]string{"runtime": "python3"},
	}
	raw, err := json.Marshal(tc)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"modTimeNanos":1796421087123456368`) {
		t.Fatalf("ModTimeNanos not exact in JSON: %s", raw)
	}
	if !strings.Contains(string(raw), `"scope":[]`) || !strings.Contains(string(raw), `"projectMetric":true`) {
		t.Fatalf("projectMetric empty scope missing: %s", raw)
	}
	var got TrustCheck
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal trust check: %v raw=%s", err, raw)
	}
	if !reflect.DeepEqual(tc, got) {
		t.Fatalf("roundtrip mismatch:\nwant=%+v\ngot =%+v\nraw=%s", tc, got, raw)
	}
}
