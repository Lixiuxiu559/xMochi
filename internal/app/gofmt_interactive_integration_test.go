package app_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/adapter"
	"github.com/Lixiuxiu559/xMochi/internal/app"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func requireGofmt(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("gofmt"); err != nil {
		t.Skip("gofmt is required for Go format adapter tests")
	}
}

func newGoFormatTestApp(t *testing.T) (string, *app.App, *adapter.Env) {
	t.Helper()
	base := canon(t, t.TempDir())
	root := filepath.Join(base, "proj")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(base, "state")
	cache := filepath.Join(base, "cache")
	env := &adapter.Env{Cwd: canon(t, root), StateDir: state, CacheDir: cache, Clock: time.Now}
	t.Cleanup(func() {
		for _, dir := range []string{state, cache} {
			_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
				if err != nil {
					return nil
				}
				if info.IsDir() {
					_ = os.Chmod(p, 0o700)
				} else {
					_ = os.Chmod(p, 0o600)
				}
				return nil
			})
		}
	})
	return root, app.New(env), env
}

func TestInteractiveGoFormatFlowAndReuse(t *testing.T) {
	requireGofmt(t)
	root, a, env := newGoFormatTestApp(t)
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/demo\n\ngo 1.24\n", 0o644)
	writeFile(t, filepath.Join(root, "main.go"), "package main\n\nfunc main() {}\n", 0o644)
	writeFile(t, filepath.Join(root, "pkg", "f.go"), "package pkg\n\nfunc F() {}\n", 0o644)
	writeFile(t, filepath.Join(root, "README.md"), "# demo\n", 0o644)
	writeFile(t, filepath.Join(root, "notes.txt"), "not go\n", 0o644)

	var out bytes.Buffer
	code := a.RunInitInteractive(app.InitRequest{}, strings.NewReader("y\n"), &out)
	if code != 0 {
		t.Fatalf("interactive init failed code=%d out=%s", code, out.String())
	}
	display := filepath.ToSlash(out.String())
	for _, want := range []string{"gofmt -l", `["gofmt","-l"]`, "gofmt@1", "root-gofmt", ".xmochi/project.json", "trust.json", "registry", "Go 格式检查", "不会自动安装", "不代表测试通过或覆盖率"} {
		if !strings.Contains(display, want) {
			t.Fatalf("init display missing %q:\n%s", want, out.String())
		}
	}
	cfgRaw, err := os.ReadFile(filepath.Join(root, ".xmochi", "project.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, xe := adapter.ParseConfig(cfgRaw)
	if xe != nil {
		t.Fatalf("written config invalid: %v", xe)
	}
	if len(cfg.Checks) != 1 {
		t.Fatalf("expected one generated gofmt check, got %+v", cfg.Checks)
	}
	chk := cfg.Checks[0]
	if chk.ID != "root-gofmt" || chk.Analysis != "Go" || chk.Rule != "gofmt" || chk.Report == nil || *chk.Report != core.GoFormatReport ||
		!chk.Required || chk.Tests || len(chk.Metrics) != 0 || !core.IsGofmtArgv(chk.Argv) {
		t.Fatalf("unexpected generated gofmt check: %+v", chk)
	}
	trustRaw, err := os.ReadFile(filepath.Join(env.StateDir, "trust.json"))
	if err != nil {
		t.Fatal(err)
	}
	trust, xe := adapter.ParseTrust(trustRaw)
	if xe != nil {
		t.Fatalf("trust invalid: %v", xe)
	}
	tp := trust.Projects[cfg.Project]
	tc := tp.Checks["root-gofmt"]
	if tc.Adapter != core.GoFormatAdapter || tc.Tool != core.GoFormatTool || tc.RuleDigest != core.GoFormatRuleDigest() ||
		!core.EqualStrings(tc.Scope, chk.Scope) || tp.Producer == "" || tp.Profile == "" {
		t.Fatalf("unexpected trust: %+v", tp)
	}
	regRaw, err := os.ReadFile(filepath.Join(env.StateDir, "registry", cfg.Project, tp.Producer+".json"))
	if err != nil {
		t.Fatal(err)
	}
	reg, xe := adapter.ParseRegistration(regRaw)
	if xe != nil || !reg.Enabled || reg.Profile != tp.Profile || !containsStr(reg.Checks, "root-gofmt") || reg.Generation <= 0 {
		t.Fatalf("unexpected registry %v: %+v", xe, reg)
	}
	if runtime.GOOS != "windows" {
		for _, p := range []string{env.StateDir, filepath.Join(env.StateDir, "registry"), filepath.Join(env.StateDir, "registry", cfg.Project)} {
			fi, err := os.Stat(p)
			if err != nil || fi.Mode().Perm() != 0o700 {
				t.Fatalf("state directory %s mode=%v err=%v", p, fi.Mode().Perm(), err)
			}
		}
		for _, p := range []string{filepath.Join(env.StateDir, "trust.json"), filepath.Join(env.StateDir, "registry", cfg.Project, tp.Producer+".json")} {
			fi, err := os.Stat(p)
			if err != nil || fi.Mode().Perm() != 0o600 {
				t.Fatalf("state file %s mode=%v err=%v", p, fi.Mode().Perm(), err)
			}
		}
	}

	first := a.RunCheck(app.CheckRequest{Mode: "full"})
	if first.Exit != 0 || first.Status != "pass" || len(first.Items) != 1 {
		t.Fatalf("first check failed: %+v", first)
	}
	it := first.Items[0]
	if it.State != "clean" || it.Source != "executed" || it.ChildExit == nil || *it.ChildExit != 0 ||
		strings.Join(it.Expected, ",") != "main.go,pkg/f.go" || strings.Join(it.Covered, ",") != "main.go,pkg/f.go" ||
		it.Tests != nil || len(it.Metrics) != 0 {
		t.Fatalf("first item wrong: %+v", it)
	}
	reuse := a.RunCheck(app.CheckRequest{Mode: "full"})
	if reuse.Exit != 0 || reuse.Status != "pass" || reuse.Items[0].Source != "reused" || reuse.Items[0].Receipt == nil || *reuse.Items[0].Receipt == "" {
		t.Fatalf("same input should reuse receipt: %+v", reuse.Items[0])
	}

	writeFile(t, filepath.Join(root, "main.go"), "package main\nfunc main(){}\n", 0o644)
	viol := a.RunCheck(app.CheckRequest{Mode: "full"})
	if viol.Exit != 1 || viol.Status != "violation" || !containsStr(viol.Reasons, "new_error") {
		t.Fatalf("unformatted file should exit violation: %+v", viol)
	}
	vi := viol.Items[0]
	if vi.State != "findings" || vi.Source != "executed" || len(vi.Issues) != 1 || vi.Issues[0].Path != "main.go" ||
		!strings.Contains(vi.Issues[0].Fix, "gofmt -w") || !strings.Contains(vi.Issues[0].Fix, "main.go") {
		t.Fatalf("violation item wrong: %+v", vi)
	}
	if strings.Join(vi.Covered, ",") != "main.go,pkg/f.go" || vi.Tests != nil || len(vi.Metrics) != 0 {
		t.Fatalf("violation coverage/tests wrong: %+v", vi)
	}

	// Fix with different formatted content so a fresh execution is required.
	writeFile(t, filepath.Join(root, "main.go"), "package main\n\n// fixed\nfunc main() {}\n", 0o644)
	fixed := a.RunCheck(app.CheckRequest{Mode: "full"})
	if fixed.Exit != 0 || fixed.Status != "pass" || fixed.Items[0].Source != "executed" || fixed.Items[0].State != "clean" {
		t.Fatalf("fixed recheck should execute and pass: %+v", fixed)
	}
	fixedReuse := a.RunCheck(app.CheckRequest{Mode: "full"})
	if fixedReuse.Exit != 0 || fixedReuse.Items[0].Source != "reused" {
		t.Fatalf("fixed input should reuse: %+v", fixedReuse.Items[0])
	}
}

func TestInteractiveGoFormatRejectEOFAndIdempotency(t *testing.T) {
	requireGofmt(t)
	root, a, env := newGoFormatTestApp(t)
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/inv\n\ngo 1.24\n", 0o644)
	writeFile(t, filepath.Join(root, "main.go"), "package main\n\nfunc main() {}\n", 0o644)
	for _, answer := range []string{"n\n", "", "maybe\n"} {
		var out bytes.Buffer
		code := a.RunInitInteractive(app.InitRequest{}, strings.NewReader(answer), &out)
		if code != 2 || !strings.Contains(out.String(), "未确认") {
			t.Fatalf("answer %q should decline: code=%d out=%s", answer, code, out.String())
		}
		if _, err := os.Stat(filepath.Join(root, ".xmochi")); !os.IsNotExist(err) {
			t.Fatalf("answer %q wrote project config", answer)
		}
		if _, err := os.Stat(filepath.Join(env.StateDir, "trust.json")); !os.IsNotExist(err) {
			t.Fatalf("answer %q wrote trust", answer)
		}
		if _, err := os.Stat(filepath.Join(env.StateDir, "registry")); !os.IsNotExist(err) {
			t.Fatalf("answer %q wrote registry", answer)
		}
	}
	var out bytes.Buffer
	if code := a.RunInitInteractive(app.InitRequest{}, strings.NewReader("yes\n"), &out); code != 0 {
		t.Fatalf("confirm failed code=%d out=%s", code, out.String())
	}
	paths := []string{
		filepath.Join(root, ".xmochi", "project.json"),
		filepath.Join(env.StateDir, "trust.json"),
		filepath.Join(env.StateDir, "registry", "proj", "local-runner.json"),
	}
	before := map[string]string{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		before[p] = string(b)
	}
	out.Reset()
	if code := a.RunInitInteractive(app.InitRequest{}, strings.NewReader("y\n"), &out); code != 0 {
		t.Fatalf("idempotent confirm failed code=%d out=%s", code, out.String())
	}
	if !strings.Contains(out.String(), "未改写文件") {
		t.Fatalf("idempotent output wrong: %s", out.String())
	}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil || string(b) != before[p] {
			t.Fatalf("idempotent run changed %s", p)
		}
	}
}

func TestInteractiveMissingGofmtNoWrites(t *testing.T) {
	root, a, env := newGoFormatTestApp(t)
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/nt\n\ngo 1.24\n", 0o644)
	writeFile(t, filepath.Join(root, "main.go"), "package main\n\nfunc main() {}\n", 0o644)
	emptyBin := t.TempDir()
	t.Setenv("PATH", emptyBin)
	var out bytes.Buffer
	code := a.RunInitInteractive(app.InitRequest{}, strings.NewReader("y\n"), &out)
	if code != 2 || !strings.Contains(out.String(), "missing_tool") || !strings.Contains(out.String(), "gofmt") || !strings.Contains(out.String(), "不会自动安装") {
		t.Fatalf("missing gofmt output wrong code=%d out=%s", code, out.String())
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi")); !os.IsNotExist(err) {
		t.Fatal("missing gofmt must not write config")
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "trust.json")); !os.IsNotExist(err) {
		t.Fatal("missing gofmt must not write trust")
	}
}

