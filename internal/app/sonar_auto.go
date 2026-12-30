package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

// autoAuthState is the in-memory snapshot of one valid protected automatic
// Sonar authorization. It is never persisted; every run re-reads the record.
type autoAuthState struct {
	record *core.AutoScanAuthorization
	digest string
	stamp  scannerStamp
}

type scannerStamp struct {
	resolved string
	size     int64
	modTime  time.Time
}

type remoteGateCondition struct {
	Status         string
	MetricKey      string
	Comparator     string
	ErrorThreshold string
	ActualValue    string
}

// remoteEquivEvidence binds one CE task/analysisId gate readback and the
// actual scanner input manifest of this run. It is in-memory only and is never
// reused across runs.
type remoteEquivEvidence struct {
	TaskID                   string
	AnalysisID               string
	GateStatus               string
	IgnoredConditions        bool
	IgnoredConditionsPresent bool
	Conditions               []remoteGateCondition
	SnapshotManifestDigest   string
	HandoffManifestDigest    string
	ScannerInputDigest       string
	ScannerVersion           string
	ScannerResolved          string
	ScannerDigest            string
}

type scanHandoffArtifact struct {
	CheckID string
	Name    string
	Kind    string
	Format  string
	Digest  string
	Data    []byte
}

func cloneAutoAuthorization(rec *core.AutoScanAuthorization) core.AutoScanAuthorization {
	if rec == nil {
		return core.AutoScanAuthorization{}
	}
	out := *rec
	out.Mappings = make([]core.AutoEquivalenceMapping, len(rec.Mappings))
	copy(out.Mappings, rec.Mappings)
	return out
}

func autoAuthorizationDigest(rec *core.AutoScanAuthorization) string {
	if rec == nil {
		return ""
	}
	c := cloneAutoAuthorization(rec)
	if c.Mappings == nil {
		c.Mappings = []core.AutoEquivalenceMapping{}
	}
	sort.Slice(c.Mappings, func(i, j int) bool { return c.Mappings[i].Check < c.Mappings[j].Check })
	b, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return core.DigestBytes(b)
}

func scannerFingerprint(raw string) (resolved, digest, reason string) {
	resolved, reason = scannerPathResolve(raw)
	if reason != "" {
		return "", "", reason
	}
	f, err := os.Open(resolved)
	if err != nil {
		return "", "", "scanner_invalid"
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", "", "scanner_invalid"
	}
	return resolved, hex.EncodeToString(h.Sum(nil)), ""
}

func scannerStampNow(raw string) (scannerStamp, string) {
	resolved, reason := scannerPathResolve(raw)
	if reason != "" {
		return scannerStamp{}, reason
	}
	fi, err := os.Stat(resolved)
	if err != nil || !fi.Mode().IsRegular() {
		return scannerStamp{}, "scanner_invalid"
	}
	return scannerStamp{resolved: resolved, size: fi.Size(), modTime: fi.ModTime()}, ""
}

