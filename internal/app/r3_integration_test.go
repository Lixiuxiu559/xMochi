package app_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/app"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func writeJSONMapAtomic(t *testing.T, p string, m map[string]any, perm os.FileMode) {
	t.Helper()
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	tmp := p + ".tmp-r3"
	writeFile(t, tmp, string(b)+"\n", perm)
	if err := os.Rename(tmp, p); err != nil {
		t.Fatal(err)
	}
}

func rewriteTrustAtomic(t *testing.T, h *harness, mutate func(map[string]any)) {
	t.Helper()
	p := filepath.Join(h.state, "trust.json")
	m := readJSONMap(t, p)
	mutate(m)
	writeJSONMapAtomic(t, p, m, 0o600)
}

func rewriteRegAtomic(t *testing.T, h *harness, mutate func(map[string]any)) {
	t.Helper()
	p := filepath.Join(h.state, "registry", "demo", "approved-local-runner.json")
	m := readJSONMap(t, p)
	mutate(m)
	writeJSONMapAtomic(t, p, m, 0o600)
}

func setCheckArgv(t *testing.T, h *harness, extra []string) {
	t.Helper()
	argv := append([]string{"tools/refund-check"}, extra...)
	rewriteHarnessConfig(t, h, func(m map[string]any) {
		m["checks"].([]any)[0].(map[string]any)["argv"] = argv
	})
	rewriteHarnessTrust(t, h, func(m map[string]any) {
		m["projects"].(map[string]any)["demo"].(map[string]any)["checks"].(map[string]any)["refund"].(map[string]any)["argv"] = argv
	})
}

func listStarted(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, ent := range entries {
		if strings.HasPrefix(ent.Name(), "started-") {
			out = append(out, filepath.Join(dir, ent.Name()))
		}
	}
	sort.Strings(out)
	return out
}

func waitNewBarrier(t *testing.T, dir string, known map[string]bool) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, p := range listStarted(t, dir) {
			if !known[p] {
				known[p] = true
				return p
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for barrier in %s", dir)
	return ""
}

func releaseBarrier(t *testing.T, startedPath string) {
	t.Helper()
	base := filepath.Base(startedPath)
	pid := strings.TrimPrefix(base, "started-")
	dir := filepath.Dir(startedPath)
	writeFile(t, filepath.Join(dir, "release-"+pid), "1\n", 0o600)
}

func waitCheck(t *testing.T, ch <-chan core.CheckOutput) core.CheckOutput {
	t.Helper()
	select {
	case out := <-ch:
		return out
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for check result")
		return core.CheckOutput{}
	}
}

func r3Item(o core.CheckOutput, id string) core.Item {
	for _, it := range o.Items {
		if it.ID == id {
			return it
		}
	}
	return core.Item{}
}

func receiptSealed(h *harness, run, checkID string) bool {
	_, err := os.Stat(filepath.Join(h.state, "sealed", "demo", "approved-local-runner", run, checkID, "receipt.json"))
	return err == nil
}

func TestR3InitialExecutionTrustRevocationBlocksAndDoesNotSeal(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.srcPath, fixedSource, 0o644)
	barrier := t.TempDir()
	setCheckArgv(t, h, []string{"--json", "--log", h.logPath, "--barrier", barrier})
	// Overwrite argv explicitly with barrier-skip=0 (first invocation waits).
	argv := []string{"tools/refund-check", "--json", "--log", h.logPath, "--barrier", barrier, "--barrier-skip", "0"}
	rewriteHarnessConfig(t, h, func(m map[string]any) {
		m["checks"].([]any)[0].(map[string]any)["argv"] = argv
	})
	rewriteHarnessTrust(t, h, func(m map[string]any) {
		m["projects"].(map[string]any)["demo"].(map[string]any)["checks"].(map[string]any)["refund"].(map[string]any)["argv"] = argv
	})
	known := map[string]bool{}
	done := make(chan core.CheckOutput, 1)
	go func() { done <- h.check(app.CheckRequest{Mode: "full"}) }()
	waitNewBarrier(t, barrier, known)
	if err := os.Remove(filepath.Join(h.state, "trust.json")); err != nil {
		t.Fatal(err)
	}
	releasePath := listStarted(t, barrier)[0]
	releaseBarrier(t, releasePath)
	out := waitCheck(t, done)
	if out.Exit != 2 || out.Status != "incomplete" {
		t.Fatalf("initial execution trust removal must block: %+v", out)
	}
	it := out.Items[0]
	if !it.Required || it.State != "incomplete" || it.Source != "none" || it.Reason == nil || *it.Reason != "untrusted_command" {
		t.Fatalf("trust removed item wrong: %+v", it)
	}
	if h.logLines() != 1 {
		t.Fatalf("expected one native execution, got %d", h.logLines())
	}
	if receiptSealed(h, out.Run, "refund") {
		t.Fatal("trust invalid item must not leave a sealed receipt")
	}
}

