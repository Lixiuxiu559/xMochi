package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode"
)

func writeInitCLIFIxture(t *testing.T, root string, manifests [][2]string) {
	t.Helper()
	for _, m := range manifests {
		p := filepath.Join(root, filepath.FromSlash(m[0]))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(m[1]), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCLIInitPureTemplateCompactViewAndGuidancePTY(t *testing.T) {
	bin := buildTestBinary(t, "v0.4.1")
	home := evalTempDir(t)
	env, state, _ := isolatedUninstallEnv(t, home)
	project := filepath.Join(home, "project")
	writeInitCLIFIxture(t, project, [][2]string{
		{"modules/m1/pom.xml", "<project></project>\n"},
		{"modules/m2/pom.xml", "<project></project>\n"},
		{"web/package.json", `{"name":"web-ui","version":"1.0.0"}` + "\n"},
		{"py/pyproject.toml", "[project]\nname = \"py\"\nversion = \"0.1.0\"\n"},
	})

	out, _, code := runPty(t, bin, []string{"init"}, env, project, "v\nn\n")
	if code != 2 {
		t.Fatalf("view then decline code=%d out=%s", code, out)
	}
	for _, want := range []string{
		"清单汇总: pom.xml 2, package.json 1, pyproject.toml 1",
		"暂不能检查：",
		"仅生成配置模板",
		"生成配置模板？[y/N]（v 查看详情）",
		"计划变更与缺口:",
		"change modules-m1/modules-m1 [add]",
		"gap modules-m1/modules-m1-tests [missing_entry]",
		"未确认（默认拒绝）",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("pty view output missing %q: %s", want, out)
		}
	}
	start := strings.Index(out, "xMochi init")
	prompt := strings.Index(out, "生成配置模板？")
	if start < 0 || prompt < start {
		t.Fatalf("compact summary/prompt markers missing: %q", out)
	}
	if n := strings.Count(out[start:prompt], "\n"); n > 7 {
		t.Fatalf("compact first screen should be about 8 lines, got %d newlines: %q", n, out[start:prompt])
	}
	compact := out[start:prompt]
	for _, forbidden := range []string{"trust", "registry", "可编辑骨架", "骨架", "v 查看详情", "查看完整计划", "v/view"} {
		if strings.Contains(compact, forbidden) {
			t.Fatalf("compact first screen contains forbidden term %q: %q", forbidden, compact)
		}
	}
	if strings.Count(out, "v 查看详情") != 1 {
		t.Fatalf("pty view hint must appear once: %q", out)
	}
	if existsCLI(filepath.Join(project, ".xmochi", "project.json")) {
		t.Fatal("view then decline wrote config")
	}
	if existsCLI(filepath.Join(state, "trust.json")) || existsCLI(filepath.Join(state, "registry")) {
		t.Fatal("view then decline wrote state authorization")
	}

	out, _, code = runPty(t, bin, []string{"init"}, env, project, "v\ny\n")
	if code != 2 {
		t.Fatalf("view then confirm code=%d out=%s", code, out)
	}
	for _, want := range []string{
		"已生成配置模板:",
		"尚未就绪：当前不能直接检查",
		"重新运行 xmochi init",
		"README.md#配置上手xmochiprojectjson",
		"README.en.md#configuration-quick-start-xmochiprojectjson",
		"docs/usage.md#维护者一次设置",
		"docs/usage.en.md#maintainer-one-time-setup",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("pty skeleton guidance missing %q: %s", want, out)
		}
	}
	if strings.Contains(out, "xmochi check") {
		t.Fatalf("pty skeleton guidance must not tell the user to run check: %s", out)
	}
	if !existsCLI(filepath.Join(project, ".xmochi", "project.json")) {
		t.Fatal("skeleton config missing after PTY confirmation")
	}
	if existsCLI(filepath.Join(state, "trust.json")) || existsCLI(filepath.Join(state, "registry")) {
		t.Fatal("skeleton commit wrote trust/registry")
	}

	if _, err := exec.LookPath("gofmt"); err != nil {
		t.Skip("gofmt unavailable for mixed PTY review")
	}
	home2 := evalTempDir(t)
	env2, state2, _ := isolatedUninstallEnv(t, home2)
	project2 := filepath.Join(home2, "mixed")
	writeInitCLIFIxture(t, project2, [][2]string{
		{"go.mod", "module example.com/mixed\n\ngo 1.24\n"},
		{"main.go", "package main\n\nfunc main() {}\n"},
		{"mod1/pom.xml", "<project></project>\n"},
		{"mod2/pom.xml", "<project></project>\n"},
		{"mod3/pom.xml", "<project></project>\n"},
	})
	out, _, code = runPty(t, bin, []string{"init"}, env2, project2, "n\n")
	if code != 2 {
		t.Fatalf("mixed pty decline code=%d out=%s", code, out)
	}
	for _, want := range []string{
		"  gap [missing_entry] required=true x3:",
		"检查 root-gofmt [Go 格式检查（gofmt -l）]",
		`命令 argv: ["gofmt","-l"]`,
		`scope=["."]`,
		"trust.json",
		"registry",
		"探测隔离边界",
		"不会自动安装工具",
		"不代表测试通过或覆盖率",
		"未确认（默认拒绝）",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("mixed pty output missing %q: %s", want, out)
		}
	}
	if strings.Count(out, "missing_entry") != 1 {
		t.Fatalf("mixed pty repeated missing_entry gap not collapsed: %s", out)
	}
	if existsCLI(filepath.Join(project2, ".xmochi", "project.json")) ||
		existsCLI(filepath.Join(state2, "trust.json")) ||
		existsCLI(filepath.Join(state2, "registry")) {
		t.Fatal("mixed decline wrote project/state files")
	}
}

