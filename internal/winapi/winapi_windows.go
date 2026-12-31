//go:build windows

// Package winapi centralizes the small set of Windows API calls used by the
// state directory, process boundary, updater and terminal checks so that the
// rest of the tree can stay portable and standard-library only.
package winapi

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// ErrLockBusy reports a non-blocking lock conflict.
var ErrLockBusy = errors.New("lock busy")

const (
	fileFlagOpenReparsePoint = 0x00200000
	fileFlagBackupSemantics  = 0x02000000
	fileReadAttributes       = 0x00000080
	deleteAccess             = 0x00010000
	fileDispositionInfoEx    = 21
	fileDispositionDelete    = 0x00000001
	fileDispositionPosix     = 0x00000002
	fileDispositionIgnoreRO  = 0x00000010
	fileAttributeReparse     = 0x00000400
	fileAttributeDirectory   = 0x00000010
	fileAttributeNormal      = 0x00000080
	fileShareReadWriteDelete = 0x00000007
	genericRead              = 0x80000000
	genericWrite             = 0x40000000
	createNew                = 1
	openAlways               = 4
	lockfileExclusiveLock    = 0x00000002
	lockfileFailImmediately  = 0x00000001
	errorAccessDenied        = syscall.Errno(5)
	errorSharingViolation    = syscall.Errno(32)
	errorLockViolation       = syscall.Errno(33)
	daclSecurityInformation  = 0x00000004
	ownerSecurityInformation = 0x00000001
	protectedDaclInformation = 0x80000000
	seFileObject             = 1
	sddlRevision1            = 1
)

var (
	modKernel32               = syscall.NewLazyDLL("kernel32.dll")
	modAdvapi32               = syscall.NewLazyDLL("advapi32.dll")
	procLockFileEx            = modKernel32.NewProc("LockFileEx")
	procUnlockFileEx          = modKernel32.NewProc("UnlockFileEx")
	procGetNamedSecurityInfoW = modAdvapi32.NewProc("GetNamedSecurityInfoW")
	procSetNamedSecurityInfoW = modAdvapi32.NewProc("SetNamedSecurityInfoW")
	procGetSecurityDescriptor = modAdvapi32.NewProc("GetSecurityDescriptorDacl")
	procGetSecurityOwner      = modAdvapi32.NewProc("GetSecurityDescriptorOwner")
	procConvertSDDLToSD       = modAdvapi32.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	procSetFileInfoByHandle   = modKernel32.NewProc("SetFileInformationByHandle")
	procMoveFileExW           = modKernel32.NewProc("MoveFileExW")
)

