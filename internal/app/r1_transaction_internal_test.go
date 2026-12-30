package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/adapter"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func needGofmtInternal(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("gofmt"); err != nil {
		t.Skip("gofmt required")
	}
}

func newSharedStateApps(t *testing.T) (string, string, *adapter.Env, *adapter.Env) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(base, "state")
	cache := filepath.Join(base, "cache")
	rootA := filepath.Join(base, "rootA")
	rootB := filepath.Join(base, "rootB")
	for _, r := range []string{rootA, rootB} {
		if err := os.MkdirAll(r, 0o755); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(r, "go.mod"), "module example.com/"+filepath.Base(r)+"\n\ngo 1.24\n", 0o644)
		writeTestFile(t, filepath.Join(r, "main.go"), "package main\n\nfunc main() {}\n", 0o644)
	}
	realRootA, err := filepath.EvalSymlinks(rootA)
	if err != nil {
		t.Fatal(err)
	}
	realRootB, err := filepath.EvalSymlinks(rootB)
	if err != nil {
		t.Fatal(err)
	}
	envA := &adapter.Env{Cwd: realRootA, StateDir: state, CacheDir: cache, Clock: time.Now}
	envB := &adapter.Env{Cwd: realRootB, StateDir: state, CacheDir: cache, Clock: time.Now}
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
	return realRootA, realRootB, envA, envB
}

type blockingRead struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (r *blockingRead) Read(p []byte) (int, error) {
	r.once.Do(func() { close(r.started) })
	<-r.release
	return 0, os.ErrClosed
}

type gateReader struct {
	ready   chan struct{}
	release chan struct{}
	once    sync.Once
}

func (r *gateReader) Read(p []byte) (int, error) {
	r.once.Do(func() { close(r.ready) })
	<-r.release
	n := copy(p, []byte("y\n"))
	return n, nil
}

type inspectOnRead struct {
	once   sync.Once
	check  func()
	answer string
}

func (r *inspectOnRead) Read(p []byte) (int, error) {
	r.once.Do(r.check)
	return copy(p, []byte(r.answer)), nil
}

func TestInteractivePreconfirmStaticNoGitToolWritesAndStrictNL(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell PATH probe fixture is POSIX-only")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "proj")
	state := filepath.Join(base, "state")
	cache := filepath.Join(base, "cache")
	writeTestFile(t, filepath.Join(root, "go.mod"), "module example.com/static\n\ngo 1.24\n", 0o644)
	writeTestFile(t, filepath.Join(root, "main.go"), "package main\n\nfunc main() {}\n", 0o644)
	realRoot, _ := filepath.EvalSymlinks(root)
	marker := filepath.Join(base, "invoked.log")
	bin := filepath.Join(base, "bin")
	for _, name := range []string{"git", "gofmt"} {
		writeTestFile(t, filepath.Join(bin, name), "#!/bin/sh\necho "+name+" >> "+marker+"\nexit 1\n", 0o755)
	}
	t.Setenv("PATH", bin)
	env := &adapter.Env{Cwd: realRoot, StateDir: state, CacheDir: cache, Clock: time.Now}
	a := New(env)
	var out bytes.Buffer
	reader := &inspectOnRead{
		answer: "n\n",
		check: func() {
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("pre-confirm flow executed git/tool before prompt: %v", err)
			}
			if _, err := os.Stat(filepath.Join(root, ".xmochi")); !os.IsNotExist(err) {
				t.Fatalf("pre-confirm flow wrote project config: %v", err)
			}
			if _, err := os.Stat(filepath.Join(state, "trust.json")); !os.IsNotExist(err) {
				t.Fatalf("pre-confirm flow wrote trust: %v", err)
			}
			if entries, err := os.ReadDir(state); err == nil && len(entries) > 0 {
				t.Fatalf("pre-confirm flow wrote state entries: %v", entries)
			}
		},
	}
	code := a.RunInitInteractive(InitRequest{}, reader, &out)
	if code != 2 || !strings.Contains(out.String(), "未确认") {
		t.Fatalf("decline failed code=%d out=%s", code, out.String())
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("git/tool was invoked before/at decline: %v", err)
	}
	// Unnewline-terminated y/yes followed by EOF must be rejected.
	for _, answer := range []string{"y", "yes"} {
		out.Reset()
		code = a.RunInitInteractive(InitRequest{}, strings.NewReader(answer), &out)
		if code != 2 || !strings.Contains(out.String(), "未确认") {
			t.Fatalf("answer %q without newline must be rejected: code=%d out=%s", answer, code, out.String())
		}
		if _, err := os.Stat(filepath.Join(root, ".xmochi")); !os.IsNotExist(err) {
			t.Fatal("unterminated confirmation must not write config")
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatal("unterminated confirmation must not execute tools")
		}
	}
}

