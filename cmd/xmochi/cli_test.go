package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func testExeName() string {
	if runtime.GOOS == "windows" {
		return "xmochi.exe"
	}
	return "xmochi"
}

func buildTestBinary(t *testing.T, version string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), testExeName())
	args := []string{"build"}
	if version != "" {
		args = append(args, "-ldflags", "-X github.com/Lixiuxiu559/xMochi/internal/core.Version="+version)
	}
	args = append(args, "-o", out, ".")
	cmd := exec.Command("go", args...)
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build test binary: %v\n%s", err, b)
	}
	return out
}

func evalTempDir(t *testing.T) string {
	t.Helper()
	p := t.TempDir()
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

func testEnv(home, apiURL, downloadBase string) []string {
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"TMPDIR=" + home,
		"LANG=C",
		"LC_ALL=C",
	}
	if runtime.GOOS == "windows" {
		env = append(env,
			"USERPROFILE="+home,
			"APPDATA="+filepath.Join(home, "AppData"),
			"LOCALAPPDATA="+filepath.Join(home, "LocalAppData"),
			"TEMP="+home,
			"TMP="+home,
			"PATHEXT="+os.Getenv("PATHEXT"),
			"SystemRoot="+os.Getenv("SystemRoot"),
			"SystemDrive="+os.Getenv("SystemDrive"),
			"ComSpec="+os.Getenv("ComSpec"),
		)
	}
	if apiURL != "" {
		env = append(env, "XMOCHI_UPDATE_API_URL="+apiURL)
	}
	if downloadBase != "" {
		env = append(env, "XMOCHI_RELEASE_DOWNLOAD_BASE_URL="+downloadBase)
	}
	return env
}

func runTestBinary(t *testing.T, bin string, args []string, dir string, env []string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if ok := isExitError(err, &ee); ok {
			code = ee.ExitCode()
		} else {
			t.Fatalf("run %s %v: %v", bin, args, err)
		}
	}
	return stdout.String(), stderr.String(), code
}

func isExitError(err error, target **exec.ExitError) bool {
	ee, ok := err.(*exec.ExitError)
	if ok {
		*target = ee
	}
	return ok
}

func platformAssetName() string {
	if runtime.GOOS == "windows" {
		return "xmochi_windows_" + runtime.GOARCH + ".zip"
	}
	return "xmochi_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
}

