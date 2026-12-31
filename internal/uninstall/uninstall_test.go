package uninstall

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Lixiuxiu559/xMochi/internal/adapter"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func realTemp(t *testing.T) string {
	t.Helper()
	p := t.TempDir()
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

func writeTestFile(t *testing.T, p, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
}

func mkdirTest(t *testing.T, p string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(p, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
}

func exeName() string {
	if runtime.GOOS == "windows" {
		return "xmochi.exe"
	}
	return "xmochi"
}

type uninstallFixture struct {
	base       string
	installDir string
	exe        string
	otherExe   string
	stateDir   string
	cacheDir   string
	project    string
	env        *adapter.Env
}

func newUninstallFixture(t *testing.T) *uninstallFixture {
	t.Helper()
	base := realTemp(t)
	if err := os.Chmod(base, 0o700); err != nil {
		t.Fatal(err)
	}
	f := &uninstallFixture{
		base:       base,
		installDir: filepath.Join(base, "bin"),
		stateDir:   filepath.Join(base, "state"),
		cacheDir:   filepath.Join(base, "cache"),
		project:    filepath.Join(base, "project"),
	}
	mkdirTest(t, f.installDir, 0o755)
	f.exe = filepath.Join(f.installDir, exeName())
	writeTestFile(t, f.exe, "#!/bin/sh\n# candidate-exe\n", 0o755)
	otherDir := filepath.Join(base, "other-install")
	mkdirTest(t, otherDir, 0o755)
	f.otherExe = filepath.Join(otherDir, exeName())
	writeTestFile(t, f.otherExe, "#!/bin/sh\n# other-exe\n", 0o755)
	f.env = &adapter.Env{Cwd: base, StateDir: f.stateDir, CacheDir: f.cacheDir}
	t.Cleanup(func() {
		_ = filepath.Walk(base, func(path string, info os.FileInfo, err error) error {
			if err == nil {
				if info.Mode()&os.ModeSymlink != 0 {
					return nil
				}
				if info.IsDir() {
					_ = os.Chmod(path, 0o700)
				} else if info.Mode().IsRegular() {
					_ = os.Chmod(path, 0o600)
				}
			}
			return nil
		})
	})
	return f
}

func (f *uninstallFixture) config(purge bool) Config {
	return Config{
		RunID: "test-run", Purge: purge,
		Executable: f.exe, StateDir: f.stateDir, CacheDir: f.cacheDir,
		AcquireLock: f.env.AcquireLock,
	}
}

func (f *uninstallFixture) addInstallSentinels(t *testing.T) {
	t.Helper()
	for _, name := range []string{".xmochi-old-sentinel", ".xmochi-update-sentinel", ".xmochi-install-sentinel", "unrelated.txt"} {
		writeTestFile(t, filepath.Join(f.installDir, name), "sentinel:"+name+"\n", 0o600)
	}
}

func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink/reparse creation unavailable: %v", err)
		}
		t.Fatal(err)
	}
}

func mustExist(t *testing.T, path string, want bool) {
	t.Helper()
	_, err := os.Lstat(path)
	if want && err != nil {
		t.Fatalf("expected %s to exist: %v", path, err)
	}
	if !want && !os.IsNotExist(err) {
		t.Fatalf("expected %s to be absent: %v", path, err)
	}
}

func mustContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if string(got) != want {
		t.Fatalf("%s content=%q want %q", path, got, want)
	}
}

func validRegistrationJSON(project, producer string) string {
	return `{"schema":1,"project":"` + project + `","producer":"` + producer + `","generation":1,"enabled":true,"checks":[],"profile":"xmochi-local-v1","maxAgeSeconds":3600,"revokedRuns":[]}` + "\n"
}

func validTrustJSON(projects map[string]map[string]any) string {
	m := map[string]any{"schema": 1, "projects": map[string]any{}}
	pm := m["projects"].(map[string]any)
	for name, p := range projects {
		entry := map[string]any{"root": p["root"], "checks": map[string]any{}}
		if bp, ok := p["baselinePath"]; ok {
			entry["baselinePath"] = bp
		}
		pm[name] = entry
	}
	b, _ := json.Marshal(m)
	return string(b) + "\n"
}

func validPlanJSON(t *testing.T, project, run string) string {
	t.Helper()
	p := core.Plan{
		Schema: 1, Run: run, Project: project,
		Scope:       core.PlanScope{Requested: "full"},
		Config:      core.Config{Schema: 1, Project: project, Modules: []core.Module{}, Checks: []core.Check{}},
		Trust:       core.TrustFile{Schema: 1, Projects: map[string]core.TrustProject{}},
		TrustDigest: core.DigestBytes([]byte("{}")),
		Items:       []core.PlanItem{},
	}
	b, _ := json.Marshal(p)
	var p2 core.Plan
	if err := json.Unmarshal(b, &p2); err != nil {
		t.Fatal(err)
	}
	p2.Digest = core.ComputePlanDigest(&p2)
	out, _ := json.Marshal(p2)
	return string(out) + "\n"
}

func writeValidProposal(t *testing.T, dir, project, binding string) string {
	t.Helper()
	prop := core.BaselineProposal{
		Project: project, Check: "check1", Module: "root", Analysis: "Go", Rule: "gofmt", Version: "1",
		IdentityVersion: "1", Scope: []string{"."}, Entries: []core.ProposalEntry{},
		History: "HEAD", HistoryArg: "HEAD",
	}
	if binding != "" {
		prop.ReceiptDigest = binding
	}
	prop.ID = core.ComputeProposalDigest(&prop)
	doc := struct {
		Schema       int                    `json:"schema"`
		Proposal     *core.BaselineProposal `json:"proposal"`
		Parent       *int                   `json:"parent"`
		ParentDigest *string                `json:"parentDigest"`
		Changes      []core.ProposalChange  `json:"changes"`
	}{Schema: 1, Proposal: &prop, Changes: []core.ProposalChange{}}
	b, _ := json.Marshal(doc)
	name := prop.ID + ".json"
	if binding != "" {
		name = prop.ID + "--" + binding + ".json"
	}
	path := filepath.Join(dir, name)
	writeTestFile(t, path, string(b)+"\n", 0o600)
	return path
}

func writeValidReceiptDir(t *testing.T, dir, project, producer, run, check string) []string {
	t.Helper()
	mkdirTest(t, dir, 0o700)
	inputRaw := []byte("input-v1\n")
	reportRaw := []byte(`{"schema":1,"complete":true,"analysis":"Go","rule":"gofmt","version":"1","tool":"gofmt@1","environment":[],"covered":["main.go"],"total":0,"findings":[]}` + "\n")
	artifactRaw := []byte("attachment-data\n")
	rc := core.Receipt{
		Schema: 1, Project: project, Producer: producer, Run: run, Check: check,
		Module: "root", Analysis: "Go", Rule: "gofmt", Version: "1",
		Input: core.DigestBytes(inputRaw), Tool: "gofmt@1", Generation: 1, Profile: "xmochi-local-v1",
		Started: "2026-01-01T00:00:00Z", Finished: "2026-01-01T00:00:01Z",
		ChildExit: 0, Complete: true, Report: "report.json", ReportDigest: core.DigestBytes(reportRaw),
		Artifacts: []core.ReceiptArtifact{{Name: "attachment.txt", Digest: core.DigestBytes(artifactRaw), Kind: "attachment"}},
	}
	b, _ := json.Marshal(rc)
	inputs := filepath.Join(dir, "inputs.bin")
	report := filepath.Join(dir, "report.json")
	artifact := filepath.Join(dir, "attachment.txt")
	receipt := filepath.Join(dir, "receipt.json")
	writeTestFile(t, inputs, string(inputRaw), 0o444)
	writeTestFile(t, report, string(reportRaw), 0o444)
	writeTestFile(t, artifact, string(artifactRaw), 0o444)
	writeTestFile(t, receipt, string(b)+"\n", 0o444)
	return []string{receipt, inputs, report, artifact}
}

func writeValidRepo(t *testing.T, path, project, root, commonDir string) {
	t.Helper()
	if commonDir == "" {
		commonDir = filepath.Join(root, ".git")
	}
	doc := map[string]any{
		"schema": 1, "project": project, "root": root, "repoCommonDir": commonDir,
		"repoIdentity": strings.Repeat("a", 64), "enabled": true, "revision": 1,
	}
	b, _ := json.Marshal(doc)
	writeTestFile(t, path, string(b)+"\n", 0o600)
}

func writeValidAuto(t *testing.T, path, project, root, scanner, commonDir string) {
	t.Helper()
	doc := map[string]any{
		"schema": 1, "project": project, "root": root, "service": "svc", "key": "key",
		"bindingRevision": 0, "trustRevision": 0, "scanner": scanner,
		"scannerDigest": strings.Repeat("b", 64), "enabled": true, "revision": 1,
		"mappings": []any{},
	}
	if commonDir != "" {
		doc["repoCommonDir"] = commonDir
		doc["repoIdentity"] = strings.Repeat("c", 64)
		doc["repoAuthRevision"] = 1
	}
	b, _ := json.Marshal(doc)
	writeTestFile(t, path, string(b)+"\n", 0o600)
}

func writeValidBinding(t *testing.T, path, project string) {
	t.Helper()
	writeTestFile(t, path, `{"schema":1,"project":"`+project+`","revision":0,"service":null,"key":null}`+"\n", 0o600)
}

func writeValidUpdateCheck(t *testing.T, path string) {
	t.Helper()
	writeTestFile(t, path, `{"schema":1,"checkedAt":"2026-01-01T00:00:00Z","latestVersion":"v0.4.1"}`+"\n", 0o600)
}

func TestDefaultPlanExecuteOnlyCurrentExecutable(t *testing.T) {
	f := newUninstallFixture(t)
	f.addInstallSentinels(t)
	mkdirTest(t, f.stateDir, 0o700)
	writeTestFile(t, filepath.Join(f.stateDir, "trust.json"), `{"schema":1,"projects":{}}`+"\n", 0o600)
	mkdirTest(t, f.cacheDir, 0o700)
	writeTestFile(t, filepath.Join(f.cacheDir, "update-check.json"), `{"schema":1,"checkedAt":"2026-01-01T00:00:00Z"}`+"\n", 0o600)
	writeTestFile(t, filepath.Join(f.project, ".xmochi", "project.json"), `{"schema":1}`+"\n", 0o644)

	plan := Build(f.config(false))
	if plan.PreflightFailed() {
		t.Fatalf("unexpected preflight failure: %+v", plan.Output().Problems)
	}
	out := plan.Output()
	if out.Result != "planned" || len(out.Items) != 3 {
		t.Fatalf("unexpected plan output: %+v", out)
	}
	if out.Items[0].Path != f.exe || out.Items[0].Action != "delete" || out.Items[0].Status != "planned" {
		t.Fatalf("executable plan item wrong: %+v", out.Items[0])
	}
	if out.Items[1].Status != "retained" || out.Items[2].Status != "retained" {
		t.Fatalf("default retained roots wrong: %+v", out.Items)
	}

	got := Execute(plan, nil)
	if got.Exit != 0 || got.Status != "pass" || got.Result != "uninstalled" {
		t.Fatalf("default execute failed: %+v", got)
	}
	mustExist(t, f.exe, false)
	for _, name := range []string{".xmochi-old-sentinel", ".xmochi-update-sentinel", ".xmochi-install-sentinel", "unrelated.txt"} {
		mustExist(t, filepath.Join(f.installDir, name), true)
	}
	mustExist(t, f.otherExe, true)
	mustExist(t, filepath.Join(f.stateDir, "trust.json"), true)
	mustExist(t, filepath.Join(f.cacheDir, "update-check.json"), true)
	mustExist(t, filepath.Join(f.project, ".xmochi", "project.json"), true)
}

