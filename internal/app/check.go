package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

// checkFinalBoundaryHook is a package-internal deterministic test seam for
// the final short commit boundary. It never affects production behavior.
var checkFinalBoundaryHook func(stage, project, runID string)

type CheckRequest struct {
	Mode       string // "", incremental, full, staged, base
	BaseArg    *string
	Reuse      []string
	RecheckRun string
	Cancel     <-chan struct{}
	// RemoteScan explicitly authorizes one scanner upload and gate readback.
	// Binding or ordinary check alone never authorizes remote scanning.
	RemoteScan    bool
	Scanner       string
	RemoteTimeout time.Duration
}

type checkEntry struct {
	chk               core.Check
	rc                resolvedCheck
	affected          bool
	notApplic         string
	expected          []string
	tests             []string
	objUnsafe         string
	logical           core.LogicalInput
	inputBytes        []byte
	inputDigest       string
	inputErr          *core.Error
	currentTool       *core.ToolIdentity
	dynamicToolDigest string
	toolErrCode       string
	toolErrMsg        string
	toolMismatch      bool
	bindingCode       string
	bindingMsg        string
}

type pendingReceipt struct {
	itemID    string
	receipt   *core.Receipt
	inputData []byte
	reportRaw []byte
	artifacts map[string][]byte
	producer  string
	gen       int
	profile   string
}

type reuseCand struct {
	dir      string
	producer string
	reg      *core.Registration
}

func stagedConfigFromSnapshot(snap *core.Snapshot) ([]byte, bool, string) {
	if snap == nil {
		return nil, false, ""
	}
	if reason, ok := snap.Unsafe[".xmochi/project.json"]; ok {
		return nil, false, reason
	}
	if f, ok := snap.Files[".xmochi/project.json"]; ok {
		return append([]byte(nil), f.Content...), true, ""
	}
	return nil, false, ""
}

func baseCheckOut(runID string) core.CheckOutput {
	return core.CheckOutput{
		Schema: 1, Command: "check", Run: runID, Project: nil,
		Status: "incomplete", Exit: 2, Reasons: []string{},
	}
}

func publicCheckError(runID string, project *string, reason string) core.CheckOutput {
	out := baseCheckOut(runID)
	out.Project = project
	out.Reasons = []string{reason}
	return out
}

func withScope(out *core.CheckOutput, sc core.Scope) {
	out.Scope = &sc
	out.Snapshot = nil
	out.Baseline = nil
	r := defaultRemote()
	out.Remote = &r
	out.Items = []core.Item{}
}

func invalidBaseOut(runID string, project string, sc core.PlanScope) core.CheckOutput {
	out := baseCheckOut(runID)
	out.Project = &project
	out.Reasons = []string{"invalid_base"}
	scope := core.Scope{
		Requested: sc.Requested,
		Actual:    nil,
		BaseArg:   sc.BaseArg,
		Base:      nil,
		Target:    nil,
		Reason:    ptrStr("invalid_base"),
		Changes:   []string{},
		Modules:   []string{},
		Impact:    []core.Impact{},
	}
	withScope(&out, scope)
	return out
}

func baseUnavailableOut(runID string, project string, sc core.PlanScope) core.CheckOutput {
	out := baseCheckOut(runID)
	out.Project = &project
	out.Reasons = []string{"base_unavailable"}
	scope := core.Scope{
		Requested: sc.Requested,
		Actual:    sc.Actual,
		BaseArg:   sc.BaseArg,
		Base:      sc.Base,
		Target:    sc.Target,
		Reason:    sc.Reason,
		Changes:   []string{},
		Modules:   []string{},
		Impact:    []core.Impact{},
	}
	withScope(&out, scope)
	return out
}

func (a *App) remoteAuthorizationCheck(project, root string, cfg *core.Config, snap *core.Snapshot, entries []*checkEntry, frozenTP *core.TrustProject) (bool, string) {
	if frozenTP == nil || canonicalPath(frozenTP.Root) != canonicalPath(root) {
		return false, "untrusted_command"
	}
	authSnap, authXE := a.readCommittedAuthState(project, "")
	if authXE != nil {
		return false, authXE.Code
	}
	freshTrust, present, err := authSnap.Trust, authSnap.TrustPresent, authSnap.TrustErr
	if err != nil || !present || freshTrust == nil {
		return false, "untrusted_command"
	}
	tp, ok := freshTrust.Projects[project]
	if !ok {
		return false, "untrusted_command"
	}
	effectiveTP, _, reason := a.effectiveTrustForRoot(project, root, cfg, &tp)
	if reason != "" || effectiveTP == nil || canonicalPath(effectiveTP.Root) != canonicalPath(root) {
		return false, "untrusted_command"
	}
	if len(entries) == 0 {
		return false, "untrusted_command"
	}
	for _, ce := range entries {
		if ce == nil || ce.rc.AuthCode != "" || !ce.rc.HasTrusted {
			return false, "untrusted_command"
		}
		rcNow := resolveCheckPolicy(root, cfg, effectiveTP, ce.chk, snap)
		if rcNow.AuthCode != "" || !rcNow.HasTrusted || !policyEquivalent(ce.rc, rcNow) {
			return false, "untrusted_command"
		}
	}
	return true, ""
}