func TestInteractivePromptCancelNoWrites(t *testing.T) {
	_, _, envA, _ := newSharedStateApps(t)
	a := New(envA)
	br := &blockingRead{started: make(chan struct{}), release: make(chan struct{})}
	cancel := make(chan struct{})
	var out bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- a.RunInitInteractive(InitRequest{Cancel: cancel}, br, &out)
	}()
	select {
	case <-br.started:
	case <-time.After(5 * time.Second):
		t.Fatal("did not reach prompt")
	}
	close(cancel)
	select {
	case code := <-done:
		if code != 2 || !strings.Contains(out.String(), "canceled") {
			t.Fatalf("prompt cancel wrong code=%d out=%s", code, out.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("prompt cancel did not return")
	}
	close(br.release)
	if _, err := os.Stat(filepath.Join(envA.Root(), ".xmochi")); !os.IsNotExist(err) {
		t.Fatal("prompt cancel wrote config")
	}
}

func TestInteractiveProbeCancelReapsProcessTreeAndScratch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX process-group signal fixture")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "proj")
	state := filepath.Join(base, "state")
	cache := filepath.Join(base, "cache")
	writeTestFile(t, filepath.Join(root, "src", "a.txt"), "hello\n", 0o644)
	marker := filepath.Join(base, "pids.txt")
	cmd := fmt.Sprintf("echo $$ > '%s'; sleep 30 & echo $! >> '%s'; wait", marker, marker)
	cfg := map[string]any{
		"schema": 1, "project": "probe", "target": nil,
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
		"checks": []any{map[string]any{
			"id": "a", "module": "root", "analysis": "Text", "rule": "demo", "version": "1",
			"required": true, "scope": []any{"src"}, "argv": []any{"/bin/sh", "-c", cmd}, "inputs": []any{},
			"report": "json-v1", "tests": false, "findingExits": []any{}, "severity": "error", "timeoutSeconds": 30,
		}},
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	writeTestFile(t, filepath.Join(root, ".xmochi", "project.json"), string(b)+"\n", 0o644)
	realRoot, _ := filepath.EvalSymlinks(root)
	env := &adapter.Env{Cwd: realRoot, StateDir: state, CacheDir: cache, Clock: time.Now}
	a := New(env)
	cancel := make(chan struct{})
	var out bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- a.RunInitInteractive(InitRequest{Cancel: cancel}, strings.NewReader("y\n"), &out)
	}()
	deadline := time.Now().Add(8 * time.Second)
	var pids []int
	for time.Now().Before(deadline) {
		data, rerr := os.ReadFile(marker)
		if rerr == nil {
			lines := strings.Fields(strings.TrimSpace(string(data)))
			if len(lines) >= 2 {
				for _, ln := range lines {
					if n, perr := strconv.Atoi(ln); perr == nil {
						pids = append(pids, n)
					}
				}
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(pids) < 2 {
		close(cancel)
		t.Fatalf("probe process tree did not start; pids=%v out=%s", pids, out.String())
	}
	close(cancel)
	select {
	case code := <-done:
		if code != 2 || !strings.Contains(out.String(), "canceled") {
			t.Fatalf("probe cancel wrong code=%d out=%s", code, out.String())
		}
	case <-time.After(8 * time.Second):
		t.Fatal("probe cancel did not return")
	}
	time.Sleep(100 * time.Millisecond)
	for _, pid := range pids {
		if testProcessAlive(pid) {
			t.Fatalf("probe descendant pid %d still alive after cancel", pid)
		}
	}
	if _, err := os.Stat(filepath.Join(state, "trust.json")); !os.IsNotExist(err) {
		t.Fatal("canceled probe wrote trust")
	}
	if _, err := os.Stat(filepath.Join(state, "registry")); !os.IsNotExist(err) {
		t.Fatal("canceled probe wrote registry")
	}
	if entries, err := os.ReadDir(filepath.Join(cache, "runs")); err == nil {
		for _, ent := range entries {
			if strings.HasPrefix(ent.Name(), "init-probe-") {
				t.Fatalf("leftover probe scratch directory: %s", ent.Name())
			}
		}
	}
}

func TestInteractiveCommitPostWriteRollbackAndCrashRecovery(t *testing.T) {
	needGofmtInternal(t)
	// 1. Failure after trust file replaced (simulating post-rename fsync error)
	root, a, env := newGoFormatTestAppInternal(t)
	t.Cleanup(func() {
		initInteractiveAfterWriteHook = nil
		initInteractiveCommitCrashHook = nil
		initInteractiveWriteHook = nil
	})
	initInteractiveAfterWriteHook = func(rel string) error {
		if rel == "trust.json" {
			return fmt.Errorf("simulated post-rename fsync failure")
		}
		return nil
	}
	var out bytes.Buffer
	code := a.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out)
	if code != 2 || !strings.Contains(out.String(), "回滚") {
		t.Fatalf("post-write failure should rollback: code=%d out=%s", code, out.String())
	}
	for _, p := range []string{
		filepath.Join(root, ".xmochi", "project.json"),
		filepath.Join(env.StateDir, "trust.json"),
		filepath.Join(env.StateDir, "registry", filepath.Base(root), "local-runner.json"),
		filepath.Join(env.StateDir, "init-transaction.json"),
	} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("rollback left file %s: %v", p, err)
		}
	}
	initInteractiveAfterWriteHook = nil

	// 2. Existing config mode/bytes restoration after post-write failure.
	base, _ := filepath.EvalSymlinks(t.TempDir())
	jroot := filepath.Join(base, "java")
	writeTestFile(t, filepath.Join(jroot, "pom.xml"), `<project></project>`, 0o644)
	writeTestFile(t, filepath.Join(jroot, "src", "main", "java", "A.java"), "class A {}", 0o644)
	oldCfg := []byte("{\n  \"schema\": 1,\n  \"project\": \"java\",\n  \"target\": null,\n  \"modules\": [],\n  \"checks\": []\n}\n")
	cfgPath2 := filepath.Join(jroot, ".xmochi", "project.json")
	writeTestFile(t, cfgPath2, string(oldCfg), 0o640)
	origCfgFi, origCfgErr := os.Stat(cfgPath2)
	if origCfgErr != nil {
		t.Fatal(origCfgErr)
	}
	origCfgMode := origCfgFi.Mode().Perm()
	realJRoot, _ := filepath.EvalSymlinks(jroot)
	ja := New(&adapter.Env{Cwd: realJRoot, StateDir: filepath.Join(base, "jstate"), CacheDir: filepath.Join(base, "jcache"), Clock: time.Now})
	initInteractiveAfterWriteHook = func(rel string) error {
		if rel == ".xmochi/project.json" {
			return fmt.Errorf("simulated fsync failure after config rename")
		}
		return nil
	}
	out.Reset()
	code = ja.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out)
	if code != 2 || !strings.Contains(out.String(), "回滚") {
		t.Fatalf("config post-write failure should rollback: code=%d out=%s", code, out.String())
	}
	gotCfg, err := os.ReadFile(filepath.Join(jroot, ".xmochi", "project.json"))
	if err != nil || string(gotCfg) != string(oldCfg) {
		t.Fatalf("config bytes not restored: %q %v", gotCfg, err)
	}
	fi, err := os.Stat(cfgPath2)
	if err != nil || fi.Mode().Perm() != origCfgMode {
		t.Fatalf("config mode not restored: got=%v want=%04o err=%v", fi.Mode().Perm(), origCfgMode, err)
	}
	initInteractiveAfterWriteHook = nil

	// 3. Simulated abrupt stop leaves journal; next check recovers old state.
	root2, a2, env2 := newGoFormatTestAppInternal(t)
	initInteractiveCommitCrashHook = func(rel string) bool { return rel == "trust.json" }
	out.Reset()
	func() {
		defer func() { _ = recover() }()
		_ = a2.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out)
	}()
	initInteractiveCommitCrashHook = nil
	if _, err := os.Stat(filepath.Join(env2.StateDir, "init-transaction.json")); err != nil {
		t.Fatalf("simulated crash should leave journal: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root2, ".xmochi", "project.json")); err != nil {
		t.Fatalf("simulated crash should leave partial target: %v", err)
	}
	res := a2.RunCheck(CheckRequest{Mode: "full"})
	if res.Exit != 2 || len(res.Reasons) == 0 || res.Reasons[0] != "config_missing" {
		t.Fatalf("check after crash recovery should see config_missing: %+v", res)
	}
	for _, p := range []string{
		filepath.Join(root2, ".xmochi", "project.json"),
		filepath.Join(env2.StateDir, "trust.json"),
		filepath.Join(env2.StateDir, "init-transaction.json"),
	} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("recovery left %s: %v", p, err)
		}
	}
}