// validateAutoAuthorizationIdentity checks the protected authorization record
// against the current authoritative binding, service trust and scanner.
// fullScanner re-hashes the scanner; otherwise the captured stat identity is
// compared, which catches replacement without hashing on every monitor tick.
func (a *App) validateAutoAuthorizationIdentity(project, root string, rec *core.AutoScanAuthorization, fullScanner bool, want *scannerStamp) (scannerStamp, string) {
	if rec == nil || rec.Schema != 1 || !rec.Enabled || rec.Revision < 1 {
		return scannerStamp{}, "authorization_changed"
	}
	if rec.Project != project {
		return scannerStamp{}, "authorization_changed"
	}
	// Repository authorization is authoritative even for the original root:
	// if a repository record exists, its disable/revision/identity must match
	// and the current workspace must still belong to that repository identity.
	repoRec, rerr := a.b.ReadRepoAuthorization(project)
	if rerr != nil {
		return scannerStamp{}, "authorization_changed"
	}
	if repoRec != nil {
		if !repoRec.Enabled || repoRec.Project != project || canonicalPath(repoRec.Root) != canonicalPath(rec.Root) {
			return scannerStamp{}, "authorization_changed"
		}
		// A repository authorization record is authoritative. Legacy single-root
		// records with zero repository revision/missing repository identity must
		// never be promoted or revived once such a record exists; only an
		// explicit sonar authorize after the current repository revision/identity
		// may bind automatic upload again.
		if rec.RepoAuthRevision < 1 || rec.RepoIdentity == "" || rec.RepoCommonDir == "" ||
			rec.RepoAuthRevision != repoRec.Revision || rec.RepoIdentity != repoRec.RepoIdentity || rec.RepoCommonDir != repoRec.RepoCommonDir {
			return scannerStamp{}, "authorization_changed"
		}
		if canonicalPath(rec.Root) == canonicalPath(root) {
			info, reason := a.b.WorktreeRepoIdentity(root)
			if reason != "" || info == nil || info.RepoIdentity != repoRec.RepoIdentity || info.CommonDir != repoRec.RepoCommonDir {
				return scannerStamp{}, "authorization_changed"
			}
		} else {
			share, reason := a.sharedRepoAccess(project, root, rec.Root)
			if reason != "" || share == nil || !share.Shared ||
				share.Identity != repoRec.RepoIdentity || share.CommonDir != repoRec.RepoCommonDir {
				return scannerStamp{}, "authorization_changed"
			}
		}
	} else {
		if rec.RepoAuthRevision > 0 || rec.RepoIdentity != "" || rec.RepoCommonDir != "" {
			return scannerStamp{}, "authorization_changed"
		}
		if canonicalPath(rec.Root) != canonicalPath(root) {
			return scannerStamp{}, "authorization_changed"
		}
	}
	binding, br := a.bindingSnapshot(project)
	if binding.Unverified || binding.Ambiguous || !binding.HasRecord || br == nil || !br.Exists || br.Unreadable || binding.Revision == nil {
		return scannerStamp{}, "binding_changed"
	}
	if br.Service == nil || br.Key == nil || *br.Service != rec.Service || *br.Key != rec.Key || br.Revision != rec.BindingRevision {
		return scannerStamp{}, "binding_changed"
	}
	tr := a.trustSnapshotFor(rec.Service)
	if tr.Unverified {
		return scannerStamp{}, "trust_unverified"
	}
	if !tr.Exists || !tr.Trusted {
		if tr.Revoked {
			return scannerStamp{}, "trust_revoked"
		}
		return scannerStamp{}, "trust_missing"
	}
	if tr.Revision == nil || *tr.Revision != rec.TrustRevision {
		return scannerStamp{}, "trust_changed"
	}
	if fullScanner || want == nil {
		resolved, digest, reason := scannerFingerprint(rec.Scanner)
		if reason != "" || resolved != rec.Scanner || digest != rec.ScannerDigest {
			return scannerStamp{}, "scanner_changed"
		}
		st, sreason := scannerStampNow(rec.Scanner)
		if sreason != "" {
			return scannerStamp{}, "scanner_changed"
		}
		return st, ""
	}
	st, reason := scannerStampNow(rec.Scanner)
	if reason != "" || st.resolved != want.resolved || st.size != want.size || !st.modTime.Equal(want.modTime) {
		return scannerStamp{}, "scanner_changed"
	}
	if st.resolved != rec.Scanner {
		return scannerStamp{}, "scanner_changed"
	}
	return st, ""
}

