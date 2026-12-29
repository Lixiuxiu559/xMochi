package app_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/app"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func readJSONMap(t *testing.T, p string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func writeJSONMap(t *testing.T, p string, m map[string]any, perm os.FileMode) {
	t.Helper()
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, p, string(b)+"\n", perm)
}

func rewriteHarnessConfig(t *testing.T, h *harness, mutate func(map[string]any)) {
	t.Helper()
	m := readJSONMap(t, h.cfgPath)
	mutate(m)
	writeJSONMap(t, h.cfgPath, m, 0o644)
}

func rewriteHarnessTrust(t *testing.T, h *harness, mutate func(map[string]any)) {
	t.Helper()
	m := readJSONMap(t, filepath.Join(h.state, "trust.json"))
	mutate(m)
	writeJSONMap(t, filepath.Join(h.state, "trust.json"), m, 0o600)
}

func rewriteHarnessReg(t *testing.T, h *harness, mutate func(map[string]any)) {
	t.Helper()
	p := filepath.Join(h.state, "registry", "demo", "approved-local-runner.json")
	m := readJSONMap(t, p)
	mutate(m)
	writeJSONMap(t, p, m, 0o600)
}

func TestCase09ProtectedRequiredFloorSurvivesCommandDrift(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.srcPath, fixedSource, 0o644)
	// Protected policy requires the check, while project config marks it
	// optional and drifts argv. The merged floor must still require it.
	rewriteHarnessConfig(t, h, func(m map[string]any) {
		chk := m["checks"].([]any)[0].(map[string]any)
		chk["required"] = false
		argv := chk["argv"].([]any)
		chk["argv"] = append(argv, "--new-option")
	})
	rewriteHarnessTrust(t, h, func(m map[string]any) {
		chk := m["projects"].(map[string]any)["demo"].(map[string]any)["checks"].(map[string]any)["refund"].(map[string]any)
		chk["required"] = true
	})
	before := h.logLines()
	out := h.check(app.CheckRequest{Mode: "full"})
	if out.Exit != 2 || out.Status != "incomplete" || len(out.Items) != 1 {
		t.Fatalf("CASE09 should block with exit 2: %+v", out)
	}
	it := out.Items[0]
	if !it.Required || it.State != "incomplete" || it.Reason == nil || *it.Reason != "untrusted_command" {
		t.Fatalf("CASE09 protected required floor lost: %+v", it)
	}
	if !strings.Contains(strings.Join(out.Reasons, ","), "untrusted_command") {
		t.Fatalf("CASE09 reasons missing untrusted_command: %+v", out.Reasons)
	}
	if h.logLines() != before {
		t.Fatal("CASE09 unauthorized command must not execute")
	}

	// Unprotected optional check with the same drift stays non-blocking.
	rewriteHarnessTrust(t, h, func(m map[string]any) {
		chk := m["projects"].(map[string]any)["demo"].(map[string]any)["checks"].(map[string]any)["refund"].(map[string]any)
		delete(chk, "required")
	})
	opt := h.check(app.CheckRequest{Mode: "full"})
	if opt.Exit != 0 || opt.Status != "pass" || opt.Items[0].Required || opt.Items[0].State != "incomplete" {
		t.Fatalf("CASE09 optional control wrong: %+v", opt)
	}
}

func twoCheckHarness(t *testing.T, gateMode string) (*harness, string, string) {
	h := newHarness(t)
	writeFile(t, h.srcPath, fixedSource, 0o644)
	gateControl := filepath.Join(t.TempDir(), "gate-control.txt")
	gateLog := filepath.Join(t.TempDir(), "gate.log")
	writeFile(t, gateControl, gateMode+"\n", 0o600)
	rewriteHarnessConfig(t, h, func(m map[string]any) {
		checks := m["checks"].([]any)
		base := checks[0].(map[string]any)
		gate := map[string]any{}
		for k, v := range base {
			gate[k] = v
		}
		gate["id"] = "z-gate"
		gate["required"] = false
		gate["argv"] = []string{"tools/refund-check", "--json", "--log", gateLog, "--control", gateControl}
		m["checks"] = append(checks, gate)
	})
	rewriteHarnessTrust(t, h, func(m map[string]any) {
		checks := m["projects"].(map[string]any)["demo"].(map[string]any)["checks"].(map[string]any)
		base := checks["refund"].(map[string]any)
		gate := map[string]any{}
		for k, v := range base {
			gate[k] = v
		}
		gate["argv"] = []string{"tools/refund-check", "--json", "--log", gateLog, "--control", gateControl}
		checks["z-gate"] = gate
	})
	rewriteHarnessReg(t, h, func(m map[string]any) {
		m["checks"] = []any{"refund", "z-gate"}
	})
	return h, gateControl, gateLog
}

