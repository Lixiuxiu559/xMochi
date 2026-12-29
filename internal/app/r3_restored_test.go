package app_test

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/adapter"
	"github.com/Lixiuxiu559/xMochi/internal/app"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

// testGitEnv isolates fixture Git commands from user and system Git config.
func testGitEnv() []string {
	return append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
		"LC_ALL=C",
	)
}

// r3Git runs a fixture-local Git command with a deterministic environment.
func r3Git(t *testing.T, dir string, stdin []byte, args ...string) ([]byte, error) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = testGitEnv()
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	if err != nil {
		return out.Bytes(), &r3GitError{args: args, err: err, stderr: errb.String()}
	}
	return out.Bytes(), nil
}

type r3GitError struct {
	args   []string
	err    error
	stderr string
}

func (e *r3GitError) Error() string {
	return "git " + strings.Join(e.args, " ") + ": " + e.err.Error() + ": " + strings.TrimSpace(e.stderr)
}

func r3GitOK(t *testing.T, dir string, stdin []byte, args ...string) []byte {
	t.Helper()
	out, err := r3Git(t, dir, stdin, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// syntheticCommitObjects creates a temporary repository with two local
// commits. The repository uses only fixture-local Git identity configuration,
// so tests never read the workspace repository or the user's Git config.
func syntheticCommitObjects(t *testing.T) (candidate string, commits []string) {
	t.Helper()
	candidate = canon(t, t.TempDir())
	r3GitOK(t, candidate, nil, "init", "-q", "--template=")
	r3GitOK(t, candidate, nil, "config", "--local", "user.name", "xmochi-test")
	r3GitOK(t, candidate, nil, "config", "--local", "user.email", "xmochi-test@example.invalid")
	writeFile(t, filepath.Join(candidate, "README.md"), "# fixture rule\nOnly paid orders may be refunded.\n", 0o644)
	writeFile(t, filepath.Join(candidate, "internal", "core", "error.go"), "package core\n", 0o644)
	writeFile(t, filepath.Join(candidate, "internal", "core", "types.go"), "package core\n\n// package marker line\n", 0o644)
	writeFile(t, filepath.Join(candidate, "internal", "core", "classify_test.go"), "package core\n", 0o644)
	r3GitOK(t, candidate, nil, "add", "-A")
	r3GitOK(t, candidate, nil, "commit", "-q", "-m", "fixture commit A")
	commitA := strings.TrimSpace(string(r3GitOK(t, candidate, nil, "rev-parse", "HEAD")))
	writeFile(t, filepath.Join(candidate, "internal", "core", "error.go"), "package core\n\n// commit B marker\n", 0o644)
	r3GitOK(t, candidate, nil, "add", "-A")
	r3GitOK(t, candidate, nil, "commit", "-q", "-m", "fixture commit B")
	commitB := strings.TrimSpace(string(r3GitOK(t, candidate, nil, "rev-parse", "HEAD")))
	return candidate, []string{commitA, commitB}
}

func pickCommitWithTree(t *testing.T, candidate string, commits []string, required ...string) string {
	t.Helper()
	for _, id := range commits {
		out, err := r3Git(t, candidate, nil, "ls-tree", "-r", "--name-only", id)
		if err != nil {
			continue
		}
		blob := string(out)
		ok := true
		for _, r := range required {
			if !strings.Contains(blob, r+"\n") {
				ok = false
				break
			}
		}
		if ok {
			return id
		}
	}
	t.Fatalf("no fixture commit contains required files %v", required)
	return ""
}

func importExistingCommits(t *testing.T, candidate, root string, commits []string) {
	t.Helper()
	// Copy fixture commit objects to the isolated repository without creating
	// branches or new commits.
	cmd := exec.Command("git", "-C", candidate, "pack-objects", "--stdout", "--revs")
	cmd.Env = testGitEnv()
	cmd.Stdin = strings.NewReader(strings.Join(commits, "\n") + "\n")
	pack, err := cmd.Output()
	if err != nil {
		t.Fatalf("pack-objects existing objects: %v", err)
	}
	r3GitOK(t, root, pack, "index-pack", "--stdin")
}

func extractCommitTree(t *testing.T, candidate, commit, dest string) {
	t.Helper()
	cmd := exec.Command("git", "-C", candidate, "archive", "--format=tar", commit)
	cmd.Env = testGitEnv()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(stdout)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		clean := filepath.Clean(filepath.FromSlash(hdr.Name))
		if clean == "." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || filepath.IsAbs(clean) {
			t.Fatalf("unsafe archive path %q", hdr.Name)
		}
		target := filepath.Join(dest, clean)
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, os.FileMode(hdr.Mode)&0o777); err != nil {
				t.Fatal(err)
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(tr)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, data, os.FileMode(hdr.Mode)&0o777); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(target, os.FileMode(hdr.Mode)&0o777); err != nil {
				t.Fatal(err)
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("git archive: %v", err)
	}
}

func buildR3GenericTool(t *testing.T) string {
	t.Helper()
	srcDir := t.TempDir()
	mainPath := filepath.Join(srcDir, "main.go")
	writeFile(t, mainPath, toolSource, 0o600)
	toolPath := filepath.Join(t.TempDir(), testExeName("refund-check"))
	cmd := exec.Command("go", "build", "-o", toolPath, mainPath)
	cmd.Dir = srcDir
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build generic fixture tool: %v\n%s", err, out)
	}
	if err := os.Chmod(toolPath, 0o755); err != nil {
		t.Fatal(err)
	}
	return toolPath
}