func TestRefuseCancelRequireConfirmationZeroDelete(t *testing.T) {
	f := newUninstallFixture(t)
	f.addInstallSentinels(t)
	for name, tc := range map[string]func() (int, string){
		"require": func() (int, string) { o := Build(f.config(false)).RequireConfirmation(); return o.Exit, o.Result },
		"refuse":  func() (int, string) { o := Build(f.config(false)).Refuse(); return o.Exit, o.Result },
		"cancel":  func() (int, string) { o := Build(f.config(false)).Cancel(); return o.Exit, o.Result },
	} {
		code, result := tc()
		if code != 2 || result == "" {
			t.Fatalf("%s: code=%d result=%q", name, code, result)
		}
		mustExist(t, f.exe, true)
		mustExist(t, filepath.Join(f.installDir, ".xmochi-old-sentinel"), true)
	}
}

func TestPurgeRemovesKnownOwnedLayoutOnly(t *testing.T) {
	f := newUninstallFixture(t)
	f.addInstallSentinels(t)
	mkdirTest(t, f.stateDir, 0o700)
	mkdirTest(t, f.cacheDir, 0o700)

	projectRoot := filepath.Join(f.base, "proj-root")
	mkdirTest(t, projectRoot, 0o755)
	writeTestFile(t, filepath.Join(projectRoot, ".xmochi", "project.json"), `{"schema":1,"project":"demo"}`+"\n", 0o644)
	otherRoot := filepath.Join(f.base, "other-root")
	mkdirTest(t, otherRoot, 0o755)
	writeTestFile(t, filepath.Join(otherRoot, ".xmochi", "project.json"), `{"schema":1,"project":"other"}`+"\n", 0o644)
	baseline := filepath.Join(f.base, "baseline.json")
	writeTestFile(t, baseline, `{"schema":1}`+"\n", 0o600)
	scanner := filepath.Join(f.base, "sonar-scanner")
	writeTestFile(t, scanner, "#!/bin/sh\nexit 0\n", 0o755)
	credTarget := filepath.Join(f.base, "external-credential-target.txt")
	writeTestFile(t, credTarget, "do-not-delete\n", 0o600)

	trust := map[string]any{"schema": 1, "projects": map[string]any{
		"demo":  map[string]any{"root": projectRoot, "baselinePath": baseline, "checks": map[string]any{}},
		"other": map[string]any{"root": otherRoot, "checks": map[string]any{}},
	}}
	tb, _ := json.Marshal(trust)
	writeTestFile(t, filepath.Join(f.stateDir, "trust.json"), string(tb)+"\n", 0o600)
	writeTestFile(t, filepath.Join(f.stateDir, "registry", "demo", "local-runner.json"), validRegistrationJSON("demo", "local-runner"), 0o600)
	writeTestFile(t, filepath.Join(f.stateDir, "registry", "other", "local-runner.json"), validRegistrationJSON("other", "local-runner"), 0o600)
	sealedDir := filepath.Join(f.stateDir, "sealed", "demo", "local-runner", "r1", "c1")
	writeValidReceiptDir(t, sealedDir, "demo", "local-runner", "r1", "c1")
	writeTestFile(t, filepath.Join(f.stateDir, "plans", "demo", "r1.json"), validPlanJSON(t, "demo", "r1"), 0o600)
	writeValidProposal(t, filepath.Join(f.stateDir, "proposals", "demo"), "demo", "")
	writeValidRepo(t, filepath.Join(f.stateDir, "repos", "demo.json"), "demo", projectRoot, filepath.Join(projectRoot, ".git"))
	stagingToken := "0123456789abcdef0123456789abcdef"
	writeValidReceiptDir(t, filepath.Join(f.stateDir, "receipt-staging", stagingToken), "demo", "local-runner", "r1", "c1")
	writeTestFile(t, filepath.Join(f.stateDir, "sonar", "services.json"), `{"schema":1,"services":[]}`+"\n", 0o600)
	writeValidBinding(t, filepath.Join(f.stateDir, "sonar", "bindings", "demo.json"), "demo")
	writeValidAuto(t, filepath.Join(f.stateDir, "sonar", "auto", "demo.json"), "demo", projectRoot, scanner, filepath.Join(projectRoot, ".git"))
	secret := "SECRET_TOKEN_DO_NOT_OUTPUT_552"
	writeTestFile(t, filepath.Join(f.stateDir, "sonar", "credentials", "demo", "svc", "key.json"), `{"schema":1,"project":"demo","service":"svc","key":"key","identity":"id","scopes":["scan"],"token":"`+secret+`"}`+"\n", 0o600)
	writeTestFile(t, filepath.Join(f.stateDir, "sonar", "facts", "ops", "demo", "svc", "key", "status.json"), `{"schema":1}`+"\n", 0o600)
	writeTestFile(t, filepath.Join(f.stateDir, "unknown-state.txt"), "unknown-state\n", 0o600)
	writeTestFile(t, filepath.Join(f.stateDir, "sonar", "unknown-sonar.txt"), "unknown-sonar\n", 0o600)
	mkdirTest(t, filepath.Join(f.stateDir, "locks"), 0o700)
	writeTestFile(t, filepath.Join(f.stateDir, "locks", "sonar.lock"), "", 0o600)
	writeTestFile(t, filepath.Join(f.stateDir, "locks", "state-old.lock"), "", 0o600)
	// Make sealed receipt directory read-only to exercise directory-only chmod.
	if err := os.Chmod(sealedDir, 0o555); err != nil {
		t.Fatal(err)
	}

	writeValidUpdateCheck(t, filepath.Join(f.cacheDir, "update-check.json"))
	writeTestFile(t, filepath.Join(f.cacheDir, "update-check.lock"), "", 0o600)
	writeTestFile(t, filepath.Join(f.cacheDir, ".update-check-123456789"), `{"schema":1,"checkedAt":"2026-01-01T00:00:00Z","latestVersion":"v0.4.1"}`+"\n", 0o600)
	writeTestFile(t, filepath.Join(f.cacheDir, ".update-check-temp"), "user-temp\n", 0o600)
	writeTestFile(t, filepath.Join(f.cacheDir, ".update-check-notes"), "user-notes\n", 0o600)
	emptyScratch := filepath.Join(f.cacheDir, "runs", "run-r1-c1-123456789")
	mkdirTest(t, emptyScratch, 0o700)
	writeTestFile(t, filepath.Join(f.cacheDir, "runs", "local", "input"), "run\n", 0o600)
	writeTestFile(t, filepath.Join(f.cacheDir, "unknown-cache.txt"), "keep-cache\n", 0o600)

	plan := Build(f.config(true))
	if plan.PreflightFailed() {
		t.Fatalf("unexpected preflight problems: %+v", plan.Output().Problems)
	}
	planned := plan.Output()
	joined, _ := json.Marshal(planned)
	if strings.Contains(string(joined), secret) {
		t.Fatalf("plan output leaked credential token: %s", joined)
	}
	if len(planned.Projects) != 2 || planned.Projects[0] != "demo" || planned.Projects[1] != "other" {
		t.Fatalf("expected both shared projects, got %v", planned.Projects)
	}
	// References are retained, including baseline and scanner.
	foundBaseline, foundScanner := false, false
	for _, r := range planned.Retained {
		if r == baseline {
			foundBaseline = true
		}
		if r == scanner {
			foundScanner = true
		}
	}
	if !foundBaseline || !foundScanner {
		t.Fatalf("expected baseline/scanner retained: %v", planned.Retained)
	}

	got := Execute(plan, nil)
	if got.Exit != 0 || got.Status != "pass" || got.Result != "purged" {
		t.Fatalf("purge failed: %+v", got)
	}
	gotJSON, _ := json.Marshal(got)
	if strings.Contains(string(gotJSON), secret) {
		t.Fatalf("result JSON leaked credential token: %s", gotJSON)
	}
	mustExist(t, f.exe, false)
	for _, absent := range []string{
		filepath.Join(f.stateDir, "trust.json"),
		filepath.Join(f.stateDir, "registry"),
		filepath.Join(f.stateDir, "sealed"),
		filepath.Join(f.stateDir, "plans"),
		filepath.Join(f.stateDir, "proposals"),
		filepath.Join(f.stateDir, "repos"),
		filepath.Join(f.stateDir, "receipt-staging"),
		filepath.Join(f.stateDir, "sonar", "services.json"),
		filepath.Join(f.stateDir, "sonar", "bindings"),
		filepath.Join(f.stateDir, "sonar", "auto"),
		filepath.Join(f.stateDir, "sonar", "credentials"),
		filepath.Join(f.cacheDir, "update-check.json"),
		filepath.Join(f.cacheDir, ".update-check-123456789"),
		emptyScratch,
	} {
		mustExist(t, absent, false)
	}
	for _, kept := range []string{
		filepath.Join(f.installDir, ".xmochi-old-sentinel"),
		filepath.Join(f.installDir, ".xmochi-update-sentinel"),
		filepath.Join(f.installDir, ".xmochi-install-sentinel"),
		f.otherExe,
		filepath.Join(f.stateDir, "unknown-state.txt"),
		filepath.Join(f.stateDir, "sonar", "facts", "ops", "demo", "svc", "key", "status.json"),
		filepath.Join(f.stateDir, "sonar", "unknown-sonar.txt"),
		filepath.Join(f.stateDir, "locks", "sonar.lock"),
		filepath.Join(f.stateDir, "locks", "state-old.lock"),
		filepath.Join(f.cacheDir, "update-check.lock"),
		filepath.Join(f.cacheDir, ".update-check-temp"),
		filepath.Join(f.cacheDir, ".update-check-notes"),
		filepath.Join(f.cacheDir, "unknown-cache.txt"),
		filepath.Join(f.cacheDir, "runs", "local", "input"),
		filepath.Join(projectRoot, ".xmochi", "project.json"),
		filepath.Join(otherRoot, ".xmochi", "project.json"),
		baseline, scanner, credTarget,
	} {
		mustExist(t, kept, true)
	}
}

func TestPurgeMissingRootsIdempotent(t *testing.T) {
	f := newUninstallFixture(t)
	plan := Build(f.config(true))
	if plan.PreflightFailed() {
		t.Fatalf("missing roots should be allowed: %+v", plan.Output().Problems)
	}
	got := Execute(plan, nil)
	if got.Exit != 0 || got.Result != "purged" {
		t.Fatalf("purge with missing roots failed: %+v", got)
	}
	mustExist(t, f.exe, false)
	// Recreate an executable for a second idempotent purge run.
	writeTestFile(t, f.exe, "#!/bin/sh\n# second\n", 0o755)
	got2 := Execute(Build(f.config(true)), nil)
	if got2.Exit != 0 || got2.Result != "purged" {
		t.Fatalf("second purge failed: %+v", got2)
	}
	mustExist(t, f.exe, false)
}

