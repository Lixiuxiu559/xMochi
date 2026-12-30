package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/adapter"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func addCoverageVariantChecks(t *testing.T, sf *sonarFirstFixture, ids []string, kinds []string, names []string, tools []string, markers []string) {
	t.Helper()
	root := sf.root
	cfgPath := filepath.Join(root, ".xmochi", "project.json")
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	checks := cfg["checks"].([]any)
	trustPath := filepath.Join(sf.f.state, "trust.json")
	traw, err := os.ReadFile(trustPath)
	if err != nil {
		t.Fatal(err)
	}
	var trust map[string]any
	if err := json.Unmarshal(traw, &trust); err != nil {
		t.Fatal(err)
	}
	tchecks := trust["projects"].(map[string]any)["A"].(map[string]any)["checks"].(map[string]any)
	regPath := filepath.Join(sf.f.state, "registry", "A", "approved.json")
	rraw, err := os.ReadFile(regPath)
	if err != nil {
		t.Fatal(err)
	}
	var reg map[string]any
	if err := json.Unmarshal(rraw, &reg); err != nil {
		t.Fatal(err)
	}
	regChecks := reg["checks"].([]any)
	for i, id := range ids {
		tool := copyFixtureTool(t, sf.f.base, sf.f.localTool, id+"-tool")
		writeFixtureConfigFile(t, tool, remoteFixtureConfig{
			LocalReport:          simpleCleanReport([]string{"src/main.txt"}, "Java", "cov", "1", "cov@1"),
			LocalObserveDir:      sf.f.localObserveDir,
			WriteArtifactName:    names[i],
			WriteArtifactContent: markers[i],
		})
		tools = append(tools, tool)
		checks = append(checks, map[string]any{
			"id": id, "module": "root", "analysis": "Java", "rule": "cov", "version": "1",
			"required": true, "scope": []string{"src/main.txt"},
			"argv": []string{tool}, "report": "json-v1", "tests": false, "findingExits": []int{},
			"severity": "error", "timeoutSeconds": 30,
			"attachments": []any{map[string]any{"kind": kinds[i], "name": names[i]}},
		})
		tchecks[id] = map[string]any{
			"argv": []string{tool}, "tool": "cov@1", "adapter": "json@1",
			"ruleDigest": strings.Repeat("c", 64), "environment": map[string]string{}, "dependencies": map[string]string{},
			"attachments": []any{map[string]any{"kind": kinds[i], "name": names[i]}},
		}
		regChecks = append(regChecks, id)
	}
	cfg["checks"] = checks
	b, _ := json.MarshalIndent(cfg, "", "  ")
	remoteWriteFile(t, cfgPath, string(b)+"\n", 0o644)
	trust["projects"].(map[string]any)["A"].(map[string]any)["checks"] = tchecks
	tb, _ := json.MarshalIndent(trust, "", "  ")
	remoteWriteFile(t, trustPath, string(tb)+"\n", 0o600)
	reg["checks"] = regChecks
	rb, _ := json.MarshalIndent(reg, "", "  ")
	remoteWriteFile(t, regPath, string(rb)+"\n", 0o600)
}

