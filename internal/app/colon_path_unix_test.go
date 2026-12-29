//go:build !windows

package app_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Lixiuxiu559/xMochi/internal/app"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func TestCheckExecutesToolWithPOSIXColonPath(t *testing.T) {
	h := newHarness(t)
	colonRel := "tools/check:local.sh"
	colonPath := filepath.Join(h.root, filepath.FromSlash(colonRel))
	toolData, err := os.ReadFile(h.toolBin)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, colonPath, string(toolData), 0o755)
	writeFile(t, h.srcPath, violatingSource, 0o644)

	cfgRaw, err := os.ReadFile(h.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(cfgRaw, &cfg); err != nil {
		t.Fatal(err)
	}
	chk := cfg["checks"].([]any)[0].(map[string]any)
	argv := chk["argv"].([]any)
	argv[0] = colonRel
	chk["argv"] = argv
	chk["inputs"] = []any{colonRel}
	cfgOut, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, h.cfgPath, string(cfgOut)+"\n", 0o644)

	trustPath := filepath.Join(h.state, "trust.json")
	trustRaw, err := os.ReadFile(trustPath)
	if err != nil {
		t.Fatal(err)
	}
	var trust map[string]any
	if err := json.Unmarshal(trustRaw, &trust); err != nil {
		t.Fatal(err)
	}
	proj := trust["projects"].(map[string]any)["demo"].(map[string]any)
	checkTrust := proj["checks"].(map[string]any)["refund"].(map[string]any)
	checkTrust["argv"] = []any{colonRel, "--json", "--log", h.logPath}
	checkTrust["executionFiles"] = map[string]any{colonRel: core.DigestBytes(toolData)}
	trustOut, err := json.MarshalIndent(trust, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, trustPath, string(trustOut)+"\n", 0o600)

	out := h.check(app.CheckRequest{Mode: "full"})
	if out.Exit != 1 || out.Status != "violation" || len(out.Items) != 1 {
		t.Fatalf("colon-path check should execute and report violation/exit 1: %+v", out)
	}
	item := out.Items[0]
	if item.State != "findings" || item.ChildExit == nil || *item.ChildExit != 1 || len(item.Issues) != 1 {
		t.Fatalf("colon-path check item wrong: %+v", item)
	}
	if h.logLines() != 1 {
		t.Fatalf("colon-path tool was not executed once: log lines=%d", h.logLines())
	}
}