func waitLogLines(t *testing.T, path string, atLeast int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(path); err == nil {
			n := 0
			if s := strings.TrimSpace(string(b)); s != "" {
				n = strings.Count(s, "\n") + 1
			}
			if n >= atLeast {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s to reach %d lines", path, atLeast)
}

func TestCase10FinalDecisionRevocationAndTrustChange(t *testing.T) {
	// 1. Valid re-execution path: revoke reused source run while second check runs.
	h, gateControl, gateLog := twoCheckHarness(t, "duplicate")
	first := h.check(app.CheckRequest{Mode: "full"})
	if first.Exit != 0 {
		t.Fatalf("first two-check run failed: %+v", first)
	}
	var firstRefundRun string
	for _, it := range first.Items {
		if it.ID == "refund" {
			if it.Source != "executed" {
				t.Fatalf("first refund should execute: %+v", it)
			}
			firstRefundRun = first.Run
		}
		if it.ID == "z-gate" && it.State != "incomplete" {
			t.Fatalf("first z-gate should be incomplete duplicate: %+v", it)
		}
	}
	if firstRefundRun == "" {
		t.Fatal("missing first run id")
	}
	refundBefore := h.logLines()
	gateBefore := 0
	if b, err := os.ReadFile(gateLog); err == nil && len(b) > 0 {
		gateBefore = strings.Count(strings.TrimSpace(string(b)), "\n") + 1
	}
	writeFile(t, gateControl, "pause\n", 0o600)
	done := make(chan core.CheckOutput, 1)
	go func() { done <- h.check(app.CheckRequest{Mode: "full"}) }()
	waitLogLines(t, gateLog, gateBefore+1)
	rewriteHarnessReg(t, h, func(m map[string]any) {
		rev := m["revokedRuns"].([]any)
		m["revokedRuns"] = append(rev, firstRefundRun)
	})
	second := <-done
	if second.Exit != 0 || second.Status != "pass" {
		t.Fatalf("revocation rerun should pass after fresh execution: %+v", second)
	}
	var secondRefund, secondGate *core.Item
	for i := range second.Items {
		switch second.Items[i].ID {
		case "refund":
			secondRefund = &second.Items[i]
		case "z-gate":
			secondGate = &second.Items[i]
		}
	}
	if secondRefund == nil || secondRefund.Source != "executed" || secondRefund.Receipt != nil || secondRefund.State != "clean" {
		t.Fatalf("revoked refund must be re-executed, not reused: %+v", secondRefund)
	}
	if secondGate == nil || secondGate.Source != "executed" || secondGate.State != "clean" {
		t.Fatalf("gate should execute/clean: %+v", secondGate)
	}
	if h.logLines() != refundBefore+1 {
		t.Fatalf("refund should be re-executed once after revocation: before=%d after=%d", refundBefore, h.logLines())
	}
	// Both checks for the second run must seal independently (CASE12 overlap).
	for _, cid := range []string{"refund", "z-gate"} {
		rp := filepath.Join(h.state, "sealed", "demo", "approved-local-runner", second.Run, cid, "receipt.json")
		if _, err := os.Stat(rp); err != nil {
			t.Fatalf("second run receipt for %s missing: %v", cid, err)
		}
	}

	// 2. No valid alternative: remove trusted policy while a gate is running.
	h2 := newHarness(t)
	writeFile(t, h2.srcPath, fixedSource, 0o644)
	rewriteHarnessConfig(t, h2, func(m map[string]any) {
		chk := m["checks"].([]any)[0].(map[string]any)
		chk["argv"] = []string{"tools/refund-check", "--json", "--sleepms", "700", "--log", h2.logPath}
	})
	rewriteHarnessTrust(t, h2, func(m map[string]any) {
		chk := m["projects"].(map[string]any)["demo"].(map[string]any)["checks"].(map[string]any)["refund"].(map[string]any)
		chk["argv"] = []string{"tools/refund-check", "--json", "--sleepms", "700", "--log", h2.logPath}
	})
	done2 := make(chan core.CheckOutput, 1)
	go func() { done2 <- h2.check(app.CheckRequest{Mode: "full"}) }()
	waitLogLines(t, h2.logPath, 1)
	_ = os.Remove(filepath.Join(h2.state, "trust.json"))
	blocked := <-done2
	if blocked.Exit != 2 || blocked.Status != "incomplete" {
		t.Fatalf("trust removal during run must block: %+v", blocked)
	}
	if len(blocked.Items) != 1 || blocked.Items[0].State != "incomplete" ||
		blocked.Items[0].Reason == nil || *blocked.Items[0].Reason != "untrusted_command" {
		t.Fatalf("trust removal item should be incomplete untrusted_command: %+v", blocked.Items)
	}
}

func TestCase11SealedInputsVerification(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.srcPath, fixedSource, 0o644)
	first := h.check(app.CheckRequest{Mode: "full"})
	if first.Exit != 0 || first.Items[0].Source != "executed" {
		t.Fatalf("initial clean run failed: %+v", first)
	}
	count0 := h.logLines()
	reuse := h.check(app.CheckRequest{Mode: "full"})
	if reuse.Exit != 0 || reuse.Items[0].Source != "reused" || reuse.Items[0].Receipt == nil || *reuse.Items[0].Receipt != first.Run+"/refund" {
		t.Fatalf("complete receipt should reuse: %+v", reuse.Items[0])
	}
	if h.logLines() != count0 {
		t.Fatal("normal reuse must not execute")
	}
	sealedDir := func(run string) string {
		return filepath.Join(h.state, "sealed", "demo", "approved-local-runner", run, "refund")
	}
	// Tamper one byte in inputs.bin.
	dir1 := sealedDir(first.Run)
	_ = os.Chmod(dir1, 0o700)
	in1 := filepath.Join(dir1, "inputs.bin")
	raw, err := os.ReadFile(in1)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-1] ^= 0x01
	_ = os.Chmod(in1, 0o600)
	if err := os.WriteFile(in1, raw, 0o444); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(in1, 0o444)
	_ = os.Chmod(dir1, 0o555)
	tamper := h.check(app.CheckRequest{Mode: "full"})
	if tamper.Exit != 0 || tamper.Items[0].Source != "executed" || h.logLines() != count0+1 {
		t.Fatalf("tampered inputs.bin must force re-execution: %+v count=%d", tamper.Items[0], h.logLines())
	}
	// Normal reuse after fresh execution.
	r2Run := tamper.Run
	r2Reuse := h.check(app.CheckRequest{Mode: "full"})
	if r2Reuse.Exit != 0 || r2Reuse.Items[0].Source != "reused" || *r2Reuse.Items[0].Receipt != r2Run+"/refund" || h.logLines() != count0+1 {
		t.Fatalf("fresh receipt should reuse: %+v", r2Reuse.Items[0])
	}
	// Unreadable inputs.bin.
	dir2 := sealedDir(r2Run)
	in2 := filepath.Join(dir2, "inputs.bin")
	if err := os.Chmod(in2, 0o000); err != nil {
		t.Fatal(err)
	}
	unread := h.check(app.CheckRequest{Mode: "full"})
	if unread.Exit != 0 || unread.Items[0].Source != "executed" || h.logLines() != count0+2 {
		t.Fatalf("unreadable inputs.bin must force re-execution: %+v count=%d", unread.Items[0], h.logLines())
	}
	r3Run := unread.Run
	// Missing inputs.bin.
	dir3 := sealedDir(r3Run)
	_ = os.Chmod(dir3, 0o700)
	if err := os.Remove(filepath.Join(dir3, "inputs.bin")); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(dir3, 0o555)
	missing := h.check(app.CheckRequest{Mode: "full"})
	if missing.Exit != 0 || missing.Items[0].Source != "executed" || h.logLines() != count0+3 {
		t.Fatalf("missing inputs.bin must force re-execution: %+v count=%d", missing.Items[0], h.logLines())
	}
	// Restore unreadable mode for cleanup convenience.
	_ = os.Chmod(in2, 0o400)
}

