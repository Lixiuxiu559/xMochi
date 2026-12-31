package app

import (
	"bufio"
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

func initCanceled(cancel <-chan struct{}) bool {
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

func (a *App) liveVerifyAllAuthChecks(root string, snap *core.Snapshot, checks []interactiveAuthCheck) (string, string) {
	for _, ac := range checks {
		if ac.toolIdentity == nil && ac.missingToolCode == "" {
			continue
		}
		// Old trust entries without stored ToolIdentity/InputBinding are
		// validated against the identity observed during this review.
		rc := &resolvedCheck{Argv: ac.chk.Argv, ToolIdentity: ac.toolIdentity, InputBinding: ac.inputBinding}
		ce := &checkEntry{currentTool: ac.toolIdentity}
		if code, next := a.verifySnapshotToolAndBinding(snap, root, ce, rc, ac.toolIdentity != nil); code != "" {
			return code, next + "；检查 " + ac.chk.ID + " 的工具或输入与审阅内容不一致，请重新运行 xmochi init 审阅授权"
		}
	}
	return "", ""
}

// RunInitInteractive implements the plain-TTY onboarding flow. Non-interactive
// callers keep using RunInit unchanged.
func (a *App) RunInitInteractive(req InitRequest, in io.Reader, out io.Writer) int {
	root := a.b.Root()
	if ins := a.inspectPendingInitJournal(); ins.Err != nil || ins.Present {
		if ins.Err != nil {
			fmt.Fprintf(out, "%s: %s\n初始化事务日志无法读取或解析（保留现场）；未写入、恢复或删除任何项目/授权文件。请由维护者检查状态目录中的 %s 后重试。\n", ins.Err.Code, ins.Err.Message, initJournalRel)
			return 2
		}
		j := ins.Journal
		if initCanceled(req.Cancel) {
			fmt.Fprintln(out, "canceled: 已取消；检测到待恢复的 init 事务但未写入或恢复任何文件。")
			return 2
		}
		fmt.Fprintln(out, "检测到共享状态根存在待恢复的 init 事务日志 "+initJournalRel+"；尚未写入、恢复或删除任何项目/授权文件。")
		fmt.Fprintf(out, "  待恢复事务根: %s；配置: %s；状态文件数: %d；日志摘要: %s\n", j.Root, j.ConfigRel, len(j.StateFiles), ins.Digest)
		fmt.Fprint(out, "是否现在获取状态根独占锁恢复该待处理事务？[y/N] ")
		ok, canceled, _ := readConfirmation(in, req.Cancel)
		if canceled {
			fmt.Fprintln(out, "canceled: 已取消；未恢复或写入任何项目/授权文件。")
			return 2
		}
		if !ok {
			fmt.Fprintln(out, "未确认（默认拒绝）：未恢复或写入任何项目/授权文件；后续可运行 xmochi init --recover 明确恢复。")
			return 2
		}
		unlock, lerr := a.acquireStateSessionLock()
		if lerr != nil {
			fmt.Fprintf(out, "%s: %s\n未修改任何事务目标或事务日志（获取独占锁可能已创建/维护锁文件）。\n", lerr.Code, lerr.Message)
			return 2
		}
		defer unlock()
		// Consent is bound to the exact journal bytes/digest shown to the user;
		// re-read under the exclusive lock and never recover a replaced/missing
		// or unreadable journal.
		ins2 := a.inspectPendingInitJournal()
		if ins2.Err != nil {
			fmt.Fprintf(out, "%s: %s\n锁内重新读取事务日志失败；未恢复未审阅内容，未修改任何事务目标或事务日志（保留现场；获取独占锁可能已创建/维护锁文件）。\n", ins2.Err.Code, ins2.Err.Message)
			return 2
		}
		if !ins2.Present {
			fmt.Fprintln(out, "state_busy: 待恢复事务日志在展示确认后已消失（可能已由其他恢复/事务处理）；未恢复任何内容，未修改任何事务目标或事务日志（获取独占锁可能已创建/维护锁文件），请重新运行 xmochi init 查看当前状态。")
			return 2
		}
		if ins2.Digest != ins.Digest || !bytes.Equal(ins2.Raw, ins.Raw) {
			fmt.Fprintln(out, "state_busy: 待恢复事务日志在展示确认后发生变化或被替换；拒绝恢复未审阅内容，未修改任何事务目标或事务日志（获取独占锁可能已创建/维护锁文件），请重新运行 xmochi init 并重新审阅。")
			return 2
		}
		if xe := a.rollbackVerifiedInitJournal(ins2); xe != nil {
			fmt.Fprintf(out, "%s: %s\n", xe.Code, xe.Message)
			return 2
		}
		fmt.Fprintln(out, "已恢复待处理的 init 事务并清理事务日志；请重新运行 xmochi init 审阅/继续。")
		return 0
	}
	project, xe := a.interactiveProjectID(root, req)
	if xe != nil {
		fmt.Fprintf(out, "%s: %s\n", xe.Code, xe.Message)
		return 2
	}
	// Strictly static pre-confirmation scan: no Git, no external tools, no
	// network, no cache/state/project writes.
	staticSnap, sx := a.b.StaticWorkspaceSnapshot(root)
	if sx != nil {
		fmt.Fprintf(out, "%s: %s\n", sx.Code, sx.Message)
		return 2
	}
	st, xe := a.buildInteractiveInitState(root, project, staticSnap, nil)
	if xe != nil {
		fmt.Fprintf(out, "%s: %s\n", xe.Code, xe.Message)
		return 2
	}
	if len(st.authChecks) > 0 && len(st.missingTools) > 0 {
		return printMissingInteractiveTools(out, st.missingTools, st.authChecks)
	}
	if hasHardInitGaps(st.plan) {
		a.printInteractiveInitState(st, out)
		fmt.Fprintln(out, "\n存在配置身份/模块冲突，未写入任何项目或授权文件，也未执行工具；请先由维护者处理冲突后重试。")
		return 2
	}
	if len(st.authChecks) == 0 {
		return a.runInteractiveSkeleton(req, in, out, root, project, st)
	}
	if initCanceled(req.Cancel) {
		fmt.Fprintln(out, "canceled: 已取消；未写入任何项目或授权文件，也未执行工具。")
		return 2
	}
	a.printInteractiveInitStateCompact(st, out)
	fmt.Fprint(out, "\n确认写入配置并授权执行以上检查？[y/N]（输入 s/skeleton 仅生成可编辑骨架（项目配置骨架），不授权、不执行） ")
	choice, canceled, _ := readConfirmationChoice(in, req.Cancel)
	if canceled {
		fmt.Fprintln(out, "canceled: 已取消；未写入任何项目或授权文件，也未执行工具。")
		return 2
	}
	if choice == "skeleton" {
		fmt.Fprintln(out, "\n已选择仅生成可编辑骨架：不授权、不执行工具、不写 trust/registry。")
		return a.runInteractiveSkeletonCommit(req, out, root, project, st)
	}
	if choice != "yes" {
		fmt.Fprintln(out, "未确认（默认拒绝）：未写入任何项目或授权文件，也未执行工具。")
		return 2
	}
	unlock, lerr := a.acquireStateSessionLock()
	if lerr != nil {
		fmt.Fprintf(out, "%s: %s\n未写入任何项目或授权文件。\n", lerr.Code, lerr.Message)
		return 2
	}
	defer unlock()
	if ins := a.inspectPendingInitJournal(); ins.Err != nil || ins.Present {
		if ins.Err != nil {
			fmt.Fprintf(out, "%s: %s\n锁内读取事务日志失败；未自动恢复、未写入任何项目或授权文件，请由维护者检查状态目录后重试。\n", ins.Err.Code, ins.Err.Message)
			return 2
		}
		fmt.Fprintln(out, "state_busy: 锁内检测到待恢复的 init 事务日志 init-transaction.json；未自动恢复、未写入任何项目或授权文件。请先运行 xmochi init --recover 明确恢复后重新运行 xmochi init。")
		return 2
	}
	if initCanceled(req.Cancel) {
		fmt.Fprintln(out, "canceled: 已取消；未写入任何项目或授权文件，也未执行工具。")
		return 2
	}
	static2, sx := a.b.StaticWorkspaceSnapshot(root)
	if sx != nil {
		fmt.Fprintf(out, "%s: %s\n未写入任何项目或授权文件。\n", sx.Code, sx.Message)
		return 2
	}
	st2, xe := a.buildInteractiveInitState(root, project, static2, nil)
	if xe != nil {
		fmt.Fprintf(out, "%s: %s\n未写入任何项目或授权文件。\n", xe.Code, xe.Message)
		return 2
	}
	if st2.preStateDigest != st.preStateDigest {
		fmt.Fprintln(out, "plan_mismatch: 配置、授权状态、工作区内容/模式、工具身份或输入在确认前发生变化；未写入任何项目或授权文件，请重新运行 xmochi init。")
		return 2
	}
	if len(st2.missingTools) > 0 {
		return printMissingInteractiveTools(out, st2.missingTools, st2.authChecks)
	}
	if len(st2.authChecks) == 0 {
		fmt.Fprintln(out, "plan_mismatch: 审阅后已无可授权检查；未写入任何项目或授权文件，请重新运行 xmochi init。")
		return 2
	}
	if st2.needsProbe {
		execSnap, cx := a.b.CaptureWorkspace(root)
		if cx != nil {
			fmt.Fprintf(out, "%s: %s\n未写入任何项目或授权文件。\n", cx.Code, cx.Message)
			return 2
		}
		if xe := compareReviewedSnapshotForProbe(st2, execSnap); xe != nil {
			fmt.Fprintf(out, "%s: %s\n未执行探测、未写入任何项目或授权文件，请重新运行 xmochi init 审阅授权。\n", xe.Code, xe.Message)
			return 2
		}
		probed := map[string]string{}
		for _, ac := range st2.authChecks {
			if !ac.needsProbe {
				continue
			}
			if initCanceled(req.Cancel) {
				fmt.Fprintln(out, "canceled: 已取消；探测已回收，未写入任何项目或授权文件。")
				return 2
			}
			tool, px := a.probeExistingJSONCheck(st2, ac, execSnap, req.Cancel)
			if px != nil {
				fmt.Fprintf(out, "%s: %s\n未写入任何项目或授权文件。\n", px.Code, px.Message)
				return 2
			}
			probed[ac.chk.ID] = tool
		}
		if initCanceled(req.Cancel) {
			fmt.Fprintln(out, "canceled: 已取消；探测已回收，未写入任何项目或授权文件。")
			return 2
		}
		static3, sx := a.b.StaticWorkspaceSnapshot(root)
		if sx != nil {
			fmt.Fprintf(out, "%s: %s\n未写入任何项目或授权文件。\n", sx.Code, sx.Message)
			return 2
		}
		st3, xe := a.buildInteractiveInitState(root, project, static3, probed)
		if xe != nil {
			fmt.Fprintf(out, "%s: %s\n未写入任何项目或授权文件。\n", xe.Code, xe.Message)
			return 2
		}
		if st3.preStateDigest != st.preStateDigest {
			fmt.Fprintln(out, "plan_mismatch: 探测期间配置、授权状态、工作区内容/模式、工具身份或输入发生变化；未写入任何项目或授权文件，请重新运行 xmochi init。")
			return 2
		}
		st2 = st3
	}
	if st2.needsProbe {
		fmt.Fprintln(out, "state_error: 既有 json-v1 检查未能绑定 tool 标识；未写入任何项目或授权文件。")
		return 2
	}
	if code, next := a.liveVerifyAllAuthChecks(root, st2.snap, st2.authChecks); code != "" {
		fmt.Fprintf(out, "%s: %s\n未写入任何项目或授权文件。\n", code, next)
		return 2
	}
	if initCanceled(req.Cancel) {
		fmt.Fprintln(out, "canceled: 已取消；未写入任何项目或授权文件，也未执行工具。")
		return 2
	}
	// From here the transaction completes or fully rolls back before exit;
	// signals are not checked inside commit.
	if xe := a.commitInteractiveInit(st2, true); xe != nil {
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

func (a *App) printSkeletonInitSummary(st *interactiveInitState, out io.Writer) {
	fmt.Fprintln(out, "xMochi init — 交互式项目接入引导")
	fmt.Fprintf(out, "项目: %s\n", st.project)
	fmt.Fprintf(out, "配置文件: %s (%s)\n", filepath.Join(canonicalPath(st.root), ".xmochi", "project.json"), initWriteStatus(st.cfgPres, st.writeConfig))
	fmt.Fprintf(out, "清单汇总: %s\n", formatManifestCounts(st.plan.manifestCounts))
	if line := ToolHintCompactLine(st.plan.toolHints); line != "" {
		fmt.Fprintln(out, line)
	}
	if len(st.plan.goFormatSkipped) > 0 {
		fmt.Fprintln(out, "暂不能检查：已识别 Go 模块，但 scope 内没有 .go 文件，无适用 Go 格式检查（未生成/授权 root-gofmt）。")
	} else {
		fmt.Fprintln(out, "暂不能检查：当前没有可授权执行的内置检查或已配置执行入口。")
	}
	fmt.Fprintln(out, "仅生成配置模板：只处理上述项目配置文件，不运行工具、不授权、不上传数据；生成后仍需补齐配置并重新运行 xmochi init。")
}

func (a *App) runInteractiveSkeleton(req InitRequest, in io.Reader, out io.Writer, root, project string, st *interactiveInitState) int {
	if initCanceled(req.Cancel) {
		fmt.Fprintln(out, "canceled: 已取消；未写入任何项目或授权文件，也未执行工具。")
		return 2
	}
	a.printSkeletonInitSummary(st, out)
	br := bufio.NewReader(in)
	fmt.Fprint(out, "生成配置模板？[y/N]（v 查看详情） ")
	for {
		choice, canceled, err := readConfirmationChoiceBuffered(br, req.Cancel)
		if canceled {
			fmt.Fprintln(out, "canceled: 已取消；未写入任何项目或授权文件，也未执行工具。")
			return 2
		}
		if err != nil {
			fmt.Fprintln(out, "未确认（默认拒绝）：未写入任何项目或授权文件，也未执行工具。")
			return 2
		}
		switch choice {
		case "view":
			fmt.Fprintln(out)
			a.printInteractiveInitState(st, out)
			fmt.Fprint(out, "\n生成配置模板？[y/N] ")
			continue
		case "yes", "skeleton":
			return a.runInteractiveSkeletonCommit(req, out, root, project, st)
		default:
			fmt.Fprintln(out, "未确认（默认拒绝）：未写入任何项目或授权文件，也未执行工具。")
			return 2
		}
	}
}

func (a *App) runInteractiveSkeletonCommit(req InitRequest, out io.Writer, root, project string, st *interactiveInitState) int {
	if initCanceled(req.Cancel) {
		fmt.Fprintln(out, "canceled: 已取消；未写入任何项目或授权文件，也未执行工具。")
		return 2
	}
	unlock, lerr := a.acquireStateSessionLock()
	if lerr != nil {
		fmt.Fprintf(out, "%s: %s\n未写入任何项目或授权文件。\n", lerr.Code, lerr.Message)
		return 2
	}
	defer unlock()
	if ins := a.inspectPendingInitJournal(); ins.Err != nil || ins.Present {
		if ins.Err != nil {
			fmt.Fprintf(out, "%s: %s\n锁内读取事务日志失败；未自动恢复、未写入任何项目或授权文件，请由维护者检查状态目录后重试。\n", ins.Err.Code, ins.Err.Message)
			return 2
		}
		fmt.Fprintln(out, "state_busy: 锁内检测到待恢复的 init 事务日志 init-transaction.json；未自动恢复、未写入任何项目或授权文件。请先运行 xmochi init --recover 明确恢复后重新运行 xmochi init。")
		return 2
	}
	if initCanceled(req.Cancel) {
		fmt.Fprintln(out, "canceled: 已取消；未写入任何项目或授权文件，也未执行工具。")
		return 2
	}
	static2, sx := a.b.StaticWorkspaceSnapshot(root)
	if sx != nil {
		fmt.Fprintf(out, "%s: %s\n未写入任何项目或授权文件。\n", sx.Code, sx.Message)
		return 2
	}
	// Skeleton plans never generate the runnable Go format entry; they keep the
	// editable placeholder template path.
	st2, xe := a.buildInteractiveInitStateMode(root, project, static2, nil, false)
	if xe != nil {
		fmt.Fprintf(out, "%s: %s\n未写入任何项目或授权文件。\n", xe.Code, xe.Message)
		return 2
	}
	if st2.envDigest != st.envDigest {
		fmt.Fprintln(out, "plan_mismatch: 配置、授权状态、工作区内容/模式或工具身份在确认前发生变化；未写入任何项目或授权文件，请重新运行 xmochi init。")
		return 2
	}
	if len(st2.authChecks) > 0 {
		fmt.Fprintln(out, "plan_mismatch: 审阅后出现新的可授权入口；未写入任何项目或授权文件，请重新运行 xmochi init。")
		return 2
	}
	if xe := a.commitInteractiveInit(st2, false); xe != nil {
		fmt.Fprintf(out, "%s: %s\n", xe.Code, xe.Message)
		return 2
	}
	if len(st.plan.goFormatSkipped) > 0 {
		fmt.Fprintln(out, "\n说明：已识别 Go 模块，但 scope 内没有任何 .go 文件，无适用 Go 格式检查；未生成或授权 root-gofmt。")
	}
	if st2.writeConfig {
		fmt.Fprintf(out, "\n已生成配置模板: %s\n", filepath.Join(canonicalPath(st2.root), ".xmochi", "project.json"))
	} else {
		fmt.Fprintln(out, "\n配置模板已存在且内容一致，未改写文件。")
	}
	fmt.Fprintln(out, "尚未就绪：当前不能直接检查；未生成授权记录，未执行工具。")
	fmt.Fprintln(out, "下一步：按配置示例补齐 .xmochi/project.json 的 checks（argv、report 等）及规则/脚本后，重新运行 xmochi init 审阅确认授权。")
	fmt.Fprintln(out, "配置示例: README.md#配置上手xmochiprojectjson / README.en.md#configuration-quick-start-xmochiprojectjson")
	fmt.Fprintln(out, "详细字段: docs/usage.md#维护者一次设置 / docs/usage.en.md#maintainer-one-time-setup")
	return 2
}
