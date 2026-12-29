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
