package app

import (
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func (a *App) sonarError(runID string, project *string, code string) map[string]any {
	return map[string]any{
		"schema": 1, "command": "sonar", "run": runID, "project": project,
		"status": "incomplete", "exit": 2, "reasons": []string{code},
	}
}

func normalizeOrigin(raw string) (origin, path string, ok bool) {
	if strings.ContainsAny(raw, " \t\r\n") || raw == "" {
		return "", "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", "", false
	}
	host := strings.ToLower(u.Host)
	origin = "https://" + host
	p := u.EscapedPath()
	if p == "/" {
		p = ""
	}
	if p != "" && !strings.HasPrefix(p, "/") {
		return "", "", false
	}
	return origin, p, true
}

func (a *App) projectFromConfig(runID string) (string, *string, bool) {
	cfg, _, present, err := a.b.ReadConfig(a.b.Root())
	if err != nil || !present || cfg == nil {
		return "", nil, false
	}
	return cfg.Project, &cfg.Project, true
}

func (a *App) RunSonar(sub string, args []string, runID string) map[string]any {
	// optional --project ID for query commands
	projectOpt := ""
	clean := []string{}
	for i := 0; i < len(args); i++ {
		if args[i] == "--project" {
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") {
				return a.sonarError(runID, nil, "usage_error")
			}
			i++
			projectOpt = args[i]
			continue
		}
		if strings.HasPrefix(args[i], "--project=") {
			projectOpt = strings.TrimPrefix(args[i], "--project=")
			continue
		}
		clean = append(clean, args[i])
	}
	args = clean
	switch sub {
	case "list":
		if len(args) != 0 {
			return a.sonarError(runID, nil, "usage_error")
		}
		reg, _, _, err := a.b.ReadServices()
		if err != nil {
			return a.sonarError(runID, nil, errCode(err))
		}
		services := []map[string]any{}
		for _, s := range reg.Services {
			services = append(services, map[string]any{
				"id": s.ID, "origin": s.Origin, "path": s.Path,
				"trusted": s.Trusted, "revoked": s.Revoked, "revision": s.Revision,
			})
		}
		sort.Slice(services, func(i, j int) bool { return services[i]["id"].(string) < services[j]["id"].(string) })
		out := map[string]any{
			"schema": 1, "command": "sonar", "run": runID, "status": "pass", "exit": 0, "reasons": []string{},
			"services": services,
		}
		if projectOpt != "" {
			out["project"] = projectOpt
		} else if cfg, _, present, err := a.b.ReadConfig(a.b.Root()); err == nil && present && cfg != nil {
			out["project"] = cfg.Project
		} else {
			out["project"] = nil
		}
		return out
	case "trust":
		if len(args) != 2 {
			return a.sonarError(runID, nil, "usage_error")
		}
		id, rawOrigin := args[0], args[1]
		if !SafeProducer(id) || !SafeProducer(strings.ReplaceAll(id, "/", "_")) || strings.ContainsAny(id, "/\\") {
			return a.sonarError(runID, nil, "invalid_target")
		}
		origin, p, ok := normalizeOrigin(rawOrigin)
		if !ok {
			return a.sonarError(runID, nil, "invalid_target")
		}
		unlock, err := a.acquireStateLockWait("sonar")
		if err != nil {
			return a.sonarError(runID, nil, errCode(err))
		}
		defer unlock()
		reg, _, _, err := a.b.ReadServices()
		if err != nil {
			return a.sonarError(runID, nil, errCode(err))
		}
		idx := -1
		for i := range reg.Services {
			if reg.Services[i].ID == id {
				idx = i
				break
			}
		}
		rev := 1
		if idx >= 0 {
			if reg.Services[idx].Origin != origin || reg.Services[idx].Path != p {
				return a.sonarError(runID, nil, "origin_conflict")
			}
			reg.Services[idx].Trusted = true
			reg.Services[idx].Revoked = false
			reg.Services[idx].Revision++
			rev = reg.Services[idx].Revision
		} else {
			reg.Services = append(reg.Services, core.ServiceRecord{ID: id, Origin: origin, Path: p, Trusted: true, Revoked: false, Revision: 1})
			rev = 1
		}
		if err := a.b.WriteServices(reg); err != nil {
			return a.sonarError(runID, nil, "state_error")
		}
		return map[string]any{
			"schema": 1, "command": "sonar", "run": runID, "project": nil,
			"status": "pass", "exit": 0, "reasons": []string{},
			"service": map[string]any{"id": id, "origin": origin, "path": p, "trusted": true, "revoked": false, "revision": rev},
		}
	case "revoke":
		if len(args) != 1 {
			return a.sonarError(runID, nil, "usage_error")
		}
		id := args[0]
		unlock, err := a.acquireStateLockWait("sonar")
		if err != nil {
			return a.sonarError(runID, nil, errCode(err))
		}
		defer unlock()
		reg, _, _, err := a.b.ReadServices()
		if err != nil {
			return a.sonarError(runID, nil, errCode(err))
		}
		found := false
		for i := range reg.Services {
			if reg.Services[i].ID == id {
				reg.Services[i].Trusted = false
				reg.Services[i].Revoked = true
				reg.Services[i].Revision++
				found = true
				break
			}
		}
		if !found {
			return a.sonarError(runID, nil, "unknown_target")
		}
		if err := a.b.WriteServices(reg); err != nil {
			return a.sonarError(runID, nil, "state_error")
		}
		return map[string]any{"schema": 1, "command": "sonar", "run": runID, "project": nil, "status": "pass", "exit": 0, "reasons": []string{}, "revoked": id}
	case "bind":
		if len(args) != 2 {
			return a.sonarError(runID, nil, "usage_error")
		}
		id, key := args[0], args[1]
		if !SafeProducer(id) || strings.ContainsAny(id, "/\\") || key == "" || strings.TrimSpace(key) != key {
			return a.sonarError(runID, nil, "invalid_target")
		}
		project, projPtr, ok := a.projectFromConfig(runID)
		if !ok {
			return a.sonarError(runID, projectOptPtr(projectOpt), "config_missing")
		}
		unlock, err := a.acquireStateLockWait("sonar")
		if err != nil {
			return a.sonarError(runID, projPtr, errCode(err))
		}
		defer unlock()
		reg, _, _, err := a.b.ReadServices()
		if err != nil {
			return a.sonarError(runID, projPtr, errCode(err))
		}
		svcRev := 0
		foundSvc := false
		for _, s := range reg.Services {
			if s.ID == id {
				foundSvc = true
				svcRev = s.Revision
				break
			}
		}
		if !foundSvc {
			return a.sonarError(runID, projPtr, "unknown_target")
		}
		// Target uniqueness across projects: another project must not share (service,key).
		dir := filepath.Join(a.b.StatePath(), "sonar", "bindings")
		if entries, rerr := os.ReadDir(dir); rerr == nil {
			for _, ent := range entries {
				if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
					continue
				}
				other := strings.TrimSuffix(ent.Name(), ".json")
				if other == project {
					continue
				}
				br, _, berr := a.b.ReadBinding(other)
				if berr != nil || br == nil || !br.Exists || br.Service == nil || br.Key == nil {
					continue
				}
				if *br.Service == id && *br.Key == key {
					return a.sonarError(runID, projPtr, "ambiguous_target")
				}
			}
		}
		old, _, berr := a.b.ReadBinding(project)
		if berr != nil {
			return a.sonarError(runID, projPtr, "binding_unverified")
		}
		rev := 1
		if old != nil && old.Exists {
			rev = old.Revision + 1
		}
		br := &core.BindingRecord{Project: project, Exists: true, Revision: rev, Service: &id, Key: &key}
		if err := a.b.WriteBinding(br); err != nil {
			return a.sonarError(runID, projPtr, "state_error")
		}
		return map[string]any{
			"schema": 1, "command": "sonar", "run": runID, "project": project,
			"status": "pass", "exit": 0, "reasons": []string{},
			"binding":  map[string]any{"project": project, "revision": rev, "service": id, "key": key},
			"selected": map[string]any{"service": id, "key": key, "bindingRevision": rev, "trustRevision": svcRev},
		}
	case "unbind":
		if len(args) != 0 {
			return a.sonarError(runID, nil, "usage_error")
		}
		project, projPtr, ok := a.projectFromConfig(runID)
		if !ok {
			return a.sonarError(runID, projectOptPtr(projectOpt), "config_missing")
		}
		unlock, err := a.acquireStateLockWait("sonar")
		if err != nil {
			return a.sonarError(runID, projPtr, errCode(err))
		}
		defer unlock()
		old, _, berr := a.b.ReadBinding(project)
		if berr != nil {
			return a.sonarError(runID, projPtr, "binding_unverified")
		}
		rev := 1
		if old != nil && old.Exists {
			rev = old.Revision + 1
		}
		br := &core.BindingRecord{Project: project, Exists: true, Revision: rev, Service: nil, Key: nil}
		if err := a.b.WriteBinding(br); err != nil {
			return a.sonarError(runID, projPtr, "state_error")
		}
		return map[string]any{
			"schema": 1, "command": "sonar", "run": runID, "project": project,
			"status": "pass", "exit": 0, "reasons": []string{},
			"binding": map[string]any{"project": project, "revision": rev, "service": nil, "key": nil},
			"remote":  core.RemoteStatus{State: "unbound", Service: nil, Key: nil, BindingRevision: &rev, TrustRevision: nil, Reasons: []string{"unbound"}, ObservedAt: nil, ValidUntil: nil},
		}
	case "authorize":
		if len(args) != 1 || strings.HasPrefix(args[0], "--") || args[0] == "" {
			return a.sonarError(runID, nil, "usage_error")
		}
		project, projPtr, ok := a.projectFromConfig(runID)
		if !ok {
			return a.sonarError(runID, projectOptPtr(projectOpt), "config_missing")
		}
		root := a.b.Root()
		unlock, err := a.acquireStateLockWait("sonar")
		if err != nil {
			return a.sonarError(runID, projPtr, errCode(err))
		}
		defer unlock()
		cfg, _, cpresent, cerrCfg := a.b.ReadConfig(root)
		if cerrCfg != nil || !cpresent || cfg == nil {
			return a.sonarError(runID, projPtr, "config_missing")
		}
		trust, _, tpresent, terr := a.b.ReadTrust()
		if terr != nil || !tpresent || trust == nil {
			return a.sonarError(runID, projPtr, "untrusted_command")
		}
		tp, tok := trust.Projects[project]
		if !tok {
			return a.sonarError(runID, projPtr, "untrusted_command")
		}
		effectiveTP, share, effReason := a.effectiveTrustForRoot(project, root, cfg, &tp)
		if effReason != "" || effectiveTP == nil {
			return a.sonarError(runID, projPtr, "untrusted_command")
		}
		binding, br := a.bindingSnapshot(project)
		if binding.Unverified {
			return a.sonarError(runID, projPtr, "binding_unverified")
		}
		if binding.Ambiguous {
			return a.sonarError(runID, projPtr, "ambiguous_target")
		}
		if br == nil || !br.Exists || br.Service == nil || br.Key == nil || *br.Service == "" || *br.Key == "" || br.Revision <= 0 {
			return a.sonarError(runID, projPtr, "unbound")
		}
		serviceID, key := *br.Service, *br.Key
		reg, _, _, rerr := a.b.ReadServices()
		if rerr != nil {
			return a.sonarError(runID, projPtr, "trust_unverified")
		}
		var svc *core.ServiceRecord
		for i := range reg.Services {
			if reg.Services[i].ID == serviceID {
				cp := reg.Services[i]
				svc = &cp
				break
			}
		}
		if svc == nil || !svc.Trusted || svc.Revoked {
			return a.sonarError(runID, projPtr, "trust_missing")
		}
		normOrigin, normPath, valid := normalizeOrigin(svc.Origin + svc.Path)
		if !valid || normOrigin != svc.Origin || normPath != svc.Path {
			return a.sonarError(runID, projPtr, "trust_unverified")
		}
		scanner, scannerDigest, sreason := scannerFingerprint(args[0])
		if sreason != "" {
			return a.sonarError(runID, projPtr, sreason)
		}
		old, oerr := a.b.ReadAutoAuthorization(project)
		if oerr != nil {
			return a.sonarError(runID, projPtr, errCode(oerr))
		}
		repoAuthRev := 0
		repoCommonDir, repoIdentity := "", ""
		if repoRec, rperr := a.b.ReadRepoAuthorization(project); rperr != nil {
			return a.sonarError(runID, projPtr, errCode(rperr))
		} else if repoRec != nil {
			if !repoRec.Enabled || repoRec.Project != project || canonicalPath(repoRec.Root) != canonicalPath(tp.Root) {
				return a.sonarError(runID, projPtr, "authorization_changed")
			}
			cur, cr := a.b.WorktreeRepoIdentity(root)
			pri, pr := a.b.WorktreeRepoIdentity(tp.Root)
			if cr != "" || pr != "" || cur == nil || pri == nil ||
				cur.RepoIdentity != repoRec.RepoIdentity || cur.CommonDir != repoRec.RepoCommonDir ||
				pri.RepoIdentity != repoRec.RepoIdentity || pri.CommonDir != repoRec.RepoCommonDir {
				return a.sonarError(runID, projPtr, "untrusted_command")
			}
			repoAuthRev = repoRec.Revision
			repoCommonDir, repoIdentity = repoRec.RepoCommonDir, repoRec.RepoIdentity
		}
		rev := 1
		if old != nil {
			rev = old.Revision + 1
		}
		rec := &core.AutoScanAuthorization{
			Schema: 1, Project: project, Root: canonicalPath(tp.Root), Service: serviceID, Key: key,
			BindingRevision: br.Revision, TrustRevision: svc.Revision,
			Scanner: scanner, ScannerDigest: scannerDigest,
			Enabled: true, Revision: rev,
			RepoCommonDir: repoCommonDir, RepoIdentity: repoIdentity, RepoAuthRevision: repoAuthRev,
			Mappings: []core.AutoEquivalenceMapping{},
		}
		_ = effectiveTP
		if werr := a.b.WriteAutoAuthorization(rec); werr != nil {
			return a.sonarError(runID, projPtr, "state_error")
		}
		return map[string]any{
			"schema": 1, "command": "sonar", "run": runID, "project": project,
			"status": "pass", "exit": 0, "reasons": []string{},
			"authorization": map[string]any{
				"project": project, "root": rec.Root, "service": serviceID, "key": key,
				"bindingRevision": rec.BindingRevision, "trustRevision": rec.TrustRevision,
				"scanner": scanner, "scannerDigest": scannerDigest, "revision": rev, "enabled": true,
				"mappings": []any{}, "repoShared": share != nil && share.Shared,
				"repoAuthRevision": repoAuthRev, "repoIdentity": repoIdentity,
			},
			"normalCheck": map[string]any{
				"uploads": true, "maxUploadsPerCheck": 1,
				"project": project, "service": serviceID, "key": key, "scanner": scanner,
				"meaning": "普通 check 与 --recheck 在本机受信策略有效且此授权仍匹配时，将自动执行一次 SonarScanner 上传与同次门禁回读；仅明确映射且本次证据等价的纯项目整体单指标阈值分项会跳过本地执行，其余本地检查照常执行。",
			},
		}
	case "unauthorize":
		if len(args) != 0 {
			return a.sonarError(runID, nil, "usage_error")
		}
		project, projPtr, ok := a.projectFromConfig(runID)
		if !ok {
			return a.sonarError(runID, projectOptPtr(projectOpt), "config_missing")
		}
		unlock, err := a.acquireStateLockWait("sonar")
		if err != nil {
			return a.sonarError(runID, projPtr, errCode(err))
		}
		defer unlock()
		rec, rerr := a.b.ReadAutoAuthorization(project)
		if rerr != nil {
			return a.sonarError(runID, projPtr, errCode(rerr))
		}
		if rec == nil {
			return a.sonarError(runID, projPtr, "remote_authorization_missing")
		}
		rec.Enabled = false
		rec.Revision++
		rec.Mappings = []core.AutoEquivalenceMapping{}
		if werr := a.b.WriteAutoAuthorization(rec); werr != nil {
			return a.sonarError(runID, projPtr, "state_error")
		}
		return map[string]any{
			"schema": 1, "command": "sonar", "run": runID, "project": project,
			"status": "pass", "exit": 0, "reasons": []string{}, "revoked": project,
			"authorization": map[string]any{
				"project": project, "root": rec.Root, "service": rec.Service, "key": rec.Key,
				"scanner": rec.Scanner, "revision": rec.Revision, "enabled": false, "mappings": []any{},
			},
			"normalCheck": map[string]any{"uploads": false, "maxUploadsPerCheck": 0, "meaning": "自动远端授权已关闭；普通 check 不再上传，旧自动回执因授权摘要变化不再可复用；显式 --remote-scan 入口保持不变。"},
		}
	case "map":
		if len(args) != 3 || strings.HasPrefix(args[0], "--") || strings.HasPrefix(args[1], "--") || args[2] == "" {
			return a.sonarError(runID, nil, "usage_error")
		}
		checkID, metricKey, unit := args[0], args[1], args[2]
		if !sonarMetricKeyValid(metricKey) {
			return a.sonarError(runID, nil, "invalid_target")
		}
		project, projPtr, ok := a.projectFromConfig(runID)
		if !ok {
			return a.sonarError(runID, projectOptPtr(projectOpt), "config_missing")
		}
		root := a.b.Root()
		cfg, _, present, cerr := a.b.ReadConfig(root)
		if cerr != nil || !present || cfg == nil {
			return a.sonarError(runID, projPtr, "config_missing")
		}
		trust, _, tpresent, terr := a.b.ReadTrust()
		if terr != nil || !tpresent || trust == nil {
			return a.sonarError(runID, projPtr, "untrusted_command")
		}
		tp, tok := trust.Projects[project]
		if !tok {
			return a.sonarError(runID, projPtr, "untrusted_command")
		}
		effectiveTP, _, effReason := a.effectiveTrustForRoot(project, root, cfg, &tp)
		if effReason != "" || effectiveTP == nil {
			return a.sonarError(runID, projPtr, "untrusted_command")
		}
		snap, serr := a.b.CaptureWorkspace(root)
		if serr != nil || snap == nil {
			return a.sonarError(runID, projPtr, "snapshot_error")
		}
		var chk *core.Check
		for i := range cfg.Checks {
			if cfg.Checks[i].ID == checkID {
				cp := cfg.Checks[i]
				chk = &cp
				break
			}
		}
		if chk == nil {
			return a.sonarError(runID, projPtr, "unknown_check")
		}
		rc := resolveCheckPolicy(root, cfg, effectiveTP, *chk, snap)
		metric, limit, prec, shapeOK := equivalenceCheckShape(*chk, rc)
		if !shapeOK {
			return a.sonarError(runID, projPtr, "ineligible_check")
		}
		if unit != metric.Unit {
			return a.sonarError(runID, projPtr, "invalid_target")
		}
		semantic := equivalenceSemanticDigest(project, *chk, rc)
		if semantic == "" {
			return a.sonarError(runID, projPtr, "state_error")
		}
		unlock, err := a.acquireStateLockWait("sonar")
		if err != nil {
			return a.sonarError(runID, projPtr, errCode(err))
		}
		defer unlock()
		rec, rerr := a.b.ReadAutoAuthorization(project)
		if rerr != nil {
			return a.sonarError(runID, projPtr, errCode(rerr))
		}
		if rec == nil || !rec.Enabled {
			return a.sonarError(runID, projPtr, "remote_authorization_missing")
		}
		if _, vreason := a.validateAutoAuthorizationIdentity(project, root, rec, true, nil); vreason != "" {
			return a.sonarError(runID, projPtr, vreason)
		}
		mapping := core.AutoEquivalenceMapping{
			Check: checkID, SemanticDigest: semantic, MetricName: metric.Name,
			SonarMetricKey: metricKey, Unit: metric.Unit, Precision: prec,
			Scope: "project", AuthorizationRevision: rec.Revision,
		}
		found := false
		for i := range rec.Mappings {
			if rec.Mappings[i].Check == checkID {
				rec.Mappings[i] = mapping
				found = true
				break
			}
		}
		if !found {
			rec.Mappings = append(rec.Mappings, mapping)
		}
		if werr := a.b.WriteAutoAuthorization(rec); werr != nil {
			return a.sonarError(runID, projPtr, "state_error")
		}
		return map[string]any{
			"schema": 1, "command": "sonar", "run": runID, "project": project,
			"status": "pass", "exit": 0, "reasons": []string{},
			"mapping": map[string]any{
				"check": checkID, "metricName": metric.Name, "sonarMetricKey": metricKey,
				"unit": metric.Unit, "precision": prec, "limit": limit, "scope": "project",
				"semanticDigest": semantic, "authorizationRevision": rec.Revision,
			},
			"authorizationRevision": rec.Revision,
		}
	case "unmap":
		if len(args) != 1 || strings.HasPrefix(args[0], "--") || args[0] == "" {
			return a.sonarError(runID, nil, "usage_error")
		}
		checkID := args[0]
		project, projPtr, ok := a.projectFromConfig(runID)
		if !ok {
			return a.sonarError(runID, projectOptPtr(projectOpt), "config_missing")
		}
		unlock, err := a.acquireStateLockWait("sonar")
		if err != nil {
			return a.sonarError(runID, projPtr, errCode(err))
		}
		defer unlock()
		rec, rerr := a.b.ReadAutoAuthorization(project)
		if rerr != nil {
			return a.sonarError(runID, projPtr, errCode(rerr))
		}
		if rec == nil {
			return a.sonarError(runID, projPtr, "remote_authorization_missing")
		}
		outMappings := make([]core.AutoEquivalenceMapping, 0, len(rec.Mappings))
		for _, m := range rec.Mappings {
			if m.Check != checkID {
				outMappings = append(outMappings, m)
			}
		}
		rec.Mappings = outMappings
		if werr := a.b.WriteAutoAuthorization(rec); werr != nil {
			return a.sonarError(runID, projPtr, "state_error")
		}
		return map[string]any{
			"schema": 1, "command": "sonar", "run": runID, "project": project,
			"status": "pass", "exit": 0, "reasons": []string{}, "unmapped": checkID,
			"authorizationRevision": rec.Revision,
		}
	case "status":
		if len(args) != 0 {
			return a.sonarError(runID, nil, "usage_error")
		}
		project := projectOpt
		if project == "" {
			p, _, ok := a.projectFromConfig(runID)
			if !ok {
				return a.sonarError(runID, nil, "config_missing")
			}
			project = p
		}
		remote := a.resolveProjectRemote(project)
		autoInfo := map[string]any{"configured": false, "enabled": false, "valid": false}
		if rec, rerr := a.b.ReadAutoAuthorization(project); rerr == nil && rec != nil {
			vreason := ""
			if rec.Enabled {
				if _, vr := a.validateAutoAuthorizationIdentity(project, a.b.Root(), rec, false, nil); vr == "" {
					_, vr2 := a.validateAutoAuthorizationIdentity(project, a.b.Root(), rec, true, nil)
					vreason = vr2
				} else {
					vreason = vr
				}
			}
			mappings := make([]map[string]any, 0, len(rec.Mappings))
			for _, m := range rec.Mappings {
				mappings = append(mappings, map[string]any{
					"check": m.Check, "metricName": m.MetricName, "sonarMetricKey": m.SonarMetricKey,
					"unit": m.Unit, "precision": m.Precision, "scope": m.Scope,
					"semanticDigest": m.SemanticDigest, "authorizationRevision": m.AuthorizationRevision,
				})
			}
			autoInfo = map[string]any{
				"configured": true, "enabled": rec.Enabled, "valid": rec.Enabled && vreason == "",
				"reason": vreason, "revision": rec.Revision, "service": rec.Service, "key": rec.Key,
				"scanner": rec.Scanner, "scannerDigest": rec.ScannerDigest,
				"bindingRevision": rec.BindingRevision, "trustRevision": rec.TrustRevision,
				"mappings": mappings,
			}
		}
		return map[string]any{
			"schema": 1, "command": "sonar", "run": runID, "project": project,
			"status": "pass", "exit": 0, "reasons": []string{}, "remote": remote, "auto": autoInfo,
		}
	default:
		return a.sonarError(runID, nil, "usage_error")
	}
}

