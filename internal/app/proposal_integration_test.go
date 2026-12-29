package app_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/adapter"
	"github.com/Lixiuxiu559/xMochi/internal/app"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

// Git integration tests import synthetic fixture commit objects via
// pack-objects/index-pack into an isolated temporary repository. No branch,
// tag or ref is created in the fixture and HEAD stays unborn.

type propCheckSpec struct {
	ID             string
	Source         string
	Inputs         []string
	Metrics        []any
	TimeoutSeconds int
}

type proposalFixture struct {
	t              *testing.T
	candidate      string
	root           string
	state          string
	cache          string
	tool           string
	logPath        string
	commitA        string
	cfgPath        string
	trustPath      string
	regPath        string
	env            *adapter.Env
	a              *app.App
	baselinePath   string
	clock          time.Time
	extraArgs      []string
	historyCommits []string
	barrierDir     string
}

func newProposalFixture(t *testing.T) *proposalFixture {
	t.Helper()
	candidate, commits := syntheticCommitObjects(t)
	pf := &proposalFixture{t: t, candidate: candidate}
	pf.commitA = pickCommitWithTree(t, candidate, commits, "README.md", "internal/core/error.go", "internal/core/classify_test.go")
	base := canon(t, t.TempDir())
	pf.root = filepath.Join(base, "repo")
	pf.state = filepath.Join(base, "state")
	pf.cache = filepath.Join(base, "cache")
	if err := os.MkdirAll(pf.root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(pf.state, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(pf.cache, 0o700); err != nil {
		t.Fatal(err)
	}
	pf.root = canon(t, pf.root)
	r3GitOK(t, pf.root, nil, "init", "-q", "--template=")
	importExistingCommits(t, candidate, pf.root, []string{pf.commitA})
	extractCommitTree(t, candidate, pf.commitA, pf.root)
	// Assert the isolated fixture has no branches or commit refs.
	if out := strings.TrimSpace(string(r3GitOK(t, pf.root, nil, "for-each-ref"))); out != "" {
		t.Fatalf("fixture refs must stay empty, got: %s", out)
	}
	if _, err := r3Git(t, pf.root, nil, "rev-parse", "--verify", "HEAD"); err == nil {
		t.Fatal("fixture HEAD must remain unborn")
	}
	pf.historyCommits = []string{pf.commitA}
	pf.logPath = filepath.Join(base, "executions.log")
	pf.barrierDir = filepath.Join(base, "barrier")
	pf.tool = buildProposalMarkerTool(t, pf.logPath, pf.barrierDir)
	pf.cfgPath = filepath.Join(pf.root, ".xmochi", "project.json")
	pf.trustPath = filepath.Join(pf.state, "trust.json")
	pf.regPath = filepath.Join(pf.state, "registry", "demo", "approved-local-runner.json")
	pf.clock = time.Now()
	pf.env = &adapter.Env{Cwd: pf.root, StateDir: pf.state, CacheDir: pf.cache, Clock: func() time.Time { return pf.clock }}
	pf.a = app.New(pf.env)
	t.Cleanup(func() {
		for _, dir := range []string{pf.state, pf.cache} {
			_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
				if err != nil {
					return nil
				}
				if info.IsDir() {
					_ = os.Chmod(p, 0o700)
				} else {
					_ = os.Chmod(p, 0o600)
				}
				return nil
			})
		}
	})
	return pf
}

func (pf *proposalFixture) argv() []string {
	args := []string{pf.tool, "--json"}
	args = append(args, pf.extraArgs...)
	return args
}

func (pf *proposalFixture) writePolicy(specs []propCheckSpec, baselinePath string) {
	pf.t.Helper()
	argv := pf.argv()
	toolBytes, terr := os.ReadFile(pf.tool)
	if terr != nil {
		pf.t.Fatalf("read proposal tool for execution digest: %v", terr)
	}
	pf.writePolicyArgs(specs, baselinePath, argv, map[string]string{pf.tool: core.DigestBytes(toolBytes)})
}

func (pf *proposalFixture) writePolicyArgs(specs []propCheckSpec, baselinePath string, argv []string, executionFiles map[string]string) {
	pf.t.Helper()
	var checksCfg []any
	var checksTrust = map[string]any{}
	var ids []any
	for _, sp := range specs {
		src := sp.Source
		if src == "" {
			src = "README.md"
		}
		ruleBytes, err := os.ReadFile(filepath.Join(pf.root, filepath.FromSlash(src)))
		if err != nil {
			pf.t.Fatalf("read rule source %s: %v", src, err)
		}
		ruleDigest := core.DigestBytes(ruleBytes)
		timeoutSeconds := sp.TimeoutSeconds
		if timeoutSeconds <= 0 {
			timeoutSeconds = 10
		}
		chk := map[string]any{
			"id": sp.ID, "module": "root", "analysis": "Java", "rule": "paid-only", "version": "1",
			"source": src, "required": true, "scope": []string{"internal/core"},
			"requires": []string{"Go 1.26"}, "argv": argv, "report": "json-v1",
			"tests": false, "findingExits": []int{1}, "severity": "error", "timeoutSeconds": timeoutSeconds,
		}
		if len(sp.Inputs) > 0 {
			chk["inputs"] = sp.Inputs
		}
		if len(sp.Metrics) > 0 {
			chk["metrics"] = sp.Metrics
		}
		checksCfg = append(checksCfg, chk)
		tc := map[string]any{
			"argv": argv, "tool": "refund-check@1", "adapter": "json@1", "ruleDigest": ruleDigest,
			"environment": map[string]string{"Go": "1.26.6"}, "dependencies": map[string]string{},
		}
		if executionFiles != nil {
			tc["executionFiles"] = normalizeExecManifest(executionFiles)
		}
		checksTrust[sp.ID] = tc
		ids = append(ids, sp.ID)
	}
	cfg := map[string]any{
		"schema": 1, "project": "demo", "target": "refs/heads/main",
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
		"checks":  checksCfg,
	}
	cb, _ := json.MarshalIndent(cfg, "", "  ")
	writeFile(pf.t, pf.cfgPath, string(cb)+"\n", 0o644)
	proj := map[string]any{
		"root": pf.root, "producer": "approved-local-runner", "profile": "demo-refund-v1", "identityVersion": "1",
		"checks": checksTrust,
	}
	if pf.historyCommits != nil {
		proj["historyCommits"] = pf.historyCommits
	}
	if baselinePath != "" {
		pf.baselinePath = baselinePath
		proj["baselinePath"] = baselinePath
	}
	trust := map[string]any{"schema": 1, "projects": map[string]any{"demo": proj}}
	tb, _ := json.MarshalIndent(trust, "", "  ")
	writeFile(pf.t, pf.trustPath, string(tb)+"\n", 0o600)
	reg := map[string]any{
		"schema": 1, "project": "demo", "producer": "approved-local-runner", "generation": 1,
		"enabled": true, "checks": ids, "profile": "demo-refund-v1", "maxAgeSeconds": 3600, "revokedRuns": []string{},
	}
	rb, _ := json.Marshal(reg)
	writeFile(pf.t, pf.regPath, string(rb)+"\n", 0o600)
}
func (pf *proposalFixture) writeBaseline(identityVersion string) string {
	return pf.writeBaselineFile("baseline.json", 7, identityVersion)
}

func (pf *proposalFixture) writeBaselineFile(name string, revision int, identityVersion string) string {
	pf.t.Helper()
	dir := filepath.Join(filepath.Dir(pf.root), "formal")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		pf.t.Fatal(err)
	}
	raw := map[string]any{
		"schema": 1, "project": "demo", "revision": revision,
		"checks": []any{map[string]any{
			"id": "refund", "module": "root", "analysis": "Java", "rule": "paid-only", "version": "1",
			"identityVersion": identityVersion, "scope": []string{"internal/core"}, "entries": []any{},
		}},
	}
	bb, _ := json.MarshalIndent(raw, "", "  ")
	path := filepath.Join(dir, name)
	writeFile(pf.t, path, string(bb)+"\n", 0o600)
	return path
}

