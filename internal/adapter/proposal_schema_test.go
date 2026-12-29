package adapter

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseTrustHistoryCommits(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	base := func(hc string) []byte {
		return []byte(`{"schema":1,"projects":{"demo":{"root":` + mustJSONString(root) + `,"checks":{}` + hc + `}}}`)
	}
	oid := "0123456789abcdef0123456789abcdef01234567"
	tf, xe := ParseTrust(base(`,"historyCommits":["` + oid + `"]`))
	if xe != nil || len(tf.Projects["demo"].HistoryCommits) != 1 || tf.Projects["demo"].HistoryCommits[0] != oid {
		t.Fatalf("valid historyCommits rejected: %+v %+v", tf, xe)
	}
	empty, xe := ParseTrust(base(``))
	if xe != nil || empty.Projects["demo"].HistoryCommits != nil {
		t.Fatalf("missing historyCommits should remain nil: %+v %+v", empty, xe)
	}
	for name, hc := range map[string]string{
		"short":     `,"historyCommits":["0123456"]`,
		"uppercase": `,"historyCommits":["0123456789ABCDEF0123456789ABCDEF01234567"]`,
		"duplicate": `,"historyCommits":["` + oid + `","` + oid + `"]`,
		"null":      `,"historyCommits":null`,
		"number":    `,"historyCommits":[1]`,
	} {
		if _, xe := ParseTrust(base(hc)); xe == nil {
			t.Fatalf("%s historyCommits should be rejected", name)
		}
	}
}

func TestParseBaselineOptionalLocations(t *testing.T) {
	old := []byte(`{"schema":1,"project":"p","revision":1,"checks":[{"id":"c","module":"root","analysis":"Go","rule":"r","version":"1","identityVersion":"1","scope":["src"],"entries":[{"path":"a.go","line":20,"column":1,"object":"o","expression":"e","controlPath":[],"count":1,"severity":"error","basis":"b","fix":"f"}]}]}`)
	b, xe := ParseBaseline(old)
	if xe != nil || len(b.Checks) != 1 || len(b.Checks[0].Entries) != 1 || b.Checks[0].Entries[0].Locations != nil {
		t.Fatalf("old baseline without locations must parse and not fabricate locations: %+v %+v", b, xe)
	}
	newer := []byte(`{"schema":1,"project":"p","revision":2,"checks":[{"id":"c","module":"root","analysis":"Go","rule":"r","version":"1","identityVersion":"1","scope":["src"],"entries":[{"path":"a.go","line":20,"column":1,"locations":[{"line":20,"column":1},{"line":22,"column":3}],"object":"o","expression":"e","controlPath":[],"count":2,"severity":"error","basis":"b","fix":"f"}]}]}`)
	b2, xe := ParseBaseline(newer)
	if xe != nil || len(b2.Checks[0].Entries[0].Locations) != 2 || b2.Checks[0].Entries[0].Count != 2 {
		t.Fatalf("new baseline with locations rejected: %+v %+v", b2, xe)
	}
	for name, raw := range map[string][]byte{
		"unsorted": []byte(`{"schema":1,"project":"p","revision":2,"checks":[{"id":"c","module":"root","rule":"r","version":"1","identityVersion":"1","entries":[{"path":"a.go","line":22,"column":3,"locations":[{"line":22,"column":3},{"line":20,"column":1}],"object":"o","expression":"e","controlPath":[],"count":2}]}]}`),
		"count":    []byte(`{"schema":1,"project":"p","revision":2,"checks":[{"id":"c","module":"root","rule":"r","version":"1","identityVersion":"1","entries":[{"path":"a.go","line":20,"column":1,"locations":[{"line":20,"column":1}],"object":"o","expression":"e","controlPath":[],"count":2}]}]}`),
		"first":    []byte(`{"schema":1,"project":"p","revision":2,"checks":[{"id":"c","module":"root","rule":"r","version":"1","identityVersion":"1","entries":[{"path":"a.go","line":20,"column":1,"locations":[{"line":21,"column":1}],"object":"o","expression":"e","controlPath":[],"count":1}]}]}`),
	} {
		if _, xe := ParseBaseline(raw); xe == nil || xe.Code != "invalid_value" {
			t.Fatalf("%s invalid locations not rejected: %+v", name, xe)
		}
	}
}

func mustJSONString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestParseTrustExecutionFiles(t *testing.T) {
	hex := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	root := filepath.ToSlash(t.TempDir())
	makeTrust := func(exec any) []byte {
		m := map[string]any{"schema": 1, "projects": map[string]any{"p": map[string]any{
			"root": root, "checks": map[string]any{"c": map[string]any{
				"argv": []string{"tools/x"}, "tool": "t@1", "adapter": "json@1", "executionFiles": exec,
			}},
		}}}
		b, _ := json.Marshal(m)
		return b
	}
	valid := makeTrust(map[string]string{"tools/x": hex, "/usr/bin/example-tool": hex, "tools/cfg.json": hex})
	tf, xe := ParseTrust(valid)
	if xe != nil {
		t.Fatalf("valid executionFiles rejected: %+v", xe)
	}
	got := tf.Projects["p"].Checks["c"].ExecutionFiles
	if len(got) != 3 || got["tools/x"] != hex || got["/usr/bin/example-tool"] != hex {
		t.Fatalf("executionFiles parsed wrong: %+v", got)
	}
	invalidValues := []any{
		map[string]string{"tools/x": "short"},
		map[string]string{"tools/x": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"},
		map[string]string{"tools/x": "zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz"},
		map[string]any{"tools/x": 1},
		[]string{"tools/x"},
		"tools/x",
		nil,
	}
	invalidKeys := []string{"", " ", "/", "a/", "./a", "../a", "a/../b", "a//b", "/a/../b", `a\b`, "a\nb"}
	for _, k := range invalidKeys {
		invalidValues = append(invalidValues, map[string]string{k: hex})
	}
	// Normalized collision between relative and absolute forms of the same path under root.
	invalidValues = append(invalidValues, map[string]string{"tools/x": hex, root + "/tools/x": hex})
	for i, ev := range invalidValues {
		if _, xe := ParseTrust(makeTrust(ev)); xe == nil {
			t.Fatalf("invalid executionFiles case %d accepted: %#v", i, ev)
		}
	}
	// Duplicate raw JSON key rejected by strict decoder.
	escapedRoot := strings.ReplaceAll(root, `\`, `\\`)
	rawDup := []byte(fmt.Sprintf(`{"schema":1,"projects":{"p":{"root":"%s","checks":{"c":{"argv":["x"],"tool":"t","adapter":"json@1","executionFiles":{"tools/x":"%s","tools/x":"%s"}}}}}}`, escapedRoot, hex, hex))
	if _, xe := ParseTrust(rawDup); xe == nil || xe.Code != "duplicate_key" {
		t.Fatalf("duplicate executionFiles JSON key should be duplicate_key: %+v", xe)
	}
}
