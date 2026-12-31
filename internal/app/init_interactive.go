package app

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

// initInteractiveWriteHook is a package-internal test seam used to inject a
// failure before an individual write.
var initInteractiveWriteHook func(rel string) error

// initInteractiveAfterWriteHook is a package-internal test seam invoked right
// after a target file was replaced (for example to simulate an fsync error).
var initInteractiveAfterWriteHook func(rel string) error

// initInteractiveCommitCrashHook is a package-internal test seam invoked after
// a target write; returning true simulates an abrupt process stop without
// rollback so crash recovery can be exercised.
var initInteractiveCommitCrashHook func(rel string) bool

type interactiveAuthCheck struct {
	chk             core.Check
	description     string
	tool            string
	adapter         string
	ruleDigest      string
	profile         string
	toolIdentity    *core.ToolIdentity
	oldToolIdentity *core.ToolIdentity
	inputBinding    map[string]string
	oldInputBinding map[string]string
	existing        bool
	isNew           bool
	needsProbe      bool
	updateBinding   bool
	goFormat        bool
	fileCount       int
	goFiles         []string
	missingToolCode string
	missingToolMsg  string
}

type interactiveInitState struct {
	root    string
	project string
	snap    *core.Snapshot
	snapDig string
	plan    *initPlan

	cfgRaw      []byte
	cfgPres     bool
	cfgMode     os.FileMode
	trRaw       []byte
	trPres      bool
	trMode      os.FileMode
	regRaw      []byte
	regPres     bool
	regErr      error
	regRel      string
	regProducer string
	regMode     os.FileMode

	existingTrust *core.TrustFile
	existingReg   *core.Registration
	desiredTrust  *core.TrustFile
	desiredReg    *core.Registration
	trustBytes    []byte
	regBytes      []byte
	authChecks    []interactiveAuthCheck
	missingTools  []string
	needsProbe    bool

	writeConfig bool
	writeTrust  bool
	writeReg    bool

	preStateDigest string
	envDigest      string
}