func (pf *proposalFixture) logLines() int {
	b, err := os.ReadFile(pf.logPath)
	if err != nil || len(strings.TrimSpace(string(b))) == 0 {
		return 0
	}
	return strings.Count(strings.TrimSpace(string(b)), "\n") + 1
}

func countMarkerOccurrences(t *testing.T, root, dir, ext, marker string) int {
	t.Helper()
	n := 0
	base := filepath.Join(root, filepath.FromSlash(dir))
	err := filepath.Walk(base, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !strings.HasSuffix(p, ext) {
			return nil
		}
		data, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		for _, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, marker) {
				n++
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func countMarkerFiles(t *testing.T, root, dir, ext, marker string) int {
	t.Helper()
	n := 0
	base := filepath.Join(root, filepath.FromSlash(dir))
	err := filepath.Walk(base, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !strings.HasSuffix(p, ext) {
			return nil
		}
		data, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		for _, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, marker) {
				n++
				break
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func countProposalFiles(state string) int {
	n := 0
	_ = filepath.Walk(filepath.Join(state, "proposals"), func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.HasSuffix(p, ".json") {
			n++
		}
		return nil
	})
	return n
}

func marshaled(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestProposalRealHistoryDiffIdempotentAndCheckUnaffected(t *testing.T) {
	pf := newProposalFixture(t)
	histOccurrences := countMarkerOccurrences(t, pf.root, "internal/core", ".go", "package")
	histIdentityFiles := countMarkerFiles(t, pf.root, "internal/core", ".go", "package")
	baselinePath := pf.writeBaseline("1")
	pf.writePolicy([]propCheckSpec{{ID: "refund"}}, baselinePath)
	baselineBefore := mustReadFile(t, baselinePath)
	baselineDigest := core.DigestBytes(baselineBefore)

	// Make the current workspace differ from the pinned historical object.
	errPath := filepath.Join(pf.root, "internal", "core", "error.go")
	origErr := mustReadFile(t, errPath)
	writeFile(t, errPath, string(origErr)+"\npackage workspace-only-marker\n", 0o644)
	writeFile(t, filepath.Join(pf.root, "notes.txt"), "workspace only\n", 0o644)

	beforeCheck := pf.a.RunCheck(app.CheckRequest{Mode: "full"})
	if beforeCheck.Exit != 1 || beforeCheck.Status != "violation" {
		t.Fatalf("pre-propose check unexpected: %+v", beforeCheck)
	}
	if beforeCheck.Baseline == nil || beforeCheck.Items[0].Counts.New == 0 {
		t.Fatalf("pre-propose check should load baseline revision and report new findings: %+v", beforeCheck)
	}
	if got := pf.logLines(); got != 1 {
		t.Fatalf("pre-propose check should execute tool once, got %d", got)
	}

	out1 := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if out1.Exit != 0 || out1.Status != "complete" || len(out1.Reasons) != 0 {
		t.Fatalf("propose failed: %+v", out1)
	}
	if out1.Project == nil || *out1.Project != "demo" || out1.Proposal == nil {
		t.Fatalf("propose payload wrong: %+v", out1)
	}
	p := out1.Proposal
	if p.History != pf.commitA || p.HistoryArg != pf.commitA {
		t.Fatalf("history not pinned to commit object: %+v", p)
	}
	if out1.Parent == nil || *out1.Parent != 7 || out1.ParentDigest == nil || *out1.ParentDigest != baselineDigest {
		t.Fatalf("parent baseline link wrong: %+v", out1)
	}
	if p.Parent == nil || *p.Parent != 7 || p.ParentDigest == nil || *p.ParentDigest != baselineDigest || p.OldPartitionDigest == nil {
		t.Fatalf("proposal parent/old partition digest wrong: %+v", p)
	}
	if len(p.NewPartitionDigest) != 64 || len(p.EntriesDigest) != 64 || len(p.ChangesDigest) != 64 || len(p.ReceiptDigest) != 64 {
		t.Fatalf("candidate digests missing: %+v", p)
	}
	sumCounts := 0
	sawAggregated := false
	for _, e := range p.Entries {
		sumCounts += e.Count
		if e.ControlPath == nil || e.IdentityVersion != "1" || e.Object != "Marker" || e.Expression != "package" ||
			e.Count < 1 || len(e.Locations) != e.Count || e.Line == nil || e.Column == nil ||
			e.Locations[0].Line == nil || *e.Locations[0].Line != *e.Line || e.Locations[0].Column == nil || *e.Locations[0].Column != *e.Column {
			t.Fatalf("historical entry wrong: %+v", e)
		}
		if e.Path == "internal/core/types.go" && e.Count == 2 && len(e.Locations) == 2 {
			sawAggregated = true
			if *e.Locations[0].Line > *e.Locations[1].Line {
				t.Fatalf("locations not sorted: %+v", e.Locations)
			}
		}
		if e.Path == "internal/core/error.go" && e.Line != nil && *e.Line > 20 {
			t.Fatalf("workspace-only finding leaked into historical candidate: %+v", e)
		}
	}
	if p.EntryCount != len(p.Entries) || len(p.Entries) != histIdentityFiles || sumCounts != histOccurrences || !sawAggregated {
		t.Fatalf("candidate aggregation wrong: entries=%d entryCount=%d wantIdentities=%d sumCounts=%d wantOccurrences=%d aggregated=%v", len(p.Entries), p.EntryCount, histIdentityFiles, sumCounts, histOccurrences, sawAggregated)
	}
	if p.Receipt == "" || !strings.Contains(p.Receipt, "/refund") || p.Input == "" || p.ReportDigest == "" {
		t.Fatalf("historical receipt reference missing: %+v", p)
	}
	// Workspace diff must faithfully include modified historical file and added config/notes.
	changeByPath := map[string]core.ProposalChange{}
	for _, c := range out1.Changes {
		changeByPath[c.Path] = c
	}
	mod, ok := changeByPath["internal/core/error.go"]
	if !ok || mod.Change != "modified" || mod.History == nil || mod.Workspace == nil || mod.History.Digest == nil || mod.Workspace.Digest == nil || *mod.History.Digest == *mod.Workspace.Digest {
		t.Fatalf("modified historical file diff wrong: %+v", mod)
	}
	for _, added := range []string{".xmochi/project.json", "notes.txt"} {
		c, ok := changeByPath[added]
		if !ok || c.Change != "added" || c.History != nil || c.Workspace == nil {
			t.Fatalf("added workspace path diff wrong for %s: %+v", added, c)
		}
	}
	if got := pf.logLines(); got != 2 {
		t.Fatalf("propose should execute trusted tool once on historical snapshot, total log=%d", got)
	}
	if pf.ProposalFileCount() != 1 {
		t.Fatalf("expected one persisted candidate file, got %d", pf.ProposalFileCount())
	}
	candPath := filepath.Join(pf.state, "proposals", "demo", p.ID+".json")
	candBytes := mustReadFile(t, candPath)
	if !bytes.Contains(candBytes, []byte(`"id": "`+p.ID+`"`)) {
		t.Fatalf("candidate file does not contain proposal id: %s", candBytes)
	}
	var doc struct {
		Proposal core.BaselineProposal `json:"proposal"`
		Parent   *int                  `json:"parent"`
		Changes  []core.ProposalChange `json:"changes"`
	}
	if err := json.Unmarshal(candBytes, &doc); err != nil {
		t.Fatalf("candidate file JSON invalid: %v", err)
	}
	if doc.Proposal.ID != p.ID || core.ComputeProposalDigest(&doc.Proposal) != p.ID || len(doc.Changes) != len(out1.Changes) {
		t.Fatalf("candidate file digest/content mismatch: %+v", doc.Proposal)
	}
	if got := core.DigestBytes(mustReadFile(t, baselinePath)); got != baselineDigest {
		t.Fatalf("formal baseline changed during propose: %s != %s", got, baselineDigest)
	}

	// Repeated generation is idempotent and reuses equivalent historical receipt.
	out2 := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if out2.Exit != 0 || out2.Status != "complete" || out2.Proposal == nil {
		t.Fatalf("second propose failed: %+v", out2)
	}
	if marshaled(t, out1.Proposal) != marshaled(t, out2.Proposal) {
		t.Fatalf("repeated proposal differs:\n%s\n%s", marshaled(t, out1.Proposal), marshaled(t, out2.Proposal))
	}
	if marshaled(t, out1.Changes) != marshaled(t, out2.Changes) {
		t.Fatalf("repeated changes differ")
	}
	if got := pf.logLines(); got != 2 {
		t.Fatalf("repeated propose must reuse historical receipt, log=%d", got)
	}
	if got := core.DigestBytes(mustReadFile(t, candPath)); got != core.DigestBytes(candBytes) {
		t.Fatalf("candidate file changed on repeat")
	}
	if pf.ProposalFileCount() != 1 {
		t.Fatalf("repeat created extra candidate files: %d", pf.ProposalFileCount())
	}
	if !bytes.Equal(baselineBefore, mustReadFile(t, baselinePath)) {
		t.Fatal("formal baseline bytes changed after repeat")
	}

	// Ordinary check is unaffected by candidate existence/state.
	afterCheck := pf.a.RunCheck(app.CheckRequest{Mode: "full"})
	if afterCheck.Exit != beforeCheck.Exit || afterCheck.Status != beforeCheck.Status ||
		len(afterCheck.Items) != len(beforeCheck.Items) || (afterCheck.Scope != nil && len(afterCheck.Scope.Changes) != 0) ||
		afterCheck.Items[0].Counts != beforeCheck.Items[0].Counts ||
		afterCheck.Items[0].State != beforeCheck.Items[0].State ||
		afterCheck.Baseline != 7 {
		t.Fatalf("ordinary check affected by proposal:\nbefore=%+v\nafter=%+v", beforeCheck, afterCheck)
	}
	if got := pf.logLines(); got != 2 {
		t.Fatalf("post-propose check should reuse its own receipt and not execute history input, log=%d", got)
	}
	if !bytes.Equal(baselineBefore, mustReadFile(t, baselinePath)) {
		t.Fatal("formal baseline bytes changed by check/propose")
	}
}

func (pf *proposalFixture) ProposalFileCount() int {
	return countProposalFiles(pf.state)
}

func TestProposalRejectsBadHistoryMissingEvidenceAndTrustRevocation(t *testing.T) {
	pf := newProposalFixture(t)
	pf.writePolicy([]propCheckSpec{{ID: "refund"}}, "")
	zeroLog := func(stage string) {
		t.Helper()
		if got := pf.logLines(); got != 0 {
			t.Fatalf("%s: untrusted/invalid path must not execute tool (log=%d)", stage, got)
		}
	}

	// Wrong history: nonexistent object, non-commit tree object, unknown check.
	bad := pf.a.RunProposal(app.ProposalRequest{History: "0000000000000000000000000000000000000000", CheckID: "refund"})
	if bad.Exit != 2 || bad.Status != "incomplete" || bad.Proposal != nil || len(bad.Reasons) == 0 || bad.Reasons[0] != "invalid_history" {
		t.Fatalf("nonexistent history not rejected: %+v", bad)
	}
	treeOID := strings.TrimSpace(string(r3GitOK(t, pf.root, nil, "rev-parse", pf.commitA+"^{tree}")))
	treeOut := pf.a.RunProposal(app.ProposalRequest{History: treeOID, CheckID: "refund"})
	if treeOut.Exit != 2 || treeOut.Reasons[0] != "invalid_history" {
		t.Fatalf("tree history not rejected: %+v", treeOut)
	}
	unknown := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "nope"})
	if unknown.Exit != 2 || unknown.Reasons[0] != "unknown_check" {
		t.Fatalf("unknown check not rejected: %+v", unknown)
	}
	zeroLog("bad history/unknown check")
	if pf.ProposalFileCount() != 0 {
		t.Fatal("failed proposals must not persist candidate files")
	}

	// Missing required historical evidence: source rule and declared input only
	// exist in current workspace, absent in historical commit object.
	writeFile(t, filepath.Join(pf.root, "current-only-rule.md"), "# new rule\n", 0o644)
	pf.writePolicy([]propCheckSpec{{ID: "missing", Source: "current-only-rule.md"}}, "")
	miss := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "missing"})
	if miss.Exit != 2 || miss.Proposal != nil || miss.Reasons[0] != "missing_input" {
		t.Fatalf("missing historical rule source not rejected as missing_input: %+v", miss)
	}
	if len(miss.Problems) != 1 || miss.Problems[0].Code != "missing_input" ||
		miss.Problems[0].Module == nil || *miss.Problems[0].Module != "root" ||
		miss.Problems[0].Check == nil || *miss.Problems[0].Check != "missing" ||
		miss.Problems[0].Path == nil || *miss.Problems[0].Path != "current-only-rule.md" ||
		miss.Problems[0].Next == "" {
		t.Fatalf("missing source problem detail wrong: %+v", miss.Problems)
	}
	writeFile(t, filepath.Join(pf.root, "current-only-input.txt"), "only current\n", 0o644)
	pf.writePolicy([]propCheckSpec{{ID: "missing-input", Inputs: []string{"current-only-input.txt"}}}, "")
	miss2 := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "missing-input"})
	if miss2.Exit != 2 || miss2.Proposal != nil || miss2.Reasons[0] != "missing_input" {
		t.Fatalf("missing historical declared input not rejected as missing_input: %+v", miss2)
	}
	if len(miss2.Problems) != 1 || miss2.Problems[0].Code != "missing_input" ||
		miss2.Problems[0].Module == nil || *miss2.Problems[0].Module != "root" ||
		miss2.Problems[0].Check == nil || *miss2.Problems[0].Check != "missing-input" ||
		miss2.Problems[0].Path == nil || *miss2.Problems[0].Path != "current-only-input.txt" ||
		miss2.Problems[0].Next == "" {
		t.Fatalf("missing input problem detail wrong: %+v", miss2.Problems)
	}
	missJSON := marshaled(t, miss2)
	for _, forbidden := range []string{pf.root, pf.state, pf.tool, "candy-secret-value"} {
		if strings.Contains(missJSON, forbidden) {
			t.Fatalf("failure output leaked sensitive/absolute value %q: %s", forbidden, missJSON)
		}
	}
	zeroLog("missing evidence")
	if pf.ProposalFileCount() != 0 {
		t.Fatal("missing-evidence failures must not persist candidate files")
	}

	// Trust revocation/removal blocks before any execution.
	pf.writePolicy([]propCheckSpec{{ID: "refund"}}, "")
	trustBackup := mustReadFile(t, pf.trustPath)
	_ = os.Remove(pf.trustPath)
	revoked := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if revoked.Exit != 2 || revoked.Proposal != nil || revoked.Reasons[0] != "untrusted_command" {
		t.Fatalf("removed trust not rejected: %+v", revoked)
	}
	zeroLog("trust removed")
	writeFile(t, pf.trustPath, string(trustBackup), 0o600)

	// Disabled producer registration is also an authorization failure.
	reg := readJSONMap(t, pf.regPath)
	reg["enabled"] = false
	rb, _ := json.Marshal(reg)
	writeFile(t, pf.regPath, string(rb)+"\n", 0o600)
	disabled := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if disabled.Exit != 2 || disabled.Proposal != nil || disabled.Reasons[0] != "untrusted_command" {
		t.Fatalf("disabled registration not rejected: %+v", disabled)
	}
	zeroLog("registration disabled")
	pf.writePolicy([]propCheckSpec{{ID: "refund"}}, "")

	// Historical rule definition must match the current trusted definition.
	readmePath := filepath.Join(pf.root, "README.md")
	origReadme := mustReadFile(t, readmePath)
	writeFile(t, readmePath, string(origReadme)+"\n# current change\n", 0o644)
	pf.writePolicy([]propCheckSpec{{ID: "refund"}}, "")
	mismatch := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if mismatch.Exit != 2 || mismatch.Proposal != nil || mismatch.Reasons[0] != "untrusted_command" {
		t.Fatalf("mismatched historical rule definition not rejected: %+v", mismatch)
	}
	zeroLog("historical rule mismatch")
	writeFile(t, readmePath, string(origReadme), 0o644)

	// Config command drift is not trusted and must not launch the command.
	pf.writePolicy([]propCheckSpec{{ID: "refund"}}, "")
	cfg := readJSONMap(t, pf.cfgPath)
	checks := cfg["checks"].([]any)
	chk := checks[0].(map[string]any)
	chk["argv"] = append(chk["argv"].([]any), "--unexpected") // argv shell types actually []any after JSON decode
	// Rebuild argv preserving string elements.
	argvRaw, _ := json.Marshal(chk["argv"])
	var argv []string
	_ = json.Unmarshal(argvRaw, &argv)
	chk["argv"] = argv
	cb, _ := json.MarshalIndent(cfg, "", "  ")
	writeFile(t, pf.cfgPath, string(cb)+"\n", 0o644)
	drift := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if drift.Exit != 2 || drift.Proposal != nil || drift.Reasons[0] != "untrusted_command" {
		t.Fatalf("untrusted config command not rejected: %+v", drift)
	}
	zeroLog("config argv drift")

	// Baseline partition with same version but incompatible identityVersion is
	// not silently treated as comparable.
	pf.writePolicy([]propCheckSpec{{ID: "refund"}}, "")
	baselinePath := pf.writeBaseline("2")
	pf.writePolicy([]propCheckSpec{{ID: "refund"}}, baselinePath)
	baselineBefore := mustReadFile(t, baselinePath)
	incomp := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if incomp.Exit != 2 || incomp.Proposal != nil || incomp.Reasons[0] != "baseline_incomparable" {
		t.Fatalf("incomparable baseline not rejected: %+v", incomp)
	}
	zeroLog("baseline incomparable")
	if !bytes.Equal(baselineBefore, mustReadFile(t, baselinePath)) {
		t.Fatal("baseline must remain read-only on failure")
	}
	if pf.ProposalFileCount() != 0 {
		t.Fatal("failure cases must not leave candidate files")
	}

	// Successful proposal followed by revocation: existing candidate is not
	// returned as a trusted proposal and no second execution occurs.
	pf.writePolicy([]propCheckSpec{{ID: "refund"}}, "")
	ok := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if ok.Exit != 0 || ok.Proposal == nil {
		t.Fatalf("control proposal failed: %+v", ok)
	}
	executed := pf.logLines()
	if executed != 1 || pf.ProposalFileCount() != 1 {
		t.Fatalf("control proposal counts wrong log=%d files=%d", executed, pf.ProposalFileCount())
	}
	reg = readJSONMap(t, pf.regPath)
	reg["enabled"] = false
	rb, _ = json.Marshal(reg)
	writeFile(t, pf.regPath, string(rb)+"\n", 0o600)
	afterRevoke := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if afterRevoke.Exit != 2 || afterRevoke.Status != "incomplete" || afterRevoke.Proposal != nil || afterRevoke.Reasons[0] != "untrusted_command" {
		t.Fatalf("proposal after registration revoke must fail traceably: %+v", afterRevoke)
	}
	if pf.logLines() != executed {
		t.Fatal("revoked propose must not execute tool")
	}
	if pf.ProposalFileCount() != 1 {
		t.Fatal("revoked propose must not create additional candidate files")
	}
}

