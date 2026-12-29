package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lixiuxiu559/xMochi/internal/app"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

type r4CheckSpec struct {
	ID       string
	Required bool
	Extra    []string
}

func r4Lines(t *testing.T, p string) int {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		return 0
	}
	s := strings.TrimSpace(string(b))
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}

func setupR4Checks(t *testing.T, h *harness, specs []r4CheckSpec) map[string]string {
	t.Helper()
	logDir := t.TempDir()
	cfgRoot := readJSONMap(t, h.cfgPath)
	baseCheck := cfgRoot["checks"].([]any)[0].(map[string]any)
	trustRoot := readJSONMap(t, filepath.Join(h.state, "trust.json"))
	basePolicy := trustRoot["projects"].(map[string]any)["demo"].(map[string]any)["checks"].(map[string]any)["refund"].(map[string]any)
	var checks []any
	policyChecks := map[string]any{}
	logs := map[string]string{}
	var ids []any
	for _, sp := range specs {
		logPath := filepath.Join(logDir, sp.ID+".log")
		logs[sp.ID] = logPath
		argv := append([]string{"tools/refund-check", "--json", "--log", logPath}, sp.Extra...)
		chk := map[string]any{}
		for k, v := range baseCheck {
			chk[k] = v
		}
		chk["id"] = sp.ID
		chk["required"] = sp.Required
		chk["argv"] = argv
		checks = append(checks, chk)
		pol := map[string]any{}
		for k, v := range basePolicy {
			pol[k] = v
		}
		pol["argv"] = argv
		policyChecks[sp.ID] = pol
		ids = append(ids, sp.ID)
	}
	cfgRoot["checks"] = checks
	writeJSONMap(t, h.cfgPath, cfgRoot, 0o644)
	trustRoot["projects"].(map[string]any)["demo"].(map[string]any)["checks"] = policyChecks
	writeJSONMapAtomic(t, filepath.Join(h.state, "trust.json"), trustRoot, 0o600)
	rewriteHarnessReg(t, h, func(m map[string]any) { m["checks"] = ids })
	return logs
}

func TestR4Case02RevokeBeforeQueuedFirstLaunchDeniesSecond(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.srcPath, fixedSource, 0o644)
	gateBarrier := t.TempDir()
	logs := setupR4Checks(t, h, []r4CheckSpec{
		{ID: "a-gate", Required: true, Extra: []string{"--barrier", gateBarrier, "--barrier-skip", "0"}},
		{ID: "refund", Required: true},
	})
	trustPath := filepath.Join(h.state, "trust.json")
	origTrust := mustReadFile(t, trustPath)
	known := map[string]bool{}
	done := make(chan core.CheckOutput, 1)
	go func() { done <- h.check(app.CheckRequest{Mode: "full"}) }()
	startedGate := waitNewBarrier(t, gateBarrier, known)
	// First queued item is gated inside its native process; revoke trust before
	// the second queued item reaches its launch boundary.
	if err := os.Remove(trustPath); err != nil {
		t.Fatal(err)
	}
	releaseBarrier(t, startedGate)
	out := waitCheck(t, done)
	if out.Exit != 2 || out.Status != "incomplete" {
		t.Fatalf("CASE02 must exit incomplete/2: %+v", out)
	}
	for _, id := range []string{"a-gate", "refund"} {
		it := r3Item(out, id)
		if !it.Required || it.State != "incomplete" || it.Source != "none" || it.Reason == nil || *it.Reason != "untrusted_command" {
			t.Fatalf("CASE02 item %s wrong: %+v", id, it)
		}
	}
	if r4Lines(t, logs["a-gate"]) != 1 || r4Lines(t, logs["refund"]) != 0 {
		t.Fatalf("CASE02 counts must be a-gate=1 refund=0, got %d/%d", r4Lines(t, logs["a-gate"]), r4Lines(t, logs["refund"]))
	}
	if receiptSealed(h, out.Run, "a-gate") || receiptSealed(h, out.Run, "refund") {
		t.Fatal("CASE02 must not seal current run receipts")
	}
	// Restore trust: next run executes both once and seals; following run reuses.
	writeFile(t, trustPath, string(origTrust), 0o600)
	nextDone := make(chan core.CheckOutput, 1)
	go func() { nextDone <- h.check(app.CheckRequest{Mode: "full"}) }()
	restoredGate := waitNewBarrier(t, gateBarrier, known)
	releaseBarrier(t, restoredGate)
	next := waitCheck(t, nextDone)
	if next.Exit != 0 || next.Status != "pass" {
		t.Fatalf("CASE02 restored run failed: %+v", next)
	}
	for _, id := range []string{"a-gate", "refund"} {
		it := r3Item(next, id)
		if it.State != "clean" || it.Source != "executed" || !receiptSealed(h, next.Run, id) {
			t.Fatalf("CASE02 restored item %s wrong: %+v", id, it)
		}
	}
	if r4Lines(t, logs["a-gate"]) != 2 || r4Lines(t, logs["refund"]) != 1 {
		t.Fatalf("CASE02 restored counts must be 2/1, got %d/%d", r4Lines(t, logs["a-gate"]), r4Lines(t, logs["refund"]))
	}
	reuse := h.check(app.CheckRequest{Mode: "full"})
	if reuse.Exit != 0 || reuse.Status != "pass" {
		t.Fatalf("CASE02 reuse failed: %+v", reuse)
	}
	for _, id := range []string{"a-gate", "refund"} {
		it := r3Item(reuse, id)
		if it.Source != "reused" || it.Receipt == nil || *it.Receipt != next.Run+"/"+id {
			t.Fatalf("CASE02 reuse item %s wrong: %+v", id, it)
		}
	}
	if r4Lines(t, logs["a-gate"]) != 2 || r4Lines(t, logs["refund"]) != 1 {
		t.Fatal("CASE02 reuse must not add invocations")
	}
}

