package app

import (
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/adapter"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

const remoteFixtureSource = `package main

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func cfgStr(m map[string]any, k string) string {
	if v, ok := m[k].(string); ok {
		return v
	}
	return ""
}

func cfgBool(m map[string]any, k string) bool {
	if v, ok := m[k].(bool); ok {
		return v
	}
	return false
}

func cfgNum(m map[string]any, k string) int {
	if v, ok := m[k].(float64); ok {
		return int(v)
	}
	return 0
}

func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "x"
	}
	return b.String()
}

func observe(dir, kind string, args []string, extra map[string]any) {
	if dir == "" {
		return
	}
	_ = os.MkdirAll(dir, 0700)
	env := map[string]string{}
	for _, e := range os.Environ() {
		if i := strings.IndexByte(e, '='); i > 0 {
			env[e[:i]] = e[i+1:]
		}
	}
	doc := map[string]any{"args": args, "env": env}
	for k, v := range extra {
		doc[k] = v
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return
	}
	name := kind + "-" + strconv.Itoa(os.Getpid()) + ".json"
	_ = os.WriteFile(filepath.Join(dir, name), b, 0600)
}

func main() {
	exe, _ := os.Executable()
	raw, _ := os.ReadFile(filepath.Join(filepath.Dir(exe), "fixture.json"))
	cfg := map[string]any{}
	_ = json.Unmarshal(raw, &cfg)
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "--version" {
		observe(cfgStr(cfg, "observeDir"), "version", args, nil)
		if code := cfgNum(cfg, "versionExit"); code != 0 {
			os.Exit(code)
		}
		line := cfgStr(cfg, "versionLine")
		if line == "" {
			line = "SonarScanner CLI 4.8.1.3023"
		}
		fmt.Println(line)
		return
	}
	props := map[string]string{}
	for _, a := range args {
		if strings.HasPrefix(a, "-D") {
			rest := strings.TrimPrefix(a, "-D")
			if i := strings.IndexByte(rest, '='); i > 0 {
				props[rest[:i]] = rest[i+1:]
			}
		}
	}
	if key, ok := props["sonar.projectKey"]; ok {
		srcDir := props["sonar.projectBaseDir"]
		extra := map[string]any{"sourceHasScannerwork": false}
		if _, err := os.Stat(filepath.Join(srcDir, ".scannerwork")); err == nil {
			extra["sourceHasScannerwork"] = true
		}
		allPaths := []string{}
		allContents := []string{}
		allExists := []bool{}
		byProp := map[string]any{}
		for _, propName := range []string{"sonar.coverageReportPaths", "sonar.coverage.jacoco.xmlReportPaths", "sonar.javascript.lcov.reportPaths"} {
			covPaths := props[propName]
			if covPaths == "" {
				continue
			}
			paths := []string{}
			contents := []string{}
			exists := []bool{}
			for _, cp := range strings.Split(covPaths, ",") {
				paths = append(paths, cp)
				b, err := os.ReadFile(cp)
				if err != nil {
					exists = append(exists, false)
					contents = append(contents, "")
					continue
				}
				exists = append(exists, true)
				contents = append(contents, string(b))
			}
			byProp[propName] = map[string]any{"paths": paths, "contents": contents, "exists": exists}
			allPaths = append(allPaths, paths...)
			allContents = append(allContents, contents...)
			allExists = append(allExists, exists...)
		}
		if len(allPaths) > 0 {
			extra["coveragePaths"] = allPaths
			extra["coverageExists"] = allExists
			extra["coverageContents"] = allContents
			extra["coverageByProperty"] = byProp
		}
		observe(cfgStr(cfg, "observeDir"), "scan-"+safeName(key), args, extra)
		if marker := cfgStr(cfg, "noiseMarker"); marker != "" {
			fmt.Println(marker)
			fmt.Fprintln(os.Stderr, marker)
		}
		if started := cfgStr(cfg, "scanStartedFile"); started != "" {
			_ = os.WriteFile(started, []byte("started\n"), 0600)
		}
		if cfgBool(cfg, "postSubmit") {
			token := os.Getenv("SONAR_TOKEN")
			host := props["sonar.host.url"]
			req, _ := http.NewRequest(http.MethodPost, strings.TrimSuffix(host, "/")+"/api/ce/submit", strings.NewReader("{}"))
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
			cl := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Timeout: 5 * time.Second}
			if resp, err := cl.Do(req); err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}
		}
		if wait := cfgStr(cfg, "scanWaitFile"); wait != "" {
			deadline := time.Now().Add(10 * time.Second)
			for {
				if _, err := os.Stat(wait); err == nil {
					break
				}
				if time.Now().After(deadline) {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
		}
		if ms := cfgNum(cfg, "scanSleepMs"); ms > 0 {
			time.Sleep(time.Duration(ms) * time.Millisecond)
		}
		if code := cfgNum(cfg, "scanExit"); code != 0 {
			os.Exit(code)
		}
		if cfgBool(cfg, "reportMissing") {
			return
		}
		if cfgBool(cfg, "reportOldOnly") {
			old := filepath.Join(srcDir, ".scannerwork")
			_ = os.MkdirAll(old, 0700)
			_ = os.WriteFile(filepath.Join(old, "report-task.txt"), []byte("projectKey="+key+"\nserverUrl="+props["sonar.host.url"]+"\nceTaskId=oldtask\n"), 0600)
			return
		}
		taskID := cfgStr(cfg, "reportTaskId")
		if taskID == "" {
			if v, err := os.ReadFile(filepath.Join(srcDir, "src", "task-id.txt")); err == nil {
				taskID = strings.TrimSpace(string(v))
			}
		}
		pk := cfgStr(cfg, "reportProjectKey")
		if pk == "" {
			pk = key
		}
		su := cfgStr(cfg, "reportServerUrl")
		if su == "" {
			su = props["sonar.host.url"]
		}
		wd := props["sonar.working.directory"]
		_ = os.MkdirAll(wd, 0700)
		content := fmt.Sprintf("projectKey=%s\nserverUrl=%s\nceTaskId=%s\ndashboardUrl=%s/dashboard\n", pk, su, taskID, su)
		_ = os.WriteFile(filepath.Join(wd, "report-task.txt"), []byte(content), 0600)
		return
	}
	if name := cfgStr(cfg, "writeArtifactName"); name != "" {
		_ = os.WriteFile(name, []byte(cfgStr(cfg, "writeArtifactContent")), 0600)
	}
	observe(cfgStr(cfg, "localObserveDir"), "local", args, nil)
	fmt.Print(cfgStr(cfg, "localReport"))
	if code := cfgNum(cfg, "localExit"); code != 0 {
		os.Exit(code)
	}
}
`

type remoteFixtureConfig struct {
	LocalReport          string `json:"localReport,omitempty"`
	LocalObserveDir      string `json:"localObserveDir,omitempty"`
	LocalExit            int    `json:"localExit,omitempty"`
	WriteArtifactName    string `json:"writeArtifactName,omitempty"`
	WriteArtifactContent string `json:"writeArtifactContent,omitempty"`
	ObserveDir           string `json:"observeDir,omitempty"`
	VersionLine          string `json:"versionLine,omitempty"`
	VersionExit          int    `json:"versionExit,omitempty"`
	ScanExit             int    `json:"scanExit,omitempty"`
	ScanSleepMs          int    `json:"scanSleepMs,omitempty"`
	ScanStartedFile      string `json:"scanStartedFile,omitempty"`
	ScanWaitFile         string `json:"scanWaitFile,omitempty"`
	PostSubmit           bool   `json:"postSubmit,omitempty"`
	NoiseMarker          string `json:"noiseMarker,omitempty"`
	ReportProjectKey     string `json:"reportProjectKey,omitempty"`
	ReportServerURL      string `json:"reportServerUrl,omitempty"`
	ReportTaskID         string `json:"reportTaskId,omitempty"`
	ReportMissing        bool   `json:"reportMissing,omitempty"`
	ReportOldOnly        bool   `json:"reportOldOnly,omitempty"`
}

type remoteFixture struct {
	t               *testing.T
	base            string
	state           string
	cache           string
	now             time.Time
	localTool       string
	scannerTool     string
	scannerCfgPath  string
	localObserveDir string
	scanObserveDir  string
	rootByProject   map[string]string
	remoteRequired  map[string]bool
}

func canonTempPath(t *testing.T, p string) string {
	t.Helper()
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return p
}

func remoteWriteFile(t *testing.T, p, data string, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), perm); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, perm); err != nil {
		t.Fatal(err)
	}
}

func remoteCopyExecutable(t *testing.T, src, dst string) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dst, 0o755); err != nil {
		t.Fatal(err)
	}
}

func buildRemoteFixtureBinary(t *testing.T, base string) string {
	t.Helper()
	exe := "fixture"
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	srcDir := filepath.Join(base, "fixturesrc")
	src := filepath.Join(srcDir, "main.go")
	if err := os.MkdirAll(srcDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte(remoteFixtureSource), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(base, "fixture-bin", exe)
	if err := os.MkdirAll(filepath.Dir(out), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-o", out, src)
	cmd.Dir = srcDir
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build remote fixture binary: %v\n%s", err, b)
	}
	return out
}

func newRemoteFixture(t *testing.T) *remoteFixture {
	t.Helper()
	base := canonTempPath(t, t.TempDir())
	state := filepath.Join(base, "state")
	cache := filepath.Join(base, "cache")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	built := buildRemoteFixtureBinary(t, base)
	exe := "fixture"
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	localTool := filepath.Join(base, "local-tool", exe)
	scannerTool := filepath.Join(base, "scanner-tool", exe)
	remoteCopyExecutable(t, built, localTool)
	remoteCopyExecutable(t, built, scannerTool)
	localObserve := filepath.Join(base, "local-observe")
	scanObserve := filepath.Join(base, "scanner-observe")
	if err := os.MkdirAll(localObserve, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(scanObserve, 0o700); err != nil {
		t.Fatal(err)
	}
	f := &remoteFixture{
		t: t, base: base, state: state, cache: cache,
		now:             time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC),
		localTool:       localTool,
		scannerTool:     scannerTool,
		scannerCfgPath:  filepath.Join(filepath.Dir(scannerTool), "fixture.json"),
		localObserveDir: localObserve,
		scanObserveDir:  scanObserve,
		rootByProject:   map[string]string{},
		remoteRequired:  map[string]bool{},
	}
	localCfg := remoteFixtureConfig{
		LocalReport:     `{"schema":1,"complete":true,"analysis":"Java","rule":"local","version":"1","tool":"local@1","environment":[],"covered":["src/main.txt"],"tests":null,"total":0,"findings":[],"metrics":[]}`,
		LocalObserveDir: localObserve,
	}
	f.writeConfig(filepath.Join(filepath.Dir(localTool), "fixture.json"), localCfg)
	f.resetScannerConfig()
	t.Cleanup(func() {
		_ = os.RemoveAll(filepath.Join(state, "sonar", "credentials"))
		_ = os.RemoveAll(localObserve)
		_ = os.RemoveAll(scanObserve)
		_ = filepath.Walk(state, func(p string, info os.FileInfo, err error) error {
			if err != nil || info == nil {
				return nil
			}
			if info.IsDir() {
				_ = os.Chmod(p, 0o700)
			} else {
				_ = os.Chmod(p, 0o600)
			}
			return nil
		})
	})
	return f
}

func (f *remoteFixture) writeConfig(path string, cfg remoteFixtureConfig) {
	f.t.Helper()
	b, err := json.Marshal(cfg)
	if err != nil {
		f.t.Fatal(err)
	}
	remoteWriteFile(f.t, path, string(b), 0o600)
}

func (f *remoteFixture) resetScannerConfig() {
	f.writeConfig(f.scannerCfgPath, remoteFixtureConfig{
		ObserveDir:  f.scanObserveDir,
		VersionLine: "SonarScanner CLI 4.8.1.3023",
	})
}

func (f *remoteFixture) setScannerConfig(cfg remoteFixtureConfig) {
	if cfg.ObserveDir == "" {
		cfg.ObserveDir = f.scanObserveDir
	}
	if cfg.VersionLine == "" {
		cfg.VersionLine = "SonarScanner CLI 4.8.1.3023"
	}
	f.writeConfig(f.scannerCfgPath, cfg)
}

func (f *remoteFixture) addProject(project string, remoteRequired bool) string {
	f.t.Helper()
	root := filepath.Join(f.base, "projects", project)
	root = canonTempPath(f.t, func() string {
		if err := os.MkdirAll(root, 0o755); err != nil {
			f.t.Fatal(err)
		}
		return root
	}())
	remoteWriteFile(f.t, filepath.Join(root, "rules", "rule.md"), "rule-v1\n", 0o644)
	remoteWriteFile(f.t, filepath.Join(root, "src", "main.txt"), "content\n", 0o644)
	chk := map[string]any{
		"id": "local", "module": "root", "analysis": "Java", "rule": "local", "version": "1",
		"source": "rules/rule.md", "required": true, "scope": []string{"src/main.txt"},
		"argv": []string{f.localTool, "--json"}, "report": "json-v1",
		"tests": false, "findingExits": []int{1}, "severity": "error", "timeoutSeconds": 30,
	}
	if remoteRequired {
		chk["remoteRequired"] = true
	}
	cfg := map[string]any{
		"schema": 1, "project": project, "target": nil,
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
		"checks":  []any{chk},
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	remoteWriteFile(f.t, filepath.Join(root, ".xmochi", "project.json"), string(b)+"\n", 0o644)
	f.rootByProject[project] = root
	f.remoteRequired[project] = remoteRequired
	f.writeTrustFile()
	return root
}

func (f *remoteFixture) setRemoteRequired(project string, required bool) {
	f.t.Helper()
	f.remoteRequired[project] = required
	path := filepath.Join(f.rootByProject[project], ".xmochi", "project.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		f.t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		f.t.Fatal(err)
	}
	checks := cfg["checks"].([]any)
	chk := checks[0].(map[string]any)
	if required {
		chk["remoteRequired"] = true
	} else {
		delete(chk, "remoteRequired")
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	remoteWriteFile(f.t, path, string(b)+"\n", 0o644)
}

func (f *remoteFixture) writeTrustFile() {
	f.t.Helper()
	ruleDigest := core.DigestBytes([]byte("rule-v1\n"))
	projects := map[string]any{}
	for project, root := range f.rootByProject {
		projects[project] = map[string]any{
			"root": root, "profile": "p1",
			"checks": map[string]any{"local": map[string]any{
				"argv": []string{f.localTool, "--json"}, "tool": "local@1", "adapter": "json@1",
				"ruleDigest": ruleDigest, "environment": map[string]string{"Go": "1.26.6"}, "dependencies": map[string]string{},
			}},
		}
	}
	doc := map[string]any{"schema": 1, "projects": projects}
	b, _ := json.MarshalIndent(doc, "", "  ")
	remoteWriteFile(f.t, filepath.Join(f.state, "trust.json"), string(b)+"\n", 0o600)
}

func (f *remoteFixture) envFor(project string) *adapter.Env {
	root := f.rootByProject[project]
	now := f.now
	return &adapter.Env{Cwd: root, StateDir: f.state, CacheDir: f.cache, Clock: func() time.Time { return now }}
}

func (f *remoteFixture) appFor(project string) *App {
	return New(f.envFor(project))
}

func (f *remoteFixture) writeServices(services ...map[string]any) {
	f.t.Helper()
	if len(services) == 0 {
		services = []map[string]any{
			{"id": "s1", "origin": "https://127.0.0.1:1", "path": "", "trusted": true, "revoked": false, "revision": 1},
		}
	}
	doc := map[string]any{"schema": 1, "services": services}
	b, _ := json.MarshalIndent(doc, "", "  ")
	remoteWriteFile(f.t, filepath.Join(f.state, "sonar", "services.json"), string(b)+"\n", 0o600)
}

func (f *remoteFixture) trustService(id, origin, path string) {
	f.t.Helper()
	env := f.envFor("")
	// RunSonar trust only needs state dir; use a temporary Cwd that exists.
	env.Cwd = f.base
	out := New(env).RunSonar("trust", []string{id, strings.TrimSuffix(origin+path, "/")}, "rt")
	if out["exit"] != 0 {
		f.t.Fatalf("trust service %s failed: %+v", id, out)
	}
}

func (f *remoteFixture) revokeService(id string) {
	f.t.Helper()
	env := f.envFor("")
	env.Cwd = f.base
	out := New(env).RunSonar("revoke", []string{id}, "rr")
	if out["exit"] != 0 {
		f.t.Fatalf("revoke service %s failed: %+v", id, out)
	}
}

func (f *remoteFixture) bind(project, service, key string) {
	f.t.Helper()
	out := f.appFor(project).RunSonar("bind", []string{service, key}, "rb")
	if out["exit"] != 0 {
		f.t.Fatalf("bind %s->%s/%s failed: %+v", project, service, key, out)
	}
}

func (f *remoteFixture) writeBindingRaw(project, content string) {
	f.t.Helper()
	remoteWriteFile(f.t, filepath.Join(f.state, "sonar", "bindings", project+".json"), content, 0o600)
}

func (f *remoteFixture) writeCredential(project, service, key, identity string, scopes []string, token string) {
	f.t.Helper()
	doc := map[string]any{
		"schema": 1, "project": project, "service": service, "key": key,
		"identity": identity, "scopes": scopes, "token": token,
	}
	b, _ := json.MarshalIndent(doc, "", "  ")
	remoteWriteFile(f.t, filepath.Join(f.state, "sonar", "credentials", project, service, key+".json"), string(b)+"\n", 0o600)
}

func (f *remoteFixture) removeCredential(project, service, key string) {
	_ = os.Remove(filepath.Join(f.state, "sonar", "credentials", project, service, key+".json"))
}

func (f *remoteFixture) writeFact(project, source, service, key, state, obs, valid string) {
	f.t.Helper()
	doc := map[string]any{
		"schema": 1, "project": project, "service": service, "key": key,
		"bindingRevision": 1, "trustRevision": 1, "issuer": source + "-issuer",
		"observedAt": obs, "validUntil": valid, "state": state, "maxDurationSeconds": 3600,
	}
	b, _ := json.MarshalIndent(doc, "", "  ")
	remoteWriteFile(f.t, filepath.Join(f.state, "sonar", "facts", source, project, service, key, "status.json"), string(b)+"\n", 0o600)
}

func (f *remoteFixture) check(project string, req CheckRequest) core.CheckOutput {
	f.t.Helper()
	if req.Mode == "" {
		req.Mode = "full"
	}
	if req.RemoteTimeout == 0 {
		req.RemoteTimeout = 5 * time.Second
	}
	if req.RemoteScan && req.Scanner == "" {
		req.Scanner = f.scannerTool
	}
	return f.appFor(project).RunCheck(req)
}

func (f *remoteFixture) localCheck(project string) core.CheckOutput {
	return f.check(project, CheckRequest{})
}

func (f *remoteFixture) scannerObservations() []map[string]any {
	f.t.Helper()
	return readObservationDir(f.t, f.scanObserveDir)
}

func (f *remoteFixture) localObservations() []map[string]any {
	f.t.Helper()
	return readObservationDir(f.t, f.localObserveDir)
}

func readObservationDir(t *testing.T, dir string) []map[string]any {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	var out []map[string]any
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, ent.Name()))
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		out = append(out, doc)
	}
	return out
}

func clearObservationDir(t *testing.T, dir string) {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	for _, ent := range entries {
		_ = os.Remove(filepath.Join(dir, ent.Name()))
	}
}

func observationEnv(doc map[string]any) map[string]string {
	out := map[string]string{}
	raw, _ := doc["env"].(map[string]any)
	for k, v := range raw {
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	return out
}

func observationHasValue(doc map[string]any, needle string) bool {
	if strings.Contains(fmt.Sprint(doc["args"]), needle) {
		return true
	}
	for _, v := range observationEnv(doc) {
		if strings.Contains(v, needle) {
			return true
		}
	}
	return false
}

// ---- loopback receivers -------------------------------------------------

type mockRequest struct {
	Method   string
	Path     string
	RawQuery string
	Query    url.Values
	Auth     string
	Location string
}

type mockReceiver struct {
	t       *testing.T
	prefix  string
	srv     *httptest.Server
	mu      sync.Mutex
	reqs    []mockRequest
	handler http.HandlerFunc
}

func newMockReceiver(t *testing.T, prefix string) *mockReceiver {
	t.Helper()
	rec := &mockReceiver{t: t, prefix: prefix}
	rec.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.mu.Lock()
		rec.reqs = append(rec.reqs, mockRequest{
			Method: r.Method, Path: r.URL.Path, RawQuery: r.URL.RawQuery,
			Query: r.URL.Query(), Auth: r.Header.Get("Authorization"),
		})
		h := rec.handler
		rec.mu.Unlock()
		if h == nil {
			http.NotFound(w, r)
			return
		}
		h(w, r)
	}))
	return rec
}

func (m *mockReceiver) setHandler(h http.HandlerFunc) {
	m.mu.Lock()
	m.handler = h
	m.mu.Unlock()
}

func (m *mockReceiver) requests() []mockRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]mockRequest, len(m.reqs))
	copy(out, m.reqs)
	return out
}

func (m *mockReceiver) clear() {
	m.mu.Lock()
	m.reqs = nil
	m.mu.Unlock()
}

func (m *mockReceiver) countPath(suffix string) int {
	n := 0
	for _, r := range m.requests() {
		if r.Path == m.prefix+suffix {
			n++
		}
	}
	return n
}

func setRemoteTestRoots(t *testing.T, receivers ...*mockReceiver) {
	t.Helper()
	pool := x509.NewCertPool()
	for _, r := range receivers {
		pool.AddCert(r.srv.Certificate())
	}
	sonarTestRootCAs = pool
	t.Cleanup(func() { sonarTestRootCAs = nil })
}