func (pf *proposalFixture) candidateFiles() []string {
	pf.t.Helper()
	dir := filepath.Join(pf.state, "proposals", "demo")
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		pf.t.Fatal(err)
	}
	var out []string
	for _, ent := range entries {
		if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".json") {
			out = append(out, filepath.Join(dir, ent.Name()))
		}
	}
	sort.Strings(out)
	return out
}

func sealedReceiptDirs(state string) []string {
	var out []string
	_ = filepath.Walk(filepath.Join(state, "sealed"), func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && info.Name() == "receipt.json" {
			out = append(out, filepath.Dir(p))
		}
		return nil
	})
	sort.Strings(out)
	return out
}

func TestProposalEvidenceRenewalPreservesOldCandidates(t *testing.T) {
	pf := newProposalFixture(t)
	pf.writePolicy([]propCheckSpec{{ID: "refund"}}, "")
	first := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if first.Exit != 0 || first.Proposal == nil {
		t.Fatalf("first proposal failed: %+v", first)
	}
	logicalID := first.Proposal.ID
	primary := filepath.Join(pf.state, "proposals", "demo", logicalID+".json")
	primaryBytes := mustReadFile(t, primary)
	firstReceipt := first.Proposal.Receipt
	firstReceiptDigest := first.Proposal.ReceiptDigest
	if pf.logLines() != 1 || len(pf.candidateFiles()) != 1 {
		t.Fatalf("initial counts wrong log=%d files=%d", pf.logLines(), len(pf.candidateFiles()))
	}

	// Expire the original receipt while authorization remains valid.
	reg := readJSONMap(t, pf.regPath)
	reg["maxAgeSeconds"] = 1
	rb, _ := json.Marshal(reg)
	writeFile(t, pf.regPath, string(rb)+"\n", 0o600)
	pf.clock = pf.clock.Add(2 * time.Second)
	renewed := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if renewed.Exit != 0 || renewed.Proposal == nil {
		t.Fatalf("expired receipt renewal failed: %+v", renewed)
	}
	if renewed.Proposal.ID != logicalID {
		t.Fatalf("logical candidate id changed with evidence binding: %s != %s", renewed.Proposal.ID, logicalID)
	}
	if renewed.Proposal.Receipt == firstReceipt || renewed.Proposal.ReceiptDigest == firstReceiptDigest {
		t.Fatalf("renewal did not bind new evidence: %+v", renewed.Proposal)
	}
	if pf.logLines() != 2 {
		t.Fatalf("renewal should execute once, log=%d", pf.logLines())
	}
	files := pf.candidateFiles()
	if len(files) != 2 {
		t.Fatalf("expected old primary plus renewed versioned candidate, got %v", files)
	}
	versioned1 := filepath.Join(pf.state, "proposals", "demo", logicalID+"--"+renewed.Proposal.ReceiptDigest+".json")
	versioned1Bytes := mustReadFile(t, versioned1)
	if !bytes.Equal(primaryBytes, mustReadFile(t, primary)) {
		t.Fatal("old candidate primary was overwritten on renewal")
	}
	if !bytes.Contains(versioned1Bytes, []byte(`"receipt": "`+renewed.Proposal.Receipt+`"`)) {
		t.Fatalf("versioned candidate does not bind renewed receipt: %s", versioned1Bytes)
	}

	// Valid repeat reuses the renewed receipt idempotently.
	repeat := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if repeat.Exit != 0 || marshaled(t, repeat.Proposal) != marshaled(t, renewed.Proposal) {
		t.Fatalf("repeat of renewed candidate not idempotent: %+v", repeat)
	}
	if pf.logLines() != 2 || len(pf.candidateFiles()) != 2 || !bytes.Equal(versioned1Bytes, mustReadFile(t, versioned1)) {
		t.Fatal("valid repeat altered candidates or re-executed")
	}

	// Revoke only the original run; renewed valid receipt remains reusable.
	oldRun := strings.SplitN(firstReceipt, "/", 2)[0]
	reg = readJSONMap(t, pf.regPath)
	reg["maxAgeSeconds"] = 3600
	reg["revokedRuns"] = []string{oldRun}
	rb, _ = json.Marshal(reg)
	writeFile(t, pf.regPath, string(rb)+"\n", 0o600)
	afterRevokeOld := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if afterRevokeOld.Exit != 0 || afterRevokeOld.Proposal == nil || afterRevokeOld.Proposal.Receipt != renewed.Proposal.Receipt {
		t.Fatalf("revoking old run should reuse still-valid renewed receipt: %+v", afterRevokeOld)
	}
	if pf.logLines() != 2 || len(pf.candidateFiles()) != 2 {
		t.Fatal("revoking only old run should not execute or write new candidate")
	}

	// Revoke the renewed run too; new evidence is stored as another versioned original.
	newRun := strings.SplitN(renewed.Proposal.Receipt, "/", 2)[0]
	reg["revokedRuns"] = []string{oldRun, newRun}
	rb, _ = json.Marshal(reg)
	writeFile(t, pf.regPath, string(rb)+"\n", 0o600)
	latest := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if latest.Exit != 0 || latest.Proposal == nil {
		t.Fatalf("revoked runs re-evidence failed: %+v", latest)
	}
	if latest.Proposal.ID != logicalID || latest.Proposal.Receipt == firstReceipt || latest.Proposal.Receipt == renewed.Proposal.Receipt {
		t.Fatalf("new evidence binding not distinct: %+v", latest.Proposal)
	}
	if pf.logLines() != 3 || len(pf.candidateFiles()) != 3 {
		t.Fatalf("expected third execution and versioned candidate, log=%d files=%v", pf.logLines(), pf.candidateFiles())
	}
	if !bytes.Equal(primaryBytes, mustReadFile(t, primary)) || !bytes.Equal(versioned1Bytes, mustReadFile(t, versioned1)) {
		t.Fatal("older candidate originals changed after new evidence")
	}
	versioned2 := filepath.Join(pf.state, "proposals", "demo", logicalID+"--"+latest.Proposal.ReceiptDigest+".json")
	if !bytes.Contains(mustReadFile(t, versioned2), []byte(`"receipt": "`+latest.Proposal.Receipt+`"`)) {
		t.Fatal("latest versioned candidate missing new receipt reference")
	}
}

