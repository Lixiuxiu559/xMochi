package app

import (
	"bytes"
	"encoding/json"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

type ProposalRequest struct {
	History string
	CheckID string
}

type proposalIssue struct {
	Code    string
	Path    string
	Detail  string
	Details []string
	Related []proposalIssue
}

type proposalFailureHint struct {
	Module string
	Check  string
	Path   string
	Detail string
}

func baseProposalOut(runID string) core.BaselineProposalOutput {
	return core.BaselineProposalOutput{
		Schema: 1, Command: "baseline", Run: runID,
		Status: "incomplete", Exit: 2, Reasons: []string{},
		Changes: []core.ProposalChange{},
	}
}

func safeProblemText(s string, allowSlash bool, max int) *string {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > max || !utf8ValidString(s) {
		return nil
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return nil
		}
	}
	if allowSlash {
		if strings.Contains(s, "\\") || strings.HasPrefix(s, "/") || strings.ContainsRune(s, 0) {
			return nil
		}
		clean := path.Clean(s)
		if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
			return nil
		}
		for _, seg := range strings.Split(clean, "/") {
			if seg == ".." || seg == "" {
				return nil
			}
		}
		cp := clean
		return &cp
	}
	if strings.ContainsAny(s, "/\\") {
		return nil
	}
	cp := s
	return &cp
}

func utf8ValidString(s string) bool { return utf8.ValidString(s) }

func proposalNext(code, detail string) string {
	name := ""
	if np := safeProblemText(detail, false, 128); np != nil {
		name = *np
	}
	switch code {
	case "missing_input":
		return "在历史提交或当前受信配置中补齐缺失的声明文件后重新取证"
	case "metric_missing":
		if name != "" {
			return "取得指标 " + name + " 的真实原件后复查"
		}
		return "取得必需指标的真实原件后复查"
	case "metric_unit_mismatch", "metric_invalid_limit":
		if name != "" {
			return "按受信要求修正指标 " + name + " 的单位或门槛后重新取证"
		}
		return "按受信要求修正指标单位或门槛后重新取证"
	case "threshold_failed":
		if name != "" {
			return "历史指标 " + name + " 低于受信门槛；修复后重新取证，不得降低门槛或改写基线"
		}
		return "历史指标低于受信门槛；修复后重新取证，不得降低门槛或改写基线"
	case "invalid_history":
		return "提供可解析、唯一且已获批准的历史提交对象后重试"
	case "history_unapproved":
		return "由项目维护者在工作区外受保护的信任策略中登记该历史提交（historyCommits）后重试"
	case "untrusted_command":
		if detail == "executionFiles" {
			return "在工作区外受保护的信任策略中补齐并核对该检查的 executionFiles 清单与文件摘要，或恢复执行授权后重试"
		}
		return "由项目维护者在受保护信任策略中批准当前入口/命令或恢复授权后重试"
	case "baseline_changed", "baseline_unverified":
		return "核对工作区外受保护的正式基线来源与父值后重新生成候选，不自动改写基线"
	case "baseline_incomparable":
		return "为不可比规则版本独立审核新分区，保留旧记录后重新生成候选"
	case "scope_incomplete":
		return "历史报告未覆盖全部应检对象；补齐完整覆盖证据后重新取证"
	case "identity_uncertain":
		return "补充可信分支身份与上下文证据后重新历史取证"
	case "input_changed":
		return "输入或受保护状态在运行期间变化，重新发起候选生成"
	case "receipt_conflict":
		return "查明相互矛盾历史回执的来源或失效依据后重新生成候选"
	case "missing_attachment":
		return "补齐历史回执要求的必需附件原件后重新取证"
	case "no_applicable_objects":
		return "确认历史提交包含检查 scope 内应检对象后重试"
	default:
		return nextForReason(code)
	}
}

func safeDetailNames(details []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(details))
	for _, d := range details {
		if p := safeProblemText(d, false, 128); p != nil && !seen[*p] {
			seen[*p] = true
			out = append(out, *p)
		}
	}
	sort.Strings(out)
	return out
}

func proposalNextForIssue(code string, details []string, detail string) string {
	names := safeDetailNames(details)
	if len(names) == 0 {
		if p := safeProblemText(detail, false, 128); p != nil {
			names = []string{*p}
		}
	}
	if len(names) == 0 {
		return proposalNext(code, "")
	}
	joined := strings.Join(names, "、")
	switch code {
	case "metric_missing":
		return "取得指标 " + joined + " 的真实原件后复查"
	case "metric_unit_mismatch", "metric_invalid_limit":
		return "按受信要求修正指标 " + joined + " 的单位或门槛后重新取证"
	case "threshold_failed":
		return "历史指标 " + joined + " 低于受信门槛；修复后重新取证，不得降低门槛或改写基线"
	default:
		if len(names) == 1 {
			return proposalNext(code, names[0])
		}
		return proposalNext(code, "")
	}
}

