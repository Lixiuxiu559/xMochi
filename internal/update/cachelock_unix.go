//go:build darwin || linux

package update

import (
	"os"
	"path/filepath"
	"syscall"
)

const checkLockFileName = "update-check.lock"

// acquireCheckLock takes a non-blocking exclusive file lock inside the user
// cache directory for the automatic update check. It mirrors the existing
// state-directory lock style (O_NOFOLLOW + non-blocking flock) and returns
// false on any error or contention so callers can silently skip.
func acquireCheckLock(cacheDir string) (func(), bool) {
	if cacheDir == "" {
		return nil, false
	}
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return nil, false
	}
	fi, err := os.Lstat(cacheDir)
	if err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return nil, false
	}
	if err := os.Chmod(cacheDir, 0o700); err != nil {
		return nil, false
	}
	lockPath := filepath.Join(cacheDir, checkLockFileName)
	if fi, err := os.Lstat(lockPath); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			return nil, false
		}
	} else if !os.IsNotExist(err) {
		return nil, false
	}
	fd, err := syscall.Open(lockPath, syscall.O_RDWR|syscall.O_CREAT|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, false
	}
	if err := syscall.Fchmod(fd, 0o600); err != nil {
		_ = syscall.Close(fd)
		return nil, false
	}
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = syscall.Close(fd)
		return nil, false
	}
	return func() {
		_ = syscall.Flock(fd, syscall.LOCK_UN)
		_ = syscall.Close(fd)
	}, true
}
