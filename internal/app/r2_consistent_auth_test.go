package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/adapter"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

type authConsistencyFixture struct {
	rootA, rootB              string
	appA, appB                *App
	envA, envB                *adapter.Env
	state, cache              string
	gate, started, wrapperLog string
}

var gofmtWrapperCache struct {
	once    sync.Once
	data    []byte
	exeName string
	err     error
}

// buildGofmtWrapper compiles one tiny cross-platform test wrapper executable
// that logs invocations, implements the gate/started barrier files, and
// forwards arguments/stdout/exit to the real gofmt binary. It is built with an
// absolute Go path (GOROOT) and the resolved real gofmt path so it does not
// depend on the test-modified PATH and works on Windows where shell scripts
// are not directly executable.
func buildGofmtWrapper() ([]byte, string, error) {
	gofmtWrapperCache.once.Do(func() {
		realGofmt, err := exec.LookPath("gofmt")
		if err != nil {
			gofmtWrapperCache.err = err
			return
		}
		realGofmt, err = filepath.Abs(realGofmt)
		if err != nil {
			gofmtWrapperCache.err = err
			return
		}
		exeSuffix := ""
		if runtime.GOOS == "windows" {
			exeSuffix = ".exe"
		}
		goBin := filepath.Join(runtime.GOROOT(), "bin", "go"+exeSuffix)
		if _, serr := os.Stat(goBin); serr != nil {
			var lerr error
			goBin, lerr = exec.LookPath("go")
			if lerr != nil {
				gofmtWrapperCache.err = lerr
				return
			}
			goBin, err = filepath.Abs(goBin)
			if err != nil {
				gofmtWrapperCache.err = err
				return
			}
		}
		buildDir, err := os.MkdirTemp("", "xmochi-gofmt-wrapper-")
		if err != nil {
			gofmtWrapperCache.err = err
			return
		}
		defer os.RemoveAll(buildDir)
		srcPath := filepath.Join(buildDir, "main.go")
		src := fmt.Sprintf(`package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const realGofmt = %q

func main() {
	exe, err := os.Executable()
	if err != nil {
		os.Exit(127)
	}
	base := filepath.Dir(filepath.Dir(exe))
	logPath := filepath.Join(base, "gofmt-wrapper.log")
	gate := filepath.Join(base, "gate")
	started := filepath.Join(base, "started")
	if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); err == nil {
		fmt.Fprintln(f, strings.Join(os.Args[1:], " "))
		_ = f.Close()
	}
	if _, err := os.Stat(gate); err == nil {
		_ = os.WriteFile(started, []byte("1"), 0600)
		for i := 0; i < 3000; i++ {
			if _, err := os.Stat(gate); os.IsNotExist(err) {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	cmd := exec.Command(realGofmt, os.Args[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			os.Exit(ee.ExitCode())
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(127)
	}
}
`, realGofmt)
		if err := os.WriteFile(srcPath, []byte(src), 0o600); err != nil {
			gofmtWrapperCache.err = err
			return
		}
		outExe := filepath.Join(buildDir, "gofmt"+exeSuffix)
		cmd := exec.Command(goBin, "build", "-o", outExe, srcPath)
		cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
		if out, berr := cmd.CombinedOutput(); berr != nil {
			gofmtWrapperCache.err = fmt.Errorf("build gofmt wrapper: %v: %s", berr, out)
			return
		}
		data, rerr := os.ReadFile(outExe)
		if rerr != nil {
			gofmtWrapperCache.err = rerr
			return
		}
		gofmtWrapperCache.data = data
		gofmtWrapperCache.exeName = "gofmt" + exeSuffix
	})
	return gofmtWrapperCache.data, gofmtWrapperCache.exeName, gofmtWrapperCache.err
}