func TestSonarFirstCoverageFormatDispatchAndSiblingPath(t *testing.T) {
	sf := setupSonarFirst(t, nil)
	ids := []string{"covg", "covj", "covl"}
	kinds := []string{"coverage", "coverage-jacoco", "coverage-lcov"}
	names := []string{"generic.xml", "jacoco.xml", "lcov.info"}
	markers := []string{"GENERIC-MARK", "JACOCO-MARK", "LCOV-MARK"}
	tools := []string{}
	addCoverageVariantChecks(t, sf, ids, kinds, names, tools, markers)
	authorizeAuto(t, sf.f, sf.f.scannerTool)
	clearObservationDir(t, sf.f.scanObserveDir)
	sf.s1.clear()
	out := sf.f.check("A", CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
	if out.Exit != 0 || out.Status != "pass" || out.RemoteRun == nil || out.RemoteRun.State != remoteKindOK {
		t.Fatalf("format dispatch check failed: %+v remoteRun=%+v", out, out.RemoteRun)
	}
	obs := sf.f.scannerObservations()
	foundScan := false
	for _, doc := range obs {
		args := fmt.Sprint(doc["args"])
		if strings.Contains(args, "--version") {
			continue
		}
		foundScan = true
		for _, want := range []string{
			"-Dsonar.coverageReportPaths=",
			"-Dsonar.coverage.jacoco.xmlReportPaths=",
			"-Dsonar.javascript.lcov.reportPaths=",
		} {
			if !strings.Contains(args, want) {
				t.Fatalf("missing coverage property %s in args: %s", want, args)
			}
		}
		if strings.Count(args, "-Dsonar.coverageReportPaths=") != 1 ||
			strings.Count(args, "-Dsonar.coverage.jacoco.xmlReportPaths=") != 1 ||
			strings.Count(args, "-Dsonar.javascript.lcov.reportPaths=") != 1 {
			t.Fatalf("duplicate coverage properties: %s", args)
		}
		baseDir := ""
		workDir := ""
		for _, a := range toStrSlice(doc["args"]) {
			if strings.HasPrefix(a, "-Dsonar.projectBaseDir=") {
				baseDir = strings.TrimPrefix(a, "-Dsonar.projectBaseDir=")
			}
			if strings.HasPrefix(a, "-Dsonar.working.directory=") {
				workDir = strings.TrimPrefix(a, "-Dsonar.working.directory=")
			}
		}
		if baseDir == "" || workDir == "" {
			t.Fatalf("missing source/work dirs in args: %s", args)
		}
		byProp, _ := doc["coverageByProperty"].(map[string]any)
		checks := []struct {
			prop string
			mark string
		}{
			{"sonar.coverageReportPaths", "GENERIC-MARK"},
			{"sonar.coverage.jacoco.xmlReportPaths", "JACOCO-MARK"},
			{"sonar.javascript.lcov.reportPaths", "LCOV-MARK"},
		}
		for _, c := range checks {
			prop, ok := byProp[c.prop].(map[string]any)
			if !ok {
				t.Fatalf("missing property observation %s: %+v", c.prop, byProp)
			}
			paths, _ := prop["paths"].([]any)
			contents, _ := prop["contents"].([]any)
			exists, _ := prop["exists"].([]any)
			if len(paths) != 1 || len(contents) != 1 || len(exists) != 1 || exists[0] != true || !strings.Contains(fmt.Sprint(contents[0]), c.mark) {
				t.Fatalf("property %s content wrong: paths=%v contents=%v exists=%v", c.prop, paths, contents, exists)
			}
			p := fmt.Sprint(paths[0])
			if strings.HasPrefix(p, baseDir+string(filepath.Separator)) || strings.HasPrefix(p, workDir+string(filepath.Separator)) {
				t.Fatalf("handoff path %s inside source/work dir (base=%s work=%s)", p, baseDir, workDir)
			}
			if !strings.Contains(filepath.ToSlash(p), "/coverage-handoff/") {
				t.Fatalf("handoff path not in private sibling coverage-handoff dir: %s", p)
			}
		}
	}
	if !foundScan {
		t.Fatal("scanner scan observation missing")
	}
}

func TestSonarFirstUnsupportedCoverageFormatBlocked(t *testing.T) {
	sf := setupSonarFirst(t, nil)
	addCoverageVariantChecks(t, sf, []string{"covbad"}, []string{"coverage-cobertura"}, []string{"bad.xml"}, []string{}, []string{"BAD"})
	authorizeAuto(t, sf.f, sf.f.scannerTool)
	clearObservationDir(t, sf.f.scanObserveDir)
	sf.s1.clear()
	out := sf.f.check("A", CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
	if out.Exit != 2 || out.Status != "incomplete" || !containsStr(out.Reasons, "unsupported_coverage_format") {
		t.Fatalf("unknown coverage format must be explicitly unsupported: %+v", out)
	}
	if out.RemoteRun == nil || out.RemoteRun.State == remoteKindOK || out.RemoteRun.Gate != nil {
		t.Fatalf("unknown coverage format leaked remote result: %+v", out.RemoteRun)
	}
	if len(sf.f.scannerObservations()) != 0 || len(sf.s1.requests()) != 0 {
		t.Fatalf("unknown coverage format performed scanner/network activity: scanner=%d requests=%d", len(sf.f.scannerObservations()), len(sf.s1.requests()))
	}
}

type cleanupFailBackend struct {
	*adapter.Env
	scanner    string
	failPath   string
	leak       bool
	localCalls int
}

func (b *cleanupFailBackend) RunProcessExec(spec core.ExecSpec) core.ExecResult {
	if len(spec.Argv) > 0 && spec.Argv[0] == b.scanner {
		return b.Env.RunProcessExec(spec)
	}
	if b.failPath == "" || (len(spec.Argv) > 0 && spec.Argv[0] == b.failPath) {
		b.localCalls++
		if b.leak {
			return core.ExecResult{ProcessLeak: true, LeftoverDir: "isolated-leak"}
		}
		return core.ExecResult{CleanupUnconfirmed: true}
	}
	return b.Env.RunProcessExec(spec)
}

func TestSonarFirstCleanupUnconfirmedBlocksUploadExplicitAndAuto(t *testing.T) {
	for _, tc := range []struct {
		name      string
		explicit  bool
		auto      bool
		withMap   bool
		failLocal bool
	}{
		{"explicit non-coverage local cleanup blocks upload", true, false, false, true},
		{"auto non-coverage local cleanup blocks upload", false, true, false, true},
		{"substitutable metric does not bypass local safety precleanup", false, true, true, true},
		{"unmapped project metric cleanup still blocks upload", false, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sf := setupSonarFirst(t, map[string]bool{"metric": tc.withMap || !tc.failLocal})
			if tc.auto {
				authorizeAuto(t, sf.f, sf.f.scannerTool)
			}
			if tc.withMap {
				mapCheck(t, sf.f, "metric", "line_coverage", "%")
			}
			failPath := sf.f.localTool
			if !tc.failLocal {
				failPath = sf.metricTool
			}
			cb := &cleanupFailBackend{Env: sf.f.envFor("A"), scanner: sf.f.scannerTool, failPath: failPath}
			req := CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second}
			if tc.explicit {
				req.RemoteScan = true
				req.Scanner = sf.f.scannerTool
			}
			clearObservationDir(t, sf.f.scanObserveDir)
			sf.s1.clear()
			out := New(cb).RunCheck(req)
			if out.Exit != 2 || out.Status != "incomplete" || !containsStr(out.Reasons, "cleanup_unconfirmed") {
				t.Fatalf("cleanup_unconfirmed must block upload: %+v", out)
			}
			if !tc.explicit {
				if out.RemoteRun == nil || out.RemoteRun.State == remoteKindOK || out.RemoteRun.Gate != nil {
					t.Fatalf("cleanup failure remote status wrong: %+v", out.RemoteRun)
				}
			}
			if len(sf.f.scannerObservations()) != 0 || len(sf.s1.requests()) != 0 {
				t.Fatalf("cleanup_unconfirmed performed remote activity: scanner=%d reqs=%d", len(sf.f.scannerObservations()), len(sf.s1.requests()))
			}
			if countSealedReceipts(sf.f) != 0 {
				t.Fatalf("cleanup_unconfirmed sealed receipt")
			}
			for _, it := range out.Items {
				if it.Source == "sonar" {
					t.Fatalf("substitutable item was marked sonar despite cleanup safety failure: %+v", it)
				}
			}
			if cb.localCalls == 0 {
				t.Fatalf("failing local tool was not scheduled")
			}
		})
	}
}