func interactiveSnapshotDigest(snap *core.Snapshot) string {
	if snap == nil {
		return "no-snapshot"
	}
	paths := make([]string, 0, len(snap.Files))
	for p := range snap.Files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var b bytes.Buffer
	for _, p := range paths {
		f := snap.Files[p]
		b.WriteString("f\x00")
		b.WriteString(p)
		b.WriteByte(0)
		b.WriteString(f.Mode)
		b.WriteByte(0)
		b.WriteString(f.Digest)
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
	cp.ToolIdentity = cloneToolIdentity(tc.ToolIdentity)
	cp.InputBinding = cloneInputBinding(tc.InputBinding)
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
	if reg.Schema == 0 {
		reg.Schema = 1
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
	return a.buildInteractiveInitStateMode(root, projectID, snap, probedTools, true)
}

func (a *App) buildInteractiveInitStateMode(root, projectID string, snap *core.Snapshot, probedTools map[string]string, allowGoFormat bool) (*interactiveInitState, *core.Error) {
	cfg, cfgRaw, cfgPres, err := a.b.ReadConfig(root)
	if err != nil {
		return nil, core.NewError(errCode(err), err.Error())
	}
	plan, xe := a.buildInitPlanMode(root, cfg, cfgRaw, cfgPres, projectID, allowGoFormat, snap)
	if xe != nil {
		return nil, xe
	}
	var cfgMode os.FileMode
	if cfgPres {
		m, present, merr := a.b.StatWorkspaceFileMode(root, ".xmochi/project.json")
		if merr != nil {
			return nil, core.NewError("untrusted_source", "无法读取项目配置权限: "+merr.Error())
		}
		if present {
			cfgMode = m
		} else {
			cfgPres = false
		}
	}
	st := &interactiveInitState{
		root: root, project: projectID, snap: snap, snapDig: interactiveSnapshotDigest(snap), plan: plan,
		cfgRaw: cfgRaw, cfgPres: cfgPres, cfgMode: cfgMode,
	}
	if cfgPres {
		normExisting, merr := marshalConfigApp(cfg)
		st.writeConfig = merr != nil || string(normExisting) != string(plan.desiredBytes)
	} else {
		st.writeConfig = true
	}

	trust, trRaw, trPres, terr := a.b.ReadTrust()
	if terr != nil {
		return nil, core.NewError(errCode(terr), terr.Error())
	}
	if trust == nil {
		trust = &core.TrustFile{Schema: 1, Projects: map[string]core.TrustProject{}}
	}
	st.trRaw, st.trPres = trRaw, trPres
	if trPres {
		m, present, merr := a.b.StatStateFileMode("trust.json")
		if merr != nil {
			return nil, core.NewError("untrusted_source", "无法读取 trust.json 权限: "+merr.Error())
		}
		if present {
			st.trMode = m
		} else {
			st.trPres = false
		}
	}
	st.existingTrust = cloneTrustFile(trust)

	desiredTrust := cloneTrustFile(trust)
	baseTP, hasTP := trust.Projects[projectID]
	if hasTP && canonicalPath(baseTP.Root) != canonicalPath(root) {
		return nil, core.NewError("trust_root_conflict", "trust.json 中项目 "+projectID+" 的 root 与当前项目根不一致；拒绝覆盖已有信任，请由维护者核对工作区外 trust.json")
	}
	var tp core.TrustProject
	if hasTP {
		tp = desiredTrust.Projects[projectID]
		if tp.Checks == nil {
			tp.Checks = map[string]core.TrustCheck{}
		}
	} else {
		tp = core.TrustProject{Root: canonicalPath(root), Profile: "xmochi-local-v1", Producer: "local-runner", IdentityVersion: "1", Checks: map[string]core.TrustCheck{}}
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
		curTI, tiErr := a.b.ResolveToolIdentity(root, chk.Argv[0])
		var binding map[string]string
		if tiErr == nil {
			var bErr *core.Error
			binding, bErr = buildCheckInputBinding(snap, chk)
			if bErr != nil {
				return nil, bErr
			}
		}
		if tc, exists := tp.Checks[chk.ID]; exists {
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
				toolIdentity: curTI, inputBinding: binding,
				oldToolIdentity: cloneToolIdentity(tc.ToolIdentity), oldInputBinding: cloneInputBinding(tc.InputBinding),
			}
			if report == core.GoFormatReport {
				ac.description = "Go 格式检查（gofmt -l，既有授权）"
			}
			files, _ := expectedObjects(chk, snap)
			ac.goFiles, ac.fileCount = files, len(files)
			if tiErr != nil {
				ac.missingToolCode = tiErr.Code
				ac.missingToolMsg = tiErr.Message
				st.missingTools = append(st.missingTools, chk.Argv[0])
				st.authChecks = append(st.authChecks, ac)
				continue
			}
			// Only add/update binding fields that the reviewed trust entry
			// already carries; old trust without these fields stays compatible.
			newTC := cloneTrustCheck(tc)
			changed := false
			if tc.ToolIdentity != nil && !toolIdentityEqual(tc.ToolIdentity, curTI) {
				newTC.ToolIdentity = cloneToolIdentity(curTI)
				changed = true
				ac.existing = false
				ac.updateBinding = true
			}
			if tc.InputBinding != nil && !reflect.DeepEqual(tc.InputBinding, binding) {
				newTC.InputBinding = cloneInputBinding(binding)
				changed = true
				ac.existing = false
				ac.updateBinding = true
			}
			if changed {
				tp.Checks[chk.ID] = newTC
				ac.description += "（重新审阅工具/输入绑定）"
			}
			st.authChecks = append(st.authChecks, ac)
			continue
		}
		// New authorization check not present in trust yet.
		ac := interactiveAuthCheck{
			chk: chk, adapter: "json@1", ruleDigest: "", profile: tp.Profile,
			isNew: true, goFormat: report == core.GoFormatReport,
			toolIdentity: curTI, inputBinding: binding,
		}
		switch report {
		case core.GoFormatReport:
			ac.description = "Go 格式检查（gofmt -l）"
			ac.tool = core.GoFormatTool
			ac.adapter = core.GoFormatAdapter
			ac.ruleDigest = core.GoFormatRuleDigest()
			tc := core.TrustCheck{
				Argv: append([]string{}, chk.Argv...), Tool: core.GoFormatTool, Adapter: core.GoFormatAdapter,
				RuleDigest: core.GoFormatRuleDigest(), Scope: append([]string{}, chk.Scope...),
				ToolIdentity: cloneToolIdentity(curTI), InputBinding: cloneInputBinding(binding),
			}
			if tiErr != nil {
				ac.missingToolCode = tiErr.Code
				ac.missingToolMsg = tiErr.Message
				st.missingTools = append(st.missingTools, chk.Argv[0])
				st.authChecks = append(st.authChecks, ac)
				continue
			}
			tp.Checks[chk.ID] = tc
			rc := resolveCheckPolicy(root, plan.Desired, &tp, chk, snap)
			if rc.AuthCode != "" || !rc.HasTrusted {
				return nil, core.NewError("untrusted_command", "生成的 Go 格式检查授权未通过校验："+rc.AuthCode)
			}
			files, _ := expectedObjects(chk, snap)
			ac.goFiles, ac.fileCount = files, len(files)
			st.authChecks = append(st.authChecks, ac)
		case "json-v1":
			ac.description = "既有 json-v1 检查（受信命令输出 json-v1 报告）"
			if tiErr != nil {
				ac.missingToolCode = tiErr.Code
				ac.missingToolMsg = tiErr.Message
				st.missingTools = append(st.missingTools, chk.Argv[0])
				st.authChecks = append(st.authChecks, ac)
				continue
			}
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
			ac.ruleDigest = ruleDigest
			expected, _ := expectedObjects(chk, snap)
			if len(expected) == 0 && !chk.ProjectMetric {
				return nil, core.NewError("no_applicable_objects", "检查 "+chk.ID+" 的 scope 内没有可检查文件，无法验证并授权既有 json-v1 命令")
			}
			ac.fileCount = len(expected)
			tool := ""
			if probedTools != nil {
				tool = probedTools[chk.ID]
			}
			if tool == "" {
				ac.needsProbe = true
				st.needsProbe = true
			} else {
				ac.tool = tool
				pm := chk.ProjectMetric
				tc := core.TrustCheck{
					Argv: append([]string{}, chk.Argv...), Tool: tool, Adapter: "json@1", RuleDigest: ruleDigest,
					Scope: append([]string{}, chk.Scope...), ProjectMetric: &pm,
					ToolIdentity: cloneToolIdentity(curTI), InputBinding: cloneInputBinding(binding),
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

	// Only build/update trust or registry when there is something reviewed to
	// authorize or update. Skeleton-only plans never touch trust/registry.
	if len(st.authChecks) > 0 && len(st.missingTools) == 0 {
		if tp.Producer != "" {
			if !SafeProducer(tp.Producer) {
				return nil, core.NewError("registration_conflict", "trust.json 中的 producer 不是安全路径段；保留原状态，请维护者修复")
			}
			st.regProducer = tp.Producer
			st.regRel = filepath.ToSlash(filepath.Join("registry", projectID, tp.Producer+".json"))
			reg, regRaw, regPres, regErr := a.b.ReadTrustedRegistration(projectID, tp.Producer)
			st.regRaw, st.regPres, st.regErr = regRaw, regPres, regErr
			if regErr != nil && !regPres {
				return nil, core.NewError("registration_conflict", "读取生产者登记失败（"+errCode(regErr)+"）；保留原状态，请维护者修复")
			}
			if regPres {
				m, present, merr := a.b.StatStateFileMode(st.regRel)
				if merr != nil {
					return nil, core.NewError("untrusted_source", "无法读取生产者登记权限: "+merr.Error())
				}
				if present {
					st.regMode = m
				}
			}
			if regPres && (regErr != nil || reg == nil) {
				return nil, core.NewError("registration_conflict", "生产者登记 "+st.regRel+" 损坏或无法解析；保留原状态，请维护者修复后再运行 xmochi init（不自动重建）")
			}
			if reg != nil {
				if reg.Project != projectID || reg.Producer != tp.Producer {
					return nil, core.NewError("registration_conflict", "生产者登记 "+st.regRel+" 内部身份与项目/生产者不匹配；保留原状态，请维护者修复")
				}
				if !reg.Enabled {
					return nil, core.NewError("registration_disabled", "生产者登记 "+st.regRel+" 已禁用；不自动重新启用，请由维护者处理并保留现有登记")
				}
				if reg.Profile != tp.Profile {
					return nil, core.NewError("registration_conflict", "生产者登记 "+st.regRel+" 的 profile 与 trust.json 不一致（登记="+reg.Profile+"，信任="+tp.Profile+"）；不重置 profile，请维护者处理")
				}
				if reg.Generation <= 0 || reg.MaxAgeSeconds <= 0 {
					return nil, core.NewError("registration_conflict", "生产者登记 "+st.regRel+" 缺少有效 generation/maxAgeSeconds；保留原状态，请维护者处理")
				}
				st.existingReg = reg
				checkSet := map[string]bool{}
				for _, id := range reg.Checks {
					checkSet[id] = true
				}
				for _, ac := range st.authChecks {
					checkSet[ac.chk.ID] = true
				}
				checks := make([]string, 0, len(checkSet))
				for id := range checkSet {
					checks = append(checks, id)
				}
				sort.Strings(checks)
				st.desiredReg = &core.Registration{
					Schema: 1, Project: projectID, Producer: tp.Producer, Generation: reg.Generation,
					Enabled: true, Checks: checks, Profile: reg.Profile, MaxAgeSeconds: reg.MaxAgeSeconds,
					RevokedRuns: append([]string{}, reg.RevokedRuns...),
				}
			} else {
				checks := []string{}
				for _, ac := range st.authChecks {
					checks = append(checks, ac.chk.ID)
				}
				sort.Strings(checks)
				maxGen, historyRuns, herr := a.b.ReadSealedReceiptHistory(projectID, tp.Producer)
				if herr != nil {
					return nil, core.NewError("registration_conflict", "无法读取生产者 "+tp.Producer+" 的历史封存回执以证明可安全重建登记（"+errCode(herr)+"）；保留原状态，请由维护者处理后再运行 xmochi init（不自动重建）")
				}
				gen := 1
				revoked := []string{}
				if len(historyRuns) > 0 {
					gen = maxGen + 1
					if gen < 2 {
						gen = 2
					}
					revoked = append([]string{}, historyRuns...)
				}
				st.desiredReg = &core.Registration{
					Schema: 1, Project: projectID, Producer: tp.Producer, Generation: gen,
					Enabled: true, Checks: checks, Profile: tp.Profile, MaxAgeSeconds: 3600,
					RevokedRuns: revoked,
				}
			}
		}
		st.writeTrust = st.needsProbe || !st.trPres || !reflect.DeepEqual(trust, desiredTrust)
		st.writeReg = st.desiredReg != nil && (!st.regPres || st.regErr != nil || st.existingReg == nil || !reflect.DeepEqual(st.existingReg, st.desiredReg))
	} else {
		st.desiredTrust = nil
		st.desiredReg = nil
		st.writeTrust = false
		st.writeReg = false
	}
	if len(st.missingTools) == 0 && !st.needsProbe && len(st.authChecks) > 0 {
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
	st.envDigest = jsonForInitDigest(
		root, projectID, st.snapDig,
		stringBool(st.cfgPres), fmt.Sprintf("%04o", st.cfgMode), string(st.cfgRaw),
		stringBool(st.trPres), fmt.Sprintf("%04o", st.trMode), string(st.trRaw),
	)
	var authParts []string
	for _, ac := range st.authChecks {
		authParts = append(authParts, ac.chk.ID+"|"+toolIdentityDigest(ac.toolIdentity)+"|"+inputBindingDigest(ac.inputBinding)+"|"+ac.missingToolCode+"|"+ac.adapter)
	}
	sort.Strings(authParts)
	st.preStateDigest = jsonForInitDigest(
		root, projectID, st.plan.digest, st.snapDig,
		stringBool(st.cfgPres), fmt.Sprintf("%04o", st.cfgMode), string(st.cfgRaw),
		stringBool(st.trPres), fmt.Sprintf("%04o", st.trMode), string(st.trRaw),
		stringBool(st.regPres), st.regRel, fmt.Sprintf("%04o", st.regMode), string(st.regRaw),
		strings.Join(authParts, ";"),
	)
	return st, nil
}

func stringBool(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

func readConfirmationChoice(r io.Reader, cancel <-chan struct{}) (string, bool, error) {
	return readConfirmationChoiceBuffered(bufio.NewReader(r), cancel)
}

func readConfirmationChoiceBuffered(br *bufio.Reader, cancel <-chan struct{}) (string, bool, error) {
	type res struct {
		line string
		err  error
	}
	ch := make(chan res, 1)
	go func() {
		line, err := br.ReadString('\n')
		ch <- res{line: line, err: err}
	}()
	select {
	case <-cancel:
		return "", true, nil
	case got := <-ch:
		if got.err != nil {
			return "", false, got.err
		}
		ans := strings.ToLower(strings.TrimSpace(got.line))
		switch ans {
		case "y", "yes":
			return "yes", false, nil
		case "s", "skeleton", "骨架":
			return "skeleton", false, nil
		case "v", "view", "查看":
			return "view", false, nil
		default:
			return "no", false, nil
		}
	}
}

func readConfirmation(r io.Reader, cancel <-chan struct{}) (bool, bool, error) {
	choice, canceled, err := readConfirmationChoice(r, cancel)
	return choice == "yes", canceled, err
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

func printMissingInteractiveTools(out io.Writer, tools []string, checks []interactiveAuthCheck) int {
	code := "missing_tool"
	for _, ac := range checks {
		if ac.missingToolCode == "untrusted_command" {
			code = "untrusted_command"
			break
		}
	}
	fmt.Fprintf(out, "%s: 无法解析或缺少受信工具（%s）\n", code, strings.Join(sortedUniqueStringsCopy(tools), ", "))
	for _, ac := range checks {
		if ac.missingToolMsg != "" {
			fmt.Fprintf(out, "  %s: %s\n", ac.chk.ID, ac.missingToolMsg)
		}
	}
	fmt.Fprintln(out, "下一步：安装对应工具并确保其可在 PATH 中执行（不会自动安装或下载），然后重新运行 xmochi init；已有授权和配置保持不变，未写入任何项目或授权文件，也未执行工具。")
	return 2
}

func formatToolIdentity(ti *core.ToolIdentity) string {
	if ti == nil {
		return "（未绑定）"
	}
	return fmt.Sprintf("path=%s real=%s mode=%04o size=%d mtime=%d dev=%s ino=%s sha256=%s",
		ti.Path, ti.RealPath, ti.Mode, ti.Size, ti.ModTimeNanos, ti.Dev, ti.Ino, ti.Digest)
}

func formatManifestCounts(counts map[string]int) string {
	if len(counts) == 0 {
		return "未发现可识别的项目清单"
	}
	order := []string{
		"pom.xml", "build.gradle", "build.gradle.kts", "package.json",
		"go.mod", "pyproject.toml", "requirements.txt", "Cargo.toml", "composer.json",
	}
	parts := []string{}
	seen := map[string]bool{}
	for _, name := range order {
		if counts[name] > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", name, counts[name]))
			seen[name] = true
		}
	}
	extra := []string{}
	for name := range counts {
		if !seen[name] && counts[name] > 0 {
			extra = append(extra, name)
		}
	}
	sort.Strings(extra)
	for _, name := range extra {
		parts = append(parts, fmt.Sprintf("%s %d", name, counts[name]))
	}
	if len(parts) == 0 {
		return "未发现可识别的项目清单"
	}
	return strings.Join(parts, ", ")
}

func (a *App) printInteractiveInitState(st *interactiveInitState, out io.Writer) {
	a.printInteractiveInitStateMode(st, out, false)
}

func (a *App) printInteractiveInitStateCompact(st *interactiveInitState, out io.Writer) {
	a.printInteractiveInitStateMode(st, out, true)
}

type initPlanLineGroup struct {
	kind     string
	action   string
	required bool
	reason   string
	next     string
	items    []string
}

func writeInitPlanLines(out io.Writer, kind string, entries []core.InitChange, collapseRepeated bool) {
	if !collapseRepeated {
		for _, c := range entries {
			fmt.Fprintf(out, "  %s %s/%s [%s] required=%v: %s; next: %s\n", kind, c.Module, c.ID, c.Action, c.Required, c.Reason, c.Next)
		}
		return
	}
	groups := []*initPlanLineGroup{}
	byKey := map[string]*initPlanLineGroup{}
	for _, c := range entries {
		key := fmt.Sprintf("%s\x00%t\x00%s\x00%s", c.Action, c.Required, c.Reason, c.Next)
		g := byKey[key]
		if g == nil {
			g = &initPlanLineGroup{kind: kind, action: c.Action, required: c.Required, reason: c.Reason, next: c.Next}
			byKey[key] = g
			groups = append(groups, g)
		}
		g.items = append(g.items, c.Module+"/"+c.ID)
	}
	for _, g := range groups {
		if len(g.items) == 1 {
			fmt.Fprintf(out, "  %s %s [%s] required=%v: %s; next: %s\n", g.kind, g.items[0], g.action, g.required, g.reason, g.next)
			continue
		}
		show := g.items
		suffix := ""
		if len(show) > 4 {
			show = show[:4]
			suffix = fmt.Sprintf(" 等 %d 项", len(g.items))
		}
		fmt.Fprintf(out, "  %s [%s] required=%v x%d: %s; 涉及: %s%s; next: %s\n", g.kind, g.action, g.required, len(g.items), g.reason, strings.Join(show, ", "), suffix, g.next)
	}
}

func (a *App) printInteractiveInitStateMode(st *interactiveInitState, out io.Writer, collapseRepeated bool) {
	fmt.Fprintf(out, "xMochi init — 交互式项目接入引导\n")
	fmt.Fprintf(out, "项目: %s\n", st.project)
	fmt.Fprintf(out, "根目录: %s\n", canonicalPath(st.root))
	fmt.Fprintf(out, "配置文件: %s (%s)\n", filepath.Join(canonicalPath(st.root), ".xmochi", "project.json"), initWriteStatus(st.cfgPres, st.writeConfig))
	if st.desiredTrust != nil {
		fmt.Fprintf(out, "信任文件: %s (%s)\n", filepath.Join(a.b.StatePath(), "trust.json"), initWriteStatus(st.trPres, st.writeTrust))
	} else {
		fmt.Fprintf(out, "信任文件: 不需要写入\n")
	}
	if st.desiredReg != nil {
		fmt.Fprintf(out, "登记文件: %s (%s)\n", filepath.Join(a.b.StatePath(), filepath.FromSlash(st.regRel)), initWriteStatus(st.regPres && st.regErr == nil, st.writeReg))
	} else {
		fmt.Fprintf(out, "登记文件: 不需要写入\n")
	}
	fmt.Fprintln(out, "计划变更与缺口:")
	writeInitPlanLines(out, "change", st.plan.Changes, collapseRepeated)
	writeInitPlanLines(out, "gap", st.plan.Gaps, collapseRepeated)
	if len(st.plan.Changes) == 0 && len(st.plan.Gaps) == 0 {
		fmt.Fprintln(out, "  配置与现有内容一致，无需改写")
	}
	for _, mod := range st.plan.goFormatSkipped {
		fmt.Fprintf(out, "  Go 格式检查: 模块 %s 的 scope 内没有 .go 文件，无适用 Go 格式检查；未生成 root-gofmt（不授权、不执行）\n", mod)
	}
	if collapseRepeated {
		if line := ToolHintCompactLine(st.plan.toolHints); line != "" {
			fmt.Fprintln(out, line)
		}
	} else {
		for _, line := range ToolHintDetailLines(st.plan.toolHints) {
			fmt.Fprintln(out, line)
		}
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
			fmt.Fprintf(out, "本项目受信项目字段: root=%s producer=%s profile=%s identityVersion=%s\n", tp.Root, tp.Producer, tp.Profile, tp.IdentityVersion)
			oldChecks := []string{}
			if oldTP, ok := st.existingTrust.Projects[st.project]; ok {
				for id := range oldTP.Checks {
					oldChecks = append(oldChecks, id)
				}
			}
			newChecks := []string{}
			for id := range tp.Checks {
				newChecks = append(newChecks, id)
			}
			sort.Strings(oldChecks)
			sort.Strings(newChecks)
			fmt.Fprintf(out, "trust.checks 变更: 旧=%s -> 新=%s（只新增/更新下方审阅项，其他既有授权保留）\n", jsonArgvString(oldChecks), jsonArgvString(newChecks))
		}
		if st.existingReg != nil && st.desiredReg != nil {
			fmt.Fprintf(out, "registry 变更: enabled %v -> %v；profile %s -> %s；generation %d -> %d；revokedRuns %d 条（保留 %s）；checks %s -> %s\n",
				st.existingReg.Enabled, st.desiredReg.Enabled, st.existingReg.Profile, st.desiredReg.Profile,
				st.existingReg.Generation, st.desiredReg.Generation, len(st.existingReg.RevokedRuns), jsonArgvString(st.existingReg.RevokedRuns),
				jsonArgvString(st.existingReg.Checks), jsonArgvString(st.desiredReg.Checks))
		} else if st.desiredReg != nil {
			fmt.Fprintf(out, "registry 变更: 新建 enabled=true profile=%s generation=%d revokedRuns=%s checks=%s\n", st.desiredReg.Profile, st.desiredReg.Generation, jsonArgvString(st.desiredReg.RevokedRuns), jsonArgvString(st.desiredReg.Checks))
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
		} else if ac.updateBinding {
			status = "重新审阅工具/输入绑定"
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
		if ac.oldToolIdentity != nil && !toolIdentityEqual(ac.oldToolIdentity, ac.toolIdentity) {
			fmt.Fprintf(out, "  工具身份变更: 旧=%s -> 新=%s\n", formatToolIdentity(ac.oldToolIdentity), formatToolIdentity(ac.toolIdentity))
		} else {
			fmt.Fprintf(out, "  实际执行工具身份: %s\n", formatToolIdentity(ac.toolIdentity))
		}
		if ac.oldInputBinding != nil && !reflect.DeepEqual(ac.oldInputBinding, ac.inputBinding) {
			fmt.Fprintf(out, "  输入绑定变更: 旧=%s -> 新=%s\n", jsonArgvString(ac.oldInputBinding), jsonArgvString(ac.inputBinding))
		} else if len(ac.inputBinding) > 0 {
			fmt.Fprintf(out, "  输入绑定(内容+模式): %s\n", jsonArgvString(ac.inputBinding))
		}
		if ac.goFormat {
			fmt.Fprintf(out, "  文件类别: 仅检查 scope 内实际 Go 文件（%d 个）；不覆盖非 Go 文件，不检查测试/覆盖率\n", ac.fileCount)
			if len(ac.goFiles) > 0 && len(ac.goFiles) <= 12 {
				fmt.Fprintf(out, "  Go 文件: %s\n", jsonArgvString(ac.goFiles))
			}
		} else {
			fmt.Fprintf(out, "  文件类别: scope 内文件 %d 个；探测范围与依据=该 scope 内全部文件由命令的 json-v1 covered 声明覆盖\n", ac.fileCount)
		}
	}
	fmt.Fprintln(out, "\n授权含义与边界:")
	fmt.Fprintln(out, "  - 确认后仅写入上述项目配置（如需要）与工作区外受保护状态目录中的 trust/registry（权限受限、防符号链接、原子替换、事务日志可恢复并校验）。")
	if a.hasActiveSonarAutoAuthorization(st.project) {
		fmt.Fprintln(out, "  - 注意：本机已有有效的 Sonar 自动上传授权记录；本次本地信任/登记更新后，后续普通 check 可能继续按该既有记录自动上传（不会在 init 中上传，也不会由 init 新建/修改 Sonar 授权）。")
	}
	fmt.Fprintln(out, "  - 将运行: 仅以上列出的受信命令（Go 格式检查显式传入实际 .go 文件；既有 json-v1 检查按其配置）。")
	fmt.Fprintln(out, "  - 探测隔离边界：探测仅在快照副本、隔离环境变量与独立进程组内运行，不是文件系统/网络沙箱；命令自身仍可能读写宿主路径或联网，请确认命令可信。")
	fmt.Fprintln(out, "  - 取消方式：确认前 Ctrl-C 直接取消；确认后探测期间 Ctrl-C 会取消并回收受信进程树和快照临时目录，未写入授权。")
	fmt.Fprintln(out, "  - 不会运行: 未列出的发现脚本；不会自动安装工具、不会由 init 联网下载 Go 模块/依赖、不会由 init 上传项目内容或凭据；不改动 Sonar 或 Worktree 授权。")
	fmt.Fprintln(out, "  - Go 格式检查只检查 Go 文件格式，不代表测试通过或覆盖率；已有必检、测试、覆盖率与 json-v1 检查保持不变。")
	if len(st.missingTools) > 0 {
		fmt.Fprintf(out, "\n缺少工具: %s；请先安装并确保其在 PATH 中可执行（不会自动安装），然后重新运行 xmochi init。\n", strings.Join(sortedUniqueStringsCopy(st.missingTools), ", "))
	}
}

func (a *App) hasActiveSonarAutoAuthorization(project string) bool {
	rec, err := a.b.ReadAutoAuthorization(project)
	if err != nil || rec == nil || !rec.Enabled {
		return false
	}
	return rec.Revision > 0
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

// compareReviewedSnapshotForProbe verifies that the Git-aware snapshot used
// for probe execution matches the static contents/modes/scope that the user
// reviewed before confirming. Any difference aborts before executing a probe
// or authorizing unreviewed bytes.
func compareReviewedSnapshotForProbe(st *interactiveInitState, execSnap *core.Snapshot) *core.Error {
	if st == nil || execSnap == nil {
		return core.NewError("plan_mismatch", "实际探测快照缺失，无法对照确认的静态内容")
	}
	for _, ac := range st.authChecks {
		if !ac.needsProbe {
			continue
		}
		bindingExec, xe := buildCheckInputBinding(execSnap, ac.chk)
		if xe != nil {
			return core.NewError("plan_mismatch", "实际 Git 感知快照中的检查 "+ac.chk.ID+" 输入缺失或不安全（"+xe.Code+"）；与确认的静态内容/模式不一致")
		}
		if !reflect.DeepEqual(bindingExec, ac.inputBinding) {
			return core.NewError("plan_mismatch", "实际 Git 感知快照中的检查 "+ac.chk.ID+" 输入内容、模式或入口范围与确认的静态审阅不一致")
		}
		staticExp, _ := expectedObjects(ac.chk, st.snap)
		execExp, _ := expectedObjects(ac.chk, execSnap)
		if !equalSortedStringSets(staticExp, execExp) {
			return core.NewError("plan_mismatch", "实际 Git 感知快照中检查 "+ac.chk.ID+" 的对象范围与确认的静态审阅不一致")
		}
		for _, rel := range staticExp {
			sf := st.snap.Files[rel]
			ef := execSnap.Files[rel]
			if sf == nil || ef == nil || sf.Mode != ef.Mode || sf.Digest != ef.Digest {
				return core.NewError("plan_mismatch", "实际 Git 感知快照中检查 "+ac.chk.ID+" 的文件 "+rel+" 内容或模式与确认的静态审阅不一致")
			}
		}
		if len(ac.chk.Argv) > 0 {
			if clean, rel := workspaceRelativeEntry(ac.chk.Argv[0]); rel {
				sf := st.snap.Files[clean]
				ef := execSnap.Files[clean]
				if sf == nil || ef == nil || sf.Mode != ef.Mode || sf.Digest != ef.Digest {
					return core.NewError("plan_mismatch", "实际 Git 感知快照中的相对入口脚本 "+clean+" 与确认的静态审阅不一致")
				}
			}
		}
	}
	return nil
}

func (a *App) probeExistingJSONCheck(st *interactiveInitState, ac interactiveAuthCheck, execSnap *core.Snapshot, cancel <-chan struct{}) (string, *core.Error) {
	chk := ac.chk
	if cancel != nil {
		select {
		case <-cancel:
			return "", core.NewError("canceled", "既有检查 "+chk.ID+" 的隔离校验已取消；未写入任何授权")
		default:
		}
	}
	rcCheck := &resolvedCheck{Argv: chk.Argv, ToolIdentity: ac.toolIdentity, InputBinding: ac.inputBinding}
	if code, next := a.verifySnapshotToolAndBinding(execSnap, st.root, &checkEntry{currentTool: ac.toolIdentity}, rcCheck, true); code != "" {
		return "", core.NewError(code, next+"；未写入任何授权")
	}
	scratch, serr := a.b.CreateScratchDir("init-probe-" + safePrefix(chk.ID))
	if serr != nil {
		return "", core.NewError("state_error", "无法创建隔离校验目录："+serr.Error())
	}
	cleanupErr := error(nil)
	cleanup := func() {
		if cerr := a.b.CleanupDir(scratch); cerr != nil {
			cleanupErr = cerr
		}
	}
	workdir := filepath.Join(scratch, "work")
	if merr := a.b.Materialize(execSnap, workdir); merr != nil {
		cleanup()
		if cleanupErr != nil {
			return "", core.NewError("cleanup_unconfirmed", "物化/清理隔离校验目录失败："+cleanupErr.Error()+"；未写入任何授权")
		}
		return "", core.NewError("snapshot_error", "无法物化隔离快照："+merr.Error())
	}
	execPath, expectedID, lcode, lnext := a.resolveLaunchExecutable(execSnap, workdir, st.root, &checkEntry{currentTool: ac.toolIdentity}, rcCheck, true)
	if lcode != "" {
		cleanup()
		if cleanupErr != nil {
			return "", core.NewError("cleanup_unconfirmed", "清理隔离校验目录失败："+cleanupErr.Error()+"；未写入任何授权")
		}
		return "", core.NewError(lcode, lnext+"；未写入任何授权")
	}
	execRes := a.b.RunProcessExec(core.ExecSpec{
		Dir: workdir, ScratchRoot: filepath.Join(scratch, "execroot"), Argv: chk.Argv,
		Timeout: time.Duration(chk.TimeoutSeconds) * time.Second, Grace: 5 * time.Second,
		MaxStdout: 64 << 20, MaxStderr: 64 << 10, Cancel: cancel,
		Executable: execPath, ExpectedIdentity: expectedID,
	})
	if execRes.CleanupUnconfirmed || execRes.LeftoverDir != "" {
		cleanup()
		return "", core.NewError("cleanup_unconfirmed", "既有检查 "+chk.ID+" 隔离校验后清理未确认；未写入任何授权")
	}
	var probeErr *core.Error
	var reportTool string
	if execRes.Canceled {
		probeErr = core.NewError("canceled", "既有检查 "+chk.ID+" 的隔离校验被取消；未写入任何授权")
	} else if execRes.TimedOut {
		probeErr = core.NewError("timeout", "既有检查 "+chk.ID+" 的隔离校验超时；未写入任何授权")
	} else if execRes.OutputLimit {
		probeErr = core.NewError("output_limit", "既有检查 "+chk.ID+" 的隔离校验输出超限；未写入任何授权")
	} else if execRes.ProcessLeak {
		probeErr = core.NewError("process_leak", "既有检查 "+chk.ID+" 的隔离校验存在未回收子进程；未写入任何授权")
	} else if execRes.MissingTool {
		probeErr = core.NewError("missing_tool", "既有检查 "+chk.ID+" 的命令未找到工具 "+chk.Argv[0]+"；请先安装或修正受信入口后重新运行 xmochi init（不会自动安装）")
	} else if execRes.StartError != "" || !execRes.HasExit {
		code := "execution_error"
		if strings.Contains(execRes.StartError, "untrusted") {
			code = "untrusted_command"
		}
		probeErr = core.NewError(code, "既有检查 "+chk.ID+" 的隔离校验无法启动或未正常退出；未写入任何授权")
	} else {
		rep, perr := a.b.ParseReportRaw(execRes.Stdout)
		if perr != nil {
			probeErr = core.NewError(perr.Code, "既有检查 "+chk.ID+" 的命令未输出有效 json-v1 报告："+perr.Message+"；未写入任何授权")
		} else {
			req := core.Requirements{
				Report: "json-v1", Required: chk.Required, TestsRequired: chk.Tests,
				Severity: chk.Severity, FindingExits: append([]int{}, chk.FindingExits...),
				Attachments: append([]core.AttachmentReq{}, chk.Attachments...),
				Metrics:     append([]core.MetricReq{}, chk.Metrics...), TimeoutSeconds: chk.TimeoutSeconds,
			}
			expected, _ := expectedObjects(chk, execSnap)
			if re := validateReport(rep, expected, req, chk, rep.Tool); re != nil {
				probeErr = core.NewError(re.Code, "既有检查 "+chk.ID+" 的 json-v1 报告未通过校验："+re.Message+"；未写入任何授权")
			} else if re := validateChildExit(execRes.ExitCode, rep, req); re != nil {
				summary := safeTextSummary(execRes.Stderr, 200)
				if summary != "" {
					re.Message += "（" + summary + "）"
				}
				probeErr = core.NewError(re.Code, "既有检查 "+chk.ID+" 的隔离校验失败："+re.Message+"；未写入任何授权")
			} else if strings.TrimSpace(rep.Tool) == "" {
				probeErr = core.NewError("invalid_report", "既有检查 "+chk.ID+" 的报告缺少 tool 标识；未写入任何授权")
			} else {
				attachments, attErr := a.collectProbeAttachments(workdir, req.Attachments)
				if attErr != nil {
					probeErr = core.NewError(attErr.Code, "既有检查 "+chk.ID+" 的必需附件校验失败："+attErr.Message+"；未写入任何授权")
				} else {
					_ = attachments
					fin := finalizeEvidence(rep, req, chk, "1", nil, "", false)
					if fin.IncompleteReason != "" {
						probeErr = core.NewError(fin.IncompleteReason, "既有检查 "+chk.ID+" 的报告结果未满足受信要求（"+fin.IncompleteReason+"）；未写入任何授权")
					} else {
						reportTool = rep.Tool
					}
				}
			}
		}
	}
	cleanup()
	if cleanupErr != nil {
		return "", core.NewError("cleanup_unconfirmed", "既有检查 "+chk.ID+" 隔离校验临时目录清理失败（"+cleanupErr.Error()+"）；未写入任何授权")
	}
	if probeErr != nil {
		return "", probeErr
	}
	if code, next := a.verifySnapshotToolAndBinding(execSnap, st.root, &checkEntry{currentTool: ac.toolIdentity}, rcCheck, true); code != "" {
		return "", core.NewError(code, next+"；探测期间工具/输入发生变化，未写入任何授权")
	}
	return reportTool, nil
}

func (a *App) collectProbeAttachments(workdir string, reqs []core.AttachmentReq) (map[string][]byte, *core.Error) {
	out := map[string][]byte{}
	seen := map[string]bool{}
	for _, att := range reqs {
		if seen[att.Name] {
			if att.Kind != "" {
				return nil, core.NewError("invalid_requirements", "附件文件名重复: "+att.Name)
			}
		}
		seen[att.Name] = true
		data, ok := a.b.ReadWorkFile(workdir, att.Name)
		if !ok {
			return nil, core.NewError("missing_attachment", "缺少必需附件: "+att.Name)
		}
		out[att.Name] = data
	}
	return out, nil
}
