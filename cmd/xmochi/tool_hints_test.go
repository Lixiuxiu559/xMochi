package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestCLIInitPreviewReadOnlyToolHintsAndJSONContract(t *testing.T) {
	bin := buildTestBinary(t, "v1.1.0")
	home := evalTempDir(t)
	env := testEnv(home, "", "")
	filtered := make([]string, 0, len(env)+2)
	for _, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			continue
		}
		filtered = append(filtered, kv)
	}
	emptyBin := t.TempDir()
	env = append(filtered, "PATH="+emptyBin, "XMOCHI_NO_UPDATE_CHECK=1")

	project := filepath.Join(home, "project")
	writeInitCLIFIxture(t, project, [][2]string{
		{"java/pom.xml", `<project><build><plugins><plugin><artifactId>maven-checkstyle-plugin</artifactId></plugin></plugins></build></project>` + "\n"},
		{"web/package.json", `{"name":"web","devDependencies":{"eslint":"^9.0.0"}}` + "\n"},
	})
	stdout, stderr, code := runTestBinary(t, bin, []string{"init", "--preview", "--project", "demo"}, project, env)
	if code != 0 || stderr != "" {
		t.Fatalf("human preview code=%d stderr=%q stdout=%q", code, stderr, stdout)
	}
	for _, want := range []string{
		"planDigest",
		"只读工具线索 Checkstyle [仅声明]",
		"只读工具线索 ESLint [仅声明]",
		"下一步:",
		"范围/限制: 扫描范围：根目录下深度≤4",
		"未发现可执行/可用入口",
	} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("human preview missing %q: %s", want, stdout)
		}
	}
	if _, err := os.Stat(filepath.Join(project, ".xmochi")); !os.IsNotExist(err) {
		t.Fatal("human preview wrote config")
	}

	stdout, stderr, code = runTestBinary(t, bin, []string{"--json", "init", "--preview", "--project", "demo"}, project, env)
	if code != 0 || stderr != "" {
		t.Fatalf("json preview code=%d stderr=%q stdout=%q", code, stderr, stdout)
	}
	if strings.Count(strings.TrimSpace(stdout), "\n") != 0 {
		t.Fatalf("json preview must be one line: %q", stdout)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"schema", "command", "run", "project", "status", "exit", "reasons", "planDigest", "changes", "gaps", "applied"} {
		if _, ok := doc[k]; !ok {
			t.Fatalf("json preview missing %q: %v", k, doc)
		}
	}
	if len(doc) != 11 || doc["status"] != "pass" || doc["exit"] != float64(0) {
		t.Fatalf("json preview contract changed: %v", doc)
	}
	if _, err := os.Stat(filepath.Join(project, ".xmochi")); !os.IsNotExist(err) {
		t.Fatal("json preview wrote config")
	}

	// Go-only project keeps the legacy 11-field JSON and no hint noise.
	goProject := filepath.Join(home, "goproj")
	writeInitCLIFIxture(t, goProject, [][2]string{
		{"go.mod", "module example.com/cli\n\ngo 1.24\n"},
		{"main.go", "package main\n\nfunc main() {}\n"},
	})
	stdout, stderr, code = runTestBinary(t, bin, []string{"--json", "init", "--preview", "--project", "demo"}, goProject, env)
	if code != 0 || stderr != "" {
		t.Fatalf("go json preview code=%d stderr=%q stdout=%q", code, stderr, stdout)
	}
	doc = nil
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc) != 11 {
		t.Fatalf("go json preview fields changed: %v", doc)
	}
	textOut, stderr, code := runTestBinary(t, bin, []string{"init", "--preview", "--project", "demo"}, goProject, env)
	if code != 0 || stderr != "" {
		t.Fatalf("go human preview code=%d stderr=%q stdout=%q", code, stderr, textOut)
	}
	for _, forbidden := range []string{"Checkstyle", "ESLint", "只读工具线索"} {
		if strings.Contains(textOut, forbidden) {
			t.Fatalf("go human preview has hint noise %q: %s", forbidden, textOut)
		}
	}
}