func TestInteractiveAuthorizesExistingJSONCheck(t *testing.T) {
	h := newHarness(t)
	cfgBefore := mustReadFile(t, h.cfgPath)
	trustPath := filepath.Join(h.state, "trust.json")
	regPath := filepath.Join(h.state, "registry", "demo", "local-runner.json")
	if err := os.Remove(trustPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(h.state, "registry", "demo", "approved-local-runner.json")); err != nil {
		t.Fatal(err)
	}
	logBefore := h.logLines()
	var out bytes.Buffer
	code := app.New(h.env).RunInitInteractive(app.InitRequest{}, strings.NewReader("n\n"), &out)
	if code != 2 || h.logLines() != logBefore {
		t.Fatalf("existing json check decline must not write or run tool: code=%d log=%d out=%s", code, h.logLines(), out.String())
	}
	if _, err := os.Stat(trustPath); !os.IsNotExist(err) {
		t.Fatal("decline wrote trust")
	}
	out.Reset()
	code = app.New(h.env).RunInitInteractive(app.InitRequest{}, strings.NewReader("y\n"), &out)
	if code != 0 {
		t.Fatalf("existing json check authorization failed: code=%d out=%s", code, out.String())
	}
	if !bytes.Equal(cfgBefore, mustReadFile(t, h.cfgPath)) {
		t.Fatal("existing json config bytes must be preserved")
	}
	if h.logLines() != logBefore+1 {
		t.Fatalf("after consent, isolated probe should verify existing json-v1 command once: log=%d", h.logLines())
	}
	trustRaw := mustReadFile(t, trustPath)
	tf, xe := adapter.ParseTrust(trustRaw)
	if xe != nil {
		t.Fatalf("generated trust invalid: %v", xe)
	}
	tc := tf.Projects["demo"].Checks["refund"]
	if tc.Adapter != "json@1" || tc.Tool != "refund-check@1" || tc.RuleDigest == "" {
		t.Fatalf("generated json trust wrong: %+v", tc)
	}
	if _, err := os.Stat(regPath); err != nil {
		t.Fatalf("registry missing: %v", err)
	}
	first := h.check(app.CheckRequest{Mode: "full"})
	if first.Exit != 0 || first.Items[0].Source != "executed" || first.Items[0].State != "clean" {
		t.Fatalf("robust check after authorization failed: %+v", first)
	}
}

