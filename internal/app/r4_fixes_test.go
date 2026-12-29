package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lixiuxiu559/xMochi/internal/adapter"
	"github.com/Lixiuxiu559/xMochi/internal/app"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

type mutateMaterializeEnv struct {
	*adapter.Env
	mutate func()
	done   bool
}

func (m *mutateMaterializeEnv) Materialize(snap *core.Snapshot, dest string) error {
	err := m.Env.Materialize(snap, dest)
	if err == nil && !m.done && m.mutate != nil {
		m.done = true
		m.mutate()
	}
	return err
}

func TestProposalC3NoSlashExplicitScriptOperand(t *testing.T) {
	pf := newProposalFixture(t)
	base := filepath.Dir(pf.root)
	logPath := filepath.Join(base, "noslash-runs.log")
	pyPath := python3Path(t)
	writeFile(t, filepath.Join(pf.root, "inspect.py"), pythonAnalyzerScript(logPath, false), 0o644)
	pyDigest := fileDigest(t, pyPath)
	scriptDigest := fileDigest(t, filepath.Join(pf.root, "inspect.py"))
	argv := []string{pyPath, "inspect.py"}
	manifest := map[string]string{pyPath: pyDigest, "inspect.py": scriptDigest}
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", argv, manifest)
	out := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if out.Exit != 0 || out.Proposal == nil {
		t.Fatalf("authorized no-slash root script failed: %+v", out)
	}
	if pythonLogCount(t, logPath) != 1 || len(pf.candidateFiles()) != 1 {
		t.Fatalf("no-slash positive counts wrong runs=%d files=%d", pythonLogCount(t, logPath), len(pf.candidateFiles()))
	}
	foundAdded := false
	for _, c := range out.Changes {
		if c.Path == "inspect.py" {
			foundAdded = c.Change == "added" && c.History == nil && c.Workspace != nil
		}
	}
	if !foundAdded {
		t.Fatalf("inspect.py execution overlay changed history/diff semantics: %+v", out.Changes)
	}
	// Repeat reuses without execution.
	rep := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if rep.Exit != 0 || pythonLogCount(t, logPath) != 1 {
		t.Fatalf("no-slash repeat wrong: %+v runs=%d", rep, pythonLogCount(t, logPath))
	}

	// Missing authorization for the no-slash script must reject before launch/reuse/candidate.
	cands := marshaled(t, pf.candidateSnapshotDigests())
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", argv, map[string]string{pyPath: pyDigest})
	missing := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	requireUntrustedExecution(t, missing, "no-slash-script-uncovered")
	if len(missing.Problems) != 1 || missing.Problems[0].Path == nil || *missing.Problems[0].Path != "inspect.py" {
		t.Fatalf("no-slash uncovered problem path wrong: %+v", missing.Problems)
	}
	if pythonLogCount(t, logPath) != 1 || marshaled(t, pf.candidateSnapshotDigests()) != cands {
		t.Fatal("uncovered no-slash script executed or changed candidates")
	}

	// Declaring the root file in inputs/source must not bypass manifest authorization:
	// README.md is already the check source and exists in history; an explicit interpreter
	// script operand naming it without an executionFiles entry must be rejected.
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund", Inputs: []string{"README.md"}}}, "", []string{pyPath, "README.md"}, map[string]string{pyPath: pyDigest})
	sourceArg := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	requireUntrustedExecution(t, sourceArg, "no-slash-source-overlap")
	if len(sourceArg.Problems) != 1 || sourceArg.Problems[0].Path == nil || *sourceArg.Problems[0].Path != "README.md" {
		t.Fatalf("source-overlap bare operand problem wrong: %+v", sourceArg.Problems)
	}
	if pythonLogCount(t, logPath) != 1 || marshaled(t, pf.candidateSnapshotDigests()) != cands {
		t.Fatal("source-overlap bare script executed or changed candidates")
	}

	// Manifest lists a no-slash relative script whose current file is missing.
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", argv, map[string]string{pyPath: pyDigest, "missing.py": strings.Repeat("0", 64)})
	missingFile := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	requireUntrustedExecution(t, missingFile, "no-slash-missing-file")
	if pythonLogCount(t, logPath) != 1 {
		t.Fatal("missing no-slash manifest file executed")
	}
}

