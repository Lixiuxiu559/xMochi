//go:build windows

package update

import (
	"os"
	"path/filepath"

	"github.com/Lixiuxiu559/xMochi/internal/winapi"
)

const checkLockFileName = "update-check.lock"

// acquireCheckLock takes a non-blocking exclusive file lock inside the user
// cache directory for the automatic update check. Any error or contention
// returns false so callers silently skip.
func acquireCheckLock(cacheDir string) (func(), bool) {
	if cacheDir == "" {
		return nil, false
	}
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return nil, false
	}
	fi, err := os.Lstat(cacheDir)
	if err != nil || !fi.IsDir() || winapi.IsReparseOrSymlink(fi) {
		return nil, false
	}
	if err := winapi.TightenUserOnlyACL(cacheDir); err != nil {
		if cerr := winapi.CheckUserOnlyACL(cacheDir); cerr != nil {
			return nil, false
		}
	} else if cerr := winapi.CheckUserOnlyACL(cacheDir); cerr != nil {
		return nil, false
	}
	lockPath := filepath.Join(cacheDir, checkLockFileName)
	if fi, err := os.Lstat(lockPath); err == nil {
		if winapi.IsReparseOrSymlink(fi) || !fi.Mode().IsRegular() {
			return nil, false
		}
	} else if !os.IsNotExist(err) {
		return nil, false
	}
	f, err := winapi.OpenLockFile(lockPath)
	if err != nil {
		return nil, false
	}
	if err := winapi.LockExclusiveNoWait(f); err != nil {
		_ = f.Close()
		return nil, false
	}
	return func() {
		_ = winapi.Unlock(f)
		_ = f.Close()
	}, true
}
