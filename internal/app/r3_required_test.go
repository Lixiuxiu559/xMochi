package app

import (
	"bytes"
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

func requireInternalShGit(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell/git fixture")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh required")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git required")
	}
}

func TestR3EmptyGoInitSkipsGofmtAndOffersSkeleton(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "stock")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(root, "go.mod"), "module example.com/stock\n\ngo 1.24\n", 0o644)
	realRoot, _ := filepath.EvalSymlinks(root)
	env := &adapter.Env{Cwd: realRoot, StateDir: filepath.Join(base, "state"), CacheDir: filepath.Join(base, "cache"), Clock: time.Now}
	a := New(env)
	t.Cleanup(func() {
		_ = filepath.Walk(env.StateDir, func(p string, info os.FileInfo, err error) error {
			if err == nil {
				if info.IsDir() {
					_ = os.Chmod(p, 0o700)
				} else {
					_ = os.Chmod(p, 0o600)
				}
			}
			return nil
		})
	})
	var out bytes.Buffer
	if code := a.RunInitInteractive(InitRequest{}, strings.NewReader("n\n"), &out); code != 2 {
		t.Fatalf("empty Go decline should exit 2: %d %s", code, out.String())
	}
	if !strings.Contains(out.String(), "无适用 Go 格式检查") || !strings.Contains(out.String(), "仅生成可编辑骨架") {
		t.Fatalf("empty Go init must explain no applicable Go format and offer skeleton: %s", out.String())
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi", "project.json")); !os.IsNotExist(err) {
		t.Fatal("decline must write no config")
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "trust.json")); !os.IsNotExist(err) {
		t.Fatal("decline must write no trust")
	}
	out.Reset()
	if code := a.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out); code != 2 || !strings.Contains(out.String(), "尚未就绪") {
		t.Fatalf("skeleton confirmation should exit 2/incomplete: %d %s", code, out.String())
	}
	if !strings.Contains(out.String(), "无适用 Go 格式检查") {
		t.Fatalf("skeleton output should keep no-applicable explanation: %s", out.String())
	}
	cfgRaw, err := os.ReadFile(filepath.Join(root, ".xmochi", "project.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, xe := adapter.ParseConfig(cfgRaw)
	if xe != nil {
		t.Fatalf("skeleton config invalid: %v", xe)
	}
	for _, chk := range cfg.Checks {
		if chk.ID == "root-gofmt" || (chk.Argv != nil && chk.Report != nil) {
			t.Fatalf("empty Go skeleton must not generate/authorize root-gofmt: %+v", cfg.Checks)
		}
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "trust.json")); !os.IsNotExist(err) {
		t.Fatal("empty Go skeleton must not write trust")
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "registry")); !os.IsNotExist(err) {
		t.Fatal("empty Go skeleton must not write registry")
	}
}

func TestR3NormalGoExplicitSkeletonAndDefaultPath(t *testing.T) {
	needGofmtInternal(t)
	// Explicit skeleton choice on a runnable Go project writes only an editable
	// config skeleton without root-gofmt authorization.
	root1, a1, env1 := newGoFormatTestAppInternal(t)
	var out bytes.Buffer
	if code := a1.RunInitInteractive(InitRequest{}, strings.NewReader("skeleton\n"), &out); code != 2 {
		t.Fatalf("explicit skeleton choice should exit 2: %d %s", code, out.String())
	}
	if !strings.Contains(out.String(), "仅生成可编辑骨架") || !strings.Contains(out.String(), "尚未就绪") {
		t.Fatalf("explicit skeleton output missing explanation: %s", out.String())
	}
	cfgRaw := mustReadFileApp(t, filepath.Join(root1, ".xmochi", "project.json"))
	cfg, xe := adapter.ParseConfig(cfgRaw)
	if xe != nil {
		t.Fatal(xe)
	}
	for _, chk := range cfg.Checks {
		if chk.ID == "root-gofmt" || (chk.Argv != nil && chk.Report != nil) {
			t.Fatalf("explicit skeleton must not write root-gofmt entry: %+v", cfg.Checks)
		}
	}
	if _, err := os.Stat(filepath.Join(env1.StateDir, "trust.json")); !os.IsNotExist(err) {
		t.Fatal("explicit skeleton must not write trust")
	}
	if _, err := os.Stat(filepath.Join(env1.StateDir, "registry")); !os.IsNotExist(err) {
		t.Fatal("explicit skeleton must not write registry")
	}
	// Default y path remains the two-command Go flow.
	root2, a2, _ := newGoFormatTestAppInternal(t)
	out.Reset()
	if code := a2.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out); code != 0 {
		t.Fatalf("default Go init failed: %d %s", code, out.String())
	}
	res := a2.RunCheck(CheckRequest{Mode: "full"})
	if res.Exit != 0 || len(res.Items) != 1 || res.Items[0].Source != "executed" || res.Items[0].ID != "root-gofmt" {
		t.Fatalf("default Go two-command path failed: %+v", res)
	}
	_ = root2
}

