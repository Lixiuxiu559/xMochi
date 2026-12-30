package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

type sonarFirstFixture struct {
	f          *remoteFixture
	s1         *mockReceiver
	state      *mockSonarState
	root       string
	marker     string
	metricTool string
	covTool    string
}

func copyFixtureTool(t *testing.T, base, src, sub string) string {
	t.Helper()
	exe := "fixture"
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	dst := filepath.Join(base, sub, exe)
	remoteCopyExecutable(t, src, dst)
	return dst
}

func writeFixtureConfigFile(t *testing.T, tool string, cfg remoteFixtureConfig) {
	t.Helper()
	b, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	remoteWriteFile(t, filepath.Join(filepath.Dir(tool), "fixture.json"), string(b), 0o600)
}

func workspaceFiles(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.Walk(root, func(p string, info os.FileInfo, werr error) error {
		if werr != nil {
			return werr
		}
		if info.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return rerr
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func metricLocalReport(t *testing.T, root, analysis, rule, version, tool string, value float64, unit string) string {
	t.Helper()
	// A projectMetric item declares no file scope; its local fallback report
	// also makes no per-file coverage claim.
	covered := []string{}
	doc := map[string]any{
		"schema": 1, "complete": true, "analysis": analysis, "rule": rule, "version": version,
		"tool": tool, "environment": []string{}, "covered": covered,
		"tests": nil, "total": 0, "findings": []any{},
		"metrics": []any{map[string]any{"name": "lineCoverage", "value": value, "unit": unit, "source": "local"}},
	}
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func simpleCleanReport(covered []string, analysis, rule, version, tool string) string {
	doc := map[string]any{
		"schema": 1, "complete": true, "analysis": analysis, "rule": rule, "version": version,
		"tool": tool, "environment": []string{}, "covered": covered,
		"tests": nil, "total": 0, "findings": []any{}, "metrics": []any{},
	}
	b, _ := json.Marshal(doc)
	return string(b)
}

func writeSonarFirstProject(t *testing.T, f *remoteFixture, opts map[string]bool) (string, string, string) {
	t.Helper()
	root := f.addProject("A", false)
	metricTool := copyFixtureTool(t, f.base, f.localTool, "metric-tool")
	covTool := copyFixtureTool(t, f.base, f.localTool, "cov-tool")
	if opts["coverageStale"] {
		remoteWriteFile(t, filepath.Join(root, "coverage.xml"), "<coverage>stale-workspace</coverage>\n", 0o644)
	}
	writeFixtureConfigFile(t, metricTool, remoteFixtureConfig{
		LocalReport:     metricLocalReport(t, root, "Java", "cov", "1", "metric@1", 82.5, "%"),
		LocalObserveDir: f.localObserveDir,
	})
	writeFixtureConfigFile(t, covTool, remoteFixtureConfig{
		LocalReport:          simpleCleanReport([]string{"src/main.txt"}, "Java", "cov", "1", "cov@1"),
		LocalObserveDir:      f.localObserveDir,
		WriteArtifactName:    "coverage.xml",
		WriteArtifactContent: "<coverage>current-run</coverage>\n",
	})
	checks := []any{
		map[string]any{
			"id": "local", "module": "root", "analysis": "Java", "rule": "local", "version": "1",
			"source": "rules/rule.md", "required": true, "scope": []string{"src/main.txt"},
			"argv": []string{f.localTool, "--json"}, "report": "json-v1",
			"tests": false, "findingExits": []int{1}, "severity": "error", "timeoutSeconds": 30,
		},
	}
	if opts["metric"] {
		checks = append(checks, map[string]any{
			"id": "metric", "module": "root", "analysis": "Java", "rule": "cov", "version": "1",
			"required": true, "scope": []string{}, "projectMetric": true,
			"argv": []string{metricTool, "--metric"}, "report": "json-v1",
			"tests": false, "findingExits": []int{}, "severity": "error", "timeoutSeconds": 30,
			"metrics": []any{map[string]any{"name": "lineCoverage", "required": true, "unit": "%", "op": "gte", "limit": "80"}},
		})
	}
	if opts["coverage"] {
		checks = append(checks, map[string]any{
			"id": "cov", "module": "root", "analysis": "Java", "rule": "cov", "version": "1",
			"required": true, "scope": []string{"src/main.txt"},
			"argv": []string{covTool, "--cov"}, "report": "json-v1",
			"tests": false, "findingExits": []int{}, "severity": "error", "timeoutSeconds": 30,
			"attachments": []any{map[string]any{"kind": "coverage", "name": "coverage.xml"}},
		})
	}
	cfg := map[string]any{
		"schema": 1, "project": "A", "target": nil,
		"modules": []any{map[string]any{"id": "root", "root": ".", "dependsOn": []string{}}},
		"checks":  checks,
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	remoteWriteFile(t, filepath.Join(root, ".xmochi", "project.json"), string(b)+"\n", 0o644)

	trustChecks := map[string]any{
		"local": map[string]any{
			"argv": []string{f.localTool, "--json"}, "tool": "local@1", "adapter": "json@1",
			"ruleDigest": core.DigestBytes([]byte("rule-v1\n")), "environment": map[string]string{"Go": "1.26.6"}, "dependencies": map[string]string{},
		},
	}
	if opts["metric"] {
		trustChecks["metric"] = map[string]any{
			"argv": []string{metricTool, "--metric"}, "tool": "metric@1", "adapter": "json@1",
			"ruleDigest": strings.Repeat("b", 64), "environment": map[string]string{}, "dependencies": map[string]string{},
		}
	}
	if opts["coverage"] {
		trustChecks["cov"] = map[string]any{
			"argv": []string{covTool, "--cov"}, "tool": "cov@1", "adapter": "json@1",
			"ruleDigest": strings.Repeat("c", 64), "environment": map[string]string{}, "dependencies": map[string]string{},
			"attachments": []any{map[string]any{"kind": "coverage", "name": "coverage.xml"}},
		}
	}
	trustDoc := map[string]any{
		"schema": 1,
		"projects": map[string]any{
			"A": map[string]any{"root": root, "profile": "p1", "producer": "approved", "checks": trustChecks},
		},
	}
	tb, _ := json.MarshalIndent(trustDoc, "", "  ")
	remoteWriteFile(t, filepath.Join(f.state, "trust.json"), string(tb)+"\n", 0o600)
	reg := map[string]any{
		"schema": 1, "project": "A", "producer": "approved", "generation": 1,
		"enabled": true, "checks": []string{"local", "metric", "cov"}, "profile": "p1",
		"maxAgeSeconds": 3600, "revokedRuns": []string{},
	}
	rb, _ := json.MarshalIndent(reg, "", "  ")
	remoteWriteFile(t, filepath.Join(f.state, "registry", "A", "approved.json"), string(rb)+"\n", 0o600)
	f.remoteRequired["A"] = false
	return root, metricTool, covTool
}

func setupSonarFirst(t *testing.T, opts map[string]bool) *sonarFirstFixture {
	t.Helper()
	f := newRemoteFixture(t)
	root, metricTool, covTool := writeSonarFirstProject(t, f, opts)
	s1 := newMockReceiver(t, "/sonar")
	state := newMockSonarState("/sonar")
	s1.setHandler(state.handler(s1))
	setRemoteTestRoots(t, s1)
	const marker = "SYNTH_MARKER_SONAR_FIRST_545_A1"
	f.trustService("s1", s1.srv.URL, "/sonar")
	f.bind("A", "s1", "a")
	f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, marker)
	state.addKey("a")
	state.addTask("autoTask", mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", AnalysisID: "analysisAuto"})
	state.addGate("analysisAuto", "OK")
	state.setGateDetails("analysisAuto", map[string]any{
		"ignoredConditions": false,
		"conditions": []any{map[string]any{
			"status": "OK", "metricKey": "line_coverage", "comparator": "LT",
			"errorThreshold": "80", "actualValue": "82.5",
		}},
	})
	f.setScannerConfig(remoteFixtureConfig{ReportTaskID: "autoTask"})
	return &sonarFirstFixture{f: f, s1: s1, state: state, root: root, marker: marker, metricTool: metricTool, covTool: covTool}
}

func authorizeAuto(t *testing.T, f *remoteFixture, scanner string) map[string]any {
	t.Helper()
	out := f.appFor("A").RunSonar("authorize", []string{scanner}, "ra")
	if out["exit"] != 0 {
		t.Fatalf("authorize failed: %+v", out)
	}
	return out
}

func unauthorizeAuto(t *testing.T, f *remoteFixture) map[string]any {
	t.Helper()
	out := f.appFor("A").RunSonar("unauthorize", nil, "ru")
	if out["exit"] != 0 {
		t.Fatalf("unauthorize failed: %+v", out)
	}
	return out
}

func mapCheck(t *testing.T, f *remoteFixture, check, metricKey, unit string) map[string]any {
	t.Helper()
	out := f.appFor("A").RunSonar("map", []string{check, metricKey, unit}, "rm")
	if out["exit"] != 0 {
		t.Fatalf("map failed: %+v", out)
	}
	return out
}

func countLocalInvocation(f *remoteFixture, needle string) int {
	n := 0
	for _, doc := range f.localObservations() {
		if strings.Contains(fmt.Sprint(doc["args"]), needle) {
			n++
		}
	}
	return n
}

func scannerInvocationCounts(f *remoteFixture) (int, int) {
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

func assertZeroRemoteActivity(t *testing.T, f *remoteFixture, s1 *mockReceiver, hb *hookBackend) {
	t.Helper()
	if len(f.scannerObservations()) != 0 {
		t.Fatalf("unauthorized auto path probed scanner: %d", len(f.scannerObservations()))
	}
	if len(s1.requests()) != 0 {
		t.Fatalf("unauthorized auto path made network requests: %+v", s1.requests())
	}
	if hb != nil {
		rc, rr, _, _ := hb.counts()
		if rc != 0 || rr != 0 {
			t.Fatalf("unauthorized auto path read credentials: cred=%d ref=%d", rc, rr)
		}
	}
}

func TestSonarFirstAutoAuthorizationBoundaryAndSelection(t *testing.T) {
	t.Run("unconfigured or legacy binding only keeps local zero remote", func(t *testing.T) {
		sf := setupSonarFirst(t, map[string]bool{})
		hb := newHookBackend(sf.f, "A")
		out := New(hb).RunCheck(CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
		if out.Exit != 0 || out.Status != "pass" || out.RemoteRun != nil {
			t.Fatalf("unconfigured ordinary check wrong: %+v remoteRun=%+v", out, out.RemoteRun)
		}
		if countLocalInvocation(sf.f, "--json") != 1 {
			t.Fatalf("local check did not run once: %+v", sf.f.localObservations())
		}
		assertZeroRemoteActivity(t, sf.f, sf.s1, hb)
		if countSealedReceipts(sf.f) != 1 {
			t.Fatalf("local receipt not sealed: %d", countSealedReceipts(sf.f))
		}
	})

	t.Run("authorize output declares target scanner and upload meaning", func(t *testing.T) {
		sf := setupSonarFirst(t, map[string]bool{})
		res := authorizeAuto(t, sf.f, sf.f.scannerTool)
		auth := res["authorization"].(map[string]any)
		if auth["project"] != "A" || auth["service"] != "s1" || auth["key"] != "a" || auth["enabled"] != true ||
			auth["scanner"] != sf.f.scannerTool || auth["revision"] != 1 {
			t.Fatalf("authorize output wrong: %+v", res)
		}
		nc := res["normalCheck"].(map[string]any)
		if nc["uploads"] != true || nc["maxUploadsPerCheck"] != 1 || !strings.Contains(fmt.Sprint(nc["meaning"]), "上传") {
			t.Fatalf("authorize upload meaning missing: %+v", nc)
		}
		raw, _ := json.Marshal(res)
		if strings.Contains(string(raw), sf.marker) {
			t.Fatalf("authorize output leaked credential marker")
		}
		st := sf.f.appFor("A").RunSonar("status", nil, "rs")
		auto := st["auto"].(map[string]any)
		if auto["configured"] != true || auto["enabled"] != true || auto["valid"] != true {
			t.Fatalf("status auto state wrong: %+v", auto)
		}
	})

	t.Run("authorization mismatch falls back local with zero remote", func(t *testing.T) {
		cases := []struct {
			name   string
			mutate func(sf *sonarFirstFixture)
		}{
			{"scanner replaced", func(sf *sonarFirstFixture) {
				remoteWriteFile(t, sf.f.scannerTool, "different scanner bytes", 0o755)
			}},
			{"binding rebound", func(sf *sonarFirstFixture) {
				sf.f.bind("A", "s1", "a") // revision increments, target same
			}},
			{"trust revised", func(sf *sonarFirstFixture) {
				sf.f.trustService("s1", sf.s1.srv.URL, "/sonar")
			}},
			{"authorization revoked", func(sf *sonarFirstFixture) {
				unauthorizeAuto(t, sf.f)
			}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				sf := setupSonarFirst(t, map[string]bool{})
				authorizeAuto(t, sf.f, sf.f.scannerTool)
				clearObservationDir(t, sf.f.scanObserveDir)
				sf.s1.clear()
				clearObservationDir(t, sf.f.localObserveDir)
				tc.mutate(sf)
				hb := newHookBackend(sf.f, "A")
				out := New(hb).RunCheck(CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
				if out.Exit != 0 || out.Status != "pass" || out.RemoteRun != nil {
					t.Fatalf("mismatched authorization should be pure local: %+v remoteRun=%+v", out, out.RemoteRun)
				}
				if countLocalInvocation(sf.f, "--json") != 1 {
					t.Fatalf("local check did not run")
				}
				assertZeroRemoteActivity(t, sf.f, sf.s1, hb)
			})
		}
	})

	t.Run("auto positive uploads exactly once and explicit plus auto does not double upload", func(t *testing.T) {
		sf := setupSonarFirst(t, map[string]bool{})
		authorizeAuto(t, sf.f, sf.f.scannerTool)
		hb := newHookBackend(sf.f, "A")
		out := New(hb).RunCheck(CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
		if out.Exit != 0 || out.Status != "pass" || out.RemoteRun == nil || out.RemoteRun.State != remoteKindOK || out.RemoteRun.Gate == nil || *out.RemoteRun.Gate != "OK" {
			t.Fatalf("auto positive result wrong: %+v remoteRun=%+v", out, out.RemoteRun)
		}
		v, s := scannerInvocationCounts(sf.f)
		rc, ref, _, _ := hb.counts()
		if v != 1 || s != 1 || rc != 1 || ref < 1 {
			t.Fatalf("auto positive counts wrong: version=%d scan=%d cred=%d ref=%d", v, s, rc, ref)
		}
		if sf.s1.countPath("/api/system/status") != 1 || sf.s1.countPath("/api/components/show") != 1 ||
			sf.s1.countPath("/api/ce/task") != 1 || sf.s1.countPath("/api/qualitygates/project_status") != 1 {
			t.Fatalf("auto positive request counts wrong: %+v", sf.s1.requests())
		}
		if countLocalInvocation(sf.f, "--json") != 1 {
			t.Fatalf("local supplementary did not run once")
		}

		// Explicit --remote-scan on a project whose automatic authorization is
		// also valid must still upload at most once.
		clearObservationDir(t, sf.f.scanObserveDir)
		sf.s1.clear()
		clearObservationDir(t, sf.f.localObserveDir)
		out2 := sf.f.check("A", CheckRequest{Mode: "full", RemoteScan: true, Scanner: sf.f.scannerTool, RemoteTimeout: 5 * time.Second})
		if out2.Exit != 0 || out2.Status != "pass" || out2.RemoteRun == nil || out2.RemoteRun.State != remoteKindOK {
			t.Fatalf("explicit merge result wrong: %+v remoteRun=%+v", out2, out2.RemoteRun)
		}
		v, s = scannerInvocationCounts(sf.f)
		if v != 1 || s != 1 {
			t.Fatalf("explicit+auto must upload once: version=%d scan=%d", v, s)
		}
	})

	t.Run("revocation immediately disables auto and invalidates old auto receipts", func(t *testing.T) {
		sf := setupSonarFirst(t, map[string]bool{})
		authorizeAuto(t, sf.f, sf.f.scannerTool)
		first := sf.f.check("A", CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
		if first.Exit != 0 || first.RemoteRun == nil || first.RemoteRun.State != remoteKindOK || countSealedReceipts(sf.f) != 1 {
			t.Fatalf("first auto run failed: %+v sealed=%d", first, countSealedReceipts(sf.f))
		}
		sealedBefore := countSealedReceipts(sf.f)
		unauthorizeAuto(t, sf.f)
		clearObservationDir(t, sf.f.scanObserveDir)
		sf.s1.clear()
		clearObservationDir(t, sf.f.localObserveDir)
		hb := newHookBackend(sf.f, "A")
		second := New(hb).RunCheck(CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
		if second.Exit != 0 || second.Status != "pass" || second.RemoteRun != nil {
			t.Fatalf("post-revoke check must be local only: %+v remoteRun=%+v", second, second.RemoteRun)
		}
		if len(second.Items) != 1 || second.Items[0].Source != "executed" {
			t.Fatalf("old automatic receipt must not be reused after revocation: %+v", second.Items)
		}
		if countLocalInvocation(sf.f, "--json") != 1 {
			t.Fatalf("local tool did not re-execute after revoke")
		}
		assertZeroRemoteActivity(t, sf.f, sf.s1, hb)
		if countSealedReceipts(sf.f) != sealedBefore+1 {
			t.Fatalf("fresh local receipt should be published once: before=%d after=%d", sealedBefore, countSealedReceipts(sf.f))
		}
		// Explicit --remote-scan remains available after automatic revocation.
		clearObservationDir(t, sf.f.scanObserveDir)
		sf.s1.clear()
		clearObservationDir(t, sf.f.localObserveDir)
		exp := sf.f.check("A", CheckRequest{Mode: "full", RemoteScan: true, Scanner: sf.f.scannerTool, RemoteTimeout: 5 * time.Second})
		if exp.Exit != 0 || exp.RemoteRun == nil || exp.RemoteRun.State != remoteKindOK {
			t.Fatalf("explicit entry must still work after unauthorize: %+v remoteRun=%+v", exp, exp.RemoteRun)
		}
		_, scans := scannerInvocationCounts(sf.f)
		if scans != 1 {
			t.Fatalf("explicit path after revoke should scan once: %d", scans)
		}
	})

	t.Run("recheck uses current authorization only", func(t *testing.T) {
		sf := setupSonarFirst(t, map[string]bool{})
		authorizeAuto(t, sf.f, sf.f.scannerTool)
		first := sf.f.check("A", CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
		if first.Exit != 0 || first.RemoteRun == nil || first.RemoteRun.State != remoteKindOK {
			t.Fatalf("initial run failed: %+v", first)
		}
		// Current authorization valid -> recheck auto scans once.
		clearObservationDir(t, sf.f.scanObserveDir)
		sf.s1.clear()
		clearObservationDir(t, sf.f.localObserveDir)
		re1 := sf.f.check("A", CheckRequest{RecheckRun: first.Run, RemoteTimeout: 5 * time.Second})
		if re1.Exit != 0 || re1.RemoteRun == nil || re1.RemoteRun.State != remoteKindOK {
			t.Fatalf("authorized recheck should scan automatically: %+v remoteRun=%+v", re1, re1.RemoteRun)
		}
		v, s := scannerInvocationCounts(sf.f)
		if v != 1 || s != 1 {
			t.Fatalf("recheck scanner counts wrong: v=%d s=%d", v, s)
		}
		// Revoke then recheck: no inherited permission or old gate.
		unauthorizeAuto(t, sf.f)
		clearObservationDir(t, sf.f.scanObserveDir)
		sf.s1.clear()
		clearObservationDir(t, sf.f.localObserveDir)
		re2 := sf.f.check("A", CheckRequest{RecheckRun: first.Run, RemoteTimeout: 5 * time.Second})
		if re2.Exit != 0 || re2.RemoteRun != nil {
			t.Fatalf("revoked recheck must be local only: %+v remoteRun=%+v", re2, re2.RemoteRun)
		}
		if len(re2.Items) != 1 || re2.Items[0].Source != "executed" {
			t.Fatalf("revoked recheck must not inherit old auto permission or receipt: %+v", re2.Items)
		}
		if len(sf.f.scannerObservations()) != 0 || len(sf.s1.requests()) != 0 {
			t.Fatalf("revoked recheck touched remote")
		}
	})
}

func TestSonarFirstSelectedCannotBypassRequired(t *testing.T) {
	if remoteStateAllowsScan(core.RemoteStatus{State: "selected", Reasons: []string{}}) {
		t.Fatal("offline selected state must not authorize scanning")
	}
	// remoteRequired with no remote evidence must remain incomplete/2 even when
	// a local check passes; set up an unbound project with remoteRequired.
	sf := setupSonarFirst(t, map[string]bool{})
	cfgPath := filepath.Join(sf.root, ".xmochi", "project.json")
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	checks := cfg["checks"].([]any)
	checks[0].(map[string]any)["remoteRequired"] = true
	b, _ := json.MarshalIndent(cfg, "", "  ")
	remoteWriteFile(t, cfgPath, string(b)+"\n", 0o644)
	out := sf.f.check("A", CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
	if out.Exit != 2 || out.Status != "incomplete" || !containsStr(out.Reasons, "remote_required") {
		t.Fatalf("remoteRequired without evidence must block: %+v", out)
	}
	if len(out.Items) != 1 || out.Items[0].State != "clean" {
		t.Fatalf("local item should still be preserved: %+v", out.Items)
	}
}

func TestSonarFirstEquivalencePositiveAndNegativeControls(t *testing.T) {
	t.Run("positive mapped single metric skips local while custom local runs", func(t *testing.T) {
		sf := setupSonarFirst(t, map[string]bool{"metric": true})
		authorizeAuto(t, sf.f, sf.f.scannerTool)
		mapCheck(t, sf.f, "metric", "line_coverage", "%")
		hb := newHookBackend(sf.f, "A")
		out := New(hb).RunCheck(CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
		if out.Exit != 0 || out.Status != "pass" {
			t.Fatalf("mapped positive result wrong: %+v", out)
		}
		var metricItem, localItem *core.Item
		for i := range out.Items {
			switch out.Items[i].ID {
			case "metric":
				metricItem = &out.Items[i]
			case "local":
				localItem = &out.Items[i]
			}
		}
		if metricItem == nil || localItem == nil {
			t.Fatalf("items missing: %+v", out.Items)
		}
		if metricItem.Source != "sonar" || metricItem.State != "clean" || len(metricItem.Metrics) != 1 ||
			metricItem.Metrics[0].Value == nil || *metricItem.Metrics[0].Value != 82.5 || metricItem.Metrics[0].Source == nil ||
			*metricItem.Metrics[0].Source != "sonar:line_coverage" || len(metricItem.Covered) != 0 || len(metricItem.Expected) != 0 {
			t.Fatalf("mapped item evidence wrong (must not claim file coverage): %+v", *metricItem)
		}
		if localItem.Source != "executed" || localItem.State != "clean" {
			t.Fatalf("local supplementary result wrong: %+v", *localItem)
		}
		if countLocalInvocation(sf.f, "--metric") != 0 || countLocalInvocation(sf.f, "--json") != 1 {
			t.Fatalf("local invocation counts wrong: metric=%d local=%d", countLocalInvocation(sf.f, "--metric"), countLocalInvocation(sf.f, "--json"))
		}
		v, s := scannerInvocationCounts(sf.f)
		if v != 1 || s != 1 {
			t.Fatalf("scanner counts wrong: version=%d scan=%d", v, s)
		}
		if sf.s1.countPath("/api/qualitygates/project_status") != 1 || sf.s1.countPath("/api/ce/task") != 1 {
			t.Fatalf("task/gate request counts wrong: %+v", sf.s1.requests())
		}
		raw, _ := json.Marshal(out)
		if strings.Contains(string(raw), sf.marker) {
			t.Fatalf("output leaked credential marker")
		}
	})

	negative := []struct {
		name        string
		setup       func(t *testing.T, sf *sonarFirstFixture)
		wantExit    int
		wantMetric  int
		wantSource  string
		wantState   string
		wantReasons []string
	}{
		{
			name: "no mapping order by gate OK still executes local",
			setup: func(t *testing.T, sf *sonarFirstFixture) {
				authorizeAuto(t, sf.f, sf.f.scannerTool)
			},
			wantExit: 0, wantMetric: 1, wantSource: "executed", wantState: "clean",
		},
		{
			name: "mapping but threshold mismatch executes local",
			setup: func(t *testing.T, sf *sonarFirstFixture) {
				authorizeAuto(t, sf.f, sf.f.scannerTool)
				mapCheck(t, sf.f, "metric", "line_coverage", "%")
				sf.state.setGateDetails("analysisAuto", map[string]any{
					"ignoredConditions": false,
					"conditions": []any{map[string]any{
						"status": "OK", "metricKey": "line_coverage", "comparator": "LT",
						"errorThreshold": "70", "actualValue": "82.5",
					}},
				})
			},
			wantExit: 0, wantMetric: 1, wantSource: "executed", wantState: "clean",
		},
		{
			name: "mapping but wrong metric key executes local",
			setup: func(t *testing.T, sf *sonarFirstFixture) {
				authorizeAuto(t, sf.f, sf.f.scannerTool)
				mapCheck(t, sf.f, "metric", "line_coverage", "%")
				sf.state.setGateDetails("analysisAuto", map[string]any{
					"ignoredConditions": false,
					"conditions": []any{map[string]any{
						"status": "OK", "metricKey": "coverage", "comparator": "LT",
						"errorThreshold": "80", "actualValue": "82.5",
					}},
				})
			},
			wantExit: 0, wantMetric: 1, wantSource: "executed", wantState: "clean",
		},
		{
			name: "mapping but ignored condition executes local",
			setup: func(t *testing.T, sf *sonarFirstFixture) {
				authorizeAuto(t, sf.f, sf.f.scannerTool)
				mapCheck(t, sf.f, "metric", "line_coverage", "%")
				sf.state.setGateDetails("analysisAuto", map[string]any{
					"ignoredConditions": true,
					"conditions": []any{map[string]any{
						"status": "OK", "metricKey": "line_coverage", "comparator": "LT",
						"errorThreshold": "80", "actualValue": "82.5",
					}},
				})
			},
			wantExit: 0, wantMetric: 1, wantSource: "executed", wantState: "clean",
		},
		{
			name: "mapping but missing conditions executes local",
			setup: func(t *testing.T, sf *sonarFirstFixture) {
				authorizeAuto(t, sf.f, sf.f.scannerTool)
				mapCheck(t, sf.f, "metric", "line_coverage", "%")
				sf.state.setGateDetails("analysisAuto", nil)
			},
			wantExit: 0, wantMetric: 1, wantSource: "executed", wantState: "clean",
		},
		{
			name: "mapping but comparison direction inconsistent executes local",
			setup: func(t *testing.T, sf *sonarFirstFixture) {
				authorizeAuto(t, sf.f, sf.f.scannerTool)
				mapCheck(t, sf.f, "metric", "line_coverage", "%")
				sf.state.setGateDetails("analysisAuto", map[string]any{
					"ignoredConditions": false,
					"conditions": []any{map[string]any{
						"status": "OK", "metricKey": "line_coverage", "comparator": "GT",
						"errorThreshold": "80", "actualValue": "82.5",
					}},
				})
			},
			wantExit: 0, wantMetric: 1, wantSource: "executed", wantState: "clean",
		},
		{
			name: "mapping removed executes local",
			setup: func(t *testing.T, sf *sonarFirstFixture) {
				authorizeAuto(t, sf.f, sf.f.scannerTool)
				mapCheck(t, sf.f, "metric", "line_coverage", "%")
				un := sf.f.appFor("A").RunSonar("unmap", []string{"metric"}, "rmu")
				if un["exit"] != 0 {
					t.Fatalf("unmap failed: %+v", un)
				}
			},
			wantExit: 0, wantMetric: 1, wantSource: "executed", wantState: "clean",
		},
		{
			name: "mapped condition ERROR violates even though local clean",
			setup: func(t *testing.T, sf *sonarFirstFixture) {
				authorizeAuto(t, sf.f, sf.f.scannerTool)
				mapCheck(t, sf.f, "metric", "line_coverage", "%")
				sf.state.addGate("analysisAuto", "ERROR")
				sf.state.setGateDetails("analysisAuto", map[string]any{
					"ignoredConditions": false,
					"conditions": []any{map[string]any{
						"status": "ERROR", "metricKey": "line_coverage", "comparator": "LT",
						"errorThreshold": "80", "actualValue": "75.5",
					}},
				})
			},
			wantExit: 1, wantMetric: 0, wantSource: "sonar", wantState: "findings",
			wantReasons: []string{"threshold_failed", "remote_gate_failed"},
		},
		{
			name: "overall gate ERROR cannot be offset by mapped condition OK",
			setup: func(t *testing.T, sf *sonarFirstFixture) {
				authorizeAuto(t, sf.f, sf.f.scannerTool)
				mapCheck(t, sf.f, "metric", "line_coverage", "%")
				sf.state.addGate("analysisAuto", "ERROR")
			},
			wantExit: 1, wantMetric: 0, wantSource: "sonar", wantState: "clean",
			wantReasons: []string{"remote_gate_failed"},
		},
	}
	for _, tc := range negative {
		t.Run(tc.name, func(t *testing.T) {
			sf := setupSonarFirst(t, map[string]bool{"metric": true})
			tc.setup(t, sf)
			clearObservationDir(t, sf.f.localObserveDir)
			out := sf.f.check("A", CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
			if out.Exit != tc.wantExit {
				t.Fatalf("exit = %d, want %d: %+v", out.Exit, tc.wantExit, out)
			}
			var metricItem *core.Item
			for i := range out.Items {
				if out.Items[i].ID == "metric" {
					metricItem = &out.Items[i]
				}
			}
			if metricItem == nil {
				t.Fatalf("metric item missing: %+v", out.Items)
			}
			if countLocalInvocation(sf.f, "--metric") != tc.wantMetric {
				t.Fatalf("metric local calls = %d, want %d", countLocalInvocation(sf.f, "--metric"), tc.wantMetric)
			}
			if metricItem.Source != tc.wantSource || metricItem.State != tc.wantState {
				t.Fatalf("metric item source/state = %s/%s, want %s/%s: %+v", metricItem.Source, metricItem.State, tc.wantSource, tc.wantState, *metricItem)
			}
			for _, r := range tc.wantReasons {
				assertReasonsContain(t, out.Reasons, r)
			}
		})
	}

	t.Run("mapped dedup holds across recheck of the same automatic run", func(t *testing.T) {
		sf := setupSonarFirst(t, map[string]bool{"metric": true})
		authorizeAuto(t, sf.f, sf.f.scannerTool)
		mapCheck(t, sf.f, "metric", "line_coverage", "%")
		first := sf.f.check("A", CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
		if first.Exit != 0 || first.RemoteRun == nil || first.RemoteRun.State != remoteKindOK {
			t.Fatalf("initial mapped run failed: %+v", first)
		}
		sealed := countSealedReceipts(sf.f)
		clearObservationDir(t, sf.f.localObserveDir)
		clearObservationDir(t, sf.f.scanObserveDir)
		sf.s1.clear()
		re := sf.f.check("A", CheckRequest{RecheckRun: first.Run, RemoteTimeout: 5 * time.Second})
		if re.Exit != 0 || re.Status != "pass" || re.RemoteRun == nil || re.RemoteRun.State != remoteKindOK {
			t.Fatalf("mapped recheck failed: %+v remoteRun=%+v", re, re.RemoteRun)
		}
		if countLocalInvocation(sf.f, "--metric") != 0 || countLocalInvocation(sf.f, "--json") != 0 {
			t.Fatalf("mapped recheck must not re-execute local items: metric=%d local=%d", countLocalInvocation(sf.f, "--metric"), countLocalInvocation(sf.f, "--json"))
		}
		if countSealedReceipts(sf.f) != sealed {
			t.Fatalf("mapped recheck changed sealed receipt count: before=%d after=%d", sealed, countSealedReceipts(sf.f))
		}
		v, scans := scannerInvocationCounts(sf.f)
		if v != 1 || scans != 1 || sf.s1.countPath("/api/qualitygates/project_status") != 1 {
			t.Fatalf("mapped recheck upload counts wrong: v=%d scans=%d gate=%d", v, scans, sf.s1.countPath("/api/qualitygates/project_status"))
		}
		for _, it := range re.Items {
			if it.ID == "metric" && it.Source != "sonar" {
				t.Fatalf("mapped recheck item not from sonar evidence: %+v", it)
			}
		}
	})

	t.Run("ineligible shapes cannot be mapped", func(t *testing.T) {
		sf := setupSonarFirst(t, map[string]bool{"metric": true, "coverage": true})
		authorizeAuto(t, sf.f, sf.f.scannerTool)
		for _, checkID := range []string{"local", "cov"} {
			out := sf.f.appFor("A").RunSonar("map", []string{checkID, "line_coverage", "%"}, "rbad")
			if out["exit"] != 2 {
				t.Fatalf("ineligible check %s should be rejected: %+v", checkID, out)
			}
		}
		for _, key := range []string{"new_bugs", "line_coverage", "LineCoverage", ""} {
			out := sf.f.appFor("A").RunSonar("map", []string{"metric", key, "%"}, "rbadkey")
			wantExit := 2
			if key == "line_coverage" {
				wantExit = 0
			}
			if out["exit"] != wantExit {
				t.Fatalf("metric key %q exit=%v want %d: %+v", key, out["exit"], wantExit, out)
			}
		}
		// A file-scoped metric check is not a projectMetric item and must not
		// be eligible for substitution even if its metric looks equivalent.
		cfgPath := filepath.Join(sf.root, ".xmochi", "project.json")
		raw, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		var cfg map[string]any
		if err := json.Unmarshal(raw, &cfg); err != nil {
			t.Fatal(err)
		}
		for _, x := range cfg["checks"].([]any) {
			m := x.(map[string]any)
			if m["id"] == "metric" {
				delete(m, "projectMetric")
				m["scope"] = []string{"."}
			}
		}
		b, _ := json.MarshalIndent(cfg, "", "  ")
		remoteWriteFile(t, cfgPath, string(b)+"\n", 0o644)
		if out := sf.f.appFor("A").RunSonar("map", []string{"metric", "line_coverage", "%"}, "rbafilescope"); out["exit"] != 2 {
			t.Fatalf("file-scoped metric check must not be mappable: %+v", out)
		}
	})
}

func TestSonarFirstCoverageHandoffSameSnapshot(t *testing.T) {
	sf := setupSonarFirst(t, map[string]bool{"coverage": true})
	authorizeAuto(t, sf.f, sf.f.scannerTool)
	// First run executes native coverage producer and uploads with its current
	// artifact, never the stale workspace file.
	first := sf.f.check("A", CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
	if first.Exit != 0 || first.RemoteRun == nil || first.RemoteRun.State != remoteKindOK {
		t.Fatalf("coverage first run failed: %+v remoteRun=%+v", first, first.RemoteRun)
	}
	assertCoverageHandoff := func(t *testing.T, wantCalls int) {
		t.Helper()
		found := false
		for _, doc := range sf.f.scannerObservations() {
			args := fmt.Sprint(doc["args"])
			if strings.Contains(args, "--version") {
				continue
			}
			if !strings.Contains(args, "-Dsonar.coverageReportPaths=") {
				continue
			}
			found = true
			exists, _ := doc["coverageExists"].([]any)
			contents, _ := doc["coverageContents"].([]any)
			if len(exists) != 1 || len(contents) != 1 || exists[0] != true || fmt.Sprint(contents[0]) != "<coverage>current-run</coverage>\n" {
				t.Fatalf("coverage handoff content wrong: exists=%v contents=%v", exists, contents)
			}
			if strings.Contains(fmt.Sprint(contents), "stale-workspace") {
				t.Fatalf("stale workspace coverage was handed to scanner")
			}
		}
		if !found {
			t.Fatalf("scanner did not receive coverageReportPaths property")
		}
		if got := countLocalInvocation(sf.f, "--cov"); got != wantCalls {
			t.Fatalf("coverage producer calls = %d, want %d", got, wantCalls)
		}
	}
	assertCoverageHandoff(t, 1)
	// Second run reuses the equivalent coverage receipt and still hands off
	// the verified artifact bound to this snapshot; the local producer is not
	// invoked again.
	clearObservationDir(t, sf.f.scanObserveDir)
	second := sf.f.check("A", CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
	if second.Exit != 0 || second.RemoteRun == nil || second.RemoteRun.State != remoteKindOK {
		t.Fatalf("coverage second run failed: %+v remoteRun=%+v", second, second.RemoteRun)
	}
	covItemOK := false
	for _, it := range second.Items {
		if it.ID == "cov" && it.Source == "reused" {
			covItemOK = true
		}
	}
	if !covItemOK {
		t.Fatalf("coverage producer was not reused: %+v", second.Items)
	}
	assertCoverageHandoff(t, 1)
}

func TestSonarFirstAutoRevokeAndDriftRejections(t *testing.T) {
	t.Run("revoke after materialization before launch has zero upload", func(t *testing.T) {
		sf := setupSonarFirst(t, map[string]bool{})
		authorizeAuto(t, sf.f, sf.f.scannerTool)
		hb := newHookBackend(sf.f, "A")
		triggered := false
		hb.onMaterialize = func(dest string) {
			if strings.Contains(filepath.ToSlash(dest), "/sonar-") && filepath.Base(dest) == "source" && !triggered {
				triggered = true
				if out := sf.f.appFor("A").RunSonar("unauthorize", nil, "ru-mid"); out["exit"] != 0 {
					t.Errorf("mid-run unauthorize failed: %+v", out)
				}
			}
		}
		out := New(hb).RunCheck(CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
		if !triggered {
			t.Fatal("materialize hook did not trigger")
		}
		if out.Exit != 2 || out.Status != "incomplete" || out.RemoteRun == nil || out.RemoteRun.State == remoteKindOK || out.RemoteRun.Gate != nil {
			t.Fatalf("pre-launch revoke must block remote: %+v remoteRun=%+v", out, out.RemoteRun)
		}
		assertReasonsContain(t, out.Reasons, "authorization_changed")
		_, scans := scannerInvocationCounts(sf.f)
		if scans != 0 {
			t.Fatalf("revoke before launch uploaded %d scans", scans)
		}
		if sf.s1.countPath("/api/ce/task") != 0 || sf.s1.countPath("/api/qualitygates/project_status") != 0 {
			t.Fatalf("revoke before launch queried task/gate: %+v", sf.s1.requests())
		}
		if countSealedReceipts(sf.f) != 0 {
			t.Fatalf("failed auto run should not publish receipts")
		}
	})

	t.Run("revoke during gate wait stops further sends and rejects receipts", func(t *testing.T) {
		sf := setupSonarFirst(t, map[string]bool{"metric": true})
		authorizeAuto(t, sf.f, sf.f.scannerTool)
		mapCheck(t, sf.f, "metric", "line_coverage", "%")
		entered := make(chan struct{})
		release := make(chan struct{})
		var once sync.Once
		sf.state.mu.Lock()
		sf.state.gateHandler = func(w http.ResponseWriter, r *http.Request, analysisID string) bool {
			if analysisID != "analysisAuto" {
				return false
			}
			once.Do(func() { close(entered) })
			select {
			case <-release:
				writeJSONResponse(w, 200, map[string]any{"projectStatus": map[string]any{
					"status": "OK", "ignoredConditions": false,
					"conditions": []any{map[string]any{"status": "OK", "metricKey": "line_coverage", "comparator": "LT", "errorThreshold": "80", "actualValue": "82.5"}},
				}})
			case <-r.Context().Done():
			}
			return true
		}
		sf.state.mu.Unlock()
		done := make(chan core.CheckOutput, 1)
		go func() { done <- sf.f.check("A", CheckRequest{Mode: "full", RemoteTimeout: 8 * time.Second}) }()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("gate wait did not start")
		}
		unauthorizeAuto(t, sf.f)
		close(release)
		var out core.CheckOutput
		select {
		case out = <-done:
		case <-time.After(8 * time.Second):
			t.Fatal("check did not finish after revoke")
		}
		if out.Exit != 2 || out.Status != "incomplete" || out.RemoteRun == nil || out.RemoteRun.State == remoteKindOK || out.RemoteRun.Gate != nil {
			t.Fatalf("revoke during wait must reject remote: %+v remoteRun=%+v", out, out.RemoteRun)
		}
		assertReasonsContain(t, out.Reasons, "authorization_changed")
		_, scans := scannerInvocationCounts(sf.f)
		if scans != 1 {
			t.Fatalf("revoke during wait must not resubmit: %d", scans)
		}
		if sf.s1.countPath("/api/qualitygates/project_status") != 1 {
			t.Fatalf("gate request count unexpected: %d", sf.s1.countPath("/api/qualitygates/project_status"))
		}
		if countSealedReceipts(sf.f) != 0 {
			t.Fatalf("revoked auto run sealed receipts")
		}
		// Local supplementary and formerly-mapped local item still execute and
		// remain observable, but no sonar-deduped item is accepted.
		metricItemOK := false
		for _, it := range out.Items {
			if it.ID == "metric" {
				if it.Source != "executed" || it.State != "clean" {
					t.Fatalf("mapped item should fall back to local after revoke: %+v", it)
				}
				metricItemOK = true
			}
		}
		if !metricItemOK {
			t.Fatalf("metric item missing: %+v", out.Items)
		}
		assertOutputNoMarker(t, out, sf.marker)
	})

	t.Run("mapping change during sealing invalidates dedup and staged receipts", func(t *testing.T) {
		sf := setupSonarFirst(t, map[string]bool{"metric": true})
		authorizeAuto(t, sf.f, sf.f.scannerTool)
		mapCheck(t, sf.f, "metric", "line_coverage", "%")
		hb := newHookBackend(sf.f, "A")
		mutated := false
		hb.onStage = func(token string, rc *core.Receipt) {
			if mutated {
				return
			}
			mutated = true
			out := sf.f.appFor("A").RunSonar("unmap", []string{"metric"}, "rm-mid")
			if out["exit"] != 0 {
				t.Errorf("mid-run unmap failed: %+v", out)
			}
		}
		out := New(hb).RunCheck(CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
		if !mutated {
			t.Fatal("stage hook did not trigger")
		}
		if out.Exit != 2 || out.Status != "incomplete" || out.RemoteRun == nil || out.RemoteRun.State == remoteKindOK || out.RemoteRun.Gate != nil {
			t.Fatalf("mapping change during sealing must fail: %+v remoteRun=%+v", out, out.RemoteRun)
		}
		assertReasonsContain(t, out.Reasons, "authorization_changed")
		if countSealedReceipts(sf.f) != 0 {
			t.Fatalf("mapping change left sealed receipts: %d", countSealedReceipts(sf.f))
		}
		var metricItem *core.Item
		for i := range out.Items {
			if out.Items[i].ID == "metric" {
				metricItem = &out.Items[i]
			}
		}
		if metricItem == nil || metricItem.State != "incomplete" || metricItem.Reason == nil || *metricItem.Reason != "authorization_changed" {
			t.Fatalf("dedup item should be rejected: %+v", metricItem)
		}
	})

	t.Run("workspace byte drift during auto gate wait rejects current evidence", func(t *testing.T) {
		sf := setupSonarFirst(t, map[string]bool{"metric": true})
		authorizeAuto(t, sf.f, sf.f.scannerTool)
		mapCheck(t, sf.f, "metric", "line_coverage", "%")
		hb := newHookBackend(sf.f, "A")
		_ = hb
		entered := make(chan struct{})
		release := make(chan struct{})
		var once sync.Once
		sf.state.mu.Lock()
		sf.state.gateHandler = func(w http.ResponseWriter, r *http.Request, analysisID string) bool {
			if analysisID != "analysisAuto" {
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
		sf.state.mu.Unlock()
		done := make(chan core.CheckOutput, 1)
		go func() { done <- sf.f.check("A", CheckRequest{Mode: "full", RemoteTimeout: 8 * time.Second}) }()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("gate wait did not start")
		}
		remoteWriteFile(t, filepath.Join(sf.root, "src", "main.txt"), "drifted during wait\n", 0o644)
		close(release)
		var out core.CheckOutput
		select {
		case out = <-done:
		case <-time.After(8 * time.Second):
			t.Fatal("check did not finish after drift")
		}
		if out.Exit != 2 || out.Status != "incomplete" || out.RemoteRun == nil || out.RemoteRun.State == remoteKindOK || out.RemoteRun.Gate != nil {
			t.Fatalf("drift must reject remote result: %+v remoteRun=%+v", out, out.RemoteRun)
		}
		assertReasonsContain(t, out.Reasons, "input_changed")
		if countSealedReceipts(sf.f) != 0 {
			t.Fatalf("drift sealed receipts: %d", countSealedReceipts(sf.f))
		}
		for _, it := range out.Items {
			if it.Source == "sonar" {
				t.Fatalf("drift retained sonar-deduped item: %+v", it)
			}
		}
	})
}

func TestSonarFirstAutoFailureCountsAndErrorOverrides(t *testing.T) {
	t.Run("missing credential zero upload and requests while local supplemental remains", func(t *testing.T) {
		sf := setupSonarFirst(t, map[string]bool{"metric": true})
		authorizeAuto(t, sf.f, sf.f.scannerTool)
		mapCheck(t, sf.f, "metric", "line_coverage", "%")
		sf.f.removeCredential("A", "s1", "a")
		hb := newHookBackend(sf.f, "A")
		out := New(hb).RunCheck(CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
		if out.Exit != 2 || out.Status != "incomplete" || out.RemoteRun == nil || out.RemoteRun.State == remoteKindOK || out.RemoteRun.Gate != nil {
			t.Fatalf("missing credential result wrong: %+v remoteRun=%+v", out, out.RemoteRun)
		}
		assertReasonsContain(t, out.Reasons, "credential_missing")
		if len(sf.f.scannerObservations()) != 0 || len(sf.s1.requests()) != 0 {
			t.Fatalf("missing credential performed scanner/network activity: scanner=%d reqs=%d", len(sf.f.scannerObservations()), len(sf.s1.requests()))
		}
		rc, _, _, _ := hb.counts()
		if rc != 1 {
			t.Fatalf("credential read count = %d, want 1", rc)
		}
		if countLocalInvocation(sf.f, "--metric") != 1 || countLocalInvocation(sf.f, "--json") != 1 {
			t.Fatalf("local fallback did not execute both checks")
		}
		for _, it := range out.Items {
			if it.State != "clean" {
				t.Fatalf("local results not preserved: %+v", out.Items)
			}
		}
	})

	t.Run("scanner start failure has zero upload and zero task or gate calls", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("shell start failure fixture is Unix-only")
		}
		sf := setupSonarFirst(t, map[string]bool{})
		authorizeAuto(t, sf.f, sf.f.scannerTool)
		direct := sf.f.scannerTool + ".broken"
		remoteCopyExecutable(t, sf.f.scannerTool, direct)
		remoteWriteFile(t, direct, "not a runnable scanner\n", 0o755)
		authorizeAuto(t, sf.f, direct)
		out := sf.f.check("A", CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
		if out.Exit != 2 || out.Status != "incomplete" || out.RemoteRun == nil || out.RemoteRun.Gate != nil {
			t.Fatalf("scanner start failure result wrong: %+v remoteRun=%+v", out, out.RemoteRun)
		}
		assertReasonsContain(t, out.Reasons, "scanner_start_failed")
		_, scans := scannerInvocationCounts(sf.f)
		if scans != 0 {
			t.Fatalf("scanner start failure scan count = %d", scans)
		}
		if sf.s1.countPath("/api/ce/task") != 0 || sf.s1.countPath("/api/qualitygates/project_status") != 0 {
			t.Fatalf("scanner failure called task/gate: %+v", sf.s1.requests())
		}
	})

	t.Run("old report only and report mismatch never yield gate", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			cfg  remoteFixtureConfig
			want string
		}{
			{"old report only", remoteFixtureConfig{ReportTaskID: "autoTask", ReportOldOnly: true}, "scanner_report_missing"},
			{"project mismatch", remoteFixtureConfig{ReportTaskID: "autoTask", ReportProjectKey: "other"}, "scanner_report_mismatch"},
		} {
			sf := setupSonarFirst(t, map[string]bool{})
			authorizeAuto(t, sf.f, sf.f.scannerTool)
			tc.cfg.ObserveDir = sf.f.scanObserveDir
			tc.cfg.VersionLine = "SonarScanner CLI 4.8.1.3023"
			sf.f.setScannerConfig(tc.cfg)
			out := sf.f.check("A", CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
			if out.Exit != 2 || out.RemoteRun == nil || out.RemoteRun.State == remoteKindOK || out.RemoteRun.Gate != nil {
				t.Fatalf("%s result wrong: %+v remoteRun=%+v", tc.name, out, out.RemoteRun)
			}
			assertReasonsContain(t, out.Reasons, tc.want)
			if sf.s1.countPath("/api/ce/task") != 0 || sf.s1.countPath("/api/qualitygates/project_status") != 0 {
				t.Fatalf("%s called task/gate", tc.name)
			}
		}
	})

	t.Run("failed CE and missing analysisId make zero gate calls", func(t *testing.T) {
		cases := []struct {
			name string
			spec mockTaskSpec
			want string
		}{
			{"failed CE", mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", Statuses: []string{"FAILED"}}, "task_failed"},
			{"missing analysisId", mockTaskSpec{ComponentKey: "a", SubmitLogin: "user-a", AnalysisID: "analysisAuto", OmitAnalysis: true}, "analysis_missing"},
		}
		for i, tc := range cases {
			sf := setupSonarFirst(t, map[string]bool{})
			authorizeAuto(t, sf.f, sf.f.scannerTool)
			sf.state.addTask(fmt.Sprintf("task%d", i), tc.spec)
			sf.f.setScannerConfig(remoteFixtureConfig{ObserveDir: sf.f.scanObserveDir, VersionLine: "SonarScanner CLI 4.8.1.3023", ReportTaskID: fmt.Sprintf("task%d", i)})
			out := sf.f.check("A", CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
			if out.Exit != 2 || out.RemoteRun == nil || out.RemoteRun.Gate != nil {
				t.Fatalf("%s result wrong: %+v remoteRun=%+v", tc.name, out, out.RemoteRun)
			}
			assertReasonsContain(t, out.Reasons, tc.want)
			if sf.s1.countPath("/api/qualitygates/project_status") != 0 {
				t.Fatalf("%s called gate %d times", tc.name, sf.s1.countPath("/api/qualitygates/project_status"))
			}
		}
	})

	t.Run("gate ERROR stays violation even when local all green", func(t *testing.T) {
		sf := setupSonarFirst(t, map[string]bool{"metric": true})
		authorizeAuto(t, sf.f, sf.f.scannerTool)
		mapCheck(t, sf.f, "metric", "line_coverage", "%")
		sf.state.addGate("analysisAuto", "ERROR")
		sf.state.setGateDetails("analysisAuto", map[string]any{
			"ignoredConditions": false,
			"conditions": []any{map[string]any{
				"status": "ERROR", "metricKey": "line_coverage", "comparator": "LT",
				"errorThreshold": "80", "actualValue": "75.5",
			}},
		})
		out := sf.f.check("A", CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
		if out.Exit != 1 || out.Status != "violation" {
			t.Fatalf("gate ERROR with green local must be violation/1: %+v", out)
		}
		assertReasonsContain(t, out.Reasons, "remote_gate_failed")
		var local *core.Item
		for i := range out.Items {
			if out.Items[i].ID == "local" {
				local = &out.Items[i]
			}
		}
		if local == nil || local.State != "clean" || local.Source != "executed" {
			t.Fatalf("local supplement result not preserved: %+v", out.Items)
		}
	})
}

func TestSonarFirstUnauthorizedEnvironmentAndRepositoryDeclaration(t *testing.T) {
	sf := setupSonarFirst(t, map[string]bool{})
	t.Setenv("SONAR_TOKEN", sf.marker)
	t.Setenv("SONAR_HOST_URL", sf.s1.srv.URL)
	// Repository declaration remoteRequired alone is not an authorization.
	cfgPath := filepath.Join(sf.root, ".xmochi", "project.json")
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["checks"].([]any)[0].(map[string]any)["remoteRequired"] = true
	b, _ := json.MarshalIndent(cfg, "", "  ")
	remoteWriteFile(t, cfgPath, string(b)+"\n", 0o644)

	hb := newHookBackend(sf.f, "A")
	out := New(hb).RunCheck(CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
	if out.Exit != 2 || out.Status != "incomplete" || !containsStr(out.Reasons, "remote_required") {
		t.Fatalf("remoteRequired without authorization must be incomplete/2: %+v", out)
	}
	if len(out.Items) != 1 || out.Items[0].State != "clean" {
		t.Fatalf("local result must be preserved: %+v", out.Items)
	}
	if countLocalInvocation(sf.f, "--json") != 1 {
		t.Fatalf("local check did not run")
	}
	assertZeroRemoteActivity(t, sf.f, sf.s1, hb)
	// Nothing in output may echo environment token.
	rawOut, _ := json.Marshal(out)
	if strings.Contains(string(rawOut), sf.marker) {
		t.Fatalf("output leaked environment token")
	}
}

func TestSonarFirstAutoInFlightTargetCredentialAndScannerChanges(t *testing.T) {
	type tc struct {
		name       string
		mutate     func(sf *sonarFirstFixture)
		wantReason string
	}
	cases := []tc{
		{
			name: "binding changed during gate wait",
			mutate: func(sf *sonarFirstFixture) {
				sf.f.bind("A", "s1", "a")
			},
			wantReason: "binding_changed",
		},
		{
			name: "service trust revoked during gate wait",
			mutate: func(sf *sonarFirstFixture) {
				sf.f.revokeService("s1")
			},
			wantReason: "trust_revoked",
		},
		{
			name: "credential replaced during gate wait",
			mutate: func(sf *sonarFirstFixture) {
				sf.f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, "SYNTH_MARKER_REPLACED_545")
			},
			wantReason: "credential_changed",
		},
		{
			name: "scanner executable replaced during gate wait",
			mutate: func(sf *sonarFirstFixture) {
				original, rerr := os.ReadFile(sf.f.scannerTool)
				if rerr != nil {
					t.Fatal(rerr)
				}
				remoteWriteFile(t, sf.f.scannerTool, string(original)+"\n", 0o755)
			},
			wantReason: "scanner_changed",
		},
		{
			name: "mapping removed during gate wait",
			mutate: func(sf *sonarFirstFixture) {
				if out := sf.f.appFor("A").RunSonar("unmap", []string{"metric"}, "rmu-wait"); out["exit"] != 0 {
					t.Fatalf("unmap during wait failed: %+v", out)
				}
			},
			wantReason: "authorization_changed",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sf := setupSonarFirst(t, map[string]bool{"metric": true})
			authorizeAuto(t, sf.f, sf.f.scannerTool)
			mapCheck(t, sf.f, "metric", "line_coverage", "%")
			entered := make(chan struct{})
			release := make(chan struct{})
			var once sync.Once
			sf.state.mu.Lock()
			sf.state.gateHandler = func(w http.ResponseWriter, r *http.Request, analysisID string) bool {
				if analysisID != "analysisAuto" {
					return false
				}
				once.Do(func() { close(entered) })
				select {
				case <-release:
					writeJSONResponse(w, 200, map[string]any{"projectStatus": map[string]any{
						"status": "OK", "ignoredConditions": false,
						"conditions": []any{map[string]any{"status": "OK", "metricKey": "line_coverage", "comparator": "LT", "errorThreshold": "80", "actualValue": "82.5"}},
					}})
				case <-r.Context().Done():
				}
				return true
			}
			sf.state.mu.Unlock()
			done := make(chan core.CheckOutput, 1)
			go func() { done <- sf.f.check("A", CheckRequest{Mode: "full", RemoteTimeout: 8 * time.Second}) }()
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				close(release)
				t.Fatal("gate wait did not start")
			}
			tc.mutate(sf)
			close(release)
			var out core.CheckOutput
			select {
			case out = <-done:
			case <-time.After(8 * time.Second):
				t.Fatal("check did not finish after gate wait mutation")
			}
			if out.Exit != 2 || out.Status != "incomplete" || out.RemoteRun == nil || out.RemoteRun.State == remoteKindOK || out.RemoteRun.Gate != nil {
				t.Fatalf("in-flight change result wrong: %+v remoteRun=%+v", out, out.RemoteRun)
			}
			assertReasonsContain(t, out.Reasons, tc.wantReason)
			_, scans := scannerInvocationCounts(sf.f)
			if scans != 1 {
				t.Fatalf("in-flight change must not resubmit scanner: %d", scans)
			}
			if sf.s1.countPath("/api/qualitygates/project_status") != 1 {
				t.Fatalf("gate count unexpected: %d", sf.s1.countPath("/api/qualitygates/project_status"))
			}
			for _, it := range out.Items {
				if it.Source == "sonar" {
					t.Fatalf("deduped sonar item survived in-flight change: %+v", it)
				}
			}
			if countSealedReceipts(sf.f) != 0 {
				t.Fatalf("rejected auto run left sealed receipts: %d", countSealedReceipts(sf.f))
			}
			assertOutputNoMarker(t, out, sf.marker)
		})
	}
}

func TestSonarFirstAutoStagedControlAndDrift(t *testing.T) {
	t.Run("staged workspace-only change is control and does not drift", func(t *testing.T) {
		f, s1, state, root, _ := setupGitRemoteScenario(t)
		authorizeAuto(t, f, f.scannerTool)
		initAppGitRepo(t, root)
		remoteWriteFile(t, filepath.Join(root, "src", "main.txt"), "staged content\n", 0o644)
		appGit(t, root, "add", "src/main.txt")
		entered, release := installBlockingGateHandler(t, state)
		done := make(chan core.CheckOutput, 1)
		go func() { done <- f.check("A", CheckRequest{Mode: "staged", RemoteTimeout: 8 * time.Second}) }()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("staged gate wait did not start")
		}
		// Unstaged workspace change must not affect the fixed index snapshot.
		remoteWriteFile(t, filepath.Join(root, "src", "main.txt"), "unstaged workspace change\n", 0o644)
		close(release)
		var out core.CheckOutput
		select {
		case out = <-done:
		case <-time.After(8 * time.Second):
			t.Fatal("staged check did not finish")
		}
		if out.Exit != 0 || out.Status != "pass" || out.RemoteRun == nil || out.RemoteRun.State != remoteKindOK || out.RemoteRun.Gate == nil || *out.RemoteRun.Gate != "OK" {
			t.Fatalf("staged workspace-only control should pass: %+v remoteRun=%+v", out, out.RemoteRun)
		}
		if countSealedReceipts(f) != 1 {
			t.Fatalf("staged control should seal one receipt: %d", countSealedReceipts(f))
		}
		_ = s1
	})

	t.Run("staged index drift during auto gate wait rejects receipts", func(t *testing.T) {
		f, s1, state, root, _ := setupGitRemoteScenario(t)
		authorizeAuto(t, f, f.scannerTool)
		initAppGitRepo(t, root)
		remoteWriteFile(t, filepath.Join(root, "src", "main.txt"), "staged content\n", 0o644)
		appGit(t, root, "add", "src/main.txt")
		entered, release := installBlockingGateHandler(t, state)
		done := make(chan core.CheckOutput, 1)
		go func() { done <- f.check("A", CheckRequest{Mode: "staged", RemoteTimeout: 8 * time.Second}) }()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("staged gate wait did not start")
		}
		remoteWriteFile(t, filepath.Join(root, "src", "extra-index.txt"), "index drift\n", 0o644)
		appGit(t, root, "add", "src/extra-index.txt")
		close(release)
		var out core.CheckOutput
		select {
		case out = <-done:
		case <-time.After(8 * time.Second):
			t.Fatal("staged drift check did not finish")
		}
		assertRefDriftResult(t, out, f, s1, 0, 1, "")
	})

	t.Run("staged HEAD drift same tree during auto gate wait rejects", func(t *testing.T) {
		f, s1, state, root, _ := setupGitRemoteScenario(t)
		authorizeAuto(t, f, f.scannerTool)
		initAppGitRepo(t, root)
		remoteWriteFile(t, filepath.Join(root, "src", "main.txt"), "staged content\n", 0o644)
		appGit(t, root, "add", "src/main.txt")
		head := appGit(t, root, "rev-parse", "HEAD")
		entered, release := installBlockingGateHandler(t, state)
		done := make(chan core.CheckOutput, 1)
		go func() { done <- f.check("A", CheckRequest{Mode: "staged", RemoteTimeout: 8 * time.Second}) }()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("staged gate wait did not start")
		}
		newHead := appGitSameTreeCommit(t, root, head, "auto staged same tree head move")
		appGit(t, root, "update-ref", "HEAD", newHead)
		close(release)
		var out core.CheckOutput
		select {
		case out = <-done:
		case <-time.After(8 * time.Second):
			t.Fatal("staged HEAD drift check did not finish")
		}
		assertRefDriftResult(t, out, f, s1, 0, 1, "")
	})

	t.Run("degraded incremental target ref appearing during auto gate wait rejects", func(t *testing.T) {
		f, s1, state, root, _ := setupGitRemoteScenario(t)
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
		authorizeAuto(t, f, f.scannerTool)
		initAppGitRepo(t, root)
		entered, release := installBlockingGateHandler(t, state)
		done := make(chan core.CheckOutput, 1)
		go func() { done <- f.check("A", CheckRequest{Mode: "incremental", RemoteTimeout: 8 * time.Second}) }()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("incremental gate wait did not start")
		}
		head := appGit(t, root, "rev-parse", "HEAD")
		appGit(t, root, "update-ref", "refs/heads/later-target", head)
		close(release)
		var out core.CheckOutput
		select {
		case out = <-done:
		case <-time.After(8 * time.Second):
			t.Fatal("incremental ref drift check did not finish")
		}
		assertRefDriftResult(t, out, f, s1, 0, 1, "")
	})
}

func TestSonarFirstScannerInputManifestTamperNotUploaded(t *testing.T) {
	sf := setupSonarFirst(t, map[string]bool{})
	authorizeAuto(t, sf.f, sf.f.scannerTool)
	hb := newHookBackend(sf.f, "A")
	triggered := false
	hb.onMaterialize = func(dest string) {
		if strings.Contains(filepath.ToSlash(dest), "/sonar-") && filepath.Base(dest) == "source" && !triggered {
			triggered = true
			// Tamper with the materialized scanner input after snapshot copy.
			p := filepath.Join(dest, "src", "main.txt")
			if err := os.WriteFile(p, []byte("tampered\n"), 0o600); err != nil {
				t.Errorf("tamper write failed: %v", err)
			}
		}
	}
	out := New(hb).RunCheck(CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
	if !triggered {
		t.Fatal("materialize hook did not trigger")
	}
	if out.Exit != 2 || out.Status != "incomplete" || out.RemoteRun == nil || out.RemoteRun.State == remoteKindOK || out.RemoteRun.Gate != nil {
		t.Fatalf("input manifest tamper must not upload or pass: %+v remoteRun=%+v", out, out.RemoteRun)
	}
	assertReasonsContain(t, out.Reasons, "snapshot_error")
	_, scans := scannerInvocationCounts(sf.f)
	if scans != 0 {
		t.Fatalf("tampered input manifest uploaded %d scans", scans)
	}
	if sf.s1.countPath("/api/ce/task") != 0 || sf.s1.countPath("/api/qualitygates/project_status") != 0 {
		t.Fatalf("tampered manifest called task/gate")
	}
}