// resolveAutoAuthorization returns a valid current authorization for automatic
// ordinary check/recheck decisions, or nil when it is absent/invalid. Any
// absent or mismatched authorization produces no remote activity at all.
func (a *App) acquireStateLockWait(name string) (func(), error) {
	deadline := time.Now().Add(2 * time.Second)
	for {
		unlock, err := a.b.AcquireLock(name)
		if err == nil {
			return unlock, nil
		}
		if errCode(err) != "lock_busy" || time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (a *App) resolveAutoAuthorization(project, root string, localAuth func() (bool, string)) *autoAuthState {
	// Fast absent check: unconfigured/legacy projects never create a lock or
	// touch credentials/scanner/network.
	if rec0, err0 := a.b.ReadAutoAuthorization(project); err0 != nil || rec0 == nil || !rec0.Enabled {
		return nil
	}
	unlock, lerr := a.acquireStateLockWait("sonar")
	if lerr != nil {
		return nil
	}
	defer unlock()
	rec, err := a.b.ReadAutoAuthorization(project)
	if err != nil || rec == nil || !rec.Enabled {
		return nil
	}
	if ok, _ := localAuth(); !ok {
		return nil
	}
	stamp, reason := a.validateAutoAuthorizationIdentity(project, root, rec, true, nil)
	if reason != "" {
		return nil
	}
	cp := cloneAutoAuthorization(rec)
	return &autoAuthState{record: &cp, digest: autoAuthorizationDigest(&cp), stamp: stamp}
}

// autoAuthorizationFreshReason revalidates a previously valid automation
// authorization in flight, including its full canonical digest (so any
// mapping change, re-authorization or disable makes it stale).
func (a *App) autoAuthorizationFreshReason(state *autoAuthState, project, root string) string {
	if state == nil || state.record == nil || state.digest == "" {
		return "authorization_changed"
	}
	unlock, lerr := a.acquireStateLockWait("sonar")
	if lerr != nil {
		return "authorization_changed"
	}
	defer unlock()
	cur, err := a.b.ReadAutoAuthorization(project)
	if err != nil || cur == nil {
		return "authorization_changed"
	}
	if autoAuthorizationDigest(cur) != state.digest {
		return "authorization_changed"
	}
	if _, reason := a.validateAutoAuthorizationIdentity(project, root, cur, false, &state.stamp); reason != "" {
		return reason
	}
	return ""
}

func sonarMetricKeyValid(key string) bool {
	if key == "" || len(key) > 128 || strings.HasPrefix(key, "new_") {
		return false
	}
	for i, r := range key {
		if i == 0 {
			if r < 'a' || r > 'z' {
				return false
			}
			continue
		}
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_') {
			return false
		}
	}
	return true
}

func decimalFractionDigits(canonical string) int {
	if i := strings.IndexByte(canonical, '.'); i >= 0 {
		return len(canonical) - i - 1
	}
	return 0
}

func parseCanonicalDecimalRat(s string) (*big.Rat, bool) {
	canon, err := core.CanonicalDecimal(s)
	if err != nil {
		return nil, false
	}
	digits := canon
	neg := false
	if strings.HasPrefix(digits, "-") {
		neg = true
		digits = digits[1:]
	}
	frac := 0
	if i := strings.IndexByte(digits, '.'); i >= 0 {
		frac = len(digits) - i - 1
		digits = digits[:i] + digits[i+1:]
	}
	if digits == "" {
		return nil, false
	}
	n := new(big.Int)
	if _, ok := n.SetString(digits, 10); !ok {
		return nil, false
	}
	if neg {
		n.Neg(n)
	}
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(frac)), nil)
	return new(big.Rat).SetFrac(n, scale), true
}

func compareCanonicalDecimals(a, b string) (int, bool) {
	ra, ok := parseCanonicalDecimalRat(a)
	if !ok {
		return 0, false
	}
	rb, ok := parseCanonicalDecimalRat(b)
	if !ok {
		return 0, false
	}
	return ra.Cmp(rb), true
}

// equivalenceCheckShape enforces the narrow Sonar-first contract: a pure
// project-wide single required metric threshold check with no custom findings,
// tests, attachments, inputs, rule source or extra environment prerequisites.
func equivalenceCheckShape(chk core.Check, rc resolvedCheck) (core.MetricReq, string, int, bool) {
	if rc.AuthCode != "" || !rc.HasTrusted || rc.MissingEntry {
		return core.MetricReq{}, "", 0, false
	}
	if !chk.ProjectMetric || len(chk.Scope) != 0 {
		return core.MetricReq{}, "", 0, false
	}
	if chk.Source != nil || len(chk.Inputs) != 0 || len(chk.Requires) != 0 {
		return core.MetricReq{}, "", 0, false
	}
	if rc.Req.TestsRequired || len(rc.Req.Attachments) != 0 || len(rc.Req.FindingExits) != 0 {
		return core.MetricReq{}, "", 0, false
	}
	if len(rc.Req.Metrics) != 1 {
		return core.MetricReq{}, "", 0, false
	}
	m := rc.Req.Metrics[0]
	if m.Name == "" || m.Unit == "" || !m.Required || m.Op == nil || m.Limit == nil {
		return core.MetricReq{}, "", 0, false
	}
	if *m.Op != "gte" && *m.Op != "lte" {
		return core.MetricReq{}, "", 0, false
	}
	canon, err := core.CanonicalDecimal(*m.Limit)
	if err != nil || canon != *m.Limit {
		return core.MetricReq{}, "", 0, false
	}
	prec := decimalFractionDigits(canon)
	if prec < 0 || prec > 18 {
		return core.MetricReq{}, "", 0, false
	}
	return m, canon, prec, true
}