func assertDerivedSonarCleared(t *testing.T, out core.CheckOutput, localID string) {
	t.Helper()
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), `"source":"sonar"`) || strings.Contains(string(raw), `sonar:`) {
		t.Fatalf("output still exposes sonar-derived source/evidence: %s", raw)
	}
	for _, it := range out.Items {
		if it.ID == localID {
			if it.State != "clean" || it.Source != "executed" {
				t.Fatalf("real local result not preserved: %+v", it)
			}
			continue
		}
		for _, m := range it.Metrics {
			if m.Value != nil {
				t.Fatalf("cleared sonar item still exposes metric value: %+v", it)
			}
		}
	}
}

func TestSonarFirstFinalInvalidationClearsSonarDerivedItems(t *testing.T) {
	cases := []struct {
		name       string
		mutate     func(sf *sonarFirstFixture)
		wantReason string
	}{
		{"credential rotated during sealing", func(sf *sonarFirstFixture) {
			sf.f.writeCredential("A", "s1", "a", "user-a", []string{"scan", "gate"}, "SYNTH_ROTATED_545")
		}, "credential_changed"},
		{"service trust revoked during sealing", func(sf *sonarFirstFixture) {
			sf.f.revokeService("s1")
		}, "trust_revoked"},
		{"binding changed during sealing", func(sf *sonarFirstFixture) {
			sf.f.bind("A", "s1", "a")
		}, "binding_changed"},
		{"auto authorization revoked during sealing", func(sf *sonarFirstFixture) {
			unauthorizeAuto(t, sf.f)
		}, "authorization_changed"},
		{"mapping removed during sealing", func(sf *sonarFirstFixture) {
			if out := sf.f.appFor("A").RunSonar("unmap", []string{"metric"}, "rmu-v2"); out["exit"] != 0 {
				t.Fatalf("unmap failed: %+v", out)
			}
		}, "authorization_changed"},
		{"workspace drift during sealing", func(sf *sonarFirstFixture) {
			remoteWriteFile(t, filepath.Join(sf.root, "src", "main.txt"), "drift-during-seal\n", 0o644)
		}, "input_changed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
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
				tc.mutate(sf)
			}
			clearObservationDir(t, sf.f.scanObserveDir)
			sf.s1.clear()
			out := New(hb).RunCheck(CheckRequest{Mode: "full", RemoteTimeout: 5 * time.Second})
			if !mutated {
				t.Fatal("stage hook did not trigger")
			}
			if out.Exit != 2 || out.Status != "incomplete" || out.RemoteRun == nil || out.RemoteRun.State == remoteKindOK || out.RemoteRun.Gate != nil {
				t.Fatalf("final invalidation result wrong: %+v remoteRun=%+v", out, out.RemoteRun)
			}
			assertReasonsContain(t, out.Reasons, tc.wantReason)
			metricFound := false
			for _, it := range out.Items {
				if it.ID == "metric" {
					metricFound = true
					if it.Source == "sonar" || it.State != "incomplete" {
						t.Fatalf("sonar-derived item not invalidated: %+v", it)
					}
					for _, m := range it.Metrics {
						if m.Value != nil {
							t.Fatalf("sonar-derived metric retained value: %+v", it)
						}
					}
				}
			}
			if !metricFound {
				t.Fatalf("metric item missing: %+v", out.Items)
			}
			if tc.wantReason != "input_changed" {
				assertDerivedSonarCleared(t, out, "local")
			} else {
				raw, _ := json.Marshal(out)
				if strings.Contains(string(raw), `"source":"sonar"`) || strings.Contains(string(raw), "sonar:") {
					t.Fatalf("drift output still exposes sonar-derived evidence: %s", raw)
				}
			}
			if countSealedReceipts(sf.f) != 0 {
				t.Fatalf("final invalidation published receipt: %d", countSealedReceipts(sf.f))
			}
			if _, scans := scannerInvocationCounts(sf.f); scans != 1 {
				t.Fatalf("final invalidation resubmitted scanner: %d", scans)
			}
			if sf.s1.countPath("/api/qualitygates/project_status") != 1 {
				t.Fatalf("gate count unexpected: %d", sf.s1.countPath("/api/qualitygates/project_status"))
			}
		})
	}
}

