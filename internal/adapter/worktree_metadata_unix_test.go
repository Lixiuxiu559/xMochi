//go:build !windows

package adapter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorktreeMetadataCombinedGitCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name, first, exit, rootSuffix, want string
		noGit, wantIdentity                 bool
		wantCalls                           int
	}{
		{"ordinary-single-call", "printf 'true\\nfalse\\n%s\\n.git\\n.git\\n' \"$root\"", "", "root", "ok", false, true, 1},
		{"lf-terminated-control", "printf 'true\\nfalse\\n%s\\n.git\\n.git\\n' \"$root\"", "", "root", "ok", false, true, 1},
		{"no-final-lf-rejected", "printf 'true\\nfalse\\n%s\\n.git\\n.git' \"$root\"", "", "root", "repo_unavailable", false, false, 1},
		{"crlf-single-call", "printf 'true\\r\\nfalse\\r\\n%s\\r\\n.git\\r\\n.git\\r\\n' \"$root\"", "", "root", "ok", false, true, 1},
		{"spaces-and-unicode", "printf 'true\\nfalse\\n%s\\n.git\\n.git\\n' \"$root\"", "", "项目 local", "ok", false, true, 1},
		{"newline-in-root-fallback", "printf 'true\\nfalse\\n%s\\n.git\\n.git\\n' \"$root\"", "", "first\nsecond", "ok", false, true, 6},
		{"missing-line-rejected", "printf 'true\\nfalse\\n%s\\n.git\\n' \"$root\"", "", "root", "repo_unavailable", false, false, 1},
		{"empty-common-rejected", "printf 'true\\nfalse\\n%s\\n.git\\n\\n' \"$root\"", "", "root", "repo_unavailable", false, false, 1},
		{"bare-rejected", "printf 'false\\ntrue\\n%s\\n.git\\n.git\\n' \"$root\"", "", "root", "repo_unavailable", false, false, 1},
		{"wrong-top-rejected", "printf 'true\\nfalse\\n%s/wrong\\n.git\\n.git\\n' \"$root\"", "", "root", "repo_unavailable", false, false, 1},
		{"nonzero-with-output-rejected", "printf 'true\\nfalse\\n%s\\n.git\\n.git\\n' \"$root\"", "exit 128", "root", "repo_unavailable", false, false, 1},
		{"missing-git-repo-unavailable", "", "", "root", "repo_unavailable", true, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			root := filepath.Join(base, tc.rootSuffix)
			bin := filepath.Join(base, "bin")
			if err := os.MkdirAll(filepath.Join(root, ".git"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(bin, 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin)
			callsPath := filepath.Join(bin, "calls.log")
			if !tc.noGit {
				shell := `#!/bin/sh
dir=${0%/*}
root=$3
shift 8
n=$#
printf 'CALL %s\n' "$*" >> "$dir/calls.log"
case "$1" in
--is-inside-work-tree)
 if [ "$n" -gt 1 ]; then
  ` + tc.first + `
  ` + tc.exit + `
 else
  printf 'true\n'
 fi;;
--is-bare-repository) printf 'false\n';;
--show-toplevel) printf '%s\n' "$root";;
--git-dir|--git-common-dir) printf '.git\n';;
*) printf 'unexpected git invocation: %s\n' "$*" >&2; exit 64;;
esac
`
				if err := os.WriteFile(filepath.Join(bin, "git"), []byte(shell), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			got, xerr := inspectWorktree(root)
			code := "ok"
			if xerr != nil {
				code = xerr.Code
			}
			if code != tc.want {
				t.Fatalf("status %s, want %s (err=%+v)", code, tc.want, xerr)
			}
			if (got != nil) != tc.wantIdentity {
				t.Fatalf("identity present=%v, want %v", got != nil, tc.wantIdentity)
			}
			raw, err := os.ReadFile(callsPath)
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			calls := 0
			for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
				if strings.TrimSpace(line) != "" {
					calls++
				}
			}
			if calls != tc.wantCalls {
				t.Fatalf("git invocation count=%d, want %d (log=%q)", calls, tc.wantCalls, raw)
			}
			if tc.name == "newline-in-root-fallback" {
				lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
				if len(lines) != 6 || !strings.Contains(lines[0], "CALL --is-inside-work-tree --is-bare-repository --show-toplevel --git-dir --git-common-dir") {
					t.Fatalf("expected one combined query then five independent fallbacks, got %q", raw)
				}
				for i, flag := range []string{"--is-inside-work-tree", "--is-bare-repository", "--show-toplevel", "--git-dir", "--git-common-dir"} {
					if lines[i+1] != "CALL "+flag {
						t.Fatalf("fallback call %d wrong: %q", i+1, lines[i+1])
					}
				}
			}
			if tc.name == "ordinary-single-call" && !strings.Contains(string(raw), "CALL --is-inside-work-tree --is-bare-repository --show-toplevel --git-dir --git-common-dir") {
				t.Fatalf("normal path did not use the single combined Git query: %q", raw)
			}
		})
	}
}