func equivalenceSemanticDigest(project string, chk core.Check, rc resolvedCheck) string {
	normS := func(xs []string) []string {
		if len(xs) == 0 {
			return nil
		}
		return xs
	}
	normI := func(xs []int) []int {
		if len(xs) == 0 {
			return nil
		}
		return xs
	}
	normM := func(xs []core.MetricReq) []core.MetricReq {
		if len(xs) == 0 {
			return nil
		}
		return xs
	}
	normA := func(xs []core.AttachmentReq) []core.AttachmentReq {
		if len(xs) == 0 {
			return nil
		}
		return xs
	}
	doc := struct {
		Project          string               `json:"project"`
		ID               string               `json:"id"`
		ProjectMetric    bool                 `json:"projectMetric"`
		Module           string               `json:"module"`
		Analysis         string               `json:"analysis"`
		Rule             string               `json:"rule"`
		Version          string               `json:"version"`
		Source           *string              `json:"source"`
		Required         bool                 `json:"required"`
		Scope            []string             `json:"scope"`
		Requires         []string             `json:"requires"`
		Argv             []string             `json:"argv"`
		Inputs           []string             `json:"inputs"`
		Report           *string              `json:"report"`
		Tests            bool                 `json:"tests"`
		FindingExits     []int                `json:"findingExits"`
		Severity         string               `json:"severity"`
		TimeoutSeconds   int                  `json:"timeoutSeconds"`
		Metrics          []core.MetricReq     `json:"metrics"`
		Attachments      []core.AttachmentReq `json:"attachments"`
		RemoteRequired   bool                 `json:"remoteRequired"`
		Tool             string               `json:"tool"`
		Adapter          string               `json:"adapter"`
		Profile          string               `json:"profile"`
		RuleDigest       string               `json:"ruleDigest"`
		IdentityVersion  string               `json:"identityVersion"`
		EnvDigest        string               `json:"envDigest"`
		DepDigest        string               `json:"depDigest"`
		EffectiveReport  string               `json:"effectiveReport"`
		EffectiveReq     bool                 `json:"effectiveRequired"`
		EffectiveTests   bool                 `json:"effectiveTests"`
		EffectiveExplain string               `json:"effectiveSeverity"`
		EffectiveExits   []int                `json:"effectiveExits"`
		EffectiveAtts    []core.AttachmentReq `json:"effectiveAttachments"`
		EffectiveMetrics []core.MetricReq     `json:"effectiveMetrics"`
		EffectiveTimeout int                  `json:"effectiveTimeout"`
	}{
		Project: project, ID: chk.ID, ProjectMetric: chk.ProjectMetric, Module: chk.Module, Analysis: chk.Analysis, Rule: chk.Rule, Version: chk.Version,
		Source: chk.Source, Required: chk.Required, Scope: normS(chk.Scope), Requires: normS(chk.Requires),
		Argv: normS(chk.Argv), Inputs: normS(chk.Inputs), Report: chk.Report, Tests: chk.Tests, FindingExits: normI(chk.FindingExits),
		Severity: chk.Severity, TimeoutSeconds: chk.TimeoutSeconds, Metrics: normM(chk.Metrics), Attachments: normA(chk.Attachments),
		RemoteRequired: chk.RemoteRequired, Tool: rc.Tool, Adapter: rc.Adapter, Profile: rc.Profile,
		RuleDigest: rc.RuleDigest, IdentityVersion: rc.IdentityVersion, EnvDigest: rc.EnvDigest, DepDigest: rc.DepDigest,
		EffectiveReport: rc.Req.Report, EffectiveReq: rc.Req.Required, EffectiveTests: rc.Req.TestsRequired,
		EffectiveExplain: rc.Req.Severity, EffectiveExits: normI(rc.Req.FindingExits), EffectiveAtts: normA(rc.Req.Attachments),
		EffectiveMetrics: normM(rc.Req.Metrics), EffectiveTimeout: rc.Req.TimeoutSeconds,
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return ""
	}
	return core.DigestBytes(b)
}

