package app_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lixiuxiu559/xMochi/internal/app"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func writeNewFormatBaseline(t *testing.T, path string, entries []any) {
	t.Helper()
	raw := map[string]any{
		"schema": 1, "project": "demo", "revision": 7,
		"checks": []any{map[string]any{
			"id": "refund", "module": "root", "analysis": "Java", "rule": "paid-only", "version": "1",
			"identityVersion": "1", "scope": []string{"src"}, "entries": entries,
		}},
	}
	b, _ := json.MarshalIndent(raw, "", "  ")
	writeFile(t, path, string(b)+"\n", 0o600)
}

func TestCheckNewFormatFixedLocationsAndLegacy(t *testing.T) {
	newEntry := func(locations []map[string]int, line, col int) map[string]any {
		return map[string]any{
			"path": "src/Refund.java", "line": line, "column": col, "locations": locations,
			"object": "Refund.apply(Order)", "expression": "refund(order)", "controlPath": []any{},
			"count": len(locations), "severity": "error", "basis": "未校验支付状态", "fix": "拒绝未支付订单的退款请求，复跑原用例",
		}
	}
	ruleDigest := core.DigestBytes([]byte("# paid-only\nOnly paid orders may be refunded. Rule version 1.\n"))

	// All three old occurrences fixed, including duplicate location and [20,20,21].
	h := newHarness(t)
	baselinePath := filepath.Join(canon(t, t.TempDir()), "baseline.json")
	locs := []map[string]int{{"line": 20, "column": 5}, {"line": 20, "column": 5}, {"line": 21, "column": 7}}
	writeNewFormatBaseline(t, baselinePath, []any{newEntry(locs, 20, 5)})
	h.writeTrust(ruleDigest, h.argv("--json"), baselinePath)
	out := h.check(app.CheckRequest{Mode: "full"})
	if out.Exit != 0 || out.Items[0].Counts.Fixed != 3 || out.Items[0].Counts.Existing != 0 {
		t.Fatalf("all-fixed new format check wrong: %+v", out.Items[0])
	}
	var got [][2]int
	for _, is := range out.Items[0].Issues {
		if is.Class != "fixed" || is.Line == nil || is.Column == nil {
			t.Fatalf("bad fixed issue: %+v", is)
		}
		got = append(got, [2]int{*is.Line, *is.Column})
	}
	want := [][2]int{{20, 5}, {20, 5}, {21, 7}}
	if len(got) != len(want) {
		t.Fatalf("fixed locations=%v want=%v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("fixed locations=%v want=%v", got, want)
		}
	}

	// Partial repair: one current finding remains at line 21; first two historical locations fixed.
	writeFile(t, h.srcPath, strings.Repeat("// pad\n", 20)+"    refund(order);\n}\n", 0o644)
	out = h.check(app.CheckRequest{Mode: "full"})
	if out.Items[0].Counts.Existing != 1 || out.Items[0].Counts.Fixed != 2 {
		t.Fatalf("partial fixed counts wrong: %+v", out.Items[0].Counts)
	}
	got = nil
	for _, is := range out.Items[0].Issues {
		if is.Class == "fixed" && is.Line != nil && is.Column != nil {
			got = append(got, [2]int{*is.Line, *is.Column})
		}
	}
	wantPartial := [][2]int{{20, 5}, {20, 5}}
	if len(got) != len(wantPartial) || got[0] != wantPartial[0] || got[1] != wantPartial[1] {
		t.Fatalf("partial fixed locations=%v want=%v", got, wantPartial)
	}

	// Legacy record without locations keeps old behavior: repeated line/column.
	h2 := newHarness(t)
	legacyPath := filepath.Join(canon(t, t.TempDir()), "baseline-legacy.json")
	legacy := map[string]any{
		"path": "src/Refund.java", "line": 19, "column": 3,
		"object": "Refund.apply(Order)", "expression": "refund(order)", "controlPath": []any{},
		"count": 3, "severity": "error", "basis": "旧问题", "fix": "修复",
	}
	writeNewFormatBaseline(t, legacyPath, []any{legacy})
	h2.writeTrust(ruleDigest, h2.argv("--json"), legacyPath)
	out = h2.check(app.CheckRequest{Mode: "full"})
	if out.Items[0].Counts.Fixed != 3 {
		t.Fatalf("legacy fixed count wrong: %+v", out.Items[0])
	}
	for _, is := range out.Items[0].Issues {
		if is.Class == "fixed" && (is.Line == nil || *is.Line != 19 || is.Column == nil || *is.Column != 3) {
			t.Fatalf("legacy fixed issue must repeat old line/column: %+v", is)
		}
	}
}
