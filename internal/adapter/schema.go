package adapter

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Lixiuxiu559/xMochi/internal/core"
	sj "github.com/Lixiuxiu559/xMochi/internal/strictjson"
)

type XError = core.Error

func xerr(code, msg string) *XError { return core.NewError(code, msg) }
func fromSJ(e *sj.Error) *XError {
	if e == nil {
		return nil
	}
	return &core.Error{Code: e.Code, Path: e.Path, Offset: e.Offset, Message: e.Msg}
}

func SafeSegment(s string) bool {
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

func SafeRelPath(s string) bool {
	if s == "" || strings.Contains(s, "\\") || strings.HasPrefix(s, "/") {
		return false
	}
	if strings.ContainsRune(s, 0) {
		return false
	}
	clean := path.Clean(s)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return false
	}
	// config uses project-root relative slash paths; reject explicit traversal
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}

func requireKeys(o map[string]any, path string, allowed, required []string) *XError {
	if e := sj.CheckKeys(o, allowed, required, path); e != nil {
		return fromSJ(e)
	}
	return nil
}

func getStr(o map[string]any, k, path string, required bool, def string) (string, bool, *XError) {
	v, ok := o[k]
	if !ok {
		if required {
			return "", false, xerr("missing_field", k+" is required")
		}
		return def, false, nil
	}
	s, e := sj.AsString(v, path+"."+k)
	if e != nil {
		return "", false, fromSJ(e)
	}
	return s, true, nil
}

func getOptStr(o map[string]any, k, path string) (*string, *XError) {
	v, ok := o[k]
	if !ok || v == nil {
		return nil, nil
	}
	s, e := sj.AsString(v, path+"."+k)
	if e != nil {
		return nil, fromSJ(e)
	}
	return &s, nil
}

func getBool(o map[string]any, k, path string, required bool, def bool) (bool, *XError) {
	v, ok := o[k]
	if !ok {
		if required {
			return false, xerr("missing_field", k+" is required")
		}
		return def, nil
	}
	b, e := sj.AsBool(v, path+"."+k)
	if e != nil {
		return false, fromSJ(e)
	}
	return b, nil
}

func getInt(o map[string]any, k, path string, required bool) (int, bool, *XError) {
	v, ok := o[k]
	if !ok {
		if required {
			return 0, false, xerr("missing_field", k+" is required")
		}
		return 0, false, nil
	}
	if v == nil {
		return 0, false, xerr("missing_field", k+" must be an integer, not null")
	}
	i, e := sj.AsInt(v, path+"."+k)
	if e != nil {
		return 0, false, fromSJ(e)
	}
	return i, true, nil
}

func getStrArray(o map[string]any, k, path string, required bool) ([]string, *XError) {
	v, ok := o[k]
	if !ok {
		if required {
			return nil, xerr("missing_field", k+" is required")
		}
		return []string{}, nil
	}
	if v == nil {
		if required {
			return nil, xerr("invalid_type", k+" must be an array")
		}
		return []string{}, nil
	}
	a, e := sj.AsArray(v, path+"."+k)
	if e != nil {
		return nil, fromSJ(e)
	}
	out := make([]string, 0, len(a))
	for i, x := range a {
		s, e := sj.AsString(x, fmt.Sprintf("%s.%s[%d]", path, k, i))
		if e != nil {
			return nil, fromSJ(e)
		}
		out = append(out, s)
	}
	return out, nil
}

func getIntArray(o map[string]any, k, path string) ([]int, *XError) {
	v, ok := o[k]
	if !ok {
		return []int{}, nil
	}
	a, e := sj.AsArray(v, path+"."+k)
	if e != nil {
		return nil, fromSJ(e)
	}
	out := make([]int, 0, len(a))
	for i, x := range a {
		n, e := sj.AsInt(x, fmt.Sprintf("%s.%s[%d]", path, k, i))
		if e != nil {
			return nil, fromSJ(e)
		}
		out = append(out, n)
	}
	return out, nil
}

func parseMetricReq(v any, p string) (core.MetricReq, *XError) {
	var m core.MetricReq
	o, e := sj.AsObject(v, p)
	if e != nil {
		return m, fromSJ(e)
	}
	if e := requireKeys(o, p, []string{"name", "required", "unit", "op", "limit"}, []string{"name", "required", "unit"}); e != nil {
		return m, e
	}
	name, e := sj.AsString(o["name"], p+".name")
	if e != nil {
		return m, fromSJ(e)
	}
	if name == "" {
		return m, xerr("invalid_value", "metric name is empty")
	}
	req, e := sj.AsBool(o["required"], p+".required")
	if e != nil {
		return m, fromSJ(e)
	}
	unit, e := sj.AsString(o["unit"], p+".unit")
	if e != nil {
		return m, fromSJ(e)
	}
	m.Name, m.Required, m.Unit = name, req, unit
	opv, hasOp := o["op"]
	limv, hasLim := o["limit"]
	if hasOp != hasLim {
		return m, xerr("invalid_value", "metric op and limit must be present together")
	}
	if hasOp {
		if opv == nil || limv == nil {
			return m, xerr("invalid_value", "metric op and limit must both be non-null or both null")
		}
		op, e := sj.AsString(opv, p+".op")
		if e != nil {
			return m, fromSJ(e)
		}
		if op != "gte" && op != "lte" {
			return m, xerr("invalid_value", "metric op must be gte or lte")
		}
		var limRaw string
		switch lv := limv.(type) {
		case string:
			limRaw = lv
		case json.Number:
			limRaw = string(lv)
		default:
			return m, xerr("invalid_type", "metric limit must be a decimal string or number")
		}
		lim, err := core.CanonicalDecimal(limRaw)
		if err != nil {
			return m, xerr("invalid_value", "metric limit is not a decimal: "+err.Error())
		}
		m.Op = &op
		m.Limit = &lim
	}
	return m, nil
}

func parseMetrics(o map[string]any, k, path string) ([]core.MetricReq, *XError) {
	v, ok := o[k]
	if !ok {
		return []core.MetricReq{}, nil
	}
	a, e := sj.AsArray(v, path+"."+k)
	if e != nil {
		return nil, fromSJ(e)
	}
	out := make([]core.MetricReq, 0, len(a))
	seen := map[string]bool{}
	for i, x := range a {
		m, xe := parseMetricReq(x, fmt.Sprintf("%s.%s[%d]", path, k, i))
		if xe != nil {
			return nil, xe
		}
		if seen[m.Name] {
			return nil, xerr("duplicate_metric", "duplicate metric requirement "+m.Name)
		}
		seen[m.Name] = true
		out = append(out, m)
	}
	return out, nil
}

func parseAttachments(o map[string]any, k, path string) ([]core.AttachmentReq, *XError) {
	v, ok := o[k]
	if !ok {
		return []core.AttachmentReq{}, nil
	}
	a, e := sj.AsArray(v, path+"."+k)
	if e != nil {
		return nil, fromSJ(e)
	}
	out := make([]core.AttachmentReq, 0, len(a))
	seen := map[string]bool{}
	for i, x := range a {
		p := fmt.Sprintf("%s.%s[%d]", path, k, i)
		ao, e := sj.AsObject(x, p)
		if e != nil {
			return nil, fromSJ(e)
		}
		if e := requireKeys(ao, p, []string{"kind", "name"}, []string{"kind", "name"}); e != nil {
			return nil, e
		}
		kind, e := sj.AsString(ao["kind"], p+".kind")
		if e != nil {
			return nil, fromSJ(e)
		}
		name, e := sj.AsString(ao["name"], p+".name")
		if e != nil {
			return nil, fromSJ(e)
		}
		if kind == "" || !SafeSegment(name) {
			return nil, xerr("invalid_value", "attachment kind/name invalid")
		}
		key := kind + "\x00" + name
		if seen[key] {
			return nil, xerr("duplicate_attachment", "duplicate attachment tuple")
		}
		seen[key] = true
		out = append(out, core.AttachmentReq{Kind: kind, Name: name})
	}
	return out, nil
}

