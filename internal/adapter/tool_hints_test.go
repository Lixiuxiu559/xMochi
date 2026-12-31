package adapter

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func canonicalToolTestRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func writeToolTestFile(t *testing.T, path, content string, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, perm); err != nil {
		t.Fatal(err)
	}
}

func toolHintByName(t *testing.T, hints []core.ToolHint, tool string) core.ToolHint {
	t.Helper()
	for _, h := range hints {
		if h.Tool == tool {
			return h
		}
	}
	t.Fatalf("missing tool hint %q in %+v", tool, hints)
	return core.ToolHint{}
}

func TestDiscoverToolHintsDeclaredOnlyAndNoNoise(t *testing.T) {
	emptyBin := t.TempDir()
	t.Setenv("PATH", emptyBin)

	root := canonicalToolTestRoot(t)
	writeToolTestFile(t, filepath.Join(root, "java", "pom.xml"),
		`<project><build><plugins><plugin><artifactId>maven-checkstyle-plugin</artifactId></plugin></plugins></build></project>`+"\n", 0o644)
	writeToolTestFile(t, filepath.Join(root, "web", "package.json"),
		`{"name":"web","devDependencies":{"eslint":"^9.0.0"},"scripts":{"lint":"eslint ."},"eslintConfig":{"root":true}}`+"\n", 0o644)

	disc, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(disc.Modules) != 2 {
		t.Fatalf("module discovery changed: %+v", disc.Modules)
	}
	if len(disc.ToolHints) != 2 {
		t.Fatalf("expected checkstyle+eslint hints, got %+v", disc.ToolHints)
	}
	cs := toolHintByName(t, disc.ToolHints, "checkstyle")
	if cs.Status != core.ToolHintStatusDeclaredOnly || cs.Source != "" || !cs.ReadOnly || len(cs.Declarations) != 1 || len(cs.Entries) != 0 || cs.Next == "" {
		t.Fatalf("unexpected checkstyle hint: %+v", cs)
	}
	if cs.Declarations[0].Path != "java/pom.xml" || !strings.Contains(cs.Declarations[0].Detail, "maven-checkstyle-plugin") {
		t.Fatalf("unexpected checkstyle declaration: %+v", cs.Declarations[0])
	}
	es := toolHintByName(t, disc.ToolHints, "eslint")
	if es.Status != core.ToolHintStatusDeclaredOnly || es.Source != "" || len(es.Declarations) != 1 || len(es.Entries) != 0 || es.Next == "" {
		t.Fatalf("unexpected eslint hint: %+v", es)
	}
	if es.Declarations[0].Path != "web/package.json" ||
		!strings.Contains(es.Declarations[0].Detail, "devDependencies: eslint") ||
		!strings.Contains(es.Declarations[0].Detail, "scripts: lint=eslint .") ||
		!strings.Contains(es.Declarations[0].Detail, "eslintConfig") {
		t.Fatalf("unexpected eslint declaration: %+v", es.Declarations[0])
	}
	if len(cs.Limitations) == 0 || len(es.Limitations) == 0 {
		t.Fatalf("scope limitations missing: cs=%v es=%v", cs.Limitations, es.Limitations)
	}

	// Go/Python-only project must not add Checkstyle/ESLint noise even when
	// PATH contains unrelated Maven/Gradle/ESLint executables.
	bin := t.TempDir()
	for _, name := range []string{"mvn", "gradle", "eslint"} {
		writeToolTestFile(t, filepath.Join(bin, name+toolExeSuffix()), "#!/bin/sh\nexit 0\n", 0o755)
	}
	t.Setenv("PATH", bin)
	quiet := canonicalToolTestRoot(t)
	writeToolTestFile(t, filepath.Join(quiet, "go.mod"), "module example.com/quiet\n\ngo 1.24\n", 0o644)
	writeToolTestFile(t, filepath.Join(quiet, "pyproject.toml"), "[project]\nname = \"quiet\"\n", 0o644)
	disc2, err := Discover(quiet)
	if err != nil {
		t.Fatal(err)
	}
	if len(disc2.ToolHints) != 0 {
		t.Fatalf("Go/Python-only project must not get tool hints: %+v", disc2.ToolHints)
	}
}

func toolExeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

func TestDiscoverToolHintsPathOnlyAndNoExecution(t *testing.T) {
	root := canonicalToolTestRoot(t)
	writeToolTestFile(t, filepath.Join(root, "java", "pom.xml"), "<project></project>\n", 0o644)
	writeToolTestFile(t, filepath.Join(root, "web", "package.json"), `{"name":"web"}`+"\n", 0o644)

	bin := t.TempDir()
	marker := filepath.Join(root, "executed.marker")
	for _, name := range []string{"mvn", "gradle", "eslint"} {
		writeToolTestFile(t, filepath.Join(bin, name+toolExeSuffix()), "#!/bin/sh\necho executed >> '"+marker+"'\nexit 0\n", 0o755)
	}
	t.Setenv("PATH", bin)

	disc, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(disc.ToolHints) != 2 {
		t.Fatalf("expected two path-only hints: %+v", disc.ToolHints)
	}
	cs := toolHintByName(t, disc.ToolHints, "checkstyle")
	if cs.Status != core.ToolHintStatusEntryFound || cs.Source != core.ToolHintSourcePath {
		t.Fatalf("checkstyle PATH-only status wrong: %+v", cs)
	}
	if len(cs.Declarations) != 0 || len(cs.Entries) < 1 {
		t.Fatalf("checkstyle PATH-only evidence wrong: %+v", cs)
	}
	for _, e := range cs.Entries {
		if e.Source != core.ToolHintSourcePath || !e.Executable || !e.NeedsAuthorization || e.Path == "" {
			t.Fatalf("checkstyle PATH entry wrong: %+v", e)
		}
	}
	if !strings.Contains(cs.Summary, "仅发现 PATH") || !strings.Contains(cs.Summary, "不冒充项目已装") {
		t.Fatalf("checkstyle PATH summary must not claim project install: %q", cs.Summary)
	}
	es := toolHintByName(t, disc.ToolHints, "eslint")
	if es.Status != core.ToolHintStatusEntryFound || es.Source != core.ToolHintSourcePath {
		t.Fatalf("eslint PATH-only status wrong: %+v", es)
	}
	if len(es.Declarations) != 0 || len(es.Entries) != 1 || es.Entries[0].Source != core.ToolHintSourcePath || !es.Entries[0].Executable {
		t.Fatalf("eslint PATH-only evidence wrong: %+v", es)
	}
	if !strings.Contains(es.Summary, "仅发现 PATH") || !strings.Contains(es.Summary, "不表示项目已声明/已安装") {
		t.Fatalf("eslint PATH summary wrong: %q", es.Summary)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("discovery executed a PATH tool: %v", err)
	}
}

