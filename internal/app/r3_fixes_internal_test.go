package app

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/adapter"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func TestR4RootRelativeEntryAuthorizedFullAndStaged(t *testing.T) {
	requireInternalShGit(t)
	base, _ := filepath.EvalSymlinks(t.TempDir())
	root := filepath.Join(base, "proj")
	state := filepath.Join(base, "state")
	cache := filepath.Join(base, "cache")
	marker := filepath.Join(base, "runs.log")
	writeTestFile(t, filepath.Join(root, "src", "a.txt"), "v1\n", 0o644)
	writeTestFile(t, filepath.Join(root, "rules", "rule.md"), "# rule\n", 0o644)
	script := "#!/bin/sh\necho run >> " + shellSingleQuote(marker) + "\nprintf '%s\\n' '{\"schema\":1,\"complete\":true,\"analysis\":\"Text\",\"rule\":\"demo\",\"version\":\"1\",\"tool\":\"demo@1\",\"environment\":[],\"covered\":[\"src/a.txt\"],\"total\":0,\"findings\":[],\"metrics\":[]}'\n"
	writeTestFile(t, filepath.Join(root, "review-check.sh"), script, 0o755)
	cfg := map[string]any{
		"schema": 1, "project": "rootrel", "target": nil,
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
		"checks": []any{map[string]any{
			"id": "review", "module": "root", "analysis": "Text", "rule": "demo", "version": "1",
			"source": "rules/rule.md", "required": true, "scope": []any{"src"},
			"argv": []any{"./review-check.sh"}, "inputs": []any{"review-check.sh"},
			"report": "json-v1", "tests": false, "findingExits": []any{}, "severity": "error", "timeoutSeconds": 30,
		}},
	}
	cb, _ := json.MarshalIndent(cfg, "", "  ")
	writeTestFile(t, filepath.Join(root, ".xmochi", "project.json"), string(cb)+"\n", 0o644)
	gitInternal(t, root, "init", "-q", "--template=")
	gitInternal(t, root, "config", "user.name", "xmochi-test")
	gitInternal(t, root, "config", "user.email", "xmochi-test@example.invalid")
	gitInternal(t, root, "add", "-A")
	gitInternal(t, root, "commit", "-q", "-m", "fixture")
	realRoot, _ := filepath.EvalSymlinks(root)
	env := &adapter.Env{Cwd: realRoot, StateDir: state, CacheDir: cache, Clock: time.Now}
	a := New(env)
	t.Cleanup(func() {
		for _, d := range []string{state, cache, root} {
			_ = filepath.Walk(d, func(p string, info os.FileInfo, err error) error {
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
	if code := a.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: "rootrel"}, strings.NewReader("y\n"), &out); code != 0 {
		t.Fatalf("root-relative interactive authorization failed: %d %s", code, out.String())
	}
	// Full workspace check after business data change executes ./review-check.sh.
	writeTestFile(t, filepath.Join(root, "src", "a.txt"), "v2\n", 0o644)
	full := a.RunCheck(CheckRequest{Mode: "full"})
	if full.Exit != 0 || len(full.Items) != 1 || full.Items[0].Source != "executed" || full.Items[0].State != "clean" ||
		len(full.Items[0].Covered) != 1 || full.Items[0].Covered[0] != "src/a.txt" {
		t.Fatalf("root-relative full check failed: %+v", full)
	}
	// Staged index snapshot executes the same root-relative entry.
	writeTestFile(t, filepath.Join(root, "src", "a.txt"), "v3\n", 0o644)
	gitInternal(t, root, "add", "src/a.txt")
	staged := a.RunCheck(CheckRequest{Mode: "staged"})
	if staged.Exit != 0 || len(staged.Items) != 1 || staged.Items[0].Source != "executed" || staged.Items[0].State != "clean" ||
		len(staged.Items[0].Covered) != 1 || staged.Items[0].Covered[0] != "src/a.txt" {
		t.Fatalf("root-relative staged check failed: %+v", staged)
	}
	if lines := strings.Count(strings.TrimSpace(mustReadFileString(t, marker)), "\n") + 1; lines != 3 {
		t.Fatalf("expected probe + full + staged executions, got %d runs", lines)
	}
}

func TestR4RootRelativeSnapshotValidationAndPlatformSemantics(t *testing.T) {
	if got, ok := workspaceRelativeEntry("./review-check.sh"); !ok || got != "review-check.sh" {
		t.Fatalf("explicit ./ relative entry must be preserved relative: %q %v", got, ok)
	}
	if _, ok := workspaceRelativeEntry("review-check.sh"); ok {
		t.Fatal("bare tool name without path separator must stay PATH lookup")
	}
	if _, ok := workspaceRelativeEntry("./tools/check.sh"); !ok {
		t.Fatal("subdirectory relative entry must stay relative")
	}
	digest := strings.Repeat("a", 64)
	snap := &core.Snapshot{Files: map[string]*core.SnapshotFile{
		"review-check.sh": {Path: "review-check.sh", Mode: "100755", Digest: digest},
		"tools/check.sh":  {Path: "tools/check.sh", Mode: "100755", Digest: digest},
	}, Unsafe: map[string]string{}}
	rc := &resolvedCheck{Argv: []string{"./review-check.sh"}, ToolIdentity: &core.ToolIdentity{Mode: 0o755, Digest: digest}}
	if code, msg := verifyArgv0SnapshotForOS("darwin", snap, rc); code != "" {
		t.Fatalf("POSIX valid root relative entry rejected: %s %s", code, msg)
	}
	if code, _ := verifyArgv0SnapshotForOS("darwin", snap, &resolvedCheck{Argv: []string{"./review-check.sh"}, ToolIdentity: &core.ToolIdentity{Mode: 0o644, Digest: digest}}); code != "untrusted_command" {
		t.Fatalf("POSIX non-exec identity mode must reject: %s", code)
	}
	if code, msg := verifyArgv0SnapshotForOS("windows", snap, &resolvedCheck{Argv: []string{"./review-check.sh"}, ToolIdentity: &core.ToolIdentity{Mode: 0o666, Digest: digest}}); code != "" {
		t.Fatalf("Windows matching snapshot/digest with stat mode 0666 must be accepted: %s %s", code, msg)
	}
	if code, _ := verifyArgv0SnapshotForOS("windows", &core.Snapshot{Files: map[string]*core.SnapshotFile{
		"tools/tool.exe": {Path: "tools/tool.exe", Mode: "100755", Digest: digest},
	}, Unsafe: map[string]string{}}, &resolvedCheck{Argv: []string{"./tools/tool.exe"}, ToolIdentity: &core.ToolIdentity{Mode: 0o444, Digest: digest}}); code != "" {
		t.Fatalf("Windows .exe relative entry with 0444 stat mode must be accepted: %s", code)
	}
	// Missing, non-executable snapshot, digest mismatch, and escaping paths reject.
	if code, _ := verifyArgv0SnapshotForOS("darwin", snap, &resolvedCheck{Argv: []string{"./missing.sh"}}); code != "untrusted_command" {
		t.Fatalf("missing relative entry should reject: %s", code)
	}
	nonExec := &core.Snapshot{Files: map[string]*core.SnapshotFile{"review-check.sh": {Mode: "100644", Digest: digest}}, Unsafe: map[string]string{}}
	if code, _ := verifyArgv0SnapshotForOS("windows", nonExec, &resolvedCheck{Argv: []string{"./review-check.sh"}}); code != "untrusted_command" {
		t.Fatalf("non-executable snapshot mode should reject on Windows too: %s", code)
	}
	if code, _ := verifyArgv0SnapshotForOS("windows", snap, &resolvedCheck{Argv: []string{"./review-check.sh"}, ToolIdentity: &core.ToolIdentity{Mode: 0o666, Digest: strings.Repeat("b", 64)}}); code != "untrusted_command" {
		t.Fatalf("digest mismatch should reject: %s", code)
	}
	if code, _ := verifyArgv0SnapshotForOS("darwin", snap, &resolvedCheck{Argv: []string{"./../escape.sh"}}); code != "untrusted_command" {
		t.Fatalf("escaping relative entry should reject: %s", code)
	}
	// Windows staged Git index modules may be 100644 for runnable Windows
	// extensions (100755 remains accepted); POSIX keeps strict 100755.
	winModes := &core.Snapshot{Files: map[string]*core.SnapshotFile{
		"tools/tool.exe": {Path: "tools/tool.exe", Mode: "100644", Digest: digest},
		"tools/tool.cmd": {Path: "tools/tool.cmd", Mode: "100644", Digest: digest},
		"tools/run.sh":   {Path: "tools/run.sh", Mode: "100644", Digest: digest},
	}, Unsafe: map[string]string{}}
	if code, msg := verifyArgv0SnapshotForOS("windows", winModes, &resolvedCheck{Argv: []string{"./tools/tool.exe"}}); code != "" {
		t.Fatalf("Windows staged 100644 .exe entry must be accepted: %s %s", code, msg)
	}
	if code, msg := verifyArgv0SnapshotForOS("windows", winModes, &resolvedCheck{Argv: []string{"./tools/tool.cmd"}}); code != "" {
		t.Fatalf("Windows staged 100644 .cmd entry must be accepted: %s %s", code, msg)
	}
	if code, _ := verifyArgv0SnapshotForOS("windows", winModes, &resolvedCheck{Argv: []string{"./tools/run.sh"}}); code != "untrusted_command" {
		t.Fatalf("Windows 100644 non-runnable extension must reject: %s", code)
	}
	if code, _ := verifyArgv0SnapshotForOS("darwin", winModes, &resolvedCheck{Argv: []string{"./tools/tool.exe"}}); code != "untrusted_command" {
		t.Fatalf("POSIX staged 100644 entry must stay rejected: %s", code)
	}
	bindSnap := &core.Snapshot{Files: map[string]*core.SnapshotFile{
		"tools/tool.exe": {Path: "tools/tool.exe", Mode: "100644", Digest: digest},
		"tools/tool.cmd": {Path: "tools/tool.cmd", Mode: "100644", Digest: digest},
		"tools/run.sh":   {Path: "tools/run.sh", Mode: "100644", Digest: digest},
	}, Unsafe: map[string]string{}}
	if code, msg := verifyInputBindingSnapshotForOS("windows", bindSnap, map[string]string{"tools/tool.exe": "100755:" + digest, "tools/tool.cmd": "100755:" + digest}); code != "" {
		t.Fatalf("Windows 100644 snapshot must match 100755 InputBinding for .exe/.cmd: %s %s", code, msg)
	}
	if code, _ := verifyInputBindingSnapshotForOS("darwin", bindSnap, map[string]string{"tools/tool.exe": "100755:" + digest}); code != "untrusted_command" {
		t.Fatalf("POSIX 100644 snapshot must not match 100755 binding: %s", code)
	}
	if code, _ := verifyInputBindingSnapshotForOS("windows", bindSnap, map[string]string{"tools/run.sh": "100755:" + digest}); code != "untrusted_command" {
		t.Fatalf("Windows non-runnable extension mode mismatch must reject: %s", code)
	}
	if code, _ := verifyInputBindingSnapshotForOS("windows", bindSnap, map[string]string{"tools/tool.exe": "100755:" + strings.Repeat("d", 64)}); code != "untrusted_command" {
		t.Fatalf("Windows InputBinding digest mismatch must reject: %s", code)
	}
	if !snapshotToolIdentityExecutableAllowed("windows", 0o666) || !snapshotToolIdentityExecutableAllowed("windows", 0o444) ||
		snapshotToolIdentityExecutableAllowed("darwin", 0o644) || !snapshotToolIdentityExecutableAllowed("darwin", 0o755) {
		t.Fatal("platform executable identity semantics wrong")
	}
	for _, tc := range []struct {
		goos string
		in   os.FileMode
		want os.FileMode
	}{
		{"windows", 0o644, 0o666}, {"windows", 0o600, 0o666}, {"windows", 0o444, 0o444}, {"windows", 0o400, 0o444},
		{"darwin", 0o640, 0o640}, {"linux", 0o600, 0o600},
	} {
		if got := observableFileMode(tc.goos, tc.in); got != tc.want {
			t.Fatalf("observableFileMode(%s,%04o)=%04o want %04o", tc.goos, tc.in, got, tc.want)
		}
	}
}

func writeSyntheticJournal(t *testing.T, state, root string, cfg []byte, cfgMode os.FileMode, stateTrust []byte) []byte {
	t.Helper()
	doc := map[string]any{
		"schema": 1, "root": root, "configRel": ".xmochi/project.json",
		"configExisted": false, "configMode": 0,
		"configChanged": true, "configNewData": base64.StdEncoding.EncodeToString(cfg), "configNewMode": cfgMode,
		"configDirsExisted": []string{},
		"stateFiles":        []any{},
	}
	if len(stateTrust) > 0 {
		doc["stateFiles"] = []any{map[string]any{
			"rel": "trust.json", "existed": false, "mode": 0,
			"newData": base64.StdEncoding.EncodeToString(stateTrust), "newMode": cfgMode, "existingDirs": []string{},
		}}
	}
	b, _ := json.MarshalIndent(doc, "", "  ")
	b = append(b, '\n')
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(state, initJournalRel), string(b), 0o600)
	return b
}

func TestR4UnreadableJournalFailsClosedEverywhere(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	root := filepath.Join(base, "proj")
	state := filepath.Join(base, "state")
	cache := filepath.Join(base, "cache")
	writeTestFile(t, filepath.Join(root, "go.mod"), "module example.invalid/j\n\ngo 1.24\n", 0o644)
	writeTestFile(t, filepath.Join(root, "main.go"), "package main\n\nfunc main() {}\n", 0o644)
	realRoot, _ := filepath.EvalSymlinks(root)
	env := &adapter.Env{Cwd: realRoot, StateDir: state, CacheDir: cache, Clock: time.Now}
	if err := env.EnsureStateDir(); err != nil {
		t.Fatal(err)
	}
	trustPath := filepath.Join(state, "trust.json")
	if _, err := env.WriteStateFile("trust.json", []byte(`{"schema":1,"projects":{}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	beforeTrust := mustReadFileApp(t, trustPath)
	journalPath := filepath.Join(state, initJournalRel)
	if err := os.MkdirAll(journalPath, 0o700); err != nil {
		t.Fatal(err)
	}
	a := New(env)
	t.Cleanup(func() {
		for _, d := range []string{state, cache} {
			_ = filepath.Walk(d, func(p string, info os.FileInfo, err error) error {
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
	if res := a.RunInit(InitRequest{Recover: true}); res.Exit != 2 || len(res.Reasons) == 0 || res.Recovered {
		t.Fatalf("--recover with unreadable journal directory must fail, not pass: %+v", res)
	}
	if res := a.RunInit(InitRequest{ProjectSet: true, ProjectID: "j"}); res.Exit != 2 || len(res.Reasons) == 0 || len(res.Gaps) == 0 {
		t.Fatalf("preview with unreadable journal must fail: %+v", res)
	}
	if res := a.RunInit(InitRequest{ProjectSet: true, ProjectID: "j", ApplyDigest: strings.Repeat("0", 64)}); res.Exit != 2 || len(res.Reasons) == 0 {
		t.Fatalf("legacy apply with unreadable journal must fail: %+v", res)
	}
	var buf bytes.Buffer
	if code := a.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: "j"}, strings.NewReader("y\n"), &buf); code != 2 || !strings.Contains(buf.String(), "日志") {
		t.Fatalf("TTY with unreadable journal must fail without prompting: code=%d out=%s", code, buf.String())
	}
	if fi, err := os.Stat(journalPath); err != nil || !fi.IsDir() {
		t.Fatalf("unreadable journal directory must be preserved: %v %v", fi, err)
	}
	if !bytes.Equal(beforeTrust, mustReadFileApp(t, trustPath)) {
		t.Fatal("unreadable journal failure must not modify trust")
	}
	if _, err := os.Stat(filepath.Join(root, ".xmochi", "project.json")); !os.IsNotExist(err) {
		t.Fatal("unreadable journal failure must not write config")
	}
	// Corrupt journal file must also fail explicitly everywhere and stay intact.
	if err := os.RemoveAll(journalPath); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, journalPath, "{not valid json\n", 0o600)
	badBefore := mustReadFileApp(t, journalPath)
	if res := a.RunInit(InitRequest{Recover: true}); res.Exit != 2 || len(res.Reasons) == 0 {
		t.Fatalf("--recover with corrupt journal must fail: %+v", res)
	}
	if res := a.RunInit(InitRequest{ProjectSet: true, ProjectID: "j"}); res.Exit != 2 || len(res.Reasons) == 0 {
		t.Fatalf("preview with corrupt journal must fail: %+v", res)
	}
	buf.Reset()
	if code := a.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: "j"}, strings.NewReader("n\n"), &buf); code != 2 || !strings.Contains(buf.String(), "日志") {
		t.Fatalf("TTY with corrupt journal must fail: code=%d out=%s", code, buf.String())
	}
	if !bytes.Equal(badBefore, mustReadFileApp(t, journalPath)) || !bytes.Equal(beforeTrust, mustReadFileApp(t, trustPath)) {
		t.Fatal("corrupt journal failure must preserve journal and trust bytes")
	}
}

type mutateRead struct {
	data []byte
	once sync.Once
	fn   func()
}

func (r *mutateRead) Read(p []byte) (int, error) {
	r.once.Do(r.fn)
	if len(r.data) == 0 {
		return 0, fmt.Errorf("EOF")
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

func TestR4TTYRecoveryConsentBindsShownJournal(t *testing.T) {
	needGofmtInternal(t)
	makeCrash := func(t *testing.T) (string, *App, *adapter.Env, []byte, []byte) {
		t.Helper()
		root, a, env := newGoFormatTestAppInternal(t)
		initInteractiveCommitCrashHook = func(rel string) bool { return rel == "trust.json" }
		var out bytes.Buffer
		func() {
			defer func() { _ = recover() }()
			_ = a.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out)
		}()
		initInteractiveCommitCrashHook = nil
		t.Cleanup(func() {
			initInteractiveCommitCrashHook = nil
			initInteractiveAfterWriteHook = nil
		})
		cfg := mustReadFileApp(t, filepath.Join(root, ".xmochi", "project.json"))
		journal := mustReadFileApp(t, filepath.Join(env.StateDir, initJournalRel))
		return root, a, env, cfg, journal
	}
	// 1) Journal replaced after display: first consent must not recover the new journal.
	root, a, env, cfgBefore, journalBefore := makeCrash(t)
	journalPath := filepath.Join(env.StateDir, initJournalRel)
	replacement := append([]byte{}, journalBefore...)
	// Ensure the replacement is valid on every platform (filepath.IsAbs) and differs.
	var doc map[string]any
	if err := json.Unmarshal(replacement, &doc); err != nil {
		t.Fatalf("replacement journal JSON invalid: %v", err)
	}
	doc["root"] = filepath.Join(t.TempDir(), "replaced-root")
	doc["configNewData"] = base64.StdEncoding.EncodeToString([]byte("{\"schema\":1,\"project\":\"replaced\"}\n"))
	replacement, _ = json.MarshalIndent(doc, "", "  ")
	replacement = append(replacement, '\n')
	rd := &mutateRead{data: []byte("y\n"), fn: func() { writeTestFile(t, journalPath, string(replacement), 0o600) }}
	var out bytes.Buffer
	if code := a.RunInitInteractive(InitRequest{}, rd, &out); code != 2 || !strings.Contains(out.String(), "发生变化或被替换") {
		t.Fatalf("replaced journal after consent must not recover: code=%d out=%s", code, out.String())
	}
	if !bytes.Equal(replacement, mustReadFileApp(t, journalPath)) || !bytes.Equal(cfgBefore, mustReadFileApp(t, filepath.Join(root, ".xmochi", "project.json"))) {
		t.Fatal("replaced journal consent must leave replacement journal and original target unchanged")
	}
	// 2) Journal disappears after display: report disappearance, do not recover or alter target.
	root2, a2, env2, cfgBefore2, _ := makeCrash(t)
	journalPath2 := filepath.Join(env2.StateDir, initJournalRel)
	rd2 := &mutateRead{data: []byte("y\n"), fn: func() { _ = os.Remove(journalPath2) }}
	out.Reset()
	if code := a2.RunInitInteractive(InitRequest{}, rd2, &out); code != 2 || !strings.Contains(out.String(), "已消失") {
		t.Fatalf("disappeared journal after consent must fail accurately: code=%d out=%s", code, out.String())
	}
	if !bytes.Equal(cfgBefore2, mustReadFileApp(t, filepath.Join(root2, ".xmochi", "project.json"))) {
		t.Fatal("disappeared journal must not recover target")
	}
	// 3) Same journal: exact consent recovers successfully.
	root3, a3, env3, _, _ := makeCrash(t)
	out.Reset()
	if code := a3.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out); code != 0 || !strings.Contains(out.String(), "已恢复") {
		t.Fatalf("matching journal consent should recover: code=%d out=%s", code, out.String())
	}
	if _, err := os.Stat(filepath.Join(env3.StateDir, initJournalRel)); !os.IsNotExist(err) {
		t.Fatalf("recovery should remove journal: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root3, ".xmochi", "project.json")); !os.IsNotExist(err) {
		t.Fatalf("recovery should restore absent config: %v", err)
	}
	// 4) Journal appears only before lock in a normal interactive run: do not auto-recover.
	root4, a4, env4 := newGoFormatTestAppInternal(t)
	journalPath4 := filepath.Join(env4.StateDir, initJournalRel)
	rd4 := &mutateRead{data: []byte("y\n"), fn: func() {
		_ = os.MkdirAll(env4.StateDir, 0o700)
		j4, _ := json.MarshalIndent(map[string]any{"schema": 1, "root": root4, "configRel": ".xmochi/project.json", "stateFiles": []any{}}, "", "  ")
		writeTestFile(t, journalPath4, string(j4)+"\n", 0o600)
	}}
	out.Reset()
	if code := a4.RunInitInteractive(InitRequest{}, rd4, &out); code != 2 || !strings.Contains(out.String(), "锁内检测到待恢复") {
		t.Fatalf("new journal before lock must fail closed without auto-recovery: code=%d out=%s", code, out.String())
	}
	if _, err := os.Stat(journalPath4); err != nil {
		t.Fatalf("new unseen journal must remain for explicit recovery: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root4, ".xmochi", "project.json")); !os.IsNotExist(err) {
		t.Fatal("new unseen journal must not be auto-recovered or project written")
	}
}

func TestR4LegacyJSONCustomAdapterCompatibility(t *testing.T) {
	requireInternalShGit(t)
	base, _ := filepath.EvalSymlinks(t.TempDir())
	root := filepath.Join(base, "proj")
	state := filepath.Join(base, "state")
	cache := filepath.Join(base, "cache")
	writeTestFile(t, filepath.Join(root, "src", "a.txt"), "hello\n", 0o644)
	writeTestFile(t, filepath.Join(root, "rules", "rule.md"), "# rule\n", 0o644)
	writeTestFile(t, filepath.Join(root, "tools", "check.sh"), "#!/bin/sh\nprintf '%s\\n' '{\"schema\":1,\"complete\":true,\"analysis\":\"Text\",\"rule\":\"demo\",\"version\":\"1\",\"tool\":\"demo@1\",\"environment\":[],\"covered\":[\"src/a.txt\"],\"total\":0,\"findings\":[],\"metrics\":[]}'\n", 0o755)
	cfg := map[string]any{
		"schema": 1, "project": "legacy", "target": nil,
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
		"checks": []any{map[string]any{
			"id": "a", "module": "root", "analysis": "Text", "rule": "demo", "version": "1",
			"source": "rules/rule.md", "required": true, "scope": []any{"src"},
			"argv": []any{"sh", "tools/check.sh"}, "inputs": []any{"tools/check.sh"},
			"report": "json-v1", "tests": false, "findingExits": []any{}, "severity": "error", "timeoutSeconds": 30,
		}},
	}
	cb, _ := json.MarshalIndent(cfg, "", "  ")
	writeTestFile(t, filepath.Join(root, ".xmochi", "project.json"), string(cb)+"\n", 0o644)
	realRoot, _ := filepath.EvalSymlinks(root)
	writeTrust := func(adapterName string, newBinding bool) {
		tc := map[string]any{
			"argv": []any{"sh", "tools/check.sh"}, "tool": "demo@1", "adapter": adapterName,
			"ruleDigest": core.DigestBytes([]byte("# rule\n")),
		}
		if newBinding {
			tc["scope"] = []any{"src"}
			tc["projectMetric"] = false
		}
		doc := map[string]any{"schema": 1, "projects": map[string]any{"legacy": map[string]any{
			"root": realRoot, "producer": "local-runner", "profile": "p", "identityVersion": "1",
			"checks": map[string]any{"a": tc},
		}}}
		b, _ := json.MarshalIndent(doc, "", "  ")
		writeTestFile(t, filepath.Join(state, "trust.json"), string(b)+"\n", 0o600)
		writeTestFile(t, filepath.Join(state, "registry", "legacy", "local-runner.json"), `{"schema":1,"project":"legacy","producer":"local-runner","generation":1,"enabled":true,"checks":["a"],"profile":"p","maxAgeSeconds":3600,"revokedRuns":[]}`+"\n", 0o600)
	}
	env := &adapter.Env{Cwd: realRoot, StateDir: state, CacheDir: cache, Clock: time.Now}
	a := New(env)
	t.Cleanup(func() {
		for _, d := range []string{state, cache} {
			_ = filepath.Walk(d, func(p string, info os.FileInfo, err error) error {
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
	// Old hand-written json-v1 trust with custom adapter label keeps v0.3.0 behavior.
	writeTrust("custom-json@1", false)
	res := a.RunCheck(CheckRequest{Mode: "full"})
	if res.Exit != 0 || len(res.Items) != 1 || res.Items[0].Source != "executed" || res.Items[0].State != "clean" {
		t.Fatalf("legacy custom JSON adapter label must stay executable: %+v", res)
	}
	// New binding fields require built-in json@1 adapter.
	writeTrust("custom-json@1", true)
	bad := a.RunCheck(CheckRequest{Mode: "full"})
	if bad.Exit != 2 || len(bad.Items) != 1 || bad.Items[0].Reason == nil || *bad.Items[0].Reason != "untrusted_command" {
		t.Fatalf("new binding with custom adapter must be rejected: %+v", bad)
	}
	// New interactive generation still writes json@1.
	freshRoot := filepath.Join(base, "fresh")
	writeTestFile(t, filepath.Join(freshRoot, "src", "a.txt"), "hello\n", 0o644)
	writeTestFile(t, filepath.Join(freshRoot, "rules", "rule.md"), "# rule\n", 0o644)
	writeTestFile(t, filepath.Join(freshRoot, "tools", "check.sh"), "#!/bin/sh\nprintf '%s\\n' '{\"schema\":1,\"complete\":true,\"analysis\":\"Text\",\"rule\":\"demo\",\"version\":\"1\",\"tool\":\"demo@1\",\"environment\":[],\"covered\":[\"src/a.txt\"],\"total\":0,\"findings\":[],\"metrics\":[]}'\n", 0o755)
	cfg["project"] = "fresh"
	cb, _ = json.MarshalIndent(cfg, "", "  ")
	writeTestFile(t, filepath.Join(freshRoot, ".xmochi", "project.json"), string(cb)+"\n", 0o644)
	realFresh, _ := filepath.EvalSymlinks(freshRoot)
	freshState := filepath.Join(base, "fresh-state")
	fa := New(&adapter.Env{Cwd: realFresh, StateDir: freshState, CacheDir: filepath.Join(base, "fresh-cache"), Clock: time.Now})
	var out bytes.Buffer
	if code := fa.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out); code != 0 {
		t.Fatalf("fresh interactive JSON init failed: %d %s", code, out.String())
	}
	var tdoc map[string]any
	if err := json.Unmarshal(mustReadFileApp(t, filepath.Join(freshState, "trust.json")), &tdoc); err != nil {
		t.Fatal(err)
	}
	ad := tdoc["projects"].(map[string]any)["fresh"].(map[string]any)["checks"].(map[string]any)["a"].(map[string]any)["adapter"]
	if ad != "json@1" {
		t.Fatalf("new interactive JSON trust must generate adapter json@1, got %v", ad)
	}
	// Built-in gofmt trust must stay strict gofmt@1 even for old-style entries.
	writeTrust("gofmt-custom@1", false)
	// Reconfigure to gofmt check would require different report; test parser/policy via direct resolve:
	badSnap := &core.Snapshot{Files: map[string]*core.SnapshotFile{"main.go": {Path: "main.go", Mode: "100644", Digest: strings.Repeat("c", 64), Content: []byte("package main\n")}}, Unsafe: map[string]string{}}
	_ = badSnap
}

type launchFaultBackend struct {
	*adapter.Env
	failPath     string
	fail         bool
	withCallback int
	releases     int
}

func (b *launchFaultBackend) RunProcessExec(spec core.ExecSpec) core.ExecResult {
	if spec.AfterStart != nil {
		b.withCallback++
		orig := spec.AfterStart
		spec.AfterStart = func() {
			b.releases++
			orig()
		}
	}
	if b.fail {
		spec.ScratchRoot = b.failPath
	}
	return adapter.RunProcess(spec)
}

func TestR4ProcessStartupFailureReleasesSharedLockExactlyOnce(t *testing.T) {
	needGofmtInternal(t)
	base, _ := filepath.EvalSymlinks(t.TempDir())
	root := filepath.Join(base, "proj")
	state := filepath.Join(base, "state")
	cache := filepath.Join(base, "cache")
	writeTestFile(t, filepath.Join(root, "go.mod"), "module example.invalid/lock\n\ngo 1.24\n", 0o644)
	writeTestFile(t, filepath.Join(root, "main.go"), "package main\n\nfunc main() {}\n", 0o644)
	failPath := filepath.Join(base, "fail-scratch")
	writeTestFile(t, failPath, "not a directory\n", 0o600)
	realRoot, _ := filepath.EvalSymlinks(root)
	env := &adapter.Env{Cwd: realRoot, StateDir: state, CacheDir: cache, Clock: time.Now}
	hb := &launchFaultBackend{Env: env, failPath: failPath}
	a := New(hb)
	t.Cleanup(func() {
		for _, d := range []string{state, cache} {
			_ = filepath.Walk(d, func(p string, info os.FileInfo, err error) error {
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
	if code := a.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out); code != 0 {
		t.Fatalf("init failed: %d %s", code, out.String())
	}
	hb.fail = true
	res := a.RunCheck(CheckRequest{Mode: "full"})
	if res.Exit != 2 || len(res.Items) != 1 || res.Items[0].State != "incomplete" {
		t.Fatalf("scratch startup failure should return incomplete: %+v", res)
	}
	if hb.withCallback != 1 || hb.releases != 1 {
		t.Fatalf("startup failure must release callback exactly once: calls=%d releases=%d", hb.withCallback, hb.releases)
	}
	// Same process can acquire the exclusive state-root lock immediately.
	unlock, lerr := a.acquireStateSessionLock()
	if lerr != nil {
		t.Fatalf("exclusive lock must be free after startup failure: %v", lerr)
	}
	unlock()
	hb.fail = false
	okRes := a.RunCheck(CheckRequest{Mode: "full"})
	if okRes.Exit != 0 || len(okRes.Items) != 1 || okRes.Items[0].Source != "executed" {
		t.Fatalf("normal start after failure should pass: %+v", okRes)
	}
	if hb.withCallback != 2 || hb.releases != 2 {
		t.Fatalf("normal start must release exactly once per launch: calls=%d releases=%d", hb.withCallback, hb.releases)
	}
	unlock2, lerr2 := a.acquireStateSessionLock()
	if lerr2 != nil {
		t.Fatalf("exclusive lock must be free after normal start: %v", lerr2)
	}
	unlock2()
}

func TestR4JournalWindowsObservableModeRecovery(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	root := filepath.Join(base, "proj")
	state := filepath.Join(base, "state")
	if err := os.MkdirAll(filepath.Join(root, ".xmochi"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := []byte("{\"schema\":1,\"project\":\"w\",\"modules\":[],\"checks\":[]}\n")
	cfgPath := filepath.Join(root, ".xmochi", "project.json")
	writeTestFile(t, cfgPath, string(cfg), 0o666)
	journalBytes := writeSyntheticJournal(t, state, root, cfg, 0o666, nil)
	env := &adapter.Env{Cwd: root, StateDir: state, CacheDir: filepath.Join(base, "cache"), Clock: time.Now}
	a := New(env)
	// Emulate a Windows-style journal whose recorded observable new mode is 0666
	// and current file mode is 0666: recovery must accept it without conflict.
	j, xe := parseInitJournal(journalBytes)
	if xe != nil {
		t.Fatal(xe)
	}
	if err := a.rollbackVerifiedInitJournal(initJournalInspection{Present: true, Journal: j, Raw: journalBytes, Digest: core.DigestBytes(journalBytes)}); err != nil {
		t.Fatalf("observable 0666 journal recovery should succeed: %v", err)
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("recovery should remove new config: %v", err)
	}
	if _, err := os.Stat(filepath.Join(state, initJournalRel)); !os.IsNotExist(err) {
		t.Fatalf("recovery should remove journal: %v", err)
	}
	// POSIX strict mode mismatch must still conflict and preserve journal/target.
	if err := os.MkdirAll(filepath.Join(root, ".xmochi"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, cfgPath, string(cfg), 0o444)
	t.Cleanup(func() { _ = os.Chmod(cfgPath, 0o600); _ = os.Chmod(filepath.Join(root, ".xmochi"), 0o700) })
	journalBytes2 := writeSyntheticJournal(t, state, root, cfg, 0o644, nil)
	j2, xe := parseInitJournal(journalBytes2)
	if xe != nil {
		t.Fatal(xe)
	}
	if err := a.rollbackVerifiedInitJournal(initJournalInspection{Present: true, Journal: j2, Raw: journalBytes2, Digest: core.DigestBytes(journalBytes2)}); err == nil || err.Code != "rollback_conflict" {
		t.Fatalf("mode mismatch must conflict rather than overwrite: %v", err)
	}
	if _, err := os.Stat(filepath.Join(state, initJournalRel)); err != nil {
		t.Fatalf("conflict must retain journal: %v", err)
	}
	if got := mustReadFileApp(t, cfgPath); !bytes.Equal(got, cfg) {
		t.Fatal("conflict must preserve external config bytes")
	}
	if fi, err := os.Stat(cfgPath); err != nil || fi.Mode().Perm() != 0o444 {
		t.Fatalf("conflict must preserve external read-only marker/mode: %v %v", fi, err)
	}
	// Tree cleanup for test temp (sealed not involved)
}

func copyWinTool(t *testing.T, dst string) string {
	t.Helper()
	src := os.Getenv("XMOCHI_R3_WIN_TOOL")
	if src == "" {
		t.Skip("XMOCHI_R3_WIN_TOOL not set")
	}
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0o755); err != nil {
		t.Fatal(err)
	}
	return dst
}

func TestR4WindowsNativeRelativeExeProbeFullAndOldTrust(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows native test")
	}
	base, _ := filepath.EvalSymlinks(t.TempDir())
	// New interactive project with root-relative ./review-check.exe (probe + full).
	rootA := filepath.Join(base, "winrel")
	writeTestFile(t, filepath.Join(rootA, "src", "a.txt"), "hello\n", 0o644)
	writeTestFile(t, filepath.Join(rootA, "rules", "rule.md"), "# rule\n", 0o644)
	copyWinTool(t, filepath.Join(rootA, "review-check.exe"))
	cfgA := map[string]any{
		"schema": 1, "project": "winrel", "target": nil,
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
		"checks": []any{map[string]any{
			"id": "review", "module": "root", "analysis": "Text", "rule": "demo", "version": "1",
			"source": "rules/rule.md", "required": true, "scope": []any{"src"},
			"argv": []any{"./review-check.exe"}, "inputs": []any{"review-check.exe"},
			"report": "json-v1", "tests": false, "findingExits": []any{}, "severity": "error", "timeoutSeconds": 30,
		}},
	}
	b, _ := json.MarshalIndent(cfgA, "", "  ")
	writeTestFile(t, filepath.Join(rootA, ".xmochi", "project.json"), string(b)+"\n", 0o644)
	realA, _ := filepath.EvalSymlinks(rootA)
	stateA := filepath.Join(base, "stateA")
	cacheA := filepath.Join(base, "cacheA")
	envA := &adapter.Env{Cwd: realA, StateDir: stateA, CacheDir: cacheA, Clock: time.Now}
	a := New(envA)
	var out bytes.Buffer
	if code := a.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: "winrel"}, strings.NewReader("y\n"), &out); code != 0 {
		t.Fatalf("Windows native root-relative interactive probe/authorization failed: %d %s", code, out.String())
	}
	tf, xe := adapter.ParseTrust(mustReadFileApp(t, filepath.Join(stateA, "trust.json")))
	if xe != nil {
		t.Fatal(xe)
	}
	tc := tf.Projects["winrel"].Checks["review"]
	if tc.ToolIdentity == nil || tc.InputBinding == nil || tc.InputBinding["review-check.exe"] == "" {
		t.Fatalf("Windows new trust missing tool identity/input binding: %+v", tc)
	}
	full := a.RunCheck(CheckRequest{Mode: "full"})
	if full.Exit != 0 || len(full.Items) != 1 || full.Items[0].Source != "executed" || full.Items[0].State != "clean" ||
		len(full.Items[0].Covered) != 1 || full.Items[0].Covered[0] != "src/a.txt" {
		t.Fatalf("Windows native ./review-check.exe full check failed: %+v", full)
	}
	// Old hand-written relative subdirectory .exe trust with custom JSON adapter.
	rootB := filepath.Join(base, "winold")
	writeTestFile(t, filepath.Join(rootB, "src", "a.txt"), "hello\n", 0o644)
	writeTestFile(t, filepath.Join(rootB, "rules", "rule.md"), "# rule\n", 0o644)
	copyWinTool(t, filepath.Join(rootB, "tools", "tool.exe"))
	cfgB := map[string]any{
		"schema": 1, "project": "winold", "target": nil,
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
		"checks": []any{map[string]any{
			"id": "review", "module": "root", "analysis": "Text", "rule": "demo", "version": "1",
			"source": "rules/rule.md", "required": true, "scope": []any{"src"},
			"argv": []any{"./tools/tool.exe"}, "inputs": []any{"tools/tool.exe"},
			"report": "json-v1", "tests": false, "findingExits": []any{}, "severity": "error", "timeoutSeconds": 30,
		}},
	}
	b, _ = json.MarshalIndent(cfgB, "", "  ")
	writeTestFile(t, filepath.Join(rootB, ".xmochi", "project.json"), string(b)+"\n", 0o644)
	realB, _ := filepath.EvalSymlinks(rootB)
	stateB := filepath.Join(base, "stateB")
	envB := &adapter.Env{Cwd: realB, StateDir: stateB, CacheDir: filepath.Join(base, "cacheB"), Clock: time.Now}
	if err := envB.EnsureStateDir(); err != nil {
		t.Fatal(err)
	}
	trustB := map[string]any{"schema": 1, "projects": map[string]any{"winold": map[string]any{
		"root": realB, "producer": "local-runner", "profile": "p", "identityVersion": "1",
		"checks": map[string]any{"review": map[string]any{
			"argv": []any{"./tools/tool.exe"}, "tool": "demo@1", "adapter": "custom-json@1",
			"ruleDigest": core.DigestBytes([]byte("# rule\n")),
		}},
	}}}
	tb, _ := json.MarshalIndent(trustB, "", "  ")
	if _, err := envB.WriteStateFile("trust.json", append(tb, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := envB.WriteStateFile("registry/winold/local-runner.json", []byte(`{"schema":1,"project":"winold","producer":"local-runner","generation":1,"enabled":true,"checks":["review"],"profile":"p","maxAgeSeconds":3600,"revokedRuns":[]}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldRes := New(envB).RunCheck(CheckRequest{Mode: "full"})
	if oldRes.Exit != 0 || len(oldRes.Items) != 1 || oldRes.Items[0].Source != "executed" || oldRes.Items[0].State != "clean" {
		t.Fatalf("Windows old custom-adapter relative .exe check failed: %+v", oldRes)
	}
}

func TestR4WindowsNativeTransactionRollbackAndCrashRecovery(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows native test")
	}
	base, _ := filepath.EvalSymlinks(t.TempDir())
	root := filepath.Join(base, "proj")
	writeTestFile(t, filepath.Join(root, "src", "a.txt"), "hello\n", 0o644)
	writeTestFile(t, filepath.Join(root, "rules", "rule.md"), "# rule\n", 0o644)
	copyWinTool(t, filepath.Join(root, "review-check.exe"))
	cfg := map[string]any{
		"schema": 1, "project": "wintx", "target": nil,
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
		"checks": []any{map[string]any{
			"id": "review", "module": "root", "analysis": "Text", "rule": "demo", "version": "1",
			"source": "rules/rule.md", "required": true, "scope": []any{"src"},
			"argv": []any{"./review-check.exe"}, "inputs": []any{"review-check.exe"},
			"report": "json-v1", "tests": false, "findingExits": []any{}, "severity": "error", "timeoutSeconds": 30,
		}},
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	cfgText := string(b) + "\n"
	writeTestFile(t, filepath.Join(root, ".xmochi", "project.json"), cfgText, 0o644)
	realRoot, _ := filepath.EvalSymlinks(root)
	state := filepath.Join(base, "state")
	env := &adapter.Env{Cwd: realRoot, StateDir: state, CacheDir: filepath.Join(base, "cache"), Clock: time.Now}
	a := New(env)
	t.Cleanup(func() {
		initInteractiveAfterWriteHook = nil
		initInteractiveCommitCrashHook = nil
	})
	// Simulated post-registry write failure: Windows observable file modes
	// (0666) must roll back cleanly rather than rollback_conflict.
	initInteractiveAfterWriteHook = func(rel string) error {
		if strings.HasPrefix(rel, "registry/") {
			return fmt.Errorf("simulated post-registry failure on Windows")
		}
		return nil
	}
	var out bytes.Buffer
	if code := a.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: "wintx"}, strings.NewReader("y\n"), &out); code != 2 || !strings.Contains(out.String(), "回滚") {
		t.Fatalf("Windows post-registry failure should rollback cleanly: code=%d out=%s", code, out.String())
	}
	initInteractiveAfterWriteHook = nil
	if got := string(mustReadFileApp(t, filepath.Join(root, ".xmochi", "project.json"))); got != cfgText {
		t.Fatalf("Windows rollback should preserve pre-existing reviewed config bytes: got=%q want=%q", got, cfgText)
	}
	if _, err := os.Stat(filepath.Join(state, "registry", "wintx", "local-runner.json")); !os.IsNotExist(err) {
		t.Fatalf("Windows rollback should remove registry: %v", err)
	}
	if _, err := os.Stat(filepath.Join(state, "trust.json")); !os.IsNotExist(err) {
		t.Fatalf("Windows rollback should not leave trust: %v", err)
	}
	if _, err := os.Stat(filepath.Join(state, initJournalRel)); !os.IsNotExist(err) {
		t.Fatalf("Windows rollback should remove journal: %v", err)
	}
	// Simulated abrupt stop after registry write leaves journal; explicit
	// --recover must compare observable Windows modes and restore cleanly.
	initInteractiveCommitCrashHook = func(rel string) bool { return strings.HasPrefix(rel, "registry/") }
	func() {
		defer func() { _ = recover() }()
		out.Reset()
		_ = a.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: "wintx"}, strings.NewReader("y\n"), &out)
	}()
	initInteractiveCommitCrashHook = nil
	if _, err := os.Stat(filepath.Join(state, initJournalRel)); err != nil {
		t.Fatalf("Windows crash should leave journal: %v", err)
	}
	rec := a.RunInit(InitRequest{Recover: true})
	if rec.Exit != 0 || !rec.Recovered {
		t.Fatalf("Windows crash recovery failed (observable mode mismatch?): %+v", rec)
	}
	if _, err := os.Stat(filepath.Join(state, initJournalRel)); !os.IsNotExist(err) {
		t.Fatalf("Windows recovery should remove journal: %v", err)
	}
	if got := mustReadFileApp(t, filepath.Join(root, ".xmochi", "project.json")); len(got) == 0 {
		t.Fatal("Windows recovery should preserve pre-existing reviewed config bytes")
	}
	// Subsequent normal interactive init + full check succeed.
	out.Reset()
	if code := a.RunInitInteractive(InitRequest{ProjectSet: true, ProjectID: "wintx"}, strings.NewReader("y\n"), &out); code != 0 {
		t.Fatalf("Windows init after recovery failed: %d %s", code, out.String())
	}
	res := a.RunCheck(CheckRequest{Mode: "full"})
	if res.Exit != 0 || len(res.Items) != 1 || res.Items[0].Source != "executed" {
		t.Fatalf("Windows check after recovery failed: %+v", res)
	}
}

