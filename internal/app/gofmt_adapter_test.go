package app

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lixiuxiu559/xMochi/internal/adapter"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func TestGofmtReportMarshalRoundTrip(t *testing.T) {
	rep := &core.Report{
		Complete: true, Analysis: "Go", Rule: "gofmt", Version: "1", Tool: core.GoFormatTool,
		Environment: []string{}, Covered: []string{"a.go", "dir/b.go"},
		Findings: []core.Finding{{
			Path: "a.go", Severity: "error", Object: "gofmt", Expression: "format",
			Basis: "Go file is not formatted with gofmt", Fix: "gofmt -w -- a.go",
		}},
		Metrics: []core.ReportMetric{},
	}
	raw, err := marshalGofmtReport(rep)
	if err != nil {
		t.Fatal(err)
	}
	parsed, xe := adapter.ParseReport(raw)
	if xe != nil {
		t.Fatalf("normalized report must satisfy strict json-v1 ParseReport: %v (%s)", xe, raw)
	}
	if !parsed.Complete || parsed.Tool != core.GoFormatTool || len(parsed.Covered) != 2 ||
		parsed.Total != 1 || len(parsed.Findings) != 1 || parsed.Findings[0].Fix != "gofmt -w -- a.go" {
		t.Fatalf("round trip mismatch: %+v", parsed)
	}
	if parsed.Tests != nil || len(parsed.Metrics) != 0 {
		t.Fatalf("gofmt report must not invent tests/metrics: %+v", parsed)
	}
}

func TestGofmtChunkingAndOutputParsing(t *testing.T) {
	files := make([]string, 0, 150)
	for i := 0; i < 150; i++ {
		files = append(files, "pkg/file.go")
	}
	// Use unique names in the actual chunk check below; repeated names still
	// exercise count splitting.
	chunks := gofmtChunkFiles(files, 32)
	if len(chunks) < 3 {
		t.Fatalf("expected argument chunking, got %d chunks", len(chunks))
	}
	for i, c := range chunks {
		if len(c) == 0 || len(c) > gofmtMaxChunkFiles {
			t.Fatalf("chunk %d invalid size %d", i, len(c))
		}
	}
	long := strings.Repeat("a", 20000)
	chunks = gofmtChunkFiles([]string{long + "1.go", long + "2.go"}, 100)
	if len(chunks) != 2 {
		t.Fatalf("byte-limit chunking expected 2 chunks, got %d", len(chunks))
	}
	weird := "line\nbreak.go"
	chunks = gofmtChunkFiles([]string{"a.go", weird, "b.go"}, 32)
	if len(chunks) != 3 || len(chunks[0]) != 1 || chunks[0][0] != "a.go" || chunks[1][0] != weird || chunks[2][0] != "b.go" {
		t.Fatalf("CR/LF path must be isolated: %#v", chunks)
	}
	workdir := filepath.Join(t.TempDir(), "work")
	chunk := []string{"a.go", "dir/b.go"}
	unformatted, ok := parseGofmtChunkOutput([]byte("a.go\n"), chunk, workdir)
	if !ok || len(unformatted) != 1 || !unformatted["a.go"] {
		t.Fatalf("relative output parse failed: %v %v", ok, unformatted)
	}
	absOut := filepath.Join(workdir, "dir", "b.go") + "\n"
	unformatted, ok = parseGofmtChunkOutput([]byte(absOut), chunk, workdir)
	if !ok || !unformatted["dir/b.go"] {
		t.Fatalf("absolute output mapping failed: %v %v", ok, unformatted)
	}
	for _, bad := range []string{"unknown.go\n", "a.go\na.go\n", "\n", "a.go\n\n"} {
		if _, ok := parseGofmtChunkOutput([]byte(bad), chunk, workdir); ok {
			t.Fatalf("invalid output %q accepted", bad)
		}
	}
	newlineChunk := []string{weird}
	if m, ok := parseGofmtChunkOutput([]byte(weird+"\n"), newlineChunk, workdir); !ok || !m[weird] {
		t.Fatalf("newline path output rejected: %v %v", ok, m)
	}
	if m, ok := parseGofmtChunkOutput([]byte(""), newlineChunk, workdir); !ok || len(m) != 0 {
		t.Fatalf("empty output for clean newline path rejected: %v %v", ok, m)
	}
	if _, ok := parseGofmtChunkOutput([]byte(weird+"x\n"), newlineChunk, workdir); ok {
		t.Fatal("mismatched newline path output accepted")
	}
}