type faultRepoBackend struct {
	*adapter.Env
	mu               sync.Mutex
	readRepoErr      bool
	writeRepoErr     bool
	readAutoErr      bool
	writeAutoErr     bool
	onRepoWriteDone  func()
	repoWriteCalls   int
	autoWriteCalls   int
	repoWriteBlocked bool
}

func (b *faultRepoBackend) ReadRepoAuthorization(project string) (*core.RepoAuthorization, error) {
	b.mu.Lock()
	fail := b.readRepoErr
	b.mu.Unlock()
	if fail {
		return nil, errors.New("injected repo read failure")
	}
	return b.Env.ReadRepoAuthorization(project)
}

func (b *faultRepoBackend) WriteRepoAuthorization(rec *core.RepoAuthorization) error {
	b.mu.Lock()
	fail := b.writeRepoErr
	b.mu.Unlock()
	if fail {
		return errors.New("injected repo write failure")
	}
	err := b.Env.WriteRepoAuthorization(rec)
	b.mu.Lock()
	b.repoWriteCalls++
	hook := b.onRepoWriteDone
	b.mu.Unlock()
	if err == nil && hook != nil {
		hook()
	}
	return err
}

func (b *faultRepoBackend) ReadAutoAuthorization(project string) (*core.AutoScanAuthorization, error) {
	b.mu.Lock()
	fail := b.readAutoErr
	b.mu.Unlock()
	if fail {
		return nil, errors.New("injected auto read failure")
	}
	return b.Env.ReadAutoAuthorization(project)
}

func (b *faultRepoBackend) WriteAutoAuthorization(rec *core.AutoScanAuthorization) error {
	b.mu.Lock()
	fail := b.writeAutoErr
	b.mu.Unlock()
	if fail {
		return errors.New("injected auto write failure")
	}
	b.mu.Lock()
	b.autoWriteCalls++
	b.mu.Unlock()
	return b.Env.WriteAutoAuthorization(rec)
}

func TestSonarFirstV3DeferredFallbackCleanupInvalidatesRemote(t *testing.T) {
	for _, mode := range []string{"automatic", "explicit"} {
		for _, failure := range []string{"cleanup_unconfirmed", "process_leak"} {
			t.Run(mode+"/"+failure, func(t *testing.T) {
				sf := setupSonarFirst(t, map[string]bool{"metric": true})
				authorizeAuto(t, sf.f, sf.f.scannerTool)
				mapCheck(t, sf.f, "metric", "line_coverage", "%")
				sf.state.setGateDetails("analysisAuto", map[string]any{
					"ignoredConditions": false, "conditions": []any{},
				})
				backend := &cleanupFailBackend{
					Env: sf.f.envFor("A"), scanner: sf.f.scannerTool,
					failPath: sf.metricTool, leak: failure == "process_leak",
				}
				req := CheckRequest{Mode: "full", RemoteTimeout: 6 * time.Second}
				if mode == "explicit" {
					req.RemoteScan = true
					req.Scanner = sf.f.scannerTool
				}
				clearObservationDir(t, sf.f.scanObserveDir)
				clearObservationDir(t, sf.f.localObserveDir)
				sf.s1.clear()
				out := New(backend).RunCheck(req)
				versions, scans := scannerInvocationCounts(sf.f)
				if backend.localCalls != 1 || out.Exit != 2 || !containsStr(out.Reasons, failure) {
					t.Fatalf("deferred fallback failure not exercised correctly: calls=%d out=%+v", backend.localCalls, out)
				}
				if versions != 1 || scans != 1 || sf.s1.countPath("/api/qualitygates/project_status") != 1 {
					t.Fatalf("deferred fallback must upload at most once and never resubmit: versions=%d scans=%d gate=%d", versions, scans, sf.s1.countPath("/api/qualitygates/project_status"))
				}
				if out.RemoteRun == nil || out.RemoteRun.State != remoteKindIncomplete || out.RemoteRun.Gate != nil ||
					!containsStr(out.RemoteRun.Reasons, failure) || out.RemoteRun.ScannerVersion == nil || *out.RemoteRun.ScannerVersion == "" {
					t.Fatalf("deferred fallback must clear ok/gate while preserving upload fact and reason: %+v", out.RemoteRun)
				}
				if countSealedReceipts(sf.f) != 0 {
					t.Fatalf("deferred fallback cleanup failure sealed receipts: %d", countSealedReceipts(sf.f))
				}
				localFound, metricFound := false, false
				for _, it := range out.Items {
					if it.Source == "sonar" {
						t.Fatalf("deferred fallback failure retained sonar item: %+v", it)
					}
					switch it.ID {
					case "local":
						localFound = it.State == "clean" && it.Source == "executed"
					case "metric":
						metricFound = it.State == "incomplete" && it.Source == "none" && it.Reason != nil && *it.Reason == failure
						for _, m := range it.Metrics {
							if m.Value != nil {
								t.Fatalf("failed fallback item retained metric value: %+v", it)
							}
						}
					}
				}
				if !localFound || !metricFound {
					t.Fatalf("deferred fallback results wrong: local=%v metric=%v items=%+v", localFound, metricFound, out.Items)
				}
			})
		}
	}
}