func newGoFormatTestAppInternal(t *testing.T) (string, *App, *adapter.Env) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "proj")
	writeTestFile(t, filepath.Join(root, "go.mod"), "module example.com/rt\n\ngo 1.24\n", 0o644)
	writeTestFile(t, filepath.Join(root, "main.go"), "package main\n\nfunc main() {}\n", 0o644)
	realRoot, _ := filepath.EvalSymlinks(root)
	env := &adapter.Env{Cwd: realRoot, StateDir: filepath.Join(base, "state"), CacheDir: filepath.Join(base, "cache"), Clock: time.Now}
	t.Cleanup(func() {
		_ = filepath.Walk(env.StateDir, func(p string, info os.FileInfo, err error) error {
			if err == nil {
				if info.IsDir() {
					_ = os.Chmod(p, 0o700)
				} else {
					_ = os.Chmod(p, 0o600)
				}
			}
			return nil
		})
	})
	return realRoot, New(env), env
}

func TestInteractiveConcurrentWorkspacesSharedStateRoot(t *testing.T) {
	needGofmtInternal(t)
	rootA, rootB, envA, envB := newSharedStateApps(t)
	a := New(envA)
	b := New(envB)
	rA := &gateReader{ready: make(chan struct{}), release: make(chan struct{})}
	rB := &gateReader{ready: make(chan struct{}), release: make(chan struct{})}
	var outA, outB bytes.Buffer
	chA := make(chan int, 1)
	chB := make(chan int, 1)
	go func() { chA <- a.RunInitInteractive(InitRequest{}, rA, &outA) }()
	go func() { chB <- b.RunInitInteractive(InitRequest{}, rB, &outB) }()
	for i, ch := range []chan struct{}{rA.ready, rB.ready} {
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatalf("reader %d did not reach prompt", i)
		}
	}
	close(rA.release)
	close(rB.release)
	var codeA, codeB int
	for i, ch := range []chan int{chA, chB} {
		select {
		case c := <-ch:
			if i == 0 {
				codeA = c
			} else {
				codeB = c
			}
		case <-time.After(10 * time.Second):
			t.Fatal("concurrent init did not finish")
		}
	}
	if !((codeA == 0 && codeB == 2) || (codeA == 2 && codeB == 0)) {
		t.Fatalf("two workspaces should serialize with one conflict: A=%d (%s) B=%d (%s)", codeA, outA.String(), codeB, outB.String())
	}
	loserRoot, loser := rootA, a
	loserOut := &outA
	if codeA == 0 {
		loserRoot, loser, loserOut = rootB, b, &outB
	}
	if _, err := os.Stat(filepath.Join(loserRoot, ".xmochi", "project.json")); !os.IsNotExist(err) {
		t.Fatal("conflicting workspace got config written")
	}
	loserOut.Reset()
	if code := loser.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), loserOut); code != 0 {
		t.Fatalf("loser retry failed: code=%d out=%s", code, loserOut.String())
	}
	trustRaw, err := os.ReadFile(filepath.Join(envA.StateDir, "trust.json"))
	if err != nil {
		t.Fatal(err)
	}
	tf, xe := adapter.ParseTrust(trustRaw)
	if xe != nil || len(tf.Projects) != 2 {
		t.Fatalf("both project authorizations should be preserved: xe=%v projects=%d", xe, len(tf.Projects))
	}
	for _, r := range []string{rootA, rootB} {
		if _, err := os.Stat(filepath.Join(r, ".xmochi", "project.json")); err != nil {
			t.Fatalf("winner config missing for %s: %v", r, err)
		}
		if _, err := os.Stat(filepath.Join(envA.StateDir, "registry", filepath.Base(r), "local-runner.json")); err != nil {
			t.Fatalf("winner registry missing for %s: %v", r, err)
		}
	}
}