func TestProposalC3LaunchTimeRelativeExecutionDrift(t *testing.T) {
	pf := newProposalFixture(t)
	toolDigest := fileDigest(t, pf.tool)
	depRel := "tools/dep.txt"
	depPath := filepath.Join(pf.root, filepath.FromSlash(depRel))
	writeFile(t, depPath, "dep-v1\n", 0o644)
	manifest := map[string]string{pf.tool: toolDigest, depRel: fileDigest(t, depPath)}
	// Normal path passes with the relative known dependency in the manifest.
	pf.extraArgs = nil
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", pf.argv(), manifest)
	out := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if out.Exit != 0 || out.Proposal == nil || pf.logLines() != 1 {
		t.Fatalf("baseline relative dep normal run failed: %+v log=%d", out, pf.logLines())
	}

	// Drift after the initial snapshot and before the execution launch: mutate the
	// current relative dependency after Materialize (which uses the verified cache);
	// pre-launch authorization must re-read current bytes and reject without launch.
	// Use a fresh fixture/state so no receipt is reused.
	pf2 := newProposalFixture(t)
	toolDigest2 := fileDigest(t, pf2.tool)
	depPath2 := filepath.Join(pf2.root, filepath.FromSlash(depRel))
	writeFile(t, depPath2, "dep-v1\n", 0o644)
	pf2.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", pf2.argv(), map[string]string{pf2.tool: toolDigest2, depRel: fileDigest(t, depPath2)})
	mutEnv := &mutateMaterializeEnv{Env: pf2.env, mutate: func() {
		writeFile(t, depPath2, "dep-v2-drift\n", 0o644)
	}}
	pf2.a = app.New(mutEnv)
	drift := pf2.a.RunProposal(app.ProposalRequest{History: pf2.commitA, CheckID: "refund"})
	requireUntrustedExecution(t, drift, "prelaunch-relative-drift")
	if len(drift.Problems) != 1 || drift.Problems[0].Path == nil || *drift.Problems[0].Path != depRel {
		t.Fatalf("prelaunch drift problem path wrong: %+v", drift.Problems)
	}
	if pf2.logLines() != 0 || len(pf2.candidateFiles()) != 0 {
		t.Fatalf("prelaunch drift launched tool or wrote candidate: log=%d files=%d", pf2.logLines(), len(pf2.candidateFiles()))
	}

	// Missing relative dependency between snapshot and launch must also reject before launch.
	pf3 := newProposalFixture(t)
	toolDigest3 := fileDigest(t, pf3.tool)
	depPath3 := filepath.Join(pf3.root, filepath.FromSlash(depRel))
	writeFile(t, depPath3, "dep-v1\n", 0o644)
	pf3.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", pf3.argv(), map[string]string{pf3.tool: toolDigest3, depRel: fileDigest(t, depPath3)})
	mutEnv3 := &mutateMaterializeEnv{Env: pf3.env, mutate: func() {
		_ = os.Remove(depPath3)
	}}
	pf3.a = app.New(mutEnv3)
	missing := pf3.a.RunProposal(app.ProposalRequest{History: pf3.commitA, CheckID: "refund"})
	requireUntrustedExecution(t, missing, "prelaunch-relative-missing")
	if pf3.logLines() != 0 || len(pf3.candidateFiles()) != 0 {
		t.Fatal("prelaunch missing dep launched tool or wrote candidate")
	}
}

