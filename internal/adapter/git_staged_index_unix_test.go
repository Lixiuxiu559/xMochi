//go:build !windows

package adapter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func TestStagedIndexCaptureQuotedAlternatePaths(t *testing.T) {
	base, repo, _, env := stagedTestNewRepo(t)
	caller := filepath.Join(base, "caller")
	if err := os.MkdirAll(caller, 0o755); err != nil {
		t.Fatal(err)
	}
	privateDir := filepath.Join(base, "private:objects")
	specialAlt := filepath.Join(base, `alt:with"quote and space`)
	if err := os.MkdirAll(privateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(specialAlt, 0o700); err != nil {
		t.Fatal(err)
	}
	altIndex := filepath.Join(base, "isolated:dir", "alt.index")
	if err := os.MkdirAll(filepath.Dir(altIndex), 0o700); err != nil {
		t.Fatal(err)
	}
	privEnv := append(append([]string{}, env...),
		"GIT_OBJECT_DIRECTORY="+privateDir,
		"GIT_ALTERNATE_OBJECT_DIRECTORIES="+filepath.Join(repo, ".git", "objects"),
	)
	altEnv := append(append([]string{}, env...),
		"GIT_OBJECT_DIRECTORY="+specialAlt,
		"GIT_ALTERNATE_OBJECT_DIRECTORIES="+filepath.Join(repo, ".git", "objects"),
	)
	configOID := stagedTestBlob(t, repo, privEnv, []byte("quoted-config\n"))
	dataOID := stagedTestBlob(t, repo, altEnv, []byte("quoted-data\n"))
	indexEnv := append(append([]string{}, env...), "GIT_INDEX_FILE="+altIndex)
	stagedTestRunGit(t, repo, indexEnv, nil, "update-index", "--add", "--cacheinfo", "100644,"+configOID+",.xmochi/project.json")
	stagedTestRunGit(t, repo, indexEnv, nil, "update-index", "--add", "--cacheinfo", "100644,"+dataOID+",data/file.txt")

	rel := func(p string) string {
		r, err := filepath.Rel(caller, p)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	t.Chdir(caller)
	stagedClearSelectionEnv(t)
	sep := string(alternateObjectPathSeparator())
	t.Setenv("GIT_INDEX_FILE", rel(altIndex))
	t.Setenv("GIT_OBJECT_DIRECTORY", rel(privateDir))
	altValue := quoteAlternateObjectPath(rel(specialAlt), alternateObjectPathSeparator()) +
		sep + quoteAlternateObjectPath(rel(filepath.Join(repo, ".git", "objects")), alternateObjectPathSeparator())
	t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", altValue)

	res := CaptureInitial(repo, &core.Config{}, "staged", nil)
	if res.Err != nil || res.BadScope || res.Snapshot == nil {
		t.Fatalf("quoted alternate path capture failed: err=%v bad=%v scope=%+v", res.Err, res.BadScope, res.Scope)
	}
	if got := string(res.Snapshot.Files[".xmochi/project.json"].Content); got != "quoted-config\n" {
		t.Fatalf("config = %q", got)
	}
	if got := string(res.Snapshot.Files["data/file.txt"].Content); got != "quoted-data\n" {
		t.Fatalf("data = %q", got)
	}
}

func TestStagedIndexCaptureUnreadableIndexBlocks(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read mode-000 files")
	}
	base, repo, _, env := stagedTestNewRepo(t)
	idx := filepath.Join(base, "unreadable.index")
	oid := stagedTestBlob(t, repo, env, []byte("x\n"))
	indexEnv := append(append([]string{}, env...), "GIT_INDEX_FILE="+idx)
	stagedTestRunGit(t, repo, indexEnv, nil, "update-index", "--add", "--cacheinfo", "100644,"+oid+",x.txt")
	if err := os.Chmod(idx, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(idx, 0o600) })
	stagedClearSelectionEnv(t)
	t.Setenv("GIT_INDEX_FILE", idx)
	res := CaptureInitial(repo, &core.Config{}, "staged", nil)
	if !res.BadScope || res.Scope.Reason == nil || *res.Scope.Reason == "" || res.Snapshot != nil {
		t.Fatalf("unreadable index must block, got %+v", res)
	}
}

func stagedTestCopyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestStagedIndexCaptureSymlinkParentPaths(t *testing.T) {
	base, repo, _, env := stagedTestNewRepo(t)
	pool := filepath.Join(base, "pool")
	anchor := filepath.Join(pool, "anchor")
	if err := os.MkdirAll(anchor, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(anchor, filepath.Join(repo, "linkdir")); err != nil {
		t.Fatal(err)
	}
	config := []byte("alt-config\n")
	rule := []byte("rule\n")
	script := []byte("#!/bin/sh\nexit 0\n")
	targetBad := []byte("BAD\n")
	targetGood := []byte("GOOD\n")
	for rel, content := range map[string][]byte{
		".xmochi/project.json": config,
		"rules/rule.txt":       rule,
		"tools/check.sh":       script,
		"src/Target.java":      targetGood,
	} {
		stagedTestWriteWorktree(t, repo, rel, content)
	}
	entries := func(target []byte) []stagedTestEntry {
		return []stagedTestEntry{
			{path: ".xmochi/project.json", content: config},
			{path: "rules/rule.txt", content: rule},
			{path: "tools/check.sh", content: script, mode: "100755"},
			{path: "src/Target.java", content: target},
		}
	}
	// Selection index reached through symlink parent; clean index shares the
	// same lexical spelling after collapsing ".." but differs in content.
	selectionIndex := filepath.Join(pool, "link-selection")
	cleanIndex := filepath.Join(repo, "link-selection")
	stagedTestBuildIndex(t, repo, selectionIndex, env, "", entries(targetBad))
	stagedTestBuildIndex(t, repo, cleanIndex, env, "", entries(targetGood))

	t.Chdir(repo)
	stagedClearSelectionEnv(t)
	t.Setenv("GIT_INDEX_FILE", "linkdir/../link-selection")
	res := CaptureInitial(repo, &core.Config{}, "staged", nil)
	if res.Err != nil || res.BadScope || res.Snapshot == nil {
		t.Fatalf("relative symlink-parent index capture failed: %+v", res)
	}
	if got := string(res.Snapshot.Files["src/Target.java"].Content); got != "BAD\n" {
		t.Fatalf("symlink-parent index resolved to %q, want BAD", got)
	}

	// Absolute spelling containing the symlink parent.
	absSelection := repo + "/linkdir/../link-selection"
	t.Setenv("GIT_INDEX_FILE", absSelection)
	res = CaptureInitial(repo, &core.Config{}, "staged", nil)
	if res.Err != nil || res.BadScope || res.Snapshot == nil || string(res.Snapshot.Files["src/Target.java"].Content) != "BAD\n" {
		t.Fatalf("absolute symlink-parent index capture wrong: %+v", res)
	}
	other := filepath.Join(base, "other")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(other)
	res = CaptureInitial(repo, &core.Config{}, "staged", nil)
	if res.Err != nil || res.BadScope || res.Snapshot == nil || string(res.Snapshot.Files["src/Target.java"].Content) != "BAD\n" {
		t.Fatalf("absolute symlink-parent index from other cwd wrong: %+v", res)
	}

	// Relative symlink-parent path with caller cwd different from root: the
	// resolver must anchor to caller cwd without lexical Clean.
	callerDir := filepath.Join(base, "caller-symlink")
	if err := os.MkdirAll(callerDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(anchor, filepath.Join(callerDir, "linkdir")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(callerDir)
	t.Setenv("GIT_INDEX_FILE", "linkdir/../link-selection")
	res = CaptureInitial(repo, &core.Config{}, "staged", nil)
	if res.Err != nil || res.BadScope || res.Snapshot == nil || string(res.Snapshot.Files["src/Target.java"].Content) != "BAD\n" {
		t.Fatalf("relative symlink-parent index from different cwd wrong: %+v", res)
	}

	// Object directory through symlink parent, with the staged BAD blob stored
	// only in that private object directory.
	nestedPrivate := filepath.Join(pool, "nested-private")
	if err := os.MkdirAll(nestedPrivate, 0o700); err != nil {
		t.Fatal(err)
	}
	objSelectionIndex := filepath.Join(pool, "link-selection-obj")
	objEntries := []stagedTestEntry{
		{path: ".xmochi/project.json", content: config},
		{path: "rules/rule.txt", content: rule},
		{path: "tools/check.sh", content: script, mode: "100755"},
		{path: "src/Target.java", content: targetBad, private: true},
	}
	stagedTestBuildIndex(t, repo, objSelectionIndex, env, nestedPrivate, objEntries)
	t.Chdir(repo)
	stagedClearSelectionEnv(t)
	t.Setenv("GIT_INDEX_FILE", objSelectionIndex)
	t.Setenv("GIT_OBJECT_DIRECTORY", "linkdir/../nested-private")
	t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", filepath.Join(repo, ".git", "objects"))
	res = CaptureInitial(repo, &core.Config{}, "staged", nil)
	if res.Err != nil || res.BadScope || res.Snapshot == nil {
		t.Fatalf("symlink-parent object directory capture failed: %+v", res)
	}
	if got := string(res.Snapshot.Files["src/Target.java"].Content); got != "BAD\n" {
		t.Fatalf("symlink-parent object directory read %q, want BAD", got)
	}
	// Relative symlink-parent object directory from caller cwd != root.
	t.Chdir(callerDir)
	stagedClearSelectionEnv(t)
	t.Setenv("GIT_INDEX_FILE", objSelectionIndex)
	t.Setenv("GIT_OBJECT_DIRECTORY", "linkdir/../nested-private")
	t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", filepath.Join(repo, ".git", "objects"))
	res = CaptureInitial(repo, &core.Config{}, "staged", nil)
	if res.Err != nil || res.BadScope || res.Snapshot == nil || string(res.Snapshot.Files["src/Target.java"].Content) != "BAD\n" {
		t.Fatalf("relative symlink-parent object directory from different cwd wrong: %+v", res)
	}
}

func TestStagedIndexCaptureAlternateOctalSemantics(t *testing.T) {
	base, repo, _, env := stagedTestNewRepo(t)
	config := []byte("alt-config\n")
	rule := []byte("rule\n")
	script := []byte("#!/bin/sh\nexit 0\n")
	targetBad := []byte("BAD\n")
	targetClean := []byte("CLEAN\n")
	for rel, content := range map[string][]byte{
		".xmochi/project.json": config,
		"rules/rule.txt":       rule,
		"tools/check.sh":       script,
		"src/Target.java":      targetClean,
	} {
		stagedTestWriteWorktree(t, repo, rel, content)
	}
	entries := func(target []byte) []stagedTestEntry {
		return []stagedTestEntry{
			{path: ".xmochi/project.json", content: config},
			{path: "rules/rule.txt", content: rule},
			{path: "tools/check.sh", content: script, mode: "100755"},
			{path: "src/Target.java", content: target},
		}
	}
	badIndex := filepath.Join(base, "bad-selection.idx")
	cleanIndex := filepath.Join(base, "clean-selection.idx")
	stagedTestBuildIndex(t, repo, badIndex, env, "", entries(targetBad))
	stagedTestBuildIndex(t, repo, cleanIndex, env, "", entries(targetClean))

	pool := filepath.Join(base, "pool")
	if err := os.MkdirAll(pool, 0o700); err != nil {
		t.Fatal(err)
	}
	oddObjects := filepath.Join(pool, `colon: alt"back\slash`)
	stagedTestCopyTree(t, filepath.Join(repo, ".git", "objects"), oddObjects)
	emptyPrimary := filepath.Join(pool, "empty-primary")
	if err := os.MkdirAll(emptyPrimary, 0o700); err != nil {
		t.Fatal(err)
	}
	quotedOdd := quoteAlternateObjectPath(oddObjects, ':')
	if !strings.Contains(quotedOdd, ":") {
		t.Fatalf("expected colon in quoted odd path: %q", quotedOdd)
	}
	shortOctal := strings.Replace(quotedOdd, ":", `\72`, 1)
	standardOctal := strings.Replace(quotedOdd, ":", `\072`, 1)

	// CLI shape (cwd == root): raw alternates are passed to Git; short octal is
	// rejected by Git, both FLAG and clean variants block as missing_object.
	t.Chdir(repo)
	stagedClearSelectionEnv(t)
	t.Setenv("GIT_INDEX_FILE", badIndex)
	t.Setenv("GIT_OBJECT_DIRECTORY", emptyPrimary)
	t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", shortOctal)
	res := CaptureInitial(repo, &core.Config{}, "staged", nil)
	if !res.BadScope || res.Scope.Reason == nil || *res.Scope.Reason != "missing_object" {
		t.Fatalf("short octal FLAG expected missing_object, got %+v", res)
	}
	t.Setenv("GIT_INDEX_FILE", cleanIndex)
	res = CaptureInitial(repo, &core.Config{}, "staged", nil)
	if !res.BadScope || res.Scope.Reason == nil || *res.Scope.Reason != "missing_object" {
		t.Fatalf("short octal clean expected missing_object, got %+v", res)
	}

	// When caller cwd differs from root, rewriting is required; short octal is
	// rejected explicitly instead of being decoded as a delimiter.
	other := filepath.Join(base, "other")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(other)
	t.Setenv("GIT_INDEX_FILE", badIndex)
	t.Setenv("GIT_OBJECT_DIRECTORY", emptyPrimary)
	t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", shortOctal)
	res = CaptureInitial(repo, &core.Config{}, "staged", nil)
	if !res.BadScope || res.Scope.Reason == nil || *res.Scope.Reason != "git_error" {
		t.Fatalf("short octal rewrite expected explicit git_error, got %+v", res)
	}

	// Standard three-digit octal remains valid and resolves the alternate path.
	t.Setenv("GIT_INDEX_FILE", badIndex)
	t.Setenv("GIT_OBJECT_DIRECTORY", emptyPrimary)
	t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", standardOctal)
	res = CaptureInitial(repo, &core.Config{}, "staged", nil)
	if res.Err != nil || res.BadScope || res.Snapshot == nil {
		t.Fatalf("standard octal alternate capture failed: %+v", res)
	}
	if got := string(res.Snapshot.Files["src/Target.java"].Content); got != "BAD\n" {
		t.Fatalf("standard octal alternate read %q, want BAD", got)
	}
}
