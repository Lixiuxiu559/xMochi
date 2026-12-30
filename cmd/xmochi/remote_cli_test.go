package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func TestParseCheckRemoteFlags(t *testing.T) {
	req, msg := parseCheck([]string{"--full", "--remote-scan", "--scanner", "/opt/sonar/bin/sonar-scanner", "--remote-timeout", "2m30s"})
	if msg != "" || !req.RemoteScan || req.Scanner != "/opt/sonar/bin/sonar-scanner" || req.RemoteTimeout != 150*time.Second || req.Mode != "full" {
		t.Fatalf("remote flags parse wrong: %+v msg=%q", req, msg)
	}
	req, msg = parseCheck([]string{"--remote-scan"})
	if msg != "" || !req.RemoteScan || req.Scanner != "" || req.RemoteTimeout != 0 {
		t.Fatalf("bare remote-scan parse wrong: %+v msg=%q", req, msg)
	}
	req, msg = parseCheck([]string{"--remote-scan", "--scanner=/abs/scanner", "--remote-timeout=1s"})
	if msg != "" || req.Scanner != "/abs/scanner" || req.RemoteTimeout != time.Second {
		t.Fatalf("equals form parse wrong: %+v msg=%q", req, msg)
	}
	for _, bad := range [][]string{
		{"--scanner", "/abs/scanner"},
		{"--remote-timeout", "1s"},
		{"--remote-scan", "--remote-timeout", "0s"},
		{"--remote-scan", "--remote-timeout", "bad"},
		{"--remote-scan", "--scanner"},
		{"--remote-scan", "--scanner="},
	} {
		if _, msg := parseCheck(bad); msg == "" {
			t.Fatalf("expected parse error for %v", bad)
		}
	}
}

func TestRenderCheckRemoteRunNoSecrets(t *testing.T) {
	gate := "OK"
	version := "4.8.1.3023"
	out := core.CheckOutput{
		Schema: 1, Command: "check", Run: "r1", Project: func() *string { s := "A"; return &s }(),
		Status: "pass", Exit: 0, Reasons: []string{},
		Scope:     &core.Scope{Requested: "full", Actual: func() *string { s := "full"; return &s }(), BaseArg: nil, Base: nil, Target: nil, Reason: nil, Changes: []string{}, Modules: []string{}, Impact: []core.Impact{}},
		Remote:    &core.RemoteStatus{State: "unverified", Reasons: []string{"fact_missing"}},
		RemoteRun: &core.RemoteRun{State: "ok", Gate: &gate, Reasons: []string{}, Next: "", ScannerVersion: &version},
		Items:     []core.Item{},
	}
	text := renderCheck(out)
	for _, want := range []string{"remoteRun: state=ok", "gate=\"OK\"", "scannerVersion=\"4.8.1.3023\"", "exit 0"} {
		if !strings.Contains(text, want) {
			t.Fatalf("terminal render missing %q: %s", want, text)
		}
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("json invalid: %v", err)
	}
	rr, ok := doc["remoteRun"].(map[string]any)
	if !ok || rr["state"] != "ok" || rr["gate"] != "OK" {
		t.Fatalf("JSON remoteRun missing/wrong: %s", raw)
	}
	// Failure output includes actionable next and never arbitrary diagnostics.
	blocked := out
	blocked.Status = "incomplete"
	blocked.Exit = 2
	blocked.Reasons = []string{"portal_auth_required"}
	blocked.RemoteRun = &core.RemoteRun{State: "blocked", Gate: nil, Reasons: []string{"portal_auth_required"}, Next: remoteNextStaticForTest()}
	text = renderCheck(blocked)
	if !strings.Contains(text, "next:") || strings.Contains(text, "SYNTH_MARKER_LEAK") {
		t.Fatalf("blocked terminal output wrong: %s", text)
	}
}

func remoteNextStaticForTest() string {
	return "确认受信服务来源与路径前缀指向 SonarQube 本身而非门户或登录入口；已停止，未跟随跳转、未转发凭据、未提交扫描。"
}
