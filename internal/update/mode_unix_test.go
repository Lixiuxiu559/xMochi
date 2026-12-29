//go:build !windows

package update

import (
	"os"
	"testing"
)

func fileModeEquals(fi os.FileInfo, mode os.FileMode) bool {
	return fi != nil && fi.Mode().Perm() == mode
}

func assertPrivatePathMode(t *testing.T, path string, unixMode os.FileMode) {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("lstat %s: %v", path, err)
	}
	if fi.Mode().Perm() != unixMode {
		t.Fatalf("%s mode = %o, want %o", path, fi.Mode().Perm(), unixMode)
	}
}