type r4MultiFixture struct {
	h         *harness
	logs      map[string]string
	aBarrier  string
	zBarrier  string
	zControl  string
	seedRun   string
	trustPath string
	origTrust []byte
}

func newR4MultiFixture(t *testing.T) *r4MultiFixture {
	h := newHarness(t)
	writeFile(t, h.srcPath, fixedSource, 0o644)
	zControl := filepath.Join(t.TempDir(), "z-control.txt")
	writeFile(t, zControl, "duplicate\n", 0o600)
	aBarrier := t.TempDir()
	zBarrier := t.TempDir()
	logs := setupR4Checks(t, h, []r4CheckSpec{
		{ID: "a-refund", Required: true, Extra: []string{"--barrier", aBarrier, "--barrier-skip", "1"}},
		{ID: "b-refund", Required: true},
		{ID: "z-gate", Required: false, Extra: []string{"--control", zControl, "--barrier", zBarrier, "--barrier-skip", "1"}},
	})
	f := &r4MultiFixture{h: h, logs: logs, aBarrier: aBarrier, zBarrier: zBarrier, zControl: zControl}
	f.trustPath = filepath.Join(h.state, "trust.json")
	f.origTrust = mustReadFile(t, f.trustPath)
	seed := h.check(app.CheckRequest{Mode: "full"})
	if seed.Exit != 0 || seed.Status != "pass" {
		t.Fatalf("seed run failed: %+v", seed)
	}
	f.seedRun = seed.Run
	for _, id := range []string{"a-refund", "b-refund"} {
		it := r3Item(seed, id)
		if it.State != "clean" || it.Source != "executed" || !receiptSealed(h, seed.Run, id) {
			t.Fatalf("seed item %s wrong: %+v", id, it)
		}
	}
	if r3Item(seed, "z-gate").Reason == nil || *r3Item(seed, "z-gate").Reason != "duplicate_key" {
		t.Fatalf("seed z-gate should be duplicate incomplete: %+v", r3Item(seed, "z-gate"))
	}
	if r4Lines(t, logs["a-refund"]) != 1 || r4Lines(t, logs["b-refund"]) != 1 || r4Lines(t, logs["z-gate"]) != 1 {
		t.Fatalf("seed counts wrong: %d/%d/%d", r4Lines(t, logs["a-refund"]), r4Lines(t, logs["b-refund"]), r4Lines(t, logs["z-gate"]))
	}
	writeFile(t, zControl, "clean\n", 0o600)
	return f
}