func TestR3InteractiveJSONProjectMetricAndScopeBinding(t *testing.T) {
	requireInternalShGit(t)
	// Normal JSON project: new trust records explicit scope + projectMetric
	// flag; changing config scope requires reauthorization, while ordinary
	// business file content changes still execute under the same authorization.
	base, _ := filepath.EvalSymlinks(t.TempDir())
	root := filepath.Join(base, "proj")
	state := filepath.Join(base, "state")
	cache := filepath.Join(base, "cache")
	writeTestFile(t, filepath.Join(root, "rules", "rule.txt"), "# rule\n", 0o644)
	writeTestFile(t, filepath.Join(root, "tools", "check.sh"), "#!/bin/sh\ncat <<'JSON'\n{\"schema\":1,\"complete\":true,\"analysis\":\"Text\",\"rule\":\"demo\",\"version\":\"1\",\"tool\":\"demo@1\",\"environment\":[],\"covered\":[\"src/a.txt\"],\"total\":0,\"findings\":[],\"metrics\":[]}\nJSON\n", 0o755)
	writeTestFile(t, filepath.Join(root, "src", "a.txt"), "hello\n", 0o644)
	writeTestFile(t, filepath.Join(root, "other", "b.txt"), "other\n", 0o644)
	makeCfg := func(scope []string) {
		cfg := map[string]any{
			"schema": 1, "project": "scope", "target": nil,
			"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
			"checks": []any{map[string]any{
				"id": "a", "module": "root", "analysis": "Text", "rule": "demo", "version": "1",
				"source": "rules/rule.txt", "required": true, "scope": scope,
				"argv": []any{"sh", "tools/check.sh"}, "inputs": []any{"tools/check.sh"},
				"report": "json-v1", "tests": false, "findingExits": []any{}, "severity": "error", "timeoutSeconds": 30,
			}},
		}
		b, _ := json.MarshalIndent(cfg, "", "  ")
		writeTestFile(t, filepath.Join(root, ".xmochi", "project.json"), string(b)+"\n", 0o644)
	}
	makeCfg([]string{"src"})
	realRoot, _ := filepath.EvalSymlinks(root)
	env := &adapter.Env{Cwd: realRoot, StateDir: state, CacheDir: cache, Clock: time.Now}
	a := New(env)
	t.Cleanup(func() {
		for _, d := range []string{state, cache} {
			_ = filepath.Walk(d, func(p string, info os.FileInfo, err error) error {
				if err == nil {
					if info.IsDir() {
						_ = os.Chmod(p, 0o700)
					} else {
						_ = os.Chmod(p, 0o600)
					}
				}
				return nil
			})
		}
	})
	var out bytes.Buffer
	if code := a.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out); code != 0 {
		t.Fatalf("JSON init failed: %d %s", code, out.String())
	}
	trustRaw := mustReadFileApp(t, filepath.Join(state, "trust.json"))
	var trustDoc map[string]any
	if err := json.Unmarshal(trustRaw, &trustDoc); err != nil {
		t.Fatal(err)
	}
	chk := trustDoc["projects"].(map[string]any)["scope"].(map[string]any)["checks"].(map[string]any)["a"].(map[string]any)
	if _, ok := chk["projectMetric"]; !ok || chk["projectMetric"] != false {
		t.Fatalf("new JSON trust must explicitly store projectMetric flag: %v", chk)
	}
	scopeAny, ok := chk["scope"].([]any)
	if !ok || len(scopeAny) != 1 || scopeAny[0] != "src" {
		t.Fatalf("new JSON trust must explicitly store scope: %v", chk)
	}
	if res := a.RunCheck(CheckRequest{Mode: "full"}); res.Exit != 0 || res.Items[0].Source != "executed" {
		t.Fatalf("initial JSON check failed: %+v", res)
	}
	// Ordinary business file content change must execute under the same auth.
	writeTestFile(t, filepath.Join(root, "src", "a.txt"), "hello changed\n", 0o644)
	if res := a.RunCheck(CheckRequest{Mode: "full"}); res.Exit != 0 || res.Items[0].Source != "executed" {
		t.Fatalf("business file content change should still execute: %+v", res)
	}
	// Scope drift in config must invalidate the trusted command.
	makeCfg([]string{"other"})
	if res := a.RunCheck(CheckRequest{Mode: "full"}); res.Exit != 2 || res.Items[0].Reason == nil || *res.Items[0].Reason != "untrusted_command" {
		t.Fatalf("config scope drift must be rejected: %+v", res.Items)
	}

	// projectMetric + empty scope new binding persists scope [] and flag true.
	metricBase, _ := filepath.EvalSymlinks(t.TempDir())
	metricRoot := filepath.Join(metricBase, "metric")
	metricState := filepath.Join(metricBase, "state")
	metricCache := filepath.Join(metricBase, "cache")
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 required for metric fixture")
	}
	writeTestFile(t, filepath.Join(metricRoot, "tools", "metric.py"), "import json\nprint(json.dumps({\"schema\":1,\"complete\":True,\"analysis\":\"M\",\"rule\":\"cov\",\"version\":\"1\",\"tool\":\"metric@1\",\"environment\":[],\"covered\":[],\"total\":0,\"findings\":[],\"metrics\":[{\"name\":\"coverage\",\"value\":85,\"unit\":\"%\",\"source\":None}]}))\n", 0o644)
	metricCfg := map[string]any{
		"schema": 1, "project": "metric", "target": nil,
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
		"checks": []any{map[string]any{
			"id": "coverage", "module": "root", "analysis": "M", "rule": "cov", "version": "1",
			"required": true, "scope": []any{}, "argv": []any{py, "tools/metric.py"}, "inputs": []any{},
			"report": "json-v1", "tests": false, "findingExits": []any{}, "severity": "error", "timeoutSeconds": 30,
			"projectMetric": true,
			"metrics":       []any{map[string]any{"name": "coverage", "required": true, "unit": "%", "op": "gte", "limit": "80"}},
		}},
	}
	mb, _ := json.MarshalIndent(metricCfg, "", "  ")
	writeTestFile(t, filepath.Join(metricRoot, ".xmochi", "project.json"), string(mb)+"\n", 0o644)
	realMetric, _ := filepath.EvalSymlinks(metricRoot)
	ma := New(&adapter.Env{Cwd: realMetric, StateDir: metricState, CacheDir: metricCache, Clock: time.Now})
	t.Cleanup(func() {
		for _, d := range []string{metricState, metricCache} {
			_ = filepath.Walk(d, func(p string, info os.FileInfo, err error) error {
				if err == nil {
					if info.IsDir() {
						_ = os.Chmod(p, 0o700)
					} else {
						_ = os.Chmod(p, 0o600)
					}
				}
				return nil
			})
		}
	})
	out.Reset()
	if code := ma.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out); code != 0 {
		t.Fatalf("projectMetric init failed: %d %s", code, out.String())
	}
	mraw := mustReadFileApp(t, filepath.Join(metricState, "trust.json"))
	var mdoc map[string]any
	if err := json.Unmarshal(mraw, &mdoc); err != nil {
		t.Fatal(err)
	}
	mc := mdoc["projects"].(map[string]any)["metric"].(map[string]any)["checks"].(map[string]any)["coverage"].(map[string]any)
	if mc["projectMetric"] != true {
		t.Fatalf("projectMetric trust flag missing: %v", mc)
	}
	if sc, ok := mc["scope"].([]any); !ok || len(sc) != 0 {
		t.Fatalf("projectMetric trust must explicitly store empty scope: %v", mc)
	}
	if res := ma.RunCheck(CheckRequest{Mode: "full"}); res.Exit != 0 || res.Items[0].Source != "executed" {
		t.Fatalf("projectMetric check failed: %+v", res)
	}
}