func makeProposalProblem(code, module, check, path string, details []string, detail string) core.ProposalProblem {
	return core.ProposalProblem{
		Code:   code,
		Module: safeProblemText(module, false, 128),
		Check:  safeProblemText(check, false, 128),
		Path:   safeProblemText(path, true, 256),
		Next:   proposalNextForIssue(code, details, detail),
	}
}

func proposalFailMany(out *core.BaselineProposalOutput, project *string, reasonCode string, issues []proposalIssue, module, check string) core.BaselineProposalOutput {
	if out.Project == nil && project != nil {
		out.Project = project
	}
	if reasonCode == "" {
		reasonCode = "state_error"
	}
	out.Status = "incomplete"
	out.Exit = 2
	out.Reasons = []string{reasonCode}
	out.Proposal = nil
	out.Parent = nil
	out.ParentDigest = nil
	if out.Changes == nil {
		out.Changes = []core.ProposalChange{}
	}
	if len(issues) == 0 {
		issues = []proposalIssue{{Code: reasonCode}}
	}
	seenCode := map[string]bool{}
	problems := make([]core.ProposalProblem, 0, len(issues))
	for _, iss := range issues {
		code := iss.Code
		if code == "" {
			code = reasonCode
		}
		if seenCode[code] {
			continue
		}
		seenCode[code] = true
		problems = append(problems, makeProposalProblem(code, module, check, iss.Path, iss.Details, iss.Detail))
	}
	out.Problems = problems
	return *out
}

func proposalFail(out *core.BaselineProposalOutput, project *string, code string, hint proposalFailureHint) core.BaselineProposalOutput {
	if code == "" {
		code = "state_error"
	}
	return proposalFailMany(out, project, code, []proposalIssue{{Code: code, Path: hint.Path, Detail: hint.Detail}}, hint.Module, hint.Check)
}

func findCheckByID(cfg *core.Config, id string) (core.Check, bool) {
	for _, chk := range cfg.Checks {
		if chk.ID == id {
			return chk, true
		}
	}
	return core.Check{}, false
}

func producerAllowedForProposal(reg *core.Registration, project, producer, profile, checkID string) bool {
	if reg == nil || !reg.Enabled || reg.Project != project || reg.Producer != producer ||
		reg.Profile != profile || reg.Generation <= 0 || reg.MaxAgeSeconds <= 0 {
		return false
	}
	for _, c := range reg.Checks {
		if c == checkID {
			return true
		}
	}
	return false
}

func historyApproved(tp *core.TrustProject, oid string) bool {
	if tp == nil || oid == "" {
		return false
	}
	for _, h := range tp.HistoryCommits {
		if h == oid {
			return true
		}
	}
	return false
}

func firstMissingCovered(rep *core.Report, expected []string) string {
	covered := map[string]bool{}
	if rep != nil {
		for _, c := range rep.Covered {
			covered[c] = true
		}
	}
	for _, e := range expected {
		if !covered[e] {
			return e
		}
	}
	return ""
}

// validateProposalEvidence shares the ordinary check report/exit/metric
// completeness contract. Metric absence is reported as incomplete
// (metric_missing etc.) while a present metric below a declared threshold is a
// distinct threshold_failed result.
func validateProposalEvidence(rep *core.Report, expected []string, rc resolvedCheck, chk core.Check, childExit int) (finalized, *proposalIssue) {
	if rep == nil {
		return finalized{}, &proposalIssue{Code: "invalid_report"}
	}
	if xe := validateReport(rep, expected, rc.Req, chk, rc.Tool); xe != nil {
		issue := &proposalIssue{Code: xe.Code}
		if xe.Code == "scope_incomplete" {
			issue.Path = firstMissingCovered(rep, expected)
		}
		return finalized{}, issue
	}
	if xe := validateChildExit(childExit, rep, rc.Req); xe != nil {
		return finalized{}, &proposalIssue{Code: xe.Code}
	}
	fin := finalizeEvidence(rep, rc.Req, chk, rc.IdentityVersion, nil, "", false)
	diags := metricDiagnostics(rep, rc.Req)
	if fin.IncompleteReason != "" {
		code := fin.IncompleteReason
		if code == "" {
			code = fin.Reason
		}
		issue := &proposalIssue{Code: code}
		if grouped := groupMetricDiagnostics(diags, code); len(grouped) > 0 {
			issue.Related = grouped
			if grouped[0].Code == code && len(grouped[0].Details) > 0 {
				issue.Detail = grouped[0].Details[0]
			}
		}
		return fin, issue
	}
	for _, vr := range fin.ViolationReasons {
		if vr == "threshold_failed" {
			issue := &proposalIssue{Code: "threshold_failed"}
			if grouped := groupMetricDiagnostics(diags, "threshold_failed"); len(grouped) > 0 {
				issue.Related = grouped
				if grouped[0].Code == "threshold_failed" && len(grouped[0].Details) > 0 {
					issue.Detail = grouped[0].Details[0]
				}
			}
			return fin, issue
		}
	}
	return fin, nil
}

