package adapter

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func TestRunProcessAfterStartExactlyOnceOnAllExitPaths(t *testing.T) {
	base := t.TempDir()
	failPath := filepath.Join(base, "not-a-dir")
	if err := os.WriteFile(failPath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	scratch := filepath.Join(base, "scratch")
	closedCancel := make(chan struct{})
	close(closedCancel)
	cases := []struct {
		name string
		spec core.ExecSpec
	}{
		{"empty argv", core.ExecSpec{ScratchRoot: scratch}},
		{"scratch unset", core.ExecSpec{Argv: []string{exe}}},
		{"scratch mkdir failure", core.ExecSpec{Argv: []string{exe}, ScratchRoot: failPath}},
		{"cancel before scratch", core.ExecSpec{Argv: []string{exe}, ScratchRoot: scratch, Cancel: closedCancel}},
		{"explicit missing executable", core.ExecSpec{Argv: []string{exe}, ScratchRoot: scratch, Executable: filepath.Join(base, "missing-exe")}},
		{"normal start", core.ExecSpec{Argv: []string{exe, "-test.run=^$"}, Executable: exe, Dir: base, ScratchRoot: scratch, Timeout: 30_000_000_000, MaxStdout: 1 << 20, MaxStderr: 1 << 20}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			count := 0
			spec := tc.spec
			spec.AfterStart = func() { count++ }
			res := RunProcess(spec)
			if count != 1 {
				t.Fatalf("AfterStart must run exactly once, got %d (result=%+v)", count, res)
			}
			if tc.name == "normal start" && (!res.HasExit || res.ExitCode != 0) {
				t.Fatalf("normal process should start and exit 0: %+v", res)
			}
		})
	}
}