func docSlug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "`", "")
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == ' ' {
			b.WriteRune(r)
		}
	}
	return strings.ReplaceAll(b.String(), " ", "-")
}

func docAnchors(text string) map[string]bool {
	out := map[string]bool{}
	inCode := false
	for _, line := range strings.Split(text, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "```") {
			inCode = !inCode
			continue
		}
		if inCode || !strings.HasPrefix(trim, "#") {
			continue
		}
		line = strings.TrimLeft(trim, "#")
		line = strings.TrimSpace(line)
		if line != "" {
			out[docSlug(line)] = true
		}
	}
	return out
}

func TestDocsLinksAnchorsExamplesAndChangelogSynced(t *testing.T) {
	root := filepath.Join("..", "..")
	docs := map[string]string{}
	for _, rel := range []string{"README.md", "README.en.md", "docs/usage.md", "docs/usage.en.md"} {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		docs[rel] = string(b)
	}
	changelog, err := os.ReadFile(filepath.Join(root, "CHANGELOG.md"))
	if err != nil {
		t.Fatal(err)
	}
	cl := string(changelog)
	for _, want := range []string{"xmochi uninstall [--purge]", "生成配置模板？[y/N]（v 查看详情）", "`v`/`view`/`查看`"} {
		if !strings.Contains(cl, want) {
			t.Fatalf("CHANGELOG missing %q", want)
		}
	}
	for _, rel := range []string{"docs/usage.md", "docs/usage.en.md"} {
		if !strings.Contains(docs[rel], "生成配置模板？[y/N]（v 查看详情）") || !strings.Contains(docs[rel], "v`/`view`/`查看`") {
			t.Fatalf("%s missing pure-template view/prompt sync", rel)
		}
	}
	for _, rel := range []string{"docs/usage.md", "docs/usage.en.md"} {
		if !strings.Contains(docs[rel], "<id>--<receiptDigest>.json") || strings.Contains(docs[rel], "<id>[-<binding>]") {
			t.Fatalf("%s proposal filename separator not synced", rel)
		}
	}
	if !strings.Contains(docs["docs/usage.md"], "同步成功") || !strings.Contains(docs["docs/usage.md"], "异步待清理") ||
		!strings.Contains(docs["docs/usage.en.md"], "synchronous success") || !strings.Contains(docs["docs/usage.en.md"], "asynchronous pending cleanup") {
		t.Fatal("Windows synchronous vs asynchronous cleanup wording not synced")
	}
	for _, want := range []string{"replaced", "still_present", "query_failed", "独占私有隔离目录", "固定句柄", "unlink-by-fd", "不按路径删除未核实对象", "O_DIRECTORY|O_NOFOLLOW", "sticky", "替代空目录", "两个名称", "pendingCleanup", "sticky 源条目", "有效用户", "恢复链接已创建", "已核实原件恢复"} {
		if !strings.Contains(docs["docs/usage.md"], want) {
			t.Fatalf("Chinese usage missing R3 safety wording %q", want)
		}
	}
	for _, want := range []string{"replaced", "still_present", "query_failed", "private isolation directory", "pinned handle", "unlink-by-fd", "never guide users to delete unverified objects by path", "O_DIRECTORY|O_NOFOLLOW", "sticky", "replacement empty directories", "both names", "pendingCleanup", "sticky source-entry", "effective user", "restore link created", "verified original restored"} {
		if !strings.Contains(docs["docs/usage.en.md"], want) {
			t.Fatalf("English usage missing R3 safety wording %q", want)
		}
	}
	helpText := uninstallHelp()
	for _, want := range []string{"synchronously", "pending_cleanup", "no-replace", "read-only empty", "still_present", "query_failed", "unlink-by-fd", "private\nisolation", "O_DIRECTORY|O_NOFOLLOW", "sticky", "replacement empty", "two names", "sticky source-entry", "effective user", "restore-link-created", "verified-original-restored", "staging residual"} {
		if !strings.Contains(helpText, want) {
			t.Fatalf("uninstall help missing %q", want)
		}
	}
	if !strings.Contains(docs["README.md"], "每次符合条件的运行") || !strings.Contains(docs["README.en.md"], "each eligible run") ||
		!strings.Contains(docs["docs/usage.md"], "每次符合条件的运行") || !strings.Contains(docs["docs/usage.en.md"], "per eligible run") {
		t.Fatal("Sonar automatic upload wording is not synchronized as per-eligible-run")
	}
	linkRE := regexp.MustCompile(`!?\[[^\]]*\]\(([^)]+)\)`)
	codeRE := regexp.MustCompile("(?s)```.*?```")
	for rel, text := range docs {
		clean := codeRE.ReplaceAllString(text, "")
		for _, m := range linkRE.FindAllStringSubmatch(clean, -1) {
			link := strings.TrimSpace(m[1])
			if strings.HasPrefix(link, "http://") || strings.HasPrefix(link, "https://") || strings.HasPrefix(link, "mailto:") {
				continue
			}
			filePart, anchor, hasAnchor := strings.Cut(link, "#")
			target := rel
			if filePart != "" {
				target = filepath.ToSlash(filepath.Clean(filepath.Join(filepath.Dir(rel), filePart)))
			}
			targetText, ok := docs[target]
			if !ok {
				b, rerr := os.ReadFile(filepath.Join(root, filepath.FromSlash(target)))
				if rerr != nil {
					t.Fatalf("%s link %q target missing", rel, link)
				}
				targetText = string(b)
			}
			if hasAnchor && !docAnchors(targetText)[anchor] {
				t.Fatalf("%s link %q anchor missing in %s", rel, link, target)
			}
		}
	}
	jsonRE := regexp.MustCompile("(?s)```json\r?\n(.*?)```")
	var examples []map[string]any
	for _, rel := range []string{"README.md", "README.en.md"} {
		matches := jsonRE.FindAllStringSubmatch(docs[rel], -1)
		if len(matches) != 1 {
			t.Fatalf("%s expected 1 json block, got %d", rel, len(matches))
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(matches[0][1]), &obj); err != nil {
			t.Fatalf("%s JSON example invalid: %v", rel, err)
		}
		examples = append(examples, obj)
	}
	if len(examples) != 2 {
		t.Fatal("missing README JSON examples")
	}
	a, _ := json.Marshal(examples[0])
	b, _ := json.Marshal(examples[1])
	if string(a) != string(b) {
		t.Fatalf("README JSON examples differ: %s vs %s", a, b)
	}
}
