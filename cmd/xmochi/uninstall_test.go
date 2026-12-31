package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/adapter"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func isolatedUninstallEnv(t *testing.T, home string) ([]string, string, string) {
	t.Helper()
	env := testEnv(home, "", "")
	env = append(env, "XMOCHI_NO_UPDATE_CHECK=1")
	switch runtime.GOOS {
	case "darwin":
		return env, filepath.Join(home, "Library", "Application Support", "xmochi"), filepath.Join(home, "Library", "Caches", "xmochi")
	case "windows":
		return env, filepath.Join(home, "AppData", "xmochi"), filepath.Join(home, "LocalAppData", "xmochi")
	default:
		xdgCfg := filepath.Join(home, "xdg-config")
		xdgCache := filepath.Join(home, "xdg-cache")
		env = append(env, "XDG_CONFIG_HOME="+xdgCfg, "XDG_CACHE_HOME="+xdgCache)
		return env, filepath.Join(xdgCfg, "xmochi"), filepath.Join(xdgCache, "xmochi")
	}
}

type cliUninstallFixture struct {
	bin     string
	home    string
	install string
	exe     string
	other   string
	state   string
	cache   string
	project string
	env     []string
}

func newCLIUninstallFixture(t *testing.T) *cliUninstallFixture {
	t.Helper()
	bin := buildTestBinary(t, "v0.4.1")
	home := evalTempDir(t)
	f := &cliUninstallFixture{bin: bin, home: home}
	f.env, f.state, f.cache = isolatedUninstallEnv(t, home)
	f.install = filepath.Join(home, "bin")
	f.exe = filepath.Join(f.install, testExeName())
	f.other = filepath.Join(home, "other-bin", testExeName())
	f.project = filepath.Join(home, "project")
	if err := os.MkdirAll(f.install, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(f.install, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(f.other), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(f.other), 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{f.exe, f.other} {
		if err := os.WriteFile(p, data, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{".xmochi-old-sentinel", ".xmochi-update-sentinel", ".xmochi-install-sentinel", "unrelated.txt"} {
		if err := os.WriteFile(filepath.Join(f.install, name), []byte("sentinel:"+name+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(f.project, ".xmochi"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.project, ".xmochi", "project.json"), []byte(`{"schema":1}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

func cliValidRegistrationJSON(project, producer string) string {
	return `{"schema":1,"project":"` + project + `","producer":"` + producer + `","generation":1,"enabled":true,"checks":[],"profile":"xmochi-local-v1","maxAgeSeconds":3600,"revokedRuns":[]}` + "\n"
}

func cliValidPlanJSON(t *testing.T, project, run string) string {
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

func cliWriteValidProposal(t *testing.T, dir, project string) {
	t.Helper()
	prop := core.BaselineProposal{
		Project: project, Check: "check1", Module: "root", Analysis: "Go", Rule: "gofmt", Version: "1",
		IdentityVersion: "1", Scope: []string{"."}, Entries: []core.ProposalEntry{}, History: "HEAD", HistoryArg: "HEAD",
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
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, prop.ID+".json")
	if err := os.WriteFile(path, append(b, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
}

func cliWriteValidReceiptDir(t *testing.T, dir, project, producer, run, check string) {
	t.Helper()
	write := func(p, data string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
	}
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
	write(filepath.Join(dir, "inputs.bin"), string(inputRaw), 0o444)
	write(filepath.Join(dir, "report.json"), string(reportRaw), 0o444)
	write(filepath.Join(dir, "attachment.txt"), string(artifactRaw), 0o444)
	write(filepath.Join(dir, "receipt.json"), string(b)+"\n", 0o444)
}

func (f *cliUninstallFixture) addRichState(t *testing.T) []string {
	t.Helper()
	writeCLI := func(p, data string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(f.state, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(f.state, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(f.cache, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(f.cache, 0o700); err != nil {
		t.Fatal(err)
	}
	baseline := filepath.Join(f.home, "baseline.json")
	scanner := filepath.Join(f.home, "sonar-scanner")
	credTarget := filepath.Join(f.home, "credential-target.txt")
	writeCLI(baseline, `{"schema":1}`+"\n", 0o600)
	writeCLI(scanner, "#!/bin/sh\nexit 0\n", 0o755)
	writeCLI(credTarget, "credential-target-keep\n", 0o600)
	trust := map[string]any{"schema": 1, "projects": map[string]any{
		"demo":  map[string]any{"root": f.project, "baselinePath": baseline, "checks": map[string]any{}},
		"other": map[string]any{"root": filepath.Join(f.home, "other-project"), "checks": map[string]any{}},
	}}
	tb, _ := json.Marshal(trust)
	writeCLI(filepath.Join(f.state, "trust.json"), string(tb)+"\n", 0o600)
	writeCLI(filepath.Join(f.state, "registry", "demo", "local-runner.json"), cliValidRegistrationJSON("demo", "local-runner"), 0o600)
	sealed := filepath.Join(f.state, "sealed", "demo", "local-runner", "r1", "c1")
	cliWriteValidReceiptDir(t, sealed, "demo", "local-runner", "r1", "c1")
	if err := os.Chmod(sealed, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = filepath.Walk(f.home, func(p string, fi os.FileInfo, err error) error {
			if err == nil && fi.Mode()&os.ModeSymlink == 0 && fi.IsDir() {
				_ = os.Chmod(p, 0o700)
			}
			return nil
		})
	})
	writeCLI(filepath.Join(f.state, "plans", "demo", "r1.json"), cliValidPlanJSON(t, "demo", "r1"), 0o600)
	cliWriteValidProposal(t, filepath.Join(f.state, "proposals", "demo"), "demo")
	writeCLI(filepath.Join(f.state, "repos", "demo.json"), `{"schema":1,"project":"demo","root":"`+f.project+`","repoCommonDir":"`+filepath.Join(f.project, ".git")+`","repoIdentity":"`+strings.Repeat("a", 64)+`","enabled":true,"revision":1}`+"\n", 0o600)
	cliWriteValidReceiptDir(t, filepath.Join(f.state, "receipt-staging", "0123456789abcdef0123456789abcdef"), "demo", "local-runner", "r1", "c1")
	writeCLI(filepath.Join(f.state, "sonar", "services.json"), `{"schema":1,"services":[]}`+"\n", 0o600)
	writeCLI(filepath.Join(f.state, "sonar", "bindings", "demo.json"), `{"schema":1,"project":"demo","revision":0,"service":null,"key":null}`+"\n", 0o600)
	auto, _ := json.Marshal(map[string]any{
		"schema": 1, "project": "demo", "root": f.project, "service": "svc", "key": "key",
		"bindingRevision": 0, "trustRevision": 0, "scanner": scanner,
		"scannerDigest": strings.Repeat("b", 64), "enabled": true, "revision": 1, "mappings": []any{},
	})
	writeCLI(filepath.Join(f.state, "sonar", "auto", "demo.json"), string(auto)+"\n", 0o600)
	writeCLI(filepath.Join(f.state, "sonar", "credentials", "demo", "svc", "key.json"), `{"schema":1,"project":"demo","service":"svc","key":"key","identity":"id","scopes":["scan"],"token":"SECRET_TOKEN_552_CLI"}`+"\n", 0o600)
	writeCLI(filepath.Join(f.state, "sonar", "facts", "ops", "demo", "svc", "key", "status.json"), `{"schema":1}`+"\n", 0o600)
	writeCLI(filepath.Join(f.state, "unknown-state.txt"), "unknown-state\n", 0o600)
	if err := os.MkdirAll(filepath.Join(f.state, "locks"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(f.state, "locks"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeCLI(filepath.Join(f.state, "locks", "sonar.lock"), "", 0o600)
	writeCLI(filepath.Join(f.cache, "update-check.json"), `{"schema":1,"checkedAt":"2026-01-01T00:00:00Z","latestVersion":"v0.4.1"}`+"\n", 0o600)
	writeCLI(filepath.Join(f.cache, "update-check.lock"), "", 0o600)
	if err := os.MkdirAll(filepath.Join(f.cache, "runs", "run-r1-c1-123456789"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(f.cache, "runs", "run-r1-c1-123456789"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeCLI(filepath.Join(f.cache, "unknown-cache.txt"), "unknown-cache\n", 0o600)
	return []string{
		baseline, scanner, credTarget, f.other,
		filepath.Join(f.install, ".xmochi-old-sentinel"),
		filepath.Join(f.install, ".xmochi-update-sentinel"),
		filepath.Join(f.install, ".xmochi-install-sentinel"),
		filepath.Join(f.state, "unknown-state.txt"),
		filepath.Join(f.state, "sonar", "facts", "ops", "demo", "svc", "key", "status.json"),
		filepath.Join(f.state, "locks"),
		filepath.Join(f.cache, "update-check.lock"),
		filepath.Join(f.cache, "unknown-cache.txt"),
		filepath.Join(f.project, ".xmochi", "project.json"),
	}
}

func existsCLI(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

const ptyHelperScript = `import os, pty, select, sys, signal
pid, fd = pty.fork()
if pid == 0:
    os.execvpe(sys.argv[1], sys.argv[1:], os.environ)
stdin_open = True
seen = b''
cancel_on_prompt = os.environ.get('PTY_CANCEL_ON_PROMPT') == '1'
cancelled = False
while True:
    rlist = [fd] + ([0] if stdin_open else [])
    r, _, _ = select.select(rlist, [], [])
    if 0 in r:
        data = os.read(0, 4096)
        if data:
            os.write(fd, data)
        else:
            stdin_open = False
            try:
                os.write(fd, b'\x04\x04')
            except OSError:
                pass
    if fd in r:
        try:
            out = os.read(fd, 4096)
        except OSError:
            break
        if not out:
            break
        os.write(1, out)
        seen += out
        if cancel_on_prompt and not cancelled and b'[y/N]' in seen:
            cancelled = True
            try:
                os.kill(pid, signal.SIGINT)
            except OSError:
                pass
try:
    os.close(fd)
except OSError:
    pass
_, status = os.waitpid(pid, 0)
sys.exit(os.waitstatus_to_exitcode(status) if hasattr(os, 'waitstatus_to_exitcode') else (2 if not os.WIFEXITED(status) else os.WEXITSTATUS(status)))
`

func ptyCommand(bin string, args []string) (*exec.Cmd, error) {
	if runtime.GOOS == "windows" {
		return nil, os.ErrInvalid
	}
	py, err := exec.LookPath("python3")
	if err != nil {
		return nil, err
	}
	a := []string{"-c", ptyHelperScript, bin}
	a = append(a, args...)
	return exec.Command(py, a...), nil
}

func runPty(t *testing.T, bin string, args []string, env []string, dir, input string) (string, string, int) {
	t.Helper()
	cmd, err := ptyCommand(bin, args)
	if err != nil {
		t.Skipf("pty helper unavailable: %v", err)
	}
	cmd.Env = env
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(input)
	var out syncBuffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd = exec.CommandContext(ctx, cmd.Path, cmd.Args[1:]...)
	cmd.Env = env
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(input)
	cmd.Stdout = &out
	cmd.Stderr = &out
	err = cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("run pty %v timed out: %q", args, out.String())
	}
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatalf("run pty %v: %v", args, err)
		}
	}
	return out.String(), "", code
}

func TestCLIUninstallNonInteractiveAndJSONContracts(t *testing.T) {
	f := newCLIUninstallFixture(t)
	keep := f.addRichState(t)
	before, err := os.ReadFile(f.exe)
	if err != nil {
		t.Fatal(err)
	}

	// Non-TTY text refuses/requires confirmation with zero deletion.
	stdout, stderr, code := runTestBinary(t, f.exe, []string{"uninstall"}, f.home, f.env)
	if code != 2 || !strings.Contains(stdout, "confirmation_required") || strings.Contains(stdout, "[y/N]") {
		t.Fatalf("non-tty default wrong: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if existsCLI(f.exe) == false {
		t.Fatal("non-tty uninstall deleted executable")
	}
	for _, p := range keep {
		if !existsCLI(p) {
			t.Fatalf("non-tty uninstall deleted %s", p)
		}
	}

	// --json default: single JSON line, stderr empty, confirmation_required.
	stdout, stderr, code = runTestBinary(t, f.exe, []string{"--json", "uninstall"}, f.home, f.env)
	if code != 2 || stderr != "" || strings.Count(strings.TrimSpace(stdout), "\n") != 0 {
		t.Fatalf("json default contract wrong: code=%d stderr=%q stdout=%q", code, stderr, stdout)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("json default invalid: %v %q", err, stdout)
	}
	if doc["schema"] != float64(1) || doc["command"] != "uninstall" || doc["project"] != nil ||
		doc["status"] != "incomplete" || doc["exit"] != float64(2) ||
		doc["result"] != "confirmation_required" || doc["purge"] != false {
		t.Fatalf("json default fields wrong: %v", doc)
	}
	reasons, _ := doc["reasons"].([]any)
	if len(reasons) != 1 || reasons[0] != "confirmation_required" {
		t.Fatalf("json default reasons wrong: %v", doc["reasons"])
	}
	items, _ := doc["items"].([]any)
	if len(items) == 0 {
		t.Fatalf("json default missing plan items: %v", doc)
	}
	first := items[0].(map[string]any)
	if first["path"] != f.exe || first["action"] != "delete" || first["status"] != "skipped" || first["reason"] != "confirmation_required" {
		t.Fatalf("executable plan item wrong: %v", first)
	}

	// --json --purge: shared impact/projects/retained plan, still zero deletion.
	stdout, stderr, code = runTestBinary(t, f.exe, []string{"--json", "uninstall", "--purge"}, f.home, f.env)
	if code != 2 || stderr != "" {
		t.Fatalf("json purge refusal wrong: code=%d stderr=%q stdout=%q", code, stderr, stdout)
	}
	if strings.Contains(stdout, "SECRET_TOKEN_552_CLI") {
		t.Fatal("purge JSON plan leaked credential token")
	}
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatal(err)
	}
	if doc["purge"] != true || doc["result"] != "confirmation_required" {
		t.Fatalf("json purge fields wrong: %v", doc)
	}
	impact, _ := doc["impact"].([]any)
	if len(impact) == 0 || !strings.Contains(stdout, "共享") || !strings.Contains(stdout, "远端") {
		t.Fatalf("purge impact missing: %v", doc)
	}
	projects, _ := doc["projects"].([]any)
	if len(projects) != 2 {
		t.Fatalf("purge projects missing: %v", doc["projects"])
	}
	if !existsCLI(f.exe) {
		t.Fatal("json purge refusal deleted executable")
	}
	got, _ := os.ReadFile(f.exe)
	if !bytes.Equal(got, before) {
		t.Fatal("json purge refusal changed executable")
	}
	for _, p := range keep {
		if !existsCLI(p) {
			t.Fatalf("json purge refusal deleted %s", p)
		}
	}

	// Text --purge without TTY also refuses with zero deletion.
	stdout, stderr, code = runTestBinary(t, f.exe, []string{"uninstall", "--purge"}, f.home, f.env)
	if code != 2 || !strings.Contains(stdout, "confirmation_required") || strings.Contains(stdout, "[y/N]") {
		t.Fatalf("non-tty purge wrong: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if !existsCLI(f.exe) || !existsCLI(filepath.Join(f.state, "trust.json")) {
		t.Fatal("non-tty purge deleted files")
	}

	// Help/usage contracts.
	stdout, stderr, code = runTestBinary(t, f.bin, []string{"help", "uninstall"}, f.home, f.env)
	if code != 0 || stderr != "" || !strings.Contains(stdout, "--purge") || !strings.Contains(stdout, "confirmation") {
		t.Fatalf("help uninstall wrong: code=%d out=%q err=%q", code, stdout, stderr)
	}
	stdout, stderr, code = runTestBinary(t, f.bin, []string{"uninstall", "--help"}, f.home, f.env)
	if code != 0 || stderr != "" || !strings.Contains(stdout, "uninstall") || !strings.Contains(stdout, "Exit codes") {
		t.Fatalf("uninstall --help wrong: code=%d out=%q err=%q", code, stdout, stderr)
	}
	stdout, stderr, code = runTestBinary(t, f.bin, []string{"--json", "uninstall", "--help"}, f.home, f.env)
	if code != 2 || stderr != "" {
		t.Fatalf("json help wrong: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil || doc["reasons"].([]any)[0] != "usage_error" {
		t.Fatalf("json help must be usage_error JSON: %v %q", err, stdout)
	}
	for _, args := range [][]string{{"uninstall", "--bogus"}, {"uninstall", "--purge", "--purge"}} {
		_, stderr, code := runTestBinary(t, f.bin, args, f.home, f.env)
		if code != 2 || !strings.Contains(stderr, "usage_error:") {
			t.Fatalf("%v should usage_error exit2: code=%d stderr=%q", args, code, stderr)
		}
	}
}

func TestCLIUninstallInteractiveDefaultAndRefusals(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("pty helper not available on Windows")
	}
	f := newCLIUninstallFixture(t)
	f.addRichState(t)
	keep := []string{
		filepath.Join(f.install, ".xmochi-old-sentinel"),
		filepath.Join(f.install, ".xmochi-update-sentinel"),
		filepath.Join(f.install, ".xmochi-install-sentinel"),
		filepath.Join(f.install, "unrelated.txt"),
		f.other,
		filepath.Join(f.state, "trust.json"),
		filepath.Join(f.cache, "update-check.json"),
		filepath.Join(f.project, ".xmochi", "project.json"),
	}
	for name, input := range map[string]string{
		"refuse-n":     "n\n",
		"refuse-empty": "\n",
		"refuse-other": "maybe\n",
		"refuse-noeol": "y",
		"refuse-eof":   "",
	} {
		out, _, code := runPty(t, f.exe, []string{"uninstall"}, f.env, f.home, input)
		if code != 2 || strings.Contains(out, "uninstalled · pass") {
			t.Fatalf("%s expected exit2 refused: code=%d out=%q", name, code, out)
		}
		if !strings.Contains(out, "refused") && !strings.Contains(out, "未确认") {
			t.Fatalf("%s missing refusal output: %q", name, out)
		}
		if !existsCLI(f.exe) {
			t.Fatalf("%s deleted executable", name)
		}
		for _, p := range keep {
			if !existsCLI(p) {
				t.Fatalf("%s deleted %s", name, p)
			}
		}
	}

	// Confirm with y: only current executable removed; user data and install
	// backups/sentinels remain.
	out, _, code := runPty(t, f.exe, []string{"uninstall"}, f.env, f.home, "y\n")
	if code != 0 || !strings.Contains(out, "uninstalled") || !strings.Contains(out, "exit 0") {
		t.Fatalf("confirm y failed: code=%d out=%q", code, out)
	}
	if existsCLI(f.exe) {
		t.Fatal("confirm y did not remove executable")
	}
	for _, p := range keep {
		if !existsCLI(p) {
			t.Fatalf("confirm y deleted %s", p)
		}
	}
}

func TestCLIUninstallInteractiveCancel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("pty helper not available on Windows")
	}
	f := newCLIUninstallFixture(t)
	f.addRichState(t)
	cmd, err := ptyCommand(f.exe, []string{"uninstall"})
	if err != nil {
		t.Skipf("pty helper unavailable: %v", err)
	}
	cmd.Env = append(append([]string{}, f.env...), "PTY_CANCEL_ON_PROMPT=1")
	cmd.Dir = f.home
	pipe, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pipe.Close()
	var out syncBuffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case waitErr := <-done:
		code := 0
		if waitErr != nil {
			if ee, ok := waitErr.(*exec.ExitError); ok {
				code = ee.ExitCode()
			} else {
				t.Fatal(waitErr)
			}
		}
		if code != 2 || !strings.Contains(out.String(), "canceled") {
			t.Fatalf("cancel expected exit2 canceled: code=%d out=%q", code, out.String())
		}
		if !existsCLI(f.exe) || !existsCLI(filepath.Join(f.state, "trust.json")) {
			t.Fatal("cancel deleted files")
		}
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("cancel test timed out: %q", out.String())
	}
}

func TestCLIUninstallInteractivePurgeImpactAndRetention(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("pty helper not available on Windows")
	}
	f := newCLIUninstallFixture(t)
	keep := f.addRichState(t)
	out, _, code := runPty(t, f.exe, []string{"uninstall", "--purge"}, f.env, f.home, "yes\n")
	if code != 0 || !strings.Contains(out, "purged") || !strings.Contains(out, "exit 0") {
		t.Fatalf("purge yes failed: code=%d out=%q", code, out)
	}
	if strings.Contains(out, "SECRET_TOKEN_552_CLI") {
		t.Fatalf("purge output leaked token: %q", out)
	}
	for _, want := range []string{f.state, f.cache, "共享", "远端", "demo, other", "retained"} {
		if !strings.Contains(out, want) {
			t.Fatalf("purge output missing %q:\n%s", want, out)
		}
	}
	if existsCLI(f.exe) {
		t.Fatal("purge did not remove executable")
	}
	for _, gone := range []string{
		filepath.Join(f.state, "trust.json"),
		filepath.Join(f.state, "registry"),
		filepath.Join(f.state, "sealed"),
		filepath.Join(f.state, "plans"),
		filepath.Join(f.state, "proposals"),
		filepath.Join(f.state, "repos"),
		filepath.Join(f.state, "receipt-staging"),
		filepath.Join(f.state, "sonar", "services.json"),
		filepath.Join(f.state, "sonar", "bindings"),
		filepath.Join(f.state, "sonar", "auto"),
		filepath.Join(f.state, "sonar", "credentials"),
		filepath.Join(f.cache, "update-check.json"),
		filepath.Join(f.cache, "runs"),
	} {
		if existsCLI(gone) {
			t.Fatalf("purge should remove %s", gone)
		}
	}
	for _, p := range keep {
		if !existsCLI(p) {
			t.Fatalf("purge deleted protected path %s", p)
		}
	}
}

func TestCLIUninstallPreflightAndLockBusyZeroDelete(t *testing.T) {
	f := newCLIUninstallFixture(t)
	f.addRichState(t)
	// Pending journal conflict via JSON preflight (no deletion).
	if err := os.WriteFile(filepath.Join(f.state, "init-transaction.json"), []byte(`{"schema":1}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code := runTestBinary(t, f.exe, []string{"--json", "uninstall", "--purge"}, f.home, f.env)
	if code != 2 || stderr != "" || !strings.Contains(stdout, `"preflight_failed"`) || !strings.Contains(stdout, `"state_busy"`) {
		t.Fatalf("journal preflight wrong: code=%d out=%q err=%q", code, stdout, stderr)
	}
	if !existsCLI(f.exe) || !existsCLI(filepath.Join(f.state, "trust.json")) || !existsCLI(filepath.Join(f.state, "init-transaction.json")) {
		t.Fatal("journal preflight deleted files")
	}
	if err := os.Remove(filepath.Join(f.state, "init-transaction.json")); err != nil {
		t.Fatal(err)
	}

	// Symlink state root conflict (POSIX; skip if Windows cannot create symlink).
	if runtime.GOOS != "windows" {
		if err := os.Rename(f.state, filepath.Join(f.home, "real-state")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(f.home, "real-state"), f.state); err != nil {
			t.Fatal(err)
		}
		stdout, stderr, code = runTestBinary(t, f.exe, []string{"--json", "uninstall"}, f.home, f.env)
		if code != 2 || stderr != "" || !strings.Contains(stdout, `"unsafe_link"`) {
			t.Fatalf("symlink state preflight wrong: code=%d out=%q err=%q", code, stdout, stderr)
		}
		if !existsCLI(f.exe) {
			t.Fatal("symlink state preflight deleted executable")
		}
	}
}

func TestCLIUninstallConfirmThenReplaceKeepsNewBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("pty helper not available on Windows")
	}
	f := newCLIUninstallFixture(t)
	cmd, err := ptyCommand(f.exe, []string{"uninstall"})
	if err != nil {
		t.Skipf("pty helper unavailable: %v", err)
	}
	cmd.Env = f.env
	cmd.Dir = f.home
	pipe, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	var out syncBuffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(out.String(), "[y/N]") {
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			t.Fatalf("prompt not reached: %q", out.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	newData := []byte("#!/bin/sh\n# replaced-by-update\n")
	tmp := filepath.Join(f.install, "replacement.tmp")
	if err := os.WriteFile(tmp, newData, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, f.exe); err != nil {
		t.Fatal(err)
	}
	if _, err := pipe.Write([]byte("y\n")); err != nil {
		t.Fatal(err)
	}
	_ = pipe.Close()
	waitErr := cmd.Wait()
	code := 0
	if waitErr != nil {
		if ee, ok := waitErr.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatal(waitErr)
		}
	}
	if code != 2 || !strings.Contains(out.String(), "conflict") {
		t.Fatalf("expected conflict exit2: code=%d out=%q", code, out.String())
	}
	got, err := os.ReadFile(f.exe)
	if err != nil || !bytes.Equal(got, newData) {
		t.Fatalf("new binary not preserved: err=%v got=%q", err, got)
	}
	for _, name := range []string{".xmochi-old-sentinel", ".xmochi-update-sentinel", ".xmochi-install-sentinel"} {
		if !existsCLI(filepath.Join(f.install, name)) {
			t.Fatalf("sentinel deleted: %s", name)
		}
	}
}

func TestCLIUninstallPurgeLockBusyZeroDeleteAndRetry(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("pty helper not available on Windows")
	}
	f := newCLIUninstallFixture(t)
	f.addRichState(t)
	realState, err := filepath.EvalSymlinks(f.state)
	if err != nil {
		t.Fatal(err)
	}
	lockName := "state-" + core.DigestBytes([]byte(realState))[:24]
	env := &adapter.Env{Cwd: f.home, StateDir: f.state, CacheDir: f.cache}
	unlock, err := env.AcquireLock(lockName)
	if err != nil {
		t.Fatal(err)
	}
	out, _, code := runPty(t, f.exe, []string{"uninstall", "--purge"}, f.env, f.home, "y\n")
	if code != 2 || !strings.Contains(out, "lock_busy") {
		unlock()
		t.Fatalf("lock busy expected exit2 lock_busy: code=%d out=%q", code, out)
	}
	if !existsCLI(f.exe) || !existsCLI(filepath.Join(f.state, "trust.json")) || !existsCLI(filepath.Join(f.cache, "update-check.json")) {
		unlock()
		t.Fatal("lock busy deleted files")
	}
	unlock()
	out, _, code = runPty(t, f.exe, []string{"uninstall", "--purge"}, f.env, f.home, "y\n")
	if code != 0 || !strings.Contains(out, "purged") {
		t.Fatalf("retry after lock release failed: code=%d out=%q", code, out)
	}
	if existsCLI(f.exe) || existsCLI(filepath.Join(f.state, "trust.json")) {
		t.Fatal("retry did not complete purge")
	}
}

func TestCLIUninstallDarwinPartialFailureAndRetry(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("chflags permission failure fixture is macOS-specific")
	}
	if _, err := exec.LookPath("chflags"); err != nil {
		t.Skip("chflags unavailable")
	}
	f := newCLIUninstallFixture(t)
	f.addRichState(t)
	registry := filepath.Join(f.state, "registry")
	if err := exec.Command("chflags", "uchg", registry).Run(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = exec.Command("chflags", "nouchg", registry).Run() })
	out, _, code := runPty(t, f.exe, []string{"uninstall", "--purge"}, f.env, f.home, "y\n")
	if code != 2 || !strings.Contains(out, "partial_failed") {
		t.Fatalf("expected partial_failed exit2: code=%d out=%q", code, out)
	}
	if existsCLI(filepath.Join(f.state, "trust.json")) {
		t.Fatal("trust.json should have been deleted before registry failure")
	}
	if !existsCLI(registry) {
		t.Fatal("immutable registry should remain")
	}
	if !existsCLI(f.exe) {
		t.Fatal("current executable must be retained on prior failure")
	}
	if err := exec.Command("chflags", "nouchg", registry).Run(); err != nil {
		t.Fatal(err)
	}
	out, _, code = runPty(t, f.exe, []string{"uninstall", "--purge"}, f.env, f.home, "y\n")
	if code != 0 || !strings.Contains(out, "purged") {
		t.Fatalf("retry after permission repair failed: code=%d out=%q", code, out)
	}
	if existsCLI(registry) || existsCLI(f.exe) {
		t.Fatal("retry did not complete remaining purge")
	}
}

func TestCLIUninstallCredentialMetadataOnlyNonTTYJSONDoesNotRead(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX mode-0000 no-read proof")
	}
	f := newCLIUninstallFixture(t)
	keep := f.addRichState(t)
	cred := filepath.Join(f.state, "sonar", "credentials", "demo", "svc", "key.json")
	if err := os.Chmod(cred, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(cred, 0o600) })
	stdout, stderr, code := runTestBinary(t, f.exe, []string{"--json", "uninstall", "--purge"}, f.home, f.env)
	if code != 2 || stderr != "" || !strings.Contains(stdout, `"result":"confirmation_required"`) {
		t.Fatalf("non-TTY JSON refusal must not read credential content: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if strings.Contains(stdout, "SECRET_TOKEN_552_CLI") || strings.Contains(stdout, "preflight_failed") {
		t.Fatalf("credential metadata-only refusal leaked/read content: %q", stdout)
	}
	if !existsCLI(f.exe) || !existsCLI(cred) {
		t.Fatal("non-TTY refusal modified files")
	}
	for _, p := range keep {
		if !existsCLI(p) {
			t.Fatalf("non-TTY refusal deleted protected path %s", p)
		}
	}
}