func snapshotCLITreeForToolHints(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.IsDir() {
			out[rel] = fmt.Sprintf("dir:%04o", info.Mode().Perm())
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		out[rel] = fmt.Sprintf("file:%04o:%d:%x", info.Mode().Perm(), info.Size(), sum)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func compactToolLineFromCLIText(t *testing.T, text string) string {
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

func cliEnvWithPath(env []string, path string) []string {
	out := make([]string, 0, len(env)+8)
	for _, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "PATH="+path, "XMOCHI_NO_UPDATE_CHECK=1", "GOPROXY=off", "GOTOOLCHAIN=local", "PYTHONDONTWRITEBYTECODE=1")
	return out
}

func TestCLIActual41ManifestScalePTY(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("PTY helper unavailable on Windows")
	}
	bin := buildTestBinary(t, "v1.1.0")
	home := evalTempDir(t)
	env, state, cache := isolatedUninstallEnv(t, home)
	fakeBin := filepath.Join(home, "fakebin")
	if err := os.MkdirAll(fakeBin, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(home, "executed.marker")
	for _, name := range []string{"mvn", "gradle", "eslint"} {
		p := filepath.Join(fakeBin, name+toolExeSuffixForHintTest())
		content := "#!/bin/sh\necho executed >> '" + marker + "'\nexit 0\n"
		if err := os.WriteFile(p, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	env = cliEnvWithPath(env, fakeBin)

	project := filepath.Join(home, "project")
	var manifests [][2]string
	manifests = append(manifests,
		[2]string{"config/checkstyle/checkstyle.xml", `<module name="Checker"></module>` + "\n"},
		[2]string{".eslintrc.json", `{"root":true}` + "\n"},
	)
	for i := 1; i <= 31; i++ {
		dir := fmt.Sprintf("java%02d", i)
		manifests = append(manifests, [2]string{dir + "/pom.xml", `<project><build><plugins><plugin><artifactId>maven-checkstyle-plugin</artifactId></plugin></plugins></build></project>` + "\n"})
	}
	for i := 1; i <= 8; i++ {
		dir := fmt.Sprintf("web%02d", i)
		manifests = append(manifests, [2]string{dir + "/package.json", `{"name":"` + dir + `","devDependencies":{"eslint":"9"}}` + "\n"})
	}
	for i := 1; i <= 2; i++ {
		dir := fmt.Sprintf("py%02d", i)
		manifests = append(manifests, [2]string{dir + "/pyproject.toml", "[project]\nname = \"" + dir + "\"\nversion = \"0.1.0\"\n"})
	}
	writeInitCLIFIxture(t, project, manifests)
	before := snapshotCLITreeForToolHints(t, home)

	out, _, code := runPty(t, bin, []string{"init"}, env, project, "v\nn\n")
	if code != 2 {
		t.Fatalf("41-manifest PTY view then decline code=%d out=%s", code, out)
	}
	start := strings.Index(out, "xMochi init")
	prompt := strings.Index(out, "生成配置模板？")
	if start < 0 || prompt < start {
		t.Fatalf("compact markers missing: %s", out)
	}
	compact := out[start:prompt]
	if n := strings.Count(compact, "\n"); n > 7 {
		t.Fatalf("41-manifest compact first screen exceeded ~8 lines (%d newlines): %q", n, compact)
	}
	if !strings.Contains(compact, "清单汇总: pom.xml 31, package.json 8, pyproject.toml 2") {
		t.Fatalf("41-manifest compact manifest summary wrong: %q", compact)
	}
	if strings.Count(compact, "只读工具线索") != 1 || strings.Count(compact, "Checkstyle") != 1 || strings.Count(compact, "ESLint") != 1 {
		t.Fatalf("41-manifest compact tool line must aggregate by tool: %q", compact)
	}
	toolLine := compactToolLineFromCLIText(t, compact)
	if !strings.Contains(toolLine, "Checkstyle（31 个模块）：只在本机找到命令，需确认项目配置。") ||
		!strings.Contains(toolLine, "ESLint（8 个模块）：只在本机找到命令，需确认项目配置。") {
		t.Fatalf("41-manifest compact tool sentences missing: %q", toolLine)
	}
	if strings.Count(toolLine, "只在本机找到命令，需确认项目配置。") != 2 || strings.Count(toolLine, "只读线索") != 1 {
		t.Fatalf("41-manifest compact must have one sentence per tool and one read-only note: %q", toolLine)
	}
	for _, forbidden := range []string{"java01", "web01", "config/checkstyle", ".eslintrc.json", "声明:", "声明聚合", "路径=", "模块=", "仅 PATH", "未执行", "不授权", "不声称通过", "声明 ", "入口 ", "共享线索", "PATH"} {
		if strings.Contains(toolLine, forbidden) {
			t.Fatalf("41-manifest compact tool line leaked detail/duplicate term %q: %q", forbidden, toolLine)
		}
	}
	for _, forbidden := range []string{"java01", "web01", "config/checkstyle", ".eslintrc.json", "声明:", "声明聚合", "路径=", "模块="} {
		if strings.Contains(compact, forbidden) {
			t.Fatalf("41-manifest compact first screen leaked detail %q: %q", forbidden, compact)
		}
	}

	if strings.Count(out, "只读工具线索 Checkstyle [") != 1 || strings.Count(out, "只读工具线索 ESLint [") != 1 {
		t.Fatalf("41-manifest detail tool headers not aggregated: %s", out)
	}
	if strings.Count(out, "声明聚合 [maven_pom] x31") != 1 || strings.Count(out, "声明聚合 [package_json] x8") != 1 {
		t.Fatalf("41-manifest declaration groups wrong: %s", out)
	}
	for _, want := range []string{
		"声明聚合 [maven_pom] x31 — maven-checkstyle-plugin；路径=java01/pom.xml, java02/pom.xml",
		"java30/pom.xml, java31/pom.xml；模块=java01, java02",
		"声明: config/checkstyle/checkstyle.xml [checkstyle_config]",
		"声明聚合 [package_json] x8 — devDependencies: eslint；路径=web01/package.json, web02/package.json",
		"web07/package.json, web08/package.json；模块=web01, web02",
		"声明: .eslintrc.json [eslint_config]",
		"范围/限制: 扫描范围：根目录下深度≤4",
		"下一步:",
		"未确认（默认拒绝）",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("41-manifest detail missing %q: %s", want, out)
		}
	}
	for i := 1; i <= 31; i++ {
		if !strings.Contains(out, fmt.Sprintf("java%02d/pom.xml", i)) {
			t.Fatalf("41-manifest detail missing pom path java%02d", i)
		}
	}
	for i := 1; i <= 8; i++ {
		if !strings.Contains(out, fmt.Sprintf("web%02d/package.json", i)) {
			t.Fatalf("41-manifest detail missing package path web%02d", i)
		}
	}
	if strings.Contains(out, "  声明: java01/pom.xml") || strings.Contains(out, "  声明: web01/package.json") {
		t.Fatalf("41-manifest detail repeated per-module declaration lines: %s", out)
	}
	// Shared config lines must retain all module scope.
	var checkstyleCfgLine, eslintCfgLine string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "声明: config/checkstyle/checkstyle.xml [checkstyle_config]") {
			checkstyleCfgLine = line
		}
		if strings.Contains(line, "声明: .eslintrc.json [eslint_config]") {
			eslintCfgLine = line
		}
	}
	for _, want := range []string{"模块=java01, java02", "java30, java31", "共享=是"} {
		if !strings.Contains(checkstyleCfgLine, want) {
			t.Fatalf("shared checkstyle config line missing %q: %q", want, checkstyleCfgLine)
		}
	}
	for _, want := range []string{"模块=web01, web02", "web07, web08", "共享=是"} {
		if !strings.Contains(eslintCfgLine, want) {
			t.Fatalf("shared eslint config line missing %q: %q", want, eslintCfgLine)
		}
	}

	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("41-manifest PTY executed a tool marker: %v", err)
	}
	if _, err := os.Stat(filepath.Join(project, ".xmochi")); !os.IsNotExist(err) {
		t.Fatalf("41-manifest PTY view+decline wrote config: %v", err)
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatalf("41-manifest PTY view+decline wrote state: %v", err)
	}
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Fatalf("41-manifest PTY view+decline wrote cache: %v", err)
	}
	after := snapshotCLITreeForToolHints(t, home)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("41-manifest PTY left filesystem residue: before=%v after=%v", before, after)
	}
}

func toolExeSuffixForHintTest() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}