// ---- project config ------------------------------------------------------

func ParseConfig(raw []byte) (*core.Config, *XError) {
	v, e := sj.Parse(raw)
	if e != nil {
		return nil, fromSJ(e)
	}
	o, e := sj.AsObject(v, "$")
	if e != nil {
		return nil, fromSJ(e)
	}
	if xe := requireKeys(o, "$", []string{"schema", "project", "target", "modules", "checks", "sonar"}, []string{"schema", "project", "modules", "checks"}); xe != nil {
		return nil, xe
	}
	schema, _, xe := getInt(o, "schema", "$", true)
	if xe != nil {
		return nil, xe
	}
	if schema != 1 {
		return nil, xerr("unsupported_schema", fmt.Sprintf("unsupported config schema %d", schema))
	}
	project, _, xe := getStr(o, "project", "$", true, "")
	if xe != nil {
		return nil, xe
	}
	if !SafeSegment(project) {
		return nil, xerr("invalid_value", "project id is empty or not a safe path segment")
	}
	target, xe := getOptStr(o, "target", "$")
	if xe != nil {
		return nil, xe
	}
	if target != nil && *target == "" {
		// An empty declared target cannot resolve; keep it as a value so default
		// scope can report missing_target, matching strict config semantics.
	}
	var publicSonar *core.PublicSonarTarget
	if sv, ok := o["sonar"]; ok {
		so, e := sj.AsObject(sv, "$.sonar")
		if e != nil {
			return nil, fromSJ(e)
		}
		if xe := requireKeys(so, "$.sonar", []string{"service", "key"}, []string{"service", "key"}); xe != nil {
			return nil, xe
		}
		service, e := sj.AsString(so["service"], "$.sonar.service")
		if e != nil {
			return nil, fromSJ(e)
		}
		key, e := sj.AsString(so["key"], "$.sonar.key")
		if e != nil {
			return nil, fromSJ(e)
		}
		if !SafeSegment(service) || !SafeSegment(key) {
			return nil, xerr("invalid_value", "public sonar service/key invalid")
		}
		publicSonar = &core.PublicSonarTarget{Service: service, Key: key}
	}
	rawMods, e := sj.AsArray(o["modules"], "$.modules")
	if e != nil {
		return nil, fromSJ(e)
	}
	cfg := &core.Config{Schema: 1, Project: project, Target: target, Sonar: publicSonar}
	modIDs := map[string]bool{}
	for i, mv := range rawMods {
		p := fmt.Sprintf("$.modules[%d]", i)
		mo, e := sj.AsObject(mv, p)
		if e != nil {
			return nil, fromSJ(e)
		}
		if xe := requireKeys(mo, p, []string{"id", "root", "dependsOn"}, []string{"id", "root", "dependsOn"}); xe != nil {
			return nil, xe
		}
		id, e := sj.AsString(mo["id"], p+".id")
		if e != nil {
			return nil, fromSJ(e)
		}
		if !SafeSegment(id) || modIDs[id] {
			return nil, xerr("invalid_value", "module id invalid or duplicated: "+id)
		}
		root, e := sj.AsString(mo["root"], p+".root")
		if e != nil {
			return nil, fromSJ(e)
		}
		if !SafeRelPath(root) {
			return nil, xerr("invalid_value", "module root invalid: "+root)
		}
		var deps *[]string
		dv := mo["dependsOn"]
		if dv != nil {
			da, e := sj.AsArray(dv, p+".dependsOn")
			if e != nil {
				return nil, fromSJ(e)
			}
			list := make([]string, 0, len(da))
			seen := map[string]bool{}
			for j, x := range da {
				s, e := sj.AsString(x, fmt.Sprintf("%s.dependsOn[%d]", p, j))
				if e != nil {
					return nil, fromSJ(e)
				}
				if !SafeSegment(s) || seen[s] {
					return nil, xerr("invalid_value", "module dependency invalid or duplicated: "+s)
				}
				seen[s] = true
				list = append(list, s)
			}
			deps = &list
		}
		modIDs[id] = true
		cfg.Modules = append(cfg.Modules, core.Module{ID: id, Root: root, DependsOn: deps})
	}
	for _, m := range cfg.Modules {
		if m.DependsOn != nil {
			for _, d := range *m.DependsOn {
				if !modIDs[d] {
					return nil, xerr("invalid_value", "module "+m.ID+" depends on unknown module "+d)
				}
				if d == m.ID {
					return nil, xerr("invalid_value", "module "+m.ID+" depends on itself")
				}
			}
		}
	}
	rawChecks, e := sj.AsArray(o["checks"], "$.checks")
	if e != nil {
		return nil, fromSJ(e)
	}
	checkIDs := map[string]bool{}
	for i, cv := range rawChecks {
		p := fmt.Sprintf("$.checks[%d]", i)
		co, e := sj.AsObject(cv, p)
		if e != nil {
			return nil, fromSJ(e)
		}
		allowed := []string{"id", "module", "analysis", "rule", "version", "source", "required", "scope", "requires", "argv", "inputs", "report", "tests", "findingExits", "severity", "timeoutSeconds", "metrics", "attachments", "remoteRequired", "projectMetric"}
		if xe := requireKeys(co, p, allowed, []string{"id", "module", "analysis", "rule", "version", "required", "scope", "argv", "report", "tests", "findingExits", "severity", "timeoutSeconds"}); xe != nil {
			return nil, xe
		}
		chk := core.Check{}
		chk.ID, e = sj.AsString(co["id"], p+".id")
		if e != nil {
			return nil, fromSJ(e)
		}
		if !SafeSegment(chk.ID) || checkIDs[chk.ID] {
			return nil, xerr("invalid_value", "check id invalid or duplicated: "+chk.ID)
		}
		chk.Module, e = sj.AsString(co["module"], p+".module")
		if e != nil {
			return nil, fromSJ(e)
		}
		if !modIDs[chk.Module] {
			return nil, xerr("invalid_value", "check "+chk.ID+" references unknown module "+chk.Module)
		}
		chk.Analysis, e = sj.AsString(co["analysis"], p+".analysis")
		if e != nil {
			return nil, fromSJ(e)
		}
		chk.Rule, e = sj.AsString(co["rule"], p+".rule")
		if e != nil {
			return nil, fromSJ(e)
		}
		chk.Version, e = sj.AsString(co["version"], p+".version")
		if e != nil {
			return nil, fromSJ(e)
		}
		if chk.Analysis == "" || chk.Rule == "" || chk.Version == "" {
			return nil, xerr("invalid_value", "check analysis/rule/version must be non-empty")
		}
		chk.Source, xe = getOptStr(co, "source", p)
		if xe != nil {
			return nil, xe
		}
		if chk.Required, xe = getBool(co, "required", p, true, false); xe != nil {
			return nil, xe
		}
		if chk.ProjectMetric, xe = getBool(co, "projectMetric", p, false, false); xe != nil {
			return nil, xe
		}
		scope, xe := getStrArray(co, "scope", p, true)
		if xe != nil {
			return nil, xe
		}
		if len(scope) == 0 {
			if !chk.ProjectMetric {
				return nil, xerr("invalid_value", "check scope must not be empty")
			}
		} else if chk.ProjectMetric {
			return nil, xerr("invalid_value", "projectMetric check must declare empty scope")
		}
		for _, s := range scope {
			if !SafeRelPath(s) {
				return nil, xerr("invalid_value", "check scope path invalid: "+s)
			}
		}
		chk.Scope = scope
		if chk.Requires, xe = getStrArray(co, "requires", p, false); xe != nil {
			return nil, xe
		}
		if chk.Inputs, xe = getStrArray(co, "inputs", p, false); xe != nil {
			return nil, xe
		}
		for _, s := range chk.Inputs {
			if !SafeRelPath(s) {
				return nil, xerr("invalid_value", "check input path invalid: "+s)
			}
		}
		// argv: null or non-empty array
		if av, ok := co["argv"]; ok && av != nil {
			arr, e := sj.AsArray(av, p+".argv")
			if e != nil {
				return nil, fromSJ(e)
			}
			if len(arr) == 0 {
				return nil, xerr("invalid_value", "argv must be non-empty when present")
			}
			argv := make([]string, 0, len(arr))
			for j, x := range arr {
				s, e := sj.AsString(x, fmt.Sprintf("%s.argv[%d]", p, j))
				if e != nil {
					return nil, fromSJ(e)
				}
				argv = append(argv, s)
			}
			if argv[0] == "" {
				return nil, xerr("invalid_value", "argv[0] must not be empty")
			}
			chk.Argv = argv
		}
		if rv, ok := co["report"]; ok && rv != nil {
			rs, e := sj.AsString(rv, p+".report")
			if e != nil {
				return nil, fromSJ(e)
			}
			chk.Report = &rs
		}
		if chk.Report != nil && *chk.Report != "json-v1" && *chk.Report != core.GoFormatReport {
			return nil, xerr("unsupported_adapter", "unsupported report adapter: "+*chk.Report)
		}
		if chk.Tests, xe = getBool(co, "tests", p, true, false); xe != nil {
			return nil, xe
		}
		if chk.FindingExits, xe = getIntArray(co, "findingExits", p); xe != nil {
			return nil, xe
		}
		seenExit := map[int]bool{}
		for _, x := range chk.FindingExits {
			if x <= 0 || seenExit[x] {
				return nil, xerr("invalid_value", "findingExits must contain unique positive integers")
			}
			seenExit[x] = true
		}
		if chk.Severity, e = sj.AsString(co["severity"], p+".severity"); e != nil {
			return nil, fromSJ(e)
		}
		if chk.Severity != "error" && chk.Severity != "warning" && chk.Severity != "info" {
			return nil, xerr("invalid_value", "severity must be error, warning or info")
		}
		chk.TimeoutSeconds, _, xe = getInt(co, "timeoutSeconds", p, true)
		if xe != nil {
			return nil, xe
		}
		if chk.TimeoutSeconds <= 0 {
			return nil, xerr("invalid_value", "timeoutSeconds must be positive")
		}
		if chk.Metrics, xe = parseMetrics(co, "metrics", p); xe != nil {
			return nil, xe
		}
		if chk.Attachments, xe = parseAttachments(co, "attachments", p); xe != nil {
			return nil, xe
		}
		if rv, ok := co["remoteRequired"]; ok {
			b, e := sj.AsBool(rv, p+".remoteRequired")
			if e != nil {
				return nil, fromSJ(e)
			}
			chk.RemoteRequired = b
		}
		if chk.Report != nil && *chk.Report == core.GoFormatReport {
			if chk.Tests {
				return nil, xerr("invalid_value", "gofmt check must set tests false")
			}
			if chk.ProjectMetric || len(chk.Metrics) != 0 || len(chk.Attachments) != 0 {
				return nil, xerr("invalid_value", "gofmt check must not declare metrics, attachments or projectMetric")
			}
			if chk.Argv != nil && !core.IsGofmtArgv(chk.Argv) {
				return nil, xerr("invalid_value", "gofmt check argv must be [gofmt, -l]")
			}
		}
		if chk.ProjectMetric {
			if chk.Source != nil || len(chk.Inputs) != 0 || len(chk.Requires) != 0 || chk.Tests ||
				len(chk.FindingExits) != 0 || len(chk.Attachments) != 0 || len(chk.Metrics) != 1 {
				return nil, xerr("invalid_value", "projectMetric check must be a pure single-metric threshold without source/inputs/requires/tests/findings/attachments")
			}
			m := chk.Metrics[0]
			if !m.Required || m.Op == nil || m.Limit == nil || m.Unit == "" {
				return nil, xerr("invalid_value", "projectMetric check requires one required metric with unit and threshold")
			}
		}
		checkIDs[chk.ID] = true
		cfg.Checks = append(cfg.Checks, chk)
	}
	return cfg, nil
}

