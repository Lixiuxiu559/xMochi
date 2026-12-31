package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func appToolExeName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

func writeAppFakeTool(t *testing.T, dir, name, marker string) string {
	t.Helper()
	p := filepath.Join(dir, appToolExeName(name))
	writeTestFile(t, p, "#!/bin/sh\necho executed >> '"+marker+"'\nexit 0\n", 0o755)
	return p
}

func appHintByTool(t *testing.T, hints []core.ToolHint, tool string) core.ToolHint {
	t.Helper()
	for _, h := range hints {
		if h.Tool == tool {
			return h
		}
	}
	t.Fatalf("missing tool hint %q in %+v", tool, hints)
	return core.ToolHint{}
}

func appWriteJavaJSFixture(t *testing.T, root string) {
	t.Helper()
	writeTestFile(t, filepath.Join(root, "java", "pom.xml"), "<project></project>\n", 0o644)
	writeTestFile(t, filepath.Join(root, "web", "package.json"), `{"name":"web","version":"1.0.0"}`+"\n", 0o644)
}

func appWriteDeclaredOnlyFixture(t *testing.T, root string) {
	t.Helper()
	writeTestFile(t, filepath.Join(root, "java", "pom.xml"),
		`<project><build><plugins><plugin><artifactId>maven-checkstyle-plugin</artifactId></plugin></plugins></build></project>`+"\n", 0o644)
	writeTestFile(t, filepath.Join(root, "web", "package.json"),
		`{"name":"web","devDependencies":{"eslint":"^9.0.0"},"scripts":{"lint":"eslint ."},"eslintConfig":{"root":true}}`+"\n", 0o644)
}

func compactToolLineFromText(t *testing.T, text string) string {
	t.Helper()
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "只读工具线索:") {
			lines = append(lines, strings.TrimSpace(line))
		}
	}
	if len(lines) != 1 {
		t.Fatalf("expected exactly one compact tool hint line, got %d: %q", len(lines), text)
	}
	return lines[0]
}