func TestInteractiveRegistryPreservesMetadataAndIgnoresUnreviewedCheck(t *testing.T) {
	needGofmtInternal(t)
	root, a, env := newGoFormatTestAppInternal(t)
	var out bytes.Buffer
	if code := a.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out); code != 0 {
		t.Fatalf("first init failed: %d %s", code, out.String())
	}
	trustPath := filepath.Join(env.StateDir, "trust.json")
	var tf map[string]any
	if err := json.Unmarshal(mustReadFileApp(t, trustPath), &tf); err != nil {
		t.Fatal(err)
	}
	proj := tf["projects"].(map[string]any)[filepath.Base(root)].(map[string]any)
	checks := proj["checks"].(map[string]any)
	checks["hidden"] = map[string]any{
		"argv": []any{"true"}, "tool": "hidden@1", "adapter": "json@1",
		"ruleDigest": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
	}
	tb, _ := json.MarshalIndent(tf, "", "  ")
	writeTestFile(t, trustPath, string(tb)+"\n", 0o600)
	regPath := filepath.Join(env.StateDir, "registry", filepath.Base(root), "local-runner.json")
	reg := map[string]any{
		"schema": 1, "project": filepath.Base(root), "producer": "local-runner",
		"generation": 5, "enabled": true, "checks": []any{"legacy"},
		"profile": "xmochi-local-v1", "maxAgeSeconds": 3600, "revokedRuns": []any{"oldrun"},
	}
	rb, _ := json.MarshalIndent(reg, "", "  ")
	writeTestFile(t, regPath, string(rb)+"\n", 0o600)
	out.Reset()
	if code := a.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out); code != 0 {
		t.Fatalf("second init failed: %d %s", code, out.String())
	}
	trustAfter, xe := adapter.ParseTrust(mustReadFileApp(t, trustPath))
	if xe != nil {
		t.Fatal(xe)
	}
	kept := trustAfter.Projects[filepath.Base(root)].Checks
	if _, ok := kept["hidden"]; !ok {
		t.Fatal("unreviewed existing trust check hidden was dropped")
	}
	regAfter, rxe := adapter.ParseRegistration(mustReadFileApp(t, regPath))
	if rxe != nil {
		t.Fatal(rxe)
	}
	if regAfter.Generation != 5 || !regAfter.Enabled || len(regAfter.RevokedRuns) != 1 || regAfter.RevokedRuns[0] != "oldrun" {
		t.Fatalf("registry metadata was not preserved: %+v", regAfter)
	}
	for _, id := range regAfter.Checks {
		if id == "hidden" {
			t.Fatalf("unreviewed trust check was merged into registry checks: %v", regAfter.Checks)
		}
	}
	if !containsString(regAfter.Checks, "legacy") || !containsString(regAfter.Checks, "root-gofmt") {
		t.Fatalf("registry checks should preserve legacy and add reviewed gofmt check: %v", regAfter.Checks)
	}
}

