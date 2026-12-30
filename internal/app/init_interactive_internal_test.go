package app

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/adapter"
)

type oneShotMutatingReader struct {
	once   bool
	mutate func()
	answer []byte
	done   bool
}

func (r *oneShotMutatingReader) Read(p []byte) (int, error) {
	if !r.once {
		r.once = true
		if r.mutate != nil {
			r.mutate()
		}
	}
	if r.done {
		return 0, io.EOF
	}
	r.done = true
	n := copy(p, r.answer)
	return n, nil
}

func newInteractiveTestApp(t *testing.T, root string) (*App, *adapter.Env) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	env := &adapter.Env{Cwd: rootReal, StateDir: filepath.Join(base, "state"), CacheDir: filepath.Join(base, "cache"), Clock: time.Now}
	return New(env), env
}

func writeTestFile(t *testing.T, p, content string, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, perm); err != nil {
		t.Fatal(err)
	}
}

func TestInteractiveRollbackOnPartialFailure(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "go.mod"), "module example.com/r\n\ngo 1.24\n", 0o644)
	writeTestFile(t, filepath.Join(root, "main.go"), "package main\n\nfunc main() {}\n", 0o644)
	a, env := newInteractiveTestApp(t, root)
	t.Cleanup(func() { initInteractiveWriteHook = nil })
	initInteractiveWriteHook = func(rel string) error {
		if rel == "trust.json" {
			return os.ErrPermission
		}
		return nil
	}
	var out bytes.Buffer
	code := a.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out)
	if code != 2 || !strings.Contains(out.String(), "回滚") {
		t.Fatalf("expected rollback failure exit2, got %d out=%s", code, out.String())
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi", "project.json")); !os.IsNotExist(err) {
		t.Fatalf("config should be rolled back: %v", err)
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "trust.json")); !os.IsNotExist(err) {
		t.Fatalf("trust should not exist after rollback: %v", err)
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "registry", filepath.Base(root), "local-runner.json")); !os.IsNotExist(err) {
		t.Fatalf("registry should be rolled back: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi")); !os.IsNotExist(err) {
		t.Fatalf("empty .xmochi directory should be cleaned after rollback: %v", err)
	}

	// Fail registry after config write: config must be removed too.
	root2 := t.TempDir()
	writeTestFile(t, filepath.Join(root2, "go.mod"), "module example.com/r2\n\ngo 1.24\n", 0o644)
	writeTestFile(t, filepath.Join(root2, "main.go"), "package main\n\nfunc main() {}\n", 0o644)
	a2, _ := newInteractiveTestApp(t, root2)
	initInteractiveWriteHook = func(rel string) error {
		if strings.Contains(rel, "registry") {
			return os.ErrPermission
		}
		return nil
	}
	out.Reset()
	code = a2.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out)
	if code != 2 || !strings.Contains(out.String(), "回滚") {
		t.Fatalf("expected registry failure rollback, got %d out=%s", code, out.String())
	}
	if _, err := os.Stat(filepath.Join(root2, ".xmochi", "project.json")); !os.IsNotExist(err) {
		t.Fatalf("config should be removed after registry write failure: %v", err)
	}
}

func TestInteractiveDriftRejectedWithoutWrites(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "go.mod"), "module example.com/d\n\ngo 1.24\n", 0o644)
	writeTestFile(t, filepath.Join(root, "main.go"), "package main\n\nfunc main() {}\n", 0o644)
	a, env := newInteractiveTestApp(t, root)
	reader := &oneShotMutatingReader{
		answer: []byte("y\n"),
		mutate: func() {
			writeTestFile(t, filepath.Join(root, "main.go"), "package main\nfunc main(){}\n", 0o644)
		},
	}
	var out bytes.Buffer
	code := a.RunInitInteractive(InitRequest{}, reader, &out)
	if code != 2 || !strings.Contains(out.String(), "plan_mismatch") {
		t.Fatalf("expected plan_mismatch exit2, got %d out=%s", code, out.String())
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi")); !os.IsNotExist(err) {
		t.Fatal("drift rejection must not write config")
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "trust.json")); !os.IsNotExist(err) {
		t.Fatal("drift rejection must not write trust")
	}
}

func TestInteractivePreservesOtherTrustAndRollsBackExisting(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "go.mod"), "module example.com/pres\n\ngo 1.24\n", 0o644)
	writeTestFile(t, filepath.Join(root, "main.go"), "package main\n\nfunc main() {}\n", 0o644)
	a, env := newInteractiveTestApp(t, root)
	otherRoot := filepath.Join(t.TempDir(), "other")
	if err := os.MkdirAll(otherRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	otherRoot, err := filepath.EvalSymlinks(otherRoot)
	if err != nil {
		t.Fatal(err)
	}
	baselinePath := filepath.Join(t.TempDir(), "base.json")
	trustDoc := map[string]any{
		"schema": 1,
		"projects": map[string]any{
			"other": map[string]any{
				"root": otherRoot, "producer": "p2", "profile": "other-v1", "identityVersion": "2",
				"baselinePath":   baselinePath,
				"historyCommits": []string{"0123456789abcdef0123456789abcdef01234567"},
				"checks": map[string]any{
					"lint": map[string]any{"argv": []string{"lint"}, "tool": "lint@1", "adapter": "json@1", "ruleDigest": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
				},
			},
		},
	}
	trustJSON, merr := json.MarshalIndent(trustDoc, "", "  ")
	if merr != nil {
		t.Fatal(merr)
	}
	writeTestFile(t, filepath.Join(env.StateDir, "trust.json"), string(trustJSON)+"\n", 0o600)
	oldTrust, _ := os.ReadFile(filepath.Join(env.StateDir, "trust.json"))
	t.Cleanup(func() { initInteractiveWriteHook = nil })
	initInteractiveWriteHook = func(rel string) error {
		if rel == "trust.json" {
			return os.ErrPermission
		}
		return nil
	}
	var out bytes.Buffer
	code := a.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out)
	if code != 2 || !strings.Contains(out.String(), "回滚") {
		t.Fatalf("expected rollback preserving existing trust, code=%d out=%s", code, out.String())
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi", "project.json")); !os.IsNotExist(err) {
		t.Fatal("config should be rolled back")
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "registry")); !os.IsNotExist(err) {
		t.Fatal("registry should be rolled back")
	}
	nowTrust, _ := os.ReadFile(filepath.Join(env.StateDir, "trust.json"))
	if !bytes.Equal(oldTrust, nowTrust) {
		t.Fatal("existing trust bytes changed after rollback")
	}
	initInteractiveWriteHook = nil
	out.Reset()
	code = a.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out)
	if code != 0 {
		t.Fatalf("init after clearing failure failed: %d %s", code, out.String())
	}
	tf, xe := adapter.ParseTrust(mustReadFileApp(t, filepath.Join(env.StateDir, "trust.json")))
	if xe != nil {
		t.Fatal(xe)
	}
	other, ok := tf.Projects["other"]
	if !ok || other.Root != otherRoot || other.Producer != "p2" || other.Profile != "other-v1" ||
		other.IdentityVersion != "2" || other.BaselinePath != baselinePath ||
		len(other.HistoryCommits) != 1 || other.HistoryCommits[0] != "0123456789abcdef0123456789abcdef01234567" ||
		other.Checks["lint"].Tool != "lint@1" {
		t.Fatalf("other project trust was not preserved: %+v", other)
	}
	if _, ok := tf.Projects[filepath.Base(root)]; !ok {
		t.Fatalf("current project missing after success: %+v", tf.Projects)
	}
}

func mustReadFileApp(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
