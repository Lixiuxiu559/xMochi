//go:build windows

package app_test

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Lixiuxiu559/xMochi/internal/app"
)

func powershellAnalyzerScript(logPath string) string {
	lb, _ := json.Marshal(logPath)
	return `$ErrorActionPreference = 'Stop'
Add-Content -LiteralPath ` + string(lb) + ` -Value 'run' -Encoding Ascii
$files = @(Get-ChildItem -LiteralPath 'internal/core' -Filter '*.go' -File | Sort-Object Name)
$findings = @()
foreach ($f in $files) {
    $rel = 'internal/core/' + $f.Name
    $i = 0
    foreach ($line in (Get-Content -LiteralPath $f.FullName)) {
        $i++
        if ($line.Contains('package')) {
            $findings += [ordered]@{ path = $rel; line = $i; column = 1; severity = 'error'; object = 'Error.construct'; expression = 'package'; controlPath = @(); identityVersion = '1'; basis = 'fixture marker'; fix = 'remove marker' }
        }
    }
}
$report = [ordered]@{ schema = 1; complete = $true; analysis = 'Java'; rule = 'paid-only'; version = '1'; tool = 'refund-check@1'; environment = @('Go 1.26.6'); covered = @($files | ForEach-Object { 'internal/core/' + $_.Name }); total = $findings.Count; findings = @($findings); metrics = @() }
$json = $report | ConvertTo-Json -Depth 8 -Compress
[Console]::Out.Write($json + [Environment]::NewLine)
if ($findings.Count -gt 0) { exit 1 }
exit 0
`
}

func TestProposalExecutionFilesWindowsPowerShellScript(t *testing.T) {
	pw, err := exec.LookPath("powershell.exe")
	if err != nil {
		t.Skip("powershell.exe unavailable")
	}
	pwAbs, err := filepath.Abs(pw)
	if err != nil {
		t.Fatal(err)
	}
	pf := newProposalFixture(t)
	base := filepath.Dir(pf.root)
	logPath := filepath.Join(base, "ps-runs.log")
	script := filepath.Join(base, "analyzer.ps1")
	writeFile(t, script, powershellAnalyzerScript(logPath), 0o600)
	argv := []string{pwAbs, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", script}
	manifest := map[string]string{
		pwAbs:  fileDigest(t, pwAbs),
		script: fileDigest(t, script),
	}
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", argv, manifest)
	out := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	if out.Exit != 0 || out.Proposal == nil || len(out.Problems) != 0 {
		t.Fatalf("authorized Windows interpreter script failed: %+v", out)
	}
	if pythonLogCount(t, logPath) != 1 || len(pf.candidateFiles()) != 1 {
		t.Fatalf("windows script counts wrong runs=%d files=%d", pythonLogCount(t, logPath), len(pf.candidateFiles()))
	}
	withoutScript := map[string]string{pwAbs: fileDigest(t, pwAbs)}
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", argv, withoutScript)
	requireUntrustedExecution(t, pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"}), "windows-script-uncovered")
	if pythonLogCount(t, logPath) != 1 {
		t.Fatal("uncovered Windows script executed")
	}
	pf.writePolicyArgs([]propCheckSpec{{ID: "refund"}}, "", argv, manifest)
	writeFile(t, script, powershellAnalyzerScript(logPath)+"# drift\n", 0o600)
	requireUntrustedExecution(t, pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"}), "windows-script-drift")
	if pythonLogCount(t, logPath) != 1 || len(pf.candidateFiles()) != 1 {
		t.Fatal("drifted Windows script executed or changed candidates")
	}
}
