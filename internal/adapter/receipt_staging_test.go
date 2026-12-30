package adapter

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func stagingTestFixture(t *testing.T) (*Env, *core.Registration, *core.Receipt, []byte, []byte) {
	t.Helper()
	base := canonicalTempBase(t)
	state := filepath.Join(base, "state")
	env := &Env{Cwd: base, StateDir: state, CacheDir: filepath.Join(base, "cache"), Clock: func() time.Time {
		return time.Date(2026, 12, 29, 8, 0, 1, 0, time.UTC)
	}}
	if err := env.EnsureStateDir(); err != nil {
		t.Fatal(err)
	}
	mode := "100644"
	dig := core.DigestBytes([]byte("content\n"))
	in := core.LogicalInput{
		Profile: "p", Project: "repro", Module: "m", Check: "local", Analysis: "Java", Rule: "r", Version: "1",
		RuleDigest: strings.Repeat("a", 64), Argv: []string{"tool"}, Tool: "t", Adapter: "a",
		EnvironmentDigest: strings.Repeat("0", 64), DependencyDigest: strings.Repeat("0", 64),
		Mode: "full", Changes: []string{}, Objects: []string{"src/a.txt"}, Tests: []string{},
		Files:  []core.InputFile{{Path: "src/a.txt", Kind: "file", Mode: &mode, ContentDigest: &dig}},
		Report: "json-v1", Required: true, Severity: "error", FindingExits: []int{1},
		Attachments: []core.AttachmentReq{}, Metrics: []core.MetricReq{},
	}
	inputRaw, err := core.EncodeInput(in)
	if err != nil {
		t.Fatal(err)
	}
	reportRaw := []byte(`{"schema":1,"complete":true,"analysis":"Java","rule":"r","version":"1","tool":"tool@1","environment":[],"covered":["src/a.txt"],"total":0,"findings":[],"metrics":[]}`)
	reg := &core.Registration{Schema: 1, Project: "repro", Producer: "prod", Generation: 1, Enabled: true, Checks: []string{"local"}, Profile: "p", MaxAgeSeconds: 3600, RevokedRuns: []string{}}
	rc := &core.Receipt{
		Schema: 1, Project: "repro", Run: "r1", Check: "local", Module: "m", Analysis: "Java", Rule: "r", Version: "1",
		Input: core.DigestBytes(inputRaw), Tool: "tool@1", Producer: "prod", Generation: 1, Profile: "p",
		Started: "2026-12-29T08:00:00Z", Finished: "2026-12-29T08:00:01Z", ChildExit: 0, Complete: true, Report: "report.json",
	}
	t.Cleanup(func() {
		_ = filepath.Walk(state, func(p string, info os.FileInfo, err error) error {
			if err != nil || info == nil || info.Mode()&os.ModeSymlink != 0 {
				return nil
			}
			if info.IsDir() {
				_ = os.Chmod(p, 0o700)
			} else {
				_ = os.Chmod(p, 0o600)
			}
			return nil
		})
	})
	return env, reg, rc, inputRaw, reportRaw
}