func writeJSONResponse(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeRawResponse(w http.ResponseWriter, status int, contentType, body string) {
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

type mockTaskSpec struct {
	ComponentKey  string
	SubmitLogin   string
	AnalysisID    string
	Statuses      []string
	OmitAnalysis  bool
	OmitSubmitter bool
	OverrideID    string
}

type mockSonarState struct {
	mu               sync.Mutex
	prefix           string
	keys             map[string]bool
	tasks            map[string]*mockTaskSpec
	taskCalls        map[string]int
	gates            map[string]string
	gateDetails      map[string]map[string]any
	diagnostic       string
	systemHandler    func(w http.ResponseWriter, r *http.Request) bool
	componentHandler func(w http.ResponseWriter, r *http.Request, key string) bool
	taskHandler      func(w http.ResponseWriter, r *http.Request, id string, call int) bool
	gateHandler      func(w http.ResponseWriter, r *http.Request, analysisID string) bool
}

func newMockSonarState(prefix string) *mockSonarState {
	return &mockSonarState{prefix: prefix, keys: map[string]bool{}, tasks: map[string]*mockTaskSpec{}, taskCalls: map[string]int{}, gates: map[string]string{}, gateDetails: map[string]map[string]any{}}
}

func (s *mockSonarState) addKey(key string) {
	s.mu.Lock()
	s.keys[key] = true
	s.mu.Unlock()
}

func (s *mockSonarState) addTask(id string, spec mockTaskSpec) {
	s.mu.Lock()
	cp := spec
	s.tasks[id] = &cp
	s.mu.Unlock()
}

func (s *mockSonarState) addGate(analysisID, status string) {
	s.mu.Lock()
	s.gates[analysisID] = status
	s.mu.Unlock()
}

func (s *mockSonarState) setGateDetails(analysisID string, details map[string]any) {
	s.mu.Lock()
	s.gateDetails[analysisID] = details
	s.mu.Unlock()
}

func (s *mockSonarState) handler(rec *mockReceiver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.prefix != "" && !strings.HasPrefix(r.URL.Path, s.prefix) {
			http.NotFound(w, r)
			return
		}
		rel := strings.TrimPrefix(r.URL.Path, s.prefix)
		if r.Method == http.MethodPost && rel == "/api/ce/submit" {
			writeJSONResponse(w, 200, map[string]any{"taskId": "submitted"})
			return
		}
		if r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		s.mu.Lock()
		diag := s.diagnostic
		sysH := s.systemHandler
		compH := s.componentHandler
		taskH := s.taskHandler
		gateH := s.gateHandler
		s.mu.Unlock()
		switch rel {
		case "/api/system/status":
			if sysH != nil && sysH(w, r) {
				return
			}
			writeJSONResponse(w, 200, map[string]any{"status": "UP", "version": "9.2.4"})
		case "/api/components/show":
			key := r.URL.Query().Get("component")
			if compH != nil && compH(w, r, key) {
				return
			}
			s.mu.Lock()
			ok := s.keys[key]
			s.mu.Unlock()
			if !ok {
				writeJSONResponse(w, 404, map[string]any{"errors": []any{map[string]any{"msg": "Component not found"}}})
				return
			}
			writeJSONResponse(w, 200, map[string]any{"component": map[string]any{"key": key, "name": "Project", "diagnostic": diag}})
		case "/api/ce/task":
			id := r.URL.Query().Get("id")
			s.mu.Lock()
			s.taskCalls[id]++
			call := s.taskCalls[id]
			spec := s.tasks[id]
			gate := s.gates[id]
			_ = gate
			s.mu.Unlock()
			if taskH != nil && taskH(w, r, id, call) {
				return
			}
			if spec == nil {
				writeJSONResponse(w, 404, map[string]any{"errors": []any{map[string]any{"msg": "Task not found"}}})
				return
			}
			cp := *spec
			status := "SUCCESS"
			if len(cp.Statuses) > 0 {
				idx := call - 1
				if idx >= len(cp.Statuses) {
					idx = len(cp.Statuses) - 1
				}
				status = cp.Statuses[idx]
			}
			outID := id
			if cp.OverrideID != "" {
				outID = cp.OverrideID
			}
			comp := cp.ComponentKey
			if comp == "" {
				s.mu.Lock()
				for k := range s.keys {
					comp = k
					break
				}
				s.mu.Unlock()
			}
			task := map[string]any{
				"id": outID, "type": "REPORT", "componentKey": comp,
				"componentName": "Project", "status": status, "diagnostic": diag,
			}
			if !cp.OmitSubmitter {
				task["submitterLogin"] = cp.SubmitLogin
			}
			if status == "SUCCESS" && !cp.OmitAnalysis {
				task["analysisId"] = cp.AnalysisID
			}
			writeJSONResponse(w, 200, map[string]any{"task": task})
		case "/api/qualitygates/project_status":
			aid := r.URL.Query().Get("analysisId")
			if gateH != nil && gateH(w, r, aid) {
				return
			}
			s.mu.Lock()
			status, ok := s.gates[aid]
			details := s.gateDetails[aid]
			s.mu.Unlock()
			if !ok {
				writeJSONResponse(w, 404, map[string]any{"errors": []any{map[string]any{"msg": "Analysis not found"}}})
				return
			}
			ps := map[string]any{"status": status, "diagnostic": diag}
			for k, v := range details {
				ps[k] = v
			}
			writeJSONResponse(w, 200, map[string]any{"projectStatus": ps})
		default:
			http.NotFound(w, r)
		}
	}
}

func assertReasonsContain(t *testing.T, reasons []string, want string) {
	t.Helper()
	for _, r := range reasons {
		if r == want {
			return
		}
	}
	t.Fatalf("reasons %v do not contain %q", reasons, want)
}

func assertOutputNoMarker(t *testing.T, out core.CheckOutput, marker string) {
	t.Helper()
	if marker == "" {
		return
	}
	if strings.Contains(fmt.Sprintf("%+v", out), marker) {
		t.Fatalf("diagnostic output leaked a synthetic marker")
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal output: %v", err)
	}
	if strings.Contains(string(b), marker) {
		t.Fatalf("JSON output leaked a synthetic marker")
	}
}

func assertFinishNoMarker(t *testing.T, marker string, values ...string) {
	t.Helper()
	for _, v := range values {
		if marker != "" && strings.Contains(v, marker) {
			t.Fatalf("value leaked a synthetic marker")
		}
	}
}

func TestRemoteScanSuccessFixedRouteAndOutOfOrder(t *testing.T) {
	f := newRemoteFixture(t)
	rootA := f.addProject("A", false)
	rootB := f.addProject("B", false)
	rootC := f.addProject("C", false)

	s1 := newMockReceiver(t, "/sonar")
	s2 := newMockReceiver(t, "/edge")
	st1 := newMockSonarState("/sonar")
	st2 := newMockSonarState("/edge")
	st1.diagnostic = "MARKER_A_DIAG_534"
	st2.diagnostic = "MARKER_B_DIAG_534"
	s1.setHandler(st1.handler(s1))
	s2.setHandler(st2.handler(s2))
	setRemoteTestRoots(t, s1, s2)

	f.trustService("s1", s1.srv.URL, "/sonar")
	f.trustService("s2", s2.srv.URL, "/edge")
	f.bind("A", "s1", "a")
	f.bind("B", "s2", "b")
	f.bind("C", "s2", "c")

	const (
		markerA   = "SYNTH_MARKER_A_534_9f3a"
		markerB   = "SYNTH_MARKER_B_534_1c7d"
		markerC   = "SYNTH_MARKER_C_534_6b2e"
		identityA = "scan-user-a"
		identityB = "scan-user-b"
		identityC = "scan-user-c"
	)
	f.writeCredential("A", "s1", "a", identityA, []string{"scan", "gate"}, markerA)
	f.writeCredential("B", "s2", "b", identityB, []string{"scan", "gate"}, markerB)
	f.writeCredential("C", "s2", "c", identityC, []string{"scan", "gate"}, markerC)

	st1.addKey("a")
	st1.addTask("taskA1", mockTaskSpec{ComponentKey: "a", SubmitLogin: identityA, AnalysisID: "analysisA1", Statuses: []string{"SUCCESS"}})
	st1.addTask("taskA2", mockTaskSpec{ComponentKey: "a", SubmitLogin: identityA, AnalysisID: "analysisA2", Statuses: []string{"PENDING", "SUCCESS"}})
	st1.addGate("analysisA1", "OK")
	st1.addGate("analysisA2", "OK")
	st2.addKey("b")
	st2.addKey("c")
	st2.addTask("taskB", mockTaskSpec{ComponentKey: "b", SubmitLogin: identityB, AnalysisID: "analysisB", Statuses: []string{"IN_PROGRESS", "SUCCESS"}})
	st2.addTask("taskC", mockTaskSpec{ComponentKey: "c", SubmitLogin: identityC, AnalysisID: "analysisC", Statuses: []string{"SUCCESS"}})
	st2.addGate("analysisB", "OK")
	st2.addGate("analysisC", "OK")

	// Workspace-level misleading configuration and stale report must never win.
	remoteWriteFile(t, filepath.Join(rootA, "sonar-project.properties"), "sonar.host.url=https://127.0.0.1:1/wrong\nsonar.projectKey=wrong\n", 0o644)
	remoteWriteFile(t, filepath.Join(rootA, ".scannerwork", "report-task.txt"), "projectKey=a\nserverUrl="+s1.srv.URL+"/sonar\nceTaskId=staleTask\n", 0o600)
	remoteWriteFile(t, filepath.Join(rootB, "sonar-project.properties"), "sonar.host.url=https://127.0.0.1:1/wrong\nsonar.projectKey=wrong\n", 0o644)

	startedFile := filepath.Join(f.base, "scanner-started-a1")
	releaseFile := filepath.Join(f.base, "scanner-release-a1")
	remoteWriteFile(t, filepath.Join(rootA, "src", "task-id.txt"), "taskA1\n", 0o644)
	f.setScannerConfig(remoteFixtureConfig{ScanStartedFile: startedFile, ScanWaitFile: releaseFile, ReportTaskID: "taskA1"})

	type result struct{ out core.CheckOutput }
	run1Ch := make(chan result, 1)
	go func() {
		run1Ch <- result{out: f.check("A", CheckRequest{RemoteScan: true})}
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(startedFile); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("run1 scanner did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Scope input stays unchanged; run2 reads its own task id from the
	// scanner fixture configuration while run1 keeps the already-loaded one.
	f.setScannerConfig(remoteFixtureConfig{ReportTaskID: "taskA2"})
	out2 := f.check("A", CheckRequest{RemoteScan: true})
	if out2.Exit != 0 || out2.Status != "pass" || out2.RemoteRun == nil || out2.RemoteRun.State != remoteKindOK || out2.RemoteRun.Gate == nil || *out2.RemoteRun.Gate != "OK" {
		t.Fatalf("run2 result wrong: %+v remoteRun=%+v", out2, out2.RemoteRun)
	}
	remoteWriteFile(t, releaseFile, "release\n", 0o600)
	out1 := (<-run1Ch).out
	if out1.Exit != 0 || out1.Status != "pass" || out1.RemoteRun == nil || out1.RemoteRun.State != remoteKindOK || out1.RemoteRun.Gate == nil || *out1.RemoteRun.Gate != "OK" {
		t.Fatalf("run1 result wrong: %+v remoteRun=%+v", out1, out1.RemoteRun)
	}
	f.resetScannerConfig()

	// B and C share service metadata but use independent credentials/keys.
	remoteWriteFile(t, filepath.Join(rootB, "src", "task-id.txt"), "taskB\n", 0o644)
	remoteWriteFile(t, filepath.Join(rootC, "src", "task-id.txt"), "taskC\n", 0o644)
	var wg sync.WaitGroup
	var outB, outC core.CheckOutput
	wg.Add(2)
	go func() { defer wg.Done(); outB = f.check("B", CheckRequest{RemoteScan: true}) }()
	go func() { defer wg.Done(); outC = f.check("C", CheckRequest{RemoteScan: true}) }()
	wg.Wait()
	for name, out := range map[string]core.CheckOutput{"B": outB, "C": outC} {
		if out.Exit != 0 || out.Status != "pass" || out.RemoteRun == nil || out.RemoteRun.State != remoteKindOK || out.RemoteRun.Gate == nil || *out.RemoteRun.Gate != "OK" {
			t.Fatalf("%s result wrong: %+v remoteRun=%+v", name, out, out.RemoteRun)
		}
	}

	// Assert fixed destinations, exact API parameters and marker isolation.
	reqs1 := s1.requests()
	reqs2 := s2.requests()
	seenTask := map[string]bool{}
	seenGate := map[string]bool{}
	seenGateAuth := map[string]bool{}
	for _, r := range reqs1 {
		if r.Path != "/sonar/api/system/status" && r.Path != "/sonar/api/components/show" && r.Path != "/sonar/api/ce/task" && r.Path != "/sonar/api/qualitygates/project_status" {
			t.Fatalf("s1 received unexpected path %q", r.Path)
		}
		if r.Auth != "" && r.Auth != "Bearer "+markerA {
			t.Fatalf("s1 received wrong credential marker")
		}
		if strings.Contains(r.RawQuery, markerA) || strings.Contains(r.RawQuery, markerB) || strings.Contains(r.RawQuery, markerC) {
			t.Fatalf("marker leaked into URL query")
		}
		if r.Path == "/sonar/api/system/status" && r.Auth != "" {
			t.Fatalf("unauthenticated status probe must not send credentials")
		}
		if r.Path == "/sonar/api/components/show" {
			if strings.Join(sortedQueryKeys(r.Query), ",") != "component" || r.Query.Get("component") != "a" {
				t.Fatalf("components/show query wrong: %v", r.Query)
			}
		}
		if r.Path == "/sonar/api/ce/task" {
			if strings.Join(sortedQueryKeys(r.Query), ",") != "id" {
				t.Fatalf("ce/task query must only contain id: %v", r.Query)
			}
			seenTask[r.Query.Get("id")] = true
		}
		if r.Path == "/sonar/api/qualitygates/project_status" {
			if strings.Join(sortedQueryKeys(r.Query), ",") != "analysisId" {
				t.Fatalf("gate query must only contain analysisId: %v", r.Query)
			}
			seenGate[r.Query.Get("analysisId")] = true
			seenGateAuth[r.Query.Get("analysisId")] = r.Auth == "Bearer "+markerA
		}
	}
	if !seenTask["taskA1"] || !seenTask["taskA2"] || len(seenTask) != 2 {
		t.Fatalf("s1 ce/task ids wrong: %v", seenTask)
	}
	if !seenGate["analysisA1"] || !seenGate["analysisA2"] || len(seenGate) != 2 {
		t.Fatalf("s1 gate analyses wrong: %v", seenGate)
	}
	for _, aid := range []string{"analysisA1", "analysisA2"} {
		if !seenGateAuth[aid] {
			t.Fatalf("s1 gate request for %s had wrong auth", aid)
		}
	}
	seenBKeys := map[string]bool{}
	seenCTask := map[string]bool{}
	seenBGate := map[string]bool{}
	seenCGate := map[string]bool{}
	for _, r := range reqs2 {
		switch r.Path {
		case "/edge/api/system/status":
			if r.Auth != "" {
				t.Fatalf("status probe must be unauthenticated")
			}
		case "/edge/api/components/show":
			key := r.Query.Get("component")
			if key != "b" && key != "c" {
				t.Fatalf("s2 components key unexpected: %q", key)
			}
			seenBKeys[key] = r.Auth == "Bearer "+map[string]string{"b": markerB, "c": markerC}[key]
			if !seenBKeys[key] {
				t.Fatalf("s2 components/show auth did not match key %s", key)
			}
		case "/edge/api/ce/task":
			id := r.Query.Get("id")
			if id == "taskB" {
				seenCTask[id] = r.Auth == "Bearer "+markerB
			} else if id == "taskC" {
				seenCTask[id] = r.Auth == "Bearer "+markerC
			} else {
				t.Fatalf("s2 unexpected task id %q", id)
			}
			if !seenCTask[id] {
				t.Fatalf("s2 task auth mismatch for %s", id)
			}
		case "/edge/api/qualitygates/project_status":
			aid := r.Query.Get("analysisId")
			switch aid {
			case "analysisB":
				seenBGate[aid] = r.Auth == "Bearer "+markerB
			case "analysisC":
				seenCGate[aid] = r.Auth == "Bearer "+markerC
			default:
				t.Fatalf("s2 unexpected analysisId %q", aid)
			}
		default:
			t.Fatalf("s2 unexpected path %q", r.Path)
		}
		if r.Auth != "" && r.Auth != "Bearer "+markerB && r.Auth != "Bearer "+markerC {
			t.Fatalf("s2 received marker from another project")
		}
		if strings.Contains(r.RawQuery, "projectKey") || strings.Contains(r.RawQuery, "latest") {
			t.Fatalf("fallback query parameter present: %s", r.RawQuery)
		}
	}
	if !seenBKeys["b"] || !seenBKeys["c"] || len(seenCTask) != 2 || len(seenBGate) != 1 || len(seenCGate) != 1 {
		t.Fatalf("s2 request coverage incomplete: keys=%v tasks=%v gatesB=%v gatesC=%v", seenBKeys, seenCTask, seenBGate, seenCGate)
	}
	for _, r := range reqs1 {
		if r.Auth != "" && strings.Contains(r.Auth, markerB) || strings.Contains(r.Auth, markerC) {
			t.Fatalf("s1 saw another project's marker")
		}
	}
	if s1.countPath("/api/ce/submit") != 0 || s2.countPath("/api/ce/submit") != 0 {
		t.Fatalf("scanner submit endpoint unexpectedly used")
	}

	// Scanner arguments/env and observed isolation.
	obs := f.scannerObservations()
	versionSeen := 0
	scanObs := 0
	baseDirs := map[string]bool{}
	workDirs := map[string]bool{}
	for _, doc := range obs {
		args := fmt.Sprint(doc["args"])
		if strings.Contains(args, "--version") {
			versionSeen++
			if observationHasValue(doc, markerA) || observationHasValue(doc, markerB) || observationHasValue(doc, markerC) {
				t.Fatalf("scanner version probe saw a credential marker")
			}
			continue
		}
		scanObs++
		env := observationEnv(doc)
		token := env["SONAR_TOKEN"]
		switch token {
		case markerA, markerB, markerC:
		default:
			t.Fatalf("scanner scan child had missing/wrong token marker")
		}
		if strings.Contains(args, markerA) || strings.Contains(args, markerB) || strings.Contains(args, markerC) {
			t.Fatalf("scanner argv leaked a marker")
		}
		if doc["sourceHasScannerwork"] != false {
			t.Fatalf("stale .scannerwork was not removed from isolated source copy")
		}
		if strings.Contains(args, "-Dsonar.projectKey=wrong") || strings.Contains(args, "127.0.0.1:1/wrong") {
			t.Fatalf("scanner used untrusted project config instead of fixed args: %s", args)
		}
		for _, a := range toStrSlice(doc["args"]) {
			if strings.HasPrefix(a, "-Dsonar.projectBaseDir=") {
				p := strings.TrimPrefix(a, "-Dsonar.projectBaseDir=")
				if strings.HasPrefix(p, rootA) || strings.HasPrefix(p, rootB) || strings.HasPrefix(p, rootC) || !strings.HasPrefix(p, f.base) {
					t.Fatalf("scanner projectBaseDir is not isolated under private cache: %s", p)
				}
				baseDirs[p] = true
			}
			if strings.HasPrefix(a, "-Dsonar.working.directory=") {
				p := strings.TrimPrefix(a, "-Dsonar.working.directory=")
				if !strings.HasPrefix(p, f.base) {
					t.Fatalf("scanner working directory not under private cache: %s", p)
				}
				workDirs[p] = true
			}
		}
		for k, v := range env {
			if strings.HasPrefix(k, "SONAR_") {
				continue
			}
			if strings.Contains(v, markerA) || strings.Contains(v, markerB) || strings.Contains(v, markerC) {
				t.Fatalf("scanner env var %s leaked credential marker", k)
			}
		}
	}
	if versionSeen != 4 || scanObs != 4 {
		t.Fatalf("scanner invocation/version checks wrong: version=%d scan=%d", versionSeen, scanObs)
	}
	if len(baseDirs) != 4 || len(workDirs) != 4 {
		t.Fatalf("per-run isolated directories were not distinct: base=%d work=%d", len(baseDirs), len(workDirs))
	}
	// Local check children never see any credential markers.
	for _, doc := range f.localObservations() {
		for _, m := range []string{markerA, markerB, markerC} {
			if observationHasValue(doc, m) {
				t.Fatalf("local check child saw a credential marker")
			}
		}
	}
	for name, out := range map[string]core.CheckOutput{"A1": out1, "A2": out2, "B": outB, "C": outC} {
		for _, m := range []string{markerA, markerB, markerC, "MARKER_A_DIAG_534", "MARKER_B_DIAG_534"} {
			assertOutputNoMarker(t, out, m)
			_ = name
		}
	}
	// No leftover scan directories containing markers in cache/state plans.
	if raw, err := filepath.Glob(filepath.Join(f.cache, "runs", "sonar-*")); err == nil && len(raw) != 0 {
		t.Fatalf("remote scan scratch directories were not cleaned: %v", raw)
	}
}

func sortedQueryKeys(q url.Values) []string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	// small deterministic sort without importing sort
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	return keys
}

func toStrSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func TestRemoteScanLocalUnboundAndCredentialFailures(t *testing.T) {
	f := newRemoteFixture(t)
	f.addProject("A", true)
	f.addProject("D", false)
	f.addProject("DReq", true)
	s1 := newMockReceiver(t, "/sonar")
	state := newMockSonarState("/sonar")
	s1.setHandler(state.handler(s1))
	setRemoteTestRoots(t, s1)
	f.trustService("s1", s1.srv.URL, "/sonar")
	f.bind("A", "s1", "a")
	state.addKey("a")

	const (
		markerA      = "SYNTH_MARKER_A_CRED_534_4e1a"
		markerNearby = "SYNTH_MARKER_NEARBY_CRED_534_7d9c"
	)
	f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, markerA)

	t.Run("default check never reads credentials or touches remote", func(t *testing.T) {
		// Break the credential record; an ordinary check must not resolve it.
		remoteWriteFile(t, filepath.Join(f.state, "sonar", "credentials", "A", "s1", "a.json"), `{"bad":true}`, 0o600)
		out := f.check("A", CheckRequest{})
		if out.Exit != 2 || out.Status != "incomplete" || out.RemoteRun != nil {
			t.Fatalf("ordinary bound the same as unbound semantics wrong: %+v", out)
		}
		assertReasonsContain(t, out.Reasons, "remote_required")
		if len(out.Items) != 1 || out.Items[0].State != "clean" || out.Items[0].Source != "executed" {
			t.Fatalf("local result missing: %+v", out.Items)
		}
		if len(s1.requests()) != 0 || len(f.scannerObservations()) != 0 {
			t.Fatalf("default check performed remote activity")
		}
		// Unbound D and DReq stay fully local.
		d := f.check("D", CheckRequest{})
		if d.Exit != 0 || d.Status != "pass" || d.RemoteRun != nil || d.Remote == nil || d.Remote.State != "unbound" {
			t.Fatalf("unbound D local result wrong: %+v", d)
		}
		dScan := f.check("D", CheckRequest{RemoteScan: true})
		if dScan.Exit != 0 || dScan.Status != "pass" || dScan.RemoteRun == nil || dScan.RemoteRun.State != remoteKindUnbound {
			t.Fatalf("unbound D with explicit scan should stay local: %+v", dScan)
		}
		dReq := f.check("DReq", CheckRequest{})
		if dReq.Exit != 2 || dReq.Status != "incomplete" || !containsStr(dReq.Reasons, "remote_required") || len(dReq.Items) != 1 || dReq.Items[0].State != "clean" {
			t.Fatalf("unbound remote-required local result wrong: %+v", dReq)
		}
		if len(s1.requests()) != 0 || len(f.scannerObservations()) != 0 {
			t.Fatalf("unbound checks performed remote activity")
		}
		assertOutputNoMarker(t, out, markerA)
		assertOutputNoMarker(t, d, markerA)
		assertOutputNoMarker(t, dReq, markerA)
	})

	t.Run("missing credential bounded failure", func(t *testing.T) {
		s1.clear()
		clearObservationDir(t, f.scanObserveDir)
		f.removeCredential("A", "s1", "a")
		out := f.check("A", CheckRequest{RemoteScan: true})
		if out.Exit != 2 || out.Status != "incomplete" || out.RemoteRun == nil || out.RemoteRun.State != remoteKindBlocked {
			t.Fatalf("missing credential result wrong: %+v remoteRun=%+v", out, out.RemoteRun)
		}
		assertReasonsContain(t, out.Reasons, "credential_missing")
		assertReasonsContain(t, out.Reasons, "remote_required")
		if len(out.Items) != 1 || out.Items[0].State != "clean" {
			t.Fatalf("local result not preserved: %+v", out.Items)
		}
		if out.RemoteRun.Next == "" || len(s1.requests()) != 0 || len(f.scannerObservations()) != 0 {
			t.Fatalf("missing credential should not use network or scanner: reqs=%d obs=%d", len(s1.requests()), len(f.scannerObservations()))
		}
	})

	t.Run("wrong project invalid record", func(t *testing.T) {
		s1.clear()
		clearObservationDir(t, f.scanObserveDir)
		remoteWriteFile(t, filepath.Join(f.state, "sonar", "credentials", "A", "s1", "a.json"),
			`{"schema":1,"project":"B","service":"s1","key":"a","identity":"user-a","scopes":["scan","gate"],"token":"`+markerA+`"}`, 0o600)
		out := f.check("A", CheckRequest{RemoteScan: true})
		if out.Exit != 2 || out.RemoteRun == nil || out.RemoteRun.State != remoteKindBlocked {
			t.Fatalf("wrong project credential result wrong: %+v", out)
		}
		assertReasonsContain(t, out.Reasons, "credential_invalid")
		if len(s1.requests()) != 0 || len(f.scannerObservations()) != 0 {
			t.Fatalf("wrong project credential performed remote activity")
		}
		assertOutputNoMarker(t, out, markerA)
	})

	t.Run("missing required scope", func(t *testing.T) {
		s1.clear()
		clearObservationDir(t, f.scanObserveDir)
		f.writeCredential("A", "s1", "a", "user-a", []string{"scan"}, markerA)
		out := f.check("A", CheckRequest{RemoteScan: true})
		if out.Exit != 2 || out.RemoteRun == nil || out.RemoteRun.State != remoteKindBlocked {
			t.Fatalf("missing scope result wrong: %+v", out)
		}
		assertReasonsContain(t, out.Reasons, "credential_forbidden")
		if len(s1.requests()) != 0 || len(f.scannerObservations()) != 0 {
			t.Fatalf("missing scope credential performed remote activity")
		}
		f.writeCredential("A", "s1", "a", "user-a", []string{"gate"}, markerA)
		out = f.check("A", CheckRequest{RemoteScan: true})
		assertReasonsContain(t, out.Reasons, "credential_forbidden")
		if len(s1.requests()) != 0 || len(f.scannerObservations()) != 0 {
			t.Fatalf("missing scan scope performed remote activity")
		}
	})

	t.Run("nearby identity not borrowed", func(t *testing.T) {
		s1.clear()
		clearObservationDir(t, f.scanObserveDir)
		clearObservationDir(t, f.localObserveDir)
		f.removeCredential("A", "s1", "a")
		f.writeCredential("A", "s1", "other", "user-other", []string{"scan", "gate"}, markerNearby)
		f.writeCredential("A", "s2", "a", "user-other", []string{"scan", "gate"}, markerNearby)
		t.Setenv("SONAR_TOKEN", markerNearby)
		out := f.check("A", CheckRequest{RemoteScan: true})
		if out.Exit != 2 || out.RemoteRun == nil || out.RemoteRun.State != remoteKindBlocked {
			t.Fatalf("nearby identity result wrong: %+v", out)
		}
		assertReasonsContain(t, out.Reasons, "credential_missing")
		if len(s1.requests()) != 0 || len(f.scannerObservations()) != 0 {
			t.Fatalf("nearby identity was used remotely")
		}
		assertOutputNoMarker(t, out, markerNearby)
		for _, doc := range f.localObservations() {
			if observationHasValue(doc, markerNearby) || observationHasValue(doc, markerA) {
				t.Fatalf("local child saw credential marker")
			}
		}
		// Restore valid A credential for later subtests.
		f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, markerA)
	})

	t.Run("offline failure facts block before credentials network scanner", func(t *testing.T) {
		s1.clear()
		clearObservationDir(t, f.scanObserveDir)
		f.writeFact("A", "cred", "s1", "a", "credential_invalid", "2026-12-29T07:59:00Z", "2026-12-29T08:02:00Z")
		out := f.check("A", CheckRequest{RemoteScan: true})
		if out.Exit != 2 || out.RemoteRun == nil || out.RemoteRun.State != remoteKindBlocked {
			t.Fatalf("offline credential fact result wrong: %+v", out)
		}
		if out.Remote == nil || out.Remote.State != "credential_invalid" {
			t.Fatalf("offline remote state wrong: %+v", out.Remote)
		}
		if len(s1.requests()) != 0 || len(f.scannerObservations()) != 0 || len(out.Items) != 1 || out.Items[0].State != "clean" {
			t.Fatalf("offline fact should block without remote activity and keep local result")
		}
		// Valid ops unavailable fact also blocks.
		os.RemoveAll(filepath.Join(f.state, "sonar", "facts"))
		f.writeFact("A", "ops", "s1", "a", "unavailable", "2026-12-29T08:00:00Z", "2026-12-29T08:05:00Z")
		out = f.check("A", CheckRequest{RemoteScan: true})
		if out.Exit != 2 || out.Remote == nil || out.Remote.State != "unavailable" || len(s1.requests()) != 0 || len(f.scannerObservations()) != 0 {
			t.Fatalf("offline ops fact did not block cleanly: %+v", out)
		}
		os.RemoveAll(filepath.Join(f.state, "sonar", "facts"))
	})

	t.Run("A fault while D local check proceeds", func(t *testing.T) {
		s1.clear()
		f.removeCredential("A", "s1", "a")
		clearObservationDir(t, f.scanObserveDir)
		var wg sync.WaitGroup
		var outA, outD core.CheckOutput
		wg.Add(2)
		go func() { defer wg.Done(); outA = f.check("A", CheckRequest{RemoteScan: true}) }()
		go func() { defer wg.Done(); outD = f.check("D", CheckRequest{}) }()
		wg.Wait()
		if outA.Exit != 2 || !containsStr(outA.Reasons, "credential_missing") {
			t.Fatalf("A fault result wrong: %+v", outA)
		}
		if outD.Exit != 0 || outD.Status != "pass" || outD.Remote == nil || outD.Remote.State != "unbound" {
			t.Fatalf("D local check did not proceed: %+v", outD)
		}
		if len(s1.requests()) != 0 || len(f.scannerObservations()) != 0 {
			t.Fatalf("A fault or D local check performed remote activity")
		}
		f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, markerA)
	})
}