// metricDiagnostics derives actual metric failures from the trusted report and
// merged requirements rather than guessing by metric name order.
func metricDiagnostics(rep *core.Report, req core.Requirements) []proposalIssue {
	if rep == nil || len(req.Metrics) == 0 {
		return nil
	}
	actual := map[string]core.ReportMetric{}
	for _, m := range rep.Metrics {
		actual[m.Name] = m
	}
	reqs := append([]core.MetricReq(nil), req.Metrics...)
	sort.Slice(reqs, func(i, j int) bool { return reqs[i].Name < reqs[j].Name })
	missing := []string{}
	unitMismatch := []string{}
	invalidLimit := []string{}
	threshold := []string{}
	for _, r := range reqs {
		act, has := actual[r.Name]
		valuePresent := has && act.Value != nil
		requiresValue := r.Required || (r.Op != nil && r.Limit != nil)
		if requiresValue && !valuePresent {
			missing = append(missing, r.Name)
		}
		if has && act.Unit != r.Unit {
			unitMismatch = append(unitMismatch, r.Name)
		}
		if r.Op != nil && r.Limit != nil {
			if _, err := strconv.ParseFloat(*r.Limit, 64); err != nil {
				invalidLimit = append(invalidLimit, r.Name)
			} else if metricThresholdComparable(r, act, has) {
				if matched, violated := metricThresholdViolated(r, *act.Value); matched && violated {
					threshold = append(threshold, r.Name)
				}
			}
		}
	}
	var out []proposalIssue
	add := func(code string, names []string) {
		if len(names) > 0 {
			out = append(out, proposalIssue{Code: code, Details: safeDetailNames(names)})
		}
	}
	add("metric_missing", missing)
	add("metric_unit_mismatch", unitMismatch)
	add("metric_invalid_limit", invalidLimit)
	add("threshold_failed", threshold)
	return out
}

func groupMetricDiagnostics(diags []proposalIssue, primaryCode string) []proposalIssue {
	if len(diags) == 0 {
		return nil
	}
	order := []string{}
	find := func(code string) *proposalIssue {
		for i := range diags {
			if diags[i].Code == code {
				return &diags[i]
			}
		}
		return nil
	}
	if primaryCode != "" {
		if d := find(primaryCode); d != nil {
			order = append(order, primaryCode)
		}
	}
	remaining := []string{}
	seen := map[string]bool{}
	for _, d := range diags {
		if seen[d.Code] || d.Code == primaryCode {
			continue
		}
		seen[d.Code] = true
		remaining = append(remaining, d.Code)
	}
	sort.Strings(remaining)
	order = append(order, remaining...)
	out := make([]proposalIssue, 0, len(order))
	for _, code := range order {
		d := find(code)
		if d == nil {
			continue
		}
		out = append(out, *d)
	}
	return out
}

func receiptMatchesProposal(ev *core.ReceiptEvidence, project string, chk core.Check, rc resolvedCheck, expected []string, inputDigest string, inputBytes []byte) *proposalIssue {
	if ev == nil || ev.Receipt == nil || ev.Report == nil {
		return &proposalIssue{Code: "stale_report"}
	}
	r := ev.Receipt
	if r.Project != project || r.Check != chk.ID || r.Module != chk.Module || r.Analysis != chk.Analysis ||
		r.Rule != chk.Rule || r.Version != chk.Version || r.Tool != rc.Tool || r.Profile != rc.Profile ||
		r.Input != inputDigest || !bytes.Equal(ev.InputRaw, inputBytes) {
		return &proposalIssue{Code: "stale_report"}
	}
	if rc.Req.Report != "json-v1" {
		return &proposalIssue{Code: "unsupported_adapter"}
	}
	if _, issue := validateProposalEvidence(ev.Report, expected, rc, chk, r.ChildExit); issue != nil {
		return issue
	}
	for _, att := range rc.Req.Attachments {
		a2, ok := ev.Artifacts[att.Name]
		if !ok || a2.Kind != att.Kind {
			return &proposalIssue{Code: "missing_attachment", Path: att.Name}
		}
	}
	return nil
}

