//go:build windows

package uninstall

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Lixiuxiu559/xMochi/internal/core"
	"github.com/Lixiuxiu559/xMochi/internal/winapi"
)

const (
	createNoWindow         = 0x08000000
	createNewProcessGroup  = 0x00000200
	createBreakawayFromJob = 0x01000000
	processSynchronize     = 0x00100000
)

func checkPrivateIsolationParent(path string) error {
	return nil
}

func isReparseOrSymlink(fi os.FileInfo) bool {
	return winapi.IsReparseOrSymlink(fi)
}

func forbiddenComponent(name string) bool {
	return strings.EqualFold(name, ".xmochi")
}

func validatePathPlatform(path string) error {
	if strings.HasPrefix(path, `\\?\`) || strings.HasPrefix(path, `\\.\`) {
		return core.NewError("invalid_path", "device path prefix is not allowed")
	}
	vol := filepath.VolumeName(path)
	if vol == "" {
		return core.NewError("invalid_path", "path must be an absolute drive or UNC path")
	}
	rest := strings.TrimPrefix(path, vol)
	if rest == "" || rest == `\` || rest == `/` {
		return core.NewError("invalid_path", "drive or volume root is not allowed")
	}
	return nil
}

func checkRootSafePlatform(path string, fi os.FileInfo, _ bool) error {
	if fi == nil || isReparseOrSymlink(fi) || !fi.IsDir() {
		return core.NewError("invalid_file", "path is not a safe directory")
	}
	if err := winapi.CheckUserOnlyACL(path); err != nil {
		return core.NewError("untrusted_source", "protected directory ACL check failed: "+err.Error())
	}
	return nil
}

func fileIdentity(path string, _ os.FileInfo) string {
	return winapi.PathFileIdentity(path)
}

func openReadNoFollow(path string) (*os.File, error) {
	f, err := winapi.OpenReadNoFollow(path)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, core.NewError("unsafe_link", "refusing to follow link or reparse point")
		}
		return nil, err
	}
	return f, nil
}

func renamePath(oldpath, newpath string) error {
	return winapi.MoveFileNoReplace(oldpath, newpath)
}

func isTargetExistsErr(err error) bool {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno == syscall.Errno(80) || errno == syscall.Errno(183)
	}
	return errors.Is(err, os.ErrExist)
}

func captureRestoreExpectation(path string) (fileExpectation, error) {
	f, err := winapi.OpenDeleteMetadataNoFollow(path)
	if err != nil {
		return fileExpectation{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return fileExpectation{}, err
	}
	if !st.Mode().IsRegular() {
		return fileExpectation{}, core.NewError("invalid_file", "恢复源不是普通文件")
	}
	id := winapi.FileIdentityByHandle(syscall.Handle(f.Fd()))
	if id == "" {
		return fileExpectation{}, core.NewError("identity_changed", "无法获取恢复源稳定身份")
	}
	return fileExpectation{
		identity: id, size: st.Size(), mtime: st.ModTime().UnixNano(), mode: st.Mode().Perm(), info: st,
	}, nil
}

func verifyRestoreHandleWindows(f *os.File, expected fileExpectation) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("恢复对象不是普通文件")
	}
	id := winapi.FileIdentityByHandle(syscall.Handle(f.Fd()))
	if expected.identity == "" || id == "" || id != expected.identity {
		return fmt.Errorf("恢复对象文件身份与核准对象不一致")
	}
	if st.Size() != expected.size {
		return fmt.Errorf("恢复对象大小与核准对象不一致")
	}
	if expected.mode != 0 && st.Mode().Perm() != expected.mode {
		return fmt.Errorf("恢复对象模式与核准对象不一致")
	}
	if expected.mtime != 0 && st.ModTime().UnixNano() != expected.mtime {
		return fmt.Errorf("恢复对象 mtime 与核准对象不一致")
	}
	return nil
}

func verifyRestoreSinglePlatform(path string, expected fileExpectation) error {
	f, err := winapi.OpenDeleteMetadataNoFollow(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return verifyRestoreHandleWindows(f, expected)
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
		sf, serr := winapi.OpenDeleteMetadataNoFollow(src)
		if serr != nil {
			if errors.Is(serr, os.ErrNotExist) {
				if derr := verifyRestoreSinglePlatform(dst, expected); derr != nil {
					return created, core.NewError("identity_changed", "恢复链接创建后暂存路径消失且恢复路径与核准对象不一致，保留不删除："+derr.Error())
				}
				return restoreOutcome{linkCreated: true, restoredVerified: true}, nil
			}
			return created, core.NewError("delete_failed", "恢复链接创建后暂存链接无法按句柄核实（保留两个名称/新对象不删除）："+serr.Error())
		}
		df, derr := winapi.OpenDeleteMetadataNoFollow(dst)
		if derr != nil {
			sf.Close()
			return created, core.NewError("delete_failed", "恢复链接创建后恢复路径无法按句柄核实（保留两个名称/新对象不删除）："+derr.Error())
		}
		sverr := verifyRestoreHandleWindows(sf, expected)
		dverr := verifyRestoreHandleWindows(df, expected)
		if sverr != nil || dverr != nil {
			sf.Close()
			df.Close()
			msg := "恢复链接创建后暂存/恢复路径与核准对象不一致，未核实原核准对象恢复到原路径，保留两个名称/新对象不删除"
			if sverr != nil {
				msg += "；暂存路径：" + sverr.Error()
			}
			if dverr != nil {
				msg += "；恢复路径：" + dverr.Error()
			}
			return created, core.NewError("identity_changed", msg)
		}
		verified := restoreOutcome{linkCreated: true, restoredVerified: true}
		if RestoreCleanupAfterVerifyHook != nil {
			if herr := RestoreCleanupAfterVerifyHook(src, dst); herr != nil {
				sf.Close()
				df.Close()
				return verified, core.NewError("delete_failed", "原核准对象已在恢复路径核实，但暂存链接清理失败，保留暂存链接于 "+src+"："+herr.Error())
			}
		}
		handle := syscall.Handle(sf.Fd())
		if merr := winapi.MarkDeleteOnClose(handle, true); merr != nil {
			sf.Close()
			df.Close()
			return verified, core.NewError("delete_failed", "原核准对象已在恢复路径核实，但暂存链接按句柄清理失败，保留暂存链接于 "+src+"："+merr.Error())
		}
		sf.Close()
		df.Close()
		if _, lerr := os.Lstat(src); lerr == nil {
			return verified, core.NewError("still_present", "原核准对象已在恢复路径核实，但暂存链接按句柄标记后仍存在，保留于 "+src)
		} else if !errors.Is(lerr, os.ErrNotExist) {
			return verified, core.NewError("query_failed", "原核准对象已在恢复路径核实，但暂存链接状态查询失败，保留不确定："+lerr.Error())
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
	if rerr := winapi.MoveFileNoReplace(src, dst); rerr != nil {
		return none, rerr
	}
	if err := verifyRestoreSinglePlatform(dst, expected); err != nil {
		return none, core.NewError("identity_changed", "恢复 fallback 后恢复路径与核准对象不一致，保留不删除："+err.Error())
	}
	verified := restoreOutcome{restoredVerified: true}
	if _, serr := os.Lstat(src); serr == nil {
		return verified, core.NewError("still_present", "恢复 fallback 后原件已核实恢复到恢复路径，但暂存路径仍存在，保留不删除："+src)
	} else if !errors.Is(serr, os.ErrNotExist) {
		return verified, core.NewError("query_failed", "恢复 fallback 后原件已核实恢复到恢复路径，但暂存路径状态查询失败，保留不确定："+serr.Error())
	}
	return verified, nil
}

var (
	WindowsBeforeSyncMarkHook    func(path string) (cleanup func())
	WindowsAfterSyncCloseHook    func(path string)
	WindowsSyncPathQueryHook     func(path string) (os.FileInfo, error)
	WindowsMarkDeleteOnCloseHook func(handle syscall.Handle) error
	StartHandleCleanupHelperHook func(f *os.File) error
)

func syncDeleteQueryPath(path string) (os.FileInfo, error) {
	if WindowsSyncPathQueryHook != nil {
		return WindowsSyncPathQueryHook(path)
	}
	return os.Lstat(path)
}

func markDeleteOnClose(handle syscall.Handle, ignoreReadOnly bool) error {
	if WindowsMarkDeleteOnCloseHook != nil && ignoreReadOnly {
		return WindowsMarkDeleteOnCloseHook(handle)
	}
	return winapi.MarkDeleteOnClose(handle, ignoreReadOnly)
}

func isSharingOrAccessErr(err error) bool {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno == syscall.Errno(5) || errno == syscall.Errno(32) || errno == syscall.Errno(33)
	}
	return false
}

func preflightExecutableRemovable(path string) error {
	if err := winapi.PreflightDeleteNoFollow(path); err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return core.NewError("unsafe_link", "可执行文件是符号链接或重解析点")
		}
		if isSharingOrAccessErr(err) {
			return core.NewError("delete_busy", "当前可执行文件被其他进程占用或拒绝删除访问："+err.Error())
		}
		return core.NewError("delete_busy", "无法确认当前可执行文件可移除："+err.Error())
	}
	return nil
}

func checkLayoutDirSafe(path string, fi os.FileInfo) error {
	if fi == nil || isReparseOrSymlink(fi) || !fi.IsDir() {
		return core.NewError("invalid_file", "布局目录不是安全目录")
	}
	if err := winapi.CheckUserOnlyACL(path); err != nil {
		return core.NewError("untrusted_source", "布局目录 ACL 不安全："+err.Error())
	}
	return nil
}

func checkLayoutFileSafe(path string, fi os.FileInfo, ownerOnly bool) error {
	if fi == nil || isReparseOrSymlink(fi) || !fi.Mode().IsRegular() {
		return core.NewError("invalid_file", "布局文件不是普通文件")
	}
	if ownerOnly {
		if err := winapi.CheckUserOnlyReadACL(path); err != nil {
			return core.NewError("untrusted_source", "凭据文件 ACL 不安全："+err.Error())
		}
	}
	return nil
}

func classifyAfterSyncDelete(path, identity string, info os.FileInfo, wantDir bool) removeResult {
	fi, lerr := syncDeleteQueryPath(path)
	if lerr == nil {
		if isReparseOrSymlink(fi) {
			return removeResult{status: "retained", reason: "replaced", msg: "同步按句柄标记删除后原路径出现重解析点/链接等不同对象，已保留新对象，未删除/未覆盖；未启动异步清理助手；请保留对象并重新运行 xmochi uninstall 审阅核实，或先确认对象身份后再处理"}
		}
		same := false
		if identity != "" && fileIdentity(path, fi) == identity {
			same = true
		} else if info != nil && os.SameFile(info, fi) {
			same = true
		}
		if same && ((wantDir && fi.IsDir()) || (!wantDir && fi.Mode().IsRegular())) {
			return removeResult{status: "retained", reason: "still_present", msg: "同步按句柄标记删除后原对象仍存在（未消失），保留并报告；未启动异步清理助手，请保留对象并重新运行 xmochi uninstall 审阅核实，或先确认对象身份后再处理"}
		}
		return removeResult{status: "retained", reason: "replaced", msg: "同步按句柄标记删除后原路径出现不同身份的新对象，已保留新对象，未删除/未覆盖；未启动异步清理助手；请保留对象并重新运行 xmochi uninstall 审阅核实，或先确认对象身份后再处理"}
	}
	if errors.Is(lerr, os.ErrNotExist) {
		return removeResult{status: "deleted"}
	}
	return removeResult{status: "retained", reason: "query_failed", msg: "同步按句柄标记删除后无法查询路径状态（查询失败/不确定），保留不确定状态；未启动异步清理助手；请保留对象并重新运行 xmochi uninstall 审阅核实，或先确认对象身份后再处理：" + lerr.Error()}
}

func runAfterSyncMark(f *os.File, path string, beforeCleanup func(), classifyPath, identity string, info os.FileInfo, wantDir bool) removeResult {
	_ = f.Close()
	if WindowsAfterSyncCloseHook != nil {
		WindowsAfterSyncCloseHook(path)
	}
	res := classifyAfterSyncDelete(classifyPath, identity, info, wantDir)
	if beforeCleanup != nil {
		beforeCleanup()
	}
	return res
}

func removeFilePlatform(path string, expected fileExpectation) removeResult {
	var f *os.File
	var err error
	if expected.metadataOnly {
		f, err = winapi.OpenDeleteMetadataNoFollow(path)
	} else {
		f, err = winapi.OpenDeleteNoFollow(path)
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return removeResult{status: "skipped", reason: "not_found"}
		}
		return removeResult{status: "failed", reason: codeOf(err, "delete_failed"), msg: err.Error()}
	}
	st, serr := f.Stat()
	if serr != nil {
		f.Close()
		return removeResult{status: "failed", reason: "identity_changed", msg: serr.Error()}
	}
	if !st.Mode().IsRegular() {
		f.Close()
		return removeResult{status: "failed", reason: "identity_changed", msg: "文件类型已变化"}
	}
	id := winapi.FileIdentityByHandle(syscall.Handle(f.Fd()))
	if (expected.identity != "" && id != expected.identity) || st.Size() != expected.size ||
		(expected.mtime != 0 && st.ModTime().UnixNano() != expected.mtime) || st.Mode().Perm() != expected.mode {
		f.Close()
		return removeResult{status: "failed", reason: "identity_changed", msg: "确认后文件身份或元数据发生变化，拒绝删除"}
	}
	if !expected.metadataOnly {
		digest, herr := hashOpenFile(f)
		if herr != nil {
			f.Close()
			return removeResult{status: "failed", reason: "identity_changed", msg: "文件内容不可读或已变化：" + herr.Error()}
		}
		if digest != expected.digest {
			f.Close()
			return removeResult{status: "failed", reason: "identity_changed", msg: "确认后文件内容发生变化，拒绝删除"}
		}
	}
	var beforeCleanup func()
	if WindowsBeforeSyncMarkHook != nil {
		beforeCleanup = WindowsBeforeSyncMarkHook(path)
	}
	herr := markDeleteOnClose(syscall.Handle(f.Fd()), true)
	if herr != nil {
		if beforeCleanup != nil {
			beforeCleanup()
		}
		f.Close()
		return removeResult{status: "failed", reason: "delete_failed", msg: "按句柄标记删除失败：" + herr.Error()}
	}
	return runAfterSyncMark(f, path, beforeCleanup, path, expected.identity, st, false)
}

// removeEmptyDirPlatform deletes an approved empty directory only through a
// handle bound to that exact directory object; FileDispositionInfoEx ignores
// the ReadOnly attribute without modifying shared attributes or recursing.
func removeEmptyDirPlatform(path string, info os.FileInfo, identity string) removeResult {
	f, err := winapi.OpenDeleteDirectoryNoFollow(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return removeResult{status: "skipped", reason: "not_found"}
		}
		if errors.Is(err, syscall.ELOOP) {
			return removeResult{status: "failed", reason: "unsafe_link", msg: "目录路径是符号链接或重解析点"}
		}
		return removeResult{status: "failed", reason: "delete_failed", msg: "无法打开已核准目录句柄：" + err.Error()}
	}
	h := syscall.Handle(f.Fd())
	id := winapi.FileIdentityByHandle(h)
	if identity != "" && id != identity {
		f.Close()
		return removeResult{status: "failed", reason: "identity_changed", msg: "确认后目录身份发生变化，拒绝删除"}
	}
	var beforeCleanup func()
	if WindowsBeforeSyncMarkHook != nil {
		beforeCleanup = WindowsBeforeSyncMarkHook(path)
	}
	err = markDeleteOnClose(h, true)
	if err == nil {
		return runAfterSyncMark(f, path, beforeCleanup, path, identity, info, true)
	}
	if beforeCleanup != nil {
		beforeCleanup()
	}
	f.Close()
	if isNotEmptyDirErr(err) {
		return removeResult{status: "retained", reason: "not_empty", msg: "目录非空（含确认后新增或未删除对象），保留不删除"}
	}
	if isSharingOrAccessErr(err) {
		if entries, rerr := os.ReadDir(path); rerr == nil && len(entries) > 0 {
			return removeResult{status: "retained", reason: "not_empty", msg: "目录非空（含确认后新增或未删除对象），保留不删除"}
		}
	}
	return removeResult{status: "failed", reason: "delete_failed", msg: "按句柄删除空目录失败：" + err.Error()}
}

func removeClaimedPlatform(path string, expected fileSnapshot) claimResult {
	f, oerr := winapi.OpenDeleteNoFollow(path)
	if oerr != nil {
		return claimResult{status: "failed", reason: "delete_failed", msg: oerr.Error()}
	}
	st, serr := f.Stat()
	if serr != nil {
		f.Close()
		return claimResult{status: "failed", reason: "delete_failed", msg: serr.Error()}
	}
	id := winapi.FileIdentityByHandle(syscall.Handle(f.Fd()))
	if !st.Mode().IsRegular() || (expected.identity != "" && id != expected.identity) || st.Size() != expected.size {
		f.Close()
		return claimResult{status: "failed", reason: "identity_changed", msg: "暂存文件身份或元数据与已核准对象不一致，拒绝清理"}
	}
	digest, herr := hashOpenFile(f)
	if herr != nil {
		f.Close()
		return claimResult{status: "failed", reason: "delete_failed", msg: herr.Error()}
	}
	if digest != expected.digest || (expected.info != nil && !os.SameFile(expected.info, st)) {
		f.Close()
		return claimResult{status: "failed", reason: "identity_changed", msg: "暂存文件身份/内容与已核准对象不一致，拒绝清理"}
	}
	// Never use path-based os.Remove here: bind deletion to this exact handle.
	var beforeCleanup func()
	if WindowsBeforeSyncMarkHook != nil {
		beforeCleanup = WindowsBeforeSyncMarkHook(path)
	}
	merr := markDeleteOnClose(syscall.Handle(f.Fd()), true)
	if merr == nil {
		res := runAfterSyncMark(f, path, beforeCleanup, path, expected.identity, expected.info, false)
		if res.status == "deleted" {
			return claimResult{status: "deleted"}
		}
		return claimResult{status: "retained", reason: res.reason, msg: res.msg, leftover: path}
	}
	if beforeCleanup != nil {
		beforeCleanup()
	}
	if !isSharingOrAccessErr(merr) {
		f.Close()
		return claimResult{status: "failed", reason: "delete_failed", msg: merr.Error()}
	}
	var helperErr error
	if StartHandleCleanupHelperHook != nil {
		helperErr = StartHandleCleanupHelperHook(f)
	} else {
		helperErr = startHandleCleanupHelper(f)
	}
	if helperErr != nil {
		f.Close()
		return claimResult{
			status: "failed", reason: "delete_failed", leftover: path,
			msg: "清理 helper 启动失败；已核准对象保留于恢复路径 " + path + "，未启动异步接管；请保留对象并重新运行 xmochi uninstall 审阅核实，或先确认对象身份后再处理：" + helperErr.Error(),
		}
	}
	// Only after StartProcess succeeded does the helper own an inherited
	// duplicate of the exact file handle and wait for this process to exit.
	f.Close()
	return claimResult{status: "pending_cleanup"}
}

const cleanupHelperScript = `$ErrorActionPreference='Stop'
Add-Type -TypeDefinition @"
using System;
using System.Runtime.InteropServices;
public static class XMochiNativeCleanup {
 [DllImport("kernel32.dll", SetLastError=true)] public static extern uint WaitForSingleObject(IntPtr h, uint ms);
 [DllImport("kernel32.dll", SetLastError=true)] public static extern bool SetFileInformationByHandle(IntPtr hFile, int infoClass, ref DISPOSITION info, uint size);
 [DllImport("kernel32.dll", SetLastError=true)] public static extern bool CloseHandle(IntPtr h);
 public struct DISPOSITION { public uint Flags; }
 public static int Run(long fileHandle, long parentHandle) {
   WaitForSingleObject(new IntPtr(parentHandle), 0xFFFFFFFF);
   var d = new DISPOSITION { Flags = 0x1u | 0x2u | 0x10u };
   bool ok = SetFileInformationByHandle(new IntPtr(fileHandle), 21, ref d, (uint)Marshal.SizeOf(typeof(DISPOSITION)));
   int err = Marshal.GetLastWin32Error();
   CloseHandle(new IntPtr(fileHandle));
   CloseHandle(new IntPtr(parentHandle));
   return ok ? 0 : err;
 }
}
"@
[void][XMochiNativeCleanup]::Run([Convert]::ToInt64($env:XMOCHI_UNINSTALL_FILE_HANDLE),[Convert]::ToInt64($env:XMOCHI_UNINSTALL_PARENT_HANDLE))
`

func startHandleCleanupHelper(f *os.File) error {
	systemRoot := strings.TrimSpace(os.Getenv("SystemRoot"))
	if systemRoot == "" {
		systemRoot = strings.TrimSpace(os.Getenv("windir"))
	}
	if systemRoot == "" {
		return errors.New("SystemRoot is not set")
	}
	ps := filepath.Join(systemRoot, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	if fi, err := os.Lstat(ps); err != nil || isReparseOrSymlink(fi) || fi.IsDir() {
		return errors.New("Windows PowerShell executable is unavailable")
	}
	fh := syscall.Handle(f.Fd())
	if err := winapi.SetHandleInheritable(fh); err != nil {
		return err
	}
	ph, err := syscall.OpenProcess(processSynchronize, true, uint32(os.Getpid()))
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(ph)
	if err := winapi.SetHandleInheritable(ph); err != nil {
		return err
	}
	nul1, nerr := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if nerr != nil {
		return nerr
	}
	defer nul1.Close()
	nul2, nerr := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if nerr != nil {
		return nerr
	}
	defer nul2.Close()
	nul3, nerr := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if nerr != nil {
		return nerr
	}
	defer nul3.Close()
	encoded := encodePowerShell(cleanupHelperScript)
	argv := []string{ps, "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-ExecutionPolicy", "Bypass", "-EncodedCommand", encoded}
	env := append(os.Environ(),
		fmt.Sprintf("XMOCHI_UNINSTALL_FILE_HANDLE=%d", uint64(fh)),
		fmt.Sprintf("XMOCHI_UNINSTALL_PARENT_HANDLE=%d", uint64(ph)),
	)
	attr := &syscall.ProcAttr{
		Dir:   filepath.Dir(ps),
		Env:   env,
		Files: []uintptr{nul1.Fd(), nul2.Fd(), nul3.Fd()},
		Sys: &syscall.SysProcAttr{
			HideWindow:                 true,
			CreationFlags:              createBreakawayFromJob | createNoWindow | createNewProcessGroup,
			AdditionalInheritedHandles: []syscall.Handle{fh, ph},
		},
	}
	pid, _, serr := syscall.StartProcess(ps, argv, attr)
	if serr != nil {
		return serr
	}
	_ = pid
	return nil
}

func prepareDirWritable(path string) (bool, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	if isReparseOrSymlink(fi) || !fi.IsDir() {
		return false, core.NewError("identity_changed", "父目录不是安全目录")
	}
	return false, nil
}

func restoreDirMode(path string, mode os.FileMode) error {
	return nil
}

func isNotEmptyDirErr(err error) bool {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno == syscall.Errno(145) || errno == syscall.Errno(267)
	}
	return false
}

func encodePowerShell(script string) string {
	runes := []rune(script)
	u := make([]uint16, len(runes))
	for i, r := range runes {
		u[i] = uint16(r)
	}
	raw := make([]byte, len(u)*2)
	for i, v := range u {
		raw[2*i] = byte(v)
		raw[2*i+1] = byte(v >> 8)
	}
	return base64.StdEncoding.EncodeToString(raw)
}
