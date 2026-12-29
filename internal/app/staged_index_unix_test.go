//go:build !windows

package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lixiuxiu559/xMochi/internal/app"
)

const stagedUnixModeAdapter = `#!/bin/sh
mode=clean
if [ -f tools/mode.txt ]; then
  mode=$(cat tools/mode.txt 2>/dev/null)
fi
if [ "$mode" = "flag" ]; then
cat <<'EOF'
{"schema":1,"complete":true,"analysis":"Java","rule":"paid-only","version":"1","tool":"refund-check@1","environment":["Go 1.26.6"],"covered":["src/Refund.java"],"total":1,"findings":[{"path":"src/Refund.java","line":1,"column":1,"severity":"error","object":"Refund.apply(Order)","anchor":"refund(order)","context":"unconditional","syntaxEvidence":true,"basis":"staged adapter violation","fix":"fix it"}],"metrics":[]}
EOF
  exit 1
fi
cat <<'EOF'
{"schema":1,"complete":true,"analysis":"Java","rule":"paid-only","version":"1","tool":"refund-check@1","environment":["Go 1.26.6"],"covered":["src/Refund.java"],"total":0,"findings":[],"metrics":[]}
EOF
exit 0
`

const stagedUnixEnvProbeAdapter = `#!/bin/sh
present() { if eval "[ -n \"\${$1+x}\" ]"; then printf present; else printf unset; fi; }
gi=$(present GIT_INDEX_FILE)
go=$(present GIT_OBJECT_DIRECTORY)
ga=$(present GIT_ALTERNATE_OBJECT_DIRECTORIES)
gd=$(present GIT_DIR)
gw=$(present GIT_WORK_TREE)
gc=$(present GIT_COMMON_DIR)
gp=$(present GIT_PREFIX)
gl=$(present GIT_CONFIG_GLOBAL)
ge=$(present GIT_EXTERNAL_DIFF)
lm=$(present TEST_LEAK_MARKER)
cat <<EOF
{"schema":1,"complete":true,"analysis":"Java","rule":"paid-only","version":"1","tool":"refund-check@1","environment":["Go 1.26.6","GIT_INDEX_FILE=$gi","GIT_OBJECT_DIRECTORY=$go","GIT_ALTERNATE_OBJECT_DIRECTORIES=$ga","GIT_DIR=$gd","GIT_WORK_TREE=$gw","GIT_COMMON_DIR=$gc","GIT_PREFIX=$gp","GIT_CONFIG_GLOBAL=$gl","GIT_EXTERNAL_DIFF=$ge","TEST_LEAK_MARKER=$lm"],"covered":["src/Refund.java"],"total":0,"findings":[],"metrics":[]}
EOF
exit 0
`

func TestStagedAdapterAndInputFileFromIsolatedIndex(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.srcPath, cleanSource, 0o644)
	stagedAppClearEnv(t)
	env := stagedAppGitEnv(stagedAppHome(t), nil)
	repo := h.root
	defaultIndex := filepath.Join(repo, ".git", "index")
	altIndex := filepath.Join(t.TempDir(), "alt.index")
	cfg := stagedAppConfigBytes(t, h, func(m map[string]any) {
		chk := m["checks"].([]any)[0].(map[string]any)
		chk["inputs"] = []any{refundCheckRel(), "tools/mode.txt"}
	})
	defaultEntries := stagedAppEntries(t, h, cfg, []byte(cleanSource), stagedAppEntry{
		path: "tools/mode.txt", content: []byte("clean\n"),
	})
	altEntries := stagedAppEntries(t, h, cfg, []byte(cleanSource),
		stagedAppEntry{path: "tools/mode.txt", content: []byte("flag\n")},
	)
	for i := range altEntries {
		if altEntries[i].path == refundCheckRel() {
			altEntries[i].content = []byte(stagedUnixModeAdapter)
			altEntries[i].mode = "100755"
		}
	}
	stagedAppBuildIndex(t, repo, defaultIndex, env, "", defaultEntries)
	stagedAppBuildIndex(t, repo, altIndex, env, "", altEntries)
	defHash, altHash := stagedAppFileHash(t, defaultIndex), stagedAppFileHash(t, altIndex)

	t.Setenv("GIT_INDEX_FILE", altIndex)
	out := h.check(app.CheckRequest{Mode: "staged"})
	if out.Exit != 1 || out.Status != "violation" || len(out.Reasons) != 1 || out.Reasons[0] != "new_error" {
		t.Fatalf("staged adapter/input change should be detected, got %+v", out)
	}
	if len(out.Items) != 1 || out.Items[0].State != "findings" || out.Items[0].Counts.New != 1 {
		t.Fatalf("staged adapter/input violation item wrong: %+v", out.Items)
	}

	// Control: default index uses the compiled clean tool and clean input.
	stagedAppUnsetEnv(t, "GIT_INDEX_FILE")
	control := h.check(app.CheckRequest{Mode: "staged"})
	if control.Exit != 0 || control.Status != "pass" {
		t.Fatalf("default adapter/input control should pass: %+v", control)
	}
	if stagedAppFileHash(t, defaultIndex) != defHash || stagedAppFileHash(t, altIndex) != altHash {
		t.Fatal("indexes changed after staged adapter/input checks")
	}
}