func (a *App) RunCheck(req CheckRequest) core.CheckOutput {
	runID := a.b.NewRunID()
	out := baseCheckOut(runID)
	root := a.b.Root()
	now := a.b.ClockNow()
	recheck := req.RecheckRun != ""
	if xe := a.recoverPendingInitTransaction(); xe != nil {
		return publicCheckError(runID, nil, xe.Code)
	}

	var cfg *core.Config
	var trust *core.TrustFile
	var trustDigest string
	var frozenTP *core.TrustProject
	var plan *core.Plan
	var capture *core.CaptureResult
	var project string

	if recheck {
		p, _, ferr := a.b.FindPlan(req.RecheckRun)
		if ferr != nil {
			return publicCheckError(runID, nil, "invalid_plan")
		}
		plan = p
		project = plan.Project
		trustSnap, trustBusy := a.readCommittedAuthState(project, "")
		if trustBusy != nil {
			return publicCheckError(runID, &project, trustBusy.Code)
		}
		trustCur, trustRawCur, tpresent, terr := trustSnap.Trust, trustSnap.TrustRaw, trustSnap.TrustPresent, trustSnap.TrustErr
		if terr != nil {
			return publicCheckError(runID, &project, "invalid_plan")
		}
		if tpresent {
			trustDigest = core.DigestBytes(trustRawCur)
		} else {
			trustDigest = "absent"
		}
		if trustDigest != plan.TrustDigest {
			return publicCheckError(runID, &project, "invalid_plan")
		}
		if tpresent {
			trust = trustCur
		} else {
			trust = &core.TrustFile{Schema: 1, Projects: map[string]core.TrustProject{}}
		}
		cfg = &plan.Config
		if tp, ok := plan.Trust.Projects[plan.Project]; ok {
			tpCopy := tp
			frozenTP = &tpCopy
		}
		if plan.Scope.Requested != "staged" {
			curCfg, _, present, cerr := a.b.ReadConfig(root)
			if cerr != nil || !present || curCfg.Project != plan.Project {
				return publicCheckError(runID, &project, "invalid_plan")
			}
		}
		if plan.Scope.Base != nil {
			allowTree := plan.Scope.Requested == "staged" && plan.Scope.Actual != nil && *plan.Scope.Actual == "staged"
			if !a.b.VerifyBase(root, *plan.Scope.Base, allowTree) {
				return baseUnavailableOut(runID, project, plan.Scope)
			}
		}
		capture = a.b.CaptureRecheckScope(root, cfg, plan.Scope)
		if capture.Err != nil {
			if capture.Err.Code == "base_unavailable" {
				out := baseUnavailableOut(runID, project, plan.Scope)
				return out
			}
			if capture.Scope.Requested != "" {
				scope := core.Scope{Requested: capture.Scope.Requested, Actual: capture.Scope.Actual,
					BaseArg: capture.Scope.BaseArg, Base: capture.Scope.Base, Target: capture.Scope.Target,
					Reason: capture.Scope.Reason, Changes: []string{}, Modules: []string{}, Impact: []core.Impact{}}
				out.Project = &project
				out.Reasons = []string{capture.Err.Code}
				withScope(&out, scope)
				return out
			}
			return publicCheckError(runID, &project, capture.Err.Code)
		}
		if plan.Scope.Requested == "staged" {
			raw, present, unsafe := stagedConfigFromSnapshot(capture.Snapshot)
			if unsafe != "" || !present {
				return publicCheckError(runID, &project, "invalid_plan")
			}
			curCfg, pxe := a.b.ParseConfigRaw(raw)
			if pxe != nil || curCfg.Project != plan.Project {
				return publicCheckError(runID, &project, "invalid_plan")
			}
		}
	} else {
		mode := req.Mode
		if mode == "" {
			mode = "incremental"
		}
		var c *core.Config
		var cfgRaw []byte
		var present bool
		var cerr error
		if mode == "staged" {
			// Capture the fixed index snapshot exactly once, then take the
			// project config from that same snapshot's immutable file entries.
			capture = a.b.CaptureInitialScope(root, &core.Config{}, "staged", req.BaseArg)
			if capture.InvalidBase {
				return invalidBaseOut(runID, "", capture.Scope)
			}
			if capture.BadScope {
				code := "invalid_scope"
				if capture.Scope.Reason != nil {
					code = *capture.Scope.Reason
				}
				out.Reasons = []string{code}
				scope := core.Scope{Requested: capture.Scope.Requested, Actual: capture.Scope.Actual,
					BaseArg: capture.Scope.BaseArg, Base: capture.Scope.Base, Target: capture.Scope.Target,
					Reason: capture.Scope.Reason, Changes: []string{}, Modules: []string{}, Impact: []core.Impact{}}
				withScope(&out, scope)
				return out
			}
			if capture.Err != nil {
				if capture.Scope.Requested != "" {
					out.Reasons = []string{capture.Err.Code}
					scope := core.Scope{Requested: capture.Scope.Requested, Actual: capture.Scope.Actual,
						BaseArg: capture.Scope.BaseArg, Base: capture.Scope.Base, Target: capture.Scope.Target,
						Reason: capture.Scope.Reason, Changes: []string{}, Modules: []string{}, Impact: []core.Impact{}}
					withScope(&out, scope)
					return out
				}
				return publicCheckError(runID, nil, capture.Err.Code)
			}
			raw, ok, unsafe := stagedConfigFromSnapshot(capture.Snapshot)
			if unsafe != "" {
				return publicCheckError(runID, nil, unsafe)
			}
			if !ok {
				return publicCheckError(runID, nil, "config_missing")
			}
			cfgRaw = raw
			c, pxe := a.b.ParseConfigRaw(cfgRaw)
			if pxe != nil {
				return publicCheckError(runID, nil, pxe.Code)
			}
			cfg = c
			project = cfg.Project
			out.Project = &project
			if len(cfg.Checks) == 0 {
				return publicCheckError(runID, &project, "no_checks")
			}
			trSnap, txe := a.readCommittedAuthState(project, "")
			if txe != nil {
				return publicCheckError(runID, &project, txe.Code)
			}
			tr, traw, tpresent, terr := trSnap.Trust, trSnap.TrustRaw, trSnap.TrustPresent, trSnap.TrustErr
			if terr != nil {
				return publicCheckError(runID, &project, errCode(terr))
			}
			if tpresent {
				trust = tr
				trustDigest = core.DigestBytes(traw)
			} else {
				trust = &core.TrustFile{Schema: 1, Projects: map[string]core.TrustProject{}}
				trustDigest = "absent"
			}
			if tp, ok := trust.Projects[project]; ok {
				tpCopy := tp
				frozenTP = &tpCopy
			}
		} else {
			c, cfgRaw, present, cerr = a.b.ReadConfig(root)
			if cerr != nil {
				return publicCheckError(runID, nil, errCode(cerr))
			}
			if !present {
				return publicCheckError(runID, nil, "config_missing")
			}
			cfg = c
			project = cfg.Project
			out.Project = &project
			if len(cfg.Checks) == 0 {
				return publicCheckError(runID, &project, "no_checks")
			}
			trSnap, txe := a.readCommittedAuthState(project, "")
			if txe != nil {
				return publicCheckError(runID, &project, txe.Code)
			}
			tr, traw, tpresent, terr := trSnap.Trust, trSnap.TrustRaw, trSnap.TrustPresent, trSnap.TrustErr
			if terr != nil {
				return publicCheckError(runID, &project, errCode(terr))
			}
			if tpresent {
				trust = tr
				trustDigest = core.DigestBytes(traw)
			} else {
				trust = &core.TrustFile{Schema: 1, Projects: map[string]core.TrustProject{}}
				trustDigest = "absent"
			}
			if tp, ok := trust.Projects[project]; ok {
				tpCopy := tp
				frozenTP = &tpCopy
			}
			capture = a.b.CaptureInitialScope(root, cfg, mode, req.BaseArg)
			_ = cfgRaw
			if capture.InvalidBase {
				return invalidBaseOut(runID, project, capture.Scope)
			}
			if capture.BadScope {
				code := "invalid_scope"
				if capture.Scope.Reason != nil {
					code = *capture.Scope.Reason
				}
				out.Project = &project
				out.Reasons = []string{code}
				scope := core.Scope{Requested: capture.Scope.Requested, Actual: capture.Scope.Actual,
					BaseArg: capture.Scope.BaseArg, Base: capture.Scope.Base, Target: capture.Scope.Target,
					Reason: capture.Scope.Reason, Changes: []string{}, Modules: []string{}, Impact: []core.Impact{}}
				withScope(&out, scope)
				return out
			}
			if capture.Err != nil {
				if capture.Scope.Requested != "" {
					out.Project = &project
					out.Reasons = []string{capture.Err.Code}
					scope := core.Scope{Requested: capture.Scope.Requested, Actual: capture.Scope.Actual,
						BaseArg: capture.Scope.BaseArg, Base: capture.Scope.Base, Target: capture.Scope.Target,
						Reason: capture.Scope.Reason, Changes: []string{}, Modules: []string{}, Impact: []core.Impact{}}
					withScope(&out, scope)
					return out
				}
				return publicCheckError(runID, &project, capture.Err.Code)
			}
		}
	}
	out.Project = &project
	remoteTask := a.captureRemoteTask(project)
	if capture == nil || capture.Snapshot == nil {
		return publicCheckError(runID, &project, "snapshot_error")
	}
	snap := capture.Snapshot
	scopePlan := capture.Scope
	// Shared repository authorization is an explicit opt-in. The original
	// single-root trust policy alone never expands to sibling worktrees; a
	// valid repo authorization plus live Git member/identity checks yields an
	// effective trust root for this worktree and a worktree-specific salt.
	worktreeSalt := ""
	shareReason := ""
	if frozenTP != nil {
		if etp, share, reason := a.effectiveTrustForRoot(project, root, cfg, frozenTP); share != nil && share.Shared {
			shareReason = reason
			worktreeSalt = share.Salt
			if etp != nil {
				frozenTP = etp
			}
		} else {
			shareReason = reason
			if etp != nil {
				frozenTP = etp
			}
		}
	}
	if recheck && plan.Worktree != worktreeSalt && !(plan.Worktree != "" && shareReason != "") {
		return publicCheckError(runID, &project, "invalid_plan")
	}
	policyOK := frozenTP != nil && canonicalPath(frozenTP.Root) == canonicalPath(root)
	actual := ""
	if scopePlan.Actual != nil {
		actual = *scopePlan.Actual
	}
	// Baseline loading.
	var baselineObj *core.Baseline
	baselineLoaded := false
	baselineErr := ""
	var baselineRev *int
	if frozenTP != nil && frozenTP.BaselinePath != "" {
		b, _, berr := a.b.LoadBaseline(frozenTP.BaselinePath)
		if berr != nil {
			baselineErr = errCode(berr)
			if baselineErr != "baseline_unverified" {
				baselineErr = "baseline_unverified"
			}
		} else if b.Project != project {
			baselineErr = "baseline_unverified"
		} else {
			baselineObj = b
			baselineLoaded = true
			baselineRev = ptrInt(b.Revision)
		}
	}
	// Impact analysis for non-full modes.
	checksSorted := append([]core.Check(nil), cfg.Checks...)
	sort.Slice(checksSorted, func(i, j int) bool {
		if checksSorted[i].Module != checksSorted[j].Module {
			return checksSorted[i].Module < checksSorted[j].Module
		}
		return checksSorted[i].ID < checksSorted[j].ID
	})
	includeLayers := scopePlan.Requested == "incremental" && actual == "incremental"
	var imp impactResult
	impactReady := false
	if actual != "full" {
		imp = computeImpact(cfg, capture.NetChanges, capture.Layers, includeLayers)
		impactReady = true
	}
	entries := make([]*checkEntry, 0, len(checksSorted))
	for _, chk := range checksSorted {
		ce := &checkEntry{chk: chk}
		ce.expected, ce.objUnsafe = expectedObjects(chk, snap)
		ce.rc = resolveCheckPolicy(root, cfg, frozenTP, chk, snap)
		if ce.rc.HasTrusted && ce.rc.AuthCode == "" && len(ce.rc.Argv) > 0 {
			_, relativeEntry := workspaceRelativeEntry(ce.rc.Argv[0])
			if relativeEntry {
				// Relative entry scripts are bound to the actual captured snapshot,
				// not the live workspace or host tool identity path.
				if code, msg := verifyArgv0Snapshot(snap, &ce.rc); code != "" {
					ce.toolMismatch = code == "untrusted_command"
					ce.toolErrCode = code
					ce.toolErrMsg = msg
				}
			} else {
				cur, txe := a.b.ResolveToolIdentity(root, ce.rc.Argv[0])
				if txe == nil {
					ce.currentTool = cur
				}
				if ce.rc.ToolIdentity != nil {
					storedCur, sxe := a.b.ResolveToolIdentity(root, ce.rc.ToolIdentity.Path)
					switch {
					case sxe != nil && sxe.Code == "missing_tool":
						if ce.currentTool == nil {
							ce.toolErrCode = "missing_tool"
							ce.toolErrMsg = sxe.Message
						} else if !toolIdentityEqual(ce.rc.ToolIdentity, ce.currentTool) {
							ce.toolMismatch = true
							ce.toolErrCode = "untrusted_command"
							ce.toolErrMsg = "工具身份与受信记录不一致（路径、权限、大小、时间或内容变化）：请重新运行 xmochi init 审阅授权后再检查（不会自动替换工具）"
						}
					case sxe != nil:
						ce.toolMismatch = true
						ce.toolErrCode = "untrusted_command"
						ce.toolErrMsg = "工具权限/身份已变化且无法按受信记录验证（" + sxe.Message + "）；请重新运行 xmochi init 审阅授权后再检查"
					case !toolIdentityEqual(ce.rc.ToolIdentity, storedCur):
						ce.toolMismatch = true
						ce.toolErrCode = "untrusted_command"
						ce.toolErrMsg = "工具身份与受信记录不一致（路径、权限、大小、时间或内容变化）：请重新运行 xmochi init 审阅授权后再检查（不会自动替换工具）"
					case txe != nil:
						ce.toolErrCode = txe.Code
						ce.toolErrMsg = txe.Message
					case !toolIdentityEqual(ce.rc.ToolIdentity, ce.currentTool):
						ce.toolMismatch = true
						ce.toolErrCode = "untrusted_command"
						ce.toolErrMsg = "工具身份与受信记录不一致（路径、权限、大小、时间或内容变化）：请重新运行 xmochi init 审阅授权后再检查（不会自动替换工具）"
					}
				} else if txe != nil {
					ce.toolErrCode = txe.Code
					ce.toolErrMsg = txe.Message
				}
				if ce.rc.Req.Report == core.GoFormatReport && ce.rc.ToolIdentity == nil && ce.currentTool != nil {
					ce.dynamicToolDigest = toolIdentityDigest(ce.currentTool)
				}
			}
			if code, msg := verifyInputBindingSnapshot(snap, ce.rc.InputBinding); code != "" {
				ce.bindingCode = code
				ce.bindingMsg = msg
			}
		}
		ce.tests = testObjects(ce.expected)
		affected := false
		if actual == "full" {
			affected = true
		} else if impactReady {
			if imp.ImpactedModules[chk.Module] {
				affected = true
			}
			for _, p := range imp.UnionPaths {
				if pathMatchesCheck(chk, p) {
					affected = true
					if !imp.ImpactedModules[chk.Module] {
						imp.ImpactedModules[chk.Module] = true
					}
					// Add check-input-specific impact if not already present.
					found := false
					for _, im := range imp.Impact {
						if im.Module == chk.Module && im.Path == p {
							found = true
							break
						}
					}
					if !found {
						im := core.Impact{Module: chk.Module, Path: p, Reason: "check_input_changed", Via: []string{}}
						if includeLayers {
							ls := append([]string(nil), capture.Layers[p]...)
							if ls == nil {
								ls = []string{}
							}
							im.Layers = ls
						}
						imp.Impact = append(imp.Impact, im)
					}
				}
			}
			sort.Slice(imp.Impact, func(i, j int) bool {
				if imp.Impact[i].Module != imp.Impact[j].Module {
					return imp.Impact[i].Module < imp.Impact[j].Module
				}
				if imp.Impact[i].Path != imp.Impact[j].Path {
					return imp.Impact[i].Path < imp.Impact[j].Path
				}
				return imp.Impact[i].Reason < imp.Impact[j].Reason
			})
		}
		ce.affected = affected
		if !affected {
			ce.notApplic = "not_affected"
		}
		entries = append(entries, ce)
	}
	localAuthorized := func() (bool, string) {
		return a.remoteAuthorizationCheck(project, root, cfg, snap, entries, frozenTP)
	}
	// Automatic remote selection depends only on an explicit, current,
	// protected local authorization bound to this project root, target,
	// binding/trust revisions and scanner. No binding, repository config or
	// environment variable alone can enable it; a repository public target
	// that disagrees with the authoritative binding disables automatic upload.
	var autoState *autoAuthState
	if a.validateSharedPublicTarget(project, cfg) == "" {
		autoState = a.resolveAutoAuthorization(project, root, localAuthorized)
	}
	autoRun := !req.RemoteScan && autoState != nil
	autoExtraDep := ""
	if autoRun {
		autoExtraDep = autoState.digest
	}
	for _, ce := range entries {
		if ce.affected && ce.objUnsafe == "" && (len(ce.expected) > 0 || ce.chk.ProjectMetric) && ce.rc.HasTrusted {
			var scopeChanges []string
			if actual != "full" {
				scopeChanges = capture.NetChanges
			}
			rcForInput := ce.rc
			if ce.dynamicToolDigest != "" {
				if encoded, derr := core.EncodeNameValues(map[string]string{"xmochi.baseDeps": ce.rc.DepDigest, "xmochi.toolIdentity": ce.dynamicToolDigest}); derr == nil {
					rcForInput.DepDigest = encoded
				}
			}
			_, raw, dig, ierr := buildLogicalInput(root, cfg, snap, ce.chk, rcForInput, ce.expected, ce.tests, scopeChanges, scopePlan, capture.NetChanges, autoExtraDep, worktreeSalt)
			if ierr != nil {
				ce.inputErr = ierr
			} else {
				ce.inputBytes = raw
				ce.inputDigest = dig
			}
		}
	}
	// Assemble scope fields.
	scopeOut := core.Scope{
		Requested: scopePlan.Requested, Actual: scopePlan.Actual, BaseArg: scopePlan.BaseArg,
		Base: scopePlan.Base, Target: scopePlan.Target, Reason: scopePlan.Reason,
		Changes: []string{}, Modules: []string{}, Impact: []core.Impact{},
	}
	if actual == "full" {
		mods := make([]string, 0, len(cfg.Modules))
		for _, m := range cfg.Modules {
			mods = append(mods, m.ID)
		}
		sort.Strings(mods)
		scopeOut.Modules = mods
		scopeOut.Changes = []string{}
		scopeOut.Impact = []core.Impact{}
	} else if impactReady {
		scopeOut.Changes = append([]string{}, capture.NetChanges...)
		if scopeOut.Changes == nil {
			scopeOut.Changes = []string{}
		}
		mods := make([]string, 0, len(imp.ImpactedModules))
		for m := range imp.ImpactedModules {
			mods = append(mods, m)
		}
		sort.Strings(mods)
		scopeOut.Modules = mods
		if imp.Impact == nil {
			imp.Impact = []core.Impact{}
		}
		scopeOut.Impact = imp.Impact
	}
	// Persist plan before executing any tool.
	planItems := make([]core.PlanItem, 0, len(entries))
	for _, ce := range entries {
		pi := core.PlanItem{ID: ce.chk.ID, Mode: actual, Objects: append([]string{}, ce.expected...), Tests: append([]string{}, ce.tests...)}
		if ce.inputDigest != "" {
			pi.Input = ce.inputDigest
			pi.Checksum = core.DigestBytes([]byte(ce.chk.ID + "\x00" + ce.chk.Rule + "\x00" + ce.chk.Version + "\x00" + ce.inputDigest))
		}
		planItems = append(planItems, pi)
	}
	savePlan := &core.Plan{
		Schema: 1, Run: runID, Project: project,
		Scope: core.PlanScope{Requested: scopePlan.Requested, Actual: scopePlan.Actual, BaseArg: scopePlan.BaseArg,
			Base: scopePlan.Base, Target: scopePlan.Target, Reason: scopePlan.Reason},
		Config: *cfg, Trust: *trust, TrustDigest: trustDigest,
		BaselineRev: baselineRev, Worktree: worktreeSalt, Items: planItems,
	}
	if err := a.b.SavePlan(savePlan); err != nil {
		scope := core.Scope{Requested: scopePlan.Requested, Actual: scopePlan.Actual, BaseArg: scopePlan.BaseArg,
			Base: scopePlan.Base, Target: scopePlan.Target, Reason: scopePlan.Reason,
			Changes: []string{}, Modules: []string{}, Impact: []core.Impact{}}
		out.Reasons = []string{"state_error"}
		withScope(&out, scope)
		return out
	}

	items := make([]core.Item, len(entries))
	chkByID := map[string]core.Check{}
	for i, ce := range entries {
		chkByID[ce.chk.ID] = ce.chk
		items[i] = core.Item{
			ID: ce.chk.ID, Module: ce.chk.Module, Analysis: ce.chk.Analysis,
			Rule: ce.chk.Rule, Version: ce.chk.Version, Required: ce.rc.Req.Required,
			Tool: nil, Environment: []string{}, Expected: []string{}, Covered: []string{},
			Input: nil, State: "not_run", Source: "none", Receipt: nil, Producer: nil,
			Generation: nil, ChildExit: nil, Tests: nil, Reason: nil,
			Counts: core.Counts{}, Issues: []core.Issue{}, Metrics: []core.MetricOut{},
		}
		if items[i].Required == false && ce.rc.Chk.Required {
			items[i].Required = true
		}
	}
	// Registration cache for reuse/publish; every read is part of a committed
	// trust+registration snapshot under the shared state-root lock.
	regCache := map[string]*core.Registration{}
	loadReg := func(producer string) (*core.Registration, *core.Error) {
		if r, ok := regCache[producer]; ok {
			return r, nil
		}
		authSnap, xe := a.readCommittedAuthState(project, producer)
		if xe != nil {
			return nil, xe
		}
		reg, code := committedRegistration(authSnap, project, producer)
		if code != "" || reg == nil || !reg.Enabled {
			regCache[producer] = nil
			return nil, nil
		}
		regCache[producer] = reg
		return reg, nil
	}
	var producers []string
	if ps, err := a.b.ListRegistrationProducers(project); err == nil {
		for _, p := range ps {
			if SafeProducer(p) {
				producers = append(producers, p)
			}
		}
	}
	// Collect candidates once per check.
	collectCandidates := func() ([]reuseCand, *core.Error) {
		seen := map[string]bool{}
		var out []reuseCand
		add := func(prod, dir string) *core.Error {
			key := prod + "\x00" + dir
			if seen[key] {
				return nil
			}
			seen[key] = true
			reg, xe := loadReg(prod)
			if xe != nil {
				return xe
			}
			if reg == nil || !reg.Enabled {
				return nil
			}
			out = append(out, reuseCand{dir: dir, producer: prod, reg: reg})
			return nil
		}
		for _, prod := range producers {
			dirs, err := a.b.ScanSealedCandidates(project, prod)
			if err != nil {
				continue
			}
			for _, d := range dirs {
				if xe := add(prod, d); xe != nil {
					return nil, xe
				}
			}
		}
		for _, clue := range req.Reuse {
			if clue == "" {
				continue
			}
			for _, prod := range producers {
				if d, err := a.b.LocateCandidate(project, prod, clue); err == nil {
					if xe := add(prod, d); xe != nil {
						return nil, xe
					}
				}
			}
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].producer != out[j].producer {
				return out[i].producer < out[j].producer
			}
			return out[i].dir < out[j].dir
		})
		return out, nil
	}
	candidates, candBusy := collectCandidates()
	if candBusy != nil {
		return publicCheckError(runID, &project, candBusy.Code)
	}
	var preflightReg *core.Registration
	var preflightRegRaw []byte
	var preflightRegPresent bool
	var preflightRegErr error
	if frozenTP != nil && frozenTP.Producer != "" {
		preflightAuth, pxe := a.readCommittedAuthState(project, frozenTP.Producer)
		if pxe != nil {
			return publicCheckError(runID, &project, pxe.Code)
		}
		preflightReg, preflightRegRaw, preflightRegPresent, preflightRegErr = preflightAuth.Reg, preflightAuth.RegRaw, preflightAuth.RegPresent, preflightAuth.RegErr
	}
	validateRegistration := func(reg *core.Registration, raw []byte, present bool, rerr error, checkID, profile string, baseline *core.Registration) (string, string) {
		if frozenTP == nil || frozenTP.Producer == "" {
			return "", ""
		}
		regPath := filepath.Join(a.b.StatePath(), "registry", project, frozenTP.Producer+".json")
		if rerr != nil {
			code := errCode(rerr)
			if code == "" || code == "error" || code == "not_found" {
				code = "untrusted_receipt"
			}
			if present {
				return code, "生产者登记 " + regPath + " 无法读取或格式无效（" + code + "）；修正该登记或运行 xmochi init 重新授权；不要放宽权限"
			}
			return code, "生产者登记 " + regPath + " 无法读取（" + code + "）；核对受保护状态目录与权限后重试；不要放宽权限"
		}
		if reg == nil {
			return "untrusted_receipt", "缺少生产者登记 " + regPath + "；运行 xmochi init（交互终端）重新确认授权，或由维护者创建启用登记；不要放宽权限"
		}
		if reg.Project != project || reg.Producer != frozenTP.Producer {
			return "untrusted_receipt", "生产者登记 " + regPath + " 的项目或生产者身份不匹配；核对 trust.json 与登记，或运行 xmochi init 重新授权"
		}
		if !reg.Enabled {
			return "stale_report", "生产者登记 " + regPath + " 已禁用；运行 xmochi init 重新授权或由维护者恢复启用登记；不要放宽权限"
		}
		if reg.Profile == "" || reg.MaxAgeSeconds <= 0 || reg.Generation <= 0 {
			return "untrusted_receipt", "生产者登记 " + regPath + " 的 profile、generation 或 maxAgeSeconds 无效；运行 xmochi init 重新授权或修正登记；不要放宽权限"
		}
		if profile != "" && reg.Profile != profile {
			return "stale_report", "生产者登记 " + regPath + " 的 profile 与受信策略不一致；运行 xmochi init 重新授权或由维护者核对 trust.json 与登记"
		}
		allowed := false
		for _, c := range reg.Checks {
			if c == checkID {
				allowed = true
				break
			}
		}
		if !allowed {
			return "stale_report", "生产者登记 " + regPath + " 的 checks 未包含 " + checkID + "；运行 xmochi init 重新授权或由维护者更新登记"
		}
		if baseline != nil && reg.Generation != baseline.Generation {
			return "stale_report", "生产者登记 " + regPath + " 的 generation 在运行期间发生变化（原 " + strconv.Itoa(baseline.Generation) + "，现 " + strconv.Itoa(reg.Generation) + "）；请重新运行 xmochi init 重新授权"
		}
		_ = raw
		return "", ""
	}
	registrationFailure := func(checkID, profile string) (string, string) {
		return validateRegistration(preflightReg, preflightRegRaw, preflightRegPresent, preflightRegErr, checkID, profile, nil)
	}
	registrationLaunchFailure := func(authSnap *committedAuthState, checkID, profile string) (string, string) {
		if frozenTP == nil || frozenTP.Producer == "" {
			return "", ""
		}
		if authSnap == nil {
			return "state_busy", nextForReason("state_busy")
		}
		return validateRegistration(authSnap.Reg, authSnap.RegRaw, authSnap.RegPresent, authSnap.RegErr, checkID, profile, preflightReg)
	}

	type itemTrack struct {
		violationReasons []string
		chk              core.Check
		metricsReq       core.Requirements
		hadEvidence      bool
		reused           *core.ReceiptEvidence
		handoff          []scanHandoffArtifact
		retried          bool
	}
	track := make([]itemTrack, len(entries))
	for i, ce := range entries {
		track[i].chk = ce.chk
		track[i].metricsReq = ce.rc.Req
		item := &items[i]
		item.Required = ce.rc.Req.Required
		if ce.rc.Tool != "" && ce.rc.HasTrusted {
			t := ce.rc.Tool
			item.Tool = &t
		}
		if ce.inputDigest != "" {
			d := ce.inputDigest
			item.Input = &d
		}
	}
	var pending []pendingReceipt
	stopSchedule := false
	stateBusySeen := false
	noteStateBusy := func() {
		stateBusySeen = true
		stopSchedule = true
	}
	allowedPublish := func(ce *checkEntry) (*core.Registration, bool, *core.Error) {
		if frozenTP == nil || frozenTP.Producer == "" || !ce.rc.HasTrusted || ce.rc.AuthCode != "" {
			return nil, false, nil
		}
		authSnap, xe := a.readCommittedAuthState(project, frozenTP.Producer)
		if xe != nil {
			return nil, false, xe
		}
		if ok, _ := a.committedTrustMatchesCheck(authSnap, project, root, cfg, snap, ce); !ok {
			return nil, false, nil
		}
		reg, code := committedRegistration(authSnap, project, frozenTP.Producer)
		if code != "" || reg == nil || !reg.Enabled || reg.Project != project || reg.Producer != frozenTP.Producer || reg.Profile != ce.rc.Profile {
			return nil, false, nil
		}
		if preflightReg != nil && preflightRegErr == nil && reg.Generation != preflightReg.Generation {
			return nil, false, nil
		}
		ok := false
		for _, c := range reg.Checks {
			if c == ce.chk.ID {
				ok = true
				break
			}
		}
		if !ok {
			return nil, false, nil
		}
		return reg, true, nil
	}
	// authorizeLaunch re-reads the latest protected trust, registration, tool
	// identity and bound workspace inputs at every native tool launch boundary
	// (including each gofmt chunk). On denial the caller must not start a
	// process.
	authorizeLaunch := func(ce *checkEntry, item *core.Item, spec *core.ExecSpec, workdir string) (bool, string, string) {
		launchProducer := ""
		if frozenTP != nil {
			launchProducer = frozenTP.Producer
		}
		// Input drift scans can run Git and must stay outside the short shared
		// read-lock window held across final authorization and process start.
		if capture != nil {
			if dr := a.b.DetectInputDrift(root, capture); dr.Err != nil || len(dr.ChangedPaths) > 0 || dr.RefsChanged || dr.AllAffected || dr.IndexChanged {
				return false, "input_changed", "输入在检查期间发生变化，已停止后续启动；请重新发起检查"
			}
		}
		authSnap, unlock, authXE := a.acquireCommittedAuthState(project, launchProducer)
		if authXE != nil {
			return false, authXE.Code, nextForReason(authXE.Code)
		}
		release := func() {
			if unlock != nil {
				unlock()
				unlock = nil
			}
		}
		freshTrust, present, err := authSnap.Trust, authSnap.TrustPresent, authSnap.TrustErr
		if err != nil || !present || freshTrust == nil {
			release()
			return false, "untrusted_command", untrustedCommandNext(a.b.StatePath(), project, root, ce.chk)
		}
		tp, ok := freshTrust.Projects[project]
		if !ok {
			release()
			return false, "untrusted_command", untrustedCommandNext(a.b.StatePath(), project, root, ce.chk)
		}
		if frozenTP != nil && tp.Producer != frozenTP.Producer {
			release()
			return false, "untrusted_command", "受保护 trust.json 中项目 " + project + " 的 producer 已从 " + frozenTP.Producer + " 变更为 " + tp.Producer + "；本次检查固定的是原 producer 身份，请重新运行 xmochi init 审阅授权后再检查"
		}
		effectiveTP, _, effReason := a.effectiveTrustForRoot(project, root, cfg, &tp)
		rcNow := resolveCheckPolicy(root, cfg, &tp, ce.chk, snap)
		if effReason == "" && effectiveTP != nil {
			rcNow = resolveCheckPolicy(root, cfg, effectiveTP, ce.chk, snap)
		}
		if rcNow.Req.Required {
			item.Required = true
		}
		if rcNow.AuthCode != "" || !rcNow.HasTrusted {
			reason := rcNow.AuthCode
			if reason == "" {
				reason = "untrusted_command"
			}
			ce.rc.Req = rcNow.Req
			release()
			return false, reason, untrustedCommandNext(a.b.StatePath(), project, root, ce.chk)
		}
		if !policyEquivalent(ce.rc, rcNow) {
			ce.rc.Req = rcNow.Req
			release()
			return false, "untrusted_command", untrustedCommandNext(a.b.StatePath(), project, root, ce.chk)
		}
		if frozenTP != nil && frozenTP.Producer != "" {
			if reason, next := registrationLaunchFailure(authSnap, ce.chk.ID, rcNow.Profile); reason != "" {
				ce.rc.Req = rcNow.Req
				release()
				return false, reason, next
			}
		}
		execPath, expected, code, next := a.resolveLaunchExecutable(snap, workdir, root, ce, &rcNow, true)
		if code != "" {
			ce.rc.Req = rcNow.Req
			release()
			return false, code, next
		}
		if execPath == "" {
			release()
			return false, "untrusted_command", untrustedCommandNext(a.b.StatePath(), project, root, ce.chk)
		}
		spec.Executable = execPath
		spec.ExpectedIdentity = expected
		spec.AfterStart = unlock
		unlock = nil
		return true, "", ""
	}
	executeEntry := func(i int, ce *checkEntry, rejectReasons []string) {
		item := &items[i]
		track[i].handoff = nil
		// Execute trusted command in isolated snapshot copy.
		scratch, serr := a.b.CreateScratchDir("run-" + safePrefix(runID) + "-" + safePrefix(ce.chk.ID))
		if serr != nil {
			item.State = "incomplete"
			item.Reason = ptrStr("state_error")
			item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
			return
		}
		workdir := filepath.Join(scratch, "work")
		if merr := a.b.Materialize(snap, workdir); merr != nil {
			_ = a.b.CleanupDir(scratch)
			item.State = "incomplete"
			item.Reason = ptrStr("snapshot_error")
			item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
			return
		}
		var rep *core.Report
		var reportRaw []byte
		var attachments map[string][]byte
		var attTemplates []core.ReceiptArtifact
		var fin finalized
		parseOK := false
		primary := ""
		customNext := ""
		childExit := 0
		skipScratchCleanup := false
		var started, finished time.Time
		if ce.rc.Req.Report == core.GoFormatReport {
			authNext := ""
			authBusy := false
			res := a.runGofmtCheck(scratch, workdir, ce.rc.Argv, ce.expected, ce.chk, ce.rc.Tool,
				time.Duration(ce.rc.Req.TimeoutSeconds)*time.Second, req.Cancel,
				func(spec *core.ExecSpec) (bool, string) {
					ok, reason, next := authorizeLaunch(ce, item, spec, workdir)
					authNext = next
					if !ok && reason == "state_busy" {
						noteStateBusy()
						authBusy = true
					}
					return ok, reason
				})
			if authBusy {
				stopSchedule = true
			}
			started, finished = res.started, res.finished
			if res.stop {
				stopSchedule = true
			}
			skipScratchCleanup = res.skipCleanup
			primary = res.primary
			customNext = res.next
			if authNext != "" {
				customNext = authNext
			}
			if primary == "missing_tool" && customNext == "" {
				customNext = toolFailureNext(ce.rc.Argv, primary)
			}
			if primary == "untrusted_command" && customNext == "" {
				customNext = untrustedCommandNext(a.b.StatePath(), project, root, ce.chk)
			}
			if primary == "" {
				rep = res.report
				reportRaw = res.reportRaw
				childExit = res.childExit
				if re := validateReport(rep, ce.expected, ce.rc.Req, ce.chk, ce.rc.Tool); re != nil {
					primary = re.Code
				} else if re := validateChildExit(childExit, rep, ce.rc.Req); re != nil {
					primary = re.Code
				} else {
					attachments = map[string][]byte{}
					attTemplates = []core.ReceiptArtifact{}
					fin = finalizeEvidence(rep, ce.rc.Req, ce.chk, ce.rc.IdentityVersion, baselineObj, baselineErr, baselineLoaded)
					parseOK = true
				}
			}
		} else {
			spec := core.ExecSpec{
				Dir: workdir, ScratchRoot: filepath.Join(scratch, "execroot"), Argv: ce.rc.Argv,
				Timeout: time.Duration(ce.rc.Req.TimeoutSeconds) * time.Second, Grace: 5 * time.Second,
				MaxStdout: 64 << 20, MaxStderr: 64 << 10, Cancel: req.Cancel,
			}
			if authorized, reason, next := authorizeLaunch(ce, item, &spec, workdir); !authorized {
				if reason == "state_busy" {
					noteStateBusy()
				}
				if cerr := a.b.CleanupDir(scratch); cerr != nil {
					reason = "cleanup_unconfirmed"
					next = "清理受信命令隔离目录失败（" + cerr.Error() + "）；未完成检查，未发布回执；请检查缓存目录后重试"
				}
				clearItemInvalid(item, ce, reason)
				if next != "" {
					item.Next = next
				} else if reason == "untrusted_command" {
					item.Next = untrustedCommandNext(a.b.StatePath(), project, root, ce.chk)
				} else if reason == "missing_tool" {
					item.Next = toolFailureNext(ce.rc.Argv, reason)
				}
				track[i].reused = nil
				track[i].violationReasons = nil
				track[i].hadEvidence = false
				return
			}
			started = a.b.ClockNow()
			execRes := a.b.RunProcessExec(spec)
			finished = a.b.ClockNow()
			if finished.Before(started) {
				finished = started
			}
			switch {
			case execRes.Canceled:
				primary = "canceled"
				stopSchedule = true
			case execRes.TimedOut:
				primary = "timeout"
			case execRes.OutputLimit:
				primary = "output_limit"
			case execRes.CleanupUnconfirmed:
				primary = "cleanup_unconfirmed"
				stopSchedule = true
			case execRes.ProcessLeak:
				primary = "process_leak"
				stopSchedule = true
			case execRes.MissingTool:
				primary = "missing_tool"
				if len(ce.rc.Argv) > 0 {
					customNext = "未找到工具 " + displayGofmtPath(ce.rc.Argv[0]) + "；请安装并确保其可在 PATH 中执行（不会自动安装），或修正受信 argv/入口后重试"
				}
			case execRes.StartError != "":
				if strings.Contains(execRes.StartError, "escape") || strings.Contains(execRes.StartError, "symlink") || strings.Contains(execRes.StartError, "unsafe") || strings.Contains(execRes.StartError, "untrusted") {
					primary = "untrusted_command"
				} else {
					primary = "execution_error"
				}
			case !execRes.HasExit:
				primary = "execution_error"
			}
			if primary == "" {
				var perr *core.Error
				rep, perr = a.b.ParseReportRaw(execRes.Stdout)
				if perr != nil {
					primary = perr.Code
				} else if re := validateReport(rep, ce.expected, ce.rc.Req, ce.chk, ce.rc.Tool); re != nil {
					primary = re.Code
				} else if re := validateChildExit(execRes.ExitCode, rep, ce.rc.Req); re != nil {
					primary = re.Code
				} else {
					// Collect required attachments after validation.
					attachments = map[string][]byte{}
					attOK := true
					seenNames := map[string]bool{}
					for _, att := range ce.rc.Req.Attachments {
						if seenNames[att.Name] {
							if att.Kind != "" {
								// duplicate artifact filename across kinds is unsupported
								primary = "invalid_requirements"
								attOK = false
								break
							}
						}
						seenNames[att.Name] = true
						data, ok := a.b.ReadWorkFile(workdir, att.Name)
						if !ok {
							primary = "missing_attachment"
							attOK = false
							break
						}
						attachments[att.Name] = data
						attTemplates = append(attTemplates, core.ReceiptArtifact{Name: att.Name, Kind: att.Kind})
					}
					if attOK {
						reportRaw = append([]byte(nil), execRes.Stdout...)
						fin = finalizeEvidence(rep, ce.rc.Req, ce.chk, ce.rc.IdentityVersion, baselineObj, baselineErr, baselineLoaded)
						parseOK = true
						for _, att := range ce.rc.Req.Attachments {
							if isCoverageKind(att.Kind) {
								data := attachments[att.Name]
								track[i].handoff = append(track[i].handoff, scanHandoffArtifact{
									CheckID: ce.chk.ID, Name: att.Name, Kind: att.Kind,
									Digest: core.DigestBytes(data), Data: append([]byte(nil), data...),
								})
							}
						}
					}
				}
			}
			if execRes.CleanupUnconfirmed || execRes.LeftoverDir != "" {
				skipScratchCleanup = true
			}
			childExit = execRes.ExitCode
		}
		// Clean scratch copy before deciding result; keep isolated on cleanup failure.
		if !skipScratchCleanup {
			if cerr := a.b.CleanupDir(scratch); cerr != nil && primary == "" {
				primary = "cleanup_unconfirmed"
				stopSchedule = true
			}
		} else {
			stopSchedule = true
		}
		if primary != "" {
			before := primary
			if reason := overrideWithReject(primary, rejectReasons); reason != "" {
				primary = reason
			}
			if primary != before {
				customNext = ""
			}
			item.State = "incomplete"
			item.Reason = ptrStr(primary)
			if customNext != "" {
				item.Next = customNext
			} else {
				item.Next = nextForReason(primary)
			}
			item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
			return
		}
		if !parseOK {
			item.State = "incomplete"
			item.Reason = ptrStr("invalid_report")
			item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
			return
		}
		item.Source = "executed"
		item.Covered = sortedUniqueStrings(rep.Covered)
		item.Environment = sortedUniqueStrings(rep.Environment)
		cc := childExit
		item.ChildExit = &cc
		if ce.rc.Req.TestsRequired && rep.Tests != nil {
			e := rep.Tests.Executed
			item.Tests = &e
		}
		applyFinalized(item, fin)
		track[i].violationReasons = fin.ViolationReasons
		track[i].hadEvidence = true
		if ce.rc.Req.Report == core.GoFormatReport && len(item.Issues) > 0 && item.Next == "" {
			item.Next = "运行 gofmt -w -- <文件> 修复上述未格式化 Go 文件后重新检查"
		}
		reg, ok, publishXE := allowedPublish(ce)
		if publishXE != nil {
			clearItemInvalid(item, ce, publishXE.Code)
			item.Next = nextForReason(publishXE.Code)
			item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
			track[i].reused = nil
			track[i].violationReasons = nil
			track[i].hadEvidence = false
			track[i].handoff = nil
			noteStateBusy()
			return
		}
		if ok {
			startedStr := core.FormatRFC3339UTC(started)
			finishedStr := core.FormatRFC3339UTC(finished)
			rcpt := &core.Receipt{
				Schema: 1, Project: project, Run: runID, Check: ce.chk.ID, Module: ce.chk.Module,
				Analysis: ce.chk.Analysis, Rule: ce.chk.Rule, Version: ce.chk.Version,
				Input: ce.inputDigest, Tool: ce.rc.Tool, Producer: reg.Producer,
				Generation: reg.Generation, Profile: reg.Profile,
				Started: startedStr, Finished: finishedStr, ChildExit: childExit,
				Complete: true, Report: "report.json", Artifacts: attTemplates,
			}
			pending = append(pending, pendingReceipt{
				itemID: ce.chk.ID, receipt: rcpt, inputData: append([]byte(nil), ce.inputBytes...),
				reportRaw: reportRaw, artifacts: attachments, producer: reg.Producer,
				gen: reg.Generation, profile: reg.Profile,
			})
		}
	}

	scheduled := make([]bool, len(entries))
	scheduleItem := func(i int) {
		if scheduled[i] {
			return
		}
		scheduled[i] = true
		ce := entries[i]
		item := &items[i]
		// Cancel check before scheduling.
		if req.Cancel != nil {
			select {
			case <-req.Cancel:
				stopSchedule = true
			default:
			}
		}
		if !ce.affected {
			if !policyOK && item.Required {
				item.State = "incomplete"
				item.Source = "none"
				item.Reason = ptrStr("untrusted_command")
				item.Next = untrustedCommandNext(a.b.StatePath(), project, root, ce.chk)
				item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
				return
			}
			item.State = "not_applicable"
			item.Source = "none"
			item.Reason = ptrStr(ce.notApplic)
			item.Metrics = placeholderMetrics(ce.rc.Req, "not_applicable")
			return
		}
		if ce.objUnsafe != "" {
			item.State = "incomplete"
			item.Reason = ptrStr(ce.objUnsafe)
			item.Next = "修复或移除不安全的输入路径（链接、子模块或非法路径）后重试"
			item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
			return
		}
		if stopSchedule {
			item.State = "incomplete"
			item.Reason = ptrStr("canceled")
			item.Next = "取消后不再调度新检查；重新发起检查"
			item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
			return
		}
		if len(ce.expected) == 0 && !ce.chk.ProjectMetric {
			if ce.rc.Req.Required {
				item.State = "incomplete"
				item.Reason = ptrStr("no_applicable_objects")
				if ce.rc.Req.Report == core.GoFormatReport {
					item.Next = "Go 格式检查范围 " + jsonArgvString(ce.chk.Scope) + " 内没有 .go 文件；调整 scope 或添加 Go 文件后重新检查"
				} else {
					item.Next = "确认 scope 路径内有应检文件（Go 格式检查需至少有 .go 文件），或提供可复核的不适用依据后重新检查"
				}
			} else {
				item.State = "not_applicable"
				item.Reason = ptrStr("no_applicable_objects")
			}
			item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
			return
		}
		if ce.chk.ProjectMetric {
			item.Expected = []string{}
		} else {
			item.Expected = append([]string{}, ce.expected...)
		}
		if ce.inputErr != nil {
			item.State = "incomplete"
			item.Reason = ptrStr(ce.inputErr.Code)
			item.Next = "修正输入或信任配置后重试"
			item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
			return
		}
		// Binding/mode drift or a replaced tool invalidates existing trust even
		// when an old receipt exists; stop before reuse and execution.
		if ce.bindingCode != "" {
			item.State = "incomplete"
			item.Source = "none"
			item.Reason = ptrStr(ce.bindingCode)
			item.Next = ce.bindingMsg
			item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
			return
		}
		if ce.toolMismatch {
			item.State = "incomplete"
			item.Source = "none"
			item.Reason = ptrStr("untrusted_command")
			item.Next = ce.toolErrMsg
			item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
			return
		}
		// Reuse verification.
		var validEvidence []*core.ReceiptEvidence
		var rejectReasons []string
		if ce.inputDigest != "" && ce.rc.HasTrusted {
			for _, cand := range candidates {
				if pc, ok := a.b.PeekReceiptCheck(cand.dir); ok && pc != ce.chk.ID {
					continue
				}
				authSnap, axe := a.readCommittedAuthState(project, cand.producer)
				if axe != nil {
					clearItemInvalid(item, ce, axe.Code)
					item.Next = nextForReason(axe.Code)
					item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
					noteStateBusy()
					return
				}
				reg, regCode := committedRegistration(authSnap, project, cand.producer)
				if regCode != "" {
					rejectReasons = append(rejectReasons, regCode)
					continue
				}
				if !reg.Enabled {
					rejectReasons = append(rejectReasons, "stale_report")
					continue
				}
				ev, xe := a.b.VerifyReceiptStructure(project, cand.producer, reg, cand.dir, now)
				if xe != nil {
					rejectReasons = append(rejectReasons, xe.Code)
					continue
				}
				rc := ev.Receipt
				if rc.Check != ce.chk.ID {
					continue
				}
				if rc.Project != project || rc.Module != ce.chk.Module || rc.Analysis != ce.chk.Analysis ||
					rc.Rule != ce.chk.Rule || rc.Version != ce.chk.Version || rc.Tool != ce.rc.Tool ||
					rc.Profile != ce.rc.Profile || rc.Input != ce.inputDigest ||
					!bytes.Equal(ev.InputRaw, ce.inputBytes) {
					rejectReasons = append(rejectReasons, "stale_report")
					continue
				}
				if ce.rc.Req.Report != "json-v1" && ce.rc.Req.Report != core.GoFormatReport {
					rejectReasons = append(rejectReasons, "unsupported_adapter")
					continue
				}
				if re := validateReport(ev.Report, ce.expected, ce.rc.Req, ce.chk, ce.rc.Tool); re != nil {
					rejectReasons = append(rejectReasons, re.Code)
					continue
				}
				if re := validateChildExit(ev.Receipt.ChildExit, ev.Report, ce.rc.Req); re != nil {
					rejectReasons = append(rejectReasons, re.Code)
					continue
				}
				// Attachments.
				attOK := true
				for _, att := range ce.rc.Req.Attachments {
					a2, ok := ev.Artifacts[att.Name]
					if !ok || a2.Kind != att.Kind {
						rejectReasons = append(rejectReasons, "missing_attachment")
						attOK = false
						break
					}
				}
				if attOK {
					for _, att := range ce.rc.Req.Attachments {
						if !isCoverageKind(att.Kind) {
							continue
						}
						data, rerr := a.b.ReadFileNoSymlinkAbs(filepath.Join(ev.Dir, att.Name))
						if rerr != nil || core.DigestBytes(data) != ev.Artifacts[att.Name].Digest {
							rejectReasons = append(rejectReasons, "missing_attachment")
							attOK = false
							break
						}
					}
				}
				if !attOK {
					continue
				}
				validEvidence = append(validEvidence, ev)
			}
		}
		// Dedup valid by producer/generation/run/check and detect conflicts.
		if len(validEvidence) > 0 {
			byKey := map[string]*core.ReceiptEvidence{}
			var keys []string
			for _, ev := range validEvidence {
				k := ev.Producer + "\x00" + ev.Receipt.Run + "\x00" + ev.Receipt.Check + "\x00" + ev.Receipt.ReportDigest
				if _, ok := byKey[k]; !ok {
					byKey[k] = ev
					keys = append(keys, k)
				}
			}
			sort.Strings(keys)
			first := byKey[keys[0]]
			conflict := false
			for _, k := range keys[1:] {
				ev := byKey[k]
				if ev.Receipt.ChildExit != first.Receipt.ChildExit || ev.Receipt.ReportDigest != first.Receipt.ReportDigest {
					conflict = true
					break
				}
			}
			if conflict {
				item.State = "incomplete"
				item.Reason = ptrStr("receipt_conflict")
				item.Next = "查明相互矛盾回执的来源或失效依据后再检查"
				item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
				return
			}
			ev := first
			rep := ev.Report
			rcpt := ev.Receipt
			covArts := []scanHandoffArtifact{}
			for _, att := range ce.rc.Req.Attachments {
				if !isCoverageKind(att.Kind) {
					continue
				}
				data, rerr := a.b.ReadFileNoSymlinkAbs(filepath.Join(ev.Dir, att.Name))
				if rerr != nil || core.DigestBytes(data) != ev.Artifacts[att.Name].Digest {
					item.State = "incomplete"
					item.Reason = ptrStr("missing_attachment")
					item.Next = nextForReason("missing_attachment")
					item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
					return
				}
				covArts = append(covArts, scanHandoffArtifact{
					CheckID: ce.chk.ID, Name: att.Name, Kind: att.Kind,
					Digest: core.DigestBytes(data), Data: append([]byte(nil), data...),
				})
			}
			item.Source = "reused"
			rname := rcpt.Run + "/" + rcpt.Check
			item.Receipt = &rname
			p := ev.Producer
			item.Producer = &p
			g := rcpt.Generation
			item.Generation = &g
			cc := rcpt.ChildExit
			item.ChildExit = &cc
			item.Covered = sortedUniqueStrings(rep.Covered)
			item.Environment = sortedUniqueStrings(rep.Environment)
			if ce.rc.Req.TestsRequired && rep.Tests != nil {
				e := rep.Tests.Executed
				item.Tests = &e
			}
			fin := finalizeEvidence(rep, ce.rc.Req, ce.chk, ce.rc.IdentityVersion, baselineObj, baselineErr, baselineLoaded)
			applyFinalized(item, fin)
			track[i].violationReasons = fin.ViolationReasons
			track[i].hadEvidence = true
			track[i].reused = ev
			track[i].handoff = covArts
			return
		}
		// No valid reuse; execution authorization.
		if ce.rc.MissingEntry || ce.rc.AuthCode == "untrusted_command" || !ce.rc.HasTrusted {
			primary := ce.rc.AuthCode
			if ce.rc.MissingEntry {
				primary = "missing_entry"
			}
			if primary == "" {
				primary = "untrusted_command"
			}
			if reason := overrideWithReject(primary, rejectReasons); reason != "" {
				primary = reason
			}
			item.State = "incomplete"
			item.Reason = ptrStr(primary)
			switch primary {
			case "missing_entry":
				item.Next = missingEntryNext(ce.chk)
			case "untrusted_command":
				item.Next = untrustedCommandNext(a.b.StatePath(), project, root, ce.chk)
			default:
				item.Next = nextForReason(primary)
			}
			item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
			return
		}
		if ce.rc.AuthCode != "" {
			primary := ce.rc.AuthCode
			if reason := overrideWithReject(primary, rejectReasons); reason != "" {
				primary = reason
			}
			item.State = "incomplete"
			item.Reason = ptrStr(primary)
			switch primary {
			case "missing_entry":
				item.Next = missingEntryNext(ce.chk)
			case "untrusted_command":
				item.Next = untrustedCommandNext(a.b.StatePath(), project, root, ce.chk)
			default:
				item.Next = nextForReason(primary)
			}
			item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
			return
		}
		// Only when no valid reused receipt exists and a local process would be
		// needed do we require this machine's seal producer registration.
		if ce.rc.HasTrusted && ce.rc.AuthCode == "" && frozenTP != nil && frozenTP.Producer != "" {
			if reason, next := registrationFailure(ce.chk.ID, ce.rc.Profile); reason != "" {
				item.State = "incomplete"
				item.Source = "none"
				item.Reason = ptrStr(reason)
				item.Next = next
				item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
				return
			}
		}
		if ce.toolErrCode != "" {
			item.State = "incomplete"
			item.Source = "none"
			item.Reason = ptrStr(ce.toolErrCode)
			if ce.toolMismatch && ce.toolErrMsg != "" {
				item.Next = ce.toolErrMsg
			} else {
				item.Next = toolFailureNext(ce.rc.Argv, ce.toolErrCode)
			}
			item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
			return
		}
		executeEntry(i, ce, rejectReasons)
	}
	_ = allowedPublish
	// Final decision boundary helpers: after initial executions and bounded
	// automatic retries complete, re-read the latest trusted policy and
	// producer registrations together.
	invalidatedItems := map[string]bool{}
	var finalPolicyReasons []string
	pendingFor := func(itemID string) *pendingReceipt {
		for i := range pending {
			if pending[i].itemID == itemID {
				return &pending[i]
			}
		}
		return nil
	}
	verifyReusedFresh := func(ce *checkEntry, ev *core.ReceiptEvidence) (bool, string) {
		authSnap, xe := a.readCommittedAuthState(project, ev.Producer)
		if xe != nil {
			return false, xe.Code
		}
		if ok, reason := a.committedTrustMatchesCheck(authSnap, project, root, cfg, snap, ce); !ok {
			return false, reason
		}
		reg, code := committedRegistration(authSnap, project, ev.Producer)
		if reg == nil {
			return false, code
		}
		if frozenTP != nil && ev.Producer == frozenTP.Producer && preflightReg != nil && reg.Generation != preflightReg.Generation {
			return false, "stale_report"
		}
		if _, xe := a.b.VerifyReceiptStructure(project, ev.Producer, reg, ev.Dir, a.b.ClockNow()); xe != nil {
			return false, xe.Code
		}
		return true, ""
	}
	verifyExecutedFresh := func(ce *checkEntry, itemID string) (bool, string) {
		if frozenTP == nil || frozenTP.Producer == "" {
			return true, ""
		}
		authSnap, axe := a.readCommittedAuthState(project, frozenTP.Producer)
		if axe != nil {
			return false, axe.Code
		}
		if ok, reason := a.committedTrustMatchesCheck(authSnap, project, root, cfg, snap, ce); !ok {
			return false, reason
		}
		reg, code := committedRegistration(authSnap, project, frozenTP.Producer)
		if reg == nil {
			return false, code
		}
		if !reg.Enabled || reg.Profile != ce.rc.Profile {
			return false, "stale_report"
		}
		allowedCheck := false
		for _, c := range reg.Checks {
			if c == ce.chk.ID {
				allowedCheck = true
				break
			}
		}
		if !allowedCheck {
			return false, "stale_report"
		}
		revoked := false
		for _, r := range reg.RevokedRuns {
			if r == runID {
				revoked = true
				break
			}
		}
		if revoked {
			return false, "stale_report"
		}
		pr := pendingFor(itemID)
		if pr == nil {
			return false, "untrusted_receipt"
		}
		if preflightReg == nil || preflightRegErr != nil || reg.Generation != preflightReg.Generation {
			return false, "stale_report"
		}
		if pr.producer != frozenTP.Producer || reg.Generation != pr.gen || reg.Profile != pr.profile {
			return false, "stale_report"
		}
		return true, ""
	}
	// Consistency / drift check before publishing conclusions.
	runInputDriftCheck := func() ([]string, bool) {
		reasons := []string{}
		markAllInputChanged := func() {
			for i, ce := range entries {
				if ce.affected && items[i].State != "not_applicable" {
					markInputChanged(&items[i], nil, "input_changed")
					track[i].reused = nil
					track[i].violationReasons = nil
					track[i].hadEvidence = false
					track[i].handoff = nil
					invalidatedItems[ce.chk.ID] = true
				}
			}
		}
		if dr := a.b.DetectInputDrift(root, capture); dr.Err != nil {
			markAllInputChanged()
			reasons = append(reasons, "input_changed")
			return reasons, true
		} else if len(dr.ChangedPaths) > 0 || dr.RefsChanged || dr.AllAffected || dr.IndexChanged {
			changedSet := map[string]bool{}
			for _, p := range dr.ChangedPaths {
				changedSet[p] = true
			}
			invalidated := map[string]bool{}
			for i, ce := range entries {
				if ce == nil {
					continue
				}
				hit := dr.AllAffected || dr.RefsChanged || dr.IndexChanged
				if !hit {
					closure := moduleClosure(cfg, ce.chk.Module)
					for p := range changedSet {
						if pathMatchesCheck(ce.chk, p) {
							hit = true
							break
						}
						owner := moduleForPath(cfg, p)
						if owner != "" && closure[owner] {
							hit = true
							break
						}
					}
				}
				if hit && (ce.affected || len(ce.expected) > 0) {
					invalidated[ce.chk.ID] = true
					invalidatedItems[ce.chk.ID] = true
					markInputChanged(&items[i], nil, "input_changed")
					track[i].reused = nil
					track[i].violationReasons = nil
					track[i].hadEvidence = false
					track[i].handoff = nil
					reasons = append(reasons, "input_changed")
				}
			}
			if len(invalidated) > 0 {
				filtered := pending[:0]
				for _, p := range pending {
					if !invalidated[p.itemID] {
						filtered = append(filtered, p)
					}
				}
				pending = filtered
			}
			return reasons, true
		}
		return reasons, false
	}
	deduped := map[string]bool{}
	var dedupAuthState *autoAuthState
	invalidateDeduped := func(reason string) {
		for id := range deduped {
			for i, ce := range entries {
				if ce.chk.ID != id {
					continue
				}
				clearItemInvalid(&items[i], ce, reason)
				track[i].reused = nil
				track[i].violationReasons = nil
				track[i].hadEvidence = false
				track[i].handoff = nil
				invalidatedItems[id] = true
			}
		}
		deduped = map[string]bool{}
	}
	collectHandoff := func() []scanHandoffArtifact {
		var out []scanHandoffArtifact
		for i, ce := range entries {
			if len(track[i].handoff) == 0 {
				continue
			}
			if items[i].Source != "executed" && items[i].Source != "reused" {
				continue
			}
			if items[i].State == "incomplete" || items[i].State == "not_run" || items[i].State == "not_applicable" {
				continue
			}
			for _, a := range track[i].handoff {
				cp := a
				cp.Data = append([]byte(nil), a.Data...)
				out = append(out, cp)
			}
			_ = ce
		}
		return out
	}
	inputDriftDetected := func() bool {
		dr := a.b.DetectInputDrift(root, capture)
		return dr.Err != nil || len(dr.ChangedPaths) > 0 || dr.RefsChanged || dr.AllAffected || dr.IndexChanged
	}
	remotePlanned := req.RemoteScan || autoRun
	var remoteScan *remoteScanOutcome
	var driftReasons []string
	var driftAny bool
	authPrePublish := false
	autoAuthFailed := false
	// invalidateRemoteDerived is the single path for rejecting a gate result
	// and any Sonar-derived item evidence together. Real local results remain
	// intact; only source=sonar items and the remote gate are cleared.
	invalidateRemoteDerived := func(kind string, reasons []string) {
		if len(reasons) == 0 {
			reasons = []string{"remote_unavailable"}
		}
		if remoteScan != nil && (remoteScan.kind == remoteKindOK || remoteScan.kind == remoteKindGateError) {
			over := makeRemoteOutcome(kind, reasons, nil, remoteScan.public.ScannerVersion)
			remoteScan = &over
		}
		invalidateDeduped(reasons[0])
		pending = nil
	}
	invalidateRemoteWithReason := func(reason string) {
		invalidateRemoteDerived(remoteKindIncomplete, []string{reason})
	}
	applySonarDedupe := func() {
		if remoteScan == nil || (remoteScan.kind != remoteKindOK && remoteScan.kind != remoteKindGateError) || remoteScan.evidence == nil {
			return
		}
		ev := remoteScan.evidence
		if ev.SnapshotManifestDigest == "" || ev.SnapshotManifestDigest != snapshotScannerManifestDigest(snap) {
			return
		}
		if ev.ScannerInputDigest == "" || ev.ScannerResolved == "" || ev.ScannerDigest == "" {
			return
		}
		if actual != "full" || scopePlan.Base != nil || baselineLoaded || baselineObj != nil || baselineErr != "" {
			return
		}
		var authRec *core.AutoScanAuthorization
		if autoRun {
			if autoState == nil || a.autoAuthorizationFreshReason(autoState, project, root) != "" {
				return
			}
			dedupAuthState = autoState
			cp := cloneAutoAuthorization(autoState.record)
			authRec = &cp
		} else {
			st := a.resolveAutoAuthorization(project, root, localAuthorized)
			if st == nil {
				return
			}
			dedupAuthState = st
			cp := cloneAutoAuthorization(st.record)
			authRec = &cp
		}
		if ev.ScannerResolved != authRec.Scanner || ev.ScannerDigest != authRec.ScannerDigest {
			return
		}
		for i, ce := range entries {
			if scheduled[i] || invalidatedItems[ce.chk.ID] {
				continue
			}
			if !ce.affected || ce.objUnsafe != "" || (!ce.chk.ProjectMetric && len(ce.expected) == 0) || ce.inputErr != nil {
				continue
			}
			metric, limit, _, mp, ok := validateEquivalenceMapping(authRec, project, ce.chk, ce.rc)
			if !ok {
				continue
			}
			okCond, violated, actualCanon := gateConditionForMapping(ev, mp, metric, limit)
			if !okCond {
				continue
			}
			value, perr := strconv.ParseFloat(actualCanon, 64)
			if perr != nil || math.IsNaN(value) || math.IsInf(value, 0) {
				continue
			}
			item := &items[i]
			item.Expected = []string{}
			// A project-metric item never claims per-file coverage; no expected
			// file list is copied into covered.
			item.Covered = []string{}
			item.Environment = []string{}
			item.Source = "sonar"
			item.Receipt = nil
			item.Producer = nil
			item.Generation = nil
			item.ChildExit = nil
			item.Tests = nil
			item.Counts = core.Counts{}
			item.Issues = []core.Issue{}
			src := "sonar:" + mp.SonarMetricKey
			v := value
			item.Metrics = []core.MetricOut{{Name: metric.Name, Value: &v, Unit: metric.Unit, Source: &src}}
			item.SetUncertain(false)
			if violated {
				item.State = "findings"
				item.Reason = ptrStr("threshold_failed")
				item.Next = "按映射的 Sonar 条件修复后重新检查"
				item.SetBlocking(true)
				track[i].violationReasons = []string{"threshold_failed"}
			} else {
				item.State = "clean"
				item.Reason = nil
				item.Next = ""
				item.SetBlocking(false)
				track[i].violationReasons = nil
			}
			track[i].reused = nil
			track[i].hadEvidence = true
			track[i].handoff = nil
			scheduled[i] = true
			deduped[ce.chk.ID] = true
		}
	}
	// Decide which checks are genuinely eligible for narrow Sonar gate-metric
	// substitution. Only those may be deferred until after the scan; all other
	// local items (including coverage producers and any file-scoped/mixed/custom
	// checks) run before upload so pre-launch cleanup/safety failures block it.
	deferToSonar := make([]bool, len(entries))
	if remotePlanned && autoState != nil && autoState.record.Enabled {
		explicitScannerOK := true
		if req.RemoteScan {
			explicitScannerOK = false
			if resolved, reason := scannerPathResolve(req.Scanner); reason == "" && resolved == autoState.record.Scanner {
				explicitScannerOK = true
			}
		}
		if explicitScannerOK && actual == "full" && scopePlan.Base == nil && !baselineLoaded && baselineObj == nil && baselineErr == "" {
			for i, ce := range entries {
				if ce == nil || !ce.affected || ce.objUnsafe != "" || ce.inputErr != nil || !ce.rc.HasTrusted {
					continue
				}
				if _, _, _, mp, ok := validateEquivalenceMapping(autoState.record, project, ce.chk, ce.rc); ok && mp != nil {
					deferToSonar[i] = true
				}
			}
		}
	}
	unsupportedCoverage := ""
	for _, ce := range entries {
		if ce != nil && ce.affected {
			if k := unsupportedCoverageKindIn(ce.rc.Req); k != "" {
				unsupportedCoverage = k
				break
			}
		}
	}
	if remotePlanned {
		for i := range entries {
			if !deferToSonar[i] {
				scheduleItem(i)
			}
		}
		driftReasons, driftAny = runInputDriftCheck()
		canceled := false
		if req.Cancel != nil {
			select {
			case <-req.Cancel:
				canceled = true
			default:
			}
		}
		var rr remoteScanOutcome
		switch {
		case canceled:
			rr = makeRemoteOutcome(remoteKindCanceled, []string{remoteReasonCanceled}, nil, nil)
		case stopSchedule:
			rr = makeRemoteOutcome(remoteKindIncomplete, []string{"cleanup_unconfirmed"}, nil, nil)
		case driftAny || len(invalidatedItems) > 0 && driftAny:
			rr = makeRemoteOutcome(remoteKindIncomplete, []string{"input_changed"}, nil, nil)
		case unsupportedCoverage != "":
			rr = makeRemoteOutcome(remoteKindBlocked, []string{"unsupported_coverage_format"}, nil, nil)
		default:
			if ok, reason := localAuthorized(); !ok {
				if reason == "" {
					reason = "untrusted_command"
				}
				if reason == "state_busy" {
					noteStateBusy()
				}
				rr = makeRemoteOutcome(remoteKindBlocked, []string{reason}, nil, nil)
			} else if autoRun {
				if reason := a.autoAuthorizationFreshReason(autoState, project, root); reason != "" {
					rr = makeRemoteOutcome(remoteKindBlocked, []string{reason}, nil, nil)
				} else {
					remoteReq := req
					remoteReq.Scanner = autoState.record.Scanner
					handoff := collectHandoff()
					rr = a.runRemoteScan(project, remoteTask, snap, runID, remoteReq, func() (bool, string) {
						if ok, reason := localAuthorized(); !ok {
							if reason == "" {
								reason = "untrusted_command"
							}
							if reason == "state_busy" {
								noteStateBusy()
							}
							return false, reason
						}
						if reason := a.autoAuthorizationFreshReason(autoState, project, root); reason != "" {
							return false, reason
						}
						return true, ""
					}, inputDriftDetected, handoff)
				}
			} else {
				handoff := collectHandoff()
				rr = a.runRemoteScan(project, remoteTask, snap, runID, req, localAuthorized, inputDriftDetected, handoff)
			}
		}
		remoteScan = &rr
		// After remote wait and before sealing/final decision: recheck this
		// run's input snapshot, local authorization and credential reference.
		postDriftReasons, postDriftAny := runInputDriftCheck()
		if len(postDriftReasons) > 0 {
			driftReasons = append(driftReasons, postDriftReasons...)
		}
		if driftAny || postDriftAny {
			invalidateRemoteDerived(remoteKindIncomplete, []string{"input_changed"})
		}
		postAuthOK := true
		if ok, reason := localAuthorized(); !ok {
			postAuthOK = false
			if reason == "" {
				reason = "untrusted_command"
			}
			if reason == "state_busy" {
				noteStateBusy()
			}
			for i, ce := range entries {
				if !ce.affected && items[i].State == "not_applicable" {
					continue
				}
				clearItemInvalid(&items[i], ce, reason)
				track[i].reused = nil
				track[i].violationReasons = nil
				track[i].hadEvidence = false
				track[i].handoff = nil
				invalidatedItems[ce.chk.ID] = true
			}
			finalPolicyReasons = append(finalPolicyReasons, reason)
			invalidateRemoteWithReason(reason)
			if remoteScan != nil && !(remoteScan.kind == remoteKindOK || remoteScan.kind == remoteKindGateError) {
				// Never retain credential metadata on an authorization failure.
				remoteScan.credentialResolved = false
				remoteScan.credentialDigest = ""
				remoteScan.credentialProject = ""
				remoteScan.credentialService = ""
				remoteScan.credentialKey = ""
			}
		}
		authPrePublish = postAuthOK
		if postAuthOK {
			if reason := a.remoteCredentialChangedReason(project, remoteScan); reason != "" {
				invalidateRemoteWithReason(reason)
			}
		}
		if autoRun && autoState != nil {
			if reason := a.autoAuthorizationFreshReason(autoState, project, root); reason != "" {
				autoAuthFailed = true
				invalidateRemoteWithReason(reason)
				finalPolicyReasons = append(finalPolicyReasons, reason)
				if remoteScan != nil && !(remoteScan.kind == remoteKindOK || remoteScan.kind == remoteKindGateError) {
					remoteScan.credentialResolved = false
					remoteScan.credentialDigest = ""
					remoteScan.credentialProject = ""
					remoteScan.credentialService = ""
					remoteScan.credentialKey = ""
				}
			}
		}
		if !driftAny && !postDriftAny && autoAuthFailed == false {
			applySonarDedupe()
		}
	}
	// Schedule any remaining local items (supplementary checks after the
	// Sonar pass, or all local checks when no remote action was selected).
	deferredFallbackFailed := false
	deferredFallbackReason := ""
	for i := range entries {
		if invalidatedItems[entries[i].chk.ID] {
			continue
		}
		wasDeferred := remotePlanned && deferToSonar[i] && !scheduled[i]
		scheduleItem(i)
		if wasDeferred && !invalidatedItems[entries[i].chk.ID] && items[i].State == "incomplete" && items[i].Reason != nil {
			reason := *items[i].Reason
			if reason == "cleanup_unconfirmed" || reason == "process_leak" {
				// A mapped projectMetric may upload once before its deferred local
				// fallback, but a cleanup/process leak during that fallback stops
				// scheduling immediately and is invalidated through the unified
				// remote path after the final local-evidence policy check (so the
				// pending receipts still verify unrelated real local results, then
				// are suppressed before sealing).
				deferredFallbackFailed = true
				deferredFallbackReason = reason
				stopSchedule = true
			}
		}
	}
	// Final policy/registration boundary after executions and retries.
	localProducer := ""
	if frozenTP != nil {
		localProducer = frozenTP.Producer
	}
	for pass := 0; pass < 2; pass++ {
		if stateBusySeen {
			break
		}
		allowRetry := pass == 0
		anyRetry := false
		passAuth, passXE := a.readCommittedAuthState(project, localProducer)
		if passXE != nil {
			noteStateBusy()
			break
		}
		freshTrust, freshTrustRaw, freshTrustPresent, freshTrustErr := passAuth.Trust, passAuth.TrustRaw, passAuth.TrustPresent, passAuth.TrustErr
		freshTrustDigest := "absent"
		if freshTrustPresent {
			freshTrustDigest = core.DigestBytes(freshTrustRaw)
		}
		trustChanged := freshTrustErr != nil || freshTrustDigest != trustDigest
		var freshTP *core.TrustProject
		if freshTrustErr == nil && freshTrustPresent && freshTrust != nil {
			if tp, ok := freshTrust.Projects[project]; ok {
				tpCopy := tp
				freshTP = &tpCopy
			}
		}
		var freshEffectiveTP *core.TrustProject
		accessLost := false
		if freshTP != nil {
			if etp, _, er := a.effectiveTrustForRoot(project, root, cfg, freshTP); er == "" && etp != nil {
				freshEffectiveTP = etp
			} else {
				accessLost = true
			}
		} else if frozenTP != nil {
			accessLost = true
		}
		policyChanged := trustChanged || accessLost
		for i, ce := range entries {
			if stateBusySeen {
				break
			}
			item := &items[i]
			if !ce.affected && item.State == "not_applicable" {
				continue
			}
			if policyChanged {
				badReason := ""
				if freshTrustErr != nil || !freshTrustPresent || freshEffectiveTP == nil {
					badReason = "untrusted_command"
				} else {
					rc2 := resolveCheckPolicy(root, cfg, freshEffectiveTP, ce.chk, snap)
					equiv := policyEquivalent(ce.rc, rc2)
					// Use the latest merged protected requirements for the
					// item's required flag even when validation fails; a
					// protected required floor already observed is never lowered.
					if rc2.Req.Required {
						item.Required = true
					}
					if rc2.AuthCode != "" || !rc2.HasTrusted {
						badReason = rc2.AuthCode
						if badReason == "" {
							badReason = "untrusted_command"
						}
					} else if !equiv {
						badReason = "untrusted_command"
					}
					if badReason != "" && rc2.Req.Required != ce.rc.Req.Required {
						ce.rc.Req = rc2.Req
					}
				}
				if badReason != "" {
					clearItemInvalid(item, ce, badReason)
					track[i].reused = nil
					track[i].violationReasons = nil
					track[i].hadEvidence = false
					track[i].handoff = nil
					invalidatedItems[ce.chk.ID] = true
					finalPolicyReasons = append(finalPolicyReasons, badReason)
					if deduped[ce.chk.ID] {
						delete(deduped, ce.chk.ID)
					}
					continue
				}
			}
			if item.Source == "reused" || item.Source == "executed" {
				requireTool := item.Source == "executed"
				if code, next := a.verifySnapshotToolAndBinding(snap, root, ce, &ce.rc, requireTool); code != "" {
					clearItemInvalid(item, ce, code)
					if next != "" {
						item.Next = next
					}
					track[i].reused = nil
					track[i].violationReasons = nil
					track[i].hadEvidence = false
					track[i].handoff = nil
					invalidatedItems[ce.chk.ID] = true
					if item.Required {
						finalPolicyReasons = append(finalPolicyReasons, code)
					}
					continue
				}
			}
			if item.Source == "reused" && track[i].reused != nil {
				ev := track[i].reused
				ok, reason := verifyReusedFresh(ce, ev)
				if !ok {
					if reason == "state_busy" {
						noteStateBusy()
					}
					if allowRetry && !stateBusySeen && !stopSchedule && !track[i].retried && reason != "state_busy" && !ce.rc.MissingEntry && ce.rc.AuthCode == "" && ce.rc.HasTrusted && ce.inputDigest != "" {
						track[i].retried = true
						resetItemForRetry(item, ce)
						track[i].reused = nil
						track[i].violationReasons = nil
						track[i].hadEvidence = false
						track[i].handoff = nil
						executeEntry(i, ce, nil)
						anyRetry = true
					} else {
						clearItemInvalid(item, ce, reason)
						track[i].reused = nil
						track[i].violationReasons = nil
						track[i].hadEvidence = false
						track[i].handoff = nil
						invalidatedItems[ce.chk.ID] = true
						if item.Required || reason == "state_busy" {
							finalPolicyReasons = append(finalPolicyReasons, reason)
						}
					}
				}
				continue
			}
			if item.Source == "executed" {
				ok, reason := verifyExecutedFresh(ce, ce.chk.ID)
				if !ok {
					if reason == "state_busy" {
						noteStateBusy()
					}
					clearItemInvalid(item, ce, reason)
					track[i].violationReasons = nil
					track[i].hadEvidence = false
					track[i].handoff = nil
					invalidatedItems[ce.chk.ID] = true
					if item.Required || reason == "state_busy" {
						finalPolicyReasons = append(finalPolicyReasons, reason)
					}
				}
			}
		}
		if !anyRetry || stateBusySeen {
			break
		}
	}
	if deferredFallbackFailed {
		invalidateRemoteDerived(remoteKindIncomplete, []string{deferredFallbackReason})
		finalPolicyReasons = append(finalPolicyReasons, deferredFallbackReason)
	}
	if len(invalidatedItems) > 0 {
		filtered := pending[:0]
		for _, p := range pending {
			if !invalidatedItems[p.itemID] {
				filtered = append(filtered, p)
			}
		}
		pending = filtered
	}
	if remotePlanned {
		// Bind the scanner input handoff to the surviving local evidence and
		// verify this snapshot/reference set once more before sealing.
		if remoteScan != nil && (remoteScan.kind == remoteKindOK || remoteScan.kind == remoteKindGateError) && remoteScan.evidence != nil {
			if handoffManifestDigest(collectHandoff()) != remoteScan.evidence.HandoffManifestDigest {
				invalidateRemoteDerived(remoteKindIncomplete, []string{"input_changed"})
				driftReasons = append(driftReasons, "input_changed")
			}
		}
		preSealDriftReasons, preSealDriftAny := runInputDriftCheck()
		if len(preSealDriftReasons) > 0 {
			driftReasons = append(driftReasons, preSealDriftReasons...)
		}
		if preSealDriftAny {
			invalidateRemoteDerived(remoteKindIncomplete, []string{"input_changed"})
		}
		if autoRun && autoState != nil {
			if reason := a.autoAuthorizationFreshReason(autoState, project, root); reason != "" {
				autoAuthFailed = true
				invalidateRemoteWithReason(reason)
			}
		}
		if len(deduped) > 0 && dedupAuthState != nil {
			if reason := a.autoAuthorizationFreshReason(dedupAuthState, project, root); reason != "" {
				invalidateRemoteWithReason(reason)
				finalPolicyReasons = append(finalPolicyReasons, reason)
			}
		}
		// Recheck fixed-at-start binding/trust state before sealing conclusions.
		remoteResolved := a.resolveRemoteFromTask(project, remoteTask)
		if remoteScan != nil && (remoteScan.kind == remoteKindOK || remoteScan.kind == remoteKindGateError) && !remoteStateAllowsScan(remoteResolved) {
			invalidateRemoteDerived(remoteKindBlocked, remoteBlockReasons(remoteResolved))
		}
	} else {
		driftReasons, driftAny = runInputDriftCheck()
		var authPreReason string
		authPrePublish, authPreReason = localAuthorized()
		if !authPrePublish && authPreReason == "state_busy" {
			noteStateBusy()
		}
	}
	remoteResolved := a.resolveRemoteFromTask(project, remoteTask)
	type stagedReceiptRef struct{ itemID, token string }
	stagedReceipts := []stagedReceiptRef{}
	markReceiptFailure := func(itemID, msg string) {
		for i := range items {
			if items[i].ID == itemID {
				items[i].State = "incomplete"
				items[i].Reason = ptrStr("state_error")
				items[i].Next = "回执封存失败（" + msg + "），修正私有状态目录后重试"
				items[i].Issues = []core.Issue{}
				items[i].Counts = core.Counts{}
				items[i].SetBlocking(false)
				track[i].violationReasons = nil
			}
		}
	}
	suppressReceipts := autoAuthFailed || deferredFallbackFailed || stateBusySeen
	if remoteScan != nil {
		for _, r := range remoteScan.public.Reasons {
			switch r {
			case "input_changed", "credential_changed", "binding_changed", "trust_changed", "trust_revoked", "trust_missing",
				"trust_unverified", "authorization_changed", "scanner_changed", "untrusted_command", "identity_changed",
				"canceled", "snapshot_error", "state_error", "cleanup_unconfirmed", "process_leak", "state_busy":
				suppressReceipts = true
			}
		}
	}
	if suppressReceipts {
		pending = nil
	}
	// Stage pending receipts in the hidden staging area before the short final
	// commit boundary. Nothing staged here is discoverable or reusable.
	for _, pr := range pending {
		if stateBusySeen {
			break
		}
		var item *core.Item
		var ce *checkEntry
		var idx int
		for i := range entries {
			if entries[i].chk.ID == pr.itemID {
				idx = i
				item = &items[i]
				ce = entries[i]
				break
			}
		}
		if item == nil || ce == nil || item.State == "incomplete" {
			continue
		}
		publishSnap, publishBusy := a.readCommittedAuthState(project, pr.producer)
		if publishBusy != nil {
			noteStateBusy()
			break
		}
		publishTrust, publishTrustRaw, publishPresent, publishErr := publishSnap.Trust, publishSnap.TrustRaw, publishSnap.TrustPresent, publishSnap.TrustErr
		publishDigest := "absent"
		if publishPresent {
			publishDigest = core.DigestBytes(publishTrustRaw)
		}
		publishEffectiveTP := (*core.TrustProject)(nil)
		publishAccessReason := ""
		if publishErr == nil && publishPresent && publishTrust != nil {
			if tp, ok := publishTrust.Projects[project]; ok {
				if etp, _, er := a.effectiveTrustForRoot(project, root, cfg, &tp); er == "" && etp != nil {
					publishEffectiveTP = etp
				} else {
					publishAccessReason = "untrusted_command"
				}
			} else {
				publishAccessReason = "untrusted_command"
			}
		}
		if publishErr != nil || !publishPresent || publishDigest != trustDigest || publishAccessReason != "" {
			badReason := "untrusted_command"
			if publishAccessReason != "" {
				badReason = publishAccessReason
			} else if publishErr == nil && publishPresent && publishTrust != nil && publishEffectiveTP != nil {
				rc2 := resolveCheckPolicy(root, cfg, publishEffectiveTP, ce.chk, snap)
				equiv := policyEquivalent(ce.rc, rc2)
				if rc2.Req.Required {
					item.Required = true
				}
				if rc2.AuthCode == "" && rc2.HasTrusted && equiv {
					publishErr = nil
					badReason = ""
				} else if rc2.AuthCode != "" {
					badReason = rc2.AuthCode
				}
			}
			if badReason != "" {
				clearItemInvalid(item, ce, badReason)
				track[idx].violationReasons = nil
				track[idx].hadEvidence = false
				finalPolicyReasons = append(finalPolicyReasons, badReason)
				continue
			}
		}
		reg, regReason := committedRegistration(publishSnap, project, pr.producer)
		if reg == nil || !reg.Enabled || reg.Generation != pr.gen || reg.Profile != pr.profile || reg.Project != project || reg.Producer != frozenTP.Producer || (preflightReg != nil && preflightRegErr == nil && reg.Generation != preflightReg.Generation) {
			if regReason == "" {
				regReason = "stale_report"
			}
			clearItemInvalid(item, ce, regReason)
			track[idx].violationReasons = nil
			track[idx].hadEvidence = false
			if item.Required {
				finalPolicyReasons = append(finalPolicyReasons, regReason)
			}
			continue
		}
		found := false
		for _, c := range reg.Checks {
			if c == pr.itemID {
				found = true
				break
			}
		}
		if !found {
			clearItemInvalid(item, ce, "stale_report")
			track[idx].violationReasons = nil
			track[idx].hadEvidence = false
			if item.Required {
				finalPolicyReasons = append(finalPolicyReasons, "stale_report")
			}
			continue
		}
		revoked := false
		for _, r := range reg.RevokedRuns {
			if r == runID {
				revoked = true
				break
			}
		}
		if revoked {
			clearItemInvalid(item, ce, "stale_report")
			track[idx].violationReasons = nil
			track[idx].hadEvidence = false
			if item.Required {
				finalPolicyReasons = append(finalPolicyReasons, "stale_report")
			}
			continue
		}
		if token, err := a.b.StageReceipt(project, pr.producer, reg, pr.receipt, pr.inputData, pr.reportRaw, pr.artifacts); err != nil {
			markReceiptFailure(pr.itemID, errCode(err))
		} else if token != "" {
			stagedReceipts = append(stagedReceipts, stagedReceiptRef{itemID: pr.itemID, token: token})
		}
	}
	// Post-staging final scans and remote/auto checks (outside the shared
	// commit lock). Any change discards staged tokens before sealing.
	finalInvalidation := false
	postSealDriftReasons, postSealDriftAny := runInputDriftCheck()
	if len(postSealDriftReasons) > 0 {
		driftReasons = append(driftReasons, postSealDriftReasons...)
	}
	if postSealDriftAny {
		finalInvalidation = true
		invalidateRemoteDerived(remoteKindIncomplete, []string{"input_changed"})
	}
	preAuthOK, preAuthReason := localAuthorized()
	if !preAuthOK && preAuthReason == "state_busy" {
		noteStateBusy()
	}
	if authPrePublish && !preAuthOK {
		if preAuthReason == "" {
			preAuthReason = "untrusted_command"
		}
		finalInvalidation = true
		for i, ce := range entries {
			if !ce.affected && items[i].State == "not_applicable" {
				continue
			}
			clearItemInvalid(&items[i], ce, preAuthReason)
			track[i].reused = nil
			track[i].violationReasons = nil
			track[i].hadEvidence = false
			invalidatedItems[ce.chk.ID] = true
		}
		finalPolicyReasons = append(finalPolicyReasons, preAuthReason)
	}
	if !preAuthOK {
		finalInvalidation = true
		reason := preAuthReason
		if reason == "" {
			reason = "untrusted_command"
		}
		invalidateRemoteWithReason(reason)
		if remoteScan != nil && !(remoteScan.kind == remoteKindOK || remoteScan.kind == remoteKindGateError) {
			remoteScan.credentialResolved = false
			remoteScan.credentialDigest = ""
			remoteScan.credentialProject = ""
			remoteScan.credentialService = ""
			remoteScan.credentialKey = ""
		}
	}
	if authPrePublish && (autoRun || len(deduped) > 0) {
		reason := ""
		if autoRun && autoState != nil {
			reason = a.autoAuthorizationFreshReason(autoState, project, root)
		}
		if reason == "" && len(deduped) > 0 && dedupAuthState != nil {
			reason = a.autoAuthorizationFreshReason(dedupAuthState, project, root)
		}
		if reason != "" {
			finalInvalidation = true
			autoAuthFailed = true
			invalidateRemoteWithReason(reason)
			finalPolicyReasons = append(finalPolicyReasons, reason)
		}
	}
	if preAuthOK && remoteScan != nil {
		remoteResolved = a.resolveRemoteFromTask(project, remoteTask)
		if remoteScan != nil && (remoteScan.kind == remoteKindOK || remoteScan.kind == remoteKindGateError) && !remoteStateAllowsScan(remoteResolved) {
			finalInvalidation = true
			invalidateRemoteDerived(remoteKindBlocked, remoteBlockReasons(remoteResolved))
		}
		if remoteScan != nil && (remoteScan.kind == remoteKindOK || remoteScan.kind == remoteKindGateError) {
			if reason := a.remoteCredentialChangedReason(project, remoteScan); reason != "" {
				finalInvalidation = true
				invalidateRemoteWithReason(reason)
			}
		}
	}
	if stateBusySeen {
		finalInvalidation = true
	}
	// Final short commit boundary: one shared state-root read lock protects
	// final journal/trust/registration/identity rechecks and all staged token
	// sealed renames. No long scans or tool execution happen inside the lock.
	localProducer = ""
	if frozenTP != nil {
		localProducer = frozenTP.Producer
	}
	if !stateBusySeen && !finalInvalidation {
		if checkFinalBoundaryHook != nil {
			checkFinalBoundaryHook("before_lock", project, runID)
		}
		unlock, lerr := a.b.AcquireSharedLock(a.stateRootLockName())
		if lerr != nil {
			noteStateBusy()
			finalInvalidation = true
		} else {
			boundaryOK := true
			if checkFinalBoundaryHook != nil {
				checkFinalBoundaryHook("locked", project, runID)
			}
			authCache := map[string]*committedAuthState{}
			readPair := func(producer string) (*committedAuthState, *core.Error) {
				if p, ok := authCache[producer]; ok {
					return p, nil
				}
				p, xe := a.readCommittedAuthStateHeld(project, producer)
				if xe != nil {
					return nil, xe
				}
				authCache[producer] = p
				return p, nil
			}
			validateTrust := func(ce *checkEntry, item *core.Item, pair *committedAuthState) (bool, string) {
				if pair == nil {
					return false, "state_busy"
				}
				if pair.TrustErr != nil || !pair.TrustPresent || pair.Trust == nil {
					return false, "untrusted_command"
				}
				tp, ok := pair.Trust.Projects[project]
				if !ok {
					return false, "untrusted_command"
				}
				if frozenTP != nil && tp.Producer != frozenTP.Producer {
					return false, "untrusted_command"
				}
				etp, _, er := a.effectiveTrustForRoot(project, root, cfg, &tp)
				if er != "" || etp == nil {
					return false, "untrusted_command"
				}
				rc2 := resolveCheckPolicy(root, cfg, etp, ce.chk, snap)
				if rc2.Req.Required {
					item.Required = true
				}
				if rc2.AuthCode != "" || !rc2.HasTrusted {
					code := rc2.AuthCode
					if code == "" {
						code = "untrusted_command"
					}
					return false, code
				}
				if !policyEquivalent(ce.rc, rc2) {
					return false, "untrusted_command"
				}
				return true, ""
			}
			invalidateBoundaryItem := func(i int, ce *checkEntry, reason string) {
				clearItemInvalid(&items[i], ce, reason)
				track[i].reused = nil
				track[i].violationReasons = nil
				track[i].hadEvidence = false
				track[i].handoff = nil
				invalidatedItems[ce.chk.ID] = true
				if deduped[ce.chk.ID] {
					delete(deduped, ce.chk.ID)
				}
			}
			localPair, pxe := readPair(localProducer)
			if pxe != nil {
				noteStateBusy()
				boundaryOK = false
			}
			if boundaryOK {
				for i, ce := range entries {
					if stateBusySeen {
						break
					}
					item := &items[i]
					if !ce.affected && item.State == "not_applicable" {
						continue
					}
					if item.State == "incomplete" {
						continue
					}
					if ok, reason := validateTrust(ce, item, localPair); !ok {
						invalidateBoundaryItem(i, ce, reason)
						finalPolicyReasons = append(finalPolicyReasons, reason)
					}
				}
			}
			if stateBusySeen {
				boundaryOK = false
			}
			if boundaryOK {
				for i, ce := range entries {
					if stateBusySeen {
						break
					}
					item := &items[i]
					if !ce.affected && item.State == "not_applicable" {
						continue
					}
					if item.Source == "reused" && track[i].reused != nil {
						ev := track[i].reused
						pair, e := readPair(ev.Producer)
						if e != nil {
							noteStateBusy()
							break
						}
						if ok, reason := validateTrust(ce, item, pair); !ok {
							invalidateBoundaryItem(i, ce, reason)
							if item.Required || reason == "state_busy" {
								finalPolicyReasons = append(finalPolicyReasons, reason)
							}
							continue
						}
						reg, code := committedRegistration(pair, project, ev.Producer)
						if reg == nil {
							if code == "state_busy" {
								noteStateBusy()
								break
							}
							invalidateBoundaryItem(i, ce, code)
							if item.Required || code == "state_busy" {
								finalPolicyReasons = append(finalPolicyReasons, code)
							}
							continue
						}
						if frozenTP != nil && ev.Producer == frozenTP.Producer && preflightReg != nil && reg.Generation != preflightReg.Generation {
							invalidateBoundaryItem(i, ce, "stale_report")
							if item.Required {
								finalPolicyReasons = append(finalPolicyReasons, "stale_report")
							}
							continue
						}
						if _, exe := a.b.VerifyReceiptStructure(project, ev.Producer, reg, ev.Dir, now); exe != nil {
							invalidateBoundaryItem(i, ce, exe.Code)
							if item.Required {
								finalPolicyReasons = append(finalPolicyReasons, exe.Code)
							}
							continue
						}
						if code, next := a.verifySnapshotToolAndBinding(snap, root, ce, &ce.rc, false); code != "" {
							invalidateBoundaryItem(i, ce, code)
							if next != "" {
								items[i].Next = next
							}
							if item.Required {
								finalPolicyReasons = append(finalPolicyReasons, code)
							}
							continue
						}
						continue
					}
					if item.Source == "executed" && frozenTP != nil && frozenTP.Producer != "" {
						pair, e := readPair(frozenTP.Producer)
						if e != nil {
							noteStateBusy()
							break
						}
						if ok, reason := validateTrust(ce, item, pair); !ok {
							invalidateBoundaryItem(i, ce, reason)
							if item.Required || reason == "state_busy" {
								finalPolicyReasons = append(finalPolicyReasons, reason)
							}
							continue
						}
						reg, code := committedRegistration(pair, project, frozenTP.Producer)
						if reg == nil {
							if code == "state_busy" {
								noteStateBusy()
								break
							}
							invalidateBoundaryItem(i, ce, code)
							if item.Required {
								finalPolicyReasons = append(finalPolicyReasons, code)
							}
							continue
						}
						bad := ""
						if !reg.Enabled || reg.Profile != ce.rc.Profile {
							bad = "stale_report"
						}
						if bad == "" {
							okCheck := false
							for _, c := range reg.Checks {
								if c == ce.chk.ID {
									okCheck = true
									break
								}
							}
							if !okCheck {
								bad = "stale_report"
							}
						}
						if bad == "" {
							for _, r := range reg.RevokedRuns {
								if r == runID {
									bad = "stale_report"
									break
								}
							}
						}
						if bad == "" && (preflightReg == nil || preflightRegErr != nil || reg.Generation != preflightReg.Generation) {
							bad = "stale_report"
						}
						if bad == "" {
							if code, next := a.verifySnapshotToolAndBinding(snap, root, ce, &ce.rc, true); code != "" {
								bad = code
								if next != "" {
									items[i].Next = next
								}
							}
						}
						if bad != "" {
							invalidateBoundaryItem(i, ce, bad)
							if item.Required {
								finalPolicyReasons = append(finalPolicyReasons, bad)
							}
						}
					}
				}
			}
			if stateBusySeen {
				boundaryOK = false
			}
			if !boundaryOK {
				for _, st := range stagedReceipts {
					_ = a.b.DiscardStagedReceipt(st.token)
				}
				stagedReceipts = nil
			} else {
				kept := stagedReceipts[:0]
				for _, st := range stagedReceipts {
					if invalidatedItems[st.itemID] {
						_ = a.b.DiscardStagedReceipt(st.token)
						continue
					}
					kept = append(kept, st)
				}
				stagedReceipts = kept
				for _, st := range stagedReceipts {
					if _, err := a.b.CommitStagedReceipt(st.token); err != nil {
						_ = a.b.DiscardStagedReceipt(st.token)
						markReceiptFailure(st.itemID, errCode(err))
					}
				}
				stagedReceipts = nil
			}
			unlock()
		}
	}
	if finalInvalidation || stateBusySeen {
		for _, st := range stagedReceipts {
			_ = a.b.DiscardStagedReceipt(st.token)
		}
		stagedReceipts = nil
	}
	if stateBusySeen {
		finalPolicyReasons = append(finalPolicyReasons, "state_busy")
		pending = nil
		for _, st := range stagedReceipts {
			_ = a.b.DiscardStagedReceipt(st.token)
		}
		stagedReceipts = nil
		for i, ce := range entries {
			if !ce.affected && items[i].State == "not_applicable" {
				continue
			}
			clearItemInvalid(&items[i], ce, "state_busy")
			items[i].Next = nextForReason("state_busy")
			track[i].reused = nil
			track[i].violationReasons = nil
			track[i].hadEvidence = false
			track[i].handoff = nil
			invalidatedItems[ce.chk.ID] = true
			if deduped[ce.chk.ID] {
				delete(deduped, ce.chk.ID)
			}
		}
		if remoteScan != nil {
			invalidateRemoteWithReason("state_busy")
		}
	}
	remoteRequiredUnmet := false
	for _, ce := range entries {
		if ce.chk.RemoteRequired {
			remoteRequiredUnmet = true
		}
	}
	// Fill default nil slices and compute aggregate.
	incompleteBlocking := false
	violationBlocking := false
	reasons := []string{}
	addReason := func(r string) {
		if r == "" {
			return
		}
		for _, x := range reasons {
			if x == r {
				return
			}
		}
		reasons = append(reasons, r)
	}
	// Put drift reasons first deterministically.
	for _, r := range driftReasons {
		addReason(r)
	}
	for i := range items {
		if items[i].Expected == nil {
			items[i].Expected = []string{}
		}
		if items[i].Covered == nil {
			items[i].Covered = []string{}
		}
		if items[i].Environment == nil {
			items[i].Environment = []string{}
		}
		if items[i].Issues == nil {
			items[i].Issues = []core.Issue{}
		}
		if items[i].Metrics == nil {
			items[i].Metrics = []core.MetricOut{}
		}
		if items[i].State == "incomplete" && items[i].Required {
			incompleteBlocking = true
			if items[i].Reason != nil {
				addReason(*items[i].Reason)
			}
		}
		if items[i].Blocking() {
			violationBlocking = true
			for _, vr := range track[i].violationReasons {
				addReason(vr)
			}
			if len(track[i].violationReasons) == 0 && items[i].Reason != nil {
				addReason(*items[i].Reason)
			}
		}
	}
	remoteSatisfied := false
	if remoteScan != nil {
		switch remoteScan.kind {
		case remoteKindOK:
			remoteSatisfied = true
		case remoteKindGateError:
			remoteSatisfied = true
			violationBlocking = true
			for _, r := range remoteScan.public.Reasons {
				addReason(r)
			}
		case remoteKindUnbound:
			// Pure local result; remoteRequired below still blocks if requested.
		default:
			incompleteBlocking = true
			for _, r := range remoteScan.public.Reasons {
				addReason(r)
			}
		}
	}
	if remoteRequiredUnmet && !remoteSatisfied {
		incompleteBlocking = true
		addReason("remote_required")
	}
	for _, r := range finalPolicyReasons {
		incompleteBlocking = true
		addReason(r)
	}
	if incompleteBlocking {
		out.Status = "incomplete"
		out.Exit = 2
	} else if violationBlocking {
		out.Status = "violation"
		out.Exit = 1
	} else {
		out.Status = "pass"
		out.Exit = 0
		reasons = []string{}
	}
	out.Reasons = reasons
	if out.Status == "pass" && scopePlan.Requested == "incremental" && actual == "incremental" && len(items) > 0 {
		allSkipped := true
		for i := range items {
			if items[i].State != "not_applicable" {
				allSkipped = false
				break
			}
		}
		if allSkipped {
			out.Notice = "无增量变化，未执行任何检查（no incremental changes; no checks executed）；首次完整体检请运行 xmochi check --full"
		}
	}
	// Global snapshot digest.
	cfgJSON, _ := json.Marshal(cfg)
	policy := core.DigestBytes(append(cfgJSON, []byte(trustDigest)...))
	manifest := snap.Manifest()
	snapDigest := core.ComputeSnapshotDigest(project, scopePlan.Requested, actual, scopePlan.Target, scopePlan.Base, manifest, policy)
	out.Scope = &scopeOut
	out.Snapshot = &snapDigest
	if baselineLoaded && baselineObj != nil {
		out.Baseline = baselineObj.Revision
	} else {
		out.Baseline = nil
	}
	remote := remoteResolved
	out.Remote = &remote
	if remoteScan != nil {
		pub := remoteScan.public
		out.RemoteRun = &pub
	}
	out.Items = items
	return out
}

