//go:build windows

package update

import (
	"errors"
	"os"
	"syscall"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/winapi"
)

func isReparseOrSymlink(fi os.FileInfo) bool {
	return winapi.IsReparseOrSymlink(fi)
}

func renameReplace(oldpath, newpath string) error {
	return winapi.RenameReplace(oldpath, newpath)
}

func hasExecutableMode(fi os.FileInfo) bool {
	return fi != nil && !fi.IsDir() && !isReparseOrSymlink(fi)
}

func executableModeMatches(fi os.FileInfo, oldMode os.FileMode) bool {
	if fi == nil || !fi.Mode().IsRegular() || isReparseOrSymlink(fi) {
		return false
	}
	// Windows has no execute bit; preserve the read-only attribute state.
	return (fi.Mode().Perm() & 0o200) == (oldMode & 0o200)
}

func removeBackup(path string) error {
	var err error
	for i := 0; i < 5; i++ {
		err = os.Remove(path)
		if err == nil {
			return nil
		}
		if !isSharingErr(err) {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
	return err
}

func isSharingErr(err error) bool {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno == syscall.Errno(5) || errno == syscall.Errno(32) || errno == syscall.Errno(33)
	}
	return false
}