func TestSonarFirstV3DeferredFallbackRecoveryAndDedupPositive(t *testing.T) {
	for _, mode := range []string{"automatic", "explicit"} {
		t.Run("fallback_success/"+mode, func(t *testing.T) {
			sf := setupSonarFirst(t, map[string]bool{"metric": true})
			authorizeAuto(t, sf.f, sf.f.scannerTool)
			mapCheck(t, sf.f, "metric", "line_coverage", "%")
			sf.state.setGateDetails("analysisAuto", map[string]any{
				"ignoredConditions": false, "conditions": []any{},
			})
			clearObservationDir(t, sf.f.scanObserveDir)
			clearObservationDir(t, sf.f.localObserveDir)
			sf.s1.clear()
			req := CheckRequest{Mode: "full", RemoteTimeout: 6 * time.Second}
			if mode == "explicit" {
				req.RemoteScan = true
				req.Scanner = sf.f.scannerTool
			}
			out := sf.f.appFor("A").RunCheck(req)
			if out.Exit != 0 || out.Status != "pass" || out.RemoteRun == nil || out.RemoteRun.State != remoteKindOK {
				t.Fatalf("successful deferred fallback should pass: %+v remoteRun=%+v", out, out.RemoteRun)
			}
			if countLocalInvocation(sf.f, "--metric") != 1 {
				t.Fatalf("successful deferred fallback must execute local metric once: %d", countLocalInvocation(sf.f, "--metric"))
			}
			if _, scans := scannerInvocationCounts(sf.f); scans != 1 {
				t.Fatalf("successful deferred fallback scan count = %d", scans)
			}
		})
	}
	t.Run("valid_dedup_local_zero", func(t *testing.T) {
		sf := setupSonarFirst(t, map[string]bool{"metric": true})
		authorizeAuto(t, sf.f, sf.f.scannerTool)
		mapCheck(t, sf.f, "metric", "line_coverage", "%")
		clearObservationDir(t, sf.f.scanObserveDir)
		clearObservationDir(t, sf.f.localObserveDir)
		sf.s1.clear()
		out := sf.f.check("A", CheckRequest{Mode: "full", RemoteTimeout: 6 * time.Second})
		if out.Exit != 0 || out.Status != "pass" || out.RemoteRun == nil || out.RemoteRun.State != remoteKindOK {
			t.Fatalf("valid dedup positive should pass: %+v remoteRun=%+v", out, out.RemoteRun)
		}
		if countLocalInvocation(sf.f, "--metric") != 0 {
			t.Fatalf("valid dedup positive executed local metric: %d", countLocalInvocation(sf.f, "--metric"))
		}
		if _, scans := scannerInvocationCounts(sf.f); scans != 1 {
			t.Fatalf("valid dedup positive scan count = %d", scans)
		}
		for _, it := range out.Items {
			if it.ID == "metric" {
				if it.Source != "sonar" || len(it.Expected) != 0 || len(it.Covered) != 0 {
					t.Fatalf("valid dedup metric item wrong: %+v", it)
				}
			}
		}
	})
}