func TestInteractiveExistingAuthorizationAndRegistryOnly(t *testing.T) {
	h := newHarness(t)
	logBefore := h.logLines()
	paths := []string{
		h.cfgPath,
		filepath.Join(h.state, "trust.json"),
		filepath.Join(h.state, "registry", "demo", "approved-local-runner.json"),
	}
	before := map[string]string{}
	for _, p := range paths {
		before[p] = string(mustReadFile(t, p))
	}
	var out bytes.Buffer
	code := app.New(h.env).RunInitInteractive(app.InitRequest{}, strings.NewReader("y\n"), &out)
	if code != 0 || !strings.Contains(out.String(), "未改写文件") || h.logLines() != logBefore {
		t.Fatalf("existing authorization idempotency wrong: code=%d log=%d out=%s", code, h.logLines(), out.String())
	}
	for _, p := range paths {
		if string(mustReadFile(t, p)) != before[p] {
			t.Fatalf("idempotent existing auth changed %s", p)
		}
	}
	// Remove only the registry: init should create it without rewriting config/trust or probing.
	if err := os.Remove(paths[2]); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	code = app.New(h.env).RunInitInteractive(app.InitRequest{}, strings.NewReader("y\n"), &out)
	if code != 0 || h.logLines() != logBefore {
		t.Fatalf("registry-only repair wrong: code=%d log=%d out=%s", code, h.logLines(), out.String())
	}
	if string(mustReadFile(t, paths[0])) != before[paths[0]] || string(mustReadFile(t, paths[1])) != before[paths[1]] {
		t.Fatal("registry-only repair rewrote config or trust")
	}
	if _, err := os.Stat(paths[2]); err != nil {
		t.Fatalf("registry was not restored: %v", err)
	}
}