func TestR3ProbeRejectsGitAwareSnapshotDifference(t *testing.T) {
	requireInternalShGit(t)
	base, _ := filepath.EvalSymlinks(t.TempDir())
	root := filepath.Join(base, "proj")
	state := filepath.Join(base, "state")
	cache := filepath.Join(base, "cache")
	writeTestFile(t, filepath.Join(root, "src", "a.txt"), "hello\n", 0o644)
	writeTestFile(t, filepath.Join(root, "rules", "rule.txt"), "# rule\n", 0o644)
	writeTestFile(t, filepath.Join(root, ".gitignore"), "tools/check.sh\n", 0o644)
	marker := filepath.Join(base, "executed.marker")
	writeTestFile(t, filepath.Join(root, "tools", "check.sh"), "#!/bin/sh\necho run >> "+marker+"\nprintf '%s\\n' '{\"schema\":1,\"complete\":true,\"analysis\":\"Text\",\"rule\":\"demo\",\"version\":\"1\",\"tool\":\"demo@1\",\"environment\":[],\"covered\":[\"src/a.txt\"],\"total\":0,\"findings\":[],\"metrics\":[]}'\n", 0o755)
	cfg := map[string]any{
		"schema": 1, "project": "probe", "target": nil,
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
		"checks": []any{map[string]any{
			"id": "a", "module": "root", "analysis": "Text", "rule": "demo", "version": "1",
			"source": "rules/rule.txt", "required": true, "scope": []any{"src"},
			"argv": []any{"sh", "tools/check.sh"}, "inputs": []any{"tools/check.sh"},
			"report": "json-v1", "tests": false, "findingExits": []any{}, "severity": "error", "timeoutSeconds": 30,
		}},
	}
	cb, _ := json.MarshalIndent(cfg, "", "  ")
	writeTestFile(t, filepath.Join(root, ".xmochi", "project.json"), string(cb)+"\n", 0o644)
	cmd := exec.Command("git", "init", "-q", "--template=")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	realRoot, _ := filepath.EvalSymlinks(root)
	env := &adapter.Env{Cwd: realRoot, StateDir: state, CacheDir: cache, Clock: time.Now}
	a := New(env)
	t.Cleanup(func() {
		for _, d := range []string{state, cache} {
			_ = filepath.Walk(d, func(p string, info os.FileInfo, err error) error {
				if err == nil {
					if info.IsDir() {
						_ = os.Chmod(p, 0o700)
					} else {
						_ = os.Chmod(p, 0o600)
					}
				}
				return nil
			})
		}
	})
	var out bytes.Buffer
	if code := a.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out); code != 2 || !strings.Contains(out.String(), "plan_mismatch") {
		t.Fatalf("probe must reject Git-aware snapshot differing from static review: code=%d out=%s", code, out.String())
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("probe command must not execute when actual snapshot differs from reviewed static contents")
	}
	if _, err := os.Stat(filepath.Join(state, "trust.json")); !os.IsNotExist(err) {
		t.Fatal("plan_mismatch probe must not write trust")
	}
	if _, err := os.Stat(filepath.Join(state, "registry")); !os.IsNotExist(err) {
		t.Fatal("plan_mismatch probe must not write registry")
	}
	_ = core.GoFormatReport
}

