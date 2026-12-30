package app

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

const (
	defaultRemoteTimeout       = 15 * time.Minute
	remoteHTTPTimeout          = 15 * time.Second
	remoteVersionTimeout       = 10 * time.Second
	remotePollInterval         = 150 * time.Millisecond
	maxRemoteResponseBytes     = 1 << 20
	maxScannerReportBytes      = 64 << 10
	remoteReasonCanceled       = "canceled"
	remoteKindOK               = "ok"
	remoteKindGateError        = "gate_error"
	remoteKindUnbound          = "unbound"
	remoteKindBlocked          = "blocked"
	remoteKindIncomplete       = "incomplete"
	remoteKindCanceled         = "canceled"
	remoteReasonFactMissing    = "fact_missing"
	remoteReasonGateFailed     = "remote_gate_failed"
	remoteReasonScannerMissing = "scanner_missing"
)

var (
	// sonarTestRootCAs is a same-package test seam for loopback TLS receivers;
	// production always uses the system trust store.
	sonarTestRootCAs *x509.CertPool

	safeRemoteIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
	sonarVersionRe = regexp.MustCompile(`(?i)SonarScanner(?:\s+CLI)?\s+([0-9]+\.[0-9]+(?:\.[0-9]+){0,3})`)
)

type remoteScanOutcome struct {
	kind     string
	public   core.RemoteRun
	evidence *remoteEquivEvidence

	credentialResolved bool
	credentialDigest   string
	credentialProject  string
	credentialService  string
	credentialKey      string
}

func makeRemoteOutcome(kind string, reasons []string, gate *string, version *string) remoteScanOutcome {
	clean := make([]string, 0, len(reasons))
	seen := map[string]bool{}
	for _, r := range reasons {
		if r == "" || seen[r] {
			continue
		}
		seen[r] = true
		clean = append(clean, r)
	}
	if len(clean) == 0 && kind != remoteKindOK {
		switch kind {
		case remoteKindUnbound:
			clean = append(clean, "unbound")
		case remoteKindGateError:
			clean = append(clean, remoteReasonGateFailed)
		default:
			clean = append(clean, "remote_unavailable")
		}
	}
	var g *string
	if gate != nil {
		v := *gate
		g = &v
	}
	var v *string
	if version != nil && *version != "" {
		x := *version
		v = &x
	}
	run := core.RemoteRun{State: kind, Gate: g, Reasons: clean, Next: remoteNextFor(clean), ScannerVersion: v}
	return remoteScanOutcome{kind: kind, public: run}
}

func remoteNextFor(reasons []string) string {
	if len(reasons) == 0 {
		return ""
	}
	switch reasons[0] {
	case "unbound":
		return "项目未绑定 SonarQube 服务，仅执行本地检查；需要远端结论时先显式绑定受信服务与目标键。"
	case "credential_missing":
		return "为本项目、受信服务与固定目标键配置作用域匹配的本机凭据后再执行显式扫描。"
	case "credential_invalid":
		return "核对本机凭据记录的项目、服务、目标键、身份、格式与权限；不会回退或借用其他身份。"
	case "credential_changed":
		return "凭据引用在运行中已被移除、替换或权限/身份变化；旧远端结果不再有效，请核对当前受信凭据后重新显式发起。"
	case "credential_forbidden":
		return "该凭据缺少 scan 或 gate 权限范围，或服务端拒绝访问（403）；请使用在目标项目具备 Browse 与 Execute Analysis 权限的非管理员项目限定用户令牌，首版不绕过 403 或改用其他身份。"
	case "portal_redirect", "portal_auth_required", "portal_login_page":
		return "确认受信服务来源与路径前缀指向 SonarQube 本身而非门户或登录入口；已停止，未跟随跳转、未转发凭据、未提交扫描。"
	case "connection_failed", "remote_timeout":
		return "核对受信服务来源、端口、路径前缀与网络连通性后重试。"
	case "project_unverified":
		return "核对绑定目标键在该受信服务上存在，并确认凭据具备该项目的 Browse/读取权限。"
	case "scanner_missing":
		return "通过 --scanner 指定可执行的官方 SonarScanner CLI 绝对路径。"
	case "scanner_invalid", "scanner_start_failed", "scanner_version_failed", "scanner_version_unverified", "scanner_failed", "scanner_output_limit":
		return "核对官方 SonarScanner CLI 的绝对路径、版本与本机运行环境后重试。"
	case "scanner_timeout":
		return "Scanner 执行超时并已取消；确认项目规模与超时预算后重试。"
	case "scanner_report_missing", "scanner_report_invalid", "scanner_report_mismatch":
		return "确认官方 Scanner 正常生成本次独立运行目录的 report-task.txt，且项目键、服务地址与 ceTaskId 合法匹配。"
	case "submission_mismatch", "submission_unverified", "task_unverified", "analysis_missing", "invalid_response", "sonar_unavailable":
		return "服务响应与本次固定任务、项目或提交者无法核实；已停止后续回读，重新执行显式扫描取得完整证据。"
	case "task_failed", "task_canceled":
		return "服务端分析任务未成功；检查服务端任务原因后重新执行显式扫描。"
	case "task_timeout":
		return "等待本次任务完成超时并已停止轮询；确认服务端任务状态后重试。"
	case remoteReasonGateFailed:
		return "质量门禁结果为 ERROR；按门禁条件修复后重新执行检查。"
	case "gate_unknown":
		return "门禁结果缺失或状态未知，不能作为通过依据；补齐后重新执行检查。"
	case "binding_changed", "trust_revoked", "trust_changed", "trust_missing", "trust_unverified", "ambiguous_target", "binding_unverified", "identity_changed":
		return "绑定或信任在运行中变化，已取消旧任务且不改投；按当前目标重新显式发起。"
	case "canceled":
		return "操作已取消，未继续发送或提交。"
	case "cleanup_unconfirmed", "process_leak":
		return "进程边界或临时目录清理未确认，已隔离并停止后续调用。"
	case "snapshot_error", "state_error":
		return "本机隔离运行目录或快照不可用；修正私有状态/缓存目录后重试。"
	case "untrusted_command":
		return "工作区或项目未获本机受信策略授权，或授权在运行中已变化；先完成工作区外受信策略核准再重新检查。"
	case "authorization_changed", "remote_authorization_missing", "remote_authorization_invalid":
		return "自动远端授权在运行中已撤销、改绑或变更；本次未继续上传或采信旧远端结果，请核对当前授权后重新发起。"
	case "scanner_changed":
		return "受信 Scanner 路径或内容在运行中发生变化；已停止本次远端动作，请重新授权并重新发起。"
	case "unsupported_coverage_format":
		return "覆盖率附件声明了未知格式；仅支持通用 XML、JaCoCo XML 与 JS/TS LCOV 对应的明确 kind，未上传。"
	case "input_changed":
		return "本次输入快照在等待期间发生变化；本地结果已保留但旧远端结论不再有效，请重新采集后再检查。"
	case "unavailable":
		return "已知服务或凭据故障阻止远端动作；修复登记事实后重试。"
	default:
		return "远端动作未取得可核验的成功结论；按原因码修正后重新显式发起。"
	}
}