func TestReceiptStagingHiddenAtomicAndReuse(t *testing.T) {
	env, reg, rc, inputRaw, reportRaw := stagingTestFixture(t)
	token, err := env.StageReceipt("repro", "prod", reg, rc, inputRaw, reportRaw, nil)
	if err != nil || token == "" || !SafeSegment(token) {
		t.Fatalf("stage failed: token=%q err=%v", token, err)
	}
	stagedDir := filepath.Join(env.StateDir, "receipt-staging", token)
	if _, err := os.Stat(filepath.Join(stagedDir, "receipt.json")); err != nil {
		t.Fatalf("staged files missing: %v", err)
	}
	if dirs, derr := env.ScanSealedCandidates("repro", "prod"); derr != nil || len(dirs) != 0 {
		t.Fatalf("staged receipt discoverable before commit: %v err=%v", dirs, derr)
	}
	finalDir := filepath.Join(env.SealedRoot("repro", "prod"), "r1", "local")
	if _, lerr := env.LocateCandidate("repro", "prod", finalDir); lerr == nil {
		t.Fatal("final path accepted before commit")
	}
	if _, lerr := env.LocateCandidate("repro", "prod", stagedDir); lerr == nil {
		t.Fatal("staging path accepted by reuse lookup")
	}
	dir, err := env.CommitStagedReceipt(token)
	if err != nil {
		t.Fatalf("commit failed: %v", err)
	}
	if dir != finalDir {
		t.Fatalf("committed dir = %q, want %q", dir, finalDir)
	}
	dirs, err := env.ScanSealedCandidates("repro", "prod")
	if err != nil || len(dirs) != 1 || dirs[0] != finalDir {
		t.Fatalf("published discovery wrong: dirs=%v err=%v", dirs, err)
	}
	located, err := env.LocateCandidate("repro", "prod", finalDir)
	if err != nil || located != finalDir {
		t.Fatalf("published reuse lookup wrong: dir=%q err=%v", located, err)
	}
	ev, xe := env.VerifyReceiptStructure("repro", "prod", reg, finalDir, time.Date(2026, 12, 29, 8, 0, 1, 0, time.UTC))
	if xe != nil || ev == nil || ev.Receipt.Run != "r1" || len(ev.ReportRaw) != len(reportRaw) {
		t.Fatalf("published receipt verification failed: ev=%+v xe=%v", ev, xe)
	}
	if _, err := os.Stat(stagedDir); !os.IsNotExist(err) {
		t.Fatalf("staged directory still present after commit: %v", err)
	}
}

func TestReceiptStagingCleanupRejectsLinksWithoutFollowing(t *testing.T) {
	env, reg, rc, inputRaw, reportRaw := stagingTestFixture(t)
	token, err := env.StageReceipt("repro", "prod", reg, rc, inputRaw, reportRaw, nil)
	if err != nil {
		t.Fatal(err)
	}
	stagedDir := filepath.Join(env.StateDir, "receipt-staging", token)
	targetDir := filepath.Join(env.CacheDir, "outside")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(targetDir, "keep.txt")
	if err := os.WriteFile(target, []byte("KEEP\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o644); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		link := filepath.Join(stagedDir, "link")
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		if err := env.DiscardStagedReceipt(token); err == nil {
			t.Fatal("discard with symlink entry must fail safely")
		}
		fi, err := os.Stat(target)
		if err != nil || fi.Mode().Perm() != 0o644 {
			t.Fatalf("cleanup followed/chmodded symlink target: fi=%v err=%v", fi, err)
		}
		raw, err := os.ReadFile(target)
		if err != nil || string(raw) != "KEEP\n" {
			t.Fatalf("cleanup altered/removed symlink target: %q err=%v", raw, err)
		}
		// The failed staged content must remain invisible to discovery/reuse.
		if dirs, derr := env.ScanSealedCandidates("repro", "prod"); derr != nil || len(dirs) != 0 {
			t.Fatalf("failed staged cleanup became discoverable: %v err=%v", dirs, derr)
		}
		if _, lerr := env.LocateCandidate("repro", "prod", filepath.Join(env.SealedRoot("repro", "prod"), "r1", "local")); lerr == nil {
			t.Fatal("failed staged cleanup accepted as reusable")
		}
		// Remove the link manually and verify normal cleanup succeeds.
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
	}
	if err := env.DiscardStagedReceipt(token); err != nil {
		t.Fatalf("normal discard failed: %v", err)
	}
	if _, err := os.Stat(stagedDir); !os.IsNotExist(err) {
		t.Fatalf("staged dir still exists after discard: %v", err)
	}
	if err := env.DiscardStagedReceipt("missing-token"); err != nil {
		t.Fatalf("missing token discard should be nil: %v", err)
	}
	if err := env.DiscardStagedReceipt("../escape"); err == nil {
		t.Fatal("invalid token discard must fail")
	}
}
