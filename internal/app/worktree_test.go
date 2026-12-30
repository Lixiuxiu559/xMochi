package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/adapter"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func worktreeEnv(f *remoteFixture, root string) *adapter.Env {
	now := f.now
	return &adapter.Env{Cwd: root, StateDir: f.state, CacheDir: f.cache, Clock: func() time.Time { return now }}
}

func worktreeApp(f *remoteFixture, root string) *App {
	return New(worktreeEnv(f, root))
}

func checkInWorktree(f *remoteFixture, root string, req CheckRequest) core.CheckOutput {
	if req.Mode == "" {
		req.Mode = "full"
	}
	if req.RemoteTimeout == 0 {
		req.RemoteTimeout = 30 * time.Second
	}
	return worktreeApp(f, root).RunCheck(req)
}

func addLinkedWorktree(t *testing.T, f *remoteFixture, mainRoot, name string) string {
	t.Helper()
	parent := filepath.Join(f.base, "worktrees")
	if err := os.MkdirAll(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(parent, name)
	if _, err := os.Stat(wt); err == nil {
		t.Fatalf("worktree path already exists: %s", wt)
	}
	appGit(t, mainRoot, "worktree", "add", "-b", name, wt)
	real, err := filepath.EvalSymlinks(wt)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

func gitCommitAll(t *testing.T, f *remoteFixture, root, msg string) {
	t.Helper()
	initAppGitRepo(t, root)
}

func setPublicSonarTarget(t *testing.T, root, service, key string) {
	t.Helper()
	p := filepath.Join(root, ".xmochi", "project.json")
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["sonar"] = map[string]any{"service": service, "key": key}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	remoteWriteFile(t, p, string(b)+"\n", 0o644)
}

func TestWorktreeSharedAuthorizationPositiveAndIsolation(t *testing.T) {
	sf := setupSonarFirst(t, map[string]bool{"metric": true})
	setPublicSonarTarget(t, sf.root, "s1", "a")
	gitCommitAll(t, sf.f, sf.root, "init")
	wt2 := addLinkedWorktree(t, sf.f, sf.root, "wt2")

	// Old single-root trust must not silently expand to the sibling worktree.
	clearObservationDir(t, sf.f.localObserveDir)
	outOld := checkInWorktree(sf.f, wt2, CheckRequest{Mode: "full"})
	if outOld.Exit != 2 || outOld.Status != "incomplete" || !containsStr(outOld.Reasons, "untrusted_command") {
		t.Fatalf("unshared worktree must not inherit old single-root trust: %+v", outOld)
	}
	if countLocalInvocation(sf.f, "--json") != 0 || countLocalInvocation(sf.f, "--metric") != 0 {
		t.Fatalf("unshared worktree executed local tools")
	}
	if len(sf.f.scannerObservations()) != 0 || len(sf.s1.requests()) != 0 {
		t.Fatalf("unshared worktree performed remote activity")
	}

	// Explicit repository authorization enables registered worktrees.
	ra := sf.f.appFor("A").RunRepo("authorize", nil, "rra")
	if ra["exit"] != 0 {
		t.Fatalf("repo authorize failed: %+v", ra)
	}
	authz := ra["authorization"].(map[string]any)
	if authz["scope"] != "registered-worktrees" || authz["repoIdentity"] == "" || authz["repoCommonDir"] == "" {
		t.Fatalf("repo authorize output wrong: %+v", ra)
	}
	st := sf.f.appFor("A").RunRepo("status", nil, "rrs")
	if st["exit"] != 0 {
		t.Fatalf("repo status failed: %+v", st)
	}

	// Main and sibling worktree each execute independently; receipts are
	// isolated per worktree and reused only within the same worktree.
	clearObservationDir(t, sf.f.localObserveDir)
	mainFirst := sf.f.check("A", CheckRequest{Mode: "full"})
	if mainFirst.Exit != 0 || mainFirst.Status != "pass" || len(mainFirst.Items) != 2 {
		t.Fatalf("main check failed: %+v", mainFirst)
	}
	if countLocalInvocation(sf.f, "--json") != 1 || countLocalInvocation(sf.f, "--metric") != 1 {
		t.Fatalf("main local counts wrong")
	}
	clearObservationDir(t, sf.f.localObserveDir)
	wtFirst := checkInWorktree(sf.f, wt2, CheckRequest{Mode: "full"})
	if wtFirst.Exit != 0 || wtFirst.Status != "pass" {
		t.Fatalf("worktree check failed: %+v", wtFirst)
	}
	for _, it := range wtFirst.Items {
		if it.Source != "executed" {
			t.Fatalf("worktree must not reuse another worktree receipt: %+v", wtFirst.Items)
		}
	}
	if countLocalInvocation(sf.f, "--json") != 1 || countLocalInvocation(sf.f, "--metric") != 1 {
		t.Fatalf("worktree local counts wrong")
	}
	clearObservationDir(t, sf.f.localObserveDir)
	wtSecond := checkInWorktree(sf.f, wt2, CheckRequest{Mode: "full"})
	if wtSecond.Exit != 0 || wtSecond.Status != "pass" {
		t.Fatalf("worktree reuse failed: %+v", wtSecond)
	}
	for _, it := range wtSecond.Items {
		if it.Source != "reused" {
			t.Fatalf("worktree within-root reuse expected: %+v", wtSecond.Items)
		}
	}
	if countLocalInvocation(sf.f, "--json") != 0 || countLocalInvocation(sf.f, "--metric") != 0 {
		t.Fatalf("within-worktree reuse unexpectedly executed local tools")
	}

	// Auto upload authorization is shared for the repository: authorize once
	// from main, then a sibling worktree (and a newly added worktree) uploads
	// exactly once with the same scanner/binding identity.
	authorizeAuto(t, sf.f, sf.f.scannerTool)
	mapCheck(t, sf.f, "metric", "line_coverage", "%")
	clearObservationDir(t, sf.f.scanObserveDir)
	sf.s1.clear()
	clearObservationDir(t, sf.f.localObserveDir)
	wtAuto := checkInWorktree(sf.f, wt2, CheckRequest{Mode: "full"})
	if wtAuto.Exit != 0 || wtAuto.Status != "pass" || wtAuto.RemoteRun == nil || wtAuto.RemoteRun.State != remoteKindOK {
		t.Fatalf("worktree auto upload failed: %+v remoteRun=%+v", wtAuto, wtAuto.RemoteRun)
	}
	v, s := scannerInvocationCounts(sf.f)
	if v != 1 || s != 1 {
		t.Fatalf("worktree auto scanner counts wrong: v=%d s=%d", v, s)
	}
	// Mapping applies in worktree too: metric local call zero, sonar source.
	var metricIt *core.Item
	for i := range wtAuto.Items {
		if wtAuto.Items[i].ID == "metric" {
			metricIt = &wtAuto.Items[i]
		}
	}
	if metricIt == nil || metricIt.Source != "sonar" {
		t.Fatalf("mapped metric should use same-analysis sonar evidence in worktree: %+v", wtAuto.Items)
	}
	if countLocalInvocation(sf.f, "--metric") != 0 {
		t.Fatalf("mapped metric executed locally in worktree")
	}

	// A worktree created after the single repository authorization also works.
	wt3 := addLinkedWorktree(t, sf.f, sf.root, "wt3")
	clearObservationDir(t, sf.f.scanObserveDir)
	sf.s1.clear()
	clearObservationDir(t, sf.f.localObserveDir)
	wt3Out := checkInWorktree(sf.f, wt3, CheckRequest{Mode: "full"})
	if wt3Out.Exit != 0 || wt3Out.Status != "pass" || wt3Out.RemoteRun == nil || wt3Out.RemoteRun.State != remoteKindOK {
		t.Fatalf("newly added registered worktree should inherit once-authorized repo scope: %+v", wt3Out)
	}
	if _, scans := scannerInvocationCounts(sf.f); scans != 1 {
		t.Fatalf("newly added worktree scan count = %d", scans)
	}

	// Recheck identity is isolated per worktree.
	clearObservationDir(t, sf.f.localObserveDir)
	badRecheck := checkInWorktree(sf.f, sf.root, CheckRequest{RecheckRun: wt3Out.Run})
	if badRecheck.Exit != 2 || badRecheck.Status != "incomplete" || !containsStr(badRecheck.Reasons, "invalid_plan") {
		t.Fatalf("cross-worktree recheck must be invalid_plan: %+v", badRecheck)
	}
	if countLocalInvocation(sf.f, "--json") != 0 {
		t.Fatalf("cross-worktree recheck executed local tool")
	}
	goodRecheck := checkInWorktree(sf.f, wt2, CheckRequest{RecheckRun: wtFirst.Run, RemoteTimeout: 30 * time.Second})
	if goodRecheck.Exit != 0 || goodRecheck.Status != "pass" || goodRecheck.RemoteRun == nil || goodRecheck.RemoteRun.State != remoteKindOK {
		t.Fatalf("same-worktree recheck failed: %+v remoteRun=%+v", goodRecheck, goodRecheck.RemoteRun)
	}
}

func TestWorktreeSharedScopeNegativesAndUnifiedRevocation(t *testing.T) {
	t.Run("independent clone cannot inherit", func(t *testing.T) {
		sf := setupSonarFirst(t, map[string]bool{})
		setPublicSonarTarget(t, sf.root, "s1", "a")
		gitCommitAll(t, sf.f, sf.root, "init")
		ra := sf.f.appFor("A").RunRepo("authorize", nil, "rra")
		if ra["exit"] != 0 {
			t.Fatalf("repo authorize failed: %+v", ra)
		}
		authorizeAuto(t, sf.f, sf.f.scannerTool)
		clone := filepath.Join(sf.f.base, "clone-a")
		appGit(t, sf.f.base, "clone", "-q", sf.root, clone)
		realClone, err := filepath.EvalSymlinks(clone)
		if err != nil {
			t.Fatal(err)
		}
		clearObservationDir(t, sf.f.localObserveDir)
		clearObservationDir(t, sf.f.scanObserveDir)
		sf.s1.clear()
		clOut := checkInWorktree(sf.f, realClone, CheckRequest{Mode: "full"})
		if clOut.Exit != 2 || clOut.Status != "incomplete" || !containsStr(clOut.Reasons, "untrusted_command") {
			t.Fatalf("independent clone must not inherit repo authorization: %+v", clOut)
		}
		if countLocalInvocation(sf.f, "--json") != 0 || len(sf.f.scannerObservations()) != 0 || len(sf.s1.requests()) != 0 {
			t.Fatalf("independent clone performed local/remote activity")
		}
		clRepo := worktreeApp(sf.f, realClone).RunRepo("authorize", nil, "rrb")
		if clRepo["exit"] != 2 {
			t.Fatalf("repo authorize in independent clone must fail: %+v", clRepo)
		}
	})

	t.Run("non git copy and public target or command change do not inherit", func(t *testing.T) {
		sf := setupSonarFirst(t, map[string]bool{})
		setPublicSonarTarget(t, sf.root, "s1", "a")
		gitCommitAll(t, sf.f, sf.root, "init")
		wt2 := addLinkedWorktree(t, sf.f, sf.root, "wt2")
		if out := sf.f.appFor("A").RunRepo("authorize", nil, "rra"); out["exit"] != 0 {
			t.Fatalf("repo authorize failed: %+v", out)
		}
		authorizeAuto(t, sf.f, sf.f.scannerTool)
		// A forged .git pointer is not a registered worktree even while repo
		// authorization is enabled.
		fake := filepath.Join(sf.f.base, "forged-pointer")
		remoteWriteFile(t, filepath.Join(fake, ".xmochi", "project.json"), string(mustRead(t, filepath.Join(sf.root, ".xmochi", "project.json"))), 0o644)
		remoteWriteFile(t, filepath.Join(fake, "src", "main.txt"), "content\n", 0o644)
		remoteWriteFile(t, filepath.Join(fake, ".git"), "gitdir: "+filepath.Join(sf.root, ".git")+"\n", 0o644)
		clearObservationDir(t, sf.f.localObserveDir)
		clearObservationDir(t, sf.f.scanObserveDir)
		sf.s1.clear()
		fakeOut := checkInWorktree(sf.f, fake, CheckRequest{Mode: "full"})
		if fakeOut.Exit != 2 || fakeOut.Status != "incomplete" || !containsStr(fakeOut.Reasons, "untrusted_command") {
			t.Fatalf("forged .git pointer must not inherit while repo authorized: %+v", fakeOut)
		}
		if countLocalInvocation(sf.f, "--json") != 0 || len(sf.f.scannerObservations()) != 0 || len(sf.s1.requests()) != 0 {
			t.Fatalf("forged .git pointer performed local/remote activity")
		}
		// Public target changed in worktree must not inherit trusted execution/upload.
		setPublicSonarTarget(t, wt2, "s1", "other-key")
		clearObservationDir(t, sf.f.localObserveDir)
		clearObservationDir(t, sf.f.scanObserveDir)
		sf.s1.clear()
		targetOut := checkInWorktree(sf.f, wt2, CheckRequest{Mode: "full"})
		if targetOut.Exit != 2 || targetOut.Status != "incomplete" || !containsStr(targetOut.Reasons, "untrusted_command") {
			t.Fatalf("changed public target must not inherit: %+v", targetOut)
		}
		if countLocalInvocation(sf.f, "--json") != 0 || len(sf.f.scannerObservations()) != 0 || len(sf.s1.requests()) != 0 {
			t.Fatalf("target change performed local/remote activity")
		}
		// Restore target, then change command (argv) in worktree.
		setPublicSonarTarget(t, wt2, "s1", "a")
		cfgPath := filepath.Join(wt2, ".xmochi", "project.json")
		raw, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		var cfg map[string]any
		if err := json.Unmarshal(raw, &cfg); err != nil {
			t.Fatal(err)
		}
		checks := cfg["checks"].([]any)
		for _, x := range checks {
			m := x.(map[string]any)
			if m["id"] == "local" {
				m["argv"] = []string{sf.f.localTool, "--changed"}
			}
		}
		b, _ := json.MarshalIndent(cfg, "", "  ")
		remoteWriteFile(t, cfgPath, string(b)+"\n", 0o644)
		clearObservationDir(t, sf.f.localObserveDir)
		cmdOut := checkInWorktree(sf.f, wt2, CheckRequest{Mode: "full"})
		if cmdOut.Exit != 2 || cmdOut.Status != "incomplete" || !containsStr(cmdOut.Reasons, "untrusted_command") {
			t.Fatalf("changed command must not inherit: %+v", cmdOut)
		}
		if countLocalInvocation(sf.f, "--json") != 0 || len(sf.f.scannerObservations()) != 0 || len(sf.s1.requests()) != 0 {
			t.Fatalf("command change performed local/remote activity")
		}

		// Copied config outside Git cannot inherit.
		plain := filepath.Join(sf.f.base, "plain-copy")
		remoteWriteFile(t, filepath.Join(plain, ".xmochi", "project.json"), string(mustRead(t, filepath.Join(sf.root, ".xmochi", "project.json"))), 0o644)
		remoteWriteFile(t, filepath.Join(plain, "src", "main.txt"), "content\n", 0o644)
		plainOut := checkInWorktree(sf.f, plain, CheckRequest{Mode: "full"})
		if plainOut.Exit != 2 || plainOut.Status != "incomplete" || !containsStr(plainOut.Reasons, "untrusted_command") {
			t.Fatalf("plain copied config must not inherit: %+v", plainOut)
		}
		if out := worktreeApp(sf.f, plain).RunRepo("authorize", nil, "rrc"); out["exit"] != 2 {
			t.Fatalf("repo authorize in non-git copy must fail: %+v", out)
		}
	})

	t.Run("unified repository revoke stops shared worktrees and auto upload", func(t *testing.T) {
		sf := setupSonarFirst(t, map[string]bool{})
		setPublicSonarTarget(t, sf.root, "s1", "a")
		gitCommitAll(t, sf.f, sf.root, "init")
		wt2 := addLinkedWorktree(t, sf.f, sf.root, "wt2")
		if out := sf.f.appFor("A").RunRepo("authorize", nil, "rra"); out["exit"] != 0 {
			t.Fatalf("repo authorize failed: %+v", out)
		}
		authorizeAuto(t, sf.f, sf.f.scannerTool)
		pre := checkInWorktree(sf.f, wt2, CheckRequest{Mode: "full"})
		if pre.Exit != 0 || pre.RemoteRun == nil || pre.RemoteRun.State != remoteKindOK {
			t.Fatalf("pre-revoke shared worktree check failed: %+v", pre)
		}
		rv := sf.f.appFor("A").RunRepo("revoke", nil, "rrv")
		if rv["exit"] != 0 || rv["autoRevoked"] != true {
			t.Fatalf("repo revoke failed: %+v", rv)
		}
		clearObservationDir(t, sf.f.localObserveDir)
		clearObservationDir(t, sf.f.scanObserveDir)
		sf.s1.clear()
		post := checkInWorktree(sf.f, wt2, CheckRequest{Mode: "full"})
		if post.Exit != 2 || post.Status != "incomplete" || !containsStr(post.Reasons, "untrusted_command") {
			t.Fatalf("revoked worktree must be rejected: %+v", post)
		}
		if countLocalInvocation(sf.f, "--json") != 0 || len(sf.f.scannerObservations()) != 0 || len(sf.s1.requests()) != 0 {
			t.Fatalf("revoked worktree performed local/remote activity")
		}
		// Auto upload is disabled for all worktrees, including the original
		// trust root; the original single-root local trust still governs there.
		mainOut := sf.f.check("A", CheckRequest{Mode: "full"})
		if mainOut.Exit != 0 || mainOut.Status != "pass" || mainOut.RemoteRun != nil {
			t.Fatalf("main after repo revoke should be local only: %+v remoteRun=%+v", mainOut, mainOut.RemoteRun)
		}
		if len(sf.f.scannerObservations()) != 0 || len(sf.s1.requests()) != 0 {
			t.Fatalf("main after repo revoke still uploaded")
		}
		st := sf.f.appFor("A").RunRepo("status", nil, "rrst")
		authz := st["authorization"].(map[string]any)
		if authz["enabled"] != false || authz["valid"] != false {
			t.Fatalf("repo status after revoke wrong: %+v", st)
		}
		auto := st["auto"].(map[string]any)
		if auto["enabled"] != false {
			t.Fatalf("auto authorization not revoked with repository: %+v", auto)
		}
	})
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

var _ = fmt.Sprint

func TestWorktreeReauthorizeRevokeRecheckAndConfigStrictness(t *testing.T) {
	sf := setupSonarFirst(t, map[string]bool{})
	setPublicSonarTarget(t, sf.root, "s1", "a")
	gitCommitAll(t, sf.f, sf.root, "init")
	wt2 := addLinkedWorktree(t, sf.f, sf.root, "wt2")
	if out := sf.f.appFor("A").RunRepo("authorize", nil, "rra"); out["exit"] != 0 {
		t.Fatalf("repo authorize 1 failed: %+v", out)
	}
	authorizeAuto(t, sf.f, sf.f.scannerTool)
	first := checkInWorktree(sf.f, wt2, CheckRequest{Mode: "full"})
	if first.Exit != 0 || first.RemoteRun == nil || first.RemoteRun.State != remoteKindOK {
		t.Fatalf("shared wt2 run failed: %+v", first)
	}
	if v, scans := scannerInvocationCounts(sf.f); v != 1 || scans != 1 {
		t.Fatalf("shared wt2 scanner counts wrong: version=%d scans=%d", v, scans)
	}
	// Replacing repository authorization bumps revision and remains valid for
	// both roots without per-directory init.
	ra2 := sf.f.appFor("A").RunRepo("authorize", nil, "rra2")
	if ra2["exit"] != 0 {
		t.Fatalf("repo reauthorize failed: %+v", ra2)
	}
	auth2 := ra2["authorization"].(map[string]any)
	if auth2["revision"] != 2 || auth2["enabled"] != true {
		t.Fatalf("reauthorize revision wrong: %+v", ra2)
	}
	clearObservationDir(t, sf.f.scanObserveDir)
	sf.s1.clear()
	again := checkInWorktree(sf.f, wt2, CheckRequest{Mode: "full"})
	if again.Exit != 0 || again.Status != "pass" {
		t.Fatalf("wt2 after reauthorize failed: %+v", again)
	}
	if again.RemoteRun != nil || len(sf.f.scannerObservations()) != 0 || len(sf.s1.requests()) != 0 {
		t.Fatalf("repo authorization revision change must invalidate old auto binding: %+v", again)
	}
	authorizeAuto(t, sf.f, sf.f.scannerTool)
	// Revoke repository sharing, then recheck the earlier shared plan from the
	// worktree: no inherited access or old remote permission.
	rv := sf.f.appFor("A").RunRepo("revoke", nil, "rrv")
	if rv["exit"] != 0 {
		t.Fatalf("repo revoke failed: %+v", rv)
	}
	clearObservationDir(t, sf.f.localObserveDir)
	clearObservationDir(t, sf.f.scanObserveDir)
	sf.s1.clear()
	re := checkInWorktree(sf.f, wt2, CheckRequest{RecheckRun: first.Run})
	if re.Exit != 2 || re.Status != "incomplete" || !containsStr(re.Reasons, "untrusted_command") {
		t.Fatalf("recheck after repo revoke must be untrusted/incomplete: %+v", re)
	}
	if len(re.Items) == 0 {
		t.Fatalf("revoked recheck should still expose local incomplete items: %+v", re)
	}
	if countLocalInvocation(sf.f, "--json") != 0 || len(sf.f.scannerObservations()) != 0 || len(sf.s1.requests()) != 0 {
		t.Fatalf("recheck after repo revoke performed local/remote activity")
	}

	// A forged .git pointer that is not a Git-registered top-level worktree
	// cannot inherit; public config rejects credential fields strictly.
	fake := filepath.Join(sf.f.base, "fake-worktree")
	remoteWriteFile(t, filepath.Join(fake, ".xmochi", "project.json"), string(mustRead(t, filepath.Join(sf.root, ".xmochi", "project.json"))), 0o644)
	remoteWriteFile(t, filepath.Join(fake, "src", "main.txt"), "content\n", 0o644)
	remoteWriteFile(t, filepath.Join(fake, ".git"), "gitdir: "+filepath.Join(sf.root, ".git")+"\n", 0o644)
	fakeOut := checkInWorktree(sf.f, fake, CheckRequest{Mode: "full"})
	if fakeOut.Exit != 2 || fakeOut.Status != "incomplete" || !containsStr(fakeOut.Reasons, "untrusted_command") {
		t.Fatalf("forged .git pointer must not inherit: %+v", fakeOut)
	}
	rawCfg := []byte(`{"schema":1,"project":"A","target":null,"modules":[],"checks":[],"sonar":{"service":"s1","key":"a","token":"synthetic"}}`)
	if _, xe := adapter.ParseConfig(rawCfg); xe == nil {
		t.Fatal("public config with credential field must be rejected")
	}
	rawCfg2 := []byte(`{"schema":1,"project":"A","target":null,"modules":[],"checks":[],"sonar":{"service":"s1","key":"a"}}`)
	if _, xe := adapter.ParseConfig(rawCfg2); xe != nil {
		t.Fatalf("public sonar target config should parse: %v", xe)
	}
}
