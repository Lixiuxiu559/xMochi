package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

type InitRequest struct {
	ApplyDigest string // empty means preview
	PreviewSet  bool
	ProjectSet  bool
	ProjectID   string
	Cancel      <-chan struct{}
	Recover     bool
}

type initPlan struct {
	Adapter         string            `json:"adapter"`
	Project         string            `json:"project"`
	ExistingDigest  string            `json:"existingDigest"`
	DesiredDigest   string            `json:"desiredDigest"`
	Changes         []core.InitChange `json:"changes"`
	Gaps            []core.InitChange `json:"gaps"`
	Desired         *core.Config      `json:"desired"`
	digest          string            `json:"-"`
	desiredBytes    []byte            `json:"-"`
	goFormatSkipped []string          `json:"-"`
	manifestCounts  map[string]int    `json:"-"`
	// toolHints is read-only discovery metadata only; it is excluded from the
	// init plan JSON and planDigest and never changes plan/apply semantics.
	toolHints []core.ToolHint `json:"-"`
}

func deepCopyConfig(c *core.Config) (*core.Config, error) {
	if c == nil {
		return nil, nil
	}
	b, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	var out core.Config
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (a *App) buildInitPlan(root string, existing *core.Config, existingRaw []byte, existingPresent bool, projectID string) (*initPlan, *core.Error) {
	return a.buildInitPlanMode(root, existing, existingRaw, existingPresent, projectID, false, nil)
}

func (a *App) buildInitPlanMode(root string, existing *core.Config, existingRaw []byte, existingPresent bool, projectID string, interactiveGoFormat bool, snap *core.Snapshot) (*initPlan, *core.Error) {
	disc, err := a.b.DiscoverModules(root)
	if err != nil {
		return nil, core.NewError(errCode(err), err.Error())
	}
	manifestCounts := map[string]int{}
	for _, m := range disc.Modules {
		for _, src := range m.Sources {
			if name := filepath.Base(src); name != "" {
				manifestCounts[name]++
			}
		}
	}
	var desired *core.Config
	if existing != nil {
		var cerr error
		desired, cerr = deepCopyConfig(existing)
		if cerr != nil {
			return nil, core.NewError("config_invalid", cerr.Error())
		}
	} else {
		desired = &core.Config{Schema: 1, Project: projectID}
	}
	desired.Project = projectID
	if desired.Modules == nil {
		desired.Modules = []core.Module{}
	}
	if desired.Checks == nil {
		desired.Checks = []core.Check{}
	}
	changes := []core.InitChange{}
	gaps := []core.InitChange{}

	disp := append([]core.DiscoveredModule(nil), disc.Modules...)
	sort.Slice(disp, func(i, j int) bool { return disp[i].ID < disp[j].ID })
	discByID := map[string]core.DiscoveredModule{}
	for _, m := range disp {
		discByID[m.ID] = m
	}
	byID := map[string]int{}
	byRoot := map[string]int{}
	for i, m := range desired.Modules {
		byID[m.ID] = i
		byRoot[filepath.ToSlash(m.Root)] = i
	}
	for _, dm := range disp {
		rootSlash := filepath.ToSlash(dm.Root)
		if idx, ok := byID[dm.ID]; ok {
			if filepath.ToSlash(desired.Modules[idx].Root) != rootSlash {
				gaps = append(gaps, core.InitChange{Module: dm.ID, ID: dm.ID, Action: "conflict", Reason: "模块 ID 与既有配置根路径冲突", Required: false, Next: "保留既有模块，人工确认模块标识后再接入"})
				continue
			}
			changes = append(changes, core.InitChange{Module: dm.ID, ID: dm.ID, Action: "keep", Reason: "沿用既有模块配置与作用域", Required: false, Next: "无需写入"})
			continue
		}
		if idx, ok := byRoot[rootSlash]; ok {
			gaps = append(gaps, core.InitChange{Module: desired.Modules[idx].ID, ID: dm.ID, Action: "conflict", Reason: "根路径 " + rootSlash + " 已有不同模块 ID", Required: false, Next: "保留既有模块，人工确认后再合并"})
			continue
		}
		if dm.Unknown {
			// Unknown modules are reported but never written to config.
			continue
		}
		deps := append([]string(nil), dm.DependsOn...)
		var depsPtr *[]string
		if dm.DepsKnown {
			depsPtr = &deps
		}
		desired.Modules = append(desired.Modules, core.Module{ID: dm.ID, Root: rootSlash, DependsOn: depsPtr})
		byID[dm.ID] = len(desired.Modules) - 1
		byRoot[rootSlash] = len(desired.Modules) - 1
		reason := "识别到清单: " + strings.Join(dm.Sources, ", ")
		changes = append(changes, core.InitChange{Module: dm.ID, ID: dm.ID, Action: "add", Reason: reason, Required: false, Next: "由 CLI 写入标准接入配置"})
	}
	// Filter dependencies to modules that now exist; mark unknown deps as null.
	finalIDs := map[string]bool{}
	for _, m := range desired.Modules {
		finalIDs[m.ID] = true
	}
	for i := range desired.Modules {
		// Only adjust newly added modules that still point to missing deps.
		dm, wasDiscovered := discByID[desired.Modules[i].ID]
		if !wasDiscovered || desired.Modules[i].DependsOn == nil {
			continue
		}
		orig := dm.DependsOn
		keep := []string{}
		for _, d := range *desired.Modules[i].DependsOn {
			if finalIDs[d] {
				keep = append(keep, d)
			}
		}
		if len(keep) != len(*desired.Modules[i].DependsOn) || len(keep) != len(orig) {
			// Unknown internal dependency: mark dependencies unknown rather than
			// silently claiming no dependency.
			desired.Modules[i].DependsOn = nil
			gaps = append(gaps, core.InitChange{Module: desired.Modules[i].ID, ID: desired.Modules[i].ID, Action: "dependency_unknown", Reason: "存在无法映射到已识别模块的内部依赖", Required: false, Next: "确认内部依赖后补充 dependsOn"})
		} else {
			sort.Strings(keep)
			desired.Modules[i].DependsOn = &keep
		}
	}
	// Preserve all existing checks.
	moduleHasCheck := map[string]int{}
	for _, chk := range desired.Checks {
		moduleHasCheck[chk.Module]++
		action := "reuse"
		if chk.Argv != nil && chk.Report != nil {
			action = "keep"
		}
		reason := "保留既有入口、自定义范围、阈值和更严要求"
		if chk.Argv == nil || chk.Report == nil {
			reason = "既有检查条目仍缺可执行入口或报告约定"
		}
		changes = append(changes, core.InitChange{Module: chk.Module, ID: chk.ID, Action: action, Reason: reason, Required: chk.Required, Next: "保持原配置不变"})
	}
	// Add standard template checks only for modules that have no check yet.
	goFormatSkipped := []string{}
	for _, m := range desired.Modules {
		if moduleHasCheck[m.ID] > 0 {
			continue
		}
		dm, ok := discByID[m.ID]
		if !ok || dm.Unknown || dm.Language == "" {
			continue
		}
		var chk *core.Check
		var reason, next string
		if dm.Language == "Go" && interactiveGoFormat {
			cand := goFormatCheck(dm)
			goFiles, _ := expectedObjects(*cand, snap)
			if snap != nil && len(goFiles) == 0 {
				// Recognized Go module without any .go file in scope: do not
				// generate or authorize an inapplicable root-gofmt check.
				goFormatSkipped = append(goFormatSkipped, m.ID)
				continue
			}
			chk = cand
			reason = "模块尚无 Go 格式检查，添加内置 gofmt -l 检查（仅检查 .go 文件；不代替测试/覆盖率）"
			next = "运行 xmochi init（交互终端）确认授权，或补齐受信策略后运行 xmochi check --full"
		} else {
			chk = templateCheck(dm)
			reason = "模块尚无标准检查条目，补齐接入模板"
			next = "提供可执行入口与 json-v1 报告后运行 init 复查"
		}
		desired.Checks = append(desired.Checks, *chk)
		moduleHasCheck[m.ID]++
		changes = append(changes, core.InitChange{Module: m.ID, ID: chk.ID, Action: "add", Reason: reason, Required: true, Next: next})
	}
	// Discovery warnings become gaps.
	for _, w := range disc.Warnings {
		gaps = append(gaps, w)
	}
	// Gaps for checks that still lack an entry or report.
	for _, chk := range desired.Checks {
		if chk.Argv == nil || chk.Report == nil {
			missing := []string{}
			if chk.Argv == nil {
				missing = append(missing, "argv")
			}
			if chk.Report == nil {
				missing = append(missing, "report")
			}
			env := "无额外声明"
			if len(chk.Requires) > 0 {
				env = strings.Join(chk.Requires, ", ")
			}
			next := fmt.Sprintf("补齐项目入口（%s）；环境前提: %s；需输出受信 json-v1 报告并覆盖范围与测试；用正反例验证后运行 init 与 check 复查", strings.Join(missing, "/"), env)
			gaps = append(gaps, core.InitChange{Module: chk.Module, ID: chk.ID, Action: "missing_entry", Reason: "检查条目的 argv 或 report 尚为 null（缺 " + strings.Join(missing, "/") + "）", Required: chk.Required, Next: next})
		}
	}
	sortChanges(changes)
	sortChanges(gaps)
	// Digests and plan digest.
	desiredBytes, merr := marshalConfigApp(desired)
	if merr != nil {
		return nil, core.NewError("write_failed", merr.Error())
	}
	existingDigest := "absent"
	if existingPresent {
		existingDigest = core.DigestBytes(existingRaw)
	}
	p := &initPlan{
		Adapter: "xmochi-init/1", Project: projectID, ExistingDigest: existingDigest,
		DesiredDigest: core.DigestBytes(desiredBytes), Changes: changes, Gaps: gaps,
		Desired: desired, goFormatSkipped: append([]string{}, goFormatSkipped...),
		manifestCounts: manifestCounts, toolHints: append([]core.ToolHint(nil), disc.ToolHints...),
	}
	pb, _ := json.Marshal(p)
	p.digest = core.DigestBytes(pb)
	p.desiredBytes = desiredBytes
	return p, nil
}

// unexported fields via embedding would leak into JSON; keep separate map by
// using a wrapper struct in app instead. To keep JSON stable, store extra in
// package-level helper fields added below.

func sortChanges(xs []core.InitChange) {
	sort.SliceStable(xs, func(i, j int) bool {
		if xs[i].Module != xs[j].Module {
			return xs[i].Module < xs[j].Module
		}
		if xs[i].ID != xs[j].ID {
			return xs[i].ID < xs[j].ID
		}
		return xs[i].Action < xs[j].Action
	})
}

func templateCheck(dm core.DiscoveredModule) *core.Check {
	scope := append([]string(nil), dm.Scope...)
	if len(scope) == 0 {
		scope = []string{dm.Root}
	}
	src := "xmochi-template:tests@1"
	return &core.Check{
		ID: dm.ID + "-tests", Module: dm.ID, Analysis: dm.Language,
		Rule: "tests", Version: "1", Source: &src, Required: true, Scope: scope,
		Tests: true, FindingExits: []int{1}, Severity: "error", TimeoutSeconds: 120,
		Metrics: []core.MetricReq{{Name: "lineCoverage", Required: false, Unit: "%"}},
	}
}

// goFormatCheck builds the first built-in native entry: a read-only gofmt -l
// check covering the Go files under the discovered module scope. It never
// claims tests or coverage; existing user checks are preserved separately.
func goFormatCheck(dm core.DiscoveredModule) *core.Check {
	scope := append([]string(nil), dm.Scope...)
	if len(scope) == 0 {
		scope = []string{dm.Root}
	}
	report := core.GoFormatReport
	return &core.Check{
		ID: dm.ID + "-gofmt", Module: dm.ID, Analysis: "Go",
		Rule: "gofmt", Version: "1", Required: true, Scope: scope,
		Argv: []string{"gofmt", "-l"}, Report: &report,
		Tests: false, FindingExits: []int{}, Severity: "error", TimeoutSeconds: 120,
	}
}

func marshalConfigApp(cfg *core.Config) ([]byte, error) {
	// Use adapter-compatible JSON encoding through a local copy to keep field
	// order and null vs [] semantics identical to ParseConfig input.
	type cfgOut core.Config
	c := cfgOut(*cfg)
	if c.Modules == nil {
		c.Modules = []core.Module{}
	}
	for i := range c.Modules {
		if c.Modules[i].DependsOn != nil && *c.Modules[i].DependsOn == nil {
			empty := []string{}
			c.Modules[i].DependsOn = &empty
		}
	}
	if c.Checks == nil {
		c.Checks = []core.Check{}
	}
	for i := range c.Checks {
		if c.Checks[i].Scope == nil {
			c.Checks[i].Scope = []string{}
		}
		if c.Checks[i].FindingExits == nil {
			c.Checks[i].FindingExits = []int{}
		}
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func blockingGap(g core.InitChange) bool {
	return g.Action == "conflict" || g.Action == "unknown_module" || g.Action == "pending_project"
}

func gapReasons(gaps []core.InitChange) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, g := range gaps {
		if g.Required || blockingGap(g) {
			code := g.Action
			if !seen[code] {
				seen[code] = true
				out = append(out, code)
			}
		}
	}
	if len(out) == 0 && len(gaps) > 0 {
		out = append(out, "partial_access")
	}
	return out
}

// RunInit implements preview and digest-bound idempotent apply.
// recoverFailureNext produces state-consistent next-step guidance for an
// explicit recovery failure without performing any extra file reads. The
// recovery error messages already distinguish pre-apply vs cleanup phases.
func recoverFailureNext(xe *core.Error) string {
	msg := ""
	if xe != nil {
		msg = xe.Message
	}
	switch {
	case strings.Contains(msg, "恢复执行前已消失"):
		return "事务目标未修改，事务日志在恢复执行前已消失；请核对待恢复事务日志与目标状态，再按提示处理（必要时重新运行 xmochi init --recover）"
	case strings.Contains(msg, "恢复清理前已消失"):
		return "事务目标已按已核准日志回滚，待恢复事务日志已不存在；请核对当前事务目标与日志状态，再按提示处理"
	case strings.Contains(msg, "恢复执行前发生变化或被替换") || strings.Contains(msg, "恢复执行前无法读取"):
		return "事务目标未修改，当前新日志已保留且未删除；请核对当前事务日志与目标状态，重新审阅后再运行 xmochi init --recover"
	case strings.Contains(msg, "恢复清理前发生变化或被替换") || strings.Contains(msg, "恢复清理前无法读取"):
		return "事务目标已按已核准日志回滚，当前新日志已保留且未删除；请核对当前事务日志与目标状态，再按提示处理"
	default:
		return "核对当前事务日志与目标状态，再按提示处理；必要时重新运行 xmochi init --recover"
	}
}

func (a *App) RunInit(req InitRequest) core.InitOutput {
	runID := a.b.NewRunID()
	out := core.InitOutput{Schema: 1, Command: "init", Run: runID, Status: "incomplete", Exit: 2,
		Reasons: []string{}, Changes: []core.InitChange{}, Gaps: []core.InitChange{}}
	root := a.b.Root()
	recoverGap := func(code, detail, next string) core.InitChange {
		return core.InitChange{Module: "state", ID: "init-transaction", Action: code, Reason: detail, Required: true, Next: next}
	}
	if req.Recover {
		unlock, lerr := a.acquireStateSessionLock()
		if lerr != nil {
			code := errCode(lerr)
			if code == "lock_busy" {
				code = "state_busy"
			}
			out.Reasons = []string{code}
			out.Gaps = append(out.Gaps, recoverGap(code, "恢复事务时无法获取共享状态根独占锁："+lerr.Message, "稍后重试 xmochi init --recover；不会自动覆盖其他事务"))
			return out
		}
		defer unlock()
		ins := a.inspectPendingInitJournal()
		if ins.Err != nil {
			out.Reasons = []string{ins.Err.Code}
			out.Gaps = append(out.Gaps, recoverGap(ins.Err.Code, ins.Err.Message+"；事务日志或状态目录无法读取/解析，保留现场，未修改任何事务目标或事务日志（获取独占锁可能已创建/维护锁文件）", "由维护者检查状态目录中的 "+initJournalRel+" 及其权限/类型后重试 xmochi init --recover；不会自动删除或改写日志"))
			return out
		}
		if ins.Present {
			if xe := a.rollbackVerifiedInitJournal(ins); xe != nil {
				out.Reasons = []string{xe.Code}
				out.Gaps = append(out.Gaps, recoverGap(xe.Code, xe.Message, recoverFailureNext(xe)))
				return out
			}
			out.Recovered = true
		}
		out.Status = "pass"
		out.Exit = 0
		out.Reasons = []string{}
		return out
	}
	// Default preview/apply paths are read-only with respect to a pending init
	// journal until an explicit recovery action or interactive consent.
	if ins := a.inspectPendingInitJournal(); ins.Err != nil || ins.Present {
		code := "state_busy"
		detail := "检测到待恢复的初始化事务日志 " + initJournalRel
		if ins.Journal != nil {
			detail += "（事务根: " + ins.Journal.Root + "）"
		}
		if ins.Err != nil {
			code = ins.Err.Code
			detail += "；日志无法读取或解析: " + ins.Err.Message
		}
		out.Reasons = []string{code}
		out.Gaps = append(out.Gaps, recoverGap(code, detail, "先由维护者核对/运行 xmochi init --recover（或在普通 TTY 的 xmochi init 中明确确认恢复）；默认预览/旧 apply 不会自动恢复、写入或忽略无法读取的日志"))
		return out
	}
	// Validate explicit project option before reading any state.
	if req.ProjectSet {
		if req.ProjectID == "" || !isSafeProjectID(req.ProjectID) {
			out.Reasons = []string{"invalid_project"}
			return out
		}
	}
	cfg, _, present, err := a.b.ReadConfig(root)
	if err != nil {
		// Existing config is invalid/corrupt: preserve it and report gap.
		xe := core.NewError(errCode(err), err.Error())
		out.Reasons = []string{xe.Code}
		out.Gaps = append(out.Gaps, core.InitChange{Module: "root", ID: "project-config", Action: xe.Code, Reason: xe.Message, Required: true, Next: "修正 .xmochi/project.json 后重试，原文件未被修改"})
		return out
	}
	project := ""
	if present {
		project = cfg.Project
		if req.ProjectSet && req.ProjectID != project {
			out.Project = &project
			out.Reasons = []string{"identity_conflict"}
			out.Gaps = append(out.Gaps, core.InitChange{Module: "root", ID: "project", Action: "conflict", Reason: "尝试改写已建立的项目身份", Required: true, Next: "使用已有项目标识或省略 --project"})
			return out
		}
	} else if req.ProjectSet {
		project = req.ProjectID
	}
	if project == "" {
		base := filepath.Base(root)
		out.Gaps = append(out.Gaps, core.InitChange{Module: "root", ID: "project", Action: "pending_project", Reason: "尚待确认项目标识，预览名称为 " + base, Required: true, Next: "使用 init --project ID 预览并应用"})
		out.Reasons = []string{"project_required"}
		return out
	}
	out.Project = &project

	build := func() (*initPlan, *core.Error) {
		// Re-read under lock/apply to detect concurrent edits.
		cfg2, raw2, present2, err := a.b.ReadConfig(root)
		if err != nil {
			return nil, core.NewError(errCode(err), err.Error())
		}
		return a.buildInitPlan(root, cfg2, raw2, present2, project)
	}
	if req.ApplyDigest != "" {
		unlock, lerr := a.acquireStateSessionLock()
		if lerr != nil {
			code := errCode(lerr)
			if code == "lock_busy" {
				code = "state_busy"
			}
			out.Reasons = []string{code}
			out.Gaps = append(out.Gaps, recoverGap(code, "无法获取共享状态根写入锁："+lerr.Message, "存在并发的 init 事务或待恢复日志；稍后重试或先运行 xmochi init --recover"))
			return out
		}
		defer unlock()
		if ins := a.inspectPendingInitJournal(); ins.Err != nil || ins.Present {
			code := "state_busy"
			detail := "锁内检测到待恢复的初始化事务日志 " + initJournalRel
			if ins.Journal != nil {
				detail += "（事务根: " + ins.Journal.Root + "）"
			}
			if ins.Err != nil {
				code = ins.Err.Code
				detail += "；日志无法读取或解析: " + ins.Err.Message
			}
			out.Reasons = []string{code}
			out.Gaps = append(out.Gaps, recoverGap(code, detail, "先由维护者核对/运行 xmochi init --recover 或交互 init 明确确认恢复；旧 --apply 不会覆盖待恢复事务、自动回滚或忽略不可读日志"))
			return out
		}
		plan, xe := build()
		if xe != nil {
			out.Reasons = []string{xe.Code}
			return out
		}
		out.ToolHints = plan.toolHints
		if plan.digest != req.ApplyDigest {
			out.PlanDigest = ptrStr(plan.digest)
			out.Changes = plan.Changes
			out.Gaps = plan.Gaps
			out.Reasons = []string{"plan_mismatch"}
			return out
		}
		out.PlanDigest = ptrStr(plan.digest)
		out.Changes = plan.Changes
		out.Gaps = plan.Gaps
		// Write only when bytes differ.
		_, rawNow, presentNow, rerr := a.b.ReadConfig(root)
		if rerr != nil {
			out.Reasons = []string{errCode(rerr)}
			return out
		}
		same := presentNow && string(rawNow) == string(plan.desiredBytes)
		if !same {
			created, werr := a.b.WriteProjectFile(root, ".xmochi/project.json", plan.desiredBytes, 0o644)
			if werr != nil {
				a.b.RemoveEmptyDirs(created)
				out.Reasons = []string{"write_failed"}
				return out
			}
			out.Applied = true
		}
		if len(plan.Gaps) > 0 {
			out.Status = "incomplete"
			out.Exit = 2
			out.Reasons = gapReasons(plan.Gaps)
			return out
		}
		out.Status = "pass"
		out.Exit = 0
		out.Reasons = []string{}
		return out
	}
	// Preview: read-only.
	plan, xe := build()
	if xe != nil {
		out.Reasons = []string{xe.Code}
		return out
	}
	out.ToolHints = plan.toolHints
	out.PlanDigest = ptrStr(plan.digest)
	out.Changes = plan.Changes
	out.Gaps = plan.Gaps
	for _, g := range plan.Gaps {
		if blockingGap(g) {
			out.Status = "incomplete"
			out.Exit = 2
			out.Reasons = gapReasons(plan.Gaps)
			return out
		}
	}
	out.Status = "pass"
	out.Exit = 0
	out.Reasons = []string{}
	return out
}

func isSafeProjectID(s string) bool {
	if s == "" || s == "." || s == ".." || len(s) > 128 {
		return false
	}
	if strings.TrimSpace(s) != s {
		return false
	}
	for _, r := range s {
		if r == '/' || r == '\\' || r == 0 || r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

var _ = errors.New
var _ = os.FileMode(0)