func containsStr(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}

func TestRemoteScanAuthorityRejections(t *testing.T) {
	f := newRemoteFixture(t)
	rootA := f.addProject("A", true)
	f.addProject("B", false)
	f.addProject("C", false)
	s1 := newMockReceiver(t, "/sonar")
	s2 := newMockReceiver(t, "/edge")
	state1 := newMockSonarState("/sonar")
	s1.setHandler(state1.handler(s1))
	s2.setHandler(newMockSonarState("/edge").handler(s2))
	setRemoteTestRoots(t, s1, s2)
	const (
		markerA = "SYNTH_MARKER_A_AUTH_534_2d5f"
		markerB = "SYNTH_MARKER_B_AUTH_534_8c1e"
	)
	f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, markerA)
	f.writeCredential("A", "s2", "b", "user-b", []string{"scan", "gate"}, markerB)

	writeBinding := func(project, service, key string, rev int) {
		raw, _ := json.Marshal(map[string]any{"schema": 1, "project": project, "revision": rev, "service": service, "key": key})
		f.writeBindingRaw(project, string(raw))
	}
	restoreS1 := func() {
		f.writeServices(
			map[string]any{"id": "s1", "origin": s1.srv.URL, "path": "/sonar", "trusted": true, "revoked": false, "revision": 1},
			map[string]any{"id": "s2", "origin": s2.srv.URL, "path": "/edge", "trusted": true, "revoked": false, "revision": 1},
		)
		writeBinding("A", "s1", "a", 1)
	}
	restoreS1()
	clearAll := func() {
		s1.clear()
		s2.clear()
		clearObservationDir(t, f.scanObserveDir)
	}
	assertBlockedZero := func(name, wantReason string) {
		t.Helper()
		out := f.check("A", CheckRequest{RemoteScan: true})
		if out.Exit != 2 || out.Status != "incomplete" || out.RemoteRun == nil || out.RemoteRun.State != remoteKindBlocked {
			t.Fatalf("%s: result wrong: %+v remoteRun=%+v", name, out, out.RemoteRun)
		}
		assertReasonsContain(t, out.Reasons, wantReason)
		if len(out.Items) != 1 || out.Items[0].State != "clean" {
			t.Fatalf("%s: local result missing: %+v", name, out.Items)
		}
		if len(s1.requests()) != 0 || len(s2.requests()) != 0 || len(f.scannerObservations()) != 0 {
			t.Fatalf("%s: rejected route performed remote activity: s1=%d s2=%d scanner=%d", name, len(s1.requests()), len(s2.requests()), len(f.scannerObservations()))
		}
		assertOutputNoMarker(t, out, markerA)
		assertOutputNoMarker(t, out, markerB)
	}

	// Authoritative binding with two/extra targets or incomplete target is rejected.
	f.writeBindingRaw("A", `{"schema":1,"project":"A","revision":2,"service":"s1","service2":"s2","key":"a"}`)
	clearAll()
	assertBlockedZero("double target binding fixture", "binding_unverified")

	f.writeBindingRaw("A", `{"schema":1,"project":"A","revision":2,"service":"s1","key":null}`)
	clearAll()
	assertBlockedZero("ambiguous binding target", "ambiguous_target")

	writeBinding("A", "s9", "a", 3)
	clearAll()
	assertBlockedZero("unknown service trust missing", "trust_missing")

	f.writeBindingRaw("A", `not-json`)
	clearAll()
	assertBlockedZero("malformed binding unverified", "binding_unverified")

	// Untrusted service record.
	f.writeServices(
		map[string]any{"id": "s1", "origin": s1.srv.URL, "path": "/sonar", "trusted": false, "revoked": false, "revision": 1},
		map[string]any{"id": "s2", "origin": s2.srv.URL, "path": "/edge", "trusted": true, "revoked": false, "revision": 1},
	)
	writeBinding("A", "s1", "a", 4)
	clearAll()
	assertBlockedZero("untrusted service", "trust_missing")

	// Revoked trust with revision change.
	restoreS1()
	f.revokeService("s1")
	clearAll()
	assertBlockedZero("revoked trust", "trust_revoked")

	// Same-name address change is rejected by existing trust command and never retargets.
	restoreS1()
	s1.clear()
	s2.clear()
	envBase := f.envFor("A")
	outTrust := New(envBase).RunSonar("trust", []string{"s1", s2.srv.URL + "/edge"}, "rt-conflict")
	if outTrust["exit"] != 2 || !containsStr(outTrust["reasons"].([]string), "origin_conflict") {
		t.Fatalf("same-name origin change should be rejected: %+v", outTrust)
	}
	if len(s1.requests()) != 0 || len(s2.requests()) != 0 {
		t.Fatalf("origin conflict sent remote request")
	}
	reg, _, _, err := envBase.ReadServices()
	if err != nil || len(reg.Services) != 2 || reg.Services[0].Origin != s1.srv.URL || reg.Services[0].Path != "/sonar" {
		t.Fatalf("trusted origin changed unexpectedly: %+v err=%v", reg, err)
	}

	// Rebinding A to s2/x only resolves the new target; old credential is not reused.
	f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, markerA)
	writeBinding("A", "s2", "x", 5)
	clearAll()
	out := f.check("A", CheckRequest{RemoteScan: true})
	if out.Exit != 2 || out.RemoteRun == nil || out.RemoteRun.Reasons == nil {
		t.Fatalf("rebound target result wrong: %+v", out)
	}
	assertReasonsContain(t, out.Reasons, "credential_missing")
	if len(s1.requests()) != 0 || len(s2.requests()) != 0 || len(f.scannerObservations()) != 0 {
		t.Fatalf("rebound target fell back to old credential or remote action")
	}
	if out.Remote == nil || out.Remote.Service == nil || *out.Remote.Service != "s2" || out.Remote.Key == nil || *out.Remote.Key != "x" {
		t.Fatalf("final remote did not preserve authoritative new target: %+v", out.Remote)
	}

	// B/C cannot share the same service/key; conflict leaves C without a binding.
	f.writeServices(
		map[string]any{"id": "s1", "origin": s1.srv.URL, "path": "/sonar", "trusted": true, "revoked": false, "revision": 1},
		map[string]any{"id": "s2", "origin": s2.srv.URL, "path": "/edge", "trusted": true, "revoked": false, "revision": 1},
	)
	f.bind("B", "s2", "shared")
	outBindC := f.appFor("C").RunSonar("bind", []string{"s2", "shared"}, "rb-conflict")
	if outBindC["exit"] != 2 || !containsStr(outBindC["reasons"].([]string), "ambiguous_target") {
		t.Fatalf("duplicate target bind should fail: %+v", outBindC)
	}
	if _, err := os.Stat(filepath.Join(f.state, "sonar", "bindings", "C.json")); !os.IsNotExist(err) {
		t.Fatalf("conflicting C binding was written")
	}
	if len(s1.requests()) != 0 || len(s2.requests()) != 0 {
		t.Fatalf("binding conflict sent remote request")
	}

	// Branch/environment/project scanner config must not divert the authoritative target.
	restoreS1()
	state1.addKey("a")
	state1.addTask("envTask", mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", AnalysisID: "envAnalysis"})
	state1.addGate("envAnalysis", "OK")
	remoteWriteFile(t, filepath.Join(rootA, "src", "task-id.txt"), "envTask\n", 0o644)
	remoteWriteFile(t, filepath.Join(rootA, "sonar-project.properties"), "sonar.host.url="+s2.srv.URL+"/edge\nsonar.projectKey=b\n", 0o644)
	t.Setenv("SONAR_HOST_URL", s2.srv.URL+"/edge")
	t.Setenv("SONAR_TOKEN", markerB)
	clearAll()
	out = f.check("A", CheckRequest{RemoteScan: true})
	if out.Exit != 0 || out.Status != "pass" || out.RemoteRun == nil || out.RemoteRun.State != remoteKindOK {
		t.Fatalf("environment redirect must not affect fixed route: %+v", out)
	}
	if len(s2.requests()) != 0 {
		t.Fatalf("environment/project config diverted request to s2")
	}
	for _, doc := range f.scannerObservations() {
		if strings.Contains(fmt.Sprint(doc["args"]), s2.srv.URL) || strings.Contains(fmt.Sprint(doc["args"]), "-Dsonar.projectKey=b") {
			t.Fatalf("scanner config redirected args")
		}
		if observationHasValue(doc, markerB) {
			t.Fatalf("scanner child saw unrelated environment marker")
		}
	}
}

func TestRemoteScanScannerFailuresAndStaleReport(t *testing.T) {
	f := newRemoteFixture(t)
	rootA := f.addProject("A", true)
	s1 := newMockReceiver(t, "/sonar")
	s2 := newMockReceiver(t, "/edge")
	state := newMockSonarState("/sonar")
	s1.setHandler(state.handler(s1))
	s2.setHandler(newMockSonarState("/edge").handler(s2))
	setRemoteTestRoots(t, s1, s2)
	const markerA = "SYNTH_MARKER_A_SCANNER_534_5a7b"
	f.trustService("s1", s1.srv.URL, "/sonar")
	f.bind("A", "s1", "a")
	f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, markerA)
	state.addKey("a")

	countInvocations := func() (int, int) {
		v, s := 0, 0
		for _, doc := range f.scannerObservations() {
			if strings.Contains(fmt.Sprint(doc["args"]), "--version") {
				v++
			} else {
				s++
			}
		}
		return v, s
	}
	assertNoTaskGate := func(tt *testing.T, name string) {
		tt.Helper()
		if s1.countPath("/api/ce/task") != 0 || s1.countPath("/api/qualitygates/project_status") != 0 {
			tt.Fatalf("%s: task/gate must not be called after scanner failure", name)
		}
	}
	assertFailure := func(tt *testing.T, name string, out core.CheckOutput, want string) {
		tt.Helper()
		if out.Exit != 2 || out.Status != "incomplete" || out.RemoteRun == nil || out.RemoteRun.State == remoteKindOK || out.RemoteRun.State == remoteKindGateError {
			tt.Fatalf("%s: result wrong: %+v remoteRun=%+v", name, out, out.RemoteRun)
		}
		assertReasonsContain(tt, out.Reasons, want)
		if len(out.Items) != 1 || out.Items[0].State != "clean" {
			tt.Fatalf("%s: local result not preserved: %+v", name, out.Items)
		}
		if out.RemoteRun.Next == "" {
			tt.Fatalf("%s: missing actionable next", name)
		}
		assertOutputNoMarker(tt, out, markerA)
	}
	reset := func() {
		s1.clear()
		s2.clear()
		clearObservationDir(t, f.scanObserveDir)
		f.resetScannerConfig()
	}

	t.Run("scanner path missing relative directory", func(t *testing.T) {
		reset()
		out := f.check("A", CheckRequest{RemoteScan: true, Scanner: filepath.Join(f.base, "no-such-scanner")})
		assertFailure(t, "scanner missing", out, "scanner_missing")
		if len(s1.requests()) != 0 || len(s2.requests()) != 0 || len(f.scannerObservations()) != 0 {
			t.Fatalf("missing scanner path should fail before network/scanner")
		}
		out = f.check("A", CheckRequest{RemoteScan: true, Scanner: "sonar-scanner"})
		assertFailure(t, "scanner relative", out, "scanner_invalid")
		out = f.check("A", CheckRequest{RemoteScan: true, Scanner: f.base})
		assertFailure(t, "scanner directory", out, "scanner_invalid")
		if len(s1.requests()) != 0 || len(s2.requests()) != 0 || len(f.scannerObservations()) != 0 {
			t.Fatalf("invalid scanner path should fail before network/scanner")
		}
	})

	t.Run("version unverified and failed", func(t *testing.T) {
		reset()
		f.setScannerConfig(remoteFixtureConfig{VersionLine: "not an official scanner"})
		out := f.check("A", CheckRequest{RemoteScan: true})
		assertFailure(t, "version unverified", out, "scanner_version_unverified")
		v, s := countInvocations()
		if v != 1 || s != 0 || s1.countPath("/api/ce/task") != 0 || s1.countPath("/api/qualitygates/project_status") != 0 {
			t.Fatalf("version unverified should stop before scan/task/gate: v=%d s=%d", v, s)
		}
		for _, doc := range f.scannerObservations() {
			if observationHasValue(doc, markerA) {
				t.Fatalf("version probe saw credential marker")
			}
		}
		reset()
		f.setScannerConfig(remoteFixtureConfig{VersionExit: 2})
		out = f.check("A", CheckRequest{RemoteScan: true})
		assertFailure(t, "version exit nonzero", out, "scanner_version_failed")
		v, s = countInvocations()
		if v != 1 || s != 0 {
			t.Fatalf("version failure should not launch scan: v=%d s=%d", v, s)
		}
	})

	t.Run("scanner start failure", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("shell-script start failure fixture is Unix-only")
		}
		reset()
		bad := filepath.Join(f.base, "bad-scanner")
		remoteWriteFile(t, bad, "not-an-executable-format\n", 0o755)
		out := f.check("A", CheckRequest{RemoteScan: true, Scanner: bad})
		assertFailure(t, "scanner start failure", out, "scanner_start_failed")
		if s1.countPath("/api/ce/task") != 0 || s1.countPath("/api/qualitygates/project_status") != 0 {
			t.Fatalf("start failure must not poll or read gate")
		}
	})

	t.Run("scan nonzero exit no poll and noise not leaked", func(t *testing.T) {
		reset()
		f.setScannerConfig(remoteFixtureConfig{ScanExit: 3, NoiseMarker: markerA})
		out := f.check("A", CheckRequest{RemoteScan: true})
		assertFailure(t, "scanner nonzero", out, "scanner_failed")
		assertNoTaskGate(t, "scanner nonzero")
		v, s := countInvocations()
		if v != 1 || s != 1 {
			t.Fatalf("expected version+scan invocation: v=%d s=%d", v, s)
		}
		for _, doc := range f.scannerObservations() {
			if strings.Contains(fmt.Sprint(doc["args"]), "--version") {
				if observationHasValue(doc, markerA) {
					t.Fatalf("version probe saw marker")
				}
			} else {
				// The scanner child legitimately receives its own scoped token only.
				env := observationEnv(doc)
				if env["SONAR_TOKEN"] != markerA {
					t.Fatalf("scan child missing its own scoped token")
				}
				if strings.Contains(fmt.Sprint(doc["args"]), markerA) {
					t.Fatalf("scan argv leaked token")
				}
			}
		}
	})

	t.Run("exit zero without fresh report ignores stale file", func(t *testing.T) {
		reset()
		// Pre-existing stale report in the workspace must not be adopted.
		remoteWriteFile(t, filepath.Join(rootA, ".scannerwork", "report-task.txt"), "projectKey=a\nserverUrl="+s1.srv.URL+"/sonar\nceTaskId=staleTask\n", 0o600)
		f.setScannerConfig(remoteFixtureConfig{ReportMissing: true})
		out := f.check("A", CheckRequest{RemoteScan: true})
		assertFailure(t, "missing fresh report", out, "scanner_report_missing")
		assertNoTaskGate(t, "missing fresh report")
		_, s := countInvocations()
		if s != 1 {
			t.Fatalf("scan should run once: %d", s)
		}
		for _, doc := range f.scannerObservations() {
			if strings.Contains(fmt.Sprint(doc["args"]), "--version") {
				continue
			}
			if doc["sourceHasScannerwork"] != false {
				t.Fatalf("stale workspace .scannerwork was copied into scanner source")
			}
		}
		// Scanner writing only to the old default directory must not be read either.
		reset()
		f.setScannerConfig(remoteFixtureConfig{ReportOldOnly: true})
		out = f.check("A", CheckRequest{RemoteScan: true})
		assertFailure(t, "old directory report only", out, "scanner_report_missing")
		assertNoTaskGate(t, "old directory report only")
	})

	t.Run("report project and destination mismatch", func(t *testing.T) {
		reset()
		remoteWriteFile(t, filepath.Join(rootA, "src", "task-id.txt"), "scannerTask\n", 0o644)
		f.setScannerConfig(remoteFixtureConfig{ReportProjectKey: "wrong-key"})
		out := f.check("A", CheckRequest{RemoteScan: true})
		assertFailure(t, "report project mismatch", out, "scanner_report_mismatch")
		assertNoTaskGate(t, "report project mismatch")

		reset()
		f.setScannerConfig(remoteFixtureConfig{ReportServerURL: s2.srv.URL + "/edge"})
		out = f.check("A", CheckRequest{RemoteScan: true})
		assertFailure(t, "report server mismatch", out, "scanner_report_mismatch")
		assertNoTaskGate(t, "report server mismatch")
		if len(s2.requests()) != 0 {
			t.Fatalf("mismatched report server receiver was contacted")
		}

		reset()
		_ = os.Remove(filepath.Join(rootA, "src", "task-id.txt"))
		out = f.check("A", CheckRequest{RemoteScan: true})
		assertFailure(t, "report empty task id", out, "scanner_report_invalid")
		assertNoTaskGate(t, "report empty task id")
		remoteWriteFile(t, filepath.Join(rootA, "src", "task-id.txt"), "scannerTask\n", 0o644)
	})

	t.Run("scanner timeout bounded and cleanup", func(t *testing.T) {
		reset()
		startedFile := filepath.Join(f.base, "scanner-timeout-started")
		_ = os.Remove(startedFile)
		f.setScannerConfig(remoteFixtureConfig{ScanSleepMs: 10000, ScanStartedFile: startedFile, NoiseMarker: markerA})
		start := time.Now()
		// Leave enough budget for loopback preflight and the scanner version
		// probe so the deadline expires while the scan process is confirmed
		// running, not before launch.
		out := f.check("A", CheckRequest{RemoteScan: true, RemoteTimeout: 2 * time.Second})
		elapsed := time.Since(start)
		assertFailure(t, "scanner timeout", out, "scanner_timeout")
		if containsStr(out.Reasons, "remote_timeout") || containsStr(out.RemoteRun.Reasons, "remote_timeout") {
			t.Fatalf("scanner timeout collapsed into pre-launch remote_timeout: %+v", out)
		}
		assertNoTaskGate(t, "scanner timeout")
		if _, err := os.Stat(startedFile); err != nil {
			t.Fatalf("scanner did not enter scan before timeout: %v", err)
		}
		if v, s := countInvocations(); v != 1 || s != 1 {
			t.Fatalf("scanner timeout invocation counts wrong: version=%d scan=%d", v, s)
		}
		if elapsed > 4*time.Second {
			t.Fatalf("scanner timeout not bounded: %v", elapsed)
		}
		if matches, _ := filepath.Glob(filepath.Join(f.cache, "runs", "sonar-*")); len(matches) != 0 {
			t.Fatalf("scanner timeout left scratch directories: %v", matches)
		}
	})

	t.Run("remote timeout before scanner launch", func(t *testing.T) {
		reset()
		startedFile := filepath.Join(f.base, "scanner-pre-launch-timeout-started")
		_ = os.Remove(startedFile)
		f.setScannerConfig(remoteFixtureConfig{ScanSleepMs: 5000, ScanStartedFile: startedFile})
		start := time.Now()
		out := f.check("A", CheckRequest{RemoteScan: true, RemoteTimeout: time.Millisecond})
		elapsed := time.Since(start)
		assertFailure(t, "remote timeout before launch", out, "remote_timeout")
		if containsStr(out.Reasons, "scanner_timeout") || containsStr(out.RemoteRun.Reasons, "scanner_timeout") {
			t.Fatalf("pre-launch remote timeout must not masquerade as scanner_timeout: %+v", out)
		}
		assertNoTaskGate(t, "remote timeout before launch")
		if _, err := os.Stat(startedFile); !os.IsNotExist(err) {
			t.Fatalf("scanner started despite pre-launch remote timeout: %v", err)
		}
		if v, s := countInvocations(); v != 0 || s != 0 {
			t.Fatalf("scanner ran despite pre-launch remote timeout: version=%d scan=%d", v, s)
		}
		if elapsed > 3*time.Second {
			t.Fatalf("pre-launch remote timeout not bounded: %v", elapsed)
		}
	})
}

