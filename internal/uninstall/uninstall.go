package uninstall

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

// Config controls one uninstall operation. ExecutablePath, StateDir, CacheDir
// and AcquireLock are injected by the CLI/tests; production callers use the
// current executable and Env's OS-derived roots/lock implementation.
type Config struct {
	RunID       string
	Purge       bool
	Executable  string
	StateDir    string
	CacheDir    string
	AcquireLock func(name string) (func(), error)
}

// Plan is a read-only reviewed uninstall plan. Execute revalidates the exact
// same plan before any deletion.
type Plan struct {
	cfg         Config
	out         core.UninstallOutput
	digest      string
	exe         fileSnapshot
	exePath     string
	deleteItems []deleteItem
	layoutDirs  []dirRecord
	stateExists bool
	cacheExists bool
	stateRootFP string
	cacheRootFP string
}

type deleteItem struct {
	outIndex     int
	path         string
	kind         string
	isDir        bool
	fingerprint  string
	info         os.FileInfo
	identity     string
	size         int64
	mtime        int64
	mode         os.FileMode
	digest       string
	metadataOnly bool
}

type fileExpectation struct {
	fingerprint  string
	identity     string
	digest       string
	size         int64
	mtime        int64
	mode         os.FileMode
	metadataOnly bool
	isDir        bool
	info         os.FileInfo
}

func expectationFromSnapshot(s fileSnapshot) fileExpectation {
	return fileExpectation{
		identity: s.identity, digest: s.digest, size: s.size, mode: s.mode, info: s.info,
	}
}

type removeResult struct {
	status   string
	reason   string
	msg      string
	leftover string
}

type claimResult struct {
	status   string
	reason   string
	msg      string
	leftover string
}

type dirRecord struct {
	path        string
	mode        os.FileMode
	fingerprint string
	info        os.FileInfo
}

// Test seams used by package tests for deterministic confirmation/race
// windows. They are nil in production.
var (
	BeforeRevalidateHook          func()
	BeforeExecutableRenameHook    func()
	BeforeItemDeleteHook          func(path string) error
	AfterItemVerifyHook           func(path string)
	BeforeRestoreHook             func(original, moved string)
	BeforeRestoreFallbackHook     func(destination string)
	BeforeExecutableMoveHook      func(quarantine string)
	BeforePrivateMoveHook         func(privateDir string)
	BeforePrivateVerifyHook       func(privatePath string)
	AfterRestoreLinkHook          func(src, dst string)
	BeforePrivateCloseHook        func(privateDir string)
	PrivateCloseQueryHook         func(privateDir string) (os.FileInfo, error)
	ExecutableOriginalLstatHook   func(path string) (os.FileInfo, error)
	RestoreCleanupAfterVerifyHook func(src, dst string) error
)

// forceRestoreFallbackForTest forces restoreNoReplace past the hard-link fast
// path so tests can exercise the no-replace fallback deterministically.
var forceRestoreFallbackForTest bool

// ReadConfirmationChoice follows the existing init confirmation contract:
// only an exact y/yes line (trimmed, lower-cased, newline-terminated) is yes;
// EOF, unterminated input, other answers are no, and cancel wins.
func ReadConfirmationChoice(r io.Reader, cancel <-chan struct{}) (string, bool, error) {
	type res struct {
		line string
		err  error
	}
	ch := make(chan res, 1)
	go func() {
		br := bufio.NewReader(r)
		line, err := br.ReadString('\n')
		ch <- res{line: line, err: err}
	}()
	select {
	case <-cancel:
		return "", true, nil
	case got := <-ch:
		if cancel != nil {
			select {
			case <-cancel:
				return "", true, nil
			default:
			}
		}
		if got.err != nil {
			return "", false, got.err
		}
		ans := strings.ToLower(strings.TrimSpace(got.line))
		if ans == "y" || ans == "yes" {
			return "yes", false, nil
		}
		return "no", false, nil
	}
}

func (p *Plan) cloneOutput() core.UninstallOutput {
	out := p.out
	out.Reasons = append([]string(nil), out.Reasons...)
	if out.Reasons == nil {
		out.Reasons = []string{}
	}
	out.Project = nil
	out.Projects = append([]string(nil), out.Projects...)
	out.Impact = append([]string(nil), out.Impact...)
	out.Items = append([]core.UninstallItem{}, out.Items...)
	out.Retained = append([]string(nil), out.Retained...)
	out.Problems = append([]core.UninstallProblem{}, out.Problems...)
	out.PendingCleanup = append([]string(nil), out.PendingCleanup...)
	return out
}

func (p *Plan) Output() core.UninstallOutput {
	return p.cloneOutput()
}

func (p *Plan) PreflightFailed() bool {
	return len(p.out.Problems) > 0
}

func (p *Plan) markSkipped(out *core.UninstallOutput, reason, message string) {
	for i := range out.Items {
		if out.Items[i].Action == "delete" && out.Items[i].Status == "planned" {
			out.Items[i].Status = "skipped"
			out.Items[i].Reason = reason
			if message != "" {
				out.Items[i].Message = message
			}
		}
	}
	refreshRetained(out)
}

func (p *Plan) RequireConfirmation() core.UninstallOutput {
	out := p.cloneOutput()
	if p.PreflightFailed() {
		return out
	}
	out.Status = "incomplete"
	out.Exit = 2
	out.Result = "confirmation_required"
	out.Reasons = []string{"confirmation_required"}
	out.Message = "需要交互式终端确认，未删除任何文件"
	out.Recovery = "仅在 stdin/stdout 均为终端且未使用 --json 时重新运行 xmochi uninstall [--purge] 并输入 y/yes 确认；本次未删除任何文件。"
	p.markSkipped(&out, "confirmation_required", "未获得交互确认，未删除")
	return out
}

func (p *Plan) Refuse() core.UninstallOutput {
	out := p.cloneOutput()
	if p.PreflightFailed() {
		return out
	}
	out.Status = "incomplete"
	out.Exit = 2
	out.Result = "refused"
	out.Reasons = []string{"confirmation_refused"}
	out.Message = "未确认（默认拒绝）：未删除任何文件"
	out.Recovery = "重新运行并在确认提示输入精确的 y/yes；本次未删除任何文件。"
	p.markSkipped(&out, "confirmation_refused", "用户未确认，未删除")
	return out
}

func (p *Plan) Cancel() core.UninstallOutput {
	out := p.cloneOutput()
	if p.PreflightFailed() {
		return out
	}
	out.Status = "incomplete"
	out.Exit = 2
	out.Result = "canceled"
	out.Reasons = []string{"canceled"}
	out.Message = "已取消：未删除任何文件"
	out.Recovery = "重新运行以重新审阅并确认；本次未删除任何文件。"
	p.markSkipped(&out, "canceled", "已取消，未删除")
	return out
}

func preflightConflictOutput(base core.UninstallOutput, fresh core.UninstallOutput) core.UninstallOutput {
	out := base
	out.Status = "incomplete"
	out.Exit = 2
	out.Result = "conflict"
	out.Problems = append([]core.UninstallProblem{}, fresh.Problems...)
	reasons := []string{"plan_mismatch"}
	for _, code := range uniqueCodes(fresh.Problems) {
		reasons = appendUnique(reasons, code)
	}
	out.Reasons = reasons
	out.Message = "确认后预检未通过，未删除任何文件"
	if len(fresh.Problems) > 0 {
		out.Message += "：" + fresh.Problems[0].Message
	}
	out.Recovery = "按 problems 逐项修正后重新运行；本次未删除任何文件。"
	for i := range out.Items {
		if out.Items[i].Action == "delete" && out.Items[i].Status == "planned" {
			out.Items[i].Status = "skipped"
			out.Items[i].Reason = reasons[0]
			out.Items[i].Message = "确认后预检未通过，未删除"
		}
	}
	refreshRetained(&out)
	return out
}

