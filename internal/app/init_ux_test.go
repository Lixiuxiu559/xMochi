package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/adapter"
)

func newInitUXTestApp(t *testing.T) (string, *App, *adapter.Env) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "fixture")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	env := &adapter.Env{Cwd: root, StateDir: filepath.Join(base, "state"), CacheDir: filepath.Join(base, "cache"), Clock: time.Now}
	t.Cleanup(func() {
		for _, dir := range []string{env.StateDir, env.CacheDir, root} {
			_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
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
	return root, New(env), env
}

func writeInitUXPureTemplates(t *testing.T, root string) {
	t.Helper()
	for i := 1; i <= 2; i++ {
		dir := filepath.Join(root, "modules", "m0"+string(rune('0'+i)))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(dir, "pom.xml"), "<project></project>\n", 0o644)
	}
	writeTestFile(t, filepath.Join(root, "web", "package.json"), `{"name":"web-ui","version":"1.0.0"}`+"\n", 0o644)
	writeTestFile(t, filepath.Join(root, "py", "pyproject.toml"), "[project]\nname = \"py\"\nversion = \"0.1.0\"\n", 0o644)
}

func TestInitUXPureTemplateCompactSummaryAndViewAreNonConfirming(t *testing.T) {
	root, a, env := newInitUXTestApp(t)
	writeInitUXPureTemplates(t, root)

	var out bytes.Buffer
	if code := a.RunInitInteractive(InitRequest{}, strings.NewReader("n\n"), &out); code != 2 {
		t.Fatalf("decline code=%d out=%s", code, out.String())
	}
	text := out.String()
	for _, want := range []string{
		"清单汇总: pom.xml 2, package.json 1, pyproject.toml 1",
		"暂不能检查：当前没有可授权执行的内置检查或已配置执行入口。",
		"仅生成配置模板：只处理上述项目配置文件，不运行工具、不授权、不上传数据；生成后仍需补齐配置并重新运行 xmochi init。",
		"生成配置模板？[y/N]（v 查看详情）",
		"未确认（默认拒绝）",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("compact summary missing %q: %s", want, text)
		}
	}
	if strings.Contains(text, "计划变更与缺口:") || strings.Contains(text, "  change ") || strings.Contains(text, "  gap ") {
		t.Fatalf("compact default must not dump full plan: %s", text)
	}
	idx := strings.Index(text, "生成配置模板？")
	if idx < 0 || strings.Count(text[:idx], "\n") > 7 {
		t.Fatalf("compact summary should stay within ~8 lines: %q", text[:idx])
	}
	compact := text[:idx]
	for _, forbidden := range []string{"trust", "registry", "可编辑骨架", "骨架", "v 查看详情", "查看完整计划", "v/view"} {
		if strings.Contains(compact, forbidden) {
			t.Fatalf("compact summary contains forbidden internal/repeated term %q: %s", forbidden, compact)
		}
	}
	if strings.Count(text, "v 查看详情") != 1 {
		t.Fatalf("view hint must appear exactly once: %s", text)
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi", "project.json")); !os.IsNotExist(err) {
		t.Fatal("decline wrote config")
	}

	// Viewing the complete plan is not consent; EOF or refusal must still leave
	// zero project/state writes.
	out.Reset()
	if code := a.RunInitInteractive(InitRequest{}, strings.NewReader("v\nn\n"), &out); code != 2 {
		t.Fatalf("view then decline code=%d out=%s", code, out.String())
	}
	text = out.String()
	if strings.Count(text, "计划变更与缺口:") != 1 ||
		!strings.Contains(text, "  change modules-m01/modules-m01 [add]") ||
		!strings.Contains(text, "  gap modules-m01/modules-m01-tests [missing_entry]") ||
		!strings.Contains(text, "生成配置模板？[y/N] ") ||
		strings.Count(text, "v 查看详情") != 1 ||
		!strings.Contains(text, "未确认（默认拒绝）") {
		t.Fatalf("view must show full plan then remain unconfirmed without repeating view hint: %s", text)
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi", "project.json")); !os.IsNotExist(err) {
		t.Fatal("view then decline wrote config")
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "trust.json")); !os.IsNotExist(err) {
		t.Fatal("view then decline wrote trust")
	}

	// Viewing then confirming writes only the editable skeleton and prints the
	// bilingual README/usage anchors plus explicit next-step guidance.
	out.Reset()
	if code := a.RunInitInteractive(InitRequest{}, strings.NewReader("v\ny\n"), &out); code != 2 {
		t.Fatalf("view then confirm code=%d out=%s", code, out.String())
	}
	text = out.String()
	for _, want := range []string{
		"已生成配置模板:",
		"尚未就绪：当前不能直接检查；未生成授权记录，未执行工具。",
		"重新运行 xmochi init",
		"README.md#配置上手xmochiprojectjson",
		"README.en.md#configuration-quick-start-xmochiprojectjson",
		"docs/usage.md#维护者一次设置",
		"docs/usage.en.md#maintainer-one-time-setup",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("skeleton guidance missing %q: %s", want, text)
		}
	}
	if strings.Contains(text, "xmochi check") {
		t.Fatalf("skeleton guidance must not tell the user to run check directly: %s", text)
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi", "project.json")); err != nil {
		t.Fatalf("skeleton config missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "trust.json")); !os.IsNotExist(err) {
		t.Fatal("skeleton wrote trust")
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "registry")); !os.IsNotExist(err) {
		t.Fatal("skeleton wrote registry")
	}
}

