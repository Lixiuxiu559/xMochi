package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

const initJournalRel = "init-transaction.json"

// Independent safety cap for the encoded transaction journal. It stays well
// below the generic protected-file read limit (64 MiB) so a journal written by
// commit is always readable by recovery.
const initJournalMaxBytes = 16 << 20

// initStateLockAttemptHook is a package-internal deterministic test seam for
// observing exclusive state-root lock contention without sleeps.
var initStateLockAttemptHook func(attempt int, busy bool)

// initRecoveryBeforeApplyHook and initRecoveryBeforeCleanupHook are
// package-internal deterministic test seams around the approved-journal
// recovery boundary.
var initRecoveryBeforeApplyHook func()
var initRecoveryBeforeCleanupHook func()

type initJournalStateFile struct {
	Rel          string   `json:"rel"`
	Existed      bool     `json:"existed"`
	Mode         uint32   `json:"mode,omitempty"`
	Data         []byte   `json:"data,omitempty"`
	NewData      []byte   `json:"newData"`
	NewMode      uint32   `json:"newMode,omitempty"`
	ExistingDirs []string `json:"existingDirs,omitempty"`
}

type initJournal struct {
	Schema            int                    `json:"schema"`
	Root              string                 `json:"root"`
	ConfigRel         string                 `json:"configRel"`
	ConfigExisted     bool                   `json:"configExisted"`
	ConfigMode        uint32                 `json:"configMode,omitempty"`
	ConfigData        []byte                 `json:"configData,omitempty"`
	ConfigChanged     bool                   `json:"configChanged,omitempty"`
	ConfigNewData     []byte                 `json:"configNewData,omitempty"`
	ConfigNewMode     uint32                 `json:"configNewMode,omitempty"`
	ConfigDirsExisted []string               `json:"configDirsExisted,omitempty"`
	StateFiles        []initJournalStateFile `json:"stateFiles"`
}

func parseInitJournal(raw []byte) (*initJournal, *core.Error) {
	var j initJournal
	if err := json.Unmarshal(raw, &j); err != nil {
		return nil, core.NewError("state_error", "初始化事务日志无法解析: "+err.Error())
	}
	if j.Schema != 1 || j.Root == "" || !filepath.IsAbs(j.Root) || j.ConfigRel == "" || !safeRelPath(j.ConfigRel) {
		return nil, core.NewError("state_error", "初始化事务日志字段无效")
	}
	for _, sf := range j.StateFiles {
		if sf.Rel == "" || sf.Rel == initJournalRel || !safeRelPath(sf.Rel) {
			return nil, core.NewError("state_error", "初始化事务日志状态路径无效")
		}
		for _, d := range sf.ExistingDirs {
			if d == "" || d == "." || !safeRelPath(d) {
				return nil, core.NewError("state_error", "初始化事务日志已存在目录路径无效")
			}
		}
	}
	for _, d := range j.ConfigDirsExisted {
		if d == "" || d == "." || !safeRelPath(d) {
			return nil, core.NewError("state_error", "初始化事务日志配置目录路径无效")
		}
	}
	return &j, nil
}

type initJournalInspection struct {
	Present bool
	Journal *initJournal
	Raw     []byte
	Digest  string
	Err     *core.Error // read or parse failure; callers must fail closed
	ReadErr bool
}

// inspectPendingInitJournal distinguishes absent, present-valid, and
// unreadable/unparsable states without writing anything. A read error is never
// collapsed into "absent".
func (a *App) inspectPendingInitJournal() initJournalInspection {
	raw, present, err := a.b.ReadStateFileRaw(initJournalRel)
	if err != nil {
		code := errCode(err)
		if code == "" || code == "error" {
			code = "state_error"
		}
		return initJournalInspection{Err: core.NewError(code, "读取初始化事务日志失败："+err.Error()), ReadErr: true}
	}
	if !present {
		return initJournalInspection{}
	}
	dig := core.DigestBytes(raw)
	j, xe := parseInitJournal(raw)
	if xe != nil {
		return initJournalInspection{Present: true, Raw: raw, Digest: dig, Err: xe}
	}
	return initJournalInspection{Present: true, Journal: j, Raw: raw, Digest: dig}
}

func newStateFileExistedDirs(stateRoot, rel string) []string {
	dir := path.Dir(rel)
	if dir == "." || dir == "/" || dir == "" {
		return nil
	}
	segments := strings.Split(dir, "/")
	var out []string
	curRel := ""
	for _, seg := range segments {
		if seg == "" || seg == "." {
			continue
		}
		if curRel == "" {
			curRel = seg
		} else {
			curRel += "/" + seg
		}
		fi, err := os.Lstat(filepath.Join(stateRoot, filepath.FromSlash(curRel)))
		if err == nil && fi.IsDir() && !isLinkOrReparse(fi) {
			out = append(out, curRel)
		}
	}
	return out
}