func conflictOutput(base core.UninstallOutput, message string) core.UninstallOutput {
	out := base
	out.Status = "incomplete"
	out.Exit = 2
	out.Result = "conflict"
	out.Reasons = []string{"plan_mismatch"}
	out.Message = message
	out.Recovery = "确认后检测到路径、文件身份或状态发生变化；未删除变化后的对象。请重新运行 xmochi uninstall [--purge] 审阅当前状态。"
	// Any planned deletion that was not performed is now skipped.
	for i := range out.Items {
		if out.Items[i].Action == "delete" && out.Items[i].Status == "planned" {
			out.Items[i].Status = "skipped"
			out.Items[i].Reason = "plan_mismatch"
			out.Items[i].Message = "确认后发生变化，未删除"
		}
	}
	refreshRetained(&out)
	return out
}

func lockFailure(base core.UninstallOutput, err error) core.UninstallOutput {
	code := codeOf(err, "lock_busy")
	if code == "error" || code == "" {
		code = "lock_busy"
	}
	out := base
	out.Status = "incomplete"
	out.Exit = 2
	out.Result = "preflight_failed"
	out.Reasons = []string{code}
	out.Message = "无法获取并发锁，未删除任何文件：" + err.Error()
	out.Recovery = "等待并发的 init/check/sonar 等操作结束后重试；本次未删除任何文件。"
	lockPath := ""
	if out.StateDir != "" {
		lockPath = filepath.Join(out.StateDir, "locks")
	}
	out.Problems = append(out.Problems, core.UninstallProblem{Code: code, Path: lockPath, Message: err.Error()})
	for i := range out.Items {
		if out.Items[i].Action == "delete" && out.Items[i].Status == "planned" {
			out.Items[i].Status = "skipped"
			out.Items[i].Reason = code
			out.Items[i].Message = "锁竞争，未删除"
		}
	}
	refreshRetained(&out)
	return out
}

