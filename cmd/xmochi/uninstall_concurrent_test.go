package main

import (
	"bytes"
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
	"testing"
	"time"
)

func TestCLIUninstallConcurrentUpdateKeepsNewBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("pty helper not available on Windows")
	}
	f := newCLIUninstallFixture(t)
	newBin := buildTestBinary(t, "v9.9.9")
	newData, err := os.ReadFile(newBin)
	if err != nil {
		t.Fatal(err)
	}
	assetName, archive := makePlatformArchive(t, newData)
	sum := sha256.Sum256(archive)
	assetSum := hex.EncodeToString(sum[:])
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			_, _ = w.Write([]byte(`{"tag_name":"v9.9.9","draft":false,"prerelease":false}`))
		case "/download/v9.9.9/checksums.txt":
			fmt.Fprintf(w, "%s  %s\n", assetSum, assetName)
		case "/download/v9.9.9/" + assetName:
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cmd, err := ptyCommand(f.exe, []string{"uninstall"})
	if err != nil {
		t.Skipf("pty helper unavailable: %v", err)
	}
	cmd.Env = f.env
	cmd.Dir = f.home
	pipe, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	var out syncBuffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(out.String(), "[y/N]") {
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			t.Fatalf("prompt not reached: %q", out.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	updateEnv := append(append([]string{}, f.env...),
		"XMOCHI_UPDATE_API_URL="+srv.URL+"/releases/latest",
		"XMOCHI_RELEASE_DOWNLOAD_BASE_URL="+srv.URL+"/download",
	)
	stdout, stderr, code := runTestBinary(t, f.exe, []string{"--json", "update"}, f.home, updateEnv)
	if code != 0 || stderr != "" {
		_ = cmd.Process.Kill()
		t.Fatalf("concurrent update failed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil || doc["result"] != "updated" {
		_ = cmd.Process.Kill()
		t.Fatalf("concurrent update result wrong: %v %q", err, stdout)
	}
	got, err := os.ReadFile(f.exe)
	if err != nil || !bytes.Equal(got, newData) {
		_ = cmd.Process.Kill()
		t.Fatalf("update did not install new binary: %v", err)
	}
	if _, err := pipe.Write([]byte("y\n")); err != nil {
		t.Fatal(err)
	}
	_ = pipe.Close()
	waitErr := cmd.Wait()
	code = 0
	if waitErr != nil {
		if ee, ok := waitErr.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatal(waitErr)
		}
	}
	if code != 2 || (!strings.Contains(out.String(), "conflict") && !strings.Contains(out.String(), "plan_mismatch")) {
		t.Fatalf("uninstall after concurrent update should conflict exit2: code=%d out=%q", code, out.String())
	}
	got, err = os.ReadFile(f.exe)
	if err != nil || !bytes.Equal(got, newData) {
		t.Fatalf("uninstall deleted or changed new binary: err=%v", err)
	}
	for _, name := range []string{".xmochi-old-sentinel", ".xmochi-update-sentinel", ".xmochi-install-sentinel"} {
		if !existsCLI(filepath.Join(f.install, name)) {
			t.Fatalf("sentinel deleted: %s", name)
		}
	}
}