const proposalMetricToolSource = `package main

import (
 "encoding/json"; "flag"; "fmt"; "os"; "path/filepath"; "sort"; "strings"
)
type finding struct {
 Path string ` + "`json:\"path\"`" + `; Line int ` + "`json:\"line\"`" + `; Column int ` + "`json:\"column\"`" + `;
 Severity string ` + "`json:\"severity\"`" + `; Object string ` + "`json:\"object\"`" + `; Anchor string ` + "`json:\"anchor\"`" + `;
 Context string ` + "`json:\"context\"`" + `; SyntaxEvidence bool ` + "`json:\"syntaxEvidence\"`" + `;
 Basis string ` + "`json:\"basis\"`" + `; Fix string ` + "`json:\"fix\"`" + `
}
type report struct {
 Schema int ` + "`json:\"schema\"`" + `; Complete bool ` + "`json:\"complete\"`" + `; Analysis string ` + "`json:\"analysis\"`" + `;
 Rule string ` + "`json:\"rule\"`" + `; Version string ` + "`json:\"version\"`" + `; Tool string ` + "`json:\"tool\"`" + `;
 Environment []string ` + "`json:\"environment\"`" + `; Covered []string ` + "`json:\"covered\"`" + `;
 Total int ` + "`json:\"total\"`" + `; Findings []finding ` + "`json:\"findings\"`" + `; Metrics []any ` + "`json:\"metrics,omitempty\"`" + `
}
func main() {
 _ = flag.Bool("json", false, "")
 logPath := flag.String("log", "", "")
 scanDir := flag.String("scan-dir", "internal/core", "")
 ext := flag.String("ext", ".go", "")
 marker := flag.String("marker", "package", "")
 metricValue := flag.Float64("metric-value", -1, "")
 metricsJSON := flag.String("metrics-json", "", "")
 flag.Parse()
 if *logPath != "" {
  if f, err := os.OpenFile(*logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); err == nil {
   fmt.Fprintf(f, "exec %d\n", os.Getpid()); f.Close()
  }
 }
 var files []string
 _ = filepath.Walk(*scanDir, func(p string, info os.FileInfo, err error) error {
  if err == nil && !info.IsDir() && strings.HasSuffix(p, *ext) { files = append(files, filepath.ToSlash(p)) }
  return nil
 })
 sort.Strings(files)
 findings := []finding{}
 for _, f := range files {
  data, err := os.ReadFile(f); if err != nil { continue }
  for i, line := range strings.Split(string(data), "\n") {
   if strings.Contains(line, *marker) {
    findings = append(findings, finding{Path: f, Line: i + 1, Column: strings.Index(line, *marker) + 1, Severity: "error", Object: "Marker", Anchor: *marker, Context: "unconditional", SyntaxEvidence: true, Basis: "marker present", Fix: "remove marker"})
   }
  }
 }
 metrics := []any{}
 if *metricsJSON != "" {
  _ = json.Unmarshal([]byte(*metricsJSON), &metrics)
 } else if *metricValue >= 0 {
  metrics = append(metrics, map[string]any{"name": "coverage", "value": *metricValue, "unit": "%", "source": "synthetic"})
 }
 rep := report{Schema: 1, Complete: true, Analysis: "Java", Rule: "paid-only", Version: "1", Tool: "refund-check@1", Environment: []string{"Go 1.26.6"}, Covered: files, Total: len(findings), Findings: findings, Metrics: metrics}
 b, _ := json.Marshal(rep); fmt.Println(string(b)); if len(findings) > 0 { os.Exit(1) }
}
`

