package core

import (
	"fmt"
	"sort"
	"strings"
)

type ClassifyResult struct {
	Counts            Counts
	Issues            []Issue
	NewBlocking       bool
	UncertainBlocking bool
}

type identityKey struct {
	path, object, expr, control string
}

func controlKey(steps []ControlStep) string {
	var b strings.Builder
	for _, s := range steps {
		b.WriteString(s.Kind)
		b.WriteByte(0)
		b.WriteString(s.Expr)
		b.WriteByte(0)
		b.WriteString(s.Branch)
		b.WriteByte(1)
	}
	return b.String()
}

func coarseKey(path, object, expr string) string {
	return path + "\x00" + object + "\x00" + expr
}

func findingIdentity(f Finding, currentVersion string) (identityKey, bool) {
	ok := f.ControlKnown && f.Object != "" && f.Expression != "" && f.IdentityVersion == currentVersion
	if !ok {
		return identityKey{}, false
	}
	for _, s := range f.ControlPath {
		if s.Kind == "" || s.Expr == "" || (s.Branch != "then" && s.Branch != "else") {
			return identityKey{}, false
		}
	}
	return identityKey{path: f.Path, object: f.Object, expr: f.Expression, control: controlKey(f.ControlPath)}, true
}

func baselineIdentity(e BaselineEntry, currentVersion string) (identityKey, bool) {
	ok := e.ControlKnown && e.Object != "" && e.Expression != "" && e.IdentityVersion == currentVersion
	if !ok {
		return identityKey{}, false
	}
	for _, s := range e.ControlPath {
		if s.Kind == "" || s.Expr == "" || (s.Branch != "then" && s.Branch != "else") {
			return identityKey{}, false
		}
	}
	return identityKey{path: e.Path, object: e.Object, expr: e.Expression, control: controlKey(e.ControlPath)}, true
}