// Build performs read-only preflight and constructs the deletion/retention
// plan. It never creates, modifies, or deletes any file.
func Build(cfg Config) *Plan {
	p := &Plan{cfg: cfg}
	p.out = core.UninstallOutput{
		Schema: 1, Command: "uninstall", Run: cfg.RunID, Project: nil,
		Purge: cfg.Purge, Status: "incomplete", Exit: 2, Reasons: []string{},
		Items: []core.UninstallItem{},
	}
	if cfg.Purge {
		p.out.Impact = []string{
			"默认仅移除当前已核准的可执行文件；--purge 额外清理当前 OS 用户可证明归属的 xmochi 本地状态/缓存，不按 PATH 或安装环境变量猜测。",
			"状态根与缓存根由当前 OS 用户所有项目和同机其他 xmochi 安装副本共享；--purge 会清理其中全部可确认的 xmochi 布局，影响所有相关项目和授权/历史/缓存。",
			"不修改 PATH/profile/注册表，不创建服务/自启动/计划任务，不联网；不触碰项目仓库 .xmochi、Git 历史、trust baselinePath、sonar scanner/auto 引用目标、其他安装/程序/用户文件或远端 Sonar 数据。",
			"未知条目、sonar/facts 与并发锁文件/目录保留并在结果中列出；凭据文件仅按路径清理，不读取或输出 token 内容。",
		}
	} else {
		p.out.Impact = []string{
			"仅移除当前已核准的可执行文件；状态根、缓存根、项目仓库 .xmochi、外部引用路径、其他安装/程序和远端数据全部保留。",
			"不修改 PATH/profile/注册表，不清理同目录旧备份/更新/安装残留，不联网。",
		}
	}

	var probs []core.UninstallProblem
	seen := map[string]bool{}
	add := func(code, path, msg string) {
		if code == "" {
			code = "invalid"
		}
		key := code + "\x00" + path + "\x00" + msg
		if seen[key] {
			return
		}
		seen[key] = true
		probs = append(probs, core.UninstallProblem{Code: code, Path: path, Message: msg})
	}

	stateDir := ""
	if cfg.StateDir != "" {
		stateDir = filepath.Clean(cfg.StateDir)
	}
	cacheDir := ""
	if cfg.CacheDir != "" {
		cacheDir = filepath.Clean(cfg.CacheDir)
	}
	p.out.StateDir = stateDir
	p.out.CacheDir = cacheDir

	// Validate state/cache roots (missing roots are allowed and mean nothing to
	// clean). Existing roots must be real directories with safe ownership,
	// permissions, and Windows ACLs (state root owner-only 0700 on POSIX).
	stateExists := false
	stateRootFP := "missing"
	if prob := validatePathBasic(stateDir); prob != nil {
		add(prob.Code, prob.Path, prob.Message)
	} else {
		ex, fi, code, bp, err := inspectPathChain(stateDir, true)
		if code != "" {
			msg := "状态根路径无效"
			if err != nil {
				msg = err.Error()
			}
			add(code, bp, msg)
		} else if ex {
			stateExists = true
			if !fi.IsDir() {
				add("invalid_file", stateDir, "状态根不是目录")
			} else {
				if rerr := checkRootSafePlatform(stateDir, fi, true); rerr != nil {
					add(codeOf(rerr, "untrusted_source"), stateDir, rerr.Error())
				}
				if perr := checkPrivateIsolationParent(stateDir); perr != nil {
					add(codeOf(perr, "untrusted_source"), stateDir, perr.Error())
				}
				if len(probs) == 0 {
					stateRootFP = rootDirFingerprint(stateDir, fi)
				}
			}
		}
	}
	cacheExists := false
	cacheRootFP := "missing"
	if prob := validatePathBasic(cacheDir); prob != nil {
		add(prob.Code, prob.Path, prob.Message)
	} else {
		ex, fi, code, bp, err := inspectPathChain(cacheDir, true)
		if code != "" {
			msg := "缓存根路径无效"
			if err != nil {
				msg = err.Error()
			}
			add(code, bp, msg)
		} else if ex {
			cacheExists = true
			if !fi.IsDir() {
				add("invalid_file", cacheDir, "缓存根不是目录")
			} else {
				if rerr := checkRootSafePlatform(cacheDir, fi, false); rerr != nil {
					add(codeOf(rerr, "untrusted_source"), cacheDir, rerr.Error())
				}
				if perr := checkPrivateIsolationParent(cacheDir); perr != nil {
					add(codeOf(perr, "untrusted_source"), cacheDir, perr.Error())
				}
				if len(probs) == 0 {
					cacheRootFP = rootDirFingerprint(cacheDir, fi)
				}
			}
		}
	}

	// Validate current executable: exact path from os.Executable unless
	// injected by tests. No PATH/env guessing, no symlink/reparse components.
	exeRaw := cfg.Executable
	if exeRaw == "" {
		e, err := os.Executable()
		if err != nil {
			add("invalid_executable", "", "无法定位当前可执行文件："+err.Error())
		} else {
			exeRaw = e
		}
	}
	exePath := ""
	if exeRaw != "" {
		abs, err := filepath.Abs(exeRaw)
		if err != nil {
			add("invalid_executable", exeRaw, "无法规范化可执行路径："+err.Error())
		} else {
			exePath = filepath.Clean(abs)
		}
	}
	p.out.Executable = exePath
	if exePath != "" {
		expected := "xmochi"
		if runtime.GOOS == "windows" {
			expected = "xmochi.exe"
		}
		baseName := filepath.Base(exePath)
		nameOK := baseName == expected
		if runtime.GOOS == "windows" {
			nameOK = strings.EqualFold(baseName, expected)
		}
		if !nameOK {
			add("invalid_executable", exePath, "当前可执行文件名不是预期的 "+expected)
		}
		if prob := validatePathBasic(exePath); prob != nil {
			add(prob.Code, prob.Path, prob.Message)
		} else {
			ex, fi, code, bp, err := inspectPathChain(exePath, false)
			if code != "" {
				msg := "可执行路径无效"
				if err != nil {
					msg = err.Error()
				}
				add(code, bp, msg)
			} else if !ex {
				add("invalid_executable", exePath, "当前可执行文件不存在")
			} else if !fi.Mode().IsRegular() {
				add("invalid_file", exePath, "当前可执行文件不是普通文件")
			} else if runtime.GOOS != "windows" && fi.Mode().Perm()&0o111 == 0 {
				add("invalid_executable", exePath, "当前可执行文件没有执行权限")
			} else if snap, serr := snapshotExecutable(exePath, fi); serr != nil {
				add(codeOf(serr, "invalid_executable"), exePath, serr.Error())
			} else {
				p.exe = snap
				p.exePath = exePath
			}
		}
	}
	if p.exePath != "" {
		if err := preflightExecutableRemovable(p.exePath); err != nil {
			add(codeOf(err, "delete_busy"), pathOfErr(err, p.exePath), err.Error())
		}
	}

	// If invoked through an explicit path containing a symlink/reparse parent
	// (on Linux os.Executable resolves /proc/self/exe to the real target), also
	// reject that invocation path so symlink-based invocation never deletes the
	// resolved target. A bare PATH command name has no separator and is ignored.
	if cfg.Executable == "" && len(os.Args) > 0 && strings.ContainsAny(os.Args[0], `/\`) {
		if invokedAbs, ierr := filepath.Abs(os.Args[0]); ierr == nil {
			invokedClean := filepath.Clean(invokedAbs)
			if invokedClean != exePath {
				if _, _, code, bp, ierr := inspectPathChain(invokedClean, false); code == "unsafe_link" || code == "invalid_path" {
					msg := "调用路径包含符号链接、重解析点或非法组件"
					if ierr != nil {
						msg = ierr.Error()
					}
					add(code, bp, msg)
				}
			}
		}
	}

	// Root overlap and executable-inside-root checks.
	if stateDir != "" && cacheDir != "" && (samePath(stateDir, cacheDir) || pathWithin(stateDir, cacheDir) || pathWithin(cacheDir, stateDir)) {
		add("path_overlap", stateDir, "状态根与缓存根不能相同，也不能互相包含")
	}
	if exePath != "" {
		if stateDir != "" && pathWithin(stateDir, exePath) {
			add("path_overlap", exePath, "当前可执行文件位于状态根内")
		}
		if cacheDir != "" && pathWithin(cacheDir, exePath) {
			add("path_overlap", exePath, "当前可执行文件位于缓存根内")
		}
	}

	// Pending init transaction journal must remain untouched and fail closed.
	if stateExists {
		jpath := filepath.Join(stateDir, "init-transaction.json")
		jfi, jerr := os.Lstat(jpath)
		if jerr == nil {
			if isReparseOrSymlink(jfi) {
				add("unsafe_link", jpath, "待恢复事务日志是符号链接或重解析点")
			} else {
				add("state_busy", jpath, "检测到待恢复的 init 事务日志；请先运行 xmochi init --recover 或确认恢复后再卸载")
			}
		} else if !errors.Is(jerr, os.ErrNotExist) {
			add("invalid_file", jpath, "无法检查待恢复事务日志："+jerr.Error())
		}
	}

	if len(probs) > 0 {
		p.stateExists = stateExists
		p.cacheExists = cacheExists
		p.stateRootFP = stateRootFP
		p.cacheRootFP = cacheRootFP
		p.finishPreflightFailure(probs)
		return p
	}

	p.stateExists = stateExists
	p.cacheExists = cacheExists
	p.stateRootFP = stateRootFP
	p.cacheRootFP = cacheRootFP

	// Building items can discover unsafe layout contents/wrong known types.
	addItem := func(path, kind, action, status, reason, msg string) int {
		idx := len(p.out.Items)
		p.out.Items = append(p.out.Items, core.UninstallItem{
			Path: path, Kind: kind, Action: action, Status: status, Reason: reason, Message: msg,
		})
		return idx
	}
	addRetained := func(path, kind, reason, msg string) {
		addItem(path, kind, "retain", "retained", reason, msg)
	}
	layoutDirSeen := map[string]bool{}
	addDeleteFileKnown := func(path, kind string, fi os.FileInfo) bool {
		fp, err := fileFingerprint(path, fi, true)
		if err != nil {
			add(codeOf(err, "invalid_file"), pathOfErr(err, path), err.Error())
			return false
		}
		digest := ""
		if idx := strings.LastIndex(fp, "|"); idx >= 0 {
			digest = fp[idx+1:]
		}
		idx := addItem(path, kind, "delete", "planned", "", "")
		p.deleteItems = append(p.deleteItems, deleteItem{
			outIndex: idx, path: path, kind: kind, fingerprint: fp, info: fi,
			identity: fileIdentity(path, fi), size: fi.Size(), mtime: fi.ModTime().UnixNano(), mode: fi.Mode().Perm(), digest: digest,
		})
		return true
	}
	addDeleteMetadataFileKnown := func(path, kind string, fi os.FileInfo) bool {
		// Credentials are proven only by path/type/permissions/ACL/owner and
		// metadata identity; their content is never opened or hashed.
		fp := entryFingerprint(path, fi)
		idx := addItem(path, kind, "delete", "planned", "", "")
		p.deleteItems = append(p.deleteItems, deleteItem{
			outIndex: idx, path: path, kind: kind, fingerprint: fp, info: fi,
			identity: fileIdentity(path, fi), size: fi.Size(), mtime: fi.ModTime().UnixNano(), mode: fi.Mode().Perm(), metadataOnly: true,
		})
		return true
	}
	addDeleteEmptyDirKnown := func(path, kind string, fi os.FileInfo) bool {
		idx := addItem(path, kind, "delete", "planned", "", "")
		p.deleteItems = append(p.deleteItems, deleteItem{
			outIndex: idx, path: path, kind: kind, isDir: true, fingerprint: rootDirFingerprint(path, fi), info: fi,
			identity: fileIdentity(path, fi),
		})
		return true
	}
	recordLayoutDir := func(path string, fi os.FileInfo) {
		if layoutDirSeen[path] {
			return
		}
		layoutDirSeen[path] = true
		p.layoutDirs = append(p.layoutDirs, dirRecord{path: path, mode: fi.Mode().Perm(), fingerprint: rootDirFingerprint(path, fi), info: fi})
	}
	appendExecutableItem := func() {
		idx := addItem(p.exePath, "executable", "delete", "planned", "", "")
		p.deleteItems = append(p.deleteItems, deleteItem{
			outIndex: idx, path: p.exePath, kind: "executable",
			fingerprint: p.exe.fingerprint(), info: p.exe.info,
		})
	}

	if !cfg.Purge {
		appendExecutableItem()
		checkPlannedPrivateParents(p.deleteItems, add)
		if len(probs) > 0 {
			p.out.Items = []core.UninstallItem{}
			p.deleteItems = nil
			p.finishPreflightFailure(probs)
			return p
		}
		if stateExists {
			addRetained(stateDir, "state-root", "kept_by_default", "默认卸载保留用户状态/授权/历史数据")
		}
		if cacheExists {
			addRetained(cacheDir, "cache-root", "kept_by_default", "默认卸载保留用户缓存数据")
		}
		refreshRetained(&p.out)
		p.out.Result = "planned"
		p.out.Status = "incomplete"
		p.out.Exit = 2
		p.out.Reasons = []string{}
		p.computeDigest()
		return p
	}

	// Purging only exact v0.4.1-recognized layouts; every file/dir is an
	// individual manifest entry and unknown/foreign objects are retained.
	if cacheExists || stateExists {
		b := &layoutBuilder{
			addProblem:            add,
			addRetained:           addRetained,
			addDeleteFile:         addDeleteFileKnown,
			addDeleteMetadataFile: addDeleteMetadataFileKnown,
			addDeleteEmptyDir:     addDeleteEmptyDirKnown,
			recordLayoutDir:       recordLayoutDir,
		}
		stateScan, cacheScan := "", ""
		if stateExists {
			stateScan = stateDir
		}
		if cacheExists {
			cacheScan = cacheDir
		}
		scanPurgeLayout(b, stateScan, cacheScan)
		sort.Slice(p.layoutDirs, func(i, j int) bool { return p.layoutDirs[i].path < p.layoutDirs[j].path })
	}

	if len(probs) > 0 {
		// Discard partially built items; preflight failure means zero delete
		// and only problems are reported.
		p.out.Items = []core.UninstallItem{}
		p.deleteItems = nil
		p.finishPreflightFailure(probs)
		return p
	}

	// Collect project names and external reference paths before planning the
	// executable (references are always retained and never deleted).
	projects, refs := collectImpact(stateDir)
	p.out.Projects = projects
	if cfg.Purge {
		scope := "未发现可读共享项目"
		if len(projects) > 0 {
			scope = strings.Join(projects, ", ")
		}
		p.out.Impact = append(p.out.Impact,
			"状态根: "+stateDir,
			"缓存根: "+cacheDir,
			"可读到/可推导的共享项目范围: "+scope,
		)
	}
	for _, ref := range refs {
		if ref == "" {
			continue
		}
		// Never allow deleting a path referenced by trust/auto/repo records.
		if refAbs, err := filepath.Abs(ref); err == nil {
			refClean := filepath.Clean(refAbs)
			for _, it := range p.deleteItems {
				if samePath(it.path, refClean) || pathWithin(it.path, refClean) || pathWithin(refClean, it.path) {
					add("reference_conflict", ref, "引用路径与拟删除范围重叠或包含："+it.path)
				}
			}
		}
		addRetained(ref, "reference", "external_reference", "trust/sonar/repo 引用的外部路径保留，不删除")
	}
	if len(probs) > 0 {
		p.out.Items = []core.UninstallItem{}
		p.deleteItems = nil
		p.finishPreflightFailure(probs)
		return p
	}

	appendExecutableItem()
	checkPlannedPrivateParents(p.deleteItems, add)
	if len(probs) > 0 {
		p.out.Items = []core.UninstallItem{}
		p.deleteItems = nil
		p.finishPreflightFailure(probs)
		return p
	}
	refreshRetained(&p.out)
	p.out.Result = "planned"
	p.out.Status = "incomplete"
	p.out.Exit = 2
	p.out.Reasons = []string{}
	p.computeDigest()
	return p
}

func lstatKnown(path string, wantDir bool) (bool, os.FileInfo, *core.UninstallProblem) {
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil, nil
		}
		return false, nil, &core.UninstallProblem{Code: "invalid_file", Path: path, Message: "无法检查路径：" + err.Error()}
	}
	if isReparseOrSymlink(fi) {
		return false, nil, &core.UninstallProblem{Code: "unsafe_link", Path: path, Message: "已知清理路径是符号链接或重解析点"}
	}
	if wantDir {
		if !fi.IsDir() {
			return false, nil, &core.UninstallProblem{Code: "invalid_file", Path: path, Message: "已知清理目录不是目录"}
		}
	} else if !fi.Mode().IsRegular() {
		return false, nil, &core.UninstallProblem{Code: "invalid_file", Path: path, Message: "已知清理文件不是普通文件"}
	}
	return true, fi, nil
}

func checkPlannedPrivateParents(items []deleteItem, add func(code, path, msg string)) {
	seen := map[string]bool{}
	for _, it := range items {
		parent := filepath.Dir(it.path)
		if parent == "" || parent == "." || seen[parent] {
			continue
		}
		seen[parent] = true
		if err := checkPrivateIsolationParent(parent); err != nil {
			code := codeOf(err, "untrusted_source")
			add(code, parent, err.Error())
		}
	}
}

func (p *Plan) finishPreflightFailure(probs []core.UninstallProblem) {
	p.out.Problems = append([]core.UninstallProblem{}, probs...)
	p.out.Result = "preflight_failed"
	p.out.Status = "incomplete"
	p.out.Exit = 2
	p.out.Reasons = uniqueCodes(probs)
	p.out.Message = "预检未通过，未删除任何文件"
	p.out.Recovery = "按 problems 逐项修正后重新运行；本次未删除任何文件。"
	refreshRetained(&p.out)
}

func uniqueCodes(probs []core.UninstallProblem) []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range probs {
		if p.Code == "" || seen[p.Code] {
			continue
		}
		seen[p.Code] = true
		out = append(out, p.Code)
	}
	if out == nil {
		out = []string{}
	}
	return out
}

func (s fileSnapshot) fingerprint() string {
	if s.info == nil {
		return ""
	}
	return fmt.Sprintf("exe|%04o|%d|%s|%s", s.mode, s.size, s.identity, s.digest)
}

func (p *Plan) computeDigest() {
	var b strings.Builder
	fmt.Fprintf(&b, "uninstall-plan-v2\npurge=%t\n", p.cfg.Purge)
	fmt.Fprintf(&b, "executable=%s\t%s\n", p.exePath, p.exe.fingerprint())
	fmt.Fprintf(&b, "state=%s|%t|%s\ncache=%s|%t|%s\n", p.out.StateDir, p.stateExists, p.stateRootFP, p.out.CacheDir, p.cacheExists, p.cacheRootFP)
	for _, it := range p.deleteItems {
		fmt.Fprintf(&b, "delete\t%s\t%s\t%t\t%s\n", it.path, it.kind, it.isDir, it.fingerprint)
	}
	for _, d := range p.layoutDirs {
		fmt.Fprintf(&b, "layout-dir\t%s\t%s\n", d.path, d.fingerprint)
	}
	for _, it := range p.out.Items {
		if it.Action == "retain" {
			fmt.Fprintf(&b, "retain\t%s\t%s\t%s\n", it.Path, it.Kind, it.Reason)
		}
	}
	fmt.Fprintf(&b, "projects=%s\n", strings.Join(p.out.Projects, ","))
	p.digest = core.DigestBytes([]byte(b.String()))
}

func refreshRetained(out *core.UninstallOutput) {
	seen := map[string]bool{}
	list := []string{}
	for _, it := range out.Items {
		if it.Action == "retain" || it.Status == "retained" {
			if it.Path == "" || seen[it.Path] {
				continue
			}
			seen[it.Path] = true
			list = append(list, it.Path)
		}
	}
	out.Retained = list
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

func pathWithin(base, child string) bool {
	if base == "" || child == "" {
		return false
	}
	b, c := filepath.Clean(base), filepath.Clean(child)
	if runtime.GOOS == "windows" {
		b, c = strings.ToLower(b), strings.ToLower(c)
	}
	rel, err := filepath.Rel(b, c)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func stateRootLockName(stateDir string) string {
	p := filepath.Clean(stateDir)
	if real, err := filepath.EvalSymlinks(p); err == nil {
		p = real
	}
	return "state-" + core.DigestBytes([]byte(p))[:24]
}

// Execute revalidates the reviewed plan under locks and performs deletions.
func Execute(p *Plan, cancel <-chan struct{}) core.UninstallOutput {
	out := p.cloneOutput()
	if p.PreflightFailed() {
		return out
	}
	if isCanceled(cancel) {
		return p.Cancel()
	}
	if BeforeRevalidateHook != nil {
		BeforeRevalidateHook()
	}

	// Re-plan once before acquiring locks so a vanished state root is never
	// re-created by lock acquisition and any confirmed change causes zero delete.
	if p.cfg.Executable == "" {
		if cur, err := os.Executable(); err == nil {
			abs, aerr := filepath.Abs(cur)
			if aerr == nil && filepath.Clean(abs) != p.exePath {
				return conflictOutput(p.cloneOutput(), "确认后当前可执行文件路径发生变化，未删除任何文件")
			}
		}
	}
	freshBefore := Build(p.cfg)
	if freshBefore.PreflightFailed() {
		return preflightConflictOutput(p.cloneOutput(), freshBefore.Output())
	}
	if freshBefore.digest != p.digest {
		return conflictOutput(p.cloneOutput(), "确认后检测到路径、文件身份或状态发生变化，未删除任何文件")
	}

	var stateUnlock, sonarUnlock func()
	if p.cfg.Purge && freshBefore.stateExists {
		if p.cfg.AcquireLock == nil {
			return lockFailure(p.cloneOutput(), core.NewError("state_error", "未配置现有锁获取接口"))
		}
		u, err := p.cfg.AcquireLock(stateRootLockName(freshBefore.out.StateDir))
		if err != nil {
			return lockFailure(p.cloneOutput(), err)
		}
		stateUnlock = u
		u2, err := p.cfg.AcquireLock("sonar")
		if err != nil {
			if stateUnlock != nil {
				stateUnlock()
			}
			return lockFailure(p.cloneOutput(), err)
		}
		sonarUnlock = u2
	}
	defer func() {
		if sonarUnlock != nil {
			sonarUnlock()
		}
		if stateUnlock != nil {
			stateUnlock()
		}
	}()

	fresh := Build(p.cfg)
	if fresh.PreflightFailed() {
		return preflightConflictOutput(p.cloneOutput(), fresh.Output())
	}
	if fresh.digest != p.digest {
		return conflictOutput(p.cloneOutput(), "锁内重新校验发现路径、文件身份或状态发生变化，未删除任何文件")
	}
	out = fresh.cloneOutput()

	exeIndex := -1
	for _, it := range fresh.deleteItems {
		if it.kind == "executable" {
			exeIndex = it.outIndex
			break
		}
	}

	// Confirm the current executable can be removed before deleting any data.
	// On Windows this checks DELETE access against the exact file (external
	// occupancy without share-delete or missing delete rights fails here with
	// zero data deletion); POSIX checks the parent directory is writable.
	if fresh.exePath != "" {
		if err := preflightExecutableRemovable(fresh.exePath); err != nil {
			code := codeOf(err, "delete_busy")
			out.Status = "incomplete"
			out.Exit = 2
			out.Result = "preflight_failed"
			out.Reasons = []string{code}
			out.Message = "当前可执行文件不可移除，未删除任何文件：" + err.Error()
			out.Recovery = "解除对当前可执行文件的占用或修复删除权限后重新运行；本次未删除任何文件。"
			out.Problems = append(out.Problems, core.UninstallProblem{Code: code, Path: pathOfErr(err, fresh.exePath), Message: err.Error()})
			for _, it := range fresh.deleteItems {
				if it.kind == "executable" {
					continue
				}
				markItem(&out, it.outIndex, "skipped", code, "可执行文件预检未通过，未删除")
			}
			refreshRetained(&out)
			return out
		}
	}

	layoutDirMap := map[string]dirRecord{}
	for _, d := range fresh.layoutDirs {
		layoutDirMap[d.path] = d
	}
	changedDirs := map[string]os.FileMode{}
	defer func() {
		for path, mode := range changedDirs {
			rec, ok := layoutDirMap[path]
			if !ok {
				continue
			}
			fi, err := os.Lstat(path)
			if err != nil || isReparseOrSymlink(fi) || !fi.IsDir() {
				continue
			}
			if rec.info != nil && !os.SameFile(rec.info, fi) {
				continue
			}
			_ = restoreDirMode(path, mode)
		}
	}()
	ensureParentWritable := func(item deleteItem) error {
		if item.isDir {
			return nil
		}
		parent := filepath.Dir(item.path)
		rec, ok := layoutDirMap[parent]
		if !ok {
			return nil
		}
		fi, err := os.Lstat(parent)
		if err != nil {
			return core.NewError("identity_changed", "父布局目录无法读取："+err.Error())
		}
		if isReparseOrSymlink(fi) || !fi.IsDir() {
			return core.NewError("identity_changed", "父布局目录类型或链接发生变化")
		}
		if rec.info != nil && !os.SameFile(rec.info, fi) {
			return core.NewError("identity_changed", "父布局目录身份发生变化")
		}
		if _, changed := changedDirs[parent]; !changed {
			if rootDirFingerprint(parent, fi) != rec.fingerprint {
				return core.NewError("identity_changed", "父布局目录权限或身份发生变化")
			}
		}
		changed, err := prepareDirWritable(parent)
		if err != nil {
			return core.NewError("delete_failed", "无法调整只读布局目录权限："+err.Error())
		}
		if changed {
			changedDirs[parent] = rec.mode
		}
		return nil
	}

	// Delete non-executable items first (cache then state), keeping the current
	// executable until all prior cleanup succeeds. Only the confirmed manifest
	// is executed; no directory is re-enumerated for deletion.
	var failedReason string
	deletedAny := false
	for _, it := range fresh.deleteItems {
		if it.kind == "executable" {
			continue
		}
		if failedReason != "" {
			markItem(&out, it.outIndex, "skipped", "prior_failure", "前置清理失败，保留待重试")
			continue
		}
		if isCanceled(cancel) {
			markItem(&out, it.outIndex, "skipped", "canceled", "已取消，未删除")
			continue
		}
		if perr := ensureParentWritable(it); perr != nil {
			markItem(&out, it.outIndex, "failed", codeOf(perr, "identity_changed"), perr.Error())
			failedReason = codeOf(perr, "identity_changed")
			continue
		}
		status, reason, msg := executeDeleteItem(it, &out)
		markItem(&out, it.outIndex, status, reason, msg)
		switch status {
		case "deleted":
			deletedAny = true
		case "failed", "retained", "pending_cleanup":
			failedReason = reason
			if failedReason == "" {
				failedReason = "delete_failed"
			}
		}
	}

	if failedReason != "" {
		if exeIndex >= 0 {
			markItem(&out, exeIndex, "retained", "prior_failure", "前置清理失败，保留当前可执行文件以便修复后重试")
		}
		finishFailure(&out, deletedAny, failedReason, "前置清理未完成，保留当前可执行文件")
		return out
	}
	if isCanceled(cancel) {
		if exeIndex >= 0 {
			markItem(&out, exeIndex, "skipped", "canceled", "已取消，未删除")
		}
		out.Status = "incomplete"
		out.Exit = 2
		out.Result = "canceled"
		out.Reasons = []string{"canceled"}
		out.Message = "已取消：已安全完成的前置项按实际结果列出，其余未删除"
		out.Recovery = "重新运行 xmochi uninstall [--purge] 会重新核实当前实际状态。"
		refreshRetained(&out)
		return out
	}
	if exeIndex < 0 {
		finishFailure(&out, deletedAny, "invalid_plan", "卸载计划缺少当前可执行文件项，未删除可执行文件")
		return out
	}

	res := executeExecutable(fresh, &out, exeIndex)
	markItem(&out, exeIndex, res.status, res.reason, res.msg)
	if res.pendingPath != "" {
		out.PendingCleanup = appendUnique(out.PendingCleanup, res.pendingPath)
	}
	if res.leftover != "" {
		reason := res.reason
		if reason == "" {
			reason = "delete_failed"
		}
		out.Items = append(out.Items, core.UninstallItem{
			Path: res.leftover, Kind: "quarantine", Action: "retain", Status: "retained",
			Reason: reason, Message: "未完成删除对象保留于恢复路径，请重新运行 xmochi uninstall 审阅核实；请保留对象并重新运行 xmochi uninstall 审阅核实，或先确认对象身份后再处理",
		})
	}
	switch res.status {
	case "deleted":
		out.Status = "pass"
		out.Exit = 0
		out.Reasons = []string{}
		out.Problems = nil
		if fresh.cfg.Purge {
			out.Result = "purged"
			out.Message = "已清理当前用户可证明归属的 xmochi 本地数据并移除当前可执行文件"
		} else {
			out.Result = "uninstalled"
			out.Message = "已移除当前 xmochi 可执行文件；用户数据保留"
		}
		out.Recovery = ""
	case "pending_cleanup":
		out.Status = "incomplete"
		out.Exit = 2
		out.Result = "pending_cleanup"
		out.Reasons = []string{"pending_cleanup"}
		out.Message = "当前运行中的可执行文件已改名为暂存路径，并已由系统清理 helper 接管精确对象句柄，将在进程退出后自动删除；尚未确认消失"
		out.Recovery = "退出后由新的隔离会话核实原路径与 pendingCleanup 路径状态；若仍残留，请保留对象并重新运行 xmochi uninstall 审阅核实，或先确认对象身份后再处理。"
	case "retained":
		finishFailure(&out, deletedAny, res.reason, "处理当前可执行文件未完成")
	default:
		reason := res.reason
		if reason == "" {
			reason = "delete_failed"
		}
		if reason == "plan_mismatch" && !deletedAny {
			out.Status = "incomplete"
			out.Exit = 2
			out.Result = "conflict"
			out.Reasons = []string{"plan_mismatch"}
			out.Message = "确认后当前可执行文件发生变化，未删除变化后的对象"
			out.Recovery = "重新运行 xmochi uninstall [--purge] 审阅当前状态。"
		} else {
			finishFailure(&out, deletedAny, reason, "处理当前可执行文件失败")
		}
	}
	refreshRetained(&out)
	return out
}

type restoreOutcome struct {
	linkCreated      bool
	restoredVerified bool
}

type exeResult struct {
	status      string
	reason      string
	msg         string
	pendingPath string
	leftover    string
}

func executeExecutable(p *Plan, out *core.UninstallOutput, idx int) exeResult {
	// Revalidate exact executable snapshot before any rename.
	if err := p.exe.matchesPath(p.exePath); err != nil {
		return exeResult{status: "retained", reason: "plan_mismatch", msg: "确认后当前可执行文件发生变化，未删除：" + err.Error()}
	}
	if _, _, code, bp, err := inspectPathChain(p.exePath, false); code != "" {
		msg := "可执行路径发生变化"
		if err != nil {
			msg = err.Error()
		}
		return exeResult{status: "retained", reason: "plan_mismatch", msg: msg + "：" + bp}
	}
	if BeforeExecutableRenameHook != nil {
		BeforeExecutableRenameHook()
	}

	dir := filepath.Dir(p.exePath)
	quarantine := ""
	for attempt := 0; attempt < 8; attempt++ {
		var rnd [8]byte
		if _, err := rand.Read(rnd[:]); err != nil {
			return exeResult{status: "failed", reason: "delete_failed", msg: "无法生成暂存名：" + err.Error()}
		}
		cand := filepath.Join(dir, ".xmochi-uninstall-"+hex.EncodeToString(rnd[:])+".tmp")
		if _, err := os.Lstat(cand); errors.Is(err, os.ErrNotExist) {
			quarantine = cand
			break
		}
	}
	if quarantine == "" {
		return exeResult{status: "failed", reason: "delete_failed", msg: "无法分配唯一的同目录暂存名"}
	}

	if BeforeExecutableMoveHook != nil {
		BeforeExecutableMoveHook(quarantine)
	}
	if err := renamePath(p.exePath, quarantine); err != nil {
		if isTargetExistsErr(err) {
			return exeResult{status: "failed", reason: "plan_mismatch", msg: "暂存目标名已存在或并发出现，未覆盖目标且当前可执行文件保持原路径可用：" + err.Error()}
		}
		if _, lerr := os.Lstat(quarantine); lerr == nil {
			return exeResult{status: "failed", reason: "plan_mismatch", msg: "暂存目标名已存在或并发出现，未覆盖目标且当前可执行文件保持原路径可用：" + err.Error()}
		}
		return exeResult{status: "failed", reason: "delete_failed", msg: "无法将当前可执行文件改名为同目录暂存名：" + err.Error()}
	}

	// Verify the exact object we moved. If it is not our approved snapshot
	// (for example update raced in right before rename), restore it without
	// overwriting anything and do not delete it.
	if err := p.exe.matchesPath(quarantine); err != nil {
		expectedChanged, capErr := captureRestoreExpectation(quarantine)
		if BeforeRestoreHook != nil {
			BeforeRestoreHook(p.exePath, quarantine)
		}
		if capErr != nil {
			return exeResult{status: "failed", reason: "plan_mismatch", msg: "确认后当前可执行文件被替换，且无法捕获暂存对象恢复预期；保留于 " + quarantine + " 未删除：" + capErr.Error(), leftover: quarantine}
		}
		outcome, rerr := restoreNoReplaceChecked(quarantine, p.exePath, expectedChanged)
		if outcome.restoredVerified && rerr == nil {
			return exeResult{status: "retained", reason: "plan_mismatch", msg: "确认后当前可执行文件被替换；已将变化后的对象恢复到原路径，未删除：" + err.Error()}
		}
		if outcome.restoredVerified && rerr != nil {
			return exeResult{status: "failed", reason: "plan_mismatch", msg: "原路径已确认恢复为核准对象（原件已恢复），但暂存副本残留于 " + quarantine + "：" + rerr.Error(), leftover: quarantine}
		}
		if outcome.linkCreated {
			return exeResult{status: "failed", reason: "plan_mismatch", msg: "确认后检测到变化后的可执行文件；恢复链接已创建但未核实原核准对象恢复到原路径，原路径 " + p.exePath + " 与暂存路径 " + quarantine + " 保留未删除/未覆盖：" + rerr.Error(), leftover: quarantine}
		}
		return exeResult{status: "failed", reason: "plan_mismatch", msg: "确认后检测到变化后的可执行文件，无法恢复原路径；已保留于 " + quarantine + "，未删除该对象：" + rerr.Error(), leftover: quarantine}
	}

	// If a new executable appeared at the original path after our rename, keep
	// it untouched; only handle the old approved object.
	var originalLstatErr error
	if ExecutableOriginalLstatHook != nil {
		_, originalLstatErr = ExecutableOriginalLstatHook(p.exePath)
	} else {
		_, originalLstatErr = os.Lstat(p.exePath)
	}
	if originalLstatErr == nil {
		res := removeClaimedPlatform(quarantine, p.exe)
		msg := "确认后原路径出现新的可执行文件，已保留未删除；旧可执行文件已改名至 " + quarantine
		reason := "plan_mismatch"
		switch res.status {
		case "deleted":
			return exeResult{status: "retained", reason: reason, msg: msg}
		case "pending_cleanup":
			if res.msg != "" {
				return exeResult{status: "failed", reason: reason, msg: msg + "，且清理 helper 启动失败：" + res.msg, leftover: quarantine}
			}
			return exeResult{status: "retained", reason: reason, msg: msg + "；已由系统清理 helper 接管精确对象句柄，将在退出后清理旧对象", pendingPath: quarantine}
		case "retained":
			out.Items = append(out.Items, core.UninstallItem{
				Path: quarantine, Kind: "quarantine", Action: "retain", Status: "retained",
				Reason: res.reason, Message: "旧可执行文件暂存路径状态：" + res.reason + "；已保留，请保留对象并重新运行 xmochi uninstall 审阅核实，或先确认对象身份后再处理：" + res.msg,
			})
			return exeResult{status: "failed", reason: reason, msg: msg + "；旧对象状态 " + res.reason + "：" + res.msg}
		default:
			return exeResult{status: "failed", reason: reason, msg: msg + "；旧对象删除失败并保留于 " + quarantine + "：" + res.msg, leftover: quarantine}
		}
	} else if !errors.Is(originalLstatErr, os.ErrNotExist) {
		return exeResult{status: "failed", reason: "plan_mismatch", msg: "改名后无法确认原路径状态，对象保留于 " + quarantine + "：" + originalLstatErr.Error(), leftover: quarantine}
	}

	res := removeClaimedPlatform(quarantine, p.exe)
	switch res.status {
	case "deleted":
		return exeResult{status: "deleted"}
	case "pending_cleanup":
		if res.msg != "" {
			return exeResult{status: "failed", reason: "delete_failed", msg: res.msg, leftover: quarantine}
		}
		return exeResult{
			status: "pending_cleanup", reason: "windows_running",
			msg:         "当前运行中的可执行文件已改名为 " + quarantine + "；已由系统清理 helper 接管精确对象句柄，将在本进程退出后自动删除；尚未确认消失。",
			pendingPath: quarantine,
		}
	case "retained":
		return exeResult{status: "retained", reason: res.reason, msg: res.msg, leftover: res.leftover}
	case "failed":
		if res.leftover != "" {
			if res.reason == "plan_mismatch" && res.leftover != quarantine {
				outcome, rerr := restoreNoReplaceChecked(quarantine, p.exePath, expectationFromSnapshot(p.exe))
				if outcome.restoredVerified && rerr == nil {
					return exeResult{status: "failed", reason: res.reason, msg: res.msg + "；当前可执行文件已确认恢复原路径", leftover: res.leftover}
				}
				if outcome.restoredVerified && rerr != nil {
					return exeResult{status: "failed", reason: res.reason, msg: res.msg + "；原路径已确认恢复为核准对象（原件已恢复），但暂存副本残留于 " + quarantine + "：" + rerr.Error(), leftover: res.leftover}
				}
				if outcome.linkCreated {
					return exeResult{status: "failed", reason: res.reason, msg: res.msg + "；恢复链接已创建但未核实原核准对象恢复到原路径，原路径 " + p.exePath + " 与暂存路径 " + quarantine + " 保留未删除/未覆盖：" + rerr.Error(), leftover: res.leftover}
				}
			}
			return exeResult{status: "failed", reason: res.reason, msg: res.msg, leftover: res.leftover}
		}
		derr := core.NewError(res.reason, res.msg)
		if BeforeRestoreHook != nil {
			BeforeRestoreHook(p.exePath, quarantine)
		}
		outcome, rerr := restoreNoReplaceChecked(quarantine, p.exePath, expectationFromSnapshot(p.exe))
		if outcome.restoredVerified {
			msg := "删除当前可执行文件失败；原路径已确认恢复为核准对象（原件已恢复）：" + derr.Error()
			if rerr != nil {
				msg += "；暂存路径仍残留于 " + quarantine + "：" + rerr.Error()
				return exeResult{status: "failed", reason: "delete_failed", msg: msg, leftover: quarantine}
			}
			return exeResult{status: "failed", reason: "delete_failed", msg: msg}
		}
		if outcome.linkCreated {
			return exeResult{status: "failed", reason: "identity_changed", msg: "删除当前可执行文件失败；恢复链接已创建但未核实原核准对象恢复到原路径，原路径 " + p.exePath + " 与暂存路径 " + quarantine + " 保留未删除/未覆盖：" + rerr.Error() + "；删除失败原因：" + derr.Error(), leftover: quarantine}
		}
		return exeResult{status: "failed", reason: "delete_failed", msg: "删除当前可执行文件失败，原路径已空出，对象保留于 " + quarantine + "：" + rerr.Error() + "；删除失败原因：" + derr.Error(), leftover: quarantine}
	}
	return exeResult{status: "failed", reason: "delete_failed", msg: "删除当前可执行文件失败"}
}

func executeDeleteItem(it deleteItem, out *core.UninstallOutput) (string, string, string) {
	if BeforeItemDeleteHook != nil {
		if err := BeforeItemDeleteHook(it.path); err != nil {
			return "failed", codeOf(err, "delete_failed"), err.Error()
		}
	}
	fi, err := os.Lstat(it.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "skipped", "not_found", ""
		}
		return "failed", "delete_failed", err.Error()
	}
	if isReparseOrSymlink(fi) {
		return "failed", "unsafe_link", "路径变为符号链接或重解析点，拒绝删除"
	}
	if it.isDir {
		if !fi.IsDir() {
			return "failed", "identity_changed", "目录类型已变化"
		}
		if it.info != nil && !os.SameFile(it.info, fi) {
			return "failed", "identity_changed", "目录身份已变化"
		}
		if AfterItemVerifyHook != nil {
			AfterItemVerifyHook(it.path)
		}
		res := removeEmptyDirPlatform(it.path, it.info, it.identity)
		if res.leftover != "" && out != nil {
			out.Items = append(out.Items, core.UninstallItem{
				Path: res.leftover, Kind: "quarantine", Action: "retain", Status: "retained",
				Reason: res.reason, Message: "未完成删除对象保留于恢复路径，请重新运行 xmochi uninstall 审阅核实，不要清理未核实对象",
			})
		}
		if res.status == "retained" && res.reason == "not_empty" {
			if entries, rerr := os.ReadDir(it.path); rerr == nil {
				for _, ent := range entries {
					if out != nil {
						out.Items = append(out.Items, core.UninstallItem{
							Path: filepath.Join(it.path, ent.Name()), Kind: "unexpected-entry",
							Action: "retain", Status: "retained", Reason: "plan_mismatch",
							Message: "确认后新增或剩余对象，保留不删除",
						})
					}
				}
			}
		}
		return res.status, res.reason, res.msg
	}
	if !fi.Mode().IsRegular() {
		return "failed", "identity_changed", "文件类型已变化"
	}
	if it.metadataOnly {
		if entryFingerprint(it.path, fi) != it.fingerprint {
			return "failed", "identity_changed", "文件元数据或身份已变化，拒绝删除"
		}
	} else {
		fp, ferr := fileFingerprint(it.path, fi, true)
		if ferr != nil {
			return "failed", codeOf(ferr, "identity_changed"), ferr.Error()
		}
		if fp != it.fingerprint {
			return "failed", "identity_changed", "文件内容或身份已变化，拒绝删除"
		}
	}
	if AfterItemVerifyHook != nil {
		AfterItemVerifyHook(it.path)
	}
	exp := fileExpectation{
		fingerprint: it.fingerprint, identity: it.identity, digest: it.digest,
		size: it.size, mtime: it.mtime, mode: it.mode, metadataOnly: it.metadataOnly,
		info: it.info,
	}
	res := removeFilePlatform(it.path, exp)
	if res.leftover != "" && out != nil {
		out.Items = append(out.Items, core.UninstallItem{
			Path: res.leftover, Kind: "quarantine", Action: "retain", Status: "retained",
			Reason: res.reason, Message: "未完成删除对象保留于恢复路径，请重新运行 xmochi uninstall 审阅核实，不要清理未核实对象",
		})
	}
	return res.status, res.reason, res.msg
}

func markItem(out *core.UninstallOutput, idx int, status, reason, msg string) {
	if idx < 0 || idx >= len(out.Items) {
		return
	}
	out.Items[idx].Status = status
	out.Items[idx].Reason = reason
	out.Items[idx].Message = msg
}

func finishFailure(out *core.UninstallOutput, deletedAny bool, reason, prefix string) {
	if out == nil {
		return
	}
	out.Status = "incomplete"
	out.Exit = 2
	if deletedAny {
		out.Result = "partial_failed"
		out.Reasons = []string{reason}
	} else if reason == "identity_changed" || reason == "plan_mismatch" || reason == "not_empty" || reason == "replaced" {
		out.Result = "conflict"
		out.Reasons = []string{"plan_mismatch"}
		if reason == "replaced" {
			out.Reasons = append(out.Reasons, "replaced")
		}
	} else {
		out.Result = "failed"
		out.Reasons = []string{reason}
	}
	out.Message = prefix
	out.Recovery = "修复权限、占用或状态冲突后重新运行 xmochi uninstall [--purge]；会重新核实实际状态，已删除项不会重复误判，剩余项继续清理。"
	refreshRetained(out)
	refreshRemainingRetained(out)
}

func refreshRemainingRetained(out *core.UninstallOutput) {
	if out == nil {
		return
	}
	seen := map[string]bool{}
	for _, p := range out.Retained {
		seen[p] = true
	}
	for _, it := range out.Items {
		if it.Action != "delete" || it.Path == "" || seen[it.Path] {
			continue
		}
		switch it.Status {
		case "failed", "retained", "pending_cleanup", "skipped":
			seen[it.Path] = true
			out.Retained = append(out.Retained, it.Path)
		}
	}
}

func appendUnique(xs []string, v string) []string {
	if v == "" {
		return xs
	}
	for _, x := range xs {
		if x == v {
			return xs
		}
	}
	return append(xs, v)
}

func isCanceled(cancel <-chan struct{}) bool {
	if cancel == nil {
		return false
	}
	select {
	case <-cancel:
		return true
	default:
		return false
	}
}

func readRegularLimited(path string, limit int64) ([]byte, bool) {
	fi, err := os.Lstat(path)
	if err != nil || isReparseOrSymlink(fi) || !fi.Mode().IsRegular() {
		return nil, false
	}
	f, err := openReadNoFollow(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || !os.SameFile(fi, st) {
		return nil, false
	}
	if fi.Size() > limit || st.Size() > limit {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, false
	}
	return data, true
}

func readRegularLimitedExists(path string, limit int64) (bool, []byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil, nil
		}
		return true, nil, err
	}
	if isReparseOrSymlink(fi) || !fi.Mode().IsRegular() {
		return true, nil, core.NewError("invalid_file", "expected a regular file")
	}
	if fi.Size() > limit {
		return true, nil, core.NewError("file_too_large", "file exceeds size limit")
	}
	data, ok := readRegularLimited(path, limit)
	if !ok {
		return true, nil, core.NewError("invalid_file", "file unreadable or over limit")
	}
	return true, data, nil
}

// hashRegularLimited streams a regular file digest with a strict byte limit;
// it never loads the file content into memory.
func hashRegularLimited(path string, limit int64) (bool, string, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, "", nil
		}
		return true, "", err
	}
	if isReparseOrSymlink(fi) || !fi.Mode().IsRegular() {
		return true, "", core.NewError("invalid_file", "expected a regular file")
	}
	if fi.Size() > limit {
		return true, "", core.NewError("file_too_large", "file exceeds size limit")
	}
	f, err := openReadNoFollow(path)
	if err != nil {
		return true, "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || !os.SameFile(fi, st) {
		return true, "", core.NewError("identity_changed", "file changed while opening")
	}
	if st.Size() > limit {
		return true, "", core.NewError("file_too_large", "file exceeds size limit")
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, limit+1))
	if err != nil {
		return true, "", err
	}
	if n > limit {
		return true, "", core.NewError("file_too_large", "file exceeds size limit")
	}
	return true, hex.EncodeToString(h.Sum(nil)), nil
}

func collectImpact(stateDir string) (projects []string, refs []string) {
	projectSet := map[string]bool{}
	addProject := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
			return
		}
		projectSet[name] = true
	}
	refSet := map[string]bool{}
	addRef := func(p string) {
		if strings.TrimSpace(p) == "" {
			return
		}
		refSet[p] = true
	}
	if stateDir == "" {
		return nil, nil
	}
	// Project names from directory/file names of project-scoped layout.
	for _, dir := range []string{"registry", "sealed", "plans", "proposals", "repos"} {
		if entries, err := os.ReadDir(filepath.Join(stateDir, dir)); err == nil {
			for _, ent := range entries {
				if ent.IsDir() {
					addProject(ent.Name())
				}
			}
		}
	}
	for _, dir := range []string{filepath.Join("sonar", "bindings"), filepath.Join("sonar", "auto"), filepath.Join("sonar", "credentials")} {
		if entries, err := os.ReadDir(filepath.Join(stateDir, dir)); err == nil {
			for _, ent := range entries {
				if ent.IsDir() {
					addProject(ent.Name())
				} else if strings.HasSuffix(ent.Name(), ".json") {
					addProject(strings.TrimSuffix(ent.Name(), ".json"))
				}
			}
		}
	}
	if raw, ok := readRegularLimited(filepath.Join(stateDir, "trust.json"), 16<<20); ok {
		var doc struct {
			Projects map[string]struct {
				Root         string `json:"root"`
				BaselinePath string `json:"baselinePath"`
			} `json:"projects"`
		}
		if err := json.Unmarshal(raw, &doc); err == nil {
			for name, tp := range doc.Projects {
				addProject(name)
				addRef(tp.Root)
				addRef(tp.BaselinePath)
			}
		}
	}
	if entries, err := os.ReadDir(filepath.Join(stateDir, "sonar", "auto")); err == nil {
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
				continue
			}
			raw, ok := readRegularLimited(filepath.Join(stateDir, "sonar", "auto", ent.Name()), 1<<20)
			if !ok {
				continue
			}
			var doc struct {
				Project       string `json:"project"`
				Root          string `json:"root"`
				Scanner       string `json:"scanner"`
				RepoCommonDir string `json:"repoCommonDir"`
			}
			if err := json.Unmarshal(raw, &doc); err == nil {
				addProject(doc.Project)
				addRef(doc.Root)
				addRef(doc.Scanner)
				addRef(doc.RepoCommonDir)
			}
		}
	}
	if entries, err := os.ReadDir(filepath.Join(stateDir, "repos")); err == nil {
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
				continue
			}
			raw, ok := readRegularLimited(filepath.Join(stateDir, "repos", ent.Name()), 1<<20)
			if !ok {
				continue
			}
			var doc struct {
				Project       string `json:"project"`
				Root          string `json:"root"`
				RepoCommonDir string `json:"repoCommonDir"`
			}
			if err := json.Unmarshal(raw, &doc); err == nil {
				addProject(doc.Project)
				addRef(doc.Root)
				addRef(doc.RepoCommonDir)
			}
		}
	}
	for name := range projectSet {
		projects = append(projects, name)
	}
	sort.Strings(projects)
	for ref := range refSet {
		refs = append(refs, ref)
	}
	sort.Strings(refs)
	return projects, refs
}