func TestPreflightRejectsUnsafePathsAndJournalZeroDelete(t *testing.T) {
	t.Run("state-symlink", func(t *testing.T) {
		f := newUninstallFixture(t)
		target := filepath.Join(f.base, "real-state")
		mkdirTest(t, target, 0o700)
		symlinkOrSkip(t, target, f.stateDir)
		plan := Build(f.config(true))
		if !plan.PreflightFailed() || !containsCode(plan.Output().Reasons, "unsafe_link") {
			t.Fatalf("expected unsafe_link: %+v", plan.Output())
		}
		_ = Execute(plan, nil)
		mustExist(t, f.exe, true)
		mustExist(t, target, true)
	})
	t.Run("cache-parent-symlink", func(t *testing.T) {
		f := newUninstallFixture(t)
		realParent := filepath.Join(f.base, "real-cache-parent")
		mkdirTest(t, realParent, 0o700)
		linkParent := filepath.Join(f.base, "link-cache-parent")
		symlinkOrSkip(t, realParent, linkParent)
		f.cacheDir = filepath.Join(linkParent, "xmochi")
		plan := Build(f.config(true))
		if !plan.PreflightFailed() || !containsCode(plan.Output().Reasons, "unsafe_link") {
			t.Fatalf("expected cache parent unsafe_link: %+v", plan.Output())
		}
		mustExist(t, f.exe, true)
	})
	t.Run("executable-parent-symlink", func(t *testing.T) {
		f := newUninstallFixture(t)
		linkDir := filepath.Join(f.base, "link-bin")
		symlinkOrSkip(t, f.installDir, linkDir)
		f.exe = filepath.Join(linkDir, exeName())
		plan := Build(f.config(false))
		if !plan.PreflightFailed() || !containsCode(plan.Output().Reasons, "unsafe_link") {
			t.Fatalf("expected executable parent unsafe_link: %+v", plan.Output())
		}
		_ = Execute(plan, nil)
		mustExist(t, filepath.Join(f.installDir, exeName()), true)
	})
	t.Run("xmochi-component", func(t *testing.T) {
		f := newUninstallFixture(t)
		f.stateDir = filepath.Join(f.base, ".xmochi", "state")
		plan := Build(f.config(false))
		if !plan.PreflightFailed() || !containsCode(plan.Output().Reasons, "invalid_path") {
			t.Fatalf("expected invalid_path: %+v", plan.Output())
		}
		mustExist(t, f.exe, true)
	})
	t.Run("root-overlap", func(t *testing.T) {
		f := newUninstallFixture(t)
		mkdirTest(t, f.stateDir, 0o700)
		f.cacheDir = f.stateDir
		plan := Build(f.config(true))
		if !plan.PreflightFailed() || !containsCode(plan.Output().Reasons, "path_overlap") {
			t.Fatalf("expected path_overlap: %+v", plan.Output())
		}
	})
	t.Run("exe-inside-state", func(t *testing.T) {
		f := newUninstallFixture(t)
		mkdirTest(t, f.stateDir, 0o700)
		f.installDir = filepath.Join(f.stateDir, "bin")
		mkdirTest(t, f.installDir, 0o700)
		f.exe = filepath.Join(f.installDir, exeName())
		writeTestFile(t, f.exe, "#!/bin/sh\n# inside\n", 0o755)
		plan := Build(f.config(true))
		if !plan.PreflightFailed() || !containsCode(plan.Output().Reasons, "path_overlap") {
			t.Fatalf("expected path_overlap: %+v", plan.Output())
		}
		mustExist(t, f.exe, true)
	})
	t.Run("state-permissions", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX directory mode bits do not apply on Windows")
		}
		f := newUninstallFixture(t)
		mkdirTest(t, f.stateDir, 0o777)
		plan := Build(f.config(true))
		if !plan.PreflightFailed() || !containsCode(plan.Output().Reasons, "untrusted_source") {
			t.Fatalf("expected untrusted_source: %+v", plan.Output())
		}
		_ = Execute(plan, nil)
		mustExist(t, f.exe, true)
	})
	t.Run("pending-journal", func(t *testing.T) {
		f := newUninstallFixture(t)
		mkdirTest(t, f.stateDir, 0o700)
		writeTestFile(t, filepath.Join(f.stateDir, "trust.json"), `{"schema":1,"projects":{}}`+"\n", 0o600)
		writeTestFile(t, filepath.Join(f.stateDir, "init-transaction.json"), `{"schema":1}`+"\n", 0o600)
		plan := Build(f.config(true))
		if !plan.PreflightFailed() || !containsCode(plan.Output().Reasons, "state_busy") {
			t.Fatalf("expected state_busy: %+v", plan.Output())
		}
		out := Execute(plan, nil)
		if out.Exit != 2 {
			t.Fatalf("journal conflict must exit 2: %+v", out)
		}
		mustExist(t, f.exe, true)
		mustExist(t, filepath.Join(f.stateDir, "trust.json"), true)
		mustExist(t, filepath.Join(f.stateDir, "init-transaction.json"), true)
	})
	t.Run("known-tree-symlink", func(t *testing.T) {
		f := newUninstallFixture(t)
		mkdirTest(t, f.stateDir, 0o700)
		outside := filepath.Join(f.base, "outside")
		mkdirTest(t, outside, 0o700)
		writeTestFile(t, filepath.Join(outside, "keep.txt"), "keep\n", 0o600)
		symlinkOrSkip(t, outside, filepath.Join(f.stateDir, "registry"))
		plan := Build(f.config(true))
		if !plan.PreflightFailed() || !containsCode(plan.Output().Reasons, "unsafe_link") {
			t.Fatalf("expected unsafe_link for registry symlink: %+v", plan.Output())
		}
		_ = Execute(plan, nil)
		mustExist(t, f.exe, true)
		mustExist(t, filepath.Join(outside, "keep.txt"), true)
	})
	t.Run("nested-tree-symlink", func(t *testing.T) {
		f := newUninstallFixture(t)
		mkdirTest(t, f.stateDir, 0o700)
		reg := filepath.Join(f.stateDir, "registry", "demo")
		mkdirTest(t, reg, 0o700)
		outside := filepath.Join(f.base, "outside2")
		mkdirTest(t, outside, 0o700)
		symlinkOrSkip(t, outside, filepath.Join(reg, "link"))
		plan := Build(f.config(true))
		if !plan.PreflightFailed() || !containsCode(plan.Output().Reasons, "unsafe_link") {
			t.Fatalf("expected nested unsafe_link: %+v", plan.Output())
		}
		mustExist(t, f.exe, true)
		mustExist(t, filepath.Join(reg, "link"), true)
	})
	t.Run("unexpected-executable", func(t *testing.T) {
		f := newUninstallFixture(t)
		bad := filepath.Join(f.installDir, "not-xmochi")
		writeTestFile(t, bad, "x\n", 0o755)
		f.exe = bad
		plan := Build(f.config(false))
		if !plan.PreflightFailed() || !containsCode(plan.Output().Reasons, "invalid_executable") {
			t.Fatalf("expected invalid_executable: %+v", plan.Output())
		}
		mustExist(t, bad, true)
	})
}

func containsCode(codes []string, want string) bool {
	for _, c := range codes {
		if c == want {
			return true
		}
	}
	return false
}

func TestPurgeLockBusyZeroDeleteAndRetry(t *testing.T) {
	f := newUninstallFixture(t)
	f.addInstallSentinels(t)
	mkdirTest(t, f.stateDir, 0o700)
	writeTestFile(t, filepath.Join(f.stateDir, "trust.json"), `{"schema":1,"projects":{}}`+"\n", 0o600)
	mkdirTest(t, f.cacheDir, 0o700)
	writeValidUpdateCheck(t, filepath.Join(f.cacheDir, "update-check.json"))

	plan := Build(f.config(true))
	if plan.PreflightFailed() {
		t.Fatalf("unexpected preflight: %+v", plan.Output().Problems)
	}
	unlock, err := f.env.AcquireLock(stateRootLockName(f.stateDir))
	if err != nil {
		t.Fatal(err)
	}
	got := Execute(plan, nil)
	if got.Exit != 2 || got.Status != "incomplete" || !containsCode(got.Reasons, "lock_busy") {
		t.Fatalf("expected lock_busy exit2: %+v", got)
	}
	mustExist(t, f.exe, true)
	mustExist(t, filepath.Join(f.stateDir, "trust.json"), true)
	mustExist(t, filepath.Join(f.cacheDir, "update-check.json"), true)
	unlock()

	// Retry with a fresh plan after lock release.
	got = Execute(Build(f.config(true)), nil)
	if got.Exit != 0 || got.Result != "purged" {
		t.Fatalf("retry after lock release failed: %+v", got)
	}
	mustExist(t, f.exe, false)
	mustExist(t, filepath.Join(f.stateDir, "trust.json"), false)
	mustExist(t, filepath.Join(f.cacheDir, "update-check.json"), false)
}

func TestSonarLockBusyZeroDelete(t *testing.T) {
	f := newUninstallFixture(t)
	mkdirTest(t, f.stateDir, 0o700)
	writeTestFile(t, filepath.Join(f.stateDir, "trust.json"), `{"schema":1,"projects":{}}`+"\n", 0o600)
	plan := Build(f.config(true))
	if plan.PreflightFailed() {
		t.Fatalf("unexpected preflight: %+v", plan.Output().Problems)
	}
	unlock, err := f.env.AcquireLock("sonar")
	if err != nil {
		t.Fatal(err)
	}
	got := Execute(plan, nil)
	if got.Exit != 2 || !containsCode(got.Reasons, "lock_busy") {
		t.Fatalf("expected sonar lock_busy: %+v", got)
	}
	mustExist(t, f.exe, true)
	mustExist(t, filepath.Join(f.stateDir, "trust.json"), true)
	unlock()
}