func remoteStateAllowsScan(st core.RemoteStatus) bool {
	if st.State == "unverified" && len(st.Reasons) == 1 && st.Reasons[0] == remoteReasonFactMissing {
		return true
	}
	return false
}

func credentialReferenceDigest(rec *core.CredentialRecord) string {
	return core.CredentialReferenceDigest(rec)
}

func (a *App) readCredentialReference(project, service, key string) (string, error) {
	type credentialReferenceReader interface {
		ReadCredentialReference(project, service, key string) (string, error)
	}
	if r, ok := a.b.(credentialReferenceReader); ok {
		return r.ReadCredentialReference(project, service, key)
	}
	rec, err := a.b.ReadCredential(project, service, key)
	if err != nil {
		return "", err
	}
	return core.CredentialReferenceDigest(rec), nil
}

func remoteBlockReasons(st core.RemoteStatus) []string {
	if len(st.Reasons) > 0 {
		return append([]string(nil), st.Reasons...)
	}
	if st.State != "" {
		return []string{st.State}
	}
	return []string{"remote_unavailable"}
}

func scannerPathResolve(raw string) (string, string) {
	if raw == "" {
		return "", remoteReasonScannerMissing
	}
	if strings.ContainsRune(raw, 0) || !filepath.IsAbs(raw) {
		return "", "scanner_invalid"
	}
	resolved, err := filepath.EvalSymlinks(raw)
	if err != nil {
		if os.IsNotExist(err) {
			return "", remoteReasonScannerMissing
		}
		return "", "scanner_invalid"
	}
	if !filepath.IsAbs(resolved) {
		return "", "scanner_invalid"
	}
	fi, err := os.Stat(resolved)
	if err != nil {
		if os.IsNotExist(err) {
			return "", remoteReasonScannerMissing
		}
		return "", "scanner_invalid"
	}
	if !fi.Mode().IsRegular() {
		return "", "scanner_invalid"
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm()&0o111 == 0 {
		return "", "scanner_invalid"
	}
	return resolved, ""
}

type sonarAPI struct {
	client   *http.Client
	host     string
	basePath string
	token    string
}

func newSonarAPI(origin, pathPrefix, token string) (*sonarAPI, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid service origin")
	}
	tr := &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: sonarTestRootCAs},
		ForceAttemptHTTP2: true,
	}
	client := &http.Client{
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return &sonarAPI{client: client, host: u.Host, basePath: pathPrefix, token: token}, nil
}

func (s *sonarAPI) close() {
	if s != nil && s.client != nil {
		s.client.CloseIdleConnections()
	}
}

