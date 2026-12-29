//go:build windows

package app_test

import (
	"syscall"
	"testing"
)

func makeInputsUnreadable(t *testing.T, path string) func() {
	t.Helper()
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatalf("hold exclusive read handle on %s: %v", path, err)
	}
	return func() { _ = syscall.CloseHandle(h) }
}