// ClassifyFindings computes existing/new/fixed/uncertain by verified identity
// and occurrence count. Current findings are each one occurrence.
func ClassifyFindings(current []Finding, baseline []BaselineEntry, currentVersion string, required bool) ClassifyResult {
	res := ClassifyResult{Issues: []Issue{}}
	// Group old and current by coarse identity to determine ambiguity before
	// trusting exact identities.
	type group struct {
		olds []BaselineEntry
		cur  []int
	}
	groups := map[string]*group{}
	getGroup := func(k string) *group {
		g := groups[k]
		if g == nil {
			g = &group{}
			groups[k] = g
		}
		return g
	}
	for _, e := range baseline {
		k := coarseKey(e.Path, e.Object, e.Expression)
		g := getGroup(k)
		g.olds = append(g.olds, e)
	}
	allCurrentUnknown := []int{}
	for i, f := range current {
		if f.Object == "" || f.Expression == "" {
			allCurrentUnknown = append(allCurrentUnknown, i)
			continue
		}
		k := coarseKey(f.Path, f.Object, f.Expression)
		getGroup(k).cur = append(getGroup(k).cur, i)
	}
	if len(baseline) > 0 {
		for _, i := range allCurrentUnknown {
			// If the finding has no coarse identity at all it could match any old record.
			groups[fmt.Sprintf("@unknown-%d", i)] = &group{cur: []int{i}}
		}
	}

	issueFor := func(class string, f Finding) Issue {
		sev := f.Severity
		if sev == "" {
			sev = "error"
		}
		return Issue{Class: class, Severity: sev, Path: f.Path, Line: f.Line, Column: f.Column,
			Object: f.Object, Basis: f.Basis, Fix: f.Fix}
	}
	fixedIssueAt := func(e BaselineEntry, line, column *int) Issue {
		sev := e.Severity
		if sev == "" {
			sev = "error"
		}
		obj := e.Object
		basis := e.Basis
		return Issue{Class: "fixed", Severity: sev, Path: e.Path, Line: line, Column: column,
			Object: obj, Basis: basis, Fix: e.Fix}
	}
	fixedIssue := func(e BaselineEntry) Issue {
		return fixedIssueAt(e, e.Line, e.Column)
	}

	// Deterministic group traversal.
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var fixedIssues []Issue
	curIssueClass := make([]string, len(current))
	for i := range curIssueClass {
		curIssueClass[i] = ""
	}
	uncertainCurrent := map[int]bool{}

	for _, k := range keys {
		g := groups[k]
		oldUnreliable := false
		oldReliable := map[identityKey]int{}
		for _, e := range g.olds {
			id, ok := baselineIdentity(e, currentVersion)
			if !ok {
				oldUnreliable = true
				continue
			}
			n := e.Count
			if n < 1 {
				n = 1
			}
			oldReliable[id] += n
		}
		curReliable := map[identityKey][]int{}
		curUnreliable := []int{}
		for _, idx := range g.cur {
			id, ok := findingIdentity(current[idx], currentVersion)
			if !ok {
				curUnreliable = append(curUnreliable, idx)
				continue
			}
			curReliable[id] = append(curReliable[id], idx)
		}
		ambiguous := len(g.olds) > 0 && (oldUnreliable || len(curUnreliable) > 0)
		if ambiguous {
			for _, idx := range g.cur {
				uncertainCurrent[idx] = true
			}
			continue
		}
		// Reliable exact identity comparison.
		for id, idxs := range curReliable {
			b := oldReliable[id]
			for pos, idx := range idxs {
				if pos < b {
					curIssueClass[idx] = "existing"
				} else {
					curIssueClass[idx] = "new"
				}
			}
		}
		for id, b := range oldReliable {
			c := len(curReliable[id])
			if b > c {
				// locate old entries matching this identity in deterministic order
				found := 0
				for _, e := range g.olds {
					eid, ok := baselineIdentity(e, currentVersion)
					if !ok || eid != id {
						continue
					}
					// New-format records consume Locations per occurrence (preserving
					// sorted order and multiplicity); legacy records without
					// Locations keep the previous repeated line/column behavior.
					useLocations := e.Count > 0 && len(e.Locations) == e.Count
					for n := 0; n < e.Count && found < b-c; n++ {
						if useLocations {
							loc := e.Locations[n]
							fixedIssues = append(fixedIssues, fixedIssueAt(e, loc.Line, loc.Column))
						} else {
							fixedIssues = append(fixedIssues, fixedIssue(e))
						}
						found++
					}
					if found >= b-c {
						break
					}
				}
			}
		}
	}

	// Any current finding not visited (e.g. unknown with no baseline) is new.
	for i := range current {
		if uncertainCurrent[i] {
			curIssueClass[i] = "uncertain"
			res.Counts.Uncertain++
		} else if curIssueClass[i] == "" {
			curIssueClass[i] = "new"
		}
	}
	// Reliable current that belongs to no group? Every current with object/expr
	// got a group; unknown with baseline got its group. With no baseline,
	// unknown ones got no group and default to new.
	// Assign counts and issues.
	for i, f := range current {
		class := curIssueClass[i]
		if class == "" {
			class = "new"
		}
		issue := issueFor(class, f)
		res.Issues = append(res.Issues, issue)
		switch class {
		case "existing":
			res.Counts.Existing++
		case "new":
			res.Counts.New++
			if issue.Severity == "error" {
				res.NewBlocking = true
			}
		case "uncertain":
			// already counted
		}
	}
	sort.SliceStable(fixedIssues, func(i, j int) bool {
		if fixedIssues[i].Path != fixedIssues[j].Path {
			return fixedIssues[i].Path < fixedIssues[j].Path
		}
		li, lj := 0, 0
		if fixedIssues[i].Line != nil {
			li = *fixedIssues[i].Line
		}
		if fixedIssues[j].Line != nil {
			lj = *fixedIssues[j].Line
		}
		if li != lj {
			return li < lj
		}
		return fixedIssues[i].Object < fixedIssues[j].Object
	})
	res.Counts.Fixed = len(fixedIssues)
	res.Issues = append(res.Issues, fixedIssues...)
	if required && res.Counts.Uncertain > 0 {
		res.UncertainBlocking = true
	}
	return res
}

// NormalizeControlPath interprets report context/controlPath fields.
func NormalizeControlPath(context any, explicit []ControlStep, syntaxVerified bool) ([]ControlStep, bool) {
	if explicit != nil {
		for _, s := range explicit {
			if s.Kind == "" || s.Expr == "" || (s.Branch != "then" && s.Branch != "else") {
				return nil, false
			}
		}
		return explicit, true
	}
	switch v := context.(type) {
	case nil:
		return nil, false
	case []ControlStep:
		for _, s := range v {
			if s.Kind == "" || s.Expr == "" || (s.Branch != "then" && s.Branch != "else") {
				return nil, false
			}
		}
		return v, true
	case string:
		if v == "unconditional" && syntaxVerified {
			return []ControlStep{}, true
		}
		return nil, false
	default:
		return nil, false
	}
}