func TestGofmtFixHintDisplay(t *testing.T) {
	cases := map[string]string{
		"main.go":              "gofmt -w -- main.go",
		"sub dir/bad space.go": "gofmt -w -- 'sub dir/bad space.go'",
		"a'b.go":               "gofmt -w -- 'a'\\''b.go'",
		"line\nbreak.go":       "gofmt -w -- \"line\\nbreak.go\"",
	}
	for in, want := range cases {
		if got := gofmtFixHint(in); got != want {
			t.Fatalf("fix hint for %q = %q, want %q", in, got, want)
		}
	}
}

func TestGofmtConfigAndTrustValidation(t *testing.T) {
	cfgJSON := `{
  "schema":1,"project":"p","modules":[{"id":"root","root":".","dependsOn":[]}],
  "checks":[{"id":"fmt","module":"root","analysis":"Go","rule":"gofmt","version":"1","required":true,
    "scope":["."],"argv":["gofmt","-l"],"report":"gofmt-v1","tests":false,"findingExits":[],"severity":"error","timeoutSeconds":30}]
}`
	cfg, xe := adapter.ParseConfig([]byte(cfgJSON))
	if xe != nil {
		t.Fatalf("valid gofmt config rejected: %v", xe)
	}
	chk := cfg.Checks[0]
	rootDir := t.TempDir()
	trustDoc := map[string]any{
		"schema": 1,
		"projects": map[string]any{"p": map[string]any{
			"root": rootDir, "producer": "local-runner", "profile": "xmochi-local-v1",
			"checks": map[string]any{"fmt": map[string]any{
				"argv": []any{"gofmt", "-l"}, "tool": "gofmt@1", "adapter": "gofmt@1",
				"ruleDigest": core.GoFormatRuleDigest(), "scope": []any{"."},
			}},
		}},
	}
	trustJSON, _ := json.Marshal(trustDoc)
	tf, xe := adapter.ParseTrust(trustJSON)
	if xe != nil {
		t.Fatalf("valid gofmt trust rejected: %v", xe)
	}
	good := tf.Projects["p"]
	rc := resolveCheckPolicy(rootDir, cfg, &good, chk, &core.Snapshot{Files: map[string]*core.SnapshotFile{}, Unsafe: map[string]string{}})
	if rc.AuthCode != "" || !rc.HasTrusted || rc.Adapter != core.GoFormatAdapter || !core.EqualStrings(rc.Scope, chk.Scope) {
		t.Fatalf("valid gofmt policy rejected: %+v", rc)
	}
	// Scope drift in trust must block.
	bad := tf.Projects["p"]
	tcBad := bad.Checks["fmt"]
	tcBad.Scope = nil
	bad.Checks["fmt"] = tcBad
	rc = resolveCheckPolicy(rootDir, cfg, &bad, chk, &core.Snapshot{Files: map[string]*core.SnapshotFile{}, Unsafe: map[string]string{}})
	if rc.AuthCode != "untrusted_command" {
		t.Fatalf("gofmt trust without matching scope should be untrusted_command: %+v", rc)
	}
	// Invalid gofmt config shapes are rejected at parse time.
	for name, raw := range map[string]string{
		"tests":   strings.Replace(cfgJSON, `"tests":false`, `"tests":true`, 1),
		"argv":    strings.Replace(cfgJSON, `["gofmt","-l"]`, `["gofmt","-w"]`, 1),
		"metrics": strings.Replace(cfgJSON, `"timeoutSeconds":30}`, `"timeoutSeconds":30,"metrics":[{"name":"lineCoverage","required":false,"unit":"%"}]}`, 1),
	} {
		if _, e := adapter.ParseConfig([]byte(raw)); e == nil {
			t.Fatalf("invalid gofmt config %s accepted", name)
		}
	}
}