func SafeProducer(s string) bool {
	if s == "" || s == "." || s == ".." || len(s) > 128 {
		return false
	}
	for _, r := range s {
		if r == '/' || r == '\\' || r == 0 || r < 0x20 {
			return false
		}
	}
	return true
}

func safePrefix(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
		if b.Len() >= 24 {
			break
		}
	}
	if b.Len() == 0 {
		return "x"
	}
	return b.String()
}

func sortedUniqueStrings(xs []string) []string {
	if len(xs) == 0 {
		return []string{}
	}
	cp := append([]string(nil), xs...)
	sort.Strings(cp)
	out := cp[:0]
	for _, x := range cp {
		if len(out) == 0 || out[len(out)-1] != x {
			out = append(out, x)
		}
	}
	return out
}

func placeholderMetrics(req core.Requirements, reason string) []core.MetricOut {
	out := make([]core.MetricOut, 0, len(req.Metrics))
	for _, m := range req.Metrics {
		r := reason
		out = append(out, core.MetricOut{Name: m.Name, Unit: m.Unit, Reason: &r})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func resetItemForRetry(item *core.Item, ce *checkEntry) {
	item.State = "not_run"
	item.Source = "none"
	item.Receipt = nil
	item.Producer = nil
	item.Generation = nil
	item.ChildExit = nil
	item.Tests = nil
	item.Covered = []string{}
	item.Environment = []string{}
	item.Counts = core.Counts{}
	item.Issues = []core.Issue{}
	item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
	item.Reason = nil
	item.Next = ""
	item.SetBlocking(false)
	item.SetUncertain(false)
}

func clearItemInvalid(item *core.Item, ce *checkEntry, reason string) {
	resetItemForRetry(item, ce)
	item.State = "incomplete"
	item.Reason = ptrStr(reason)
	item.Next = nextForReason(reason)
}

func applyFinalized(item *core.Item, fin finalized) {
	item.Counts = fin.Counts
	item.Issues = fin.Issues
	if item.Issues == nil {
		item.Issues = []core.Issue{}
	}
	item.Metrics = fin.Metrics
	if item.Metrics == nil {
		item.Metrics = []core.MetricOut{}
	}
	if fin.State == "incomplete" {
		item.State = "incomplete"
	} else if fin.State == "findings" {
		item.State = "findings"
	} else {
		item.State = "clean"
	}
	item.SetBlocking(fin.Blocking)
	item.SetUncertain(fin.UncertainBlocking)
	if fin.Reason != "" {
		item.Reason = ptrStr(fin.Reason)
	} else if fin.IncompleteReason != "" {
		item.Reason = ptrStr(fin.IncompleteReason)
	} else {
		item.Reason = nil
	}
	if fin.Next != "" {
		item.Next = fin.Next
	}
}

func markInputChanged(item *core.Item, _ []string, reason string) {
	item.State = "incomplete"
	item.Source = "none"
	item.Receipt = nil
	item.Producer = nil
	item.Generation = nil
	item.ChildExit = nil
	item.Tests = nil
	item.Covered = []string{}
	item.Counts = core.Counts{}
	item.Issues = []core.Issue{}
	item.Metrics = []core.MetricOut{}
	item.Reason = ptrStr(reason)
	item.Next = "输入在检查期间发生变化，丢弃受影响结论并重新采集后再检查"
	item.SetBlocking(false)
	item.SetUncertain(false)
}

func overrideWithReject(primary string, rejects []string) string {
	if len(rejects) == 0 {
		return primary
	}
	has := func(code string) bool {
		for _, r := range rejects {
			if r == code {
				return true
			}
		}
		return false
	}
	if primary == "missing_tool" {
		// Missing tool is actionable and must not be hidden by stale receipt
		// rejection reasons when an execution would be needed.
		return primary
	}
	if primary == "missing_entry" {
		for _, pref := range []string{"stale_report", "duplicate_key", "missing_attachment", "zero_tests", "scope_incomplete", "incomplete_report"} {
			if has(pref) {
				return pref
			}
		}
	}
	return primary
}

func missingEntryNext(chk core.Check) string {
	missing := []string{}
	if chk.Argv == nil {
		missing = append(missing, "argv")
	}
	if chk.Report == nil {
		missing = append(missing, "report")
	}
	return "检查 " + chk.ID + " 缺少可执行入口（" + strings.Join(missing, "/") + "）：在 .xmochi/project.json 补齐 argv 与受信 report（json-v1 或 gofmt-v1），或运行 xmochi init（交互终端）生成受支持入口；Go 项目可生成 gofmt -l 检查。"
}

func untrustedCommandNext(statePath, project, root string, chk core.Check) string {
	trustPath := filepath.Join(statePath, "trust.json")
	argvInfo := "无"
	if len(chk.Argv) > 0 {
		argvInfo = jsonArgvString(chk.Argv)
	}
	return "核对工作区外受保护的 " + trustPath + " 中项目 " + project + " 的检查 " + chk.ID +
		"：需批准 root=" + canonicalPath(root) + "、argv=" + argvInfo + "、scope=" + jsonArgvString(chk.Scope) +
		"、tool/adapter/profile 与规则摘要；可运行 xmochi init（交互终端）重新确认授权，或由维护者手工更新受保护信任策略后重试。"
}

func nextForReason(code string) string {
	switch code {
	case "missing_entry":
		return "在 .xmochi/project.json 中补齐 argv/report（Go 项目可运行 xmochi init（交互终端）生成 gofmt 入口），并完成受信策略绑定后重新检查"
	case "missing_tool":
		return "安装或提供受信策略要求的项目工具并确保其在 PATH 中（不会自动安装），或修正受信 argv/入口后重试"
	case "untrusted_command":
		return "核对工作区外受保护状态目录的 trust.json（根路径、argv、tool、adapter、ruleDigest、范围）；运行 xmochi init（交互终端）重新确认授权或由维护者修正后重试"
	case "untrusted_receipt":
		return "核对工作区外受保护状态目录的 registry/<project>/<producer>.json（是否存在、启用状态、profile、checks、权限）；运行 xmochi init（交互终端）重新授权或由维护者修复登记后重试；不要放宽权限"
	case "invalid_json", "invalid_report":
		return "检查工具输出是否符合受信报告契约（json-v1 或 gofmt-v1），修正工具输出或配置后重新检查；不要伪造通过"
	case "no_checks":
		return "在 .xmochi/project.json 中声明检查条目，或运行 xmochi init（交互终端）生成接入配置后重新检查"
	case "no_applicable_objects":
		return "确认 scope 路径内有应检文件（Go 格式检查需至少有 .go 文件），或提供可复核的不适用依据后重新检查"
	case "config_missing":
		return "在项目根运行 xmochi init（交互终端）生成 .xmochi/project.json，或恢复受版本管理的项目配置后重新检查"
	case "stale_report":
		return "当前输入已变化，旧回执不可复用；取得当前输入的新的受信证据"
	case "duplicate_key":
		return "修正原生报告或配置中的重复 JSON 键并重新执行"
	case "timeout":
		return "检查超时，定位挂起命令或提高受信超时上限后重试"
	case "output_limit":
		return "检查输出超过限额，确认工具未异常输出后重试"
	case "process_leak":
		return "子进程派生了未回收的后代，修复后重试"
	case "state_busy":
		return "共享状态根有活动 init 事务或未恢复的事务日志，无法确认原子授权视图；未启动工具、未发布回执。请稍后重试，或完成/恢复该 init 事务后重新运行 xmochi check --full"
	case "cleanup_unconfirmed":
		return "进程边界或副本清理未确认，已隔离残留目录，停止后续不安全调用"
	case "canceled":
		return "检查已取消，重新发起检查"
	case "scope_incomplete":
		return "补齐应检对象的覆盖范围后重试"
	case "zero_tests":
		return "应测检查零用例或全部跳过，补齐并真实执行测试"
	case "tests_missing":
		return "提供实际执行的测试计数"
	case "incomplete_report":
		return "原生报告标记为不完整，补全覆盖与执行后重试"
	case "missing_attachment":
		return "提供回执要求的必需附件原件并重新执行"
	case "input_changed":
		return "输入在检查期间变化，重新采集后再检查"
	case "identity_uncertain":
		return "补充可信分支上下文或语法证据后复检"
	case "metric_missing":
		return "取得要求的真实指标原件后复查"
	case "unexpected_exit", "execution_error":
		return "检查受信命令的退出码与 stderr 诊断，修复语法/读取/环境问题后重新检查（不会自动安装工具）"
	default:
		return "根据缺口补齐后重新检查"
	}
}

var _ = errors.New
var _ = os.FileMode(0)