func buildProposalMarkerTool(t *testing.T, logPath, barrierDir string) string {
	t.Helper()
	src := toolSource
	repl := func(old, new string) {
		if !strings.Contains(src, old) {
			t.Fatalf("tool source missing expected fragment %q", old)
		}
		src = strings.Replace(src, old, new, 1)
	}
	repl(`logPath := flag.String("log", "", "append execution log")`, fmt.Sprintf(`logPath := flag.String("log", %q, "append execution log")`, logPath))
	repl(`barrierDir := flag.String("barrier", "", "deterministic barrier directory")`, fmt.Sprintf(`barrierDir := flag.String("barrier", %q, "deterministic barrier directory")`, barrierDir))
	repl(`barrierSkip := flag.Int("barrier-skip", 0, "skip waiting on first N invocations")`, `barrierSkip := flag.Int("barrier-skip", 0, "skip waiting on first N invocations")`+"\n\tbarrierEnabled := flag.Bool(\"barrier-enabled\", false, \"enable barrier\")")
	repl(`if *barrierDir != "" {`, `if *barrierEnabled && *barrierDir != "" {`)
	repl(`scanDir := flag.String("scan-dir", "src", "generic scan directory")`, `scanDir := flag.String("scan-dir", "internal/core", "generic scan directory")`)
	repl(`ext := flag.String("ext", ".java", "generic scan extension")`, `ext := flag.String("ext", ".go", "generic scan extension")`)
	repl(`marker := flag.String("marker", "", "generic line marker")`, `marker := flag.String("marker", "package", "generic line marker")`)
	dir := filepath.Join(t.TempDir(), "proposal-tool")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	srcPath := filepath.Join(dir, "main.go")
	writeFile(t, srcPath, src, 0o600)
	out := filepath.Join(dir, testExeName("refund-check"))
	cmd := exec.Command("go", "build", "-o", out, srcPath)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build proposal marker tool: %v\n%s", err, b)
	}
	if err := os.Chmod(out, 0o755); err != nil {
		t.Fatal(err)
	}
	return out
}