func findEquivalenceMapping(rec *core.AutoScanAuthorization, checkID string) *core.AutoEquivalenceMapping {
	if rec == nil {
		return nil
	}
	for i := range rec.Mappings {
		if rec.Mappings[i].Check == checkID {
			return &rec.Mappings[i]
		}
	}
	return nil
}

func validateEquivalenceMapping(rec *core.AutoScanAuthorization, project string, chk core.Check, rc resolvedCheck) (core.MetricReq, string, int, *core.AutoEquivalenceMapping, bool) {
	if rec == nil || !rec.Enabled || rec.Project != project {
		return core.MetricReq{}, "", 0, nil, false
	}
	m, limit, prec, ok := equivalenceCheckShape(chk, rc)
	if !ok {
		return core.MetricReq{}, "", 0, nil, false
	}
	mp := findEquivalenceMapping(rec, chk.ID)
	if mp == nil {
		return core.MetricReq{}, "", 0, nil, false
	}
	if mp.AuthorizationRevision != rec.Revision || mp.Scope != "project" ||
		mp.MetricName != m.Name || mp.Unit != m.Unit || mp.Precision != prec ||
		!sonarMetricKeyValid(mp.SonarMetricKey) ||
		mp.SemanticDigest == "" || mp.SemanticDigest != equivalenceSemanticDigest(project, chk, rc) {
		return core.MetricReq{}, "", 0, nil, false
	}
	return m, limit, prec, mp, true
}

func gateConditionForMapping(ev *remoteEquivEvidence, mp *core.AutoEquivalenceMapping, metric core.MetricReq, limit string) (bool, bool, string) {
	if ev == nil || mp == nil || (ev.GateStatus != "OK" && ev.GateStatus != "ERROR") {
		return false, false, ""
	}
	if !ev.IgnoredConditionsPresent || ev.IgnoredConditions {
		return false, false, ""
	}
	var match *remoteGateCondition
	for i := range ev.Conditions {
		c := &ev.Conditions[i]
		if c.MetricKey == "" || c.Status == "" || c.Comparator == "" || c.ErrorThreshold == "" || c.ActualValue == "" {
			return false, false, ""
		}
		if c.MetricKey == mp.SonarMetricKey {
			if match != nil {
				return false, false, ""
			}
			match = c
		}
	}
	if match == nil {
		return false, false, ""
	}
	if match.Status != "OK" && match.Status != "ERROR" {
		return false, false, ""
	}
	wantComparator := ""
	switch *metric.Op {
	case "gte":
		wantComparator = "LT"
	case "lte":
		wantComparator = "GT"
	default:
		return false, false, ""
	}
	if match.Comparator != wantComparator {
		return false, false, ""
	}
	condLimitCanon, err := core.CanonicalDecimal(match.ErrorThreshold)
	if err != nil || condLimitCanon != limit || decimalFractionDigits(condLimitCanon) != mp.Precision {
		return false, false, ""
	}
	actualCanon, err := core.CanonicalDecimal(match.ActualValue)
	if err != nil {
		return false, false, ""
	}
	cmp, ok := compareCanonicalDecimals(actualCanon, limit)
	if !ok {
		return false, false, ""
	}
	violated := false
	if *metric.Op == "gte" {
		violated = cmp < 0
	} else {
		violated = cmp > 0
	}
	wantStatus := "OK"
	if violated {
		wantStatus = "ERROR"
	}
	if match.Status != wantStatus {
		return false, false, ""
	}
	if match.Status == "ERROR" && ev.GateStatus != "ERROR" {
		return false, false, ""
	}
	return true, violated, actualCanon
}

