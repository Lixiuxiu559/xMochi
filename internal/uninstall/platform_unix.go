//go:build !windows

package uninstall

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func isReparseOrSymlink(fi os.FileInfo) bool {
	return fi != nil && fi.Mode()&os.ModeSymlink != 0
}

func forbiddenComponent(name string) bool {
	return strings.EqualFold(name, ".xmochi")
}

func validatePathPlatform(path string) error {
	if !strings.HasPrefix(path, "/") {
		return core.NewError("invalid_path", "path must be absolute")
	}
	return nil
}

func checkRootSafePlatform(path string, fi os.FileInfo, stateRoot bool) error {
	if fi == nil || isReparseOrSymlink(fi) || !fi.IsDir() {
		return core.NewError("invalid_file", "path is not a safe directory")
	}
	if stateRoot && fi.Mode().Perm()&0o077 != 0 {
		return core.NewError("untrusted_source", "state directory permissions must be owner-only (0700)")
	}
	if !stateRoot && fi.Mode().Perm()&0o022 != 0 {
		return core.NewError("untrusted_source", "cache directory must not be group/other writable")
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		if int(st.Uid) != os.Getuid() {
			return core.NewError("untrusted_source", "directory owner is not the current user")
		}
	}
	return nil
}

func fileIdentity(_ string, fi os.FileInfo) string {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return "dev:" + itoa(uint64(st.Dev)) + ":ino:" + itoa(uint64(st.Ino))
	}
	return ""
}

func nlinkOf(fi os.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink)
	}
	return 0
}

func openReadNoFollow(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, core.NewError("unsafe_link", "refusing to follow symlink")
		}
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}

func renamePath(oldpath, newpath string) error {
	return renameNoReplace(oldpath, newpath)
}

func captureRestoreExpectation(path string) (fileExpectation, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return fileExpectation{}, err
	}
	if isReparseOrSymlink(fi) || !fi.Mode().IsRegular() {
		return fileExpectation{}, core.NewError("invalid_file", "恢复源不是普通文件")
	}
	fp, err := fileFingerprint(path, fi, true)
	if err != nil {
		return fileExpectation{}, err
	}
	digest := ""
	if idx := strings.LastIndex(fp, "|"); idx >= 0 {
		digest = fp[idx+1:]
	}
	id := fileIdentity(path, fi)
	if id == "" {
		return fileExpectation{}, core.NewError("identity_changed", "无法获取恢复源稳定身份")
	}
	return fileExpectation{
		fingerprint: fp, identity: id, digest: digest,
		size: fi.Size(), mtime: fi.ModTime().UnixNano(), mode: fi.Mode().Perm(), info: fi,
	}, nil
}

func verifyRestoreSinglePlatform(path string, expected fileExpectation) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if expected.isDir {
		if isReparseOrSymlink(fi) || !fi.IsDir() {
			return fmt.Errorf("恢复路径不是目录或为链接")
		}
		if expected.identity == "" || fileIdentity(path, fi) != expected.identity {
			return fmt.Errorf("恢复路径目录身份不一致")
		}
		if expected.info != nil && !os.SameFile(expected.info, fi) {
			return fmt.Errorf("恢复路径目录信息不一致")
		}
		if expected.mode != 0 && fi.Mode().Perm() != expected.mode {
			return fmt.Errorf("恢复路径目录模式不一致")
		}
		return nil
	}
	if isReparseOrSymlink(fi) || !fi.Mode().IsRegular() {
		return fmt.Errorf("恢复路径不是普通文件或为链接")
	}
	if expected.identity == "" || fileIdentity(path, fi) != expected.identity {
		return fmt.Errorf("恢复路径对象身份与核准对象不一致")
	}
	if expected.info != nil && !os.SameFile(expected.info, fi) {
		return fmt.Errorf("恢复路径对象信息与核准对象不一致")
	}
	if fi.Mode().Perm() != expected.mode || fi.Size() != expected.size {
		return fmt.Errorf("恢复路径对象模式/大小与核准对象不一致")
	}
	if expected.mtime != 0 && fi.ModTime().UnixNano() != expected.mtime {
		return fmt.Errorf("恢复路径对象 mtime 与核准对象不一致")
	}
	if !expected.metadataOnly && expected.digest != "" {
		digest, herr := hashFileNoFollow(path)
		if herr != nil {
			return fmt.Errorf("恢复路径对象内容不可读或不确定：%w", herr)
		}
		if digest != expected.digest {
			return fmt.Errorf("恢复路径对象内容摘要与核准对象不一致")
		}
	}
	return nil
}

func verifyRestorePairPlatform(src, dst string, expected fileExpectation) error {
	if err := verifyRestoreSinglePlatform(src, expected); err != nil {
		return fmt.Errorf("暂存路径：%w", err)
	}
	if err := verifyRestoreSinglePlatform(dst, expected); err != nil {
		return fmt.Errorf("恢复路径：%w", err)
	}
	return nil
}

func captureIsolatedExpectation(privateRoot *os.Root, privatePath string, metadataOnly bool) (fileExpectation, error) {
	fi, err := privateRoot.Lstat("object")
	if err != nil {
		return fileExpectation{}, err
	}
	if isReparseOrSymlink(fi) {
		return fileExpectation{}, core.NewError("invalid_file", "隔离对象是链接")
	}
	if fi.IsDir() {
		id := fileIdentity(privatePath, fi)
		if id == "" {
			return fileExpectation{}, core.NewError("identity_changed", "隔离目录身份不确定")
		}
		return fileExpectation{isDir: true, identity: id, mode: fi.Mode().Perm(), info: fi}, nil
	}
	if !fi.Mode().IsRegular() {
		return fileExpectation{}, core.NewError("invalid_file", "隔离对象不是普通文件/目录")
	}
	id := fileIdentity(privatePath, fi)
	if id == "" {
		return fileExpectation{}, core.NewError("identity_changed", "隔离对象身份不确定")
	}
	if metadataOnly {
		return fileExpectation{
			metadataOnly: true, fingerprint: entryFingerprint(privatePath, fi),
			identity: id, size: fi.Size(), mtime: fi.ModTime().UnixNano(), mode: fi.Mode().Perm(), info: fi,
		}, nil
	}
	f, err := privateRoot.OpenFile("object", os.O_RDONLY, 0)
	if err != nil {
		return fileExpectation{}, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return fileExpectation{}, err
	}
	if !st.Mode().IsRegular() || !os.SameFile(fi, st) || fileIdentity(privatePath, st) != id {
		f.Close()
		return fileExpectation{}, core.NewError("identity_changed", "隔离对象在读取时身份不一致")
	}
	digest, herr := hashOpenFile(f)
	f.Close()
	if herr != nil {
		return fileExpectation{}, herr
	}
	return fileExpectation{
		fingerprint: fingerprintFromStat(privatePath, st, digest),
		identity:    id, digest: digest, size: st.Size(), mtime: st.ModTime().UnixNano(), mode: st.Mode().Perm(), info: st,
	}, nil
}

