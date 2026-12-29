package main

import (
	"archive/tar"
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
	"sync"
	"sync/atomic"
	"testing"
)

func buildTestBinary(t *testing.T, version string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "xmochi")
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
	if runtime.GOOS == "windows" {
		t.Skip("Unix rename replacement test")
	}
	bin := buildTestBinary(t, "v1.1.0")
	base := evalTempDir(t)
	home := filepath.Join(base, "home")
	_ = os.MkdirAll(home, 0o700)
	target := filepath.Join(base, "binA", "xmochi")
	other := filepath.Join(base, "binB", "xmochi")
	for _, p := range []string{target, other} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(bin)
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
	newData := []byte("#!/bin/sh\necho replaced\n")
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "xmochi", Mode: 0o755, Size: int64(len(newData)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(newData); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = gz.Close()
	assetName := "xmochi_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
	sum := sha256.Sum256(archive.Bytes())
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
			_, _ = w.Write(archive.Bytes())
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
		t.Fatalf("running executable not replaced: %q %v", got, err)
	}
	fi, err := os.Lstat(target)
	if err != nil || fi.Mode().Perm()&0o111 == 0 {
		t.Fatalf("updated executable missing execute permission: %v %v", fi.Mode(), err)
	}
	otherBytes, _ := os.ReadFile(other)
	origBytes, _ := os.ReadFile(bin)
	if !bytes.Equal(otherBytes, origBytes) {
		t.Fatal("unrelated copy was modified")
	}
	mu.Lock()
	mh := metadataHits
	mu.Unlock()
	if mh != 1 {
		t.Fatalf("explicit update should query metadata once and skip auto check, got %d", mh)
	}
	entries, _ := os.ReadDir(filepath.Dir(target))
	if len(entries) != 1 || entries[0].Name() != "xmochi" {
		t.Fatalf("leftover files beside updated executable: %v", entries)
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
	if runtime.GOOS == "windows" {
		t.Skip("Unix rename replacement test")
	}
	bin := buildTestBinary(t, "v1.1.0")
	base := evalTempDir(t)
	home := filepath.Join(base, "home")
	if err := os.MkdirAll(filepath.Join(home, "Library"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Block both macOS and Linux user cache roots with regular files.
	if err := os.WriteFile(filepath.Join(home, "Library", "Caches"), []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".cache"), []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(base, "binA", "xmochi")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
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
	newData := []byte("#!/bin/sh\necho updated\n")
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "xmochi", Mode: 0o755, Size: int64(len(newData)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(newData); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = gz.Close()
	assetName := "xmochi_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
	sum := sha256.Sum256(archive.Bytes())
	assetSum := hex.EncodeToString(sum[:])
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			_, _ = w.Write([]byte(`{"tag_name":"v1.2.0","draft":false,"prerelease":false}`))
		case "/download/v1.2.0/checksums.txt":
			fmt.Fprintf(w, "%s  %s\n", assetSum, assetName)
		case "/download/v1.2.0/" + assetName:
			_, _ = w.Write(archive.Bytes())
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
		t.Fatalf("target not updated under blocked auto cache: %q %v", got, err)
	}
	for _, blocked := range []string{filepath.Join(home, "Library", "Caches"), filepath.Join(home, ".cache")} {
		fi, err := os.Lstat(blocked)
		if err != nil || !fi.Mode().IsRegular() {
			t.Fatalf("explicit update touched auto cache blocker %s: %v %v", blocked, fi, err)
		}
	}
}