func TestR3MissingRegistrationRebuildPreservesHistoryGeneration(t *testing.T) {
	needGofmtInternal(t)
	root, a, env := newGoFormatTestAppInternal(t)
	fixOut := &bytes.Buffer{}
	if code := a.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), fixOut); code != 0 {
		t.Fatalf("init failed: %d %s", code, fixOut.String())
	}
	first := a.RunCheck(CheckRequest{Mode: "full"})
	if first.Exit != 0 || len(first.Items) != 1 || first.Items[0].Source != "executed" {
		t.Fatalf("seed check failed: %+v", first)
	}
	regPath := filepath.Join(env.StateDir, "registry", filepath.Base(root), "local-runner.json")
	reg, xe := adapter.ParseRegistration(mustReadFileApp(t, regPath))
	if xe != nil || reg.Generation != 1 || len(reg.RevokedRuns) != 0 {
		t.Fatalf("genuine first registration should be generation 1 empty revoked: %v %+v", xe, reg)
	}
	if err := os.Remove(regPath); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if code := a.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out); code != 0 {
		t.Fatalf("missing-registry repair failed: %d %s", code, out.String())
	}
	regAfter, rxe := adapter.ParseRegistration(mustReadFileApp(t, regPath))
	if rxe != nil {
		t.Fatal(rxe)
	}
	if regAfter.Generation <= 1 || len(regAfter.RevokedRuns) == 0 {
		t.Fatalf("missing registry with sealed history must use non-reusable generation and preserve revocation evidence: %+v", regAfter)
	}
	foundRun := false
	for _, r := range regAfter.RevokedRuns {
		if r == first.Run {
			foundRun = true
		}
	}
	if !foundRun {
		t.Fatalf("history run %s not preserved in revokedRuns: %+v", first.Run, regAfter.RevokedRuns)
	}
	second := a.RunCheck(CheckRequest{Mode: "full"})
	if second.Exit != 0 || len(second.Items) != 1 || second.Items[0].Source != "executed" {
		t.Fatalf("old generation receipt must not be reused; new check should execute: %+v", second)
	}
	if regNow, _ := adapter.ParseRegistration(mustReadFileApp(t, regPath)); regNow.Generation != regAfter.Generation {
		t.Fatalf("new execution should seal under rebuilt generation: %+v", regNow)
	}
	// Corrupt sealed history must refuse automatic rebuild rather than reset.
	if err := os.Remove(regPath); err != nil {
		t.Fatal(err)
	}
	_ = filepath.Walk(filepath.Join(env.StateDir, "sealed"), func(p string, info os.FileInfo, err error) error {
		if err == nil {
			if info.IsDir() {
				_ = os.Chmod(p, 0o700)
			} else {
				_ = os.Chmod(p, 0o600)
			}
		}
		return nil
	})
	sealedReceipt := filepath.Join(env.StateDir, "sealed", filepath.Base(root), "local-runner", first.Run, "root-gofmt", "receipt.json")
	writeTestFile(t, sealedReceipt, "{}\n", 0o600)
	out.Reset()
	if code := a.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out); code != 2 || !strings.Contains(out.String(), "registration_conflict") {
		t.Fatalf("corrupt sealed history must refuse rebuild: code=%d out=%s", code, out.String())
	}
	if _, err := os.Stat(regPath); !os.IsNotExist(err) {
		t.Fatal("corrupt history rebuild must not create registry")
	}
}