type objHarness struct {
	t         *testing.T
	candidate string
	root      string
	state     string
	cache     string
	tool      string
	logPath   string
	env       *adapter.Env
	a         *app.App
	commitA   string
	commitB   string
}

func newObjHarness(t *testing.T) *objHarness {
	t.Helper()
	candidate, commits := syntheticCommitObjects(t)
	commitA := pickCommitWithTree(t, candidate, commits, "README.md", "internal/core/error.go", "internal/core/classify_test.go")
	commitB := ""
	for _, id := range commits {
		if id != commitA {
			commitB = id
			break
		}
	}
	if commitB == "" {
		t.Fatal("need two distinct existing commit objects for fixed base fixture")
	}
	base := canon(t, t.TempDir())
	root := filepath.Join(base, "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	root = canon(t, root)
	r3GitOK(t, root, nil, "init", "-q", "--template=")
	importExistingCommits(t, candidate, root, []string{commitA, commitB})
	extractCommitTree(t, candidate, commitA, root)
	// Detached HEAD points at fixture commit A; no branch ref is created.
	writeFile(t, filepath.Join(root, ".git", "HEAD"), commitA+"\n", 0o600)
	state := filepath.Join(base, "state")
	cache := filepath.Join(base, "cache")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, dir := range []string{state, cache} {
			_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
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
	o := &objHarness{
		t: t, candidate: candidate, root: root, state: state, cache: cache,
		tool: buildR3GenericTool(t), logPath: filepath.Join(base, "executions.log"),
		commitA: commitA, commitB: commitB,
	}
	o.env = &adapter.Env{Cwd: root, StateDir: state, CacheDir: cache, Clock: time.Now}
	o.a = app.New(o.env)
	return o
}

func (o *objHarness) configureCheck(target, scope, marker string) {
	t := o.t
	t.Helper()
	toolArgv := []string{
		o.tool, "--scan-dir", scope, "--ext", ".go", "--marker", marker,
		"--json", "--log", o.logPath,
	}
	readme := filepath.Join(o.root, "README.md")
	ruleDigest := core.DigestBytes(mustReadFile(t, readme))
	cfg := map[string]any{
		"schema": 1, "project": "demo", "target": target,
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
		"checks": []any{map[string]any{
			"id": "refund", "module": "root", "analysis": "Java", "rule": "paid-only", "version": "1",
			"source": "README.md", "required": true, "scope": []string{scope}, "requires": []string{},
			"argv": toolArgv, "inputs": []string{}, "report": "json-v1",
			"tests": false, "findingExits": []int{1}, "severity": "error", "timeoutSeconds": 10,
		}},
	}
	writeJSONMap(t, filepath.Join(o.root, ".xmochi", "project.json"), cfg, 0o644)
	trust := map[string]any{"schema": 1, "projects": map[string]any{"demo": map[string]any{
		"root": o.root, "producer": "approved-local-runner", "profile": "demo-refund-v1", "identityVersion": "1",
		"checks": map[string]any{"refund": map[string]any{
			"argv": toolArgv, "tool": "refund-check@1", "adapter": "json@1", "ruleDigest": ruleDigest,
			"environment": map[string]string{"Go": "1.26.6"}, "dependencies": map[string]string{},
		}},
	}}}
	writeJSONMap(t, filepath.Join(o.state, "trust.json"), trust, 0o600)
	writeFile(t, filepath.Join(o.state, "registry", "demo", "approved-local-runner.json"),
		`{"schema":1,"project":"demo","producer":"approved-local-runner","generation":1,"enabled":true,"checks":["refund"],"profile":"demo-refund-v1","maxAgeSeconds":3600,"revokedRuns":[]}`+"\n", 0o600)
}

func (o *objHarness) assertNoBranchOrCreatedCommit() {
	o.t.Helper()
	if out, err := r3Git(o.t, o.root, nil, "show-ref", "--heads"); err == nil {
		o.t.Fatalf("fixture unexpectedly has branches: %s", out)
	}
	if out, err := r3Git(o.t, o.root, nil, "rev-parse", "--verify", "HEAD"); err != nil {
		o.t.Fatalf("detached HEAD should reference existing commit: %v", err)
	} else if strings.TrimSpace(string(out)) != o.commitA {
		o.t.Fatalf("HEAD should still point to existing commit %s, got %s", o.commitA, out)
	}
}

// TestR3RestoredIncrementalLayeringWithExistingCommitObjects verifies the
// common-ancestor incremental scope assertion and layer assertions using
// synthetic Git commit objects imported into a temporary repository. HEAD and
// a temporary tag point at the imported fixture commits.
func TestR3RestoredIncrementalLayeringWithExistingCommitObjects(t *testing.T) {
	o := newObjHarness(t)
	o.configureCheck("refs/tags/review-base", "internal/core", "package")
	r3GitOK(t, o.root, nil, "update-ref", "refs/tags/review-base", o.commitA)
	r3GitOK(t, o.root, nil, "add", "-A")
	// Modify a committed file in the workbar only: this must surface as an
	// unstaged layer on that path, while the new config is staged.
	errPath := filepath.Join(o.root, "internal", "core", "error.go")
	orig, err := os.ReadFile(errPath)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, errPath, string(orig)+"\n// r3 unstaged modification\n", 0o644)
	out := o.a.RunCheck(app.CheckRequest{Mode: "incremental"})
	if out.Exit != 1 || out.Status != "violation" {
		t.Fatalf("incremental check should report marker findings: %+v", out)
	}
	sc := out.Scope
	if sc == nil || sc.Requested != "incremental" || sc.Actual == nil || *sc.Actual != "incremental" {
		t.Fatalf("incremental scope mode wrong: %+v", sc)
	}
	if sc.BaseArg != nil || sc.Base == nil || *sc.Base != o.commitA || sc.Target == nil || *sc.Target != "refs/tags/review-base" || sc.Reason != nil {
		t.Fatalf("incremental base/target wrong: %+v", sc)
	}
	hasPath := func(xs []string, want string) bool {
		for _, x := range xs {
			if x == want {
				return true
			}
		}
		return false
	}
	if !hasPath(sc.Changes, "internal/core/error.go") || !hasPath(sc.Changes, ".xmochi/project.json") {
		t.Fatalf("net changes missing expected paths: %v", sc.Changes)
	}
	if len(sc.Impact) == 0 {
		t.Fatalf("impact empty: %+v", sc)
	}
	var sawUnstaged, sawStaged bool
	for _, im := range sc.Impact {
		if im.Path == "internal/core/error.go" {
			if len(im.Layers) == 1 && im.Layers[0] == "unstaged" {
				sawUnstaged = true
			}
		}
		if im.Path == ".xmochi/project.json" {
			if len(im.Layers) == 1 && im.Layers[0] == "staged" {
				sawStaged = true
			}
		}
	}
	if !sawUnstaged || !sawStaged {
		t.Fatalf("layers not preserved (unstaged=%v staged=%v): %+v", sawUnstaged, sawStaged, sc.Impact)
	}
	if o.concreteLogLines() != 1 {
		t.Fatalf("tool should execute once, got %d", o.concreteLogLines())
	}
	o.assertNoBranchOrCreatedCommit()
}

func (o *objHarness) concreteLogLines() int {
	b, err := os.ReadFile(o.logPath)
	if err != nil || len(strings.TrimSpace(string(b))) == 0 {
		return 0
	}
	return strings.Count(strings.TrimSpace(string(b)), "\n") + 1
}

// TestR3RestoredNamedBaseMoveWithExistingCommitObjects verifies that a moved
// same-name base ref keeps the original fixed object/baseArg on --recheck
// while an independent fresh --base check resolves the moved ref. Only
// imported fixture commit objects and a temporary tag ref are used.
func TestR3RestoredNamedBaseMoveWithExistingCommitObjects(t *testing.T) {
	o := newObjHarness(t)
	tag := "refs/tags/review-base"
	o.configureCheck(tag, "internal/core", "package")
	r3GitOK(t, o.root, nil, "update-ref", tag, o.commitA)
	r3GitOK(t, o.root, nil, "add", "-A")
	tagArg := tag
	first := o.a.RunCheck(app.CheckRequest{Mode: "base", BaseArg: &tagArg})
	if first.Scope == nil || first.Scope.Requested != "base" || first.Scope.Actual == nil || *first.Scope.Actual != "base" ||
		first.Scope.BaseArg == nil || *first.Scope.BaseArg != tag || first.Scope.Base == nil || *first.Scope.Base != o.commitA ||
		first.Scope.Target != nil || first.Scope.Reason != nil {
		t.Fatalf("initial base scope wrong: %+v", first.Scope)
	}
	if first.Exit != 1 {
		t.Fatalf("initial base check should find marker violations: %+v", first)
	}
	// Move the same tag name to a different existing commit object.
	r3GitOK(t, o.root, nil, "update-ref", tag, o.commitB)
	re := o.a.RunCheck(app.CheckRequest{RecheckRun: first.Run})
	if re.Scope == nil || re.Scope.Requested != "base" || re.Scope.Actual == nil || *re.Scope.Actual != "base" ||
		re.Scope.BaseArg == nil || *re.Scope.BaseArg != tag || re.Scope.Base == nil || *re.Scope.Base != o.commitA ||
		re.Scope.Target != nil || re.Scope.Reason != nil {
		t.Fatalf("recheck must retain old fixed base and baseArg: %+v", re.Scope)
	}
	if re.Run == first.Run {
		t.Fatal("recheck must use a new run id")
	}
	fresh := o.a.RunCheck(app.CheckRequest{Mode: "base", BaseArg: &tagArg})
	if fresh.Scope == nil || fresh.Scope.BaseArg == nil || *fresh.Scope.BaseArg != tag ||
		fresh.Scope.Base == nil || *fresh.Scope.Base != o.commitB || *fresh.Scope.Base == o.commitA {
		t.Fatalf("fresh base check must resolve moved ref to new object: firstBase=%s fresh=%+v", o.commitA, fresh.Scope)
	}
	o.assertNoBranchOrCreatedCommit()
}

// TestR3RestoredMissingTargetWithExistingCommitHead verifies the normal
// (non-unborn) HEAD missing_target fallback and committed-unmodified violating
// file assertion using an imported fixture commit as HEAD input. The fixture
// tree is extracted from the fixture commit and left unmodified except
// untracked config.
func TestR3RestoredMissingTargetWithExistingCommitHead(t *testing.T) {
	o := newObjHarness(t)
	o.configureCheck("refs/tags/does-not-exist", "internal/core", "package")
	r3GitOK(t, o.root, nil, "add", "-A")
	// Confirm non-unborn HEAD resolves to the existing commit object.
	headOut := strings.TrimSpace(string(r3GitOK(t, o.root, nil, "rev-parse", "--verify", "HEAD^{commit}")))
	if headOut != o.commitA {
		t.Fatalf("HEAD should be existing commit %s, got %s", o.commitA, headOut)
	}
	out := o.a.RunCheck(app.CheckRequest{Mode: "incremental"})
	if out.Exit != 1 || out.Status != "violation" {
		t.Fatalf("missing target full fallback should find committed violation: %+v", out)
	}
	sc := out.Scope
	if sc == nil || sc.Requested != "incremental" || sc.Actual == nil || *sc.Actual != "full" ||
		sc.BaseArg != nil || sc.Base != nil || sc.Target == nil || *sc.Target != "refs/tags/does-not-exist" ||
		sc.Reason == nil || *sc.Reason != "missing_target" || len(sc.Changes) != 0 || len(sc.Impact) != 0 {
		t.Fatalf("missing_target fallback scope wrong: %+v", sc)
	}
	it := out.Items[0]
	if it.State != "findings" || it.Source != "executed" || it.Counts.New == 0 {
		t.Fatalf("committed unmodified violation not found: %+v", it)
	}
	foundExpected := false
	for _, e := range it.Expected {
		if e == "internal/core/error.go" {
			foundExpected = true
		}
	}
	if !foundExpected {
		t.Fatalf("committed file missing from expected coverage: %v", it.Expected)
	}
	// Verify the violating committed file is byte-identical to its object in
	// existing commit A (it was not modified by the fixture).
	disk := mustReadFile(t, filepath.Join(o.root, "internal", "core", "error.go"))
	obj := r3GitOK(t, o.candidate, nil, "show", o.commitA+":internal/core/error.go")
	if !bytes.Equal(disk, obj) {
		t.Fatal("committed fixture file differs from existing commit object")
	}
	if o.concreteLogLines() != 1 {
		t.Fatalf("tool should execute once, got %d", o.concreteLogLines())
	}
	o.assertNoBranchOrCreatedCommit()
}

var _ = json.Marshal
var _ = strings.TrimSpace