func TestInteractiveSkeletonThreeCommandFlow(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell custom rule fixture")
	}
	base, _ := filepath.EvalSymlinks(t.TempDir())
	root := filepath.Join(base, "custom")
	writeTestFile(t, filepath.Join(root, "pom.xml"), `<project></project>`, 0o644)
	writeTestFile(t, filepath.Join(root, "src", "main", "java", "A.java"), "class A {}", 0o644)
	realRoot, _ := filepath.EvalSymlinks(root)
	env := &adapter.Env{Cwd: realRoot, StateDir: filepath.Join(base, "state"), CacheDir: filepath.Join(base, "cache"), Clock: time.Now}
	a := New(env)
	t.Cleanup(func() {
		for _, dir := range []string{env.StateDir, env.CacheDir} {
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
	var out bytes.Buffer
	// Decline skeleton first: no writes.
	if code := a.RunInitInteractive(InitRequest{}, strings.NewReader("n\n"), &out); code != 2 {
		t.Fatalf("skeleton decline code=%d out=%s", code, out.String())
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi")); !os.IsNotExist(err) {
		t.Fatal("skeleton decline wrote config")
	}
	// 1) Generate editable skeleton.
	out.Reset()
	if code := a.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out); code != 2 || !strings.Contains(out.String(), "尚未就绪") ||
		!strings.Contains(out.String(), "重新运行 xmochi init") {
		t.Fatalf("skeleton generation wrong: code=%d out=%s", code, out.String())
	}
	cfgPath := filepath.Join(root, ".xmochi", "project.json")
	if _, err := os.Stat(cfgPath); err != nil {
		t.Fatalf("skeleton config missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "trust.json")); !os.IsNotExist(err) {
		t.Fatal("skeleton must not write trust")
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "registry")); !os.IsNotExist(err) {
		t.Fatal("skeleton must not write registry")
	}
	// User edits business rule/script and fills the skeleton entry.
	writeTestFile(t, filepath.Join(root, "rules", "rule.txt"), "# custom rule\n", 0o644)
	script := "#!/bin/sh\nset -eu\nprintf '%s\\n' '{\"schema\":1,\"complete\":true,\"analysis\":\"Java\",\"rule\":\"custom\",\"version\":\"1\",\"tool\":\"custom@1\",\"environment\":[],\"covered\":[\"src/main/java/A.java\"],\"total\":0,\"findings\":[],\"metrics\":[]}'\n"
	writeTestFile(t, filepath.Join(root, "tools", "check.sh"), script, 0o755)
	cfg := map[string]any{
		"schema": 1, "project": "custom", "target": nil,
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
		"checks": []any{map[string]any{
			"id": "custom", "module": "root", "analysis": "Java", "rule": "custom", "version": "1",
			"source": "rules/rule.txt", "required": true, "scope": []any{"src/main/java"},
			"argv": []any{"sh", "tools/check.sh"}, "inputs": []any{"tools/check.sh"},
			"report": "json-v1", "tests": false, "findingExits": []any{}, "severity": "error", "timeoutSeconds": 30,
		}},
	}
	cb, _ := json.MarshalIndent(cfg, "", "  ")
	writeTestFile(t, cfgPath, string(cb)+"\n", 0o644)
	// 2) Second init reviews and authorizes (probes once after consent), config unchanged.
	cfgBefore := mustReadFileApp(t, cfgPath)
	out.Reset()
	if code := a.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out); code != 0 {
		t.Fatalf("authorization init failed: code=%d out=%s", code, out.String())
	}
	if !bytes.Equal(cfgBefore, mustReadFileApp(t, cfgPath)) {
		t.Fatal("second init rewrote user-edited config")
	}
	tf, xe := adapter.ParseTrust(mustReadFileApp(t, filepath.Join(env.StateDir, "trust.json")))
	if xe != nil {
		t.Fatal(xe)
	}
	tc := tf.Projects["custom"].Checks["custom"]
	if tc.ToolIdentity == nil || tc.InputBinding == nil || tc.Tool != "custom@1" {
		t.Fatalf("authorization did not bind tool identity/input: %+v", tc)
	}
	// 3) Check executes the authorized custom command successfully.
	res := a.RunCheck(CheckRequest{Mode: "full"})
	if res.Exit != 0 || len(res.Items) != 1 || res.Items[0].Source != "executed" || res.Items[0].State != "clean" {
		t.Fatalf("check after skeleton authorization failed: %+v", res)
	}
}