func newWorkspaceExistedDirs(root, rel string) []string {
	dir := path.Dir(strings.ReplaceAll(filepath.ToSlash(rel), "\\", "/"))
	if dir == "." || dir == "/" || dir == "" {
		return nil
	}
	segments := strings.Split(dir, "/")
	var out []string
	curRel := ""
	for _, seg := range segments {
		if seg == "" || seg == "." {
			continue
		}
		if curRel == "" {
			curRel = seg
		} else {
			curRel += "/" + seg
		}
		fi, err := os.Lstat(filepath.Join(root, filepath.FromSlash(curRel)))
		if err == nil && fi.IsDir() && !isLinkOrReparse(fi) {
			out = append(out, curRel)
		}
	}
	return out
}

func isLinkOrReparse(fi os.FileInfo) bool {
	return fi != nil && fi.Mode()&os.ModeSymlink != 0
}

func (a *App) removeNewStateParentDirs(rel string, existing []string) {
	existingSet := map[string]bool{}
	for _, d := range existing {
		existingSet[d] = true
	}
	dir := path.Dir(rel)
	if dir == "." || dir == "/" || dir == "" {
		return
	}
	stateRoot := filepath.Clean(a.b.StatePath())
	if real, err := filepath.EvalSymlinks(stateRoot); err == nil {
		stateRoot = real
	}
	curRel := dir
	var dirs []string
	for curRel != "." && curRel != "/" && curRel != "" {
		if existingSet[curRel] {
			break
		}
		dirs = append(dirs, filepath.Join(stateRoot, filepath.FromSlash(curRel)))
		next := path.Dir(curRel)
		if next == curRel {
			break
		}
		curRel = next
	}
	a.b.RemoveEmptyDirs(dirs)
}

func (a *App) removeNewWorkspaceParentDirs(root, rel string, existing []string) {
	existingSet := map[string]bool{}
	for _, d := range existing {
		existingSet[d] = true
	}
	dir := path.Dir(strings.ReplaceAll(filepath.ToSlash(rel), "\\", "/"))
	if dir == "." || dir == "/" || dir == "" {
		return
	}
	curRel := dir
	var dirs []string
	for curRel != "." && curRel != "/" && curRel != "" {
		if existingSet[curRel] {
			break
		}
		dirs = append(dirs, filepath.Join(root, filepath.FromSlash(curRel)))
		next := path.Dir(curRel)
		if next == curRel {
			break
		}
		curRel = next
	}
	a.b.RemoveEmptyDirs(dirs)
}

func (a *App) stateRootLockName() string {
	p := filepath.Clean(a.b.StatePath())
	if real, err := filepath.EvalSymlinks(p); err == nil {
		p = real
	}
	return "state-" + core.DigestBytes([]byte(p))[:24]
}