func TestInitUXPureTemplateAcceptsSkeletonAlias(t *testing.T) {
	root, a, env := newInitUXTestApp(t)
	writeInitUXPureTemplates(t, root)
	var out bytes.Buffer
	if code := a.RunInitInteractive(InitRequest{}, strings.NewReader("skeleton\n"), &out); code != 2 {
		t.Fatalf("skeleton alias code=%d out=%s", code, out.String())
	}
	if !strings.Contains(out.String(), "已生成配置模板") || !strings.Contains(out.String(), "尚未就绪") {
		t.Fatalf("skeleton alias output wrong: %s", out.String())
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi", "project.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "trust.json")); !os.IsNotExist(err) {
		t.Fatal("skeleton alias wrote trust")
	}
}

func TestInitUXMixedCollapsesRepeatedGapsButKeepsReviewDetails(t *testing.T) {
	root, a, _ := newInitUXTestApp(t)
	writeTestFile(t, filepath.Join(root, "go.mod"), "module example.com/mixed\n\ngo 1.24\n", 0o644)
	writeTestFile(t, filepath.Join(root, "main.go"), "package main\n\nfunc main() {}\n", 0o644)
	for i := 1; i <= 3; i++ {
		dir := filepath.Join(root, "mod"+string(rune('0'+i)))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(dir, "pom.xml"), "<project></project>\n", 0o644)
	}
	var out bytes.Buffer
	if code := a.RunInitInteractive(InitRequest{}, strings.NewReader("n\n"), &out); code != 2 {
		t.Fatalf("mixed decline code=%d out=%s", code, out.String())
	}
	text := out.String()
	for _, want := range []string{
		"  gap [missing_entry] required=true x3:",
		"涉及: mod1/mod1-tests, mod2/mod2-tests, mod3/mod3-tests",
		"  change [add] required=true x3:",
		"检查 root-gofmt [Go 格式检查（gofmt -l）]",
		`命令 argv: ["gofmt","-l"]`,
		"tool=gofmt@1",
		`scope=["."]`,
		"trust.json",
		"registry",
		"探测隔离边界",
		"不会自动安装工具",
		"不代表测试通过或覆盖率",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("mixed review missing %q: %s", want, text)
		}
	}
	if strings.Count(text, "missing_entry") != 1 {
		t.Fatalf("repeated missing_entry gaps were not collapsed: %s", text)
	}
	if strings.Contains(text, "gap mod1/mod1-tests [missing_entry]") {
		t.Fatalf("mixed compact output still lists individual repeated gap: %s", text)
	}
}
