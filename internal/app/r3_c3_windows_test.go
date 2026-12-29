//go:build windows

package app_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/app"
)

func psSingleQuoted(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func readPhaseLog(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "<no phase log: " + err.Error() + ">"
	}
	return strings.TrimSpace(string(b))
}

func powershellAnalyzerScript(logPath, phasePath string) string {
	return "$phasePath = " + psSingleQuoted(phasePath) + "\n" +
		"$logPath = " + psSingleQuoted(logPath) + "\n" + `$ErrorActionPreference = 'Stop'
$sw = [System.Diagnostics.Stopwatch]::StartNew()
function Write-Phase([string]$name) {
    $line = [string]$sw.ElapsedMilliseconds + ' ' + $name + [Environment]::NewLine
    [System.IO.File]::AppendAllText($phasePath, $line, [System.Text.Encoding]::ASCII)
}
Write-Phase 'start'
[System.IO.File]::AppendAllText($logPath, ('run' + [Environment]::NewLine), [System.Text.Encoding]::ASCII)
Write-Phase 'script-logged'
$coreDir = Join-Path (Get-Location).Path 'internal\core'
$files = @(Get-ChildItem -LiteralPath $coreDir -Filter '*.go' -File | Sort-Object Name)
Write-Phase ('files-enumerated-' + $files.Count)
$findings = @()
foreach ($f in $files) {
    $rel = 'internal/core/' + $f.Name
    $lines = [System.IO.File]::ReadAllLines($f.FullName)
    for ($i = 0; $i -lt $lines.Length; $i++) {
        if ($lines[$i].Contains('package')) {
            $findings += [ordered]@{ path = $rel; line = $i + 1; column = 1; severity = 'error'; object = 'Error.construct'; expression = 'package'; controlPath = @(); identityVersion = '1'; basis = 'fixture marker'; fix = 'remove marker' }
        }
    }
}
Write-Phase ('scan-complete-findings-' + $findings.Count)
$report = [ordered]@{ schema = 1; complete = $true; analysis = 'Java'; rule = 'paid-only'; version = '1'; tool = 'refund-check@1'; environment = @('Go 1.26.6'); covered = @($files | ForEach-Object { 'internal/core/' + $_.Name }); total = $findings.Count; findings = @($findings); metrics = @() }
$json = $report | ConvertTo-Json -Depth 8 -Compress
Write-Phase 'report-built'
[Console]::Out.Write($json + [Environment]::NewLine)
Write-Phase 'output-written'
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
	// The Windows PowerShell process startup and scanning can exceed the
	// default 10s fixture budget on cold CI runners; this script fixture gets
	// its own explicit budget without relaxing other tests.
	specs := []propCheckSpec{{ID: "refund", TimeoutSeconds: 60}}
	pf := newProposalFixture(t)
	base := filepath.Dir(pf.root)
	logPath := filepath.Join(base, "ps-runs.log")
	phasePath := filepath.Join(base, "ps-phases.log")
	script := filepath.Join(base, "analyzer.ps1")
	writeFile(t, script, powershellAnalyzerScript(logPath, phasePath), 0o600)
	argv := []string{pwAbs, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", script}
	manifest := map[string]string{
		pwAbs:  fileDigest(t, pwAbs),
		script: fileDigest(t, script),
	}
	pf.writePolicyArgs(specs, "", argv, manifest)
	_ = os.Remove(phasePath)
	start := time.Now()
	out := pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	elapsed := time.Since(start)
	phases := readPhaseLog(phasePath)
	if out.Exit != 0 || out.Proposal == nil || len(out.Problems) != 0 {
		t.Fatalf("authorized Windows interpreter script failed after %s: %+v; phases=%s", elapsed, out, phases)
	}
	for _, want := range []string{"start", "script-logged", "files-enumerated-", "scan-complete-findings-", "report-built", "output-written"} {
		if !strings.Contains(phases, want) {
			t.Fatalf("Windows script phase %q missing after %s; phases=%s", want, elapsed, phases)
		}
	}
	t.Logf("authorized PowerShell fixture elapsed=%s phases=%s", elapsed, phases)
	if pythonLogCount(t, logPath) != 1 || len(pf.candidateFiles()) != 1 {
		t.Fatalf("windows script counts wrong runs=%d files=%d; elapsed=%s phases=%s", pythonLogCount(t, logPath), len(pf.candidateFiles()), elapsed, phases)
	}
	withoutScript := map[string]string{pwAbs: fileDigest(t, pwAbs)}
	pf.writePolicyArgs(specs, "", argv, withoutScript)
	_ = os.Remove(phasePath)
	start = time.Now()
	out = pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	elapsed = time.Since(start)
	phases = readPhaseLog(phasePath)
	if out.Exit != 2 || out.Status != "incomplete" || out.Proposal != nil || len(out.Reasons) == 0 || out.Reasons[0] != "untrusted_command" {
		t.Fatalf("windows-script-uncovered: unexpected result after %s: %+v; phases=%s", elapsed, out, phases)
	}
	requireUntrustedExecution(t, out, "windows-script-uncovered")
	if pythonLogCount(t, logPath) != 1 {
		t.Fatal("uncovered Windows script executed")
	}
	pf.writePolicyArgs(specs, "", argv, manifest)
	writeFile(t, script, powershellAnalyzerScript(logPath, phasePath)+"# drift\n", 0o600)
	_ = os.Remove(phasePath)
	start = time.Now()
	out = pf.a.RunProposal(app.ProposalRequest{History: pf.commitA, CheckID: "refund"})
	elapsed = time.Since(start)
	phases = readPhaseLog(phasePath)
	if out.Exit != 2 || out.Status != "incomplete" || out.Proposal != nil || len(out.Reasons) == 0 || out.Reasons[0] != "untrusted_command" {
		t.Fatalf("windows-script-drift: unexpected result after %s: %+v; phases=%s", elapsed, out, phases)
	}
	requireUntrustedExecution(t, out, "windows-script-drift")
	if pythonLogCount(t, logPath) != 1 || len(pf.candidateFiles()) != 1 {
		t.Fatalf("drifted Windows script executed or changed candidates; phases=%s", phases)
	}
}