func TestR3AuthUnchangedControlPassesAndSeals(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.srcPath, fixedSource, 0o644)
	barrier := t.TempDir()
	argv := []string{"tools/refund-check", "--json", "--log", h.logPath, "--barrier", barrier, "--barrier-skip", "0"}
	rewriteHarnessConfig(t, h, func(m map[string]any) { m["checks"].([]any)[0].(map[string]any)["argv"] = argv })
	rewriteHarnessTrust(t, h, func(m map[string]any) {
		m["projects"].(map[string]any)["demo"].(map[string]any)["checks"].(map[string]any)["refund"].(map[string]any)["argv"] = argv
	})
	known := map[string]bool{}
	done := make(chan core.CheckOutput, 1)
	go func() { done <- h.check(app.CheckRequest{Mode: "full"}) }()
	started := waitNewBarrier(t, barrier, known)
	releaseBarrier(t, started)
	out := waitCheck(t, done)
	if out.Exit != 0 || out.Status != "pass" || out.Items[0].State != "clean" || out.Items[0].Source != "executed" {
		t.Fatalf("authorization unchanged control failed: %+v", out)
	}
	if h.logLines() != 1 || !receiptSealed(h, out.Run, "refund") {
		t.Fatalf("control should seal valid receipt: log=%d sealed=%v", h.logLines(), receiptSealed(h, out.Run, "refund"))
	}
}

type barrierTwoCheck struct {
	h             *harness
	refundBarrier string
	gateBarrier   string
	gateControl   string
	gateLog       string
	firstRun      string
}

func newBarrierTwoCheck(t *testing.T) *barrierTwoCheck {
	h := newHarness(t)
	writeFile(t, h.srcPath, fixedSource, 0o644)
	b := &barrierTwoCheck{
		h: h, refundBarrier: t.TempDir(), gateBarrier: t.TempDir(),
		gateControl: filepath.Join(t.TempDir(), "gate-control.txt"),
		gateLog:     filepath.Join(t.TempDir(), "gate.log"),
	}
	writeFile(t, b.gateControl, "duplicate\n", 0o600)
	refundArgv := []string{"tools/refund-check", "--json", "--log", h.logPath, "--barrier", b.refundBarrier, "--barrier-skip", "1"}
	gateArgv := []string{"tools/refund-check", "--json", "--log", b.gateLog, "--control", b.gateControl, "--barrier", b.gateBarrier, "--barrier-skip", "1"}
	rewriteHarnessConfig(t, h, func(m map[string]any) {
		checks := m["checks"].([]any)
		base := checks[0].(map[string]any)
		base["argv"] = refundArgv
		gate := map[string]any{}
		for k, v := range base {
			gate[k] = v
		}
		gate["id"] = "z-gate"
		gate["required"] = false
		gate["argv"] = gateArgv
		m["checks"] = append(checks, gate)
	})
	rewriteHarnessTrust(t, h, func(m map[string]any) {
		checks := m["projects"].(map[string]any)["demo"].(map[string]any)["checks"].(map[string]any)
		base := checks["refund"].(map[string]any)
		base["argv"] = refundArgv
		gate := map[string]any{}
		for k, v := range base {
			gate[k] = v
		}
		gate["argv"] = gateArgv
		checks["z-gate"] = gate
	})
	rewriteHarnessReg(t, h, func(m map[string]any) { m["checks"] = []any{"refund", "z-gate"} })
	return b
}

func (b *barrierTwoCheck) firstRunSeed(t *testing.T) {
	t.Helper()
	out := b.h.check(app.CheckRequest{Mode: "full"})
	if out.Exit != 0 || out.Status != "pass" {
		t.Fatalf("seed run failed: %+v", out)
	}
	b.firstRun = out.Run
	ref := out.Items[0]
	if ref.ID != "refund" || ref.Source != "executed" || ref.State != "clean" {
		t.Fatalf("seed refund wrong: %+v", ref)
	}
	if b.h.logLines() != 1 {
		t.Fatalf("seed refund log = %d", b.h.logLines())
	}
	writeFile(t, b.gateControl, "clean\n", 0o600)
}

