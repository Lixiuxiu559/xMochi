package app

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

const (
	gofmtMaxChunkFiles = 64
	gofmtMaxChunkBytes = 24 * 1024
)

type gofmtExecResult struct {
	report      *core.Report
	reportRaw   []byte
	primary     string
	next        string
	stop        bool
	skipCleanup bool
	started     time.Time
	finished    time.Time
	childExit   int
}

type gofmtFindingJSON struct {
	Path       string `json:"path"`
	Line       *int   `json:"line,omitempty"`
	Column     *int   `json:"column,omitempty"`
	Severity   string `json:"severity"`
	Object     string `json:"object,omitempty"`
	Expression string `json:"expression,omitempty"`
	Basis      string `json:"basis"`
	Fix        string `json:"fix"`
}

type gofmtReportJSON struct {
	Schema      int                `json:"schema"`
	Complete    bool               `json:"complete"`
	Analysis    string             `json:"analysis"`
	Rule        string             `json:"rule"`
	Version     string             `json:"version"`
	Tool        string             `json:"tool"`
	Environment []string           `json:"environment"`
	Covered     []string           `json:"covered"`
	Total       int                `json:"total"`
	Findings    []gofmtFindingJSON `json:"findings"`
	Metrics     []any              `json:"metrics"`
}

// marshalGofmtReport serializes the adapter's normalized evidence using the
// existing strict json-v1 report schema so receipts/reuse keep working without
// weakening ParseReport/validateReport.
func marshalGofmtReport(rep *core.Report) ([]byte, error) {
	if rep == nil {
		return nil, core.NewError("invalid_report", "missing report")
	}
	out := gofmtReportJSON{
		Schema: 1, Complete: rep.Complete, Analysis: rep.Analysis, Rule: rep.Rule,
		Version: rep.Version, Tool: rep.Tool,
		Environment: append([]string{}, rep.Environment...),
		Covered:     append([]string{}, rep.Covered...),
		Total:       len(rep.Findings),
		Findings:    make([]gofmtFindingJSON, 0, len(rep.Findings)),
		Metrics:     []any{},
	}
	if out.Environment == nil {
		out.Environment = []string{}
	}
	if out.Covered == nil {
		out.Covered = []string{}
	}
	for _, f := range rep.Findings {
		out.Findings = append(out.Findings, gofmtFindingJSON{
			Path: f.Path, Line: f.Line, Column: f.Column, Severity: f.Severity,
			Object: f.Object, Expression: f.Expression, Basis: f.Basis, Fix: f.Fix,
		})
	}
	return json.Marshal(out)
}

// gofmtChunkFiles splits files into bounded chunks preserving order. Paths
// containing CR/LF are placed in singleton chunks so output parsing is
// unambiguous even though gofmt prints one raw path per line.
func gofmtChunkFiles(files []string, prefixBytes int) [][]string {
	var chunks [][]string
	var cur []string
	bytesUsed := prefixBytes
	flush := func() {
		if len(cur) > 0 {
			chunks = append(chunks, cur)
			cur = nil
			bytesUsed = prefixBytes
		}
	}
	for _, f := range files {
		if strings.ContainsAny(f, "\r\n") {
			flush()
			chunks = append(chunks, []string{f})
			continue
		}
		need := len(f) + 1
		if len(cur) > 0 && (len(cur) >= gofmtMaxChunkFiles || bytesUsed+need > gofmtMaxChunkBytes) {
			flush()
		}
		cur = append(cur, f)
		bytesUsed += need
	}
	flush()
	return chunks
}

func gofmtPrefixBytes(argv []string) int {
	n := 2 // "--"
	for _, a := range argv {
		n += len(a) + 1
	}
	return n
}