func TestRemoteScanTaskAndGateValidation(t *testing.T) {
	f := newRemoteFixture(t)
	rootA := f.addProject("A", true)
	s1 := newMockReceiver(t, "/sonar")
	state := newMockSonarState("/sonar")
	state.diagnostic = "MARKER_TASK_DIAG_534"
	s1.setHandler(state.handler(s1))
	setRemoteTestRoots(t, s1)
	const markerA = "SYNTH_MARKER_A_TASK_534_7b4c"
	f.trustService("s1", s1.srv.URL, "/sonar")
	f.bind("A", "s1", "a")
	f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, markerA)
	state.addKey("a")
	taskFile := filepath.Join(rootA, "src", "task-id.txt")
	setTaskID := func(id string) { remoteWriteFile(t, taskFile, id+"\n", 0o644) }
	reset := func() {
		s1.clear()
		clearObservationDir(t, f.scanObserveDir)
		f.resetScannerConfig()
		state.mu.Lock()
		state.taskHandler = nil
		state.gateHandler = nil
		state.mu.Unlock()
	}
	assertLocalClean := func(tt *testing.T, out core.CheckOutput) {
		tt.Helper()
		if len(out.Items) != 1 || out.Items[0].State != "clean" {
			tt.Fatalf("local result not preserved: %+v", out.Items)
		}
	}
	assertStrictQueries := func(tt *testing.T) {
		tt.Helper()
		for _, r := range s1.requests() {
			if strings.Contains(r.RawQuery, "projectKey") || strings.Contains(r.RawQuery, "latest") || strings.Contains(r.RawQuery, "branch") {
				tt.Fatalf("forbidden fallback query parameter in %s?%s", r.Path, r.RawQuery)
			}
			switch r.Path {
			case "/sonar/api/ce/task":
				if strings.Join(sortedQueryKeys(r.Query), ",") != "id" {
					tt.Fatalf("ce/task query not exact id: %v", r.Query)
				}
			case "/sonar/api/qualitygates/project_status":
				if strings.Join(sortedQueryKeys(r.Query), ",") != "analysisId" {
					tt.Fatalf("gate query not exact analysisId: %v", r.Query)
				}
			}
		}
	}
	markerTask := "task-534-ok"
	state.addTask(markerTask, mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", AnalysisID: "analysis-534-ok", Statuses: []string{"PENDING", "IN_PROGRESS", "SUCCESS"}})
	state.addGate("analysis-534-ok", "OK")

	t.Run("PENDING IN_PROGRESS SUCCESS then exact analysisId gate OK", func(t *testing.T) {
		reset()
		setTaskID(markerTask)
		out := f.check("A", CheckRequest{RemoteScan: true})
		if out.Exit != 0 || out.Status != "pass" || out.RemoteRun == nil || out.RemoteRun.State != remoteKindOK || out.RemoteRun.Gate == nil || *out.RemoteRun.Gate != "OK" {
			t.Fatalf("success result wrong: %+v remoteRun=%+v", out, out.RemoteRun)
		}
		assertLocalClean(t, out)
		if s1.countPath("/api/ce/task") < 3 || s1.countPath("/api/qualitygates/project_status") != 1 {
			t.Fatalf("poll/gate counts wrong: task=%d gate=%d", s1.countPath("/api/ce/task"), s1.countPath("/api/qualitygates/project_status"))
		}
		gateReq := false
		for _, r := range s1.requests() {
			if r.Path == "/sonar/api/qualitygates/project_status" {
				gateReq = r.Query.Get("analysisId") == "analysis-534-ok" && r.Auth == "Bearer "+markerA
			}
		}
		if !gateReq {
			t.Fatalf("gate request did not use same task analysisId")
		}
		assertStrictQueries(t)
		assertOutputNoMarker(t, out, markerA)
		assertOutputNoMarker(t, out, "MARKER_TASK_DIAG_534")
	})

	t.Run("FAILED and CANCELED stop before gate", func(t *testing.T) {
		for _, tc := range []struct{ id, status, want string }{
			{"task-534-fail", "FAILED", "task_failed"},
			{"task-534-cancel", "CANCELED", "task_canceled"},
		} {
			reset()
			task := tc.id
			state.addTask(task, mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", AnalysisID: "analysis-never", Statuses: []string{tc.status}})
			setTaskID(task)
			out := f.check("A", CheckRequest{RemoteScan: true})
			if out.Exit != 2 || out.Status != "incomplete" || out.RemoteRun == nil || out.RemoteRun.State != remoteKindIncomplete {
				t.Fatalf("%s result wrong: %+v", tc.status, out)
			}
			assertReasonsContain(t, out.Reasons, tc.want)
			if s1.countPath("/api/ce/task") != 1 || s1.countPath("/api/qualitygates/project_status") != 0 {
				t.Fatalf("%s should stop before gate", tc.status)
			}
			assertLocalClean(t, out)
			assertStrictQueries(t)
		}
	})

	t.Run("response id project submitter mismatch", func(t *testing.T) {
		cases := []struct {
			name string
			id   string
			spec mockTaskSpec
			want string
		}{
			{"task id mismatch", "task-wrong-id", mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", AnalysisID: "an1", Statuses: []string{"SUCCESS"}, OverrideID: "other-id"}, "submission_mismatch"},
			{"component key mismatch", "task-wrong-proj", mockTaskSpec{ComponentKey: "other", SubmitLogin: "user-a", AnalysisID: "an1", Statuses: []string{"SUCCESS"}}, "submission_mismatch"},
			{"submitter mismatch", "task-wrong-sub", mockTaskSpec{ComponentKey: "a", SubmitLogin: "other-user", AnalysisID: "an1", Statuses: []string{"SUCCESS"}}, "submission_mismatch"},
			{"submitter missing", "task-no-sub", mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", AnalysisID: "an1", Statuses: []string{"SUCCESS"}, OmitSubmitter: true}, "submission_unverified"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				reset()
				state.addTask(tc.id, tc.spec)
				setTaskID(tc.id)
				out := f.check("A", CheckRequest{RemoteScan: true})
				if out.Exit != 2 || out.RemoteRun == nil || out.RemoteRun.State == remoteKindOK {
					t.Fatalf("%s result wrong: %+v", tc.name, out)
				}
				assertReasonsContain(t, out.Reasons, tc.want)
				if s1.countPath("/api/ce/task") != 1 || s1.countPath("/api/qualitygates/project_status") != 0 {
					t.Fatalf("%s must stop immediately", tc.name)
				}
				assertLocalClean(t, out)
				assertStrictQueries(t)
			})
		}
	})

	t.Run("success without analysisId and unknown statuses", func(t *testing.T) {
		reset()
		state.addTask("task-no-analysis", mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", AnalysisID: "", Statuses: []string{"SUCCESS"}, OmitAnalysis: true})
		setTaskID("task-no-analysis")
		out := f.check("A", CheckRequest{RemoteScan: true})
		if out.Exit != 2 || out.RemoteRun == nil || out.RemoteRun.State != remoteKindIncomplete {
			t.Fatalf("missing analysisId result wrong: %+v", out)
		}
		assertReasonsContain(t, out.Reasons, "analysis_missing")
		if s1.countPath("/api/qualitygates/project_status") != 0 {
			t.Fatalf("missing analysisId must not query gate")
		}
		assertStrictQueries(t)

		reset()
		state.addTask("task-unknown-status", mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", AnalysisID: "an-x", Statuses: []string{"QUEUED"}})
		setTaskID("task-unknown-status")
		out = f.check("A", CheckRequest{RemoteScan: true})
		if out.Exit != 2 || out.RemoteRun == nil || out.RemoteRun.State != remoteKindIncomplete {
			t.Fatalf("unknown task status result wrong: %+v", out)
		}
		assertReasonsContain(t, out.Reasons, "task_unverified")
		if s1.countPath("/api/qualitygates/project_status") != 0 {
			t.Fatalf("unknown task status must not query gate")
		}
	})

	t.Run("gate unknown and current ERROR with old OK present", func(t *testing.T) {
		reset()
		state.addTask("task-unknown-gate", mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", AnalysisID: "analysis-weird", Statuses: []string{"SUCCESS"}})
		state.addGate("analysis-weird", "WEIRD")
		setTaskID("task-unknown-gate")
		out := f.check("A", CheckRequest{RemoteScan: true})
		if out.Exit != 2 || out.RemoteRun == nil || out.RemoteRun.State != remoteKindIncomplete || out.RemoteRun.Gate != nil {
			t.Fatalf("unknown gate should block without echoing status: %+v remoteRun=%+v", out, out.RemoteRun)
		}
		assertReasonsContain(t, out.Reasons, "gate_unknown")
		assertLocalClean(t, out)
		assertStrictQueries(t)

		reset()
		state.addTask("task-current-error", mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", AnalysisID: "analysis-current-error", Statuses: []string{"SUCCESS"}})
		state.addGate("analysis-old-ok", "OK")
		state.addGate("analysis-current-error", "ERROR")
		setTaskID("task-current-error")
		out = f.check("A", CheckRequest{RemoteScan: true})
		if out.Exit != 1 || out.Status != "violation" || out.RemoteRun == nil || out.RemoteRun.State != remoteKindGateError || out.RemoteRun.Gate == nil || *out.RemoteRun.Gate != "ERROR" {
			t.Fatalf("current ERROR must remain failure despite old OK: %+v remoteRun=%+v", out, out.RemoteRun)
		}
		assertReasonsContain(t, out.Reasons, "remote_gate_failed")
		assertLocalClean(t, out)
		for _, r := range s1.requests() {
			if r.Path == "/sonar/api/qualitygates/project_status" && r.Query.Get("analysisId") != "analysis-current-error" {
				t.Fatalf("gate queried wrong analysisId: %v", r.Query)
			}
		}
		assertStrictQueries(t)
		assertOutputNoMarker(t, out, markerA)
		assertOutputNoMarker(t, out, "MARKER_TASK_DIAG_534")
	})

	t.Run("task timeout bounded", func(t *testing.T) {
		reset()
		state.addTask("task-pending-forever", mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", AnalysisID: "an-never", Statuses: []string{"PENDING"}})
		setTaskID("task-pending-forever")
		startedFile := filepath.Join(f.base, "task-timeout-forever-started")
		_ = os.Remove(startedFile)
		f.setScannerConfig(remoteFixtureConfig{ScanStartedFile: startedFile})
		// Simulate a slower preflight response: the old 400ms shared budget
		// would expire here, while the bounded task poll must still be reached
		// and timeout only after the single scan and real PENDING CE request.
		var delayOnce sync.Once
		state.mu.Lock()
		state.systemHandler = func(w http.ResponseWriter, r *http.Request) bool {
			delayOnce.Do(func() { time.Sleep(500 * time.Millisecond) })
			return false
		}
		state.mu.Unlock()
		defer func() {
			state.mu.Lock()
			state.systemHandler = nil
			state.mu.Unlock()
		}()
		start := time.Now()
		out := f.check("A", CheckRequest{RemoteScan: true, RemoteTimeout: 2 * time.Second})
		elapsed := time.Since(start)
		if out.Exit != 2 || out.RemoteRun == nil || out.RemoteRun.State != remoteKindIncomplete {
			t.Fatalf("task timeout result wrong: %+v", out)
		}
		assertReasonsContain(t, out.Reasons, "task_timeout")
		if containsStr(out.Reasons, "remote_timeout") || containsStr(out.Reasons, "scanner_timeout") || containsStr(out.RemoteRun.Reasons, "remote_timeout") || containsStr(out.RemoteRun.Reasons, "scanner_timeout") {
			t.Fatalf("task timeout collapsed into another timeout phase: %+v remoteRun=%+v", out, out.RemoteRun)
		}
		if _, err := os.Stat(startedFile); err != nil {
			t.Fatalf("task timeout scanner did not enter scan: %v", err)
		}
		v, run := 0, 0
		for _, doc := range f.scannerObservations() {
			if strings.Contains(fmt.Sprint(doc["args"]), "--version") {
				v++
			} else {
				run++
			}
		}
		if v != 1 || run != 1 {
			t.Fatalf("task timeout scanner invocations wrong: version=%d scan=%d", v, run)
		}
		taskRequests := 0
		for _, r := range s1.requests() {
			if r.Path == "/sonar/api/ce/task" && r.Query.Get("id") == "task-pending-forever" {
				taskRequests++
			}
		}
		if taskRequests == 0 {
			t.Fatalf("task timeout never polled the real CE task")
		}
		if s1.countPath("/api/qualitygates/project_status") != 0 || elapsed > 3*time.Second {
			t.Fatalf("task timeout not bounded or queried gate: elapsed=%v gate=%d", elapsed, s1.countPath("/api/qualitygates/project_status"))
		}
		if matches, _ := filepath.Glob(filepath.Join(f.cache, "runs", "sonar-*")); len(matches) != 0 {
			t.Fatalf("task timeout left scratch directories: %v", matches)
		}
		assertLocalClean(t, out)
		assertStrictQueries(t)
	})

	t.Run("task invalid response and server error", func(t *testing.T) {
		reset()
		state.addTask("task-bad-json", mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", AnalysisID: "an", Statuses: []string{"SUCCESS"}})
		state.mu.Lock()
		state.taskHandler = func(w http.ResponseWriter, r *http.Request, id string, call int) bool {
			writeRawResponse(w, 200, "application/json", "{not-json")
			return true
		}
		state.mu.Unlock()
		setTaskID("task-bad-json")
		out := f.check("A", CheckRequest{RemoteScan: true})
		if out.Exit != 2 || out.RemoteRun == nil || out.RemoteRun.State != remoteKindIncomplete {
			t.Fatalf("invalid task JSON result wrong: %+v", out)
		}
		assertReasonsContain(t, out.Reasons, "invalid_response")
		if s1.countPath("/api/qualitygates/project_status") != 0 {
			t.Fatalf("invalid task JSON must not query gate")
		}

		reset()
		state.addTask("task-http-500", mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", AnalysisID: "an", Statuses: []string{"SUCCESS"}})
		state.mu.Lock()
		state.taskHandler = func(w http.ResponseWriter, r *http.Request, id string, call int) bool {
			writeRawResponse(w, 500, "application/json", `{"errors":[{"msg":"MARKER_TASK_DIAG_534"}]}`)
			return true
		}
		state.mu.Unlock()
		setTaskID("task-http-500")
		out = f.check("A", CheckRequest{RemoteScan: true})
		if out.Exit != 2 || out.RemoteRun == nil || out.RemoteRun.State != remoteKindIncomplete {
			t.Fatalf("task HTTP 500 result wrong: %+v", out)
		}
		assertReasonsContain(t, out.Reasons, "sonar_unavailable")
		assertOutputNoMarker(t, out, "MARKER_TASK_DIAG_534")
		if s1.countPath("/api/qualitygates/project_status") != 0 {
			t.Fatalf("task HTTP 500 must not query gate")
		}
	})
}

func TestRemoteScanInFlightRebindAndRevoke(t *testing.T) {
	f := newRemoteFixture(t)
	f.addProject("A", true)
	f.addProject("A2", true)
	s1 := newMockReceiver(t, "/sonar")
	s2 := newMockReceiver(t, "/edge")
	state1 := newMockSonarState("/sonar")
	s1.setHandler(state1.handler(s1))
	s2.setHandler(newMockSonarState("/edge").handler(s2))
	setRemoteTestRoots(t, s1, s2)
	const (
		markerA1   = "SYNTH_MARKER_A1_REBIND_534_1a2b"
		markerBait = "SYNTH_MARKER_BAIT_REBIND_534_9f8e"
		markerA2   = "SYNTH_MARKER_A2_REVOKE_534_3c4d"
	)
	f.trustService("s1", s1.srv.URL, "/sonar")
	f.trustService("s2", s2.srv.URL, "/edge")
	f.bind("A", "s1", "rebindKey")
	f.bind("A2", "s1", "revokeKey")
	f.writeCredential("A", "s1", "rebindKey", "user-a", []string{"scan", "gate"}, markerA1)
	f.writeCredential("A", "s2", "newKey", "user-bait", []string{"scan", "gate"}, markerBait)
	f.writeCredential("A2", "s1", "revokeKey", "user-a2", []string{"scan", "gate"}, markerA2)
	state1.addKey("rebindKey")
	state1.addKey("revokeKey")
	state1.addTask("rebindTask", mockTaskSpec{ComponentKey: "rebindKey", SubmitLogin: "user-a", AnalysisID: "analysisRebind"})
	state1.addGate("analysisRebind", "OK")
	state1.addTask("revokeTask", mockTaskSpec{ComponentKey: "revokeKey", SubmitLogin: "user-a2", AnalysisID: "analysisRevoke"})
	state1.addGate("analysisRevoke", "OK")

	t.Run("rebind cancels scanner and keeps original target", func(t *testing.T) {
		remoteWriteFile(t, filepath.Join(f.rootByProject["A"], "src", "task-id.txt"), "rebindTask\n", 0o644)
		started := filepath.Join(f.base, "rebind-started")
		wait := filepath.Join(f.base, "rebind-wait")
		f.setScannerConfig(remoteFixtureConfig{ScanStartedFile: started, ScanWaitFile: wait, NoiseMarker: markerA1})
		s1.clear()
		s2.clear()
		clearObservationDir(t, f.scanObserveDir)
		type res struct{ out core.CheckOutput }
		ch := make(chan res, 1)
		go func() { ch <- res{out: f.check("A", CheckRequest{RemoteScan: true, RemoteTimeout: 10 * time.Second})} }()
		deadline := time.Now().Add(5 * time.Second)
		for {
			if _, err := os.Stat(started); err == nil {
				break
			}
			if time.Now().After(deadline) {
				_ = os.WriteFile(wait, []byte("release\n"), 0o600)
				t.Fatal("scanner did not start for rebind scenario")
			}
			time.Sleep(15 * time.Millisecond)
		}
		start := time.Now()
		f.bind("A", "s2", "newKey")
		var out core.CheckOutput
		select {
		case r := <-ch:
			out = r.out
		case <-time.After(4 * time.Second):
			_ = os.WriteFile(wait, []byte("release\n"), 0o600)
			t.Fatal("in-flight rebind did not cancel scanner")
		}
		if time.Since(start) > 3*time.Second {
			t.Fatalf("cancellation was not prompt: %v", time.Since(start))
		}
		if out.Exit != 2 || out.Status != "incomplete" || out.RemoteRun == nil || out.RemoteRun.State != remoteKindBlocked {
			t.Fatalf("rebind result wrong: %+v remoteRun=%+v", out, out.RemoteRun)
		}
		assertReasonsContain(t, out.Reasons, "binding_changed")
		if len(out.Items) != 1 || out.Items[0].State != "clean" {
			t.Fatalf("local result not preserved: %+v", out.Items)
		}
		if out.Remote == nil || out.Remote.State != "changed" || out.Remote.Service == nil || *out.Remote.Service != "s1" ||
			out.Remote.Key == nil || *out.Remote.Key != "rebindKey" || out.Remote.BindingRevision == nil || *out.Remote.BindingRevision != 1 ||
			out.Remote.TrustRevision == nil || *out.Remote.TrustRevision != 1 {
			t.Fatalf("original target not preserved on rebind: %+v", out.Remote)
		}
		if s2.countPath("/api/system/status") != 0 || s2.countPath("/api/components/show") != 0 || s2.countPath("/api/ce/task") != 0 || len(s2.requests()) != 0 {
			t.Fatalf("rebind redirected in-flight activity to new target: %d requests", len(s2.requests()))
		}
		if s1.countPath("/api/ce/task") != 0 || s1.countPath("/api/qualitygates/project_status") != 0 {
			t.Fatalf("rebind continued polling old target after change")
		}
		// Scanner got only the old target and old project's credential.
		scanSeen := 0
		for _, doc := range f.scannerObservations() {
			if strings.Contains(fmt.Sprint(doc["args"]), "--version") {
				continue
			}
			scanSeen++
			env := observationEnv(doc)
			if env["SONAR_TOKEN"] != markerA1 || observationHasValue(doc, markerBait) {
				t.Fatalf("scanner env mixed project credentials")
			}
			if !strings.Contains(fmt.Sprint(doc["args"]), "-Dsonar.projectKey=rebindKey") || !strings.Contains(fmt.Sprint(doc["args"]), s1.srv.URL+"/sonar") {
				t.Fatalf("scanner args changed away from original target")
			}
		}
		if scanSeen != 1 {
			t.Fatalf("expected one scanner scan invocation, got %d", scanSeen)
		}
		for _, m := range []string{markerA1, markerBait, markerA2} {
			assertOutputNoMarker(t, out, m)
		}
		f.resetScannerConfig()
	})

	t.Run("revoke during task polling stops further sends and preserves baseline", func(t *testing.T) {
		remoteWriteFile(t, filepath.Join(f.rootByProject["A2"], "src", "task-id.txt"), "revokeTask\n", 0o644)
		baselinePath := filepath.Join(f.base, "baseline-A2.json")
		baselineBytes := []byte(`{"schema":1,"project":"A2","revision":7,"checks":[]}` + "\n")
		remoteWriteFile(t, baselinePath, string(baselineBytes), 0o600)
		// Attach read-only baseline to trust file for A2.
		trustPath := filepath.Join(f.state, "trust.json")
		traw, err := os.ReadFile(trustPath)
		if err != nil {
			t.Fatal(err)
		}
		var trustDoc map[string]any
		if err := json.Unmarshal(traw, &trustDoc); err != nil {
			t.Fatal(err)
		}
		proj := trustDoc["projects"].(map[string]any)["A2"].(map[string]any)
		proj["baselinePath"] = baselinePath
		tb, _ := json.MarshalIndent(trustDoc, "", "  ")
		remoteWriteFile(t, trustPath, string(tb)+"\n", 0o600)

		entered := make(chan struct{})
		var once sync.Once
		state1.mu.Lock()
		state1.taskHandler = func(w http.ResponseWriter, r *http.Request, id string, call int) bool {
			if id == "revokeTask" {
				once.Do(func() { close(entered) })
				<-r.Context().Done()
				return true
			}
			return false
		}
		state1.mu.Unlock()
		s1.clear()
		s2.clear()
		clearObservationDir(t, f.scanObserveDir)
		type res struct{ out core.CheckOutput }
		ch := make(chan res, 1)
		go func() { ch <- res{out: f.check("A2", CheckRequest{RemoteScan: true, RemoteTimeout: 10 * time.Second})} }()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("task polling did not start")
		}
		reqsBefore := len(s1.requests())
		f.revokeService("s1")
		var out core.CheckOutput
		select {
		case r := <-ch:
			out = r.out
		case <-time.After(4 * time.Second):
			t.Fatal("revocation during polling did not stop task")
		}
		state1.mu.Lock()
		state1.taskHandler = nil
		state1.mu.Unlock()
		if out.Exit != 2 || out.Status != "incomplete" || out.RemoteRun == nil || out.RemoteRun.State != remoteKindBlocked {
			t.Fatalf("revoke result wrong: %+v remoteRun=%+v", out, out.RemoteRun)
		}
		assertReasonsContain(t, out.Reasons, "trust_revoked")
		if len(out.Items) != 1 || out.Items[0].State != "clean" {
			t.Fatalf("local result not preserved: %+v", out.Items)
		}
		if out.Remote == nil || out.Remote.State != "untrusted" || out.Remote.Service == nil || *out.Remote.Service != "s1" ||
			out.Remote.Key == nil || *out.Remote.Key != "revokeKey" || out.Remote.BindingRevision == nil || *out.Remote.BindingRevision != 1 ||
			out.Remote.TrustRevision == nil || *out.Remote.TrustRevision != 1 {
			t.Fatalf("original target not preserved on revoke: %+v", out.Remote)
		}
		if s1.countPath("/api/qualitygates/project_status") != 0 {
			t.Fatalf("revoked task queried gate")
		}
		if got := len(s1.requests()); got != reqsBefore {
			t.Fatalf("revoked task sent further requests: before=%d after=%d", reqsBefore, got)
		}
		if len(s2.requests()) != 0 {
			t.Fatalf("revoked task redirected to another service")
		}
		after, err := os.ReadFile(baselinePath)
		if err != nil || string(after) != string(baselineBytes) {
			t.Fatalf("formal baseline was modified: err=%v", err)
		}
		assertOutputNoMarker(t, out, markerA2)
		for _, doc := range f.scannerObservations() {
			if strings.Contains(fmt.Sprint(doc["args"]), "--version") {
				continue
			}
			if observationEnv(doc)["SONAR_TOKEN"] != markerA2 || observationHasValue(doc, markerA1) {
				t.Fatalf("revoke scanner env mixed credentials")
			}
		}
	})
}

func TestRemoteScanPortalBlocksNoRedirectOrCredentialForward(t *testing.T) {
	f := newRemoteFixture(t)
	rootA := f.addProject("A", false)
	s1 := newMockReceiver(t, "/sonar")
	redirectRec := newMockReceiver(t, "")
	state := newMockSonarState("/sonar")
	s1.setHandler(state.handler(s1))
	redirectRec.setHandler(func(w http.ResponseWriter, r *http.Request) {
		writeJSONResponse(w, 200, map[string]any{"status": "UP"})
	})
	setRemoteTestRoots(t, s1, redirectRec)
	const markerA = "SYNTH_MARKER_A_PORTAL_534_8d2f"
	f.trustService("s1", s1.srv.URL, "/sonar")
	f.bind("A", "s1", "a")
	f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, markerA)
	state.addKey("a")
	state.addTask("portalTask", mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", AnalysisID: "portalAnalysis"})
	state.addGate("portalAnalysis", "OK")
	remoteWriteFile(t, filepath.Join(rootA, "src", "task-id.txt"), "portalTask\n", 0o644)

	reset := func() {
		s1.clear()
		redirectRec.clear()
		clearObservationDir(t, f.scanObserveDir)
		f.resetScannerConfig()
		state.mu.Lock()
		state.systemHandler = nil
		state.componentHandler = nil
		state.taskHandler = nil
		state.gateHandler = nil
		state.mu.Unlock()
	}
	checkBlocked := func(tt *testing.T, out core.CheckOutput, want string) {
		tt.Helper()
		if out.Exit != 2 || out.Status != "incomplete" || out.RemoteRun == nil || out.RemoteRun.State != remoteKindBlocked {
			tt.Fatalf("portal block result wrong: %+v remoteRun=%+v", out, out.RemoteRun)
		}
		assertReasonsContain(tt, out.Reasons, want)
		if len(out.Items) != 1 || out.Items[0].State != "clean" {
			tt.Fatalf("local result not preserved: %+v", out.Items)
		}
		if out.RemoteRun.Next == "" {
			tt.Fatalf("portal block missing actionable next")
		}
		assertOutputNoMarker(tt, out, markerA)
	}
	assertNoTokenSentAnywhere := func(tt *testing.T, allowTrustedOriginToken bool) {
		tt.Helper()
		if len(redirectRec.requests()) != 0 {
			tt.Fatalf("redirect/portal receiver was contacted")
		}
		if !allowTrustedOriginToken && markerSeenInRequests(s1.requests(), markerA) {
			tt.Fatalf("preflight portal block sent credential to trusted origin")
		}
		if s1.countPath("/api/ce/submit") != 0 || s1.countPath("/api/ce/task") != 0 || s1.countPath("/api/qualitygates/project_status") != 0 {
			tt.Fatalf("portal block continued to submit/task/gate")
		}
	}

	t.Run("302 and 308 and 401 Feishu and 200 HTML on unauthenticated preflight", func(t *testing.T) {
		cases := []struct {
			name string
			hook func(w http.ResponseWriter, r *http.Request) bool
			want string
		}{
			{"302", func(w http.ResponseWriter, r *http.Request) bool {
				w.Header().Set("Location", redirectRec.srv.URL+"/login")
				w.WriteHeader(302)
				return true
			}, "portal_redirect"},
			{"308", func(w http.ResponseWriter, r *http.Request) bool {
				w.Header().Set("Location", redirectRec.srv.URL+"/login")
				w.WriteHeader(308)
				return true
			}, "portal_redirect"},
			{"401 feishu", func(w http.ResponseWriter, r *http.Request) bool {
				writeRawResponse(w, 401, "application/json", `{"errors":[{"msg":"请使用飞书登录"}],"diagnostic":"`+markerA+`"}`)
				return true
			}, "portal_auth_required"},
			{"200 login html", func(w http.ResponseWriter, r *http.Request) bool {
				writeRawResponse(w, 200, "text/html; charset=utf-8", `<!doctype html><html><body>飞书登录 `+markerA+`<form></form></body></html>`)
				return true
			}, "portal_login_page"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				reset()
				state.mu.Lock()
				state.systemHandler = tc.hook
				state.mu.Unlock()
				out := f.check("A", CheckRequest{RemoteScan: true})
				checkBlocked(t, out, tc.want)
				assertNoTokenSentAnywhere(t, false)
				if len(f.scannerObservations()) != 0 {
					t.Fatalf("preflight portal block launched scanner")
				}
				if s1.countPath("/api/system/status") != 1 || s1.countPath("/api/components/show") != 0 {
					t.Fatalf("preflight block request sequence wrong")
				}
				// Same-origin path outside prefix Location must not be followed either.
			})
		}
	})

	t.Run("authenticated component portal blocks with no scanner launch", func(t *testing.T) {
		cases := []struct {
			name string
			hook func(w http.ResponseWriter, r *http.Request, key string) bool
			want string
		}{
			{"cross-origin 302", func(w http.ResponseWriter, r *http.Request, key string) bool {
				w.Header().Set("Location", redirectRec.srv.URL+"/login?marker="+markerA)
				w.WriteHeader(302)
				return true
			}, "portal_redirect"},
			{"same-origin outside path 308", func(w http.ResponseWriter, r *http.Request, key string) bool {
				w.Header().Set("Location", "/outside/portal")
				w.WriteHeader(308)
				return true
			}, "portal_redirect"},
			{"401 normal unauthorized", func(w http.ResponseWriter, r *http.Request, key string) bool {
				writeRawResponse(w, 401, "application/json", `{"errors":[{"msg":"Unauthorized"}],"diagnostic":"`+markerA+`"}`)
				return true
			}, "credential_invalid"},
			{"403 forbidden", func(w http.ResponseWriter, r *http.Request, key string) bool {
				writeRawResponse(w, 403, "application/json", `{"errors":[{"msg":"Insufficient privileges"}],"diagnostic":"`+markerA+`"}`)
				return true
			}, "credential_forbidden"},
			{"200 login html", func(w http.ResponseWriter, r *http.Request, key string) bool {
				writeRawResponse(w, 200, "text/html", `<html><body>飞书登录 `+markerA+`</body></html>`)
				return true
			}, "portal_login_page"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				reset()
				state.mu.Lock()
				state.componentHandler = tc.hook
				state.mu.Unlock()
				out := f.check("A", CheckRequest{RemoteScan: true})
				checkBlocked(t, out, tc.want)
				// Token went only to the trusted Sonar origin's own API; never to redirect receiver or outside path.
				assertNoTokenSentAnywhere(t, true)
				if len(redirectRec.requests()) != 0 || s1.countExactPath("/outside/portal") != 0 {
					t.Fatalf("redirect target was contacted")
				}
				if len(f.scannerObservations()) != 0 {
					t.Fatalf("authenticated portal block launched scanner")
				}
				if s1.countPath("/api/system/status") != 1 || s1.countPath("/api/components/show") != 1 {
					t.Fatalf("component block request sequence wrong")
				}
			})
		}
	})

	t.Run("redirect during task polling and gate readback", func(t *testing.T) {
		reset()
		state.mu.Lock()
		state.taskHandler = func(w http.ResponseWriter, r *http.Request, id string, call int) bool {
			if id == "portalTask" {
				w.Header().Set("Location", redirectRec.srv.URL+"/steal")
				w.WriteHeader(302)
				return true
			}
			return false
		}
		state.mu.Unlock()
		out := f.check("A", CheckRequest{RemoteScan: true})
		checkBlocked(t, out, "portal_redirect")
		if len(redirectRec.requests()) != 0 || s1.countPath("/api/qualitygates/project_status") != 0 {
			t.Fatalf("task redirect was followed or gate queried")
		}
		if s1.countPath("/api/ce/task") != 1 || len(f.scannerObservations()) != 2 {
			t.Fatalf("task redirect path did not run scanner once then stop: task=%d obs=%d", s1.countPath("/api/ce/task"), len(f.scannerObservations()))
		}

		reset()
		state.mu.Lock()
		state.gateHandler = func(w http.ResponseWriter, r *http.Request, analysisID string) bool {
			w.Header().Set("Location", "/outside/gate")
			w.WriteHeader(308)
			return true
		}
		state.mu.Unlock()
		out = f.check("A", CheckRequest{RemoteScan: true})
		checkBlocked(t, out, "portal_redirect")
		if s1.countPath("/outside/gate") != 0 || len(redirectRec.requests()) != 0 {
			t.Fatalf("gate redirect target was contacted")
		}
		if s1.countPath("/api/qualitygates/project_status") != 1 {
			t.Fatalf("gate should be requested once then stop")
		}
	})

	t.Run("cross-origin portal 401 on task does not reach redirect receiver", func(t *testing.T) {
		reset()
		state.mu.Lock()
		state.taskHandler = func(w http.ResponseWriter, r *http.Request, id string, call int) bool {
			if id == "portalTask" {
				writeRawResponse(w, 401, "application/json", `{"errors":[{"msg":"请使用飞书登录"}]}`)
				return true
			}
			return false
		}
		state.mu.Unlock()
		out := f.check("A", CheckRequest{RemoteScan: true})
		checkBlocked(t, out, "portal_auth_required")
		if len(redirectRec.requests()) != 0 || s1.countPath("/api/qualitygates/project_status") != 0 {
			t.Fatalf("task 401 continued to gate or receiver")
		}
	})
}

func markerSeenInRequests(reqs []mockRequest, marker string) bool {
	for _, r := range reqs {
		if r.Auth == "Bearer "+marker || strings.Contains(r.RawQuery, marker) || strings.Contains(r.Path, marker) || strings.Contains(r.Location, marker) {
			return true
		}
	}
	return false
}

func (m *mockReceiver) countExactPath(path string) int {
	n := 0
	for _, r := range m.requests() {
		if r.Path == path {
			n++
		}
	}
	return n
}

func TestRemoteScanMarkerIsolationSuccessFailureTimeout(t *testing.T) {
	f := newRemoteFixture(t)
	f.addProject("A", false)
	f.addProject("B", false)
	s1 := newMockReceiver(t, "/sonar")
	s2 := newMockReceiver(t, "/edge")
	state1 := newMockSonarState("/sonar")
	state2 := newMockSonarState("/edge")
	const (
		markerA   = "SYNTH_MARKER_A_ISO_534_6f0c1d"
		markerB   = "SYNTH_MARKER_B_ISO_534_2e9a7b"
		markerC   = "SYNTH_MARKER_C_ISO_534_4d8f3e"
		identityA = "iso-user-a"
		identityB = "iso-user-b"
	)
	state1.diagnostic = markerA
	state2.diagnostic = markerB
	s1.setHandler(state1.handler(s1))
	s2.setHandler(state2.handler(s2))
	setRemoteTestRoots(t, s1, s2)
	f.trustService("s1", s1.srv.URL, "/sonar")
	f.trustService("s2", s2.srv.URL, "/edge")
	f.bind("A", "s1", "a")
	f.bind("B", "s2", "b")
	f.writeCredential("A", "s1", "a", identityA, []string{"scan", "gate"}, markerA)
	f.writeCredential("B", "s2", "b", identityB, []string{"scan", "gate"}, markerB)
	f.writeCredential("A", "s2", "unused", "unused", []string{"scan", "gate"}, markerC)
	state1.addKey("a")
	state2.addKey("b")
	state1.addTask("isoTaskA", mockTaskSpec{ComponentKey: "a", SubmitLogin: identityA, AnalysisID: "isoAnalysisA"})
	state1.addGate("isoAnalysisA", "OK")
	state2.addTask("isoTaskB", mockTaskSpec{ComponentKey: "b", SubmitLogin: identityB, AnalysisID: "isoAnalysisB"})
	state2.addGate("isoAnalysisB", "OK")
	remoteWriteFile(t, filepath.Join(f.rootByProject["A"], "src", "task-id.txt"), "isoTaskA\n", 0o644)
	remoteWriteFile(t, filepath.Join(f.rootByProject["B"], "src", "task-id.txt"), "isoTaskB\n", 0o644)
	t.Setenv("SONAR_TOKEN", markerB)

	assertTreesNoMarker := func(tt *testing.T, leaf string) {
		tt.Helper()
		allowed := filepath.Join(f.state, "sonar", "credentials")
		for _, root := range []string{f.state, f.cache, f.rootByProject["A"], f.rootByProject["B"]} {
			err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
				if err != nil {
					return nil
				}
				if p == allowed || strings.HasPrefix(p, allowed+string(filepath.Separator)) {
					return nil
				}
				if info.IsDir() || !info.Mode().IsRegular() || info.Size() > 2<<20 {
					return nil
				}
				raw, rerr := os.ReadFile(p)
				if rerr != nil {
					return nil
				}
				for _, m := range []string{markerA, markerB, markerC} {
					if strings.Contains(string(raw), m) {
						return fmt.Errorf("marker leaked into persisted file %s while checking %s", p, leaf)
					}
				}
				return nil
			})
			if err != nil {
				tt.Fatalf("%v", err)
			}
		}
	}
	assertServerNoCrossMarkers := func(tt *testing.T) {
		tt.Helper()
		for _, r := range s1.requests() {
			if markerSeenInRequests([]mockRequest{r}, markerB) || markerSeenInRequests([]mockRequest{r}, markerC) {
				tt.Fatalf("s1 saw another project's marker")
			}
			if strings.Contains(r.RawQuery, markerA) || strings.Contains(r.Path, markerA) {
				tt.Fatalf("marker A appeared in URL/path")
			}
		}
		for _, r := range s2.requests() {
			if markerSeenInRequests([]mockRequest{r}, markerA) || markerSeenInRequests([]mockRequest{r}, markerC) {
				tt.Fatalf("s2 saw another project's marker")
			}
			if strings.Contains(r.RawQuery, markerB) || strings.Contains(r.Path, markerB) {
				tt.Fatalf("marker B appeared in URL/path")
			}
		}
	}

	// Success path: A and B concurrently, scanner posts marker to its own destination.
	f.setScannerConfig(remoteFixtureConfig{PostSubmit: true})
	clearObservationDir(t, f.scanObserveDir)
	clearObservationDir(t, f.localObserveDir)
	var wg sync.WaitGroup
	var outA, outB core.CheckOutput
	wg.Add(2)
	go func() { defer wg.Done(); outA = f.check("A", CheckRequest{RemoteScan: true}) }()
	go func() { defer wg.Done(); outB = f.check("B", CheckRequest{RemoteScan: true}) }()
	wg.Wait()
	for name, out := range map[string]core.CheckOutput{"A": outA, "B": outB} {
		if out.Exit != 0 || out.Status != "pass" || out.RemoteRun == nil || out.RemoteRun.State != remoteKindOK {
			t.Fatalf("%s success wrong: %+v", name, out)
		}
	}
	s1AuthSubmit := false
	for _, r := range s1.requests() {
		if r.Path == "/sonar/api/ce/submit" && r.Auth == "Bearer "+markerA {
			s1AuthSubmit = true
		}
		if r.Auth != "" && r.Auth != "Bearer "+markerA {
			t.Fatalf("s1 auth mismatch")
		}
	}
	s2AuthSubmit := false
	for _, r := range s2.requests() {
		if r.Path == "/edge/api/ce/submit" && r.Auth == "Bearer "+markerB {
			s2AuthSubmit = true
		}
		if r.Auth != "" && r.Auth != "Bearer "+markerB {
			t.Fatalf("s2 auth mismatch")
		}
	}
	if !s1AuthSubmit || !s2AuthSubmit {
		t.Fatalf("scanner submission marker did not reach only its own destination")
	}
	assertServerNoCrossMarkers(t)
	for _, m := range []string{markerA, markerB, markerC} {
		assertOutputNoMarker(t, outA, m)
		assertOutputNoMarker(t, outB, m)
	}
	// Child environments: scanner only its own token; local child none.
	for _, doc := range f.scannerObservations() {
		args := fmt.Sprint(doc["args"])
		if strings.Contains(args, "--version") {
			if observationHasValue(doc, markerA) || observationHasValue(doc, markerB) || observationHasValue(doc, markerC) {
				t.Fatalf("version probe saw credential marker")
			}
			continue
		}
		env := observationEnv(doc)
		tok := env["SONAR_TOKEN"]
		switch tok {
		case markerA:
			if observationHasValue(doc, markerB) || observationHasValue(doc, markerC) {
				t.Fatalf("scanner A env saw other markers")
			}
		case markerB:
			if observationHasValue(doc, markerA) || observationHasValue(doc, markerC) {
				t.Fatalf("scanner B env saw other markers")
			}
		default:
			t.Fatalf("scanner child token marker missing")
		}
		if strings.Contains(args, markerA) || strings.Contains(args, markerB) || strings.Contains(args, markerC) {
			t.Fatalf("scanner argv leaked marker")
		}
	}
	for _, doc := range f.localObservations() {
		for _, m := range []string{markerA, markerB, markerC} {
			if observationHasValue(doc, m) {
				t.Fatalf("local child env saw credential marker")
			}
		}
	}
	assertTreesNoMarker(t, "success")
	// Cache scratch for completed runs must be absent.
	if matches, _ := filepath.Glob(filepath.Join(f.cache, "runs", "sonar-*")); len(matches) != 0 {
		t.Fatalf("success left scanner scratch directories")
	}

	// Failure path: scanner exits nonzero while emitting marker noise.
	s1.clear()
	s2.clear()
	clearObservationDir(t, f.scanObserveDir)
	f.setScannerConfig(remoteFixtureConfig{ScanExit: 4, NoiseMarker: markerA})
	out := f.check("A", CheckRequest{RemoteScan: true})
	if out.Exit != 2 || out.RemoteRun == nil || out.RemoteRun.State != remoteKindIncomplete {
		t.Fatalf("failure path result wrong: %+v", out)
	}
	assertReasonsContain(t, out.Reasons, "scanner_failed")
	assertOutputNoMarker(t, out, markerA)
	assertOutputNoMarker(t, out, markerB)
	if s1.countPath("/api/ce/task") != 0 || s1.countPath("/api/qualitygates/project_status") != 0 || len(s2.requests()) != 0 {
		t.Fatalf("failure path continued remotely or leaked to s2")
	}
	assertServerNoCrossMarkers(t)
	assertTreesNoMarker(t, "failure")

	// Timeout path: scanner runs until bounded timeout and its stderr noise is discarded.
	s1.clear()
	s2.clear()
	clearObservationDir(t, f.scanObserveDir)
	startedTimeoutFile := filepath.Join(f.base, "scanner-iso-timeout-started")
	_ = os.Remove(startedTimeoutFile)
	f.setScannerConfig(remoteFixtureConfig{ScanSleepMs: 10000, ScanStartedFile: startedTimeoutFile, NoiseMarker: markerA})
	start := time.Now()
	out = f.check("A", CheckRequest{RemoteScan: true, RemoteTimeout: 2 * time.Second})
	if out.Exit != 2 || out.RemoteRun == nil || out.RemoteRun.State != remoteKindIncomplete {
		t.Fatalf("timeout path result wrong: %+v", out)
	}
	assertReasonsContain(t, out.Reasons, "scanner_timeout")
	if containsStr(out.Reasons, "remote_timeout") || containsStr(out.RemoteRun.Reasons, "remote_timeout") {
		t.Fatalf("timeout path collapsed into pre-launch remote_timeout: %+v", out)
	}
	if _, err := os.Stat(startedTimeoutFile); err != nil {
		t.Fatalf("timeout path scanner did not enter scan: %v", err)
	}
	if time.Since(start) > 4*time.Second {
		t.Fatalf("timeout path not bounded")
	}
	assertOutputNoMarker(t, out, markerA)
	if s1.countPath("/api/ce/task") != 0 || s1.countPath("/api/qualitygates/project_status") != 0 || len(s2.requests()) != 0 {
		t.Fatalf("timeout path continued remotely or leaked to s2")
	}
	assertTreesNoMarker(t, "timeout")

	// Task-wait timeout path with marker-bearing diagnostic in task responses.
	s1.clear()
	s2.clear()
	clearObservationDir(t, f.scanObserveDir)
	state1.addTask("isoTaskPending", mockTaskSpec{ComponentKey: "a", SubmitLogin: identityA, AnalysisID: "never", Statuses: []string{"PENDING"}})
	remoteWriteFile(t, filepath.Join(f.rootByProject["A"], "src", "task-id.txt"), "isoTaskPending\n", 0o644)
	startedTaskFile := filepath.Join(f.base, "task-timeout-iso-started")
	_ = os.Remove(startedTaskFile)
	f.setScannerConfig(remoteFixtureConfig{ScanStartedFile: startedTaskFile})
	// A slow preflight response must not consume the shared budget before the
	// real single scan and PENDING CE poll are reached.
	state1.mu.Lock()
	state1.systemHandler = func(w http.ResponseWriter, r *http.Request) bool {
		time.Sleep(500 * time.Millisecond)
		return false
	}
	state1.mu.Unlock()
	taskStart := time.Now()
	out = f.check("A", CheckRequest{RemoteScan: true, RemoteTimeout: 2 * time.Second})
	taskElapsed := time.Since(taskStart)
	state1.mu.Lock()
	state1.systemHandler = nil
	state1.mu.Unlock()
	if out.Exit != 2 || out.RemoteRun == nil || out.RemoteRun.State != remoteKindIncomplete {
		t.Fatalf("task timeout path result wrong: %+v", out)
	}
	assertReasonsContain(t, out.Reasons, "task_timeout")
	if containsStr(out.Reasons, "remote_timeout") || containsStr(out.Reasons, "scanner_timeout") || containsStr(out.RemoteRun.Reasons, "remote_timeout") || containsStr(out.RemoteRun.Reasons, "scanner_timeout") {
		t.Fatalf("task timeout path collapsed into another timeout phase: %+v remoteRun=%+v", out, out.RemoteRun)
	}
	if _, err := os.Stat(startedTaskFile); err != nil {
		t.Fatalf("task timeout path scanner did not enter scan: %v", err)
	}
	v, run := 0, 0
	for _, doc := range f.scannerObservations() {
		if strings.Contains(fmt.Sprint(doc["args"]), "--version") {
			v++
		} else {
			run++
		}
	}
	if v != 1 || run != 1 {
		t.Fatalf("task timeout path scanner invocations wrong: version=%d scan=%d", v, run)
	}
	taskRequests := 0
	for _, r := range s1.requests() {
		if r.Path == "/sonar/api/ce/task" && r.Query.Get("id") == "isoTaskPending" {
			taskRequests++
		}
	}
	if taskRequests == 0 {
		t.Fatalf("task timeout path never polled the real CE task")
	}
	if s1.countPath("/api/qualitygates/project_status") != 0 || len(s2.requests()) != 0 || taskElapsed > 4*time.Second {
		t.Fatalf("task timeout path not bounded, queried gate, or leaked to s2: elapsed=%v gate=%d s2=%d", taskElapsed, s1.countPath("/api/qualitygates/project_status"), len(s2.requests()))
	}
	if matches, _ := filepath.Glob(filepath.Join(f.cache, "runs", "sonar-*")); len(matches) != 0 {
		t.Fatalf("task timeout path left scratch directories: %v", matches)
	}
	if len(out.Items) != 1 || out.Items[0].State != "clean" {
		t.Fatalf("task timeout path local result not preserved: %+v", out.Items)
	}
	assertOutputNoMarker(t, out, markerA)
	assertOutputNoMarker(t, out, markerB)
	assertOutputNoMarker(t, out, markerC)
	assertTreesNoMarker(t, "task-timeout")
}

func TestRemoteScanCanceledBeforeStartDoesNotTouchRemote(t *testing.T) {
	f := newRemoteFixture(t)
	f.addProject("A", false)
	s1 := newMockReceiver(t, "/sonar")
	s1.setHandler(newMockSonarState("/sonar").handler(s1))
	setRemoteTestRoots(t, s1)
	const markerA = "SYNTH_MARKER_CANCEL_534_5e6f"
	f.trustService("s1", s1.srv.URL, "/sonar")
	f.bind("A", "s1", "a")
	f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, markerA)
	cancel := make(chan struct{})
	close(cancel)
	out := f.check("A", CheckRequest{RemoteScan: true, Cancel: cancel})
	if out.Exit != 2 || out.Status != "incomplete" || out.RemoteRun == nil || out.RemoteRun.State != remoteKindCanceled {
		t.Fatalf("pre-canceled remote result wrong: %+v remoteRun=%+v", out, out.RemoteRun)
	}
	assertReasonsContain(t, out.Reasons, "canceled")
	if len(s1.requests()) != 0 || len(f.scannerObservations()) != 0 {
		t.Fatalf("pre-canceled check performed remote activity")
	}
	assertOutputNoMarker(t, out, markerA)
}

func rewriteRemoteTrust(t *testing.T, f *remoteFixture, mutate func(map[string]any)) {
	t.Helper()
	p := filepath.Join(f.state, "trust.json")
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	mutate(doc)
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	remoteWriteFile(t, p, string(b)+"\n", 0o600)
}

func remoteScannerScanCount(f *remoteFixture) int {
	n := 0
	for _, doc := range f.scannerObservations() {
		if !strings.Contains(fmt.Sprint(doc["args"]), "--version") {
			n++
		}
	}
	return n
}

func TestRemoteScanUnauthorizedWorkspaceNoCredentialOrNetwork(t *testing.T) {
	f := newRemoteFixture(t)
	f.addProject("A", true)
	s1 := newMockReceiver(t, "/sonar")
	state := newMockSonarState("/sonar")
	s1.setHandler(state.handler(s1))
	setRemoteTestRoots(t, s1)
	const (
		markerA = "SYNTH_MARKER_A_AUTHZ_534_9e4c"
		markerB = "SYNTH_MARKER_B_AUTHZ_534_3b7d"
	)
	f.trustService("s1", s1.srv.URL, "/sonar")
	f.bind("A", "s1", "a")
	f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, markerA)
	state.addKey("a")
	state.addTask("authzTask", mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", AnalysisID: "authzAnalysis"})
	state.addGate("authzAnalysis", "OK")
	remoteWriteFile(t, filepath.Join(f.rootByProject["A"], "src", "task-id.txt"), "authzTask\n", 0o644)

	assertUnauthorized := func(tt *testing.T, name string) {
		tt.Helper()
		out := f.check("A", CheckRequest{RemoteScan: true})
		if out.Exit != 2 || out.Status != "incomplete" || out.RemoteRun == nil {
			tt.Fatalf("%s: unauthorized remote result wrong: %+v remoteRun=%+v", name, out, out.RemoteRun)
		}
		assertReasonsContain(tt, out.Reasons, "untrusted_command")
		if containsStr(out.Reasons, "credential_missing") || containsStr(out.Reasons, "credential_invalid") {
			tt.Fatalf("%s: credential was resolved despite unauthorized workspace: %v", name, out.Reasons)
		}
		if out.RemoteRun.State == remoteKindOK || out.RemoteRun.Gate != nil {
			tt.Fatalf("%s: unauthorized remoteRun must not report pass/gate: %+v", name, out.RemoteRun)
		}
		if len(out.Items) != 1 || out.Items[0].State != "incomplete" || out.Items[0].Source != "none" || out.Items[0].Reason == nil || *out.Items[0].Reason != "untrusted_command" {
			tt.Fatalf("%s: local item should remain blocked by existing trust semantics: %+v", name, out.Items)
		}
		if len(s1.requests()) != 0 || len(f.scannerObservations()) != 0 {
			tt.Fatalf("%s: unauthorized workspace performed remote activity: requests=%d scanner=%d", name, len(s1.requests()), len(f.scannerObservations()))
		}
		for _, m := range []string{markerA, markerB} {
			assertOutputNoMarker(tt, out, m)
		}
	}
	reset := func() {
		f.writeTrustFile()
		s1.clear()
		clearObservationDir(t, f.scanObserveDir)
		clearObservationDir(t, f.localObserveDir)
		f.resetScannerConfig()
	}

	t.Run("missing project authorization", func(t *testing.T) {
		reset()
		rewriteRemoteTrust(t, f, func(doc map[string]any) {
			delete(doc["projects"].(map[string]any), "A")
		})
		assertUnauthorized(t, "missing project authorization")
	})

	t.Run("missing trust file", func(t *testing.T) {
		reset()
		if err := os.Remove(filepath.Join(f.state, "trust.json")); err != nil {
			t.Fatal(err)
		}
		assertUnauthorized(t, "missing trust file")
	})

	t.Run("unauthorized root reuse with valid credential and missing credential", func(t *testing.T) {
		reset()
		rewriteRemoteTrust(t, f, func(doc map[string]any) {
			doc["projects"].(map[string]any)["A"].(map[string]any)["root"] = f.base
		})
		assertUnauthorized(t, "root reuse with usable credential")
		// Removing the credential must not change the failure reason: local
		// authorization is decided before any credential resolution.
		f.removeCredential("A", "s1", "a")
		assertUnauthorized(t, "root reuse before credential resolution")
		f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, markerA)
	})

	t.Run("command authorization mismatch", func(t *testing.T) {
		reset()
		rewriteRemoteTrust(t, f, func(doc map[string]any) {
			tp := doc["projects"].(map[string]any)["A"].(map[string]any)
			chk := tp["checks"].(map[string]any)["local"].(map[string]any)
			chk["argv"] = []string{f.localTool, "--changed"}
		})
		assertUnauthorized(t, "command authorization mismatch")
	})

	t.Run("unauthorized credential reference is not read", func(t *testing.T) {
		reset()
		rewriteRemoteTrust(t, f, func(doc map[string]any) {
			doc["projects"].(map[string]any)["A"].(map[string]any)["root"] = f.base
		})
		// A broken credential record would be reported if it were read; it must not be.
		remoteWriteFile(t, filepath.Join(f.state, "sonar", "credentials", "A", "s1", "a.json"), "not-json\n", 0o600)
		out := f.check("A", CheckRequest{RemoteScan: true})
		if out.Exit != 2 || !containsStr(out.Reasons, "untrusted_command") || containsStr(out.Reasons, "credential_invalid") {
			t.Fatalf("broken credential changed unauthorized failure: %+v", out)
		}
		if len(s1.requests()) != 0 || len(f.scannerObservations()) != 0 {
			t.Fatalf("unauthorized workspace touched remote while credential invalid")
		}
		f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, markerA)
	})
}