func verifyIsolatedExpectationRoot(privateRoot *os.Root, privatePath string, expected fileExpectation) error {
	if expected.isDir {
		fi, err := privateRoot.Lstat("object")
		if err != nil {
			return err
		}
		if isReparseOrSymlink(fi) || !fi.IsDir() {
			return fmt.Errorf("隔离对象不是目录或为链接")
		}
		if expected.identity == "" || fileIdentity(privatePath, fi) != expected.identity {
			return fmt.Errorf("隔离目录身份不一致")
		}
		if expected.info != nil && !os.SameFile(expected.info, fi) {
			return fmt.Errorf("隔离目录信息不一致")
		}
		if expected.mode != 0 && fi.Mode().Perm() != expected.mode {
			return fmt.Errorf("隔离目录模式不一致")
		}
		return nil
	}
	if ok, why := verifyIsolatedFileRoot(privateRoot, privatePath, expected); !ok {
		return fmt.Errorf("%s", why)
	}
	return nil
}

func removeRestoredSourceNoReplace(src, dst string, expected fileExpectation) error {
	if err := verifyRestoreSinglePlatform(dst, expected); err != nil {
		return core.NewError("identity_changed", "恢复目标无法核实为核准对象，保留暂存链接 "+src+"："+err.Error())
	}
	parentDir := filepath.Dir(src)
	iso, err := openPrivateIsolation(parentDir)
	if err != nil {
		return core.NewError("delete_failed", "无法为恢复后的暂存链接创建私有隔离目录，保留 "+src+"："+err.Error())
	}
	privateRoot, privateDir := iso.privateRoot, iso.dirPath
	entryPath := filepath.Join(privateDir, "object")
	if err := renameNoReplace(src, entryPath); err != nil {
		cleanupPath, cerr := closePrivateIsolation(iso)
		if errors.Is(err, os.ErrNotExist) {
			if cleanupPath != "" {
				return core.NewError("delete_failed", "暂存链接已不存在，但私有隔离目录残留于 "+cleanupPath+"："+cerr.Error())
			}
			return nil
		}
		if cleanupPath != "" {
			return core.NewError("delete_failed", "恢复后暂存链接清理隔离失败，原路径未动且保留于 "+src+"；隔离目录残留于 "+cleanupPath+"："+err.Error())
		}
		return core.NewError("delete_failed", "恢复后暂存链接清理隔离失败，原路径未动且保留于 "+src+"："+err.Error())
	}
	verifyErr := verifyIsolatedExpectationRoot(privateRoot, entryPath, expected)
	if verifyErr == nil {
		verifyErr = verifyRestoreSinglePlatform(dst, expected)
	}
	if verifyErr != nil {
		actual, capErr := captureIsolatedExpectation(privateRoot, entryPath, false)
		if BeforeRestoreHook != nil {
			BeforeRestoreHook(src, entryPath)
		}
		msg := "恢复后暂存/恢复路径与核准对象不一致，未删除变化后的对象并保留：" + verifyErr.Error()
		if capErr != nil {
			cleanupPath, cerr := closePrivateIsolation(iso)
			if cleanupPath != "" {
				msg += "；无法捕获替代对象预期（保留于 " + entryPath + "）：" + capErr.Error() + "；私有隔离目录残留于 " + cleanupPath + "：" + cerr.Error()
			}
			return core.NewError("identity_changed", msg)
		}
		restored, rerr := restoreFromPrivate(privateRoot, entryPath, src, actual)
		cleanupPath, cerr := closePrivateIsolation(iso)
		if restored && rerr != nil {
			msg += "；原暂存路径已恢复但隔离对象残留于 " + entryPath + "：" + rerr.Error()
		} else if !restored {
			msg += "；原暂存路径被占用，对象保留于 " + entryPath
		}
		if cleanupPath != "" {
			msg += "；私有隔离目录残留于 " + cleanupPath + "：" + cerr.Error()
		}
		return core.NewError("identity_changed", msg)
	}
	if err := privateRoot.Remove("object"); err != nil {
		cleanupPath, cerr := closePrivateIsolation(iso)
		msg := "恢复后暂存链接按固定目录句柄删除失败，保留于 " + entryPath + "：" + err.Error()
		if cleanupPath != "" {
			msg += "；私有隔离目录残留于 " + cleanupPath + "：" + cerr.Error()
		}
		return core.NewError("delete_failed", msg)
	}
	cleanupPath, cerr := closePrivateIsolation(iso)
	if cleanupPath != "" {
		return core.NewError("delete_failed", "恢复后暂存链接已删除，但私有隔离目录清理失败，保留于 "+cleanupPath+"："+cerr.Error())
	}
	return nil
}

func restoreNoReplace(src, dst string) (bool, error) {
	expected, err := captureRestoreExpectation(src)
	if err != nil {
		return false, core.NewError("identity_changed", "恢复前无法核准备暂存对象身份/元数据，未恢复未删除："+err.Error())
	}
	outcome, rerr := restoreNoReplaceChecked(src, dst, expected)
	return outcome.restoredVerified, rerr
}

func restoreNoReplaceChecked(src, dst string, expected fileExpectation) (restoreOutcome, error) {
	var none restoreOutcome
	if expected.identity == "" {
		return none, core.NewError("identity_changed", "缺少原核准对象身份，拒绝恢复")
	}
	if err := verifyRestoreSinglePlatform(src, expected); err != nil {
		return none, core.NewError("identity_changed", "恢复前暂存对象与核准对象不一致，未恢复/未删除："+err.Error())
	}
	linkErr := error(nil)
	if forceRestoreFallbackForTest {
		linkErr = core.NewError("forced_fallback", "forced restore fallback for test")
	} else {
		linkErr = os.Link(src, dst)
	}
	if linkErr == nil {
		created := restoreOutcome{linkCreated: true}
		if AfterRestoreLinkHook != nil {
			AfterRestoreLinkHook(src, dst)
		}
		if err := verifyRestorePairPlatform(src, dst, expected); err != nil {
			return created, core.NewError("identity_changed", "恢复链接创建后暂存/恢复路径与核准对象不一致，未核实原核准对象恢复到原路径，保留两个名称/新对象未删除："+err.Error())
		}
		verified := restoreOutcome{linkCreated: true, restoredVerified: true}
		if RestoreCleanupAfterVerifyHook != nil {
			if herr := RestoreCleanupAfterVerifyHook(src, dst); herr != nil {
				return verified, core.NewError("delete_failed", "原核准对象已在恢复路径核实，但暂存链接清理失败，保留暂存链接于 "+src+"："+herr.Error())
			}
		}
		if err := removeRestoredSourceNoReplace(src, dst, expected); err != nil {
			return verified, err
		}
		return verified, nil
	}
	if _, serr := os.Lstat(dst); serr == nil {
		return none, linkErr
	} else if !os.IsNotExist(serr) {
		return none, serr
	}
	if BeforeRestoreFallbackHook != nil {
		BeforeRestoreFallbackHook(dst)
	}
	if err := verifyRestoreSinglePlatform(src, expected); err != nil {
		return none, core.NewError("identity_changed", "恢复 fallback 前暂存对象与核准对象不一致，未覆盖/未删除："+err.Error())
	}
	if rerr := renameNoReplace(src, dst); rerr != nil {
		return none, rerr
	}
	if err := verifyRestoreSinglePlatform(dst, expected); err != nil {
		return none, core.NewError("identity_changed", "恢复 fallback 后恢复路径与核准对象不一致，保留不删除："+err.Error())
	}
	verified := restoreOutcome{restoredVerified: true}
	if _, serr := os.Lstat(src); serr == nil {
		return verified, core.NewError("still_present", "恢复 fallback 后原件已核实恢复到恢复路径，但暂存路径仍存在，保留不删除："+src)
	} else if !os.IsNotExist(serr) {
		return verified, core.NewError("query_failed", "恢复 fallback 后原件已核实恢复到恢复路径，但暂存路径状态查询失败，保留不确定："+serr.Error())
	}
	return verified, nil
}