func TestProposalS3UnitIncomparableNoThresholdDiagnostic(t *testing.T) {
	pf := newProposalFixture(t)
	pf.tool = buildProposalMetricTool(t, pf.logPath)
	reqs := []any{
		map[string]any{"name": "a_present", "required": true, "unit": "%", "op": "gte", "limit": "90"},
		map[string]any{"name": "z_missing", "required": true, "unit": "%", "op": "gte", "limit": "90"},
	}
	// Wrong unit + low raw numeric value: report only unit mismatch for z_missing,
	// and no threshold_failed for that non-comparable metric.
	pf.extraArgs = []string{"--metrics-json", `[{"name":"a_present","value":95,"unit":"%","source":"fixture"},{"name":"z_missing","value":70,"unit":"ms","source":"fixture"}]`}
	pf.writePolicy([]propCheckSpec{{ID: "refund", Metrics: reqs}}, "")
	out := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if out.Exit != 2 || out.Reasons[0] != "metric_unit_mismatch" || out.Proposal != nil {
		t.Fatalf("wrong-unit low value should fail metric_unit_mismatch: %+v", out)
	}
	if len(out.Problems) != 1 || out.Problems[0].Code != "metric_unit_mismatch" ||
		!strings.Contains(out.Problems[0].Next, "z_missing") || strings.Contains(out.Problems[0].Next, "a_present") {
		t.Fatalf("wrong-unit low value must not attach threshold_failed: %+v", out.Problems)
	}

	// Same batch: a valid-unit metric below its threshold still independently reports threshold_failed,
	// while z_bad with wrong unit and low number only reports unit mismatch.
	reqsBatch := []any{
		map[string]any{"name": "a_low", "required": true, "unit": "%", "op": "gte", "limit": "90"},
		map[string]any{"name": "z_bad", "required": true, "unit": "%", "op": "gte", "limit": "90"},
	}
	pf.extraArgs = []string{"--metrics-json", `[{"name":"a_low","value":70,"unit":"%","source":"fixture"},{"name":"z_bad","value":70,"unit":"ms","source":"fixture"}]`}
	pf.writePolicy([]propCheckSpec{{ID: "refund", Metrics: reqsBatch}}, "")
	both := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if both.Exit != 2 || both.Reasons[0] != "metric_unit_mismatch" {
		t.Fatalf("mixed batch primary reason wrong: %+v", both)
	}
	var unitNext, thresholdNext string
	for _, p := range both.Problems {
		switch p.Code {
		case "metric_unit_mismatch":
			unitNext = p.Next
		case "threshold_failed":
			thresholdNext = p.Next
		default:
			t.Fatalf("unexpected problem code: %+v", p)
		}
	}
	if !strings.Contains(unitNext, "z_bad") || strings.Contains(unitNext, "a_low") {
		t.Fatalf("unit mismatch names wrong: %+v", both.Problems)
	}
	if !strings.Contains(thresholdNext, "a_low") || strings.Contains(thresholdNext, "z_bad") {
		t.Fatalf("threshold names wrong: %+v", both.Problems)
	}
}

func TestCheckSharedUnitComparabilityNoThreshold(t *testing.T) {
	pf := newProposalFixture(t)
	pf.tool = buildProposalMetricTool(t, pf.logPath)
	reqs := []any{
		map[string]any{"name": "a_present", "required": true, "unit": "%", "op": "gte", "limit": "90"},
		map[string]any{"name": "z_bad", "required": true, "unit": "%", "op": "gte", "limit": "90"},
	}
	pf.extraArgs = []string{"--metrics-json", `[{"name":"a_present","value":95,"unit":"%","source":"fixture"},{"name":"z_bad","value":70,"unit":"ms","source":"fixture"}]`}
	pf.writePolicy([]propCheckSpec{{ID: "refund", Metrics: reqs}}, "")
	out := pf.a.RunCheck(app.CheckRequest{Mode: "full"})
	if out.Exit != 2 || len(out.Items) == 0 || out.Items[0].Reason == nil || *out.Items[0].Reason != "metric_unit_mismatch" {
		t.Fatalf("ordinary check wrong-unit should be incomplete metric_unit_mismatch: %+v", out)
	}
	joined := strings.Join(out.Reasons, ",")
	if !strings.Contains(joined, "metric_unit_mismatch") || strings.Contains(joined, "threshold_failed") {
		t.Fatalf("ordinary check must not diagnose non-comparable threshold_failed: %v", out.Reasons)
	}
}