func TestToolHintsPreviewInteractiveJSONAndPlanDigestStability(t *testing.T) {
	emptyBin := t.TempDir()
	t.Setenv("PATH", emptyBin)
	root, a, env := newInitUXTestApp(t)
	appWriteJavaJSFixture(t, root)

	before := a.RunInit(InitRequest{ProjectSet: true, ProjectID: "demo"})
	if before.Exit != 0 || before.Status != "pass" || before.PlanDigest == nil {
		t.Fatalf("baseline preview failed: %+v", before)
	}
	if len(before.ToolHints) != 2 {
		t.Fatalf("Java/JS project should get two read-only hints: %+v", before.ToolHints)
	}
	csBefore := appHintByTool(t, before.ToolHints, "checkstyle")
	esBefore := appHintByTool(t, before.ToolHints, "eslint")
	if csBefore.Status != core.ToolHintStatusNotFound || esBefore.Status != core.ToolHintStatusNotFound {
		t.Fatalf("empty PATH baseline should be not_found: cs=%+v es=%+v", csBefore, esBefore)
	}

	// Add only read-only hint clues and change PATH; plan digest, changes,
	// gaps, status, exit and reasons must stay identical.
	writeTestFile(t, filepath.Join(root, "java", "checkstyle.xml"), `<module name="Checker"></module>`+"\n", 0o644)
	writeTestFile(t, filepath.Join(root, "web", ".eslintrc.json"), `{"root":true}`+"\n", 0o644)
	marker := filepath.Join(root, "executed.marker")
	writeTestFile(t, filepath.Join(root, "web", "node_modules", ".bin", "eslint"), "#!/bin/sh\necho executed >> '"+marker+"'\n", 0o755)
	bin := t.TempDir()
	writeAppFakeTool(t, bin, "eslint", marker)
	t.Setenv("PATH", bin)

	after := a.RunInit(InitRequest{ProjectSet: true, ProjectID: "demo"})
	if after.Exit != before.Exit || after.Status != before.Status || !reflect.DeepEqual(after.Reasons, before.Reasons) {
		t.Fatalf("tool hints changed preview status/reasons: before=%+v after=%+v", before, after)
	}
	if after.PlanDigest == nil || *after.PlanDigest != *before.PlanDigest {
		t.Fatalf("tool hints changed planDigest: before=%v after=%v", *before.PlanDigest, after.PlanDigest)
	}
	if !reflect.DeepEqual(after.Changes, before.Changes) || !reflect.DeepEqual(after.Gaps, before.Gaps) {
		t.Fatalf("tool hints changed changes/gaps: before=%+v/%+v after=%+v/%+v", before.Changes, before.Gaps, after.Changes, after.Gaps)
	}
	cs := appHintByTool(t, after.ToolHints, "checkstyle")
	es := appHintByTool(t, after.ToolHints, "eslint")
	if cs.Status != core.ToolHintStatusDeclaredOnly || cs.Source != "" {
		t.Fatalf("checkstyle config-only hint wrong: %+v", cs)
	}
	if es.Status != core.ToolHintStatusEntryFound || es.Source != core.ToolHintSourceProjectLocal {
		t.Fatalf("eslint local entry hint wrong: %+v", es)
	}
	if es.SharedClueCount != 0 || len(es.Entries) < 1 {
		t.Fatalf("eslint local entry evidence wrong: %+v", es)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("preview executed a tool/script: %v", err)
	}

	raw, err := json.Marshal(after)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"schema", "command", "run", "project", "status", "exit", "reasons", "planDigest", "changes", "gaps", "applied"} {
		if _, ok := doc[k]; !ok {
			t.Fatalf("init JSON missing %q: %v", k, doc)
		}
	}
	if len(doc) != 11 {
		t.Fatalf("init JSON field contract changed: %v", doc)
	}
	if doc["planDigest"] != *before.PlanDigest {
		t.Fatalf("JSON planDigest changed: %v vs %v", doc["planDigest"], *before.PlanDigest)
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi", "project.json")); !os.IsNotExist(err) {
		t.Fatal("preview wrote config")
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "trust.json")); !os.IsNotExist(err) {
		t.Fatal("preview wrote trust")
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "registry")); !os.IsNotExist(err) {
		t.Fatal("preview wrote registry")
	}

	var out bytes.Buffer
	if code := a.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: "demo"}, strings.NewReader("v\nn\n"), &out); code != 2 {
		t.Fatalf("view then decline code=%d out=%s", code, out.String())
	}
	text := out.String()
	start := strings.Index(text, "xMochi init")
	prompt := strings.Index(text, "生成配置模板？")
	if start < 0 || prompt < start {
		t.Fatalf("compact markers missing: %s", text)
	}
	compact := text[start:prompt]
	if n := strings.Count(compact, "\n"); n > 7 {
		t.Fatalf("compact first screen exceeded ~8 lines (%d newlines): %q", n, compact)
	}
	if strings.Count(compact, "只读工具线索") != 1 || strings.Count(compact, "Checkstyle") != 1 || strings.Count(compact, "ESLint") != 1 {
		t.Fatalf("compact tool hint line not deduped per tool: %q", compact)
	}
	toolLine := compactToolLineFromText(t, compact)
	for _, want := range []string{"仅声明", "项目本地", "不保证快照可用", "需逐项确认项目配置", "只读线索"} {
		if !strings.Contains(toolLine, want) {
			t.Fatalf("compact tool hint missing %q: %q", want, toolLine)
		}
	}
	if strings.Count(toolLine, "Checkstyle") != 1 || strings.Count(toolLine, "ESLint") != 1 {
		t.Fatalf("compact must contain one sentence per tool: %q", toolLine)
	}
	for _, forbidden := range []string{"java/checkstyle.xml", "web/.eslintrc.json", "node_modules", "trust", "registry", "骨架", "仅 PATH", "未执行", "不授权", "不声称通过", "声明 1", "入口 2", "共享线索"} {
		if strings.Contains(toolLine, forbidden) {
			t.Fatalf("compact tool line must not include detail path/count/duplicate term %q: %q", forbidden, toolLine)
		}
	}
	for _, forbidden := range []string{"java/checkstyle.xml", "web/.eslintrc.json", "node_modules", "trust", "registry", "骨架"} {
		if strings.Contains(compact, forbidden) {
			t.Fatalf("compact first screen leaked detail path/forbidden term %q: %q", forbidden, compact)
		}
	}
	for _, want := range []string{
		"只读工具线索 Checkstyle [仅声明]",
		"只读工具线索 ESLint [发现入口]",
		"java/checkstyle.xml",
		"web/.eslintrc.json",
		"web/node_modules/.bin/eslint",
		"快照不可保证",
		"需后续显式授权确认",
		"范围/限制: 扫描范围：根目录下深度≤4",
		"未确认（默认拒绝）",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("detail view missing %q: %s", want, text)
		}
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi", "project.json")); !os.IsNotExist(err) {
		t.Fatal("view+decline wrote config")
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "trust.json")); !os.IsNotExist(err) {
		t.Fatal("view+decline wrote trust")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("interactive view/decline executed a tool/script: %v", err)
	}
}

