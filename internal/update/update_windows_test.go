//go:build windows

package update

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUpdateWindowsHelperSleep(t *testing.T) {
	if os.Getenv("XMOCHI_UPDATE_HELPER") != "1" {
		return
	}
	marker := os.Getenv("XMOCHI_UPDATE_HELPER_FILE")
	if marker != "" {
		_ = os.WriteFile(marker, []byte("ready"), 0o600)
	}
	time.Sleep(30 * time.Second)
}

func TestReplaceExecutableWindowsRunningBinaryLeavesPendingBackup(t *testing.T) {
	base := evalTemp(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(base, "xmochi.exe")
	if err := os.WriteFile(target, data, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(base, "ready.marker")
	cmd := exec.Command(target, "-test.run=TestUpdateWindowsHelperSleep")
	cmd.Env = append(os.Environ(), "XMOCHI_UPDATE_HELPER=1", "XMOCHI_UPDATE_HELPER_FILE="+marker)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start running copy: %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("running helper did not become ready")
		}
		time.Sleep(20 * time.Millisecond)
	}
	newData := []byte("replacement-binary-bytes")
	warning, err := replaceExecutable(target, newData, "windows")
	if err != nil {
		t.Fatalf("replace running executable: %v", err)
	}
	if !strings.Contains(warning, "pending cleanup") {
		t.Fatalf("expected pending cleanup warning, got %q", warning)
	}
	got, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(got, newData) {
		t.Fatalf("target not replaced: %q %v", got, err)
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		t.Fatal(err)
	}
	var backup string
	for _, ent := range entries {
		if strings.HasPrefix(ent.Name(), ".xmochi-old-") {
			backup = filepath.Join(base, ent.Name())
		}
	}
	if backup == "" || !strings.Contains(warning, backup) {
		t.Fatalf("backup file missing or warning mismatch: entries=%v warning=%q", entries, warning)
	}
	_ = cmd.Process.Kill()
	_, _ = cmd.Process.Wait()
	if err := os.Remove(backup); err != nil {
		t.Fatalf("remove backup after process exit: %v", err)
	}
	entries, _ = os.ReadDir(base)
	if len(entries) != 2 { // target and ready marker
		t.Fatalf("unexpected leftover entries: %v", entries)
	}
}