func buildProposalMetricTool(t *testing.T, logPath string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "metric-tool")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	srcText := strings.Replace(proposalMetricToolSource, `logPath := flag.String("log", "", "")`, fmt.Sprintf(`logPath := flag.String("log", %q, "")`, logPath), 1)
	src := filepath.Join(dir, "main.go")
	writeFile(t, src, srcText, 0o600)
	out := filepath.Join(dir, testExeName("refund-check"))
	cmd := exec.Command("go", "build", "-o", out, src)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build metric tool: %v\n%s", err, b)
	}
	if err := os.Chmod(out, 0o755); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestProposalRequiredMetricCompletenessAndThresholds(t *testing.T) {
	pf := newProposalFixture(t)
	pf.tool = buildProposalMetricTool(t, pf.logPath)
	metrics := []any{map[string]any{"name": "coverage", "required": true, "unit": "%", "op": "gte", "limit": "90"}}
	pf.extraArgs = []string{"--metric-value", "95"}
	pf.writePolicy([]propCheckSpec{{ID: "refund", Metrics: metrics}}, "")
	passOut := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if passOut.Exit != 0 || passOut.Proposal == nil || len(passOut.Problems) != 0 {
		t.Fatalf("metric pass proposal failed: %+v", passOut)
	}
	if pf.logLines() != 1 || len(pf.candidateFiles()) != 1 {
		t.Fatalf("metric pass counts wrong log=%d files=%d", pf.logLines(), len(pf.candidateFiles()))
	}
	receipts := sealedReceiptDirs(pf.state)
	if len(receipts) != 1 {
		t.Fatalf("expected one sealed receipt, got %v", receipts)
	}
	validReceiptDir := receipts[0]
	validReceipt := passOut.Proposal.Receipt

	// Missing required metric: reject execution evidence and do not seal/persist candidate.
	pf.extraArgs = nil
	pf.writePolicy([]propCheckSpec{{ID: "refund", Metrics: metrics}}, "")
	missing := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if missing.Exit != 2 || missing.Proposal != nil || len(missing.Reasons) == 0 || missing.Reasons[0] != "metric_missing" {
		t.Fatalf("missing required metric must fail metric_missing: %+v", missing)
	}
	if len(missing.Problems) != 1 || missing.Problems[0].Code != "metric_missing" ||
		missing.Problems[0].Check == nil || *missing.Problems[0].Check != "refund" ||
		missing.Problems[0].Path != nil || !strings.Contains(missing.Problems[0].Next, "coverage") {
		t.Fatalf("metric_missing problem detail wrong: %+v", missing.Problems)
	}
	if pf.logLines() != 2 || len(pf.candidateFiles()) != 1 || len(sealedReceiptDirs(pf.state)) != 1 {
		t.Fatalf("metric_missing must not seal/candidate; log=%d files=%d receipts=%d", pf.logLines(), len(pf.candidateFiles()), len(sealedReceiptDirs(pf.state)))
	}

	// Present metric below threshold is a distinct threshold_failed result.
	pf.extraArgs = []string{"--metric-value", "75"}
	pf.writePolicy([]propCheckSpec{{ID: "refund", Metrics: metrics}}, "")
	low := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if low.Exit != 2 || low.Proposal != nil || len(low.Reasons) == 0 || low.Reasons[0] != "threshold_failed" {
		t.Fatalf("below-threshold metric must fail threshold_failed: %+v", low)
	}
	if len(low.Problems) != 1 || low.Problems[0].Code != "threshold_failed" ||
		low.Problems[0].Path != nil || !strings.Contains(low.Problems[0].Next, "coverage") ||
		low.Problems[0].Next == missing.Problems[0].Next {
		t.Fatalf("threshold_failed problem detail not distinguishable: %+v", low.Problems)
	}
	if pf.logLines() != 3 || len(pf.candidateFiles()) != 1 || len(sealedReceiptDirs(pf.state)) != 1 {
		t.Fatalf("threshold_failed must not seal/candidate; log=%d files=%d receipts=%d", pf.logLines(), len(pf.candidateFiles()), len(sealedReceiptDirs(pf.state)))
	}

	// Reuse path: craft a sealed receipt matching current input but whose report
	// omits the required metric, and remove the valid one so reuse would be
	// observable if the metric completeness check were skipped.
	pf.extraArgs = []string{"--metric-value", "95"}
	pf.writePolicy([]propCheckSpec{{ID: "refund", Metrics: metrics}}, "")
	producerRoot := filepath.Dir(filepath.Dir(validReceiptDir))
	backup := filepath.Join(pf.state, "sealed-valid-backup")
	if err := os.Rename(filepath.Dir(validReceiptDir), backup); err != nil {
		t.Fatalf("move valid receipt out of sealed root: %v", err)
	}
	requireNoErr := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	badRunDir := filepath.Join(producerRoot, "badrun", "refund")
	requireNoErr(os.MkdirAll(badRunDir, 0o700))
	inputRaw := mustReadFile(t, filepath.Join(backup, "refund", "inputs.bin"))
	writeFile(t, filepath.Join(badRunDir, "inputs.bin"), string(inputRaw), 0o600)
	var reportMap map[string]any
	requireNoErr(json.Unmarshal(mustReadFile(t, filepath.Join(backup, "refund", "report.json")), &reportMap))
	delete(reportMap, "metrics")
	badReport, _ := json.Marshal(reportMap)
	writeFile(t, filepath.Join(badRunDir, "report.json"), string(badReport), 0o600)
	var receiptMap map[string]any
	requireNoErr(json.Unmarshal(mustReadFile(t, filepath.Join(backup, "refund", "receipt.json")), &receiptMap))
	receiptMap["run"] = "badrun"
	receiptMap["reportDigest"] = core.DigestBytes(badReport)
	badReceipt, _ := json.Marshal(receiptMap)
	writeFile(t, filepath.Join(badRunDir, "receipt.json"), string(badReceipt)+"\n", 0o600)
	reuseOut := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if reuseOut.Exit != 0 || reuseOut.Proposal == nil {
		t.Fatalf("reuse-path metric test proposal failed: %+v", reuseOut)
	}
	if reuseOut.Proposal.Receipt == "badrun/refund" {
		t.Fatal("candidate reused sealed receipt missing required metric")
	}
	if reuseOut.Proposal.Receipt == validReceipt {
		t.Fatal("expected a newly executed receipt because valid old receipt was moved out")
	}
	if pf.logLines() != 4 {
		t.Fatalf("invalid cached receipt must be rejected and tool re-executed, log=%d", pf.logLines())
	}
	if !bytes.Equal(mustReadFile(t, filepath.Join(backup, "refund", "report.json")), mustReadFile(t, filepath.Join(backup, "refund", "report.json"))) {
		t.Fatal("unreachable")
	}
}

func TestProposalRelativeEntryAuthorization(t *testing.T) {
	pf := newProposalFixture(t)
	pf.writePolicy([]propCheckSpec{{ID: "refund"}}, "")
	marker := filepath.Join(filepath.Dir(pf.root), "reltool-ran.txt")
	writeFile(t, filepath.Join(pf.root, "tools", "reltool"), "#!/bin/sh\necho ran > "+marker+"\n", 0o755)
	cfg := readJSONMap(t, pf.cfgPath)
	chk := cfg["checks"].([]any)[0].(map[string]any)
	chk["argv"] = []string{"tools/reltool"}
	cb, _ := json.MarshalIndent(cfg, "", "  ")
	writeFile(t, pf.cfgPath, string(cb)+"\n", 0o644)
	trust := readJSONMap(t, pf.trustPath)
	pol := trust["projects"].(map[string]any)["demo"].(map[string]any)["checks"].(map[string]any)["refund"].(map[string]any)
	pol["argv"] = []string{"tools/reltool"}
	tb, _ := json.MarshalIndent(trust, "", "  ")
	writeFile(t, pf.trustPath, string(tb)+"\n", 0o600)
	out := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if out.Exit != 2 || out.Proposal != nil || len(out.Reasons) == 0 || out.Reasons[0] != "untrusted_command" {
		t.Fatalf("unauthorized relative history entry must be rejected: %+v", out)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("historical/current relative entry was executed")
	}
	if pf.logLines() != 0 || len(pf.candidateFiles()) != 0 {
		t.Fatal("rejected relative entry produced evidence or candidates")
	}
}

