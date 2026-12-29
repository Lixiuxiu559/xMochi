package app_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/adapter"
	"github.com/Lixiuxiu559/xMochi/internal/app"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func testExeName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

func refundCheckRel() string {
	return "tools/" + testExeName("refund-check")
}

func normalizeExecManifest(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		if filepath.IsAbs(k) {
			k = filepath.ToSlash(k)
		}
		out[k] = v
	}
	return out
}

const toolSource = `package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

type finding struct {
	Path string ` + "`json:\"path\"`" + `
	Line int ` + "`json:\"line\"`" + `
	Column int ` + "`json:\"column\"`" + `
	Severity string ` + "`json:\"severity\"`" + `
	Object string ` + "`json:\"object\"`" + `
	Anchor string ` + "`json:\"anchor\"`" + `
	Context string ` + "`json:\"context\"`" + `
	ControlPath any ` + "`json:\"controlPath,omitempty\"`" + `
	SyntaxEvidence bool ` + "`json:\"syntaxEvidence\"`" + `
	Basis string ` + "`json:\"basis\"`" + `
	Fix string ` + "`json:\"fix\"`" + `
}

type report struct {
	Schema int ` + "`json:\"schema\"`" + `
	Complete bool ` + "`json:\"complete\"`" + `
	Analysis string ` + "`json:\"analysis\"`" + `
	Rule string ` + "`json:\"rule\"`" + `
	Version string ` + "`json:\"version\"`" + `
	Tool string ` + "`json:\"tool\"`" + `
	Environment []string ` + "`json:\"environment\"`" + `
	Covered []string ` + "`json:\"covered\"`" + `
	Total int ` + "`json:\"total\"`" + `
	Findings []finding ` + "`json:\"findings\"`" + `
	Metrics []any ` + "`json:\"metrics\"`" + `
}

func main() {
	_ = flag.Bool("json", false, "json report")
	logPath := flag.String("log", "", "append execution log")
	hang := flag.Bool("hang", false, "hang")
	duplicate := flag.Bool("duplicate", false, "duplicate key report")
	sleepMs := flag.Int("sleepms", 0, "sleep before scanning")
	artifact := flag.Bool("artifact", false, "write detail artifact")
	branch := flag.String("branch", "", "branch context then/else")
	control := flag.String("control", "", "control mode file")
	barrierDir := flag.String("barrier", "", "deterministic barrier directory")
	barrierSkip := flag.Int("barrier-skip", 0, "skip waiting on first N invocations")
	scanDir := flag.String("scan-dir", "src", "generic scan directory")
	ext := flag.String("ext", ".java", "generic scan extension")
	marker := flag.String("marker", "", "generic line marker")
	flag.Parse()
	if *logPath != "" {
		f, err := os.OpenFile(*logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err == nil {
			fmt.Fprintf(f, "exec %d\n", time.Now().UnixNano())
			f.Close()
		}
	}
	if *barrierDir != "" {
		_ = os.MkdirAll(*barrierDir, 0700)
		entries, _ := os.ReadDir(*barrierDir)
		prior := 0
		for _, ent := range entries {
			if strings.HasPrefix(ent.Name(), "started-") {
				prior++
			}
		}
		started := filepath.Join(*barrierDir, fmt.Sprintf("started-%d", os.Getpid()))
		_ = os.WriteFile(started, []byte("1\n"), 0600)
		if prior >= *barrierSkip {
			release := filepath.Join(*barrierDir, fmt.Sprintf("release-%d", os.Getpid()))
			deadline := time.Now().Add(15 * time.Second)
			for {
				if _, err := os.Stat(release); err == nil {
					break
				}
				if time.Now().After(deadline) {
					os.Exit(124)
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
	}
	if *control != "" {
		if b, err := os.ReadFile(*control); err == nil {
			switch strings.TrimSpace(string(b)) {
			case "duplicate":
				*duplicate = true
			case "pause":
				time.Sleep(700 * time.Millisecond)
			case "hang":
				*hang = true
			}
		}
	}
	if *hang {
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	if *sleepMs > 0 {
		time.Sleep(time.Duration(*sleepMs) * time.Millisecond)
	}
	if *duplicate {
		fmt.Print(` + "`" + `{"schema":1,"complete":false,"complete":true,"analysis":"Java","rule":"paid-only","version":"1","tool":"refund-check@1","environment":[],"covered":[],"total":0,"findings":[],"metrics":[]}` + "`" + `)
		os.Exit(0)
	}
	if *artifact {
		_ = os.WriteFile("detail.json", []byte("artifact-original\n"), 0644)
	}
	if *marker != "" {
		var files []string
		_ = filepath.Walk(*scanDir, func(p string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() && strings.HasSuffix(p, *ext) {
				files = append(files, filepath.ToSlash(p))
			}
			return nil
		})
		sort.Strings(files)
		findings := []finding{}
		for _, f := range files {
			data, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			lines := strings.Split(string(data), "\n")
			for i, line := range lines {
				if strings.Contains(line, *marker) {
					findings = append(findings, finding{Path: f, Line: i + 1, Column: strings.Index(line, *marker) + 1,
						Severity: "error", Object: "Marker", Anchor: *marker,
						Context: "unconditional", SyntaxEvidence: true,
						Basis: "marker present", Fix: "remove marker"})
				}
			}
		}
		gover := "Go " + strings.TrimPrefix(runtime.Version(), "go")
		rep := report{Schema: 1, Complete: true, Analysis: "Java", Rule: "paid-only", Version: "1",
			Tool: "refund-check@1", Environment: []string{gover}, Covered: files,
			Total: len(findings), Findings: findings, Metrics: []any{}}
		b, _ := json.Marshal(rep)
		fmt.Println(string(b))
		if len(findings) > 0 {
			os.Exit(1)
		}
		return
	}
	var files []string
	_ = filepath.Walk("src", func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.HasSuffix(p, ".java") {
			files = append(files, filepath.ToSlash(p))
		}
		return nil
	})
	sort.Strings(files)
	findings := []finding{}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil { continue }
		lines := strings.Split(string(data), "\n")
		for i, line := range lines {
			if strings.Contains(line, "refund(order);") {
				guarded := false
				for j := i - 1; j >= 0 && j >= i-3; j-- {
					if strings.Contains(lines[j], "order.paid") { guarded = true; break }
				}
				if !guarded {
					fnd := finding{Path: f, Line: i + 1, Column: strings.Index(line, "refund") + 1,
						Severity: "error", Object: "Refund.apply(Order)", Anchor: "refund(order)",
						Context: "unconditional", SyntaxEvidence: true,
						Basis: "未校验支付状态", Fix: "拒绝未支付订单的退款请求，复跑原用例"}
					if *branch != "" {
						fnd.ControlPath = []any{[]any{"conditional", "x > 0", *branch}}
						fnd.Context = ""
					}
					findings = append(findings, fnd)
				}
			}
		}
	}
	gover := "Go " + strings.TrimPrefix(runtime.Version(), "go")
	rep := report{Schema: 1, Complete: true, Analysis: "Java", Rule: "paid-only", Version: "1",
		Tool: "refund-check@1", Environment: []string{gover}, Covered: files,
		Total: len(findings), Findings: findings, Metrics: []any{}}
	b, _ := json.Marshal(rep)
	fmt.Println(string(b))
	if len(findings) > 0 { os.Exit(1) }
}
`

