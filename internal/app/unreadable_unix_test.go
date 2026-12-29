//go:build !windows

package app_test

import (
	"os"
	"testing"
)

func makeInputsUnreadable(t *testing.T, path string) func() {
	t.Helper()
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	return func() { _ = os.Chmod(path, 0o400) }
}