func makePlatformArchive(t *testing.T, data []byte) (string, []byte) {
	t.Helper()
	if runtime.GOOS == "windows" {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		w, err := zw.Create("xmochi.exe")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return platformAssetName(), buf.Bytes()
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "xmochi", Mode: 0o755, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return platformAssetName(), buf.Bytes()
}

func cleanupOldBackups(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, ent := range entries {
		if strings.HasPrefix(ent.Name(), ".xmochi-old-") {
			p := filepath.Join(dir, ent.Name())
			found = append(found, p)
			if err := os.Remove(p); err != nil {
				t.Fatalf("remove old backup %s: %v", p, err)
			}
		}
	}
	return found
}

func TestCLIVersionAndNonInteractiveNoAutoQuery(t *testing.T) {
	bin := buildTestBinary(t, "v1.1.0")
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		_, _ = w.Write([]byte(`{"tag_name":"v9.9.9"}`))
	}))
	defer srv.Close()
	home := evalTempDir(t)
	env := testEnv(home, srv.URL, "")

	stdout, stderr, code := runTestBinary(t, bin, []string{"version"}, home, env)
	if code != 0 || stdout != "xmochi v1.1.0\n" || stderr != "" {
		t.Fatalf("version output wrong: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	stdout, stderr, code = runTestBinary(t, bin, []string{"--json", "version"}, home, env)
	if code != 0 || stderr != "" {
		t.Fatalf("json version failed: code=%d stderr=%q", code, stderr)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("json version invalid: %v %q", err, stdout)
	}
	if doc["schema"] != float64(1) || doc["command"] != "version" || doc["name"] != "xmochi" || doc["version"] != "v1.1.0" {
		t.Fatalf("json version fields wrong: %v", doc)
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatalf("non-interactive/json commands triggered update query: %d", hits)
	}
}

func TestCLIUpdateJSONReplacesRunningBinaryOnly(t *testing.T) {
	oldBin := buildTestBinary(t, "v1.1.0")
	newBinPath := buildTestBinary(t, "v1.2.0")
	base := evalTempDir(t)
	home := filepath.Join(base, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	targetDir := filepath.Join(base, "binA")
	target := filepath.Join(targetDir, testExeName())
	otherDir := filepath.Join(base, "binB")
	other := filepath.Join(otherDir, testExeName())
	for _, p := range []string{target, other} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(oldBin)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	newData, err := os.ReadFile(newBinPath)
	if err != nil {
		t.Fatal(err)
	}
	assetName, archive := makePlatformArchive(t, newData)
	sum := sha256.Sum256(archive)
	assetSum := hex.EncodeToString(sum[:])
	var mu sync.Mutex
	metadataHits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			mu.Lock()
			metadataHits++
			mu.Unlock()
			_, _ = w.Write([]byte(`{"tag_name":"v1.2.0","draft":false,"prerelease":false}`))
		case "/download/v1.2.0/checksums.txt":
			fmt.Fprintf(w, "%s  %s\n", assetSum, assetName)
		case "/download/v1.2.0/" + assetName:
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	env := testEnv(home, srv.URL+"/releases/latest", srv.URL+"/download")
	stdout, stderr, code := runTestBinary(t, target, []string{"--json", "update"}, base, env)
	if code != 0 {
		t.Fatalf("update failed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if stderr != "" {
		t.Fatalf("unexpected stderr on successful update: %q", stderr)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("update json invalid: %v %q", err, stdout)
	}
	if doc["command"] != "update" || doc["status"] != "pass" || doc["result"] != "updated" ||
		doc["currentVersion"] != "v1.1.0" || doc["latestVersion"] != "v1.2.0" ||
		doc["installedPath"] != target || doc["checksum"] != assetSum || doc["asset"] != assetName {
		t.Fatalf("update json fields wrong: %v", doc)
	}
	got, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(got, newData) {
		t.Fatalf("running executable not replaced: %v", err)
	}
	if runtime.GOOS == "windows" {
		warn, _ := doc["warning"].(string)
		if !strings.Contains(warn, "pending cleanup") {
			t.Fatalf("expected pending cleanup warning on Windows, got %q (doc=%v)", warn, doc)
		}
		var backupPath string
		entries, _ := os.ReadDir(targetDir)
		for _, ent := range entries {
			if strings.HasPrefix(ent.Name(), ".xmochi-old-") {
				backupPath = filepath.Join(targetDir, ent.Name())
			}
		}
		if backupPath == "" || !strings.Contains(warn, backupPath) {
			t.Fatalf("pending backup file missing or not named in warning: entries=%v warn=%q", entries, warn)
		}
	}
	// The replacement binary must actually run and report the new version.
	vout, verr, vcode := runTestBinary(t, target, []string{"version"}, base, env)
	if vcode != 0 || strings.TrimSpace(vout) != "xmochi v1.2.0" {
		t.Fatalf("updated binary version wrong: code=%d out=%q err=%q", vcode, vout, verr)
	}
	leftovers := cleanupOldBackups(t, targetDir)
	if runtime.GOOS != "windows" && len(leftovers) != 0 {
		t.Fatalf("unexpected backup leftovers on Unix: %v", leftovers)
	}
	entries, _ := os.ReadDir(targetDir)
	if len(entries) != 1 || entries[0].Name() != testExeName() {
		t.Fatalf("leftover files beside updated executable: %v", entries)
	}
	otherBytes, _ := os.ReadFile(other)
	origBytes, _ := os.ReadFile(oldBin)
	if !bytes.Equal(otherBytes, origBytes) {
		t.Fatal("unrelated copy was modified")
	}
	mu.Lock()
	mh := metadataHits
	mu.Unlock()
	if mh != 1 {
		t.Fatalf("explicit update should query metadata once and skip auto check, got %d", mh)
	}
}

func TestCLIUpdateDevBuildFailsWithoutNetwork(t *testing.T) {
	bin := buildTestBinary(t, "")
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(500)
	}))
	defer srv.Close()
	home := evalTempDir(t)
	env := testEnv(home, srv.URL, srv.URL)
	stdout, stderr, code := runTestBinary(t, bin, []string{"--json", "update"}, home, env)
	if code != 2 {
		t.Fatalf("dev update exit=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("dev update json invalid: %v %q", err, stdout)
	}
	reasons, _ := doc["reasons"].([]any)
	if len(reasons) != 1 || reasons[0] != "incomparable_version" || doc["result"] != "failed" {
		t.Fatalf("dev update output wrong: %v", doc)
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatalf("dev update queried network: %d", hits)
	}
	if stderr != "" {
		t.Fatalf("unexpected stderr for JSON mode: %q", stderr)
	}
}

func TestCLIUpdateIgnoresBlockedAutoCheckCache(t *testing.T) {
	bin := buildTestBinary(t, "v1.1.0")
	base := evalTempDir(t)
	home := filepath.Join(base, "home")
	if err := os.MkdirAll(filepath.Join(home, "Library"), 0o700); err != nil {
		t.Fatal(err)
	}
	blockers := []string{
		filepath.Join(home, "Library", "Caches"),
		filepath.Join(home, ".cache"),
	}
	if runtime.GOOS == "windows" {
		local := filepath.Join(home, "LocalAppData")
		if err := os.MkdirAll(local, 0o700); err != nil {
			t.Fatal(err)
		}
		blockers = append(blockers, filepath.Join(local, "xmochi"))
	}
	for _, b := range blockers {
		if err := os.WriteFile(b, []byte("blocked"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	targetDir := filepath.Join(base, "binA")
	target := filepath.Join(targetDir, testExeName())
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	binData, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, binData, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o755); err != nil {
		t.Fatal(err)
	}
	newData := []byte("updated-binary-bytes")
	assetName, archive := makePlatformArchive(t, newData)
	sum := sha256.Sum256(archive)
	assetSum := hex.EncodeToString(sum[:])
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			_, _ = w.Write([]byte(`{"tag_name":"v1.2.0","draft":false,"prerelease":false}`))
		case "/download/v1.2.0/checksums.txt":
			fmt.Fprintf(w, "%s  %s\n", assetSum, assetName)
		case "/download/v1.2.0/" + assetName:
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	env := testEnv(home, srv.URL+"/releases/latest", srv.URL+"/download")
	stdout, stderr, code := runTestBinary(t, target, []string{"--json", "update"}, base, env)
	if code != 0 || stderr != "" {
		t.Fatalf("update with blocked auto cache failed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("update json invalid: %v %q", err, stdout)
	}
	if doc["result"] != "updated" || doc["installedPath"] != target {
		t.Fatalf("update json wrong: %v", doc)
	}
	got, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(got, newData) {
		t.Fatalf("target not updated under blocked auto cache: %v", err)
	}
	cleanupOldBackups(t, targetDir)
	for _, blocked := range blockers {
		fi, err := os.Lstat(blocked)
		if err != nil || !fi.Mode().IsRegular() {
			t.Fatalf("explicit update touched auto cache blocker %s: %v %v", blocked, fi, err)
		}
	}
}

func TestCLIHelpAndNonInteractiveInitContract(t *testing.T) {
	bin := buildTestBinary(t, "v1.1.0")
	home := evalTempDir(t)
	env := testEnv(home, "", "")
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"help"}, []string{"Examples:", "xmochi init", "xmochi check --full", "xmochi update", "xmochi help"}},
		{[]string{"help", "init"}, []string{"xmochi", "init", "gofmt", "--apply", "default No"}},
		{[]string{"init", "--help"}, []string{"init", "gofmt", "--preview"}},
		{[]string{"check", "--help"}, []string{"check", "gofmt -l", "Exit codes"}},
		{[]string{"update", "--help"}, []string{"update", "checksums", "incomparable_version"}},
	} {
		stdout, stderr, code := runTestBinary(t, bin, tc.args, home, env)
		if code != 0 || stderr != "" {
			t.Fatalf("%v: code=%d stdout=%q stderr=%q", tc.args, code, stdout, stderr)
		}
		for _, w := range tc.want {
			if !strings.Contains(stdout, w) {
				t.Fatalf("%v output missing %q:\n%s", tc.args, w, stdout)
			}
		}
	}
	for _, args := range [][]string{{"init", "--bogus"}, {"check", "--bogus"}, {"update", "extra"}} {
		if _, _, code := runTestBinary(t, bin, args, home, env); code != 2 {
			t.Fatalf("%v should remain usage_error exit 2, got %d", args, code)
		}
	}

	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "go.mod"), []byte("module example.com/cli\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code := runTestBinary(t, bin, []string{"--json", "init", "--project", "demo"}, proj, env)
	if code != 0 || stderr != "" {
		t.Fatalf("non-interactive preview code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("preview json invalid: %v %q", err, stdout)
	}
	for _, k := range []string{"schema", "command", "run", "project", "status", "exit", "reasons", "planDigest", "changes", "gaps", "applied"} {
		if _, ok := doc[k]; !ok {
			t.Fatalf("preview json missing old field %q: %v", k, doc)
		}
	}
	if len(doc) != 11 {
		t.Fatalf("preview json fields changed: %v", doc)
	}
	if _, err := os.Stat(filepath.Join(proj, ".xmochi")); !os.IsNotExist(err) {
		t.Fatal("non-interactive preview must not write config")
	}
	// Bare init on piped/non-TTY input must not prompt or block and keeps old behavior.
	stdout, stderr, code = runTestBinary(t, bin, []string{"init"}, proj, env)
	if code != 2 || !strings.Contains(stdout, "project_required") || strings.Contains(stdout, "[y/N]") {
		t.Fatalf("bare non-TTY init wrong: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if _, err := os.Stat(filepath.Join(proj, ".xmochi")); !os.IsNotExist(err) {
		t.Fatal("bare non-TTY reject must not write config")
	}
}

func TestCLIJSONHelpCompatibilityAndNoticeRender(t *testing.T) {
	bin := buildTestBinary(t, "v1.1.0")
	home := evalTempDir(t)
	env := testEnv(home, "", "")
	// --json subcommand --help keeps v0.3.0 JSON usage_error/2 behavior.
	for _, cmd := range []string{"init", "check", "update"} {
		stdout, stderr, code := runTestBinary(t, bin, []string{"--json", cmd, "--help"}, home, env)
		if code != 2 || stderr != "" {
			t.Fatalf("--json %s --help: code=%d stderr=%q stdout=%q", cmd, code, stderr, stdout)
		}
		if strings.Count(strings.TrimSpace(stdout), "\n") != 0 {
			t.Fatalf("--json %s --help must be a single JSON line: %q", cmd, stdout)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
			t.Fatalf("--json %s --help invalid JSON: %v %q", cmd, err, stdout)
		}
		if doc["schema"] != float64(1) || doc["command"] != cmd || doc["status"] != "incomplete" ||
			doc["exit"] != float64(2) {
			t.Fatalf("--json %s --help JSON fields wrong: %v", cmd, doc)
		}
		reasons, _ := doc["reasons"].([]any)
		if len(reasons) != 1 || reasons[0] != "usage_error" {
			t.Fatalf("--json %s --help reasons wrong: %v", cmd, doc)
		}
	}
	// Baseline text-help routing for --json --help and help init --json.
	for _, args := range [][]string{{"--json", "--help"}, {"help", "init", "--json"}} {
		stdout, stderr, code := runTestBinary(t, bin, args, home, env)
		if code != 0 || stderr != "" || !strings.Contains(stdout, "Usage:") || strings.HasPrefix(strings.TrimSpace(stdout), "{") {
			t.Fatalf("%v should keep text root help/0 behavior: code=%d out=%q err=%q", args, code, stdout, stderr)
		}
	}
	// Human subcommand help (non-JSON) returns 0 with subcommand content.
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"init", "--help"}, []string{"init", "gofmt", "--apply"}},
		{[]string{"check", "--help"}, []string{"check", "gofmt -l", "Exit codes"}},
		{[]string{"update", "--help"}, []string{"update", "checksums"}},
		{[]string{"help", "init"}, []string{"init", "gofmt"}},
		{[]string{"help", "check"}, []string{"check", "Exit codes"}},
		{[]string{"help", "update"}, []string{"update", "checksums"}},
	} {
		stdout, stderr, code := runTestBinary(t, bin, tc.args, home, env)
		if code != 0 || stderr != "" {
			t.Fatalf("%v human help wrong: code=%d err=%q out=%q", tc.args, code, stderr, stdout)
		}
		for _, w := range tc.want {
			if !strings.Contains(stdout, w) {
				t.Fatalf("%v human help missing %q: %s", tc.args, w, stdout)
			}
		}
	}
	// Notice rendering for no-change incremental check.
	noticeText := "无增量变化，未执行任何检查（no incremental changes; no checks executed）；首次完整体检请运行 xmochi check --full"
	rendered := renderCheck(core.CheckOutput{Schema: 1, Command: "check", Run: "r1", Status: "pass", Exit: 0, Reasons: []string{}, Notice: noticeText})
	if !strings.Contains(rendered, "notice:") || !strings.Contains(rendered, "xmochi check --full") {
		t.Fatalf("renderCheck should render no-increment notice: %s", rendered)
	}
}