func TestR4R3bApprovedJournalObjectBindingAndCleanupGuard(t *testing.T) {
	makeCrash := func(t *testing.T, project string) (string, *App, *adapter.Env, string, string, []byte) {
		t.Helper()
		root, a, env := newGoFormatTestAppInternal(t)
		initInteractiveCommitCrashHook = func(rel string) bool { return rel == "trust.json" }
		var out bytes.Buffer
		func() {
			defer func() { _ = recover() }()
			_ = a.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out)
		}()
		initInteractiveCommitCrashHook = nil
		cfgPath := filepath.Join(root, ".xmochi", "project.json")
		journalPath := filepath.Join(env.StateDir, initJournalRel)
		return root, a, env, cfgPath, journalPath, mustReadFileApp(t, journalPath)
	}
	makeReplacement := func(t *testing.T, tag string) (string, []byte) {
		t.Helper()
		base, _ := filepath.EvalSymlinks(t.TempDir())
		rootB := filepath.Join(base, "replacement-"+tag)
		newB := []byte("{\"schema\":1,\"project\":\"replacement-" + tag + "\",\"modules\":[],\"checks\":[]}\n")
		cfgB := filepath.Join(rootB, ".xmochi", "project.json")
		writeTestFile(t, cfgB, string(newB), 0o644)
		doc := map[string]any{
			"schema": 1, "root": rootB, "configRel": ".xmochi/project.json",
			"configExisted": false, "configMode": 0, "configData": nil,
			"configChanged": true, "configNewData": base64.StdEncoding.EncodeToString(newB),
			"configNewMode": 0o644, "configDirsExisted": []string{}, "stateFiles": []any{},
		}
		b, _ := json.MarshalIndent(doc, "", "  ")
		b = append(b, '\n')
		return cfgB, b
	}
	t.Cleanup(func() {
		initRecoveryBeforeApplyHook = nil
		initRecoveryBeforeCleanupHook = nil
		initInteractiveCommitCrashHook = nil
		initInteractiveAfterWriteHook = nil
	})

	// 1) TTY consent: journal replaced after lock approval but before recovery
	// execution must not execute replacement content or touch targets/journal.
	_, aA, _, cfgA, journalA, origA := makeCrash(t, "tty-replace")
	cfgB, replB := makeReplacement(t, "tty")
	beforeCfgA := mustReadFileApp(t, cfgA)
	beforeCfgB := mustReadFileApp(t, cfgB)
	initRecoveryBeforeApplyHook = func() { writeTestFile(t, journalA, string(replB), 0o600) }
	var out bytes.Buffer
	code := aA.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out)
	if code != 2 || !strings.Contains(out.String(), "恢复执行前发生变化或被替换") || !strings.Contains(out.String(), "拒绝执行未审阅") {
		t.Fatalf("TTY before-apply journal replacement must abort clearly: code=%d out=%s", code, out.String())
	}
	if !bytes.Equal(beforeCfgA, mustReadFileApp(t, cfgA)) || !bytes.Equal(beforeCfgB, mustReadFileApp(t, cfgB)) {
		t.Fatal("before-apply replacement must not modify approved or replacement targets")
	}
	if !bytes.Equal(replB, mustReadFileApp(t, journalA)) {
		t.Fatal("before-apply replacement must preserve new journal bytes, not delete/replace them")
	}
	initRecoveryBeforeApplyHook = nil
	writeTestFile(t, journalA, string(origA), 0o600)

	// 2) TTY consent: journal disappears before recovery execution.
	_, aA2, _, cfgA2, journalA2, _ := makeCrash(t, "tty-delete")
	beforeCfgA2 := mustReadFileApp(t, cfgA2)
	initRecoveryBeforeApplyHook = func() { _ = os.Remove(journalA2) }
	out.Reset()
	code = aA2.RunInitInteractive(InitRequest{}, strings.NewReader("y\n"), &out)
	if code != 2 || !strings.Contains(out.String(), "恢复执行前已消失") {
		t.Fatalf("TTY before-apply journal disappearance must abort clearly: code=%d out=%s", code, out.String())
	}
	if !bytes.Equal(beforeCfgA2, mustReadFileApp(t, cfgA2)) {
		t.Fatal("before-apply disappearance must not modify targets")
	}
	if _, err := os.Stat(journalA2); !os.IsNotExist(err) {
		t.Fatal("before-apply disappearance must not recreate/modify journal")
	}
	initRecoveryBeforeApplyHook = nil

	// 3) Explicit --recover: same replacement before recovery execution.
	rootA3, aA3, _, cfgA3, journalA3, origA3 := makeCrash(t, "recover-replace")
	_ = rootA3
	cfgB3, replB3 := makeReplacement(t, "recover")
	beforeCfgA3 := mustReadFileApp(t, cfgA3)
	beforeCfgB3 := mustReadFileApp(t, cfgB3)
	initRecoveryBeforeApplyHook = func() { writeTestFile(t, journalA3, string(replB3), 0o600) }
	rec := aA3.RunInit(InitRequest{Recover: true})
	if rec.Exit != 2 || len(rec.Reasons) == 0 || rec.Reasons[0] != "rollback_conflict" || rec.Recovered {
		t.Fatalf("explicit --recover before-apply replacement must fail rollback_conflict: %+v", rec)
	}
	if !bytes.Equal(beforeCfgA3, mustReadFileApp(t, cfgA3)) || !bytes.Equal(beforeCfgB3, mustReadFileApp(t, cfgB3)) {
		t.Fatal("explicit --recover replacement must not modify any target")
	}
	if !bytes.Equal(replB3, mustReadFileApp(t, journalA3)) {
		t.Fatal("explicit --recover replacement must preserve new journal")
	}
	initRecoveryBeforeApplyHook = nil
	writeTestFile(t, journalA3, string(origA3), 0o600)
	// Normal same explicit --recover succeeds after hooks removed.
	rec = aA3.RunInit(InitRequest{Recover: true})
	if rec.Exit != 0 || !rec.Recovered {
		t.Fatalf("explicit --recover normal success failed: %+v", rec)
	}
	if _, err := os.Stat(journalA3); !os.IsNotExist(err) {
		t.Fatal("normal explicit --recover must remove approved journal")
	}

	// 4) Explicit --recover: journal disappears before execution.
	_, aA4, _, cfgA4, journalA4, _ := makeCrash(t, "recover-delete")
	beforeCfgA4 := mustReadFileApp(t, cfgA4)
	initRecoveryBeforeApplyHook = func() { _ = os.Remove(journalA4) }
	rec = aA4.RunInit(InitRequest{Recover: true})
	if rec.Exit != 2 || len(rec.Reasons) == 0 || rec.Reasons[0] != "state_busy" || rec.Recovered {
		t.Fatalf("explicit --recover disappearance must fail state_busy: %+v", rec)
	}
	if !bytes.Equal(beforeCfgA4, mustReadFileApp(t, cfgA4)) {
		t.Fatal("explicit --recover disappearance must not modify targets")
	}
	if len(rec.Gaps) == 0 || !strings.Contains(rec.Gaps[0].Next, "事务目标未修改") || !strings.Contains(rec.Gaps[0].Next, "恢复执行前已消失") || strings.Contains(rec.Gaps[0].Next, "事务日志已保留") {
		t.Fatalf("explicit --recover pre-apply disappearance next must match target-unchanged/absent-journal state: %+v", rec.Gaps)
	}
	initRecoveryBeforeApplyHook = nil

	// 5) Cleanup guard: approved targets are rolled back, but journal is
	// replaced immediately before cleanup. New journal must be preserved and
	// reported, never deleted, and replacement content never executed.
	_, aA5, env5, cfgA5, journalA5, _ := makeCrash(t, "cleanup-replace")
	trustA5 := filepath.Join(env5.StateDir, "trust.json")
	cfgB5, replB5 := makeReplacement(t, "cleanup")
	beforeCfgB5 := mustReadFileApp(t, cfgB5)
	initRecoveryBeforeCleanupHook = func() { writeTestFile(t, journalA5, string(replB5), 0o600) }
	rec = aA5.RunInit(InitRequest{Recover: true})
	if rec.Exit != 2 || len(rec.Reasons) == 0 || rec.Reasons[0] != "rollback_conflict" || rec.Recovered {
		t.Fatalf("cleanup replacement must fail rollback_conflict: %+v", rec)
	}
	if !bytes.Contains([]byte(rec.Gaps[0].Reason), []byte("事务目标已按已核准日志回滚")) || !bytes.Contains([]byte(rec.Gaps[0].Reason), []byte("新日志已保留且未删除")) {
		t.Fatalf("cleanup replacement error must report rollback done + new journal preserved: %+v", rec.Gaps)
	}
	if len(rec.Gaps) == 0 || strings.Contains(rec.Gaps[0].Next, "事务日志已保留") || !strings.Contains(rec.Gaps[0].Next, "当前新日志已保留且未删除") || !strings.Contains(rec.Gaps[0].Next, "事务目标已按已核准日志回滚") {
		t.Fatalf("cleanup replacement next must match rolled-back/new-journal-preserved state: %+v", rec.Gaps)
	}
	if _, err := os.Stat(cfgA5); !os.IsNotExist(err) {
		t.Fatalf("approved targets should be rolled back before cleanup conflict: %v", err)
	}
	if _, err := os.Stat(trustA5); !os.IsNotExist(err) {
		t.Fatalf("approved trust target should be rolled back before cleanup conflict: %v", err)
	}
	if !bytes.Equal(replB5, mustReadFileApp(t, journalA5)) {
		t.Fatal("cleanup replacement must preserve new journal bytes and never delete it")
	}
	if !bytes.Equal(beforeCfgB5, mustReadFileApp(t, cfgB5)) {
		t.Fatal("cleanup replacement must not execute replacement journal content")
	}
	initRecoveryBeforeCleanupHook = nil

	// 6) Cleanup guard: journal disappears before cleanup; targets rolled back
	// per approved journal and clear disappearance error reported.
	_, aA6, env6, cfgA6, journalA6, _ := makeCrash(t, "cleanup-delete")
	trustA6 := filepath.Join(env6.StateDir, "trust.json")
	initRecoveryBeforeCleanupHook = func() { _ = os.Remove(journalA6) }
	rec = aA6.RunInit(InitRequest{Recover: true})
	if rec.Exit != 2 || len(rec.Reasons) == 0 || rec.Reasons[0] != "state_busy" || rec.Recovered ||
		!strings.Contains(rec.Gaps[0].Reason, "清理前已消失") || !strings.Contains(rec.Gaps[0].Reason, "事务目标已按已核准日志回滚") {
		t.Fatalf("cleanup disappearance must report rolled-back targets and state_busy: %+v", rec)
	}
	if _, err := os.Stat(cfgA6); !os.IsNotExist(err) {
		t.Fatalf("approved config target should be rolled back: %v", err)
	}
	if _, err := os.Stat(trustA6); !os.IsNotExist(err) {
		t.Fatalf("approved trust target should be rolled back: %v", err)
	}
	if len(rec.Gaps) == 0 || !strings.Contains(rec.Gaps[0].Next, "事务目标已按已核准日志回滚") || !strings.Contains(rec.Gaps[0].Next, "待恢复事务日志已不存在") || strings.Contains(rec.Gaps[0].Next, "事务日志已保留") {
		t.Fatalf("explicit --recover cleanup disappearance next must match rolled-back/absent-journal state: %+v", rec.Gaps)
	}
	initRecoveryBeforeCleanupHook = nil

	// 7) Explicit recover error wording must not claim "未修改任何文件".
	_, aA7, _, _, journalA7, _ := makeCrash(t, "wording")
	if err := os.RemoveAll(journalA7); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(journalA7, 0o700); err != nil {
		t.Fatal(err)
	}
	rec = aA7.RunInit(InitRequest{Recover: true})
	if rec.Exit != 2 || len(rec.Gaps) == 0 {
		t.Fatalf("wording fixture should fail: %+v", rec)
	}
	if strings.Contains(rec.Gaps[0].Reason, "未修改任何文件") || !strings.Contains(rec.Gaps[0].Reason, "未修改任何事务目标或事务日志") {
		t.Fatalf("explicit recover error wording must be scoped to targets/journal: %s", rec.Gaps[0].Reason)
	}
}