func TestToolHintsNoGoEnvironmentAndGoSemanticsUnchanged(t *testing.T) {
	emptyBin := t.TempDir()
	t.Setenv("PATH", emptyBin)
	root, a, env := newInitUXTestApp(t)
	appWriteDeclaredOnlyFixture(t, root)
	out := a.RunInit(InitRequest{ProjectSet: true, ProjectID: "demo"})
	if out.Exit != 0 || out.Status != "pass" || len(out.ToolHints) != 2 {
		t.Fatalf("Java/JS hints must work without go/gofmt in PATH: %+v", out)
	}
	if cs := appHintByTool(t, out.ToolHints, "checkstyle"); cs.Status != core.ToolHintStatusDeclaredOnly {
		t.Fatalf("checkstyle declared-only wrong: %+v", cs)
	}
	if es := appHintByTool(t, out.ToolHints, "eslint"); es.Status != core.ToolHintStatusDeclaredOnly {
		t.Fatalf("eslint declared-only wrong: %+v", es)
	}
	var buf bytes.Buffer
	if code := a.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: "demo"}, strings.NewReader("n\n"), &buf); code != 2 {
		t.Fatalf("decline code=%d out=%s", code, buf.String())
	}
	if !strings.Contains(buf.String(), "只读工具线索") || !strings.Contains(buf.String(), "仅声明") {
		t.Fatalf("interactive hints missing without go: %s", buf.String())
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi", "project.json")); !os.IsNotExist(err) {
		t.Fatal("decline wrote config")
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "trust.json")); !os.IsNotExist(err) {
		t.Fatal("decline wrote trust")
	}

	// Existing Go missing-tool authorization semantics stay unchanged.
	goRoot, goApp, goEnv := newInitUXTestApp(t)
	writeTestFile(t, filepath.Join(goRoot, "go.mod"), "module example.com/nogo\n\ngo 1.24\n", 0o644)
	writeTestFile(t, filepath.Join(goRoot, "main.go"), "package main\n\nfunc main() {}\n", 0o644)
	goPreview := goApp.RunInit(InitRequest{ProjectSet: true, ProjectID: "demo"})
	if goPreview.Exit != 0 || len(goPreview.ToolHints) != 0 {
		t.Fatalf("Go preview must not gain tool hints: %+v", goPreview)
	}
	raw, _ := json.Marshal(goPreview)
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc) != 11 {
		t.Fatalf("Go init JSON field contract changed: %v", doc)
	}
	buf.Reset()
	if code := goApp.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: "demo"}, strings.NewReader("y\n"), &buf); code != 2 {
		t.Fatalf("Go missing gofmt interactive code=%d out=%s", code, buf.String())
	}
	if !strings.Contains(buf.String(), "missing_tool") || !strings.Contains(buf.String(), "gofmt") {
		t.Fatalf("Go missing gofmt semantics changed: %s", buf.String())
	}
	if _, err := os.Stat(filepath.Join(goRoot, ".xmochi", "project.json")); !os.IsNotExist(err) {
		t.Fatal("missing gofmt wrote config")
	}
	if _, err := os.Stat(filepath.Join(goEnv.StateDir, "trust.json")); !os.IsNotExist(err) {
		t.Fatal("missing gofmt wrote trust")
	}
}