// snapshotScannerManifest computes the expected client input manifest for the
// fixed snapshot that is materialized into the scanner source directory. The
// scanner tooling directory is removed by design and is not part of it.
func snapshotScannerManifest(snap *core.Snapshot) map[string]string {
	out := map[string]string{}
	if snap == nil {
		return out
	}
	for p, f := range snap.Files {
		if p == ".scannerwork" || strings.HasPrefix(p, ".scannerwork/") {
			continue
		}
		out[p] = f.Mode + "\x00" + f.Digest
	}
	return out
}

func manifestDigestFromMap(m map[string]string) string {
	type ent struct {
		P string `json:"p"`
		V string `json:"v"`
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	list := make([]ent, 0, len(keys))
	for _, k := range keys {
		list = append(list, ent{P: k, V: m[k]})
	}
	b, err := json.Marshal(list)
	if err != nil {
		return ""
	}
	return core.DigestBytes(b)
}

func snapshotScannerManifestDigest(snap *core.Snapshot) string {
	return manifestDigestFromMap(snapshotScannerManifest(snap))
}

func handoffManifestDigest(arts []scanHandoffArtifact) string {
	type ent struct {
		Check  string `json:"check"`
		Name   string `json:"name"`
		Kind   string `json:"kind"`
		Digest string `json:"digest"`
	}
	list := make([]ent, 0, len(arts))
	for _, a := range arts {
		list = append(list, ent{Check: a.CheckID, Name: a.Name, Kind: a.Kind, Digest: a.Digest})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Check != list[j].Check {
			return list[i].Check < list[j].Check
		}
		if list[i].Name != list[j].Name {
			return list[i].Name < list[j].Name
		}
		if list[i].Kind != list[j].Kind {
			return list[i].Kind < list[j].Kind
		}
		return list[i].Digest < list[j].Digest
	})
	b, err := json.Marshal(list)
	if err != nil {
		return ""
	}
	return core.DigestBytes(b)
}

func scannerInputDigest(sourceManifestDigest, handoffDigest, scannerVersion, baseURL, key string) string {
	doc := struct {
		Source         string `json:"source"`
		Handoff        string `json:"handoff"`
		ScannerVersion string `json:"scannerVersion"`
		BaseURL        string `json:"baseURL"`
		Key            string `json:"key"`
	}{sourceManifestDigest, handoffDigest, scannerVersion, baseURL, key}
	b, err := json.Marshal(doc)
	if err != nil {
		return ""
	}
	return core.DigestBytes(b)
}

const (
	coverageFormatGenericXML = "generic-xml"
	coverageFormatJacocoXML  = "jacoco-xml"
	coverageFormatLCOV       = "lcov"
)

// coverageFormatForKind maps an explicitly declared attachment kind to one
// supported official Scanner coverage parameter format. Unknown coverage-like
// kinds are reported as unsupported instead of silently using generic XML.
func coverageFormatForKind(kind string) (format string, recognized bool, coverageLike bool) {
	low := strings.ToLower(strings.TrimSpace(kind))
	switch low {
	case "coverage", "coverage-generic", "coverage-generic-xml", "coverage-xml":
		return coverageFormatGenericXML, true, true
	case "coverage-jacoco", "coverage-jacoco-xml", "jacoco", "jacoco-xml":
		return coverageFormatJacocoXML, true, true
	case "coverage-lcov", "lcov", "coverage-javascript-lcov", "javascript-lcov", "coverage-js-lcov", "js-lcov":
		return coverageFormatLCOV, true, true
	}
	coverageLike = strings.HasPrefix(low, "coverage") || strings.HasPrefix(low, "jacoco") || strings.HasPrefix(low, "lcov")
	return "", false, coverageLike
}

func isCoverageKind(kind string) bool {
	_, ok, _ := coverageFormatForKind(kind)
	return ok
}

func hasCoverageAttachment(req core.Requirements) bool {
	for _, a := range req.Attachments {
		if isCoverageKind(a.Kind) {
			return true
		}
	}
	return false
}