func TestRemoteScanInputChangedAfterGateWait(t *testing.T) {
	f := newRemoteFixture(t)
	rootA := f.addProject("A", false)
	s1 := newMockReceiver(t, "/sonar")
	state := newMockSonarState("/sonar")
	s1.setHandler(state.handler(s1))
	setRemoteTestRoots(t, s1)
	const markerA = "SYNTH_MARKER_A_INPUTWAIT_534_1f8e"
	f.trustService("s1", s1.srv.URL, "/sonar")
	f.bind("A", "s1", "a")
	f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, markerA)
	state.addKey("a")
	state.addTask("inputTask", mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", AnalysisID: "inputAnalysis"})
	state.addGate("inputAnalysis", "OK")
	remoteWriteFile(t, filepath.Join(rootA, "src", "task-id.txt"), "inputTask\n", 0o644)

	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	state.mu.Lock()
	state.gateHandler = func(w http.ResponseWriter, r *http.Request, analysisID string) bool {
		if analysisID != "inputAnalysis" {
			return false
		}
		once.Do(func() { close(entered) })
		select {
		case <-release:
			writeJSONResponse(w, 200, map[string]any{"projectStatus": map[string]any{"status": "OK"}})
		case <-r.Context().Done():
		}
		return true
	}
	state.mu.Unlock()

	done := make(chan core.CheckOutput, 1)
	go func() { done <- f.check("A", CheckRequest{RemoteScan: true}) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("gate wait did not start")
	}
	// Mutate this run's input snapshot while waiting for gate readback.
	remoteWriteFile(t, filepath.Join(rootA, "src", "main.txt"), "changed content\n", 0o644)
	close(release)
	var out core.CheckOutput
	select {
	case out = <-done:
	case <-time.After(8 * time.Second):
		t.Fatal("check did not finish after gate release")
	}
	if out.Exit != 2 || out.Status != "incomplete" {
		t.Fatalf("input change after gate wait must not pass: %+v", out)
	}
	assertReasonsContain(t, out.Reasons, "input_changed")
	if out.RemoteRun == nil || out.RemoteRun.State == remoteKindOK || out.RemoteRun.Gate != nil {
		t.Fatalf("old remote pass must not be current: %+v", out.RemoteRun)
	}
	if !containsStr(out.RemoteRun.Reasons, "input_changed") {
		t.Fatalf("remoteRun missing input_changed: %+v", out.RemoteRun)
	}
	if len(out.Items) != 1 || out.Items[0].State != "incomplete" || out.Items[0].Reason == nil || *out.Items[0].Reason != "input_changed" {
		t.Fatalf("local item should reflect drifted input: %+v", out.Items)
	}
	if got := remoteScannerScanCount(f); got != 1 {
		t.Fatalf("input drift must not resubmit scanner: got %d scans", got)
	}
	if s1.countPath("/api/qualitygates/project_status") != 1 {
		t.Fatalf("gate readback count unexpected: %d", s1.countPath("/api/qualitygates/project_status"))
	}
	assertOutputNoMarker(t, out, markerA)
}