func (f *r4MultiFixture) startSecondWithGate(t *testing.T) (chan core.CheckOutput, map[string]bool, map[string]bool) {
	t.Helper()
	zKnown := map[string]bool{}
	for _, p := range listStarted(t, f.zBarrier) {
		zKnown[p] = true
	}
	aKnown := map[string]bool{}
	for _, p := range listStarted(t, f.aBarrier) {
		aKnown[p] = true
	}
	done := make(chan core.CheckOutput, 1)
	go func() { done <- f.h.check(app.CheckRequest{Mode: "full"}) }()
	zStarted := waitNewBarrier(t, f.zBarrier, zKnown)
	// Both source receipts were already consumed before z-gate started; revoke
	// their source run while z-gate is gated.
	rewriteRegAtomic(t, f.h, func(m map[string]any) {
		m["revokedRuns"] = append(m["revokedRuns"].([]any), f.seedRun)
	})
	releaseBarrier(t, zStarted)
	return done, aKnown, zKnown
}

func TestR4Case08RevokeDuringFirstRetryDeniesSecondRetryLaunch(t *testing.T) {
	f := newR4MultiFixture(t)
	done, aKnown, _ := f.startSecondWithGate(t)
	aRetryStarted := waitNewBarrier(t, f.aBarrier, aKnown)
	if r4Lines(t, f.logs["a-refund"]) != 2 {
		t.Fatalf("a-refund retry should be running (count=%d)", r4Lines(t, f.logs["a-refund"]))
	}
	// Revoke trust while the first automatic retry is gated and before the
	// second automatic retry reaches its launch boundary.
	if err := os.Remove(f.trustPath); err != nil {
		t.Fatal(err)
	}
	releaseBarrier(t, aRetryStarted)
	out := waitCheck(t, done)
	if out.Exit != 2 || out.Status != "incomplete" {
		t.Fatalf("CASE08 must exit incomplete/2: %+v", out)
	}
	for _, id := range []string{"a-refund", "b-refund"} {
		it := r3Item(out, id)
		if !it.Required || it.State != "incomplete" || it.Source != "none" || it.Reason == nil || *it.Reason != "untrusted_command" {
			t.Fatalf("CASE08 item %s wrong: %+v", id, it)
		}
	}
	if r4Lines(t, f.logs["a-refund"]) != 2 || r4Lines(t, f.logs["b-refund"]) != 1 {
		t.Fatalf("CASE08 counts must be a=2 b=1, got %d/%d", r4Lines(t, f.logs["a-refund"]), r4Lines(t, f.logs["b-refund"]))
	}
	for _, id := range []string{"a-refund", "b-refund", "z-gate"} {
		if receiptSealed(f.h, out.Run, id) {
			t.Fatalf("CASE08 must not seal %s", id)
		}
	}
	// Restore trust, let the next run execute and seal both required checks,
	// then reuse the new run without new invocations.
	writeFile(t, f.trustPath, string(f.origTrust), 0o600)
	aKnownNext := map[string]bool{}
	for _, p := range listStarted(t, f.aBarrier) {
		aKnownNext[p] = true
	}
	zKnown := map[string]bool{}
	for _, p := range listStarted(t, f.zBarrier) {
		zKnown[p] = true
	}
	done2 := make(chan core.CheckOutput, 1)
	go func() { done2 <- f.h.check(app.CheckRequest{Mode: "full"}) }()
	aStartedNext := waitNewBarrier(t, f.aBarrier, aKnownNext)
	releaseBarrier(t, aStartedNext)
	zStarted := waitNewBarrier(t, f.zBarrier, zKnown)
	releaseBarrier(t, zStarted)
	next := waitCheck(t, done2)
	if next.Exit != 0 || next.Status != "pass" {
		t.Fatalf("CASE08 restored run failed: %+v", next)
	}
	for _, id := range []string{"a-refund", "b-refund"} {
		it := r3Item(next, id)
		if it.State != "clean" || it.Source != "executed" || !receiptSealed(f.h, next.Run, id) {
			t.Fatalf("CASE08 restored item %s wrong: %+v", id, it)
		}
	}
	if r4Lines(t, f.logs["a-refund"]) != 3 || r4Lines(t, f.logs["b-refund"]) != 2 {
		t.Fatalf("CASE08 restored counts wrong: %d/%d", r4Lines(t, f.logs["a-refund"]), r4Lines(t, f.logs["b-refund"]))
	}
	reuse := f.h.check(app.CheckRequest{Mode: "full"})
	if reuse.Exit != 0 || reuse.Status != "pass" {
		t.Fatalf("CASE08 reuse failed: %+v", reuse)
	}
	for _, id := range []string{"a-refund", "b-refund"} {
		it := r3Item(reuse, id)
		if it.Source != "reused" || it.Receipt == nil || *it.Receipt != next.Run+"/"+id {
			t.Fatalf("CASE08 reuse item %s wrong: %+v", id, it)
		}
	}
	if r4Lines(t, f.logs["a-refund"]) != 3 || r4Lines(t, f.logs["b-refund"]) != 2 {
		t.Fatal("CASE08 reuse must not add invocations")
	}
}

