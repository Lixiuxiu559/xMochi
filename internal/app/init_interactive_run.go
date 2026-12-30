package app

import (
	"bytes"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func (a *App) interactiveProjectID(root string, req InitRequest) (string, *core.Error) {
	if req.ProjectSet {
		if req.ProjectID == "" || !isSafeProjectID(req.ProjectID) {
			return "", core.NewError("invalid_project", "project id 非法或为空")
		}
	}
	cfg, _, present, err := a.b.ReadConfig(root)
	if err != nil {
		return "", core.NewError(errCode(err), err.Error())
	}
	if present {
		if cfg.Project == "" {
			return "", core.NewError("config_invalid", "项目配置缺少 project id")
		}
		if req.ProjectSet && req.ProjectID != cfg.Project {
			return "", core.NewError("identity_conflict", "尝试改写已建立的项目身份；使用已有项目标识或省略 --project")
		}
		return cfg.Project, nil
	}
	if req.ProjectSet {
		return req.ProjectID, nil
	}
	base := filepath.Base(filepath.Clean(root))
	if !isSafeProjectID(base) {
		base = "project"
	}
	return base, nil
}

func printMissingInteractiveTools(out io.Writer, tools []string) {
	fmt.Fprintf(out, "missing_tool: 未找到 %s\n", strings.Join(sortedUniqueStringsCopy(tools), ", "))
	fmt.Fprintln(out, "下一步：安装 Go 工具链并确保 gofmt 可在 PATH 中执行（不会自动安装或下载），然后重新运行 xmochi init；未写入任何项目或授权文件，也未执行工具。")
}

// RunInitInteractive implements the plain-TTY onboarding flow. It is only
// invoked when stdin/stdout are terminals, --json is absent, and neither
// --preview nor --apply was requested; non-interactive callers keep using
// RunInit unchanged.
func (a *App) RunInitInteractive(req InitRequest, in io.Reader, out io.Writer) int {
	root := a.b.Root()
	project, xe := a.interactiveProjectID(root, req)
	if xe != nil {
		fmt.Fprintf(out, "%s: %s\n", xe.Code, xe.Message)
		return 2
	}
	snap, cx := a.b.CaptureWorkspace(root)
	if cx != nil {
		fmt.Fprintf(out, "%s: %s\n", cx.Code, cx.Message)
		return 2
	}
	st, xe := a.buildInteractiveInitState(root, project, snap, nil)
	if xe != nil {
		fmt.Fprintf(out, "%s: %s\n", xe.Code, xe.Message)
		return 2
	}
	if len(st.missingTools) > 0 {
		printMissingInteractiveTools(out, st.missingTools)
		return 2
	}
	if hasHardInitGaps(st.plan) || len(st.authChecks) == 0 {
		a.printInteractiveInitState(st, out)
		fmt.Fprintln(out, "\n没有可授权执行的受支持入口：未生成授权、未写入任何项目或授权文件、未执行工具。")
		fmt.Fprintln(out, "请先补齐可运行入口或参考仓库中的说明书与示例（docs/usage.md、examples/quickstart.sh）：Go 项目可提供 go.mod 并安装 gofmt；其他生态可先配置受支持命令与 json-v1 报告。")
		return 2
	}
	a.printInteractiveInitState(st, out)
	fmt.Fprint(out, "\n确认写入配置并授权执行以上检查？[y/N] ")
	ok, readErr := readYesNo(in)
	if !ok {
		_ = readErr
		fmt.Fprintln(out, "未确认（默认拒绝）：未写入任何项目或授权文件，也未执行工具。")
		return 2
	}

	lockName := "init-" + core.DigestBytes([]byte(root))[:16]
	unlock, lerr := a.b.AcquireLock(lockName)
	if lerr != nil {
		fmt.Fprintf(out, "%s: 无法获取项目初始化锁：%s\n未写入任何项目或授权文件。\n", errCode(lerr), lerr.Error())
		return 2
	}
	defer unlock()

	snap2, cx := a.b.CaptureWorkspace(root)
	if cx != nil {
		fmt.Fprintf(out, "%s: %s\n未写入任何项目或授权文件。\n", cx.Code, cx.Message)
		return 2
	}
	st2, xe := a.buildInteractiveInitState(root, project, snap2, nil)
	if xe != nil {
		fmt.Fprintf(out, "%s: %s\n未写入任何项目或授权文件。\n", xe.Code, xe.Message)
		return 2
	}
	if st2.preStateDigest != st.preStateDigest {
		fmt.Fprintln(out, "plan_mismatch: 配置、授权状态或工作区内容在确认前发生变化；未写入任何项目或授权文件，请重新运行 xmochi init。")
		return 2
	}
	if len(st2.missingTools) > 0 {
		printMissingInteractiveTools(out, st2.missingTools)
		return 2
	}
	if st2.needsProbe {
		probed := map[string]string{}
		for _, ac := range st2.authChecks {
			if !ac.needsProbe {
				continue
			}
			tool, px := a.probeExistingJSONCheck(st2, ac)
			if px != nil {
				fmt.Fprintf(out, "%s: %s\n未写入任何项目或授权文件。\n", px.Code, px.Message)
				return 2
			}
			probed[ac.chk.ID] = tool
		}
		snap3, cx3 := a.b.CaptureWorkspace(root)
		if cx3 != nil {
			fmt.Fprintf(out, "%s: %s\n未写入任何项目或授权文件。\n", cx3.Code, cx3.Message)
			return 2
		}
		st3, xe := a.buildInteractiveInitState(root, project, snap3, probed)
		if xe != nil {
			fmt.Fprintf(out, "%s: %s\n未写入任何项目或授权文件。\n", xe.Code, xe.Message)
			return 2
		}
		if st3.preStateDigest != st.preStateDigest {
			fmt.Fprintln(out, "plan_mismatch: 授权状态或工作区内容在验证后发生变化；未写入任何项目或授权文件，请重新运行 xmochi init。")
			return 2
		}
		st2 = st3
	}
	if st2.needsProbe {
		fmt.Fprintln(out, "state_error: 既有 json-v1 检查未能绑定 tool 标识；未写入任何项目或授权文件。")
		return 2
	}
	if xe := a.commitInteractiveInit(st2); xe != nil {
		fmt.Fprintf(out, "%s: %s\n", xe.Code, xe.Message)
		return 2
	}
	wrote := []string{}
	if st2.writeConfig {
		wrote = append(wrote, filepath.Join(canonicalPath(st2.root), ".xmochi", "project.json"))
	}
	if st2.writeReg && st2.regRel != "" {
		wrote = append(wrote, filepath.Join(a.b.StatePath(), filepath.FromSlash(st2.regRel)))
	}
	if st2.writeTrust {
		wrote = append(wrote, filepath.Join(a.b.StatePath(), "trust.json"))
	}
	if len(wrote) > 0 {
		fmt.Fprintln(out, "\n已写入：")
		for _, p := range wrote {
			fmt.Fprintf(out, "  %s\n", p)
		}
	} else {
		fmt.Fprintln(out, "\n已确认：配置与授权已存在且一致，未改写文件。")
	}
	for _, ac := range st2.authChecks {
		if ac.tool != "" {
			fmt.Fprintf(out, "已授权检查 %s: tool=%s adapter=%s\n", ac.chk.ID, ac.tool, ac.adapter)
		}
	}
	if requiredGaps := remainingRequiredInitGaps(st2.plan); len(requiredGaps) > 0 {
		reasons := []string{}
		seen := map[string]bool{}
		for _, g := range requiredGaps {
			if !seen[g.Action] {
				seen[g.Action] = true
				reasons = append(reasons, g.Action)
			}
		}
		fmt.Fprintf(out, "仍有配置缺口: %s\n", strings.Join(reasons, ", "))
		fmt.Fprintln(out, "授权已完成，但仍有需补齐的检查；补齐后运行 xmochi check --full。")
		return 2
	}
	fmt.Fprintln(out, "授权与配置已就绪。下一步运行: xmochi check --full")
	return 0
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
	if merr != nil || !bytes.Equal(norm, st.plan.desiredBytes) {
		return core.NewError("write_failed", "写入后项目配置与计划不一致")
	}
	trustNow, _, trPresent, terr := a.b.ReadTrust()
	if terr != nil || !trPresent || trustNow == nil {
		return core.NewError("write_failed", "写入后无法读取 trust.json")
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
		reg, _, regPresent, rerr := a.b.ReadTrustedRegistration(st.project, tp.Producer)
		if rerr != nil || !regPresent || reg == nil {
			return core.NewError("write_failed", "写入后无法读取生产者登记")
		}
		if !reg.Enabled || reg.Project != st.project || reg.Producer != tp.Producer || reg.Profile != tp.Profile {
			return core.NewError("write_failed", "写入后生产者登记身份/启用状态/ profile 不一致")
		}
		if reg.MaxAgeSeconds <= 0 || reg.Generation <= 0 {
			return core.NewError("write_failed", "写入后生产者登记 generation/ maxAgeSeconds 无效")
		}
		allowed := map[string]bool{}
		for _, id := range reg.Checks {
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

type interactiveUndo struct {
	isConfig bool
	rel      string
	existed  bool
	raw      []byte
	created  []string
}

func (a *App) commitInteractiveInit(st *interactiveInitState) *core.Error {
	if !st.writeConfig && !st.writeTrust && !st.writeReg {
		return a.verifyInteractiveAuthorization(st)
	}
	var undos []interactiveUndo
	rollback := func() error {
		var firstErr error
		for i := len(undos) - 1; i >= 0; i-- {
			u := undos[i]
			var err error
			if u.isConfig {
				if u.existed {
					_, err = a.b.WriteProjectFile(st.root, u.rel, u.raw, 0o644)
				} else {
					err = a.b.RemoveWorkspaceFile(st.root, u.rel)
					a.b.RemoveEmptyDirs(u.created)
				}
			} else {
				if u.existed {
					_, err = a.b.WriteStateFile(u.rel, u.raw, 0o600)
				} else {
					err = a.b.RemoveStateFile(u.rel)
					a.b.RemoveEmptyDirs(u.created)
				}
			}
			if err != nil && firstErr == nil {
				firstErr = err
			}
		}
		return firstErr
	}
	failWrite := func(code, msg string) *core.Error {
		rbErr := rollback()
		if rbErr != nil {
			return core.NewError("rollback_failed", msg+"；回滚失败："+rbErr.Error())
		}
		return core.NewError(code, msg+"；已回滚到写入前状态")
	}
	hook := func(label string) error {
		if initInteractiveWriteHook != nil {
			return initInteractiveWriteHook(label)
		}
		return nil
	}
	configRel := ".xmochi/project.json"
	if st.writeConfig {
		if err := hook(configRel); err != nil {
			return core.NewError("write_failed", "写入 .xmochi/project.json 失败："+err.Error())
		}
		created, werr := a.b.WriteProjectFile(st.root, configRel, st.plan.desiredBytes, 0o644)
		if werr != nil {
			a.b.RemoveEmptyDirs(created)
			return core.NewError("write_failed", "写入 .xmochi/project.json 失败："+werr.Error())
		}
		undos = append(undos, interactiveUndo{isConfig: true, rel: configRel, existed: st.cfgPres, raw: st.cfgRaw, created: created})
	}
	if st.writeReg {
		if st.regRel == "" || len(st.regBytes) == 0 {
			return failWrite("write_failed", "登记写入计划缺失")
		}
		if err := hook(st.regRel); err != nil {
			return failWrite("write_failed", "写入生产者登记失败："+err.Error())
		}
		created, werr := a.b.WriteStateFile(st.regRel, st.regBytes, 0o600)
		if werr != nil {
			return failWrite("write_failed", "写入生产者登记失败："+werr.Error())
		}
		undos = append(undos, interactiveUndo{rel: st.regRel, existed: st.regPres, raw: st.regRaw, created: created})
	}
	if st.writeTrust {
		if len(st.trustBytes) == 0 {
			return failWrite("write_failed", "信任写入计划缺失")
		}
		if err := hook("trust.json"); err != nil {
			return failWrite("write_failed", "写入 trust.json 失败："+err.Error())
		}
		created, werr := a.b.WriteStateFile("trust.json", st.trustBytes, 0o600)
		if werr != nil {
			return failWrite("write_failed", "写入 trust.json 失败："+werr.Error())
		}
		undos = append(undos, interactiveUndo{rel: "trust.json", existed: st.trPres, raw: st.trRaw, created: created})
	}
	if xe := a.verifyInteractiveAuthorization(st); xe != nil {
		rbErr := rollback()
		if rbErr != nil {
			return core.NewError("rollback_failed", "写入后校验失败："+xe.Message+"；回滚失败："+rbErr.Error())
		}
		return core.NewError("write_failed", "写入后校验失败，已回滚："+xe.Message)
	}
	return nil
}