func TestToolHintsDeclaredOnlyAndPathOnlyZeroSideEffects(t *testing.T) {
	emptyBin := t.TempDir()
	t.Setenv("PATH", emptyBin)
	root, a, env := newInitUXTestApp(t)
	appWriteDeclaredOnlyFixture(t, root)
	out := a.RunInit(InitRequest{ProjectSet: true, ProjectID: "demo"})
	cs := appHintByTool(t, out.ToolHints, "checkstyle")
	es := appHintByTool(t, out.ToolHints, "eslint")
	for name, h := range map[string]core.ToolHint{"checkstyle": cs, "eslint": es} {
		if h.Status != core.ToolHintStatusDeclaredOnly || len(h.Entries) != 0 || h.Source != "" {
			t.Fatalf("%s declared-only state wrong: %+v", name, h)
		}
		if !strings.Contains(h.Next, "xmochi init") || !strings.Contains(h.Next, "不会自动") {
			t.Fatalf("%s next not actionable/read-only: %q", name, h.Next)
		}
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi")); !os.IsNotExist(err) {
		t.Fatal("declared-only preview wrote project files")
	}
	if _, err := os.Stat(env.StateDir); !os.IsNotExist(err) {
		t.Fatal("declared-only preview wrote state")
	}

	root2, a2, env2 := newInitUXTestApp(t)
	appWriteJavaJSFixture(t, root2)
	bin := t.TempDir()
	marker := filepath.Join(root2, "executed.marker")
	writeAppFakeTool(t, bin, "mvn", marker)
	writeAppFakeTool(t, bin, "gradle", marker)
	writeAppFakeTool(t, bin, "eslint", marker)
	t.Setenv("PATH", bin)
	out2 := a2.RunInit(InitRequest{ProjectSet: true, ProjectID: "demo"})
	cs2 := appHintByTool(t, out2.ToolHints, "checkstyle")
	es2 := appHintByTool(t, out2.ToolHints, "eslint")
	if cs2.Status != core.ToolHintStatusEntryFound || cs2.Source != core.ToolHintSourcePath ||
		!strings.Contains(cs2.Summary, "仅发现 PATH") || !strings.Contains(cs2.Summary, "不冒充项目已装") {
		t.Fatalf("checkstyle PATH-only wrong: %+v", cs2)
	}
	if es2.Status != core.ToolHintStatusEntryFound || es2.Source != core.ToolHintSourcePath ||
		!strings.Contains(es2.Summary, "仅发现 PATH") || !strings.Contains(es2.Summary, "不表示项目已声明/已安装") {
		t.Fatalf("eslint PATH-only wrong: %+v", es2)
	}
	for _, h := range []core.ToolHint{cs2, es2} {
		if len(h.Declarations) != 0 || len(h.Entries) == 0 {
			t.Fatalf("PATH-only should have entries without declarations: %+v", h)
		}
		for _, e := range h.Entries {
			if e.Source != core.ToolHintSourcePath || !e.Executable || !e.NeedsAuthorization {
				t.Fatalf("PATH-only entry wrong: %+v", e)
			}
		}
	}
	var buf bytes.Buffer
	if code := a2.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: "demo"}, strings.NewReader("n\n"), &buf); code != 2 {
		t.Fatalf("PATH-only decline code=%d out=%s", code, buf.String())
	}
	pathText := buf.String()
	pathPrompt := strings.Index(pathText, "生成配置模板？")
	if pathPrompt < 0 {
		t.Fatalf("PATH-only compact prompt missing: %s", pathText)
	}
	pathCompact := pathText[:pathPrompt]
	pathToolLine := compactToolLineFromText(t, pathCompact)
	if strings.Count(pathToolLine, "只在本机找到命令，需确认项目配置。") != 2 {
		t.Fatalf("PATH-only interactive summary must contain one concise sentence per tool: %s", pathText)
	}
	for _, forbidden := range []string{"仅 PATH", "未执行", "不授权", "不声称通过", "声明 ", "入口 ", "共享线索", "PATH"} {
		if strings.Contains(pathToolLine, forbidden) {
			t.Fatalf("PATH-only compact tool line has duplicate/detail term %q: %s", forbidden, pathText)
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("PATH-only init executed a tool: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root2, ".xmochi")); !os.IsNotExist(err) {
		t.Fatal("PATH-only decline wrote project files")
	}
	if _, err := os.Stat(env2.StateDir); !os.IsNotExist(err) {
		t.Fatal("PATH-only decline wrote state")
	}
}

func TestToolHintsLocalDependencyWrapperAndRejectionsZeroSideEffects(t *testing.T) {
	emptyBin := t.TempDir()
	t.Setenv("PATH", emptyBin)
	root, a, env := newInitUXTestApp(t)
	writeTestFile(t, filepath.Join(root, "java", "pom.xml"),
		`<project><build><plugins><plugin><artifactId>maven-checkstyle-plugin</artifactId></plugin></plugins></build></project>`+"\n", 0o644)
	writeTestFile(t, filepath.Join(root, "web", "package.json"), `{"name":"web","devDependencies":{"eslint":"9"}}`+"\n", 0o644)
	writeTestFile(t, filepath.Join(root, ".gitignore"), "node_modules/\n", 0o644)
	marker := filepath.Join(root, "executed.marker")
	wrapperName := "mvnw"
	if runtime.GOOS == "windows" {
		wrapperName = "mvnw.cmd"
	}
	writeTestFile(t, filepath.Join(root, "java", wrapperName), "#!/bin/sh\necho wrapper >> '"+marker+"'\n", 0o755)
	writeTestFile(t, filepath.Join(root, "web", "node_modules", ".bin", "eslint"), "#!/bin/sh\necho eslint >> '"+marker+"'\n", 0o755)

	// Existing project config and trust must remain byte/mtime identical on
	// every rejection/cancel path.
	cfgPath := filepath.Join(root, ".xmochi", "project.json")
	cfgBytes := []byte(`{"schema":1,"project":"demo","modules":[],"checks":[]}` + "\n")
	writeTestFile(t, cfgPath, string(cfgBytes), 0o644)
	if err := os.MkdirAll(env.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(env.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	trustPath := filepath.Join(env.StateDir, "trust.json")
	trustBytes := []byte(`{"schema":1,"projects":{}}` + "\n")
	writeTestFile(t, trustPath, string(trustBytes), 0o600)
	cfgInfoBefore, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	trustInfoBefore, err := os.Stat(trustPath)
	if err != nil {
		t.Fatal(err)
	}
	stateEntriesBefore, err := os.ReadDir(env.StateDir)
	if err != nil {
		t.Fatal(err)
	}

	preview := a.RunInit(InitRequest{ProjectSet: true, ProjectID: "demo"})
	cs := appHintByTool(t, preview.ToolHints, "checkstyle")
	es := appHintByTool(t, preview.ToolHints, "eslint")
	if cs.Status != core.ToolHintStatusIndeterminate || cs.Source != core.ToolHintSourceProjectLocal {
		t.Fatalf("wrapper-only checkstyle state wrong: %+v", cs)
	}
	if !strings.Contains(cs.Summary, "wrapper") || !strings.Contains(cs.Summary, "无法确认") {
		t.Fatalf("wrapper caveat missing: %q", cs.Summary)
	}
	if es.Status != core.ToolHintStatusEntryFound || es.Source != core.ToolHintSourceProjectLocal {
		t.Fatalf("local dependency eslint state wrong: %+v", es)
	}
	localFound := false
	for _, e := range es.Entries {
		if strings.Contains(e.Path, "node_modules/.bin/eslint") {
			localFound = true
			if !e.IgnoredDir || e.SnapshotGuaranteed == nil || *e.SnapshotGuaranteed || !e.NeedsAuthorization {
				t.Fatalf("local dependency entry caveat wrong: %+v", e)
			}
		}
	}
	if !localFound || !strings.Contains(es.Summary, "快照不可保证") {
		t.Fatalf("local dependency snapshot caveat missing: %+v", es)
	}

	inputs := []struct {
		name   string
		input  string
		cancel bool
	}{
		{"decline", "n\n", false},
		{"empty", "\n", false},
		{"eof", "", false},
		{"unterminated", "y", false},
		{"cancel", "y\n", true},
	}
	for _, tc := range inputs {
		var out bytes.Buffer
		req := InitRequest{ProjectSet: true, ProjectID: "demo"}
		if tc.cancel {
			cancel := make(chan struct{})
			close(cancel)
			req.Cancel = cancel
		}
		if code := a.RunInitInteractive(req, strings.NewReader(tc.input), &out); code != 2 {
			t.Fatalf("%s code=%d out=%s", tc.name, code, out.String())
		}
		cfgAfter, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatalf("%s config disappeared: %v", tc.name, err)
		}
		if !bytes.Equal(cfgAfter, cfgBytes) {
			t.Fatalf("%s changed existing config bytes", tc.name)
		}
		cfgInfoAfter, err := os.Stat(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if !cfgInfoAfter.ModTime().Equal(cfgInfoBefore.ModTime()) {
			t.Fatalf("%s changed config mtime", tc.name)
		}
		trustAfter, err := os.ReadFile(trustPath)
		if err != nil {
			t.Fatalf("%s trust disappeared: %v", tc.name, err)
		}
		if !bytes.Equal(trustAfter, trustBytes) {
			t.Fatalf("%s changed existing trust bytes", tc.name)
		}
		trustInfoAfter, err := os.Stat(trustPath)
		if err != nil {
			t.Fatal(err)
		}
		if !trustInfoAfter.ModTime().Equal(trustInfoBefore.ModTime()) {
			t.Fatalf("%s changed trust mtime", tc.name)
		}
		stateEntriesAfter, err := os.ReadDir(env.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(stateEntriesAfter) != len(stateEntriesBefore) {
			t.Fatalf("%s changed state entries: before=%v after=%v", tc.name, stateEntriesBefore, stateEntriesAfter)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("%s executed a tool/script: %v", tc.name, err)
		}
	}

	// Existing Go authorization bytes/mtime must also stay unchanged when the
	// user declines or sends an unterminated line.
	goRoot, goApp, goEnv := newInitUXTestApp(t)
	writeTestFile(t, filepath.Join(goRoot, "go.mod"), "module example.com/auth\n\ngo 1.24\n", 0o644)
	writeTestFile(t, filepath.Join(goRoot, "main.go"), "package main\n\nfunc main() {}\n", 0o644)
	goCfg := map[string]any{
		"schema": 1, "project": "demo", "target": nil,
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []any{}}},
		"checks": []any{map[string]any{
			"id": "root-gofmt", "module": "root", "analysis": "Go", "rule": "gofmt", "version": "1",
			"required": true, "scope": []any{"."}, "argv": []any{"gofmt", "-l"},
			"report": core.GoFormatReport, "tests": false, "findingExits": []any{}, "severity": "error", "timeoutSeconds": 30,
		}},
	}
	goCfgRaw, _ := json.MarshalIndent(goCfg, "", "  ")
	goCfgRaw = append(goCfgRaw, '\n')
	goCfgPath := filepath.Join(goRoot, ".xmochi", "project.json")
	writeTestFile(t, goCfgPath, string(goCfgRaw), 0o644)
	goTrust := map[string]any{
		"schema": 1,
		"projects": map[string]any{"demo": map[string]any{
			"root": canonicalPath(goRoot), "producer": "p", "profile": "prof", "identityVersion": "1",
			"checks": map[string]any{"root-gofmt": map[string]any{
				"argv": []any{"gofmt", "-l"}, "tool": core.GoFormatTool, "adapter": core.GoFormatAdapter,
				"ruleDigest": core.GoFormatRuleDigest(), "scope": []any{"."},
			}},
		}},
	}
	goTrustRaw, _ := json.MarshalIndent(goTrust, "", "  ")
	goTrustRaw = append(goTrustRaw, '\n')
	goTrustPath := filepath.Join(goEnv.StateDir, "trust.json")
	writeTestFile(t, goTrustPath, string(goTrustRaw), 0o600)
	goRegPath := filepath.Join(goEnv.StateDir, "registry", "demo", "p.json")
	goRegRaw := []byte(`{"schema":1,"project":"demo","producer":"p","generation":1,"enabled":true,"checks":["root-gofmt"],"profile":"prof","maxAgeSeconds":3600,"revokedRuns":[]}` + "\n")
	writeTestFile(t, goRegPath, string(goRegRaw), 0o600)
	goBin := t.TempDir()
	goMarker := filepath.Join(goRoot, "gofmt.marker")
	writeAppFakeTool(t, goBin, "gofmt", goMarker)
	t.Setenv("PATH", goBin)
	goCfgInfoBefore, _ := os.Stat(goCfgPath)
	goTrustInfoBefore, _ := os.Stat(goTrustPath)
	goRegInfoBefore, _ := os.Stat(goRegPath)
	for _, input := range []string{"n\n", "y"} {
		var out bytes.Buffer
		if code := goApp.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: "demo"}, strings.NewReader(input), &out); code != 2 {
			t.Fatalf("Go auth rejection input %q code=%d out=%s", input, code, out.String())
		}
		raw, _ := os.ReadFile(goCfgPath)
		if !bytes.Equal(raw, goCfgRaw) {
			t.Fatalf("Go auth rejection changed config bytes: %q", input)
		}
		raw, _ = os.ReadFile(goTrustPath)
		if !bytes.Equal(raw, goTrustRaw) {
			t.Fatalf("Go auth rejection changed trust bytes: %q", input)
		}
		raw, _ = os.ReadFile(goRegPath)
		if !bytes.Equal(raw, goRegRaw) {
			t.Fatalf("Go auth rejection changed registry bytes: %q", input)
		}
		ci, _ := os.Stat(goCfgPath)
		ti, _ := os.Stat(goTrustPath)
		ri, _ := os.Stat(goRegPath)
		if !ci.ModTime().Equal(goCfgInfoBefore.ModTime()) || !ti.ModTime().Equal(goTrustInfoBefore.ModTime()) || !ri.ModTime().Equal(goRegInfoBefore.ModTime()) {
			t.Fatalf("Go auth rejection changed mtime: %q", input)
		}
	}
	if _, err := os.Stat(goMarker); !os.IsNotExist(err) {
		t.Fatalf("Go auth rejection executed gofmt: %v", err)
	}
}

