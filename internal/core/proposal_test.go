package core

import (
	"strings"
	"testing"
)

// Simulated unit tests: no filesystem or real Git objects are used here.

func intp(i int) *int { return &i }

func TestBuildProposalEntriesDeterministicGroupingAndControlPaths(t *testing.T) {
	findings := []Finding{
		{Path: "src/B.java", Line: intp(9), Column: intp(3), Severity: "error", Object: "B.run()", Expression: "x", ControlPath: []ControlStep{{"conditional", "x > 0", "then"}}, ControlKnown: true, Basis: "b", Fix: "fix b"},
		{Path: "src/A.java", Line: intp(2), Column: intp(1), Severity: "warning", Object: "A.run()", Expression: "y", ControlPath: []ControlStep{}, ControlKnown: true, Basis: "a", Fix: "fix a"},
		{Path: "src/A.java", Line: intp(2), Column: intp(1), Severity: "warning", Object: "A.run()", Expression: "y", ControlPath: []ControlStep{}, ControlKnown: true, Basis: "a", Fix: "fix a"},
	}
	entries, xe := BuildProposalEntries(findings, "1")
	if xe != nil {
		t.Fatalf("unexpected error: %+v", xe)
	}
	if len(entries) != 2 {
		t.Fatalf("expected grouped 2 entries, got %d: %+v", len(entries), entries)
	}
	// Sorted by path: A first.
	if entries[0].Path != "src/A.java" || entries[0].Count != 2 || entries[1].Path != "src/B.java" || entries[1].Count != 1 {
		t.Fatalf("sorting/grouping wrong: %+v", entries)
	}
	if entries[0].ControlPath == nil || len(entries[0].ControlPath) != 0 {
		t.Fatalf("known unconditional must be non-nil empty slice, got %#v", entries[0].ControlPath)
	}
	if len(entries[1].ControlPath) != 1 || entries[1].ControlPath[0][2] != "then" {
		t.Fatalf("conditional control path wrong: %+v", entries[1].ControlPath)
	}
	if entries[0].Count != 2 || len(entries[0].Locations) != 2 ||
		entries[0].Line == nil || *entries[0].Line != 2 || entries[0].Column == nil || *entries[0].Column != 1 ||
		entries[0].Locations[0].Line == nil || *entries[0].Locations[0].Line != 2 ||
		entries[0].Locations[1].Column == nil || *entries[0].Locations[1].Column != 1 {
		t.Fatalf("same-identity duplicate location aggregation wrong: %+v", entries[0])
	}
	// Same identity at multiple locations is one entry with count and all locations.
	findingsMulti := []Finding{
		{Path: "src/A.java", Line: intp(22), Column: intp(5), Severity: "error", Object: "A.run()", Expression: "y", ControlPath: []ControlStep{}, ControlKnown: true, Basis: "a", Fix: "fix a"},
		{Path: "src/A.java", Line: intp(20), Column: intp(1), Severity: "error", Object: "A.run()", Expression: "y", ControlPath: []ControlStep{}, ControlKnown: true, Basis: "a", Fix: "fix a"},
		{Path: "src/A.java", Line: intp(20), Column: intp(1), Severity: "error", Object: "A.run()", Expression: "y", ControlPath: []ControlStep{}, ControlKnown: true, Basis: "a", Fix: "fix a"},
	}
	multi, xe := BuildProposalEntries(findingsMulti, "1")
	if xe != nil || len(multi) != 1 {
		t.Fatalf("same identity must aggregate to one entry: %+v %+v", multi, xe)
	}
	m := multi[0]
	if m.Count != 3 || len(m.Locations) != 3 || m.Line == nil || *m.Line != 20 || m.Column == nil || *m.Column != 1 {
		t.Fatalf("aggregated count/locations/first wrong: %+v", m)
	}
	if *m.Locations[0].Line != 20 || *m.Locations[1].Line != 20 || *m.Locations[2].Line != 22 ||
		*m.Locations[2].Column != 5 {
		t.Fatalf("locations must be sorted and preserve multiplicity: %+v", m.Locations)
	}
	// Reversed input order yields identical candidates and digests.
	revMulti, _ := BuildProposalEntries([]Finding{findingsMulti[2], findingsMulti[0], findingsMulti[1]}, "1")
	if ProposalEntriesDigest(multi) != ProposalEntriesDigest(revMulti) {
		t.Fatalf("aggregation digest depends on input order: %+v vs %+v", multi, revMulti)
	}
	// Different control context is a different identity even if location is same.
	otherCtx := findingsMulti[0]
	otherCtx.ControlPath = []ControlStep{{"conditional", "x > 0", "else"}}
	ctxEntries, _ := BuildProposalEntries([]Finding{findingsMulti[1], otherCtx}, "1")
	if len(ctxEntries) != 2 || ctxEntries[0].Count != 1 || ctxEntries[1].Count != 1 {
		t.Fatalf("different control path must not aggregate: %+v", ctxEntries)
	}
	// Output order independent of input order.
	rev, _ := BuildProposalEntries([]Finding{findings[2], findings[1], findings[0]}, "1")
	if len(rev) != 2 || rev[0].Path != entries[0].Path || rev[1].Path != entries[1].Path || ProposalEntriesDigest(rev) != ProposalEntriesDigest(entries) {
		t.Fatalf("entry order not deterministic: %+v vs %+v", rev, entries)
	}
}

