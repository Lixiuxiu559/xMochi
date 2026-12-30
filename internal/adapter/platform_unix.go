//go:build !windows

package adapter

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
)

var errLockBusy = errors.New("lock busy")

func isLinkOrReparse(fi os.FileInfo) bool {
	return fi != nil && fi.Mode()&os.ModeSymlink != 0
}

func openReadNoFollow(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, xerr("unsafe_link", "refusing to follow symlink")
		}
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}

func writeExclusiveOpen(path string, perm os.FileMode) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW, uint32(perm.Perm()))
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}

func openLockFile(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_CREAT|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, xerr("unsafe_link", "lock path is a symlink")
		}
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}

func lockExclusiveNoWait(f *os.File) error {
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return errLockBusy
		}
		return err
	}
	return nil
}

func lockSharedNoWait(f *os.File) error {
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return errLockBusy
		}
		return err
	}
	return nil
}

func unlockFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}

func renameReplace(oldpath, newpath string) error {
	return os.Rename(oldpath, newpath)
}

func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func protectDirPlatform(path string, perm os.FileMode, created, tighten bool) error {
	return nil
}

func checkProtectedPathPlatform(path string, fi os.FileInfo) error {
	if fi.Mode().Perm()&0o022 != 0 {
		return xerr("untrusted_source", "protected path is group/other writable")
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		if int(st.Uid) != os.Getuid() {
			return xerr("untrusted_source", "protected path owner mismatch")
		}
	}
	return nil
}

func hasExecutablePermission(fi os.FileInfo) bool {
	return fi != nil && !fi.IsDir() && fi.Mode().Perm()&0o111 != 0
}

func checkOwnerOnlyFilePlatform(_ string, fi os.FileInfo) error {
	if fi == nil || fi.Mode().Perm()&0o077 != 0 {
		return xerr("untrusted_source", "protected file must not be accessible by group or others")
	}
	return nil
}

func openRootEntryNoBlock(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}

func isUnsafeLinkError(err error) bool {
	return err != nil && (errors.Is(err, syscall.ELOOP) || strings.Contains(err.Error(), "escapes from parent"))
}

func fileSnapshotMode(rel string, fi os.FileInfo) string {
	if fi != nil && fi.Mode().Perm()&0o111 != 0 {
		return "100755"
	}
	return "100644"
}

func fileSystemIdentity(fi os.FileInfo) (string, string) {
	if fi == nil {
		return "", ""
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return fmt.Sprintf("%d", st.Dev), fmt.Sprintf("%d", st.Ino)
	}
	return "", ""
}

func directoryIdentityKey(_ string, fi os.FileInfo) string {
	if fi == nil {
		return ""
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return fmt.Sprintf("%d:%d", st.Dev, st.Ino)
	}
	return ""
}