func normalizeGofmtOutputPath(raw, workdir string, chunkSet map[string]bool) (string, bool) {
	if raw == "" {
		return "", false
	}
	candidates := []string{raw}
	if !strings.ContainsAny(raw, "\r\n") {
		cleaned := filepath.ToSlash(filepath.Clean(filepath.FromSlash(raw)))
		candidates = append(candidates, cleaned, strings.TrimPrefix(cleaned, "./"))
	}
	if filepath.IsAbs(raw) {
		if abs, err := filepath.Abs(workdir); err == nil {
			if rel, rerr := filepath.Rel(abs, raw); rerr == nil {
				relSlash := filepath.ToSlash(rel)
				if relSlash != "." && relSlash != ".." && !strings.HasPrefix(relSlash, "../") {
					candidates = append(candidates, relSlash)
				}
			}
		}
	}
	for _, c := range candidates {
		if c != "" && chunkSet[c] {
			return c, true
		}
	}
	return "", false
}

func parseGofmtChunkOutput(stdout []byte, chunk []string, workdir string) (map[string]bool, bool) {
	out := string(stdout)
	if !utf8.ValidString(out) {
		return nil, false
	}
	chunkSet := make(map[string]bool, len(chunk))
	for _, f := range chunk {
		chunkSet[f] = true
	}
	unformatted := map[string]bool{}
	if len(chunk) == 1 && strings.ContainsAny(chunk[0], "\r\n") {
		if out == "" {
			return unformatted, true
		}
		raw := strings.TrimSuffix(out, "\n")
		if raw == "" {
			return nil, false
		}
		mapped, ok := normalizeGofmtOutputPath(raw, workdir, chunkSet)
		if !ok || mapped != chunk[0] {
			return nil, false
		}
		unformatted[mapped] = true
		return unformatted, true
	}
	if out == "" {
		return unformatted, true
	}
	lines := strings.Split(out, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return nil, false
	}
	for _, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			return nil, false
		}
		mapped, ok := normalizeGofmtOutputPath(line, workdir, chunkSet)
		if !ok {
			return nil, false
		}
		if unformatted[mapped] {
			return nil, false
		}
		unformatted[mapped] = true
	}
	return unformatted, true
}

func safeTextSummary(b []byte, maxRunes int) string {
	s := strings.ToValidUTF8(string(b), "\uFFFD")
	var out []rune
	space := false
	for _, r := range s {
		if r == '\r' || r == '\n' || r == '\t' || r < 0x20 || r == 0x7f {
			space = true
			continue
		}
		if space && len(out) > 0 {
			out = append(out, ' ')
		}
		space = false
		out = append(out, r)
		if len(out) >= maxRunes {
			break
		}
	}
	return strings.TrimSpace(string(out))
}

func displayGofmtPath(p string) string {
	needsQuote := false
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return strconv.Quote(p)
		}
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || strings.ContainsRune("_-./+", r)) {
			needsQuote = true
		}
	}
	if !needsQuote {
		return p
	}
	return "'" + strings.ReplaceAll(p, "'", "'\\''") + "'"
}

func gofmtFixHint(path string) string {
	return "gofmt -w -- " + displayGofmtPath(path)
}