func newAuthConsistencyFixture(t *testing.T, filesA int) *authConsistencyFixture {
	t.Helper()
	needGofmtInternal(t)
	wrapperData, wrapperExe, werr := buildGofmtWrapper()
	if werr != nil {
		t.Fatalf("build cross-platform gofmt wrapper: %v", werr)
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(base, "state")
	cache := filepath.Join(base, "cache")
	bin := filepath.Join(base, "bin")
	rootA := filepath.Join(base, "rootA")
	rootB := filepath.Join(base, "rootB")
	for _, r := range []string{rootA, rootB} {
		if err := os.MkdirAll(r, 0o755); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(r, "go.mod"), "module example.com/"+filepath.Base(r)+"\n\ngo 1.24\n", 0o644)
		writeTestFile(t, filepath.Join(r, "main.go"), "package main\n\nfunc main() {}\n", 0o644)
	}
	for i := 1; i < filesA; i++ {
		writeTestFile(t, filepath.Join(rootA, fmt.Sprintf("f%03d.go", i)), fmt.Sprintf("package main\n\n// file %03d\n", i), 0o644)
	}
	fix := &authConsistencyFixture{
		rootA: rootA, rootB: rootB, state: state, cache: cache,
		gate:       filepath.Join(base, "gate"),
		started:    filepath.Join(base, "started"),
		wrapperLog: filepath.Join(base, "gofmt-wrapper.log"),
	}
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	wrapperPath := filepath.Join(bin, wrapperExe)
	if err := os.WriteFile(wrapperPath, wrapperData, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(wrapperPath, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	realRootA, err := filepath.EvalSymlinks(rootA)
	if err != nil {
		t.Fatal(err)
	}
	realRootB, err := filepath.EvalSymlinks(rootB)
	if err != nil {
		t.Fatal(err)
	}
	fix.envA = &adapter.Env{Cwd: realRootA, StateDir: state, CacheDir: cache, Clock: time.Now}
	fix.envB = &adapter.Env{Cwd: realRootB, StateDir: state, CacheDir: cache, Clock: time.Now}
	fix.appA = New(fix.envA)
	fix.appB = New(fix.envB)
	t.Cleanup(func() {
		initInteractiveAfterWriteHook = nil
		initInteractiveCommitCrashHook = nil
		for _, dir := range []string{state, cache, rootA, rootB} {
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
	return fix
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func (f *authConsistencyFixture) initProject(t *testing.T, app *App, project string) {
	t.Helper()
	var out bytes.Buffer
	if code := app.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: project}, strings.NewReader("y\n"), &out); code != 0 {
		t.Fatalf("init %s failed: code=%d out=%s", project, code, out.String())
	}
}

func (f *authConsistencyFixture) wrapperCalls(t *testing.T) int {
	t.Helper()
	raw, err := os.ReadFile(f.wrapperLog)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.TrimSpace(line) != "" {
			n++
		}
	}
	return n
}

func (f *authConsistencyFixture) sealedReceipts(t *testing.T, project string) int {
	t.Helper()
	n := 0
	root := filepath.Join(f.state, "sealed", project)
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err == nil && info != nil && !info.IsDir() && info.Name() == "receipt.json" {
			n++
		}
		return nil
	})
	return n
}

func waitPath(t *testing.T, path string, want bool, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		_, err := os.Stat(path)
		if want && err == nil {
			return
		}
		if !want && os.IsNotExist(err) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for path %s want=%v", path, want)
}

func startBlockedCheck(t *testing.T, app *App, fix *authConsistencyFixture) (done chan core.CheckOutput) {
	t.Helper()
	if err := os.WriteFile(fix.gate, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(fix.started)
	done = make(chan core.CheckOutput, 1)
	go func() { done <- app.RunCheck(CheckRequest{Mode: "full"}) }()
	waitPath(t, fix.started, true, 8*time.Second)
	return done
}

func releaseGate(fix *authConsistencyFixture) {
	_ = os.Remove(fix.gate)
}

func hasReason(reasons []string, want string) bool {
	for _, r := range reasons {
		if r == want {
			return true
		}
	}
	return false
}

func firstItemStateBusy(res core.CheckOutput) bool {
	if res.Exit != 2 || res.Status != "incomplete" || !hasReason(res.Reasons, "state_busy") || len(res.Items) == 0 {
		return false
	}
	for _, it := range res.Items {
		if it.State != "incomplete" || it.Reason == nil || *it.Reason != "state_busy" || it.Source != "none" || it.Receipt != nil {
			return false
		}
	}
	return true
}

func TestR2ChunkAndPublishFailClosedDuringInitTransaction(t *testing.T) {
	// A. Registry-only repair transaction pauses after registry rename while a
	// two-chunk gofmt check is running: the next chunk must fail closed.
	t.Run("registry repair next chunk", func(t *testing.T) {
		fix := newAuthConsistencyFixture(t, 65)
		fix.initProject(t, fix.appA, "projA")
		regPath := filepath.Join(fix.state, "registry", "projA", "local-runner.json")
		checkDone := startBlockedCheck(t, fix.appA, fix)
		if err := os.Remove(regPath); err != nil {
			t.Fatal(err)
		}
		if calls := fix.wrapperCalls(t); calls != 1 {
			t.Fatalf("first gofmt chunk should be running once, calls=%d", calls)
		}
		entered := make(chan struct{})
		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseInit := func() { releaseOnce.Do(func() { close(release) }) }
		defer releaseInit()
		initInteractiveAfterWriteHook = func(rel string) error {
			if strings.HasPrefix(rel, "registry/") {
				close(entered)
				<-release
			}
			return nil
		}
		var initOut bytes.Buffer
		initDone := make(chan int, 1)
		go func() {
			initDone <- fix.appA.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: "projA"}, strings.NewReader("y\n"), &initOut)
		}()
		select {
		case <-entered:
		case <-time.After(8 * time.Second):
			t.Fatalf("registry repair transaction did not pause after registry write: %s", initOut.String())
		}
		if _, err := os.Stat(filepath.Join(fix.state, "init-transaction.json")); err != nil {
			t.Fatalf("journal should be active during repair: %v", err)
		}
		releaseGate(fix)
		var res core.CheckOutput
		select {
		case res = <-checkDone:
		case <-time.After(10 * time.Second):
			t.Fatal("check did not finish")
		}
		if !firstItemStateBusy(res) {
			t.Fatalf("next chunk must fail closed state_busy: %+v", res)
		}
		if calls := fix.wrapperCalls(t); calls != 1 {
			t.Fatalf("second chunk must not launch while init transaction active: calls=%d", calls)
		}
		if got := fix.sealedReceipts(t, "projA"); got != 0 {
			t.Fatalf("no receipt may be sealed on state_busy: %d", got)
		}
		releaseInit()
		select {
		case code := <-initDone:
			if code != 0 {
				t.Fatalf("registry repair should complete: code=%d out=%s", code, initOut.String())
			}
		case <-time.After(10 * time.Second):
			t.Fatal("registry repair did not finish")
		}
		initInteractiveAfterWriteHook = nil
		if _, err := os.Stat(filepath.Join(fix.state, "init-transaction.json")); !os.IsNotExist(err) {
			t.Fatalf("journal should be removed after commit: %v", err)
		}
		if _, err := os.Stat(regPath); err != nil {
			t.Fatalf("repaired registry missing: %v", err)
		}
		after := fix.appA.RunCheck(CheckRequest{Mode: "full"})
		if after.Exit != 0 || after.Status != "pass" || len(after.Items) != 1 || after.Items[0].Source != "executed" ||
			after.Items[0].State != "clean" || len(after.Items[0].Covered) != 65 {
			t.Fatalf("new check after committed repair should succeed: %+v", after)
		}
		if calls := fix.wrapperCalls(t); calls != 3 {
			t.Fatalf("new check should run both chunks again (total 3), calls=%d", calls)
		}
		if got := fix.sealedReceipts(t, "projA"); got != 1 {
			t.Fatalf("new check should seal one receipt, got %d", got)
		}
	})

	// B. A check with two entries: first tool completes while a trust/registry
	// update transaction is active. Publication must fail closed and the next
	// entry must not launch.
	t.Run("allowed publish and next launch", func(t *testing.T) {
		fix := newAuthConsistencyFixture(t, 1)
		cfg := map[string]any{
			"schema": 1, "project": "projA", "target": nil,
			"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
			"checks": []any{
				map[string]any{
					"id": "extra-gofmt", "module": "root", "analysis": "Go", "rule": "gofmt", "version": "1",
					"required": true, "scope": []any{"."}, "argv": []any{"gofmt", "-l"}, "inputs": []any{},
					"report": "gofmt-v1", "tests": false, "findingExits": []any{}, "severity": "error", "timeoutSeconds": 30,
				},
				map[string]any{
					"id": "root-gofmt", "module": "root", "analysis": "Go", "rule": "gofmt", "version": "1",
					"required": true, "scope": []any{"."}, "argv": []any{"gofmt", "-l"}, "inputs": []any{},
					"report": "gofmt-v1", "tests": false, "findingExits": []any{}, "severity": "error", "timeoutSeconds": 30,
				},
			},
		}
		cb, _ := json.MarshalIndent(cfg, "", "  ")
		writeTestFile(t, filepath.Join(fix.rootA, ".xmochi", "project.json"), string(cb)+"\n", 0o644)
		fix.initProject(t, fix.appA, "projA")
		checkDone := startBlockedCheck(t, fix.appA, fix)
		entered := make(chan struct{})
		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseInit := func() { releaseOnce.Do(func() { close(release) }) }
		defer releaseInit()
		initInteractiveAfterWriteHook = func(rel string) error {
			if strings.HasPrefix(rel, "registry/") {
				close(entered)
				<-release
			}
			return nil
		}
		var initOut bytes.Buffer
		initDone := make(chan int, 1)
		go func() {
			initDone <- fix.appB.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: "projB"}, strings.NewReader("y\n"), &initOut)
		}()
		select {
		case <-entered:
		case <-time.After(8 * time.Second):
			t.Fatalf("project B transaction did not pause after registry write: %s", initOut.String())
		}
		releaseGate(fix)
		var res core.CheckOutput
		select {
		case res = <-checkDone:
		case <-time.After(10 * time.Second):
			t.Fatal("check did not finish")
		}
		if !firstItemStateBusy(res) || len(res.Items) != 2 {
			t.Fatalf("publish/next launch during transaction must fail closed state_busy: %+v", res)
		}
		if calls := fix.wrapperCalls(t); calls != 1 {
			t.Fatalf("first tool ran once, second check must not launch: calls=%d", calls)
		}
		if got := fix.sealedReceipts(t, "projA"); got != 0 {
			t.Fatalf("state_busy must not seal receipts: %d", got)
		}
		releaseInit()
		select {
		case code := <-initDone:
			if code != 0 {
				t.Fatalf("project B init should complete: code=%d out=%s", code, initOut.String())
			}
		case <-time.After(10 * time.Second):
			t.Fatal("project B init did not finish")
		}
		initInteractiveAfterWriteHook = nil
		trustRaw := mustReadFileApp(t, filepath.Join(fix.state, "trust.json"))
		tf, xe := adapter.ParseTrust(trustRaw)
		if xe != nil || len(tf.Projects) != 2 {
			t.Fatalf("committed trust should contain both projects: xe=%v projects=%d", xe, len(tf.Projects))
		}
		after := fix.appA.RunCheck(CheckRequest{Mode: "full"})
		if after.Exit != 0 || after.Status != "pass" || len(after.Items) != 2 {
			t.Fatalf("new check after transaction should succeed: %+v", after)
		}
		for _, it := range after.Items {
			if it.Source != "executed" || it.State != "clean" {
				t.Fatalf("new check item should execute clean: %+v", it)
			}
		}
		if calls := fix.wrapperCalls(t); calls != 3 {
			t.Fatalf("new check should execute both entries (total 3), calls=%d", calls)
		}
		if got := fix.sealedReceipts(t, "projA"); got != 2 {
			t.Fatalf("new check should seal two receipts, got %d", got)
		}
	})
}