func TestR3PreviewAndRecoveryJournalReadOnlyAndConflict(t *testing.T) {
	needGofmtInternal(t)
	// Simulate crash leaving partial config/registry/trust plus journal.
	root, a, env := newGoFormatTestAppInternal(t)
	initInteractiveCommitCrashHook = func(rel string) bool { return rel == "trust.json" }
	var out bytes.Buffer
	func() {
		defer func() { _ = recover() }()
		_ = a.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out)
	}()
	initInteractiveCommitCrashHook = nil
	t.Cleanup(func() {
		initInteractiveCommitCrashHook = nil
		initInteractiveAfterWriteHook = nil
	})
	cfgPath := filepath.Join(root, ".xmochi", "project.json")
	journalPath := filepath.Join(env.StateDir, "init-transaction.json")
	beforeCfg := mustReadFileApp(t, cfgPath)
	beforeJournal := mustReadFileApp(t, journalPath)
	trustPath := filepath.Join(env.StateDir, "trust.json")
	beforeTrust := mustReadFileApp(t, trustPath)

	// Default preview / JSON preview must be read-only and report recovery hint.
	prev := a.RunInit(InitRequest{ProjectSet: true, ProjectID: filepath.Base(root)})
	if prev.Exit != 2 || len(prev.Reasons) == 0 || prev.Reasons[0] != "state_busy" || len(prev.Gaps) == 0 ||
		!strings.Contains(prev.Gaps[0].Next, "--recover") {
		t.Fatalf("preview with pending journal must report state_busy + recovery next: %+v", prev)
	}
	if !bytes.Equal(beforeCfg, mustReadFileApp(t, cfgPath)) || !bytes.Equal(beforeJournal, mustReadFileApp(t, journalPath)) || !bytes.Equal(beforeTrust, mustReadFileApp(t, trustPath)) {
		t.Fatal("preview with pending journal must not write/recover any target or journal")
	}
	// Interactive decline/EOF must also be read-only.
	for _, input := range []string{"n\n", ""} {
		out.Reset()
		if code := a.RunInitInteractive(InitRequest{}, strings.NewReader(input), &out); code != 2 || !strings.Contains(out.String(), "待恢复") {
			t.Fatalf("interactive journal decline/EOF wrong: code=%d out=%s", code, out.String())
		}
		if !bytes.Equal(beforeCfg, mustReadFileApp(t, cfgPath)) || !bytes.Equal(beforeJournal, mustReadFileApp(t, journalPath)) || !bytes.Equal(beforeTrust, mustReadFileApp(t, trustPath)) {
			t.Fatalf("interactive decline/EOF must not write/recover journal state: input=%q", input)
		}
	}
	// Legacy apply against pending journal must not overwrite or auto-recover.
	apply := a.RunInit(InitRequest{ProjectSet: true, ProjectID: filepath.Base(root), ApplyDigest: "ignored"})
	if apply.Exit != 2 || len(apply.Reasons) == 0 || apply.Reasons[0] != "state_busy" || !bytes.Equal(beforeCfg, mustReadFileApp(t, cfgPath)) || !bytes.Equal(beforeJournal, mustReadFileApp(t, journalPath)) {
		t.Fatalf("legacy apply with pending journal must fail closed read-only: %+v", apply)
	}
	// External modification makes recovery conflict, preserves journal and the
	// external bytes.
	externalCfg := append([]byte{}, beforeCfg...)
	externalCfg = append(externalCfg, []byte("\n   \n")...)
	writeTestFile(t, cfgPath, string(externalCfg), 0o644)
	rec := a.RunInit(InitRequest{Recover: true})
	if rec.Exit != 2 || len(rec.Reasons) == 0 || rec.Reasons[0] != "rollback_conflict" {
		t.Fatalf("externally modified target must make recovery conflict: %+v", rec)
	}
	if !bytes.Equal(externalCfg, mustReadFileApp(t, cfgPath)) {
		t.Fatal("recovery conflict must not overwrite externally modified config")
	}
	if _, err := os.Stat(journalPath); err != nil {
		t.Fatalf("recovery conflict must retain journal: %v", err)
	}
	// Restore transaction-written bytes and recover explicitly.
	writeTestFile(t, cfgPath, string(beforeCfg), 0o644)
	rec = a.RunInit(InitRequest{Recover: true})
	if rec.Exit != 0 || !rec.Recovered {
		t.Fatalf("explicit recover should succeed after matching transaction bytes: %+v", rec)
	}
	if _, err := os.Stat(journalPath); !os.IsNotExist(err) {
		t.Fatalf("recovery should remove journal: %v", err)
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("recovery should remove newly created config: %v", err)
	}
	if _, err := os.Stat(trustPath); !os.IsNotExist(err) {
		t.Fatalf("recovery should remove newly created trust: %v", err)
	}

	// Interactive explicit recovery consent path.
	root2, a2, env2 := newGoFormatTestAppInternal(t)
	initInteractiveCommitCrashHook = func(rel string) bool { return rel == "registry/" || strings.HasPrefix(rel, "registry/") }
	func() {
		defer func() { _ = recover() }()
		_ = a2.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out)
	}()
	initInteractiveCommitCrashHook = nil
	if _, err := os.Stat(filepath.Join(env2.StateDir, "init-transaction.json")); err != nil {
		t.Fatalf("second crash should leave journal: %v", err)
	}
	out.Reset()
	if code := a2.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out); code != 0 || !strings.Contains(out.String(), "已恢复") {
		t.Fatalf("interactive recovery consent failed: code=%d out=%s", code, out.String())
	}
	if _, err := os.Stat(filepath.Join(env2.StateDir, "init-transaction.json")); !os.IsNotExist(err) {
		t.Fatalf("interactive recovery should remove journal: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root2, ".xmochi", "project.json")); !os.IsNotExist(err) {
		t.Fatalf("interactive recovery should restore absent config: %v", err)
	}
}

