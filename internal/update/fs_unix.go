//go:build !windows

package update

import (
	"os"
)

func isReparseOrSymlink(fi os.FileInfo) bool {
	return fi != nil && fi.Mode()&os.ModeSymlink != 0
}

func renameReplace(oldpath, newpath string) error {
	return os.Rename(oldpath, newpath)
}

func hasExecutableMode(fi os.FileInfo) bool {
	return fi != nil && !fi.IsDir() && fi.Mode().Perm()&0o111 != 0
}

func executableModeMatches(fi os.FileInfo, oldMode os.FileMode) bool {
	return fi != nil && fi.Mode().IsRegular() && fi.Mode().Perm() == oldMode
}

func removeBackup(path string) error {
	return os.Remove(path)
}