func TestCheckRegistrationPreflightNoExecution(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.srcPath, fixedSource, 0o644)
	regPath := filepath.Join(h.state, "registry", "demo", "approved-local-runner.json")
	regRaw := mustReadFile(t, regPath)
	logBefore := h.logLines()
	if err := os.Remove(regPath); err != nil {
		t.Fatal(err)
	}
	missing := h.check(app.CheckRequest{Mode: "full"})
	if missing.Exit != 2 || missing.Status != "incomplete" || len(missing.Items) != 1 || missing.Items[0].Reason == nil || *missing.Items[0].Reason != "untrusted_receipt" {
		t.Fatalf("missing registry preflight wrong: %+v", missing)
	}
	if !strings.Contains(missing.Items[0].Next, regPath) || !strings.Contains(missing.Items[0].Next, "xmochi init") || strings.Contains(missing.Items[0].Next, "777") {
		t.Fatalf("missing registry next not actionable: %q", missing.Items[0].Next)
	}
	if h.logLines() != logBefore {
		t.Fatalf("missing registry must not execute tool: log before=%d after=%d", logBefore, h.logLines())
	}

	writeFile(t, regPath, "{bad json\n", 0o600)
	invalid := h.check(app.CheckRequest{Mode: "full"})
	if invalid.Exit != 2 || invalid.Items[0].Reason == nil || *invalid.Items[0].Reason != "invalid_json" || !strings.Contains(invalid.Items[0].Next, regPath) {
		t.Fatalf("invalid registry preflight wrong: %+v", invalid.Items)
	}
	if h.logLines() != logBefore {
		t.Fatal("invalid registry must not execute tool")
	}

	var reg map[string]any
	if err := json.Unmarshal(regRaw, &reg); err != nil {
		t.Fatal(err)
	}
	reg["enabled"] = false
	writeJSONMap(t, regPath, reg, 0o600)
	disabled := h.check(app.CheckRequest{Mode: "full"})
	if disabled.Exit != 2 || disabled.Items[0].Reason == nil || *disabled.Items[0].Reason != "stale_report" || !strings.Contains(disabled.Items[0].Next, regPath) || !strings.Contains(disabled.Items[0].Next, "禁用") {
		t.Fatalf("disabled registry preflight wrong: %+v", disabled.Items)
	}
	if h.logLines() != logBefore {
		t.Fatal("disabled registry must not execute tool")
	}

	reg["enabled"] = true
	reg["checks"] = []any{"other"}
	writeJSONMap(t, regPath, reg, 0o600)
	missingCheck := h.check(app.CheckRequest{Mode: "full"})
	if missingCheck.Exit != 2 || missingCheck.Items[0].Reason == nil || *missingCheck.Items[0].Reason != "stale_report" || !strings.Contains(missingCheck.Items[0].Next, "checks") {
		t.Fatalf("registry checks preflight wrong: %+v", missingCheck.Items)
	}
	if h.logLines() != logBefore {
		t.Fatal("registry missing check must not execute tool")
	}

	writeFile(t, regPath, string(regRaw), 0o600)
	ok := h.check(app.CheckRequest{Mode: "full"})
	if ok.Exit != 0 || ok.Items[0].Source != "executed" || h.logLines() != logBefore+1 {
		t.Fatalf("restored registry check failed: %+v log=%d", ok.Items[0], h.logLines())
	}
}

func TestCheckGofmtAndJSONCoexistPreservesExisting(t *testing.T) {
	requireGofmt(t)
	h := newHarness(t)
	writeFile(t, h.srcPath, fixedSource, 0o644)
	writeFile(t, filepath.Join(h.root, "tools", "fmt.go"), "package fmtcheck\n\nfunc F() {}\n", 0o644)
	rewriteHarnessConfig(t, h, func(m map[string]any) {
		m["checks"] = append(m["checks"].([]any), map[string]any{
			"id": "root-gofmt", "module": "root", "analysis": "Go", "rule": "gofmt", "version": "1",
			"required": true, "scope": []any{"."}, "argv": []any{"gofmt", "-l"},
			"report": core.GoFormatReport, "tests": false, "findingExits": []any{}, "severity": "error", "timeoutSeconds": 30,
		})
	})
	rewriteHarnessTrust(t, h, func(m map[string]any) {
		checks := m["projects"].(map[string]any)["demo"].(map[string]any)["checks"].(map[string]any)
		checks["root-gofmt"] = map[string]any{
			"argv": []any{"gofmt", "-l"}, "tool": core.GoFormatTool, "adapter": core.GoFormatAdapter,
			"ruleDigest": core.GoFormatRuleDigest(), "scope": []any{"."},
		}
	})
	rewriteHarnessReg(t, h, func(m map[string]any) {
		m["checks"] = append(m["checks"].([]any), "root-gofmt")
	})
	cfgBefore := string(mustReadFile(t, h.cfgPath))
	out := h.check(app.CheckRequest{Mode: "full"})
	if out.Exit != 0 || out.Status != "pass" || len(out.Items) != 2 {
		t.Fatalf("coexisting checks failed: %+v", out)
	}
	var refund, fmtItem *core.Item
	for i := range out.Items {
		switch out.Items[i].ID {
		case "refund":
			refund = &out.Items[i]
		case "root-gofmt":
			fmtItem = &out.Items[i]
		}
	}
	if refund == nil || refund.State != "clean" || refund.Source != "executed" || strings.Join(refund.Expected, ",") != "src/Refund.java" {
		t.Fatalf("refund item changed: %+v", refund)
	}
	if fmtItem == nil || fmtItem.State != "clean" || fmtItem.Source != "executed" || strings.Join(fmtItem.Expected, ",") != "tools/fmt.go" ||
		strings.Join(fmtItem.Covered, ",") != "tools/fmt.go" || fmtItem.Tests != nil || len(fmtItem.Metrics) != 0 {
		t.Fatalf("gofmt item wrong: %+v", fmtItem)
	}
	if string(mustReadFile(t, h.cfgPath)) != cfgBefore {
		t.Fatal("check must not modify existing config/scope")
	}
	writeFile(t, filepath.Join(h.root, "tools", "fmt.go"), "package fmtcheck\nfunc F(){}\n", 0o644)
	bad := h.check(app.CheckRequest{Mode: "full"})
	if bad.Exit != 1 || bad.Status != "violation" || len(bad.Items) != 2 {
		t.Fatalf("coexisting violation wrong: %+v", bad)
	}
	var badFmt *core.Item
	for i := range bad.Items {
		if bad.Items[i].ID == "root-gofmt" {
			badFmt = &bad.Items[i]
		}
	}
	if badFmt == nil || badFmt.State != "findings" || len(badFmt.Issues) != 1 || badFmt.Issues[0].Path != "tools/fmt.go" {
		t.Fatalf("coexisting gofmt finding wrong: %+v", badFmt)
	}
}

