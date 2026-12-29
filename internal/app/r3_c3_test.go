package app_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/app"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func python3Path(t *testing.T) string {
	t.Helper()
	names := []string{"python3"}
	if runtime.GOOS == "windows" {
		names = []string{"python3", "python"}
	}
	for _, name := range names {
		p, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			continue
		}
		// Resolve interpreter symlinks (for example the GitHub Windows runner
		// links python3.exe to python.exe). The product deliberately rejects
		// linked executables, so fixtures must reference the real regular file.
		real, err := filepath.EvalSymlinks(abs)
		if err != nil {
			continue
		}
		real, err = filepath.Abs(real)
		if err != nil {
			continue
		}
		fi, err := os.Stat(real)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if err := exec.Command(real, "-c", "pass").Run(); err != nil {
			continue
		}
		return real
	}
	t.Skip("python3 is required for external interpreter fixtures")
	return ""
}

func fileDigest(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return core.DigestBytes(b)
}

func pythonAnalyzerScript(logPath string, requireConfig bool) string {
	lb, _ := json.Marshal(logPath)
	return `import json, pathlib, sys
LOG = ` + string(lb) + `
REQUIRE_CONFIG = ` + map[bool]string{true: "True", false: "False"}[requireConfig] + `
with open(LOG, 'a') as f:
    f.write('run\n')
if REQUIRE_CONFIG:
    try:
        cfg = pathlib.Path('tools/config.json').read_text()
    except OSError:
        sys.exit(7)
    if 'current-config' not in cfg:
        sys.exit(8)
paths = {p.as_posix(): p for p in pathlib.Path('internal/core').glob('*.go')}
files = sorted(paths)
findings = []
for f in files:
    for i, line in enumerate(paths[f].read_text().splitlines(), 1):
        if 'package' in line:
            findings.append({"path": f, "line": i, "column": 1, "severity": "error",
                "object": "Error.construct", "expression": "package", "controlPath": [],
                "identityVersion": "1", "basis": "fixture marker", "fix": "remove marker"})
print(json.dumps({"schema": 1, "complete": True, "analysis": "Java", "rule": "paid-only",
    "version": "1", "tool": "refund-check@1", "environment": ["Go 1.26.6"],
    "covered": files, "total": len(findings), "findings": findings, "metrics": []},
    separators=(',', ':')))
sys.exit(1 if findings else 0)
`
}

func pythonLogCount(t *testing.T, path string) int {
	t.Helper()
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	txt := strings.TrimSpace(string(b))
	if txt == "" {
		return 0
	}
	return len(strings.Split(txt, "\n"))
}

func requireUntrustedExecution(t *testing.T, out core.BaselineProposalOutput, stage string) {
	t.Helper()
	if out.Exit != 2 || out.Status != "incomplete" || out.Proposal != nil || len(out.Reasons) == 0 || out.Reasons[0] != "untrusted_command" {
		t.Fatalf("%s: expected untrusted_command, got %+v", stage, out)
	}
	if len(out.Problems) == 0 || out.Problems[0].Code != "untrusted_command" || !strings.Contains(out.Problems[0].Next, "executionFiles") {
		t.Fatalf("%s: untrusted problem must mention executionFiles: %+v", stage, out.Problems)
	}
}

