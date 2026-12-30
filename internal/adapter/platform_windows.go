//go:build windows

package adapter

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Lixiuxiu559/xMochi/internal/winapi"
)

var errLockBusy = errors.New("lock busy")

func isLinkOrReparse(fi os.FileInfo) bool {
	return winapi.IsReparseOrSymlink(fi)
}

func openReadNoFollow(path string) (*os.File, error) {
	f, err := winapi.OpenReadNoFollow(path)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, xerr("unsafe_link", "refusing to follow symlink")
		}
		return nil, err
	}
	return f, nil
}

func writeExclusiveOpen(path string, perm os.FileMode) (*os.File, error) {
	return winapi.OpenCreateExclusive(path, perm)
}

func openLockFile(path string) (*os.File, error) {
	f, err := winapi.OpenLockFile(path)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, xerr("unsafe_link", "lock path is a symlink")
		}
		return nil, err
	}
	return f, nil
}

func lockExclusiveNoWait(f *os.File) error {
	if err := winapi.LockExclusiveNoWait(f); err != nil {
		if errors.Is(err, winapi.ErrLockBusy) {
			return errLockBusy
		}
		return err
	}
	return nil
}

func lockSharedNoWait(f *os.File) error {
	if err := winapi.LockSharedNoWait(f); err != nil {
		if errors.Is(err, winapi.ErrLockBusy) {
			return errLockBusy
		}
		return err
	}
	return nil
}

func unlockFile(f *os.File) error {
	return winapi.Unlock(f)
}

func renameReplace(oldpath, newpath string) error {
	return winapi.RenameReplace(oldpath, newpath)
}

func syncDir(dir string) error {
	return winapi.SyncDir(dir)
}

func protectDirPlatform(path string, perm os.FileMode, created, tighten bool) error {
	if tighten {
		if err := winapi.TightenUserOnlyACL(path); err != nil {
			// Fall back to verifying the inherited ACL when tightening is not
			// permitted (for example a read-only file system).
			if cerr := winapi.CheckUserOnlyACL(path); cerr != nil {
				return xerr("untrusted_source", "state directory ACL is not user-only: "+cerr.Error())
			}
			return nil
		}
	}
	if err := winapi.CheckUserOnlyACL(path); err != nil {
		return xerr("untrusted_source", "state directory ACL verification failed: "+err.Error())
	}
	return nil
}

func checkProtectedPathPlatform(path string, fi os.FileInfo) error {
	if err := winapi.CheckUserOnlyACL(path); err != nil {
		if errors.Is(err, winapi.ErrUnsafeACL) {
			return xerr("untrusted_source", err.Error())
		}
		return err
	}
	return nil
}

func hasExecutablePermission(fi os.FileInfo) bool {
	return fi != nil && !fi.IsDir() && !winapi.IsReparseOrSymlink(fi)
}

func openRootEntryNoBlock(root *os.Root, name string) (*os.File, error) {
	// os.Root on Windows opens with O_NOFOLLOW_ANY semantics already; the
	// blocking flag is POSIX-specific.
	return root.OpenFile(name, os.O_RDONLY, 0)
}

func isUnsafeLinkError(err error) bool {
	return err != nil && (errors.Is(err, syscall.ELOOP) || strings.Contains(err.Error(), "escapes from parent"))
}

func fileSnapshotMode(rel string, fi os.FileInfo) string {
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".exe", ".com", ".bat", ".cmd":
		return "100755"
	}
	return "100644"
}

func checkOwnerOnlyFilePlatform(path string, fi os.FileInfo) error {
	if fi == nil || fi.IsDir() {
		return xerr("invalid_file", "protected file is not a regular file")
	}
	if err := winapi.CheckUserOnlyReadACL(path); err != nil {
		return xerr("untrusted_source", "credential file ACL allows untrusted reads: "+err.Error())
	}
	return nil
}

func fileSystemIdentity(fi os.FileInfo) (string, string) {
	return "", ""
}

func directoryIdentityKey(path string, fi os.FileInfo) string {
	if fi == nil {
		return ""
	}
	return path
}