func TestCLIExternalJSONNoticeNoIncrement(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell/git fixture")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git required")
	}
	bin := buildTestBinary(t, "v1.1.0")
	home := evalTempDir(t)
	env := testEnv(home, "", "")
	xdgCfg := filepath.Join(home, "xdgcfg")
	xdgCache := filepath.Join(home, "xdgcache")
	env = append(env, "XDG_CONFIG_HOME="+xdgCfg, "XDG_CACHE_HOME="+xdgCache)
	root := filepath.Join(home, "proj")
	writeTestFileCLI := func(rel, data string, perm os.FileMode) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), perm); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, perm); err != nil {
			t.Fatal(err)
		}
	}
	marker := filepath.Join(home, "executed.marker")
	writeTestFileCLI("src/a.txt", "hello\n", 0o644)
	writeTestFileCLI("rules/rule.md", "# rule\n", 0o644)
	script := "#!/bin/sh\necho executed >> " + marker + "\nprintf '%s\\n' '{\"schema\":1,\"complete\":true,\"analysis\":\"Text\",\"rule\":\"demo\",\"version\":\"1\",\"tool\":\"demo@1\",\"environment\":[],\"covered\":[\"src/a.txt\"],\"total\":0,\"findings\":[],\"metrics\":[]}'\n"
	writeTestFileCLI("tools/check.sh", script, 0o755)
	ruleDigest := sha256.Sum256([]byte("# rule\n"))
	ruleHex := hex.EncodeToString(ruleDigest[:])
	cfg := map[string]any{
		"schema": 1, "project": "demo", "target": "HEAD",
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
		"checks": []any{map[string]any{
			"id": "a", "module": "root", "analysis": "Text", "rule": "demo", "version": "1",
			"source": "rules/rule.md", "required": true, "scope": []any{"src"},
			"argv": []any{"/bin/sh", "tools/check.sh"}, "inputs": []any{"tools/check.sh"},
			"report": "json-v1", "tests": false, "findingExits": []any{}, "severity": "error", "timeoutSeconds": 30,
		}},
	}
	cb, _ := json.MarshalIndent(cfg, "", "  ")
	writeTestFileCLI(".xmochi/project.json", string(cb)+"\n", 0o644)
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	var state string
	if runtime.GOOS == "darwin" {
		state = filepath.Join(home, "Library", "Application Support", "xmochi")
	} else {
		state = filepath.Join(xdgCfg, "xmochi")
	}
	if err := os.MkdirAll(filepath.Join(state, "registry", "demo"), 0o700); err != nil {
		t.Fatal(err)
	}
	trust := map[string]any{
		"schema": 1,
		"projects": map[string]any{"demo": map[string]any{
			"root": realRoot, "producer": "local-runner", "profile": "p", "identityVersion": "1",
			"checks": map[string]any{"a": map[string]any{
				"argv": []any{"/bin/sh", "tools/check.sh"}, "tool": "demo@1", "adapter": "json@1", "ruleDigest": ruleHex,
			}},
		}},
	}
	tb, _ := json.MarshalIndent(trust, "", "  ")
	if err := os.WriteFile(filepath.Join(state, "trust.json"), append(tb, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	reg := `{"schema":1,"project":"demo","producer":"local-runner","generation":1,"enabled":true,"checks":["a"],"profile":"p","maxAgeSeconds":3600,"revokedRuns":[]}` + "\n"
	if err := os.WriteFile(filepath.Join(state, "registry", "demo", "local-runner.json"), []byte(reg), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "--template="}, {"config", "user.name", "t"}, {"config", "user.email", "t@example.invalid"}, {"add", "-A"}, {"commit", "-q", "-m", "fixture"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	// External binary JSON stdout must contain a single object with notice.
	// Delay the update check via env and clear state/cache isolation.
	env = append(env, "XMOCHI_NO_UPDATE_CHECK=1")
	stdout, stderr, code := runTestBinary(t, bin, []string{"--json", "check"}, root, env)
	if code != 0 || stderr != "" {
		t.Fatalf("--json check no-increment: code=%d stderr=%q stdout=%q", code, stderr, stdout)
	}
	if strings.Count(strings.TrimSpace(stdout), "\n") != 0 {
		t.Fatalf("--json check must emit one JSON object: %q", stdout)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("stdout is not valid JSON: %v %q", err, stdout)
	}
	notice, _ := doc["notice"].(string)
	if !strings.Contains(notice, "无增量变化") || !strings.Contains(notice, "未执行") || !strings.Contains(notice, "xmochi check --full") {
		t.Fatalf("external JSON stdout missing no-increment notice field: %v", doc)
	}
	for _, k := range []string{"schema", "command", "run", "project", "status", "exit", "reasons", "scope", "snapshot", "baseline", "remote", "items"} {
		if _, ok := doc[k]; !ok {
			t.Fatalf("existing check JSON field %q missing from external stdout: %v", k, doc)
		}
	}
	items, _ := doc["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("expected one item: %v", doc)
	}
	it := items[0].(map[string]any)
	if it["state"] != "not_applicable" || it["source"] != "none" {
		t.Fatalf("no-increment item must be not_applicable/none: %v", it)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("no-increment check must not execute tool")
	}
	// Text output also renders the notice.
	tOut, tErr, tCode := runTestBinary(t, bin, []string{"check"}, root, env)
	if tCode != 0 || tErr != "" || !strings.Contains(tOut, "无增量变化") || !strings.Contains(tOut, "xmochi check --full") {
		t.Fatalf("text no-increment check missing notice: code=%d out=%q err=%q", tCode, tOut, tErr)
	}
}