func TestR3TrustRevokedBeforeRetryBlocksWithoutRetry(t *testing.T) {
	b := newBarrierTwoCheck(t)
	b.firstRunSeed(t)
	h := b.h
	// Revoke first source run and remove trust while the gate still runs,
	// before the automatic retry can start.
	gateKnown := map[string]bool{}
	for _, p := range listStarted(t, b.gateBarrier) {
		gateKnown[p] = true
	}
	done := make(chan core.CheckOutput, 1)
	go func() { done <- h.check(app.CheckRequest{Mode: "full"}) }()
	gateStarted := waitNewBarrier(t, b.gateBarrier, gateKnown)
	rewriteRegAtomic(t, h, func(m map[string]any) {
		m["revokedRuns"] = append(m["revokedRuns"].([]any), b.firstRun)
	})
	if err := os.Remove(filepath.Join(h.state, "trust.json")); err != nil {
		t.Fatal(err)
	}
	releaseBarrier(t, gateStarted)
	out := waitCheck(t, done)
	if out.Exit != 2 || out.Status != "incomplete" {
		t.Fatalf("trust removed before retry must block: %+v", out)
	}
	if h.logLines() != 1 {
		t.Fatalf("no retry should start when trust is already gone: log=%d", h.logLines())
	}
	for _, it := range out.Items {
		if it.ID == "refund" && (!it.Required || it.State != "incomplete" || it.Reason == nil || (*it.Reason != "untrusted_command" && *it.Reason != "stale_report")) {
			t.Fatalf("refund before-retry item wrong: %+v", it)
		}
	}
	if receiptSealed(h, out.Run, "refund") || receiptSealed(h, out.Run, "z-gate") {
		t.Fatal("no receipt may be sealed when trust is revoked before retry")
	}
}

func TestR3TrustRevokedAfterRetryStartsBlocksAndDoesNotSeal(t *testing.T) {
	b := newBarrierTwoCheck(t)
	b.firstRunSeed(t)
	h := b.h
	gateKnown := map[string]bool{}
	for _, p := range listStarted(t, b.gateBarrier) {
		gateKnown[p] = true
	}
	refundKnown := map[string]bool{}
	for _, p := range listStarted(t, b.refundBarrier) {
		refundKnown[p] = true
	}
	done := make(chan core.CheckOutput, 1)
	go func() { done <- h.check(app.CheckRequest{Mode: "full"}) }()
	gateStarted := waitNewBarrier(t, b.gateBarrier, gateKnown)
	rewriteRegAtomic(t, h, func(m map[string]any) {
		m["revokedRuns"] = append(m["revokedRuns"].([]any), b.firstRun)
	})
	releaseBarrier(t, gateStarted)
	retryStarted := waitNewBarrier(t, b.refundBarrier, refundKnown)
	if h.logLines() != 2 {
		t.Fatalf("retry should be running (log=%d)", h.logLines())
	}
	if err := os.Remove(filepath.Join(h.state, "trust.json")); err != nil {
		t.Fatal(err)
	}
	releaseBarrier(t, retryStarted)
	out := waitCheck(t, done)
	if out.Exit != 2 || out.Status != "incomplete" {
		t.Fatalf("trust removed during automatic retry must block: %+v", out)
	}
	ref := r3Item(out, "refund")
	if !ref.Required || ref.State != "incomplete" || ref.Source != "none" || ref.Reason == nil || *ref.Reason != "untrusted_command" {
		t.Fatalf("retried refund item wrong: %+v", ref)
	}
	if h.logLines() != 2 {
		t.Fatalf("bounded retry should execute exactly once more: log=%d", h.logLines())
	}
	if receiptSealed(h, out.Run, "refund") || receiptSealed(h, out.Run, "z-gate") {
		t.Fatal("revoked-trust retry must not publish a reusable receipt")
	}
	// Subsequent check without trust stays blocked and does not reuse old receipt.
	next := h.check(app.CheckRequest{Mode: "full"})
	if next.Exit != 2 || next.Items[0].Source == "reused" {
		t.Fatalf("subsequent check after trust removal must not pass/reuse: %+v", next)
	}
}

func TestR3RegistrationInvalidAfterRetryIsBounded(t *testing.T) {
	b := newBarrierTwoCheck(t)
	b.firstRunSeed(t)
	h := b.h
	gateKnown := map[string]bool{}
	for _, p := range listStarted(t, b.gateBarrier) {
		gateKnown[p] = true
	}
	refundKnown := map[string]bool{}
	for _, p := range listStarted(t, b.refundBarrier) {
		refundKnown[p] = true
	}
	done := make(chan core.CheckOutput, 1)
	go func() { done <- h.check(app.CheckRequest{Mode: "full"}) }()
	gateStarted := waitNewBarrier(t, b.gateBarrier, gateKnown)
	rewriteRegAtomic(t, h, func(m map[string]any) {
		m["revokedRuns"] = append(m["revokedRuns"].([]any), b.firstRun)
	})
	releaseBarrier(t, gateStarted)
	retryStarted := waitNewBarrier(t, b.refundBarrier, refundKnown)
	// Registration invalidates again while the automatic retry is running.
	rewriteRegAtomic(t, h, func(m map[string]any) {
		m["enabled"] = false
	})
	releaseBarrier(t, retryStarted)
	out := waitCheck(t, done)
	if out.Exit != 2 || out.Status != "incomplete" {
		t.Fatalf("registration invalid after retry must block: %+v", out)
	}
	ref := r3Item(out, "refund")
	if !ref.Required || ref.State != "incomplete" || ref.Source != "none" || ref.Reason == nil || *ref.Reason != "stale_report" {
		t.Fatalf("registration invalid after retry item wrong: %+v", ref)
	}
	if h.logLines() != 2 {
		t.Fatalf("retry must be bounded to one additional execution: log=%d", h.logLines())
	}
	if receiptSealed(h, out.Run, "refund") {
		t.Fatal("invalid registration must not leave a sealed receipt")
	}
}