func buildFakeGofmt(t *testing.T, logPath string) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	_ = logPath
	code := `package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	modeBytes, _ := os.ReadFile(".fake-mode")
	mode := strings.TrimSpace(string(modeBytes))
	switch mode {
	case "garbage":
		fmt.Println("not-a-real-path")
	case "error":
		fmt.Fprintln(os.Stderr, "syntax boom")
		os.Exit(2)
	case "abs":
		wd, _ := os.Getwd()
		fmt.Println(filepath.Join(wd, "main.go"))
	case "unformatted":
		fmt.Println("main.go")
	default:
		fmt.Println("unexpected-mode:" + mode)
	}
}
`
	if err := os.WriteFile(src, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	name := "gofmt"
	if runtime.GOOS == "windows" {
		name = "gofmt.exe"
	}
	bin := filepath.Join(dir, name)
	cmd := exec.Command("go", "build", "-o", bin, src)
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build fake gofmt: %v\n%s", err, out)
	}
	return dir
}

func writeFakeGofmtProject(t *testing.T, mode string) (string, *app.App, string) {
	t.Helper()
	root, a, env := newGoFormatTestApp(t)
	writeFile(t, filepath.Join(root, "main.go"), "package main\n\nfunc main() {}\n", 0o644)
	writeFile(t, filepath.Join(root, ".fake-mode"), mode+"\n", 0o644)
	cfg := map[string]any{
		"schema": 1, "project": "demo", "target": nil,
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
		"checks": []any{map[string]any{
			"id": "root-gofmt", "module": "root", "analysis": "Go", "rule": "gofmt", "version": "1",
			"required": true, "scope": []any{"."}, "argv": []any{"gofmt", "-l"},
			"report": core.GoFormatReport, "tests": false, "findingExits": []any{}, "severity": "error", "timeoutSeconds": 10,
		}},
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	writeFile(t, filepath.Join(root, ".xmochi", "project.json"), string(b)+"\n", 0o644)
	trust := map[string]any{
		"schema": 1,
		"projects": map[string]any{"demo": map[string]any{
			"root": canonicalDir(t, root), "producer": "p", "profile": "prof", "identityVersion": "1",
			"checks": map[string]any{"root-gofmt": map[string]any{
				"argv": []any{"gofmt", "-l"}, "tool": core.GoFormatTool, "adapter": core.GoFormatAdapter,
				"ruleDigest": core.GoFormatRuleDigest(), "scope": []any{"."},
			}},
		}},
	}
	tb, _ := json.MarshalIndent(trust, "", "  ")
	writeFile(t, filepath.Join(env.StateDir, "trust.json"), string(tb)+"\n", 0o600)
	writeFile(t, filepath.Join(env.StateDir, "registry", "demo", "p.json"),
		`{"schema":1,"project":"demo","producer":"p","generation":1,"enabled":true,"checks":["root-gofmt"],"profile":"prof","maxAgeSeconds":3600,"revokedRuns":[]}`+"\n", 0o600)
	return root, a, env.StateDir
}

func TestGofmtCheckToolErrorsInvalidOutputAndAbsoluteOutput(t *testing.T) {
	binDir := buildFakeGofmt(t, "")
	t.Setenv("PATH", binDir)
	root, a, _ := writeFakeGofmtProject(t, "garbage")
	bad := a.RunCheck(app.CheckRequest{Mode: "full"})
	if bad.Exit != 2 || bad.Status != "incomplete" || bad.Items[0].Reason == nil || *bad.Items[0].Reason != "invalid_report" ||
		!strings.Contains(bad.Items[0].Next, "输出无法解析") {
		t.Fatalf("garbage output should be incomplete invalid_report: %+v", bad.Items)
	}

	writeFile(t, filepath.Join(root, ".fake-mode"), "error\n", 0o644)
	errOut := a.RunCheck(app.CheckRequest{Mode: "full"})
	if errOut.Exit != 2 || errOut.Items[0].Reason == nil || *errOut.Items[0].Reason != "unexpected_exit" ||
		!strings.Contains(errOut.Items[0].Next, "退出码 2") || !strings.Contains(errOut.Items[0].Next, "syntax boom") {
		t.Fatalf("nonzero tool should be incomplete with stderr summary: %+v", errOut.Items)
	}

	writeFile(t, filepath.Join(root, ".fake-mode"), "abs\n", 0o644)
	absOut := a.RunCheck(app.CheckRequest{Mode: "full"})
	if absOut.Exit != 1 || absOut.Items[0].State != "findings" || len(absOut.Items[0].Issues) != 1 || absOut.Items[0].Issues[0].Path != "main.go" {
		t.Fatalf("absolute output should map back to snapshot relative path: %+v", absOut.Items)
	}

	writeFile(t, filepath.Join(root, ".fake-mode"), "unformatted\n", 0o644)
	relOut := a.RunCheck(app.CheckRequest{Mode: "full"})
	if relOut.Exit != 1 || len(relOut.Items[0].Issues) != 1 || relOut.Items[0].Issues[0].Path != "main.go" ||
		!strings.Contains(relOut.Items[0].Issues[0].Fix, "gofmt -w -- main.go") {
		t.Fatalf("relative output treatment wrong: %+v", relOut.Items)
	}
}

func TestGofmtCheckEmptyScopeNoToolInvocation(t *testing.T) {
	requireGofmt(t)
	root, a, env := newGoFormatTestApp(t)
	writeFile(t, filepath.Join(root, "README.md"), "no go files\n", 0o644)
	cfg := map[string]any{
		"schema": 1, "project": "demo", "target": nil,
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
		"checks": []any{map[string]any{
			"id": "root-gofmt", "module": "root", "analysis": "Go", "rule": "gofmt", "version": "1",
			"required": true, "scope": []any{"."}, "argv": []any{"gofmt", "-l"},
			"report": core.GoFormatReport, "tests": false, "findingExits": []any{}, "severity": "error", "timeoutSeconds": 10,
		}},
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	writeFile(t, filepath.Join(root, ".xmochi", "project.json"), string(b)+"\n", 0o644)
	trust := map[string]any{
		"schema": 1,
		"projects": map[string]any{"demo": map[string]any{
			"root": canonicalDir(t, root), "producer": "p", "profile": "prof", "identityVersion": "1",
			"checks": map[string]any{"root-gofmt": map[string]any{
				"argv": []any{"gofmt", "-l"}, "tool": core.GoFormatTool, "adapter": core.GoFormatAdapter,
				"ruleDigest": core.GoFormatRuleDigest(), "scope": []any{"."},
			}},
		}},
	}
	tb, _ := json.MarshalIndent(trust, "", "  ")
	writeFile(t, filepath.Join(env.StateDir, "trust.json"), string(tb)+"\n", 0o600)
	writeFile(t, filepath.Join(env.StateDir, "registry", "demo", "p.json"),
		`{"schema":1,"project":"demo","producer":"p","generation":1,"enabled":true,"checks":["root-gofmt"],"profile":"prof","maxAgeSeconds":3600,"revokedRuns":[]}`+"\n", 0o600)
	out := a.RunCheck(app.CheckRequest{Mode: "full"})
	if out.Exit != 2 || out.Status != "incomplete" || out.Items[0].Reason == nil || *out.Items[0].Reason != "no_applicable_objects" ||
		!strings.Contains(out.Items[0].Next, ".go") {
		t.Fatalf("empty Go scope must be incomplete no_applicable_objects: %+v", out.Items)
	}
}

func TestGofmtMissingToolCheck(t *testing.T) {
	root, a, env := newGoFormatTestApp(t)
	writeFile(t, filepath.Join(root, "main.go"), "package main\n\nfunc main() {}\n", 0o644)
	cfg := map[string]any{
		"schema": 1, "project": "demo", "target": nil,
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
		"checks": []any{map[string]any{
			"id": "root-gofmt", "module": "root", "analysis": "Go", "rule": "gofmt", "version": "1",
			"required": true, "scope": []any{"."}, "argv": []any{"gofmt", "-l"},
			"report": core.GoFormatReport, "tests": false, "findingExits": []any{}, "severity": "error", "timeoutSeconds": 10,
		}},
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	writeFile(t, filepath.Join(root, ".xmochi", "project.json"), string(b)+"\n", 0o644)
	trust := map[string]any{
		"schema": 1,
		"projects": map[string]any{"demo": map[string]any{
			"root": canonicalDir(t, root), "producer": "p", "profile": "prof", "identityVersion": "1",
			"checks": map[string]any{"root-gofmt": map[string]any{
				"argv": []any{"gofmt", "-l"}, "tool": core.GoFormatTool, "adapter": core.GoFormatAdapter,
				"ruleDigest": core.GoFormatRuleDigest(), "scope": []any{"."},
			}},
		}},
	}
	tb, _ := json.MarshalIndent(trust, "", "  ")
	writeFile(t, filepath.Join(env.StateDir, "trust.json"), string(tb)+"\n", 0o600)
	writeFile(t, filepath.Join(env.StateDir, "registry", "demo", "p.json"),
		`{"schema":1,"project":"demo","producer":"p","generation":1,"enabled":true,"checks":["root-gofmt"],"profile":"prof","maxAgeSeconds":3600,"revokedRuns":[]}`+"\n", 0o600)
	t.Setenv("PATH", t.TempDir())
	out := a.RunCheck(app.CheckRequest{Mode: "full"})
	if out.Exit != 2 || out.Status != "incomplete" || out.Items[0].Reason == nil || *out.Items[0].Reason != "missing_tool" ||
		!strings.Contains(out.Items[0].Next, "gofmt") || !strings.Contains(out.Items[0].Next, "不会自动安装") {
		t.Fatalf("missing gofmt check wrong: %+v", out.Items)
	}
}

func TestOldInitPreviewApplyContractAndActionableHints(t *testing.T) {
	root, a, env := newGoFormatTestApp(t)
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/old\n\ngo 1.24\n", 0o644)
	writeFile(t, filepath.Join(root, "main.go"), "package main\n\nfunc main() {}\n", 0o644)
	const baselineLegacyDigest = "ebaa26d88e9f9906d969dfc41dd9785d887ef035c053b255a7410408646a08fc"
	preview := a.RunInit(app.InitRequest{ProjectSet: true, ProjectID: "demo"})
	if preview.Exit != 0 || preview.PlanDigest == nil || *preview.PlanDigest != baselineLegacyDigest || preview.Applied || len(preview.Gaps) != 1 || preview.Gaps[0].Action != "missing_entry" {
		t.Fatalf("non-interactive preview must stay v0.3.0 root-tests plan: %+v", preview)
	}
	foundLegacyCheck := false
	for _, c := range preview.Changes {
		if c.ID == "root-tests" && c.Action == "add" {
			foundLegacyCheck = true
		}
		if c.ID == "root-gofmt" {
			t.Fatalf("legacy non-interactive preview must not generate root-gofmt: %+v", preview.Changes)
		}
	}
	if !foundLegacyCheck {
		t.Fatalf("legacy preview missing root-tests template change: %+v", preview.Changes)
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi")); !os.IsNotExist(err) {
		t.Fatal("preview must not write config")
	}
	applied := a.RunInit(app.InitRequest{ApplyDigest: *preview.PlanDigest, ProjectSet: true, ProjectID: "demo"})
	if applied.Exit != 2 || !applied.Applied || applied.Status != "incomplete" || len(applied.Reasons) == 0 || applied.Reasons[0] != "missing_entry" {
		t.Fatalf("legacy apply must keep v0.3.0 missing_entry/exit2 behavior: %+v", applied)
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "trust.json")); !os.IsNotExist(err) {
		t.Fatal("--apply must not write trust")
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "registry")); !os.IsNotExist(err) {
		t.Fatal("--apply must not write registry")
	}
	cfgRaw, err := os.ReadFile(filepath.Join(root, ".xmochi", "project.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, xe := adapter.ParseConfig(cfgRaw)
	if xe != nil || len(cfg.Checks) != 1 || cfg.Checks[0].ID != "root-tests" || cfg.Checks[0].Argv != nil || cfg.Checks[0].Report != nil || !cfg.Checks[0].Tests {
		t.Fatalf("legacy Go config must remain root-tests placeholder: %v %+v", xe, cfg)
	}
	out := a.RunCheck(app.CheckRequest{Mode: "full"})
	if out.Exit != 2 || out.Items[0].Reason == nil || *out.Items[0].Reason != "missing_entry" {
		t.Fatalf("check after legacy apply should report missing_entry: %+v", out.Items)
	}
	switch next := out.Items[0].Next; {
	case !strings.Contains(next, "argv/report") || !strings.Contains(next, "xmochi init"):
		t.Fatalf("missing_entry next not actionable: %q", next)
	}

	// Old Java template missing_entry next must be actionable too.
	javaRoot := filepath.Join(canon(t, t.TempDir()), "java")
	writeFile(t, filepath.Join(javaRoot, "pom.xml"), `<project></project>`, 0o644)
	writeFile(t, filepath.Join(javaRoot, "src", "main", "java", "A.java"), "class A {}", 0o644)
	javaBase := canon(t, t.TempDir())
	ja := app.New(&adapter.Env{Cwd: javaRoot, StateDir: filepath.Join(javaBase, "state"), CacheDir: filepath.Join(javaBase, "cache"), Clock: time.Now})
	jp := ja.RunInit(app.InitRequest{ProjectSet: true, ProjectID: "java"})
	if jp.PlanDigest == nil {
		t.Fatalf("java preview failed: %+v", jp)
	}
	jaOut := ja.RunInit(app.InitRequest{ApplyDigest: *jp.PlanDigest, ProjectSet: true, ProjectID: "java"})
	if jaOut.Exit != 2 {
		t.Fatalf("java template should remain incomplete: %+v", jaOut)
	}
	jc := ja.RunCheck(app.CheckRequest{Mode: "full"})
	if jc.Exit != 2 || jc.Items[0].Reason == nil || *jc.Items[0].Reason != "missing_entry" ||
		!strings.Contains(jc.Items[0].Next, "argv/report") || !strings.Contains(jc.Items[0].Next, "xmochi init") {
		t.Fatalf("missing_entry next not actionable: %+v", jc.Items)
	}
}

func canonicalDir(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func containsStr(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}

func TestGofmtSpecialPathsIntegration(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("quotes/newline filenames are not portable on Windows")
	}
	requireGofmt(t)
	root, a, _ := newGoFormatTestApp(t)
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/special\n\ngo 1.24\n", 0o644)
	writeFile(t, filepath.Join(root, "sub dir", "bad space.go"), "package p\nfunc f(){}\n", 0o644)
	writeFile(t, filepath.Join(root, "a'b.go"), "package p\nfunc q(){}\n", 0o644)
	writeFile(t, filepath.Join(root, "-dash.go"), "package p\nfunc d(){}\n", 0o644)
	newlineRel := "line\nbreak.go"
	writeFile(t, filepath.Join(root, filepath.FromSlash(newlineRel)), "package p\nfunc n(){}\n", 0o644)
	var out bytes.Buffer
	if code := a.RunInitInteractive(app.InitRequest{}, strings.NewReader("y\n"), &out); code != 0 {
		t.Fatalf("init special project failed: %d %s", code, out.String())
	}
	res := a.RunCheck(app.CheckRequest{Mode: "full"})
	if res.Exit != 1 || res.Status != "violation" || len(res.Items) != 1 {
		t.Fatalf("special paths violation expected: %+v", res)
	}
	it := res.Items[0]
	if len(it.Covered) != 4 || len(it.Issues) != 4 {
		t.Fatalf("special paths coverage/issues wrong: %+v", it)
	}
	got := map[string]string{}
	for _, iss := range it.Issues {
		got[iss.Path] = iss.Fix
	}
	if !strings.Contains(got["-dash.go"], "gofmt -w -- -dash.go") ||
		!strings.Contains(got["a'b.go"], "'a'\\''b.go'") ||
		!strings.Contains(got["sub dir/bad space.go"], "'sub dir/bad space.go'") ||
		!strings.Contains(got[newlineRel], `"line\nbreak.go"`) {
		t.Fatalf("special path fix hints wrong: %#v", got)
	}
}

func TestGofmtManyFilesChunkedIntegration(t *testing.T) {
	requireGofmt(t)
	root, a, _ := newGoFormatTestApp(t)
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/many\n\ngo 1.24\n", 0o644)
	for i := 0; i < 70; i++ {
		name := filepath.Join(root, "pkg", "f"+strconvItoa3(i)+".go")
		writeFile(t, name, "package pkg\nfunc F"+strconvItoa3(i)+"(){}\n", 0o644)
	}
	var out bytes.Buffer
	if code := a.RunInitInteractive(app.InitRequest{}, strings.NewReader("y\n"), &out); code != 0 {
		t.Fatalf("many files init failed: %d %s", code, out.String())
	}
	res := a.RunCheck(app.CheckRequest{Mode: "full"})
	if res.Exit != 1 || len(res.Items) != 1 {
		t.Fatalf("many files check wrong exit=%d items=%d", res.Exit, len(res.Items))
	}
	it := res.Items[0]
	if len(it.Covered) != 70 || len(it.Issues) != 70 {
		t.Fatalf("many files coverage/issues wrong covered=%d issues=%d", len(it.Covered), len(it.Issues))
	}
}

func strconvItoa3(i int) string {
	s := "000" + string(rune('0'+i/100)) + string(rune('0'+(i/10)%10)) + string(rune('0'+i%10))
	return s[len(s)-3:]
}

func TestInteractiveDisabledRegistryPreservedNoReenable(t *testing.T) {
	h := newHarness(t)
	regPath := filepath.Join(h.state, "registry", "demo", "approved-local-runner.json")
	rewriteHarnessReg(t, h, func(m map[string]any) { m["enabled"] = false })
	before, _ := os.ReadFile(regPath)
	logBefore := h.logLines()
	var out bytes.Buffer
	code := app.New(h.env).RunInitInteractive(app.InitRequest{}, strings.NewReader("y\n"), &out)
	if code != 2 || !strings.Contains(out.String(), "registration_disabled") {
		t.Fatalf("disabled registry must refuse automatic reenable: code=%d out=%s", code, out.String())
	}
	if h.logLines() != logBefore {
		t.Fatal("disabled registry refusal must not execute probe/check")
	}
	after, _ := os.ReadFile(regPath)
	if string(after) != string(before) {
		t.Fatalf("disabled registry bytes changed: before=%s after=%s", before, after)
	}
}
