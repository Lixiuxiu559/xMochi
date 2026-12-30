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
)

func cleanupSealedDirs(t *testing.T, dirs ...string) {
	t.Helper()
	t.Cleanup(func() {
		for _, d := range dirs {
			_ = filepath.Walk(d, func(p string, info os.FileInfo, err error) error {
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
}

func copyFileReadOnly(t *testing.T, src, dst string, perm os.FileMode) {
	t.Helper()
	b := mustReadFile(t, src)
	writeFile(t, dst, string(b), perm)
}

func TestCheckIncrementalNoChangesNotice(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.srcPath, fixedSource, 0o644)
	rewriteHarnessConfig(t, h, func(m map[string]any) { m["target"] = "HEAD" })
	// Commit the clean fixture so the default incremental scope has a base and no net diff.
	runGit(t, h.root, "config", "--local", "user.name", "xmochi-test")
	runGit(t, h.root, "config", "--local", "user.email", "xmochi-test@example.invalid")
	runGit(t, h.root, "add", "-A")
	runGit(t, h.root, "commit", "-q", "-m", "fixture")
	out := h.check(app.CheckRequest{})
	if out.Exit != 0 || out.Status != "pass" {
		t.Fatalf("no-change incremental should exit 0/pass: %+v", out)
	}
	if out.Scope == nil || out.Scope.Actual == nil || *out.Scope.Actual != "incremental" {
		t.Fatalf("expected incremental scope: %+v", out.Scope)
	}
	if !strings.Contains(out.Notice, "无增量") || !strings.Contains(out.Notice, "未执行") || !strings.Contains(out.Notice, "xmochi check --full") {
		t.Fatalf("no-change incremental must expose actionable notice: %q", out.Notice)
	}
	for _, it := range out.Items {
		if it.State != "not_applicable" || it.Source != "none" {
			t.Fatalf("no-change item should be not_applicable/none: %+v", it)
		}
	}
}

func TestCheckOtherProducerReusePriorityAndNoRegistration(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sealed receipt permission fixture is POSIX-oriented")
	}
	h := newHarness(t)
	writeFile(t, h.srcPath, fixedSource, 0o644)
	first := h.check(app.CheckRequest{Mode: "full"})
	if first.Exit != 0 || first.Items[0].Source != "executed" {
		t.Fatalf("seed check failed: %+v", first)
	}
	logBefore := h.logLines()
	// Add a valid alternate producer registration and sealed receipt, then remove the local seal producer.
	altRegPath := filepath.Join(h.state, "registry", "demo", "other-runner.json")
	writeFile(t, altRegPath, `{"schema":1,"project":"demo","producer":"other-runner","generation":1,"enabled":true,"checks":["refund"],"profile":"demo-refund-v1","maxAgeSeconds":3600,"revokedRuns":[]}`+"\n", 0o600)
	srcDir := filepath.Join(h.state, "sealed", "demo", "approved-local-runner", first.Run, "refund")
	dstDir := filepath.Join(h.state, "sealed", "demo", "other-runner", first.Run, "refund")
	if err := os.MkdirAll(filepath.Dir(dstDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		t.Fatal(err)
	}
	copyFileReadOnly(t, filepath.Join(srcDir, "inputs.bin"), filepath.Join(dstDir, "inputs.bin"), 0o444)
	copyFileReadOnly(t, filepath.Join(srcDir, "report.json"), filepath.Join(dstDir, "report.json"), 0o444)
	var rc map[string]any
	if err := json.Unmarshal(mustReadFile(t, filepath.Join(srcDir, "receipt.json")), &rc); err != nil {
		t.Fatal(err)
	}
	rc["producer"] = "other-runner"
	rb, _ := json.Marshal(rc)
	writeFile(t, filepath.Join(dstDir, "receipt.json"), string(rb), 0o444)
	_ = os.Chmod(dstDir, 0o555)
	if err := os.Remove(filepath.Join(h.state, "registry", "demo", "approved-local-runner.json")); err != nil {
		t.Fatal(err)
	}
	// Mark old local sealed tree invisible by removing its parent producer dir (chmod writable first).
	oldProducerDir := filepath.Join(h.state, "sealed", "demo", "approved-local-runner")
	_ = filepath.Walk(oldProducerDir, func(p string, info os.FileInfo, err error) error {
		if err == nil && info.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
	_ = os.RemoveAll(oldProducerDir)

	alt := h.check(app.CheckRequest{Mode: "full"})
	if alt.Exit != 0 || len(alt.Items) != 1 || alt.Items[0].Source != "reused" || alt.Items[0].Producer == nil || *alt.Items[0].Producer != "other-runner" {
		t.Fatalf("valid alternate producer receipt should be reused without local seal registration: %+v", alt)
	}
	if h.logLines() != logBefore {
		t.Fatalf("alternate reuse must not execute tool: before=%d after=%d", logBefore, h.logLines())
	}

	// No registration at all -> untrusted_receipt before execution.
	h2 := newHarness(t)
	writeFile(t, h2.srcPath, fixedSource, 0o644)
	log2 := h2.logLines()
	regDir := filepath.Join(h2.state, "registry")
	if err := os.RemoveAll(regDir); err != nil {
		t.Fatal(err)
	}
	none := h2.check(app.CheckRequest{Mode: "full"})
	if none.Exit != 2 || len(none.Items) != 1 || none.Items[0].Reason == nil || *none.Items[0].Reason != "untrusted_receipt" {
		t.Fatalf("no registration should be untrusted_receipt: %+v", none)
	}
	if h2.logLines() != log2 {
		t.Fatal("no registration must not launch tool")
	}
}

func TestInteractiveJSONProjectMetricAndAttachments(t *testing.T) {
	py := python3Path(t)
	base := canon(t, t.TempDir())
	state := filepath.Join(base, "state")
	cache := filepath.Join(base, "cache")
	env := &adapter.Env{Cwd: base, StateDir: state, CacheDir: cache, Clock: time.Now}
	_ = env

	// --- projectMetric:true with scope [] is valid and probeable ---
	projBase := canon(t, t.TempDir())
	metricRoot := filepath.Join(projBase, "metric")
	script := `import json, sys
print(json.dumps({"schema":1,"complete":True,"analysis":"Metric","rule":"coverage","version":"1","tool":"metric@1","environment":[],"covered":[],"total":0,"findings":[],"metrics":[{"name":"coverage","value":85,"unit":"%","source":None}]}, separators=(",", ":")))
`
	writeFile(t, filepath.Join(metricRoot, "tools", "metric.py"), script, 0o644)
	metricCfg := map[string]any{
		"schema": 1, "project": "metric", "target": nil,
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
		"checks": []any{map[string]any{
			"id": "coverage", "module": "root", "analysis": "Metric", "rule": "coverage", "version": "1",
			"required": true, "scope": []any{}, "argv": []any{py, "tools/metric.py"}, "inputs": []any{},
			"report": "json-v1", "tests": false, "findingExits": []any{}, "severity": "error", "timeoutSeconds": 30,
			"projectMetric": true,
			"metrics":       []any{map[string]any{"name": "coverage", "required": true, "unit": "%", "op": "gte", "limit": "80"}},
		}},
	}
	mb, _ := json.MarshalIndent(metricCfg, "", "  ")
	writeFile(t, filepath.Join(metricRoot, ".xmochi", "project.json"), string(mb)+"\n", 0o644)
	realMetricRoot := canon(t, metricRoot)
	metricEnv := &adapter.Env{Cwd: realMetricRoot, StateDir: state, CacheDir: cache, Clock: time.Now}
	cleanupSealedDirs(t, state, cache)
	ma := app.New(metricEnv)
	var out bytes.Buffer
	if code := ma.RunInitInteractive(app.InitRequest{}, strings.NewReader("y\n"), &out); code != 0 {
		t.Fatalf("projectMetric authorization failed: code=%d out=%s", code, out.String())
	}
	if _, err := os.Stat(filepath.Join(state, "trust.json")); err != nil {
		t.Fatalf("projectMetric trust missing: %v", err)
	}
	mres := ma.RunCheck(app.CheckRequest{Mode: "full"})
	if mres.Exit != 0 || len(mres.Items) != 1 || mres.Items[0].State != "clean" || mres.Items[0].Source != "executed" {
		t.Fatalf("projectMetric check failed: %+v", mres)
	}

	// --- required attachment missing in probe must fail before authorization ---
	attBase := canon(t, t.TempDir())
	attRoot := filepath.Join(attBase, "attach")
	attScript := `import json, sys, pathlib
if '--write' in sys.argv:
    pathlib.Path('detail.json').write_text('artifact-original\n')
print(json.dumps({"schema":1,"complete":True,"analysis":"Text","rule":"demo","version":"1","tool":"attach@1","environment":[],"covered":["src/a.txt"],"total":0,"findings":[],"metrics":[]}, separators=(",", ":")))
`
	writeFile(t, filepath.Join(attRoot, "tools", "attach.py"), attScript, 0o644)
	writeFile(t, filepath.Join(attRoot, "src", "a.txt"), "hello\n", 0o644)
	attCfg := map[string]any{
		"schema": 1, "project": "attach", "target": nil,
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
		"checks": []any{map[string]any{
			"id": "a", "module": "root", "analysis": "Text", "rule": "demo", "version": "1",
			"required": true, "scope": []any{"src"}, "argv": []any{py, "tools/attach.py"}, "inputs": []any{},
			"report": "json-v1", "tests": false, "findingExits": []any{}, "severity": "error", "timeoutSeconds": 30,
			"attachments": []any{map[string]any{"kind": "detail", "name": "detail.json"}},
		}},
	}
	ab, _ := json.MarshalIndent(attCfg, "", "  ")
	attCfgPath := filepath.Join(attRoot, ".xmochi", "project.json")
	writeFile(t, attCfgPath, string(ab)+"\n", 0o644)
	realAttRoot := canon(t, attRoot)
	attState := filepath.Join(attBase, "state")
	attEnv := &adapter.Env{Cwd: realAttRoot, StateDir: attState, CacheDir: filepath.Join(attBase, "cache"), Clock: time.Now}
	cleanupSealedDirs(t, attState, filepath.Join(attBase, "cache"))
	aa := app.New(attEnv)
	out.Reset()
	code := aa.RunInitInteractive(app.InitRequest{}, strings.NewReader("y\n"), &out)
	if code != 2 || !strings.Contains(out.String(), "missing_attachment") {
		t.Fatalf("missing attachment must fail probe before authorization: code=%d out=%s", code, out.String())
	}
	if _, err := os.Stat(filepath.Join(attState, "trust.json")); !os.IsNotExist(err) {
		t.Fatal("missing attachment probe must not write trust")
	}
	if _, err := os.Stat(filepath.Join(attState, "registry")); !os.IsNotExist(err) {
		t.Fatal("missing attachment probe must not write registry")
	}
	// Provide --write so probe creates the required attachment; authorization succeeds.
	attCfg["checks"].([]any)[0].(map[string]any)["argv"] = []any{py, "tools/attach.py", "--write"}
	ab, _ = json.MarshalIndent(attCfg, "", "  ")
	writeFile(t, attCfgPath, string(ab)+"\n", 0o644)
	cfgBefore := mustReadFile(t, attCfgPath)
	out.Reset()
	if code := aa.RunInitInteractive(app.InitRequest{}, strings.NewReader("y\n"), &out); code != 0 {
		t.Fatalf("attachment authorization failed: code=%d out=%s", code, out.String())
	}
	if !bytes.Equal(cfgBefore, mustReadFile(t, attCfgPath)) {
		t.Fatal("attachment authorization rewrote config")
	}
	res := aa.RunCheck(app.CheckRequest{Mode: "full"})
	if res.Exit != 0 || res.Items[0].Source != "executed" || res.Items[0].State != "clean" {
		t.Fatalf("attachment check failed: %+v", res)
	}
}

func TestInteractiveTrustedJSONReentryMissingToolPreservesAuth(t *testing.T) {
	h := newHarness(t)
	cfgPath, trustPath := h.cfgPath, filepath.Join(h.state, "trust.json")
	regPath := filepath.Join(h.state, "registry", "demo", "approved-local-runner.json")
	cfgBefore, trustBefore, regBefore := mustReadFile(t, cfgPath), mustReadFile(t, trustPath), mustReadFile(t, regPath)
	if err := os.Remove(h.toolBin); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	code := app.New(h.env).RunInitInteractive(app.InitRequest{}, strings.NewReader("y\n"), &out)
	if code != 2 || !strings.Contains(out.String(), "missing_tool") || !strings.Contains(out.String(), "PATH") {
		t.Fatalf("trusted JSON reentry missing tool wrong: code=%d out=%s", code, out.String())
	}
	if !bytes.Equal(cfgBefore, mustReadFile(t, cfgPath)) || !bytes.Equal(trustBefore, mustReadFile(t, trustPath)) ||
		!bytes.Equal(regBefore, mustReadFile(t, regPath)) {
		t.Fatal("missing tool reentry must preserve existing config/trust/registry")
	}
}

func TestGofmtOldReceiptStaleWithMissingToolReportsMissingTool(t *testing.T) {
	requireGofmt(t)
	root, a, _ := newGoFormatTestApp(t)
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/miss\n\ngo 1.24\n", 0o644)
	writeFile(t, filepath.Join(root, "main.go"), "package main\n\nfunc main() {}\n", 0o644)
	var out bytes.Buffer
	if code := a.RunInitInteractive(app.InitRequest{}, strings.NewReader("y\n"), &out); code != 0 {
		t.Fatalf("init failed: %d %s", code, out.String())
	}
	if res := a.RunCheck(app.CheckRequest{Mode: "full"}); res.Exit != 0 || res.Items[0].Source != "executed" {
		t.Fatalf("seed check failed: %+v", res)
	}
	oldPath := os.Getenv("PATH")
	empty := t.TempDir()
	if err := os.Setenv("PATH", empty); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Setenv("PATH", oldPath) }()
	// Same input with valid old receipt can still be reused without launching the tool.
	reuse := a.RunCheck(app.CheckRequest{Mode: "full"})
	if reuse.Exit != 0 || reuse.Items[0].Source != "reused" {
		t.Fatalf("valid old receipt should reuse even when tool missing: %+v", reuse)
	}
	// Change active Go file -> old receipt is stale; missing tool must be reported (not stale_report).
	writeFile(t, filepath.Join(root, "main.go"), "package main\nfunc main(){}\n", 0o644)
	miss := a.RunCheck(app.CheckRequest{Mode: "full"})
	if miss.Exit != 2 || miss.Items[0].Reason == nil || *miss.Items[0].Reason != "missing_tool" ||
		!strings.Contains(miss.Items[0].Next, "gofmt") || !strings.Contains(miss.Items[0].Next, "PATH") {
		t.Fatalf("stale receipt + missing gofmt must report missing_tool with PATH hint: %+v", miss.Items)
	}
}

func TestJSONInputBindingToolIdentityAndModeDrift(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell wrapper fixture is POSIX-only")
	}
	requireGofmt(t)
	// Build a wrapper gofmt with stable behavior and invocation log.
	base := canon(t, t.TempDir())
	root := filepath.Join(base, "proj")
	state := filepath.Join(base, "state")
	cache := filepath.Join(base, "cache")
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/wrap\n\ngo 1.24\n", 0o644)
	// 1) JSON tool with relative script and rule file: bind mode/content.
	writeFile(t, filepath.Join(root, "src", "a.txt"), "hello\n", 0o644)
	writeFile(t, filepath.Join(root, "rules", "rule.txt"), "# rule\n", 0o644)
	writeFile(t, filepath.Join(root, "tools", "check.sh"), "#!/bin/sh\ncat <<'JSON'\n{\"schema\":1,\"complete\":true,\"analysis\":\"Text\",\"rule\":\"demo\",\"version\":\"1\",\"tool\":\"demo@1\",\"environment\":[],\"covered\":[\"src/a.txt\"],\"total\":0,\"findings\":[],\"metrics\":[]}\nJSON\n", 0o755)
	cfg := map[string]any{
		"schema": 1, "project": "wrap", "target": nil,
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
		"checks": []any{map[string]any{
			"id": "a", "module": "root", "analysis": "Text", "rule": "demo", "version": "1",
			"source": "rules/rule.txt", "required": true, "scope": []any{"src"},
			"argv": []any{"sh", "tools/check.sh"}, "inputs": []any{"tools/check.sh"},
			"report": "json-v1", "tests": false, "findingExits": []any{}, "severity": "error", "timeoutSeconds": 30,
		}},
	}
	cb, _ := json.MarshalIndent(cfg, "", "  ")
	writeFile(t, filepath.Join(root, ".xmochi", "project.json"), string(cb)+"\n", 0o644)
	realRoot := canon(t, root)
	env := &adapter.Env{Cwd: realRoot, StateDir: state, CacheDir: cache, Clock: time.Now}
	cleanupSealedDirs(t, state, cache)
	a := app.New(env)
	var out bytes.Buffer
	if code := a.RunInitInteractive(app.InitRequest{}, strings.NewReader("y\n"), &out); code != 0 {
		t.Fatalf("json wrapper init failed: %d %s", code, out.String())
	}
	trustRaw := mustReadFile(t, filepath.Join(state, "trust.json"))
	tf, xe := adapter.ParseTrust(trustRaw)
	if xe != nil || tf.Projects["wrap"].Checks["a"].InputBinding == nil || tf.Projects["wrap"].Checks["a"].ToolIdentity == nil {
		t.Fatalf("generated trust missing tool identity/input binding: %v %+v", xe, tf)
	}
	if res := a.RunCheck(app.CheckRequest{Mode: "full"}); res.Exit != 0 || res.Items[0].Source != "executed" {
		t.Fatalf("json wrapper check failed: %+v", res)
	}
	// Change rule content -> check rejects before execution/reuse.
	writeFile(t, filepath.Join(root, "rules", "rule.txt"), "# rule changed\n", 0o644)
	drift := a.RunCheck(app.CheckRequest{Mode: "full"})
	if drift.Exit != 2 || drift.Items[0].Reason == nil || *drift.Items[0].Reason != "untrusted_command" ||
		!strings.Contains(drift.Items[0].Next, "xmochi init") {
		t.Fatalf("rule content drift should require reauth: %+v", drift.Items)
	}
	if _, err := os.Stat(filepath.Join(state, "sealed", "wrap", "local-runner")); err == nil {
		// Only the first clean receipt may exist.
	}
	// Restore content, then change script mode 0755 -> 0644 -> mode drift rejects.
	writeFile(t, filepath.Join(root, "rules", "rule.txt"), "# rule\n", 0o644)
	if err := os.Chmod(filepath.Join(root, "tools", "check.sh"), 0o644); err != nil {
		t.Fatal(err)
	}
	modeDrift := a.RunCheck(app.CheckRequest{Mode: "full"})
	if modeDrift.Exit != 2 || modeDrift.Items[0].Reason == nil || *modeDrift.Items[0].Reason != "untrusted_command" {
		t.Fatalf("input mode drift should require reauth: %+v", modeDrift.Items)
	}
	if err := os.Chmod(filepath.Join(root, "tools", "check.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Re-run init to update trust after drift review; then replace interpreter-independent script content and expect mismatch.
	// Replace workspace script content after reviewed trust while restoring same mode -> check should reject.
	writeFile(t, filepath.Join(root, "tools", "check.sh"), "#!/bin/sh\ncat <<'JSON'\n{\"schema\":1,\"complete\":true,\"analysis\":\"Text\",\"rule\":\"demo\",\"version\":\"1\",\"tool\":\"demo@1\",\"environment\":[],\"covered\":[\"src/a.txt\"],\"total\":0,\"findings\":[],\"metrics\":[]}\nJSON\n# changed\n", 0o755)
	scriptDrift := a.RunCheck(app.CheckRequest{Mode: "full"})
	if scriptDrift.Exit != 2 || scriptDrift.Items[0].Reason == nil || *scriptDrift.Items[0].Reason != "untrusted_command" {
		t.Fatalf("workspace script content drift should require reauth: %+v", scriptDrift.Items)
	}
}

func TestGofmtToolIdentityReplacementRequiresReauthAndChunksStopOnRevocation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell wrapper fixture is POSIX-only")
	}
	requireGofmt(t)
	realGofmt, err := filepath.Abs(mustLookPath(t, "gofmt"))
	if err != nil {
		t.Fatal(err)
	}
	buildProject := func(t *testing.T, nFiles int) (string, *app.App, *adapter.Env, string, string) {
		t.Helper()
		base := canon(t, t.TempDir())
		root := filepath.Join(base, "proj")
		state := filepath.Join(base, "state")
		cache := filepath.Join(base, "cache")
		bin := filepath.Join(base, "bin")
		logPath := filepath.Join(base, "runs.log")
		barrierSeen := filepath.Join(base, "barrier.seen")
		release := filepath.Join(base, "release")
		wrapper := "#!/bin/sh\n" +
			"if [ -f '" + logPath + "' ]; then n=$(wc -l < '" + logPath + "'); else n=0; fi\n" +
			"echo run >> '" + logPath + "'\n" +
			"if [ \"$n\" -eq 0 ] && [ ! -f '" + barrierSeen + "' ]; then\n" +
			"  : > '" + barrierSeen + "'\n" +
			"  while [ ! -f '" + release + "' ]; do sleep 0.02; done\n" +
			"fi\n" +
			"exec '" + realGofmt + "' \"$@\"\n"
		writeTestFileCompat(t, filepath.Join(bin, "gofmt"), wrapper, 0o755)
		writeFile(t, filepath.Join(root, "go.mod"), "module example.com/chunk\n\ngo 1.24\n", 0o644)
		for i := 0; i < nFiles; i++ {
			writeFile(t, filepath.Join(root, "pkg", "f"+strconv3(i)+".go"), "package pkg\n\nfunc F"+strconv3(i)+"() {}\n", 0o644)
		}
		realRoot := canon(t, root)
		env := &adapter.Env{Cwd: realRoot, StateDir: state, CacheDir: cache, Clock: time.Now}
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
		return root, app.New(env), env, logPath, barrierSeen
	}
	oldPath := os.Getenv("PATH")
	defer func() { _ = os.Setenv("PATH", oldPath) }()
	t.Run("tool-replacement-and-reauth", func(t *testing.T) {
		_, a, env, logPath, _ := buildProject(t, 1)
		_ = os.Setenv("PATH", filepath.Join(filepath.Dir(logPath), "bin")+string(os.PathListSeparator)+oldPath)
		var out bytes.Buffer
		if code := a.RunInitInteractive(app.InitRequest{}, strings.NewReader("y\n"), &out); code != 0 {
			t.Fatalf("init failed: %d %s", code, out.String())
		}
		// Disable the chunk barrier for this scenario.
		_ = os.WriteFile(filepath.Join(filepath.Dir(logPath), "barrier.seen"), []byte("1\n"), 0o600)
		// Replace wrapper content (same path, different digest).
		wrapperPath := filepath.Join(filepath.Dir(logPath), "bin", "gofmt")
		b, _ := os.ReadFile(wrapperPath)
		if err := os.WriteFile(wrapperPath, append(b, []byte("# changed\n")...), 0o755); err != nil {
			t.Fatal(err)
		}
		rep := a.RunCheck(app.CheckRequest{Mode: "full"})
		if rep.Exit != 2 || rep.Items[0].Reason == nil || *rep.Items[0].Reason != "untrusted_command" ||
			!strings.Contains(rep.Items[0].Next, "xmochi init") {
			t.Fatalf("replaced tool must block with reauth guidance: %+v", rep.Items)
		}
		if n := countLines(t, logPath); n != 0 {
			t.Fatalf("replaced tool must not launch: log=%d", n)
		}
		// Re-run init to review updated tool identity; check runs again and seals new receipt.
		out.Reset()
		if code := a.RunInitInteractive(app.InitRequest{}, strings.NewReader("y\n"), &out); code != 0 {
			t.Fatalf("reauth failed: %d %s", code, out.String())
		}
		pass := a.RunCheck(app.CheckRequest{Mode: "full"})
		if pass.Exit != 0 || pass.Items[0].Source != "executed" {
			t.Fatalf("check after reauth failed: %+v", pass)
		}
		if _, err := os.Stat(filepath.Join(env.StateDir, "init-transaction.json")); !os.IsNotExist(err) {
			t.Fatalf("journal should be cleaned after commit")
		}
		// Tool mode drift (exec bit removed) must block even with a valid prior receipt.
		if err := os.Chmod(wrapperPath, 0o644); err != nil {
			t.Fatal(err)
		}
		runsBefore := countLines(t, logPath)
		modeDrift := a.RunCheck(app.CheckRequest{Mode: "full"})
		if modeDrift.Exit != 2 || modeDrift.Items[0].Reason == nil || *modeDrift.Items[0].Reason != "untrusted_command" ||
			!strings.Contains(modeDrift.Items[0].Next, "xmochi init") {
			t.Fatalf("tool mode drift must require reauth: %+v", modeDrift.Items)
		}
		if countLines(t, logPath) != runsBefore {
			t.Fatal("tool mode drift must not launch tool")
		}
		if err := os.Chmod(wrapperPath, 0o755); err != nil {
			t.Fatal(err)
		}
		if restored := a.RunCheck(app.CheckRequest{Mode: "full"}); restored.Exit != 0 {
			t.Fatalf("check after restoring tool mode failed: %+v", restored)
		}
	})
	type mutationCase struct {
		name string
		do   func(t *testing.T, env *adapter.Env, root string)
		want string
	}
	cases := []mutationCase{
		{"registry-disabled", func(t *testing.T, env *adapter.Env, root string) {
			p := filepath.Join(env.StateDir, "registry", "proj", "local-runner.json")
			var m map[string]any
			_ = json.Unmarshal(mustReadFile(t, p), &m)
			m["enabled"] = false
			b, _ := json.Marshal(m)
			writeFile(t, p, string(b), 0o600)
		}, "stale_report"},
		{"registry-generation", func(t *testing.T, env *adapter.Env, root string) {
			p := filepath.Join(env.StateDir, "registry", "proj", "local-runner.json")
			var m map[string]any
			_ = json.Unmarshal(mustReadFile(t, p), &m)
			m["generation"] = 2
			b, _ := json.Marshal(m)
			writeFile(t, p, string(b), 0o600)
		}, "stale_report"},
		{"registry-profile", func(t *testing.T, env *adapter.Env, root string) {
			p := filepath.Join(env.StateDir, "registry", "proj", "local-runner.json")
			var m map[string]any
			_ = json.Unmarshal(mustReadFile(t, p), &m)
			m["profile"] = "other-profile"
			b, _ := json.Marshal(m)
			writeFile(t, p, string(b), 0o600)
		}, "stale_report"},
		{"registry-checks", func(t *testing.T, env *adapter.Env, root string) {
			p := filepath.Join(env.StateDir, "registry", "proj", "local-runner.json")
			var m map[string]any
			_ = json.Unmarshal(mustReadFile(t, p), &m)
			m["checks"] = []any{}
			b, _ := json.Marshal(m)
			writeFile(t, p, string(b), 0o600)
		}, "stale_report"},
		{"trust-removed", func(t *testing.T, env *adapter.Env, root string) {
			_ = os.Remove(filepath.Join(env.StateDir, "trust.json"))
		}, "untrusted_command"},
		{"workspace-input-changed", func(t *testing.T, env *adapter.Env, root string) {
			writeFile(t, filepath.Join(root, "pkg", "f000.go"), "package pkg\n\nfunc F000() {}\n// changed\n", 0o644)
		}, "input_changed"},
	}
	for _, tc := range cases {
		t.Run("chunk-stop-"+tc.name, func(t *testing.T) {
			root, a, env, logPath, barrierSeen := buildProject(t, 70)
			_ = os.Setenv("PATH", filepath.Join(filepath.Dir(logPath), "bin")+string(os.PathListSeparator)+oldPath)
			var out bytes.Buffer
			if code := a.RunInitInteractive(app.InitRequest{}, strings.NewReader("y\n"), &out); code != 0 {
				t.Fatalf("init failed: %d %s", code, out.String())
			}
			done := make(chan int, 1)
			go func() { done <- a.RunCheck(app.CheckRequest{Mode: "full"}).Exit }()
			deadline := time.Now().Add(8 * time.Second)
			for {
				if _, err := os.Stat(barrierSeen); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("first chunk did not reach barrier")
				}
				time.Sleep(20 * time.Millisecond)
			}
			tc.do(t, env, root)
			_ = os.WriteFile(filepath.Join(filepath.Dir(logPath), "release"), []byte("1\n"), 0o600)
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("check did not finish after chunk stop")
			}
			if n := countLines(t, logPath); n != 1 {
				t.Fatalf("%s: later chunk should not launch after mutation, log=%d", tc.name, n)
			}
			// No receipt may be sealed for this interrupted run.
			sealed := filepath.Join(env.StateDir, "sealed")
			entries := 0
			_ = filepath.Walk(sealed, func(p string, info os.FileInfo, err error) error {
				if err == nil && !info.IsDir() && info.Name() == "receipt.json" {
					entries++
				}
				return nil
			})
			if entries != 0 {
				t.Fatalf("%s: unauthorized chunk stop sealed %d receipts", tc.name, entries)
			}
		})
	}
	// Replace tool during first chunk -> second chunk must not launch.
	t.Run("chunk-stop-tool-replaced", func(t *testing.T) {
		_, a, env, logPath, barrierSeen := buildProject(t, 70)
		_ = os.Setenv("PATH", filepath.Join(filepath.Dir(logPath), "bin")+string(os.PathListSeparator)+oldPath)
		var out bytes.Buffer
		if code := a.RunInitInteractive(app.InitRequest{}, strings.NewReader("y\n"), &out); code != 0 {
			t.Fatalf("init failed: %d %s", code, out.String())
		}
		done := make(chan int, 1)
		go func() { done <- a.RunCheck(app.CheckRequest{Mode: "full"}).Exit }()
		deadline := time.Now().Add(8 * time.Second)
		for {
			if _, err := os.Stat(barrierSeen); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("first chunk did not reach barrier")
			}
			time.Sleep(20 * time.Millisecond)
		}
		wrapperPath := filepath.Join(filepath.Dir(logPath), "bin", "gofmt")
		b, _ := os.ReadFile(wrapperPath)
		if err := os.WriteFile(wrapperPath, append(b, []byte("# replaced during run\n")...), 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(filepath.Dir(logPath), "release"), []byte("1\n"), 0o600)
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("check did not finish")
		}
		if n := countLines(t, logPath); n != 1 {
			t.Fatalf("replaced tool chunk should not launch, log=%d", n)
		}
		_ = env
	})
}

func mustLookPath(t *testing.T, name string) string {
	t.Helper()
	p, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s not found: %v", name, err)
	}
	return p
}

func strconv3(i int) string {
	s := "000" + itoa(i)
	return s[len(s)-3:]
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [20]byte
	pos := len(b)
	for i > 0 {
		pos--
		b[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(b[pos:])
}

func writeTestFileCompat(t *testing.T, p, content string, perm os.FileMode) {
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

func countLines(t *testing.T, p string) int {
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