var ExecutableShiftMetadataHook func(parentPath string, parentFi os.FileInfo, exePath string, exeFi os.FileInfo) (os.FileInfo, os.FileInfo)

func errorMessageOf(err error) string {
	var xe *core.Error
	if errors.As(err, &xe) && xe.Message != "" {
		return xe.Message
	}
	return err.Error()
}

func withErrorPath(err error, path string) error {
	var xe *core.Error
	code := codeOf(err, "untrusted_source")
	if errors.As(err, &xe) {
		cp := *xe
		if cp.Path == "" {
			cp.Path = path
		}
		if cp.Message == "" {
			cp.Message = err.Error()
		}
		if cp.Code == "" {
			cp.Code = code
		}
		return &cp
	}
	return &core.Error{Code: code, Path: path, Message: err.Error()}
}

func userInGroup(gid, egid uint32, groups []int) bool {
	if gid == egid {
		return true
	}
	for _, g := range groups {
		if g >= 0 && uint32(g) == gid {
			return true
		}
	}
	return false
}

func effectiveDirPerm(st *syscall.Stat_t, perm os.FileMode, euid, egid uint32, groups []int) os.FileMode {
	if st.Uid == euid {
		return (perm >> 6) & 7
	}
	if userInGroup(st.Gid, egid, groups) {
		return (perm >> 3) & 7
	}
	return perm & 7
}

// checkExecutableShiftPermission verifies, using effective credentials, that
// the current user can rename/remove the source executable entry from its
// parent directory (which was already checked as a safe private-isolation
// parent). POSIX sticky semantics allow removing/renaming an entry only when
// the caller owns the entry, owns the directory, or is root/privileged; the
// parent directory also needs effective write+execute permission. Unknown
// owner/mode metadata or extended ACLs are rejected on the safe side.
func checkExecutableShiftPermission(parentPath string, parentFi os.FileInfo, exePath string, exeFi os.FileInfo) error {
	if parentFi == nil || exeFi == nil {
		return &core.Error{Code: "untrusted_source", Path: exePath, Message: "源可执行文件移位预检失败：源或父目录元数据不确定（缺失），按安全侧拒绝"}
	}
	pst, pok := parentFi.Sys().(*syscall.Stat_t)
	est, eok := exeFi.Sys().(*syscall.Stat_t)
	if !pok || !eok {
		return &core.Error{Code: "untrusted_source", Path: exePath, Message: "源可执行文件移位预检失败：无法读取源/父目录 POSIX owner/mode 元数据，属性不确定按安全侧拒绝"}
	}
	if isReparseOrSymlink(parentFi) || !parentFi.IsDir() {
		return &core.Error{Code: "untrusted_source", Path: parentPath, Message: "源可执行文件移位预检失败：父目录不是无链接目录"}
	}
	if isReparseOrSymlink(exeFi) || !exeFi.Mode().IsRegular() {
		return &core.Error{Code: "untrusted_source", Path: exePath, Message: "源可执行文件移位预检失败：源条目不是无链接普通文件"}
	}
	euid := uint32(os.Geteuid())
	egid := uint32(os.Getegid())
	groups, _ := os.Getgroups()
	pp := parentFi.Mode().Perm()
	ep := exeFi.Mode().Perm()
	sticky := parentFi.Mode()&os.ModeSticky != 0 || pst.Mode&syscall.S_ISVTX != 0
	base := fmt.Sprintf("源可执行文件移位预检：exe=%s（owner=%d，mode=%04o） 父目录=%s（owner=%d，euid=%d，egid=%d，mode=%04o，sticky=%v）",
		exePath, est.Uid, ep, parentPath, pst.Uid, euid, egid, pp, sticky)
	if err := checkPrivateIsolationParentInfo(parentPath, parentFi); err != nil {
		return &core.Error{Code: "untrusted_source", Path: parentPath, Message: base + "；" + errorMessageOf(err)}
	}
	if euid != 0 {
		bits := effectiveDirPerm(pst, pp, euid, egid, groups)
		if bits&0o3 != 0o3 {
			return &core.Error{Code: "untrusted_source", Path: exePath, Message: fmt.Sprintf("%s；有效用户 euid=%d 对父目录缺少写+进入权限（effective=%03o，需要 write+execute），无法 rename/remove 源条目", base, euid, bits)}
		}
		if sticky && est.Uid != euid && pst.Uid != euid {
			return &core.Error{Code: "untrusted_source", Path: exePath, Message: fmt.Sprintf("%s；sticky 父目录中当前 euid=%d 既不是源条目 owner=%d 也不是父目录 owner=%d 且非 root/特权，POSIX sticky 语义禁止 rename/remove 其他 UID 的源条目", base, euid, est.Uid, pst.Uid)}
		}
	}
	return nil
}