type harness struct {
	t        *testing.T
	root     string
	state    string
	cache    string
	logPath  string
	toolSrc  string
	toolBin  string
	env      *adapter.Env
	a        *app.App
	cfgPath  string
	rulePath string
	srcPath  string
}

func canon(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatalf("eval symlinks %s: %v", p, err)
	}
	return r
}

func runGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	cmd.Env = testGitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, p, content string, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, perm); err != nil {
		t.Fatal(err)
	}
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	base := canon(t, t.TempDir())
	root := filepath.Join(base, "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	root = canon(t, root)
	state := filepath.Join(base, "state")
	cache := filepath.Join(base, "cache")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(base, "count.log")
	toolSrcPath := filepath.Join(base, "toolsrc", "main.go")
	writeFile(t, toolSrcPath, toolSource, 0o600)
	toolBin := filepath.Join(root, "tools", testExeName("refund-check"))
	if err := os.MkdirAll(filepath.Dir(toolBin), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-o", toolBin, toolSrcPath)
	cmd.Dir = filepath.Dir(toolSrcPath)
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build fixture tool: %v\n%s", err, out)
	}
	if err := os.Chmod(toolBin, 0o755); err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, root: root, state: state, cache: cache, logPath: logPath, toolSrc: toolSrcPath, toolBin: toolBin}
	h.rulePath = filepath.Join(root, "rules", "refund.md")
	h.srcPath = filepath.Join(root, "src", "Refund.java")
	h.cfgPath = filepath.Join(root, ".xmochi", "project.json")
	writeFile(t, h.rulePath, "# paid-only\nOnly paid orders may be refunded. Rule version 1.\n", 0o644)
	writeFile(t, h.srcPath, cleanSource, 0o644)
	ruleDigest := core.DigestBytes([]byte("# paid-only\nOnly paid orders may be refunded. Rule version 1.\n"))
	argv := h.argv("--json")
	cfg := map[string]any{
		"schema": 1, "project": "demo", "target": "refs/heads/main",
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
		"checks": []any{map[string]any{
			"id": "refund", "module": "root", "analysis": "Java", "rule": "paid-only", "version": "1",
			"source": "rules/refund.md", "required": true, "scope": []string{"src"}, "requires": []string{"Go 1.26"},
			"argv": argv, "inputs": []string{refundCheckRel()}, "report": "json-v1",
			"tests": false, "findingExits": []int{1}, "severity": "error", "timeoutSeconds": 10,
		}},
	}
	cb, _ := json.MarshalIndent(cfg, "", "  ")
	writeFile(t, h.cfgPath, string(cb)+"\n", 0o644)
	h.writeTrust(ruleDigest, argv, "https://unused")
	h.writeRegistration()
	runGit(t, root, "init", "-q", "--template=")
	h.env = &adapter.Env{Cwd: root, StateDir: state, CacheDir: cache, Clock: time.Now}
	h.a = app.New(h.env)
	t.Cleanup(func() {
		_ = filepath.Walk(state, func(p string, info os.FileInfo, err error) error {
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
		_ = filepath.Walk(cache, func(p string, info os.FileInfo, err error) error {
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
	})
	return h
}

func (h *harness) argv(extra ...string) []string {
	args := []string{refundCheckRel()}
	args = append(args, extra...)
	if len(extra) == 0 {
		args = append(args, "--json")
	}
	args = append(args, "--log", h.logPath)
	return args
}

func (h *harness) writeTrust(ruleDigest string, argv []string, baseline string) {
	tp := map[string]any{
		"root": h.root, "producer": "approved-local-runner", "profile": "demo-refund-v1", "identityVersion": "1",
		"checks": map[string]any{"refund": map[string]any{
			"argv": argv, "tool": "refund-check@1", "adapter": "json@1", "ruleDigest": ruleDigest,
			"environment": map[string]string{"Go": "1.26.6"}, "dependencies": map[string]string{},
		}},
	}
	if baseline != "https://unused" && baseline != "" {
		tp["baselinePath"] = baseline
	}
	doc := map[string]any{"schema": 1, "projects": map[string]any{"demo": tp}}
	b, _ := json.MarshalIndent(doc, "", "  ")
	writeFile(h.t, filepath.Join(h.state, "trust.json"), string(b)+"\n", 0o600)
}

func (h *harness) writeRegistration() {
	path := filepath.Join(h.state, "registry", "demo", "approved-local-runner.json")
	writeFile(h.t, path, `{"schema":1,"project":"demo","producer":"approved-local-runner","generation":1,"enabled":true,"checks":["refund"],"profile":"demo-refund-v1","maxAgeSeconds":3600,"revokedRuns":[]}`+"\n", 0o600)
}

func (h *harness) writeConfig(extraArgv []string, timeout int) {
	ruleDigest := core.DigestBytes([]byte("# paid-only\nOnly paid orders may be refunded. Rule version 1.\n"))
	argv := append(append([]string{}, extraArgv...), "--log", h.logPath)
	cfg := map[string]any{
		"schema": 1, "project": "demo", "target": "refs/heads/main",
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
		"checks": []any{map[string]any{
			"id": "refund", "module": "root", "analysis": "Java", "rule": "paid-only", "version": "1",
			"source": "rules/refund.md", "required": true, "scope": []string{"src"}, "requires": []string{"Go 1.26"},
			"argv": argv, "inputs": []string{refundCheckRel()}, "report": "json-v1",
			"tests": false, "findingExits": []int{1}, "severity": "error", "timeoutSeconds": timeout,
		}},
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	writeFile(h.t, h.cfgPath, string(b)+"\n", 0o644)
	h.writeTrust(ruleDigest, argv, "https://unused")
}

func (h *harness) check(extra app.CheckRequest) core.CheckOutput {
	h.t.Helper()
	req := extra
	if req.Mode == "" && req.RecheckRun == "" {
		req.Mode = "incremental"
	}
	return h.a.RunCheck(req)
}

func (h *harness) logLines() int {
	b, _ := os.ReadFile(h.logPath)
	if len(b) == 0 {
		return 0
	}
	return strings.Count(strings.TrimSpace(string(b)), "\n") + 1
}

func (h *harness) sealedCount() int {
	n := 0
	_ = filepath.Walk(filepath.Join(h.state, "sealed"), func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && info.Name() == "receipt.json" {
			n++
		}
		return nil
	})
	return n
}

const cleanSource = `class Refund {
  void apply(Order order) {
    if (!order.paid) throw new IllegalStateException();
    refund(order);
  }
}
`

const fixedSource = `class Refund {
  void apply(Order order) {
    // fixed after repair
    if (!order.paid) throw new IllegalStateException();
    refund(order);
  }
}
`

const violatingSource = `class Refund {
  void apply(Order order) {
    refund(order);
  }
}
`

func TestInitPreviewApplyIdempotentAndIdentity(t *testing.T) {
	base := canon(t, t.TempDir())
	root := filepath.Join(base, "proj")
	writeFile(t, filepath.Join(root, "pom.xml"), `<project><properties><maven.compiler.source>17</maven.compiler.source></properties></project>`, 0o644)
	writeFile(t, filepath.Join(root, "src", "main", "java", "A.java"), "class A {}", 0o644)
	state := filepath.Join(base, "state")
	cache := filepath.Join(base, "cache")
	env := &adapter.Env{Cwd: canon(t, root), StateDir: state, CacheDir: cache, Clock: time.Now}
	a := app.New(env)

	// Preview without project id cannot pass.
	out := a.RunInit(app.InitRequest{})
	if out.Exit != 2 || out.PlanDigest != nil {
		t.Fatalf("expected project_required: %+v", out)
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi")); !os.IsNotExist(err) {
		t.Fatal("preview must not write .xmochi")
	}
	// Preview with project id.
	p1 := a.RunInit(app.InitRequest{ProjectSet: true, ProjectID: "shop"})
	if p1.Exit != 0 || p1.PlanDigest == nil || p1.Applied {
		t.Fatalf("preview failed: %+v", p1)
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi")); !os.IsNotExist(err) {
		t.Fatal("preview must not write project files")
	}
	// Apply with wrong project id and empty id must be rejected without writes.
	bad := a.RunInit(app.InitRequest{ApplyDigest: *p1.PlanDigest, ProjectSet: true, ProjectID: "other"})
	if bad.Exit != 2 || bad.Applied {
		t.Fatalf("wrong project should fail: %+v", bad)
	}
	empty := a.RunInit(app.InitRequest{ApplyDigest: *p1.PlanDigest, ProjectSet: true, ProjectID: ""})
	if empty.Exit != 2 || empty.Applied {
		t.Fatalf("empty project should fail: %+v", empty)
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi")); !os.IsNotExist(err) {
		t.Fatal("rejected apply must not write")
	}
	// Correct apply writes config, still incomplete due missing required entry.
	applied := a.RunInit(app.InitRequest{ApplyDigest: *p1.PlanDigest, ProjectSet: true, ProjectID: "shop"})
	if !applied.Applied || applied.Exit != 2 || applied.Status != "incomplete" {
		t.Fatalf("apply result wrong: %+v", applied)
	}
	cfgPath := filepath.Join(root, ".xmochi", "project.json")
	cfgRaw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	st1, _ := os.Stat(cfgPath)
	// Fresh preview digest is stable and apply is a no-op preserving mtime.
	p2 := a.RunInit(app.InitRequest{ProjectSet: true, ProjectID: "shop"})
	p3 := a.RunInit(app.InitRequest{ProjectSet: true, ProjectID: "shop"})
	if p2.PlanDigest == nil || *p2.PlanDigest != *p3.PlanDigest {
		t.Fatalf("preview digest not stable: %v %v", p2.PlanDigest, p3.PlanDigest)
	}
	noop := a.RunInit(app.InitRequest{ApplyDigest: *p2.PlanDigest, ProjectSet: true, ProjectID: "shop"})
	if noop.Applied || noop.Exit != 2 {
		t.Fatalf("repeat apply should not write and still report missing entry: %+v", noop)
	}
	st2, _ := os.Stat(cfgPath)
	if !st1.ModTime().Equal(st2.ModTime()) {
		t.Fatal("idempotent apply changed config mtime")
	}
	raw2, _ := os.ReadFile(cfgPath)
	if string(raw2) != string(cfgRaw) {
		t.Fatal("idempotent apply changed config bytes")
	}
	// Existing identity cannot be renamed.
	rename := a.RunInit(app.InitRequest{ApplyDigest: *p2.PlanDigest, ProjectSet: true, ProjectID: "other"})
	if rename.Exit != 2 || rename.Applied {
		t.Fatalf("rename should fail: %+v", rename)
	}
}

func TestCheckRealToolRepairReuseStaleTimeoutUntrustedDuplicate(t *testing.T) {
	h := newHarness(t)
	// 1. Violation: real native tool detects unguarded refund.
	writeFile(t, h.srcPath, violatingSource, 0o644)
	before := h.logLines()
	out := h.check(app.CheckRequest{})
	if out.Exit != 1 || out.Status != "violation" || len(out.Items) != 1 {
		t.Fatalf("violation result wrong: %+v", out)
	}
	it := out.Items[0]
	if it.State != "findings" || it.Source != "executed" || it.Reason == nil || *it.Reason != "new_error" ||
		it.Counts.New != 1 || it.Counts.Existing != 0 || len(it.Issues) != 1 || *it.ChildExit != 1 {
		t.Fatalf("violation item wrong: %+v", it)
	}
	if it.Issues[0].Class != "new" || it.Issues[0].Path != "src/Refund.java" || *it.Issues[0].Line != 3 {
		t.Fatalf("violation issue wrong: %+v", it.Issues[0])
	}
	// This fixture is intentionally unborn; real common-ancestor incremental
	// scope and layer assertions are restored in TestR3RestoredIncrementalLayeringWithExistingCommitObjects.
	if out.Scope == nil || out.Scope.Requested != "incremental" || *out.Scope.Actual != "full" ||
		out.Scope.BaseArg != nil || out.Scope.Base != nil || out.Scope.Target == nil || *out.Scope.Target != "refs/heads/main" ||
		out.Scope.Reason == nil || *out.Scope.Reason != "unborn" || len(out.Scope.Changes) != 0 ||
		len(out.Scope.Impact) != 0 || len(out.Scope.Modules) != 1 || out.Scope.Modules[0] != "root" {
		t.Fatalf("scope wrong: %+v", out.Scope)
	}
	if h.logLines() != before+1 {
		t.Fatalf("tool should execute once, log before=%d after=%d", before, h.logLines())
	}
	if h.sealedCount() != 1 {
		t.Fatalf("expected one sealed receipt, got %d", h.sealedCount())
	}
	// 2. Same input reuses the valid failed receipt; no second execution.
	reused := h.check(app.CheckRequest{})
	if reused.Exit != 1 || reused.Items[0].Source != "reused" || reused.Items[0].Receipt == nil ||
		*reused.Items[0].Receipt == "" || reused.Items[0].Producer == nil || *reused.Items[0].Producer != "approved-local-runner" ||
		reused.Items[0].Generation == nil || *reused.Items[0].Generation != 1 {
		t.Fatalf("reuse result wrong: %+v", reused.Items[0])
	}
	if h.logLines() != before+1 {
		t.Fatalf("reuse must not execute again: before=%d now=%d", before+1, h.logLines())
	}
	// 3. Repair -> input changes -> old receipt stale and fresh execution passes.
	writeFile(t, h.srcPath, fixedSource, 0o644)
	passed := h.check(app.CheckRequest{})
	if passed.Exit != 0 || passed.Status != "pass" || passed.Items[0].State != "clean" ||
		passed.Items[0].Source != "executed" || *passed.Items[0].ChildExit != 0 {
		t.Fatalf("repair result wrong: %+v", passed.Items[0])
	}
	if h.logLines() != before+2 {
		t.Fatalf("repair should execute fresh, log=%d", h.logLines())
	}
	if h.sealedCount() != 2 {
		t.Fatalf("clean receipt should be sealed, count=%d", h.sealedCount())
	}
	// 4. Same clean input reuses clean receipt.
	cleanReuse := h.check(app.CheckRequest{})
	if cleanReuse.Exit != 0 || cleanReuse.Items[0].Source != "reused" || cleanReuse.Items[0].State != "clean" {
		t.Fatalf("clean reuse wrong: %+v", cleanReuse.Items[0])
	}
	if h.logLines() != before+2 {
		t.Fatalf("clean reuse must not execute, log=%d", h.logLines())
	}
	// 5. Stale old receipt with missing config entry -> stale_report, exit 2, no execution.
	cfgOrig, _ := os.ReadFile(h.cfgPath)
	var cfgMap map[string]any
	_ = json.Unmarshal(cfgOrig, &cfgMap)
	cfgMap["checks"].([]any)[0].(map[string]any)["argv"] = nil
	cfgMap["checks"].([]any)[0].(map[string]any)["report"] = nil
	cb, _ := json.MarshalIndent(cfgMap, "", "  ")
	writeFile(t, h.cfgPath, string(cb)+"\n", 0o644)
	// Change source to force a stale input while remaining executable-free.
	writeFile(t, h.srcPath, violatingSource+"// changed\n", 0o644)
	stale := h.check(app.CheckRequest{})
	if stale.Exit != 2 || stale.Items[0].State != "incomplete" || stale.Items[0].Source != "none" ||
		stale.Items[0].Reason == nil || *stale.Items[0].Reason != "stale_report" {
		t.Fatalf("stale negative wrong: %+v", stale.Items[0])
	}
	if h.logLines() != before+2 {
		t.Fatalf("stale rejection must not execute, log=%d", h.logLines())
	}
	writeFile(t, h.cfgPath, string(cfgOrig), 0o644)
	// 6. Duplicate JSON keys in native report -> duplicate_key, exit 2, no sealed receipt.
	dupArgv := []string{refundCheckRel(), "--duplicate"}
	h.writeConfig(dupArgv, 10)
	// re-write trust via helper already done; source currently violating+comment.
	dup := h.check(app.CheckRequest{})
	if dup.Exit != 2 || dup.Items[0].State != "incomplete" || dup.Items[0].Reason == nil || *dup.Items[0].Reason != "duplicate_key" {
		t.Fatalf("duplicate report negative wrong: %+v", dup.Items[0])
	}
	if h.sealedCount() != 2 {
		t.Fatalf("duplicate report must not publish receipt, sealed=%d", h.sealedCount())
	}
	// restore config/tool before timeout test
	h.writeConfig([]string{refundCheckRel(), "--json"}, 10)
	writeFile(t, h.srcPath, fixedSource, 0o644)
	// 7. Timeout abnormal block.
	h.writeConfig([]string{refundCheckRel(), "--hang"}, 1)
	start := time.Now()
	to := h.check(app.CheckRequest{})
	if to.Exit != 2 || to.Items[0].State != "incomplete" || to.Items[0].Reason == nil || *to.Items[0].Reason != "timeout" {
		t.Fatalf("timeout negative wrong: %+v", to.Items[0])
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("timeout test took too long: %v", time.Since(start))
	}
	// restore normal config
	h.writeConfig([]string{refundCheckRel(), "--json"}, 10)
	// 8. Missing trusted policy must never pass even when no changes would be applicable.
	writeFile(t, h.srcPath, violatingSource, 0o644)
	trustPath := filepath.Join(h.state, "trust.json")
	trustOrig, _ := os.ReadFile(trustPath)
	_ = os.Remove(trustPath)
	untrusted := h.check(app.CheckRequest{})
	if untrusted.Exit != 2 || untrusted.Status != "incomplete" ||
		len(untrusted.Items) == 0 || untrusted.Items[0].State != "incomplete" ||
		untrusted.Items[0].Reason == nil || *untrusted.Items[0].Reason != "untrusted_command" {
		t.Fatalf("missing trust must block: %+v", untrusted)
	}
	writeFile(t, trustPath, string(trustOrig), 0o600)
	// 9. Required attachments: tool writes artifact; missing artifact blocks.
	attArgv := []string{refundCheckRel(), "--json", "--artifact"}
	h.writeConfig(attArgv, 10)
	// add attachments requirement to trust check and config check via rewrite helper-free
	var tm map[string]any
	trustRaw, _ := os.ReadFile(trustPath)
	_ = json.Unmarshal(trustRaw, &tm)
	tm["projects"].(map[string]any)["demo"].(map[string]any)["checks"].(map[string]any)["refund"].(map[string]any)["attachments"] = []any{map[string]any{"kind": "detail", "name": "detail.json"}}
	tb, _ := json.MarshalIndent(tm, "", "  ")
	writeFile(t, trustPath, string(tb)+"\n", 0o600)
	writeFile(t, h.srcPath, fixedSource, 0o644)
	withAtt := h.check(app.CheckRequest{})
	if withAtt.Exit != 0 || withAtt.Items[0].State != "clean" || withAtt.Items[0].Source != "executed" {
		t.Fatalf("attachment positive wrong: %+v", withAtt.Items[0])
	}
	if withAtt.Items[0].Source == "executed" {
		// subsequent run reuses receipt and verifies artifact digest
		attReuse := h.check(app.CheckRequest{})
		if attReuse.Exit != 0 || attReuse.Items[0].Source != "reused" {
			t.Fatalf("attachment reuse wrong: %+v", attReuse.Items[0])
		}
	}
	// Missing artifact execution negative
	missFull := h.argv("--json")
	h.writeConfig([]string{refundCheckRel(), "--json"}, 10)
	h.writeTrust(core.DigestBytes([]byte("# paid-only\nOnly paid orders may be refunded. Rule version 1.\n")), missFull, "https://unused")
	var tm2 map[string]any
	trustRaw2, _ := os.ReadFile(trustPath)
	_ = json.Unmarshal(trustRaw2, &tm2)
	tm2["projects"].(map[string]any)["demo"].(map[string]any)["checks"].(map[string]any)["refund"].(map[string]any)["attachments"] = []any{map[string]any{"kind": "detail", "name": "detail.json"}}
	tb2, _ := json.MarshalIndent(tm2, "", "  ")
	writeFile(t, trustPath, string(tb2)+"\n", 0o600)
	writeFile(t, h.srcPath, fixedSource+"// diff\n", 0o644)
	missAtt := h.check(app.CheckRequest{})
	if missAtt.Exit != 2 || missAtt.Items[0].State != "incomplete" || missAtt.Items[0].Reason == nil || *missAtt.Items[0].Reason != "missing_attachment" {
		t.Fatalf("missing attachment negative wrong: %+v", missAtt.Items[0])
	}
}

func TestBaseRecheckStagedAndUnborn(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.srcPath, fixedSource, 0o644)
	// Invalid explicit empty base returns the documented shape without execution.
	empty := ""
	before := h.logLines()
	inv := h.check(app.CheckRequest{Mode: "base", BaseArg: &empty})
	if inv.Exit != 2 || inv.Scope == nil || inv.Scope.Requested != "base" || inv.Scope.Actual != nil ||
		inv.Scope.BaseArg == nil || *inv.Scope.BaseArg != "" || inv.Scope.Base != nil || inv.Scope.Target != nil ||
		inv.Scope.Reason == nil || *inv.Scope.Reason != "invalid_base" || inv.Snapshot != nil || len(inv.Items) != 0 ||
		len(inv.Scope.Changes) != 0 || len(inv.Scope.Modules) != 0 || len(inv.Scope.Impact) != 0 {
		t.Fatalf("invalid_base shape wrong: %+v", inv)
	}
	if h.logLines() != before {
		t.Fatal("invalid_base must not execute")
	}
	// A successful full run gives a persisted plan used for malformed/plan checks.
	fullRun := h.check(app.CheckRequest{Mode: "full"})
	if fullRun.Exit != 0 || fullRun.Status != "pass" {
		t.Fatalf("full baseline run failed: %+v", fullRun)
	}
	// Missing baseArg key in plan -> invalid_plan with no scope and no execution.
	planPath := filepath.Join(h.state, "plans", "demo", fullRun.Run+".json")
	rawPlan, err := os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}
	var rawMap map[string]any
	if err := json.Unmarshal(rawPlan, &rawMap); err != nil {
		t.Fatal(err)
	}
	rawMap["run"] = "rmissingbasearg"
	scopeMap := rawMap["scope"].(map[string]any)
	delete(scopeMap, "baseArg")
	mb, _ := json.Marshal(rawMap)
	writeFile(t, filepath.Join(h.state, "plans", "demo", "rmissingbasearg.json"), string(mb)+"\n", 0o600)
	logBefore := h.logLines()
	missingArg := h.check(app.CheckRequest{RecheckRun: "rmissingbasearg"})
	if missingArg.Exit != 2 || missingArg.Scope != nil || len(missingArg.Reasons) != 1 || missingArg.Reasons[0] != "invalid_plan" {
		t.Fatalf("missing baseArg plan should be invalid_plan: %+v", missingArg)
	}
	if h.logLines() != logBefore {
		t.Fatal("invalid_plan must not execute")
	}
	badRe := h.check(app.CheckRequest{RecheckRun: "doesnotexist"})
	if badRe.Exit != 2 || badRe.Scope != nil || len(badRe.Reasons) != 1 || badRe.Reasons[0] != "invalid_plan" {
		t.Fatalf("invalid plan shape wrong: %+v", badRe)
	}
	// Synthetic plan whose fixed base object does not exist -> base_unavailable shape.
	// Named-base movement/recheck with existing Git objects is restored in
	// TestR3RestoredNamedBaseMoveWithExistingCommitObjects.
	cfg, _, present, cerr := h.env.ReadConfig(h.root)
	if cerr != nil || !present {
		t.Fatalf("read config: %v", cerr)
	}
	trust, trustRaw, tpresent, terr := h.env.ReadTrust()
	if terr != nil || !tpresent {
		t.Fatalf("read trust: %v", terr)
	}
	zero := "0000000000000000000000000000000000000000"
	baseArg := "refs/tags/missing"
	reqType := "base"
	pl := &core.Plan{
		Schema: 1, Run: "rbrokenbase", Project: "demo",
		Scope:  core.PlanScope{Requested: "base", Actual: &reqType, BaseArg: &baseArg, Base: &zero},
		Config: *cfg, Trust: *trust, TrustDigest: core.DigestBytes(trustRaw), Items: []core.PlanItem{},
	}
	if err := h.env.SavePlan(pl); err != nil {
		t.Fatal(err)
	}
	logBefore = h.logLines()
	broken := h.check(app.CheckRequest{RecheckRun: "rbrokenbase"})
	if broken.Exit != 2 || broken.Status != "incomplete" || len(broken.Reasons) != 1 || broken.Reasons[0] != "base_unavailable" ||
		broken.Snapshot != nil || len(broken.Items) != 0 || broken.Scope == nil || *broken.Scope.BaseArg != baseArg ||
		*broken.Scope.Base != zero || len(broken.Scope.Changes) != 0 || len(broken.Scope.Modules) != 0 || len(broken.Scope.Impact) != 0 {
		t.Fatalf("base_unavailable shape wrong: %+v", broken)
	}
	if h.logLines() != logBefore {
		t.Fatal("base_unavailable must not execute")
	}
	// Staged isolation: staged violation with clean worktree fails; staged clean with violating worktree passes.
	writeFile(t, h.srcPath, violatingSource, 0o644)
	runGit(t, h.root, "add", "-A")
	writeFile(t, h.srcPath, cleanSource, 0o644)
	stagedBad := h.check(app.CheckRequest{Mode: "staged"})
	if stagedBad.Exit != 1 || stagedBad.Scope == nil || *stagedBad.Scope.Actual != "staged" ||
		stagedBad.Scope.BaseArg != nil || stagedBad.Scope.Base == nil || *stagedBad.Scope.Base != "4b825dc642cb6eb9a060e54bf8d69288fbee4904" ||
		stagedBad.Scope.Target != nil || stagedBad.Scope.Reason != nil {
		t.Fatalf("staged violation wrong: %+v", stagedBad)
	}
	writeFile(t, h.srcPath, fixedSource, 0o644)
	runGit(t, h.root, "add", "src/Refund.java")
	writeFile(t, h.srcPath, violatingSource, 0o644) // worktree error must be ignored
	stagedGood := h.check(app.CheckRequest{Mode: "staged"})
	if stagedGood.Exit != 0 || stagedGood.Items[0].State != "clean" {
		t.Fatalf("staged clean should ignore worktree error: %+v", stagedGood.Items[0])
	}
	// Unborn staged uses empty tree object id as base; default incremental falls back to full.
	base2 := canon(t, t.TempDir())
	root2 := filepath.Join(base2, "repo")
	if err := os.MkdirAll(root2, 0o755); err != nil {
		t.Fatal(err)
	}
	root2 = canon(t, root2)
	state2 := filepath.Join(base2, "state")
	cache2 := filepath.Join(base2, "cache")
	if err := os.MkdirAll(state2, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cache2, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root2, "tools"), 0o755); err != nil {
		t.Fatal(err)
	}
	toolData, _ := os.ReadFile(h.toolBin)
	writeFile(t, filepath.Join(root2, "tools", testExeName("refund-check")), string(toolData), 0o755)
	writeFile(t, filepath.Join(root2, "rules", "refund.md"), "# paid-only\nOnly paid orders may be refunded. Rule version 1.\n", 0o644)
	writeFile(t, filepath.Join(root2, "src", "Refund.java"), violatingSource, 0o644)
	ruleDigest := core.DigestBytes([]byte("# paid-only\nOnly paid orders may be refunded. Rule version 1.\n"))
	log2 := filepath.Join(base2, "count.log")
	argv2 := []string{refundCheckRel(), "--json", "--log", log2}
	cfg2 := map[string]any{
		"schema": 1, "project": "demo", "target": "refs/heads/main",
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
		"checks": []any{map[string]any{
			"id": "refund", "module": "root", "analysis": "Java", "rule": "paid-only", "version": "1",
			"source": "rules/refund.md", "required": true, "scope": []string{"src"}, "requires": []string{"Go 1.26"},
			"argv": argv2, "inputs": []string{refundCheckRel()}, "report": "json-v1",
			"tests": false, "findingExits": []int{1}, "severity": "error", "timeoutSeconds": 10,
		}},
	}
	b2, _ := json.MarshalIndent(cfg2, "", "  ")
	writeFile(t, filepath.Join(root2, ".xmochi", "project.json"), string(b2)+"\n", 0o644)
	trust2 := map[string]any{"schema": 1, "projects": map[string]any{"demo": map[string]any{
		"root": root2, "producer": "approved-local-runner", "profile": "demo-refund-v1", "identityVersion": "1",
		"checks": map[string]any{"refund": map[string]any{
			"argv": argv2, "tool": "refund-check@1", "adapter": "json@1", "ruleDigest": ruleDigest,
			"environment": map[string]string{"Go": "1.26.6"}, "dependencies": map[string]string{},
		}},
	}}}
	tb2, _ := json.MarshalIndent(trust2, "", "  ")
	writeFile(t, filepath.Join(state2, "trust.json"), string(tb2)+"\n", 0o600)
	writeFile(t, filepath.Join(state2, "registry", "demo", "approved-local-runner.json"), `{"schema":1,"project":"demo","producer":"approved-local-runner","generation":1,"enabled":true,"checks":["refund"],"profile":"demo-refund-v1","maxAgeSeconds":3600,"revokedRuns":[]}`+"\n", 0o600)
	runGit(t, root2, "init", "-q", "--template=")
	runGit(t, root2, "add", "-A")
	t.Cleanup(func() {
		for _, root := range []string{state2, cache2} {
			_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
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
	env2 := &adapter.Env{Cwd: root2, StateDir: state2, CacheDir: cache2, Clock: time.Now}
	a2 := app.New(env2)
	unborn := a2.RunCheck(app.CheckRequest{Mode: "staged"})
	if unborn.Exit != 1 || unborn.Scope == nil || *unborn.Scope.Actual != "staged" ||
		unborn.Scope.Base == nil || *unborn.Scope.Base != "4b825dc642cb6eb9a060e54bf8d69288fbee4904" ||
		unborn.Scope.Requested != "staged" || unborn.Scope.BaseArg != nil || unborn.Scope.Reason != nil {
		t.Fatalf("unborn staged wrong: %+v", unborn)
	}
	fallback := a2.RunCheck(app.CheckRequest{})
	if fallback.Exit != 1 || fallback.Scope == nil || fallback.Scope.Requested != "incremental" ||
		fallback.Scope.Actual == nil || *fallback.Scope.Actual != "full" ||
		fallback.Scope.BaseArg != nil || fallback.Scope.Base != nil ||
		fallback.Scope.Target == nil || *fallback.Scope.Target != "refs/heads/main" ||
		fallback.Scope.Reason == nil || *fallback.Scope.Reason != "unborn" {
		t.Fatalf("unborn default fallback wrong: %+v", fallback)
	}
	if fallback.Items[0].State != "findings" || fallback.Items[0].Counts.New != 1 {
		t.Fatalf("unborn full fallback must inspect untracked files: %+v", fallback.Items[0])
	}
}

func TestBaselineClassificationAndDrift(t *testing.T) {
	h := newHarness(t)
	// Baseline with existing unconditional finding; current violation should be existing -> exit 0.
	baselinePath := filepath.Join(canon(t, t.TempDir()), "baseline.json")
	baseline := map[string]any{
		"schema": 1, "project": "demo", "revision": 7,
		"checks": []any{map[string]any{
			"id": "refund", "module": "root", "analysis": "Java", "rule": "paid-only", "version": "1",
			"identityVersion": "1", "scope": []string{"src"},
			"entries": []any{map[string]any{
				"path": "src/Refund.java", "line": 3, "column": 5, "object": "Refund.apply(Order)",
				"expression": "refund(order)", "controlPath": []any{}, "count": 1,
				"severity": "error", "basis": "未校验支付状态", "fix": "拒绝未支付订单的退款请求，复跑原用例",
			}},
		}},
	}
	bb, _ := json.MarshalIndent(baseline, "", "  ")
	writeFile(t, baselinePath, string(bb)+"\n", 0o600)
	ruleDigest := core.DigestBytes([]byte("# paid-only\nOnly paid orders may be refunded. Rule version 1.\n"))
	argv := h.argv("--json")
	h.writeTrust(ruleDigest, argv, baselinePath)
	writeFile(t, h.srcPath, violatingSource, 0o644)
	out := h.check(app.CheckRequest{})
	if out.Exit != 0 || out.Status != "pass" || out.Items[0].State != "findings" ||
		out.Items[0].Counts.Existing != 1 || out.Items[0].Counts.New != 0 {
		t.Fatalf("existing baseline finding should not block: %+v", out.Items[0])
	}
	if out.Baseline == nil {
		t.Fatalf("baseline revision should be reported: %+v", out)
	}
	// Baseline incomparable identityVersion -> exit 2 with reason baseline_incomparable.
	baseline["checks"].([]any)[0].(map[string]any)["identityVersion"] = "2"
	bb2, _ := json.MarshalIndent(baseline, "", "  ")
	writeFile(t, baselinePath, string(bb2)+"\n", 0o600)
	writeFile(t, h.srcPath, fixedSource+"// diff2\n", 0o644)
	incomp := h.check(app.CheckRequest{})
	if incomp.Exit != 2 || incomp.Items[0].State != "incomplete" || incomp.Items[0].Reason == nil || *incomp.Items[0].Reason != "baseline_incomparable" {
		t.Fatalf("baseline incomparable wrong: %+v", incomp.Items[0])
	}
	// Baseline file missing -> baseline_unverified, never treat as empty history.
	_ = os.Remove(baselinePath)
	writeFile(t, h.srcPath, fixedSource+"// diff3\n", 0o644)
	missingBase := h.check(app.CheckRequest{})
	if missingBase.Exit != 2 || missingBase.Items[0].State != "incomplete" || missingBase.Items[0].Reason == nil || *missingBase.Items[0].Reason != "baseline_unverified" {
		t.Fatalf("missing baseline wrong: %+v", missingBase.Items[0])
	}
	h.writeTrust(ruleDigest, argv, "https://unused")
	// Drift: tool sleeps while workspace file changes -> input_changed and no reusable receipt.
	driftArgv := []string{refundCheckRel(), "--json", "--sleepms", "500"}
	h.writeConfig(driftArgv, 10)
	writeFile(t, h.srcPath, violatingSource, 0o644)
	sealedBefore := h.sealedCount()
	logBefore := h.logLines()
	done := make(chan core.CheckOutput, 1)
	go func() { done <- h.check(app.CheckRequest{}) }()
	// Synchronize on the fixture tool's execution log (written before it
	// sleeps) instead of a fixed sleep so slow runners cannot race the
	// initial snapshot capture.
	startDeadline := time.Now().Add(10 * time.Second)
	started := false
	for time.Now().Before(startDeadline) {
		select {
		case early := <-done:
			t.Fatalf("drift check finished before tool start was observed: %+v", early)
		default:
		}
		if h.logLines() > logBefore {
			started = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !started {
		select {
		case late := <-done:
			t.Fatalf("timed out waiting for tool execution log before drift mutation; check finished: %+v", late)
		default:
		}
		t.Fatal("timed out waiting for tool execution log before drift mutation")
	}
	writeFile(t, h.srcPath, fixedSource, 0o644)
	var drifted core.CheckOutput
	select {
	case drifted = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for drift check result after source mutation")
	}
	if drifted.Exit != 2 || drifted.Status != "incomplete" || drifted.Items[0].State != "incomplete" ||
		drifted.Items[0].Reason == nil || *drifted.Items[0].Reason != "input_changed" {
		t.Fatalf("drift result wrong: %+v", drifted)
	}
	if h.sealedCount() != sealedBefore {
		t.Fatalf("drifted result must not publish receipt: before=%d after=%d", sealedBefore, h.sealedCount())
	}
}

func TestSonarOfflineStatusAndTrust(t *testing.T) {
	base := canon(t, t.TempDir())
	root := filepath.Join(base, "proj")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	root = canon(t, root)
	writeFile(t, filepath.Join(root, ".xmochi", "project.json"), `{"schema":1,"project":"A","target":null,"modules":[],"checks":[]}`, 0o644)
	state := filepath.Join(base, "state")
	cache := filepath.Join(base, "cache")
	now := time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC)
	env := &adapter.Env{Cwd: root, StateDir: state, CacheDir: cache, Clock: func() time.Time { return now }}
	a := app.New(env)
	if out := a.RunSonar("trust", []string{"s1", "https://sonar.example.test"}, "r1"); out["exit"] != 0 {
		t.Fatalf("trust failed: %+v", out)
	}
	if out := a.RunSonar("bind", []string{"s1", "a"}, "r2"); out["exit"] != 0 {
		t.Fatalf("bind failed: %+v", out)
	}
	// No facts yet -> unverified fact_missing.
	st := a.RunSonar("status", nil, "r3")
	r := st["remote"].(core.RemoteStatus)
	if r.State != "unverified" || len(r.Reasons) != 1 || r.Reasons[0] != "fact_missing" || *r.Service != "s1" || *r.Key != "a" {
		t.Fatalf("status no facts wrong: %+v", r)
	}
	// Write valid ops/cred facts at 08:00-08:05 / 07:59-08:02.
	factDir := filepath.Join(state, "sonar", "facts")
	opsPath := filepath.Join(factDir, "ops", "A", "s1", "a", "status.json")
	credPath := filepath.Join(factDir, "cred", "A", "s1", "a", "status.json")
	writeFile(t, opsPath, `{"schema":1,"project":"A","service":"s1","key":"a","bindingRevision":1,"trustRevision":1,"issuer":"ops-issuer","observedAt":"2026-12-29T08:00:00Z","validUntil":"2026-12-29T08:05:00Z","state":"unavailable","maxDurationSeconds":3600}`+"\n", 0o600)
	writeFile(t, credPath, `{"schema":1,"project":"A","service":"s1","key":"a","bindingRevision":1,"trustRevision":1,"issuer":"cred-issuer","observedAt":"2026-12-29T07:59:00Z","validUntil":"2026-12-29T08:02:00Z","state":"credential_invalid","maxDurationSeconds":3600}`+"\n", 0o600)
	st = a.RunSonar("status", nil, "r4")
	r = st["remote"].(core.RemoteStatus)
	if r.State != "unavailable" || len(r.Reasons) != 2 || r.Reasons[0] != "unavailable" || r.Reasons[1] != "credential_invalid" {
		t.Fatalf("status facts wrong: %+v", r)
	}
	// Revoke trust -> untrusted.
	if out := a.RunSonar("revoke", []string{"s1"}, "r5"); out["exit"] != 0 {
		t.Fatalf("revoke failed: %+v", out)
	}
	st = a.RunSonar("status", nil, "r6")
	r = st["remote"].(core.RemoteStatus)
	if r.State != "untrusted" || len(r.Reasons) != 1 || r.Reasons[0] != "trust_revoked" {
		t.Fatalf("revoked status wrong: %+v", r)
	}
	// Another project cannot bind the same service/key.
	rootB := filepath.Join(base, "projB")
	if err := os.MkdirAll(rootB, 0o755); err != nil {
		t.Fatal(err)
	}
	rootB = canon(t, rootB)
	writeFile(t, filepath.Join(rootB, ".xmochi", "project.json"), `{"schema":1,"project":"B","target":null,"modules":[],"checks":[]}`, 0o644)
	envB := &adapter.Env{Cwd: rootB, StateDir: state, CacheDir: cache, Clock: func() time.Time { return now }}
	if out := app.New(envB).RunSonar("bind", []string{"s1", "a"}, "r7"); out["exit"] != 2 || out["reasons"].([]string)[0] != "ambiguous_target" {
		t.Fatalf("ambiguous target bind should fail: %+v", out)
	}
	// Unrelated records do not leak into status output; secrets not echoed.
	for _, secret := range []string{"token", "password"} {
		b, _ := json.Marshal(st)
		if strings.Contains(strings.ToLower(string(b)), secret) {
			t.Fatalf("status leaked %s: %s", secret, b)
		}
	}
	// Check JSON output for duplicate-free sorted service list.
	list := a.RunSonar("list", nil, "r8")
	bs, _ := json.Marshal(list)
	var parsed map[string]any
	if err := json.Unmarshal(bs, &parsed); err != nil {
		t.Fatalf("list not JSON: %v", err)
	}
	if _, ok := parsed["services"].([]any); !ok {
		t.Fatalf("list services missing: %s", bs)
	}
	_ = sort.Strings
}

func TestBaselineBranchSwapAndMove(t *testing.T) {
	h := newHarness(t)
	baselinePath := filepath.Join(canon(t, t.TempDir()), "baseline.json")
	baseline := map[string]any{
		"schema": 1, "project": "demo", "revision": 8,
		"checks": []any{map[string]any{
			"id": "refund", "module": "root", "analysis": "Java", "rule": "paid-only", "version": "1",
			"identityVersion": "1", "scope": []string{"src"},
			"entries": []any{map[string]any{
				"path": "src/Refund.java", "line": 20, "column": 5, "object": "Refund.apply(Order)",
				"expression": "refund(order)", "controlPath": []any{[]any{"conditional", "x > 0", "then"}}, "count": 1,
				"severity": "error", "basis": "旧真臂问题", "fix": "保持支付校验",
			}},
		}},
	}
	bb, _ := json.MarshalIndent(baseline, "", "  ")
	writeFile(t, baselinePath, string(bb)+"\n", 0o600)
	ruleDigest := core.DigestBytes([]byte("# paid-only\nOnly paid orders may be refunded. Rule version 1.\n"))
	writeFile(t, h.srcPath, violatingSource, 0o644)

	// Pure move: old line 20 -> current line 3 in the same then branch.
	thenExtra := []string{refundCheckRel(), "--json", "--branch", "then"}
	h.writeConfig(thenExtra, 10)
	h.writeTrust(ruleDigest, h.argv("--json", "--branch", "then"), baselinePath)
	moved := h.check(app.CheckRequest{})
	if moved.Exit != 0 || moved.Items[0].State != "findings" ||
		moved.Items[0].Counts.Existing != 1 || moved.Items[0].Counts.New != 0 || moved.Items[0].Counts.Fixed != 0 {
		t.Fatalf("pure move classification wrong: %+v", moved.Items[0])
	}
	if len(moved.Items[0].Issues) != 1 || moved.Items[0].Issues[0].Class != "existing" || *moved.Items[0].Issues[0].Line != 3 {
		t.Fatalf("pure move should refresh location: %+v", moved.Items[0].Issues)
	}
	// Branch swap: same signature/expression moves from then to else.
	elseExtra := []string{refundCheckRel(), "--json", "--branch", "else"}
	h.writeConfig(elseExtra, 10)
	h.writeTrust(ruleDigest, h.argv("--json", "--branch", "else"), baselinePath)
	swap := h.check(app.CheckRequest{})
	if swap.Exit != 1 || swap.Status != "violation" || swap.Items[0].Counts.Existing != 0 ||
		swap.Items[0].Counts.New != 1 || swap.Items[0].Counts.Fixed != 1 || swap.Items[0].Counts.Uncertain != 0 {
		t.Fatalf("branch swap classification wrong: %+v", swap.Items[0])
	}
	var newLine, fixedLine int
	for _, is := range swap.Items[0].Issues {
		if is.Class == "new" && is.Line != nil {
			newLine = *is.Line
		}
		if is.Class == "fixed" && is.Line != nil {
			fixedLine = *is.Line
		}
	}
	if newLine != 3 || fixedLine != 20 {
		t.Fatalf("branch swap locations wrong new=%d fixed=%d issues=%+v", newLine, fixedLine, swap.Items[0].Issues)
	}
}

// TestIncrementalFallbackFull covers the unborn fallback. Normal non-unborn
// HEAD with missing_target and committed unchanged violation is restored in
// TestR3RestoredMissingTargetWithExistingCommitHead.
func TestIncrementalFallbackFull(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.srcPath, violatingSource, 0o644)
	var cfg map[string]any
	raw, _ := os.ReadFile(h.cfgPath)
	_ = json.Unmarshal(raw, &cfg)
	cfg["target"] = "refs/heads/does-not-exist"
	cb, _ := json.MarshalIndent(cfg, "", "  ")
	writeFile(t, h.cfgPath, string(cb)+"\n", 0o644)
	out := h.check(app.CheckRequest{})
	if out.Exit != 1 || out.Status != "violation" || out.Scope == nil ||
		out.Scope.Requested != "incremental" || out.Scope.Actual == nil || *out.Scope.Actual != "full" ||
		out.Scope.BaseArg != nil || out.Scope.Base != nil ||
		out.Scope.Target == nil || *out.Scope.Target != "refs/heads/does-not-exist" ||
		out.Scope.Reason == nil || *out.Scope.Reason != "unborn" ||
		len(out.Scope.Changes) != 0 || len(out.Scope.Impact) != 0 || len(out.Scope.Modules) != 1 || out.Scope.Modules[0] != "root" {
		t.Fatalf("fallback full scope wrong: %+v", out.Scope)
	}
	if out.Items[0].State != "findings" || out.Items[0].Counts.New != 1 {
		t.Fatalf("full fallback should inspect untracked/workspace file: %+v", out.Items[0])
	}
}
