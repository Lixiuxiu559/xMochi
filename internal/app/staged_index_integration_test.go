package app_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Lixiuxiu559/xMochi/internal/app"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

var stagedAppGitEnvKeys = []string{
	"GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_PREFIX",
	"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM", "GIT_CONFIG_COUNT",
	"GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0", "GIT_EXTERNAL_DIFF", "GIT_SSH_COMMAND",
	"GIT_ASKPASS", "GIT_PAGER", "GIT_OPTIONAL_LOCKS", "GIT_TERMINAL_PROMPT",
	"GIT_NO_LAZY_FETCH", "TEST_LEAK_MARKER",
}

func stagedAppUnsetEnv(t *testing.T, key string) {
	t.Helper()
	old, ok := os.LookupEnv(key)
	if err := os.Unsetenv(key); err != nil {
		t.Fatalf("unset %s: %v", key, err)
	}
	t.Cleanup(func() {
		if ok {
			_ = os.Setenv(key, old)
		} else {
			_ = os.Unsetenv(key)
		}
	})
}

func stagedAppClearEnv(t *testing.T) {
	t.Helper()
	for _, key := range stagedAppGitEnvKeys {
		stagedAppUnsetEnv(t, key)
	}
}

func stagedAppGitEnv(home string, extra map[string]string) []string {
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"LC_ALL=C",
		"LANG=C",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_TERMINAL_PROMPT=0",
	}
	if runtime.GOOS == "windows" {
		for _, key := range []string{"SystemRoot", "SystemDrive", "ComSpec", "PATHEXT", "USERPROFILE"} {
			if value, ok := os.LookupEnv(key); ok {
				env = append(env, key+"="+value)
			}
		}
	}
	for k, v := range extra {
		env = append(env, k+"="+v)
	}
	return env
}