func TestToolHints31ManifestMixedSampleDeduped(t *testing.T) {
	emptyBin := t.TempDir()
	t.Setenv("PATH", emptyBin)
	root, a, env := newInitUXTestApp(t)
	// 31-manifest mixed sample (NOT the original 31 pom.xml + 8 package.json + 2 pyproject.toml scale).
	// Fixture structure: 31 manifests total across 31 module dirs.
	// - 4 Java modules (java/a..java/d) with pom.xml maven-checkstyle-plugin
	//   sharing one root config/checkstyle/checkstyle.xml (1 shared clue).
	// - 4 JS modules (web/w1..web/w4) with package.json eslint dependency
	//   sharing one root .eslintrc.json (1 shared clue).
	// - 13 Go modules (go/g01..go/g13, go.mod only), 6 Python modules
	//   (py/p01..py/p06, pyproject.toml), 4 Rust modules (rust/r01..rust/r04,
	//   Cargo.toml): 23 unrelated manifests.
	// Total: 4+4+13+6+4 = 31 manifests; 8 tool-related modules; 2 tools.
	writeTestFile(t, filepath.Join(root, "config", "checkstyle", "checkstyle.xml"), `<module name="Checker"></module>`+"\n", 0o644)
	writeTestFile(t, filepath.Join(root, ".eslintrc.json"), `{"root":true}`+"\n", 0o644)
	for _, name := range []string{"a", "b", "c", "d"} {
		writeTestFile(t, filepath.Join(root, "java", name, "pom.xml"),
			`<project><build><plugins><plugin><artifactId>maven-checkstyle-plugin</artifactId></plugin></plugins></build></project>`+"\n", 0o644)
	}
	for _, name := range []string{"w1", "w2", "w3", "w4"} {
		writeTestFile(t, filepath.Join(root, "web", name, "package.json"),
			`{"name":"`+name+`","devDependencies":{"eslint":"9"}}`+"\n", 0o644)
	}
	for i := 1; i <= 13; i++ {
		dir := "g" + string(rune('0'+i/10)) + string(rune('0'+i%10))
		writeTestFile(t, filepath.Join(root, "go", dir, "go.mod"), "module example.com/"+dir+"\n\ngo 1.24\n", 0o644)
	}
	for i := 1; i <= 6; i++ {
		dir := "p0" + string(rune('0'+i))
		writeTestFile(t, filepath.Join(root, "py", dir, "pyproject.toml"), "[project]\nname = \""+dir+"\"\n", 0o644)
	}
	for i := 1; i <= 4; i++ {
		dir := "r0" + string(rune('0'+i))
		writeTestFile(t, filepath.Join(root, "rust", dir, "Cargo.toml"), "[package]\nname = \""+dir+"\"\nversion = \"0.1.0\"\n", 0o644)
	}

	preview := a.RunInit(InitRequest{ProjectSet: true, ProjectID: "demo"})
	if len(preview.ToolHints) != 2 {
		t.Fatalf("expected 2 tool hints: %+v", preview.ToolHints)
	}
	cs := appHintByTool(t, preview.ToolHints, "checkstyle")
	es := appHintByTool(t, preview.ToolHints, "eslint")
	if cs.Status != core.ToolHintStatusDeclaredOnly || es.Status != core.ToolHintStatusDeclaredOnly {
		t.Fatalf("31-manifest mixed sample declared-only statuses wrong: cs=%+v es=%+v", cs, es)
	}
	if cs.ModuleCount != 4 || es.ModuleCount != 4 || cs.SharedClueCount != 1 || es.SharedClueCount != 1 {
		t.Fatalf("31-manifest mixed sample counts wrong: cs=%+v es=%+v", cs, es)
	}
	if len(cs.Declarations) != 5 || len(es.Declarations) != 5 {
		t.Fatalf("31-manifest mixed sample declaration evidence should be 4 manifests + 1 shared config each: cs=%d es=%d", len(cs.Declarations), len(es.Declarations))
	}
	// Full evidence must contain all 31 manifests? Manifest summary is in the
	// first screen; tool evidence lists only the 8 related modules + 2 configs.
	var out bytes.Buffer
	if code := a.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: "demo"}, strings.NewReader("v\nn\n"), &out); code != 2 {
		t.Fatalf("31-manifest mixed sample view+decline code=%d", code)
	}
	text := out.String()
	start := strings.Index(text, "xMochi init")
	prompt := strings.Index(text, "生成配置模板？")
	if start < 0 || prompt < start {
		t.Fatalf("compact markers missing: %s", text)
	}
	compact := text[start:prompt]
	if n := strings.Count(compact, "\n"); n > 7 {
		t.Fatalf("compact first screen exceeded ~8 lines (%d newlines): %q", n, compact)
	}
	if !strings.Contains(compact, "清单汇总: pom.xml 4, package.json 4, go.mod 13, pyproject.toml 6, Cargo.toml 4") {
		t.Fatalf("compact manifest counts missing: %q", compact)
	}
	if strings.Count(compact, "只读工具线索") != 1 || strings.Count(compact, "Checkstyle") != 1 || strings.Count(compact, "ESLint") != 1 {
		t.Fatalf("compact tool line must aggregate per tool: %q", compact)
	}
	for _, forbidden := range []string{"java/a", "web/w1", "config/checkstyle", ".eslintrc.json", "共享线索", "声明 5", "入口 ", "仅 PATH", "未执行"} {
		if strings.Contains(compact, forbidden) {
			t.Fatalf("compact first screen leaked evidence path/count/duplicate term %q: %q", forbidden, compact)
		}
	}
	for _, want := range []string{
		"只读工具线索 Checkstyle [仅声明]",
		"只读工具线索 ESLint [仅声明]",
		"声明聚合 [maven_pom] x4 — maven-checkstyle-plugin；路径=java/a/pom.xml, java/b/pom.xml, java/c/pom.xml, java/d/pom.xml；模块=java-a, java-b, java-c, java-d",
		"声明: config/checkstyle/checkstyle.xml [checkstyle_config]",
		"模块=java-a, java-b, java-c, java-d；共享=是",
		"声明聚合 [package_json] x4 — devDependencies: eslint；路径=web/w1/package.json, web/w2/package.json, web/w3/package.json, web/w4/package.json；模块=web-w1, web-w2, web-w3, web-w4",
		"声明: .eslintrc.json [eslint_config]",
		"模块=web-w1, web-w2, web-w3, web-w4；共享=是",
		"范围/限制: 扫描范围：根目录下深度≤4",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("31-manifest mixed sample detail missing %q: %s", want, text)
		}
	}
	if strings.Count(text, "只读工具线索 Checkstyle") != 1 || strings.Count(text, "只读工具线索 ESLint") != 1 {
		t.Fatalf("detail tool headers repeated: %s", text)
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi")); !os.IsNotExist(err) {
		t.Fatal("31-manifest mixed sample view+decline wrote config")
	}
	if _, err := os.Stat(env.StateDir); !os.IsNotExist(err) {
		t.Fatal("31-manifest mixed sample view+decline wrote state")
	}
}