func invalidCodeFallback(err error, fallback string) string {
	code := errCode(err)
	if code == "" || code == "error" || code == "not_found" {
		return fallback
	}
	return code
}

func (a *App) RunProposal(req ProposalRequest) core.BaselineProposalOutput {
	runID := a.b.NewRunID()
	out := baseProposalOut(runID)
	root := a.b.Root()
	if xe := a.recoverPendingInitTransaction(); xe != nil {
		return proposalFail(&out, nil, xe.Code, proposalFailureHint{})
	}

	if req.History == "" || req.CheckID == "" {
		return proposalFail(&out, nil, "invalid_history", proposalFailureHint{})
	}
	cfg, cfgRaw, present, cerr := a.b.ReadConfig(root)
	if cerr != nil {
		return proposalFail(&out, nil, errCode(cerr), proposalFailureHint{})
	}
	if !present {
		return proposalFail(&out, nil, "config_missing", proposalFailureHint{})
	}
	project := cfg.Project
	out.Project = &project
	if len(cfg.Checks) == 0 {
		return proposalFail(&out, &project, "no_checks", proposalFailureHint{})
	}
	chk, ok := findCheckByID(cfg, req.CheckID)
	if !ok {
		return proposalFail(&out, &project, "unknown_check", proposalFailureHint{})
	}
	failCheck := func(code string, hint proposalFailureHint) core.BaselineProposalOutput {
		if hint.Module == "" {
			hint.Module = chk.Module
		}
		if hint.Check == "" {
			hint.Check = chk.ID
		}
		return proposalFail(&out, &project, code, hint)
	}
	failIssue := func(issue *proposalIssue) core.BaselineProposalOutput {
		if issue == nil {
			issue = &proposalIssue{Code: "state_error"}
		}
		issues := issue.Related
		if len(issues) == 0 {
			issues = []proposalIssue{{Code: issue.Code, Path: issue.Path, Detail: issue.Detail, Details: issue.Details}}
		}
		return proposalFailMany(&out, &project, issue.Code, issues, chk.Module, chk.ID)
	}

	trust, _, tpresent, terr := a.b.ReadTrust()
	if terr != nil {
		return failCheck(invalidCodeFallback(terr, "untrusted_command"), proposalFailureHint{})
	}
	if !tpresent || trust == nil {
		return failCheck("untrusted_command", proposalFailureHint{})
	}
	tp, ok := trust.Projects[project]
	if !ok {
		return failCheck("untrusted_command", proposalFailureHint{})
	}

	curSnap, xe := a.b.CaptureWorkspace(root)
	if xe != nil {
		return failCheck(xe.Code, proposalFailureHint{})
	}
	rcCur := resolveCheckPolicy(root, cfg, &tp, chk, curSnap)
	if rcCur.AuthCode != "" {
		hint := proposalFailureHint{}
		if rcCur.AuthCode == "missing_input" && chk.Source != nil {
			hint.Path = *chk.Source
		}
		return failCheck(rcCur.AuthCode, hint)
	}
	if !rcCur.HasTrusted {
		return failCheck("untrusted_command", proposalFailureHint{})
	}

	histOID, ok := a.b.ResolveHistory(root, req.History)
	if !ok {
		return failCheck("invalid_history", proposalFailureHint{})
	}
	if !historyApproved(&tp, histOID) {
		return failCheck("history_unapproved", proposalFailureHint{})
	}
	histSnap, hxe := a.b.CaptureHistory(root, histOID)
	if hxe != nil {
		return failCheck(hxe.Code, proposalFailureHint{})
	}
	rcHist := resolveCheckPolicy(root, cfg, &tp, chk, histSnap)
	if rcHist.AuthCode != "" {
		hint := proposalFailureHint{}
		if rcHist.AuthCode == "missing_input" && chk.Source != nil {
			hint.Path = *chk.Source
		}
		return failCheck(rcHist.AuthCode, hint)
	}
	if !rcHist.HasTrusted {
		return failCheck("untrusted_command", proposalFailureHint{})
	}
	if rcHist.RuleDigest != rcCur.RuleDigest {
		return failCheck("untrusted_command", proposalFailureHint{})
	}
	// Rule source and declared inputs must exist in the historical object.
	if chk.Source != nil && !isTemplateSource(*chk.Source) {
		if reason, unsafe := histSnap.Unsafe[*chk.Source]; unsafe {
			return failCheck(reason, proposalFailureHint{Path: *chk.Source})
		}
		if _, exists := histSnap.Files[*chk.Source]; !exists {
			return failCheck("missing_input", proposalFailureHint{Path: *chk.Source})
		}
	}
	inputs := append([]string(nil), chk.Inputs...)
	sort.Strings(inputs)
	for _, in := range inputs {
		if reason, unsafe := histSnap.Unsafe[in]; unsafe {
			return failCheck(reason, proposalFailureHint{Path: in})
		}
		if _, exists := histSnap.Files[in]; !exists {
			return failCheck("missing_input", proposalFailureHint{Path: in})
		}
	}
	if _, issue := a.resolveExecutionBinding(root, &tp, chk, rcHist, curSnap, histSnap); issue != nil {
		return failIssue(issue)
	}

	expected, objUnsafe := expectedObjects(chk, histSnap)
	if objUnsafe != "" {
		return failCheck(objUnsafe, proposalFailureHint{})
	}
	if len(expected) == 0 {
		return failCheck("no_applicable_objects", proposalFailureHint{})
	}
	tests := testObjects(expected)
	fullStr := "full"
	fullScope := core.PlanScope{Requested: "full", Actual: &fullStr}
	_, inputBytes, inputDigest, ierr := buildLogicalInput(root, cfg, histSnap, chk, rcHist, expected, tests, nil, fullScope, nil, "", "")
	if ierr != nil {
		hint := proposalFailureHint{}
		if ierr.Code == "missing_input" {
			missing := missingFromInputError(ierr.Message, inputs, chk.Source, histSnap)
			hint.Path = missing
		}
		return failCheck(ierr.Code, hint)
	}

	if tp.Producer == "" {
		return failCheck("untrusted_command", proposalFailureHint{})
	}
	reg, _, rpresent, rerr := a.b.ReadTrustedRegistration(project, tp.Producer)
	if rerr != nil {
		return failCheck(invalidCodeFallback(rerr, "untrusted_command"), proposalFailureHint{})
	}
	if !rpresent || !producerAllowedForProposal(reg, project, tp.Producer, rcHist.Profile, chk.ID) {
		return failCheck("untrusted_command", proposalFailureHint{})
	}

	// Formal baseline is strictly read-only; it only provides parent links.
	var parent *int
	var parentDigest *string
	var oldPartDigest *string
	var baselineRawDigest string
	if tp.BaselinePath != "" {
		b, braw, berr := a.b.LoadBaseline(tp.BaselinePath)
		if berr != nil || b.Project != project {
			return failCheck("baseline_unverified", proposalFailureHint{})
		}
		rev := b.Revision
		parent = &rev
		baselineRawDigest = core.DigestBytes(braw)
		pd := baselineRawDigest
		parentDigest = &pd
		for _, part := range b.Checks {
			if part.ID != chk.ID || part.Module != chk.Module || part.Rule != chk.Rule || part.Version != chk.Version {
				continue
			}
			if part.IdentityVersion != rcHist.IdentityVersion ||
				(part.Analysis != "" && part.Analysis != chk.Analysis) {
				return failCheck("baseline_incomparable", proposalFailureHint{})
			}
			d := core.BaselinePartitionDigest(part)
			oldPartDigest = &d
			break
		}
	}

	verifyAuthorization := func() (*core.Registration, *proposalIssue) {
		ft, _, fpresent, ferr := a.b.ReadTrust()
		if ferr != nil || !fpresent || ft == nil {
			return nil, &proposalIssue{Code: "untrusted_command"}
		}
		ftp, ok := ft.Projects[project]
		if !ok {
			return nil, &proposalIssue{Code: "untrusted_command"}
		}
		if ftp.Producer != tp.Producer {
			return nil, &proposalIssue{Code: "untrusted_command"}
		}
		if ftp.BaselinePath != tp.BaselinePath {
			return nil, &proposalIssue{Code: "baseline_changed"}
		}
		if !historyApproved(&ftp, histOID) {
			return nil, &proposalIssue{Code: "history_unapproved"}
		}
		rcNow := resolveCheckPolicy(root, cfg, &ftp, chk, histSnap)
		if rcNow.AuthCode != "" {
			return nil, &proposalIssue{Code: rcNow.AuthCode}
		}
		if !rcNow.HasTrusted || !policyEquivalent(rcHist, rcNow) {
			detail := ""
			if rcNow.DepDigest != rcHist.DepDigest {
				detail = "executionFiles"
			}
			return nil, &proposalIssue{Code: "untrusted_command", Detail: detail}
		}
		if _, eissue := a.resolveExecutionBinding(root, &ftp, chk, rcNow, curSnap, histSnap); eissue != nil {
			return nil, eissue
		}
		freg, _, fp, ferr := a.b.ReadTrustedRegistration(project, tp.Producer)
		if ferr != nil || !fp || freg == nil {
			return nil, &proposalIssue{Code: "untrusted_command"}
		}
		if !producerAllowedForProposal(freg, project, tp.Producer, rcHist.Profile, chk.ID) {
			return nil, &proposalIssue{Code: "untrusted_command"}
		}
		if freg.Generation != reg.Generation {
			return nil, &proposalIssue{Code: "stale_report"}
		}
		return freg, nil
	}

	// Entry recheck before reuse or execution (including history approval).
	if _, issue := verifyAuthorization(); issue != nil {
		return failIssue(issue)
	}

	// Reuse an equivalent sealed historical receipt when available.
	now := a.b.ClockNow()
	var validEvidence []*core.ReceiptEvidence
	if dirs, serr := a.b.ScanSealedCandidates(project, tp.Producer); serr == nil {
		for _, dir := range dirs {
			if pc, ok := a.b.PeekReceiptCheck(dir); ok && pc != chk.ID {
				continue
			}
			ev, rxe := a.b.VerifyReceiptStructure(project, tp.Producer, reg, dir, now)
			if rxe != nil {
				continue
			}
			if issue := receiptMatchesProposal(ev, project, chk, rcHist, expected, inputDigest, inputBytes); issue != nil {
				continue
			}
			validEvidence = append(validEvidence, ev)
		}
	}
	sort.Slice(validEvidence, func(i, j int) bool { return validEvidence[i].Dir < validEvidence[j].Dir })
	var evidence *core.ReceiptEvidence
	if len(validEvidence) > 0 {
		first := validEvidence[0]
		for _, ev := range validEvidence[1:] {
			if ev.Receipt.ReportDigest != first.Receipt.ReportDigest || ev.Receipt.ChildExit != first.Receipt.ChildExit {
				return failCheck("receipt_conflict", proposalFailureHint{})
			}
		}
		evidence = first
	}

	if evidence == nil {
		if _, issue := verifyAuthorization(); issue != nil {
			return failIssue(issue)
		}
		binding, bissue := a.resolveExecutionBinding(root, &tp, chk, rcHist, curSnap, histSnap)
		if bissue != nil {
			return failIssue(bissue)
		}
		scratch, serr := a.b.CreateScratchDir("proposal-" + safePrefix(runID) + "-" + safePrefix(chk.ID))
		if serr != nil {
			return failCheck("state_error", proposalFailureHint{})
		}
		workdir := filepath.Join(scratch, "work")
		if mi := a.materializeProposalExecution(histSnap, expected, chk, binding, workdir); mi != nil {
			_ = a.b.CleanupDir(scratch)
			return failIssue(mi)
		}
		if _, issue := verifyAuthorization(); issue != nil {
			_ = a.b.CleanupDir(scratch)
			return failIssue(issue)
		}
		started := a.b.ClockNow()
		execRes := a.b.RunProcessExec(core.ExecSpec{
			Dir: workdir, ScratchRoot: filepath.Join(scratch, "execroot"), Argv: rcHist.Argv,
			Timeout: time.Duration(rcHist.Req.TimeoutSeconds) * time.Second, Grace: 5 * time.Second,
			MaxStdout: 64 << 20, MaxStderr: 64 << 10,
		})
		finished := a.b.ClockNow()
		if finished.Before(started) {
			finished = started
		}
		primary := ""
		var primaryIssue *proposalIssue
		switch {
		case execRes.Canceled:
			primary = "canceled"
		case execRes.TimedOut:
			primary = "timeout"
		case execRes.OutputLimit:
			primary = "output_limit"
		case execRes.CleanupUnconfirmed:
			primary = "cleanup_unconfirmed"
		case execRes.ProcessLeak:
			primary = "process_leak"
		case execRes.MissingTool:
			primary = "missing_tool"
		case execRes.StartError != "":
			if bytes.Contains([]byte(execRes.StartError), []byte("escape")) ||
				bytes.Contains([]byte(execRes.StartError), []byte("symlink")) ||
				bytes.Contains([]byte(execRes.StartError), []byte("unsafe")) {
				primary = "untrusted_command"
			} else {
				primary = "execution_error"
			}
		case !execRes.HasExit:
			primary = "execution_error"
		}
		var rep *core.Report
		var reportRaw []byte
		attachments := map[string][]byte{}
		var attTemplates []core.ReceiptArtifact
		if primary == "" {
			var perr *core.Error
			rep, perr = a.b.ParseReportRaw(execRes.Stdout)
			if perr != nil {
				primary = perr.Code
			} else if _, issue := validateProposalEvidence(rep, expected, rcHist, chk, execRes.ExitCode); issue != nil {
				primary = issue.Code
				primaryIssue = issue
			} else {
				attOK := true
				seenNames := map[string]bool{}
				for _, att := range rcHist.Req.Attachments {
					if seenNames[att.Name] {
						if att.Kind != "" {
							primary = "invalid_requirements"
							attOK = false
							break
						}
					}
					seenNames[att.Name] = true
					data, ok := a.b.ReadWorkFile(workdir, att.Name)
					if !ok {
						primary = "missing_attachment"
						primaryIssue = &proposalIssue{Code: primary, Path: att.Name}
						attOK = false
						break
					}
					attachments[att.Name] = data
					attTemplates = append(attTemplates, core.ReceiptArtifact{Name: att.Name, Kind: att.Kind})
				}
				if attOK {
					reportRaw = append([]byte(nil), execRes.Stdout...)
				}
			}
		}
		if !execRes.CleanupUnconfirmed && execRes.LeftoverDir == "" {
			if cerr := a.b.CleanupDir(scratch); cerr != nil && primary == "" {
				primary = "cleanup_unconfirmed"
			}
		} else if primary == "" {
			primary = "cleanup_unconfirmed"
		}
		if primary != "" {
			if primaryIssue != nil {
				return failIssue(primaryIssue)
			}
			return failCheck(primary, proposalFailureHint{})
		}
		freg, issue := verifyAuthorization()
		if issue != nil {
			return failIssue(issue)
		}
		rcpt := &core.Receipt{
			Schema: 1, Project: project, Run: a.b.NewRunID(), Check: chk.ID, Module: chk.Module,
			Analysis: chk.Analysis, Rule: chk.Rule, Version: chk.Version, Input: inputDigest,
			Tool: rcHist.Tool, Producer: freg.Producer, Generation: freg.Generation, Profile: freg.Profile,
			Started: core.FormatRFC3339UTC(started), Finished: core.FormatRFC3339UTC(finished),
			ChildExit: execRes.ExitCode, Complete: true, Report: "report.json", Artifacts: attTemplates,
		}
		dir, perr := a.b.PublishReceipt(project, tp.Producer, freg, rcpt, inputBytes, reportRaw, attachments)
		if perr != nil {
			return failCheck(invalidCodeFallback(perr, "state_error"), proposalFailureHint{})
		}
		ev, vxe := a.b.VerifyReceiptStructure(project, tp.Producer, freg, dir, a.b.ClockNow())
		if vxe != nil {
			return failCheck(vxe.Code, proposalFailureHint{})
		}
		evidence = ev
	}

	// Final authorization, evidence, workspace, protected source and parent
	// consistency checks. This includes the reuse path and a no-parent initial
	// source, and is repeated immediately before writing the candidate.
	finalConsistency := func() *proposalIssue {
		freg, issue := verifyAuthorization()
		if issue != nil {
			return issue
		}
		evFinal, vxe := a.b.VerifyReceiptStructure(project, tp.Producer, freg, evidence.Dir, a.b.ClockNow())
		if vxe != nil {
			return &proposalIssue{Code: vxe.Code}
		}
		if issue := receiptMatchesProposal(evFinal, project, chk, rcHist, expected, inputDigest, inputBytes); issue != nil {
			return issue
		}
		evidence = evFinal
		curCfg, curCfgRaw, curPresent, curCerr := a.b.ReadConfig(root)
		_ = curCfg
		if curCerr != nil || !curPresent || !bytes.Equal(curCfgRaw, cfgRaw) {
			return &proposalIssue{Code: "input_changed"}
		}
		curSnap2, cxe := a.b.CaptureWorkspace(root)
		if cxe != nil {
			return &proposalIssue{Code: cxe.Code}
		}
		if !core.SnapshotsEquivalent(curSnap, curSnap2) {
			return &proposalIssue{Code: "input_changed"}
		}
		if tp.BaselinePath == "" {
			if parent != nil || parentDigest != nil {
				return &proposalIssue{Code: "baseline_changed"}
			}
			return nil
		}
		if parent == nil || parentDigest == nil {
			return &proposalIssue{Code: "baseline_changed"}
		}
		b2, braw2, berr2 := a.b.LoadBaseline(tp.BaselinePath)
		if berr2 != nil || b2.Project != project || core.DigestBytes(braw2) != baselineRawDigest {
			return &proposalIssue{Code: "baseline_changed"}
		}
		return nil
	}
	if issue := finalConsistency(); issue != nil {
		return failIssue(issue)
	}

	entries, exe := core.BuildProposalEntries(evidence.Report.Findings, rcHist.IdentityVersion)
	if exe != nil {
		return failCheck(exe.Code, proposalFailureHint{})
	}
	entriesDigest := core.ProposalEntriesDigest(entries)
	newPartDigest := core.ProposalPartitionDigest(chk.ID, chk.Module, chk.Analysis, chk.Rule, chk.Version,
		rcHist.IdentityVersion, chk.Scope, entries)
	changes := core.DiffSnapshots(histSnap, curSnap)
	changesDigest := core.ProposalChangesDigest(changes)
	receiptRef := evidence.Receipt.Run + "/" + evidence.Receipt.Check

	prop := core.BaselineProposal{
		Project: cfg.Project, Check: chk.ID, Module: chk.Module, Analysis: chk.Analysis,
		Rule: chk.Rule, Version: chk.Version, IdentityVersion: rcHist.IdentityVersion,
		Scope: append([]string(nil), chk.Scope...), RuleDigest: rcHist.RuleDigest,
		Profile: rcHist.Profile, Tool: rcHist.Tool, Adapter: rcHist.Adapter,
		History: histOID, HistoryArg: req.History,
		Parent: parent, ParentDigest: parentDigest, OldPartitionDigest: oldPartDigest,
		NewPartitionDigest: newPartDigest, EntriesDigest: entriesDigest, ChangesDigest: changesDigest,
		Receipt: receiptRef, ReceiptDigest: core.DigestBytes(evidence.ReceiptRaw),
		Input: evidence.Receipt.Input, ReportDigest: evidence.Receipt.ReportDigest,
		EntryCount: len(entries), Entries: entries, Reason: "historical_baseline",
	}
	prop.ID = core.ComputeProposalDigest(&prop)

	doc := struct {
		Schema       int                    `json:"schema"`
		Proposal     *core.BaselineProposal `json:"proposal"`
		Parent       *int                   `json:"parent"`
		ParentDigest *string                `json:"parentDigest"`
		Changes      []core.ProposalChange  `json:"changes"`
	}{Schema: 1, Proposal: &prop, Parent: parent, ParentDigest: parentDigest, Changes: changes}
	docBytes, merr := json.MarshalIndent(doc, "", "  ")
	if merr != nil {
		return failCheck("state_error", proposalFailureHint{})
	}
	docBytes = append(docBytes, '\n')
	if issue := finalConsistency(); issue != nil {
		return failIssue(issue)
	}
	if _, serr := a.b.SaveProposal(project, prop.ID, prop.ReceiptDigest, docBytes); serr != nil {
		return failCheck(invalidCodeFallback(serr, "state_error"), proposalFailureHint{})
	}

	out.Project = &project
	out.Proposal = &prop
	out.Parent = parent
	out.ParentDigest = parentDigest
	out.Changes = changes
	out.Problems = nil
	out.Status = "complete"
	out.Exit = 0
	out.Reasons = []string{}
	return out
}

func missingFromInputError(message string, inputs []string, source *string, histSnap *core.Snapshot) string {
	const prefix = "declared input is missing: "
	if idx := strings.Index(message, prefix); idx >= 0 {
		p := strings.TrimSpace(message[idx+len(prefix):])
		if _, ok := histSnap.Files[p]; !ok {
			return p
		}
	}
	for _, in := range inputs {
		if _, ok := histSnap.Files[in]; !ok {
			return in
		}
	}
	if source != nil && !isTemplateSource(*source) {
		if _, ok := histSnap.Files[*source]; !ok {
			return *source
		}
	}
	return ""
}

func isTemplateSource(s string) bool { return strings.HasPrefix(s, "xmochi-template:") }