func TestBuildProposalEntriesRejectsMissingIdentity(t *testing.T) {
	cases := []struct {
		name string
		f    Finding
	}{
		{"missing_object", Finding{Path: "a", Expression: "e", ControlKnown: true}},
		{"missing_expression", Finding{Path: "a", Object: "o", ControlKnown: true}},
		{"missing_context", Finding{Path: "a", Object: "o", Expression: "e", ControlKnown: false}},
		{"wrong_identity_version", Finding{Path: "a", Object: "o", Expression: "e", ControlKnown: true, IdentityVersion: "2"}},
	}
	for _, tc := range cases {
		if _, xe := BuildProposalEntries([]Finding{tc.f}, "1"); xe == nil || xe.Code != "identity_uncertain" {
			t.Fatalf("%s: expected identity_uncertain, got %+v", tc.name, xe)
		}
	}
	empty, xe := BuildProposalEntries(nil, "1")
	if xe != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty findings should produce non-nil empty entries: %#v %+v", empty, xe)
	}
}

func TestDiffSnapshotsAndDigests(t *testing.T) {
	hist := &Snapshot{
		Files: map[string]*SnapshotFile{
			"same.txt":     {Path: "same.txt", Mode: "100644", Digest: "d1"},
			"modified.txt": {Path: "modified.txt", Mode: "100644", Digest: "old"},
			"removed.txt":  {Path: "removed.txt", Mode: "100644", Digest: "r"},
			"mode.txt":     {Path: "mode.txt", Mode: "100644", Digest: "m"},
		},
		Unsafe: map[string]string{"link": "unsafe_link"},
	}
	ws := &Snapshot{
		Files: map[string]*SnapshotFile{
			"same.txt":     {Path: "same.txt", Mode: "100644", Digest: "d1"},
			"modified.txt": {Path: "modified.txt", Mode: "100644", Digest: "new"},
			"added.txt":    {Path: "added.txt", Mode: "100755", Digest: "a"},
			"mode.txt":     {Path: "mode.txt", Mode: "100755", Digest: "m"},
		},
		Unsafe: map[string]string{"link": "unsafe_link", "sub": "submodule_unresolved"},
	}
	changes := DiffSnapshots(hist, ws)
	if len(changes) != 5 {
		t.Fatalf("expected 5 changes, got %d: %+v", len(changes), changes)
	}
	got := map[string]string{}
	for _, c := range changes {
		got[c.Path] = c.Change
	}
	want := map[string]string{"added.txt": "added", "mode.txt": "modified", "modified.txt": "modified", "removed.txt": "removed", "sub": "added"}
	for p, w := range want {
		if got[p] != w {
			t.Fatalf("change %s = %q, want %q (all=%v)", p, got[p], w, got)
		}
	}
	if _, ok := got["same.txt"]; ok {
		t.Fatal("identical file must not be listed")
	}
	if _, ok := got["link"]; ok {
		t.Fatal("identical unsafe state must not be listed")
	}
	// Deterministic order and digest.
	changes2 := DiffSnapshots(hist, ws)
	d1 := ProposalChangesDigest(changes)
	d2 := ProposalChangesDigest(changes2)
	if d1 != d2 || len(d1) != 64 {
		t.Fatalf("changes digest not stable: %s vs %s", d1, d2)
	}
	if changes[0].Path != "added.txt" || changes[len(changes)-1].Path != "sub" {
		t.Fatalf("changes not sorted: %+v", changes)
	}
	// Unsafe state fields must serialize deterministically and carry reason.
	var sub *ProposalChange
	for i := range changes {
		if changes[i].Path == "sub" {
			sub = &changes[i]
		}
	}
	if sub == nil || sub.Workspace == nil || sub.Workspace.Unsafe == nil || *sub.Workspace.Unsafe != "submodule_unresolved" || sub.History != nil {
		t.Fatalf("unsafe state wrong: %+v", sub)
	}

	entries := []ProposalEntry{{Path: "a", Object: "o", Expression: "e", ControlPath: [][]string{}, Count: 1, Severity: "error", IdentityVersion: "1"}}
	p1 := BaselineProposal{Project: "p", Check: "c", History: "h1", EntriesDigest: ProposalEntriesDigest(entries), ChangesDigest: d1}
	p2 := p1
	p2.ID = ComputeProposalDigest(&p1)
	if p2.ID == "" || p2.ID != ComputeProposalDigest(&p2) {
		t.Fatalf("proposal digest not stable/independent of id: %s %s", p2.ID, ComputeProposalDigest(&p2))
	}
	p3 := p1
	p3.History = "h2"
	if ComputeProposalDigest(&p3) == p2.ID {
		t.Fatal("proposal digest must cover history object")
	}
	partDigest := ProposalPartitionDigest("c", "m", "Java", "r", "1", "1", []string{"src"}, entries)
	basePart := BaselinePartition{ID: "c", Module: "m", Analysis: "Java", Rule: "r", Version: "1", IdentityVersion: "1", Scope: []string{"src"},
		Entries: []BaselineEntry{{Path: "a", Object: "o", Expression: "e", ControlPath: []ControlStep{}, ControlKnown: true, Count: 1, Severity: "error", IdentityVersion: "1"}}}
	if d := BaselinePartitionDigest(basePart); d != partDigest {
		t.Fatalf("old/new partition digest mismatch: %s vs %s", d, partDigest)
	}
	if !strings.HasPrefix(partDigest, "") || len(partDigest) != 64 {
		t.Fatalf("invalid partition digest %s", partDigest)
	}
}