func (s *sonarAPI) get(ctx context.Context, deadline time.Time, apiPath string, query url.Values, auth bool) (int, []byte, string) {
	if !time.Now().Before(deadline) {
		return 0, nil, "remote_timeout"
	}
	timeout := remoteHTTPTimeout
	if rem := time.Until(deadline); rem < timeout {
		timeout = rem
	}
	if timeout <= 0 {
		return 0, nil, "remote_timeout"
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	u := &url.URL{Scheme: "https", Host: s.host, Path: s.basePath + apiPath}
	if query != nil {
		u.RawQuery = query.Encode()
	}
	req, err := http.NewRequestWithContext(rctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, nil, "connection_failed"
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "xmochi/"+core.Version)
	if auth {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, nil, "canceled"
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(rctx.Err(), context.DeadlineExceeded) {
			return 0, nil, "remote_timeout"
		}
		return 0, nil, "connection_failed"
	}
	defer resp.Body.Close()
	status := resp.StatusCode
	if status >= 300 && status < 400 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return status, nil, "portal_redirect"
	}
	body, rerr := io.ReadAll(io.LimitReader(resp.Body, maxRemoteResponseBytes+1))
	if rerr != nil {
		if ctx.Err() != nil {
			return status, nil, "canceled"
		}
		return status, nil, "connection_failed"
	}
	if len(body) > maxRemoteResponseBytes {
		return status, nil, "invalid_response"
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if status == http.StatusUnauthorized {
		if looksPortalAuth(ct, body) {
			return status, nil, "portal_auth_required"
		}
		return status, nil, "credential_invalid"
	}
	if status == http.StatusForbidden {
		return status, nil, "credential_forbidden"
	}
	if status == http.StatusNotFound {
		return status, body, "not_found"
	}
	if status < 200 || status >= 300 {
		return status, nil, "sonar_unavailable"
	}
	if looksLikeLoginPage(ct, body) {
		return status, nil, "portal_login_page"
	}
	return status, body, ""
}

func looksPortalAuth(contentType string, body []byte) bool {
	ct := strings.ToLower(contentType)
	if strings.Contains(ct, "text/html") || strings.Contains(ct, "application/xhtml") {
		return true
	}
	low := strings.ToLower(string(body))
	for _, needle := range []string{"飞书", "feishu", "lark", "请使用飞书登录"} {
		if strings.Contains(low, needle) {
			return true
		}
	}
	return false
}

func looksLikeLoginPage(contentType string, body []byte) bool {
	ct := strings.ToLower(contentType)
	if strings.Contains(ct, "text/html") || strings.Contains(ct, "application/xhtml") {
		return true
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 && trimmed[0] == '<' {
		return true
	}
	low := strings.ToLower(string(trimmed))
	return strings.Contains(low, "<html") || strings.Contains(low, "<form")
}

type remoteMonitor struct {
	mu       sync.Mutex
	kind     string
	reasons  []string
	stopped  bool
	cancel   context.CancelFunc
	stopCh   chan struct{}
	wg       sync.WaitGroup
	stopOnce sync.Once
}

func (m *remoteMonitor) setKind(kind string, reasons []string) {
	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		return
	}
	m.stopped = true
	if kind == "" {
		kind = remoteKindBlocked
	}
	if len(reasons) == 0 {
		reasons = []string{"canceled"}
		kind = remoteKindCanceled
	}
	m.kind = kind
	m.reasons = append([]string(nil), reasons...)
	m.mu.Unlock()
	m.cancel()
}

func (m *remoteMonitor) set(reasons []string) {
	m.setKind(remoteKindBlocked, reasons)
}

func (m *remoteMonitor) cause() (string, []string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.stopped {
		return "", nil, false
	}
	kind := m.kind
	if kind == "" {
		kind = remoteKindBlocked
	}
	return kind, append([]string(nil), m.reasons...), true
}

func (m *remoteMonitor) stop() {
	m.stopOnce.Do(func() {
		close(m.stopCh)
		m.cancel()
		m.wg.Wait()
	})
}

func (a *App) startRemoteMonitor(project string, task core.RemoteTask, reqCancel <-chan struct{}, extraCheck func() (string, []string)) (context.Context, *remoteMonitor) {
	ctx, cancel := context.WithCancel(context.Background())
	m := &remoteMonitor{cancel: cancel, stopCh: make(chan struct{})}
	if reqCancel != nil {
		select {
		case <-reqCancel:
			m.setKind(remoteKindCanceled, []string{remoteReasonCanceled})
		default:
		}
	}
	m.wg.Add(2)
	go func() {
		defer m.wg.Done()
		select {
		case <-reqCancel:
			m.setKind(remoteKindCanceled, []string{remoteReasonCanceled})
		case <-m.stopCh:
		}
	}()
	go func() {
		defer m.wg.Done()
		timer := time.NewTimer(30 * time.Millisecond)
		defer timer.Stop()
		for {
			select {
			case <-m.stopCh:
				return
			case <-ctx.Done():
				return
			case <-timer.C:
				if extraCheck != nil {
					if kind, reasons := extraCheck(); len(reasons) > 0 {
						m.setKind(kind, reasons)
						return
					}
				}
				st := a.resolveRemoteFromTask(project, task)
				if !remoteStateAllowsScan(st) {
					m.set(remoteBlockReasons(st))
					return
				}
				// Reset only after this round finishes so a slow check cannot
				// leave a queued tick that immediately spins the next round.
				timer.Reset(30 * time.Millisecond)
			}
		}
	}()
	return ctx, m
}

func stopOutcome(m *remoteMonitor, version *string) (remoteScanOutcome, bool) {
	if kind, reasons, ok := m.cause(); ok {
		return makeRemoteOutcome(kind, reasons, nil, version), true
	}
	return remoteScanOutcome{}, false
}

func (a *App) runRemoteScan(project string, task core.RemoteTask, snap *core.Snapshot, runID string, req CheckRequest, authCheck func() (bool, string), driftCheck func() bool, handoff []scanHandoffArtifact) (out remoteScanOutcome) {
	authDenied := func() (remoteScanOutcome, bool) {
		if authCheck == nil {
			return remoteScanOutcome{}, false
		}
		ok, reason := authCheck()
		if ok {
			return remoteScanOutcome{}, false
		}
		if reason == "" {
			reason = "untrusted_command"
		}
		return makeRemoteOutcome(remoteKindBlocked, []string{reason}, nil, nil), true
	}
	if denied, ok := authDenied(); ok {
		return denied
	}
	var credMeta struct {
		project, service, key, digest string
	}
	defer func() {
		// Credential reference metadata is only needed when a gate result could
		// otherwise be mistaken for a current pass. Non-pass outcomes must not
		// retain metadata that could trigger another credential read.
		if credMeta.digest != "" && !out.credentialResolved &&
			(out.kind == remoteKindOK || out.kind == remoteKindGateError) {
			out.credentialResolved = true
			out.credentialDigest = credMeta.digest
			out.credentialProject = credMeta.project
			out.credentialService = credMeta.service
			out.credentialKey = credMeta.key
		}
	}()
	offline := a.resolveRemoteFromTask(project, task)
	if offline.State == "unbound" {
		return makeRemoteOutcome(remoteKindUnbound, []string{"unbound"}, nil, nil)
	}
	if !remoteStateAllowsScan(offline) {
		return makeRemoteOutcome(remoteKindBlocked, remoteBlockReasons(offline), nil, nil)
	}
	if task.Binding.Service == nil || task.Binding.Key == nil || *task.Binding.Service == "" || *task.Binding.Key == "" {
		return makeRemoteOutcome(remoteKindBlocked, []string{"binding_unverified"}, nil, nil)
	}
	serviceID := *task.Binding.Service
	key := *task.Binding.Key
	reg, _, _, rerr := a.b.ReadServices()
	if rerr != nil {
		return makeRemoteOutcome(remoteKindBlocked, []string{"trust_unverified"}, nil, nil)
	}
	var svc core.ServiceRecord
	found := false
	for _, s := range reg.Services {
		if s.ID == serviceID {
			svc = s
			found = true
			break
		}
	}
	if !found || !svc.Trusted || svc.Revoked {
		return makeRemoteOutcome(remoteKindBlocked, []string{"trust_missing"}, nil, nil)
	}
	normOrigin, normPath, ok := normalizeOrigin(svc.Origin + svc.Path)
	if !ok || normOrigin != svc.Origin || normPath != svc.Path {
		return makeRemoteOutcome(remoteKindBlocked, []string{"trust_unverified"}, nil, nil)
	}
	baseURL := svc.Origin + svc.Path
	if denied, ok := authDenied(); ok {
		return denied
	}
	cred, cerr := a.b.ReadCredential(project, svc.ID, key)
	if cerr != nil {
		return makeRemoteOutcome(remoteKindBlocked, []string{errCode(cerr)}, nil, nil)
	}
	if cred.Project != project || cred.Service != svc.ID || cred.Key != key || cred.Identity == "" || cred.Token == "" {
		return makeRemoteOutcome(remoteKindBlocked, []string{"credential_invalid"}, nil, nil)
	}
	scopeOK := false
	for _, sc := range cred.Scopes {
		if sc == "scan" {
			scopeOK = true
			break
		}
	}
	gateOK := false
	for _, sc := range cred.Scopes {
		if sc == "gate" {
			gateOK = true
			break
		}
	}
	if !scopeOK || !gateOK {
		return makeRemoteOutcome(remoteKindBlocked, []string{"credential_forbidden"}, nil, nil)
	}
	credDigest := credentialReferenceDigest(cred)
	credMeta = struct{ project, service, key, digest string }{project: project, service: svc.ID, key: key, digest: credDigest}
	checkCredential := func() (string, []string) {
		curDigest, err := a.readCredentialReference(project, svc.ID, key)
		if err != nil {
			code := errCode(err)
			if code == "" {
				code = "credential_invalid"
			}
			return remoteKindIncomplete, []string{code}
		}
		if curDigest == "" || curDigest != credDigest {
			return remoteKindIncomplete, []string{"credential_changed"}
		}
		return "", nil
	}
	checkAuthOnly := func() (string, []string) {
		if authCheck != nil {
			ok, reason := authCheck()
			if !ok {
				if reason == "" {
					reason = "untrusted_command"
				}
				return remoteKindIncomplete, []string{reason}
			}
		}
		return "", nil
	}
	scanner, spathReason := scannerPathResolve(req.Scanner)
	if spathReason != "" {
		return makeRemoteOutcome(remoteKindBlocked, []string{spathReason}, nil, nil)
	}
	scannerResolved, scannerDigest, sfpReason := scannerFingerprint(req.Scanner)
	if sfpReason != "" {
		return makeRemoteOutcome(remoteKindBlocked, []string{sfpReason}, nil, nil)
	}
	if scannerResolved != scanner {
		scanner = scannerResolved
	}
	scannerStamp, stampReason := scannerStampNow(scanner)
	if stampReason != "" {
		return makeRemoteOutcome(remoteKindBlocked, []string{"scanner_invalid"}, nil, nil)
	}
	checkScanner := func() (string, []string) {
		cur, reason := scannerPathResolve(scanner)
		if reason != "" || cur != scannerStamp.resolved {
			return remoteKindIncomplete, []string{"scanner_changed"}
		}
		st, sreason := scannerStampNow(scanner)
		if sreason != "" || st.resolved != scannerStamp.resolved || st.size != scannerStamp.size || !st.modTime.Equal(scannerStamp.modTime) {
			return remoteKindIncomplete, []string{"scanner_changed"}
		}
		return "", nil
	}
	checkDrift := func() (string, []string) {
		if driftCheck != nil && driftCheck() {
			return remoteKindIncomplete, []string{"input_changed"}
		}
		return "", nil
	}
	checkRuntime := func() (string, []string) {
		if kind, reasons := checkAuthOnly(); len(reasons) > 0 {
			return kind, reasons
		}
		if kind, reasons := checkCredential(); len(reasons) > 0 {
			return kind, reasons
		}
		if kind, reasons := checkScanner(); len(reasons) > 0 {
			return kind, reasons
		}
		return checkDrift()
	}
	timeout := req.RemoteTimeout
	if timeout <= 0 {
		timeout = defaultRemoteTimeout
	}
	deadline := time.Now().Add(timeout)
	ctx, mon := a.startRemoteMonitor(project, task, req.Cancel, checkRuntime)
	defer mon.stop()
	checkStop := func(version *string) (remoteScanOutcome, bool) {
		if req.Cancel != nil {
			select {
			case <-req.Cancel:
				mon.setKind(remoteKindCanceled, []string{remoteReasonCanceled})
			default:
			}
		}
		if out, ok := stopOutcome(mon, version); ok {
			return out, true
		}
		if kind, reasons := checkRuntime(); len(reasons) > 0 {
			mon.setKind(kind, reasons)
			return makeRemoteOutcome(kind, reasons, nil, version), true
		}
		st := a.resolveRemoteFromTask(project, task)
		if remoteStateAllowsScan(st) {
			return remoteScanOutcome{}, false
		}
		reasons := remoteBlockReasons(st)
		mon.set(reasons)
		return makeRemoteOutcome(remoteKindBlocked, reasons, nil, version), true
	}
	api, aerr := newSonarAPI(svc.Origin, svc.Path, cred.Token)
	if aerr != nil {
		return makeRemoteOutcome(remoteKindBlocked, []string{"trust_unverified"}, nil, nil)
	}
	defer api.close()

	// Unauthenticated connection/route probe: detects portal redirects, SSO
	// prompts and login HTML before any credential is sent anywhere.
	if out, stop := checkStop(nil); stop {
		return out
	}
	stCode, body, code := api.get(ctx, deadline, "/api/system/status", nil, false)
	if code != "" {
		if out, stop := stopOutcome(mon, nil); stop {
			return out
		}
		if code == "canceled" {
			return makeRemoteOutcome(remoteKindCanceled, []string{remoteReasonCanceled}, nil, nil)
		}
		if code == "remote_timeout" {
			return makeRemoteOutcome(remoteKindBlocked, []string{"remote_timeout"}, nil, nil)
		}
		if code == "not_found" {
			code = "connection_failed"
		}
		return makeRemoteOutcome(remoteKindBlocked, []string{code}, nil, nil)
	}
	if stCode != http.StatusOK {
		return makeRemoteOutcome(remoteKindBlocked, []string{"invalid_response"}, nil, nil)
	}
	var statusDoc struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(body, &statusDoc); err != nil || statusDoc.Status == "" {
		return makeRemoteOutcome(remoteKindBlocked, []string{"invalid_response"}, nil, nil)
	}
	if strings.ToUpper(statusDoc.Status) != "UP" {
		return makeRemoteOutcome(remoteKindBlocked, []string{"sonar_unavailable"}, nil, nil)
	}

	// Authenticated project/connection verification.
	if out, stop := checkStop(nil); stop {
		return out
	}
	q := url.Values{}
	q.Set("component", key)
	_, body, code = api.get(ctx, deadline, "/api/components/show", q, true)
	if code != "" {
		if out, stop := stopOutcome(mon, nil); stop {
			return out
		}
		if code == "canceled" {
			return makeRemoteOutcome(remoteKindCanceled, []string{remoteReasonCanceled}, nil, nil)
		}
		if code == "not_found" {
			code = "project_unverified"
		}
		if code == "remote_timeout" {
			return makeRemoteOutcome(remoteKindBlocked, []string{"remote_timeout"}, nil, nil)
		}
		return makeRemoteOutcome(remoteKindBlocked, []string{code}, nil, nil)
	}
	var componentDoc struct {
		Component *struct {
			Key string `json:"key"`
		} `json:"component"`
	}
	if err := json.Unmarshal(body, &componentDoc); err != nil || componentDoc.Component == nil || componentDoc.Component.Key != key {
		return makeRemoteOutcome(remoteKindBlocked, []string{"project_unverified"}, nil, nil)
	}
	if out, stop := checkStop(nil); stop {
		return out
	}

	scratch, serr := a.b.CreateScratchDir("sonar-" + safePrefix(runID))
	if serr != nil {
		return makeRemoteOutcome(remoteKindBlocked, []string{"state_error"}, nil, nil)
	}
	cleaned := false
	keepScratch := false
	defer func() {
		if !cleaned && !keepScratch {
			_ = a.b.CleanupDir(scratch)
		}
	}()

	// Version probe uses a clean environment with no credential.
	if !time.Now().Before(deadline) {
		return makeRemoteOutcome(remoteKindIncomplete, []string{"remote_timeout"}, nil, nil)
	}
	vTimeout := remoteVersionTimeout
	if rem := time.Until(deadline); rem < vTimeout {
		vTimeout = rem
	}
	if vTimeout <= 0 {
		return makeRemoteOutcome(remoteKindIncomplete, []string{"remote_timeout"}, nil, nil)
	}
	vres := a.b.RunProcessExec(core.ExecSpec{
		Dir: scratch, ScratchRoot: filepath.Join(scratch, "version"), Argv: []string{scanner, "--version"},
		Timeout: vTimeout, Grace: 2 * time.Second, MaxStdout: 64 << 10, MaxStderr: 64 << 10, Cancel: ctx.Done(),
	})
	if vres.CleanupUnconfirmed || vres.LeftoverDir != "" {
		keepScratch = true
		if vres.CleanupUnconfirmed {
			return makeRemoteOutcome(remoteKindIncomplete, []string{"cleanup_unconfirmed"}, nil, nil)
		}
		return makeRemoteOutcome(remoteKindIncomplete, []string{"process_leak"}, nil, nil)
	}
	if out, stop := stopOutcome(mon, nil); stop {
		return out
	}
	if vres.Canceled {
		return makeRemoteOutcome(remoteKindCanceled, []string{remoteReasonCanceled}, nil, nil)
	}
	if vres.TimedOut {
		return makeRemoteOutcome(remoteKindIncomplete, []string{"scanner_timeout"}, nil, nil)
	}
	if vres.OutputLimit {
		return makeRemoteOutcome(remoteKindIncomplete, []string{"scanner_output_limit"}, nil, nil)
	}
	if vres.MissingTool {
		return makeRemoteOutcome(remoteKindBlocked, []string{remoteReasonScannerMissing}, nil, nil)
	}
	if vres.StartError != "" || !vres.HasExit {
		return makeRemoteOutcome(remoteKindBlocked, []string{"scanner_start_failed"}, nil, nil)
	}
	if vres.ExitCode != 0 {
		return makeRemoteOutcome(remoteKindBlocked, []string{"scanner_version_failed"}, nil, nil)
	}
	combined := append(append([]byte(nil), vres.Stdout...), vres.Stderr...)
	vm := sonarVersionRe.FindSubmatch(combined)
	if len(vm) < 2 {
		return makeRemoteOutcome(remoteKindBlocked, []string{"scanner_version_unverified"}, nil, nil)
	}
	versionStr := string(vm[1])
	versionPtr := &versionStr
	if out, stop := checkStop(versionPtr); stop {
		return out
	}

	// Fresh isolated source copy and scanner working directory per run.
	scanSource := filepath.Join(scratch, "source")
	scanWork := filepath.Join(scratch, "scannerwork")
	if err := os.Mkdir(scanWork, 0o700); err != nil {
		return makeRemoteOutcome(remoteKindBlocked, []string{"state_error"}, nil, versionPtr)
	}
	if err := a.b.Materialize(snap, scanSource); err != nil {
		return makeRemoteOutcome(remoteKindIncomplete, []string{"snapshot_error"}, nil, versionPtr)
	}
	if err := os.RemoveAll(filepath.Join(scanSource, ".scannerwork")); err != nil {
		return makeRemoteOutcome(remoteKindBlocked, []string{"state_error"}, nil, versionPtr)
	}
	expectedManifest := snapshotScannerManifest(snap)
	actualManifest, merr := manifestFromDirectory(scanSource)
	if merr != nil || !sameManifest(expectedManifest, actualManifest) {
		return makeRemoteOutcome(remoteKindIncomplete, []string{"snapshot_error"}, nil, versionPtr)
	}
	sourceManifestDigest := manifestDigestFromMap(expectedManifest)
	handoffRoot := filepath.Join(scratch, "coverage-handoff")
	handoffPaths, herr := writeScanHandoff(handoffRoot, handoff)
	if herr != nil {
		return makeRemoteOutcome(remoteKindIncomplete, []string{"state_error"}, nil, versionPtr)
	}
	handoffDigest := handoffManifestDigest(handoff)
	scannerInput := scannerInputDigest(sourceManifestDigest, handoffDigest, versionStr, baseURL, key)
	if sourceManifestDigest == "" || handoffDigest == "" || scannerInput == "" {
		return makeRemoteOutcome(remoteKindIncomplete, []string{"snapshot_error"}, nil, versionPtr)
	}
	// Synchronous confirmation immediately after materialization and before
	// any command/env construction for the Scanner: never rely only on the
	// background monitor between snapshot materialization and process launch.
	if out, stop := checkStop(versionPtr); stop {
		return out
	}
	args := []string{
		scanner,
		"-Dsonar.host.url=" + baseURL,
		"-Dsonar.projectKey=" + key,
		"-Dsonar.projectBaseDir=" + scanSource,
		"-Dsonar.working.directory=" + scanWork,
		"-Dsonar.scm.disabled=true",
	}
	args = append(args, coverageScannerArgs(handoffPaths)...)
	extraEnv := []string{"SONAR_TOKEN=" + cred.Token, "SONAR_HOST_URL=" + baseURL}
	if !time.Now().Before(deadline) {
		return makeRemoteOutcome(remoteKindIncomplete, []string{"remote_timeout"}, nil, versionPtr)
	}
	// Tighten the check to the actual launch boundary as well, still without
	// handing the environment to the process if any authorization/credential/
	// binding fact changed in between.
	if out, stop := checkStop(versionPtr); stop {
		return out
	}
	remaining := time.Until(deadline)
	execRes := a.b.RunProcessExec(core.ExecSpec{
		Dir: scanSource, ScratchRoot: filepath.Join(scratch, "scanexec"), Argv: args,
		Timeout: remaining, Grace: 2 * time.Second, MaxStdout: 8 << 20, MaxStderr: 1 << 20,
		Cancel: ctx.Done(), ExtraEnv: extraEnv,
	})
	if execRes.CleanupUnconfirmed || execRes.LeftoverDir != "" {
		keepScratch = true
		if execRes.CleanupUnconfirmed {
			return makeRemoteOutcome(remoteKindIncomplete, []string{"cleanup_unconfirmed"}, nil, versionPtr)
		}
		return makeRemoteOutcome(remoteKindIncomplete, []string{"process_leak"}, nil, versionPtr)
	}
	if out, stop := stopOutcome(mon, versionPtr); stop {
		return out
	}
	if execRes.Canceled {
		return makeRemoteOutcome(remoteKindCanceled, []string{remoteReasonCanceled}, nil, versionPtr)
	}
	if execRes.TimedOut {
		return makeRemoteOutcome(remoteKindIncomplete, []string{"scanner_timeout"}, nil, versionPtr)
	}
	if execRes.OutputLimit {
		return makeRemoteOutcome(remoteKindIncomplete, []string{"scanner_output_limit"}, nil, versionPtr)
	}
	if execRes.ProcessLeak {
		keepScratch = true
		return makeRemoteOutcome(remoteKindIncomplete, []string{"process_leak"}, nil, versionPtr)
	}
	if execRes.MissingTool {
		return makeRemoteOutcome(remoteKindBlocked, []string{remoteReasonScannerMissing}, nil, versionPtr)
	}
	if execRes.StartError != "" || !execRes.HasExit {
		return makeRemoteOutcome(remoteKindBlocked, []string{"scanner_start_failed"}, nil, versionPtr)
	}
	if execRes.ExitCode != 0 {
		return makeRemoteOutcome(remoteKindIncomplete, []string{"scanner_failed"}, nil, versionPtr)
	}
	if out, stop := checkStop(versionPtr); stop {
		return out
	}

	reportPath := filepath.Join(scanWork, "report-task.txt")
	reportRaw, rerr := a.b.ReadFileNoSymlinkAbs(reportPath)
	if rerr != nil {
		return makeRemoteOutcome(remoteKindIncomplete, []string{"scanner_report_missing"}, nil, versionPtr)
	}
	if len(reportRaw) > maxScannerReportBytes {
		return makeRemoteOutcome(remoteKindIncomplete, []string{"scanner_report_invalid"}, nil, versionPtr)
	}
	taskID, reportReason := parseScannerReport(reportRaw, key, svc.Origin, svc.Path)
	if reportReason != "" {
		return makeRemoteOutcome(remoteKindIncomplete, []string{reportReason}, nil, versionPtr)
	}
	// Clean isolated source/scanner directory before any further network call.
	cleaned = true
	if cerr := a.b.CleanupDir(scratch); cerr != nil {
		keepScratch = true
		return makeRemoteOutcome(remoteKindIncomplete, []string{"cleanup_unconfirmed"}, nil, versionPtr)
	}

	// Strictly poll this run's ceTaskId; never fallback to latest or projectKey.
	analysisID := ""
	interval := remotePollInterval
	for {
		if out, stop := checkStop(versionPtr); stop {
			return out
		}
		if !time.Now().Before(deadline) {
			return makeRemoteOutcome(remoteKindIncomplete, []string{"task_timeout"}, nil, versionPtr)
		}
		q := url.Values{}
		q.Set("id", taskID)
		_, body, code = api.get(ctx, deadline, "/api/ce/task", q, true)
		if code != "" {
			if out, stop := stopOutcome(mon, versionPtr); stop {
				return out
			}
			if code == "canceled" {
				return makeRemoteOutcome(remoteKindCanceled, []string{remoteReasonCanceled}, nil, versionPtr)
			}
			if code == "remote_timeout" {
				return makeRemoteOutcome(remoteKindIncomplete, []string{"task_timeout"}, nil, versionPtr)
			}
			if code == "not_found" {
				return makeRemoteOutcome(remoteKindIncomplete, []string{"submission_unverified"}, nil, versionPtr)
			}
			kind := remoteKindIncomplete
			if code == "portal_redirect" || code == "portal_auth_required" || code == "portal_login_page" || code == "credential_invalid" || code == "credential_forbidden" {
				kind = remoteKindBlocked
			}
			return makeRemoteOutcome(kind, []string{code}, nil, versionPtr)
		}
		if out, stop := checkStop(versionPtr); stop {
			return out
		}
		var taskDoc struct {
			Task *struct {
				ID             string `json:"id"`
				ComponentKey   string `json:"componentKey"`
				Status         string `json:"status"`
				AnalysisID     string `json:"analysisId"`
				SubmitterLogin string `json:"submitterLogin"`
			} `json:"task"`
		}
		if err := json.Unmarshal(body, &taskDoc); err != nil || taskDoc.Task == nil {
			return makeRemoteOutcome(remoteKindIncomplete, []string{"invalid_response"}, nil, versionPtr)
		}
		t := taskDoc.Task
		if t.ID != taskID || t.ComponentKey != key {
			return makeRemoteOutcome(remoteKindIncomplete, []string{"submission_mismatch"}, nil, versionPtr)
		}
		if t.SubmitterLogin == "" {
			return makeRemoteOutcome(remoteKindIncomplete, []string{"submission_unverified"}, nil, versionPtr)
		}
		if t.SubmitterLogin != cred.Identity {
			return makeRemoteOutcome(remoteKindIncomplete, []string{"submission_mismatch"}, nil, versionPtr)
		}
		switch t.Status {
		case "PENDING", "IN_PROGRESS":
			wait := interval
			if rem := time.Until(deadline); rem < wait {
				wait = rem
			}
			if wait <= 0 {
				return makeRemoteOutcome(remoteKindIncomplete, []string{"task_timeout"}, nil, versionPtr)
			}
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				if out, stop := stopOutcome(mon, versionPtr); stop {
					return out
				}
				return makeRemoteOutcome(remoteKindCanceled, []string{remoteReasonCanceled}, nil, versionPtr)
			case <-timer.C:
			}
		case "SUCCESS":
			if t.AnalysisID == "" || !safeRemoteIDRe.MatchString(t.AnalysisID) {
				return makeRemoteOutcome(remoteKindIncomplete, []string{"analysis_missing"}, nil, versionPtr)
			}
			analysisID = t.AnalysisID
		case "FAILED":
			return makeRemoteOutcome(remoteKindIncomplete, []string{"task_failed"}, nil, versionPtr)
		case "CANCELED":
			return makeRemoteOutcome(remoteKindIncomplete, []string{"task_canceled"}, nil, versionPtr)
		default:
			return makeRemoteOutcome(remoteKindIncomplete, []string{"task_unverified"}, nil, versionPtr)
		}
		if analysisID != "" {
			break
		}
	}

	// Query the gate only by the analysisId returned for this same task.
	if out, stop := checkStop(versionPtr); stop {
		return out
	}
	if !time.Now().Before(deadline) {
		return makeRemoteOutcome(remoteKindIncomplete, []string{"remote_timeout"}, nil, versionPtr)
	}
	q = url.Values{}
	q.Set("analysisId", analysisID)
	_, body, code = api.get(ctx, deadline, "/api/qualitygates/project_status", q, true)
	if code != "" {
		if out, stop := stopOutcome(mon, versionPtr); stop {
			return out
		}
		if code == "canceled" {
			return makeRemoteOutcome(remoteKindCanceled, []string{remoteReasonCanceled}, nil, versionPtr)
		}
		if code == "not_found" {
			return makeRemoteOutcome(remoteKindIncomplete, []string{"gate_unknown"}, nil, versionPtr)
		}
		kind := remoteKindIncomplete
		if code == "portal_redirect" || code == "portal_auth_required" || code == "portal_login_page" || code == "credential_invalid" || code == "credential_forbidden" {
			kind = remoteKindBlocked
		}
		return makeRemoteOutcome(kind, []string{code}, nil, versionPtr)
	}
	var gateDoc struct {
		ProjectStatus *struct {
			Status            string `json:"status"`
			IgnoredConditions *bool  `json:"ignoredConditions"`
			Conditions        []struct {
				Status         string `json:"status"`
				MetricKey      string `json:"metricKey"`
				Comparator     string `json:"comparator"`
				ErrorThreshold string `json:"errorThreshold"`
				ActualValue    string `json:"actualValue"`
			} `json:"conditions"`
		} `json:"projectStatus"`
	}
	if err := json.Unmarshal(body, &gateDoc); err != nil || gateDoc.ProjectStatus == nil || gateDoc.ProjectStatus.Status == "" {
		return makeRemoteOutcome(remoteKindIncomplete, []string{"gate_unknown"}, nil, versionPtr)
	}
	if out, stop := checkStop(versionPtr); stop {
		return out
	}
	ev := &remoteEquivEvidence{
		TaskID: taskID, AnalysisID: analysisID, GateStatus: gateDoc.ProjectStatus.Status,
		SnapshotManifestDigest: sourceManifestDigest, HandoffManifestDigest: handoffDigest,
		ScannerInputDigest: scannerInput, ScannerVersion: versionStr,
		ScannerResolved: scannerResolved, ScannerDigest: scannerDigest,
	}
	if gateDoc.ProjectStatus.IgnoredConditions != nil {
		ev.IgnoredConditionsPresent = true
		ev.IgnoredConditions = *gateDoc.ProjectStatus.IgnoredConditions
	}
	for _, c := range gateDoc.ProjectStatus.Conditions {
		ev.Conditions = append(ev.Conditions, remoteGateCondition{
			Status: c.Status, MetricKey: c.MetricKey, Comparator: c.Comparator,
			ErrorThreshold: c.ErrorThreshold, ActualValue: c.ActualValue,
		})
	}
	switch gateDoc.ProjectStatus.Status {
	case "OK":
		gate := "OK"
		r := makeRemoteOutcome(remoteKindOK, nil, &gate, versionPtr)
		r.evidence = ev
		return r
	case "ERROR":
		gate := "ERROR"
		r := makeRemoteOutcome(remoteKindGateError, []string{remoteReasonGateFailed}, &gate, versionPtr)
		r.evidence = ev
		return r
	default:
		return makeRemoteOutcome(remoteKindIncomplete, []string{"gate_unknown"}, nil, versionPtr)
	}
}