func TestR2ActiveJournalAndRollbackFailClosed(t *testing.T) {
	// C. Registry+trust commit rolls back while a two-chunk check is running:
	// the next chunk sees active journal/lock and fails closed; after rollback
	// the original committed view works again.
	t.Run("rollback", func(t *testing.T) {
		fix := newAuthConsistencyFixture(t, 65)
		fix.initProject(t, fix.appA, "projA")
		checkDone := startBlockedCheck(t, fix.appA, fix)
		entered := make(chan struct{})
		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseInit := func() { releaseOnce.Do(func() { close(release) }) }
		defer releaseInit()
		initInteractiveAfterWriteHook = func(rel string) error {
			if strings.HasPrefix(rel, "registry/") {
				close(entered)
				<-release
				return fmt.Errorf("simulated post-registry failure")
			}
			return nil
		}
		var initOut bytes.Buffer
		initDone := make(chan int, 1)
		go func() {
			initDone <- fix.appB.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: "projB"}, strings.NewReader("y\n"), &initOut)
		}()
		select {
		case <-entered:
		case <-time.After(8 * time.Second):
			t.Fatalf("project B transaction did not pause: %s", initOut.String())
		}
		releaseGate(fix)
		var res core.CheckOutput
		select {
		case res = <-checkDone:
		case <-time.After(10 * time.Second):
			t.Fatal("check did not finish")
		}
		if !firstItemStateBusy(res) {
			t.Fatalf("rollback-active check must fail closed: %+v", res)
		}
		if calls := fix.wrapperCalls(t); calls != 1 {
			t.Fatalf("second chunk must not launch during rollback: calls=%d", calls)
		}
		if got := fix.sealedReceipts(t, "projA"); got != 0 {
			t.Fatalf("no receipt during rollback: %d", got)
		}
		releaseInit()
		select {
		case code := <-initDone:
			if code != 2 {
				t.Fatalf("failing init should exit 2 after rollback: code=%d out=%s", code, initOut.String())
			}
		case <-time.After(10 * time.Second):
			t.Fatal("failing init did not finish")
		}
		initInteractiveAfterWriteHook = nil
		if _, err := os.Stat(filepath.Join(fix.state, "init-transaction.json")); !os.IsNotExist(err) {
			t.Fatalf("journal should be removed after rollback: %v", err)
		}
		if _, err := os.Stat(filepath.Join(fix.rootB, ".xmochi", "project.json")); !os.IsNotExist(err) {
			t.Fatalf("rollback must remove project B config: %v", err)
		}
		if _, err := os.Stat(filepath.Join(fix.state, "registry", "projB", "local-runner.json")); !os.IsNotExist(err) {
			t.Fatalf("rollback must remove project B registry: %v", err)
		}
		tf, xe := adapter.ParseTrust(mustReadFileApp(t, filepath.Join(fix.state, "trust.json")))
		if xe != nil || len(tf.Projects) != 1 {
			t.Fatalf("rollback must preserve only project A trust: xe=%v projects=%d", xe, len(tf.Projects))
		}
		after := fix.appA.RunCheck(CheckRequest{Mode: "full"})
		if after.Exit != 0 || after.Status != "pass" || len(after.Items) != 1 || after.Items[0].Source != "executed" ||
			len(after.Items[0].Covered) != 65 {
			t.Fatalf("check after rollback should succeed: %+v", after)
		}
		if got := fix.sealedReceipts(t, "projA"); got != 1 {
			t.Fatalf("check after rollback should seal one receipt, got %d", got)
		}
	})

	// D. Abrupt stop leaves an active journal without a lock; the next chunk
	// must fail closed without recovering mid-check, and the following check
	// recovers the journal before using old committed state.
	t.Run("crash journal", func(t *testing.T) {
		fix := newAuthConsistencyFixture(t, 65)
		fix.initProject(t, fix.appA, "projA")
		checkDone := startBlockedCheck(t, fix.appA, fix)
		initInteractiveCommitCrashHook = func(rel string) bool {
			return strings.HasPrefix(rel, "registry/")
		}
		var initOut bytes.Buffer
		crashDone := make(chan struct{}, 1)
		go func() {
			defer func() {
				_ = recover()
				crashDone <- struct{}{}
			}()
			_ = fix.appB.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: "projB"}, strings.NewReader("y\n"), &initOut)
		}()
		waitPath(t, filepath.Join(fix.state, "init-transaction.json"), true, 8*time.Second)
		select {
		case <-crashDone:
		case <-time.After(8 * time.Second):
			t.Fatal("crashing init did not stop")
		}
		initInteractiveCommitCrashHook = nil
		// Partial writes and journal remain; trust still has only A.
		if _, err := os.Stat(filepath.Join(fix.state, "registry", "projB", "local-runner.json")); err != nil {
			t.Fatalf("simulated crash should leave partial registry: %v", err)
		}
		tf, xe := adapter.ParseTrust(mustReadFileApp(t, filepath.Join(fix.state, "trust.json")))
		if xe != nil || len(tf.Projects) != 1 {
			t.Fatalf("crash before trust write leaves old trust: xe=%v projects=%d", xe, len(tf.Projects))
		}
		releaseGate(fix)
		var res core.CheckOutput
		select {
		case res = <-checkDone:
		case <-time.After(10 * time.Second):
			t.Fatal("check did not finish")
		}
		if !firstItemStateBusy(res) {
			t.Fatalf("check must fail closed on pending journal: %+v", res)
		}
		if calls := fix.wrapperCalls(t); calls != 1 {
			t.Fatalf("second chunk must not launch with pending journal: calls=%d", calls)
		}
		if got := fix.sealedReceipts(t, "projA"); got != 0 {
			t.Fatalf("no receipt may be sealed with pending journal: %d", got)
		}
		if _, err := os.Stat(filepath.Join(fix.state, "init-transaction.json")); err != nil {
			t.Fatalf("mid-check helper must leave journal for recovery: %v", err)
		}
		after := fix.appA.RunCheck(CheckRequest{Mode: "full"})
		if after.Exit != 0 || after.Status != "pass" || len(after.Items) != 1 || after.Items[0].Source != "executed" ||
			len(after.Items[0].Covered) != 65 {
			t.Fatalf("new check should recover journal and run old committed state: %+v", after)
		}
		if calls := fix.wrapperCalls(t); calls != 3 {
			t.Fatalf("new check should execute both chunks (total 3), calls=%d", calls)
		}
		if got := fix.sealedReceipts(t, "projA"); got != 1 {
			t.Fatalf("new check after recovery should seal one receipt, got %d", got)
		}
		if _, err := os.Stat(filepath.Join(fix.state, "init-transaction.json")); !os.IsNotExist(err) {
			t.Fatalf("recovery should remove journal: %v", err)
		}
		if _, err := os.Stat(filepath.Join(fix.rootB, ".xmochi", "project.json")); !os.IsNotExist(err) {
			t.Fatalf("recovery should roll back project B config: %v", err)
		}
	})
}
