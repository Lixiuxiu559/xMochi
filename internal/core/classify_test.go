package core

import "testing"

func cp(steps ...ControlStep) []ControlStep { return steps }

func TestClassifyBranchSwapAndMove(t *testing.T) {
	oldTrue := BaselineEntry{
		Path: "src/Refund.java", Line: ip(20), Column: ip(5), Object: "Refund.apply(Order)",
		Expression: "refund(order)", ControlPath: cp(ControlStep{"conditional", "x > 0", "then"}),
		ControlKnown: true, Count: 1, Severity: "error", IdentityVersion: "1",
	}
	// A: pure move line 20 -> 23, same true branch
	fMove := Finding{Path: "src/Refund.java", Line: ip(23), Column: ip(5), Severity: "error",
		Object: "Refund.apply(Order)", Expression: "refund(order)",
		ControlPath: cp(ControlStep{"conditional", "x > 0", "then"}), ControlKnown: true, IdentityVersion: "1"}
	r := ClassifyFindings([]Finding{fMove}, []BaselineEntry{oldTrue}, "1", true)
	if r.Counts.Existing != 1 || r.Counts.New != 0 || r.Counts.Fixed != 0 || r.Counts.Uncertain != 0 || r.NewBlocking {
		t.Fatalf("move counts wrong: %+v", r)
	}
	if len(r.Issues) != 1 || r.Issues[0].Class != "existing" || r.Issues[0].Line == nil || *r.Issues[0].Line != 23 {
		t.Fatalf("move issue should refresh location: %+v", r.Issues)
	}
	// B: same signature/expression moved true -> else
	fElse := fMove
	fElse.Line = ip(20)
	fElse.ControlPath = cp(ControlStep{"conditional", "x > 0", "else"})
	r = ClassifyFindings([]Finding{fElse}, []BaselineEntry{oldTrue}, "1", true)
	if r.Counts.Existing != 0 || r.Counts.New != 1 || r.Counts.Fixed != 1 || r.Counts.Uncertain != 0 || !r.NewBlocking {
		t.Fatalf("branch swap counts wrong: %+v", r)
	}
	var sawNew, sawFixed bool
	for _, is := range r.Issues {
		if is.Class == "new" && is.Line != nil && *is.Line == 20 {
			sawNew = true
		}
		if is.Class == "fixed" && is.Line != nil && *is.Line == 20 {
			sawFixed = true
		}
	}
	if !sawNew || !sawFixed {
		t.Fatalf("branch swap must keep old and new locations: %+v", r.Issues)
	}
}

func TestClassifySameIdentityCountsAndUncertain(t *testing.T) {
	old := BaselineEntry{
		Path: "src/Refund.java", Line: ip(20), Object: "Refund.apply(Order)",
		Expression: "refund(order)", ControlPath: cp(ControlStep{"conditional", "x > 0", "then"}),
		ControlKnown: true, Count: 1, Severity: "error", IdentityVersion: "1",
	}
	f1 := Finding{Path: "src/Refund.java", Line: ip(20), Severity: "error", Object: "Refund.apply(Order)",
		Expression: "refund(order)", ControlPath: cp(ControlStep{"conditional", "x > 0", "then"}), ControlKnown: true, IdentityVersion: "1"}
	f2 := f1
	f2.Line = ip(24)
	r := ClassifyFindings([]Finding{f1, f2}, []BaselineEntry{old}, "1", true)
	if r.Counts.Existing != 1 || r.Counts.New != 1 || r.Counts.Fixed != 0 || r.Counts.Uncertain != 0 || !r.NewBlocking {
		t.Fatalf("1->2 counts wrong: %+v", r)
	}
	// Missing context: uncertain current; old not counted fixed.
	fUnknown := f1
	fUnknown.ControlKnown = false
	fUnknown.ControlPath = nil
	r = ClassifyFindings([]Finding{fUnknown}, []BaselineEntry{old}, "1", true)
	if r.Counts.Existing != 0 || r.Counts.New != 0 || r.Counts.Fixed != 0 || r.Counts.Uncertain != 1 || !r.UncertainBlocking {
		t.Fatalf("missing context counts wrong: %+v", r)
	}
	// Incompatible identity version is ambiguous, not fixed/new.
	oldBad := old
	oldBad.IdentityVersion = "2"
	r = ClassifyFindings([]Finding{f1}, []BaselineEntry{oldBad}, "1", true)
	if r.Counts.Fixed != 0 || r.Counts.New != 0 || r.Counts.Uncertain != 1 {
		t.Fatalf("incompatible version should be uncertain: %+v", r)
	}
	// No baseline: unknown context still counts as first-time new.
	fUnknown2 := fUnknown
	r = ClassifyFindings([]Finding{fUnknown2}, nil, "1", true)
	if r.Counts.New != 1 || r.Counts.Uncertain != 0 {
		t.Fatalf("no baseline first finding should be new: %+v", r)
	}
	// New warning does not block.
	fw := f1
	fw.Severity = "warning"
	fw.Path = "src/Other.java"
	r = ClassifyFindings([]Finding{fw}, nil, "1", true)
	if r.Counts.New != 1 || r.NewBlocking {
		t.Fatalf("warning should not block: %+v", r)
	}
}

