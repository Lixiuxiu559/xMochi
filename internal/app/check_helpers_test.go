package app

import (
	"testing"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func TestValidateReportRules(t *testing.T) {
	req := core.Requirements{Report: "json-v1", Required: true, TestsRequired: true, Severity: "error",
		FindingExits: []int{1}, Attachments: []core.AttachmentReq{}, Metrics: []core.MetricReq{}}
	chk := core.Check{ID: "refund", Module: "root", Analysis: "Java", Rule: "paid-only", Version: "1"}
	base := func() *core.Report {
		return &core.Report{Complete: true, Analysis: "Java", Rule: "paid-only", Version: "1", Tool: "t@1",
			Environment: []string{"JDK 17.0.18"}, Covered: []string{"a.java"}, Tests: &core.ReportTests{Executed: 2}, Total: 0, Findings: []core.Finding{}}
	}
	expected := []string{"a.java", "b.java"}
	if e := validateReport(base(), expected, req, chk, "t@1"); e == nil || e.Code != "scope_incomplete" {
		t.Fatalf("missing covered expected scope_incomplete: %v", e)
	}
	r := base()
	r.Covered = []string{"a.java", "b.java"}
	r.Complete = false
	if e := validateReport(r, expected, req, chk, "t@1"); e == nil || e.Code != "incomplete_report" {
		t.Fatalf("incomplete report expected: %v", e)
	}
	r = base()
	r.Covered = []string{"a.java", "b.java"}
	r.Tests = nil
	if e := validateReport(r, expected, req, chk, "t@1"); e == nil || e.Code != "tests_missing" {
		t.Fatalf("tests missing expected: %v", e)
	}
	r = base()
	r.Covered = []string{"a.java", "b.java"}
	r.Tests = &core.ReportTests{Executed: 2, Skipped: 2}
	if e := validateReport(r, expected, req, chk, "t@1"); e == nil || e.Code != "zero_tests" {
		t.Fatalf("all skipped expected zero_tests: %v", e)
	}
	r = base()
	r.Covered = []string{"a.java", "b.java"}
	r.Tool = "other@1"
	if e := validateReport(r, expected, req, chk, "t@1"); e == nil || e.Code != "report_mismatch" {
		t.Fatalf("tool mismatch expected: %v", e)
	}
	// Nonzero finding exit only valid with matching findings in findingExits.
	r = base()
	r.Covered = []string{"a.java", "b.java"}
	r.Tests = nil
	reqNoTests := req
	reqNoTests.TestsRequired = false
	if e := validateChildExit(1, r, reqNoTests); e == nil || e.Code != "exit_report_mismatch" {
		t.Fatalf("nonzero exit without findings should be rejected: %v", e)
	}
	if e := validateChildExit(2, r, reqNoTests); e == nil || e.Code != "unexpected_exit" {
		t.Fatalf("disallowed exit should be rejected: %v", e)
	}
}

func TestFinalizeMetricsAndThresholds(t *testing.T) {
	chk := core.Check{ID: "refund", Module: "root", Analysis: "Java", Rule: "paid-only", Version: "1"}
	metricVal := 75.0
	rep := &core.Report{Complete: true, Analysis: "Java", Rule: "paid-only", Version: "1", Tool: "t@1",
		Environment: []string{}, Covered: []string{"a.java"}, Tests: &core.ReportTests{Executed: 1},
		Findings: []core.Finding{}, Metrics: []core.ReportMetric{{Name: "lineCoverage", Value: &metricVal, Unit: "%", Source: strptr("JaCoCo")}}}
	// No threshold, optional missing complexity -> optional null reason, pass.
	req := core.Requirements{Required: true, TestsRequired: true, Severity: "error",
		Metrics: []core.MetricReq{
			{Name: "lineCoverage", Required: false, Unit: "%"},
			{Name: "cyclomatic", Required: false, Unit: "count"},
		}}
	fin := finalizeEvidence(rep, req, chk, "1", nil, "", false)
	if fin.IncompleteReason != "" || fin.State != "clean" || fin.Blocking {
		t.Fatalf("optional metrics should pass: %+v", fin)
	}
	if len(fin.Metrics) != 2 {
		t.Fatalf("metrics outputs: %+v", fin.Metrics)
	}
	for _, m := range fin.Metrics {
		if m.Name == "lineCoverage" && (m.Value == nil || *m.Value != 75 || m.Source == nil || *m.Source != "JaCoCo") {
			t.Fatalf("coverage value/source wrong: %+v", m)
		}
		if m.Name == "cyclomatic" && (m.Value != nil || m.Reason == nil || *m.Reason != "not_produced") {
			t.Fatalf("missing complexity must be null with reason, never zero: %+v", m)
		}
	}
	// Coverage threshold 80 -> violation exit1 reason threshold_failed.
	op := "gte"
	lim := "80"
	req.Metrics[0].Op = &op
	req.Metrics[0].Limit = &lim
	fin = finalizeEvidence(rep, req, chk, "1", nil, "", false)
	if !fin.Blocking || fin.State != "findings" || fin.Reason != "threshold_failed" {
		t.Fatalf("coverage threshold should block: %+v", fin)
	}
	// Required complexity missing -> incomplete metric_missing exit2.
	req.Metrics[0].Op, req.Metrics[0].Limit = nil, nil
	req.Metrics[1].Required = true
	fin = finalizeEvidence(rep, req, chk, "1", nil, "", false)
	if fin.IncompleteReason != "metric_missing" || fin.State != "incomplete" {
		t.Fatalf("required missing metric should be incomplete: %+v", fin)
	}
}

func TestComputeImpactPropagationAndUnknown(t *testing.T) {
	depsAPI := []string{"shared"}
	depsTests := []string{"api"}
	cfg := &core.Config{Modules: []core.Module{
		{ID: "shared", Root: "shared", DependsOn: &[]string{}},
		{ID: "api", Root: "api", DependsOn: &depsAPI},
		{ID: "api-tests", Root: "api-tests", DependsOn: &depsTests},
		{ID: "jobs", Root: "jobs", DependsOn: &[]string{}},
	}}
	imp := computeImpact(cfg, []string{"shared/util.go"}, map[string][]string{"shared/util.go": {"unstaged"}}, true)
	for _, m := range []string{"shared", "api", "api-tests"} {
		if !imp.ImpactedModules[m] {
			t.Fatalf("module %s should be impacted: %+v", m, imp)
		}
	}
	if imp.ImpactedModules["jobs"] {
		t.Fatalf("independent jobs should not be impacted: %+v", imp)
	}
	foundVia := false
	for _, im := range imp.Impact {
		if im.Module == "api-tests" && len(im.Via) == 3 && im.Via[0] == "shared" && im.Via[2] == "api-tests" && len(im.Layers) == 1 {
			foundVia = true
		}
	}
	if !foundVia {
		t.Fatalf("expected via path/layers for api-tests: %+v", imp.Impact)
	}
	// Unknown dependencies expand conservatively and mark reason.
	unknown := cfg.Modules
	unknown = append(append([]core.Module{}, unknown...), core.Module{ID: "mystery", Root: "mystery", DependsOn: nil})
	cfg2 := &core.Config{Modules: unknown}
	imp2 := computeImpact(cfg2, []string{"shared/util.go"}, nil, false)
	if !imp2.ImpactedModules["mystery"] {
		t.Fatalf("unknown dependency module should be conservatively included: %+v", imp2.Impact)
	}
	foundUnknownReason := false
	for _, im := range imp2.Impact {
		if im.Module == "mystery" && im.Reason == "unknown_dependencies" {
			foundUnknownReason = true
		}
	}
	if !foundUnknownReason {
		t.Fatalf("expected unknown_dependencies reason: %+v", imp2.Impact)
	}
}

func strptr(s string) *string { return &s }
