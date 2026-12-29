package adapter

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

var stagedTestGitEnvKeys = []string{
	"GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_PREFIX",
	"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM", "GIT_CONFIG_COUNT",
	"GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0", "GIT_EXTERNAL_DIFF", "GIT_SSH_COMMAND",
	"GIT_ASKPASS", "GIT_PAGER", "GIT_OPTIONAL_LOCKS", "GIT_TERMINAL_PROMPT",
	"GIT_NO_LAZY_FETCH", "TEST_LEAK_MARKER",
}

func stagedUnsetEnv(t *testing.T, key string) {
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

func stagedClearSelectionEnv(t *testing.T) {
	t.Helper()
	for _, key := range stagedTestGitEnvKeys {
		stagedUnsetEnv(t, key)
	}
}

func stagedTestBaseEnv(home string) []string {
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
	return env
}

func stagedTestRunGit(t *testing.T, dir string, env []string, stdin []byte, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = env
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func stagedTestHome(t *testing.T, base string) string {
	t.Helper()
	home := filepath.Join(base, "git-home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	return home
}

func stagedTestNewRepo(t *testing.T) (base, root, home string, env []string) {
	t.Helper()
	base = canonicalTempBase(t)
	root = filepath.Join(base, "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	home = stagedTestHome(t, base)
	env = stagedTestBaseEnv(home)
	stagedTestRunGit(t, root, env, nil, "init", "-q", "--template=")
	return base, root, home, env
}

func stagedTestWriteWorktree(t *testing.T, root, rel string, data []byte) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

type stagedTestEntry struct {
	path    string
	content []byte
	mode    string
	private bool
}

func stagedTestBlob(t *testing.T, repo string, env []string, content []byte) string {
	t.Helper()
	cmd := exec.Command("git", "-C", repo, "hash-object", "-w", "--stdin")
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(content)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("hash-object failed: %v\n%s", err, out)
	}
	oid := strings.TrimSpace(string(out))
	if !isObjectID(oid) {
		t.Fatalf("invalid blob oid %q", oid)
	}
	return oid
}

func stagedTestBuildIndex(t *testing.T, repo, indexPath string, baseEnv []string, privateObjects string, entries []stagedTestEntry) {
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
		oid := stagedTestBlob(t, repo, blobEnv, ent.content)
		mode := ent.mode
		if mode == "" {
			mode = "100644"
		}
		stagedTestRunGit(t, repo, indexEnv, nil, "update-index", "--add", "--cacheinfo", mode+","+oid+","+ent.path)
	}
}

func stagedTestFileHash(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func stagedTestTreeHashes(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = stagedTestFileHash(t, p)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func stagedTestEnvMap(env []string) map[string]string {
	out := map[string]string{}
	for _, kv := range env {
		if i := strings.IndexByte(kv, '='); i > 0 {
			out[strings.ToUpper(kv[:i])] = kv[i+1:]
		}
	}
	return out
}

func stagedTestAltIndexFixture(t *testing.T) (base, repo, home, caller, altIndex, privateDir, altObjDir string) {
	t.Helper()
	base, repo, home, env := stagedTestNewRepo(t)
	caller = filepath.Join(base, "caller", "nested")
	if err := os.MkdirAll(caller, 0o755); err != nil {
		t.Fatal(err)
	}
	privateDir = filepath.Join(base, "isolated", "private-objects")
	altObjDir = filepath.Join(base, "isolated", "alt2-objects")
	altIndex = filepath.Join(base, "isolated", "alt.index")
	if err := os.MkdirAll(privateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(altObjDir, 0o700); err != nil {
		t.Fatal(err)
	}

	defaultConfig := []byte("{\"schema\":1,\"project\":\"default\"}\n")
	altConfig := []byte("{\"schema\":1,\"project\":\"alt\"}\n")
	defaultRule := []byte("rule default\n")
	altRule := []byte("rule alt v2\n")
	defaultScript := []byte("#!/bin/sh\nexit 0\n")
	altScript := []byte("#!/bin/sh\nexit 1\n")
	targetGood := []byte("GOOD\n")
	targetBad := []byte("BAD\n")

	for rel, content := range map[string][]byte{
		".xmochi/project.json": altConfig,
		"rules/rule.txt":       altRule,
		"tools/check.sh":       altScript,
		"src/Target.java":      targetBad,
	} {
		stagedTestWriteWorktree(t, repo, rel, content)
	}

	stagedTestBuildIndex(t, repo, filepath.Join(repo, ".git", "index"), env, "", []stagedTestEntry{
		{path: ".xmochi/project.json", content: defaultConfig},
		{path: "rules/rule.txt", content: defaultRule},
		{path: "tools/check.sh", content: defaultScript, mode: "100755"},
		{path: "src/Target.java", content: targetGood},
	})

	// Alt-specific blobs live in private objects; alternate rule/script blobs
	// live in a second alternate object store, both listed relative to caller.
	if err := os.MkdirAll(altObjDir, 0o700); err != nil {
		t.Fatal(err)
	}
	altObjEnv := append(append([]string{}, env...),
		"GIT_OBJECT_DIRECTORY="+altObjDir,
		"GIT_ALTERNATE_OBJECT_DIRECTORIES="+filepath.Join(repo, ".git", "objects"),
	)
	ruleOID := stagedTestBlob(t, repo, altObjEnv, altRule)
	scriptOID := stagedTestBlob(t, repo, altObjEnv, altScript)
	privEnv := append(append([]string{}, env...),
		"GIT_OBJECT_DIRECTORY="+privateDir,
		"GIT_ALTERNATE_OBJECT_DIRECTORIES="+filepath.Join(repo, ".git", "objects"),
	)
	configOID := stagedTestBlob(t, repo, privEnv, altConfig)
	targetOID := stagedTestBlob(t, repo, privEnv, targetBad)

	indexEnv := append(append([]string{}, env...), "GIT_INDEX_FILE="+altIndex)
	stagedTestRunGit(t, repo, indexEnv, nil, "update-index", "--add", "--cacheinfo", "100644,"+configOID+",.xmochi/project.json")
	stagedTestRunGit(t, repo, indexEnv, nil, "update-index", "--add", "--cacheinfo", "100644,"+ruleOID+",rules/rule.txt")
	stagedTestRunGit(t, repo, indexEnv, nil, "update-index", "--add", "--cacheinfo", "100755,"+scriptOID+",tools/check.sh")
	stagedTestRunGit(t, repo, indexEnv, nil, "update-index", "--add", "--cacheinfo", "100644,"+targetOID+",src/Target.java")
	return base, repo, home, caller, altIndex, privateDir, altObjDir
}

func TestStagedGitEnvAllowlistAndRelativeResolution(t *testing.T) {
	base := canonicalTempBase(t)
	caller := filepath.Join(base, "caller", "nested")
	if err := os.MkdirAll(caller, 0o755); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "root-repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	home := stagedTestHome(t, base)
	t.Chdir(caller)
	stagedClearSelectionEnv(t)
	t.Setenv("HOME", home)

	// No selection variables: only the fixed safe base environment.
	env, envErr := stagedGitEnv(root)
	if envErr != nil {
		t.Fatalf("stagedGitEnv without selection failed: %v", envErr)
	}
	baseMap := stagedTestEnvMap(env)
	wantFixed := map[string]string{
		"PATH":                os.Getenv("PATH"),
		"HOME":                home,
		"LC_ALL":              "C",
		"LANG":                "C",
		"GIT_TERMINAL_PROMPT": "0",
		"GIT_OPTIONAL_LOCKS":  "0",
		"GIT_NO_LAZY_FETCH":   "1",
		"GIT_CONFIG_NOSYSTEM": "1",
	}
	checkFixedEnv := func(m map[string]string) {
		t.Helper()
		for k, want := range wantFixed {
			if m[k] != want {
				t.Fatalf("fixed env %s = %q, want %q", k, m[k], want)
			}
		}
	}
	checkFixedEnv(baseMap)
	if len(baseMap) != len(wantFixed) {
		t.Fatalf("unexpected base env keys: %v", baseMap)
	}

	// Parent overrides and unsafe/unsupported variables must not enter the
	// staged Git environment; only the three selection variables are copied.
	sep := alternateObjectPathSeparator()
	special := "alt" + string(sep) + "q\"b\\c"
	rawAlternates := "plain-rel" + string(sep) + strconv.Quote(special)
	t.Setenv("GIT_INDEX_FILE", filepath.Join("rel-index-dir", "alt.index"))
	t.Setenv("GIT_OBJECT_DIRECTORY", "rel-object-dir")
	t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", rawAlternates)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "0")
	t.Setenv("GIT_OPTIONAL_LOCKS", "1")
	t.Setenv("GIT_TERMINAL_PROMPT", "1")
	t.Setenv("GIT_NO_LAZY_FETCH", "0")
	t.Setenv("LC_ALL", "fr_FR")
	t.Setenv("LANG", "fr_FR")
	for _, kv := range []string{
		"GIT_DIR=/tmp/dir", "GIT_WORK_TREE=/tmp/work", "GIT_COMMON_DIR=/tmp/common",
		"GIT_PREFIX=prefix/", "GIT_CONFIG_GLOBAL=/tmp/global", "GIT_CONFIG_SYSTEM=/tmp/system",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.sshCommand", "GIT_CONFIG_VALUE_0=echo",
		"GIT_EXTERNAL_DIFF=helper", "GIT_SSH_COMMAND=ssh", "GIT_ASKPASS=ask", "GIT_PAGER=less",
		"TEST_LEAK_MARKER=secret",
	} {
		i := strings.IndexByte(kv, '=')
		t.Setenv(kv[:i], kv[i+1:])
	}
	env, envErr = stagedGitEnv(root)
	if envErr != nil {
		t.Fatalf("stagedGitEnv failed: %v", envErr)
	}
	m := stagedTestEnvMap(env)
	checkFixedEnv(m)
	if len(m) != len(wantFixed)+3 {
		t.Fatalf("staged env must contain fixed keys plus 3 selection keys, got: %v", m)
	}
	wantIndex := filepath.Join(caller, "rel-index-dir", "alt.index")
	if m["GIT_INDEX_FILE"] != wantIndex {
		t.Fatalf("GIT_INDEX_FILE = %q, want %q", m["GIT_INDEX_FILE"], wantIndex)
	}
	wantObjects := filepath.Join(caller, "rel-object-dir")
	if m["GIT_OBJECT_DIRECTORY"] != wantObjects {
		t.Fatalf("GIT_OBJECT_DIRECTORY = %q, want %q", m["GIT_OBJECT_DIRECTORY"], wantObjects)
	}
	alts, xe := splitAlternateObjectDirectories(m["GIT_ALTERNATE_OBJECT_DIRECTORIES"], sep)
	if xe != nil {
		t.Fatalf("split resolved alternates: %v", xe)
	}
	wantAlts := []string{filepath.Join(caller, "plain-rel"), filepath.Join(caller, special)}
	if len(alts) != len(wantAlts) || alts[0] != wantAlts[0] || alts[1] != wantAlts[1] {
		t.Fatalf("resolved alternates = %v, want %v", alts, wantAlts)
	}
	for _, banned := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_PREFIX", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0", "GIT_EXTERNAL_DIFF", "GIT_SSH_COMMAND", "GIT_ASKPASS", "GIT_PAGER", "TEST_LEAK_MARKER"} {
		if _, ok := m[banned]; ok {
			t.Fatalf("unsupported env leaked: %s", banned)
		}
	}
	if _, ok := m["PATH"]; !ok {
		t.Fatal("PATH missing")
	}

	// Non-staged gitEnv must stay unchanged and ignore all selection vars.
	plain := stagedTestEnvMap(gitEnv())
	checkFixedEnv(plain)
	if len(plain) != len(wantFixed) {
		t.Fatalf("non-staged gitEnv leaked selection env: %v", plain)
	}
	for _, key := range []string{"GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES"} {
		if _, ok := plain[key]; ok {
			t.Fatalf("non-staged gitEnv contains %s", key)
		}
	}

	// Empty values stay explicit (present) instead of falling back to default.
	t.Setenv("GIT_INDEX_FILE", "")
	t.Setenv("GIT_OBJECT_DIRECTORY", "")
	t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", "")
	env, envErr = stagedGitEnv(root)
	if envErr != nil {
		t.Fatalf("stagedGitEnv empty values: %v", envErr)
	}
	emptyMap := stagedTestEnvMap(env)
	for _, key := range []string{"GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES"} {
		if v, ok := emptyMap[key]; !ok || v != "" {
			t.Fatalf("empty %s should remain present empty, got %q ok=%v", key, v, ok)
		}
	}

	// Malformed quoting must fail explicitly rather than silently dropping
	// alternates.
	for _, bad := range []string{`"unterminated`, `"a"junk`, `"a\q"`, `"a\777"`, `"a\72b"`, `"a\73b"`} {
		t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", bad)
		if env, xe := stagedGitEnv(root); xe == nil || xe.Code != "git_error" || env != nil {
			t.Fatalf("malformed alternates %q: env=%v err=%v", bad, env, xe)
		}
	}
}

func TestStagedGitEnvSameDirectoryPassesRawSelectionValues(t *testing.T) {
	base := canonicalTempBase(t)
	root := filepath.Join(base, "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	home := stagedTestHome(t, base)
	t.Chdir(root)
	stagedClearSelectionEnv(t)
	t.Setenv("HOME", home)
	rawIndex := "linkdir/../link-selection"
	rawObjects := "linkdir/../nested-private"
	rawAlternates := `"..\pool\semi\73 alt"` + string(alternateObjectPathSeparator()) + "plain-rel"
	t.Setenv("GIT_INDEX_FILE", rawIndex)
	t.Setenv("GIT_OBJECT_DIRECTORY", rawObjects)
	t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", rawAlternates)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "0")
	t.Setenv("GIT_OPTIONAL_LOCKS", "1")
	t.Setenv("GIT_DIR", "/ignored")
	env, xe := stagedGitEnv(root)
	if xe != nil {
		t.Fatalf("same-directory stagedGitEnv must pass raw values: %v", xe)
	}
	m := stagedTestEnvMap(env)
	if m["GIT_INDEX_FILE"] != rawIndex || m["GIT_OBJECT_DIRECTORY"] != rawObjects || m["GIT_ALTERNATE_OBJECT_DIRECTORIES"] != rawAlternates {
		t.Fatalf("raw selection values were rewritten: %v", m)
	}
	if m["GIT_CONFIG_NOSYSTEM"] != "1" || m["GIT_OPTIONAL_LOCKS"] != "0" {
		t.Fatalf("fixed safety env not enforced: %v", m)
	}
	if _, ok := m["GIT_DIR"]; ok {
		t.Fatalf("unsupported env leaked: %v", m)
	}
}

func TestSplitAlternateObjectDirectoriesSeparatorsAndEscaping(t *testing.T) {
	for _, sep := range []byte{':', ';'} {
		t.Run(fmt.Sprintf("sep_%c", sep), func(t *testing.T) {
			plain := strings.Join([]string{"relA", "relB"}, string(sep))
			got, xe := splitAlternateObjectDirectories(plain, sep)
			if xe != nil || len(got) != 2 || got[0] != "relA" || got[1] != "relB" {
				t.Fatalf("split plain sep=%c: %v %v", sep, got, xe)
			}
			special := "a" + string(sep) + "b\"c\\d"
			raw := strconv.Quote(special) + string(sep) + "plain"
			got, xe = splitAlternateObjectDirectories(raw, sep)
			if xe != nil || len(got) != 2 || got[0] != special || got[1] != "plain" {
				t.Fatalf("split quoted sep=%c raw=%q got=%v err=%v", sep, raw, got, xe)
			}
			encoded := quoteAlternateObjectPath(special, sep) + string(sep) + "plain"
			got, xe = splitAlternateObjectDirectories(encoded, sep)
			if xe != nil || len(got) != 2 || got[0] != special || got[1] != "plain" {
				t.Fatalf("roundtrip sep=%c encoded=%q got=%v err=%v", sep, encoded, got, xe)
			}
			got, xe = splitAlternateObjectDirectories(`"a\072b"`, sep)
			if xe != nil || len(got) != 1 || got[0] != "a:b" {
				t.Fatalf("octal unquote sep=%c: %v %v", sep, got, xe)
			}
			got, xe = splitAlternateObjectDirectories(`"a\073b"`, sep)
			if xe != nil || len(got) != 1 || got[0] != "a;b" {
				t.Fatalf("semicolon octal unquote sep=%c: %v %v", sep, got, xe)
			}
			got, xe = splitAlternateObjectDirectories(`"a\0721\n\t\\\""`, sep)
			if xe != nil || len(got) != 1 || got[0] != "a:1\n\t\\\"" {
				t.Fatalf("mixed escape unquote sep=%c: %q %v", sep, got, xe)
			}
			for _, bad := range []string{
				`"unterminated`, `"a"junk`, `"a\q"`, `"a\777"`, `"a\400"`,
				`"a\72b"`, `"a\73b"`, `"a\12b"`, `"a\0b"`, `"a\07"`,
			} {
				if got, xe := splitAlternateObjectDirectories(bad, sep); xe == nil {
					t.Fatalf("malformed %q accepted: %v", bad, got)
				}
			}
		})
	}
}

func TestStagedIndexCaptureUsesRelativeSelectionEnvAndDrift(t *testing.T) {
	base, repo, _, caller, altIndex, privateDir, altObjDir := stagedTestAltIndexFixture(t)
	defaultIndex := filepath.Join(repo, ".git", "index")
	defaultHashBefore := stagedTestFileHash(t, defaultIndex)
	altHashBefore := stagedTestFileHash(t, altIndex)
	privBefore := stagedTestTreeHashes(t, privateDir)
	altObjBefore := stagedTestTreeHashes(t, altObjDir)

	t.Chdir(caller)
	stagedClearSelectionEnv(t)
	sep := string(alternateObjectPathSeparator())
	rel := func(p string) string {
		r, err := filepath.Rel(caller, p)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	t.Setenv("GIT_INDEX_FILE", rel(altIndex))
	t.Setenv("GIT_OBJECT_DIRECTORY", rel(privateDir))
	t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", rel(altObjDir)+sep+rel(filepath.Join(repo, ".git", "objects")))

	res := CaptureInitial(repo, &core.Config{}, "staged", nil)
	if res.Err != nil || res.BadScope || res.InvalidBase {
		t.Fatalf("staged capture failed: err=%v badScope=%v scope=%+v", res.Err, res.BadScope, res.Scope)
	}
	if res.Scope.Requested != "staged" || res.Scope.Actual == nil || *res.Scope.Actual != "staged" {
		t.Fatalf("scope wrong: %+v", res.Scope)
	}
	if res.Scope.Base == nil || *res.Scope.Base != "4b825dc642cb6eb9a060e54bf8d69288fbee4904" || res.BaseKind != "tree" {
		t.Fatalf("unborn base wrong: %+v kind=%s", res.Scope, res.BaseKind)
	}
	wantFiles := map[string]string{
		".xmochi/project.json": "{\"schema\":1,\"project\":\"alt\"}\n",
		"rules/rule.txt":       "rule alt v2\n",
		"tools/check.sh":       "#!/bin/sh\nexit 1\n",
		"src/Target.java":      "BAD\n",
	}
	if len(res.Snapshot.Files) != len(wantFiles) {
		t.Fatalf("snapshot file count = %d, want %d: %+v", len(res.Snapshot.Files), len(wantFiles), res.Snapshot.Files)
	}
	for rel, want := range wantFiles {
		f := res.Snapshot.Files[rel]
		if f == nil || string(f.Content) != want {
			t.Fatalf("snapshot %s = %+v, want %q", rel, f, want)
		}
	}
	if res.Snapshot.Files["tools/check.sh"].Mode != "100755" {
		t.Fatalf("script mode = %q", res.Snapshot.Files["tools/check.sh"].Mode)
	}
	wantChanges := []string{".xmochi/project.json", "rules/rule.txt", "src/Target.java", "tools/check.sh"}
	if strings.Join(res.NetChanges, ",") != strings.Join(wantChanges, ",") {
		t.Fatalf("changes = %v, want %v", res.NetChanges, wantChanges)
	}
	// Hash before/after includes our own ls-files reads only; no writes.
	if got := stagedTestFileHash(t, defaultIndex); got != defaultHashBefore {
		t.Fatal("default index changed after staged capture")
	}
	if got := stagedTestFileHash(t, altIndex); got != altHashBefore {
		t.Fatal("isolated index changed after staged capture")
	}
	if !equalStringMaps(stagedTestTreeHashes(t, privateDir), privBefore) || !equalStringMaps(stagedTestTreeHashes(t, altObjDir), altObjBefore) {
		t.Fatal("object files changed after staged capture")
	}

	recheck := CaptureRecheck(repo, &core.Config{}, res.Scope)
	if recheck.Err != nil || recheck.Snapshot == nil || recheck.IndexSig != res.IndexSig {
		t.Fatalf("staged recheck wrong: err=%v sig=%q/%q", recheck.Err, recheck.IndexSig, res.IndexSig)
	}
	if recheck.BaseKind != "tree" {
		t.Fatalf("recheck base kind = %q", recheck.BaseKind)
	}
	if _, ok := recheck.Snapshot.Files["src/Target.java"]; !ok || string(recheck.Snapshot.Files["src/Target.java"].Content) != "BAD\n" {
		t.Fatalf("recheck snapshot wrong: %+v", recheck.Snapshot.Files["src/Target.java"])
	}

	// Worktree-only changes must not affect staged drift/snapshot.
	stagedTestWriteWorktree(t, repo, "src/Target.java", []byte("WORKTREE_ONLY\n"))
	drift := DetectDrift(repo, res)
	if drift.Err != nil || drift.IndexChanged || drift.RefsChanged || drift.AllAffected || len(drift.ChangedPaths) != 0 {
		t.Fatalf("worktree-only change affected staged drift: %+v", drift)
	}

	// Changing the isolated index must be detected by staged drift and read by
	// staged recheck.
	env := stagedTestBaseEnv(stagedTestHome(t, base))
	indexEnv := append(append([]string{}, env...), "GIT_INDEX_FILE="+altIndex)
	privBlobEnv := append(append([]string{}, env...),
		"GIT_OBJECT_DIRECTORY="+privateDir,
		"GIT_ALTERNATE_OBJECT_DIRECTORIES="+filepath.Join(repo, ".git", "objects"),
	)
	notesOID := stagedTestBlob(t, repo, privBlobEnv, []byte("notes\n"))
	stagedTestRunGit(t, repo, indexEnv, nil, "update-index", "--add", "--cacheinfo", "100644,"+notesOID+",notes.txt")
	drift = DetectDrift(repo, res)
	if drift.Err != nil || !drift.IndexChanged || !drift.AllAffected {
		t.Fatalf("isolated index change not detected: %+v", drift)
	}
	recheck = CaptureRecheck(repo, &core.Config{}, res.Scope)
	if recheck.Err != nil || recheck.Snapshot == nil || recheck.Snapshot.Files["notes.txt"] == nil {
		t.Fatalf("staged recheck did not read mutated isolated index: err=%v snap=%+v", recheck.Err, recheck.Snapshot)
	}
	if got := stagedTestFileHash(t, defaultIndex); got != defaultHashBefore {
		t.Fatal("default index changed during drift/recheck operations")
	}
}

func equalStringMaps(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func TestStagedIndexCaptureObjectStoreAndErrorCombinations(t *testing.T) {
	setup := func(t *testing.T) (base, repo, home string, env []string, altIndex, privateDir, defaultIndex string) {
		t.Helper()
		base, repo, home, env = stagedTestNewRepo(t)
		privateDir = filepath.Join(base, "private-objects")
		altIndex = filepath.Join(base, "alt.index")
		defaultIndex = filepath.Join(repo, ".git", "index")
		configDefault := []byte("default-config\n")
		configAlt := []byte("alt-config\n")
		rule := []byte("rule\n")
		script := []byte("#!/bin/sh\nexit 0\n")
		targetGood := []byte("GOOD\n")
		targetBad := []byte("BAD\n")
		stagedTestBuildIndex(t, repo, defaultIndex, env, privateDir, []stagedTestEntry{
			{path: ".xmochi/project.json", content: configDefault},
			{path: "rules/rule.txt", content: rule},
			{path: "tools/check.sh", content: script, mode: "100755"},
			{path: "src/Target.java", content: targetGood},
		})
		stagedTestBuildIndex(t, repo, altIndex, env, privateDir, []stagedTestEntry{
			{path: ".xmochi/project.json", content: configAlt, private: true},
			{path: "rules/rule.txt", content: rule},
			{path: "tools/check.sh", content: script, mode: "100755"},
			{path: "src/Target.java", content: targetBad, private: true},
		})
		return
	}

	t.Run("only_index_private_config_blob_missing", func(t *testing.T) {
		_, repo, _, _, altIndex, _, _ := setup(t)
		stagedClearSelectionEnv(t)
		t.Setenv("GIT_INDEX_FILE", altIndex)
		res := CaptureInitial(repo, &core.Config{}, "staged", nil)
		if !res.BadScope || res.Scope.Reason == nil || *res.Scope.Reason != "missing_object" {
			t.Fatalf("expected missing_object, got %+v", res)
		}
	})

	t.Run("index_and_private_objects_without_alternates", func(t *testing.T) {
		_, repo, _, _, altIndex, privateDir, _ := setup(t)
		stagedClearSelectionEnv(t)
		t.Setenv("GIT_INDEX_FILE", altIndex)
		t.Setenv("GIT_OBJECT_DIRECTORY", privateDir)
		res := CaptureInitial(repo, &core.Config{}, "staged", nil)
		if !res.BadScope || res.Scope.Reason == nil || *res.Scope.Reason != "missing_object" {
			t.Fatalf("expected missing_object without alternates, got %+v", res)
		}
	})

	t.Run("index_and_private_objects_with_alternates", func(t *testing.T) {
		_, repo, _, _, altIndex, privateDir, defaultIndex := setup(t)
		defaultBefore := stagedTestFileHash(t, defaultIndex)
		altBefore := stagedTestFileHash(t, altIndex)
		stagedClearSelectionEnv(t)
		t.Setenv("GIT_INDEX_FILE", altIndex)
		t.Setenv("GIT_OBJECT_DIRECTORY", privateDir)
		t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", filepath.Join(repo, ".git", "objects"))
		res := CaptureInitial(repo, &core.Config{}, "staged", nil)
		if res.Err != nil || res.BadScope || res.Snapshot == nil {
			t.Fatalf("capture failed: %+v", res)
		}
		if got := string(res.Snapshot.Files[".xmochi/project.json"].Content); got != "alt-config\n" {
			t.Fatalf("config = %q", got)
		}
		if got := string(res.Snapshot.Files["src/Target.java"].Content); got != "BAD\n" {
			t.Fatalf("target = %q", got)
		}
		if stagedTestFileHash(t, defaultIndex) != defaultBefore || stagedTestFileHash(t, altIndex) != altBefore {
			t.Fatal("indexes changed")
		}
	})

	t.Run("only_object_directory_with_default_index_private_blob", func(t *testing.T) {
		_, repo, _, env, _, privateDir, defaultIndex := setup(t)
		// Default index references config blob stored only in private objects.
		privEnv := append(append([]string{}, env...),
			"GIT_OBJECT_DIRECTORY="+privateDir,
			"GIT_ALTERNATE_OBJECT_DIRECTORIES="+filepath.Join(repo, ".git", "objects"),
		)
		privConfigOID := stagedTestBlob(t, repo, privEnv, []byte("private-default-config\n"))
		ruleOID := stagedTestBlob(t, repo, env, []byte("rule\n"))
		scriptOID := stagedTestBlob(t, repo, env, []byte("#!/bin/sh\nexit 0\n"))
		targetOID := stagedTestBlob(t, repo, env, []byte("GOOD\n"))
		indexEnv := append(append([]string{}, env...), "GIT_INDEX_FILE="+defaultIndex)
		stagedTestRunGit(t, repo, append(append([]string{}, env...), "GIT_INDEX_FILE="+defaultIndex), nil, "update-index", "--add", "--cacheinfo", "100644,"+privConfigOID+",.xmochi/project.json")
		stagedTestRunGit(t, repo, indexEnv, nil, "update-index", "--add", "--cacheinfo", "100644,"+ruleOID+",rules/rule.txt")
		stagedTestRunGit(t, repo, indexEnv, nil, "update-index", "--add", "--cacheinfo", "100755,"+scriptOID+",tools/check.sh")
		stagedTestRunGit(t, repo, indexEnv, nil, "update-index", "--add", "--cacheinfo", "100644,"+targetOID+",src/Target.java")

		stagedClearSelectionEnv(t)
		t.Setenv("GIT_OBJECT_DIRECTORY", privateDir)
		t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", filepath.Join(repo, ".git", "objects"))
		res := CaptureInitial(repo, &core.Config{}, "staged", nil)
		if res.Err != nil || res.BadScope || res.Snapshot == nil {
			t.Fatalf("object-only capture failed: %+v", res)
		}
		if got := string(res.Snapshot.Files[".xmochi/project.json"].Content); got != "private-default-config\n" {
			t.Fatalf("config = %q", got)
		}

		stagedClearSelectionEnv(t)
		res = CaptureInitial(repo, &core.Config{}, "staged", nil)
		if !res.BadScope || res.Scope.Reason == nil || *res.Scope.Reason != "missing_object" {
			t.Fatalf("without object env expected missing_object, got %+v", res)
		}
	})

	t.Run("invalid_object_directory", func(t *testing.T) {
		base, repo, _, _, altIndex, _, _ := setup(t)
		stagedClearSelectionEnv(t)
		t.Setenv("GIT_INDEX_FILE", altIndex)
		t.Setenv("GIT_OBJECT_DIRECTORY", filepath.Join(base, "does-not-exist"))
		res := CaptureInitial(repo, &core.Config{}, "staged", nil)
		if !res.BadScope || res.Scope.Reason == nil || (*res.Scope.Reason != "git_unavailable" && *res.Scope.Reason != "missing_object" && *res.Scope.Reason != "git_error") {
			t.Fatalf("invalid object dir not blocked: %+v", res)
		}
	})

	t.Run("empty_existing_object_directory", func(t *testing.T) {
		base, repo, _, _, _, _, _ := setup(t)
		emptyObj := filepath.Join(base, "empty-objects")
		if err := os.MkdirAll(emptyObj, 0o700); err != nil {
			t.Fatal(err)
		}
		stagedClearSelectionEnv(t)
		t.Setenv("GIT_OBJECT_DIRECTORY", emptyObj)
		res := CaptureInitial(repo, &core.Config{}, "staged", nil)
		if !res.BadScope || res.Scope.Reason == nil || *res.Scope.Reason != "missing_object" {
			t.Fatalf("empty object dir expected missing_object, got %+v", res)
		}
	})

	t.Run("corrupt_index", func(t *testing.T) {
		base, repo, _, _, _, _, _ := setup(t)
		bad := filepath.Join(base, "corrupt.index")
		if err := os.WriteFile(bad, []byte("not-a-git-index"), 0o600); err != nil {
			t.Fatal(err)
		}
		stagedClearSelectionEnv(t)
		t.Setenv("GIT_INDEX_FILE", bad)
		res := CaptureInitial(repo, &core.Config{}, "staged", nil)
		if !res.BadScope || res.Scope.Reason == nil || *res.Scope.Reason != "git_error" {
			t.Fatalf("corrupt index expected git_error, got %+v", res)
		}
	})

	t.Run("directory_as_index", func(t *testing.T) {
		base, repo, _, _, _, _, _ := setup(t)
		stagedClearSelectionEnv(t)
		t.Setenv("GIT_INDEX_FILE", base)
		res := CaptureInitial(repo, &core.Config{}, "staged", nil)
		if !res.BadScope || res.Scope.Reason == nil || *res.Scope.Reason != "git_error" {
			t.Fatalf("directory index expected git_error, got %+v", res)
		}
	})

	t.Run("missing_index_does_not_fall_back", func(t *testing.T) {
		base, repo, _, _, _, _, defaultIndex := setup(t)
		stagedClearSelectionEnv(t)
		t.Setenv("GIT_INDEX_FILE", filepath.Join(base, "nonexistent.index"))
		res := CaptureInitial(repo, &core.Config{}, "staged", nil)
		if res.Err != nil || res.BadScope {
			t.Fatalf("missing index should yield empty index snapshot, got %+v", res)
		}
		if res.Snapshot == nil || len(res.Snapshot.Files) != 0 {
			t.Fatalf("missing index fell back to default index files: %+v", res.Snapshot)
		}
		if _, err := os.Stat(defaultIndex); err != nil {
			t.Fatalf("default index missing: %v", err)
		}
	})

	t.Run("missing_blob_object", func(t *testing.T) {
		base, repo, _, env, _, _, _ := setup(t)
		missingOID := "1111111111111111111111111111111111111111"
		idx := filepath.Join(base, "missing-blob.index")
		indexEnv := append(append([]string{}, env...), "GIT_INDEX_FILE="+idx)
		stagedTestRunGit(t, repo, indexEnv, nil, "update-index", "--add", "--cacheinfo", "100644,"+missingOID+",a.txt")
		stagedClearSelectionEnv(t)
		t.Setenv("GIT_INDEX_FILE", idx)
		res := CaptureInitial(repo, &core.Config{}, "staged", nil)
		if !res.BadScope || res.Scope.Reason == nil || *res.Scope.Reason != "missing_object" {
			t.Fatalf("missing blob expected missing_object, got %+v", res)
		}
	})

	t.Run("conflict_stages", func(t *testing.T) {
		base, repo, _, env, _, _, _ := setup(t)
		oid1 := stagedTestBlob(t, repo, env, []byte("one\n"))
		oid2 := stagedTestBlob(t, repo, env, []byte("two\n"))
		oid3 := stagedTestBlob(t, repo, env, []byte("three\n"))
		idx := filepath.Join(base, "conflict.index")
		indexEnv := append(append([]string{}, env...), "GIT_INDEX_FILE="+idx)
		input := []byte(fmt.Sprintf("100644 %s 1\tconflict.txt\n100644 %s 2\tconflict.txt\n100644 %s 3\tconflict.txt\n", oid1, oid2, oid3))
		cmd := exec.Command("git", "-C", repo, "update-index", "--index-info")
		cmd.Env = indexEnv
		cmd.Stdin = bytes.NewReader(input)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build conflict index: %v\n%s", err, out)
		}
		stagedClearSelectionEnv(t)
		t.Setenv("GIT_INDEX_FILE", idx)
		res := CaptureInitial(repo, &core.Config{}, "staged", nil)
		if !res.BadScope || res.Scope.Reason == nil || *res.Scope.Reason != "index_conflict" {
			t.Fatalf("conflict expected index_conflict, got %+v", res)
		}
	})

	t.Run("intent_to_add", func(t *testing.T) {
		base, repo, _, env, _, _, _ := setup(t)
		idx := filepath.Join(base, "ita.index")
		if err := os.WriteFile(filepath.Join(repo, "newfile.txt"), []byte("new\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		indexEnv := append(append([]string{}, env...), "GIT_INDEX_FILE="+idx)
		stagedTestRunGit(t, repo, indexEnv, nil, "add", "-N", "--", "newfile.txt")
		stagedClearSelectionEnv(t)
		t.Setenv("GIT_INDEX_FILE", idx)
		res := CaptureInitial(repo, &core.Config{}, "staged", nil)
		if !res.BadScope || res.Scope.Reason == nil || *res.Scope.Reason != "missing_object" {
			t.Fatalf("intent-to-add expected missing_object, got %+v", res)
		}
	})
}

func TestNonStagedGitCallsIgnoreStagedSelection(t *testing.T) {
	base, repo, _, env := stagedTestNewRepo(t)
	defaultIndex := filepath.Join(repo, ".git", "index")
	altIndex := filepath.Join(base, "alt.index")
	privateDir := filepath.Join(base, "private-objects")
	stagedTestWriteWorktree(t, repo, "default.txt", []byte("default\n"))
	stagedTestBuildIndex(t, repo, defaultIndex, env, "", []stagedTestEntry{
		{path: "default.txt", content: []byte("default\n")},
	})
	stagedTestBuildIndex(t, repo, altIndex, env, privateDir, []stagedTestEntry{
		{path: "alt-only.txt", content: []byte("alt-only\n"), private: true},
	})
	stagedClearSelectionEnv(t)
	t.Setenv("GIT_INDEX_FILE", altIndex)
	t.Setenv("GIT_OBJECT_DIRECTORY", privateDir)
	t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", filepath.Join(repo, ".git", "objects"))
	t.Setenv("GIT_OBJECT_DIRECTORY_INVALID_TEST", "ignored")

	res := CaptureInitial(repo, &core.Config{}, "full", nil)
	if res.Err != nil || res.BadScope || res.Snapshot == nil {
		t.Fatalf("full capture failed under staged selection env: %+v", res)
	}
	if res.Snapshot.Files["default.txt"] == nil {
		t.Fatalf("default tracked file missing: %+v", res.Snapshot.Files)
	}
	if res.Snapshot.Files["alt-only.txt"] != nil {
		t.Fatalf("non-staged capture leaked isolated index path: %+v", res.Snapshot.Files["alt-only.txt"])
	}

	// Non-staged capture also ignores an invalid object directory selection.
	stagedClearSelectionEnv(t)
	t.Setenv("GIT_OBJECT_DIRECTORY", filepath.Join(base, "missing-obj"))
	res = CaptureInitial(repo, &core.Config{}, "full", nil)
	if res.Err != nil || res.BadScope || res.Snapshot == nil {
		t.Fatalf("full capture regressed under invalid object env: %+v", res)
	}
}

func TestRunProcessGitEnvIsolation(t *testing.T) {
	root := t.TempDir()
	for _, kv := range []string{
		"GIT_INDEX_FILE=/tmp/alt.index",
		"GIT_OBJECT_DIRECTORY=/tmp/private-objects",
		"GIT_ALTERNATE_OBJECT_DIRECTORIES=/tmp/alt-objects",
		"GIT_DIR=/tmp/dir",
		"GIT_WORK_TREE=/tmp/work",
		"GIT_COMMON_DIR=/tmp/common",
		"GIT_PREFIX=sub/",
		"GIT_CONFIG_GLOBAL=/tmp/global",
		"GIT_EXTERNAL_DIFF=helper",
		"TEST_LEAK_MARKER=must-not-leak",
	} {
		i := strings.IndexByte(kv, '=')
		t.Setenv(kv[:i], kv[i+1:])
	}
	res := runHelperProcess(t, root, root, "env_dump", nil, 10*time.Second, 200*time.Millisecond, 100000, 1000, nil)
	if !res.HasExit || res.ExitCode != 0 {
		t.Fatalf("env dump failed: %+v", res)
	}
	out := string(res.Stdout)
	if strings.Contains(out, "must-not-leak") {
		t.Fatalf("marker leaked to adapter child: %s", out)
	}
	values := stagedTestEnvMap(strings.Split(strings.TrimSpace(out), "\n"))
	for _, key := range append(append([]string{}, stagedTestGitEnvKeys...), "GIT_DIR", "GIT_WORK_TREE") {
		if _, ok := values[strings.ToUpper(key)]; ok {
			t.Fatalf("Git env %s leaked to adapter child", key)
		}
	}
}

func TestStagedGitObjectsReadOnlySortedSnapshot(t *testing.T) {
	// Verify deterministic snapshot ordering and index signature stability on a
	// larger synthetic index (no branches/commits).
	base, repo, _, env := stagedTestNewRepo(t)
	indexPath := filepath.Join(base, "alt.index")
	entries := make([]stagedTestEntry, 0, 12)
	for i := 0; i < 12; i++ {
		p := filepath.ToSlash(filepath.Join("pkg", fmt.Sprintf("f%02d.txt", 11-i)))
		entries = append(entries, stagedTestEntry{path: p, content: []byte(fmt.Sprintf("content-%02d\n", i))})
	}
	stagedTestBuildIndex(t, repo, indexPath, env, "", entries)
	before := stagedTestFileHash(t, indexPath)
	stagedClearSelectionEnv(t)
	t.Setenv("GIT_INDEX_FILE", indexPath)
	res := CaptureInitial(repo, &core.Config{}, "staged", nil)
	if res.Err != nil || res.BadScope || res.Snapshot == nil {
		t.Fatalf("capture failed: %+v", res)
	}
	keys := make([]string, 0, len(res.Snapshot.Files))
	for k := range res.Snapshot.Files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) != len(entries) {
		t.Fatalf("files len=%d want=%d", len(keys), len(entries))
	}
	for i, k := range keys {
		if res.Snapshot.Files[k].Path != k {
			t.Fatalf("file path mismatch %q %q", k, res.Snapshot.Files[k].Path)
		}
		if i > 0 && keys[i-1] >= k {
			t.Fatalf("keys not sorted: %v", keys)
		}
	}
	if got := stagedTestFileHash(t, indexPath); got != before {
		t.Fatal("index changed after capture")
	}
}

func TestStagedFixtureExternalGitVisibility(t *testing.T) {
	_, repo, _, caller, altIndex, privateDir, altObjDir := stagedTestAltIndexFixture(t)
	t.Chdir(caller)
	stagedClearSelectionEnv(t)
	sep := string(alternateObjectPathSeparator())
	rel := func(p string) string {
		r, err := filepath.Rel(caller, p)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	t.Setenv("GIT_INDEX_FILE", rel(altIndex))
	t.Setenv("GIT_OBJECT_DIRECTORY", rel(privateDir))
	t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", rel(altObjDir)+sep+rel(filepath.Join(repo, ".git", "objects")))
	env, xe := stagedGitEnv(repo)
	if xe != nil {
		t.Fatalf("stagedGitEnv: %v", xe)
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("external git %v failed: %v\n%s", args, err, out)
		}
		return string(out)
	}
	ls := run("ls-files", "--cached", "--stage", "-z")
	for _, want := range []string{".xmochi/project.json", "rules/rule.txt", "tools/check.sh", "src/Target.java"} {
		if !strings.Contains(ls, want) {
			t.Fatalf("external git index missing %s: %q", want, ls)
		}
	}
	if got := run("show", ":.xmochi/project.json"); got != "{\"schema\":1,\"project\":\"alt\"}\n" {
		t.Fatalf("external git alt config = %q", got)
	}
	if got := run("show", ":src/Target.java"); got != "BAD\n" {
		t.Fatalf("external git alt target = %q", got)
	}
	// Without selection env the default index is visible, proving the fixture
	// and external Git differ only by the controlled selection env.
	plain := append([]string{}, stagedTestBaseEnv(stagedTestHome(t, filepath.Dir(repo)))...)
	cmd := exec.Command("git", "-C", repo, "show", ":.xmochi/project.json")
	cmd.Env = plain
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("external git default index failed: %v\n%s", err, out)
	}
	if string(out) != "{\"schema\":1,\"project\":\"default\"}\n" {
		t.Fatalf("external git default config = %q", out)
	}
}

func stagedTestSemanticsHash(t *testing.T, repo, indexPath string) string {
	t.Helper()
	env := append(stagedTestBaseEnv(stagedTestHome(t, t.TempDir())), "GIT_INDEX_FILE="+indexPath)
	cmd := exec.Command("git", "-C", repo, "ls-files", "--cached", "--stage", "-z")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("ls-files semantics failed: %v\n%s", err, out)
	}
	sum := sha256.Sum256(out)
	return hex.EncodeToString(sum[:])
}

func TestStagedCaptureReadOnlyAcrossSuccessAndErrorPaths(t *testing.T) {
	base, repo, _, _, altIndex, privateDir, altObjDir := stagedTestAltIndexFixture(t)
	defaultIndex := filepath.Join(repo, ".git", "index")
	// Use absolute env for deterministic scenarios; relative resolution is
	// covered by the separate relative-path tests.
	type snap struct {
		defaultRaw, defaultSem, altRaw, altSem string
		priv, altObj                           map[string]string
	}
	take := func() snap {
		t.Helper()
		return snap{
			defaultRaw: stagedTestFileHash(t, defaultIndex),
			defaultSem: stagedTestSemanticsHash(t, repo, defaultIndex),
			altRaw:     stagedTestFileHash(t, altIndex),
			altSem:     stagedTestSemanticsHash(t, repo, altIndex),
			priv:       stagedTestTreeHashes(t, privateDir),
			altObj:     stagedTestTreeHashes(t, altObjDir),
		}
	}
	same := func(a, b snap) bool {
		return a.defaultRaw == b.defaultRaw && a.defaultSem == b.defaultSem &&
			a.altRaw == b.altRaw && a.altSem == b.altSem &&
			equalStringMaps(a.priv, b.priv) && equalStringMaps(a.altObj, b.altObj)
	}
	sep := string(alternateObjectPathSeparator())
	corrupt := filepath.Join(base, "corrupt.index")
	if err := os.WriteFile(corrupt, []byte("corrupt-index"), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(base, "missing.index")

	scenarios := []struct {
		name    string
		env     map[string]string
		wantBad bool
	}{
		{name: "valid_isolated", env: map[string]string{
			"GIT_INDEX_FILE": altIndex, "GIT_OBJECT_DIRECTORY": privateDir,
			"GIT_ALTERNATE_OBJECT_DIRECTORIES": altObjDir + sep + filepath.Join(repo, ".git", "objects"),
		}},
		{name: "corrupt_index", env: map[string]string{"GIT_INDEX_FILE": corrupt}, wantBad: true},
		{name: "missing_index", env: map[string]string{"GIT_INDEX_FILE": missing}},
		{name: "missing_objects", env: map[string]string{"GIT_INDEX_FILE": altIndex}, wantBad: true},
	}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			stagedClearSelectionEnv(t)
			for k, v := range sc.env {
				t.Setenv(k, v)
			}
			before := take()
			res := CaptureInitial(repo, &core.Config{}, "staged", nil)
			if sc.wantBad && !res.BadScope {
				t.Fatalf("expected blocked capture, got %+v", res)
			}
			if !sc.wantBad && (res.Err != nil || res.BadScope) {
				t.Fatalf("capture failed: %+v", res)
			}
			after := take()
			if !same(before, after) {
				t.Fatalf("capture modified index/objects: before=%+v after=%+v", before, after)
			}
		})
	}
}

func TestStagedSelectionPathResolutionTables(t *testing.T) {
	type pathCase struct {
		name    string
		cwd     string
		value   string
		windows bool
		want    string
		wantErr bool
	}
	cases := []pathCase{
		// POSIX paths never collapse ".." or symlink parent components.
		{name: "posix_absolute_preserved", cwd: "/base/caller", value: "/repo/linkdir/../link-selection", want: "/repo/linkdir/../link-selection"},
		{name: "posix_relative_no_clean", cwd: "/base/caller", value: "linkdir/../link-selection", want: "/base/caller/linkdir/../link-selection"},
		{name: "posix_parent_no_clean", cwd: "/base/caller", value: "../pool/selection", want: "/base/caller/../pool/selection"},
		{name: "posix_dot_relative", cwd: "/base/caller", value: "./selection", want: "/base/caller/./selection"},
		{name: "posix_empty", cwd: "/base/caller", value: "", want: ""},

		// Windows native forms (verified against Git for Windows expectations).
		{name: "win_current_drive_root", cwd: `C:\work\repo`, value: `\Users\dev\private-selection.idx`, windows: true, want: `C:\Users\dev\private-selection.idx`},
		{name: "win_drive_relative_parent", cwd: `C:\work\repo`, value: `C:..\private-selection.idx`, windows: true, want: `C:\work\repo\..\private-selection.idx`},
		{name: "win_drive_relative_child", cwd: `C:\work\repo`, value: `C:private-selection.idx`, windows: true, want: `C:\work\repo\private-selection.idx`},
		{name: "win_drive_relative_casefold", cwd: `c:\work\repo`, value: `C:..\selection.idx`, windows: true, want: `c:\work\repo\..\selection.idx`},
		{name: "win_drive_relative_bare_drive", cwd: `C:\work\repo`, value: `C:`, windows: true, want: `C:\work\repo`},
		{name: "win_drive_absolute_preserved", cwd: `C:\work\repo`, value: `C:\abs\..\selection.idx`, windows: true, want: `C:\abs\..\selection.idx`},
		{name: "win_drive_absolute_forward_slash", cwd: `C:\work\repo`, value: `C:/abs/selection.idx`, windows: true, want: `C:/abs/selection.idx`},
		{name: "win_unc_preserved", cwd: `C:\work\repo`, value: `\\server\share\dir\..\selection.idx`, windows: true, want: `\\server\share\dir\..\selection.idx`},
		{name: "win_unc_forward_slash_preserved", cwd: `C:\work\repo`, value: `//server/share/selection.idx`, windows: true, want: `//server/share/selection.idx`},
		{name: "win_relative_parent_no_clean", cwd: `C:\work\repo`, value: `..\pool\selection.idx`, windows: true, want: `C:\work\repo\..\pool\selection.idx`},
		{name: "win_relative_child", cwd: `C:\work\repo`, value: `pool\selection.idx`, windows: true, want: `C:\work\repo\pool\selection.idx`},
		{name: "win_root_relative_preserves_components", cwd: `C:\work\repo`, value: `\..\Users\dev\selection.idx`, windows: true, want: `C:\..\Users\dev\selection.idx`},
		{name: "win_cross_drive_relative_blocked", cwd: `C:\work\repo`, value: `D:..\selection.idx`, windows: true, wantErr: true},
		{name: "win_root_relative_unc_cwd_blocked", cwd: `\\server\share\dir`, value: `\Users\dev\selection.idx`, windows: true, wantErr: true},
		{name: "win_relative_unc_cwd_unresolvable", cwd: `\\server\share\dir`, value: `C:selection.idx`, windows: true, wantErr: true},
		{name: "win_empty", cwd: `C:\work\repo`, value: "", windows: true, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, xe := resolveStagedEnvPath(tc.cwd, tc.value, tc.windows)
			if tc.wantErr {
				if xe == nil || xe.Code != "git_error" {
					t.Fatalf("expected git_error, got value=%q err=%v", got, xe)
				}
				return
			}
			if xe != nil {
				t.Fatalf("unexpected error: %v", xe)
			}
			if got != tc.want {
				t.Fatalf("resolved %q from cwd %q (windows=%v), want %q", got, tc.cwd, tc.windows, tc.want)
			}
		})
	}
}

func TestResolveAlternateObjectDirectoriesTables(t *testing.T) {
	// POSIX relative quoted path with separator is preserved without Clean.
	sepUnix := byte(':')
	rawUnix := `../pool/plain` + string(sepUnix) + `"../pool/colon: alt"`
	got, xe := resolveAlternateObjectDirectories("/base/caller", rawUnix, false)
	if xe != nil {
		t.Fatalf("unix alternates: %v", xe)
	}
	entries, xe := splitAlternateObjectDirectories(got, sepUnix)
	if xe != nil {
		t.Fatalf("split unix resolved: %v", xe)
	}
	wantEntries := []string{"/base/caller/../pool/plain", "/base/caller/../pool/colon: alt"}
	if len(entries) != len(wantEntries) || entries[0] != wantEntries[0] || entries[1] != wantEntries[1] {
		t.Fatalf("unix resolved alternates = %v, want %v", entries, wantEntries)
	}
	// Short octal must be rejected explicitly when rewriting is required.
	if got, xe := resolveAlternateObjectDirectories("/base/caller", `"../pool/colon\72 alt"`, false); xe == nil || xe.Code != "git_error" {
		t.Fatalf("short octal should reject, got %q %v", got, xe)
	}
	// Windows paths: root-relative, drive-relative, drive-absolute, quoted semicolon.
	got, xe = resolveAlternateObjectDirectories(`C:\work\repo`, `C:..\alt;\Users\shared;"C:\\work\\semi; alt"`, true)
	if xe != nil {
		t.Fatalf("windows alternates: %v", xe)
	}
	entries, xe = splitAlternateObjectDirectories(got, ';')
	if xe != nil {
		t.Fatalf("split windows resolved: %v", xe)
	}
	wantWin := []string{`C:\work\repo\..\alt`, `C:\Users\shared`, `C:\work\semi; alt`}
	if len(entries) != len(wantWin) {
		t.Fatalf("windows resolved entries len=%d want=%d: %v", len(entries), len(wantWin), entries)
	}
	for i := range wantWin {
		if entries[i] != wantWin[i] {
			t.Fatalf("windows resolved [%d]=%q want %q (all=%v)", i, entries[i], wantWin[i], entries)
		}
	}
	if got, xe := resolveAlternateObjectDirectories(`C:\work\repo`, `"C:\\work\\semi\73 alt"`, true); xe == nil || xe.Code != "git_error" {
		t.Fatalf("short windows octal should reject, got %q %v", got, xe)
	}
	if got, xe := resolveAlternateObjectDirectories(`C:\work\repo`, `D:..\other`, true); xe == nil || xe.Code != "git_error" {
		t.Fatalf("cross-drive alternate should reject, got %q %v", got, xe)
	}
}