func TestR4StableAutomaticRetryAndStableInitialQueue(t *testing.T) {
	// Stable automatic retry control: both required checks are re-executed once
	// and sealed; the next run reuses without invocation.
	f := newR4MultiFixture(t)
	done, aKnown, _ := f.startSecondWithGate(t)
	aStarted := waitNewBarrier(t, f.aBarrier, aKnown)
	releaseBarrier(t, aStarted)
	retried := waitCheck(t, done)
	if retried.Exit != 0 || retried.Status != "pass" {
		t.Fatalf("stable retry control should pass: %+v", retried)
	}
	for _, id := range []string{"a-refund", "b-refund"} {
		it := r3Item(retried, id)
		if it.State != "clean" || it.Source != "executed" || !receiptSealed(f.h, retried.Run, id) {
			t.Fatalf("stable retry item %s wrong: %+v", id, it)
		}
	}
	if r4Lines(t, f.logs["a-refund"]) != 2 || r4Lines(t, f.logs["b-refund"]) != 2 {
		t.Fatalf("stable retry counts must be 2/2, got %d/%d", r4Lines(t, f.logs["a-refund"]), r4Lines(t, f.logs["b-refund"]))
	}
	reuse := f.h.check(app.CheckRequest{Mode: "full"})
	if reuse.Exit != 0 || reuse.Status != "pass" {
		t.Fatalf("stable retry reuse failed: %+v", reuse)
	}
	for _, id := range []string{"a-refund", "b-refund"} {
		it := r3Item(reuse, id)
		if it.Source != "reused" || it.Receipt == nil || *it.Receipt != retried.Run+"/"+id {
			t.Fatalf("stable reuse item %s wrong: %+v", id, it)
		}
	}
	if r4Lines(t, f.logs["a-refund"]) != 2 || r4Lines(t, f.logs["b-refund"]) != 2 {
		t.Fatal("stable retry reuse must not add invocations")
	}

	// Stable initial queue control: two required checks each run once and seal.
	h := newHarness(t)
	writeFile(t, h.srcPath, fixedSource, 0o644)
	logs := setupR4Checks(t, h, []r4CheckSpec{{ID: "a-gate", Required: true}, {ID: "refund", Required: true}})
	first := h.check(app.CheckRequest{Mode: "full"})
	if first.Exit != 0 || first.Status != "pass" {
		t.Fatalf("stable initial queue should pass: %+v", first)
	}
	for _, id := range []string{"a-gate", "refund"} {
		it := r3Item(first, id)
		if it.State != "clean" || it.Source != "executed" || !receiptSealed(h, first.Run, id) {
			t.Fatalf("stable initial item %s wrong: %+v", id, it)
		}
	}
	if r4Lines(t, logs["a-gate"]) != 1 || r4Lines(t, logs["refund"]) != 1 {
		t.Fatalf("stable initial counts wrong: %d/%d", r4Lines(t, logs["a-gate"]), r4Lines(t, logs["refund"]))
	}
	reuse2 := h.check(app.CheckRequest{Mode: "full"})
	if reuse2.Exit != 0 || reuse2.Status != "pass" {
		t.Fatalf("stable initial reuse failed: %+v", reuse2)
	}
	for _, id := range []string{"a-gate", "refund"} {
		it := r3Item(reuse2, id)
		if it.Source != "reused" || it.Receipt == nil || *it.Receipt != first.Run+"/"+id {
			t.Fatalf("stable initial reuse item %s wrong: %+v", id, it)
		}
	}
	if r4Lines(t, logs["a-gate"]) != 1 || r4Lines(t, logs["refund"]) != 1 {
		t.Fatal("stable initial reuse must not add invocations")
	}
}