func preflightExecutableRemovable(path string) error {
	parentDir := filepath.Dir(path)
	baseName := filepath.Base(path)
	parentRoot, err := openCheckedParentRoot(parentDir)
	if err != nil {
		return withErrorPath(err, parentDir)
	}
	defer parentRoot.Close()
	parentFi, perr := parentRoot.Stat(".")
	if perr != nil {
		return &core.Error{Code: "untrusted_source", Path: parentDir, Message: "无法读取私有隔离父目录固定句柄属性，属性不确定按安全侧拒绝：" + perr.Error()}
	}
	if err := checkPrivateIsolationParentInfo(parentDir, parentFi); err != nil {
		return withErrorPath(err, parentDir)
	}
	exeFi, eerr := parentRoot.Lstat(baseName)
	if eerr != nil {
		if errors.Is(eerr, os.ErrNotExist) {
			return &core.Error{Code: "invalid_executable", Path: path, Message: "源可执行文件不存在：" + eerr.Error()}
		}
		return withErrorPath(eerr, path)
	}
	if isReparseOrSymlink(exeFi) || !exeFi.Mode().IsRegular() {
		return &core.Error{Code: "untrusted_source", Path: path, Message: "源可执行文件移位预检失败：源条目不是无链接普通文件"}
	}
	if ExecutableShiftMetadataHook != nil {
		parentFi, exeFi = ExecutableShiftMetadataHook(parentDir, parentFi, path, exeFi)
	}
	if err := checkExecutableShiftPermission(parentDir, parentFi, path, exeFi); err != nil {
		return err
	}
	return nil
}

func checkLayoutDirSafe(path string, fi os.FileInfo) error {
	if fi == nil || isReparseOrSymlink(fi) || !fi.IsDir() {
		return core.NewError("invalid_file", "布局目录不是安全目录")
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return core.NewError("untrusted_source", "布局目录属主不是当前用户")
	}
	if fi.Mode().Perm()&0o022 != 0 {
		return core.NewError("untrusted_source", "布局目录允许 group/other 写入")
	}
	return nil
}

func checkLayoutFileSafe(path string, fi os.FileInfo, ownerOnly bool) error {
	if fi == nil || isReparseOrSymlink(fi) || !fi.Mode().IsRegular() {
		return core.NewError("invalid_file", "布局文件不是普通文件")
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return core.NewError("untrusted_source", "布局文件属主不是当前用户")
	}
	if fi.Mode().Perm()&0o022 != 0 {
		return core.NewError("untrusted_source", "布局文件允许 group/other 写入")
	}
	if ownerOnly && fi.Mode().Perm()&0o077 != 0 {
		return core.NewError("untrusted_source", "凭据文件必须仅当前用户可访问")
	}
	return nil
}

func uniquePrivateDirName() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return ".xmochi-uninstall-" + hex.EncodeToString(b[:]) + ".dir", nil
}

// checkPrivateIsolationParentInfo evaluates POSIX directory-entry ownership
// semantics for a directory that will hold temporary private isolation
// directories. Another unprivileged UID must not be able to rename or replace
// our private directory entry:
//   - with the sticky bit, our entry (owned by our euid) is protected from
//     other non-privileged UIDs when the directory owner is our euid or root;
//     a directory owned by another non-privileged UID can still replace it;
//   - without sticky, another UID granted write (group/other) could rename the
//     entry, and an owner other than our euid could chmod the directory and
//     replace it; only an euid-owned directory without group/other write is
//     accepted.
func checkPrivateIsolationParentInfo(path string, fi os.FileInfo) error {
	desc := "父目录 " + path
	if fi == nil {
		return core.NewError("untrusted_source", desc+" 属性不确定（stat 为空），按安全侧拒绝")
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	euid := uint32(os.Geteuid())
	if !ok {
		return core.NewError("untrusted_source", fmt.Sprintf("%s owner/euid=%d 属性不确定（无 POSIX Stat_t），按安全侧拒绝", desc, euid))
	}
	perm := fi.Mode().Perm()
	sticky := fi.Mode()&os.ModeSticky != 0 || st.Mode&syscall.S_ISVTX != 0
	base := fmt.Sprintf("%s（owner=%d，euid=%d，mode=%04o，sticky=%v）", path, st.Uid, euid, perm, sticky)
	if isReparseOrSymlink(fi) || !fi.IsDir() {
		return core.NewError("untrusted_source", "私有隔离父目录 "+base+" 不是无链接目录，目录项归属无法保障，按安全侧拒绝")
	}
	if sticky {
		if st.Uid == euid || st.Uid == 0 {
			return nil
		}
		return core.NewError("untrusted_source", "私有隔离父目录 "+base+" 带 sticky 但 owner 为其他非特权 UID；该目录 owner 可改名/替换其他 UID 的私有隔离目录项，按安全侧拒绝")
	}
	if st.Uid != euid {
		return core.NewError("untrusted_source", "私有隔离父目录 "+base+" 无 sticky 且 owner 不是当前 euid；目录 owner 或其他 UID 可修改目录权限/替换私有隔离目录项，按安全侧拒绝")
	}
	if perm&0o022 != 0 {
		return core.NewError("untrusted_source", "私有隔离父目录 "+base+" 无 sticky 且允许 group/other 写入；其他 UID 可改名/替换私有隔离目录项，按安全侧拒绝")
	}
	return nil
}

// checkPrivateIsolationParent performs the Build-time preflight using an
// O_DIRECTORY|O_NOFOLLOW fixed handle plus fstat instead of relying only on a
// path stat. Extended ACLs are rejected conservatively where detectable.
func checkPrivateIsolationParent(path string) error {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return core.NewError("untrusted_source", fmt.Sprintf("无法以 O_DIRECTORY|O_NOFOLLOW 打开私有隔离父目录 %s 核对属性：%v", path, err))
	}
	f := os.NewFile(uintptr(fd), path)
	if f == nil {
		_ = syscall.Close(fd)
		return core.NewError("untrusted_source", "无法创建父目录固定句柄 "+path)
	}
	fi, serr := f.Stat()
	_ = f.Close()
	if serr != nil {
		return core.NewError("untrusted_source", "父目录固定句柄 fstat 失败 "+path+"，属性不确定按安全侧拒绝："+serr.Error())
	}
	if err := checkPrivateIsolationParentInfo(path, fi); err != nil {
		return err
	}
	if err := checkPrivateIsolationParentACL(path); err != nil {
		return err
	}
	return nil
}

func openCheckedParentRoot(parentDir string) (*os.Root, error) {
	fd, err := syscall.Open(parentDir, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, core.NewError("untrusted_source", "无法以 O_DIRECTORY|O_NOFOLLOW 打开私有隔离父目录 "+parentDir+"："+err.Error())
	}
	probe := os.NewFile(uintptr(fd), parentDir)
	if probe == nil {
		_ = syscall.Close(fd)
		return nil, core.NewError("untrusted_source", "无法创建父目录固定句柄 "+parentDir)
	}
	probeInfo, serr := probe.Stat()
	_ = probe.Close()
	if serr != nil {
		return nil, core.NewError("untrusted_source", "父目录固定句柄 fstat 失败 "+parentDir+"，属性不确定按安全侧拒绝："+serr.Error())
	}
	if err := checkPrivateIsolationParentInfo(parentDir, probeInfo); err != nil {
		return nil, err
	}
	if err := checkPrivateIsolationParentACL(parentDir); err != nil {
		return nil, err
	}
	parentRoot, err := os.OpenRoot(parentDir)
	if err != nil {
		return nil, err
	}
	rfi, rerr := parentRoot.Stat(".")
	if rerr != nil {
		_ = parentRoot.Close()
		return nil, core.NewError("untrusted_source", "固定父目录句柄核对属性失败 "+parentDir+"，按安全侧拒绝："+rerr.Error())
	}
	if !os.SameFile(probeInfo, rfi) || fileIdentity(parentDir, rfi) != fileIdentity(parentDir, probeInfo) {
		_ = parentRoot.Close()
		return nil, core.NewError("untrusted_source", "父目录在检查与固定句柄打开之间发生变化 "+parentDir+"，目录项归属不确定，按安全侧拒绝")
	}
	if err := checkPrivateIsolationParentInfo(parentDir, rfi); err != nil {
		_ = parentRoot.Close()
		return nil, err
	}
	return parentRoot, nil
}