func (a *App) remoteCredentialChangedReason(project string, out *remoteScanOutcome) string {
	if out == nil || !out.credentialResolved || out.credentialDigest == "" {
		return ""
	}
	curDigest, err := a.readCredentialReference(project, out.credentialService, out.credentialKey)
	if err != nil {
		reason := errCode(err)
		if reason == "" {
			reason = "credential_invalid"
		}
		return reason
	}
	if curDigest == "" || curDigest != out.credentialDigest {
		return "credential_changed"
	}
	return ""
}

func parseScannerReport(raw []byte, key, baseOrigin, basePath string) (string, string) {
	lines := strings.Split(string(raw), "\n")
	vals := map[string]string{}
	for _, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			return "", "scanner_report_invalid"
		}
		k := strings.TrimSpace(line[:idx])
		v := line[idx+1:]
		if k == "" {
			return "", "scanner_report_invalid"
		}
		if _, dup := vals[k]; dup {
			return "", "scanner_report_invalid"
		}
		vals[k] = v
	}
	pk, ok1 := vals["projectKey"]
	su, ok2 := vals["serverUrl"]
	tid, ok3 := vals["ceTaskId"]
	if !ok1 || !ok2 || !ok3 || pk == "" || su == "" || tid == "" {
		return "", "scanner_report_invalid"
	}
	if pk != key {
		return "", "scanner_report_mismatch"
	}
	o, p, ok := normalizeOrigin(su)
	if !ok {
		return "", "scanner_report_mismatch"
	}
	p = strings.TrimSuffix(p, "/")
	bp := strings.TrimSuffix(basePath, "/")
	if o != baseOrigin || p != bp {
		return "", "scanner_report_mismatch"
	}
	if !safeRemoteIDRe.MatchString(tid) {
		return "", "scanner_report_invalid"
	}
	return tid, ""
}