func TestSonarFirstV3LegacyZeroRevisionRepoBindingAndSingleRootScope(t *testing.T) {
	t.Run("legacy zero revision is not promoted or revived and explicit sonar authorize recovers", func(t *testing.T) {
		sf := setupSonarFirst(t, nil)
		setPublicSonarTarget(t, sf.root, "s1", "a")
		gitCommitAll(t, sf.f, sf.root, "init")
		wt2 := addLinkedWorktree(t, sf.f, sf.root, "wt2")
		// Authorize before any repository authorization: legacy zero-revision
		// single-root automatic record with no repository identity fields.
		authorizeAuto(t, sf.f, sf.f.scannerTool)
		auto, err := sf.f.envFor("A").ReadAutoAuthorization("A")
		if err != nil || auto == nil || !auto.Enabled || auto.RepoAuthRevision != 0 || auto.RepoIdentity != "" || auto.RepoCommonDir != "" {
			t.Fatalf("legacy record fixture wrong: auto=%+v err=%v", auto, err)
		}
		clearObservationDir(t, sf.f.scanObserveDir)
		sf.s1.clear()
		oldControl := sf.f.check("A", CheckRequest{Mode: "full", RemoteTimeout: 6 * time.Second})
		if oldControl.Exit != 0 || oldControl.RemoteRun == nil || oldControl.RemoteRun.State != remoteKindOK {
			t.Fatalf("legacy single-root control should upload once: %+v remoteRun=%+v", oldControl, oldControl.RemoteRun)
		}
		if _, scans := scannerInvocationCounts(sf.f); scans != 1 {
			t.Fatalf("legacy single-root control scans = %d", scans)
		}

		ra := sf.f.appFor("A").RunRepo("authorize", nil, "v3ra1")
		if ra["exit"] != 0 || ra["authorization"].(map[string]any)["revision"] != 1 {
			t.Fatalf("repo authorize failed: %+v", ra)
		}
		clearObservationDir(t, sf.f.scanObserveDir)
		clearObservationDir(t, sf.f.localObserveDir)
		sf.s1.clear()
		main := sf.f.check("A", CheckRequest{Mode: "full", RemoteTimeout: 6 * time.Second})
		sib := checkInWorktree(sf.f, wt2, CheckRequest{Mode: "full", RemoteTimeout: 6 * time.Second})
		if main.Exit != 0 || main.RemoteRun != nil || sib.Exit != 0 || sib.RemoteRun != nil {
			t.Fatalf("legacy zero-revision record must not promote under repo authorization: main=%+v sib=%+v", main, sib)
		}
		if len(sf.f.scannerObservations()) != 0 || len(sf.s1.requests()) != 0 {
			t.Fatalf("legacy promotion attempted remote activity: scanner=%d requests=%d", len(sf.f.scannerObservations()), len(sf.s1.requests()))
		}

		fault := &faultRepoBackend{Env: sf.f.envFor("A"), writeAutoErr: true}
		rev := New(fault).RunRepo("revoke", nil, "v3rr_fail")
		if rev["exit"] != 2 || rev["authorityRevoked"] != true || rev["autoRevoked"] != false {
			t.Fatalf("partial repo revoke misreported: %+v", rev)
		}
		if _, ok := rev["cleanupError"]; !ok {
			t.Fatalf("partial repo revoke missing cleanupError: %+v", rev)
		}
		if auto, err = sf.f.envFor("A").ReadAutoAuthorization("A"); err != nil || auto == nil || !auto.Enabled || auto.RepoAuthRevision != 0 {
			t.Fatalf("secondary cleanup failure did not preserve legacy record for counterexample: auto=%+v err=%v", auto, err)
		}
		clearObservationDir(t, sf.f.scanObserveDir)
		clearObservationDir(t, sf.f.localObserveDir)
		sf.s1.clear()
		main = sf.f.check("A", CheckRequest{Mode: "full", RemoteTimeout: 6 * time.Second})
		sib = checkInWorktree(sf.f, wt2, CheckRequest{Mode: "full", RemoteTimeout: 6 * time.Second})
		if main.Exit != 0 || main.RemoteRun != nil || sib.Exit != 2 || sib.RemoteRun != nil || !containsStr(sib.Reasons, "untrusted_command") {
			t.Fatalf("post-revoke roots wrong: main=%+v sib=%+v", main, sib)
		}
		if len(sf.f.scannerObservations()) != 0 || len(sf.s1.requests()) != 0 {
			t.Fatalf("post-revoke roots attempted remote activity: scanner=%d requests=%d", len(sf.f.scannerObservations()), len(sf.s1.requests()))
		}

		ra2 := sf.f.appFor("A").RunRepo("authorize", nil, "v3ra2")
		if ra2["exit"] != 0 || ra2["authorization"].(map[string]any)["revision"] != 3 {
			t.Fatalf("repo reauthorize failed: %+v", ra2)
		}
		clearObservationDir(t, sf.f.scanObserveDir)
		clearObservationDir(t, sf.f.localObserveDir)
		sf.s1.clear()
		main = sf.f.check("A", CheckRequest{Mode: "full", RemoteTimeout: 6 * time.Second})
		sib = checkInWorktree(sf.f, wt2, CheckRequest{Mode: "full", RemoteTimeout: 6 * time.Second})
		if main.Exit != 0 || main.RemoteRun != nil || sib.Exit != 0 || sib.RemoteRun != nil {
			t.Fatalf("repo reauthorize alone must not revive legacy automatic upload: main=%+v sib=%+v", main, sib)
		}
		if len(sf.f.scannerObservations()) != 0 || len(sf.s1.requests()) != 0 {
			t.Fatalf("repo reauthorize revived remote activity: scanner=%d requests=%d", len(sf.f.scannerObservations()), len(sf.s1.requests()))
		}

		recovered := authorizeAuto(t, sf.f, sf.f.scannerTool)
		if recovered["authorization"].(map[string]any)["repoAuthRevision"] != 3 {
			t.Fatalf("explicit recovery did not bind current repo revision: %+v", recovered)
		}
		clearObservationDir(t, sf.f.scanObserveDir)
		sf.s1.clear()
		main = sf.f.check("A", CheckRequest{Mode: "full", RemoteTimeout: 6 * time.Second})
		if main.Exit != 0 || main.RemoteRun == nil || main.RemoteRun.State != remoteKindOK {
			t.Fatalf("explicit sonar authorize recovery on main failed: %+v remoteRun=%+v", main, main.RemoteRun)
		}
		if _, scans := scannerInvocationCounts(sf.f); scans != 1 {
			t.Fatalf("main recovery scans = %d", scans)
		}
		clearObservationDir(t, sf.f.scanObserveDir)
		sf.s1.clear()
		sib = checkInWorktree(sf.f, wt2, CheckRequest{Mode: "full", RemoteTimeout: 6 * time.Second})
		if sib.Exit != 0 || sib.RemoteRun == nil || sib.RemoteRun.State != remoteKindOK {
			t.Fatalf("explicit sonar authorize recovery on sibling failed: %+v remoteRun=%+v", sib, sib.RemoteRun)
		}
		if _, scans := scannerInvocationCounts(sf.f); scans != 1 {
			t.Fatalf("sibling recovery scans = %d", scans)
		}
	})

	t.Run("legal single-root legacy authorization keeps original scope only", func(t *testing.T) {
		sf := setupSonarFirst(t, nil)
		setPublicSonarTarget(t, sf.root, "s1", "a")
		gitCommitAll(t, sf.f, sf.root, "init")
		wt2 := addLinkedWorktree(t, sf.f, sf.root, "wt2")
		authorizeAuto(t, sf.f, sf.f.scannerTool)
		auto, err := sf.f.envFor("A").ReadAutoAuthorization("A")
		if err != nil || auto == nil || !auto.Enabled || auto.RepoAuthRevision != 0 || auto.RepoIdentity != "" || auto.RepoCommonDir != "" {
			t.Fatalf("single-root legacy record fixture wrong: auto=%+v err=%v", auto, err)
		}
		clearObservationDir(t, sf.f.scanObserveDir)
		clearObservationDir(t, sf.f.localObserveDir)
		sf.s1.clear()
		main := sf.f.check("A", CheckRequest{Mode: "full", RemoteTimeout: 6 * time.Second})
		if main.Exit != 0 || main.RemoteRun == nil || main.RemoteRun.State != remoteKindOK {
			t.Fatalf("legal single-root legacy record must still upload on original root: %+v remoteRun=%+v", main, main.RemoteRun)
		}
		if _, scans := scannerInvocationCounts(sf.f); scans != 1 {
			t.Fatalf("legal single-root scans = %d", scans)
		}
		clearObservationDir(t, sf.f.scanObserveDir)
		clearObservationDir(t, sf.f.localObserveDir)
		sf.s1.clear()
		sib := checkInWorktree(sf.f, wt2, CheckRequest{Mode: "full", RemoteTimeout: 6 * time.Second})
		if sib.Exit != 2 || sib.RemoteRun != nil || !containsStr(sib.Reasons, "untrusted_command") {
			t.Fatalf("single-root legacy record must not widen to sibling worktree: %+v", sib)
		}
		if len(sf.f.scannerObservations()) != 0 || len(sf.s1.requests()) != 0 || countLocalInvocation(sf.f, "--json") != 0 {
			t.Fatalf("single-root sibling performed activity")
		}
	})
}