func (a *App) runGofmtCheck(scratch, workdir string, argvPrefix, files []string, chk core.Check, tool string, timeout time.Duration, cancel <-chan struct{}, authorize func(*core.ExecSpec) (bool, string)) gofmtExecResult {
	res := gofmtExecResult{started: a.b.ClockNow(), finished: a.b.ClockNow()}
	if len(files) == 0 {
		res.primary = "no_applicable_objects"
		res.next = "Go 格式检查范围 " + jsonArgvString(chk.Scope) + " 内没有 .go 文件；调整 scope 或添加 Go 文件后重新检查"
		return res
	}
	deadline := time.Now().Add(timeout)
	chunks := gofmtChunkFiles(files, gofmtPrefixBytes(argvPrefix))
	unformatted := map[string]bool{}
	for ci, chunk := range chunks {
		if cancel != nil {
			select {
			case <-cancel:
				res.primary = "canceled"
				res.stop = true
				res.finished = a.b.ClockNow()
				return res
			default:
			}
		}
		remaining := time.Until(deadline)
		if timeout > 0 && remaining <= 0 {
			res.primary = "timeout"
			res.finished = a.b.ClockNow()
			return res
		}
		chunkTimeout := timeout
		if timeout > 0 {
			chunkTimeout = remaining
		}
		args := append(append([]string{}, argvPrefix...), "--")
		args = append(args, chunk...)
		spec := core.ExecSpec{
			Dir: workdir, ScratchRoot: filepath.Join(scratch, "execroot"), Argv: args,
			Timeout: chunkTimeout, Grace: 5 * time.Second,
			MaxStdout: 64 << 20, MaxStderr: 64 << 10, Cancel: cancel,
		}
		if authorize != nil {
			if ok, reason := authorize(&spec); !ok {
				res.primary = reason
				if reason == "" {
					res.primary = "untrusted_command"
				}
				res.finished = a.b.ClockNow()
				return res
			}
		}
		execRes := a.b.RunProcessExec(spec)
		res.finished = a.b.ClockNow()
		primary := ""
		switch {
		case execRes.Canceled:
			primary = "canceled"
			res.stop = true
		case execRes.TimedOut:
			primary = "timeout"
		case execRes.OutputLimit:
			primary = "output_limit"
		case execRes.CleanupUnconfirmed:
			primary = "cleanup_unconfirmed"
			res.stop = true
			res.skipCleanup = true
		case execRes.ProcessLeak:
			primary = "process_leak"
			res.stop = true
		case execRes.MissingTool:
			primary = "missing_tool"
			res.next = "未找到 gofmt；请安装 Go 工具链并确保 gofmt 在 PATH 中（不会自动安装），或修正受信 argv 后重试"
		case execRes.StartError != "":
			if strings.Contains(execRes.StartError, "escape") || strings.Contains(execRes.StartError, "symlink") || strings.Contains(execRes.StartError, "unsafe") || strings.Contains(execRes.StartError, "untrusted") {
				primary = "untrusted_command"
			} else {
				primary = "execution_error"
				res.next = "无法启动 gofmt：" + safeTextSummary([]byte(execRes.StartError), 200) + "；检查工具安装、PATH 与受信 argv 后重试（不会自动安装）"
			}
		case !execRes.HasExit:
			primary = "execution_error"
			res.next = "gofmt 未正常退出；检查工具与运行环境后重试"
		case execRes.ExitCode != 0:
			primary = "unexpected_exit"
			summary := safeTextSummary(execRes.Stderr, 200)
			if summary == "" {
				summary = "无 stderr 输出"
			}
			res.next = "gofmt 执行失败（退出码 " + strconv.Itoa(execRes.ExitCode) + "）：" + summary + "；修复 Go 语法或文件读取错误后重新检查"
		}
		if execRes.LeftoverDir != "" {
			res.stop = true
			res.skipCleanup = true
		}
		if primary != "" {
			res.primary = primary
			return res
		}
		parsed, ok := parseGofmtChunkOutput(execRes.Stdout, chunk, workdir)
		if !ok {
			res.primary = "invalid_report"
			res.next = "gofmt -l 输出无法解析（期望仅列出本次传入的 .go 文件路径）；确认受信入口未被替换或路径异常后重试"
			_ = ci
			return res
		}
		for p := range parsed {
			unformatted[p] = true
		}
	}
	covered := append([]string{}, files...)
	sort.Strings(covered)
	findings := make([]core.Finding, 0, len(unformatted))
	paths := make([]string, 0, len(unformatted))
	for p := range unformatted {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		findings = append(findings, core.Finding{
			Path: p, Severity: "error", Object: "gofmt", Expression: "format",
			Basis: "Go file is not formatted with gofmt", Fix: gofmtFixHint(p),
		})
	}
	rep := &core.Report{
		Complete: true, Analysis: chk.Analysis, Rule: chk.Rule, Version: chk.Version,
		Tool: tool, Environment: []string{}, Covered: covered,
		Total: len(findings), Findings: findings, Metrics: []core.ReportMetric{},
	}
	raw, err := marshalGofmtReport(rep)
	if err != nil {
		res.primary = "invalid_report"
		res.next = "gofmt 适配器生成报告失败；请重试并报告该问题"
		return res
	}
	res.report = rep
	res.reportRaw = raw
	res.childExit = 0
	return res
}

func jsonArgvString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