func TestExecuteDetectsChangesAfterConfirmation(t *testing.T) {
	t.Run("replaced-before-execute", func(t *testing.T) {
		f := newUninstallFixture(t)
		plan := Build(f.config(false))
		newData := "#!/bin/sh\n# updated-new-binary\n"
		writeTestFile(t, f.exe, newData, 0o755)
		got := Execute(plan, nil)
		if got.Exit != 2 || got.Result != "conflict" || !containsCode(got.Reasons, "plan_mismatch") {
			t.Fatalf("expected conflict: %+v", got)
		}
		mustContent(t, f.exe, newData)
	})
	t.Run("replaced-between-revalidate-and-rename", func(t *testing.T) {
		f := newUninstallFixture(t)
		f.addInstallSentinels(t)
		plan := Build(f.config(false))
		newData := "#!/bin/sh\n# raced-new-binary\n"
		BeforeExecutableRenameHook = func() {
			BeforeExecutableRenameHook = nil
			tmp := filepath.Join(f.installDir, "replacement.tmp")
			if err := os.WriteFile(tmp, []byte(newData), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(tmp, f.exe); err != nil {
				t.Fatal(err)
			}
		}
		t.Cleanup(func() { BeforeExecutableRenameHook = nil })
		got := Execute(plan, nil)
		BeforeExecutableRenameHook = nil
		if got.Exit != 2 || got.Result != "conflict" {
			t.Fatalf("expected race conflict, got %+v", got)
		}
		mustContent(t, f.exe, newData)
		entries, _ := os.ReadDir(f.installDir)
		for _, ent := range entries {
			if strings.HasPrefix(ent.Name(), ".xmochi-uninstall-") {
				t.Fatalf("quarantine residue left after restore: %s", ent.Name())
			}
		}
		mustExist(t, filepath.Join(f.installDir, ".xmochi-old-sentinel"), true)
	})
	t.Run("state-changed-before-execute", func(t *testing.T) {
		f := newUninstallFixture(t)
		mkdirTest(t, f.stateDir, 0o700)
		writeTestFile(t, filepath.Join(f.stateDir, "trust.json"), `{"schema":1,"projects":{}}`+"\n", 0o600)
		plan := Build(f.config(true))
		writeTestFile(t, filepath.Join(f.stateDir, "trust.json"), validTrustJSON(map[string]map[string]any{"new": {"root": f.base}}), 0o600)
		got := Execute(plan, nil)
		if got.Exit != 2 || got.Result != "conflict" || !containsCode(got.Reasons, "plan_mismatch") {
			t.Fatalf("expected state conflict: %+v", got)
		}
		mustExist(t, f.exe, true)
		mustExist(t, filepath.Join(f.stateDir, "trust.json"), true)
	})
	t.Run("changed-inside-locked-revalidate", func(t *testing.T) {
		f := newUninstallFixture(t)
		mkdirTest(t, f.stateDir, 0o700)
		writeTestFile(t, filepath.Join(f.stateDir, "trust.json"), `{"schema":1,"projects":{}}`+"\n", 0o600)
		plan := Build(f.config(true))
		BeforeRevalidateHook = func() {
			BeforeRevalidateHook = nil
			writeTestFile(t, filepath.Join(f.stateDir, "registry", "late", "p.json"), `{}`+"\n", 0o600)
		}
		t.Cleanup(func() { BeforeRevalidateHook = nil })
		got := Execute(plan, nil)
		BeforeRevalidateHook = nil
		if got.Exit != 2 || got.Result != "conflict" {
			t.Fatalf("expected conflict on hook change: %+v", got)
		}
		mustExist(t, f.exe, true)
		mustExist(t, filepath.Join(f.stateDir, "trust.json"), true)
	})
}

func TestPartialFailureReportsActualAndRetry(t *testing.T) {
	f := newUninstallFixture(t)
	mkdirTest(t, f.stateDir, 0o700)
	writeTestFile(t, filepath.Join(f.stateDir, "trust.json"), `{"schema":1,"projects":{}}`+"\n", 0o600)
	writeTestFile(t, filepath.Join(f.stateDir, "registry", "demo", "a.json"), validRegistrationJSON("demo", "a"), 0o600)
	writeTestFile(t, filepath.Join(f.stateDir, "registry", "demo", "p.json"), validRegistrationJSON("demo", "p"), 0o600)
	plan := Build(f.config(true))
	if plan.PreflightFailed() {
		t.Fatalf("unexpected preflight: %+v", plan.Output().Problems)
	}
	targetFail := filepath.Join(f.stateDir, "registry", "demo", "p.json")
	BeforeItemDeleteHook = func(path string) error {
		if path == targetFail {
			return os.ErrPermission
		}
		return nil
	}
	t.Cleanup(func() { BeforeItemDeleteHook = nil })
	got := Execute(plan, nil)
	BeforeItemDeleteHook = nil
	if got.Exit != 2 || got.Status != "incomplete" || got.Result != "partial_failed" {
		t.Fatalf("expected partial failure: %+v", got)
	}
	// trust.json and the first registry file were deleted before the second
	// registry file failed; remaining items and the executable remain for retry.
	mustExist(t, filepath.Join(f.stateDir, "trust.json"), false)
	mustExist(t, filepath.Join(f.stateDir, "registry", "demo", "a.json"), false)
	mustExist(t, targetFail, true)
	mustExist(t, filepath.Join(f.stateDir, "registry"), true)
	mustExist(t, f.exe, true)
	statuses := map[string]string{}
	for _, it := range got.Items {
		statuses[it.Path] = it.Status
	}
	if statuses[filepath.Join(f.stateDir, "trust.json")] != "deleted" ||
		statuses[filepath.Join(f.stateDir, "registry", "demo", "a.json")] != "deleted" ||
		statuses[targetFail] != "failed" ||
		statuses[f.exe] != "retained" {
		t.Fatalf("unexpected item statuses: %+v", got.Items)
	}
	if statuses[filepath.Join(f.stateDir, "registry", "demo")] != "skipped" {
		t.Fatalf("remaining directory should be reported skipped: %+v", got.Items)
	}
	// Retry with fresh plan: remaining registry deleted, executable removed.
	retry := Execute(Build(f.config(true)), nil)
	if retry.Exit != 0 || retry.Result != "purged" {
		t.Fatalf("retry failed: %+v", retry)
	}
	mustExist(t, filepath.Join(f.stateDir, "registry"), false)
	mustExist(t, f.exe, false)
}

func TestReadConfirmationChoice(t *testing.T) {
	cases := []struct {
		in, want string
		wantErr  bool
	}{
		{"y\n", "yes", false}, {"yes\n", "yes", false}, {" YES \n", "yes", false},
		{"n\n", "no", false}, {"\n", "no", false}, {"", "", true}, {"y", "", true}, {"other\n", "no", false},
	}
	for _, tc := range cases {
		got, canceled, err := ReadConfirmationChoice(strings.NewReader(tc.in), nil)
		if canceled || (err != nil) != tc.wantErr || got != tc.want {
			t.Fatalf("input %q: got=%q canceled=%v err=%v want=%q wantErr=%v", tc.in, got, canceled, err, tc.want, tc.wantErr)
		}
	}
	cancel := make(chan struct{})
	close(cancel)
	_, canceled, _ := ReadConfirmationChoice(strings.NewReader("y\n"), cancel)
	if !canceled {
		t.Fatal("closed cancel channel should cancel confirmation")
	}
}

func TestPurgeSonarEmptyDirCleanup(t *testing.T) {
	f := newUninstallFixture(t)
	mkdirTest(t, f.stateDir, 0o700)
	writeTestFile(t, filepath.Join(f.stateDir, "sonar", "services.json"), `{"schema":1,"services":[]}`+"\n", 0o600)
	plan := Build(f.config(true))
	if plan.PreflightFailed() {
		t.Fatalf("unexpected preflight: %+v", plan.Output().Problems)
	}
	got := Execute(plan, nil)
	if got.Exit != 0 || got.Result != "purged" {
		t.Fatalf("purge failed: %+v", got)
	}
	mustExist(t, filepath.Join(f.stateDir, "sonar"), false)
	mustExist(t, f.exe, false)
}

func TestPurgeRetainsUnknownNestedAndOtherInstallInKnownDirs(t *testing.T) {
	f := newUninstallFixture(t)
	mkdirTest(t, f.stateDir, 0o700)
	mkdirTest(t, f.cacheDir, 0o700)
	writeTestFile(t, filepath.Join(f.stateDir, "registry", "demo", "local-runner.json"), validRegistrationJSON("demo", "local-runner"), 0o600)
	unknownNested := filepath.Join(f.stateDir, "registry", "demo", "nested", "foreign.txt")
	writeTestFile(t, unknownNested, "keep-nested\n", 0o600)
	writeTestFile(t, filepath.Join(f.stateDir, "plans", "demo", "r1.json"), validPlanJSON(t, "demo", "r1"), 0o600)
	unknownPlan := filepath.Join(f.stateDir, "plans", "demo", "extra.txt")
	writeTestFile(t, unknownPlan, "keep-plan\n", 0o600)
	otherInstall := filepath.Join(f.cacheDir, "runs", "other-install", "xmochi")
	writeTestFile(t, otherInstall, "other-install-binary\n", 0o755)
	writeTestFile(t, filepath.Join(f.cacheDir, "update-check.json"), `{"schema":1,"checkedAt":"2026-01-01T00:00:00Z"}`+"\n", 0o600)
	plan := Build(f.config(true))
	if plan.PreflightFailed() {
		t.Fatalf("unexpected preflight: %+v", plan.Output().Problems)
	}
	got := Execute(plan, nil)
	if got.Exit != 0 || got.Result != "purged" {
		t.Fatalf("purge failed: %+v", got)
	}
	mustExist(t, filepath.Join(f.stateDir, "registry", "demo", "local-runner.json"), false)
	mustExist(t, filepath.Join(f.stateDir, "plans", "demo", "r1.json"), false)
	mustExist(t, filepath.Join(f.cacheDir, "update-check.json"), false)
	for _, kept := range []string{
		unknownNested, unknownPlan, otherInstall,
		filepath.Join(f.stateDir, "registry", "demo"),
		filepath.Join(f.stateDir, "registry"),
		filepath.Join(f.stateDir, "plans", "demo"),
		filepath.Join(f.cacheDir, "runs", "other-install"),
		filepath.Join(f.cacheDir, "runs"),
	} {
		mustExist(t, kept, true)
	}
	mustContent(t, unknownNested, "keep-nested\n")
	mustContent(t, otherInstall, "other-install-binary\n")
	joined, _ := json.Marshal(got)
	var decoded core.UninstallOutput
	if err := json.Unmarshal(joined, &decoded); err != nil {
		t.Fatalf("result JSON could not be decoded: %v: %s", err, joined)
	}
	retainedSet := make(map[string]bool, len(decoded.Retained))
	for _, p := range decoded.Retained {
		retainedSet[p] = true
	}
	for _, want := range []string{unknownNested, unknownPlan, otherInstall} {
		if !retainedSet[want] {
			t.Fatalf("result retained did not exactly include path %s: %s", want, joined)
		}
	}
}

func TestPurgeGitCommonDirReferenceConflictZeroDelete(t *testing.T) {
	f := newUninstallFixture(t)
	mkdirTest(t, f.stateDir, 0o700)
	writeTestFile(t, filepath.Join(f.stateDir, "registry", "demo", "local-runner.json"), validRegistrationJSON("demo", "local-runner"), 0o600)
	writeTestFile(t, filepath.Join(f.stateDir, "trust.json"), `{"schema":1,"projects":{}}`+"\n", 0o600)
	writeValidRepo(t, filepath.Join(f.stateDir, "repos", "demo.json"), "demo", f.project, filepath.Join(f.stateDir, "registry", "demo"))
	plan := Build(f.config(true))
	if !plan.PreflightFailed() || !containsCode(plan.Output().Reasons, "reference_conflict") {
		t.Fatalf("expected reference_conflict: %+v", plan.Output())
	}
	got := Execute(plan, nil)
	if got.Exit != 2 || got.Result != "preflight_failed" {
		t.Fatalf("expected preflight failure: %+v", got)
	}
	mustExist(t, f.exe, true)
	mustExist(t, filepath.Join(f.stateDir, "registry", "demo", "local-runner.json"), true)
	mustExist(t, filepath.Join(f.stateDir, "trust.json"), true)
	mustExist(t, filepath.Join(f.stateDir, "repos", "demo.json"), true)
}

func TestPurgeAutoRepoCommonDirReferenceConflictZeroDelete(t *testing.T) {
	f := newUninstallFixture(t)
	mkdirTest(t, f.stateDir, 0o700)
	writeTestFile(t, filepath.Join(f.stateDir, "trust.json"), `{"schema":1,"projects":{}}`+"\n", 0o600)
	scanner := filepath.Join(f.base, "scanner")
	writeTestFile(t, scanner, "#!/bin/sh\nexit 0\n", 0o755)
	writeValidAuto(t, filepath.Join(f.stateDir, "sonar", "auto", "demo.json"), "demo", f.project, scanner, filepath.Join(f.stateDir, "sonar", "auto"))
	plan := Build(f.config(true))
	if !plan.PreflightFailed() || !containsCode(plan.Output().Reasons, "reference_conflict") {
		t.Fatalf("expected reference_conflict: %+v", plan.Output())
	}
	mustExist(t, f.exe, true)
	mustExist(t, filepath.Join(f.stateDir, "trust.json"), true)
	mustExist(t, filepath.Join(f.stateDir, "sonar", "auto", "demo.json"), true)
}

func TestExecuteDoesNotDeleteObjectsAddedOrReplacedAfterConfirmation(t *testing.T) {
	t.Run("new-file-in-planned-dir-after-fresh-build", func(t *testing.T) {
		f := newUninstallFixture(t)
		mkdirTest(t, f.stateDir, 0o700)
		writeTestFile(t, filepath.Join(f.stateDir, "trust.json"), `{"schema":1,"projects":{}}`+"\n", 0o600)
		writeTestFile(t, filepath.Join(f.stateDir, "registry", "demo", "local-runner.json"), validRegistrationJSON("demo", "local-runner"), 0o600)
		plan := Build(f.config(true))
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		dir := filepath.Join(f.stateDir, "registry", "demo")
		late := filepath.Join(dir, "late-new.txt")
		BeforeItemDeleteHook = func(path string) error {
			if path == dir {
				BeforeItemDeleteHook = nil
				if err := os.WriteFile(late, []byte("late\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			return nil
		}
		t.Cleanup(func() { BeforeItemDeleteHook = nil })
		got := Execute(plan, nil)
		BeforeItemDeleteHook = nil
		if got.Exit != 2 || got.Status != "incomplete" {
			t.Fatalf("expected incomplete exit2: %+v", got)
		}
		mustExist(t, late, true)
		mustContent(t, late, "late\n")
		mustExist(t, dir, true)
		joined, _ := json.Marshal(got)
		var decoded core.UninstallOutput
		if err := json.Unmarshal(joined, &decoded); err != nil {
			t.Fatalf("result JSON could not be decoded: %v: %s", err, joined)
		}
		foundExactRetained := false
		for _, p := range decoded.Retained {
			if p == late {
				foundExactRetained = true
				break
			}
		}
		if !foundExactRetained {
			t.Fatalf("new object not reported in retained exactly: %s", joined)
		}
	})
	t.Run("replaced-file-during-execution", func(t *testing.T) {
		f := newUninstallFixture(t)
		mkdirTest(t, f.stateDir, 0o700)
		writeTestFile(t, filepath.Join(f.stateDir, "trust.json"), `{"schema":1,"projects":{}}`+"\n", 0o600)
		target := filepath.Join(f.stateDir, "trust.json")
		plan := Build(f.config(true))
		BeforeItemDeleteHook = func(path string) error {
			if path == target {
				BeforeItemDeleteHook = nil
				return os.WriteFile(target, []byte(`{"schema":1,"projects":{"new":{"root":"`+f.project+`","checks":{}}}}`+"\n"), 0o600)
			}
			return nil
		}
		t.Cleanup(func() { BeforeItemDeleteHook = nil })
		got := Execute(plan, nil)
		BeforeItemDeleteHook = nil
		if got.Exit != 2 || got.Result != "conflict" {
			t.Fatalf("expected conflict exit2: %+v", got)
		}
		mustExist(t, target, true)
		if strings.Contains(mustReadFileT(t, target), `"new"`) == false {
			t.Fatal("replaced file was overwritten or deleted")
		}
		mustExist(t, f.exe, true)
	})
	t.Run("new-file-before-revalidate", func(t *testing.T) {
		f := newUninstallFixture(t)
		mkdirTest(t, f.stateDir, 0o700)
		writeTestFile(t, filepath.Join(f.stateDir, "trust.json"), `{"schema":1,"projects":{}}`+"\n", 0o600)
		plan := Build(f.config(true))
		late := filepath.Join(f.stateDir, "registry", "demo", "late.json")
		BeforeRevalidateHook = func() {
			BeforeRevalidateHook = nil
			writeTestFile(t, late, validRegistrationJSON("demo", "late"), 0o600)
		}
		t.Cleanup(func() { BeforeRevalidateHook = nil })
		got := Execute(plan, nil)
		BeforeRevalidateHook = nil
		if got.Exit != 2 || got.Result != "conflict" || !containsCode(got.Reasons, "plan_mismatch") {
			t.Fatalf("expected conflict: %+v", got)
		}
		mustExist(t, late, true)
		mustExist(t, filepath.Join(f.stateDir, "trust.json"), true)
		mustExist(t, f.exe, true)
	})
}

func mustReadFileT(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPurgeSealedTreePartialFailureReportsEachItemAndRetries(t *testing.T) {
	f := newUninstallFixture(t)
	mkdirTest(t, f.stateDir, 0o700)
	writeTestFile(t, filepath.Join(f.stateDir, "trust.json"), `{"schema":1,"projects":{}}`+"\n", 0o600)
	checkDir := filepath.Join(f.stateDir, "sealed", "demo", "local-runner", "r1", "c1")
	files := writeValidReceiptDir(t, checkDir, "demo", "local-runner", "r1", "c1")
	plan := Build(f.config(true))
	if plan.PreflightFailed() {
		t.Fatalf("preflight: %+v", plan.Output().Problems)
	}
	targetFail := files[2] // report.json, after attachment/inputs/receipt were deleted
	BeforeItemDeleteHook = func(path string) error {
		if path == targetFail {
			return os.ErrPermission
		}
		return nil
	}
	t.Cleanup(func() { BeforeItemDeleteHook = nil })
	got := Execute(plan, nil)
	BeforeItemDeleteHook = nil
	if got.Exit != 2 || got.Status != "incomplete" || got.Result != "partial_failed" {
		t.Fatalf("expected partial_failed: %+v", got)
	}
	statuses := map[string]string{}
	for _, it := range got.Items {
		statuses[it.Path] = it.Status
	}
	for _, deleted := range []string{
		filepath.Join(checkDir, "attachment.txt"),
		filepath.Join(checkDir, "inputs.bin"),
	} {
		if statuses[deleted] != "deleted" {
			t.Fatalf("expected %s deleted, statuses=%v", deleted, statuses)
		}
		mustExist(t, deleted, false)
	}
	if statuses[targetFail] != "failed" || statuses[filepath.Join(checkDir, "receipt.json")] != "skipped" {
		t.Fatalf("expected report failed and receipt skipped: %+v", got.Items)
	}
	mustExist(t, targetFail, true)
	if statuses[checkDir] != "skipped" || statuses[filepath.Join(f.stateDir, "sealed")] != "skipped" {
		t.Fatalf("remaining dirs should be skipped: %+v", got.Items)
	}
	if statuses[f.exe] != "retained" {
		t.Fatalf("executable should be retained: %+v", got.Items)
	}
	// Retained list should expose the remaining manifest paths.
	retained := map[string]bool{}
	for _, p := range got.Retained {
		retained[p] = true
	}
	if !retained[targetFail] || !retained[checkDir] {
		t.Fatalf("remaining paths missing from retained list: %v", got.Retained)
	}
	retry := Execute(Build(f.config(true)), nil)
	if retry.Exit != 0 || retry.Result != "purged" {
		t.Fatalf("retry failed: %+v", retry)
	}
	mustExist(t, targetFail, false)
	mustExist(t, filepath.Join(f.stateDir, "sealed"), false)
	mustExist(t, f.exe, false)
}

func TestPOSIXHardlinkedSiblingsKeepContentModeAndExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX hardlink mode preservation regression")
	}
	t.Run("default-executable-hardlink", func(t *testing.T) {
		f := newUninstallFixture(t)
		linkPath := filepath.Join(f.base, "backup-xmochi")
		if err := os.Link(f.exe, linkPath); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(linkPath)
		if err != nil {
			t.Fatal(err)
		}
		plan := Build(f.config(false))
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		got := Execute(plan, nil)
		if got.Exit != 0 || got.Result != "uninstalled" {
			t.Fatalf("uninstall failed: %+v", got)
		}
		mustExist(t, f.exe, false)
		mustExist(t, linkPath, true)
		after, err := os.ReadFile(linkPath)
		if err != nil || string(after) != string(before) {
			t.Fatalf("hardlink content changed: err=%v", err)
		}
		fi, err := os.Lstat(linkPath)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm()&0o111 == 0 || fi.Mode().Perm() != 0o755 {
			t.Fatalf("hardlink executable mode changed: %04o", fi.Mode().Perm())
		}
	})
	t.Run("purge-hardlink-keeps-mode", func(t *testing.T) {
		f := newUninstallFixture(t)
		mkdirTest(t, f.stateDir, 0o700)
		trust := filepath.Join(f.stateDir, "trust.json")
		writeTestFile(t, trust, `{"schema":1,"projects":{}}`+"\n", 0o600)
		trustLink := filepath.Join(f.base, "trust-hardlink.json")
		if err := os.Link(trust, trustLink); err != nil {
			t.Fatal(err)
		}
		sealedDir := filepath.Join(f.stateDir, "sealed", "demo", "local-runner", "r1", "c1")
		files := writeValidReceiptDir(t, sealedDir, "demo", "local-runner", "r1", "c1")
		reportLink := filepath.Join(f.base, "report-hardlink.json")
		if err := os.Link(files[2], reportLink); err != nil {
			t.Fatal(err)
		}
		plan := Build(f.config(true))
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		got := Execute(plan, nil)
		if got.Exit != 0 || got.Result != "purged" {
			t.Fatalf("purge failed: %+v", got)
		}
		for _, p := range []string{trustLink, reportLink} {
			mustExist(t, p, true)
		}
		tfi, _ := os.Lstat(trustLink)
		if tfi.Mode().Perm() != 0o600 {
			t.Fatalf("trust hardlink mode changed: %04o", tfi.Mode().Perm())
		}
		rfi, _ := os.Lstat(reportLink)
		if rfi.Mode().Perm() != 0o444 {
			t.Fatalf("sealed hardlink mode changed: %04o", rfi.Mode().Perm())
		}
		mustContent(t, trustLink, `{"schema":1,"projects":{}}`+"\n")
	})
}

func TestPurgeCredentialMetadataOnlyNeverReadsContent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX mode-0000 no-read proof")
	}
	f := newUninstallFixture(t)
	mkdirTest(t, f.stateDir, 0o700)
	writeTestFile(t, filepath.Join(f.stateDir, "trust.json"), `{"schema":1,"projects":{}}`+"\n", 0o600)
	cred := filepath.Join(f.stateDir, "sonar", "credentials", "demo", "svc", "key.json")
	secret := "SECRET_CREDENTIAL_MUST_NEVER_BE_READ_552"
	mkdirTest(t, filepath.Dir(cred), 0o700)
	writeTestFile(t, cred, `{"schema":1,"project":"demo","service":"svc","key":"key","identity":"id","scopes":["scan"],"token":"`+secret+`"}`+"\n", 0o600)
	if err := os.Chmod(cred, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(cred, 0o600) })
	plan := Build(f.config(true))
	if plan.PreflightFailed() {
		t.Fatalf("Build must not read credential content (mode 0000 must still be metadata-only valid): %+v", plan.Output().Problems)
	}
	planned, _ := json.Marshal(plan.Output())
	if strings.Contains(string(planned), secret) {
		t.Fatalf("plan output leaked credential content: %s", planned)
	}
	got := Execute(plan, nil)
	if got.Exit != 0 || got.Result != "purged" {
		t.Fatalf("metadata-only credential purge failed: %+v", got)
	}
	mustExist(t, cred, false)
	mustExist(t, filepath.Join(f.stateDir, "trust.json"), false)
	outJSON, _ := json.Marshal(got)
	if strings.Contains(string(outJSON), secret) {
		t.Fatalf("result leaked credential content: %s", outJSON)
	}
}