type gitMissingRepoBackend struct {
	*adapter.Env
}

func (b *gitMissingRepoBackend) WorktreeRepoIdentity(root string) (*core.WorktreeIdentity, string) {
	return nil, "repo_unavailable"
}

func TestSonarFirstV3RepoGitMissingReasonContract(t *testing.T) {
	sf := setupSonarFirst(t, nil)
	backend := &gitMissingRepoBackend{Env: sf.f.envFor("A")}
	a := New(backend)
	auth := a.RunRepo("authorize", nil, "rgm_auth")
	if auth["exit"] != 2 || !containsStr(auth["reasons"].([]string), "repo_unavailable") {
		t.Fatalf("repo authorize missing Git reason changed: %+v", auth)
	}
	st := a.RunRepo("status", nil, "rgm_status")
	if st["exit"] != 0 || st["status"] != "pass" {
		t.Fatalf("repo status missing Git envelope changed: %+v", st)
	}
	cur := st["currentWorktree"].(map[string]any)
	if cur["valid"] != false || cur["reason"] != "repo_unavailable" {
		t.Fatalf("repo status missing Git reason changed: %+v", st)
	}
}

func TestWorktreeRepoRevokeFaultInjectionAndSingleAuthority(t *testing.T) {
	setup := func(t *testing.T) *sonarFirstFixture {
		t.Helper()
		sf := setupSonarFirst(t, nil)
		gitCommitAll(t, sf.f, sf.root, "init")
		addLinkedWorktree(t, sf.f, sf.root, "wt-fault")
		if out := sf.f.appFor("A").RunRepo("authorize", nil, "rra"); out["exit"] != 0 {
			t.Fatalf("repo authorize failed: %+v", out)
		}
		authorizeAuto(t, sf.f, sf.f.scannerTool)
		return sf
	}
	assertMainNoAutoUpload := func(t *testing.T, sf *sonarFirstFixture) {
		t.Helper()
		clearObservationDir(t, sf.f.scanObserveDir)
		sf.s1.clear()
		out := sf.f.check("A", CheckRequest{Mode: "full"})
		if out.Exit != 0 || out.RemoteRun != nil {
			t.Fatalf("main must lose old auto upload after failed/partial repo revoke: %+v remoteRun=%+v", out, out.RemoteRun)
		}
		if len(sf.f.scannerObservations()) != 0 || len(sf.s1.requests()) != 0 {
			t.Fatalf("main auto upload not blocked: scanner=%d requests=%d", len(sf.f.scannerObservations()), len(sf.s1.requests()))
		}
	}

	t.Run("authoritative write failure reports error and disables old main auto", func(t *testing.T) {
		sf := setup(t)
		fb := &faultRepoBackend{Env: sf.f.envFor("A"), writeRepoErr: true}
		out := New(fb).RunRepo("revoke", nil, "rr")
		if out["exit"] != 2 || out["authorityRevoked"] != false || out["autoRevoked"] != true {
			t.Fatalf("authority write failure misreported: %+v", out)
		}
		if !containsStr(out["reasons"].([]string), "state_error") {
			t.Fatalf("authority write failure reason wrong: %+v", out)
		}
		assertMainNoAutoUpload(t, sf)
	})

	t.Run("authoritative read failure reports error and disables old main auto", func(t *testing.T) {
		sf := setup(t)
		fb := &faultRepoBackend{Env: sf.f.envFor("A"), readRepoErr: true}
		out := New(fb).RunRepo("revoke", nil, "rr")
		if out["exit"] != 2 || out["authorityRevoked"] != false || out["autoRevoked"] != true {
			t.Fatalf("authority read failure misreported: %+v", out)
		}
		assertMainNoAutoUpload(t, sf)
	})

	t.Run("secondary auto cleanup read failure after authority revoke blocks main auto", func(t *testing.T) {
		sf := setup(t)
		fb := &faultRepoBackend{Env: sf.f.envFor("A"), readAutoErr: true}
		out := New(fb).RunRepo("revoke", nil, "rr")
		if out["exit"] != 2 || out["authorityRevoked"] != true || out["autoRevoked"] != false {
			t.Fatalf("secondary read failure misreported success: %+v", out)
		}
		if _, ok := out["cleanupError"]; !ok {
			t.Fatalf("secondary cleanup error not reported: %+v", out)
		}
		assertMainNoAutoUpload(t, sf)
	})

	t.Run("secondary auto cleanup write failure after authority revoke blocks main auto", func(t *testing.T) {
		sf := setup(t)
		fb := &faultRepoBackend{Env: sf.f.envFor("A"), writeAutoErr: true}
		out := New(fb).RunRepo("revoke", nil, "rr")
		if out["exit"] != 2 || out["authorityRevoked"] != true || out["autoRevoked"] != false {
			t.Fatalf("secondary write failure misreported success: %+v", out)
		}
		assertMainNoAutoUpload(t, sf)
	})

	t.Run("concurrent check during authority-updated window cannot upload", func(t *testing.T) {
		sf := setup(t)
		done := make(chan core.CheckOutput, 1)
		fb := &faultRepoBackend{Env: sf.f.envFor("A"), writeAutoErr: true}
		started := false
		fb.onRepoWriteDone = func() {
			started = true
			go func() {
				done <- sf.f.check("A", CheckRequest{Mode: "full"})
			}()
		}
		out := New(fb).RunRepo("revoke", nil, "rr")
		if !started || out["exit"] != 2 || out["authorityRevoked"] != true {
			t.Fatalf("partial revoke window not exercised or misreported: started=%v out=%+v", started, out)
		}
		var checkOut core.CheckOutput
		select {
		case checkOut = <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("concurrent check did not finish after revoke released lock")
		}
		if checkOut.RemoteRun != nil || len(sf.f.scannerObservations()) != 0 || len(sf.s1.requests()) != 0 {
			t.Fatalf("concurrent check uploaded during partial revoke window: %+v", checkOut)
		}
	})
}