func TestDiscoverToolHintsLocalDependencyWrapperAndSymlinkCaveats(t *testing.T) {
	emptyBin := t.TempDir()
	t.Setenv("PATH", emptyBin)
	root := canonicalToolTestRoot(t)
	writeToolTestFile(t, filepath.Join(root, "pom.xml"),
		`<project><build><plugins><plugin><artifactId>maven-checkstyle-plugin</artifactId></plugin></plugins></build></project>`+"\n", 0o644)
	writeToolTestFile(t, filepath.Join(root, "package.json"), `{"name":"web","devDependencies":{"eslint":"9"}}`+"\n", 0o644)
	writeToolTestFile(t, filepath.Join(root, ".gitignore"), "node_modules/\n", 0o644)
	marker := filepath.Join(root, "executed.marker")
	wrapperName := "mvnw"
	if runtime.GOOS == "windows" {
		wrapperName = "mvnw.cmd"
	}
	writeToolTestFile(t, filepath.Join(root, wrapperName), "#!/bin/sh\necho wrapper >> '"+marker+"'\n", 0o755)
	writeToolTestFile(t, filepath.Join(root, "node_modules", ".bin", "eslint"), "#!/bin/sh\necho eslint >> '"+marker+"'\n", 0o755)

	disc, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	cs := toolHintByName(t, disc.ToolHints, "checkstyle")
	if cs.Status != core.ToolHintStatusIndeterminate || cs.Source != core.ToolHintSourceProjectLocal {
		t.Fatalf("wrapper-only checkstyle should be indeterminate: %+v", cs)
	}
	foundWrapper := false
	for _, e := range cs.Entries {
		if e.OnlyWrapper {
			foundWrapper = true
			if !strings.Contains(e.Detail, "wrapper") || !strings.Contains(e.Detail, "不能确认") || !e.NeedsAuthorization {
				t.Fatalf("wrapper entry caveat wrong: %+v", e)
			}
		}
	}
	if !foundWrapper {
		t.Fatalf("wrapper entry missing: %+v", cs.Entries)
	}
	if !strings.Contains(cs.Summary, "wrapper") || !strings.Contains(cs.Summary, "无法确认") {
		t.Fatalf("checkstyle wrapper summary wrong: %q", cs.Summary)
	}
	if strings.Contains(cs.Summary, "插件已装") && !strings.Contains(cs.Summary, "无法确认") {
		t.Fatalf("checkstyle wrapper must not claim plugin installed: %q", cs.Summary)
	}

	es := toolHintByName(t, disc.ToolHints, "eslint")
	if es.Status != core.ToolHintStatusEntryFound || es.Source != core.ToolHintSourceProjectLocal {
		t.Fatalf("local node_modules entry status wrong: %+v", es)
	}
	foundLocal := false
	for _, e := range es.Entries {
		if e.Source == core.ToolHintSourceProjectLocal && strings.Contains(e.Path, "node_modules/.bin/eslint") {
			foundLocal = true
			if !e.IgnoredDir || e.SnapshotGuaranteed == nil || *e.SnapshotGuaranteed || !e.NeedsAuthorization {
				t.Fatalf("local dependency entry caveat wrong: %+v", e)
			}
			if !strings.Contains(e.Detail, "不保证进入快照") {
				t.Fatalf("local dependency entry detail missing snapshot caveat: %q", e.Detail)
			}
		}
	}
	if !foundLocal {
		t.Fatalf("local eslint entry missing: %+v", es.Entries)
	}
	if !strings.Contains(es.Summary, "快照不可保证") || strings.Contains(es.Summary, "通过") && !strings.Contains(es.Summary, "不声称") {
		t.Fatalf("eslint local summary must carry snapshot caveat without pass claim: %q", es.Summary)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("discovery executed local entry/wrapper: %v", err)
	}

	// A present dependency entry without the executable bit is still a
	// project-local entry clue with explicit unconfirmed/snapshot caveats.
	root3 := canonicalToolTestRoot(t)
	writeToolTestFile(t, filepath.Join(root3, "package.json"), `{"name":"web","devDependencies":{"eslint":"9"}}`+"\n", 0o644)
	writeToolTestFile(t, filepath.Join(root3, "node_modules", ".bin", "eslint"), "#!/bin/sh\nexit 0\n", 0o644)
	disc3, err := Discover(root3)
	if err != nil {
		t.Fatal(err)
	}
	es3 := toolHintByName(t, disc3.ToolHints, "eslint")
	if es3.Status != core.ToolHintStatusEntryFound || es3.Source != core.ToolHintSourceProjectLocal {
		t.Fatalf("non-executable local entry should remain a project-local clue: %+v", es3)
	}
	if !strings.Contains(es3.Summary, "快照不可保证") || !strings.Contains(es3.Summary, "不声称可运行") || strings.Contains(es3.Summary, "通过") && !strings.Contains(es3.Summary, "不声称") {
		t.Fatalf("non-executable local entry caveat wrong: %q", es3.Summary)
	}

	if runtime.GOOS != "windows" {
		root2 := canonicalToolTestRoot(t)
		writeToolTestFile(t, filepath.Join(root2, "package.json"), `{"name":"web","devDependencies":{"eslint":"9"}}`+"\n", 0o644)
		writeToolTestFile(t, filepath.Join(root2, "node_modules", "eslint", "bin", "eslint.js"), "#!/usr/bin/env node\n", 0o755)
		if err := os.MkdirAll(filepath.Join(root2, "node_modules", ".bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("../eslint/bin/eslint.js", filepath.Join(root2, "node_modules", ".bin", "eslint")); err != nil {
			t.Fatal(err)
		}
		disc2, err := Discover(root2)
		if err != nil {
			t.Fatal(err)
		}
		es2 := toolHintByName(t, disc2.ToolHints, "eslint")
		if es2.Status != core.ToolHintStatusEntryFound {
			t.Fatalf("symlink local entry should still be an entry clue: %+v", es2)
		}
		found := false
		for _, e := range es2.Entries {
			if e.Symlink && !e.Executable && strings.Contains(e.Detail, "符号链接") {
				found = true
			}
		}
		if !found {
			t.Fatalf("symlink caveat missing: %+v", es2.Entries)
		}
	}
}

func TestDiscoverToolHintsSameDirSharedCluesAndParseFailures(t *testing.T) {
	emptyBin := t.TempDir()
	t.Setenv("PATH", emptyBin)
	root := canonicalToolTestRoot(t)
	writeToolTestFile(t, filepath.Join(root, "pom.xml"),
		`<project><build><plugins><plugin><artifactId>maven-checkstyle-plugin</artifactId></plugin></plugins></build></project>`+"\n", 0o644)
	writeToolTestFile(t, filepath.Join(root, "package.json"), `{"name":"root","devDependencies":{"eslint":"9"}}`+"\n", 0o644)
	writeToolTestFile(t, filepath.Join(root, "checkstyle.xml"), `<module name="Checker"></module>`+"\n", 0o644)
	writeToolTestFile(t, filepath.Join(root, ".eslintrc.json"), `{"root":true}`+"\n", 0o644)

	disc, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(disc.Modules) != 1 {
		t.Fatalf("same-dir module dedupe changed: %+v", disc.Modules)
	}
	if len(disc.ToolHints) != 2 {
		t.Fatalf("same-dir dual manifests must produce both tool hints: %+v", disc.ToolHints)
	}
	cs := toolHintByName(t, disc.ToolHints, "checkstyle")
	es := toolHintByName(t, disc.ToolHints, "eslint")
	if len(cs.Declarations) != 2 || len(es.Declarations) != 2 {
		t.Fatalf("same-dir declarations wrong: cs=%+v es=%+v", cs.Declarations, es.Declarations)
	}

	// Shared root config covers multiple modules and is deduped into one clue.
	shared := canonicalToolTestRoot(t)
	writeToolTestFile(t, filepath.Join(shared, "config", "checkstyle", "checkstyle.xml"), `<module name="Checker"></module>`+"\n", 0o644)
	writeToolTestFile(t, filepath.Join(shared, ".eslintrc.json"), `{"root":true}`+"\n", 0o644)
	for _, name := range []string{"a", "b"} {
		writeToolTestFile(t, filepath.Join(shared, "java", name, "pom.xml"),
			`<project><build><plugins><plugin><artifactId>maven-checkstyle-plugin</artifactId></plugin></plugins></build></project>`+"\n", 0o644)
		writeToolTestFile(t, filepath.Join(shared, "web", name, "package.json"),
			`{"name":"`+name+`","devDependencies":{"eslint":"9"}}`+"\n", 0o644)
	}
	disc2, err := Discover(shared)
	if err != nil {
		t.Fatal(err)
	}
	cs2 := toolHintByName(t, disc2.ToolHints, "checkstyle")
	es2 := toolHintByName(t, disc2.ToolHints, "eslint")
	if cs2.ModuleCount != 2 || es2.ModuleCount != 2 {
		t.Fatalf("shared clue module counts wrong: cs=%+v es=%+v", cs2, es2)
	}
	if cs2.SharedClueCount != 1 || es2.SharedClueCount != 1 {
		t.Fatalf("shared clue counts wrong: cs=%d es=%d", cs2.SharedClueCount, es2.SharedClueCount)
	}
	checkShared := func(clues []core.ToolHintClue, path string) {
		t.Helper()
		for _, c := range clues {
			if c.Path == path {
				if !c.Shared || len(c.Modules) != 2 {
					t.Fatalf("clue %s not shared across modules: %+v", path, c)
				}
				return
			}
		}
		t.Fatalf("shared clue %s missing: %+v", path, clues)
	}
	checkShared(cs2.Declarations, "config/checkstyle/checkstyle.xml")
	checkShared(es2.Declarations, ".eslintrc.json")

	// Parse failures must be indeterminate with explicit scope/parse limitations.
	broken := canonicalToolTestRoot(t)
	writeToolTestFile(t, filepath.Join(broken, "pom.xml"), `<project><build>`+"\n", 0o644)
	writeToolTestFile(t, filepath.Join(broken, "package.json"), `{"dependencies":`+"\n", 0o644)
	disc3, err := Discover(broken)
	if err != nil {
		t.Fatal(err)
	}
	cs3 := toolHintByName(t, disc3.ToolHints, "checkstyle")
	es3 := toolHintByName(t, disc3.ToolHints, "eslint")
	if cs3.Status != core.ToolHintStatusIndeterminate || es3.Status != core.ToolHintStatusIndeterminate {
		t.Fatalf("parse failures must be indeterminate: cs=%+v es=%+v", cs3, es3)
	}
	hasParseLimit := func(lims []string) bool {
		for _, l := range lims {
			if strings.Contains(l, "解析/读取失败") {
				return true
			}
		}
		return false
	}
	if !hasParseLimit(cs3.Limitations) || !hasParseLimit(es3.Limitations) {
		t.Fatalf("parse limitations missing: cs=%v es=%v", cs3.Limitations, es3.Limitations)
	}
}

func TestDiscoverToolHintsScopeDepthAndUnreadable(t *testing.T) {
	emptyBin := t.TempDir()
	t.Setenv("PATH", emptyBin)
	root := canonicalToolTestRoot(t)
	writeToolTestFile(t, filepath.Join(root, "pom.xml"), "<project></project>\n", 0o644)
	// Depth 5 directory is skipped by the existing Discover traversal; a
	// shallow Java manifest exists but no checkstyle evidence, so the depth
	// limit makes "not found" indeterminate instead of silently claiming none.
	writeToolTestFile(t, filepath.Join(root, "a", "b", "c", "d", "e", "pom.xml"),
		`<project><build><plugins><plugin><artifactId>maven-checkstyle-plugin</artifactId></plugin></plugins></build></project>`+"\n", 0o644)
	disc, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	cs := toolHintByName(t, disc.ToolHints, "checkstyle")
	if cs.Status != core.ToolHintStatusIndeterminate {
		t.Fatalf("depth-limited scan must be indeterminate: %+v", cs)
	}
	hasDepth := false
	for _, l := range cs.Limitations {
		if strings.Contains(l, "扫描深度上限 4") {
			hasDepth = true
		}
	}
	if !hasDepth {
		t.Fatalf("depth limitation missing: %v", cs.Limitations)
	}
	for _, m := range disc.Modules {
		if strings.Contains(m.Root, "a/b/c/d/e") {
			t.Fatalf("existing module discovery should still skip depth >4: %+v", m)
		}
	}

	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("unreadable directory check requires non-root POSIX")
	}
	root2 := canonicalToolTestRoot(t)
	writeToolTestFile(t, filepath.Join(root2, "pom.xml"), "<project></project>\n", 0o644)
	unreadable := filepath.Join(root2, "locked")
	if err := os.MkdirAll(unreadable, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(unreadable, 0o700) })
	if err := os.Chmod(unreadable, 0o000); err != nil {
		t.Fatal(err)
	}
	disc2, err := Discover(root2)
	if err != nil {
		t.Fatal(err)
	}
	cs2 := toolHintByName(t, disc2.ToolHints, "checkstyle")
	if cs2.Status != core.ToolHintStatusIndeterminate {
		t.Fatalf("unreadable scan must be indeterminate: %+v", cs2)
	}
	hasUnreadable := false
	for _, l := range cs2.Limitations {
		if strings.Contains(l, "不可读路径") {
			hasUnreadable = true
		}
	}
	if !hasUnreadable {
		t.Fatalf("unreadable limitation missing: %v", cs2.Limitations)
	}
}