func writeBoundaryReceiptDir(t *testing.T, dir, project, producer, run, check string, reportBasisLen int, sparseArtifactSize int64) {
	t.Helper()
	mkdirTest(t, dir, 0o700)
	inputRaw := []byte("input-v1\n")
	writeTestFile(t, filepath.Join(dir, "inputs.bin"), string(inputRaw), 0o444)
	reportPath := filepath.Join(dir, "report.json")
	if reportBasisLen > 0 {
		basis := strings.Repeat("x", reportBasisLen)
		reportRaw := `{"schema":1,"complete":true,"analysis":"Go","rule":"gofmt","version":"1","tool":"gofmt@1","environment":[],"covered":["main.go"],"total":1,"findings":[{"path":"main.go","severity":"error","basis":"` + basis + `","fix":"x"}]}` + "\n"
		writeTestFile(t, reportPath, reportRaw, 0o444)
	} else {
		reportRaw := `{"schema":1,"complete":true,"analysis":"Go","rule":"gofmt","version":"1","tool":"gofmt@1","environment":[],"covered":["main.go"],"total":0,"findings":[]}` + "\n"
		writeTestFile(t, reportPath, reportRaw, 0o444)
	}
	reportBytes, _ := os.ReadFile(reportPath)
	artifacts := []core.ReceiptArtifact{}
	if sparseArtifactSize > 0 {
		artPath := filepath.Join(dir, "big.bin")
		f, err := os.OpenFile(artPath, os.O_CREATE|os.O_WRONLY, 0o444)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Truncate(sparseArtifactSize); err != nil {
			f.Close()
			t.Fatal(err)
		}
		f.Close()
		if err := os.Chmod(artPath, 0o444); err != nil {
			t.Fatal(err)
		}
		artifacts = append(artifacts, core.ReceiptArtifact{Name: "big.bin", Digest: strings.Repeat("0", 64), Kind: "attachment"})
	}
	rc := core.Receipt{
		Schema: 1, Project: project, Producer: producer, Run: run, Check: check,
		Module: "root", Analysis: "Go", Rule: "gofmt", Version: "1",
		Input: core.DigestBytes(inputRaw), Tool: "gofmt@1", Generation: 1, Profile: "xmochi-local-v1",
		Started: "2026-01-01T00:00:00Z", Finished: "2026-01-01T00:00:01Z",
		ChildExit: 0, Complete: true, Report: "report.json", ReportDigest: core.DigestBytes(reportBytes), Artifacts: artifacts,
	}
	b, _ := json.Marshal(rc)
	writeTestFile(t, filepath.Join(dir, "receipt.json"), string(b)+"\n", 0o444)
}