func TestClassifyUnreliableOldAndUnconditional(t *testing.T) {
	oldUnknown := BaselineEntry{Path: "src/Refund.java", Object: "Refund.apply(Order)", Expression: "refund(order)", ControlKnown: false, Count: 1, Severity: "error", IdentityVersion: "1"}
	f := Finding{Path: "src/Refund.java", Severity: "error", Object: "Refund.apply(Order)", Expression: "refund(order)", ControlPath: []ControlStep{}, ControlKnown: true, IdentityVersion: "1"}
	r := ClassifyFindings([]Finding{f}, []BaselineEntry{oldUnknown}, "1", true)
	if r.Counts.Uncertain != 1 || r.Counts.Fixed != 0 || r.Counts.New != 0 {
		t.Fatalf("old unreliable should make same-group current uncertain: %+v", r)
	}
}

func ip(i int) *int { return &i }

func TestClassifyAggregatedEntryCount(t *testing.T) {
	old := BaselineEntry{
		Path: "src/A.java", Line: ip(20), Object: "A.run()", Expression: "e",
		ControlPath: []ControlStep{}, ControlKnown: true, Count: 2, Severity: "error", IdentityVersion: "1",
		Locations: []Location{{Line: ip(20), Column: ip(1)}, {Line: ip(22), Column: ip(1)}},
	}
	f1 := Finding{Path: "src/A.java", Line: ip(20), Severity: "error", Object: "A.run()", Expression: "e", ControlPath: []ControlStep{}, ControlKnown: true, IdentityVersion: "1"}
	f2 := f1
	f2.Line = ip(22)
	r := ClassifyFindings([]Finding{f1, f2}, []BaselineEntry{old}, "1", true)
	if r.Counts.Existing != 2 || r.Counts.New != 0 || r.Counts.Fixed != 0 || r.Counts.Uncertain != 0 {
		t.Fatalf("baseline count=2 must cover two occurrences: %+v", r)
	}
	old.Count = 1
	old.Locations = old.Locations[:1]
	r = ClassifyFindings([]Finding{f1, f2}, []BaselineEntry{old}, "1", true)
	if r.Counts.Existing != 1 || r.Counts.New != 1 || r.Counts.Fixed != 0 || !r.NewBlocking {
		t.Fatalf("baseline count=1 vs two occurrences wrong: %+v", r)
	}
}

func TestClassifyNewFormatFixedLocationsAndLegacyCompatibility(t *testing.T) {
	old := BaselineEntry{
		Path: "src/A.java", Line: ip(20), Column: ip(1), Object: "A.run()", Expression: "e",
		ControlPath: []ControlStep{}, ControlKnown: true, Count: 3, Severity: "error", IdentityVersion: "1",
		Locations: []Location{{Line: ip(20), Column: ip(1)}, {Line: ip(20), Column: ip(1)}, {Line: ip(21), Column: ip(1)}},
	}
	r := ClassifyFindings(nil, []BaselineEntry{old}, "1", true)
	if r.Counts.Fixed != 3 || len(r.Issues) != 3 {
		t.Fatalf("all fixed count wrong: %+v", r)
	}
	var got [][2]int
	for _, is := range r.Issues {
		if is.Class != "fixed" || is.Line == nil || is.Column == nil {
			t.Fatalf("bad fixed issue: %+v", is)
		}
		got = append(got, [2]int{*is.Line, *is.Column})
	}
	want := [][2]int{{20, 1}, {20, 1}, {21, 1}}
	if len(got) != len(want) {
		t.Fatalf("fixed locations = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("fixed locations = %v, want %v", got, want)
		}
	}
	// Partial fix: one occurrence remains -> first two new-format locations are fixed.
	f := Finding{Path: "src/A.java", Line: ip(21), Severity: "error", Object: "A.run()", Expression: "e", ControlPath: []ControlStep{}, ControlKnown: true, IdentityVersion: "1"}
	r = ClassifyFindings([]Finding{f}, []BaselineEntry{old}, "1", true)
	if r.Counts.Existing != 1 || r.Counts.Fixed != 2 || len(r.Issues) != 3 {
		t.Fatalf("partial fixed counts wrong: %+v", r)
	}
	var fixedLines []int
	for _, is := range r.Issues {
		if is.Class == "fixed" && is.Line != nil {
			fixedLines = append(fixedLines, *is.Line)
		}
	}
	if len(fixedLines) != 2 || fixedLines[0] != 20 || fixedLines[1] != 20 {
		t.Fatalf("partial fixed locations = %v, want [20 20]", fixedLines)
	}
	// Legacy format without Locations keeps old behavior (repeats entry line/column).
	legacy := old
	legacy.Locations = nil
	legacy.Line = ip(19)
	r = ClassifyFindings(nil, []BaselineEntry{legacy}, "1", true)
	if r.Counts.Fixed != 3 {
		t.Fatalf("legacy fixed count wrong: %+v", r)
	}
	for _, is := range r.Issues {
		if is.Class != "fixed" || is.Line == nil || *is.Line != 19 || is.Column == nil || *is.Column != 1 {
			t.Fatalf("legacy fixed issue should repeat entry line/column: %+v", is)
		}
	}
}