type privateIsolation struct {
	parentDir   string
	dirPath     string
	name        string
	parentRoot  *os.Root
	privateRoot *os.Root
	info        os.FileInfo
	identity    string
}

func createPrivateIsolationInRoot(parentRoot *os.Root, parentDir string) (*privateIsolation, error) {
	for attempt := 0; attempt < 32; attempt++ {
		name, nerr := uniquePrivateDirName()
		if nerr != nil {
			return nil, nerr
		}
		if err := parentRoot.Mkdir(name, 0o700); err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return nil, err
		}
		if err := parentRoot.Chmod(name, 0o700); err != nil {
			_ = parentRoot.Remove(name)
			return nil, err
		}
		dirPath := filepath.Join(parentDir, name)
		fi, lerr := parentRoot.Lstat(name)
		if lerr != nil || isReparseOrSymlink(fi) || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
			return nil, core.NewError("untrusted_source", "私有隔离目录创建后身份/属性不确定，保留于 "+dirPath+" 未删除")
		}
		priv, oerr := parentRoot.OpenRoot(name)
		if oerr != nil {
			return nil, core.NewError("untrusted_source", "无法固定新建私有隔离目录句柄，保留于 "+dirPath+"："+oerr.Error())
		}
		pfi, perr := priv.Stat(".")
		identity := fileIdentity(dirPath, fi)
		if perr != nil || pfi == nil || !pfi.IsDir() || identity == "" ||
			!os.SameFile(fi, pfi) || fileIdentity(dirPath, pfi) != identity {
			_ = priv.Close()
			return nil, core.NewError("untrusted_source", "私有隔离目录固定句柄身份核对失败，保留于 "+dirPath+" 未删除")
		}
		return &privateIsolation{
			parentDir: parentDir, dirPath: dirPath, name: name,
			parentRoot: parentRoot, privateRoot: priv, info: fi, identity: identity,
		}, nil
	}
	return nil, core.NewError("delete_failed", "无法分配唯一的同目录私有隔离目录")
}

func openPrivateIsolation(parentDir string) (*privateIsolation, error) {
	parentRoot, err := openCheckedParentRoot(parentDir)
	if err != nil {
		return nil, err
	}
	iso, err := createPrivateIsolationInRoot(parentRoot, parentDir)
	if err != nil {
		_ = parentRoot.Close()
		return nil, err
	}
	return iso, nil
}

// closePrivateIsolation closes the fixed private-directory handle and only
// removes the directory entry after verifying through the still-pinned parent
// handle that the name still refers to the exact directory object created by
// this operation (identity, type, no link, empty-only rmdir). Replaced,
// non-empty, queried-failed, or handle-close-failed entries are preserved and
// reported, never silently removed.
func closePrivateIsolation(iso *privateIsolation) (string, error) {
	if iso == nil {
		return "", nil
	}
	if iso.privateRoot != nil {
		if err := iso.privateRoot.Close(); err != nil {
			iso.privateRoot = nil
			if iso.parentRoot != nil {
				_ = iso.parentRoot.Close()
				iso.parentRoot = nil
			}
			return iso.dirPath, core.NewError("delete_failed", "关闭私有隔离目录句柄失败，保留目录项未删除 "+iso.dirPath+"："+err.Error())
		}
		iso.privateRoot = nil
	}
	if iso.parentRoot == nil {
		return iso.dirPath, core.NewError("delete_failed", "固定父目录句柄缺失，保留私有隔离目录项未删除 "+iso.dirPath)
	}
	closeParent := func() error {
		r := iso.parentRoot
		iso.parentRoot = nil
		if r == nil {
			return nil
		}
		return r.Close()
	}
	if BeforePrivateCloseHook != nil {
		BeforePrivateCloseHook(iso.dirPath)
	}
	var fi os.FileInfo
	var lerr error
	if PrivateCloseQueryHook != nil {
		fi, lerr = PrivateCloseQueryHook(iso.dirPath)
	} else {
		fi, lerr = iso.parentRoot.Lstat(iso.name)
	}
	if lerr != nil {
		_ = closeParent()
		return iso.dirPath, core.NewError("delete_failed", "核对私有隔离目录项失败（查询不确定），保留目录项未删除 "+iso.dirPath+"："+lerr.Error())
	}
	if fi == nil || isReparseOrSymlink(fi) || !fi.IsDir() || iso.identity == "" ||
		fileIdentity(iso.dirPath, fi) != iso.identity || (iso.info != nil && !os.SameFile(iso.info, fi)) {
		_ = closeParent()
		return iso.dirPath, core.NewError("identity_changed", "私有隔离目录项已被替换或身份不一致，保留替代对象未删除 "+iso.dirPath)
	}
	if err := iso.parentRoot.Remove(iso.name); err != nil {
		_ = closeParent()
		if isNotEmptyDirErr(err) {
			return iso.dirPath, core.NewError("not_empty", "私有隔离目录非空，保留未删除 "+iso.dirPath+"："+err.Error())
		}
		return iso.dirPath, core.NewError("delete_failed", "删除空私有隔离目录失败，保留报告 "+iso.dirPath+"："+err.Error())
	}
	if cerr := closeParent(); cerr != nil {
		return "", core.NewError("delete_failed", "固定父目录句柄关闭失败（私有隔离目录已移除）："+cerr.Error())
	}
	return "", nil
}