func TestSnapshotsEquivalent(t *testing.T) {
	a := &Snapshot{Files: map[string]*SnapshotFile{"a": {Path: "a", Mode: "100644", Digest: "d"}}, Unsafe: map[string]string{}}
	b := &Snapshot{Files: map[string]*SnapshotFile{"a": {Path: "a", Mode: "100644", Digest: "d"}}, Unsafe: map[string]string{}}
	if !SnapshotsEquivalent(a, b) {
		t.Fatal("identical snapshots must be equivalent")
	}
	b.Files["a"].Mode = "100755"
	if SnapshotsEquivalent(a, b) {
		t.Fatal("mode change must not be equivalent")
	}
}

func TestValidExecutionFilePath(t *testing.T) {
	valid := []string{"/usr/bin/example-tool", "/abs/script.py", "tools/check", "tools/sub/config.json", "文件名.sh"}
	for _, k := range valid {
		if !ValidExecutionFilePath(k) {
			t.Fatalf("valid path rejected: %q", k)
		}
	}
	invalid := []string{"", " ", " /abs", "/abs ", "/", "a/", "a//b", "./a", "a/./b", "../a", "a/../b", ".", "..", `a\b`, "a\x00b", "a\nb", "/a//b", "/a/../b"}
	for _, k := range invalid {
		if ValidExecutionFilePath(k) {
			t.Fatalf("invalid path accepted: %q", k)
		}
	}
}