func TestCheckReaderConsistencyDuringInitTransaction(t *testing.T) {
	needGofmtInternal(t)
	// Case A: initial authorization transaction pauses after registry write;
	// a concurrent check must not observe half authorization.
	root, a, env := newGoFormatTestAppInternal(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	initInteractiveAfterWriteHook = func(rel string) error {
		if strings.HasPrefix(rel, "registry/") {
			close(entered)
			<-release
		}
		return nil
	}
	t.Cleanup(func() { initInteractiveAfterWriteHook = nil })
	var out bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- a.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("init did not pause after registry write")
	}
	res := a.RunCheck(CheckRequest{Mode: "full"})
	if res.Exit != 2 || len(res.Reasons) == 0 || res.Reasons[0] != "state_busy" {
		close(release)
		t.Fatalf("concurrent check during transaction must fail closed with state_busy: %+v", res)
	}
	close(release)
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("init transaction failed after release: %d %s", code, out.String())
		}
	case <-time.After(8 * time.Second):
		t.Fatal("init did not finish")
	}
	initInteractiveAfterWriteHook = nil
	if res := a.RunCheck(CheckRequest{Mode: "full"}); res.Exit != 0 {
		t.Fatalf("check after commit failed: %+v", res)
	}
	_ = root
	// Case B: existing trust with only missing registry repaired; reader must not
	// see new registry before the transaction commits.
	regPath := filepath.Join(env.StateDir, "registry", "proj", "local-runner.json")
	if err := os.Remove(regPath); err != nil {
		t.Fatal(err)
	}
	entered2 := make(chan struct{})
	release2 := make(chan struct{})
	initInteractiveAfterWriteHook = func(rel string) error {
		if strings.HasPrefix(rel, "registry/") {
			close(entered2)
			<-release2
		}
		return nil
	}
	var out2 bytes.Buffer
	done2 := make(chan int, 1)
	go func() { done2 <- a.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out2) }()
	select {
	case <-entered2:
	case <-time.After(5 * time.Second):
		t.Fatal("registry-only init did not pause")
	}
	res2 := a.RunCheck(CheckRequest{Mode: "full"})
	if res2.Exit != 2 || len(res2.Reasons) == 0 || res2.Reasons[0] != "state_busy" {
		close(release2)
		t.Fatalf("reader during registry-only repair must fail closed: %+v", res2)
	}
	close(release2)
	select {
	case code := <-done2:
		if code != 0 {
			t.Fatalf("registry-only repair failed: %d %s", code, out2.String())
		}
	case <-time.After(8 * time.Second):
		t.Fatal("registry-only repair did not finish")
	}
	initInteractiveAfterWriteHook = nil
	if res := a.RunCheck(CheckRequest{Mode: "full"}); res.Exit != 0 {
		t.Fatalf("check after registry-only repair failed: %+v", res)
	}
}