func verifyIsolatedFileRoot(privateRoot *os.Root, privatePath string, expected fileExpectation) (bool, string) {
	fi, err := privateRoot.Lstat("object")
	if err != nil {
		return false, "隔离对象不可检查：" + err.Error()
	}
	if isReparseOrSymlink(fi) || !fi.Mode().IsRegular() {
		return false, "隔离对象不再是普通文件"
	}
	if expected.info != nil && !os.SameFile(expected.info, fi) {
		return false, "隔离对象身份与确认对象不一致"
	}
	if expected.metadataOnly {
		if entryFingerprint(privatePath, fi) != expected.fingerprint {
			return false, "隔离对象元数据（类型/模式/大小/mtime/身份）与确认清单不一致"
		}
		return true, ""
	}
	f, err := privateRoot.OpenFile("object", os.O_RDONLY, 0)
	if err != nil {
		return false, "隔离对象无法无跟随打开：" + err.Error()
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return false, "隔离对象 stat 失败：" + err.Error()
	}
	if !st.Mode().IsRegular() {
		f.Close()
		return false, "隔离对象不再是普通文件"
	}
	digest, herr := hashOpenFile(f)
	f.Close()
	if herr != nil {
		return false, "隔离对象内容读取失败：" + herr.Error()
	}
	if expected.fingerprint != "" {
		if fingerprintFromStat(privatePath, st, digest) != expected.fingerprint {
			return false, "隔离对象身份/模式/内容摘要与确认清单不一致"
		}
		return true, ""
	}
	if (expected.identity != "" && fileIdentity(privatePath, st) != expected.identity) ||
		(expected.mode != 0 && st.Mode().Perm() != expected.mode) ||
		(expected.size != 0 && st.Size() != expected.size) ||
		(expected.mtime != 0 && st.ModTime().UnixNano() != expected.mtime) ||
		(expected.digest != "" && digest != expected.digest) {
		return false, "隔离对象身份/模式/内容摘要与确认清单不一致"
	}
	return true, ""
}

// restoreFromPrivate moves an isolated object back to dst without overwriting
// an existing destination. Both the isolated object and destination must
// still match the expected approved object (identity/metadata/digest) before
// the isolated link is removed; any mismatch preserves both names/new objects.
func restoreFromPrivate(privateRoot *os.Root, privatePath, dst string, expected fileExpectation) (bool, error) {
	if err := verifyIsolatedExpectationRoot(privateRoot, privatePath, expected); err != nil {
		return false, core.NewError("identity_changed", "隔离对象与恢复预期不一致，未恢复/未删除："+err.Error())
	}
	if err := os.Link(privatePath, dst); err == nil {
		if err := verifyRestorePairPlatform(privatePath, dst, expected); err != nil {
			return true, core.NewError("identity_changed", "恢复链接创建后暂存/恢复路径与核准对象不一致，保留两个名称/新对象未删除："+err.Error())
		}
		if rerr := privateRoot.Remove("object"); rerr != nil {
			return true, rerr
		}
		return true, nil
	} else {
		if _, serr := os.Lstat(dst); serr == nil {
			return false, err
		} else if !os.IsNotExist(serr) {
			return false, serr
		}
		if BeforeRestoreFallbackHook != nil {
			BeforeRestoreFallbackHook(dst)
		}
		if verr := verifyIsolatedExpectationRoot(privateRoot, privatePath, expected); verr != nil {
			return false, core.NewError("identity_changed", "恢复 fallback 前隔离对象与核准对象不一致，未覆盖/未删除："+verr.Error())
		}
		if rerr := renameNoReplace(privatePath, dst); rerr != nil {
			return false, rerr
		}
		if verr := verifyRestoreSinglePlatform(dst, expected); verr != nil {
			return true, core.NewError("identity_changed", "恢复 fallback 后恢复路径与核准对象不一致，保留不删除："+verr.Error())
		}
		return true, nil
	}
}

// removeFilePlatform binds final deletion to the exact reviewed object using
// a private isolation directory on the same filesystem and a fixed directory
// handle: the planned path is atomically moved into the private directory
// without overwriting, verified through that fixed handle, and only then
// removed via the same handle. POSIX has no universal unlink-by-fd primitive;
// this is the best isolation for non-cooperating processes, not an absolute
// guarantee against same-UID malicious interference; uncertain/replaced
// objects are preserved at an explicitly reported recovery path.
func removeFilePlatform(path string, expected fileExpectation) removeResult {
	parentDir := filepath.Dir(path)
	iso, err := openPrivateIsolation(parentDir)
	if err != nil {
		return removeResult{status: "failed", reason: "delete_failed", msg: err.Error()}
	}
	privateRoot, privateDir := iso.privateRoot, iso.dirPath
	entryPath := filepath.Join(privateDir, "object")
	if BeforePrivateMoveHook != nil {
		BeforePrivateMoveHook(privateDir)
	}
	if err := renameNoReplace(path, entryPath); err != nil {
		cleanupPath, cerr := closePrivateIsolation(iso)
		if errors.Is(err, os.ErrNotExist) {
			if cleanupPath != "" {
				return removeResult{status: "skipped", reason: "not_found", msg: "源对象已不存在；私有隔离目录残留于 " + cleanupPath + "：" + cerr.Error(), leftover: cleanupPath}
			}
			return removeResult{status: "skipped", reason: "not_found"}
		}
		if errors.Is(err, os.ErrExist) {
			return removeResult{status: "failed", reason: "plan_mismatch", msg: "私有隔离目录目标已存在/并发出现，未覆盖目标且原对象未移动；保留于 " + privateDir, leftover: privateDir}
		}
		if cleanupPath != "" {
			return removeResult{status: "failed", reason: "delete_failed", msg: "无法移动已计划对象到私有隔离目录：" + err.Error() + "；隔离目录残留于 " + cleanupPath, leftover: cleanupPath}
		}
		return removeResult{status: "failed", reason: "delete_failed", msg: "无法移动已计划对象到私有隔离目录：" + err.Error()}
	}
	if BeforePrivateVerifyHook != nil {
		BeforePrivateVerifyHook(entryPath)
	}
	if ok, why := verifyIsolatedFileRoot(privateRoot, entryPath, expected); !ok {
		actual, capErr := captureIsolatedExpectation(privateRoot, entryPath, expected.metadataOnly)
		if BeforeRestoreHook != nil {
			BeforeRestoreHook(path, entryPath)
		}
		if capErr != nil {
			cleanupPath, cerr := closePrivateIsolation(iso)
			msg := "确认后对象发生变化且无法捕获恢复预期（保留隔离对象 " + entryPath + "）：" + why + "；" + capErr.Error()
			if cleanupPath != "" {
				msg += "；私有隔离目录残留于 " + cleanupPath + "：" + cerr.Error()
			}
			return removeResult{status: "retained", reason: "identity_changed", msg: msg, leftover: entryPath}
		}
		restored, rerr := restoreFromPrivate(privateRoot, entryPath, path, actual)
		cleanupPath, cerr := closePrivateIsolation(iso)
		if restored && rerr == nil {
			if cleanupPath != "" {
				return removeResult{status: "retained", reason: "identity_changed", msg: "确认后对象发生变化，已恢复原路径且未删除变化后的对象：" + why + "；私有隔离目录残留于 " + cleanupPath + "：" + cerr.Error(), leftover: cleanupPath}
			}
			return removeResult{status: "retained", reason: "identity_changed", msg: "确认后对象发生变化，已恢复原路径且未删除变化后的对象：" + why}
		}
		if restored && rerr != nil {
			return removeResult{status: "retained", reason: "identity_changed", msg: "确认后对象发生变化，原路径已恢复但隔离对象残留于 " + entryPath + "：" + why + "；" + rerr.Error(), leftover: entryPath}
		}
		return removeResult{status: "retained", reason: "identity_changed", msg: "确认后对象发生变化，原路径被并发新对象占用，未覆盖/未删除；原对象保留于恢复路径 " + entryPath + "：" + why, leftover: entryPath}
	}
	if err := privateRoot.Remove("object"); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			cleanupPath, cerr := closePrivateIsolation(iso)
			if cleanupPath != "" {
				return removeResult{status: "skipped", reason: "not_found", msg: "隔离对象已不存在；私有隔离目录残留于 " + cleanupPath + "：" + cerr.Error(), leftover: cleanupPath}
			}
			return removeResult{status: "skipped", reason: "not_found"}
		}
		cleanupPath, cerr := closePrivateIsolation(iso)
		if cleanupPath != "" {
			return removeResult{status: "failed", reason: "delete_failed", msg: "删除隔离对象失败：" + err.Error() + "；私有隔离目录残留于 " + cleanupPath + "：" + cerr.Error(), leftover: cleanupPath}
		}
		return removeResult{status: "failed", reason: "delete_failed", msg: "删除隔离对象失败，对象保留于恢复路径 " + entryPath + "：" + err.Error(), leftover: entryPath}
	}
	cleanupPath, cerr := closePrivateIsolation(iso)
	if cleanupPath != "" {
		return removeResult{status: "failed", reason: "delete_failed", msg: "对象已删除，但私有隔离目录清理失败，保留于 " + cleanupPath + "：" + cerr.Error(), leftover: cleanupPath}
	}
	return removeResult{status: "deleted"}
}