func (a *App) acquireStateSessionLock() (func(), *core.Error) {
	name := a.stateRootLockName()
	deadline := time.Now().Add(150 * time.Millisecond)
	attempt := 0
	for {
		unlock, err := a.b.AcquireLock(name)
		if err == nil {
			if initStateLockAttemptHook != nil {
				initStateLockAttemptHook(attempt, false)
			}
			return unlock, nil
		}
		if errCode(err) != "lock_busy" {
			return nil, core.NewError(errCode(err), "无法获取共享状态根锁："+err.Error())
		}
		if initStateLockAttemptHook != nil {
			initStateLockAttemptHook(attempt, true)
		}
		attempt++
		// If a shared lock can still be taken, the current holder is only a
		// short-lived committed-state reader, not another exclusive writer.
		// Retry briefly for readers; exclusive writers fail immediately so
		// competing init transactions still conflict without waiting.
		sharedUnlock, sharedErr := a.b.AcquireSharedLock(name)
		if sharedErr != nil {
			return nil, core.NewError("lock_busy", "无法获取共享状态根锁：写锁被其他 init 事务占用")
		}
		sharedUnlock()
		if time.Now().After(deadline) {
			return nil, core.NewError("lock_busy", "无法获取共享状态根锁：等待并发只读检查释放共享读锁超时")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// recoverPendingInitTransaction rolls back an interrupted interactive init
// journal before a reader uses trust/registry/config state. It reads and
// parses only once under the exclusive lock and executes that exact approved
// journal object.
func (a *App) recoverPendingInitTransaction() *core.Error {
	raw, present, err := a.b.ReadStateFileRaw(initJournalRel)
	if err != nil {
		return core.NewError(errCode(err), "读取初始化事务日志失败："+err.Error())
	}
	if !present {
		return nil
	}
	_ = raw
	unlock, lerr := a.acquireStateSessionLock()
	if lerr != nil {
		return core.NewError("state_busy", "初始化事务恢复无法获取共享状态根锁："+lerr.Message+"；拒绝在可能未完成的授权状态下继续")
	}
	defer unlock()
	ins := a.inspectPendingInitJournal()
	if ins.Err != nil {
		return ins.Err
	}
	if !ins.Present {
		return nil
	}
	return a.rollbackVerifiedInitJournal(ins)
}

// verifyApprovedJournalStillCurrent re-checks that the on-disk journal is
// still byte-for-byte the exact journal object approved under the lock. It
// never parses or executes the current on-disk bytes; any modification,
// replacement, disappearance or read failure aborts without using unreviewed
// content.
func (a *App) verifyApprovedJournalStillCurrent(ins initJournalInspection, beforeCleanup bool) *core.Error {
	raw, present, err := a.b.ReadStateFileRaw(initJournalRel)
	if err != nil {
		if beforeCleanup {
			return core.NewError("rollback_conflict", "事务日志在恢复清理前无法读取（"+errCode(err)+"）；事务目标已按已核准日志回滚，但当前日志未删除且未执行未审阅内容，请重新审阅处理")
		}
		return core.NewError("rollback_conflict", "待恢复事务日志在核准后、恢复执行前无法读取（"+errCode(err)+"）；拒绝执行未审阅内容，未修改任何事务目标或事务日志")
	}
	if !present {
		if beforeCleanup {
			return core.NewError("state_busy", "事务日志在恢复清理前已消失；事务目标已按已核准日志回滚，未删除或改写其他日志，请核对当前状态")
		}
		return core.NewError("state_busy", "待恢复事务日志在核准后、恢复执行前已消失；拒绝执行未审阅内容，未修改任何事务目标或事务日志")
	}
	if core.DigestBytes(raw) != ins.Digest || !bytes.Equal(raw, ins.Raw) {
		if beforeCleanup {
			return core.NewError("rollback_conflict", "事务日志在恢复清理前发生变化或被替换；事务目标已按已核准日志回滚，但当前新日志已保留且未删除，未执行未审阅日志内容，请重新审阅处理")
		}
		return core.NewError("rollback_conflict", "待恢复事务日志在核准后、恢复执行前发生变化或被替换；拒绝执行未审阅内容，未修改任何事务目标，当前新日志已保留且未删除")
	}
	return nil
}

// rollbackVerifiedInitJournal executes only the journal object that was
// already read, parsed and approved under the state-root lock. On-disk bytes
// are re-read solely to verify identity before applying targets and again
// immediately before journal cleanup; they are never re-parsed or substituted
// as recovery input.
func (a *App) rollbackVerifiedInitJournal(ins initJournalInspection) *core.Error {
	if ins.Err != nil || !ins.Present || ins.Journal == nil || len(ins.Raw) == 0 || ins.Digest == "" || ins.Digest != core.DigestBytes(ins.Raw) {
		return core.NewError("state_busy", "待恢复事务日志未完成有效核准；拒绝执行恢复，未修改任何事务目标或事务日志")
	}
	if xe := a.verifyApprovedJournalStillCurrent(ins, false); xe != nil {
		return xe
	}
	if initRecoveryBeforeApplyHook != nil {
		initRecoveryBeforeApplyHook()
	}
	if xe := a.verifyApprovedJournalStillCurrent(ins, false); xe != nil {
		return xe
	}
	if xe := a.rollbackJournalTargets(ins.Journal); xe != nil {
		return xe
	}
	if initRecoveryBeforeCleanupHook != nil {
		initRecoveryBeforeCleanupHook()
	}
	if xe := a.verifyApprovedJournalStillCurrent(ins, true); xe != nil {
		return xe
	}
	if err := a.b.RemoveStateFile(initJournalRel); err != nil {
		return core.NewError("rollback_failed", "回滚完成但清理初始化事务日志失败（"+initJournalRel+"）："+err.Error())
	}
	return nil
}

func (a *App) removeEmptyStateParents(rel string) {
	dir := path.Dir(rel)
	if dir == "." || dir == "/" || dir == "" {
		return
	}
	stateRoot := filepath.Clean(a.b.StatePath())
	if real, err := filepath.EvalSymlinks(stateRoot); err == nil {
		stateRoot = real
	}
	full := filepath.Join(stateRoot, filepath.FromSlash(dir))
	var dirs []string
	for cur := full; ; {
		if filepath.Clean(cur) == stateRoot || cur == filepath.Dir(cur) || cur == "." || cur == string(filepath.Separator) {
			break
		}
		dirs = append(dirs, cur)
		cur = filepath.Dir(cur)
	}
	a.b.RemoveEmptyDirs(dirs)
}

func (a *App) rollbackJournalTargets(j *initJournal) *core.Error {
	// Validate every target against the transaction's old/new bytes and modes
	// before touching any file. If any target was externally modified or
	// belongs to a newer transaction, keep the journal and report a conflict
	// without overwriting unrelated updates.
	stateActions := make([]int, len(j.StateFiles)) // 0 skip, 1 restore old, 2 remove new
	for i, sf := range j.StateFiles {
		cur, present, err := a.b.ReadStateFileRaw(sf.Rel)
		if err != nil {
			return core.NewError("rollback_conflict", "无法读取事务目标 "+sf.Rel+"（"+errCode(err)+"）；保留事务日志 "+initJournalRel+"，未覆盖任何文件")
		}
		var curPerm os.FileMode
		if present {
			m, mp, merr := a.b.StatStateFileMode(sf.Rel)
			if merr != nil || !mp {
				return core.NewError("rollback_conflict", "无法确认事务目标 "+sf.Rel+" 的权限；保留事务日志 "+initJournalRel+"，未覆盖任何文件")
			}
			curPerm = m.Perm()
		}
		oldPerm := os.FileMode(sf.Mode).Perm()
		if oldPerm == 0 {
			oldPerm = 0o600
		}
		newPerm := os.FileMode(sf.NewMode).Perm()
		if newPerm == 0 {
			newPerm = oldPerm
		}
		if sf.Existed {
			if present && bytes.Equal(cur, sf.Data) && curPerm == oldPerm {
				stateActions[i] = 0
				continue
			}
			if present && bytes.Equal(cur, sf.NewData) && curPerm == newPerm {
				stateActions[i] = 1
				continue
			}
			return core.NewError("rollback_conflict", "事务目标 "+sf.Rel+" 已被外部修改或不属于该事务版本；保留事务日志 "+initJournalRel+"，未覆盖任何文件")
		}
		if !present {
			stateActions[i] = 0
			continue
		}
		if present && bytes.Equal(cur, sf.NewData) && curPerm == newPerm {
			stateActions[i] = 2
			continue
		}
		return core.NewError("rollback_conflict", "事务目标 "+sf.Rel+" 已被外部修改或不属于该事务版本；保留事务日志 "+initJournalRel+"，未覆盖任何文件")
	}
	configAction := 0 // 0 skip, 1 restore old, 2 remove new
	configOldPerm := os.FileMode(j.ConfigMode).Perm()
	if configOldPerm == 0 {
		configOldPerm = 0o644
	}
	configNewPerm := os.FileMode(j.ConfigNewMode).Perm()
	if configNewPerm == 0 {
		configNewPerm = configOldPerm
	}
	if j.ConfigChanged {
		_, cur, present, rerr := a.b.ReadConfig(j.Root)
		if rerr != nil && present {
			return core.NewError("rollback_conflict", "项目配置 "+j.ConfigRel+" 无法安全读取；保留事务日志 "+initJournalRel+"，未覆盖任何文件")
		}
		if rerr != nil && !present {
			// ReadConfig can fail while config exists with invalid JSON; verify
			// presence via mode stat before treating it as absent.
			_, mp, merr := a.b.StatWorkspaceFileMode(j.Root, j.ConfigRel)
			if merr != nil || mp {
				return core.NewError("rollback_conflict", "项目配置 "+j.ConfigRel+" 已被外部修改；保留事务日志 "+initJournalRel+"，未覆盖任何文件")
			}
		}
		var curPerm os.FileMode
		if present {
			m, mp, merr := a.b.StatWorkspaceFileMode(j.Root, j.ConfigRel)
			if merr != nil || !mp {
				return core.NewError("rollback_conflict", "无法确认项目配置权限；保留事务日志 "+initJournalRel+"，未覆盖任何文件")
			}
			curPerm = m.Perm()
		}
		if j.ConfigExisted {
			if present && bytes.Equal(cur, j.ConfigData) && curPerm == configOldPerm {
				configAction = 0
			} else if present && bytes.Equal(cur, j.ConfigNewData) && curPerm == configNewPerm {
				configAction = 1
			} else {
				return core.NewError("rollback_conflict", "项目配置 "+j.ConfigRel+" 已被外部修改或不属于该事务版本；保留事务日志 "+initJournalRel+"，未覆盖任何文件")
			}
		} else {
			if !present {
				configAction = 0
			} else if bytes.Equal(cur, j.ConfigNewData) && curPerm == configNewPerm {
				configAction = 2
			} else {
				return core.NewError("rollback_conflict", "项目配置 "+j.ConfigRel+" 已被外部修改或不属于该事务版本；保留事务日志 "+initJournalRel+"，未覆盖任何文件")
			}
		}
	}
	var errs []string
	for i := len(j.StateFiles) - 1; i >= 0; i-- {
		sf := j.StateFiles[i]
		switch stateActions[i] {
		case 1:
			perm := os.FileMode(sf.Mode).Perm()
			if perm == 0 {
				perm = 0o600
			}
			if _, _, err := a.b.WriteStateFileStatus(sf.Rel, sf.Data, perm); err != nil {
				errs = append(errs, sf.Rel+": "+err.Error())
			}
		case 2:
			if err := a.b.RemoveStateFile(sf.Rel); err != nil {
				errs = append(errs, sf.Rel+": "+err.Error())
			} else {
				a.removeNewStateParentDirs(sf.Rel, sf.ExistingDirs)
			}
		}
	}
	if j.ConfigChanged {
		switch configAction {
		case 1:
			if _, _, err := a.b.WriteProjectFileStatus(j.Root, j.ConfigRel, j.ConfigData, configOldPerm); err != nil {
				errs = append(errs, j.ConfigRel+": "+err.Error())
			}
		case 2:
			if err := a.b.RemoveWorkspaceFile(j.Root, j.ConfigRel); err != nil {
				errs = append(errs, j.ConfigRel+": "+err.Error())
			} else {
				a.removeNewWorkspaceParentDirs(j.Root, j.ConfigRel, j.ConfigDirsExisted)
			}
		}
	}
	if len(errs) > 0 {
		return core.NewError("rollback_failed", "初始化事务回滚失败（事务日志保留于状态目录 "+initJournalRel+" 以便恢复）："+strings.Join(errs, "; "))
	}
	return nil
}

type appliedInitWrite struct {
	isConfig bool
	rel      string
	existed  bool
	mode     os.FileMode
	data     []byte
	created  []string
}

func (a *App) rollbackAppliedInitWrites(root string, undos []appliedInitWrite) error {
	var errs []string
	for i := len(undos) - 1; i >= 0; i-- {
		u := undos[i]
		if u.isConfig {
			if u.existed {
				perm := u.mode.Perm()
				if perm == 0 {
					perm = 0o644
				}
				if _, _, err := a.b.WriteProjectFileStatus(root, u.rel, u.data, perm); err != nil {
					errs = append(errs, u.rel+": "+err.Error())
				}
			} else {
				if err := a.b.RemoveWorkspaceFile(root, u.rel); err != nil {
					errs = append(errs, u.rel+": "+err.Error())
				} else {
					a.b.RemoveEmptyDirs(u.created)
				}
			}
		} else {
			if u.existed {
				perm := u.mode.Perm()
				if perm == 0 {
					perm = 0o600
				}
				if _, _, err := a.b.WriteStateFileStatus(u.rel, u.data, perm); err != nil {
					errs = append(errs, u.rel+": "+err.Error())
				}
			} else {
				if err := a.b.RemoveStateFile(u.rel); err != nil {
					errs = append(errs, u.rel+": "+err.Error())
				} else {
					a.removeEmptyStateParents(u.rel)
				}
			}
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

func (a *App) verifyReviewedStateUnchanged(st *interactiveInitState) *core.Error {
	cfg, cfgRaw, cfgPres, cfgErr := a.b.ReadConfig(st.root)
	if cfgErr != nil && cfgPres == false {
		return core.NewError("plan_mismatch", "读取项目配置失败；请重新运行 xmochi init 审阅")
	}
	if cfgPres != st.cfgPres || (cfgPres && string(cfgRaw) != string(st.cfgRaw)) {
		return core.NewError("plan_mismatch", "项目配置在审阅后发生变化；未写入任何文件，请重新运行 xmochi init 审阅")
	}
	_ = cfg
	if st.cfgPres {
		m, present, merr := a.b.StatWorkspaceFileMode(st.root, ".xmochi/project.json")
		if merr != nil || !present || m != st.cfgMode {
			return core.NewError("plan_mismatch", "项目配置权限在审阅后发生变化；未写入任何文件，请重新运行 xmochi init 审阅")
		}
	}
	trust, trRaw, trPres, trErr := a.b.ReadTrust()
	if trErr != nil && !trPres {
		return core.NewError("plan_mismatch", "读取 trust.json 失败；请重新运行 xmochi init 审阅")
	}
	_ = trust
	if trPres != st.trPres || (trPres && string(trRaw) != string(st.trRaw)) {
		return core.NewError("plan_mismatch", "trust.json 在审阅后发生变化；未写入任何文件，请重新运行 xmochi init 审阅")
	}
	if st.trPres {
		m, present, merr := a.b.StatStateFileMode("trust.json")
		if merr != nil || !present || m != st.trMode {
			return core.NewError("plan_mismatch", "trust.json 权限在审阅后发生变化；未写入任何文件，请重新运行 xmochi init 审阅")
		}
	}
	if st.regRel != "" {
		producer := st.regProducer
		if producer == "" {
			return core.NewError("plan_mismatch", "生产者登记身份缺失；请重新运行 xmochi init 审阅")
		}
		reg, regRaw, regPres, regErr := a.b.ReadTrustedRegistration(st.project, producer)
		_ = reg
		if regPres != st.regPres || (regPres && string(regRaw) != string(st.regRaw)) || (regErr != nil) != (st.regErr != nil) {
			return core.NewError("plan_mismatch", "生产者登记在审阅后发生变化；未写入任何文件，请重新运行 xmochi init 审阅")
		}
		if st.regPres {
			m, present, merr := a.b.StatStateFileMode(st.regRel)
			if merr != nil || !present || m != st.regMode {
				return core.NewError("plan_mismatch", "生产者登记权限在审阅后发生变化；未写入任何文件，请重新运行 xmochi init 审阅")
			}
		}
	}
	return nil
}

func (a *App) verifyInteractiveAuthorization(st *interactiveInitState) *core.Error {
	cfgNow, _, present, err := a.b.ReadConfig(st.root)
	if err != nil {
		return core.NewError("write_failed", "写入后无法读取项目配置："+err.Error())
	}
	if !present {
		return core.NewError("write_failed", "写入后项目配置缺失")
	}
	norm, merr := marshalConfigApp(cfgNow)
	if merr != nil || string(norm) != string(st.plan.desiredBytes) {
		return core.NewError("write_failed", "写入后项目配置与计划不一致")
	}
	if len(st.authChecks) == 0 {
		return nil
	}
	trustNow, _, trPresent, terr := a.b.ReadTrust()
	if terr != nil || !trPresent || trustNow == nil {
		return core.NewError("write_failed", "写入后无法读取 trust.json")
	}
	desiredTrustBytes, derr := marshalTrustFile(st.desiredTrust)
	if derr != nil {
		return core.NewError("write_failed", "信任候选序列化失败："+derr.Error())
	}
	desiredParsed, pxe := a.b.ParseTrustRaw(desiredTrustBytes)
	if pxe != nil {
		return core.NewError("write_failed", "信任候选校验失败："+pxe.Message)
	}
	currentTrustCanon, cerr := marshalTrustFile(trustNow)
	if cerr != nil {
		return core.NewError("write_failed", "读取后的 trust.json 无法规范化："+cerr.Error())
	}
	currentParsed, cpxe := a.b.ParseTrustRaw(currentTrustCanon)
	if cpxe != nil {
		return core.NewError("write_failed", "读取后的 trust.json 无法解析："+cpxe.Message)
	}
	if !reflect.DeepEqual(currentParsed, desiredParsed) {
		return core.NewError("write_failed", "写入后 trust.json 与完整候选值不一致")
	}
	tp, ok := trustNow.Projects[st.project]
	if !ok {
		return core.NewError("write_failed", "写入后 trust.json 缺少项目条目")
	}
	if canonicalPath(tp.Root) != canonicalPath(st.root) {
		return core.NewError("write_failed", "写入后 trust.json 项目根路径不一致")
	}
	checkByID := map[string]core.Check{}
	for _, chk := range cfgNow.Checks {
		checkByID[chk.ID] = chk
	}
	for _, ac := range st.authChecks {
		chk, ok := checkByID[ac.chk.ID]
		if !ok {
			return core.NewError("write_failed", "写入后配置缺少检查 "+ac.chk.ID)
		}
		rc := resolveCheckPolicy(st.root, cfgNow, &tp, chk, st.snap)
		if rc.AuthCode != "" || !rc.HasTrusted {
			reason := rc.AuthCode
			if reason == "" {
				reason = "untrusted_command"
			}
			return core.NewError("write_failed", "写入后检查 "+ac.chk.ID+" 未通过授权校验（"+reason+"）")
		}
	}
	if st.desiredReg != nil {
		if tp.Producer == "" {
			return core.NewError("write_failed", "写入后 trust.json 缺少 producer")
		}
		regRaw, regPresent, rerr := a.b.ReadStateFileRaw(st.regRel)
		if rerr != nil || !regPresent {
			return core.NewError("write_failed", "写入后无法读取生产者登记")
		}
		regNow, rxe := a.b.ParseRegistrationRaw(regRaw)
		if rxe != nil {
			return core.NewError("write_failed", "写入后生产者登记无法解析："+rxe.Message)
		}
		desiredRegBytes, rberr := marshalRegistrationFile(st.desiredReg)
		if rberr != nil {
			return core.NewError("write_failed", "登记候选序列化失败："+rberr.Error())
		}
		desiredRegParsed, rpxe := a.b.ParseRegistrationRaw(desiredRegBytes)
		if rpxe != nil {
			return core.NewError("write_failed", "登记候选校验失败："+rpxe.Message)
		}
		regCanon, cerr := marshalRegistrationFile(regNow)
		if cerr != nil {
			return core.NewError("write_failed", "读取后的生产者登记无法规范化："+cerr.Error())
		}
		currentRegParsed, crxe := a.b.ParseRegistrationRaw(regCanon)
		if crxe != nil {
			return core.NewError("write_failed", "读取后的生产者登记无法解析："+crxe.Message)
		}
		if !reflect.DeepEqual(currentRegParsed, desiredRegParsed) {
			return core.NewError("write_failed", "写入后生产者登记与完整候选值不一致")
		}
		if !regNow.Enabled || regNow.Project != st.project || regNow.Producer != tp.Producer || regNow.Profile != tp.Profile {
			return core.NewError("write_failed", "写入后生产者登记身份/启用状态/profile 不一致")
		}
		if regNow.MaxAgeSeconds <= 0 || regNow.Generation <= 0 {
			return core.NewError("write_failed", "写入后生产者登记 generation/maxAgeSeconds 无效")
		}
		allowed := map[string]bool{}
		for _, id := range regNow.Checks {
			allowed[id] = true
		}
		for _, ac := range st.authChecks {
			if !allowed[ac.chk.ID] {
				return core.NewError("write_failed", "写入后生产者登记未包含检查 "+ac.chk.ID)
			}
		}
	}
	return nil
}

func (a *App) commitInteractiveInit(st *interactiveInitState, authRequired bool) *core.Error {
	if xe := a.verifyReviewedStateUnchanged(st); xe != nil {
		return xe
	}
	writeTrust := authRequired && st.writeTrust
	writeReg := authRequired && st.writeReg
	if !st.writeConfig && !writeTrust && !writeReg {
		if authRequired {
			return a.verifyInteractiveAuthorization(st)
		}
		return nil
	}
	if writeTrust {
		if len(st.trustBytes) == 0 {
			return core.NewError("write_failed", "信任写入计划缺失")
		}
		if _, pxe := a.b.ParseTrustRaw(st.trustBytes); pxe != nil {
			return core.NewError("write_failed", "生成的 trust.json 未通过校验："+pxe.Message)
		}
	}
	if writeReg {
		if len(st.regBytes) == 0 || st.regRel == "" {
			return core.NewError("write_failed", "登记写入计划缺失")
		}
		if _, pxe := a.b.ParseRegistrationRaw(st.regBytes); pxe != nil {
			return core.NewError("write_failed", "生成的 registry 未通过校验："+pxe.Message)
		}
	}
	configRel := ".xmochi/project.json"
	j := &initJournal{Schema: 1, Root: st.root, ConfigRel: configRel, StateFiles: []initJournalStateFile{}}
	j.ConfigExisted = st.cfgPres
	j.ConfigMode = uint32(st.cfgMode.Perm())
	j.ConfigData = append([]byte{}, st.cfgRaw...)
	if st.writeConfig {
		perm := st.cfgMode.Perm()
		if !st.cfgPres || perm == 0 {
			perm = 0o644
		}
		j.ConfigChanged = true
		j.ConfigNewData = append([]byte{}, st.plan.desiredBytes...)
		j.ConfigNewMode = uint32(observableFileMode(runtime.GOOS, perm))
		j.ConfigDirsExisted = newWorkspaceExistedDirs(st.root, configRel)
	}
	if writeReg {
		perm := st.regMode.Perm()
		if perm == 0 {
			perm = 0o600
		}
		j.StateFiles = append(j.StateFiles, initJournalStateFile{
			Rel: st.regRel, Existed: st.regPres, Mode: uint32(st.regMode.Perm()), Data: append([]byte{}, st.regRaw...),
			NewData: append([]byte{}, st.regBytes...), NewMode: uint32(observableFileMode(runtime.GOOS, perm)),
			ExistingDirs: newStateFileExistedDirs(a.b.StatePath(), st.regRel),
		})
	}
	if writeTrust {
		perm := st.trMode.Perm()
		if perm == 0 {
			perm = 0o600
		}
		j.StateFiles = append(j.StateFiles, initJournalStateFile{
			Rel: "trust.json", Existed: st.trPres, Mode: uint32(st.trMode.Perm()), Data: append([]byte{}, st.trRaw...),
			NewData: append([]byte{}, st.trustBytes...), NewMode: uint32(observableFileMode(runtime.GOOS, perm)),
			ExistingDirs: newStateFileExistedDirs(a.b.StatePath(), "trust.json"),
		})
	}
	jb, jerr := json.MarshalIndent(j, "", "  ")
	if jerr != nil {
		return core.NewError("write_failed", "无法序列化初始化事务日志："+jerr.Error())
	}
	encodedJournal := append(jb, '\n')
	if len(encodedJournal) > initJournalMaxBytes {
		return core.NewError("write_failed", fmt.Sprintf("初始化事务日志编码后 %d 字节超过安全上限 %d 字节；未写入任何项目或授权文件", len(encodedJournal), initJournalMaxBytes))
	}
	if _, _, werr := a.b.WriteStateFileStatus(initJournalRel, encodedJournal, 0o600); werr != nil {
		return core.NewError("write_failed", "无法创建初始化事务日志："+werr.Error()+"；未写入任何目标文件")
	}
	hook := func(label string) error {
		if initInteractiveWriteHook != nil {
			return initInteractiveWriteHook(label)
		}
		return nil
	}
	afterHook := func(label string, replaced bool) error {
		if replaced && initInteractiveCommitCrashHook != nil && initInteractiveCommitCrashHook(label) {
			panic("simulated init crash after " + label)
		}
		if initInteractiveAfterWriteHook != nil {
			return initInteractiveAfterWriteHook(label)
		}
		return nil
	}
	fail := func(code, msg string) *core.Error {
		rbXE := a.rollbackVerifiedInitJournal(initJournalInspection{
			Present: true, Journal: j, Raw: append([]byte{}, encodedJournal...), Digest: core.DigestBytes(encodedJournal),
		})
		if rbXE != nil {
			if rbXE.Code == "rollback_conflict" {
				return core.NewError("rollback_conflict", msg+"；"+rbXE.Message)
			}
			return core.NewError("rollback_failed", msg+"；回滚失败（事务日志保留于 "+initJournalRel+"）："+rbXE.Message)
		}
		return core.NewError(code, msg+"；已回滚到写入前状态")
	}
	// Write config first.
	if st.writeConfig {
		perm := st.cfgMode.Perm()
		if !st.cfgPres || perm == 0 {
			perm = 0o644
		}
		if err := hook(configRel); err != nil {
			return fail("write_failed", "写入 .xmochi/project.json 失败："+err.Error())
		}
		_, replaced, werr := a.b.WriteProjectFileStatus(st.root, configRel, st.plan.desiredBytes, perm)
		if werr != nil {
			return fail("write_failed", "写入 .xmochi/project.json 失败："+werr.Error())
		}
		if err := afterHook(configRel, replaced); err != nil {
			return fail("write_failed", "写入 .xmochi/project.json 后校验失败："+err.Error())
		}
	}
	if writeReg {
		if err := hook(st.regRel); err != nil {
			return fail("write_failed", "写入生产者登记失败："+err.Error())
		}
		perm := st.regMode.Perm()
		if perm == 0 {
			perm = 0o600
		}
		_, replaced, werr := a.b.WriteStateFileStatus(st.regRel, st.regBytes, perm)
		if werr != nil {
			return fail("write_failed", "写入生产者登记失败："+werr.Error())
		}
		if err := afterHook(st.regRel, replaced); err != nil {
			return fail("write_failed", "写入生产者登记后校验失败："+err.Error())
		}
	}
	if writeTrust {
		if err := hook("trust.json"); err != nil {
			return fail("write_failed", "写入 trust.json 失败："+err.Error())
		}
		perm := st.trMode.Perm()
		if perm == 0 {
			perm = 0o600
		}
		_, replaced, werr := a.b.WriteStateFileStatus("trust.json", st.trustBytes, perm)
		if werr != nil {
			return fail("write_failed", "写入 trust.json 失败："+werr.Error())
		}
		if err := afterHook("trust.json", replaced); err != nil {
			return fail("write_failed", "写入 trust.json 后校验失败："+err.Error())
		}
	}
	var verifyXE *core.Error
	if authRequired {
		verifyXE = a.verifyInteractiveAuthorization(st)
	} else {
		cfgNow, _, present, err := a.b.ReadConfig(st.root)
		if err != nil || !present {
			verifyXE = core.NewError("write_failed", "写入后无法读取项目配置")
		} else if norm, merr := marshalConfigApp(cfgNow); merr != nil || string(norm) != string(st.plan.desiredBytes) {
			verifyXE = core.NewError("write_failed", "写入后项目配置与计划不一致")
		}
	}
	if verifyXE != nil {
		return fail("write_failed", "写入后校验失败："+verifyXE.Message)
	}
	if jrErr := a.b.RemoveStateFile(initJournalRel); jrErr != nil {
		return fail("write_failed", "提交后清理事务日志失败："+jrErr.Error())
	}
	return nil
}