func TestPurgeReceiptSizeBoundariesBounded(t *testing.T) {
	// Legal 33 MiB report must be accepted and cleaned.
	f := newUninstallFixture(t)
	mkdirTest(t, f.stateDir, 0o700)
	writeTestFile(t, filepath.Join(f.stateDir, "trust.json"), `{"schema":1,"projects":{}}`+"\n", 0o600)
	checkDir := filepath.Join(f.stateDir, "sealed", "demo", "local-runner", "r1", "c1")
	writeBoundaryReceiptDir(t, checkDir, "demo", "local-runner", "r1", "c1", 33<<20, 0)
	plan := Build(f.config(true))
	if plan.PreflightFailed() {
		t.Fatalf("legal 33 MiB report rejected: %+v", plan.Output().Problems)
	}
	got := Execute(plan, nil)
	if got.Exit != 0 || got.Result != "purged" {
		t.Fatalf("legal 33 MiB report purge failed: %+v", got)
	}
	mustExist(t, checkDir, false)

	// Over-limit attachment must be retained without loading its contents.
	f2 := newUninstallFixture(t)
	mkdirTest(t, f2.stateDir, 0o700)
	writeTestFile(t, filepath.Join(f2.stateDir, "trust.json"), `{"schema":1,"projects":{}}`+"\n", 0o600)
	checkDir2 := filepath.Join(f2.stateDir, "sealed", "demo", "local-runner", "r1", "c1")
	writeBoundaryReceiptDir(t, checkDir2, "demo", "local-runner", "r1", "c1", 0, maxArtifactBytes+1)
	plan2 := Build(f2.config(true))
	if plan2.PreflightFailed() {
		t.Fatalf("over-limit receipt should be retained, not preflight failure: %+v", plan2.Output().Problems)
	}
	got2 := Execute(plan2, nil)
	if got2.Exit != 0 || got2.Result != "purged" {
		t.Fatalf("purge with retained over-limit receipt failed: %+v", got2)
	}
	mustExist(t, checkDir2, true)
	mustExist(t, filepath.Join(checkDir2, "big.bin"), true)
	mustExist(t, filepath.Join(f2.stateDir, "trust.json"), false)
}