func TestR3DynamicRequiredTighteningUpdatesItem(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.srcPath, fixedSource, 0o644)
	barrier := t.TempDir()
	argv := []string{"tools/refund-check", "--json", "--log", h.logPath, "--barrier", barrier, "--barrier-skip", "0"}
	rewriteHarnessConfig(t, h, func(m map[string]any) {
		chk := m["checks"].([]any)[0].(map[string]any)
		chk["required"] = false
		chk["argv"] = argv
	})
	rewriteHarnessTrust(t, h, func(m map[string]any) {
		m["projects"].(map[string]any)["demo"].(map[string]any)["checks"].(map[string]any)["refund"].(map[string]any)["argv"] = argv
	})
	known := map[string]bool{}
	done := make(chan core.CheckOutput, 1)
	go func() { done <- h.check(app.CheckRequest{Mode: "full"}) }()
	started := waitNewBarrier(t, barrier, known)
	// Protected policy promotes the running check to required before it finishes.
	rewriteTrustAtomic(t, h, func(m map[string]any) {
		m["projects"].(map[string]any)["demo"].(map[string]any)["checks"].(map[string]any)["refund"].(map[string]any)["required"] = true
	})
	releaseBarrier(t, started)
	out := waitCheck(t, done)
	if out.Exit != 2 || out.Status != "incomplete" {
		t.Fatalf("dynamic required tightening must block: %+v", out)
	}
	it := out.Items[0]
	if !it.Required || it.State != "incomplete" || it.Source != "none" || it.Reason == nil || *it.Reason != "untrusted_command" {
		t.Fatalf("dynamic required item output wrong: %+v", it)
	}
	if h.logLines() != 1 {
		t.Fatalf("dynamic required should not re-execute: log=%d", h.logLines())
	}
	if receiptSealed(h, out.Run, "refund") {
		t.Fatal("dynamic required invalidation must not seal receipt")
	}
}

func TestR3StagedMidRunIndexChangeBlocksWithoutReceipt(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.srcPath, fixedSource, 0o644)
	barrier := t.TempDir()
	argv := []string{"tools/refund-check", "--json", "--log", h.logPath, "--barrier", barrier, "--barrier-skip", "0"}
	rewriteHarnessConfig(t, h, func(m map[string]any) {
		chk := m["checks"].([]any)[0].(map[string]any)
		chk["tests"] = false
		chk["argv"] = argv
	})
	rewriteHarnessTrust(t, h, func(m map[string]any) {
		m["projects"].(map[string]any)["demo"].(map[string]any)["checks"].(map[string]any)["refund"].(map[string]any)["argv"] = argv
	})
	runGit(t, h.root, "add", "-A")
	known := map[string]bool{}
	done := make(chan core.CheckOutput, 1)
	go func() { done <- h.check(app.CheckRequest{Mode: "staged"}) }()
	started := waitNewBarrier(t, barrier, known)
	// Change the staged config and source index generation while the tool runs.
	rewriteHarnessConfig(t, h, func(m map[string]any) {
		m["checks"].([]any)[0].(map[string]any)["tests"] = true
	})
	runGit(t, h.root, "add", ".xmochi/project.json")
	releaseBarrier(t, started)
	out := waitCheck(t, done)
	if out.Exit != 2 || out.Status != "incomplete" {
		t.Fatalf("mid-run index change must block: %+v", out)
	}
	it := out.Items[0]
	if it.State != "incomplete" || it.Reason == nil || *it.Reason != "input_changed" {
		t.Fatalf("mid-run index change item wrong: %+v", it)
	}
	if h.logLines() != 1 {
		t.Fatalf("native run count = %d", h.logLines())
	}
	if receiptSealed(h, out.Run, "refund") {
		t.Fatal("mid-run index change must not leave a sealed receipt")
	}
}