func removeClaimedPlatform(path string, expected fileSnapshot) claimResult {
	res := removeFilePlatform(path, fileExpectation{
		identity: expected.identity, digest: expected.digest, size: expected.size, mode: expected.mode, info: expected.info,
	})
	switch res.status {
	case "deleted":
		return claimResult{status: "deleted"}
	case "retained", "failed":
		reason := res.reason
		if reason == "" {
			reason = "delete_failed"
		}
		leftover := res.leftover
		msg := res.msg
		if leftover == "" && (res.status == "failed" || res.status == "retained") {
			leftover = path
			msg += "；对象保留于恢复路径 " + path
		}
		return claimResult{status: res.status, reason: reason, msg: msg, leftover: leftover}
	case "skipped":
		return claimResult{status: "failed", reason: "delete_failed", msg: "已核准暂存对象不存在：" + res.msg, leftover: res.leftover}
	default:
		return claimResult{status: "failed", reason: "delete_failed", msg: res.msg, leftover: res.leftover}
	}
}

func isTargetExistsErr(err error) bool {
	return errors.Is(err, os.ErrExist)
}

// removeEmptyDirPlatform isolates an approved empty directory in a fixed
// private directory handle, verifies its identity, removes it only when empty
// via that handle, and restores without overwrite on mismatch/non-empty.
func removeEmptyDirPlatform(path string, info os.FileInfo, identity string) removeResult {
	parentDir := filepath.Dir(path)
	baseName := filepath.Base(path)
	parentRoot, err := openCheckedParentRoot(parentDir)
	if err != nil {
		return removeResult{status: "failed", reason: "delete_failed", msg: err.Error()}
	}
	srcInfo, serr := parentRoot.Lstat(baseName)
	if serr != nil {
		_ = parentRoot.Close()
		if errors.Is(serr, os.ErrNotExist) {
			return removeResult{status: "skipped", reason: "not_found"}
		}
		return removeResult{status: "failed", reason: "delete_failed", msg: serr.Error()}
	}
	if isReparseOrSymlink(srcInfo) || !srcInfo.IsDir() || (info != nil && !os.SameFile(info, srcInfo)) ||
		(identity != "" && fileIdentity(path, srcInfo) != identity) {
		_ = parentRoot.Close()
		return removeResult{status: "failed", reason: "identity_changed", msg: "目录身份已变化，拒绝删除"}
	}
	held, herr := parentRoot.Open(baseName)
	if herr != nil {
		_ = parentRoot.Close()
		return removeResult{status: "failed", reason: "delete_failed", msg: "无法打开已核准目录句柄：" + herr.Error()}
	}
	defer held.Close()
	heldInfo, herr := held.Stat()
	if herr != nil || heldInfo == nil || !heldInfo.IsDir() || !os.SameFile(srcInfo, heldInfo) {
		_ = parentRoot.Close()
		return removeResult{status: "failed", reason: "identity_changed", msg: "已核准目录句柄身份校验失败"}
	}
	origMode := srcInfo.Mode().Perm()
	modeChanged := false
	if origMode&0o200 == 0 {
		// macOS RENAME_EXCL requires a writable source directory; adjust only
		// this approved directory (never a regular file) and restore it on
		// failure/retention.
		if err := parentRoot.Chmod(baseName, 0o700); err != nil {
			_ = parentRoot.Close()
			return removeResult{status: "failed", reason: "delete_failed", msg: "无法临时调整已核准只读目录权限：" + err.Error()}
		}
		modeChanged = true
	}
	iso, ierr := createPrivateIsolationInRoot(parentRoot, parentDir)
	if ierr != nil {
		if modeChanged {
			_ = parentRoot.Chmod(baseName, origMode)
		}
		_ = parentRoot.Close()
		return removeResult{status: "failed", reason: "delete_failed", msg: ierr.Error()}
	}
	privateRoot, privateDir := iso.privateRoot, iso.dirPath
	entryPath := filepath.Join(privateDir, "object")
	if BeforePrivateMoveHook != nil {
		BeforePrivateMoveHook(privateDir)
	}
	restoreSourceMode := func() {
		if modeChanged && privateRoot != nil {
			_ = privateRoot.Chmod("object", origMode)
		}
	}
	if err := renameNoReplace(path, entryPath); err != nil {
		if modeChanged {
			_ = parentRoot.Chmod(baseName, origMode)
		}
		cleanupPath, cerr := closePrivateIsolation(iso)
		if errors.Is(err, os.ErrNotExist) {
			if cleanupPath != "" {
				return removeResult{status: "skipped", reason: "not_found", msg: "源目录已不存在；私有隔离目录残留于 " + cleanupPath + "：" + cerr.Error(), leftover: cleanupPath}
			}
			return removeResult{status: "skipped", reason: "not_found"}
		}
		if errors.Is(err, os.ErrExist) {
			return removeResult{status: "failed", reason: "plan_mismatch", msg: "私有隔离目录目标已存在/并发出现，未覆盖目标且原目录未移动；保留于 " + privateDir, leftover: privateDir}
		}
		if cleanupPath != "" {
			return removeResult{status: "failed", reason: "delete_failed", msg: "无法移动已计划空目录到私有隔离目录：" + err.Error() + "；隔离目录残留于 " + cleanupPath, leftover: cleanupPath}
		}
		return removeResult{status: "failed", reason: "delete_failed", msg: "无法移动已计划空目录到私有隔离目录：" + err.Error()}
	}
	if BeforePrivateVerifyHook != nil {
		BeforePrivateVerifyHook(entryPath)
	}
	fi, lerr := privateRoot.Lstat("object")
	modeNow := origMode
	if modeChanged {
		modeNow = 0o700
	}
	heldInfo, hserr := held.Stat()
	metaChanged := hserr != nil || heldInfo == nil || fi == nil || !os.SameFile(heldInfo, fi) ||
		fi.ModTime().UnixNano() != heldInfo.ModTime().UnixNano() || nlinkOf(fi) != nlinkOf(heldInfo) ||
		fi.Mode().Perm() != modeNow || (info != nil && !os.SameFile(info, fi))
	if lerr != nil || isReparseOrSymlink(fi) || !fi.IsDir() || metaChanged ||
		(identity != "" && fileIdentity(entryPath, fi) != identity) {
		restoreSourceMode()
		actual, capErr := captureIsolatedExpectation(privateRoot, entryPath, false)
		if BeforeRestoreHook != nil {
			BeforeRestoreHook(path, entryPath)
		}
		if capErr != nil {
			cleanupPath, cerr := closePrivateIsolation(iso)
			msg := "确认后目录发生变化且无法捕获恢复预期（保留隔离目录 " + entryPath + "）：" + capErr.Error()
			if cleanupPath != "" {
				msg += "；私有隔离目录残留于 " + cleanupPath + "：" + cerr.Error()
			}
			return removeResult{status: "retained", reason: "identity_changed", msg: msg, leftover: entryPath}
		}
		restored, rerr := restoreFromPrivate(privateRoot, entryPath, path, actual)
		cleanupPath, cerr := closePrivateIsolation(iso)
		if restored && rerr == nil {
			if cleanupPath != "" {
				return removeResult{status: "retained", reason: "identity_changed", msg: "确认后目录身份发生变化，已恢复原路径且未删除；私有隔离目录残留于 " + cleanupPath + "：" + cerr.Error(), leftover: cleanupPath}
			}
			return removeResult{status: "retained", reason: "identity_changed", msg: "确认后目录身份发生变化，已恢复原路径且未删除"}
		}
		if restored && rerr != nil {
			return removeResult{status: "retained", reason: "identity_changed", msg: "确认后目录身份发生变化，原路径已恢复但隔离目录残留于 " + entryPath + "：" + rerr.Error(), leftover: entryPath}
		}
		return removeResult{status: "retained", reason: "identity_changed", msg: "确认后目录身份发生变化，原路径被并发对象占用，未覆盖；原目录保留于恢复路径 " + entryPath, leftover: entryPath}
	}
	if err := privateRoot.Remove("object"); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			cleanupPath, cerr := closePrivateIsolation(iso)
			if cleanupPath != "" {
				return removeResult{status: "skipped", reason: "not_found", msg: "隔离目录已不存在；私有隔离目录残留于 " + cleanupPath + "：" + cerr.Error(), leftover: cleanupPath}
			}
			return removeResult{status: "skipped", reason: "not_found"}
		}
		restoreSourceMode()
		actual, capErr := captureIsolatedExpectation(privateRoot, entryPath, false)
		if BeforeRestoreHook != nil {
			BeforeRestoreHook(path, entryPath)
		}
		if capErr != nil {
			cleanupPath, cerr := closePrivateIsolation(iso)
			msg := "目录删除失败且无法捕获恢复预期（保留隔离目录 " + entryPath + "）：" + capErr.Error()
			if cleanupPath != "" {
				msg += "；私有隔离目录残留于 " + cleanupPath + "：" + cerr.Error()
			}
			return removeResult{status: "failed", reason: "delete_failed", msg: msg, leftover: entryPath}
		}
		restored, rerr := restoreFromPrivate(privateRoot, entryPath, path, actual)
		cleanupPath, cerr := closePrivateIsolation(iso)
		if isNotEmptyDirErr(err) {
			if restored && rerr == nil {
				if cleanupPath != "" {
					return removeResult{status: "retained", reason: "not_empty", msg: "目录非空（含确认后新增或未删除对象），已恢复原路径并保留不删除；私有隔离目录残留于 " + cleanupPath + "：" + cerr.Error(), leftover: cleanupPath}
				}
				return removeResult{status: "retained", reason: "not_empty", msg: "目录非空（含确认后新增或未删除对象），已恢复原路径并保留不删除"}
			}
			if restored && rerr != nil {
				return removeResult{status: "retained", reason: "not_empty", msg: "目录非空，原路径已恢复但隔离目录残留于 " + entryPath + "：" + rerr.Error(), leftover: entryPath}
			}
			return removeResult{status: "retained", reason: "not_empty", msg: "目录非空且原路径被并发对象占用，未覆盖；原目录保留于恢复路径 " + entryPath, leftover: entryPath}
		}
		if restored && rerr == nil {
			if cleanupPath != "" {
				return removeResult{status: "failed", reason: "delete_failed", msg: "删除空目录失败，已恢复原路径：" + err.Error() + "；私有隔离目录残留于 " + cleanupPath + "：" + cerr.Error(), leftover: cleanupPath}
			}
			return removeResult{status: "failed", reason: "delete_failed", msg: "删除空目录失败，已恢复原路径：" + err.Error()}
		}
		return removeResult{status: "failed", reason: "delete_failed", msg: "删除空目录失败，原路径被占用，对象保留于恢复路径 " + entryPath + "：" + err.Error(), leftover: entryPath}
	}
	cleanupPath, cerr := closePrivateIsolation(iso)
	if cleanupPath != "" {
		return removeResult{status: "failed", reason: "delete_failed", msg: "空目录已删除，但私有隔离目录清理失败，保留于 " + cleanupPath + "：" + cerr.Error(), leftover: cleanupPath}
	}
	return removeResult{status: "deleted"}
}

func prepareDirWritable(path string) (bool, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	if isReparseOrSymlink(fi) || !fi.IsDir() {
		return false, core.NewError("identity_changed", "父目录不是安全目录")
	}
	if fi.Mode().Perm()&0o300 == 0o300 {
		return false, nil
	}
	if err := os.Chmod(path, 0o700); err != nil {
		return false, err
	}
	return true, nil
}

func restoreDirMode(path string, mode os.FileMode) error {
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if isReparseOrSymlink(fi) || !fi.IsDir() {
		return nil
	}
	return os.Chmod(path, mode)
}

func isNotEmptyDirErr(err error) bool {
	return errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST)
}

func itoa(v uint64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}
