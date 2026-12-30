package adapter

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Lixiuxiu559/xMochi/internal/core"
	sj "github.com/Lixiuxiu559/xMochi/internal/strictjson"
)

func (e *Env) ReadServices() (*core.ServiceRegistry, []byte, bool, error) {
	if ok, serr := e.stateDirExistsAndSafe(); serr != nil {
		return nil, nil, false, serr
	} else if !ok {
		return &core.ServiceRegistry{Schema: 1, Services: []core.ServiceRecord{}}, nil, false, nil
	}
	p := filepath.Join(e.StateDir, "sonar", "services.json")
	data, err := readNoSymlink(p, maxJSONBytes)
	if err != nil {
		if os.IsNotExist(unwrapPathErr(err)) {
			return &core.ServiceRegistry{Schema: 1, Services: []core.ServiceRecord{}}, nil, false, nil
		}
		return nil, nil, false, err
	}
	reg, xe := parseServices(data)
	if xe != nil {
		return nil, data, true, xe
	}
	return reg, data, true, nil
}

func parseServices(raw []byte) (*core.ServiceRegistry, *XError) {
	v, e := sj.Parse(raw)
	if e != nil {
		return nil, fromSJ(e)
	}
	o, e := sj.AsObject(v, "$")
	if e != nil {
		return nil, fromSJ(e)
	}
	if xe := requireKeys(o, "$", []string{"schema", "services"}, []string{"schema", "services"}); xe != nil {
		return nil, xe
	}
	schema, _, xe := getInt(o, "schema", "$", true)
	if xe != nil {
		return nil, xe
	}
	if schema != 1 {
		return nil, xerr("unsupported_schema", "unsupported services schema")
	}
	arr, e := sj.AsArray(o["services"], "$.services")
	if e != nil {
		return nil, fromSJ(e)
	}
	reg := &core.ServiceRegistry{Schema: 1, Services: []core.ServiceRecord{}}
	seen := map[string]bool{}
	for i, x := range arr {
		p := "$.services[" + strconv.Itoa(i) + "]"
		so, e := sj.AsObject(x, p)
		if e != nil {
			return nil, fromSJ(e)
		}
		allowed := []string{"id", "origin", "path", "trusted", "revoked", "revision", "maxFactSeconds"}
		req := []string{"id", "origin", "path", "trusted", "revoked", "revision"}
		if xe := requireKeys(so, p, allowed, req); xe != nil {
			return nil, xe
		}
		sr := core.ServiceRecord{}
		var err *sj.Error
		if sr.ID, err = sj.AsString(so["id"], p+".id"); err != nil {
			return nil, fromSJ(err)
		}
		if !SafeSegment(sr.ID) || seen[sr.ID] {
			return nil, xerr("invalid_value", "service id invalid or duplicated")
		}
		seen[sr.ID] = true
		if sr.Origin, err = sj.AsString(so["origin"], p+".origin"); err != nil {
			return nil, fromSJ(err)
		}
		if sr.Path, err = sj.AsString(so["path"], p+".path"); err != nil {
			return nil, fromSJ(err)
		}
		if sr.Trusted, err = sj.AsBool(so["trusted"], p+".trusted"); err != nil {
			return nil, fromSJ(err)
		}
		if sr.Revoked, err = sj.AsBool(so["revoked"], p+".revoked"); err != nil {
			return nil, fromSJ(err)
		}
		if sr.Revision, _, xe = getInt(so, "revision", p, true); xe != nil {
			return nil, xe
		}
		if sr.Revision < 0 {
			return nil, xerr("invalid_value", "service revision must be non-negative")
		}
		if _, ok := so["maxFactSeconds"]; ok {
			if sr.MaxFactAge, _, xe = getInt(so, "maxFactSeconds", p, false); xe != nil {
				return nil, xe
			}
			if sr.MaxFactAge < 0 {
				return nil, xerr("invalid_value", "maxFactSeconds must be non-negative")
			}
		}
		reg.Services = append(reg.Services, sr)
	}
	return reg, nil
}

