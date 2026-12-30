//go:build !windows

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIssue551CLIReplaceFailedJSONContract(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission-based replace failure requires non-root")
	}
	oldBin := buildTestBinary(t, "v1.1.0")
	newBin := buildTestBinary(t, "v1.2.0")
	oldData, err := os.ReadFile(oldBin)
	if err != nil {
		t.Fatal(err)
	}
	newData, err := os.ReadFile(newBin)
	if err != nil {
		t.Fatal(err)
	}
	base := evalTempDir(t)
	home := filepath.Join(base, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	targetDir := filepath.Join(base, `bin $UNSET551 with 'single' and "double"`)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(targetDir, testExeName())
	if err := os.WriteFile(target, oldData, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o755); err != nil {
		t.Fatal(err)
	}
	preexistingData := []byte("#!/bin/sh\necho preexisting-551\n")
	preexisting := filepath.Join(targetDir, ".xmochi-old-preexisting")
	if err := os.WriteFile(preexisting, preexistingData, 0o744); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(preexisting, 0o744); err != nil {
		t.Fatal(err)
	}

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

	if err := os.Chmod(targetDir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(targetDir, 0o700) }()

	stdout, stderr, code := runTestBinary(t, target, []string{"--json", "update"}, base, env)
	if code != 2 {
		t.Fatalf("json replace_failed exit=%d want 2; stdout=%q stderr=%q", code, stdout, stderr)
	}
	if stderr != "" {
		t.Fatalf("json mode wrote stderr: %q", stderr)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("update json invalid: %v %q", err, stdout)
	}
	if doc["schema"] != float64(1) || doc["command"] != "update" || doc["status"] != "incomplete" ||
		doc["exit"] != float64(2) || doc["result"] != "failed" ||
		doc["currentVersion"] != "v1.1.0" || doc["latestVersion"] != "v1.2.0" ||
		doc["asset"] != assetName {
		t.Fatalf("replace_failed JSON fields wrong: %v", doc)
	}
	reasons, _ := doc["reasons"].([]any)
	if len(reasons) != 1 || reasons[0] != "replace_failed" {
		t.Fatalf("replace_failed reasons wrong: %v", doc["reasons"])
	}
	message, _ := doc["message"].(string)
	if !strings.Contains(message, "permission denied") && !strings.Contains(message, "replace") {
		t.Fatalf("replace_failed message missing cause: %q", message)
	}
	for _, absent := range []string{"installedPath", "checksum", "warning"} {
		if _, ok := doc[absent]; ok {
			t.Fatalf("failed JSON unexpectedly contains %s: %v", absent, doc)
		}
	}

	got, err := os.ReadFile(target)
	if err != nil || string(got) != string(oldData) {
		t.Fatalf("target changed on replace_failed: err=%v", err)
	}
	fi, err := os.Lstat(target)
	if err != nil || fi.Mode().Perm() != 0o755 {
		t.Fatalf("target mode changed: fi=%v err=%v", fi, err)
	}
	preGot, err := os.ReadFile(preexisting)
	if err != nil || string(preGot) != string(preexistingData) {
		t.Fatalf("pre-existing backup changed: err=%v content=%q", err, preGot)
	}
	preFi, err := os.Lstat(preexisting)
	if err != nil || preFi.Mode().Perm() != 0o744 {
		t.Fatalf("pre-existing backup mode changed: fi=%v err=%v", preFi, err)
	}
	entries, err := os.ReadDir(targetDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("replace_failed left artifacts: %v", entries)
	}

	stdout, stderr, code = runTestBinary(t, target, []string{"update"}, base, env)
	if code != 2 || stdout != "" {
		t.Fatalf("text replace_failed code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if !strings.HasPrefix(stderr, "update failed [replace_failed]: ") {
		t.Fatalf("text replace_failed stderr wrong: %q", stderr)
	}
}