func TestR3LegacyApplyUsesSharedStateLock(t *testing.T) {
	needGofmtInternal(t)
	root, a, env := newGoFormatTestAppInternal(t)
	writeTestFile(t, filepath.Join(env.StateDir, "trust.json"), `{"schema":1,"projects":{}}`+"\n", 0o600)
	prev := a.RunInit(InitRequest{ProjectSet: true, ProjectID: filepath.Base(root)})
	if prev.PlanDigest == nil {
		t.Fatalf("preview failed: %+v", prev)
	}
	unlock, lerr := a.acquireStateSessionLock()
	if lerr != nil {
		t.Fatalf("acquire shared state root lock: %v", lerr)
	}
	applyDone := make(chan core.InitOutput, 1)
	interDone := make(chan int, 1)
	var interOut bytes.Buffer
	go func() {
		applyDone <- a.RunInit(InitRequest{ProjectSet: true, ProjectID: filepath.Base(root), ApplyDigest: *prev.PlanDigest})
	}()
	go func() {
		interDone <- a.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: filepath.Base(root)}, strings.NewReader("y\n"), &interOut)
	}()
	select {
	case res := <-applyDone:
		if res.Exit != 2 || len(res.Reasons) == 0 || (res.Reasons[0] != "state_busy" && res.Reasons[0] != "lock_busy") || res.Applied {
			unlock()
			t.Fatalf("legacy apply must fail closed while state root locked: %+v", res)
		}
	case <-time.After(5 * time.Second):
		unlock()
		t.Fatal("legacy apply did not fail fast while locked")
	}
	select {
	case code := <-interDone:
		if code != 2 {
			unlock()
			t.Fatalf("interactive init must fail closed while state root locked: %d %s", code, interOut.String())
		}
	case <-time.After(5 * time.Second):
		unlock()
		t.Fatal("interactive init did not fail fast while locked")
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi", "project.json")); !os.IsNotExist(err) {
		unlock()
		t.Fatal("locked apply/interactive must not write config")
	}
	unlock()
	res := a.RunInit(InitRequest{ProjectSet: true, ProjectID: filepath.Base(root), ApplyDigest: *prev.PlanDigest})
	if res.Exit != 2 || !res.Applied || len(res.Reasons) == 0 || res.Reasons[0] != "missing_entry" {
		t.Fatalf("legacy apply after lock release should keep v0.3.0 behavior: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "trust.json")); err != nil {
		t.Fatalf("legacy apply should not delete protected trust: %v", err)
	}
	var trustDoc map[string]any
	if err := json.Unmarshal(mustReadFileApp(t, filepath.Join(env.StateDir, "trust.json")), &trustDoc); err != nil {
		t.Fatal(err)
	}
	if projects, _ := trustDoc["projects"].(map[string]any); len(projects) != 0 {
		t.Fatalf("legacy apply must not write trust for current project: %v", projects)
	}
}