func TestReplaceAfterVerifyKeepsConcurrentNewObject(t *testing.T) {
	f := newUninstallFixture(t)
	mkdirTest(t, f.stateDir, 0o700)
	trust := filepath.Join(f.stateDir, "trust.json")
	writeTestFile(t, trust, `{"schema":1,"projects":{}}`+"\n", 0o600)
	plan := Build(f.config(true))
	if plan.PreflightFailed() {
		t.Fatalf("preflight: %+v", plan.Output().Problems)
	}
	newContent := `{"schema":1,"projects":{"concurrent":{"root":"` + f.project + `","checks":{}}}}` + "\n"
	AfterItemVerifyHook = func(path string) {
		if path == trust {
			AfterItemVerifyHook = nil
			tmp := filepath.Join(f.stateDir, "concurrent-new.tmp")
			if err := os.WriteFile(tmp, []byte(newContent), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(tmp, trust); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(func() { AfterItemVerifyHook = nil })
	got := Execute(plan, nil)
	AfterItemVerifyHook = nil
	if got.Exit != 2 || got.Result != "conflict" {
		t.Fatalf("expected conflict for replaced object after verification: %+v", got)
	}
	mustExist(t, trust, true)
	mustContent(t, trust, newContent)
	mustExist(t, f.exe, true)
	entries, _ := os.ReadDir(f.stateDir)
	for _, ent := range entries {
		if strings.HasPrefix(ent.Name(), ".xmochi-uninstall-") {
			t.Fatalf("private quarantine residue left: %s", ent.Name())
		}
	}
}

func TestPOSIXRestoreDoesNotOverwriteConcurrentObject(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX private-move restore race fixture")
	}
	f := newUninstallFixture(t)
	mkdirTest(t, f.stateDir, 0o700)
	trust := filepath.Join(f.stateDir, "trust.json")
	writeTestFile(t, trust, `{"schema":1,"projects":{}}`+"\n", 0o600)
	plan := Build(f.config(true))
	if plan.PreflightFailed() {
		t.Fatalf("preflight: %+v", plan.Output().Problems)
	}
	replacementA := `{"schema":1,"projects":{"movedA":{"root":"` + f.project + `","checks":{}}}}` + "\n"
	concurrentB := `{"schema":1,"projects":{"concurrentB":{"root":"` + f.project + `","checks":{}}}}` + "\n"
	var leftover string
	AfterItemVerifyHook = func(path string) {
		if path == trust {
			AfterItemVerifyHook = nil
			tmp := filepath.Join(f.stateDir, "replace-a.tmp")
			if err := os.WriteFile(tmp, []byte(replacementA), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(tmp, trust); err != nil {
				t.Fatal(err)
			}
		}
	}
	BeforeRestoreHook = func(original, moved string) {
		BeforeRestoreHook = nil
		leftover = moved
		tmp := filepath.Join(f.stateDir, "concurrent-b.tmp")
		if err := os.WriteFile(tmp, []byte(concurrentB), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, original); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { AfterItemVerifyHook = nil; BeforeRestoreHook = nil })
	got := Execute(plan, nil)
	AfterItemVerifyHook = nil
	BeforeRestoreHook = nil
	if got.Exit != 2 || got.Result != "conflict" {
		t.Fatalf("expected conflict without overwrite: %+v", got)
	}
	mustContent(t, trust, concurrentB)
	if leftover == "" {
		t.Fatal("missing private restore path")
	}
	mustExist(t, leftover, true)
	mustContent(t, leftover, replacementA)
	joined, _ := json.Marshal(got)
	if !strings.Contains(string(joined), leftover) {
		t.Fatalf("result did not report recovery path %s: %s", leftover, joined)
	}
	mustExist(t, f.exe, true)
}

func TestExecutableRestoreDoesNotOverwriteConcurrentInstall(t *testing.T) {
	f := newUninstallFixture(t)
	f.addInstallSentinels(t)
	plan := Build(f.config(false))
	if plan.PreflightFailed() {
		t.Fatalf("preflight: %+v", plan.Output().Problems)
	}
	replacementA := "#!/bin/sh\n# moved-approved-race-a\n"
	concurrentB := "#!/bin/sh\n# concurrent-install-b\n"
	BeforeExecutableRenameHook = func() {
		BeforeExecutableRenameHook = nil
		tmp := filepath.Join(f.installDir, "replace-a.tmp")
		if err := os.WriteFile(tmp, []byte(replacementA), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, f.exe); err != nil {
			t.Fatal(err)
		}
	}
	BeforeRestoreHook = func(original, moved string) {
		BeforeRestoreHook = nil
		tmp := filepath.Join(f.installDir, "concurrent-b.tmp")
		if err := os.WriteFile(tmp, []byte(concurrentB), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, original); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { BeforeExecutableRenameHook = nil; BeforeRestoreHook = nil })
	got := Execute(plan, nil)
	BeforeExecutableRenameHook = nil
	BeforeRestoreHook = nil
	if got.Exit != 2 || got.Result != "conflict" {
		t.Fatalf("expected restore conflict: %+v", got)
	}
	mustContent(t, f.exe, concurrentB)
	entries, _ := os.ReadDir(f.installDir)
	foundMoved := false
	for _, ent := range entries {
		if strings.HasPrefix(ent.Name(), ".xmochi-uninstall-") {
			foundMoved = true
			mustContent(t, filepath.Join(f.installDir, ent.Name()), replacementA)
		}
	}
	if !foundMoved {
		t.Fatal("moved object was not preserved at a recoverable quarantine path")
	}
	joined, _ := json.Marshal(got)
	if !strings.Contains(string(joined), ".xmochi-uninstall-") {
		t.Fatalf("result did not report recoverable quarantine path: %s", joined)
	}
}

func TestPurgeEmptyDirPartialFailureRetryCleansEmptyLayoutDir(t *testing.T) {
	f := newUninstallFixture(t)
	mkdirTest(t, f.stateDir, 0o700)
	writeTestFile(t, filepath.Join(f.stateDir, "trust.json"), `{"schema":1,"projects":{}}`+"\n", 0o600)
	checkDir := filepath.Join(f.stateDir, "sealed", "demo", "local-runner", "r1", "c1")
	writeValidReceiptDir(t, checkDir, "demo", "local-runner", "r1", "c1")
	if runtime.GOOS != "windows" {
		if err := os.Chmod(checkDir, 0o555); err != nil {
			t.Fatal(err)
		}
	}
	plan := Build(f.config(true))
	if plan.PreflightFailed() {
		t.Fatalf("preflight: %+v", plan.Output().Problems)
	}
	BeforeItemDeleteHook = func(path string) error {
		if path == checkDir {
			return os.ErrPermission
		}
		return nil
	}
	t.Cleanup(func() { BeforeItemDeleteHook = nil })
	got := Execute(plan, nil)
	BeforeItemDeleteHook = nil
	if got.Exit != 2 || got.Result != "partial_failed" {
		t.Fatalf("expected partial failure on empty dir: %+v", got)
	}
	mustExist(t, checkDir, true)
	entries, _ := os.ReadDir(checkDir)
	if len(entries) != 0 {
		t.Fatalf("check dir should be empty after files deleted: %v", entries)
	}
	retry := Execute(Build(f.config(true)), nil)
	if retry.Exit != 0 || retry.Result != "purged" {
		t.Fatalf("retry should clean already-empty approved dir: %+v", retry)
	}
	mustExist(t, checkDir, false)
	mustExist(t, filepath.Join(f.stateDir, "sealed"), false)
	mustExist(t, f.exe, false)
}

func TestRestoreFallbackDoesNotOverwriteConcurrentObject(t *testing.T) {
	f := newUninstallFixture(t)
	src := filepath.Join(f.base, "moved-old.tmp")
	dst := filepath.Join(f.base, "restore-target")
	writeTestFile(t, src, "approved-old\n", 0o600)
	forceRestoreFallbackForTest = true
	BeforeRestoreFallbackHook = func(destination string) {
		if err := os.WriteFile(destination, []byte("concurrent-new\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		forceRestoreFallbackForTest = false
		BeforeRestoreFallbackHook = nil
	})
	restored, err := restoreNoReplace(src, dst)
	forceRestoreFallbackForTest = false
	BeforeRestoreFallbackHook = nil
	if restored || err == nil {
		t.Fatalf("fallback restore must fail when concurrent object exists: restored=%v err=%v", restored, err)
	}
	mustContent(t, dst, "concurrent-new\n")
	mustContent(t, src, "approved-old\n")
}

func TestExecutableFirstMoveTargetConflictNoOverwrite(t *testing.T) {
	f := newUninstallFixture(t)
	f.addInstallSentinels(t)
	b, rerr := os.ReadFile(f.exe)
	if rerr != nil {
		t.Fatal(rerr)
	}
	orig := string(b)
	targetContent := "concurrent-target-owner\n"
	var targetPath string
	BeforeExecutableMoveHook = func(quarantine string) {
		BeforeExecutableMoveHook = nil
		targetPath = quarantine
		tmp := filepath.Join(f.installDir, "concurrent-target.tmp")
		if err := os.WriteFile(tmp, []byte(targetContent), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, quarantine); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { BeforeExecutableMoveHook = nil })
	plan := Build(f.config(false))
	if plan.PreflightFailed() {
		t.Fatalf("preflight: %+v", plan.Output().Problems)
	}
	got := Execute(plan, nil)
	BeforeExecutableMoveHook = nil
	if got.Exit != 2 || got.Result != "conflict" || !containsCode(got.Reasons, "plan_mismatch") {
		t.Fatalf("expected conflict on first move target collision: %+v", got)
	}
	if targetPath == "" {
		t.Fatal("move hook did not run")
	}
	mustExist(t, f.exe, true)
	mustContent(t, f.exe, orig)
	mustContent(t, targetPath, targetContent)
	if len(got.PendingCleanup) != 0 {
		t.Fatalf("conflict must not claim pending cleanup: %+v", got.PendingCleanup)
	}
}

func TestPOSIXPrivateVerifyMismatchAndRestoreConflictRetains(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX private isolation directory fixture")
	}
	f := newUninstallFixture(t)
	replacement := "#!/bin/sh\n# replaced-inside-private-dir\n"
	concurrent := "#!/bin/sh\n# concurrent-original-path\n"
	var privatePath, quarantinePath string
	BeforeExecutableMoveHook = func(q string) {
		quarantinePath = q
	}
	BeforePrivateVerifyHook = func(p string) {
		if strings.HasPrefix(filepath.Dir(p), filepath.Join(f.installDir, ".xmochi-uninstall-")) {
			BeforePrivateVerifyHook = nil
			privatePath = p
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(replacement), 0o755); err != nil {
				t.Fatal(err)
			}
			if quarantinePath == "" {
				t.Fatal("missing quarantine path")
			}
			if err := os.WriteFile(quarantinePath, []byte(concurrent), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(func() { BeforePrivateVerifyHook = nil; BeforeExecutableMoveHook = nil })
	plan := Build(f.config(false))
	if plan.PreflightFailed() {
		t.Fatalf("preflight: %+v", plan.Output().Problems)
	}
	got := Execute(plan, nil)
	BeforePrivateVerifyHook = nil
	BeforeExecutableMoveHook = nil
	if got.Exit != 2 || got.Result != "conflict" {
		t.Fatalf("expected conflict: %+v", got)
	}
	if len(got.Items) == 0 || got.Items[0].Reason != "identity_changed" {
		t.Fatalf("expected per-item identity_changed reason: %+v", got.Items)
	}
	if quarantinePath == "" {
		t.Fatal("move hook did not run")
	}
	mustContent(t, quarantinePath, concurrent)
	if privatePath == "" {
		t.Fatal("private verify hook did not run")
	}
	mustContent(t, privatePath, replacement)
	joined, _ := json.Marshal(got)
	if !strings.Contains(string(joined), privatePath) {
		t.Fatalf("result did not report private recovery path %s: %s", privatePath, joined)
	}
}

func TestPrivateIsolationSuccessLeavesNoTempDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX private isolation directory fixture")
	}
	f := newUninstallFixture(t)
	plan := Build(f.config(false))
	if plan.PreflightFailed() {
		t.Fatalf("preflight: %+v", plan.Output().Problems)
	}
	got := Execute(plan, nil)
	if got.Exit != 0 || got.Result != "uninstalled" {
		t.Fatalf("execute: %+v", got)
	}
	mustExist(t, f.exe, false)
	entries, err := os.ReadDir(f.installDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		if strings.HasPrefix(ent.Name(), ".xmochi-uninstall-") {
			t.Fatalf("private isolation residue left after success: %s", ent.Name())
		}
	}
}

func TestPOSIXReadonlyHardlinkRestoreCleanup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX hardlink restore fixture")
	}
	f := newUninstallFixture(t)
	src := filepath.Join(f.base, "staged-old.tmp")
	dst := filepath.Join(f.base, "restored.bin")
	other := filepath.Join(f.base, "other.bin")
	content := "#!/bin/sh\n# readonly-hardlink\n"
	writeTestFile(t, src, content, 0o555)
	if err := os.Link(src, other); err != nil {
		t.Fatal(err)
	}
	restored, err := restoreNoReplace(src, dst)
	if !restored || err != nil {
		t.Fatalf("restore failed: restored=%v err=%v", restored, err)
	}
	mustExist(t, src, false)
	for _, p := range []string{dst, other} {
		mustContent(t, p, content)
		fi, lerr := os.Lstat(p)
		if lerr != nil {
			t.Fatal(lerr)
		}
		if fi.Mode().Perm() != 0o555 {
			t.Fatalf("%s mode changed to %#o; shared inode was chmodded", p, fi.Mode().Perm())
		}
	}
}

func TestRestoreAfterLinkSourceReplacedNotDeleted(t *testing.T) {
	f := newUninstallFixture(t)
	src := filepath.Join(f.base, "staged-old.tmp")
	dst := filepath.Join(f.base, "restored.bin")
	writeTestFile(t, src, "approved-original\n", 0o600)
	AfterRestoreLinkHook = func(s, d string) {
		AfterRestoreLinkHook = nil
		if s != src || d != dst {
			return
		}
		if err := os.Remove(src); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(src, []byte("concurrent-replacement\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { AfterRestoreLinkHook = nil })
	restored, err := restoreNoReplace(src, dst)
	AfterRestoreLinkHook = nil
	if restored || err == nil {
		t.Fatalf("replacement must not be reported as verified restored: restored=%v err=%v", restored, err)
	}
	mustContent(t, dst, "approved-original\n")
	mustContent(t, src, "concurrent-replacement\n")
}

func TestPOSIXRestoreCleanupReplacementConflictRetainsBoth(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX restore cleanup isolation fixture")
	}
	f := newUninstallFixture(t)
	src := filepath.Join(f.base, "staged-old.tmp")
	dst := filepath.Join(f.base, "restored.bin")
	writeTestFile(t, src, "approved-original\n", 0o600)
	AfterRestoreLinkHook = func(s, d string) {
		AfterRestoreLinkHook = nil
		if s != src || d != dst {
			return
		}
		if err := os.Remove(src); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(src, []byte("replacement-in-staging\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { AfterRestoreLinkHook = nil; BeforeRestoreHook = nil })
	restored, err := restoreNoReplace(src, dst)
	AfterRestoreLinkHook = nil
	BeforeRestoreHook = nil
	if restored || err == nil {
		t.Fatalf("replacement must not be reported as verified restored: restored=%v err=%v", restored, err)
	}
	mustContent(t, dst, "approved-original\n")
	mustContent(t, src, "replacement-in-staging\n")
	if !strings.Contains(err.Error(), "保留两个名称") {
		t.Fatalf("error did not report preserving both names/new object: %v", err)
	}
}

func TestPOSIXPrivateIsolationTargetConflictKeepsBoth(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX private isolation directory fixture")
	}
	f := newUninstallFixture(t)
	orig, err := os.ReadFile(f.exe)
	if err != nil {
		t.Fatal(err)
	}
	conflictContent := "pre-existing-private-object\n"
	var conflictPath string
	BeforePrivateMoveHook = func(privateDir string) {
		BeforePrivateMoveHook = nil
		conflictPath = filepath.Join(privateDir, "object")
		if werr := os.WriteFile(conflictPath, []byte(conflictContent), 0o600); werr != nil {
			t.Fatal(werr)
		}
	}
	t.Cleanup(func() { BeforePrivateMoveHook = nil })
	plan := Build(f.config(false))
	if plan.PreflightFailed() {
		t.Fatalf("preflight: %+v", plan.Output().Problems)
	}
	got := Execute(plan, nil)
	BeforePrivateMoveHook = nil
	if got.Exit != 2 || got.Result != "conflict" {
		t.Fatalf("expected conflict on private target collision: %+v", got)
	}
	mustContent(t, f.exe, string(orig))
	if conflictPath == "" {
		t.Fatal("private move hook did not run")
	}
	mustContent(t, conflictPath, conflictContent)
}

func TestPOSIXEmptyDirVerifyMismatchRetainsReplacement(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX private isolation directory fixture")
	}
	base := realTemp(t)
	if err := os.Chmod(base, 0o700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "empty-approved")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}
	identity := fileIdentity(dir, info)
	concurrentContent := "concurrent-at-original-dir-path\n"
	var leftover string
	hookRan := false
	BeforePrivateVerifyHook = func(privatePath string) {
		BeforePrivateVerifyHook = nil
		hookRan = true
		leftover = privatePath
		if rerr := os.Remove(privatePath); rerr != nil {
			t.Fatal(rerr)
		}
		if merr := os.Mkdir(privatePath, 0o700); merr != nil {
			t.Fatal(merr)
		}
		if werr := os.WriteFile(dir, []byte(concurrentContent), 0o600); werr != nil {
			t.Fatal(werr)
		}
	}
	t.Cleanup(func() { BeforePrivateVerifyHook = nil })
	res := removeEmptyDirPlatform(dir, info, identity)
	BeforePrivateVerifyHook = nil
	if !hookRan {
		t.Fatalf("private verify hook did not run; res=%+v", res)
	}
	if res.status != "retained" || res.reason != "identity_changed" {
		t.Fatalf("expected retained/identity_changed: %+v", res)
	}
	if leftover == "" {
		t.Fatal("private verify hook did not run")
	}
	mustContent(t, dir, concurrentContent)
	fi, lerr := os.Lstat(leftover)
	if lerr != nil || !fi.IsDir() {
		t.Fatalf("replacement directory not retained at reported path %s: fi=%v err=%v", leftover, fi, lerr)
	}
	if !strings.Contains(res.msg, leftover) && res.leftover != leftover {
		t.Fatalf("result did not report recovery path %s: %+v", leftover, res)
	}
}

func TestRestoreBothNamesReplacedWithSameNewObject(t *testing.T) {
	f := newUninstallFixture(t)
	src := filepath.Join(f.base, "staged-old.tmp")
	dst := filepath.Join(f.base, "restored.bin")
	writeTestFile(t, src, "approved-original\n", 0o600)
	AfterRestoreLinkHook = func(s, d string) {
		AfterRestoreLinkHook = nil
		if s != src || d != dst {
			return
		}
		if err := os.Remove(src); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(dst); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(src, []byte("new-shared-object\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(src, dst); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { AfterRestoreLinkHook = nil })
	expected, cerr := captureRestoreExpectation(src)
	if cerr != nil {
		t.Fatal(cerr)
	}
	outcome, err := restoreNoReplaceChecked(src, dst, expected)
	AfterRestoreLinkHook = nil
	if !outcome.linkCreated || outcome.restoredVerified || err == nil {
		t.Fatalf("both names replaced must be linkCreated=true restoredVerified=false: outcome=%+v err=%v", outcome, err)
	}
	mustContent(t, src, "new-shared-object\n")
	mustContent(t, dst, "new-shared-object\n")
	if !strings.Contains(err.Error(), "保留两个名称") && !strings.Contains(err.Error(), "未核实") {
		t.Fatalf("error did not report preserving both names/new object and unverified restore: %v", err)
	}
}

func TestExecutableEarlyReturnsNoPendingCleanup(t *testing.T) {
	assertNoPending := func(t *testing.T, got core.UninstallOutput) {
		t.Helper()
		if len(got.PendingCleanup) != 0 {
			t.Fatalf("non-helper early return leaked PendingCleanup: %+v", got)
		}
		joined, _ := json.Marshal(got)
		text := string(joined)
		if strings.Contains(text, "pendingCleanup") || strings.Contains(text, "pending_cleanup") {
			t.Fatalf("non-helper early return mentions pending cleanup: %s", text)
		}
		for _, forbidden := range []string{"手动删除", "按路径删除"} {
			if strings.Contains(text, forbidden) {
				t.Fatalf("recovery output guides path deletion (%s): %s", forbidden, text)
			}
		}
	}

	t.Run("restored-but-staging-residual", func(t *testing.T) {
		f := newUninstallFixture(t)
		f.addInstallSentinels(t)
		plan := Build(f.config(false))
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		changed := "#!/bin/sh\n# changed-before-rename\n"
		stagingReplacement := "#!/bin/sh\n# changed-after-link\n"
		var quarantine string
		BeforeExecutableMoveHook = func(q string) { quarantine = q }
		BeforeExecutableRenameHook = func() {
			BeforeExecutableRenameHook = nil
			tmp := filepath.Join(f.installDir, "changed-before.tmp")
			if err := os.WriteFile(tmp, []byte(changed), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(tmp, f.exe); err != nil {
				t.Fatal(err)
			}
		}
		AfterRestoreLinkHook = func(s, d string) {
			if s != quarantine || d != f.exe {
				return
			}
			AfterRestoreLinkHook = nil
			if err := os.Remove(s); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(s, []byte(stagingReplacement), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		t.Cleanup(func() {
			BeforeExecutableRenameHook = nil
			BeforeExecutableMoveHook = nil
			AfterRestoreLinkHook = nil
		})
		got := Execute(plan, nil)
		BeforeExecutableRenameHook = nil
		BeforeExecutableMoveHook = nil
		AfterRestoreLinkHook = nil
		if got.Exit != 2 || got.Result != "conflict" {
			t.Fatalf("expected conflict for restored-residual early return: %+v", got)
		}
		assertNoPending(t, got)
		mustContent(t, f.exe, changed)
		if quarantine == "" {
			t.Fatal("missing quarantine path")
		}
		mustContent(t, quarantine, stagingReplacement)
		joined, _ := json.Marshal(got)
		quoted, _ := json.Marshal(quarantine)
		if !strings.Contains(string(joined), string(quoted)) {
			t.Fatalf("staging residual path not reported: %s", joined)
		}
	})

	t.Run("unable-to-restore-changed-object", func(t *testing.T) {
		f := newUninstallFixture(t)
		plan := Build(f.config(false))
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		changed := "#!/bin/sh\n# changed-before-rename-conflict\n"
		concurrent := "#!/bin/sh\n# concurrent-original\n"
		var quarantine string
		BeforeExecutableRenameHook = func() {
			BeforeExecutableRenameHook = nil
			tmp := filepath.Join(f.installDir, "changed-before.tmp")
			if err := os.WriteFile(tmp, []byte(changed), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(tmp, f.exe); err != nil {
				t.Fatal(err)
			}
		}
		BeforeRestoreHook = func(original, moved string) {
			if original == f.exe {
				BeforeRestoreHook = nil
				quarantine = moved
				if err := os.WriteFile(f.exe, []byte(concurrent), 0o755); err != nil {
					t.Fatal(err)
				}
			}
		}
		t.Cleanup(func() { BeforeExecutableRenameHook = nil; BeforeRestoreHook = nil })
		got := Execute(plan, nil)
		BeforeExecutableRenameHook = nil
		BeforeRestoreHook = nil
		if got.Exit != 2 || got.Result != "conflict" {
			t.Fatalf("expected conflict for unable-restore early return: %+v", got)
		}
		assertNoPending(t, got)
		mustContent(t, f.exe, concurrent)
		if quarantine == "" {
			t.Fatal("missing quarantine path")
		}
		mustContent(t, quarantine, changed)
		joined, _ := json.Marshal(got)
		quoted, _ := json.Marshal(quarantine)
		if !strings.Contains(string(joined), string(quoted)) {
			t.Fatalf("quarantine path not reported: %s", joined)
		}
	})

	t.Run("original-path-query-error", func(t *testing.T) {
		f := newUninstallFixture(t)
		original, err := os.ReadFile(f.exe)
		if err != nil {
			t.Fatal(err)
		}
		plan := Build(f.config(false))
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		var quarantine string
		BeforeExecutableMoveHook = func(q string) { quarantine = q }
		ExecutableOriginalLstatHook = func(path string) (os.FileInfo, error) {
			if path == f.exe {
				return nil, os.ErrPermission
			}
			return os.Lstat(path)
		}
		t.Cleanup(func() { BeforeExecutableMoveHook = nil; ExecutableOriginalLstatHook = nil })
		got := Execute(plan, nil)
		BeforeExecutableMoveHook = nil
		ExecutableOriginalLstatHook = nil
		if got.Exit != 2 || got.Result != "conflict" {
			t.Fatalf("expected conflict for original path query error: %+v", got)
		}
		assertNoPending(t, got)
		if quarantine == "" {
			t.Fatal("missing quarantine path")
		}
		mustContent(t, quarantine, string(original))
		joined, _ := json.Marshal(got)
		quoted, _ := json.Marshal(quarantine)
		if !strings.Contains(string(joined), string(quoted)) {
			t.Fatalf("quarantine path not reported: %s", joined)
		}
	})
}

func TestRestoreCleanupResidualVerifiedOutcome(t *testing.T) {
	f := newUninstallFixture(t)
	src := filepath.Join(f.base, "staged-approved.tmp")
	dst := filepath.Join(f.base, "restored-approved.bin")
	writeTestFile(t, src, "approved-original\n", 0o600)
	RestoreCleanupAfterVerifyHook = func(s, d string) error {
		RestoreCleanupAfterVerifyHook = nil
		if s != src || d != dst {
			return nil
		}
		return errors.New("injected staging cleanup failure")
	}
	t.Cleanup(func() { RestoreCleanupAfterVerifyHook = nil })
	expected, cerr := captureRestoreExpectation(src)
	if cerr != nil {
		t.Fatal(cerr)
	}
	outcome, err := restoreNoReplaceChecked(src, dst, expected)
	RestoreCleanupAfterVerifyHook = nil
	if !outcome.linkCreated || !outcome.restoredVerified || err == nil {
		t.Fatalf("expected linkCreated+restoredVerified with cleanup residual error: outcome=%+v err=%v", outcome, err)
	}
	mustContent(t, src, "approved-original\n")
	mustContent(t, dst, "approved-original\n")
	if !strings.Contains(err.Error(), "原件已核实恢复") && !strings.Contains(err.Error(), "原核准对象已在恢复路径核实") {
		t.Fatalf("cleanup residual error should state verified original restored: %v", err)
	}
}

func TestExecutableRestoreOutcomeDistinction(t *testing.T) {
	setupChangedQuarantine := func(t *testing.T, f *uninstallFixture, changed string, quarantine *string, afterLink func(quarantine string)) *Plan {
		t.Helper()
		plan := Build(f.config(false))
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		BeforeExecutableMoveHook = func(q string) { *quarantine = q }
		BeforeExecutableRenameHook = func() {
			BeforeExecutableRenameHook = nil
			tmp := filepath.Join(f.installDir, "changed-before.tmp")
			if err := os.WriteFile(tmp, []byte(changed), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(tmp, f.exe); err != nil {
				t.Fatal(err)
			}
		}
		if afterLink != nil {
			AfterRestoreLinkHook = func(s, d string) {
				if *quarantine != "" && s == *quarantine && d == f.exe {
					afterLink(*quarantine)
				}
			}
		}
		t.Cleanup(func() {
			BeforeExecutableRenameHook = nil
			BeforeExecutableMoveHook = nil
			AfterRestoreLinkHook = nil
			RestoreCleanupAfterVerifyHook = nil
			BeforeRestoreHook = nil
		})
		return plan
	}

	t.Run("double-name-replaced-same-new-object-no-restored-claim", func(t *testing.T) {
		f := newUninstallFixture(t)
		changed := "#!/bin/sh\n# changed-before-rename\n"
		newObject := "#!/bin/sh\n# replacement-new-object\n"
		var quarantine string
		plan := setupChangedQuarantine(t, f, changed, &quarantine, func(q string) {
			if err := os.Remove(f.exe); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(q); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f.exe, []byte(newObject), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(f.exe, q); err != nil {
				t.Fatal(err)
			}
		})
		got := Execute(plan, nil)
		if got.Exit != 2 || got.Result != "conflict" {
			t.Fatalf("expected conflict exit 2: %+v", got)
		}
		if len(got.PendingCleanup) != 0 {
			t.Fatalf("must not claim pendingCleanup: %+v", got.PendingCleanup)
		}
		mustContent(t, f.exe, newObject)
		mustContent(t, quarantine, newObject)
		var itemMsg string
		for _, it := range got.Items {
			if it.Path == f.exe {
				itemMsg = it.Message
			}
		}
		if itemMsg == "" {
			t.Fatalf("missing executable item message: %+v", got.Items)
		}
		if strings.Contains(itemMsg, "已恢复") {
			t.Fatalf("double replacement must not claim restored: %s", itemMsg)
		}
		if !strings.Contains(itemMsg, "未核实") || !strings.Contains(itemMsg, f.exe) || !strings.Contains(itemMsg, quarantine) {
			t.Fatalf("message must report unverified state and both positions: %s", itemMsg)
		}
		joined, _ := json.Marshal(got)
		if strings.Contains(string(joined), "pendingCleanup") || strings.Contains(string(joined), "已恢复") {
			t.Fatalf("JSON must not claim pending or restored: %s", joined)
		}
		for _, forbidden := range []string{"手动删除", "按路径删除"} {
			if strings.Contains(string(joined), forbidden) {
				t.Fatalf("JSON guides blind path deletion: %s", joined)
			}
		}
	})

	t.Run("verified-original-restored-with-staging-residual", func(t *testing.T) {
		f := newUninstallFixture(t)
		changed := "#!/bin/sh\n# verified-original-restored\n"
		var quarantine string
		plan := setupChangedQuarantine(t, f, changed, &quarantine, nil)
		RestoreCleanupAfterVerifyHook = func(s, d string) error {
			if s == quarantine && d == f.exe {
				RestoreCleanupAfterVerifyHook = nil
				return errors.New("injected staging cleanup residual")
			}
			return nil
		}
		got := Execute(plan, nil)
		if got.Exit != 2 || got.Result != "conflict" || len(got.PendingCleanup) != 0 {
			t.Fatalf("expected incomplete conflict without pendingCleanup: %+v", got)
		}
		mustContent(t, f.exe, changed)
		mustContent(t, quarantine, changed)
		var itemMsg string
		for _, it := range got.Items {
			if it.Path == f.exe {
				itemMsg = it.Message
			}
		}
		if !strings.Contains(itemMsg, "原件已恢复") || !strings.Contains(itemMsg, "暂存副本残留于") || !strings.Contains(itemMsg, quarantine) {
			t.Fatalf("positive cleanup residual message inaccurate: %s", itemMsg)
		}
		joined, _ := json.Marshal(got)
		if strings.Contains(string(joined), "pendingCleanup") || strings.Contains(string(joined), "pending_cleanup") {
			t.Fatalf("must not claim helper pending cleanup: %s", joined)
		}
	})

	t.Run("restore-target-replaced-by-directory-unverified", func(t *testing.T) {
		f := newUninstallFixture(t)
		changed := "#!/bin/sh\n# changed-before-dst-dir\n"
		var quarantine string
		plan := setupChangedQuarantine(t, f, changed, &quarantine, func(q string) {
			if err := os.Remove(f.exe); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(f.exe, 0o700); err != nil {
				t.Fatal(err)
			}
		})
		got := Execute(plan, nil)
		if got.Exit != 2 || got.Result != "conflict" || len(got.PendingCleanup) != 0 {
			t.Fatalf("expected conflict exit2 no pending: %+v", got)
		}
		mustContent(t, quarantine, changed)
		if fi, err := os.Lstat(f.exe); err != nil || !fi.IsDir() {
			t.Fatalf("replacement directory at destination not preserved: fi=%v err=%v", fi, err)
		}
		var itemMsg string
		for _, it := range got.Items {
			if it.Path == f.exe {
				itemMsg = it.Message
			}
		}
		if strings.Contains(itemMsg, "已恢复") || !strings.Contains(itemMsg, "未核实") || !strings.Contains(itemMsg, quarantine) {
			t.Fatalf("destination replacement message inaccurate: %s", itemMsg)
		}
	})

	t.Run("destination-occupied-link-not-created", func(t *testing.T) {
		f := newUninstallFixture(t)
		changed := "#!/bin/sh\n# changed-before-conflict\n"
		concurrent := "#!/bin/sh\n# concurrent-destination\n"
		var quarantine string
		plan := setupChangedQuarantine(t, f, changed, &quarantine, nil)
		BeforeRestoreHook = func(original, moved string) {
			if original == f.exe {
				quarantine = moved
				BeforeRestoreHook = nil
				if err := os.WriteFile(f.exe, []byte(concurrent), 0o755); err != nil {
					t.Fatal(err)
				}
			}
		}
		got := Execute(plan, nil)
		if got.Exit != 2 || got.Result != "conflict" || len(got.PendingCleanup) != 0 {
			t.Fatalf("expected conflict exit2 no pending: %+v", got)
		}
		mustContent(t, f.exe, concurrent)
		mustContent(t, quarantine, changed)
		var itemMsg string
		for _, it := range got.Items {
			if it.Path == f.exe {
				itemMsg = it.Message
			}
		}
		if strings.Contains(itemMsg, "已恢复") || !strings.Contains(itemMsg, "无法恢复原路径") || !strings.Contains(itemMsg, quarantine) {
			t.Fatalf("link-not-created message inaccurate: %s", itemMsg)
		}
	})
}
