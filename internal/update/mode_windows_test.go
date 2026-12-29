//go:build windows

package update

import (
	"os"
	"testing"

	"github.com/Lixiuxiu559/xMochi/internal/winapi"
)

func fileModeEquals(fi os.FileInfo, mode os.FileMode) bool {
	return fi != nil && fi.Mode().IsRegular()
}

func assertPrivatePathMode(t *testing.T, path string, unixMode os.FileMode) {
	t.Helper()
	if err := winapi.CheckUserOnlyACL(path); err != nil {
		t.Fatalf("%s ACL is not user-only: %v", path, err)
	}
}