func TestRemoteScanCredentialChangedAfterGateWait(t *testing.T) {
	f := newRemoteFixture(t)
	rootA := f.addProject("A", false)
	s1 := newMockReceiver(t, "/sonar")
	state := newMockSonarState("/sonar")
	s1.setHandler(state.handler(s1))
	setRemoteTestRoots(t, s1)
	const (
		markerA = "SYNTH_MARKER_A_CREDWAIT_534_4a9c"
		markerB = "SYNTH_MARKER_B_CREDWAIT_534_8d2e"
	)
	f.trustService("s1", s1.srv.URL, "/sonar")
	f.bind("A", "s1", "a")
	f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, markerA)
	state.addKey("a")
	state.addTask("credWaitTask", mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", AnalysisID: "credWaitAnalysis"})
	state.addGate("credWaitAnalysis", "OK")
	remoteWriteFile(t, filepath.Join(rootA, "src", "task-id.txt"), "credWaitTask\n", 0o644)

	runWithGateWait := func(tt *testing.T, name string, mutate func(), wantReason string) {
		tt.Helper()
		s1.clear()
		clearObservationDir(t, f.scanObserveDir)
		f.resetScannerConfig()
		f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, markerA)
		entered := make(chan struct{})
		release := make(chan struct{})
		var once sync.Once
		state.mu.Lock()
		state.gateHandler = func(w http.ResponseWriter, r *http.Request, analysisID string) bool {
			if analysisID != "credWaitAnalysis" {
				return false
			}
			once.Do(func() { close(entered) })
			select {
			case <-release:
				writeJSONResponse(w, 200, map[string]any{"projectStatus": map[string]any{"status": "OK"}})
			case <-r.Context().Done():
			}
			return true
		}
		state.mu.Unlock()
		done := make(chan core.CheckOutput, 1)
		go func() { done <- f.check("A", CheckRequest{RemoteScan: true}) }()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			close(release)
			tt.Fatalf("%s: gate wait did not start", name)
		}
		mutate()
		close(release)
		var out core.CheckOutput
		select {
		case out = <-done:
		case <-time.After(8 * time.Second):
			tt.Fatalf("%s: check did not finish", name)
		}
		if out.Exit != 2 || out.Status != "incomplete" {
			tt.Fatalf("%s: credential change must not report current pass: %+v", name, out)
		}
		assertReasonsContain(tt, out.Reasons, wantReason)
		if out.RemoteRun == nil || out.RemoteRun.State == remoteKindOK || out.RemoteRun.Gate != nil {
			tt.Fatalf("%s: old remote pass/gate leaked: %+v", name, out.RemoteRun)
		}
		if len(out.Items) != 1 || out.Items[0].State != "clean" || out.Items[0].Source != "executed" {
			tt.Fatalf("%s: local result must be preserved: %+v", name, out.Items)
		}
		if got := remoteScannerScanCount(f); got != 1 {
			tt.Fatalf("%s: credential change must not resubmit scanner: got %d", name, got)
		}
		if s1.countPath("/api/qualitygates/project_status") != 1 {
			tt.Fatalf("%s: gate request count unexpected: %d", name, s1.countPath("/api/qualitygates/project_status"))
		}
		for _, m := range []string{markerA, markerB} {
			assertOutputNoMarker(tt, out, m)
		}
	}

	t.Run("credential removed", func(t *testing.T) {
		runWithGateWait(t, "credential removed", func() {
			f.removeCredential("A", "s1", "a")
		}, "credential_missing")
	})
	t.Run("credential token replaced", func(t *testing.T) {
		runWithGateWait(t, "credential token replaced", func() {
			f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, markerB)
		}, "credential_changed")
	})
	t.Run("credential identity and permissions replaced", func(t *testing.T) {
		runWithGateWait(t, "credential identity and permissions replaced", func() {
			f.writeCredential("A", "s1", "a", "user-b", []string{"scan"}, markerA)
		}, "credential_changed")
	})

	// Verify the scanner child received only the original scoped credential.
	for _, doc := range f.scannerObservations() {
		if strings.Contains(fmt.Sprint(doc["args"]), "--version") {
			continue
		}
		env := observationEnv(doc)
		if env["SONAR_TOKEN"] != markerA {
			t.Fatalf("scanner child token not the original scoped credential")
		}
		if observationHasValue(doc, markerB) {
			t.Fatalf("scanner child saw replacement credential marker")
		}
	}
}

