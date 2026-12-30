package adapter

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func driftGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	out, code, stderr, err := runGit(context.Background(), root, nil, args...)
	if err != nil || code != 0 {
		t.Fatalf("git %v failed: err=%v code=%d stderr=%s", args, err, code, stderr)
	}
	return strings.TrimSpace(string(out))
}

func newDriftRepo(t *testing.T) string {
	t.Helper()
	root := canonicalTempBase(t)
	driftGit(t, root, "init", "-q", "--template=")
	driftGit(t, root, "config", "user.email", "drift@example.test")
	driftGit(t, root, "config", "user.name", "Drift Test")
	driftGit(t, root, "config", "commit.gpgsign", "false")
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	driftGit(t, root, "add", "a.txt")
	driftGit(t, root, "commit", "-q", "-m", "initial")
	return root
}

func emptyCommitOn(t *testing.T, root, parent, branchRef, msg string) string {
	t.Helper()
	tree := driftGit(t, root, "rev-parse", parent+"^{tree}")
	oid := driftGit(t, root, "commit-tree", tree, "-p", parent, "-m", msg)
	if branchRef != "" {
		driftGit(t, root, "update-ref", branchRef, oid)
	}
	return oid
}

func TestDetectDriftFixedReferencesSameContent(t *testing.T) {
	t.Run("full HEAD and index state movement", func(t *testing.T) {
		root := newDriftRepo(t)
		res := CaptureInitial(root, &core.Config{}, "full", nil)
		if res.Err != nil || res.Snapshot == nil || res.HeadCommit == "" || res.IndexSig == "" {
			t.Fatalf("full capture missing fixed refs: %+v", res)
		}
		emptyCommitOn(t, root, res.HeadCommit, "HEAD", "same tree")
		dr := DetectDrift(root, res)
		if dr.Err != nil || !dr.RefsChanged || !dr.AllAffected || len(dr.ChangedPaths) != 0 || dr.IndexChanged {
			t.Fatalf("full HEAD same-content movement not detected as ref drift: %+v", dr)
		}

		root2 := newDriftRepo(t)
		res2 := CaptureInitial(root2, &core.Config{}, "full", nil)
		driftGit(t, root2, "update-index", "--chmod=+x", "a.txt")
		dr2 := DetectDrift(root2, res2)
		if dr2.Err != nil || !dr2.IndexChanged || !dr2.AllAffected || len(dr2.ChangedPaths) != 0 || dr2.RefsChanged {
			t.Fatalf("full index state same-content change not detected: %+v", dr2)
		}
	})

	t.Run("staged HEAD same content and unborn to commit", func(t *testing.T) {
		root := newDriftRepo(t)
		if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("staged\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		driftGit(t, root, "add", "a.txt")
		res := CaptureInitial(root, &core.Config{}, "staged", nil)
		if res.Err != nil || res.Snapshot == nil || res.HeadCommit == "" || res.IndexSig == "" {
			t.Fatalf("staged capture missing fixed refs: %+v", res)
		}
		parent := *res.Scope.Base
		emptyCommitOn(t, root, parent, "HEAD", "same tree head move")
		dr := DetectDrift(root, res)
		if dr.Err != nil || !dr.RefsChanged || !dr.AllAffected || len(dr.ChangedPaths) != 0 || dr.IndexChanged {
			t.Fatalf("staged HEAD same-content movement not detected: %+v", dr)
		}

		unborn := canonicalTempBase(t)
		driftGit(t, unborn, "init", "-q", "--template=")
		driftGit(t, unborn, "config", "user.email", "drift@example.test")
		driftGit(t, unborn, "config", "user.name", "Drift Test")
		driftGit(t, unborn, "config", "commit.gpgsign", "false")
		if err := os.WriteFile(filepath.Join(unborn, "a.txt"), []byte("one\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		driftGit(t, unborn, "add", "a.txt")
		ures := CaptureInitial(unborn, &core.Config{}, "staged", nil)
		if ures.Err != nil || ures.BaseKind != "tree" || ures.HeadCommit == "" {
			t.Fatalf("unborn staged capture wrong: %+v", ures)
		}
		driftGit(t, unborn, "commit", "-q", "-m", "first")
		udr := DetectDrift(unborn, ures)
		if udr.Err != nil || !udr.RefsChanged || !udr.AllAffected || len(udr.ChangedPaths) != 0 || udr.IndexChanged {
			t.Fatalf("unborn -> commit same content not detected: %+v", udr)
		}
	})

	t.Run("base baseArg and HEAD same content", func(t *testing.T) {
		root := newDriftRepo(t)
		tag := "refs/tags/review-base"
		baseM := driftGit(t, root, "rev-parse", "HEAD")
		driftGit(t, root, "update-ref", tag, baseM)
		arg := tag
		res := CaptureInitial(root, &core.Config{}, "base", &arg)
		if res.Err != nil || res.Scope.Base == nil || *res.Scope.Base != baseM || res.BaseArgCommit != baseM || res.HeadCommit != baseM {
			t.Fatalf("base capture wrong: %+v", res)
		}
		newN := emptyCommitOn(t, root, baseM, tag, "same tree tag move")
		if newN == baseM {
			t.Fatal("tag move did not create distinct commit")
		}
		dr := DetectDrift(root, res)
		if dr.Err != nil || !dr.RefsChanged || !dr.AllAffected || len(dr.ChangedPaths) != 0 {
			t.Fatalf("base baseArg same-content movement not detected: %+v", dr)
		}

		root2 := newDriftRepo(t)
		base2 := driftGit(t, root2, "rev-parse", "HEAD")
		shaArg := base2
		res2 := CaptureInitial(root2, &core.Config{}, "base", &shaArg)
		emptyCommitOn(t, root2, base2, "HEAD", "same tree head move")
		dr2 := DetectDrift(root2, res2)
		if dr2.Err != nil || !dr2.RefsChanged || !dr2.AllAffected || len(dr2.ChangedPaths) != 0 {
			t.Fatalf("base HEAD same-content movement not detected: %+v", dr2)
		}
	})

	t.Run("incremental target and HEAD same content", func(t *testing.T) {
		root := newDriftRepo(t)
		baseB := driftGit(t, root, "rev-parse", "HEAD")
		driftGit(t, root, "branch", "target", baseB)
		if err := os.WriteFile(filepath.Join(root, "b.txt"), []byte("two\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		driftGit(t, root, "add", "b.txt")
		driftGit(t, root, "commit", "-q", "-m", "head commit")
		cfg := &core.Config{Target: strptr("refs/heads/target")}
		res := CaptureInitial(root, cfg, "incremental", nil)
		if res.Err != nil || res.Scope.Actual == nil || *res.Scope.Actual != "incremental" || res.HeadCommit == "" || res.TargetCommit != baseB {
			t.Fatalf("incremental capture wrong: %+v", res)
		}
		emptyCommitOn(t, root, baseB, "refs/heads/target", "same tree target move")
		dr := DetectDrift(root, res)
		if dr.Err != nil || !dr.RefsChanged || !dr.AllAffected || len(dr.ChangedPaths) != 0 {
			t.Fatalf("incremental target same-content movement not detected: %+v", dr)
		}

		root2 := newDriftRepo(t)
		base2 := driftGit(t, root2, "rev-parse", "HEAD")
		driftGit(t, root2, "branch", "target", base2)
		if err := os.WriteFile(filepath.Join(root2, "b.txt"), []byte("two\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		driftGit(t, root2, "add", "b.txt")
		driftGit(t, root2, "commit", "-q", "-m", "head commit")
		res2 := CaptureInitial(root2, cfg, "incremental", nil)
		head2 := driftGit(t, root2, "rev-parse", "HEAD")
		emptyCommitOn(t, root2, head2, "HEAD", "same tree head move")
		dr2 := DetectDrift(root2, res2)
		if dr2.Err != nil || !dr2.RefsChanged || !dr2.AllAffected || len(dr2.ChangedPaths) != 0 {
			t.Fatalf("incremental HEAD same-content movement not detected: %+v", dr2)
		}
	})

	t.Run("recheck captures fixed refs at start without false drift", func(t *testing.T) {
		root := newDriftRepo(t)
		tag := "refs/tags/review-base"
		baseM := driftGit(t, root, "rev-parse", "HEAD")
		driftGit(t, root, "update-ref", tag, baseM)
		arg := tag
		first := CaptureInitial(root, &core.Config{}, "base", &arg)
		if first.Err != nil {
			t.Fatal(first.Err)
		}
		// Move the tag before recheck: recheck still evaluates against fixed M,
		// and captures the current resolution as its own fixed ref baseline.
		newN := emptyCommitOn(t, root, baseM, tag, "pre-recheck move")
		re := CaptureRecheck(root, &core.Config{}, first.Scope)
		if re.Err != nil || re.Snapshot == nil || re.Scope.Base == nil || *re.Scope.Base != baseM || re.BaseArgCommit != newN {
			t.Fatalf("base recheck fixed refs wrong: %+v", re)
		}
		if dr := DetectDrift(root, re); dr.Err != nil || dr.RefsChanged || dr.IndexChanged || len(dr.ChangedPaths) != 0 {
			t.Fatalf("base recheck false drift immediately after capture: %+v", dr)
		}
		emptyCommitOn(t, root, newN, tag, "in-recheck move")
		if dr := DetectDrift(root, re); dr.Err != nil || !dr.RefsChanged || !dr.AllAffected || len(dr.ChangedPaths) != 0 {
			t.Fatalf("base recheck did not detect tag movement during run: %+v", dr)
		}

		// Full recheck captures current HEAD at start; subsequent same-content
		// HEAD movement during run is detected.
		root2 := newDriftRepo(t)
		full := CaptureInitial(root2, &core.Config{}, "full", nil)
		emptyCommitOn(t, root2, full.HeadCommit, "HEAD", "pre-full-recheck move")
		fre := CaptureRecheck(root2, &core.Config{}, full.Scope)
		if fre.Err != nil || fre.Snapshot == nil || fre.HeadCommit == "" {
			t.Fatalf("full recheck capture wrong: %+v", fre)
		}
		if dr := DetectDrift(root2, fre); dr.Err != nil || dr.RefsChanged || len(dr.ChangedPaths) != 0 {
			t.Fatalf("full recheck false drift immediately after capture: %+v", dr)
		}
		emptyCommitOn(t, root2, fre.HeadCommit, "HEAD", "in-full-recheck move")
		if dr := DetectDrift(root2, fre); dr.Err != nil || !dr.RefsChanged || !dr.AllAffected || len(dr.ChangedPaths) != 0 {
			t.Fatalf("full recheck did not detect HEAD movement during run: %+v", dr)
		}
	})
}

func TestStagedRecheckHeadPreMoveVsDuringMove(t *testing.T) {
	root := newDriftRepo(t)
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("staged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	driftGit(t, root, "add", "a.txt")
	first := CaptureInitial(root, &core.Config{}, "staged", nil)
	if first.Err != nil || first.Scope.Base == nil {
		t.Fatalf("staged initial capture wrong: %+v", first)
	}
	origBase := *first.Scope.Base
	movedN := emptyCommitOn(t, root, origBase, "HEAD", "pre-recheck head move same tree")
	re := CaptureRecheck(root, &core.Config{}, first.Scope)
	if re.Err != nil || re.Snapshot == nil || re.Scope.Base == nil || *re.Scope.Base != origBase {
		t.Fatalf("staged recheck must preserve original scope base: %+v", re)
	}
	if re.HeadCommit != movedN {
		t.Fatalf("staged recheck HeadCommit = %q, want current HEAD %q", re.HeadCommit, movedN)
	}
	// HEAD moved before recheck: no immediate drift should be reported.
	if dr := DetectDrift(root, re); dr.Err != nil || dr.RefsChanged || dr.IndexChanged || len(dr.ChangedPaths) != 0 {
		t.Fatalf("staged recheck false drift for pre-start HEAD move: %+v", dr)
	}
	// HEAD moved during recheck: drift must be reported even with same tree.
	emptyCommitOn(t, root, movedN, "HEAD", "in-recheck head move same tree")
	if dr := DetectDrift(root, re); dr.Err != nil || !dr.RefsChanged || !dr.AllAffected || len(dr.ChangedPaths) != 0 {
		t.Fatalf("staged recheck missed HEAD move during run: %+v", dr)
	}
}

func TestDegradedIncrementalTargetResolutionTracking(t *testing.T) {
	t.Run("unresolvable becomes resolvable then moves and disappears", func(t *testing.T) {
		root := newDriftRepo(t)
		cfg := &core.Config{Target: strptr("refs/heads/later-target")}
		res := CaptureInitial(root, cfg, "incremental", nil)
		if res.Err != nil || res.Scope.Actual == nil || *res.Scope.Actual != "full" || res.TargetCommit != "" {
			t.Fatalf("missing-target incremental fallback capture wrong: %+v", res)
		}
		if dr := DetectDrift(root, res); dr.Err != nil || dr.RefsChanged || dr.IndexChanged || len(dr.ChangedPaths) != 0 {
			t.Fatalf("unexpected drift while target remains unresolvable: %+v", dr)
		}
		head := driftGit(t, root, "rev-parse", "HEAD")
		driftGit(t, root, "update-ref", "refs/heads/later-target", head)
		if dr := DetectDrift(root, res); dr.Err != nil || !dr.RefsChanged || !dr.AllAffected || len(dr.ChangedPaths) != 0 {
			t.Fatalf("degraded incremental missed unresolved -> resolved target: %+v", dr)
		}
		// Recheck captures the now-resolvable target at its start: no false
		// drift immediately, then movement/removal during recheck is detected.
		re := CaptureRecheck(root, cfg, res.Scope)
		if re.Err != nil || re.Snapshot == nil || re.TargetCommit != head {
			t.Fatalf("degraded incremental recheck target baseline wrong: %+v", re)
		}
		if dr := DetectDrift(root, re); dr.Err != nil || dr.RefsChanged || dr.IndexChanged || len(dr.ChangedPaths) != 0 {
			t.Fatalf("degraded incremental recheck false drift: %+v", dr)
		}
		moved := emptyCommitOn(t, root, head, "refs/heads/later-target", "target same-tree move")
		if dr := DetectDrift(root, re); dr.Err != nil || !dr.RefsChanged || !dr.AllAffected || len(dr.ChangedPaths) != 0 {
			t.Fatalf("degraded incremental recheck missed target value move: %+v", dr)
		}
		if moved == head {
			t.Fatal("target move did not create distinct commit")
		}
		driftGit(t, root, "update-ref", "-d", "refs/heads/later-target")
		if dr := DetectDrift(root, re); dr.Err != nil || !dr.RefsChanged || !dr.AllAffected || len(dr.ChangedPaths) != 0 {
			t.Fatalf("degraded incremental recheck missed resolved -> unresolved target: %+v", dr)
		}
	})

	t.Run("resolvable target fallback tracks value and disappearance", func(t *testing.T) {
		root := newDriftRepo(t)
		base := driftGit(t, root, "rev-parse", "HEAD")
		// Criss-cross merge bases: two distinct merge-base commits cause
		// no_unique_base fallback while the target ref still resolves.
		b := emptyCommitOn(t, root, base, "", "criss b")
		c := emptyCommitOn(t, root, base, "", "criss c")
		tree := driftGit(t, root, "rev-parse", base+"^{tree}")
		m1 := driftGit(t, root, "commit-tree", tree, "-p", b, "-p", c, "-m", "merge one")
		m2 := driftGit(t, root, "commit-tree", tree, "-p", c, "-p", b, "-m", "merge two")
		driftGit(t, root, "update-ref", "HEAD", m1)
		driftGit(t, root, "update-ref", "refs/heads/target", m2)
		cfg := &core.Config{Target: strptr("refs/heads/target")}
		res := CaptureInitial(root, cfg, "incremental", nil)
		if res.Err != nil || res.Scope.Actual == nil || *res.Scope.Actual != "full" || res.Scope.Reason == nil || *res.Scope.Reason != "no_unique_base" {
			t.Fatalf("expected no_unique_base full fallback, got %+v", res)
		}
		if res.TargetCommit != m2 {
			t.Fatalf("degraded fallback target commit = %q, want %q", res.TargetCommit, m2)
		}
		if dr := DetectDrift(root, res); dr.Err != nil || dr.RefsChanged || dr.IndexChanged || len(dr.ChangedPaths) != 0 {
			t.Fatalf("unexpected drift for unchanged resolvable fallback target: %+v", dr)
		}
		moved := emptyCommitOn(t, root, m2, "refs/heads/target", "target value move")
		if dr := DetectDrift(root, res); dr.Err != nil || !dr.RefsChanged || !dr.AllAffected || len(dr.ChangedPaths) != 0 {
			t.Fatalf("degraded fallback missed target value change: %+v", dr)
		}
		if moved == m2 {
			t.Fatal("target move did not create distinct commit")
		}
		driftGit(t, root, "update-ref", "-d", "refs/heads/target")
		if dr := DetectDrift(root, res); dr.Err != nil || !dr.RefsChanged || !dr.AllAffected || len(dr.ChangedPaths) != 0 {
			t.Fatalf("degraded fallback missed target disappearance: %+v", dr)
		}
	})
}