// ---- trust ---------------------------------------------------------------

func ParseTrust(raw []byte) (*core.TrustFile, *XError) {
	v, e := sj.Parse(raw)
	if e != nil {
		return nil, fromSJ(e)
	}
	o, e := sj.AsObject(v, "$")
	if e != nil {
		return nil, fromSJ(e)
	}
	if xe := requireKeys(o, "$", []string{"schema", "projects"}, []string{"schema", "projects"}); xe != nil {
		return nil, xe
	}
	schema, _, xe := getInt(o, "schema", "$", true)
	if xe != nil {
		return nil, xe
	}
	if schema != 1 {
		return nil, xerr("unsupported_schema", "unsupported trust schema")
	}
	po, e := sj.AsObject(o["projects"], "$.projects")
	if e != nil {
		return nil, fromSJ(e)
	}
	tf := &core.TrustFile{Schema: 1, Projects: map[string]core.TrustProject{}}
	for proj, pv := range po {
		if !SafeSegment(proj) {
			return nil, xerr("invalid_value", "invalid project key in trust: "+proj)
		}
		pp := "$.projects." + sj.SafeKey(proj)
		pobj, e := sj.AsObject(pv, pp)
		if e != nil {
			return nil, fromSJ(e)
		}
		if xe := requireKeys(pobj, pp, []string{"root", "producer", "profile", "baselinePath", "identityVersion", "historyCommits", "checks"}, []string{"root", "checks"}); xe != nil {
			return nil, xe
		}
		root, _, xe := getStr(pobj, "root", pp, true, "")
		if xe != nil {
			return nil, xe
		}
		if root == "" || !filepath.IsAbs(root) {
			return nil, xerr("invalid_value", "trust project root must be an absolute path")
		}
		tp := core.TrustProject{Root: root, Checks: map[string]core.TrustCheck{}}
		if tp.Producer, _, xe = getStr(pobj, "producer", pp, false, ""); xe != nil {
			return nil, xe
		}
		if tp.Profile, _, xe = getStr(pobj, "profile", pp, false, ""); xe != nil {
			return nil, xe
		}
		if tp.BaselinePath, _, xe = getStr(pobj, "baselinePath", pp, false, ""); xe != nil {
			return nil, xe
		}
		if tp.IdentityVersion, _, xe = getStr(pobj, "identityVersion", pp, false, ""); xe != nil {
			return nil, xe
		}
		if hv, ok := pobj["historyCommits"]; ok {
			arr, e := sj.AsArray(hv, pp+".historyCommits")
			if e != nil {
				return nil, fromSJ(e)
			}
			seenHC := map[string]bool{}
			for i, x := range arr {
				hp := fmt.Sprintf("%s.historyCommits[%d]", pp, i)
				s, e := sj.AsString(x, hp)
				if e != nil {
					return nil, fromSJ(e)
				}
				if !isObjectID(s) {
					return nil, xerr("invalid_value", "historyCommits entry must be a full lowercase commit object id")
				}
				if seenHC[s] {
					return nil, xerr("invalid_value", "historyCommits contains duplicate object id")
				}
				seenHC[s] = true
				tp.HistoryCommits = append(tp.HistoryCommits, s)
			}
		}
		cobj, e := sj.AsObject(pobj["checks"], pp+".checks")
		if e != nil {
			return nil, fromSJ(e)
		}
		for cid, cv := range cobj {
			if !SafeSegment(cid) {
				return nil, xerr("invalid_value", "invalid check key in trust: "+cid)
			}
			cp := pp + ".checks." + sj.SafeKey(cid)
			co, e := sj.AsObject(cv, cp)
			if e != nil {
				return nil, fromSJ(e)
			}
			allowed := []string{"argv", "tool", "adapter", "ruleDigest", "profile", "identityVersion", "executionFiles", "scope", "projectMetric", "toolIdentity", "inputBinding", "environment", "dependencies", "severity", "required", "tests", "timeoutSeconds", "findingExits", "attachments", "metrics"}
			if xe := requireKeys(co, cp, allowed, []string{"argv", "tool", "adapter"}); xe != nil {
				return nil, xe
			}
			tc := core.TrustCheck{}
			a, e := sj.AsArray(co["argv"], cp+".argv")
			if e != nil {
				return nil, fromSJ(e)
			}
			if len(a) == 0 {
				return nil, xerr("invalid_value", "trust argv must be non-empty")
			}
			for i, x := range a {
				s, e := sj.AsString(x, fmt.Sprintf("%s.argv[%d]", cp, i))
				if e != nil {
					return nil, fromSJ(e)
				}
				tc.Argv = append(tc.Argv, s)
			}
			if len(tc.Argv) == 0 || tc.Argv[0] == "" {
				return nil, xerr("invalid_value", "trust argv invalid")
			}
			tc.Tool, e = sj.AsString(co["tool"], cp+".tool")
			if e != nil {
				return nil, fromSJ(e)
			}
			tc.Adapter, e = sj.AsString(co["adapter"], cp+".adapter")
			if e != nil {
				return nil, fromSJ(e)
			}
			if tc.Tool == "" || tc.Adapter == "" {
				return nil, xerr("invalid_value", "trust tool/adapter must be non-empty")
			}
			if tc.RuleDigest, _, xe = getStr(co, "ruleDigest", cp, false, ""); xe != nil {
				return nil, xe
			}
			if tc.RuleDigest != "" && !isHex64(tc.RuleDigest) {
				return nil, xerr("invalid_value", "ruleDigest must be 64 lowercase hex chars")
			}
			if tc.Profile, _, xe = getStr(co, "profile", cp, false, ""); xe != nil {
				return nil, xe
			}
			if tc.IdentityVersion, _, xe = getStr(co, "identityVersion", cp, false, ""); xe != nil {
				return nil, xe
			}
			if _, ok := co["scope"]; ok {
				if tc.Scope, xe = getStrArray(co, "scope", cp, false); xe != nil {
					return nil, xe
				}
				for _, s := range tc.Scope {
					if !SafeRelPath(s) {
						return nil, xerr("invalid_value", "trust scope path invalid: "+s)
					}
				}
			}
			if _, ok := co["projectMetric"]; ok {
				v, bxe := getBool(co, "projectMetric", cp, false, false)
				if bxe != nil {
					return nil, bxe
				}
				tc.ProjectMetric = &v
			}
			if tv, ok := co["toolIdentity"]; ok {
				if tc.ToolIdentity, xe = parseToolIdentity(tv, cp+".toolIdentity"); xe != nil {
					return nil, xe
				}
			}
			if bv, ok := co["inputBinding"]; ok {
				bo, e := sj.AsObject(bv, cp+".inputBinding")
				if e != nil {
					return nil, fromSJ(e)
				}
				tc.InputBinding = map[string]string{}
				for k, val := range bo {
					if !SafeRelPath(k) {
						return nil, xerr("invalid_value", "trust inputBinding path invalid: "+k)
					}
					s, e := sj.AsString(val, cp+".inputBinding."+sj.SafeKey(k))
					if e != nil {
						return nil, fromSJ(e)
					}
					if _, _, ok := core.ParseInputBindingValue(s); !ok {
						return nil, xerr("invalid_value", "trust inputBinding value invalid for "+k)
					}
					tc.InputBinding[k] = s
				}
			}
			if ev, ok := co["executionFiles"]; ok {
				eo, e := sj.AsObject(ev, cp+".executionFiles")
				if e != nil {
					return nil, fromSJ(e)
				}
				keys := make([]string, 0, len(eo))
				for k := range eo {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				canon := map[string]string{}
				rootClean := path.Clean(filepath.ToSlash(root))
				tc.ExecutionFiles = map[string]string{}
				for i, k := range keys {
					kp := fmt.Sprintf("%s.executionFiles[%d]", cp, i)
					if !core.ValidExecutionFilePath(k) {
						return nil, xerr("invalid_value", "invalid executionFiles path key")
					}
					v, e := sj.AsString(eo[k], kp)
					if e != nil {
						return nil, fromSJ(e)
					}
					if !isHex64(v) {
						return nil, xerr("invalid_value", "executionFiles value must be 64 lowercase hex sha256")
					}
					ck := k
					if !core.IsAbsoluteExecutionPath(k) {
						ck = path.Join(rootClean, k)
					}
					ck = core.NormalizeExecutionPathKey(ck)
					if prev, dup := canon[ck]; dup && prev != k {
						return nil, xerr("invalid_value", "executionFiles normalized path collision")
					}
					canon[ck] = k
					tc.ExecutionFiles[k] = v
				}
			}
			if ev, ok := co["environment"]; ok {
				eo, e := sj.AsObject(ev, cp+".environment")
				if e != nil {
					return nil, fromSJ(e)
				}
				tc.Environment = map[string]string{}
				for k, x := range eo {
					s, e := sj.AsString(x, cp+".environment."+sj.SafeKey(k))
					if e != nil {
						return nil, fromSJ(e)
					}
					tc.Environment[k] = s
				}
			}
			if dv, ok := co["dependencies"]; ok {
				do, e := sj.AsObject(dv, cp+".dependencies")
				if e != nil {
					return nil, fromSJ(e)
				}
				tc.Dependencies = map[string]string{}
				for k, x := range dO(do) {
					s, e := sj.AsString(x, cp+".dependencies."+sj.SafeKey(k))
					if e != nil {
						return nil, fromSJ(e)
					}
					tc.Dependencies[k] = s
				}
			}
			if tc.Severity, _, xe = getStr(co, "severity", cp, false, ""); xe != nil {
				return nil, xe
			}
			if tc.Severity != "" && tc.Severity != "error" && tc.Severity != "warning" && tc.Severity != "info" {
				return nil, xerr("invalid_value", "trust severity invalid")
			}
			if v, ok := co["required"]; ok {
				b, e := sj.AsBool(v, cp+".required")
				if e != nil {
					return nil, fromSJ(e)
				}
				tc.Required = &b
			}
			if v, ok := co["tests"]; ok {
				b, e := sj.AsBool(v, cp+".tests")
				if e != nil {
					return nil, fromSJ(e)
				}
				tc.Tests = &b
			}
			if v, ok := co["timeoutSeconds"]; ok {
				n, e := sj.AsInt(v, cp+".timeoutSeconds")
				if e != nil {
					return nil, fromSJ(e)
				}
				if n <= 0 {
					return nil, xerr("invalid_value", "trust timeoutSeconds must be positive")
				}
				tc.TimeoutSeconds = &n
			}
			if tc.FindingExits, xe = getIntArray(co, "findingExits", cp); xe != nil {
				return nil, xe
			}
			if tc.Attachments, xe = parseAttachments(co, "attachments", cp); xe != nil {
				return nil, xe
			}
			if tc.Metrics, xe = parseMetrics(co, "metrics", cp); xe != nil {
				return nil, xe
			}
			tp.Checks[cid] = tc
		}
		tf.Projects[proj] = tp
	}
	return tf, nil
}

func parseToolIdentity(v any, p string) (*core.ToolIdentity, *XError) {
	o, e := sj.AsObject(v, p)
	if e != nil {
		return nil, fromSJ(e)
	}
	if xe := requireKeys(o, p, []string{"path", "realPath", "mode", "size", "modTimeNanos", "dev", "ino", "digest"}, []string{"path", "mode", "size", "modTimeNanos", "digest"}); xe != nil {
		return nil, xe
	}
	ti := &core.ToolIdentity{}
	var sjerr *sj.Error
	if ti.Path, sjerr = sj.AsString(o["path"], p+".path"); sjerr != nil {
		return nil, fromSJ(sjerr)
	}
	if ti.Path == "" || !filepath.IsAbs(ti.Path) {
		return nil, xerr("invalid_value", "toolIdentity path must be absolute")
	}
	if rv, ok := o["realPath"]; ok && rv != nil {
		if ti.RealPath, sjerr = sj.AsString(rv, p+".realPath"); sjerr != nil {
			return nil, fromSJ(sjerr)
		}
	}
	mode, _, xe := getInt(o, "mode", p, true)
	if xe != nil {
		return nil, xe
	}
	if mode <= 0 {
		return nil, xerr("invalid_value", "toolIdentity mode must be positive")
	}
	ti.Mode = uint32(mode)
	size, _, xe := getInt(o, "size", p, true)
	if xe != nil {
		return nil, xe
	}
	if size < 0 {
		return nil, xerr("invalid_value", "toolIdentity size must be non-negative")
	}
	ti.Size = int64(size)
	mt, _, xe := getInt(o, "modTimeNanos", p, true)
	if xe != nil {
		return nil, xe
	}
	ti.ModTimeNanos = int64(mt)
	if ti.Dev, _, xe = getStr(o, "dev", p, false, ""); xe != nil {
		return nil, xe
	}
	if ti.Ino, _, xe = getStr(o, "ino", p, false, ""); xe != nil {
		return nil, xe
	}
	if ti.Digest, sjerr = sj.AsString(o["digest"], p+".digest"); sjerr != nil {
		return nil, fromSJ(sjerr)
	}
	if !isHex64(ti.Digest) {
		return nil, xerr("invalid_value", "toolIdentity digest must be 64 lowercase hex chars")
	}
	return ti, nil
}

func dO(m map[string]any) map[string]any { return m }

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// ---- registration --------------------------------------------------------

func ParseRegistration(raw []byte) (*core.Registration, *XError) {
	v, e := sj.Parse(raw)
	if e != nil {
		return nil, fromSJ(e)
	}
	o, e := sj.AsObject(v, "$")
	if e != nil {
		return nil, fromSJ(e)
	}
	allowed := []string{"schema", "project", "producer", "generation", "enabled", "checks", "profile", "maxAgeSeconds", "revokedRuns"}
	if xe := requireKeys(o, "$", allowed, allowed); xe != nil {
		return nil, xe
	}
	r := &core.Registration{}
	schema, _, xe := getInt(o, "schema", "$", true)
	if xe != nil {
		return nil, xe
	}
	if schema != 1 {
		return nil, xerr("unsupported_schema", "unsupported registration schema")
	}
	r.Schema = schema
	var err *sj.Error
	if r.Project, err = sj.AsString(o["project"], "$.project"); err != nil {
		return nil, fromSJ(err)
	}
	if r.Producer, err = sj.AsString(o["producer"], "$.producer"); err != nil {
		return nil, fromSJ(err)
	}
	if !SafeSegment(r.Project) || !SafeSegment(r.Producer) {
		return nil, xerr("invalid_value", "registration project/producer invalid")
	}
	if r.Generation, _, xe = getInt(o, "generation", "$", true); xe != nil {
		return nil, xe
	}
	if r.Generation <= 0 {
		return nil, xerr("invalid_value", "generation must be positive")
	}
	if r.Enabled, xe = getBool(o, "enabled", "$", true, false); xe != nil {
		return nil, xe
	}
	if r.Checks, xe = getStrArray(o, "checks", "$", true); xe != nil {
		return nil, xe
	}
	for _, c := range r.Checks {
		if !SafeSegment(c) {
			return nil, xerr("invalid_value", "registration check id invalid")
		}
	}
	if r.Profile, err = sj.AsString(o["profile"], "$.profile"); err != nil {
		return nil, fromSJ(err)
	}
	if r.Profile == "" {
		return nil, xerr("invalid_value", "registration profile must be non-empty")
	}
	if r.MaxAgeSeconds, _, xe = getInt(o, "maxAgeSeconds", "$", true); xe != nil {
		return nil, xe
	}
	if r.MaxAgeSeconds <= 0 {
		return nil, xerr("invalid_value", "maxAgeSeconds must be positive")
	}
	if r.RevokedRuns, xe = getStrArray(o, "revokedRuns", "$", true); xe != nil {
		return nil, xe
	}
	for _, run := range r.RevokedRuns {
		if !SafeSegment(run) {
			return nil, xerr("invalid_value", "revoked run id invalid")
		}
	}
	return r, nil
}

// ---- baseline ------------------------------------------------------------

func parseControlSteps(v any, p string) ([]core.ControlStep, bool, *XError) {
	if v == nil {
		return nil, false, nil
	}
	if s, ok := v.(string); ok {
		if s == "unconditional" {
			return []core.ControlStep{}, true, nil
		}
		return nil, false, nil
	}
	arr, e := sj.AsArray(v, p)
	if e != nil {
		return nil, false, fromSJ(e)
	}
	steps := make([]core.ControlStep, 0, len(arr))
	for i, x := range arr {
		sp := fmt.Sprintf("%s[%d]", p, i)
		t, e := sj.AsArray(x, sp)
		if e != nil {
			return nil, false, fromSJ(e)
		}
		if len(t) != 3 {
			return nil, false, xerr("invalid_value", "control path step must have 3 elements")
		}
		kind, e1 := sj.AsString(t[0], sp+"[0]")
		expr, e2 := sj.AsString(t[1], sp+"[1]")
		branch, e3 := sj.AsString(t[2], sp+"[2]")
		if e1 != nil {
			return nil, false, fromSJ(e1)
		}
		if e2 != nil {
			return nil, false, fromSJ(e2)
		}
		if e3 != nil {
			return nil, false, fromSJ(e3)
		}
		if branch != "then" && branch != "else" {
			return nil, false, xerr("invalid_value", "control path branch must be then/else")
		}
		steps = append(steps, core.ControlStep{Kind: kind, Expr: expr, Branch: branch})
	}
	return steps, true, nil
}

func ParseBaseline(raw []byte) (*core.Baseline, *XError) {
	v, e := sj.Parse(raw)
	if e != nil {
		return nil, fromSJ(e)
	}
	o, e := sj.AsObject(v, "$")
	if e != nil {
		return nil, fromSJ(e)
	}
	if xe := requireKeys(o, "$", []string{"schema", "project", "revision", "checks"}, []string{"schema", "project", "revision", "checks"}); xe != nil {
		return nil, xe
	}
	schema, _, xe := getInt(o, "schema", "$", true)
	if xe != nil {
		return nil, xe
	}
	if schema != 1 {
		return nil, xerr("unsupported_schema", "unsupported baseline schema")
	}
	project, _, xe := getStr(o, "project", "$", true, "")
	if xe != nil {
		return nil, xe
	}
	if !SafeSegment(project) {
		return nil, xerr("invalid_value", "baseline project invalid")
	}
	rev, _, xe := getInt(o, "revision", "$", true)
	if xe != nil {
		return nil, xe
	}
	if rev < 0 {
		return nil, xerr("invalid_value", "baseline revision must be non-negative")
	}
	arr, e := sj.AsArray(o["checks"], "$.checks")
	if e != nil {
		return nil, fromSJ(e)
	}
	b := &core.Baseline{Schema: 1, Project: project, Revision: rev}
	seenPartition := map[string]bool{}
	for i, pv := range arr {
		p := fmt.Sprintf("$.checks[%d]", i)
		po, e := sj.AsObject(pv, p)
		if e != nil {
			return nil, fromSJ(e)
		}
		if xe := requireKeys(po, p, []string{"id", "module", "analysis", "rule", "version", "identityVersion", "scope", "entries"}, []string{"id", "module", "rule", "version", "identityVersion", "entries"}); xe != nil {
			return nil, xe
		}
		part := core.BaselinePartition{}
		var err *sj.Error
		if part.ID, err = sj.AsString(po["id"], p+".id"); err != nil {
			return nil, fromSJ(err)
		}
		if part.Module, err = sj.AsString(po["module"], p+".module"); err != nil {
			return nil, fromSJ(err)
		}
		if part.Analysis, _, xe = getStr(po, "analysis", p, false, ""); xe != nil {
			return nil, xe
		}
		if part.Rule, err = sj.AsString(po["rule"], p+".rule"); err != nil {
			return nil, fromSJ(err)
		}
		if part.Version, err = sj.AsString(po["version"], p+".version"); err != nil {
			return nil, fromSJ(err)
		}
		if part.IdentityVersion, err = sj.AsString(po["identityVersion"], p+".identityVersion"); err != nil {
			return nil, fromSJ(err)
		}
		if part.IdentityVersion == "" {
			return nil, xerr("invalid_value", "baseline identityVersion must be non-empty")
		}
		if part.Scope, xe = getStrArray(po, "scope", p, false); xe != nil {
			return nil, xe
		}
		pk := part.ID + "\x00" + part.Rule + "\x00" + part.Version
		if seenPartition[pk] {
			return nil, xerr("duplicate_partition", "duplicate baseline partition")
		}
		seenPartition[pk] = true
		entries, e := sj.AsArray(po["entries"], p+".entries")
		if e != nil {
			return nil, fromSJ(e)
		}
		for j, ev := range entries {
			ep := fmt.Sprintf("%s.entries[%d]", p, j)
			eo, e := sj.AsObject(ev, ep)
			if e != nil {
				return nil, fromSJ(e)
			}
			allowed := []string{"path", "line", "column", "locations", "object", "expression", "controlPath", "context", "syntaxVerified", "count", "severity", "basis", "fix", "identityVersion"}
			req := []string{"path", "object", "expression", "controlPath", "count"}
			if xe := requireKeys(eo, ep, allowed, req); xe != nil {
				return nil, xe
			}
			ent := core.BaselineEntry{}
			if ent.Path, err = sj.AsString(eo["path"], ep+".path"); err != nil {
				return nil, fromSJ(err)
			}
			if !SafeRelPath(ent.Path) {
				return nil, xerr("invalid_value", "baseline entry path invalid")
			}
			if lv, ok := eo["line"]; ok && lv != nil {
				n, e := sj.AsInt(lv, ep+".line")
				if e != nil {
					return nil, fromSJ(e)
				}
				if n < 1 {
					return nil, xerr("invalid_value", "line must be >=1 or null")
				}
				ent.Line = &n
			}
			if cv, ok := eo["column"]; ok && cv != nil {
				n, e := sj.AsInt(cv, ep+".column")
				if e != nil {
					return nil, fromSJ(e)
				}
				if n < 1 {
					return nil, xerr("invalid_value", "column must be >=1 or null")
				}
				ent.Column = &n
			}
			if lv, ok := eo["locations"]; ok {
				arr, e := sj.AsArray(lv, ep+".locations")
				if e != nil {
					return nil, fromSJ(e)
				}
				if len(arr) == 0 {
					return nil, xerr("invalid_value", "locations must not be empty when present")
				}
				for j, item := range arr {
					lp := fmt.Sprintf("%s.locations[%d]", ep, j)
					lo, e := sj.AsObject(item, lp)
					if e != nil {
						return nil, fromSJ(e)
					}
					if xe := requireKeys(lo, lp, []string{"line", "column"}, []string{"line", "column"}); xe != nil {
						return nil, xe
					}
					loc := core.Location{}
					if lnv := lo["line"]; lnv != nil {
						n, e := sj.AsInt(lnv, lp+".line")
						if e != nil {
							return nil, fromSJ(e)
						}
						if n < 1 {
							return nil, xerr("invalid_value", "location line must be >=1 or null")
						}
						loc.Line = &n
					}
					if cnv := lo["column"]; cnv != nil {
						n, e := sj.AsInt(cnv, lp+".column")
						if e != nil {
							return nil, fromSJ(e)
						}
						if n < 1 {
							return nil, xerr("invalid_value", "location column must be >=1 or null")
						}
						loc.Column = &n
					}
					if j > 0 {
						prev := ent.Locations[j-1]
						pl, cl := -1, -1
						if prev.Line != nil {
							pl = *prev.Line
						}
						if prev.Column != nil {
							cl = *prev.Column
						}
						nl, nc := -1, -1
						if loc.Line != nil {
							nl = *loc.Line
						}
						if loc.Column != nil {
							nc = *loc.Column
						}
						if nl < pl || (nl == pl && nc < cl) {
							return nil, xerr("invalid_value", "locations must be sorted by line,column")
						}
					}
					ent.Locations = append(ent.Locations, loc)
				}
			}
			if ent.Object, err = sj.AsString(eo["object"], ep+".object"); err != nil {
				return nil, fromSJ(err)
			}
			if ent.Expression, err = sj.AsString(eo["expression"], ep+".expression"); err != nil {
				return nil, fromSJ(err)
			}
			cpv := eo["controlPath"]
			if cpv == nil && eo["context"] != nil {
				cpv = eo["context"]
			}
			steps, known, xe := parseControlSteps(cpv, ep+".controlPath")
			if xe != nil {
				return nil, xe
			}
			if contextStr, ok := cpv.(string); ok && contextStr == "unconditional" {
				if sv, ok := eo["syntaxVerified"]; ok {
					b, e := sj.AsBool(sv, ep+".syntaxVerified")
					if e != nil {
						return nil, fromSJ(e)
					}
					if !b {
						known = false
						steps = nil
					}
				} else {
					known = false
					steps = nil
				}
			}
			ent.ControlPath, ent.ControlKnown = steps, known
			ent.Count, _, xe = getInt(eo, "count", ep, true)
			if xe != nil {
				return nil, xe
			}
			if ent.Count <= 0 {
				return nil, xerr("invalid_value", "baseline entry count must be positive")
			}
			if len(ent.Locations) > 0 {
				if len(ent.Locations) != ent.Count {
					return nil, xerr("invalid_value", "baseline entry locations length must equal count")
				}
				first := ent.Locations[0]
				lineEq := (first.Line == nil && ent.Line == nil) || (first.Line != nil && ent.Line != nil && *first.Line == *ent.Line)
				colEq := (first.Column == nil && ent.Column == nil) || (first.Column != nil && ent.Column != nil && *first.Column == *ent.Column)
				if !lineEq || !colEq {
					return nil, xerr("invalid_value", "baseline entry line/column must match first location")
				}
			}
			if ent.Severity, _, xe = getStr(eo, "severity", ep, false, "error"); xe != nil {
				return nil, xe
			}
			if ent.Severity != "error" && ent.Severity != "warning" && ent.Severity != "info" {
				return nil, xerr("invalid_value", "baseline severity invalid")
			}
			if ent.Basis, _, xe = getStr(eo, "basis", ep, false, ""); xe != nil {
				return nil, xe
			}
			if ent.Fix, _, xe = getStr(eo, "fix", ep, false, ""); xe != nil {
				return nil, xe
			}
			ent.IdentityVersion = part.IdentityVersion
			if iv, ok := eo["identityVersion"]; ok && iv != nil {
				s, e := sj.AsString(iv, ep+".identityVersion")
				if e != nil {
					return nil, fromSJ(e)
				}
				ent.IdentityVersion = s
			}
			part.Entries = append(part.Entries, ent)
		}
		b.Checks = append(b.Checks, part)
	}
	return b, nil
}

// ---- json-v1 report ------------------------------------------------------

func ParseReport(raw []byte) (*core.Report, *XError) {
	v, e := sj.Parse(raw)
	if e != nil {
		return nil, fromSJ(e)
	}
	o, e := sj.AsObject(v, "$")
	if e != nil {
		return nil, fromSJ(e)
	}
	allowed := []string{"schema", "complete", "analysis", "rule", "version", "tool", "environment", "covered", "tests", "total", "findings", "metrics"}
	if xe := requireKeys(o, "$", allowed, []string{"schema", "complete", "analysis", "rule", "version", "tool", "environment", "covered", "total", "findings"}); xe != nil {
		return nil, xe
	}
	schema, _, xe := getInt(o, "schema", "$", true)
	if xe != nil {
		return nil, xe
	}
	if schema != 1 {
		return nil, xerr("unsupported_schema", "unsupported report schema")
	}
	r := &core.Report{}
	var err *sj.Error
	if r.Complete, err = sj.AsBool(o["complete"], "$.complete"); err != nil {
		return nil, fromSJ(err)
	}
	if r.Analysis, err = sj.AsString(o["analysis"], "$.analysis"); err != nil {
		return nil, fromSJ(err)
	}
	if r.Rule, err = sj.AsString(o["rule"], "$.rule"); err != nil {
		return nil, fromSJ(err)
	}
	if r.Version, err = sj.AsString(o["version"], "$.version"); err != nil {
		return nil, fromSJ(err)
	}
	if r.Tool, err = sj.AsString(o["tool"], "$.tool"); err != nil {
		return nil, fromSJ(err)
	}
	if r.Environment, xe = getStrArray(o, "environment", "$", true); xe != nil {
		return nil, xe
	}
	if r.Covered, xe = getStrArray(o, "covered", "$", true); xe != nil {
		return nil, xe
	}
	seenCovered := map[string]bool{}
	for _, c := range r.Covered {
		if c == "" || !SafeRelPath(c) || seenCovered[c] {
			return nil, xerr("invalid_value", "covered contains invalid or duplicate path")
		}
		seenCovered[c] = true
	}
	if tv, ok := o["tests"]; ok && tv != nil {
		to, e := sj.AsObject(tv, "$.tests")
		if e != nil {
			return nil, fromSJ(e)
		}
		if xe := requireKeys(to, "$.tests", []string{"executed", "skipped", "failed"}, []string{"executed", "skipped", "failed"}); xe != nil {
			return nil, xe
		}
		rt := &core.ReportTests{}
		if rt.Executed, _, xe = getInt(to, "executed", "$.tests", true); xe != nil {
			return nil, xe
		}
		if rt.Skipped, _, xe = getInt(to, "skipped", "$.tests", true); xe != nil {
			return nil, xe
		}
		if rt.Failed, _, xe = getInt(to, "failed", "$.tests", true); xe != nil {
			return nil, xe
		}
		if rt.Executed < 0 || rt.Skipped < 0 || rt.Failed < 0 || rt.Skipped > rt.Executed || rt.Failed > rt.Executed || rt.Skipped+rt.Failed > rt.Executed {
			return nil, xerr("invalid_value", "inconsistent test counts")
		}
		r.Tests = rt
	}
	if r.Total, _, xe = getInt(o, "total", "$", true); xe != nil {
		return nil, xe
	}
	if r.Total < 0 {
		return nil, xerr("invalid_value", "total must be non-negative")
	}
	fv, e := sj.AsArray(o["findings"], "$.findings")
	if e != nil {
		return nil, fromSJ(e)
	}
	if r.Total != len(fv) {
		return nil, xerr("total_mismatch", "report total does not match findings length")
	}
	r.Findings = make([]core.Finding, 0, len(fv))
	for i, x := range fv {
		p := fmt.Sprintf("$.findings[%d]", i)
		fo, e := sj.AsObject(x, p)
		if e != nil {
			return nil, fromSJ(e)
		}
		fAllowed := []string{"path", "line", "column", "severity", "object", "anchor", "context", "basis", "fix", "signature", "expression", "controlPath", "syntaxEvidence", "identityVersion", "identityAmbiguous"}
		if xe := requireKeys(fo, p, fAllowed, []string{"path", "severity", "basis", "fix"}); xe != nil {
			return nil, xe
		}
		f := core.Finding{}
		if f.Path, err = sj.AsString(fo["path"], p+".path"); err != nil {
			return nil, fromSJ(err)
		}
		if !SafeRelPath(f.Path) {
			return nil, xerr("invalid_value", "finding path invalid")
		}
		if lv, ok := fo["line"]; ok && lv != nil {
			n, e := sj.AsInt(lv, p+".line")
			if e != nil {
				return nil, fromSJ(e)
			}
			if n < 1 {
				return nil, xerr("invalid_value", "line must be >=1 or null")
			}
			f.Line = &n
		}
		if cv, ok := fo["column"]; ok && cv != nil {
			n, e := sj.AsInt(cv, p+".column")
			if e != nil {
				return nil, fromSJ(e)
			}
			if n < 1 {
				return nil, xerr("invalid_value", "column must be >=1 or null")
			}
			f.Column = &n
		}
		if f.Severity, err = sj.AsString(fo["severity"], p+".severity"); err != nil {
			return nil, fromSJ(err)
		}
		if f.Severity != "error" && f.Severity != "warning" && f.Severity != "info" {
			return nil, xerr("invalid_value", "finding severity invalid")
		}
		if ov, ok := fo["object"]; ok && ov != nil {
			f.Object, err = sj.AsString(ov, p+".object")
			if err != nil {
				return nil, fromSJ(err)
			}
		}
		if sv, ok := fo["signature"]; ok && sv != nil {
			s, err := sj.AsString(sv, p+".signature")
			if err != nil {
				return nil, fromSJ(err)
			}
			f.Object = s
		}
		if av, ok := fo["anchor"]; ok && av != nil {
			f.Expression, err = sj.AsString(av, p+".anchor")
			if err != nil {
				return nil, fromSJ(err)
			}
		}
		if ev, ok := fo["expression"]; ok && ev != nil {
			s, err := sj.AsString(ev, p+".expression")
			if err != nil {
				return nil, fromSJ(err)
			}
			f.Expression = s
		}
		if f.Basis, err = sj.AsString(fo["basis"], p+".basis"); err != nil {
			return nil, fromSJ(err)
		}
		if f.Fix, err = sj.AsString(fo["fix"], p+".fix"); err != nil {
			return nil, fromSJ(err)
		}
		syntaxOK := false
		if sv, ok := fo["syntaxEvidence"]; ok {
			switch t := sv.(type) {
			case bool:
				syntaxOK = t
			case map[string]any:
				if bv, ok := t["verified"]; ok {
					if b, e := sj.AsBool(bv, p+".syntaxEvidence.verified"); e == nil {
						syntaxOK = b
					}
				}
			default:
				return nil, xerr("invalid_type", "syntaxEvidence must be bool or object")
			}
		}
		ambiguous := false
		if av, ok := fo["identityAmbiguous"]; ok {
			b, e := sj.AsBool(av, p+".identityAmbiguous")
			if e != nil {
				return nil, fromSJ(e)
			}
			ambiguous = b
		}
		var steps []core.ControlStep
		known := false
		if cv, ok := fo["controlPath"]; ok {
			steps, known, xe = parseControlSteps(cv, p+".controlPath")
			if xe != nil {
				return nil, xe
			}
		} else if ctxv, ok := fo["context"]; ok {
			steps, known, xe = parseControlSteps(ctxv, p+".context")
			if xe != nil {
				return nil, xe
			}
			if cs, ok := ctxv.(string); ok && cs == "unconditional" && !syntaxOK {
				known = false
				steps = nil
			}
		}
		if ambiguous {
			known = false
			steps = nil
		}
		f.ControlPath, f.ControlKnown = steps, known
		if iv, ok := fo["identityVersion"]; ok && iv != nil {
			s, e := sj.AsString(iv, p+".identityVersion")
			if e != nil {
				return nil, fromSJ(e)
			}
			f.IdentityVersion = s
		}
		r.Findings = append(r.Findings, f)
	}
	mv, ok := o["metrics"]
	if ok {
		ma, e := sj.AsArray(mv, "$.metrics")
		if e != nil {
			return nil, fromSJ(e)
		}
		seenMetric := map[string]bool{}
		for i, x := range ma {
			p := fmt.Sprintf("$.metrics[%d]", i)
			mo, e := sj.AsObject(x, p)
			if e != nil {
				return nil, fromSJ(e)
			}
			if xe := requireKeys(mo, p, []string{"name", "value", "unit", "source"}, []string{"name", "value", "unit", "source"}); xe != nil {
				return nil, xe
			}
			rm := core.ReportMetric{}
			var err *sj.Error
			if rm.Name, err = sj.AsString(mo["name"], p+".name"); err != nil {
				return nil, fromSJ(err)
			}
			if rm.Name == "" || seenMetric[rm.Name] {
				return nil, xerr("invalid_value", "metric name empty or duplicated in report")
			}
			seenMetric[rm.Name] = true
			if rm.Unit, err = sj.AsString(mo["unit"], p+".unit"); err != nil {
				return nil, fromSJ(err)
			}
			if sv, ok := mo["source"]; ok && sv != nil {
				s, err := sj.AsString(sv, p+".source")
				if err != nil {
					return nil, fromSJ(err)
				}
				rm.Source = &s
			}
			if vv := mo["value"]; vv != nil {
				num, err := sj.AsNumber(vv, p+".value")
				if err != nil {
					return nil, fromSJ(err)
				}
				f, perr := num.Float64()
				if perr != nil || math.IsInf(f, 0) || math.IsNaN(f) {
					return nil, xerr("invalid_value", "metric value must be a finite number")
				}
				rm.Value = &f
			}
			r.Metrics = append(r.Metrics, rm)
		}
	}
	return r, nil
}

// ---- receipt -------------------------------------------------------------

func ParseReceipt(raw []byte) (*Receipt, *XError) {
	v, e := sj.Parse(raw)
	if e != nil {
		return nil, fromSJ(e)
	}
	o, e := sj.AsObject(v, "$")
	if e != nil {
		return nil, fromSJ(e)
	}
	allowed := []string{"schema", "project", "run", "check", "module", "analysis", "rule", "version", "input", "tool", "producer", "generation", "profile", "started", "finished", "childExit", "complete", "report", "reportDigest", "artifacts"}
	req := []string{"schema", "project", "run", "check", "module", "analysis", "rule", "version", "input", "tool", "producer", "generation", "profile", "started", "finished", "childExit", "complete", "report", "reportDigest"}
	if xe := requireKeys(o, "$", allowed, req); xe != nil {
		return nil, xe
	}
	r := &Receipt{}
	schema, _, xe := getInt(o, "schema", "$", true)
	if xe != nil {
		return nil, xe
	}
	if schema != 1 {
		return nil, xerr("unsupported_schema", "unsupported receipt schema")
	}
	r.Schema = 1
	var err *sj.Error
	for _, f := range []struct {
		k string
		d *string
	}{
		{"project", &r.Project}, {"run", &r.Run}, {"check", &r.Check}, {"module", &r.Module},
		{"analysis", &r.Analysis}, {"rule", &r.Rule}, {"version", &r.Version}, {"input", &r.Input},
		{"tool", &r.Tool}, {"producer", &r.Producer}, {"profile", &r.Profile},
		{"started", &r.Started}, {"finished", &r.Finished}, {"report", &r.Report}, {"reportDigest", &r.ReportDigest},
	} {
		*f.d, err = sj.AsString(o[f.k], "$."+f.k)
		if err != nil {
			return nil, fromSJ(err)
		}
	}
	if !SafeSegment(r.Project) || !SafeSegment(r.Run) || !SafeSegment(r.Check) || !SafeSegment(r.Producer) {
		return nil, xerr("invalid_value", "receipt segment id invalid")
	}
	if !isHex64(r.Input) || !isHex64(r.ReportDigest) {
		return nil, xerr("invalid_value", "receipt digest format invalid")
	}
	if !SafeSegment(r.Report) {
		return nil, xerr("invalid_value", "receipt report must be a single file name")
	}
	if r.Generation, _, xe = getInt(o, "generation", "$", true); xe != nil {
		return nil, xe
	}
	if r.Generation <= 0 {
		return nil, xerr("invalid_value", "generation must be positive")
	}
	if r.ChildExit, _, xe = getInt(o, "childExit", "$", true); xe != nil {
		return nil, xe
	}
	if r.Complete, xe = getBool(o, "complete", "$", true, false); xe != nil {
		return nil, xe
	}
	if av, ok := o["artifacts"]; ok {
		arr, e := sj.AsArray(av, "$.artifacts")
		if e != nil {
			return nil, fromSJ(e)
		}
		seen := map[string]bool{}
		for i, x := range arr {
			p := fmt.Sprintf("$.artifacts[%d]", i)
			ao, e := sj.AsObject(x, p)
			if e != nil {
				return nil, fromSJ(e)
			}
			if xe := requireKeys(ao, p, []string{"name", "digest", "kind"}, []string{"name", "digest", "kind"}); xe != nil {
				return nil, xe
			}
			a := ReceiptArtifact{}
			if a.Name, err = sj.AsString(ao["name"], p+".name"); err != nil {
				return nil, fromSJ(err)
			}
			if a.Digest, err = sj.AsString(ao["digest"], p+".digest"); err != nil {
				return nil, fromSJ(err)
			}
			if a.Kind, err = sj.AsString(ao["kind"], p+".kind"); err != nil {
				return nil, fromSJ(err)
			}
			if !SafeSegment(a.Name) || !isHex64(a.Digest) || a.Kind == "" || seen[a.Name] {
				return nil, xerr("invalid_value", "artifact entry invalid or duplicated")
			}
			seen[a.Name] = true
			r.Artifacts = append(r.Artifacts, a)
		}
	}
	return r, nil
}

// ---- config serialization ------------------------------------------------

func MarshalConfig(cfg *core.Config) ([]byte, error) {
	type cfgOut core.Config
	c := cfgOut(*cfg)
	// Normalize slices so empty collections serialize as [] rather than null.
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

// CompactConfigJSON returns canonical JSON used for digests.
func CompactConfigJSON(cfg *core.Config) []byte {
	b, _ := json.Marshal(cfg)
	return b
}

func SHA256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func SortedCopy(xs []string) []string {
	out := append([]string(nil), xs...)
	sort.Strings(out)
	return out
}

func NormalizeSortedUnique(xs []string) ([]string, error) {
	out := append([]string(nil), xs...)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	for i := 1; i < len(out); i++ {
		if out[i] == out[i-1] {
			return nil, errors.New("duplicate value: " + out[i])
		}
	}
	return out, nil
}