func waitForNewBarrierStart(t *testing.T, dir string, known map[string]bool) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		entries, _ := os.ReadDir(dir)
		for _, ent := range entries {
			name := ent.Name()
			if strings.HasPrefix(name, "started-") && !known[name] {
				return name
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out waiting for tool barrier start")
	return ""
}

func currentBarrierNames(dir string) map[string]bool {
	known := map[string]bool{}
	entries, _ := os.ReadDir(dir)
	for _, ent := range entries {
		known[ent.Name()] = true
	}
	return known
}

func releaseBarrierStart(dir, startedName string) {
	pid := strings.TrimPrefix(startedName, "started-")
	_ = os.WriteFile(filepath.Join(dir, "release-"+pid), []byte("1\n"), 0o600)
}

func rewriteProposalTrust(t *testing.T, pf *proposalFixture, mutate func(project map[string]any)) {
	t.Helper()
	trust := readJSONMap(t, pf.trustPath)
	project := trust["projects"].(map[string]any)["demo"].(map[string]any)
	mutate(project)
	b, _ := json.MarshalIndent(trust, "", "  ")
	writeFile(t, pf.trustPath, string(b)+"\n", 0o600)
}

func removeAllForce(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return
	}
	_ = filepath.Walk(path, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			_ = os.Chmod(p, 0o700)
		} else {
			_ = os.Chmod(p, 0o600)
		}
		return nil
	})
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
}

func TestProposalInFlightSourceParentAndProducerChangesRejected(t *testing.T) {
	pf := newProposalFixture(t)
	barrierDir := pf.barrierDir
	if err := os.MkdirAll(barrierDir, 0o700); err != nil {
		t.Fatal(err)
	}
	pf.extraArgs = []string{"--barrier-enabled"}
	baseline1 := pf.writeBaselineFile("baseline1.json", 7, "1")
	baseline2 := pf.writeBaselineFile("baseline2.json", 8, "1")
	base1Bytes := mustReadFile(t, baseline1)
	base2Bytes := mustReadFile(t, baseline2)

	runGated := func(mutate func()) app_out {
		t.Helper()
		known := currentBarrierNames(barrierDir)
		ch := make(chan core.BaselineProposalOutput, 1)
		go func() {
			ch <- pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
		}()
		started := waitForNewBarrierStart(t, barrierDir, known)
		mutate()
		releaseBarrierStart(barrierDir, started)
		select {
		case out := <-ch:
			return app_out{out}
		case <-time.After(20 * time.Second):
			t.Fatal("timed out waiting for proposal after barrier release")
			return app_out{}
		}
	}

	// A. Neutral source switch: BaselinePath moves to another valid formal file.
	pf.writePolicy([]propCheckSpec{{ID: "refund"}}, baseline1)
	out := runGated(func() {
		rewriteProposalTrust(t, pf, func(project map[string]any) { project["baselinePath"] = baseline2 })
	}).v
	if out.Exit != 2 || out.Proposal != nil || len(out.Reasons) == 0 || out.Reasons[0] != "baseline_changed" {
		t.Fatalf("in-flight BaselinePath switch not rejected: %+v", out)
	}
	if len(pf.candidateFiles()) != 0 {
		t.Fatal("BaselinePath switch wrote candidate")
	}
	if !bytes.Equal(base1Bytes, mustReadFile(t, baseline1)) || !bytes.Equal(base2Bytes, mustReadFile(t, baseline2)) {
		t.Fatal("baseline files changed on rejected source switch")
	}

	// B. Parent file bytes drift at same path during execution.
	removeAllForce(t, filepath.Join(pf.state, "sealed"))
	pf.writePolicy([]propCheckSpec{{ID: "refund"}}, baseline1)
	out = runGated(func() {
		writeFile(t, baseline1, `{"schema":1,"project":"demo","revision":99,"checks":[]}`+"\n", 0o600)
	}).v
	if out.Exit != 2 || out.Proposal != nil || len(out.Reasons) == 0 || out.Reasons[0] != "baseline_changed" {
		t.Fatalf("in-flight parent drift not rejected: %+v", out)
	}
	if len(pf.candidateFiles()) != 0 {
		t.Fatal("parent drift wrote candidate")
	}
	writeFile(t, baseline1, string(base1Bytes), 0o600)

	// C. No-parent starting point must still recheck protected source: adding
	// BaselinePath in flight cannot be ignored.
	removeAllForce(t, filepath.Join(pf.state, "sealed"))
	pf.writePolicy([]propCheckSpec{{ID: "refund"}}, "")
	out = runGated(func() {
		rewriteProposalTrust(t, pf, func(project map[string]any) { project["baselinePath"] = baseline1 })
	}).v
	if out.Exit != 2 || out.Proposal != nil || len(out.Reasons) == 0 || out.Reasons[0] != "baseline_changed" {
		t.Fatalf("in-flight source added to no-parent proposal not rejected: %+v", out)
	}
	if len(pf.candidateFiles()) != 0 {
		t.Fatal("in-flight source addition wrote candidate")
	}

	// D. Producer mapping change in protected trust is rejected.
	removeAllForce(t, filepath.Join(pf.state, "sealed"))
	pf.writePolicy([]propCheckSpec{{ID: "refund"}}, "")
	out = runGated(func() {
		rewriteProposalTrust(t, pf, func(project map[string]any) { project["producer"] = "other-producer" })
	}).v
	if out.Exit != 2 || out.Proposal != nil || len(out.Reasons) == 0 || out.Reasons[0] != "untrusted_command" {
		t.Fatalf("in-flight producer mapping change not rejected: %+v", out)
	}
	if len(pf.candidateFiles()) != 0 {
		t.Fatal("producer mapping change wrote candidate")
	}

	// E. History approval removed in flight is rejected before candidate output.
	removeAllForce(t, filepath.Join(pf.state, "sealed"))
	pf.writePolicy([]propCheckSpec{{ID: "refund"}}, "")
	out = runGated(func() {
		rewriteProposalTrust(t, pf, func(project map[string]any) { delete(project, "historyCommits") })
	}).v
	if out.Exit != 2 || out.Proposal != nil || len(out.Reasons) == 0 || out.Reasons[0] != "history_unapproved" {
		t.Fatalf("in-flight history approval removal not rejected: %+v", out)
	}
	if len(pf.candidateFiles()) != 0 {
		t.Fatal("history approval removal wrote candidate")
	}
}

