package app

import (
	"math"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func defaultRemote() core.RemoteStatus {
	return core.RemoteStatus{
		State:           "unbound",
		Service:         nil,
		Key:             nil,
		BindingRevision: nil,
		TrustRevision:   nil,
		Reasons:         []string{"unbound"},
		ObservedAt:      nil,
		ValidUntil:      nil,
	}
}

type resolvedCheck struct {
	Chk             core.Check
	Req             core.Requirements
	Argv            []string
	Tool            string
	Adapter         string
	Profile         string
	RuleDigest      string
	IdentityVersion string
	EnvDigest       string
	DepDigest       string
	Scope           []string
	ToolIdentity    *core.ToolIdentity
	InputBinding    map[string]string
	Producer        string
	AuthCode        string // "", missing_entry, untrusted_command, missing_input...
	HasTrusted      bool
	MissingEntry    bool
}

func severityRank(s string) int {
	switch s {
	case "error":
		return 2
	case "warning":
		return 1
	default:
		return 0
	}
}

func mergeMetrics(cfgM, trustM []core.MetricReq) ([]core.MetricReq, bool) {
	byName := map[string]core.MetricReq{}
	for _, m := range cfgM {
		byName[m.Name] = m
	}
	for _, t := range trustM {
		cur, ok := byName[t.Name]
		if !ok {
			byName[t.Name] = t
			continue
		}
		if cur.Unit != t.Unit {
			return nil, false
		}
		m := cur
		m.Required = cur.Required || t.Required
		if t.Op != nil && t.Limit != nil {
			if m.Op == nil {
				m.Op, m.Limit = t.Op, t.Limit
			} else if *m.Op != *t.Op || *m.Limit != *t.Limit {
				// Choose the stricter threshold when both are provided.
				op := *m.Op
				if op == "gte" {
					if *t.Op == "gte" {
						if decimalCompare(*t.Limit, *m.Limit) > 0 {
							m.Op, m.Limit = t.Op, t.Limit
						}
					} else {
						// gte vs lte: keep both is not representable; trust config
						// conflict must be rejected by the caller.
						return nil, false
					}
				} else {
					if *t.Op == "lte" {
						if decimalCompare(*t.Limit, *m.Limit) < 0 {
							m.Op, m.Limit = t.Op, t.Limit
						}
					} else {
						return nil, false
					}
				}
			}
		}
		byName[t.Name] = m
	}
	out := make([]core.MetricReq, 0, len(byName))
	for _, m := range byName {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, true
}

func decimalCompare(a, b string) int {
	af, e1 := strconv.ParseFloat(a, 64)
	bf, e2 := strconv.ParseFloat(b, 64)
	if e1 != nil || e2 != nil {
		return strings.Compare(a, b)
	}
	if af < bf {
		return -1
	}
	if af > bf {
		return 1
	}
	return 0
}

func mergeFindingExits(a, b []int) ([]int, bool) {
	set := map[int]bool{}
	for _, x := range a {
		if x <= 0 {
			return nil, false
		}
		set[x] = true
	}
	for _, x := range b {
		if x <= 0 {
			return nil, false
		}
		set[x] = true
	}
	out := make([]int, 0, len(set))
	for x := range set {
		out = append(out, x)
	}
	sort.Ints(out)
	return out, true
}

func mergeAttachments(a, b []core.AttachmentReq) []core.AttachmentReq {
	seen := map[string]bool{}
	out := []core.AttachmentReq{}
	for _, list := range [][]core.AttachmentReq{a, b} {
		for _, x := range list {
			k := x.Kind + "\x00" + x.Name
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, x)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func canonicalPath(p string) string {
	if p == "" {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		if real, err := filepath.EvalSymlinks(abs); err == nil {
			return real
		}
		return filepath.Clean(abs)
	}
	return filepath.Clean(p)
}

func resolveCheckPolicy(root string, cfg *core.Config, tp *core.TrustProject, chk core.Check, snapshot *core.Snapshot) resolvedCheck {
	rc := resolvedCheck{Chk: chk}
	// Basic requirement fields from config (report adapter defaulted if missing entry).
	req := core.Requirements{
		Report:         "json-v1",
		Required:       chk.Required,
		TestsRequired:  chk.Tests,
		Severity:       chk.Severity,
		FindingExits:   append([]int(nil), chk.FindingExits...),
		Attachments:    append([]core.AttachmentReq(nil), chk.Attachments...),
		Metrics:        append([]core.MetricReq(nil), chk.Metrics...),
		TimeoutSeconds: chk.TimeoutSeconds,
	}
	if chk.Report != nil {
		req.Report = *chk.Report
	}
	rc.Req = req
	rc.Argv = append([]string(nil), chk.Argv...)
	rc.HasTrusted = false
	if chk.Argv == nil || chk.Report == nil {
		rc.MissingEntry = true
		rc.AuthCode = "missing_entry"
	}
	if tp == nil {
		if rc.AuthCode == "" {
			rc.AuthCode = "untrusted_command"
		}
		return rc
	}
	tc, ok := tp.Checks[chk.ID]
	if !ok {
		if rc.AuthCode == "" {
			rc.AuthCode = "untrusted_command"
		}
		return rc
	}
	// Merge the protected minimum requirements before any authorization or
	// argv-drift early return. The merged floor must survive command mismatch,
	// root mismatch and missing/invalid trusted metadata.
	req.Required = chk.Required || (tc.Required != nil && *tc.Required)
	req.TestsRequired = chk.Tests || (tc.Tests != nil && *tc.Tests)
	if tc.Severity != "" && severityRank(tc.Severity) > severityRank(req.Severity) {
		req.Severity = tc.Severity
	}
	exits, okExits := mergeFindingExits(req.FindingExits, tc.FindingExits)
	if !okExits {
		rc.Req = req
		rc.AuthCode = "untrusted_command"
		return rc
	}
	req.FindingExits = exits
	if tc.TimeoutSeconds != nil && (req.TimeoutSeconds <= 0 || *tc.TimeoutSeconds < req.TimeoutSeconds) {
		req.TimeoutSeconds = *tc.TimeoutSeconds
	}
	if req.TimeoutSeconds <= 0 {
		rc.Req = req
		rc.AuthCode = "untrusted_command"
		return rc
	}
	req.Attachments = mergeAttachments(req.Attachments, tc.Attachments)
	metrics, ok := mergeMetrics(req.Metrics, tc.Metrics)
	if !ok {
		rc.Req = req
		rc.AuthCode = "untrusted_command"
		return rc
	}
	req.Metrics = metrics
	rc.Req = req

	if canonicalPath(tp.Root) != canonicalPath(root) {
		if rc.AuthCode == "" {
			rc.AuthCode = "untrusted_command"
		}
		return rc
	}
	if chk.Argv != nil && !core.EqualStrings(chk.Argv, tc.Argv) {
		rc.AuthCode = "untrusted_command"
		return rc
	}
	if chk.Argv == nil {
		rc.Argv = append([]string(nil), tc.Argv...)
	}
	rc.Tool = tc.Tool
	rc.Adapter = tc.Adapter
	rc.Profile = tc.Profile
	rc.Producer = tp.Producer
	if rc.Profile == "" {
		rc.Profile = tp.Profile
	}
	if rc.Tool == "" || rc.Adapter == "" || rc.Profile == "" {
		if rc.AuthCode == "" {
			rc.AuthCode = "untrusted_command"
		}
		return rc
	}
	if !rc.MissingEntry && (rc.Req.Report == core.GoFormatReport || tc.Adapter == core.GoFormatAdapter) {
		if rc.Req.Report != core.GoFormatReport || tc.Adapter != core.GoFormatAdapter {
			rc.AuthCode = "untrusted_command"
			return rc
		}
		if !core.IsGofmtArgv(rc.Argv) {
			rc.AuthCode = "untrusted_command"
			return rc
		}
		if rc.Req.TestsRequired {
			rc.AuthCode = "untrusted_command"
			return rc
		}
		if len(tc.Scope) == 0 || !equalSortedStringSets(tc.Scope, chk.Scope) {
			rc.AuthCode = "untrusted_command"
			return rc
		}
		rc.Scope = append([]string{}, tc.Scope...)
	}
	if !rc.MissingEntry && (rc.Req.Report == "json-v1" || tc.Adapter == "json@1") {
		if rc.Req.Report != "json-v1" {
			rc.AuthCode = "untrusted_command"
			return rc
		}
		// Entries carrying new binding fields were generated/reviewed under the
		// built-in json@1 contract and stay strictly checked. Old hand-written
		// json-v1 entries without new fields keep v0.3.0 semantics where
		// adapter is any stable non-empty label (already validated above).
		newBinding := tc.ProjectMetric != nil || tc.Scope != nil
		if newBinding {
			if tc.Adapter != "json@1" {
				rc.AuthCode = "untrusted_command"
				return rc
			}
			if tc.ProjectMetric != nil {
				if *tc.ProjectMetric != chk.ProjectMetric {
					rc.AuthCode = "untrusted_command"
					return rc
				}
				if chk.ProjectMetric {
					if len(chk.Scope) != 0 || len(tc.Scope) != 0 {
						rc.AuthCode = "untrusted_command"
						return rc
					}
				} else if len(tc.Scope) == 0 || !equalSortedStringSets(tc.Scope, chk.Scope) {
					rc.AuthCode = "untrusted_command"
					return rc
				}
			} else if chk.ProjectMetric || len(tc.Scope) == 0 || !equalSortedStringSets(tc.Scope, chk.Scope) {
				rc.AuthCode = "untrusted_command"
				return rc
			}
			rc.Scope = append([]string{}, tc.Scope...)
		}
	}
	rc.IdentityVersion = tc.IdentityVersion
	if rc.IdentityVersion == "" {
		rc.IdentityVersion = tp.IdentityVersion
	}
	if rc.IdentityVersion == "" {
		rc.IdentityVersion = "1"
	}
	envDigest, eerr := core.EncodeNameValues(tc.Environment)
	if eerr != nil {
		rc.AuthCode = "untrusted_command"
		return rc
	}
	depMap := map[string]string{}
	for k, v := range tc.Dependencies {
		depMap[k] = v
	}
	for k, v := range tc.ExecutionFiles {
		key := "xmochi.executionFiles:" + k
		if old, ok := depMap[key]; ok && old != v {
			rc.AuthCode = "untrusted_command"
			return rc
		}
		depMap[key] = v
	}
	rc.ToolIdentity = cloneToolIdentity(tc.ToolIdentity)
	rc.InputBinding = cloneInputBinding(tc.InputBinding)
	if tc.ToolIdentity != nil {
		depMap["xmochi.toolIdentity"] = toolIdentityDigest(tc.ToolIdentity)
	}
	if len(tc.InputBinding) > 0 {
		depMap["xmochi.inputBinding"] = inputBindingDigest(tc.InputBinding)
	}
	depDigest, derr := core.EncodeNameValues(depMap)
	if derr != nil {
		rc.AuthCode = "untrusted_command"
		return rc
	}
	rc.EnvDigest, rc.DepDigest = envDigest, depDigest
	// Rule definition digest: trust binding and source bytes must agree.
	if tc.RuleDigest != "" {
		if chk.Source != nil && !strings.HasPrefix(*chk.Source, "xmochi-template:") {
			if f, ok := snapshot.Files[*chk.Source]; ok {
				if core.DigestBytes(f.Content) != tc.RuleDigest {
					rc.AuthCode = "untrusted_command"
					return rc
				}
			}
		}
		rc.RuleDigest = tc.RuleDigest
	} else if chk.Source != nil && !strings.HasPrefix(*chk.Source, "xmochi-template:") {
		if f, ok := snapshot.Files[*chk.Source]; ok {
			rc.RuleDigest = core.DigestBytes(f.Content)
		} else if rc.AuthCode == "" {
			rc.AuthCode = "missing_input"
			return rc
		}
	}
	if rc.RuleDigest == "" {
		if rc.AuthCode == "" {
			rc.AuthCode = "untrusted_command"
		}
		return rc
	}
	rc.HasTrusted = true
	return rc
}

func equalSortedStringSets(a, b []string) bool {
	ac := append([]string{}, a...)
	bc := append([]string{}, b...)
	sort.Strings(ac)
	sort.Strings(bc)
	return core.EqualStrings(ac, bc)
}

func policyEquivalent(a, b resolvedCheck) bool {
	return a.AuthCode == b.AuthCode && a.HasTrusted == b.HasTrusted && a.MissingEntry == b.MissingEntry &&
		core.EqualStrings(a.Argv, b.Argv) && a.Tool == b.Tool && a.Adapter == b.Adapter &&
		core.EqualStrings(a.Scope, b.Scope) && a.Producer == b.Producer &&
		toolIdentityEqual(a.ToolIdentity, b.ToolIdentity) &&
		reflect.DeepEqual(a.InputBinding, b.InputBinding) &&
		a.Profile == b.Profile && a.RuleDigest == b.RuleDigest && a.IdentityVersion == b.IdentityVersion &&
		a.EnvDigest == b.EnvDigest && a.DepDigest == b.DepDigest && reflect.DeepEqual(a.Req, b.Req)
}

func matchScope(scopeEntry, p string) bool {
	s := strings.TrimSuffix(scopeEntry, "/")
	if s == "." || s == "" {
		return true
	}
	return p == s || strings.HasPrefix(p, s+"/")
}

func pathMatchesCheck(chk core.Check, p string) bool {
	for _, s := range chk.Scope {
		if matchScope(s, p) {
			return true
		}
	}
	for _, in := range chk.Inputs {
		if in == p {
			return true
		}
	}
	if chk.Source != nil && *chk.Source == p {
		return true
	}
	return false
}

func expectedObjects(chk core.Check, snap *core.Snapshot) ([]string, string) {
	if chk.ProjectMetric {
		return []string{}, ""
	}
	goFormat := chk.Report != nil && *chk.Report == core.GoFormatReport
	matches := func(p string) bool {
		if goFormat && !strings.HasSuffix(p, ".go") {
			return false
		}
		return true
	}
	set := map[string]bool{}
	var unsafeReason string
	for _, s := range chk.Scope {
		for p := range snap.Files {
			if matchScope(s, p) && matches(p) {
				set[p] = true
			}
		}
		for p, reason := range snap.Unsafe {
			if matchScope(s, p) && matches(p) {
				unsafeReason = reason
			}
		}
	}
	// Unsafe inputs that affect this check also block it.
	for _, in := range chk.Inputs {
		if reason, ok := snap.Unsafe[in]; ok {
			unsafeReason = reason
		}
	}
	if chk.Source != nil {
		if reason, ok := snap.Unsafe[*chk.Source]; ok {
			unsafeReason = reason
		}
	}
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out, unsafeReason
}

func testObjects(expected []string) []string {
	out := []string{}
	for _, p := range expected {
		low := strings.ToLower(p)
		base := strings.ToLower(path.Base(p))
		if strings.Contains(low, "test") || strings.Contains(low, "spec") || strings.HasPrefix(base, "test_") || strings.HasSuffix(base, "_test.go") {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

func moduleForPath(cfg *core.Config, p string) string {
	best := ""
	bestLen := -1
	for _, m := range cfg.Modules {
		root := strings.TrimSuffix(filepath.ToSlash(m.Root), "/")
		ok := false
		if root == "." || root == "" {
			ok = true
		} else {
			ok = p == root || strings.HasPrefix(p, root+"/")
		}
		if ok && len(root) > bestLen {
			best = m.ID
			bestLen = len(root)
		}
	}
	return best
}

type impactResult struct {
	Impact          []core.Impact
	ImpactedModules map[string]bool
	ModuleVia       map[string][]string
	UnionPaths      []string
	CheckInputPaths map[string][]string // module -> paths? unused
}

func computeImpact(cfg *core.Config, changes []string, layers map[string][]string, includeLayers bool) impactResult {
	res := impactResult{ImpactedModules: map[string]bool{}, ModuleVia: map[string][]string{}}
	pathSet := map[string]bool{}
	for _, p := range changes {
		pathSet[p] = true
	}
	for p := range layers {
		pathSet[p] = true
	}
	union := make([]string, 0, len(pathSet))
	for p := range pathSet {
		union = append(union, p)
	}
	sort.Strings(union)
	res.UnionPaths = union
	// Build reverse dependency graph dep -> callers.
	dependents := map[string][]string{}
	unknownDeps := []string{}
	for _, m := range cfg.Modules {
		if m.DependsOn == nil {
			unknownDeps = append(unknownDeps, m.ID)
			continue
		}
		for _, d := range *m.DependsOn {
			dependents[d] = append(dependents[d], m.ID)
		}
	}
	sort.Strings(unknownDeps)
	for _, m := range cfg.Modules {
		sort.Strings(dependents[m.ID])
	}
	// Track per (module,path) entry to avoid duplicates.
	seenImpact := map[string]bool{}
	addImpact := func(mod, p, reason string, via []string) {
		key := mod + "\x00" + p
		if seenImpact[key] {
			return
		}
		seenImpact[key] = true
		imp := core.Impact{Module: mod, Path: p, Reason: reason, Via: append([]string(nil), via...)}
		if imp.Via == nil {
			imp.Via = []string{}
		}
		if includeLayers {
			ls := append([]string(nil), layers[p]...)
			if ls == nil {
				ls = []string{}
			}
			imp.Layers = ls
		}
		res.Impact = append(res.Impact, imp)
		res.ImpactedModules[mod] = true
	}
	for _, p := range union {
		direct := moduleForPath(cfg, p)
		if direct != "" {
			queue := []struct {
				mod string
				via []string
			}{{direct, []string{direct}}}
			visited := map[string]bool{direct: true}
			for len(queue) > 0 {
				cur := queue[0]
				queue = queue[1:]
				reason := "direct_change"
				if len(cur.via) > 1 {
					reason = "dependency_change"
				}
				addImpact(cur.mod, p, reason, cur.via)
				for _, caller := range dependents[cur.mod] {
					if !visited[caller] {
						visited[caller] = true
						queue = append(queue, struct {
							mod string
							via []string
						}{caller, append(append([]string(nil), cur.via...), caller)})
					}
				}
			}
			// Modules with unknown dependencies may depend on this changed module.
			for _, u := range unknownDeps {
				if !visited[u] {
					visited[u] = true
					via := []string{direct, u}
					if direct == u {
						via = []string{u}
					}
					addImpact(u, p, "unknown_dependencies", via)
					// Propagate from conservative inclusion too.
					queue2 := []string{u}
					for len(queue2) > 0 {
						q := queue2[0]
						queue2 = queue2[1:]
						for _, caller := range dependents[q] {
							if !visited[caller] {
								visited[caller] = true
								addImpact(caller, p, "unknown_dependencies", append(append([]string(nil), via...), caller))
								queue2 = append(queue2, caller)
							}
						}
					}
				}
			}
		}
	}
	sort.Slice(res.Impact, func(i, j int) bool {
		if res.Impact[i].Module != res.Impact[j].Module {
			return res.Impact[i].Module < res.Impact[j].Module
		}
		if res.Impact[i].Path != res.Impact[j].Path {
			return res.Impact[i].Path < res.Impact[j].Path
		}
		return res.Impact[i].Reason < res.Impact[j].Reason
	})
	return res
}

func moduleClosure(cfg *core.Config, startModule string) map[string]bool {
	mods := map[string]core.Module{}
	for _, m := range cfg.Modules {
		mods[m.ID] = m
	}
	out := map[string]bool{}
	queue := []string{startModule}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if out[id] {
			continue
		}
		out[id] = true
		m, ok := mods[id]
		if !ok {
			continue
		}
		if m.DependsOn == nil {
			// Unknown dependencies -> include all modules conservatively.
			for mid := range mods {
				if !out[mid] {
					queue = append(queue, mid)
				}
			}
			continue
		}
		for _, d := range *m.DependsOn {
			if !out[d] {
				queue = append(queue, d)
			}
		}
	}
	return out
}

func buildLogicalInput(root string, cfg *core.Config, snapshot *core.Snapshot, chk core.Check, rc resolvedCheck, expected, tests, scopeChanges []string, scope core.PlanScope, netChanges []string, autoDependency, worktreeScope string) (core.LogicalInput, []byte, string, *core.Error) {
	var in core.LogicalInput
	if rc.AuthCode != "" && !rc.HasTrusted {
		return in, nil, "", core.NewError(rc.AuthCode, "check is not authorized by trusted policy")
	}
	// Check inputs must exist in snapshot or be represented as deleted changes.
	fileSet := map[string]bool{}
	files := []core.InputFile{}
	addFile := func(p string, allowDeleted bool) *core.Error {
		if fileSet[p] {
			return nil
		}
		fileSet[p] = true
		if f, ok := snapshot.Files[p]; ok {
			mode := f.Mode
			dig := f.Digest
			files = append(files, core.InputFile{Path: p, Kind: "file", Mode: &mode, ContentDigest: &dig})
			return nil
		}
		if reason, ok := snapshot.Unsafe[p]; ok {
			return core.NewError(reason, "unsafe input path: "+p)
		}
		if allowDeleted && containsString(netChanges, p) {
			files = append(files, core.InputFile{Path: p, Kind: "deleted"})
			return nil
		}
		return core.NewError("missing_input", "declared input is missing: "+p)
	}
	for _, p := range expected {
		if e := addFile(p, false); e != nil {
			return in, nil, "", e
		}
	}
	for _, p := range chk.Inputs {
		if e := addFile(p, true); e != nil {
			return in, nil, "", e
		}
	}
	if chk.Source != nil && !strings.HasPrefix(*chk.Source, "xmochi-template:") {
		if e := addFile(*chk.Source, true); e != nil {
			return in, nil, "", e
		}
	}
	// Dependency closure: include files owned by module closure.
	closure := moduleClosure(cfg, chk.Module)
	for p := range snapshot.Files {
		owner := moduleForPath(cfg, p)
		if owner != "" && closure[owner] {
			if e := addFile(p, false); e != nil {
				return in, nil, "", e
			}
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })

	mode := ""
	if scope.Actual != nil {
		mode = *scope.Actual
	}
	var base *string
	if mode != "full" && scope.Base != nil {
		b := *scope.Base
		base = &b
	}
	changes := append([]string(nil), scopeChanges...)
	if changes == nil {
		changes = []string{}
	}
	sort.Strings(changes)
	// Dedup changes defensively.
	changes = dedupStrings(changes)
	objects := append([]string(nil), expected...)
	if objects == nil {
		objects = []string{}
	}
	if tests == nil {
		tests = []string{}
	}
	metrics := append([]core.MetricReq(nil), rc.Req.Metrics...)
	if metrics == nil {
		metrics = []core.MetricReq{}
	}
	atts := append([]core.AttachmentReq(nil), rc.Req.Attachments...)
	if atts == nil {
		atts = []core.AttachmentReq{}
	}
	exits := append([]int(nil), rc.Req.FindingExits...)
	if exits == nil {
		exits = []int{}
	}
	depDigest := rc.DepDigest
	if autoDependency != "" || worktreeScope != "" {
		vals := map[string]string{"xmochi.dependencies": rc.DepDigest}
		if autoDependency != "" {
			vals["xmochi.remoteAuto"] = autoDependency
		}
		if worktreeScope != "" {
			vals["xmochi.worktreeScope"] = worktreeScope
		}
		encoded, derr := core.EncodeNameValues(vals)
		if derr != nil {
			return in, nil, "", core.NewError("invalid_input", derr.Error())
		}
		depDigest = encoded
	}
	in = core.LogicalInput{
		Profile: rc.Profile, Project: cfg.Project, Module: chk.Module, Check: chk.ID,
		Analysis: chk.Analysis, Rule: chk.Rule, Version: chk.Version, RuleDigest: rc.RuleDigest,
		Argv: append([]string(nil), rc.Argv...), Tool: rc.Tool, Adapter: rc.Adapter,
		EnvironmentDigest: rc.EnvDigest, DependencyDigest: depDigest,
		Mode: mode, Base: base, Changes: changes, Objects: objects, Tests: tests,
		Files: files, Report: rc.Req.Report, Required: rc.Req.Required,
		TestsRequired: rc.Req.TestsRequired, Severity: rc.Req.Severity,
		FindingExits: exits, Attachments: atts, Metrics: metrics,
	}
	if err := core.ValidateInput(in); err != nil {
		return in, nil, "", core.NewError("invalid_input", err.Error())
	}
	raw, digest, err := core.EncodeDigest(in)
	if err != nil {
		return in, nil, "", core.NewError("invalid_input", err.Error())
	}
	return in, raw, digest, nil
}

func dedupStrings(xs []string) []string {
	if len(xs) == 0 {
		return []string{}
	}
	out := xs[:0]
	for _, x := range xs {
		if len(out) == 0 || out[len(out)-1] != x {
			out = append(out, x)
		}
	}
	return out
}

func containsString(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func matchRequirement(req, env string) bool {
	r := strings.ToLower(strings.TrimSpace(req))
	e := strings.ToLower(strings.TrimSpace(env))
	if r == "" || e == "" {
		return false
	}
	if e == r {
		return true
	}
	if strings.HasPrefix(e, r) {
		rest := e[len(r)]
		return rest == ' ' || rest == '.' || rest == '+' || rest == '-' || rest == '_'
	}
	return false
}

func validateReport(rep *core.Report, expected []string, req core.Requirements, chk core.Check, tool string) *core.Error {
	if rep == nil {
		return core.NewError("invalid_report", "missing report")
	}
	if !rep.Complete {
		return core.NewError("incomplete_report", "report is not complete")
	}
	if rep.Analysis != chk.Analysis || rep.Rule != chk.Rule || rep.Version != chk.Version {
		return core.NewError("report_mismatch", "report analysis/rule/version does not match check")
	}
	if rep.Tool != tool {
		return core.NewError("report_mismatch", "report tool identity does not match trusted tool")
	}
	covered := map[string]bool{}
	for _, c := range rep.Covered {
		covered[c] = true
	}
	for _, e := range expected {
		if !covered[e] {
			return core.NewError("scope_incomplete", "report does not cover expected object: "+e)
		}
	}
	if req.TestsRequired {
		if rep.Tests == nil {
			return core.NewError("tests_missing", "report has no executed test counts")
		}
		if rep.Tests.Executed <= 0 || rep.Tests.Skipped >= rep.Tests.Executed {
			return core.NewError("zero_tests", "tests are required but zero effective tests executed")
		}
	}
	for _, need := range chk.Requires {
		ok := false
		for _, env := range rep.Environment {
			if matchRequirement(need, env) {
				ok = true
				break
			}
		}
		if !ok {
			return core.NewError("missing_tool", "required environment not evidenced: "+need)
		}
	}
	return nil
}

func validateChildExit(childExit int, rep *core.Report, req core.Requirements) *core.Error {
	if childExit == 0 {
		return nil
	}
	allowed := false
	for _, e := range req.FindingExits {
		if e == childExit {
			allowed = true
			break
		}
	}
	if !allowed {
		return core.NewError("unexpected_exit", "nonzero child exit is not an allowed finding exit")
	}
	if rep == nil || len(rep.Findings) == 0 {
		return core.NewError("exit_report_mismatch", "nonzero finding exit without matching findings")
	}
	return nil
}

// metricThresholdComparable reports whether a reported metric has a trusted
// value in the same unit as the required metric, so a numeric threshold
// comparison is meaningful. Unit mismatches are diagnosed separately and must
// not also be reported as threshold failures.
func metricThresholdComparable(req core.MetricReq, actual core.ReportMetric, hasActual bool) bool {
	return hasActual && actual.Value != nil && actual.Unit == req.Unit
}

// metricThresholdViolated evaluates a declared metric threshold against a
// comparable value. matched is false when the requirement has no threshold or
// its limit cannot be parsed.
func metricThresholdViolated(req core.MetricReq, value float64) (matched bool, violated bool) {
	if req.Op == nil || req.Limit == nil {
		return false, false
	}
	lim, err := strconv.ParseFloat(*req.Limit, 64)
	if err != nil {
		return false, false
	}
	switch *req.Op {
	case "gte":
		return true, value < lim
	case "lte":
		return true, value > lim
	}
	return false, false
}

// finalizeEvidence classifies findings, validates metrics and thresholds and
// computes item state/counts/reasons from a validated complete report.
type finalized struct {
	State             string
	Blocking          bool
	ViolationReasons  []string
	IncompleteReason  string
	Reason            string
	Counts            core.Counts
	Issues            []core.Issue
	Metrics           []core.MetricOut
	Next              string
	PartitionUsed     bool
	UncertainBlocking bool
}

func finalizeEvidence(rep *core.Report, req core.Requirements, chk core.Check, identityVersion string, baseline *core.Baseline, baselineErr string, baselineLoaded bool) finalized {
	out := finalized{Issues: []core.Issue{}, Metrics: []core.MetricOut{}}
	if baselineErr != "" {
		out.IncompleteReason = baselineErr
		out.Next = "修复或重新取得受信正式基线后复检"
	}
	// Baseline partition resolution.
	entries := []core.BaselineEntry{}
	var baselineIV string
	baselineIncomparable := false
	if baselineLoaded && baseline != nil {
		found := false
		for _, part := range baseline.Checks {
			if part.ID != chk.ID {
				continue
			}
			found = true
			if part.Rule != chk.Rule || part.Version != chk.Version || part.Module != chk.Module {
				baselineIncomparable = true
				continue
			}
			if part.IdentityVersion != identityVersion {
				baselineIncomparable = true
				continue
			}
			baselineIV = part.IdentityVersion
			entries = append(entries, part.Entries...)
		}
		if found && baselineIncomparable && len(entries) == 0 {
			if out.IncompleteReason == "" {
				out.IncompleteReason = "baseline_incomparable"
				out.Next = "旧规则分区不可比，需独立审核新版本并保留旧记录"
			}
		}
	}
	_ = baselineIV
	// Prepare findings with identity version defaulted from trusted profile.
	findings := make([]core.Finding, len(rep.Findings))
	copy(findings, rep.Findings)
	for i := range findings {
		if findings[i].IdentityVersion == "" {
			findings[i].IdentityVersion = identityVersion
		}
	}
	if out.IncompleteReason == "baseline_incomparable" && len(findings) > 0 {
		// Still show current hits as uncertain rather than silently dropping them.
		for _, f := range findings {
			out.Issues = append(out.Issues, core.Issue{Class: "uncertain", Severity: f.Severity, Path: f.Path, Line: f.Line, Column: f.Column, Object: f.Object, Basis: f.Basis, Fix: f.Fix})
			out.Counts.Uncertain++
		}
		out.UncertainBlocking = req.Required
	} else {
		cr := core.ClassifyFindings(findings, entries, identityVersion, req.Required)
		out.Counts = cr.Counts
		out.Issues = cr.Issues
		out.UncertainBlocking = cr.UncertainBlocking
		if cr.UncertainBlocking {
			if out.IncompleteReason == "" {
				out.IncompleteReason = "identity_uncertain"
				out.Next = "补充可信分支身份证据后复检"
			}
		}
		if cr.NewBlocking {
			out.Blocking = true
			out.ViolationReasons = append(out.ViolationReasons, "new_error")
			if out.Reason == "" {
				out.Reason = "new_error"
			}
		}
	}
	if rep.Tests != nil && rep.Tests.Failed > 0 {
		out.Blocking = true
		out.ViolationReasons = append(out.ViolationReasons, "test_failed")
		if out.Reason == "" {
			out.Reason = "test_failed"
		}
	}
	// Metrics.
	actualMetrics := map[string]core.ReportMetric{}
	for _, m := range rep.Metrics {
		actualMetrics[m.Name] = m
	}
	declared := map[string]bool{}
	allNames := map[string]bool{}
	for _, m := range req.Metrics {
		declared[m.Name] = true
		allNames[m.Name] = true
	}
	for _, m := range rep.Metrics {
		allNames[m.Name] = true
	}
	names := make([]string, 0, len(allNames))
	for n := range allNames {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		var reqM *core.MetricReq
		for i := range req.Metrics {
			if req.Metrics[i].Name == name {
				reqM = &req.Metrics[i]
				break
			}
		}
		act, hasAct := actualMetrics[name]
		mo := core.MetricOut{Name: name}
		if reqM != nil {
			mo.Unit = reqM.Unit
		} else if hasAct {
			mo.Unit = act.Unit
		}
		if hasAct && act.Value != nil && !math.IsInf(*act.Value, 0) && !math.IsNaN(*act.Value) {
			v := *act.Value
			mo.Value = &v
			if act.Source != nil {
				s := *act.Source
				mo.Source = &s
			}
		} else {
			reason := "not_produced"
			mo.Reason = &reason
		}
		if hasAct && reqM != nil && act.Unit != reqM.Unit {
			if out.IncompleteReason == "" {
				out.IncompleteReason = "metric_unit_mismatch"
			}
		}
		if reqM != nil {
			if reqM.Op != nil && reqM.Limit != nil {
				if mo.Value == nil {
					if out.IncompleteReason == "" {
						out.IncompleteReason = "metric_missing"
						out.Next = "取得指标 " + name + " 的真实原件后复查"
					}
				} else if _, err := strconv.ParseFloat(*reqM.Limit, 64); err != nil {
					if out.IncompleteReason == "" {
						out.IncompleteReason = "metric_invalid_limit"
					}
				} else if metricThresholdComparable(*reqM, act, hasAct) {
					if matched, violated := metricThresholdViolated(*reqM, *mo.Value); matched && violated {
						out.Blocking = true
						out.ViolationReasons = append(out.ViolationReasons, "threshold_failed")
						if out.Reason == "" {
							out.Reason = "threshold_failed"
						}
					}
				}
			} else if reqM.Required && mo.Value == nil {
				if out.IncompleteReason == "" {
					out.IncompleteReason = "metric_missing"
					out.Next = "取得指标 " + name + " 的真实原件后复查"
				}
			}
		}
		out.Metrics = append(out.Metrics, mo)
	}
	// State priority: incomplete > findings > clean.
	if out.IncompleteReason != "" {
		out.State = "incomplete"
		out.Reason = out.IncompleteReason
	} else if len(rep.Findings) > 0 || out.Blocking {
		out.State = "findings"
	} else {
		out.State = "clean"
	}
	return out
}