func stagedAppHome(t *testing.T) string {
	t.Helper()
	home := filepath.Join(t.TempDir(), "git-home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	return home
}

func stagedAppRunGit(t *testing.T, dir string, env []string, input []byte, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = env
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func stagedAppBlob(t *testing.T, repo string, env []string, content []byte) string {
	t.Helper()
	cmd := exec.Command("git", "-C", repo, "hash-object", "-w", "--stdin")
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(content)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("hash-object failed: %v\n%s", err, out)
	}
	oid := strings.TrimSpace(string(out))
	if len(oid) != 40 {
		t.Fatalf("unexpected blob oid %q", oid)
	}
	return oid
}

type stagedAppEntry struct {
	path    string
	content []byte
	mode    string
	private bool
}

func stagedAppBuildIndex(t *testing.T, repo, indexPath string, baseEnv []string, privateObjects string, entries []stagedAppEntry) {
	t.Helper()
	if privateObjects != "" {
		if err := os.MkdirAll(privateObjects, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(indexPath); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	indexEnv := append(append([]string{}, baseEnv...), "GIT_INDEX_FILE="+indexPath)
	for _, ent := range entries {
		blobEnv := append([]string{}, baseEnv...)
		if ent.private {
			if privateObjects == "" {
				t.Fatal("private entry without private object store")
			}
			blobEnv = append(blobEnv,
				"GIT_OBJECT_DIRECTORY="+privateObjects,
				"GIT_ALTERNATE_OBJECT_DIRECTORIES="+filepath.Join(repo, ".git", "objects"),
			)
		}
		oid := stagedAppBlob(t, repo, blobEnv, ent.content)
		mode := ent.mode
		if mode == "" {
			mode = "100644"
		}
		stagedAppRunGit(t, repo, indexEnv, nil, "update-index", "--add", "--cacheinfo", mode+","+oid+","+ent.path)
	}
}

func stagedAppFileHash(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func stagedAppConfigBytes(t *testing.T, h *harness, mutate func(map[string]any)) []byte {
	t.Helper()
	m := readJSONMap(t, h.cfgPath)
	if mutate != nil {
		mutate(m)
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(b, '\n')
}

func stagedAppEntries(t *testing.T, h *harness, cfg, source []byte, extra ...stagedAppEntry) []stagedAppEntry {
	rule, err := os.ReadFile(h.rulePath)
	if err != nil {
		t.Fatal(err)
	}
	tool, err := os.ReadFile(h.toolBin)
	if err != nil {
		t.Fatal(err)
	}
	out := []stagedAppEntry{
		{path: ".xmochi/project.json", content: cfg},
		{path: "rules/refund.md", content: rule},
		{path: refundCheckRel(), content: tool, mode: "100755"},
		{path: "src/Refund.java", content: source},
	}
	out = append(out, extra...)
	return out
}

func stagedAppMutationTestsFlag(v bool) func(map[string]any) {
	return func(m map[string]any) {
		m["checks"].([]any)[0].(map[string]any)["tests"] = v
	}
}

func TestStagedCheckFollowsIsolatedIndexAndObjectStore(t *testing.T) {
	t.Run("default_old_config_cannot_hide_alt_tests_requirement", func(t *testing.T) {
		h := newHarness(t)
		writeFile(t, h.srcPath, cleanSource, 0o644)
		stagedAppClearEnv(t)
		home := stagedAppHome(t)
		env := stagedAppGitEnv(home, nil)
		repo := h.root
		defaultIndex := filepath.Join(repo, ".git", "index")
		altIndex := filepath.Join(t.TempDir(), "alt.index")
		cfgOld := stagedAppConfigBytes(t, h, stagedAppMutationTestsFlag(false))
		cfgNew := stagedAppConfigBytes(t, h, stagedAppMutationTestsFlag(true))
		stagedAppBuildIndex(t, repo, defaultIndex, env, "", stagedAppEntries(t, h, cfgOld, []byte(cleanSource)))
		stagedAppBuildIndex(t, repo, altIndex, env, "", stagedAppEntries(t, h, cfgNew, []byte(cleanSource)))
		defHash, altHash := stagedAppFileHash(t, defaultIndex), stagedAppFileHash(t, altIndex)

		t.Setenv("GIT_INDEX_FILE", altIndex)
		out := h.check(app.CheckRequest{Mode: "staged"})
		if out.Exit != 2 || out.Status != "incomplete" || len(out.Reasons) != 1 || out.Reasons[0] != "tests_missing" {
			t.Fatalf("isolated tests:true must block, got %+v", out)
		}
		if len(out.Items) != 1 || out.Items[0].State != "incomplete" || out.Items[0].Reason == nil || *out.Items[0].Reason != "tests_missing" {
			t.Fatalf("item should be tests_missing: %+v", out.Items)
		}
		if stagedAppFileHash(t, defaultIndex) != defHash || stagedAppFileHash(t, altIndex) != altHash {
			t.Fatal("indexes changed after check")
		}

		// Control: without GIT_INDEX_FILE the default old config passes.
		stagedAppUnsetEnv(t, "GIT_INDEX_FILE")
		control := h.check(app.CheckRequest{Mode: "staged"})
		if control.Exit != 0 || control.Status != "pass" {
			t.Fatalf("default index control should pass: %+v", control)
		}
	})

	t.Run("default_old_config_cannot_hide_alt_missing_config", func(t *testing.T) {
		h := newHarness(t)
		writeFile(t, h.srcPath, cleanSource, 0o644)
		stagedAppClearEnv(t)
		env := stagedAppGitEnv(stagedAppHome(t), nil)
		repo := h.root
		defaultIndex := filepath.Join(repo, ".git", "index")
		altIndex := filepath.Join(t.TempDir(), "alt.index")
		cfg := stagedAppConfigBytes(t, h, stagedAppMutationTestsFlag(false))
		stagedAppBuildIndex(t, repo, defaultIndex, env, "", stagedAppEntries(t, h, cfg, []byte(cleanSource)))
		// Alt index has no config, but stages a violating source.
		stagedAppBuildIndex(t, repo, altIndex, env, "", []stagedAppEntry{
			{path: "rules/refund.md", content: mustReadFile(t, h.rulePath)},
			{path: refundCheckRel(), content: mustReadFile(t, h.toolBin), mode: "100755"},
			{path: "src/Refund.java", content: []byte(violatingSource)},
		})
		t.Setenv("GIT_INDEX_FILE", altIndex)
		out := h.check(app.CheckRequest{Mode: "staged"})
		if out.Exit != 2 || out.Status != "incomplete" || len(out.Reasons) != 1 || out.Reasons[0] != "config_missing" || out.Project != nil {
			t.Fatalf("alt missing config must return config_missing, got %+v", out)
		}
	})

	t.Run("alt_config_can_clear_default_tests_requirement", func(t *testing.T) {
		h := newHarness(t)
		writeFile(t, h.srcPath, cleanSource, 0o644)
		stagedAppClearEnv(t)
		env := stagedAppGitEnv(stagedAppHome(t), nil)
		repo := h.root
		defaultIndex := filepath.Join(repo, ".git", "index")
		altIndex := filepath.Join(t.TempDir(), "alt.index")
		cfgOld := stagedAppConfigBytes(t, h, stagedAppMutationTestsFlag(true))
		cfgNew := stagedAppConfigBytes(t, h, stagedAppMutationTestsFlag(false))
		stagedAppBuildIndex(t, repo, defaultIndex, env, "", stagedAppEntries(t, h, cfgOld, []byte(cleanSource)))
		stagedAppBuildIndex(t, repo, altIndex, env, "", stagedAppEntries(t, h, cfgNew, []byte(cleanSource)))
		t.Setenv("GIT_INDEX_FILE", altIndex)
		out := h.check(app.CheckRequest{Mode: "staged"})
		if out.Exit != 0 || out.Status != "pass" {
			t.Fatalf("alt tests:false should pass despite default tests:true, got %+v", out)
		}
	})

	t.Run("staged_violation_and_worktree_isolation", func(t *testing.T) {
		h := newHarness(t)
		writeFile(t, h.srcPath, cleanSource, 0o644)
		stagedAppClearEnv(t)
		env := stagedAppGitEnv(stagedAppHome(t), nil)
		repo := h.root
		defaultIndex := filepath.Join(repo, ".git", "index")
		altIndex := filepath.Join(t.TempDir(), "alt.index")
		cfg := stagedAppConfigBytes(t, h, stagedAppMutationTestsFlag(false))
		stagedAppBuildIndex(t, repo, defaultIndex, env, "", stagedAppEntries(t, h, cfg, []byte(cleanSource)))
		stagedAppBuildIndex(t, repo, altIndex, env, "", stagedAppEntries(t, h, cfg, []byte(violatingSource)))
		t.Setenv("GIT_INDEX_FILE", altIndex)
		out := h.check(app.CheckRequest{Mode: "staged"})
		if out.Exit != 1 || out.Status != "violation" || len(out.Reasons) != 1 || out.Reasons[0] != "new_error" {
			t.Fatalf("alt staged violation missed: %+v", out)
		}
		if len(out.Items) != 1 || out.Items[0].State != "findings" || out.Items[0].Counts.New != 1 ||
			strings.Join(out.Items[0].Expected, ",") != "src/Refund.java" || strings.Join(out.Items[0].Covered, ",") != "src/Refund.java" {
			t.Fatalf("violation item wrong: %+v", out.Items)
		}
		// Worktree dirty (violating) while alt index clean must pass.
		writeFile(t, h.srcPath, violatingSource, 0o644)
		stagedAppBuildIndex(t, repo, altIndex, env, "", stagedAppEntries(t, h, cfg, []byte(cleanSource)))
		pass := h.check(app.CheckRequest{Mode: "staged"})
		if pass.Exit != 0 || pass.Status != "pass" || pass.Items[0].State != "clean" {
			t.Fatalf("clean staged should ignore dirty worktree: %+v", pass)
		}
	})

	t.Run("only_index_without_private_objects_and_with_objects", func(t *testing.T) {
		h := newHarness(t)
		writeFile(t, h.srcPath, cleanSource, 0o644)
		stagedAppClearEnv(t)
		home := stagedAppHome(t)
		env := stagedAppGitEnv(home, nil)
		repo := h.root
		defaultIndex := filepath.Join(repo, ".git", "index")
		base := t.TempDir()
		altIndex := filepath.Join(base, "alt.index")
		privateDir := filepath.Join(base, "private-objects")
		cfg := stagedAppConfigBytes(t, h, stagedAppMutationTestsFlag(false))
		stagedAppBuildIndex(t, repo, defaultIndex, env, "", stagedAppEntries(t, h, cfg, []byte(cleanSource)))
		entries := stagedAppEntries(t, h, cfg, []byte(violatingSource))
		for i := range entries {
			entries[i].private = true
		}
		stagedAppBuildIndex(t, repo, altIndex, env, privateDir, entries)
		defHash, altHash := stagedAppFileHash(t, defaultIndex), stagedAppFileHash(t, altIndex)

		t.Setenv("GIT_INDEX_FILE", altIndex)
		out := h.check(app.CheckRequest{Mode: "staged"})
		if out.Exit != 2 || out.Status != "incomplete" || len(out.Reasons) != 1 || out.Reasons[0] != "missing_object" {
			t.Fatalf("index-only with private blobs should block missing_object, got %+v", out)
		}

		t.Setenv("GIT_OBJECT_DIRECTORY", privateDir)
		t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", filepath.Join(repo, ".git", "objects"))
		out = h.check(app.CheckRequest{Mode: "staged"})
		if out.Exit != 1 || out.Status != "violation" || len(out.Reasons) != 1 || out.Reasons[0] != "new_error" {
			t.Fatalf("index+objects should detect violation, got %+v", out)
		}
		if stagedAppFileHash(t, defaultIndex) != defHash || stagedAppFileHash(t, altIndex) != altHash {
			t.Fatal("indexes changed after checks")
		}
	})

	t.Run("object_only_default_index_private_blob", func(t *testing.T) {
		h := newHarness(t)
		writeFile(t, h.srcPath, cleanSource, 0o644)
		stagedAppClearEnv(t)
		env := stagedAppGitEnv(stagedAppHome(t), nil)
		repo := h.root
		defaultIndex := filepath.Join(repo, ".git", "index")
		privateDir := filepath.Join(t.TempDir(), "private-objects")
		cfg := stagedAppConfigBytes(t, h, stagedAppMutationTestsFlag(false))
		entries := stagedAppEntries(t, h, cfg, []byte(cleanSource))
		for i := range entries {
			if entries[i].path == ".xmochi/project.json" {
				entries[i].private = true
			}
		}
		stagedAppBuildIndex(t, repo, defaultIndex, env, privateDir, entries)
		defaultHash := stagedAppFileHash(t, defaultIndex)

		t.Setenv("GIT_OBJECT_DIRECTORY", privateDir)
		t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", filepath.Join(repo, ".git", "objects"))
		out := h.check(app.CheckRequest{Mode: "staged"})
		if out.Exit != 0 || out.Status != "pass" {
			t.Fatalf("object-only with private config blob should pass, got %+v", out)
		}

		stagedAppUnsetEnv(t, "GIT_OBJECT_DIRECTORY")
		stagedAppUnsetEnv(t, "GIT_ALTERNATE_OBJECT_DIRECTORIES")
		blocked := h.check(app.CheckRequest{Mode: "staged"})
		if blocked.Exit != 2 || blocked.Status != "incomplete" || len(blocked.Reasons) != 1 || blocked.Reasons[0] != "missing_object" {
			t.Fatalf("missing object store should block missing_object, got %+v", blocked)
		}
		if stagedAppFileHash(t, defaultIndex) != defaultHash {
			t.Fatal("default index changed")
		}
	})

	t.Run("relative_env_from_different_caller_cwd", func(t *testing.T) {
		h := newHarness(t)
		writeFile(t, h.srcPath, cleanSource, 0o644)
		stagedAppClearEnv(t)
		repo := h.root
		home := stagedAppHome(t)
		env := stagedAppGitEnv(home, nil)
		base := canon(t, t.TempDir())
		caller := filepath.Join(base, "caller", "nested")
		if err := os.MkdirAll(caller, 0o755); err != nil {
			t.Fatal(err)
		}
		defaultIndex := filepath.Join(repo, ".git", "index")
		altIndex := filepath.Join(base, "isolated", "alt.index")
		privateDir := filepath.Join(base, "isolated", "private-objects")
		cfg := stagedAppConfigBytes(t, h, stagedAppMutationTestsFlag(false))
		stagedAppBuildIndex(t, repo, defaultIndex, env, "", stagedAppEntries(t, h, cfg, []byte(cleanSource)))
		entries := stagedAppEntries(t, h, cfg, []byte(violatingSource))
		for i := range entries {
			if entries[i].path == ".xmochi/project.json" || entries[i].path == "src/Refund.java" {
				entries[i].private = true
			}
		}
		stagedAppBuildIndex(t, repo, altIndex, env, privateDir, entries)
		rel := func(p string) string {
			r, err := filepath.Rel(caller, p)
			if err != nil {
				t.Fatal(err)
			}
			return r
		}
		t.Chdir(caller)
		t.Setenv("GIT_INDEX_FILE", rel(altIndex))
		t.Setenv("GIT_OBJECT_DIRECTORY", rel(privateDir))
		t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", rel(filepath.Join(repo, ".git", "objects")))
		out := h.check(app.CheckRequest{Mode: "staged"})
		if out.Exit != 1 || out.Status != "violation" || len(out.Reasons) != 1 || out.Reasons[0] != "new_error" {
			t.Fatalf("relative isolated env from caller cwd failed: %+v", out)
		}
	})
}

func TestStagedRecheckAndDriftUseIsolatedEnv(t *testing.T) {
	t.Run("recheck_staged_reads_current_isolated_index", func(t *testing.T) {
		h := newHarness(t)
		writeFile(t, h.srcPath, cleanSource, 0o644)
		stagedAppClearEnv(t)
		env := stagedAppGitEnv(stagedAppHome(t), nil)
		repo := h.root
		defaultIndex := filepath.Join(repo, ".git", "index")
		base := t.TempDir()
		altIndex := filepath.Join(base, "alt.index")
		privateDir := filepath.Join(base, "private-objects")
		cfg := stagedAppConfigBytes(t, h, stagedAppMutationTestsFlag(false))
		stagedAppBuildIndex(t, repo, defaultIndex, env, "", stagedAppEntries(t, h, cfg, []byte(cleanSource)))
		entries := stagedAppEntries(t, h, cfg, []byte(cleanSource))
		for i := range entries {
			entries[i].private = true
		}
		stagedAppBuildIndex(t, repo, altIndex, env, privateDir, entries)
		t.Setenv("GIT_INDEX_FILE", altIndex)
		t.Setenv("GIT_OBJECT_DIRECTORY", privateDir)
		t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", filepath.Join(repo, ".git", "objects"))

		first := h.check(app.CheckRequest{Mode: "staged"})
		if first.Exit != 0 || first.Status != "pass" {
			t.Fatalf("initial isolated staged pass failed: %+v", first)
		}
		// Change only the isolated index to a violating source.
		changed := stagedAppEntries(t, h, cfg, []byte(violatingSource))
		for i := range changed {
			changed[i].private = true
		}
		stagedAppBuildIndex(t, repo, altIndex, env, privateDir, changed)
		re := h.check(app.CheckRequest{RecheckRun: first.Run})
		if re.Exit != 1 || re.Status != "violation" || len(re.Reasons) != 1 || re.Reasons[0] != "new_error" {
			t.Fatalf("staged recheck did not read current isolated index: %+v", re)
		}
		if re.Scope == nil || re.Scope.Requested != "staged" || re.Scope.Actual == nil || *re.Scope.Actual != "staged" {
			t.Fatalf("staged recheck scope wrong: %+v", re.Scope)
		}
	})

	t.Run("drift_detects_isolated_index_change", func(t *testing.T) {
		h := newHarness(t)
		writeFile(t, h.srcPath, cleanSource, 0o644)
		stagedAppClearEnv(t)
		barrier := t.TempDir()
		argv := []string{refundCheckRel(), "--json", "--log", h.logPath, "--barrier", barrier, "--barrier-skip", "0"}
		rewriteHarnessConfig(t, h, func(m map[string]any) {
			m["checks"].([]any)[0].(map[string]any)["argv"] = argv
		})
		rewriteHarnessTrust(t, h, func(m map[string]any) {
			m["projects"].(map[string]any)["demo"].(map[string]any)["checks"].(map[string]any)["refund"].(map[string]any)["argv"] = argv
		})
		env := stagedAppGitEnv(stagedAppHome(t), nil)
		repo := h.root
		defaultIndex := filepath.Join(repo, ".git", "index")
		base := t.TempDir()
		altIndex := filepath.Join(base, "alt.index")
		privateDir := filepath.Join(base, "private-objects")
		cfg := mustReadFile(t, h.cfgPath)
		stagedAppBuildIndex(t, repo, defaultIndex, env, "", stagedAppEntries(t, h, cfg, []byte(cleanSource)))
		entries := stagedAppEntries(t, h, cfg, []byte(cleanSource))
		for i := range entries {
			entries[i].private = true
		}
		stagedAppBuildIndex(t, repo, altIndex, env, privateDir, entries)
		altHash := stagedAppFileHash(t, altIndex)
		defaultHash := stagedAppFileHash(t, defaultIndex)
		t.Setenv("GIT_INDEX_FILE", altIndex)
		t.Setenv("GIT_OBJECT_DIRECTORY", privateDir)
		t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", filepath.Join(repo, ".git", "objects"))

		done := make(chan core.CheckOutput, 1)
		go func() {
			done <- h.check(app.CheckRequest{Mode: "staged"})
		}()
		known := map[string]bool{}
		started := waitNewBarrier(t, barrier, known)
		// Mutate the isolated index while the check is running.
		notesOID := stagedAppBlob(t, repo, append(append([]string{}, env...),
			"GIT_OBJECT_DIRECTORY="+privateDir,
			"GIT_ALTERNATE_OBJECT_DIRECTORIES="+filepath.Join(repo, ".git", "objects"),
		), []byte("notes\n"))
		indexEnv := append(append([]string{}, env...), "GIT_INDEX_FILE="+altIndex)
		stagedAppRunGit(t, repo, indexEnv, nil, "update-index", "--add", "--cacheinfo", "100644,"+notesOID+",notes.txt")
		releaseBarrier(t, started)
		out := waitCheck(t, done)
		if out.Exit != 2 || out.Status != "incomplete" {
			t.Fatalf("isolated index drift must block: %+v", out)
		}
		item := out.Items[0]
		if item.State != "incomplete" || item.Reason == nil || *item.Reason != "input_changed" {
			t.Fatalf("isolated index drift item wrong: %+v", item)
		}
		if receiptSealed(h, out.Run, "refund") {
			t.Fatal("drifted run must not seal receipt")
		}
		if stagedAppFileHash(t, defaultIndex) != defaultHash {
			t.Fatal("default index changed during isolated drift check")
		}
		if stagedAppFileHash(t, altIndex) == altHash {
			t.Fatal("test failed to mutate alt index")
		}
	})
}

func TestStagedCheckInvalidSelectionBlocks(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.srcPath, cleanSource, 0o644)
	stagedAppClearEnv(t)
	home := stagedAppHome(t)
	env := stagedAppGitEnv(home, nil)
	repo := h.root
	defaultIndex := filepath.Join(repo, ".git", "index")
	cfg := stagedAppConfigBytes(t, h, stagedAppMutationTestsFlag(false))
	stagedAppBuildIndex(t, repo, defaultIndex, env, "", stagedAppEntries(t, h, cfg, []byte(cleanSource)))
	base := t.TempDir()

	corrupt := filepath.Join(base, "corrupt.index")
	if err := os.WriteFile(corrupt, []byte("bad-index"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_INDEX_FILE", corrupt)
	out := h.check(app.CheckRequest{Mode: "staged"})
	if out.Exit != 2 || out.Status != "incomplete" || len(out.Reasons) == 0 || out.Reasons[0] != "git_error" {
		t.Fatalf("corrupt index must block git_error: %+v", out)
	}

	stagedAppUnsetEnv(t, "GIT_INDEX_FILE")
	t.Setenv("GIT_OBJECT_DIRECTORY", filepath.Join(base, "missing-objects"))
	out = h.check(app.CheckRequest{Mode: "staged"})
	if out.Exit != 2 || out.Status != "incomplete" || len(out.Reasons) == 0 || out.Reasons[0] != "git_unavailable" {
		t.Fatalf("invalid object directory must block: %+v", out)
	}

	stagedAppUnsetEnv(t, "GIT_OBJECT_DIRECTORY")
	t.Setenv("GIT_INDEX_FILE", filepath.Join(base, "missing.index"))
	out = h.check(app.CheckRequest{Mode: "staged"})
	if out.Exit != 2 || out.Status != "incomplete" || len(out.Reasons) != 1 || out.Reasons[0] != "config_missing" {
		t.Fatalf("missing index must not use default config: %+v", out)
	}

	stagedAppUnsetEnv(t, "GIT_INDEX_FILE")
	t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", `"unterminated`)
	out = h.check(app.CheckRequest{Mode: "staged"})
	if out.Exit != 2 || out.Status != "incomplete" || len(out.Reasons) == 0 || out.Reasons[0] != "git_error" {
		t.Fatalf("malformed alternates must block git_error: %+v", out)
	}
}

func TestStagedCheckUnsupportedGitEnvIgnored(t *testing.T) {
	// Existing process environment test covers buildExecEnv; this ensures the
	// staged check path passes through clean selection env without touching
	// adapter environment (adapter probe lives in the Unix-specific tests).
	h := newHarness(t)
	writeFile(t, h.srcPath, cleanSource, 0o644)
	stagedAppClearEnv(t)
	env := stagedAppGitEnv(stagedAppHome(t), nil)
	repo := h.root
	defaultIndex := filepath.Join(repo, ".git", "index")
	cfg := stagedAppConfigBytes(t, h, stagedAppMutationTestsFlag(false))
	stagedAppBuildIndex(t, repo, defaultIndex, env, "", stagedAppEntries(t, h, cfg, []byte(cleanSource)))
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
	if out.Exit != 0 || out.Status != "pass" {
		t.Fatalf("unsupported env vars must not alter staged result: %+v", out)
	}
}
