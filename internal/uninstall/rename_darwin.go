//go:build darwin

package uninstall

import (
	"os"
	"syscall"
	"unsafe"
)

// renameNoReplace atomically renames oldpath to newpath on macOS without
// replacing an existing destination (renameatx_np RENAME_EXCL).
func renameNoReplace(oldpath, newpath string) error {
	p1, err := syscall.BytePtrFromString(oldpath)
	if err != nil {
		return err
	}
	p2, err := syscall.BytePtrFromString(newpath)
	if err != nil {
		return err
	}
	atFdcwd := ^uintptr(1) // -2 as two's complement
	_, _, errno := syscall.Syscall6(488 /*SYS_renameatx_np*/, atFdcwd, uintptr(unsafe.Pointer(p1)), atFdcwd, uintptr(unsafe.Pointer(p2)), 4 /*RENAME_EXCL*/, 0)
	if errno != 0 {
		if errno == syscall.EEXIST {
			return os.ErrExist
		}
		return errno
	}
	return nil
}
