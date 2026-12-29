package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCheckOutputJSONShape(t *testing.T) {
	// Public error omits payload.
	pe := PublicError{Schema: 1, Command: "check", Run: "r1", Project: nil, Status: "incomplete", Exit: 2, Reasons: []string{"usage_error"}}
	b, _ := json.Marshal(pe)
	if strings.Contains(string(b), "scope") || strings.Contains(string(b), "items") {
		t.Fatalf("public error leaked payload: %s", b)
	}
	// Scoped failure includes explicit null fields and empty arrays.
	sc := &Scope{Requested: "base", Actual: nil, BaseArg: sp(""), Base: nil, Target: nil, Reason: sp("invalid_base"), Changes: []string{}, Modules: []string{}, Impact: []Impact{}}
	out := CheckOutput{Schema: 1, Command: "check", Run: "r2", Project: sp("demo"), Status: "incomplete", Exit: 2,
		Reasons: []string{"invalid_base"}, Scope: sc, Snapshot: nil, Baseline: nil, Remote: &RemoteStatus{State: "unbound", Reasons: []string{"unbound"}}, Items: []Item{}}
	b, _ = json.Marshal(out)
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"scope", "snapshot", "baseline", "items", "remote"} {
		if _, ok := m[k]; !ok {
			t.Fatalf("missing payload key %s in %s", k, b)
		}
	}
	if m["snapshot"] != nil || m["baseline"] != nil {
		t.Fatalf("expected null snapshot/baseline: %s", b)
	}
	if items, ok := m["items"].([]any); !ok || len(items) != 0 {
		t.Fatalf("items should be empty array: %s", b)
	}
	sco := m["scope"].(map[string]any)
	if _, ok := sco["baseArg"]; !ok || sco["baseArg"] != "" {
		t.Fatalf("baseArg explicit empty string required: %s", b)
	}
	if _, ok := sco["base"]; !ok || sco["base"] != nil {
		t.Fatalf("base key must be explicitly null: %s", b)
	}
}