func TestToolHintsNoNoiseForGoPython(t *testing.T) {
	bin := t.TempDir()
	marker := filepath.Join(bin, "executed.marker")
	writeAppFakeTool(t, bin, "mvn", marker)
	writeAppFakeTool(t, bin, "gradle", marker)
	writeAppFakeTool(t, bin, "eslint", marker)
	t.Setenv("PATH", bin)

	root, a, env := newInitUXTestApp(t)
	writeTestFile(t, filepath.Join(root, "pyproject.toml"), "[project]\nname = \"quiet\"\nversion = \"0.1.0\"\n", 0o644)
	out := a.RunInit(InitRequest{ProjectSet: true, ProjectID: "demo"})
	if len(out.ToolHints) != 0 {
		t.Fatalf("Python-only project must not get tool hints: %+v", out.ToolHints)
	}
	raw, _ := json.Marshal(out)
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc) != 11 {
		t.Fatalf("Go/Python init JSON fields changed: %v", doc)
	}
	var buf bytes.Buffer
	if code := a.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: "demo"}, strings.NewReader("n\n"), &buf); code != 2 {
		t.Fatalf("Python decline code=%d out=%s", code, buf.String())
	}
	for _, forbidden := range []string{"Checkstyle", "ESLint", "只读工具线索"} {
		if strings.Contains(buf.String(), forbidden) {
			t.Fatalf("Python-only interactive output has noise %q: %s", forbidden, buf.String())
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("noise-free preview executed PATH tool: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi")); !os.IsNotExist(err) {
		t.Fatal("Python decline wrote config")
	}
	if _, err := os.Stat(env.StateDir); !os.IsNotExist(err) {
		t.Fatal("Python decline wrote state")
	}
}

