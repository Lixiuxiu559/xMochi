package app

import (
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

// committedAuthState is a consistent snapshot of trust.json and (optionally)
// one producer registration taken while holding the shared state-root lock and
// after confirming that no init transaction journal is active or pending.
type committedAuthState struct {
	Trust        *core.TrustFile
	TrustRaw     []byte
	TrustPresent bool
	TrustErr     error

	Reg        *core.Registration
	RegRaw     []byte
	RegPresent bool
	RegErr     error
}

// readCommittedAuthState reads trust and the requested producer registration
// from one committed state-root view. It uses the same non-blocking shared
// lock and journal commit point as interactive init; an active or unrecovered
// transaction fails closed with state_busy instead of exposing a cross-file
// mixed state. The lock is released before returning.
func (a *App) acquireCommittedAuthState(project, producer string) (*committedAuthState, func(), *core.Error) {
	unlock, lerr := a.b.AcquireSharedLock(a.stateRootLockName())
	if lerr != nil {
		return nil, nil, core.NewError("state_busy", "共享状态根读锁不可用（可能有活动 init 独占事务）："+errCode(lerr)+"；无法确认授权已提交视图，拒绝启动或发布检查结果，请稍后重试")
	}
	st, xe := a.readCommittedAuthStateHeld(project, producer)
	if xe != nil {
		unlock()
		return nil, nil, xe
	}
	return st, unlock, nil
}

// readCommittedAuthStateHeld assumes the caller already holds the shared
// state-root read lock and reads one committed trust+registration snapshot
// without re-acquiring the lock.
func (a *App) readCommittedAuthStateHeld(project, producer string) (*committedAuthState, *core.Error) {
	raw, jpresent, jerr := a.b.ReadStateFileRaw(initJournalRel)
	if jerr != nil {
		return nil, core.NewError("state_busy", "无法确认初始化事务日志状态（"+errCode(jerr)+"）："+jerr.Error()+"；拒绝在授权状态未确认时继续")
	}
	_ = raw
	if jpresent {
		return nil, core.NewError("state_busy", "检测到未完成的初始化事务日志 "+initJournalRel+"（可能处于提交、回滚或待恢复状态）；无法确认原子授权视图，拒绝启动或发布检查结果；请完成或恢复该 init 事务后重试")
	}
	st := &committedAuthState{}
	st.Trust, st.TrustRaw, st.TrustPresent, st.TrustErr = a.b.ReadTrust()
	if producer != "" {
		st.Reg, st.RegRaw, st.RegPresent, st.RegErr = a.b.ReadTrustedRegistration(project, producer)
	}
	return st, nil
}

func (a *App) readCommittedAuthState(project, producer string) (*committedAuthState, *core.Error) {
	st, unlock, xe := a.acquireCommittedAuthState(project, producer)
	if xe != nil {
		return nil, xe
	}
	defer unlock()
	return st, nil
}

// committedRegistration extracts the registration from a committed snapshot
// preserving existing error-code reporting for missing/unreadable/invalid
// registrations.
func committedRegistration(st *committedAuthState, project, producer string) (*core.Registration, string) {
	if st == nil {
		return nil, "state_busy"
	}
	if st.RegErr != nil {
		code := errCode(st.RegErr)
		if code == "" || code == "error" || code == "not_found" {
			code = "untrusted_receipt"
		}
		return nil, code
	}
	if st.Reg == nil || st.Reg.Project != project || st.Reg.Producer != producer {
		return nil, "untrusted_receipt"
	}
	return st.Reg, ""
}

// committedTrustMatchesCheck verifies that the trust part of the SAME
// committed snapshot still authorizes the reviewed check policy for this
// workspace. It returns an auth reason when it does not.
func (a *App) committedTrustMatchesCheck(st *committedAuthState, project, root string, cfg *core.Config, snap *core.Snapshot, ce *checkEntry) (bool, string) {
	if st == nil {
		return false, "state_busy"
	}
	if st.TrustErr != nil || !st.TrustPresent || st.Trust == nil {
		return false, "untrusted_command"
	}
	tp, ok := st.Trust.Projects[project]
	if !ok {
		return false, "untrusted_command"
	}
	effectiveTP, _, effReason := a.effectiveTrustForRoot(project, root, cfg, &tp)
	if effReason != "" || effectiveTP == nil || canonicalPath(effectiveTP.Root) != canonicalPath(root) {
		return false, "untrusted_command"
	}
	rcNow := resolveCheckPolicy(root, cfg, effectiveTP, ce.chk, snap)
	if rcNow.AuthCode != "" || !rcNow.HasTrusted {
		code := rcNow.AuthCode
		if code == "" {
			code = "untrusted_command"
		}
		return false, code
	}
	if !policyEquivalent(ce.rc, rcNow) {
		return false, "untrusted_command"
	}
	return true, ""
}