func (e *Env) WriteServices(reg *core.ServiceRegistry) error {
	if err := e.EnsureStateDir(); err != nil {
		return err
	}
	type svcJSON struct {
		ID             string `json:"id"`
		Origin         string `json:"origin"`
		Path           string `json:"path"`
		Trusted        bool   `json:"trusted"`
		Revoked        bool   `json:"revoked"`
		Revision       int    `json:"revision"`
		MaxFactSeconds int    `json:"maxFactSeconds,omitempty"`
	}
	out := struct {
		Schema   int       `json:"schema"`
		Services []svcJSON `json:"services"`
	}{Schema: 1, Services: []svcJSON{}}
	for _, s := range reg.Services {
		out.Services = append(out.Services, svcJSON{ID: s.ID, Origin: s.Origin, Path: s.Path, Trusted: s.Trusted, Revoked: s.Revoked, Revision: s.Revision, MaxFactSeconds: s.MaxFactAge})
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	_, werr := WriteFileAtomic(e.StateDir, "sonar/services.json", append(b, '\n'), 0o600)
	return werr
}

func (e *Env) ReadBinding(project string) (*core.BindingRecord, bool, error) {
	if !SafeSegment(project) {
		return nil, false, xerr("invalid_value", "invalid project segment")
	}
	if ok, serr := e.stateDirExistsAndSafe(); serr != nil {
		return nil, false, serr
	} else if !ok {
		return &core.BindingRecord{Project: project, Exists: false}, false, nil
	}
	p := filepath.Join(e.StateDir, "sonar", "bindings", project+".json")
	data, err := readNoSymlink(p, maxJSONBytes)
	if err != nil {
		if os.IsNotExist(unwrapPathErr(err)) {
			return &core.BindingRecord{Project: project, Exists: false}, false, nil
		}
		return nil, false, xerr("binding_unverified", "binding unreadable")
	}
	br, xe := parseBinding(project, data)
	if xe != nil {
		// Keep an unverified marker rather than guessing a target.
		return &core.BindingRecord{Project: project, Exists: true, Unreadable: true}, true, nil
	}
	return br, true, nil
}

func parseBinding(project string, raw []byte) (*core.BindingRecord, *XError) {
	v, e := sj.Parse(raw)
	if e != nil {
		return nil, fromSJ(e)
	}
	o, e := sj.AsObject(v, "$")
	if e != nil {
		return nil, fromSJ(e)
	}
	if xe := requireKeys(o, "$", []string{"schema", "project", "revision", "service", "key"}, []string{"schema", "project", "revision", "service", "key"}); xe != nil {
		return nil, xe
	}
	schema, _, xe := getInt(o, "schema", "$", true)
	if xe != nil {
		return nil, xe
	}
	if schema != 1 {
		return nil, xerr("unsupported_schema", "unsupported binding schema")
	}
	proj, _, xe := getStr(o, "project", "$", true, "")
	if xe != nil {
		return nil, xe
	}
	if proj != project {
		return nil, xerr("binding_mismatch", "binding project does not match")
	}
	rev, _, xe := getInt(o, "revision", "$", true)
	if xe != nil {
		return nil, xe
	}
	if rev < 0 {
		return nil, xerr("invalid_value", "binding revision must be non-negative")
	}
	service, xe := getOptStr(o, "service", "$")
	if xe != nil {
		return nil, xe
	}
	key, xe := getOptStr(o, "key", "$")
	if xe != nil {
		return nil, xe
	}
	br := &core.BindingRecord{Project: project, Revision: rev, Service: service, Key: key, Exists: true}
	if (service == nil) != (key == nil) {
		br.Ambiguous = true
	}
	if service != nil && !SafeSegment(*service) {
		br.Ambiguous = true
	}
	if key != nil && *key == "" {
		br.Ambiguous = true
	}
	return br, nil
}

func (e *Env) WriteBinding(br *core.BindingRecord) error {
	if err := e.EnsureStateDir(); err != nil {
		return err
	}
	type bindingJSON struct {
		Schema   int     `json:"schema"`
		Project  string  `json:"project"`
		Revision int     `json:"revision"`
		Service  *string `json:"service"`
		Key      *string `json:"key"`
	}
	b, err := json.MarshalIndent(bindingJSON{Schema: 1, Project: br.Project, Revision: br.Revision, Service: br.Service, Key: br.Key}, "", "  ")
	if err != nil {
		return err
	}
	_, werr := WriteFileAtomic(e.StateDir, "sonar/bindings/"+br.Project+".json", append(b, '\n'), 0o600)
	return werr
}

func (e *Env) ReadFacts(project, source, service, key string) ([]core.FactRecord, error) {
	if !SafeSegment(project) || !SafeSegment(source) || !SafeSegment(service) || !SafeSegment(key) {
		return nil, nil
	}
	if ok, serr := e.stateDirExistsAndSafe(); serr != nil {
		return nil, serr
	} else if !ok {
		return nil, nil
	}
	rel := filepath.Join("sonar", "facts", source, project, service, key, "status.json")
	p := filepath.Join(e.StateDir, rel)
	if err := e.CheckProtected(p, true); err != nil {
		if os.IsNotExist(unwrapPathErr(err)) {
			return nil, nil
		}
		if xe, ok := err.(*XError); ok && xe.Code == "untrusted_source" {
			return []core.FactRecord{{Source: source, Project: project, Service: service, Key: key, Trusted: false, MaxDurationSeconds: 0, FromScopeDir: true}}, nil
		}
		return []core.FactRecord{{Source: source, Project: project, Service: service, Key: key, Trusted: true, ReadError: "unreadable", MaxDurationSeconds: 0, FromScopeDir: true}}, nil
	}
	data, rerr := readNoSymlink(p, maxJSONBytes)
	if rerr != nil {
		return []core.FactRecord{{Source: source, Project: project, Service: service, Key: key, Trusted: true, ReadError: "unreadable", MaxDurationSeconds: 0, FromScopeDir: true}}, nil
	}
	fr, xe := parseFactStatus(source, data)
	if xe != nil {
		return []core.FactRecord{{Source: source, Project: project, Service: service, Key: key, Trusted: true, ReadError: xe.Code, MaxDurationSeconds: 0, FromScopeDir: true}}, nil
	}
	return []core.FactRecord{fr}, nil
}

func parseFactStatus(source string, raw []byte) (core.FactRecord, *XError) {
	var fr core.FactRecord
	fr.Source = source
	fr.Trusted = true
	fr.FromScopeDir = true
	v, e := sj.Parse(raw)
	if e != nil {
		return fr, fromSJ(e)
	}
	o, e := sj.AsObject(v, "$")
	if e != nil {
		return fr, fromSJ(e)
	}
	allowed := []string{"schema", "project", "service", "key", "bindingRevision", "trustRevision", "issuer", "observedAt", "validUntil", "state", "maxDurationSeconds"}
	if xe := requireKeys(o, "$", allowed, []string{"schema", "project", "service", "key", "bindingRevision", "trustRevision", "issuer", "observedAt", "validUntil", "state", "maxDurationSeconds"}); xe != nil {
		return fr, xe
	}
	schema, _, xe := getInt(o, "schema", "$", true)
	if xe != nil {
		return fr, xe
	}
	if schema != 1 {
		return fr, xerr("unsupported_schema", "unsupported fact schema")
	}
	var err *sj.Error
	if fr.Project, err = sj.AsString(o["project"], "$.project"); err != nil {
		return fr, fromSJ(err)
	}
	if fr.Service, err = sj.AsString(o["service"], "$.service"); err != nil {
		return fr, fromSJ(err)
	}
	if fr.Key, err = sj.AsString(o["key"], "$.key"); err != nil {
		return fr, fromSJ(err)
	}
	if fr.BindingRevision, _, xe = getInt(o, "bindingRevision", "$", true); xe != nil {
		return fr, xe
	}
	if fr.TrustRevision, _, xe = getInt(o, "trustRevision", "$", true); xe != nil {
		return fr, xe
	}
	if fr.Issuer, err = sj.AsString(o["issuer"], "$.issuer"); err != nil {
		return fr, fromSJ(err)
	}
	if fr.ObservedAt, err = sj.AsString(o["observedAt"], "$.observedAt"); err != nil {
		return fr, fromSJ(err)
	}
	if fr.ValidUntil, err = sj.AsString(o["validUntil"], "$.validUntil"); err != nil {
		return fr, fromSJ(err)
	}
	if fr.State, err = sj.AsString(o["state"], "$.state"); err != nil {
		return fr, fromSJ(err)
	}
	if fr.MaxDurationSeconds, _, xe = getInt(o, "maxDurationSeconds", "$", true); xe != nil {
		return fr, xe
	}
	return fr, nil
}

var _ = bytes.NewBuffer
var _ = strings.TrimSpace

// ReadCredentialReference returns only the stable non-secret reference digest
// for the scoped credential record, allowing callers to detect removal or
// replacement without handling or persisting the token again.
func (e *Env) ReadCredentialReference(project, service, key string) (string, error) {
	rec, err := e.ReadCredential(project, service, key)
	if err != nil {
		return "", err
	}
	return core.CredentialReferenceDigest(rec), nil
}

// ReadCredential resolves only the credential scoped to the exact project,
// service and target key. It never searches alternative identities or
// environment variables. Missing, malformed, mismatched or overly accessible
// records fail with bounded credential reason codes and no secret output.
func (e *Env) ReadCredential(project, service, key string) (*core.CredentialRecord, error) {
	if !SafeSegment(project) || !SafeSegment(service) || !SafeSegment(key) {
		return nil, xerr("credential_invalid", "invalid credential scope")
	}
	if ok, serr := e.stateDirExistsAndSafe(); serr != nil {
		return nil, xerr("credential_invalid", "state directory unverified")
	} else if !ok {
		return nil, xerr("credential_missing", "credential missing")
	}
	p := filepath.Join(e.StateDir, "sonar", "credentials", project, service, key+".json")
	if err := e.CheckProtected(p, true); err != nil {
		if os.IsNotExist(unwrapPathErr(err)) {
			return nil, xerr("credential_missing", "credential missing")
		}
		return nil, xerr("credential_invalid", "credential path rejected")
	}
	fi, lerr := os.Lstat(p)
	if lerr != nil {
		if os.IsNotExist(lerr) {
			return nil, xerr("credential_missing", "credential missing")
		}
		return nil, xerr("credential_invalid", "credential unreadable")
	}
	if isLinkOrReparse(fi) || !fi.Mode().IsRegular() {
		return nil, xerr("credential_invalid", "credential file invalid")
	}
	if err := checkOwnerOnlyFilePlatform(p, fi); err != nil {
		return nil, xerr("credential_invalid", "credential file permissions invalid")
	}
	data, rerr := readNoSymlink(p, maxJSONBytes)
	if rerr != nil {
		if os.IsNotExist(unwrapPathErr(rerr)) {
			return nil, xerr("credential_missing", "credential missing")
		}
		return nil, xerr("credential_invalid", "credential unreadable")
	}
	rec, xe := parseCredential(project, service, key, data)
	if xe != nil {
		return nil, xerr("credential_invalid", "credential record invalid")
	}
	return rec, nil
}

func parseCredential(project, service, key string, raw []byte) (*core.CredentialRecord, *XError) {
	v, e := sj.Parse(raw)
	if e != nil {
		return nil, fromSJ(e)
	}
	o, e := sj.AsObject(v, "$")
	if e != nil {
		return nil, fromSJ(e)
	}
	allowed := []string{"schema", "project", "service", "key", "identity", "scopes", "token"}
	if xe := requireKeys(o, "$", allowed, allowed); xe != nil {
		return nil, xe
	}
	schema, _, xe := getInt(o, "schema", "$", true)
	if xe != nil {
		return nil, xe
	}
	if schema != 1 {
		return nil, xerr("unsupported_schema", "unsupported credential schema")
	}
	rec := &core.CredentialRecord{}
	var err *sj.Error
	if rec.Project, err = sj.AsString(o["project"], "$.project"); err != nil {
		return nil, fromSJ(err)
	}
	if rec.Service, err = sj.AsString(o["service"], "$.service"); err != nil {
		return nil, fromSJ(err)
	}
	if rec.Key, err = sj.AsString(o["key"], "$.key"); err != nil {
		return nil, fromSJ(err)
	}
	if rec.Identity, err = sj.AsString(o["identity"], "$.identity"); err != nil {
		return nil, fromSJ(err)
	}
	if rec.Token, err = sj.AsString(o["token"], "$.token"); err != nil {
		return nil, fromSJ(err)
	}
	if rec.Project != project || rec.Service != service || rec.Key != key {
		return nil, xerr("credential_mismatch", "credential scope does not match target")
	}
	if !safeCredentialText(rec.Identity, 256) {
		return nil, xerr("invalid_value", "credential identity invalid")
	}
	if !safeCredentialText(rec.Token, 8192) {
		return nil, xerr("invalid_value", "credential token invalid")
	}
	arr, e := sj.AsArray(o["scopes"], "$.scopes")
	if e != nil {
		return nil, fromSJ(e)
	}
	if len(arr) == 0 {
		return nil, xerr("invalid_value", "credential scopes empty")
	}
	seen := map[string]bool{}
	for i, x := range arr {
		sc, e := sj.AsString(x, "$.scopes["+strconv.Itoa(i)+"]")
		if e != nil {
			return nil, fromSJ(e)
		}
		if (sc != "scan" && sc != "gate") || seen[sc] {
			return nil, xerr("invalid_value", "credential scope invalid or duplicated")
		}
		seen[sc] = true
		rec.Scopes = append(rec.Scopes, sc)
	}
	return rec, nil
}

func safeCredentialText(s string, max int) bool {
	if s == "" || len(s) > max || strings.TrimSpace(s) != s {
		return false
	}
	for _, r := range s {
		if r <= 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}
