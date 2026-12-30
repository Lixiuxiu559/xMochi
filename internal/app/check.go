package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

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
	chk         core.Check
	rc          resolvedCheck
	affected    bool
	notApplic   string
	expected    []string
	tests       []string
	objUnsafe   string
	logical     core.LogicalInput
	inputBytes  []byte
	inputDigest string
	inputErr    *core.Error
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
	freshTrust, _, present, err := a.b.ReadTrust()
	if err != nil || !present || freshTrust == nil {
		return false, "untrusted_command"
	}
	tp, ok := freshTrust.Projects[project]
	if !ok || canonicalPath(tp.Root) != canonicalPath(root) {
		return false, "untrusted_command"
	}
	if len(entries) == 0 {
		return false, "untrusted_command"
	}
	tpCopy := tp
	for _, ce := range entries {
		if ce == nil || ce.rc.AuthCode != "" || !ce.rc.HasTrusted {
			return false, "untrusted_command"
		}
		rcNow := resolveCheckPolicy(root, cfg, &tpCopy, ce.chk, snap)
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
		trustCur, trustRawCur, tpresent, terr := a.b.ReadTrust()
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
			tr, traw, tpresent, terr := a.b.ReadTrust()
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
			tr, traw, tpresent, terr := a.b.ReadTrust()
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
		if affected && ce.objUnsafe == "" && len(ce.expected) > 0 && ce.rc.HasTrusted {
			var scopeChanges []string
			if actual != "full" {
				scopeChanges = capture.NetChanges
			}
			_, raw, dig, ierr := buildLogicalInput(root, cfg, snap, chk, ce.rc, ce.expected, ce.tests, scopeChanges, scopePlan, capture.NetChanges)
			if ierr != nil {
				ce.inputErr = ierr
			} else {
				ce.inputBytes = raw
				ce.inputDigest = dig
			}
		}
		entries = append(entries, ce)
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
		BaselineRev: baselineRev, Items: planItems,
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
	// Registration cache for reuse/publish.
	regCache := map[string]*core.Registration{}
	loadReg := func(producer string) *core.Registration {
		if r, ok := regCache[producer]; ok {
			return r
		}
		reg, _, _, err := a.b.ReadTrustedRegistration(project, producer)
		if err != nil || reg == nil || reg.Project != project || reg.Producer != producer {
			regCache[producer] = nil
			return nil
		}
		regCache[producer] = reg
		return reg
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
	collectCandidates := func() []reuseCand {
		seen := map[string]bool{}
		var out []reuseCand
		add := func(prod, dir string) {
			key := prod + "\x00" + dir
			if seen[key] {
				return
			}
			seen[key] = true
			reg := loadReg(prod)
			if reg == nil || !reg.Enabled {
				return
			}
			out = append(out, reuseCand{dir: dir, producer: prod, reg: reg})
		}
		for _, prod := range producers {
			dirs, err := a.b.ScanSealedCandidates(project, prod)
			if err != nil {
				continue
			}
			for _, d := range dirs {
				add(prod, d)
			}
		}
		for _, clue := range req.Reuse {
			if clue == "" {
				continue
			}
			for _, prod := range producers {
				if d, err := a.b.LocateCandidate(project, prod, clue); err == nil {
					add(prod, d)
				}
			}
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].producer != out[j].producer {
				return out[i].producer < out[j].producer
			}
			return out[i].dir < out[j].dir
		})
		return out
	}
	candidates := collectCandidates()

	type itemTrack struct {
		violationReasons []string
		chk              core.Check
		metricsReq       core.Requirements
		hadEvidence      bool
		reused           *core.ReceiptEvidence
		retried          bool
	}
	track := make([]itemTrack, len(entries))
	var pending []pendingReceipt
	stopSchedule := false
	allowedPublish := func(ce *checkEntry) (*core.Registration, bool) {
		if frozenTP == nil || frozenTP.Producer == "" || !ce.rc.HasTrusted || ce.rc.AuthCode != "" {
			return nil, false
		}
		reg, _, _, err := a.b.ReadTrustedRegistration(project, frozenTP.Producer)
		if err != nil || reg == nil || !reg.Enabled || reg.Project != project || reg.Producer != frozenTP.Producer || reg.Profile != ce.rc.Profile {
			return nil, false
		}
		ok := false
		for _, c := range reg.Checks {
			if c == ce.chk.ID {
				ok = true
				break
			}
		}
		if !ok {
			return nil, false
		}
		return reg, true
	}
	// authorizeLaunch re-reads the latest protected policy from disk at every
	// native tool launch boundary (initial queue and bounded retry). It never
	// trusts the earlier planning/round snapshot. On denial the caller must not
	// start a process; the item is failed under the latest requirements.
	authorizeLaunch := func(ce *checkEntry, item *core.Item) (bool, string) {
		freshTrust, _, present, err := a.b.ReadTrust()
		if err != nil || !present || freshTrust == nil {
			return false, "untrusted_command"
		}
		tp, ok := freshTrust.Projects[project]
		if !ok {
			return false, "untrusted_command"
		}
		tpCopy := tp
		rcNow := resolveCheckPolicy(root, cfg, &tpCopy, ce.chk, snap)
		if rcNow.Req.Required {
			item.Required = true
		}
		if rcNow.AuthCode != "" || !rcNow.HasTrusted {
			reason := rcNow.AuthCode
			if reason == "" {
				reason = "untrusted_command"
			}
			ce.rc.Req = rcNow.Req
			return false, reason
		}
		if !policyEquivalent(ce.rc, rcNow) {
			ce.rc.Req = rcNow.Req
			return false, "untrusted_command"
		}
		return true, ""
	}
	executeEntry := func(i int, ce *checkEntry, rejectReasons []string) {
		item := &items[i]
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
		if authorized, reason := authorizeLaunch(ce, item); !authorized {
			_ = a.b.CleanupDir(scratch)
			clearItemInvalid(item, ce, reason)
			track[i].reused = nil
			track[i].violationReasons = nil
			track[i].hadEvidence = false
			return
		}
		started := a.b.ClockNow()
		execRes := a.b.RunProcessExec(core.ExecSpec{
			Dir: workdir, ScratchRoot: filepath.Join(scratch, "execroot"), Argv: ce.rc.Argv,
			Timeout: time.Duration(ce.rc.Req.TimeoutSeconds) * time.Second, Grace: 5 * time.Second,
			MaxStdout: 64 << 20, MaxStderr: 64 << 10, Cancel: req.Cancel,
		})
		finished := a.b.ClockNow()
		if finished.Before(started) {
			finished = started
		}
		primary := ""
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
			if execRes.LeftoverDir != "" {
				stopSchedule = true
			}
		case execRes.MissingTool:
			primary = "missing_tool"
		case execRes.StartError != "":
			if strings.Contains(execRes.StartError, "escape") || strings.Contains(execRes.StartError, "symlink") || strings.Contains(execRes.StartError, "unsafe") {
				primary = "untrusted_command"
			} else {
				primary = "execution_error"
			}
		case !execRes.HasExit:
			primary = "execution_error"
		}
		var rep *core.Report
		var reportRaw []byte
		var attachments map[string][]byte
		var attTemplates []core.ReceiptArtifact
		var fin finalized
		parseOK := false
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
				}
			}
		}
		// Clean scratch copy before deciding result; keep isolated on cleanup failure.
		if !execRes.CleanupUnconfirmed && execRes.LeftoverDir == "" {
			if cerr := a.b.CleanupDir(scratch); cerr != nil && primary == "" {
				primary = "cleanup_unconfirmed"
				stopSchedule = true
			}
		} else {
			stopSchedule = true
		}
		if primary != "" {
			if reason := overrideWithReject(primary, rejectReasons); reason != "" {
				primary = reason
			}
			item.State = "incomplete"
			item.Reason = ptrStr(primary)
			item.Next = nextForReason(primary)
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
		cc := execRes.ExitCode
		item.ChildExit = &cc
		if ce.rc.Req.TestsRequired && rep.Tests != nil {
			e := rep.Tests.Executed
			item.Tests = &e
		}
		applyFinalized(item, fin)
		track[i].violationReasons = fin.ViolationReasons
		track[i].hadEvidence = true
		if reg, ok := allowedPublish(ce); ok {
			startedStr := core.FormatRFC3339UTC(started)
			finishedStr := core.FormatRFC3339UTC(finished)
			rcpt := &core.Receipt{
				Schema: 1, Project: project, Run: runID, Check: ce.chk.ID, Module: ce.chk.Module,
				Analysis: ce.chk.Analysis, Rule: ce.chk.Rule, Version: ce.chk.Version,
				Input: ce.inputDigest, Tool: ce.rc.Tool, Producer: reg.Producer,
				Generation: reg.Generation, Profile: reg.Profile,
				Started: startedStr, Finished: finishedStr, ChildExit: execRes.ExitCode,
				Complete: true, Report: "report.json", Artifacts: attTemplates,
			}
			pending = append(pending, pendingReceipt{
				itemID: ce.chk.ID, receipt: rcpt, inputData: append([]byte(nil), ce.inputBytes...),
				reportRaw: reportRaw, artifacts: attachments, producer: reg.Producer,
				gen: reg.Generation, profile: reg.Profile,
			})
		}
	}

	for i, ce := range entries {
		item := &items[i]
		track[i].chk = ce.chk
		track[i].metricsReq = ce.rc.Req
		item.Required = ce.rc.Req.Required
		if ce.rc.Tool != "" && ce.rc.HasTrusted {
			t := ce.rc.Tool
			item.Tool = &t
		}
		if ce.inputDigest != "" {
			d := ce.inputDigest
			item.Input = &d
		}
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
				item.Next = nextForReason("untrusted_command")
				item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
				continue
			}
			item.State = "not_applicable"
			item.Source = "none"
			item.Reason = ptrStr(ce.notApplic)
			item.Metrics = placeholderMetrics(ce.rc.Req, "not_applicable")
			continue
		}
		if ce.objUnsafe != "" {
			item.State = "incomplete"
			item.Reason = ptrStr(ce.objUnsafe)
			item.Next = "修复或移除不安全的输入路径（链接、子模块或非法路径）后重试"
			item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
			continue
		}
		if stopSchedule {
			item.State = "incomplete"
			item.Reason = ptrStr("canceled")
			item.Next = "取消后不再调度新检查；重新发起检查"
			item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
			continue
		}
		if len(ce.expected) == 0 {
			if ce.rc.Req.Required {
				item.State = "incomplete"
				item.Reason = ptrStr("no_applicable_objects")
				item.Next = "确认 scope 路径与文件存在，或提供可复核的不适用依据"
			} else {
				item.State = "not_applicable"
				item.Reason = ptrStr("no_applicable_objects")
			}
			item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
			continue
		}
		item.Expected = append([]string{}, ce.expected...)
		if ce.inputErr != nil {
			item.State = "incomplete"
			item.Reason = ptrStr(ce.inputErr.Code)
			item.Next = "修正输入或信任配置后重试"
			item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
			continue
		}
		// Reuse verification.
		var validEvidence []*core.ReceiptEvidence
		var rejectReasons []string
		if ce.inputDigest != "" && ce.rc.HasTrusted {
			for _, cand := range candidates {
				if pc, ok := a.b.PeekReceiptCheck(cand.dir); ok && pc != ce.chk.ID {
					continue
				}
				ev, xe := a.b.VerifyReceiptStructure(project, cand.producer, cand.reg, cand.dir, now)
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
				if ce.rc.Req.Report != "json-v1" {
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
				continue
			}
			ev := first
			rep := ev.Report
			rcpt := ev.Receipt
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
			continue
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
			item.Next = nextForReason(primary)
			item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
			continue
		}
		if ce.rc.AuthCode != "" {
			primary := ce.rc.AuthCode
			if reason := overrideWithReject(primary, rejectReasons); reason != "" {
				primary = reason
			}
			item.State = "incomplete"
			item.Reason = ptrStr(primary)
			item.Next = nextForReason(primary)
			item.Metrics = placeholderMetrics(ce.rc.Req, "not_run")
			continue
		}
		executeEntry(i, ce, rejectReasons)
	}
	_ = allowedPublish
	// Final decision boundary: after initial executions and bounded automatic
	// retries complete, re-read the latest trusted policy and producer
	// registrations together. Results only survive if both still authorize the
	// evidence; invalidated items are cleared and blocking reasons retained.
	invalidatedItems := map[string]bool{}
	var finalPolicyReasons []string
	freshRegistrationFor := func(producer string) (*core.Registration, string) {
		reg, _, _, err := a.b.ReadTrustedRegistration(project, producer)
		if err != nil {
			code := errCode(err)
			if code == "" || code == "error" || code == "not_found" {
				code = "untrusted_receipt"
			}
			return nil, code
		}
		if reg == nil || reg.Project != project || reg.Producer != producer {
			return nil, "untrusted_receipt"
		}
		return reg, ""
	}
	pendingFor := func(itemID string) *pendingReceipt {
		for i := range pending {
			if pending[i].itemID == itemID {
				return &pending[i]
			}
		}
		return nil
	}
	verifyReusedFresh := func(ev *core.ReceiptEvidence) (bool, string) {
		reg, code := freshRegistrationFor(ev.Producer)
		if reg == nil {
			return false, code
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
		reg, code := freshRegistrationFor(frozenTP.Producer)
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
		if pr.producer != frozenTP.Producer || reg.Generation != pr.gen || reg.Profile != pr.profile {
			return false, "stale_report"
		}
		return true, ""
	}
	for pass := 0; pass < 2; pass++ {
		allowRetry := pass == 0
		anyRetry := false
		freshTrust, freshTrustRaw, freshTrustPresent, freshTrustErr := a.b.ReadTrust()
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
		for i, ce := range entries {
			item := &items[i]
			if !ce.affected && item.State == "not_applicable" {
				continue
			}
			if trustChanged {
				badReason := ""
				if freshTrustErr != nil || !freshTrustPresent || freshTP == nil {
					badReason = "untrusted_command"
				} else {
					rc2 := resolveCheckPolicy(root, cfg, freshTP, ce.chk, snap)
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
					invalidatedItems[ce.chk.ID] = true
					finalPolicyReasons = append(finalPolicyReasons, badReason)
					continue
				}
			}
			if item.Source == "reused" && track[i].reused != nil {
				ev := track[i].reused
				ok, reason := verifyReusedFresh(ev)
				if !ok {
					if allowRetry && !track[i].retried && !ce.rc.MissingEntry && ce.rc.AuthCode == "" && ce.rc.HasTrusted && ce.inputDigest != "" {
						track[i].retried = true
						resetItemForRetry(item, ce)
						track[i].reused = nil
						track[i].violationReasons = nil
						track[i].hadEvidence = false
						executeEntry(i, ce, nil)
						anyRetry = true
					} else {
						clearItemInvalid(item, ce, reason)
						track[i].reused = nil
						track[i].violationReasons = nil
						track[i].hadEvidence = false
						invalidatedItems[ce.chk.ID] = true
						if item.Required {
							finalPolicyReasons = append(finalPolicyReasons, reason)
						}
					}
				}
				continue
			}
			if item.Source == "executed" {
				ok, reason := verifyExecutedFresh(ce, ce.chk.ID)
				if !ok {
					clearItemInvalid(item, ce, reason)
					track[i].violationReasons = nil
					track[i].hadEvidence = false
					invalidatedItems[ce.chk.ID] = true
					if item.Required {
						finalPolicyReasons = append(finalPolicyReasons, reason)
					}
				}
			}
		}
		if !anyRetry {
			break
		}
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
	localAuthorized := func() (bool, string) {
		return a.remoteAuthorizationCheck(project, root, cfg, snap, entries, frozenTP)
	}
	// Consistency / drift check before publishing conclusions.
	runInputDriftCheck := func() ([]string, bool) {
		reasons := []string{}
		if dr := a.b.DetectInputDrift(root, capture); dr.Err != nil {
			for i, ce := range entries {
				if ce.affected && items[i].State != "not_applicable" {
					markInputChanged(&items[i], nil, "input_changed")
				}
			}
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
					if items[i].State != "incomplete" || true {
						markInputChanged(&items[i], nil, "input_changed")
						reasons = append(reasons, "input_changed")
					}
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
	driftReasons, driftAny := runInputDriftCheck()
	authPrePublish := true
	var remoteScan *remoteScanOutcome
	if req.RemoteScan {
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
		case driftAny:
			rr = makeRemoteOutcome(remoteKindIncomplete, []string{"input_changed"}, nil, nil)
		default:
			if ok, reason := localAuthorized(); !ok {
				if reason == "" {
					reason = "untrusted_command"
				}
				rr = makeRemoteOutcome(remoteKindBlocked, []string{reason}, nil, nil)
			} else {
				rr = a.runRemoteScan(project, remoteTask, snap, runID, req, localAuthorized)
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
			if remoteScan.kind == remoteKindOK || remoteScan.kind == remoteKindGateError {
				over := makeRemoteOutcome(remoteKindIncomplete, []string{"input_changed"}, nil, remoteScan.public.ScannerVersion)
				remoteScan = &over
			}
			pending = nil
		}
		postAuthOK := true
		if ok, reason := localAuthorized(); !ok {
			postAuthOK = false
			if reason == "" {
				reason = "untrusted_command"
			}
			for i, ce := range entries {
				if !ce.affected && items[i].State == "not_applicable" {
					continue
				}
				clearItemInvalid(&items[i], ce, reason)
				track[i].reused = nil
				track[i].violationReasons = nil
				track[i].hadEvidence = false
				invalidatedItems[ce.chk.ID] = true
			}
			finalPolicyReasons = append(finalPolicyReasons, reason)
			pending = nil
			if remoteScan.kind == remoteKindOK || remoteScan.kind == remoteKindGateError {
				over := makeRemoteOutcome(remoteKindIncomplete, []string{reason}, nil, remoteScan.public.ScannerVersion)
				remoteScan = &over
			} else {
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
				pending = nil
				if remoteScan.kind == remoteKindOK || remoteScan.kind == remoteKindGateError {
					over := makeRemoteOutcome(remoteKindIncomplete, []string{reason}, nil, remoteScan.public.ScannerVersion)
					remoteScan = &over
				}
			}
		}
	} else {
		authPrePublish, _ = localAuthorized()
	}
	// Recheck fixed-at-start binding/trust state before sealing conclusions.
	remoteResolved := a.resolveRemoteFromTask(project, remoteTask)
	if remoteScan != nil && (remoteScan.kind == remoteKindOK || remoteScan.kind == remoteKindGateError) && !remoteStateAllowsScan(remoteResolved) {
		converted := makeRemoteOutcome(remoteKindBlocked, remoteBlockReasons(remoteResolved), nil, remoteScan.public.ScannerVersion)
		remoteScan = &converted
	}
	// Stage pending receipts for surviving items in the hidden staging area,
	// rechecking the latest trust policy and producer registration immediately
	// before staging. Nothing is published to the discoverable sealed root yet.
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
	for _, pr := range pending {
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
		publishTrust, publishTrustRaw, publishPresent, publishErr := a.b.ReadTrust()
		publishDigest := "absent"
		if publishPresent {
			publishDigest = core.DigestBytes(publishTrustRaw)
		}
		if publishErr != nil || !publishPresent || publishDigest != trustDigest {
			badReason := "untrusted_command"
			if publishErr == nil && publishPresent && publishTrust != nil {
				if tp, ok := publishTrust.Projects[project]; ok {
					tpCopy := tp
					rc2 := resolveCheckPolicy(root, cfg, &tpCopy, ce.chk, snap)
					equiv := policyEquivalent(ce.rc, rc2)
					if rc2.Req.Required {
						item.Required = true
					}
					if rc2.AuthCode == "" && rc2.HasTrusted && equiv {
						// Equivalent trusted policy (raw rewrite only): continue to registration check.
						publishErr = nil
						badReason = ""
					} else if rc2.AuthCode != "" {
						badReason = rc2.AuthCode
					}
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
		reg, regReason := freshRegistrationFor(pr.producer)
		if reg == nil || !reg.Enabled || reg.Generation != pr.gen || reg.Profile != pr.profile || reg.Project != project || reg.Producer != frozenTP.Producer {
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
	// Final post-seal verification before decision: recheck this run's input
	// snapshot/references, local authorization, Sonar binding/trust and
	// credential reference. Any change invalidates just-published receipts and
	// any old remote gate so stale results can never become a current pass.
	finalInvalidation := false
	postSealDriftReasons, postSealDriftAny := runInputDriftCheck()
	if len(postSealDriftReasons) > 0 {
		driftReasons = append(driftReasons, postSealDriftReasons...)
	}
	if postSealDriftAny {
		finalInvalidation = true
		if remoteScan != nil && (remoteScan.kind == remoteKindOK || remoteScan.kind == remoteKindGateError) {
			over := makeRemoteOutcome(remoteKindIncomplete, []string{"input_changed"}, nil, remoteScan.public.ScannerVersion)
			remoteScan = &over
		}
	}
	finalAuthOK, finalAuthReason := localAuthorized()
	if authPrePublish && !finalAuthOK {
		if finalAuthReason == "" {
			finalAuthReason = "untrusted_command"
		}
		finalInvalidation = true
		for i, ce := range entries {
			if !ce.affected && items[i].State == "not_applicable" {
				continue
			}
			clearItemInvalid(&items[i], ce, finalAuthReason)
			track[i].reused = nil
			track[i].violationReasons = nil
			track[i].hadEvidence = false
			invalidatedItems[ce.chk.ID] = true
		}
		finalPolicyReasons = append(finalPolicyReasons, finalAuthReason)
	}
	if !finalAuthOK {
		finalInvalidation = true
		if remoteScan != nil && (remoteScan.kind == remoteKindOK || remoteScan.kind == remoteKindGateError) {
			reason := finalAuthReason
			if reason == "" {
				reason = "untrusted_command"
			}
			over := makeRemoteOutcome(remoteKindIncomplete, []string{reason}, nil, remoteScan.public.ScannerVersion)
			remoteScan = &over
		} else if remoteScan != nil {
			remoteScan.credentialResolved = false
			remoteScan.credentialDigest = ""
			remoteScan.credentialProject = ""
			remoteScan.credentialService = ""
			remoteScan.credentialKey = ""
		}
	}
	if finalAuthOK && req.RemoteScan {
		remoteResolved = a.resolveRemoteFromTask(project, remoteTask)
		if remoteScan != nil && (remoteScan.kind == remoteKindOK || remoteScan.kind == remoteKindGateError) && !remoteStateAllowsScan(remoteResolved) {
			finalInvalidation = true
			converted := makeRemoteOutcome(remoteKindBlocked, remoteBlockReasons(remoteResolved), nil, remoteScan.public.ScannerVersion)
			remoteScan = &converted
		}
		if remoteScan != nil && (remoteScan.kind == remoteKindOK || remoteScan.kind == remoteKindGateError) {
			if reason := a.remoteCredentialChangedReason(project, remoteScan); reason != "" {
				finalInvalidation = true
				over := makeRemoteOutcome(remoteKindIncomplete, []string{reason}, nil, remoteScan.public.ScannerVersion)
				remoteScan = &over
			}
		}
	}
	if finalInvalidation {
		// Never publish staged receipts when any final post-seal check found a
		// change. Cleanup failures leave content only in the hidden staging
		// tree, outside state/sealed, so discovery/reuse cannot see it.
		for _, st := range stagedReceipts {
			_ = a.b.DiscardStagedReceipt(st.token)
		}
		stagedReceipts = nil
	} else {
		for _, st := range stagedReceipts {
			if _, err := a.b.CommitStagedReceipt(st.token); err != nil {
				_ = a.b.DiscardStagedReceipt(st.token)
				markReceiptFailure(st.itemID, errCode(err))
			}
		}
		stagedReceipts = nil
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
	if remoteRequiredUnmet && !remoteSatisfied && remoteResolved.State != "selected" {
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
	if primary == "missing_entry" || primary == "missing_tool" {
		for _, pref := range []string{"stale_report", "duplicate_key", "missing_attachment", "zero_tests", "scope_incomplete", "incomplete_report"} {
			if has(pref) {
				return pref
			}
		}
	}
	return primary
}

func nextForReason(code string) string {
	switch code {
	case "missing_entry":
		return "在项目配置中声明授权入口与 json-v1 报告，并完成受信策略绑定"
	case "missing_tool":
		return "安装或提供受信策略要求的项目工具与报告入口"
	case "untrusted_command":
		return "由本机管理者在工作区外批准项目根、入口、参数与规则定义摘要"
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
	default:
		return "根据缺口补齐后重新检查"
	}
}

var _ = errors.New
var _ = os.FileMode(0)
