//go:build windows

package adapter

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestWriteFileAtomicWindowsBusyTargetPreservesOld(t *testing.T) {
	base := canonicalTempBase(t)
	root := filepath.Join(base, "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "state.json")
	old := []byte("old-state\n")
	if _, err := WriteFileAtomic(root, "state.json", old, 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		t.Fatal(err)
	}
	// Hold the target without sharing delete/read/write so rename/replace fails.
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatalf("open exclusive handle: %v", err)
	}
	_, werr := WriteFileAtomic(root, "state.json", []byte("new-state\n"), 0o600)
	syscall.CloseHandle(h)
	if werr == nil {
		t.Fatal("WriteFileAtomic overwrote a busy target")
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != string(old) {
		t.Fatalf("old target not preserved: %q %v", got, err)
	}
	entries, _ := os.ReadDir(root)
	for _, ent := range entries {
		if ent.Name() != "state.json" {
			t.Fatalf("temp file left behind after failed replace: %s", ent.Name())
		}
	}
	if _, err := WriteFileAtomic(root, "state.json", []byte("new-state\n"), 0o600); err != nil {
		t.Fatalf("WriteFileAtomic after target released: %v", err)
	}
	got, err = os.ReadFile(target)
	if err != nil || string(got) != "new-state\n" {
		t.Fatalf("replacement content wrong: %q %v", got, err)
	}
}