func projectOptPtr(p string) *string {
	if p == "" {
		return nil
	}
	return &p
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func (a *App) bindingSnapshot(project string) (core.BindingSnapshot, *core.BindingRecord) {
	br, _, berr := a.b.ReadBinding(project)
	var binding core.BindingSnapshot
	binding.Project = project
	if berr != nil {
		binding.Unverified = true
		return binding, nil
	}
	if br != nil {
		binding.HasRecord = br.Exists
		if br.Unreadable {
			binding.Unverified = true
		}
		binding.Service = br.Service
		binding.Key = br.Key
		if br.Exists {
			rev := br.Revision
			binding.Revision = &rev
		}
		binding.Ambiguous = br.Ambiguous
	}
	return binding, br
}

func (a *App) trustSnapshotFor(serviceID string) core.TrustSnapshot {
	var trust core.TrustSnapshot
	trust.Service = serviceID
	if serviceID == "" {
		return trust
	}
	reg, _, _, err := a.b.ReadServices()
	if err != nil {
		trust.Unverified = true
		return trust
	}
	for _, s := range reg.Services {
		if s.ID == serviceID {
			trust.Exists = true
			rev := s.Revision
			trust.Revision = &rev
			trust.Trusted = s.Trusted && !s.Revoked
			trust.Revoked = s.Revoked
			return trust
		}
	}
	return trust
}

func (a *App) captureRemoteTask(project string) core.RemoteTask {
	binding, br := a.bindingSnapshot(project)
	service := ""
	if br != nil && br.Service != nil {
		service = *br.Service
	}
	trust := a.trustSnapshotFor(service)
	return core.RemoteTask{Project: project, Binding: binding, Trust: trust}
}

func (a *App) resolveRemoteFromTask(project string, task core.RemoteTask) core.RemoteStatus {
	now1 := a.b.ClockNow()
	curBinding, br := a.bindingSnapshot(project)
	fixedService := ""
	if task.Binding.Service != nil {
		fixedService = *task.Binding.Service
	}
	currentTrust := a.trustSnapshotFor(fixedService)
	cur := core.RemoteCurrent{Binding: curBinding, Trust: currentTrust}
	var ops, cred []core.FactRecord
	if br != nil && br.Service != nil && br.Key != nil && task.Binding.Service != nil && task.Binding.Key != nil &&
		*br.Service == *task.Binding.Service && *br.Key == *task.Binding.Key {
		if fs, err := a.b.ReadFacts(project, "ops", *br.Service, *br.Key); err == nil {
			ops = fs
		}
		if fs, err := a.b.ReadFacts(project, "cred", *br.Service, *br.Key); err == nil {
			cred = fs
		}
	}
	now2 := a.b.ClockNow()
	regressed := now2.Before(now1)
	return core.ResolveRemote(core.RemoteInput{
		Task: task, Current: cur, OpsFacts: ops, CredFacts: cred,
		ClockTrusted: true, ClockRegressed: regressed, Now: now2,
	})
}

func (a *App) resolveProjectRemote(project string) core.RemoteStatus {
	task := a.captureRemoteTask(project)
	return a.resolveRemoteFromTask(project, task)
}

var _ = time.Second
var _ = strconv.Itoa
