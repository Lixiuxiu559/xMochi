//go:build linux

package uninstall

import (
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

func linuxRenameat2Number() uintptr {
	switch runtime.GOARCH {
	case "amd64":
		return 316
	case "arm64":
		return 276
	case "386":
		return 353
	case "arm":
		return 382
	default:
		return 0
	}
}

// renameNoReplace atomically renames oldpath to newpath on Linux without
// replacing an existing destination (renameat2 RENAME_NOREPLACE).
func renameNoReplace(oldpath, newpath string) error {
	sysno := linuxRenameat2Number()
	if sysno == 0 {
		if _, err := os.Lstat(newpath); err == nil {
			return os.ErrExist
		} else if !os.IsNotExist(err) {
			return err
		}
		return os.Rename(oldpath, newpath)
	}
	p1, err := syscall.BytePtrFromString(oldpath)
	if err != nil {
		return err
	}
	p2, err := syscall.BytePtrFromString(newpath)
	if err != nil {
		return err
	}
	atFdcwd := ^uintptr(99) // -100 as two's complement
	_, _, errno := syscall.Syscall6(sysno, atFdcwd, uintptr(unsafe.Pointer(p1)), atFdcwd, uintptr(unsafe.Pointer(p2)), 1 /*RENAME_NOREPLACE*/, 0)
	if errno != 0 {
		if errno == syscall.EEXIST {
			return os.ErrExist
		}
		return errno
	}
	return nil
}