func TestCase12MultiSealAndConflictDetection(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.srcPath, fixedSource, 0o644)
	// Two required checks share one producer/run; both need independent sealing.
	secondLog := filepath.Join(t.TempDir(), "second.log")
	rewriteHarnessConfig(t, h, func(m map[string]any) {
		checks := m["checks"].([]any)
		base := checks[0].(map[string]any)
		second := map[string]any{}
		for k, v := range base {
			second[k] = v
		}
		second["id"] = "z-second"
		second["argv"] = []string{"tools/refund-check", "--json", "--log", secondLog}
		m["checks"] = append(checks, second)
	})
	rewriteHarnessTrust(t, h, func(m map[string]any) {
		checks := m["projects"].(map[string]any)["demo"].(map[string]any)["checks"].(map[string]any)
		base := checks["refund"].(map[string]any)
		second := map[string]any{}
		for k, v := range base {
			second[k] = v
		}
		second["argv"] = []string{"tools/refund-check", "--json", "--log", secondLog}
		checks["z-second"] = second
	})
	rewriteHarnessReg(t, h, func(m map[string]any) {
		m["checks"] = []any{"refund", "z-second"}
	})
	out := h.check(app.CheckRequest{Mode: "full"})
	if out.Exit != 0 || out.Status != "pass" || len(out.Items) != 2 {
		t.Fatalf("multi-check run should pass: %+v", out)
	}
	for _, cid := range []string{"refund", "z-second"} {
		rp := filepath.Join(h.state, "sealed", "demo", "approved-local-runner", out.Run, cid, "receipt.json")
		if _, err := os.Stat(rp); err != nil {
			t.Fatalf("receipt for %s missing: %v", cid, err)
		}
	}
	if h.logLines() != 1 {
		t.Fatalf("refund tool count = %d", h.logLines())
	}
	if b, _ := os.ReadFile(secondLog); strings.Count(strings.TrimSpace(string(b)), "\n")+1 != 1 {
		t.Fatalf("second tool should execute once: %q", b)
	}
	// Reuse both independently with no new invocations.
	again := h.check(app.CheckRequest{Mode: "full"})
	if again.Exit != 0 || again.Status != "pass" || len(again.Items) != 2 {
		t.Fatalf("multi-check reuse failed: %+v", again)
	}
	for _, it := range again.Items {
		if it.Source != "reused" || it.Receipt == nil || *it.Receipt != out.Run+"/"+it.ID {
			t.Fatalf("item %s should reuse own receipt: %+v", it.ID, it)
		}
	}
	if h.logLines() != 1 {
		t.Fatalf("reuse must not execute: %d", h.logLines())
	}
	if b, _ := os.ReadFile(secondLog); strings.Count(strings.TrimSpace(string(b)), "\n")+1 != 1 {
		t.Fatalf("second tool should not re-execute: %q", b)
	}

	// Conflicting valid receipts for the same check/input must not be resolved by picking one.
	srcDir := filepath.Join(h.state, "sealed", "demo", "approved-local-runner", out.Run, "refund")
	rcRaw, err := os.ReadFile(filepath.Join(srcDir, "receipt.json"))
	if err != nil {
		t.Fatal(err)
	}
	rcMap := map[string]any{}
	if err := json.Unmarshal(rcRaw, &rcMap); err != nil {
		t.Fatal(err)
	}
	repRaw, err := os.ReadFile(filepath.Join(srcDir, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	repMap := map[string]any{}
	if err := json.Unmarshal(repRaw, &repMap); err != nil {
		t.Fatal(err)
	}
	repMap["findings"] = []any{map[string]any{
		"path": "src/Refund.java", "line": 3, "column": 1, "severity": "error",
		"object": "Refund.apply(Order)", "anchor": "refund(order)", "context": "unconditional",
		"syntaxEvidence": true, "basis": "conflicting report", "fix": "investigate",
	}}
	repMap["total"] = 1
	newRep, _ := json.Marshal(repMap)
	conflictRun := "rconflict000001"
	conflictDir := filepath.Join(h.state, "sealed", "demo", "approved-local-runner", conflictRun, "refund")
	if err := os.MkdirAll(conflictDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(conflictDir, "inputs.bin"), string(mustReadFile(t, filepath.Join(srcDir, "inputs.bin"))), 0o444)
	writeFile(t, filepath.Join(conflictDir, "report.json"), string(newRep), 0o444)
	rcMap["run"] = conflictRun
	rcMap["reportDigest"] = core.DigestBytes(newRep)
	rcMap["childExit"] = 1
	writeJSONMap(t, filepath.Join(conflictDir, "receipt.json"), rcMap, 0o444)
	if err := os.Chmod(conflictDir, 0o555); err != nil {
		t.Fatal(err)
	}
	conflict := h.check(app.CheckRequest{Mode: "full"})
	if conflict.Exit != 2 || conflict.Status != "incomplete" {
		t.Fatalf("conflicting valid receipts should block: %+v", conflict)
	}
	foundConflict := false
	for _, it := range conflict.Items {
		if it.ID == "refund" && it.State == "incomplete" && it.Reason != nil && *it.Reason == "receipt_conflict" {
			foundConflict = true
		}
	}
	if !foundConflict {
		t.Fatalf("conflict reason missing: %+v", conflict.Items)
	}
	if h.logLines() != 1 {
		t.Fatal("receipt_conflict must not execute a new tool run")
	}
}

func mustReadFile(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCase13StagedConfigIsolationAndProtectedPolicy(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.srcPath, fixedSource, 0o644)
	// Index keeps tests:false, worktree changes to tests:true; staged follows index -> pass.
	runGit(t, h.root, "add", "-A")
	rewriteHarnessConfig(t, h, func(m map[string]any) {
		m["checks"].([]any)[0].(map[string]any)["tests"] = true
	})
	pos := h.check(app.CheckRequest{Mode: "staged"})
	if pos.Exit != 0 || pos.Status != "pass" || pos.Items[0].State != "clean" {
		t.Fatalf("CASE13 positive: staged config should ignore worktree tests:true: %+v", pos)
	}
	// Reverse direction: index tests:true, worktree tests:false -> staged fails tests_missing.
	rewriteHarnessConfig(t, h, func(m map[string]any) {
		m["checks"].([]any)[0].(map[string]any)["tests"] = true
	})
	runGit(t, h.root, "add", ".xmochi/project.json")
	rewriteHarnessConfig(t, h, func(m map[string]any) {
		m["checks"].([]any)[0].(map[string]any)["tests"] = false
	})
	neg := h.check(app.CheckRequest{Mode: "staged"})
	if neg.Exit != 2 || neg.Items[0].State != "incomplete" || neg.Items[0].Reason == nil || *neg.Items[0].Reason != "tests_missing" {
		t.Fatalf("CASE13 negative: index tests:true must fail tests_missing: %+v", neg)
	}
	// Index valid + clean config while worktree removes config -> staged still uses index.
	rewriteHarnessConfig(t, h, func(m map[string]any) {
		m["checks"].([]any)[0].(map[string]any)["tests"] = false
	})
	runGit(t, h.root, "add", ".xmochi/project.json")
	cfgBackup := string(mustReadFile(t, h.cfgPath))
	if err := os.Remove(h.cfgPath); err != nil {
		t.Fatal(err)
	}
	removedCfg := h.check(app.CheckRequest{Mode: "staged"})
	if removedCfg.Exit != 0 || removedCfg.Status != "pass" {
		t.Fatalf("CASE13 workspace config removal should not affect staged result: %+v", removedCfg)
	}
	writeFile(t, h.cfgPath, cfgBackup, 0o644)
	// External trusted policy still applies and cannot be weakened by staged config.
	rewriteHarnessTrust(t, h, func(m map[string]any) {
		m["projects"].(map[string]any)["demo"].(map[string]any)["checks"].(map[string]any)["refund"].(map[string]any)["tests"] = true
	})
	protected := h.check(app.CheckRequest{Mode: "staged"})
	if protected.Exit != 2 || protected.Items[0].State != "incomplete" || protected.Items[0].Reason == nil || *protected.Items[0].Reason != "tests_missing" {
		t.Fatalf("CASE13 protected tests requirement should block: %+v", protected)
	}
	rewriteHarnessTrust(t, h, func(m map[string]any) {
		delete(m["projects"].(map[string]any)["demo"].(map[string]any)["checks"].(map[string]any)["refund"].(map[string]any), "tests")
	})
	// Index source missing -> must not fall back to worktree source.
	runGit(t, h.root, "rm", "--cached", "-q", "src/Refund.java")
	missingSrc := h.check(app.CheckRequest{Mode: "staged"})
	if missingSrc.Exit != 2 || missingSrc.Status != "incomplete" {
		t.Fatalf("CASE13 missing staged source must block: %+v", missingSrc)
	}
	runGit(t, h.root, "add", "src/Refund.java")
	// Index config missing -> must not fall back to valid worktree config.
	runGit(t, h.root, "rm", "--cached", "-q", ".xmochi/project.json")
	missingCfg := h.check(app.CheckRequest{Mode: "staged"})
	if missingCfg.Exit != 2 || missingCfg.Status != "incomplete" || len(missingCfg.Reasons) != 1 || missingCfg.Reasons[0] != "config_missing" {
		t.Fatalf("CASE13 missing staged config must not fall back to worktree: %+v", missingCfg)
	}
}