func TestProposalHistoryApprovalRequiredAndRevocable(t *testing.T) {
	pf := newProposalFixture(t)
	pf.writePolicy([]propCheckSpec{{ID: "refund"}}, "")
	otherOID := strings.Repeat("a", 40)
	// Valid commit not listed in protected historyCommits is rejected.
	rewriteProposalTrust(t, pf, func(project map[string]any) {
		project["historyCommits"] = []string{otherOID}
	})
	out := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if out.Exit != 2 || out.Proposal != nil || len(out.Reasons) == 0 || out.Reasons[0] != "history_unapproved" {
		t.Fatalf("unapproved history not rejected: %+v", out)
	}
	if len(out.Problems) != 1 || out.Problems[0].Code != "history_unapproved" ||
		out.Problems[0].Module == nil || *out.Problems[0].Module != "root" ||
		out.Problems[0].Check == nil || *out.Problems[0].Check != "refund" ||
		out.Problems[0].Path != nil || out.Problems[0].Next == "" {
		t.Fatalf("history_unapproved problem detail wrong: %+v", out.Problems)
	}
	if pf.logLines() != 0 || len(pf.candidateFiles()) != 0 {
		t.Fatal("history_unapproved must not execute or persist candidate")
	}

	// Approval in another project must not authorize the current project.
	rewriteProposalTrust(t, pf, func(project map[string]any) {
		delete(project, "historyCommits")
	})
	trust := readJSONMap(t, pf.trustPath)
	trust["projects"].(map[string]any)["other"] = map[string]any{
		"root": pf.root, "historyCommits": []string{pf.commitA}, "checks": map[string]any{},
	}
	tb, _ := json.MarshalIndent(trust, "", "  ")
	writeFile(t, pf.trustPath, string(tb)+"\n", 0o600)
	cross := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if cross.Exit != 2 || cross.Proposal != nil || cross.Reasons[0] != "history_unapproved" {
		t.Fatalf("cross-project history approval leaked: %+v", cross)
	}
	if pf.logLines() != 0 || len(pf.candidateFiles()) != 0 {
		t.Fatal("cross-project approval executed or persisted candidate")
	}

	// Malformed approval content is rejected by strict trust decoding.
	trust = readJSONMap(t, pf.trustPath)
	trust["projects"].(map[string]any)["demo"].(map[string]any)["historyCommits"] = []string{"abc123"}
	tb, _ = json.MarshalIndent(trust, "", "  ")
	writeFile(t, pf.trustPath, string(tb)+"\n", 0o600)
	badTrust := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if badTrust.Exit != 2 || badTrust.Proposal != nil || len(badTrust.Reasons) == 0 || badTrust.Reasons[0] != "invalid_value" {
		t.Fatalf("malformed historyCommits not rejected: %+v", badTrust)
	}
	if pf.logLines() != 0 {
		t.Fatal("malformed trust executed tool")
	}

	// Approved commit succeeds; removing approval invalidates reuse and output.
	pf.writePolicy([]propCheckSpec{{ID: "refund"}}, "")
	ok := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if ok.Exit != 0 || ok.Proposal == nil || len(ok.Problems) != 0 {
		t.Fatalf("approved history proposal failed: %+v", ok)
	}
	if pf.logLines() != 1 || len(pf.candidateFiles()) != 1 {
		t.Fatalf("approved counts wrong log=%d files=%d", pf.logLines(), len(pf.candidateFiles()))
	}
	rewriteProposalTrust(t, pf, func(project map[string]any) {
		delete(project, "historyCommits")
	})
	revoked := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if revoked.Exit != 2 || revoked.Proposal != nil || revoked.Reasons[0] != "history_unapproved" {
		t.Fatalf("approval removal must block reuse/output: %+v", revoked)
	}
	if pf.logLines() != 1 || len(pf.candidateFiles()) != 1 {
		t.Fatal("approval removal executed tool or wrote candidate")
	}
	// Ordinary check does not depend on historyCommits.
	checkOut := pf.a.RunCheck(app.CheckRequest{Mode: "full"})
	if checkOut.Exit != 1 || checkOut.Status != "violation" {
		t.Fatalf("ordinary check must not depend on historyCommits: %+v", checkOut)
	}
}

type app_out struct{ v core.BaselineProposalOutput }

func TestProposalMetricProblemDiagnosticsUseActualNames(t *testing.T) {
	pf := newProposalFixture(t)
	pf.tool = buildProposalMetricTool(t, pf.logPath)
	reqs := []any{
		map[string]any{"name": "a_present", "required": true, "unit": "%", "op": "gte", "limit": "90"},
		map[string]any{"name": "z_missing", "required": true, "unit": "%", "op": "gte", "limit": "90"},
	}
	pf.extraArgs = []string{"--metrics-json", `[{"name":"a_present","value":95,"unit":"%","source":"synthetic"}]`}
	pf.writePolicy([]propCheckSpec{{ID: "refund", Metrics: reqs}}, "")
	out := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if out.Exit != 2 || out.Proposal != nil || out.Reasons[0] != "metric_missing" {
		t.Fatalf("partial metrics not rejected metric_missing: %+v", out)
	}
	if len(out.Problems) != 1 || out.Problems[0].Code != "metric_missing" ||
		!strings.Contains(out.Problems[0].Next, "z_missing") || strings.Contains(out.Problems[0].Next, "a_present") {
		t.Fatalf("metric_missing must name actual missing z_missing only: %+v", out.Problems)
	}

	// Multiple missing metrics: all actual names, sorted, one deterministic code group.
	pf.extraArgs = []string{"--metrics-json", `[]`}
	reqs2 := []any{
		map[string]any{"name": "z_missing", "required": true, "unit": "%"},
		map[string]any{"name": "a_missing", "required": true, "unit": "%"},
	}
	pf.writePolicy([]propCheckSpec{{ID: "refund", Metrics: reqs2}}, "")
	out = pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if out.Exit != 2 || out.Reasons[0] != "metric_missing" || len(out.Problems) != 1 {
		t.Fatalf("multiple missing wrong: %+v", out)
	}
	next := out.Problems[0].Next
	if !strings.Contains(next, "a_missing") || !strings.Contains(next, "z_missing") ||
		strings.Index(next, "a_missing") > strings.Index(next, "z_missing") {
		t.Fatalf("multiple missing names not sorted: %q", next)
	}

	// Unit mismatch and threshold failure both use actual failing metric names.
	pf.extraArgs = []string{"--metrics-json", `[{"name":"a_present","value":80,"unit":"%","source":"synthetic"},{"name":"z_unit","value":5,"unit":"count","source":"synthetic"}]`}
	reqs3 := []any{
		map[string]any{"name": "a_present", "required": true, "unit": "%", "op": "gte", "limit": "90"},
		map[string]any{"name": "z_unit", "required": true, "unit": "ms"},
	}
	pf.writePolicy([]propCheckSpec{{ID: "refund", Metrics: reqs3}}, "")
	out = pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if out.Exit != 2 || out.Reasons[0] != "metric_unit_mismatch" || len(out.Problems) < 1 {
		t.Fatalf("unit mismatch case wrong: %+v", out)
	}
	if out.Problems[0].Code != "metric_unit_mismatch" || !strings.Contains(out.Problems[0].Next, "z_unit") {
		t.Fatalf("unit mismatch problem must name z_unit: %+v", out.Problems)
	}
	sawThreshold := false
	for _, p := range out.Problems {
		if p.Code == "threshold_failed" {
			sawThreshold = true
			if !strings.Contains(p.Next, "a_present") || strings.Contains(p.Next, "z_unit") {
				t.Fatalf("threshold problem must name actual low metric a_present: %+v", p)
			}
		}
	}
	if !sawThreshold {
		t.Fatalf("missing threshold_failed diagnostic: %+v", out.Problems)
	}

	// Low threshold only: actual low metric, explicit threshold code/name.
	pf.extraArgs = []string{"--metrics-json", `[{"name":"a_low","value":75,"unit":"%","source":"synthetic"},{"name":"z_ok","value":95,"unit":"%","source":"synthetic"}]`}
	reqs4 := []any{
		map[string]any{"name": "a_low", "required": true, "unit": "%", "op": "gte", "limit": "90"},
		map[string]any{"name": "z_ok", "required": true, "unit": "%", "op": "gte", "limit": "90"},
	}
	pf.writePolicy([]propCheckSpec{{ID: "refund", Metrics: reqs4}}, "")
	out = pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if out.Exit != 2 || out.Reasons[0] != "threshold_failed" || len(out.Problems) != 1 ||
		out.Problems[0].Code != "threshold_failed" || !strings.Contains(out.Problems[0].Next, "a_low") ||
		strings.Contains(out.Problems[0].Next, "z_ok") {
		t.Fatalf("threshold failure must name actual low metric only: %+v", out)
	}
}