func TestProposalExecutionFilesExternalScriptPositiveAndRejections(t *testing.T) {
	pf := newProposalFixture(t)
	base := filepath.Dir(pf.root)
	script := filepath.Join(base, "analyzer.py")
	logPath := filepath.Join(base, "python-runs.log")
	pyPath := python3Path(t)
	writeFile(t, script, pythonAnalyzerScript(logPath, false), 0o600)
	pyDigest := fileDigest(t, pyPath)
	scriptDigest := fileDigest(t, script)
	argv := []string{pyPath, script}
	manifest := map[string]string{pyPath: pyDigest, script: scriptDigest}
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", argv, manifest)
	out := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if out.Exit != 0 || out.Proposal == nil || len(out.Problems) != 0 {
		t.Fatalf("authorized external interpreter script failed: %+v", out)
	}
	if pythonLogCount(t, logPath) != 1 || len(pf.candidateFiles()) != 1 {
		t.Fatalf("counts wrong runs=%d files=%d", pythonLogCount(t, logPath), len(pf.candidateFiles()))
	}
	// Valid reuse is idempotent and does not execute again.
	repeat := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if repeat.Exit != 0 || marshaled(t, repeat.Proposal) != marshaled(t, out.Proposal) || pythonLogCount(t, logPath) != 1 || len(pf.candidateFiles()) != 1 {
		t.Fatalf("repeat not idempotent: %+v", repeat)
	}

	candSnap := pf.candidateSnapshotDigests()

	// Missing manifest (field absent) and empty manifest must reject without launch/reuse/candidate.
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", argv, nil)
	requireUntrustedExecution(t, pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"}), "manifest-absent")
	if pythonLogCount(t, logPath) != 1 || marshaled(t, pf.candidateSnapshotDigests()) != marshaled(t, candSnap) {
		t.Fatal("absent manifest executed or changed candidates")
	}
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", argv, map[string]string{})
	requireUntrustedExecution(t, pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"}), "manifest-empty")
	if pythonLogCount(t, logPath) != 1 {
		t.Fatal("empty manifest executed")
	}

	// Script path missing from manifest -> coverage rejection (not merely guessing argv0).
	onlyPython := map[string]string{pyPath: pyDigest}
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", argv, onlyPython)
	requireUntrustedExecution(t, pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"}), "script-uncovered")
	if pythonLogCount(t, logPath) != 1 {
		t.Fatal("uncovered script executed")
	}

	// Missing entry for program itself.
	onlyScript := map[string]string{script: scriptDigest}
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", argv, onlyScript)
	requireUntrustedExecution(t, pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"}), "program-uncovered")
	if pythonLogCount(t, logPath) != 1 {
		t.Fatal("uncovered program executed")
	}

	// Drift: script content changes while manifest still holds approved digest.
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", argv, manifest)
	writeFile(t, script, pythonAnalyzerScript(logPath, false)+"\n# drift\n", 0o600)
	requireUntrustedExecution(t, pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"}), "script-drift")
	if pythonLogCount(t, logPath) != 1 || marshaled(t, pf.candidateSnapshotDigests()) != marshaled(t, candSnap) {
		t.Fatal("drifted script executed or changed candidates")
	}
	writeFile(t, script, pythonAnalyzerScript(logPath, false), 0o600)

	// Missing file named in manifest.
	missing := filepath.Join(base, "missing-script.py")
	badManifest := map[string]string{pyPath: pyDigest, missing: strings.Repeat("0", 64)}
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", []string{pyPath, missing}, badManifest)
	requireUntrustedExecution(t, pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"}), "manifest-missing-file")
	if pythonLogCount(t, logPath) != 1 {
		t.Fatal("missing manifest file executed")
	}

	// Manifest version is part of evidence input binding: adding an approved dependency changes input,
	// does not reuse old unbound/old-version receipt, and executes again.
	extra := filepath.Join(base, "extra-dep.txt")
	writeFile(t, extra, "extra dependency v1\n", 0o600)
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", argv, manifest)
	again := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if again.Exit != 0 || pythonLogCount(t, logPath) != 1 {
		t.Fatalf("valid restore reuse failed: %+v", again)
	}
	manifestV2 := map[string]string{pyPath: pyDigest, script: scriptDigest, extra: fileDigest(t, extra)}
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", argv, manifestV2)
	bound := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if bound.Exit != 0 || bound.Proposal == nil || pythonLogCount(t, logPath) != 2 {
		t.Fatalf("manifest version change must bind new evidence and execute: %+v runs=%d", bound, pythonLogCount(t, logPath))
	}
	if bound.Proposal.ID == out.Proposal.ID || bound.Proposal.Input == out.Proposal.Input {
		t.Fatal("candidate id/input did not bind manifest version")
	}

	// Reuse path rechecks manifest content: after receipt exists, drift extra file rejects without launch.
	writeFile(t, extra, "extra dependency v2\n", 0o600)
	requireUntrustedExecution(t, pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"}), "manifest-reuse-drift")
	if pythonLogCount(t, logPath) != 2 {
		t.Fatal("drifted manifest executed during reuse check")
	}

	// Ordinary check does not require executionFiles; propose does.
	writeFile(t, extra, "extra dependency v1\n", 0o600)
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", argv, nil)
	chkOut := pf.a.RunCheck(app.CheckRequest{Mode: "full"})
	if chkOut.Exit != 1 || chkOut.Status != "violation" {
		t.Fatalf("ordinary check must work without executionFiles: %+v", chkOut)
	}
}

func (pf *proposalFixture) candidateSnapshotDigests() map[string]string {
	out := map[string]string{}
	for _, p := range pf.candidateFiles() {
		out[filepath.Base(p)] = core.DigestBytes(mustReadFile(pf.t, p))
	}
	return out
}

func TestProposalExecutionFilesRelativeScriptConfigOverlayAndScopeConflict(t *testing.T) {
	pf := newProposalFixture(t)
	base := filepath.Dir(pf.root)
	scriptRel := "tools/check.py"
	configRel := "tools/config.json"
	pyPath := python3Path(t)
	writeFile(t, filepath.Join(pf.root, filepath.FromSlash(scriptRel)), pythonAnalyzerScript(filepath.Join(base, "implicit-runs.log"), true), 0o644)
	writeFile(t, filepath.Join(pf.root, filepath.FromSlash(configRel)), `{"note":"current-config"}`+"\n", 0o644)
	pyDigest := fileDigest(t, pyPath)
	scriptDigest := fileDigest(t, filepath.Join(pf.root, filepath.FromSlash(scriptRel)))
	configDigest := fileDigest(t, filepath.Join(pf.root, filepath.FromSlash(configRel)))
	logPath := filepath.Join(base, "implicit-runs.log")
	manifest := map[string]string{
		pyPath:    pyDigest,
		scriptRel: scriptDigest,
		configRel: configDigest,
	}
	// Historical commit lacks tools/*; verified current bytes are provided only in the independent execution area.
	argv := []string{pyPath, scriptRel}
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", argv, manifest)
	out := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if out.Exit != 0 || out.Proposal == nil {
		t.Fatalf("relative script/config overlay failed: %+v", out)
	}
	if pythonLogCount(t, logPath) != 1 {
		t.Fatalf("relative overlay script did not run once: %d", pythonLogCount(t, logPath))
	}
	// Historical snapshot/diff remains historical: tools files are current additions, historical entries unchanged.
	changeByPath := map[string]core.ProposalChange{}
	for _, c := range out.Changes {
		changeByPath[c.Path] = c
	}
	for _, p := range []string{scriptRel, configRel} {
		c, ok := changeByPath[p]
		if !ok || c.Change != "added" || c.History != nil || c.Workspace == nil {
			t.Fatalf("current-only execution file diff wrong for %s: %+v", p, c)
		}
	}

	// Manifest covering script but not implicit config: script runs in filtered execution area where
	// historical tree had no config and unmanifested config is not supplied, so it fails without candidate.
	beforeCands := marshaled(t, pf.candidateSnapshotDigests())
	withoutConfig := map[string]string{pyPath: pyDigest, scriptRel: scriptDigest}
	// Explicit argv reference to an uncovered relative config must be rejected before launch.
	argvWithConfig := []string{pyPath, scriptRel, "--config", configRel}
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", argvWithConfig, withoutConfig)
	requireUntrustedExecution(t, pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"}), "config-arg-uncovered")
	if pythonLogCount(t, logPath) != 1 || marshaled(t, pf.candidateSnapshotDigests()) != beforeCands {
		t.Fatal("uncovered config arg executed or changed candidates")
	}

	// Even without argv mention, implicit relative read needs manifest coverage: absent config from
	// filtered execution area causes the script to fail, not silently receive history/current bytes.
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", argv, withoutConfig)
	failOut := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if failOut.Exit != 2 || failOut.Proposal != nil {
		t.Fatalf("uncovered implicit config should fail: %+v", failOut)
	}
	if pythonLogCount(t, logPath) != 2 || marshaled(t, pf.candidateSnapshotDigests()) != beforeCands {
		t.Fatal("implicit uncovered config case counts wrong")
	}

	// Directory operand is never auto-exempted.
	dirArgv := []string{pyPath, scriptRel, "internal/core"}
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", dirArgv, manifest)
	requireUntrustedExecution(t, pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"}), "directory-operand")
	if pythonLogCount(t, logPath) != 2 {
		t.Fatal("directory operand executed")
	}

	// Embedded path in --flag=value uncovered is rejected; covered is allowed for script/config.
	embArgv := []string{pyPath, scriptRel, "--config=" + configRel}
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", embArgv, manifest)
	embOut := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if embOut.Exit != 0 || embOut.Proposal == nil {
		t.Fatalf("covered embedded config path should pass: %+v", embOut)
	}
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", embArgv, withoutConfig)
	requireUntrustedExecution(t, pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"}), "embedded-uncovered")
	if pythonLogCount(t, logPath) != 3 {
		t.Fatalf("embedded uncovered config executed, runs=%d", pythonLogCount(t, logPath))
	}

	// Scope overlap: execution file path inside declared scope whose historical content differs -> reject.
	pf2 := newProposalFixture(t)
	errorPath := filepath.Join(pf2.root, "internal", "core", "error.go")
	writeFile(t, errorPath, pythonAnalyzerScript(filepath.Join(filepath.Dir(pf2.root), "scope-runs.log"), false), 0o644)
	scopeManifest := map[string]string{
		pyPath:                   pyDigest,
		"internal/core/error.go": fileDigest(t, errorPath),
	}
	pf2.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", []string{pyPath, "internal/core/error.go"}, scopeManifest)
	scopeOut := pf2.a.RunProposal(app.ProposalRequest{History: pf2.commitA, CheckID: "refund"})
	requireUntrustedExecution(t, scopeOut, "scope-overlap-history-diff")
	if len(pf2.candidateFiles()) != 0 || pythonLogCount(t, filepath.Join(filepath.Dir(pf2.root), "scope-runs.log")) != 0 {
		t.Fatal("scope-overlap conflict executed or wrote candidate")
	}
}

func TestProposalExecutionFilesInFlightDriftRejected(t *testing.T) {
	pf := newProposalFixture(t)
	base := filepath.Dir(pf.root)
	barrierDir := pf.barrierDir
	if err := os.MkdirAll(barrierDir, 0o700); err != nil {
		t.Fatal(err)
	}
	dep := filepath.Join(base, "inflight-dep.txt")
	writeFile(t, dep, "v1\n", 0o600)
	toolBytes := mustReadFile(t, pf.tool)
	manifest := map[string]string{pf.tool: core.DigestBytes(toolBytes), dep: fileDigest(t, dep)}
	pf.extraArgs = []string{"--barrier-enabled"}
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", pf.argv(), manifest)
	known := currentBarrierNames(barrierDir)
	ch := make(chan core.BaselineProposalOutput, 1)
	go func() { ch <- pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"}) }()
	started := waitForNewBarrierStart(t, barrierDir, known)
	writeFile(t, dep, "v2\n", 0o600)
	releaseBarrierStart(barrierDir, started)
	var out core.BaselineProposalOutput
	select {
	case out = <-ch:
	case <-time.After(20 * time.Second):
		t.Fatal("timed out waiting for proposal after barrier")
	}
	requireUntrustedExecution(t, out, "inflight-absolute-manifest-drift")
	if len(pf.candidateFiles()) != 0 {
		t.Fatal("in-flight manifest drift wrote candidate")
	}

	// Restore dependency; adding a newly approved dependency in protected trust mid-run also changes
	// the manifest version and must reject without candidate.
	writeFile(t, dep, "v1\n", 0o600)
	extra := filepath.Join(base, "inflight-extra.txt")
	writeFile(t, extra, "extra\n", 0o600)
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", pf.argv(), map[string]string{
		pf.tool: core.DigestBytes(toolBytes), dep: fileDigest(t, dep),
	})
	known = currentBarrierNames(barrierDir)
	go func() { ch <- pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"}) }()
	started = waitForNewBarrierStart(t, barrierDir, known)
	rewriteProposalTrust(t, pf, func(project map[string]any) {
		checks := project["checks"].(map[string]any)
		refund := checks["refund"].(map[string]any)
		refund["executionFiles"] = normalizeExecManifest(map[string]string{
			pf.tool: core.DigestBytes(toolBytes), dep: fileDigest(t, dep), extra: fileDigest(t, extra),
		})
	})
	releaseBarrierStart(barrierDir, started)
	select {
	case out = <-ch:
	case <-time.After(20 * time.Second):
		t.Fatal("timed out waiting for proposal after barrier")
	}
	requireUntrustedExecution(t, out, "inflight-manifest-version-change")
	if len(pf.candidateFiles()) != 0 {
		t.Fatal("in-flight manifest version change wrote candidate")
	}
}

func TestProposalExecutionFilesHistoryMissingScopeOverlapAllowed(t *testing.T) {
	pf := newProposalFixture(t)
	base := filepath.Dir(pf.root)
	scriptRel := "internal/core/extra_tool.py"
	logPath := filepath.Join(base, "scope-extra-runs.log")
	writeFile(t, filepath.Join(pf.root, filepath.FromSlash(scriptRel)), pythonAnalyzerScript(logPath, false), 0o644)
	pyPath := python3Path(t)
	manifest := map[string]string{
		pyPath:    fileDigest(t, pyPath),
		scriptRel: fileDigest(t, filepath.Join(pf.root, filepath.FromSlash(scriptRel))),
	}
	argv := []string{pyPath, scriptRel}
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", argv, manifest)
	out := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if out.Exit != 0 || out.Proposal == nil {
		t.Fatalf("history-missing scope-overlap relative execution file failed: %+v", out)
	}
	if pythonLogCount(t, logPath) != 1 {
		t.Fatalf("expected one execution, got %d", pythonLogCount(t, logPath))
	}
	// Historical snapshot/diff unaffected: the script file is a current-only addition, not historical data.
	foundAdded := false
	for _, c := range out.Changes {
		if c.Path == scriptRel {
			foundAdded = c.Change == "added" && c.History == nil && c.Workspace != nil
		}
	}
	if !foundAdded {
		t.Fatalf("scope-overlap execution file diff not preserved as current added: %+v", out.Changes)
	}
}