func TestToolHintCompactLineSemantics(t *testing.T) {
	f := false
	cases := []struct {
		name string
		hint core.ToolHint
		want string
		ban  []string
	}{
		{
			name: "declared_only",
			hint: core.ToolHint{Tool: "checkstyle", Label: "Checkstyle", Status: core.ToolHintStatusDeclaredOnly, ModuleCount: 31,
				Declarations: make([]core.ToolHintClue, 32), SharedClueCount: 1},
			want: "Checkstyle（31 个模块）：仅声明/配置，未发现可用入口，需补齐后重跑 init。",
			ban:  []string{"声明 32", "共享线索", "仅 PATH", "未执行", "不授权", "pom.xml", "java/"},
		},
		{
			name: "path_only",
			hint: core.ToolHint{Tool: "eslint", Label: "ESLint", Status: core.ToolHintStatusEntryFound, Source: core.ToolHintSourcePath, ModuleCount: 8,
				Entries: []core.ToolHintEntry{{Path: "/usr/local/bin/eslint", Source: core.ToolHintSourcePath, Executable: true}}},
			want: "ESLint（8 个模块）：只在本机找到命令，需确认项目配置。",
			ban:  []string{"仅 PATH", "未执行", "不授权", "/usr/local/bin/eslint", "入口 1"},
		},
		{
			name: "local_partial_ignored_snapshot_caveat",
			hint: core.ToolHint{Tool: "eslint", Label: "ESLint", Status: core.ToolHintStatusEntryFound, Source: core.ToolHintSourceProjectLocal, ModuleCount: 8,
				Entries: []core.ToolHintEntry{{Path: "web01/node_modules/.bin/eslint", Source: core.ToolHintSourceProjectLocal, Executable: true, IgnoredDir: true, SnapshotGuaranteed: &f, Modules: []string{"web01"}}}},
			want: "ESLint（8 个模块）：部分模块发现入口（项目本地，不保证快照可用），需逐项确认项目配置。",
			ban:  []string{"仅 PATH", "未执行", "不授权", "web01/node_modules/.bin/eslint", "已装", "通过"},
		},
		{
			name: "local_unconfirmed_executable",
			hint: core.ToolHint{Tool: "eslint", Label: "ESLint", Status: core.ToolHintStatusEntryFound, Source: core.ToolHintSourceProjectLocal, ModuleCount: 1,
				Entries: []core.ToolHintEntry{{Path: "node_modules/.bin/eslint", Source: core.ToolHintSourceProjectLocal, Executable: false, Modules: []string{"web"}}}},
			want: "ESLint（1 个模块）：发现入口（项目本地，未确认可执行），需确认项目配置/接入。",
			ban:  []string{"仅 PATH", "未执行", "不授权", "node_modules"},
		},
		{
			name: "local_and_path_mixed",
			hint: core.ToolHint{Tool: "eslint", Label: "ESLint", Status: core.ToolHintStatusEntryFound, Source: core.ToolHintSourceProjectLocal, ModuleCount: 8,
				Entries: []core.ToolHintEntry{
					{Path: "web01/node_modules/.bin/eslint", Source: core.ToolHintSourceProjectLocal, Executable: true, IgnoredDir: true, SnapshotGuaranteed: &f, Modules: []string{"web01"}},
					{Path: "/usr/bin/eslint", Source: core.ToolHintSourcePath, Executable: true},
				}},
			want: "ESLint（8 个模块）：部分模块/项目本地与仅本机入口并存（项目本地入口不保证快照可用），需逐项确认项目配置。",
			ban:  []string{"仅 PATH", "未执行", "不授权", "web01/node_modules", "/usr/bin/eslint"},
		},
		{
			name: "not_found",
			hint: core.ToolHint{Tool: "checkstyle", Label: "Checkstyle", Status: core.ToolHintStatusNotFound, ModuleCount: 3},
			want: "Checkstyle（3 个模块）：未找到相关声明或入口，可补齐后重跑 init。",
			ban:  []string{"仅 PATH", "未执行", "不授权"},
		},
		{
			name: "wrapper_only_indeterminate",
			hint: core.ToolHint{Tool: "checkstyle", Label: "Checkstyle", Status: core.ToolHintStatusIndeterminate, Source: core.ToolHintSourceProjectLocal, ModuleCount: 1,
				Entries:     []core.ToolHintEntry{{Path: "java/mvnw", Source: core.ToolHintSourceProjectLocal, OnlyWrapper: true, Executable: true}},
				Limitations: []string{"仅发现 wrapper（mvnw/gradlew）：不能确认 Checkstyle 插件/依赖已装或快照可用"}},
			want: "Checkstyle（1 个模块）：无法判断：仅发现 wrapper（mvnw/gradlew），无法确认插件/依赖，需确认项目配置。",
			ban:  []string{"仅 PATH", "未执行", "不授权", "java/mvnw"},
		},
		{
			name: "parse_indeterminate",
			hint: core.ToolHint{Tool: "eslint", Label: "ESLint", Status: core.ToolHintStatusIndeterminate,
				Limitations: []string{"解析/读取失败：package.json（JSON 解析失败：invalid_json）"}},
			want: "ESLint：无法判断：清单/配置无法读取或解析，需修复后重跑 init。",
			ban:  []string{"package.json", "invalid_json", "仅 PATH", "未执行"},
		},
		{
			name: "scope_indeterminate",
			hint: core.ToolHint{Tool: "checkstyle", Label: "Checkstyle", Status: core.ToolHintStatusIndeterminate,
				Limitations: []string{"扫描深度上限 4：已跳过更深目录"}},
			want: "Checkstyle：无法判断：扫描范围受限，需确认范围后重跑 init。",
			ban:  []string{"深度上限 4", "仅 PATH", "未执行"},
		},
		{
			name: "unreadable_indeterminate",
			hint: core.ToolHint{Tool: "checkstyle", Label: "Checkstyle", Status: core.ToolHintStatusIndeterminate,
				Limitations: []string{"不可读路径：locked（permission denied）"}},
			want: "Checkstyle：无法判断：扫描范围存在不可读路径，需确认范围后重跑 init。",
			ban:  []string{"locked", "permission denied", "仅 PATH", "未执行"},
		},
		{
			name: "attribution_indeterminate",
			hint: core.ToolHint{Tool: "eslint", Label: "ESLint", Status: core.ToolHintStatusIndeterminate,
				Limitations: []string{"未发现 JS/TS 清单，ESLint 配置 .eslintrc.json 归属/模块范围无法确定"}},
			want: "ESLint：无法判断：共享配置归属不清，需确认项目配置。",
			ban:  []string{".eslintrc.json", "仅 PATH", "未执行"},
		},
	}
	for _, tc := range cases {
		line := ToolHintCompactLine([]core.ToolHint{tc.hint})
		if !strings.Contains(line, tc.want) {
			t.Fatalf("%s: compact line %q missing %q", tc.name, line, tc.want)
		}
		if strings.Count(line, "只读线索") != 1 {
			t.Fatalf("%s: compact line must have one unified read-only note: %q", tc.name, line)
		}
		for _, bad := range tc.ban {
			if strings.Contains(line, bad) {
				t.Fatalf("%s: compact line %q must not contain %q", tc.name, line, bad)
			}
		}
	}
}