// OpenReadNoFollow opens an existing regular file without following a final
// symlink or reparse point.
func OpenReadNoFollow(path string) (*os.File, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, genericRead, fileShareReadWriteDelete, nil, 3 /*OPEN_EXISTING*/, fileAttributeNormal|fileFlagOpenReparsePoint, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	if err := verifyRegularHandle(h, path); err != nil {
		syscall.CloseHandle(h)
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

// OpenDeleteNoFollow opens an existing regular file with DELETE and read
// access, without following a final symlink or reparse point. The returned
// handle can be used to bind deletion to the exact file object.
func OpenDeleteNoFollow(path string) (*os.File, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, deleteAccess|genericRead, fileShareReadWriteDelete, nil, 3 /*OPEN_EXISTING*/, fileAttributeNormal|fileFlagOpenReparsePoint, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	if err := verifyRegularHandle(h, path); err != nil {
		syscall.CloseHandle(h)
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

// PreflightDeleteNoFollow verifies that the current process can open the path
// with DELETE access without following a reparse point. It is read-only and
// does not change the file.
func PreflightDeleteNoFollow(path string) error {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := syscall.CreateFile(p, deleteAccess, fileShareReadWriteDelete, nil, 3 /*OPEN_EXISTING*/, fileAttributeNormal|fileFlagOpenReparsePoint, 0)
	if err != nil {
		return &os.PathError{Op: "open", Path: path, Err: err}
	}
	defer syscall.CloseHandle(h)
	return verifyRegularHandle(h, path)
}

type fileDispositionInfoExData struct {
	Flags uint32
}

// MarkDeleteOnClose marks the exact file object behind handle for deletion
// when its last handle (including a running image section) closes. The
// read-only attribute is ignored without changing shared file attributes.
func MarkDeleteOnClose(handle syscall.Handle, ignoreReadOnly bool) error {
	flags := uint32(fileDispositionDelete | fileDispositionPosix)
	if ignoreReadOnly {
		flags |= fileDispositionIgnoreRO
	}
	info := fileDispositionInfoExData{Flags: flags}
	r1, _, callErr := procSetFileInfoByHandle.Call(uintptr(handle), uintptr(fileDispositionInfoEx), uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
	if r1 == 0 {
		if callErr == nil || callErr == syscall.Errno(0) {
			callErr = syscall.EINVAL
		}
		return callErr
	}
	return nil
}

// SetHandleInheritable marks a handle inheritable by child processes.
func SetHandleInheritable(handle syscall.Handle) error {
	return syscall.SetHandleInformation(handle, syscall.HANDLE_FLAG_INHERIT, syscall.HANDLE_FLAG_INHERIT)
}

// FileIdentityByHandle returns a stable volume/file-index identity string for
// an open file or directory handle.
func FileIdentityByHandle(handle syscall.Handle) string {
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(handle, &info); err != nil {
		return ""
	}
	return fmt.Sprintf("vol:%08x:idx:%08x%08x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow)
}

// PathFileIdentity returns the volume/file-index identity of an existing path
// without following a final reparse point. Empty string means unavailable.
func PathFileIdentity(path string) string {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	h, err := syscall.CreateFile(p, fileReadAttributes, fileShareReadWriteDelete, nil, 3 /*OPEN_EXISTING*/, fileFlagOpenReparsePoint|fileFlagBackupSemantics, 0)
	if err != nil {
		return ""
	}
	defer syscall.CloseHandle(h)
	return FileIdentityByHandle(h)
}

// OpenDeleteMetadataNoFollow opens an existing regular file with DELETE and
// attribute-read access only (no read-data access), without following links.
func OpenDeleteMetadataNoFollow(path string) (*os.File, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, deleteAccess|fileReadAttributes, fileShareReadWriteDelete, nil, 3 /*OPEN_EXISTING*/, fileAttributeNormal|fileFlagOpenReparsePoint, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	if err := verifyRegularHandle(h, path); err != nil {
		syscall.CloseHandle(h)
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

// OpenDeleteDirectoryNoFollow opens an existing directory with DELETE and
// attribute access without following a final reparse point. It does not read
// directory children or change attributes.
func OpenDeleteDirectoryNoFollow(path string) (*os.File, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, deleteAccess|fileReadAttributes, fileShareReadWriteDelete, nil, 3 /*OPEN_EXISTING*/, fileAttributeNormal|fileFlagOpenReparsePoint|fileFlagBackupSemantics, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(h, &info); err != nil {
		syscall.CloseHandle(h)
		return nil, err
	}
	if info.FileAttributes&fileAttributeDirectory == 0 {
		syscall.CloseHandle(h)
		return nil, &os.PathError{Op: "open", Path: path, Err: syscall.ENOTDIR}
	}
	if info.FileAttributes&fileAttributeReparse != 0 {
		syscall.CloseHandle(h)
		return nil, &os.PathError{Op: "open", Path: path, Err: syscall.ELOOP}
	}
	return os.NewFile(uintptr(h), path), nil
}

// MoveFileNoReplace atomically renames oldpath to newpath without replacing an
// existing destination (MoveFileExW without MOVEFILE_REPLACE_EXISTING).
func MoveFileNoReplace(oldpath, newpath string) error {
	p1, err := syscall.UTF16PtrFromString(oldpath)
	if err != nil {
		return err
	}
	p2, err := syscall.UTF16PtrFromString(newpath)
	if err != nil {
		return err
	}
	r1, _, callErr := procMoveFileExW.Call(uintptr(unsafe.Pointer(p1)), uintptr(unsafe.Pointer(p2)), 0)
	if r1 == 0 {
		if callErr == nil || callErr == syscall.Errno(0) {
			callErr = syscall.EINVAL
		}
		return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: callErr}
	}
	return nil
}

// OpenCreateExclusive creates a new regular file, failing if the path exists.
func OpenCreateExclusive(path string, perm os.FileMode) (*os.File, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	attrs := uint32(fileAttributeNormal | fileFlagOpenReparsePoint)
	if perm.Perm()&0o200 == 0 {
		attrs |= syscall.FILE_ATTRIBUTE_READONLY
	}
	h, err := syscall.CreateFile(p, genericWrite|genericRead, fileShareReadWriteDelete, nil, createNew, attrs, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	if err := verifyRegularHandle(h, path); err != nil {
		syscall.CloseHandle(h)
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

// OpenLockFile opens or creates a lock file and rejects reparse points and
// directories before any lock is attempted.
func OpenLockFile(path string) (*os.File, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, genericRead|genericWrite, fileShareReadWriteDelete, nil, openAlways, fileAttributeNormal|fileFlagOpenReparsePoint, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	if err := verifyRegularHandle(h, path); err != nil {
		syscall.CloseHandle(h)
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

func verifyRegularHandle(h syscall.Handle, path string) error {
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(h, &info); err != nil {
		return err
	}
	if info.FileAttributes&fileAttributeDirectory != 0 {
		return &os.PathError{Op: "open", Path: path, Err: syscall.EISDIR}
	}
	if info.FileAttributes&fileAttributeReparse != 0 {
		return &os.PathError{Op: "open", Path: path, Err: syscall.ELOOP}
	}
	return nil
}

// LockExclusiveNoWait takes a non-blocking exclusive byte-range lock on the
// file handle. It returns ErrLockBusy when another handle holds the lock.
func LockExclusiveNoWait(f *os.File) error {
	h := syscall.Handle(f.Fd())
	var ov syscall.Overlapped
	r1, _, callErr := procLockFileEx.Call(uintptr(h), lockfileExclusiveLock|lockfileFailImmediately, 0, 1, 0, uintptr(unsafe.Pointer(&ov)))
	if r1 == 0 {
		if errno, ok := callErr.(syscall.Errno); ok {
			if errno == errorLockViolation || errno == errorSharingViolation {
				return ErrLockBusy
			}
		}
		if callErr == nil {
			callErr = syscall.EINVAL
		}
		return callErr
	}
	return nil
}

// LockSharedNoWait takes a non-blocking shared byte-range lock on the file
// handle. It returns ErrLockBusy when another handle holds an exclusive lock.
func LockSharedNoWait(f *os.File) error {
	h := syscall.Handle(f.Fd())
	var ov syscall.Overlapped
	r1, _, callErr := procLockFileEx.Call(uintptr(h), lockfileFailImmediately, 0, 1, 0, uintptr(unsafe.Pointer(&ov)))
	if r1 == 0 {
		if errno, ok := callErr.(syscall.Errno); ok {
			if errno == errorLockViolation || errno == errorSharingViolation {
				return ErrLockBusy
			}
		}
		if callErr == nil {
			callErr = syscall.EINVAL
		}
		return callErr
	}
	return nil
}

// Unlock releases the byte-range lock held by f.
func Unlock(f *os.File) error {
	h := syscall.Handle(f.Fd())
	var ov syscall.Overlapped
	r1, _, callErr := procUnlockFileEx.Call(uintptr(h), 0, 1, 0, uintptr(unsafe.Pointer(&ov)))
	if r1 == 0 {
		if callErr == nil {
			callErr = syscall.EINVAL
		}
		return callErr
	}
	return nil
}

// RenameReplace atomically renames oldpath over newpath, retrying briefly for
// transient sharing/access violations caused by concurrent readers or scanners.
func RenameReplace(oldpath, newpath string) error {
	var err error
	for i := 0; i < 12; i++ {
		err = os.Rename(oldpath, newpath)
		if err == nil {
			return nil
		}
		if !isTransientRenameError(err) {
			return err
		}
		time.Sleep(15 * time.Millisecond)
	}
	return err
}

func isTransientRenameError(err error) bool {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno == errorAccessDenied || errno == errorSharingViolation || errno == errorLockViolation
	}
	return false
}

// SyncDir is a no-op on Windows; directory metadata is flushed by the
// filesystem when the replacement rename completes.
func SyncDir(string) error { return nil }

// CheckUserOnlyACL reports whether the ACL still restricts writes to the owner
// and privileged system principals. It returns ErrUnsafeACL otherwise.
func CheckUserOnlyACL(path string) error {
	return checkACLPolicy(path, ACLPolicyOptions{RequireOwnerOnlyWrite: true})
}

// CheckUserOnlyReadACL reports whether the ACL additionally prevents any
// untrusted principal from reading the path. It is used only for credential
// records and does not change ordinary protected-path checks.
func CheckUserOnlyReadACL(path string) error {
	return checkACLPolicy(path, ACLPolicyOptions{RequireOwnerOnlyRead: true})
}

func checkACLPolicy(path string, policy ACLPolicyOptions) error {
	info, dacl, aclSize, aceCount, err := readSecurity(path)
	if err != nil {
		return err
	}
	if info.sd != nil {
		defer syscall.LocalFree(syscall.Handle(uintptr(info.sd)))
	}
	if info.ownerSID == nil {
		return fmt.Errorf("%w: missing owner", ErrUnsafeACL)
	}
	ownerStr, err := sidToString(info.ownerSID)
	if err != nil {
		return err
	}
	cur, cerr := user.Current()
	if cerr != nil || cur == nil || !strings.HasPrefix(cur.Uid, "S-") {
		return fmt.Errorf("%w: cannot determine current user SID", ErrUnsafeACL)
	}
	entries, err := readACLEntries(dacl, aclSize, aceCount, policy)
	if err != nil {
		return err
	}
	return EvaluateACLPolicy(ownerStr, cur.Uid, dacl != nil, entries, policy)
}

// knownNonGrantingACE lists ACE types known not to grant access rights, so
// the credential read policy may ignore them like the existing conservative
// model. Callback/compound/object allow variants and unknown types are not in
// this list and are rejected conservatively for credential reads.
func knownNonGrantingACE(aceType uint8) bool {
	switch aceType {
	case 1, // ACCESS_DENIED_ACE_TYPE
		2,  // SYSTEM_AUDIT_ACE_TYPE
		3,  // SYSTEM_ALARM_ACE_TYPE
		6,  // ACCESS_DENIED_OBJECT_ACE_TYPE
		7,  // SYSTEM_AUDIT_OBJECT_ACE_TYPE
		8,  // SYSTEM_ALARM_OBJECT_ACE_TYPE
		10, // ACCESS_DENIED_CALLBACK_ACE_TYPE
		12, // ACCESS_DENIED_CALLBACK_OBJECT_ACE_TYPE
		13, // SYSTEM_AUDIT_CALLBACK_ACE_TYPE
		14, // SYSTEM_ALARM_CALLBACK_ACE_TYPE
		17, // SYSTEM_MANDATORY_LABEL_ACE_TYPE
		18, // SYSTEM_RESOURCE_ATTRIBUTE_ACE_TYPE
		19: // SYSTEM_SCOPED_POLICY_ID_ACE_TYPE
		return true
	}
	return false
}

func readACLEntries(dacl unsafe.Pointer, aclSize uint16, aceCount uint16, policy ACLPolicyOptions) ([]ACLEntry, error) {
	if dacl == nil || aceCount == 0 {
		return nil, nil
	}
	entries := make([]ACLEntry, 0, aceCount)
	aclLen := uintptr(aclSize)
	off := uintptr(8)
	for i := 0; i < int(aceCount); i++ {
		if off+4 > aclLen {
			return nil, fmt.Errorf("%w: malformed DACL", ErrUnsafeACL)
		}
		aceType := *(*uint8)(unsafe.Add(dacl, off))
		aceFlags := *(*uint8)(unsafe.Add(dacl, off+1))
		aceSize := *(*uint16)(unsafe.Add(dacl, off+2))
		if aceSize < 4 || off+uintptr(aceSize) > aclLen {
			return nil, fmt.Errorf("%w: malformed ACE", ErrUnsafeACL)
		}
		var mask uint32
		var sidPtr unsafe.Pointer
		switch aceType {
		case 0, 1: // ACCESS_ALLOWED_ACE / ACCESS_DENIED_ACE
			if aceSize < 12 {
				return nil, fmt.Errorf("%w: malformed ACE", ErrUnsafeACL)
			}
			mask = *(*uint32)(unsafe.Add(dacl, off+4))
			sidPtr = unsafe.Add(dacl, off+8)
		case 5, 6: // ACCESS_ALLOWED_OBJECT_ACE / ACCESS_DENIED_OBJECT_ACE
			if aceSize < 12 {
				return nil, fmt.Errorf("%w: malformed object ACE", ErrUnsafeACL)
			}
			mask = *(*uint32)(unsafe.Add(dacl, off+4))
			flags := *(*uint32)(unsafe.Add(dacl, off+8))
			if policy.RequireOwnerOnlyRead && flags&^uint32(3) != 0 {
				entries = append(entries, ACLEntry{
					UnsafeAllow: true,
					Inherited:   aceFlags&0x10 != 0,
				})
				off += uintptr(aceSize)
				continue
			}
			sidOff := uintptr(12)
			if flags&1 != 0 {
				sidOff += 16
			}
			if flags&2 != 0 {
				sidOff += 16
			}
			if sidOff+8 > uintptr(aceSize) {
				return nil, fmt.Errorf("%w: malformed object ACE", ErrUnsafeACL)
			}
			sidPtr = unsafe.Add(dacl, off+sidOff)
		default:
			if policy.RequireOwnerOnlyRead && !knownNonGrantingACE(aceType) {
				entries = append(entries, ACLEntry{
					UnsafeAllow: true,
					Inherited:   aceFlags&0x10 != 0,
				})
			}
			off += uintptr(aceSize)
			continue
		}
		if aceType == 0 || aceType == 5 {
			needed := (policy.RequireOwnerOnlyWrite && mask&aclWriteMask != 0) ||
				(policy.RequireOwnerOnlyRead && mask&aclReadMask != 0)
			entry := ACLEntry{Allowed: true, Mask: mask, Inherited: aceFlags&0x10 != 0}
			if needed {
				sidStr, serr := sidToString(sidPtr)
				if serr != nil {
					return nil, serr
				}
				entry.SID = sidStr
			}
			entries = append(entries, entry)
		}
		off += uintptr(aceSize)
	}
	return entries, nil
}

type securityInfo struct {
	sd       unsafe.Pointer
	ownerSID unsafe.Pointer
}

func readSecurity(path string) (securityInfo, unsafe.Pointer, uint16, uint16, error) {
	var info securityInfo
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return info, nil, 0, 0, err
	}
	var dacl unsafe.Pointer
	var sd unsafe.Pointer
	var ownerSID unsafe.Pointer
	r1, _, callErr := procGetNamedSecurityInfoW.Call(
		uintptr(unsafe.Pointer(p)), seFileObject, daclSecurityInformation|ownerSecurityInformation,
		uintptr(unsafe.Pointer(&ownerSID)), 0, uintptr(unsafe.Pointer(&dacl)), 0, uintptr(unsafe.Pointer(&sd)))
	if r1 != 0 {
		if callErr == nil {
			callErr = syscall.Errno(r1)
		}
		return info, nil, 0, 0, callErr
	}
	info.sd = sd
	var present int32
	var defaulted int32
	if ownerSID == nil {
		r1, _, callErr = procGetSecurityOwner.Call(uintptr(sd), uintptr(unsafe.Pointer(&ownerSID)), uintptr(unsafe.Pointer(&defaulted)))
		if r1 == 0 {
			syscall.LocalFree(syscall.Handle(uintptr(sd)))
			if callErr == nil {
				callErr = syscall.EINVAL
			}
			return info, nil, 0, 0, callErr
		}
	}
	info.ownerSID = ownerSID
	var daclPtr unsafe.Pointer
	r1, _, callErr = procGetSecurityDescriptor.Call(uintptr(sd), uintptr(unsafe.Pointer(&present)), uintptr(unsafe.Pointer(&daclPtr)), uintptr(unsafe.Pointer(&defaulted)))
	if r1 == 0 {
		syscall.LocalFree(syscall.Handle(uintptr(sd)))
		if callErr == nil {
			callErr = syscall.EINVAL
		}
		return info, nil, 0, 0, callErr
	}
	if present == 0 || daclPtr == nil {
		return info, nil, 0, 0, nil
	}
	aclSize := *(*uint16)(unsafe.Add(daclPtr, 2))
	aceCount := *(*uint16)(unsafe.Add(daclPtr, 4))
	return info, daclPtr, aclSize, aceCount, nil
}

func utf16PtrToString(p *uint16) string {
	if p == nil {
		return ""
	}
	n := 0
	for ptr := unsafe.Pointer(p); *(*uint16)(ptr) != 0; ptr = unsafe.Add(ptr, 2) {
		n++
	}
	return syscall.UTF16ToString(unsafe.Slice(p, n))
}

func sidToString(sid unsafe.Pointer) (string, error) {
	if sid == nil {
		return "", fmt.Errorf("%w: null SID", ErrUnsafeACL)
	}
	var out *uint16
	if err := syscall.ConvertSidToStringSid((*syscall.SID)(sid), &out); err != nil {
		return "", fmt.Errorf("%w: SID conversion failed: %v", ErrUnsafeACL, err)
	}
	defer syscall.LocalFree(syscall.Handle(uintptr(unsafe.Pointer(out))))
	return utf16PtrToString(out), nil
}

// TightenUserOnlyACL replaces the DACL of path with a protected DACL granting
// full control only to the current user, SYSTEM and Administrators.
func TightenUserOnlyACL(path string) error {
	cur, err := user.Current()
	if err != nil || cur == nil || !strings.HasPrefix(cur.Uid, "S-") {
		return errors.New("cannot determine current user SID")
	}
	sddl := fmt.Sprintf("D:P(A;OICI;FA;;;%s)(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)", cur.Uid)
	sddlPtr, err := syscall.UTF16PtrFromString(sddl)
	if err != nil {
		return err
	}
	var sd unsafe.Pointer
	r1, _, callErr := procConvertSDDLToSD.Call(uintptr(unsafe.Pointer(sddlPtr)), sddlRevision1, uintptr(unsafe.Pointer(&sd)), 0)
	if r1 == 0 {
		if callErr == nil {
			callErr = syscall.EINVAL
		}
		return callErr
	}
	defer syscall.LocalFree(syscall.Handle(uintptr(sd)))
	var present int32
	var dacl unsafe.Pointer
	var defaulted int32
	r1, _, callErr = procGetSecurityDescriptor.Call(uintptr(sd), uintptr(unsafe.Pointer(&present)), uintptr(unsafe.Pointer(&dacl)), uintptr(unsafe.Pointer(&defaulted)))
	if r1 == 0 || present == 0 || dacl == nil {
		if callErr == nil {
			callErr = syscall.EINVAL
		}
		return callErr
	}
	pathPtr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	r1, _, callErr = procSetNamedSecurityInfoW.Call(
		uintptr(unsafe.Pointer(pathPtr)), seFileObject,
		daclSecurityInformation|protectedDaclInformation,
		0, 0, uintptr(dacl), 0)
	if r1 != 0 {
		if callErr == nil {
			callErr = syscall.Errno(r1)
		}
		return callErr
	}
	return nil
}

// IsReparseOrSymlink reports whether the Lstat FileInfo describes a symlink
// or any Windows reparse point.
func IsReparseOrSymlink(fi os.FileInfo) bool {
	if fi == nil {
		return false
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return true
	}
	if data, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok {
		return data.FileAttributes&fileAttributeReparse != 0
	}
	return false
}

// ConsoleMode reports whether f is a live console handle (including ConPTY).
func ConsoleMode(f *os.File) bool {
	if f == nil {
		return false
	}
	var mode uint32
	return syscall.GetConsoleMode(syscall.Handle(f.Fd()), &mode) == nil
}