func mustReadFileString(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestR3ConcurrentLegacyApplyAndInteractiveInit(t *testing.T) {
	needGofmtInternal(t)
	root, a, env := newGoFormatTestAppInternal(t)
	prev := a.RunInit(InitRequest{ProjectSet: true, ProjectID: filepath.Base(root)})
	if prev.PlanDigest == nil {
		t.Fatalf("preview failed: %+v", prev)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	initInteractiveAfterWriteHook = func(rel string) error {
		if strings.HasPrefix(rel, "registry/") {
			once.Do(func() { close(entered) })
			<-release
		}
		return nil
	}
	t.Cleanup(func() { initInteractiveAfterWriteHook = nil })
	var interOut bytes.Buffer
	interDone := make(chan int, 1)
	go func() {
		interDone <- a.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: filepath.Base(root)}, strings.NewReader("y\n"), &interOut)
	}()
	select {
	case <-entered:
	case <-time.After(8 * time.Second):
		t.Fatalf("interactive init did not hold shared state root lock: %s", interOut.String())
	}
	// Legacy apply attempted while interactive transaction holds exclusive lock
	// and journal: must not overwrite config or auto-recover.
	res := a.RunInit(InitRequest{ProjectSet: true, ProjectID: filepath.Base(root), ApplyDigest: *prev.PlanDigest})
	if res.Exit != 2 || len(res.Reasons) == 0 || (res.Reasons[0] != "state_busy" && res.Reasons[0] != "lock_busy") || res.Applied {
		close(release)
		t.Fatalf("legacy apply during interactive transaction must fail closed: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "init-transaction.json")); err != nil {
		close(release)
		t.Fatalf("legacy apply must not remove active journal: %v", err)
	}
	close(release)
	select {
	case code := <-interDone:
		if code != 0 {
			t.Fatalf("interactive init should complete after legacy apply conflict: %d %s", code, interOut.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("interactive init did not finish")
	}
	cfg, xe := adapter.ParseConfig(mustReadFileApp(t, filepath.Join(root, ".xmochi", "project.json")))
	if xe != nil || len(cfg.Checks) != 1 || cfg.Checks[0].ID != "root-gofmt" || cfg.Checks[0].Argv == nil {
		t.Fatalf("legacy apply must not overwrite interactive config: %v %+v", xe, cfg)
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "trust.json")); err != nil {
		t.Fatalf("interactive trust missing: %v", err)
	}
}