func TestRemoteScanAuthorizationChangedAfterGateWait(t *testing.T) {
	f := newRemoteFixture(t)
	rootA := f.addProject("A", false)
	s1 := newMockReceiver(t, "/sonar")
	state := newMockSonarState("/sonar")
	s1.setHandler(state.handler(s1))
	setRemoteTestRoots(t, s1)
	const markerA = "SYNTH_MARKER_A_AUTHWAIT_534_6c1d"
	f.trustService("s1", s1.srv.URL, "/sonar")
	f.bind("A", "s1", "a")
	f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, markerA)
	state.addKey("a")
	state.addTask("authWaitTask", mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", AnalysisID: "authWaitAnalysis"})
	state.addGate("authWaitAnalysis", "OK")
	remoteWriteFile(t, filepath.Join(rootA, "src", "task-id.txt"), "authWaitTask\n", 0o644)

	runWithGateWait := func(tt *testing.T, name string, mutate func()) {
		tt.Helper()
		f.writeTrustFile()
		s1.clear()
		clearObservationDir(t, f.scanObserveDir)
		f.resetScannerConfig()
		entered := make(chan struct{})
		release := make(chan struct{})
		var once sync.Once
		state.mu.Lock()
		state.gateHandler = func(w http.ResponseWriter, r *http.Request, analysisID string) bool {
			if analysisID != "authWaitAnalysis" {
				return false
			}
			once.Do(func() { close(entered) })
			select {
			case <-release:
				writeJSONResponse(w, 200, map[string]any{"projectStatus": map[string]any{"status": "OK"}})
			case <-r.Context().Done():
			}
			return true
		}
		state.mu.Unlock()
		done := make(chan core.CheckOutput, 1)
		go func() { done <- f.check("A", CheckRequest{RemoteScan: true}) }()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			close(release)
			tt.Fatalf("%s: gate wait did not start", name)
		}
		mutate()
		close(release)
		var out core.CheckOutput
		select {
		case out = <-done:
		case <-time.After(8 * time.Second):
			tt.Fatalf("%s: check did not finish", name)
		}
		if out.Exit != 2 || out.Status != "incomplete" {
			tt.Fatalf("%s: authorization change must not pass: %+v", name, out)
		}
		assertReasonsContain(tt, out.Reasons, "untrusted_command")
		if out.RemoteRun == nil || out.RemoteRun.State == remoteKindOK || out.RemoteRun.Gate != nil {
			tt.Fatalf("%s: old remote pass/gate leaked: %+v", name, out.RemoteRun)
		}
		if len(out.Items) != 1 || out.Items[0].State != "incomplete" || out.Items[0].Reason == nil || *out.Items[0].Reason != "untrusted_command" {
			tt.Fatalf("%s: local authorization invalidation not retained: %+v", name, out.Items)
		}
		if got := remoteScannerScanCount(f); got != 1 {
			tt.Fatalf("%s: authorization change must not resubmit scanner: got %d", name, got)
		}
		if s1.countPath("/api/qualitygates/project_status") != 1 {
			tt.Fatalf("%s: gate request count unexpected: %d", name, s1.countPath("/api/qualitygates/project_status"))
		}
		assertOutputNoMarker(tt, out, markerA)
	}

	t.Run("trust removed", func(t *testing.T) {
		runWithGateWait(t, "trust removed", func() {
			if err := os.Remove(filepath.Join(f.state, "trust.json")); err != nil {
				t.Fatal(err)
			}
		})
	})
	t.Run("trust root changed", func(t *testing.T) {
		runWithGateWait(t, "trust root changed", func() {
			rewriteRemoteTrust(t, f, func(doc map[string]any) {
				doc["projects"].(map[string]any)["A"].(map[string]any)["root"] = f.base
			})
		})
	})
	t.Run("command authorization changed", func(t *testing.T) {
		runWithGateWait(t, "command authorization changed", func() {
			rewriteRemoteTrust(t, f, func(doc map[string]any) {
				tp := doc["projects"].(map[string]any)["A"].(map[string]any)
				chk := tp["checks"].(map[string]any)["local"].(map[string]any)
				chk["argv"] = []string{f.localTool, "--changed"}
			})
		})
	})
}

func (f *remoteFixture) enableProducer(project string) {
	f.t.Helper()
	rewriteRemoteTrust(f.t, f, func(doc map[string]any) {
		tp := doc["projects"].(map[string]any)[project].(map[string]any)
		tp["producer"] = "approved"
	})
	reg := map[string]any{
		"schema": 1, "project": project, "producer": "approved", "generation": 1,
		"enabled": true, "checks": []string{"local"}, "profile": "p1",
		"maxAgeSeconds": 3600, "revokedRuns": []string{},
	}
	b, _ := json.MarshalIndent(reg, "", "  ")
	remoteWriteFile(f.t, filepath.Join(f.state, "registry", project, "approved.json"), string(b)+"\n", 0o600)
}

func countSealedReceipts(f *remoteFixture) int {
	n := 0
	_ = filepath.Walk(filepath.Join(f.state, "sealed"), func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && info.Name() == "receipt.json" {
			n++
		}
		return nil
	})
	return n
}

type hookBackend struct {
	*adapter.Env
	mu               sync.Mutex
	readCredential   int
	readReference    int
	execSpecs        []core.ExecSpec
	stageCalls       int
	commitCalls      int
	discardCalls     int
	materializeCalls int
	onStage          func(token string, receipt *core.Receipt)
	onMaterialize    func(dest string)
	execWithExtraEnv []bool
	discardErr       error
}

func (h *hookBackend) ReadCredential(project, service, key string) (*core.CredentialRecord, error) {
	h.mu.Lock()
	h.readCredential++
	h.mu.Unlock()
	return h.Env.ReadCredential(project, service, key)
}

func (h *hookBackend) ReadCredentialReference(project, service, key string) (string, error) {
	h.mu.Lock()
	h.readReference++
	h.mu.Unlock()
	return h.Env.ReadCredentialReference(project, service, key)
}

func (h *hookBackend) Materialize(snap *core.Snapshot, dest string) error {
	err := h.Env.Materialize(snap, dest)
	h.mu.Lock()
	h.materializeCalls++
	hook := h.onMaterialize
	h.mu.Unlock()
	if err == nil && hook != nil {
		hook(dest)
	}
	return err
}

func (h *hookBackend) StageReceipt(project, producer string, reg *core.Registration, receipt *core.Receipt, inputBytes, reportRaw []byte, artifacts map[string][]byte) (string, error) {
	token, err := h.Env.StageReceipt(project, producer, reg, receipt, inputBytes, reportRaw, artifacts)
	h.mu.Lock()
	h.stageCalls++
	hook := h.onStage
	h.mu.Unlock()
	if err == nil && hook != nil {
		hook(token, receipt)
	}
	return token, err
}

func (h *hookBackend) CommitStagedReceipt(token string) (string, error) {
	h.mu.Lock()
	h.commitCalls++
	h.mu.Unlock()
	return h.Env.CommitStagedReceipt(token)
}

func (h *hookBackend) DiscardStagedReceipt(token string) error {
	h.mu.Lock()
	h.discardCalls++
	err := h.discardErr
	h.mu.Unlock()
	if err != nil {
		return err
	}
	return h.Env.DiscardStagedReceipt(token)
}

func (h *hookBackend) RunProcessExec(spec core.ExecSpec) core.ExecResult {
	h.mu.Lock()
	h.execWithExtraEnv = append(h.execWithExtraEnv, len(spec.ExtraEnv) > 0)
	cp := spec
	cp.ExtraEnv = nil // never retain credential environment in test snapshots
	h.execSpecs = append(h.execSpecs, cp)
	h.mu.Unlock()
	return h.Env.RunProcessExec(spec)
}

func (h *hookBackend) counts() (readCredential, readReference, publish, materialize int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.readCredential, h.readReference, h.stageCalls, h.materializeCalls
}

func (h *hookBackend) specsSnapshot() []core.ExecSpec {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]core.ExecSpec, len(h.execSpecs))
	copy(out, h.execSpecs)
	return out
}

func (h *hookBackend) hasScanSpec() bool {
	for _, spec := range h.specsSnapshot() {
		for _, a := range spec.Argv {
			if strings.Contains(a, "-Dsonar.projectKey=") {
				return true
			}
		}
	}
	return false
}

func (h *hookBackend) anyExecWithExtraEnv() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, v := range h.execWithExtraEnv {
		if v {
			return true
		}
	}
	return false
}

func newHookBackend(f *remoteFixture, project string) *hookBackend {
	return &hookBackend{Env: f.envFor(project)}
}

func setupSealableRemote(t *testing.T) (*remoteFixture, *mockReceiver, *mockSonarState, string, string) {
	t.Helper()
	f := newRemoteFixture(t)
	rootA := f.addProject("A", false)
	f.enableProducer("A")
	s1 := newMockReceiver(t, "/sonar")
	state := newMockSonarState("/sonar")
	const markerA = "SYNTH_MARKER_A_SEAL_534_9b7c"
	s1.setHandler(state.handler(s1))
	setRemoteTestRoots(t, s1)
	f.trustService("s1", s1.srv.URL, "/sonar")
	f.bind("A", "s1", "a")
	f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, markerA)
	state.addKey("a")
	state.addTask("sealTask", mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", AnalysisID: "sealAnalysis"})
	state.addGate("sealAnalysis", "OK")
	remoteWriteFile(t, filepath.Join(rootA, "src", "task-id.txt"), "sealTask\n", 0o644)
	return f, s1, state, rootA, markerA
}

func TestRemoteScanPostSealRecheckInvalidates(t *testing.T) {
	runCase := func(t *testing.T, mutate func(f *remoteFixture, hb *hookBackend, root string), wantReason string, wantItemState string) (core.CheckOutput, *hookBackend, *remoteFixture, *mockReceiver) {
		t.Helper()
		f, s1, state, rootA, markerA := setupSealableRemote(t)
		hb := newHookBackend(f, "A")
		var hookCred, hookRef int
		stagedHidden := true
		if mutate != nil {
			hb.onStage = func(token string, rc *core.Receipt) {
				// During the staging/final-review window nothing may be visible
				// to the normal discovery or explicit reuse lookup paths.
				if dirs, derr := hb.Env.ScanSealedCandidates("A", "approved"); derr != nil || len(dirs) != 0 {
					stagedHidden = false
				}
				if token == "" {
					stagedHidden = false
				}
				finalPath := filepath.Join(hb.Env.SealedRoot("A", "approved"), rc.Run, rc.Check)
				if _, lerr := os.Lstat(finalPath); !os.IsNotExist(lerr) {
					stagedHidden = false
				}
				if _, lerr := hb.Env.LocateCandidate("A", "approved", finalPath); lerr == nil {
					stagedHidden = false
				}
				mutate(f, hb, rootA)
				c0, r0, _, _ := hb.counts()
				hookCred, hookRef = c0, r0
			}
		}
		out := New(hb).RunCheck(CheckRequest{
			Mode: "full", RemoteScan: true, Scanner: f.scannerTool, RemoteTimeout: 5 * time.Second,
		})
		_ = state
		if mutate != nil {
			if !stagedHidden {
				t.Fatalf("staged receipt became discoverable before final recheck passed")
			}
			c1, r1, _, _ := hb.counts()
			assertOutputNoMarker(t, out, markerA)
			if wantReason == "untrusted_command" || wantReason == "input_changed" || wantReason == "credential_missing" || wantReason == "trust_revoked" {
				if out.Exit != 2 || out.Status != "incomplete" {
					t.Fatalf("post-seal %s must not pass: %+v", wantReason, out)
				}
				if out.RemoteRun == nil || out.RemoteRun.State == remoteKindOK || out.RemoteRun.Gate != nil {
					t.Fatalf("post-seal %s kept old gate: %+v", wantReason, out.RemoteRun)
				}
				assertReasonsContain(t, out.Reasons, wantReason)
				if countSealedReceipts(f) != 0 {
					t.Fatalf("post-seal %s left valid sealed receipt", wantReason)
				}
				if remoteScannerScanCount(f) != 1 || s1.countPath("/api/qualitygates/project_status") != 1 {
					t.Fatalf("post-seal %s resubmitted or queried again: scans=%d gate=%d", wantReason, remoteScannerScanCount(f), s1.countPath("/api/qualitygates/project_status"))
				}
				if len(out.Items) != 1 || out.Items[0].State != wantItemState {
					t.Fatalf("post-seal %s item state wrong: %+v", wantReason, out.Items)
				}
				if wantReason == "untrusted_command" {
					// After local authorization failure no further credential
					// reads (including reference reads) may occur.
					if c1 != hookCred || r1 != hookRef {
						t.Fatalf("post-seal auth failure read credentials after invalidation: before=(%d,%d) after=(%d,%d)", hookCred, hookRef, c1, r1)
					}
					if out.Items[0].Reason == nil || *out.Items[0].Reason != "untrusted_command" {
						t.Fatalf("post-seal auth item reason wrong: %+v", out.Items[0])
					}
				}
				if wantReason == "input_changed" {
					if out.Items[0].Reason == nil || *out.Items[0].Reason != "input_changed" {
						t.Fatalf("post-seal input item reason wrong: %+v", out.Items[0])
					}
				}
				return out, hb, f, s1
			}
		}
		// Successful control.
		if out.Exit != 0 || out.Status != "pass" || out.RemoteRun == nil || out.RemoteRun.State != remoteKindOK || out.RemoteRun.Gate == nil || *out.RemoteRun.Gate != "OK" {
			t.Fatalf("control run wrong: %+v remoteRun=%+v", out, out.RemoteRun)
		}
		if countSealedReceipts(f) != 1 {
			t.Fatalf("control run should seal one receipt, got %d", countSealedReceipts(f))
		}
		return out, hb, f, s1
	}

	t.Run("control seals valid result", func(t *testing.T) {
		out, hb, f, _ := runCase(t, nil, "", "")
		// Concurrent/normal discovery must not see staged content before the
		// final recheck, and after commit the published receipt is discoverable.
		if dirs, err := hb.Env.ScanSealedCandidates("A", "approved"); err != nil || len(dirs) != 1 {
			t.Fatalf("published receipt discovery wrong: dirs=%v err=%v", dirs, err)
		}
		again := f.check("A", CheckRequest{Mode: "full"})
		if again.Exit != 0 || len(again.Items) != 1 || again.Items[0].Source != "reused" || again.Items[0].Receipt == nil || *again.Items[0].Receipt != out.Run+"/local" {
			t.Fatalf("published receipt was not reusable: %+v", again.Items)
		}
		if countSealedReceipts(f) != 1 {
			t.Fatalf("reuse added unexpected sealed receipt: %d", countSealedReceipts(f))
		}
	})
	t.Run("input changes during sealing", func(t *testing.T) {
		runCase(t, func(f *remoteFixture, hb *hookBackend, root string) {
			remoteWriteFile(t, filepath.Join(root, "src", "main.txt"), "changed during seal\n", 0o644)
		}, "input_changed", "incomplete")
	})
	t.Run("local authorization invalidated during sealing", func(t *testing.T) {
		runCase(t, func(f *remoteFixture, hb *hookBackend, root string) {
			if err := os.Remove(filepath.Join(f.state, "trust.json")); err != nil {
				t.Fatal(err)
			}
		}, "untrusted_command", "incomplete")
	})
	t.Run("credential removed during sealing", func(t *testing.T) {
		runCase(t, func(f *remoteFixture, hb *hookBackend, root string) {
			f.removeCredential("A", "s1", "a")
		}, "credential_missing", "clean")
	})
	t.Run("trust revoked during sealing", func(t *testing.T) {
		runCase(t, func(f *remoteFixture, hb *hookBackend, root string) {
			f.revokeService("s1")
		}, "trust_revoked", "clean")
	})
}

func TestRemoteScanSyncCheckAfterMaterializeBeforeLaunch(t *testing.T) {
	const markerB = "SYNTH_MARKER_B_SYNC_534_7c3e"
	cases := []struct {
		name       string
		wantReason string
		wantItem   string
		mutate     func(f *remoteFixture, root string)
	}{
		{
			"local authorization invalid",
			"untrusted_command",
			"incomplete",
			func(f *remoteFixture, root string) {
				if err := os.Remove(filepath.Join(f.state, "trust.json")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			"binding changed",
			"binding_changed",
			"clean",
			func(f *remoteFixture, root string) {
				f.writeBindingRaw("A", `{"schema":1,"project":"A","revision":2,"service":"s2","key":"x"}`)
			},
		},
		{
			"trust revoked",
			"trust_revoked",
			"clean",
			func(f *remoteFixture, root string) {
				f.revokeService("s1")
			},
		},
		{
			"credential removed",
			"credential_missing",
			"clean",
			func(f *remoteFixture, root string) {
				f.removeCredential("A", "s1", "a")
			},
		},
		{
			"credential replaced",
			"credential_changed",
			"clean",
			func(f *remoteFixture, root string) {
				f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, markerB)
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newRemoteFixture(t)
			rootA := f.addProject("A", false)
			s1 := newMockReceiver(t, "/sonar")
			state := newMockSonarState("/sonar")
			s1.setHandler(state.handler(s1))
			setRemoteTestRoots(t, s1)
			const markerA = "SYNTH_MARKER_A_SYNC_534_1d9f"
			f.trustService("s1", s1.srv.URL, "/sonar")
			f.bind("A", "s1", "a")
			f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, markerA)
			state.addKey("a")
			state.addTask("syncTask", mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", AnalysisID: "syncAnalysis"})
			state.addGate("syncAnalysis", "OK")
			remoteWriteFile(t, filepath.Join(rootA, "src", "task-id.txt"), "syncTask\n", 0o644)

			hb := newHookBackend(f, "A")
			var once sync.Once
			triggered := false
			hb.onMaterialize = func(dest string) {
				if strings.Contains(filepath.ToSlash(dest), "/sonar-") && filepath.Base(dest) == "source" {
					once.Do(func() {
						triggered = true
						tc.mutate(f, rootA)
					})
				}
			}
			out := New(hb).RunCheck(CheckRequest{
				Mode: "full", RemoteScan: true, Scanner: f.scannerTool, RemoteTimeout: 5 * time.Second,
			})
			if !triggered {
				t.Fatal("materialize hook did not trigger at scanner source preparation")
			}
			if out.Exit != 2 || out.Status != "incomplete" {
				t.Fatalf("pre-launch invalidation must block: %+v", out)
			}
			assertReasonsContain(t, out.Reasons, tc.wantReason)
			if out.RemoteRun == nil || out.RemoteRun.State == remoteKindOK || out.RemoteRun.Gate != nil {
				t.Fatalf("pre-launch invalidation kept old gate: %+v", out.RemoteRun)
			}
			if len(out.Items) != 1 || out.Items[0].State != tc.wantItem {
				t.Fatalf("local item state wrong: %+v", out.Items)
			}
			if hb.hasScanSpec() {
				t.Fatal("scanner scan process was launched after invalidation")
			}
			if hb.anyExecWithExtraEnv() {
				t.Fatal("credential environment was passed to a child process after invalidation")
			}
			if got := remoteScannerScanCount(f); got != 0 {
				t.Fatalf("scanner scan observation count = %d, want 0", got)
			}
			obs := f.scannerObservations()
			if len(obs) != 1 || !strings.Contains(fmt.Sprint(obs[0]["args"]), "--version") {
				t.Fatalf("expected only version probe observation, got %+v", obs)
			}
			for _, m := range []string{markerA, markerB} {
				if observationHasValue(obs[0], m) {
					t.Fatalf("version probe saw credential marker %s", m)
				}
				assertOutputNoMarker(t, out, m)
			}
			if len(s1.requests()) != 2 || s1.countPath("/api/system/status") != 1 || s1.countPath("/api/components/show") != 1 ||
				s1.countPath("/api/ce/task") != 0 || s1.countPath("/api/qualitygates/project_status") != 0 {
				t.Fatalf("pre-launch invalidation made further network requests: %+v", s1.requests())
			}
		})
	}
}

func TestRemoteScanAuthorizationShortCircuitCredentialReads(t *testing.T) {
	t.Run("unauthorized startup reads no credentials or runs local tool", func(t *testing.T) {
		f := newRemoteFixture(t)
		rootA := f.addProject("A", false)
		s1 := newMockReceiver(t, "/sonar")
		s1.setHandler(newMockSonarState("/sonar").handler(s1))
		setRemoteTestRoots(t, s1)
		const markerA = "SYNTH_MARKER_A_COUNT_534_5b1d"
		f.trustService("s1", s1.srv.URL, "/sonar")
		f.bind("A", "s1", "a")
		f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, markerA)
		remoteWriteFile(t, filepath.Join(rootA, "src", "task-id.txt"), "countTask\n", 0o644)
		// Unauthorized root reuse: all auth checks fail before credential lookup.
		rewriteRemoteTrust(t, f, func(doc map[string]any) {
			doc["projects"].(map[string]any)["A"].(map[string]any)["root"] = f.base
		})
		hb := newHookBackend(f, "A")
		out := New(hb).RunCheck(CheckRequest{Mode: "full", RemoteScan: true, Scanner: f.scannerTool, RemoteTimeout: 5 * time.Second})
		if out.Exit != 2 || out.Status != "incomplete" || !containsStr(out.Reasons, "untrusted_command") {
			t.Fatalf("unauthorized startup result wrong: %+v", out)
		}
		readC, refC, pubC, _ := hb.counts()
		if readC != 0 || refC != 0 || pubC != 0 {
			t.Fatalf("unauthorized startup credential/count reads = (%d,%d,%d), want 0", readC, refC, pubC)
		}
		if len(f.localObservations()) != 0 {
			t.Fatalf("local tool ran despite unauthorized workspace: %d observations", len(f.localObservations()))
		}
		if len(s1.requests()) != 0 || len(f.scannerObservations()) != 0 {
			t.Fatalf("unauthorized startup performed remote activity")
		}
		assertOutputNoMarker(t, out, markerA)
	})

	t.Run("post-wait authorization failure short-circuits further credential reads", func(t *testing.T) {
		f := newRemoteFixture(t)
		rootA := f.addProject("A", false)
		s1 := newMockReceiver(t, "/sonar")
		state := newMockSonarState("/sonar")
		s1.setHandler(state.handler(s1))
		setRemoteTestRoots(t, s1)
		const markerA = "SYNTH_MARKER_A_COUNTWAIT_534_2e7f"
		f.trustService("s1", s1.srv.URL, "/sonar")
		f.bind("A", "s1", "a")
		f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, markerA)
		state.addKey("a")
		state.addTask("countWaitTask", mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", AnalysisID: "countWaitAnalysis"})
		state.addGate("countWaitAnalysis", "OK")
		remoteWriteFile(t, filepath.Join(rootA, "src", "task-id.txt"), "countWaitTask\n", 0o644)

		hb := newHookBackend(f, "A")
		entered := make(chan struct{})
		canceled := make(chan struct{})
		var once sync.Once
		state.mu.Lock()
		state.gateHandler = func(w http.ResponseWriter, r *http.Request, analysisID string) bool {
			if analysisID != "countWaitAnalysis" {
				return false
			}
			once.Do(func() { close(entered) })
			<-r.Context().Done()
			close(canceled)
			return true
		}
		state.mu.Unlock()
		done := make(chan core.CheckOutput, 1)
		go func() {
			done <- New(hb).RunCheck(CheckRequest{Mode: "full", RemoteScan: true, Scanner: f.scannerTool, RemoteTimeout: 6 * time.Second})
		}()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("gate wait did not start")
		}
		if err := os.Remove(filepath.Join(f.state, "trust.json")); err != nil {
			t.Fatal(err)
		}
		select {
		case <-canceled:
		case <-time.After(5 * time.Second):
			t.Fatal("authorization failure did not cancel in-flight gate request")
		}
		// Allow any already-running monitor iteration to settle, then record
		// counts; the remainder of the run must not read credentials again.
		time.Sleep(80 * time.Millisecond)
		cBefore, rBefore, _, _ := hb.counts()
		var out core.CheckOutput
		select {
		case out = <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("check did not finish after authorization failure")
		}
		cAfter, rAfter, _, _ := hb.counts()
		if out.Exit != 2 || out.Status != "incomplete" || !containsStr(out.Reasons, "untrusted_command") {
			t.Fatalf("post-wait auth failure result wrong: %+v", out)
		}
		if out.RemoteRun == nil || out.RemoteRun.State == remoteKindOK || out.RemoteRun.Gate != nil {
			t.Fatalf("post-wait auth failure kept old gate: %+v", out.RemoteRun)
		}
		if cAfter != cBefore || rAfter != rBefore {
			t.Fatalf("post-wait auth failure read credentials after invalidation: before=(%d,%d) after=(%d,%d)", cBefore, rBefore, cAfter, rAfter)
		}
		if cAfter != 1 {
			t.Fatalf("expected exactly one initial ReadCredential, got %d", cAfter)
		}
		assertOutputNoMarker(t, out, markerA)
	})
}

func appGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	full := append([]string{"-C", root}, args...)
	cmd := exec.Command("git", full...)
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=Drift Test", "GIT_AUTHOR_EMAIL=drift@example.test",
		"GIT_COMMITTER_NAME=Drift Test", "GIT_COMMITTER_EMAIL=drift@example.test",
		"GIT_AUTHOR_DATE=2026-12-29T08:00:00Z", "GIT_COMMITTER_DATE=2026-12-29T08:00:00Z",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func appGitSameTreeCommit(t *testing.T, root, parent, msg string) string {
	t.Helper()
	tree := appGit(t, root, "rev-parse", parent+"^{tree}")
	return appGit(t, root, "commit-tree", tree, "-p", parent, "-m", msg)
}

func initAppGitRepo(t *testing.T, root string) {
	t.Helper()
	appGit(t, root, "init", "-q", "--template=")
	appGit(t, root, "config", "user.name", "Drift Test")
	appGit(t, root, "config", "user.email", "drift@example.test")
	appGit(t, root, "config", "commit.gpgsign", "false")
	appGit(t, root, "add", "-A")
	appGit(t, root, "commit", "-q", "-m", "initial")
}

func setupGitRemoteScenario(t *testing.T) (*remoteFixture, *mockReceiver, *mockSonarState, string, string) {
	t.Helper()
	f := newRemoteFixture(t)
	root := f.addProject("A", false)
	f.enableProducer("A")
	remoteWriteFile(t, filepath.Join(root, "src", "task-id.txt"), "driftTask\n", 0o644)
	s1 := newMockReceiver(t, "/sonar")
	state := newMockSonarState("/sonar")
	s1.setHandler(state.handler(s1))
	setRemoteTestRoots(t, s1)
	const markerA = "SYNTH_MARKER_A_REFDRIFT_534_3f8a"
	f.trustService("s1", s1.srv.URL, "/sonar")
	f.bind("A", "s1", "a")
	f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, markerA)
	state.addKey("a")
	state.addTask("driftTask", mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", AnalysisID: "driftAnalysis"})
	state.addGate("driftAnalysis", "OK")
	return f, s1, state, root, markerA
}

func installBlockingGateHandler(t *testing.T, state *mockSonarState) (chan struct{}, chan struct{}) {
	t.Helper()
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	state.mu.Lock()
	state.gateHandler = func(w http.ResponseWriter, r *http.Request, analysisID string) bool {
		if analysisID != "driftAnalysis" {
			return false
		}
		once.Do(func() { close(entered) })
		select {
		case <-release:
			writeJSONResponse(w, 200, map[string]any{"projectStatus": map[string]any{"status": "OK"}})
		case <-r.Context().Done():
		}
		return true
	}
	state.mu.Unlock()
	return entered, release
}

func runModeWithRefMutation(t *testing.T, f *remoteFixture, state *mockSonarState, req CheckRequest, mutate func()) core.CheckOutput {
	t.Helper()
	if req.RemoteTimeout < 20*time.Second {
		req.RemoteTimeout = 20 * time.Second
	}
	entered, release := installBlockingGateHandler(t, state)
	done := make(chan core.CheckOutput, 1)
	go func() { done <- f.check("A", req) }()
	select {
	case <-entered:
	case out := <-done:
		close(release)
		t.Fatalf("check ended before gate request: exit=%d status=%s reasons=%v remoteRun=%+v", out.Exit, out.Status, out.Reasons, out.RemoteRun)
	case <-time.After(30 * time.Second):
		close(release)
		t.Fatal("gate wait did not start")
	}
	mutate()
	close(release)
	select {
	case out := <-done:
		return out
	case <-time.After(30 * time.Second):
		t.Fatal("check did not finish after gate release")
		return core.CheckOutput{}
	}
}

func assertRefDriftResult(t *testing.T, out core.CheckOutput, f *remoteFixture, s1 *mockReceiver, wantSealed, wantScans int, marker string) {
	t.Helper()
	if out.Exit != 2 || out.Status != "incomplete" {
		t.Fatalf("same-content ref drift must be incomplete/exit2: %+v", out)
	}
	assertReasonsContain(t, out.Reasons, "input_changed")
	if out.RemoteRun == nil || out.RemoteRun.State == remoteKindOK || out.RemoteRun.Gate != nil || !containsStr(out.RemoteRun.Reasons, "input_changed") {
		t.Fatalf("same-content ref drift kept old gate: %+v", out.RemoteRun)
	}
	if len(out.Items) != 1 || out.Items[0].State != "incomplete" || out.Items[0].Reason == nil || *out.Items[0].Reason != "input_changed" {
		t.Fatalf("local item should be invalidated by ref drift: %+v", out.Items)
	}
	if got := remoteScannerScanCount(f); got != wantScans {
		t.Fatalf("scanner count = %d, want %d", got, wantScans)
	}
	if s1.countPath("/api/qualitygates/project_status") != 1 {
		t.Fatalf("gate readback count unexpected: %d", s1.countPath("/api/qualitygates/project_status"))
	}
	if got := countSealedReceipts(f); got != wantSealed {
		t.Fatalf("sealed receipts = %d, want %d", got, wantSealed)
	}
	assertOutputNoMarker(t, out, marker)
}

func TestRemoteScanRefDriftSameContentAllModes(t *testing.T) {
	t.Run("full HEAD movement same content", func(t *testing.T) {
		f, s1, state, root, marker := setupGitRemoteScenario(t)
		initAppGitRepo(t, root)
		remoteWriteFile(t, filepath.Join(root, "src", "main.txt"), "dirty full\n", 0o644)
		head := appGit(t, root, "rev-parse", "HEAD")
		out := runModeWithRefMutation(t, f, state, CheckRequest{Mode: "full", RemoteScan: true}, func() {
			newHead := appGitSameTreeCommit(t, root, head, "same tree full move")
			if newHead == head {
				t.Fatal("empty commit did not create distinct commit")
			}
			appGit(t, root, "update-ref", "HEAD", newHead)
		})
		assertRefDriftResult(t, out, f, s1, 0, 1, marker)
	})

	t.Run("staged HEAD movement same content", func(t *testing.T) {
		f, s1, state, root, marker := setupGitRemoteScenario(t)
		initAppGitRepo(t, root)
		remoteWriteFile(t, filepath.Join(root, "src", "main.txt"), "staged change\n", 0o644)
		appGit(t, root, "add", "src/main.txt")
		head := appGit(t, root, "rev-parse", "HEAD")
		out := runModeWithRefMutation(t, f, state, CheckRequest{Mode: "staged", RemoteScan: true}, func() {
			newHead := appGitSameTreeCommit(t, root, head, "same tree staged move")
			appGit(t, root, "update-ref", "HEAD", newHead)
		})
		assertRefDriftResult(t, out, f, s1, 0, 1, marker)
	})

	t.Run("base ref movement same content", func(t *testing.T) {
		f, s1, state, root, marker := setupGitRemoteScenario(t)
		initAppGitRepo(t, root)
		remoteWriteFile(t, filepath.Join(root, "src", "main.txt"), "base dirty\n", 0o644)
		baseM := appGit(t, root, "rev-parse", "HEAD")
		tag := "refs/tags/drift-base"
		appGit(t, root, "update-ref", tag, baseM)
		arg := tag
		out := runModeWithRefMutation(t, f, state, CheckRequest{Mode: "base", BaseArg: &arg, RemoteScan: true}, func() {
			newN := appGitSameTreeCommit(t, root, baseM, "same tree base tag move")
			appGit(t, root, "update-ref", tag, newN)
		})
		assertRefDriftResult(t, out, f, s1, 0, 1, marker)
	})

	t.Run("incremental target ref movement same content", func(t *testing.T) {
		f, s1, state, root, marker := setupGitRemoteScenario(t)
		cfgPath := filepath.Join(root, ".xmochi", "project.json")
		raw, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		var cfg map[string]any
		if err := json.Unmarshal(raw, &cfg); err != nil {
			t.Fatal(err)
		}
		cfg["target"] = "refs/heads/target"
		b, _ := json.MarshalIndent(cfg, "", "  ")
		remoteWriteFile(t, cfgPath, string(b)+"\n", 0o644)
		initAppGitRepo(t, root)
		baseB := appGit(t, root, "rev-parse", "HEAD")
		appGit(t, root, "branch", "target", baseB)
		remoteWriteFile(t, filepath.Join(root, "src", "extra.txt"), "extra\n", 0o644)
		appGit(t, root, "add", "src/extra.txt")
		appGit(t, root, "commit", "-q", "-m", "head extra")
		remoteWriteFile(t, filepath.Join(root, "src", "main.txt"), "incremental dirty\n", 0o644)
		out := runModeWithRefMutation(t, f, state, CheckRequest{Mode: "incremental", RemoteScan: true}, func() {
			newT := appGitSameTreeCommit(t, root, baseB, "same tree target move")
			appGit(t, root, "update-ref", "refs/heads/target", newT)
		})
		assertRefDriftResult(t, out, f, s1, 0, 1, marker)
	})

	t.Run("recheck base ref movement during recheck", func(t *testing.T) {
		f, s1, state, root, marker := setupGitRemoteScenario(t)
		initAppGitRepo(t, root)
		remoteWriteFile(t, filepath.Join(root, "src", "main.txt"), "recheck base dirty\n", 0o644)
		baseM := appGit(t, root, "rev-parse", "HEAD")
		tag := "refs/tags/drift-base"
		appGit(t, root, "update-ref", tag, baseM)
		arg := tag
		first := f.check("A", CheckRequest{Mode: "base", BaseArg: &arg, RemoteScan: true, RemoteTimeout: 20 * time.Second})
		if first.Exit != 0 || first.Status != "pass" || first.RemoteRun == nil || first.RemoteRun.Gate == nil || *first.RemoteRun.Gate != "OK" {
			t.Fatalf("initial base run failed: %+v remoteRun=%+v", first, first.RemoteRun)
		}
		if countSealedReceipts(f) != 1 || remoteScannerScanCount(f) != 1 {
			t.Fatalf("initial run should seal one receipt and scan once: sealed=%d scans=%d", countSealedReceipts(f), remoteScannerScanCount(f))
		}
		// Move the ref before recheck: recheck still uses fixed M and captures
		// the current ref value as its own baseline (no immediate false drift).
		movedN := appGitSameTreeCommit(t, root, baseM, "pre-recheck same tree")
		appGit(t, root, "update-ref", tag, movedN)
		s1.clear()
		out := runModeWithRefMutation(t, f, state, CheckRequest{RecheckRun: first.Run, RemoteScan: true, RemoteTimeout: 20 * time.Second}, func() {
			movedP := appGitSameTreeCommit(t, root, movedN, "in-recheck same tree")
			appGit(t, root, "update-ref", tag, movedP)
		})
		assertRefDriftResult(t, out, f, s1, 1, 2, marker)
	})
}

func sealedReceiptCountAny(f *remoteFixture) int {
	n := 0
	_ = filepath.Walk(filepath.Join(f.state, "sealed"), func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && info.Name() == "receipt.json" {
			n++
		}
		return nil
	})
	return n
}

func TestReceiptStagingConcurrentDiscoveryAndReuse(t *testing.T) {
	f, s1, _, _, marker := setupSealableRemote(t)
	_ = s1
	hb := newHookBackend(f, "A")
	stageEntered := make(chan string, 1)
	releaseStage := make(chan struct{})
	hb.onStage = func(token string, rc *core.Receipt) {
		stageEntered <- token
		<-releaseStage
	}
	firstDone := make(chan core.CheckOutput, 1)
	go func() {
		firstDone <- New(hb).RunCheck(CheckRequest{Mode: "full", RemoteScan: true, Scanner: f.scannerTool, RemoteTimeout: 5 * time.Second})
	}()
	var token string
	select {
	case token = <-stageEntered:
	case <-time.After(6 * time.Second):
		t.Fatal("stage phase did not start")
	}
	if token == "" {
		t.Fatal("empty staging token")
	}
	// During the hidden staging/final-review window no discovery or explicit
	// reuse lookup may observe the staged receipt.
	if dirs, err := hb.Env.ScanSealedCandidates("A", "approved"); err != nil || len(dirs) != 0 {
		close(releaseStage)
		t.Fatalf("staged receipt visible to ScanSealedCandidates: dirs=%v err=%v", dirs, err)
	}
	if n := sealedReceiptCountAny(f); n != 0 {
		close(releaseStage)
		t.Fatalf("sealed discovery files present during staging: %d", n)
	}
	stagedDir := filepath.Join(hb.Env.StatePath(), "receipt-staging", token)
	if _, err := os.Stat(filepath.Join(stagedDir, "receipt.json")); err != nil {
		close(releaseStage)
		t.Fatalf("staged receipt files missing during stage window: %v", err)
	}
	if _, err := hb.Env.LocateCandidate("A", "approved", stagedDir); err == nil {
		close(releaseStage)
		t.Fatal("staged directory accepted by explicit reuse lookup")
	}
	// A concurrent local check during the first run's staging window must not
	// discover/reuse the unpublished result; it executes independently.
	beforeLocal := len(f.localObservations())
	second := f.check("A", CheckRequest{Mode: "full"})
	if second.Exit != 0 || len(second.Items) != 1 || second.Items[0].Source != "executed" {
		close(releaseStage)
		t.Fatalf("concurrent run should execute rather than reuse staged receipt: %+v", second.Items)
	}
	if len(f.localObservations()) <= beforeLocal {
		close(releaseStage)
		t.Fatal("concurrent run reused unpublished staged result")
	}
	if got := sealedReceiptCountAny(f); got != 1 {
		close(releaseStage)
		t.Fatalf("concurrent published receipt count = %d, want 1", got)
	}
	close(releaseStage)
	var first core.CheckOutput
	select {
	case first = <-firstDone:
	case <-time.After(8 * time.Second):
		t.Fatal("first run did not finish after stage release")
	}
	if first.Exit != 0 || first.Status != "pass" || first.RemoteRun == nil || first.RemoteRun.Gate == nil || *first.RemoteRun.Gate != "OK" {
		t.Fatalf("first run after atomic publish wrong: %+v remoteRun=%+v", first, first.RemoteRun)
	}
	if got := sealedReceiptCountAny(f); got != 2 {
		t.Fatalf("both valid runs should be published, got %d receipts", got)
	}
	// A later run discovers and reuses one of the published receipts.
	third := f.check("A", CheckRequest{Mode: "full"})
	if third.Exit != 0 || len(third.Items) != 1 || third.Items[0].Source != "reused" || third.Items[0].Receipt == nil {
		t.Fatalf("published receipt not reused: %+v", third.Items)
	}
	if got := sealedReceiptCountAny(f); got != 2 {
		t.Fatalf("reuse changed sealed receipt count: %d", got)
	}
	assertOutputNoMarker(t, first, marker)
}

func TestReceiptStagingCleanupFailureNotReusable(t *testing.T) {
	f, _, _, root, marker := setupSealableRemote(t)
	hb := newHookBackend(f, "A")
	hb.discardErr = fmt.Errorf("injected cleanup failure")
	var stagedToken string
	var failedRun, failedCheck string
	hb.onStage = func(token string, rc *core.Receipt) {
		stagedToken = token
		failedRun, failedCheck = rc.Run, rc.Check
		remoteWriteFile(t, filepath.Join(root, "src", "main.txt"), "changed during staged seal\n", 0o644)
	}
	out := New(hb).RunCheck(CheckRequest{Mode: "full", RemoteScan: true, Scanner: f.scannerTool, RemoteTimeout: 5 * time.Second})
	if out.Exit != 2 || out.Status != "incomplete" || !containsStr(out.Reasons, "input_changed") {
		t.Fatalf("staged input invalidation result wrong: %+v", out)
	}
	if out.RemoteRun == nil || out.RemoteRun.State == remoteKindOK || out.RemoteRun.Gate != nil {
		t.Fatalf("staged invalidation kept old gate: %+v", out.RemoteRun)
	}
	if stagedToken == "" || hb.discardCalls == 0 {
		t.Fatalf("staging/discard path not exercised: token=%q discards=%d", stagedToken, hb.discardCalls)
	}
	// Cleanup failed by injection: residual remains only in the hidden staging
	// tree, never under state/sealed or discoverable/reusable.
	if _, err := os.Stat(filepath.Join(hb.Env.StatePath(), "receipt-staging", stagedToken)); err != nil {
		t.Fatalf("injected cleanup failure should leave hidden staging residual: %v", err)
	}
	if dirs, err := hb.Env.ScanSealedCandidates("A", "approved"); err != nil || len(dirs) != 0 {
		t.Fatalf("failed staged receipt became discoverable: %v err=%v", dirs, err)
	}
	if n := sealedReceiptCountAny(f); n != 0 {
		t.Fatalf("failed staged receipt reached sealed root: %d", n)
	}
	failedPath := filepath.Join(hb.Env.SealedRoot("A", "approved"), failedRun, failedCheck)
	if _, err := hb.Env.LocateCandidate("A", "approved", failedPath); err == nil {
		t.Fatal("failed staged receipt path accepted by reuse lookup")
	}
	if _, err := hb.Env.LocateCandidate("A", "approved", filepath.Join(hb.Env.StatePath(), "receipt-staging", stagedToken)); err == nil {
		t.Fatal("hidden staging path accepted by reuse lookup")
	}
	// Later run must not reuse the failed staged content; it executes fresh and
	// publishes only its own receipt.
	beforeLocal := len(f.localObservations())
	next := f.check("A", CheckRequest{Mode: "full"})
	if next.Exit != 0 || next.Status != "pass" || len(next.Items) != 1 || next.Items[0].Source != "executed" {
		t.Fatalf("later run should execute fresh, not adopt failed staged result: %+v", next.Items)
	}
	if len(f.localObservations()) <= beforeLocal {
		t.Fatal("later run did not execute local tool")
	}
	if got := sealedReceiptCountAny(f); got != 1 {
		t.Fatalf("later run should publish exactly one new receipt, got %d", got)
	}
	if next.Run == failedRun {
		t.Fatal("fresh run unexpectedly reused failed run id")
	}
	assertOutputNoMarker(t, out, marker)
}

func TestRemoteScanStagedRecheckAndDegradedIncrementalRefs(t *testing.T) {
	t.Run("staged recheck ignores pre-start HEAD move only", func(t *testing.T) {
		f, s1, state, root, marker := setupGitRemoteScenario(t)
		initAppGitRepo(t, root)
		remoteWriteFile(t, filepath.Join(root, "src", "main.txt"), "staged for recheck\n", 0o644)
		appGit(t, root, "add", "src/main.txt")
		first := f.check("A", CheckRequest{Mode: "staged", RemoteScan: true, RemoteTimeout: 20 * time.Second})
		if first.Exit != 0 || first.Status != "pass" || first.RemoteRun == nil || first.RemoteRun.Gate == nil || *first.RemoteRun.Gate != "OK" {
			t.Fatalf("initial staged run failed: %+v remoteRun=%+v", first, first.RemoteRun)
		}
		if countSealedReceipts(f) != 1 || remoteScannerScanCount(f) != 1 {
			t.Fatalf("initial staged run counts wrong: sealed=%d scans=%d", countSealedReceipts(f), remoteScannerScanCount(f))
		}
		headM := appGit(t, root, "rev-parse", "HEAD")
		// Move HEAD before recheck while keeping the same tree and index.
		movedN := appGitSameTreeCommit(t, root, headM, "pre-recheck staged head same tree")
		appGit(t, root, "update-ref", "HEAD", movedN)
		sealedBefore := countSealedReceipts(f)
		re2 := f.check("A", CheckRequest{RecheckRun: first.Run, RemoteScan: true, RemoteTimeout: 20 * time.Second})
		if re2.Exit != 0 || re2.Status != "pass" || re2.RemoteRun == nil || re2.RemoteRun.Gate == nil || *re2.RemoteRun.Gate != "OK" {
			t.Fatalf("staged recheck after pre-start HEAD move must not false-drift: %+v remoteRun=%+v", re2, re2.RemoteRun)
		}
		if containsStr(re2.Reasons, "input_changed") {
			t.Fatalf("staged recheck falsely reported input_changed: %+v", re2)
		}
		sealedAfterPre := countSealedReceipts(f)
		if sealedAfterPre < sealedBefore || sealedAfterPre > sealedBefore+1 {
			t.Fatalf("unexpected sealed receipts after pre-move recheck: before=%d after=%d", sealedBefore, sealedAfterPre)
		}
		// Move HEAD again while the recheck is waiting on the gate.
		s1.clear()
		out := runModeWithRefMutation(t, f, state, CheckRequest{RecheckRun: first.Run, RemoteScan: true, RemoteTimeout: 20 * time.Second}, func() {
			movedP := appGitSameTreeCommit(t, root, movedN, "during staged recheck same tree")
			appGit(t, root, "update-ref", "HEAD", movedP)
		})
		assertRefDriftResult(t, out, f, s1, sealedAfterPre, 3, marker)
	})

	t.Run("degraded full incremental detects target becoming resolvable", func(t *testing.T) {
		f, s1, state, root, marker := setupGitRemoteScenario(t)
		cfgPath := filepath.Join(root, ".xmochi", "project.json")
		raw, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		var cfg map[string]any
		if err := json.Unmarshal(raw, &cfg); err != nil {
			t.Fatal(err)
		}
		cfg["target"] = "refs/heads/later-target"
		b, _ := json.MarshalIndent(cfg, "", "  ")
		remoteWriteFile(t, cfgPath, string(b)+"\n", 0o644)
		initAppGitRepo(t, root)
		out := runModeWithRefMutation(t, f, state, CheckRequest{Mode: "incremental", RemoteScan: true}, func() {
			head := appGit(t, root, "rev-parse", "HEAD")
			appGit(t, root, "update-ref", "refs/heads/later-target", head)
		})
		assertRefDriftResult(t, out, f, s1, 0, 1, marker)
	})
}
