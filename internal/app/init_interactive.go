package app

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

// initInteractiveWriteHook is a package-internal test seam used to inject a
// failure between individual writes and assert rollback leaves no partial
// authorization. It must stay nil in production.
var initInteractiveWriteHook func(rel string) error

type interactiveAuthCheck struct {
	chk         core.Check
	description string
	tool        string
	adapter     string
	ruleDigest  string
	profile     string
	existing    bool
	isNew       bool
	needsProbe  bool
	goFormat    bool
	fileCount   int
	goFiles     []string
}

type interactiveInitState struct {
	root        string
	project     string
	snap        *core.Snapshot
	snapDig     string
	plan        *initPlan
	cfgRaw      []byte
	cfgPres     bool
	trRaw       []byte
	trPres      bool
	regRaw      []byte
	regPres     bool
	regErr      error
	regRel      string
	existingReg *core.Registration

	desiredTrust *core.TrustFile
	desiredReg   *core.Registration
	trustBytes   []byte
	regBytes     []byte
	authChecks   []interactiveAuthCheck
	missingTools []string
	needsProbe   bool

	writeConfig bool
	writeTrust  bool
	writeReg    bool

	preStateDigest string
}

func interactiveSnapshotDigest(snap *core.Snapshot) string {
	if snap == nil {
		return "no-snapshot"
	}
	m := snap.Manifest()
	paths := make([]string, 0, len(m))
	for p := range m {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var b bytes.Buffer
	for _, p := range paths {
		b.WriteString("f\x00")
		b.WriteString(p)
		b.WriteByte(0)
		b.WriteString(m[p])
		b.WriteByte(0)
	}
	up := make([]string, 0, len(snap.Unsafe))
	for p := range snap.Unsafe {
		up = append(up, p)
	}
	sort.Strings(up)
	for _, p := range up {
		b.WriteString("u\x00")
		b.WriteString(p)
		b.WriteByte(0)
		b.WriteString(snap.Unsafe[p])
		b.WriteByte(0)
	}
	return core.DigestBytes(b.Bytes())
}

func cloneTrustCheck(tc core.TrustCheck) core.TrustCheck {
	cp := tc
	if tc.Argv != nil {
		cp.Argv = append([]string{}, tc.Argv...)
	}
	if tc.Scope != nil {
		cp.Scope = append([]string{}, tc.Scope...)
	}
	if tc.ExecutionFiles != nil {
		cp.ExecutionFiles = map[string]string{}
		for k, v := range tc.ExecutionFiles {
			cp.ExecutionFiles[k] = v
		}
	}
	if tc.Environment != nil {
		cp.Environment = map[string]string{}
		for k, v := range tc.Environment {
			cp.Environment[k] = v
		}
	}
	if tc.Dependencies != nil {
		cp.Dependencies = map[string]string{}
		for k, v := range tc.Dependencies {
			cp.Dependencies[k] = v
		}
	}
	if tc.Required != nil {
		v := *tc.Required
		cp.Required = &v
	}
	if tc.Tests != nil {
		v := *tc.Tests
		cp.Tests = &v
	}
	if tc.TimeoutSeconds != nil {
		v := *tc.TimeoutSeconds
		cp.TimeoutSeconds = &v
	}
	if tc.FindingExits != nil {
		cp.FindingExits = append([]int{}, tc.FindingExits...)
	}
	if tc.Attachments != nil {
		cp.Attachments = append([]core.AttachmentReq{}, tc.Attachments...)
	}
	if tc.Metrics != nil {
		cp.Metrics = append([]core.MetricReq{}, tc.Metrics...)
	}
	return cp
}

func cloneTrustFile(tf *core.TrustFile) *core.TrustFile {
	out := &core.TrustFile{Schema: 1, Projects: map[string]core.TrustProject{}}
	if tf == nil {
		return out
	}
	if tf.Schema != 0 {
		out.Schema = tf.Schema
	}
	for name, tp := range tf.Projects {
		cp := tp
		if tp.HistoryCommits != nil {
			cp.HistoryCommits = append([]string{}, tp.HistoryCommits...)
		}
		cp.Checks = map[string]core.TrustCheck{}
		for id, tc := range tp.Checks {
			cp.Checks[id] = cloneTrustCheck(tc)
		}
		out.Projects[name] = cp
	}
	return out
}

func marshalTrustFile(tf *core.TrustFile) ([]byte, error) {
	if tf == nil {
		return nil, core.NewError("write_failed", "missing trust plan")
	}
	if tf.Schema == 0 {
		tf.Schema = 1
	}
	if tf.Projects == nil {
		tf.Projects = map[string]core.TrustProject{}
	}
	for name, tp := range tf.Projects {
		if tp.Checks == nil {
			tp.Checks = map[string]core.TrustCheck{}
		}
		tf.Projects[name] = tp
	}
	b, err := json.MarshalIndent(tf, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func marshalRegistrationFile(reg *core.Registration) ([]byte, error) {
	if reg == nil {
		return nil, core.NewError("write_failed", "missing registration plan")
	}
	if reg.Checks == nil {
		reg.Checks = []string{}
	}
	if reg.RevokedRuns == nil {
		reg.RevokedRuns = []string{}
	}
	b, err := json.MarshalIndent(reg, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func sortedUniqueStringsCopy(xs []string) []string {
	if len(xs) == 0 {
		return []string{}
	}
	cp := append([]string{}, xs...)
	sort.Strings(cp)
	out := cp[:0]
	for _, x := range cp {
		if len(out) == 0 || out[len(out)-1] != x {
			out = append(out, x)
		}
	}
	return out
}

func jsonForInitDigest(parts ...string) string {
	var b bytes.Buffer
	for _, p := range parts {
		b.WriteString(fmt.Sprintf("%d:", len(p)))
		b.WriteString(p)
		b.WriteByte(';')
	}
	return core.DigestBytes(b.Bytes())
}

func (a *App) buildInteractiveInitState(root, projectID string, snap *core.Snapshot, probedTools map[string]string) (*interactiveInitState, *core.Error) {
	cfg, cfgRaw, cfgPres, err := a.b.ReadConfig(root)
	if err != nil {
		xe := core.NewError(errCode(err), err.Error())
		return nil, xe
	}
	plan, xe := a.buildInitPlan(root, cfg, cfgRaw, cfgPres, projectID)
	if xe != nil {
		return nil, xe
	}
	trust, trRaw, trPres, terr := a.b.ReadTrust()
	if terr != nil {
		return nil, core.NewError(errCode(terr), terr.Error())
	}
	if trust == nil {
		trust = &core.TrustFile{Schema: 1, Projects: map[string]core.TrustProject{}}
	}
	st := &interactiveInitState{
		root: root, project: projectID, snap: snap, snapDig: interactiveSnapshotDigest(snap), plan: plan,
		cfgRaw: cfgRaw, cfgPres: cfgPres, trRaw: trRaw, trPres: trPres,
	}
	if cfgPres {
		normExisting, merr := marshalConfigApp(cfg)
		if merr == nil && string(normExisting) != string(plan.desiredBytes) {
			st.writeConfig = true
		}
	} else {
		st.writeConfig = true
	}
	if len(plan.Changes) > 0 || len(plan.Gaps) > 0 {
		if cfgPres {
			normExisting, _ := marshalConfigApp(cfg)
			st.writeConfig = string(normExisting) != string(plan.desiredBytes)
		}
	}

	desiredTrust := cloneTrustFile(trust)
	baseTP, hasTP := trust.Projects[projectID]
	if hasTP && canonicalPath(baseTP.Root) != canonicalPath(root) {
		return nil, core.NewError("trust_root_conflict", "trust.json 中项目 "+projectID+" 的 root 与当前项目根不一致；拒绝覆盖已有信任，请由维护者核对工作区外 trust.json")
	}
	var tp core.TrustProject
	if hasTP {
		tp = cloneTrustFile(trust).Projects[projectID]
		if tp.Checks == nil {
			tp.Checks = map[string]core.TrustCheck{}
		}
	} else {
		tp = core.TrustProject{Root: canonicalPath(root), Checks: map[string]core.TrustCheck{}}
	}
	if tp.Root == "" {
		tp.Root = canonicalPath(root)
	}
	if tp.Profile == "" {
		tp.Profile = "xmochi-local-v1"
	}
	if tp.IdentityVersion == "" {
		tp.IdentityVersion = "1"
	}
	if tp.Producer == "" {
		tp.Producer = "local-runner"
	}
	desiredTrust.Projects[projectID] = tp

	for _, chk := range plan.Desired.Checks {
		if chk.Argv == nil || chk.Report == nil {
			continue
		}
		report := *chk.Report
		if report != "json-v1" && report != core.GoFormatReport {
			continue
		}
		if report == core.GoFormatReport && !core.IsGofmtArgv(chk.Argv) {
			return nil, core.NewError("invalid_value", "检查 "+chk.ID+" 的 Go 格式检查 argv 必须为 [gofmt, -l]")
		}
		if _, exists := tp.Checks[chk.ID]; exists {
			rc := resolveCheckPolicy(root, plan.Desired, &tp, chk, snap)
			if rc.AuthCode != "" || !rc.HasTrusted {
				reason := rc.AuthCode
				if reason == "" {
					reason = "untrusted_command"
				}
				return nil, core.NewError("trust_conflict", "既有 trust.json 中检查 "+chk.ID+" 与当前配置不匹配（"+reason+"）；保留既有授权，请修正配置/由维护者处理后再试")
			}
			ac := interactiveAuthCheck{
				chk: chk, description: "既有受支持检查（" + report + "）",
				tool: rc.Tool, adapter: rc.Adapter, ruleDigest: rc.RuleDigest, profile: rc.Profile,
				existing: true, goFormat: report == core.GoFormatReport,
			}
			if ac.goFormat {
				ac.description = "Go 格式检查（gofmt -l，既有授权）"
				files, _ := expectedObjects(chk, snap)
				ac.goFiles = files
				ac.fileCount = len(files)
				if !a.b.ToolAvailable(root, chk.Argv[0]) {
					st.missingTools = append(st.missingTools, chk.Argv[0])
				}
			} else {
				expected, _ := expectedObjects(chk, snap)
				ac.fileCount = len(expected)
			}
			st.authChecks = append(st.authChecks, ac)
			continue
		}
		switch report {
		case core.GoFormatReport:
			tc := core.TrustCheck{
				Argv:       append([]string{}, chk.Argv...),
				Tool:       core.GoFormatTool,
				Adapter:    core.GoFormatAdapter,
				RuleDigest: core.GoFormatRuleDigest(),
				Scope:      append([]string{}, chk.Scope...),
			}
			tp.Checks[chk.ID] = tc
			rc := resolveCheckPolicy(root, plan.Desired, &tp, chk, snap)
			if rc.AuthCode != "" || !rc.HasTrusted {
				return nil, core.NewError("untrusted_command", "生成的 Go 格式检查授权未通过校验："+rc.AuthCode)
			}
			files, _ := expectedObjects(chk, snap)
			ac := interactiveAuthCheck{
				chk: chk, description: "Go 格式检查（gofmt -l）",
				tool: core.GoFormatTool, adapter: core.GoFormatAdapter, ruleDigest: core.GoFormatRuleDigest(),
				profile: tp.Profile, isNew: true, goFormat: true, goFiles: files, fileCount: len(files),
			}
			st.authChecks = append(st.authChecks, ac)
			if !a.b.ToolAvailable(root, chk.Argv[0]) {
				st.missingTools = append(st.missingTools, chk.Argv[0])
			}
		case "json-v1":
			var ruleDigest string
			if chk.Source != nil && !strings.HasPrefix(*chk.Source, "xmochi-template:") {
				f, ok := snap.Files[*chk.Source]
				if !ok {
					return nil, core.NewError("missing_input", "检查 "+chk.ID+" 的规则源文件缺失："+*chk.Source)
				}
				ruleDigest = core.DigestBytes(f.Content)
			} else {
				ruleDigest = core.DigestBytes([]byte("xmochi-json-v1-rule:" + chk.Analysis + "\x00" + chk.Rule + "\x00" + chk.Version))
			}
			expected, _ := expectedObjects(chk, snap)
			if len(expected) == 0 {
				return nil, core.NewError("no_applicable_objects", "检查 "+chk.ID+" 的 scope 内没有可检查文件，无法验证并授权既有 json-v1 命令")
			}
			tool := ""
			if probedTools != nil {
				tool = probedTools[chk.ID]
			}
			ac := interactiveAuthCheck{
				chk: chk, description: "既有 json-v1 检查（受信命令输出 json-v1 报告）",
				adapter: "json@1", ruleDigest: ruleDigest, profile: tp.Profile,
				goFormat: false, fileCount: len(expected),
			}
			if tool == "" {
				ac.isNew = true
				ac.needsProbe = true
				st.needsProbe = true
			} else {
				ac.isNew = true
				ac.tool = tool
				tc := core.TrustCheck{
					Argv: append([]string{}, chk.Argv...), Tool: tool, Adapter: "json@1", RuleDigest: ruleDigest,
				}
				tp.Checks[chk.ID] = tc
				rc := resolveCheckPolicy(root, plan.Desired, &tp, chk, snap)
				if rc.AuthCode != "" || !rc.HasTrusted {
					return nil, core.NewError("untrusted_command", "既有 json-v1 检查 "+chk.ID+" 授权校验失败："+rc.AuthCode)
				}
			}
			st.authChecks = append(st.authChecks, ac)
		}
	}
	desiredTrust.Projects[projectID] = tp
	st.desiredTrust = desiredTrust

	// Build registry whenever a producer exists and there are authorized/trusted checks.
	if tp.Producer != "" && (len(tp.Checks) > 0 || len(st.authChecks) > 0) {
		st.regRel = filepath.ToSlash(filepath.Join("registry", projectID, tp.Producer+".json"))
		reg, regRaw, regPres, regErr := a.b.ReadTrustedRegistration(projectID, tp.Producer)
		st.regRaw, st.regPres, st.regErr = regRaw, regPres, regErr
		if regErr == nil {
			st.existingReg = reg
		}
		checkSet := map[string]bool{}
		if reg != nil && regErr == nil {
			for _, id := range reg.Checks {
				checkSet[id] = true
			}
		}
		for id := range tp.Checks {
			checkSet[id] = true
		}
		for _, ac := range st.authChecks {
			checkSet[ac.chk.ID] = true
		}
		checks := make([]string, 0, len(checkSet))
		for id := range checkSet {
			if SafeProducer(id) {
				checks = append(checks, id)
			}
		}
		sort.Strings(checks)
		var desiredReg *core.Registration
		if reg != nil && regErr == nil {
			gen := reg.Generation
			enabled := reg.Enabled
			if !enabled || reg.Profile != tp.Profile {
				gen++
				enabled = true
			}
			maxAge := reg.MaxAgeSeconds
			if maxAge <= 0 {
				maxAge = 3600
			}
			desiredReg = &core.Registration{
				Schema: 1, Project: projectID, Producer: tp.Producer, Generation: gen,
				Enabled: enabled, Checks: checks, Profile: tp.Profile, MaxAgeSeconds: maxAge,
				RevokedRuns: append([]string{}, reg.RevokedRuns...),
			}
		} else {
			desiredReg = &core.Registration{
				Schema: 1, Project: projectID, Producer: tp.Producer, Generation: 1,
				Enabled: true, Checks: checks, Profile: tp.Profile, MaxAgeSeconds: 3600,
				RevokedRuns: []string{},
			}
		}
		st.desiredReg = desiredReg
		// Keep the trust project's producer/profile synchronized with desired state.
		finalTP := desiredTrust.Projects[projectID]
		finalTP.Producer = tp.Producer
		finalTP.Profile = tp.Profile
		desiredTrust.Projects[projectID] = finalTP
	}

	st.writeTrust = st.needsProbe || !trPres || !reflect.DeepEqual(trust, desiredTrust)
	st.writeReg = st.desiredReg != nil && (!st.regPres || st.regErr != nil || st.existingReg == nil || !reflect.DeepEqual(st.existingReg, st.desiredReg))
	if !st.needsProbe {
		tb, err := marshalTrustFile(st.desiredTrust)
		if err != nil {
			return nil, core.NewError("write_failed", err.Error())
		}
		if _, pxe := a.b.ParseTrustRaw(tb); pxe != nil {
			return nil, core.NewError("write_failed", "生成的 trust.json 未通过校验："+pxe.Message)
		}
		st.trustBytes = tb
		if st.desiredReg != nil {
			rb, err := marshalRegistrationFile(st.desiredReg)
			if err != nil {
				return nil, core.NewError("write_failed", err.Error())
			}
			if _, pxe := a.b.ParseRegistrationRaw(rb); pxe != nil {
				return nil, core.NewError("write_failed", "生成的 registry 未通过校验："+pxe.Message)
			}
			st.regBytes = rb
		}
	}
	st.preStateDigest = jsonForInitDigest(
		root, projectID, st.plan.digest, st.snapDig,
		stringBool(st.cfgPres), string(st.cfgRaw),
		stringBool(st.trPres), string(st.trRaw),
		stringBool(st.regPres), string(st.regRaw),
	)
	return st, nil
}

func stringBool(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

func readYesNo(r io.Reader) (bool, error) {
	br := bufio.NewReader(r)
	line, err := br.ReadString('\n')
	if err != nil && len(line) == 0 {
		return false, err
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == "yes", nil
}

func hasHardInitGaps(plan *initPlan) bool {
	for _, g := range plan.Gaps {
		if g.Action == "conflict" || g.Action == "pending_project" {
			return true
		}
	}
	return false
}

func remainingRequiredInitGaps(plan *initPlan) []core.InitChange {
	out := []core.InitChange{}
	for _, g := range plan.Gaps {
		if g.Required || g.Action == "conflict" {
			out = append(out, g)
		}
	}
	return out
}

func (a *App) printInteractiveInitState(st *interactiveInitState, out io.Writer) {
	fmt.Fprintf(out, "xMochi init — 交互式项目接入引导\n")
	fmt.Fprintf(out, "项目: %s\n", st.project)
	fmt.Fprintf(out, "根目录: %s\n", canonicalPath(st.root))
	fmt.Fprintf(out, "配置文件: %s (%s)\n", filepath.Join(canonicalPath(st.root), ".xmochi", "project.json"), initWriteStatus(st.cfgPres, st.writeConfig))
	fmt.Fprintf(out, "信任文件: %s (%s)\n", filepath.Join(a.b.StatePath(), "trust.json"), initWriteStatus(st.trPres, st.writeTrust))
	if st.desiredReg != nil {
		fmt.Fprintf(out, "登记文件: %s (%s)\n", filepath.Join(a.b.StatePath(), filepath.FromSlash(st.regRel)), initWriteStatus(st.regPres && st.regErr == nil, st.writeReg))
	} else {
		fmt.Fprintf(out, "登记文件: 不需要写入\n")
	}
	fmt.Fprintln(out, "计划变更与缺口:")
	for _, c := range st.plan.Changes {
		fmt.Fprintf(out, "  change %s/%s [%s] required=%v: %s; next: %s\n", c.Module, c.ID, c.Action, c.Required, c.Reason, c.Next)
	}
	for _, g := range st.plan.Gaps {
		fmt.Fprintf(out, "  gap %s/%s [%s] required=%v: %s; next: %s\n", g.Module, g.ID, g.Action, g.Required, g.Reason, g.Next)
	}
	if len(st.plan.Changes) == 0 && len(st.plan.Gaps) == 0 {
		fmt.Fprintln(out, "  配置与现有内容一致，无需改写")
	}
	if st.desiredTrust != nil {
		others := []string{}
		for p := range st.desiredTrust.Projects {
			if p != st.project {
				others = append(others, p)
			}
		}
		if len(others) > 0 {
			sort.Strings(others)
			fmt.Fprintf(out, "保留其他项目授权: %s\n", strings.Join(others, ", "))
		}
		if tp, ok := st.desiredTrust.Projects[st.project]; ok {
			n := len(tp.Checks)
			for _, ac := range st.authChecks {
				if _, exists := tp.Checks[ac.chk.ID]; !exists {
					n++
				}
			}
			fmt.Fprintf(out, "本项目授权检查: %d 个（既有条目保留/合并）\n", n)
		}
	}
	if len(st.authChecks) == 0 {
		fmt.Fprintln(out, "可按授权执行的检查: 无（未发现可运行且受支持的入口）")
	}
	for _, ac := range st.authChecks {
		status := "新增授权"
		if ac.existing {
			status = "沿用已有授权"
		} else if ac.needsProbe {
			status = "新增授权（确认后先在隔离快照校验既有 json-v1 报告并绑定 tool）"
		}
		fmt.Fprintf(out, "\n检查 %s [%s] (%s)\n", ac.chk.ID, ac.description, status)
		fmt.Fprintf(out, "  module=%s analysis=%s rule=%s@%s tests=%v required=%v\n", ac.chk.Module, ac.chk.Analysis, ac.chk.Rule, ac.chk.Version, ac.chk.Tests, ac.chk.Required)
		fmt.Fprintf(out, "  命令 argv: %s\n", jsonArgvString(ac.chk.Argv))
		if ac.tool != "" {
			fmt.Fprintf(out, "  tool=%s adapter=%s\n", ac.tool, ac.adapter)
		} else {
			fmt.Fprintf(out, "  tool=（确认后从既有 json-v1 报告绑定） adapter=%s\n", ac.adapter)
		}
		fmt.Fprintf(out, "  ruleDigest=%s profile=%s\n", ac.ruleDigest, ac.profile)
		fmt.Fprintf(out, "  scope=%s\n", jsonArgvString(ac.chk.Scope))
		if ac.goFormat {
			fmt.Fprintf(out, "  文件类别: 仅检查 scope 内实际 Go 文件（%d 个）；不覆盖非 Go 文件，不检查测试/覆盖率\n", ac.fileCount)
			if len(ac.goFiles) > 0 && len(ac.goFiles) <= 12 {
				fmt.Fprintf(out, "  Go 文件: %s\n", jsonArgvString(ac.goFiles))
			}
		} else {
			fmt.Fprintf(out, "  文件类别: scope 内文件 %d 个；覆盖由命令输出的 json-v1 covered 声明\n", ac.fileCount)
		}
	}
	fmt.Fprintln(out, "\n授权含义与边界:")
	fmt.Fprintln(out, "  - 确认后仅写入上述项目配置（如需要）与工作区外受保护状态目录中的 trust/registry（权限受限、防符号链接、原子替换并校验）。")
	fmt.Fprintln(out, "  - 将运行: 仅以上列出的受信命令（Go 格式检查显式传入实际 .go 文件；既有 json-v1 检查按其配置）。")
	fmt.Fprintln(out, "  - 不会运行: 未列出的发现脚本；不会自动安装工具、不会联网下载 Go 模块/依赖、不会上传项目内容或凭据；不改动 Sonar 或 Worktree 授权。")
	fmt.Fprintln(out, "  - Go 格式检查只检查 Go 文件格式，不代表测试通过或覆盖率；已有必检、测试、覆盖率与 json-v1 检查保持不变。")
	if len(st.missingTools) > 0 {
		fmt.Fprintf(out, "\n缺少工具: %s；请先安装 Go 工具链并确保 gofmt 可在 PATH 中执行（不会自动安装），然后重新运行 xmochi init。\n", strings.Join(sortedUniqueStringsCopy(st.missingTools), ", "))
	}
}

func initWriteStatus(present, willWrite bool) string {
	if !present {
		return "将新建"
	}
	if willWrite {
		return "将更新"
	}
	return "已存在且一致，保留"
}

func (a *App) probeExistingJSONCheck(st *interactiveInitState, ac interactiveAuthCheck) (string, *core.Error) {
	chk := ac.chk
	scratch, serr := a.b.CreateScratchDir("init-probe-" + safePrefix(chk.ID))
	if serr != nil {
		return "", core.NewError("state_error", "无法创建隔离校验目录："+serr.Error())
	}
	cleanup := func() { _ = a.b.CleanupDir(scratch) }
	workdir := filepath.Join(scratch, "work")
	if merr := a.b.Materialize(st.snap, workdir); merr != nil {
		cleanup()
		return "", core.NewError("snapshot_error", "无法物化隔离快照："+merr.Error())
	}
	execRes := a.b.RunProcessExec(core.ExecSpec{
		Dir: workdir, ScratchRoot: filepath.Join(scratch, "execroot"), Argv: chk.Argv,
		Timeout: time.Duration(chk.TimeoutSeconds) * time.Second, Grace: 5 * time.Second,
		MaxStdout: 64 << 20, MaxStderr: 64 << 10,
	})
	if execRes.CleanupUnconfirmed || execRes.LeftoverDir != "" {
		return "", core.NewError("cleanup_unconfirmed", "既有检查 "+chk.ID+" 隔离校验后清理未确认；已保留隔离目录，未写入任何授权")
	}
	cleanup()
	if execRes.Canceled {
		return "", core.NewError("canceled", "既有检查 "+chk.ID+" 的隔离校验被取消；未写入任何授权")
	}
	if execRes.TimedOut {
		return "", core.NewError("timeout", "既有检查 "+chk.ID+" 的隔离校验超时；未写入任何授权")
	}
	if execRes.OutputLimit {
		return "", core.NewError("output_limit", "既有检查 "+chk.ID+" 的隔离校验输出超限；未写入任何授权")
	}
	if execRes.ProcessLeak {
		return "", core.NewError("process_leak", "既有检查 "+chk.ID+" 的隔离校验存在未回收子进程；未写入任何授权")
	}
	if execRes.MissingTool {
		return "", core.NewError("missing_tool", "既有检查 "+chk.ID+" 的命令未找到工具 "+chk.Argv[0]+"；请先安装或修正受信入口后重新运行 xmochi init（不会自动安装）")
	}
	if execRes.StartError != "" || !execRes.HasExit {
		return "", core.NewError("execution_error", "既有检查 "+chk.ID+" 的隔离校验无法启动或未正常退出；未写入任何授权")
	}
	rep, perr := a.b.ParseReportRaw(execRes.Stdout)
	if perr != nil {
		return "", core.NewError(perr.Code, "既有检查 "+chk.ID+" 的命令未输出有效 json-v1 报告："+perr.Message+"；未写入任何授权")
	}
	req := core.Requirements{
		Report: "json-v1", Required: chk.Required, TestsRequired: chk.Tests,
		Severity: chk.Severity, FindingExits: append([]int{}, chk.FindingExits...),
		Attachments: append([]core.AttachmentReq{}, chk.Attachments...),
		Metrics:     append([]core.MetricReq{}, chk.Metrics...), TimeoutSeconds: chk.TimeoutSeconds,
	}
	expected, _ := expectedObjects(chk, st.snap)
	if re := validateReport(rep, expected, req, chk, rep.Tool); re != nil {
		return "", core.NewError(re.Code, "既有检查 "+chk.ID+" 的 json-v1 报告未通过校验："+re.Message+"；未写入任何授权")
	}
	if re := validateChildExit(execRes.ExitCode, rep, req); re != nil {
		summary := safeTextSummary(execRes.Stderr, 200)
		if summary != "" {
			re.Message += "（" + summary + "）"
		}
		return "", core.NewError(re.Code, "既有检查 "+chk.ID+" 的隔离校验失败："+re.Message+"；未写入任何授权")
	}
	if strings.TrimSpace(rep.Tool) == "" {
		return "", core.NewError("invalid_report", "既有检查 "+chk.ID+" 的报告缺少 tool 标识；未写入任何授权")
	}
	return rep.Tool, nil
}