func TestInteractivePreviewMentionsActiveSonarAutoAuthorization(t *testing.T) {
	needGofmtInternal(t)
	root, a, env := newGoFormatTestAppInternal(t)
	var out bytes.Buffer
	if code := a.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out); code != 0 {
		t.Fatalf("seed init failed: %d %s", code, out.String())
	}
	scanner := filepath.Join(t.TempDir(), "scanner")
	writeTestFile(t, scanner, "#!/bin/sh\n", 0o755)
	rec := &core.AutoScanAuthorization{
		Schema: 1, Project: filepath.Base(root), Root: root, Service: "s1", Key: "k1",
		BindingRevision: 1, TrustRevision: 1, Scanner: scanner,
		ScannerDigest: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Enabled:       true, Revision: 1, Mappings: []core.AutoEquivalenceMapping{},
	}
	if err := env.WriteAutoAuthorization(rec); err != nil {
		t.Fatalf("write auto auth: %v", err)
	}
	out.Reset()
	if code := a.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out); code != 0 {
		t.Fatalf("second init failed: %d %s", code, out.String())
	}
	if !strings.Contains(out.String(), "Sonar 自动上传") || !strings.Contains(out.String(), "继续按该既有记录自动上传") {
		t.Fatalf("preview must mention active Sonar auto upload authorization: %s", out.String())
	}
}

type mutateOnRead struct {
	data []byte
	once sync.Once
	fn   func()
}

func (r *mutateOnRead) Read(p []byte) (int, error) {
	r.once.Do(r.fn)
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

func TestInteractiveConfirmModeDriftPlanMismatch(t *testing.T) {
	needGofmtInternal(t)
	root, a, _ := newGoFormatTestAppInternal(t)
	mainGo := filepath.Join(root, "main.go")
	rd := &mutateOnRead{data: []byte("y\n"), fn: func() {
		if runtime.GOOS == "windows" {
			// Windows chmod does not expose POSIX mode drift; alter the static
			// snapshot content instead while keeping the same plan_mismatch contract.
			writeTestFile(t, mainGo, "package main\n\nfunc main() {}\n// drifted during confirm\n", 0o644)
		} else {
			_ = os.Chmod(mainGo, 0o755)
		}
	}}
	var out bytes.Buffer
	code := a.RunInitInteractive(InitRequest{}, rd, &out)
	if code != 2 || !strings.Contains(out.String(), "plan_mismatch") {
		t.Fatalf("mode drift during confirm must return plan_mismatch: %d %s", code, out.String())
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi", "project.json")); !os.IsNotExist(err) {
		t.Fatal("mode drift must not write config")
	}
}