func unsupportedCoverageKindIn(req core.Requirements) string {
	for _, a := range req.Attachments {
		if _, ok, like := coverageFormatForKind(a.Kind); like && !ok {
			return a.Kind
		}
	}
	return ""
}

type coverageHandoffPaths struct {
	Generic []string
	Jacoco  []string
	LCOV    []string
}

func (p coverageHandoffPaths) empty() bool {
	return len(p.Generic) == 0 && len(p.Jacoco) == 0 && len(p.LCOV) == 0
}

func coverageScannerArgs(p coverageHandoffPaths) []string {
	args := []string{}
	if len(p.Generic) > 0 {
		args = append(args, "-Dsonar.coverageReportPaths="+strings.Join(p.Generic, ","))
	}
	if len(p.Jacoco) > 0 {
		args = append(args, "-Dsonar.coverage.jacoco.xmlReportPaths="+strings.Join(p.Jacoco, ","))
	}
	if len(p.LCOV) > 0 {
		args = append(args, "-Dsonar.javascript.lcov.reportPaths="+strings.Join(p.LCOV, ","))
	}
	return args
}

func manifestFromDirectory(dir string) (map[string]string, error) {
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if d.IsDir() {
			return nil
		}
		info, ierr := os.Lstat(p)
		if ierr != nil {
			return ierr
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("unsafe scanner source entry")
		}
		rel, rerr := filepath.Rel(dir, p)
		if rerr != nil {
			return rerr
		}
		rel = filepath.ToSlash(rel)
		f, oerr := os.Open(p)
		if oerr != nil {
			return oerr
		}
		h := sha256.New()
		_, cerr := io.Copy(h, f)
		_ = f.Close()
		if cerr != nil {
			return cerr
		}
		mode := "100644"
		if info.Mode().Perm()&0o111 != 0 {
			mode = "100755"
		}
		out[rel] = mode + "\x00" + hex.EncodeToString(h.Sum(nil))
		return nil
	})
	return out, err
}

func sameManifest(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func safeHandoffName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 128 || strings.TrimSpace(name) != name {
		return false
	}
	for _, r := range name {
		if r == '/' || r == '\\' || r == 0 || r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// writeScanHandoff writes this run's verified coverage artifacts into a
// private sibling directory outside both the materialized source tree and the
// Scanner working directory, so the official Scanner can read them before
// cleaning its working directory.
func writeScanHandoff(handoffRoot string, arts []scanHandoffArtifact) (coverageHandoffPaths, error) {
	var paths coverageHandoffPaths
	if len(arts) == 0 {
		return paths, nil
	}
	sorted := append([]scanHandoffArtifact(nil), arts...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].CheckID != sorted[j].CheckID {
			return sorted[i].CheckID < sorted[j].CheckID
		}
		return sorted[i].Name < sorted[j].Name
	})
	if err := os.MkdirAll(handoffRoot, 0o700); err != nil {
		return paths, err
	}
	for i, a := range sorted {
		format, ok, _ := coverageFormatForKind(a.Kind)
		if !ok || (a.Format != "" && a.Format != format) {
			return paths, fmt.Errorf("unsupported coverage format")
		}
		if a.CheckID == "" || !safeHandoffName(a.Name) || !safeHandoffName(a.CheckID) || !isLowerHex64(a.Digest) || core.DigestBytes(a.Data) != a.Digest {
			return paths, fmt.Errorf("invalid handoff artifact")
		}
		dir := filepath.Join(handoffRoot, fmt.Sprintf("%03d-%s", i, safePrefix(a.CheckID)))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return paths, err
		}
		p := filepath.Join(dir, a.Name)
		if err := os.WriteFile(p, a.Data, 0o600); err != nil {
			return paths, err
		}
		got, rerr := os.ReadFile(p)
		if rerr != nil || core.DigestBytes(got) != a.Digest {
			return paths, fmt.Errorf("handoff readback mismatch")
		}
		switch format {
		case coverageFormatGenericXML:
			paths.Generic = append(paths.Generic, p)
		case coverageFormatJacocoXML:
			paths.Jacoco = append(paths.Jacoco, p)
		case coverageFormatLCOV:
			paths.LCOV = append(paths.LCOV, p)
		}
	}
	return paths, nil
}