func TestStagedAdapterEnvironmentProbeUnix(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.srcPath, cleanSource, 0o644)
	stagedAppClearEnv(t)
	env := stagedAppGitEnv(stagedAppHome(t), nil)
	repo := h.root
	defaultIndex := filepath.Join(repo, ".git", "index")
	cfg := stagedAppConfigBytes(t, h, nil)
	entries := stagedAppEntries(t, h, cfg, []byte(cleanSource))
	for i := range entries {
		if entries[i].path == refundCheckRel() {
			entries[i].content = []byte(stagedUnixEnvProbeAdapter)
			entries[i].mode = "100755"
		}
	}
	stagedAppBuildIndex(t, repo, defaultIndex, env, "", entries)
	t.Setenv("GIT_INDEX_FILE", defaultIndex)
	t.Setenv("GIT_OBJECT_DIRECTORY", filepath.Join(repo, ".git", "objects"))
	t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", filepath.Join(repo, ".git", "objects"))
	t.Setenv("GIT_DIR", "/nonexistent/gitdir")
	t.Setenv("GIT_WORK_TREE", "/nonexistent/worktree")
	t.Setenv("GIT_COMMON_DIR", "/nonexistent/commondir")
	t.Setenv("GIT_PREFIX", "ignored/prefix/")
	t.Setenv("GIT_CONFIG_GLOBAL", "/nonexistent/global-config")
	t.Setenv("GIT_EXTERNAL_DIFF", "nonexistent-diff-helper")
	t.Setenv("TEST_LEAK_MARKER", "must-not-leak")

	out := h.check(app.CheckRequest{Mode: "staged"})
	if out.Exit != 0 || out.Status != "pass" || len(out.Items) != 1 {
		t.Fatalf("staged env probe check failed: %+v", out)
	}
	envItems := map[string]bool{}
	for _, e := range out.Items[0].Environment {
		envItems[e] = true
	}
	for _, key := range []string{
		"GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
		"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_PREFIX",
		"GIT_CONFIG_GLOBAL", "GIT_EXTERNAL_DIFF", "TEST_LEAK_MARKER",
	} {
		if !envItems[key+"=unset"] {
			t.Fatalf("adapter received %s: environment=%v", key, out.Items[0].Environment)
		}
	}
	if joined := strings.Join(out.Items[0].Environment, ","); strings.Contains(joined, "=present") {
		t.Fatalf("adapter environment leaked: %v", out.Items[0].Environment)
	}
	if _, err := os.Stat(filepath.Join(repo, "tools", "mode.txt")); !os.IsNotExist(err) {
		t.Fatal("unexpected worktree input file")
	}
}

func TestStagedCheckSymlinkParentIndex(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.srcPath, cleanSource, 0o644)
	stagedAppClearEnv(t)
	env := stagedAppGitEnv(stagedAppHome(t), nil)
	base := filepath.Dir(h.root)
	pool := filepath.Join(base, "pool")
	anchor := filepath.Join(pool, "anchor")
	if err := os.MkdirAll(anchor, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(anchor, filepath.Join(h.root, "linkdir")); err != nil {
		t.Fatal(err)
	}
	cfg := stagedAppConfigBytes(t, h, stagedAppMutationTestsFlag(false))
	selectionIndex := filepath.Join(pool, "link-selection")
	cleanIndex := filepath.Join(h.root, "link-selection")
	stagedAppBuildIndex(t, h.root, selectionIndex, env, "", stagedAppEntries(t, h, cfg, []byte(violatingSource)))
	stagedAppBuildIndex(t, h.root, cleanIndex, env, "", stagedAppEntries(t, h, cfg, []byte(cleanSource)))
	selHash, cleanHash := stagedAppFileHash(t, selectionIndex), stagedAppFileHash(t, cleanIndex)
	t.Chdir(h.root)
	t.Setenv("GIT_INDEX_FILE", "linkdir/../link-selection")
	out := h.check(app.CheckRequest{Mode: "staged"})
	if out.Exit != 1 || out.Status != "violation" || len(out.Reasons) != 1 || out.Reasons[0] != "new_error" {
		t.Fatalf("symlink-parent staged index must detect violation, got %+v", out)
	}
	if stagedAppFileHash(t, selectionIndex) != selHash || stagedAppFileHash(t, cleanIndex) != cleanHash {
		t.Fatal("indexes changed after symlink-parent check")
	}
}
