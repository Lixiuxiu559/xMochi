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
		unlock, err := a.b.AcquireLock("sonar")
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
		unlock, err := a.b.AcquireLock("sonar")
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
		unlock, err := a.b.AcquireLock("sonar")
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
		unlock, err := a.b.AcquireLock("sonar")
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
		return map[string]any{
			"schema": 1, "command": "sonar", "run": runID, "project": project,
			"status": "pass", "exit": 0, "reasons": []string{}, "remote": remote,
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
