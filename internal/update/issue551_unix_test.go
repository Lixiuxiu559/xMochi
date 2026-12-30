//go:build !windows

package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func issue551OldData() []byte {
	return []byte("#!/bin/sh\n# XMOCHI-OLD-551\necho old-binary-551\n")
}

func issue551NewData() []byte {
	return []byte("#!/bin/sh\n# XMOCHI-NEW-551\necho new-binary-551\n")
}

func issue551CorruptData() []byte {
	return []byte("#!/bin/sh\n# XMOCHI-CORRUPT-551\necho corrupt-binary-551\n")
}

func issue551PreexistingData() []byte {
	return []byte("#!/bin/sh\n# XMOCHI-PREEXISTING-551\necho preexisting-551\n")
}

func issue551Archive(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "xmochi", Mode: 0o755, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func issue551Server(t *testing.T, newData []byte) *httptest.Server {
	t.Helper()
	assetName, ok := AssetName(runtime.GOOS, runtime.GOARCH)
	if !ok {
		t.Fatalf("unsupported test runtime %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	archive := issue551Archive(t, newData)
	sum := sha256Hex(archive)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			_, _ = w.Write([]byte(`{"tag_name":"v1.2.0","draft":false,"prerelease":false}`))
		case "/download/v1.2.0/checksums.txt":
			fmt.Fprintf(w, "%s  %s\n", sum, assetName)
		case "/download/v1.2.0/" + assetName:
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	return srv
}

func issue551Opts(srv *httptest.Server, target string) Options {
	return Options{
		CurrentVersion:  "v1.1.0",
		APIURL:          srv.URL + "/releases/latest",
		DownloadBaseURL: srv.URL + "/download",
		GOOS:            runtime.GOOS,
		GOARCH:          runtime.GOARCH,
		ExecutablePath:  target,
		MetadataTimeout: 2 * time.Second,
		DownloadTimeout: 2 * time.Second,
	}
}

func issue551WriteFile(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

type issue551PathStyle struct {
	name string
	dir  string
	file string
}

var issue551PathStyles = []issue551PathStyle{
	{name: "ordinary", dir: "bin", file: "xmochi"},
	{name: "literal-dollar", dir: "bin $UNSET551", file: "xmochi $UNSET551"},
	{name: "space-quote", dir: `bin with spaces and 'single' and "double"`, file: `xmochi "local"`},
}

func issue551Setup(t *testing.T, style issue551PathStyle) (dir, target, preexisting string, oldData, preData []byte) {
	t.Helper()
	root := t.TempDir()
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(realRoot, style.dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	target = filepath.Join(dir, style.file)
	oldData = issue551OldData()
	preData = issue551PreexistingData()
	issue551WriteFile(t, target, oldData, 0o751)
	preexisting = filepath.Join(dir, ".xmochi-old-preexisting")
	issue551WriteFile(t, preexisting, preData, 0o744)
	return dir, target, preexisting, oldData, preData
}

func issue551AssertFile(t *testing.T, path string, wantData []byte, wantMode os.FileMode) {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("lstat %q: %v", path, err)
	}
	if !fi.Mode().IsRegular() {
		t.Fatalf("%q is not a regular file: %v", path, fi.Mode())
	}
	if fi.Mode().Perm() != wantMode {
		t.Fatalf("%q mode=%04o want=%04o", path, fi.Mode().Perm(), wantMode)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %q: %v", path, err)
	}
	if !bytes.Equal(got, wantData) || sha256Hex(got) != sha256Hex(wantData) {
		t.Fatalf("%q content/hash mismatch: got=%s want=%s", path, sha256Hex(got), sha256Hex(wantData))
	}
}

func issue551AssertPreexisting(t *testing.T, path string, preData []byte) {
	t.Helper()
	issue551AssertFile(t, path, preData, 0o744)
}

func issue551Backups(t *testing.T, dir, preexisting string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), ".xmochi-old-") {
			continue
		}
		p := filepath.Join(dir, entry.Name())
		if p != preexisting {
			found = append(found, p)
		}
	}
	sort.Strings(found)
	return found
}

func issue551Staging(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".xmochi-update-") {
			found = append(found, entry.Name())
		}
	}
	return found
}

func issue551RunTarget(t *testing.T, target string) string {
	t.Helper()
	out, err := exec.Command(target).CombinedOutput()
	if err != nil {
		t.Fatalf("run %q: %v output=%q", target, err, out)
	}
	return strings.TrimSpace(string(out))
}

func issue551RunShell(t *testing.T, command, dir string) (string, int, string) {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LC_ALL=C"}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else {
			t.Fatalf("run /bin/sh: %v", err)
		}
	}
	return stdout.String(), code, stderr.String()
}

func issue551RequirePerl(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("perl")
	if err != nil {
		t.Skipf("optional recovery tool perl unavailable: %v", err)
	}
	return p
}

func issue551RunRecoveryShell(t *testing.T, command, dir, pathEnv string, extraEnv ...string) (int, string) {
	t.Helper()
	if pathEnv == "" {
		pathEnv = "/usr/bin:/bin:/usr/sbin:/sbin"
	}
	script := command + "\n__xmochi551_rc=$?\nprintf 'XM551_OUTER_OK\\n'\nprintf 'XM551_RC=%s\\n' \"$__xmochi551_rc\"\n"
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Dir = dir
	env := []string{"PATH=" + pathEnv, "LC_ALL=C"}
	env = append(env, extraEnv...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("run /bin/sh recovery: %v output=%q", err, out)
		}
	}
	text := string(out)
	if !strings.Contains(text, "XM551_OUTER_OK\n") {
		t.Fatalf("outer shell did not continue after recovery command: command=%q output=%q", command, text)
	}
	idx := strings.LastIndex(text, "XM551_RC=")
	if idx < 0 {
		t.Fatalf("missing recovery status marker: %q", text)
	}
	rest := text[idx+len("XM551_RC="):]
	line := rest
	if j := strings.IndexByte(rest, '\n'); j >= 0 {
		line = rest[:j]
	}
	rc, convErr := strconv.Atoi(strings.TrimSpace(line))
	if convErr != nil {
		t.Fatalf("bad recovery exit status %q: %v output=%q", line, convErr, text)
	}
	return rc, text
}

func issue551RecoveryCommand(t *testing.T, message string) string {
	t.Helper()
	const marker = "restore manually: "
	idx := strings.Index(message, marker)
	if idx < 0 {
		t.Fatalf("message has no recovery command: %q", message)
	}
	command := message[idx+len(marker):]
	if strings.TrimSpace(command) == "" {
		t.Fatalf("empty recovery command: %q", message)
	}
	return command
}

type issue551Tracker struct {
	renameCalls       []string
	lstatCalls        int
	removeCalls       int
	removeBackupCalls int
	replaceDone       bool
	lstatFaulted      bool
}

func issue551FaultOps(t *testing.T, target, scenario string, blockRollback bool, track *issue551Tracker) updateOps {
	t.Helper()
	ops := defaultUpdateOps()
	ops.lstat = func(path string) (os.FileInfo, error) {
		track.lstatCalls++
		if scenario == "lstat" && path == target && track.replaceDone && !track.lstatFaulted {
			track.lstatFaulted = true
			return nil, &os.PathError{Op: "lstat", Path: path, Err: syscall.EACCES}
		}
		return os.Lstat(path)
	}
	ops.rename = func(oldpath, newpath string) error {
		base := filepath.Base(oldpath)
		track.renameCalls = append(track.renameCalls, base+" -> "+filepath.Base(newpath))
		if strings.HasPrefix(base, ".xmochi-old-") {
			if blockRollback {
				return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: syscall.EACCES}
			}
			return os.Rename(oldpath, newpath)
		}
		if err := os.Rename(oldpath, newpath); err != nil {
			return err
		}
		if strings.HasPrefix(base, ".xmochi-update-") && newpath == target {
			track.replaceDone = true
			switch scenario {
			case "digest":
				if err := os.WriteFile(target, issue551CorruptData(), 0o751); err != nil {
					t.Fatalf("corrupt target: %v", err)
				}
			case "read":
				if err := os.Chmod(target, 0); err != nil {
					t.Fatalf("chmod target: %v", err)
				}
			case "lstat":
			case "mode":
				if err := os.Chmod(target, 0o700); err != nil {
					t.Fatalf("chmod target: %v", err)
				}
			default:
				t.Fatalf("unknown scenario %q", scenario)
			}
		}
		return nil
	}
	ops.remove = func(path string) error {
		track.removeCalls++
		return os.Remove(path)
	}
	ops.removeBackup = func(path string) error {
		track.removeBackupCalls++
		return os.Remove(path)
	}
	return ops
}

func TestIssue551Group1RollbackMatrix(t *testing.T) {
	issue551RequirePerl(t)
	newData := issue551NewData()
	srv := issue551Server(t, newData)
	defer srv.Close()

	scenarios := []string{"digest", "read", "lstat", "mode"}
	causes := map[string]string{
		"digest": "installed file digest does not match downloaded binary",
		"read":   "permission denied",
		"lstat":  "cannot verify installed executable metadata",
		"mode":   "installed executable permissions changed",
	}
	for _, style := range issue551PathStyles {
		for _, scenario := range scenarios {
			for _, result := range []string{"restored", "blocked"} {
				style, scenario, result := style, scenario, result
				t.Run(style.name+"/"+scenario+"/"+result, func(t *testing.T) {
					if scenario == "read" && os.Geteuid() == 0 {
						t.Skip("permission-based read failure requires non-root")
					}
					dir, target, preexisting, oldData, preData := issue551Setup(t, style)
					track := &issue551Tracker{}
					ops := issue551FaultOps(t, target, scenario, result == "blocked", track)
					out := runUpdateWithOps(issue551Opts(srv, target), ops)

					if out.Result != "failed" || out.Reason != "replace_failed" {
						t.Fatalf("outcome = %+v, want failed/replace_failed", out)
					}
					if out.Warning != "" {
						t.Fatalf("unexpected warning: %q", out.Warning)
					}
					if !strings.Contains(out.Message, causes[scenario]) {
						t.Fatalf("message missing cause %q: %q", causes[scenario], out.Message)
					}
					if len(track.renameCalls) != 2 || !strings.HasPrefix(track.renameCalls[1], ".xmochi-old-") {
						t.Fatalf("expected replace + rollback rename, calls=%v", track.renameCalls)
					}
					issue551AssertPreexisting(t, preexisting, preData)

					if result == "restored" {
						if !strings.Contains(out.Message, "previous binary restored") {
							t.Fatalf("restored outcome missing explicit restored hint: %q", out.Message)
						}
						if strings.Contains(out.Message, "previous binary kept at") || strings.Contains(out.Message, "restore manually:") || strings.Contains(out.Message, "rollback failed:") {
							t.Fatalf("restored outcome has rollback/kept wording: %q", out.Message)
						}
						if backups := issue551Backups(t, dir, preexisting); len(backups) != 0 {
							t.Fatalf("rollback success left backups: %v", backups)
						}
						issue551AssertFile(t, target, oldData, 0o751)
						if got := issue551RunTarget(t, target); got != "old-binary-551" {
							t.Fatalf("restored target output=%q", got)
						}
						return
					}

					if strings.Contains(out.Message, "previous binary restored") {
						t.Fatalf("blocked rollback must not claim restored: %q", out.Message)
					}
					if !strings.Contains(out.Message, "rollback failed:") {
						t.Fatalf("blocked rollback missing rollback failure: %q", out.Message)
					}
					backups := issue551Backups(t, dir, preexisting)
					if len(backups) != 1 {
						t.Fatalf("expected one retained backup, got %v (dir=%s)", backups, dir)
					}
					backup := backups[0]
					if !filepath.IsAbs(backup) {
						t.Fatalf("retained backup path is not absolute: %q", backup)
					}
					if !strings.Contains(out.Message, "previous binary kept at "+backup) {
						t.Fatalf("message missing kept backup path %q: %q", backup, out.Message)
					}
					issue551AssertFile(t, backup, oldData, 0o751)

					switch scenario {
					case "digest":
						issue551AssertFile(t, target, issue551CorruptData(), 0o751)
					case "read":
						fi, err := os.Lstat(target)
						if err != nil || fi.Mode().Perm() != 0 {
							t.Fatalf("target after read failure: fi=%v err=%v", fi, err)
						}
						if err := os.Chmod(target, 0o400); err != nil {
							t.Fatal(err)
						}
						got, err := os.ReadFile(target)
						if err != nil || !bytes.Equal(got, newData) {
							t.Fatalf("unreadable target did not keep new bytes: %q %v", got, err)
						}
						if err := os.Chmod(target, 0); err != nil {
							t.Fatal(err)
						}
					case "lstat":
						issue551AssertFile(t, target, newData, 0o751)
					case "mode":
						issue551AssertFile(t, target, newData, 0o700)
					}

					command := issue551RecoveryCommand(t, out.Message)
					if !strings.Contains(command, "perl -e ") || strings.Contains(command, "mv --") || strings.Contains(command, "exit ") {
						t.Fatalf("recovery command is not the exact rename command: %q", command)
					}
					rc, shOut := issue551RunRecoveryShell(t, command, dir, "")
					if rc != 0 {
						t.Fatalf("recovery command failed: rc=%d out=%q command=%q", rc, shOut, command)
					}
					if backups := issue551Backups(t, dir, preexisting); len(backups) != 0 {
						t.Fatalf("recovery left backups: %v", backups)
					}
					issue551AssertFile(t, target, oldData, 0o751)
					if got := issue551RunTarget(t, target); got != "old-binary-551" {
						t.Fatalf("recovered target output=%q", got)
					}
					issue551AssertPreexisting(t, preexisting, preData)

					out2 := runUpdateWithOps(issue551Opts(srv, target), defaultUpdateOps())
					if out2.Result != "updated" || out2.Reason != "" || out2.Warning != "" {
						t.Fatalf("update after manual restore = %+v", out2)
					}
					issue551AssertFile(t, target, newData, 0o751)
					if got := issue551RunTarget(t, target); got != "new-binary-551" {
						t.Fatalf("re-updated target output=%q", got)
					}
					if backups := issue551Backups(t, dir, preexisting); len(backups) != 0 {
						t.Fatalf("re-update left backups: %v", backups)
					}
					if staging := issue551Staging(t, dir); len(staging) != 0 {
						t.Fatalf("re-update left staging files: %v", staging)
					}
					issue551AssertPreexisting(t, preexisting, preData)
				})
			}
		}
	}
}

func TestIssue551Group1NewlineBackslashAndShellQuote(t *testing.T) {
	shellCases := []string{
		"",
		"plain",
		"with space",
		"$UNSET551",
		"single'quote",
		`double"quote`,
		`back\slash`,
		"line\nbreak",
		"mix '$HOME' \"quoted\"\\\nend",
	}
	for i, input := range shellCases {
		quote := posixShellQuote(input)
		out, code, stderr := issue551RunShell(t, "printf '%s' "+quote, t.TempDir())
		if code != 0 || out != input {
			t.Fatalf("case %d input=%q quote=%q out=%q code=%d stderr=%q", i, input, quote, out, code, stderr)
		}
	}

	issue551RequirePerl(t)
	newData := issue551NewData()
	srv := issue551Server(t, newData)
	defer srv.Close()
	style := issue551PathStyle{
		name: "newline-backslash",
		dir:  "bin with \\ and\nnewline",
		file: "xmochi\\name\nlocal",
	}
	dir, target, preexisting, oldData, preData := issue551Setup(t, style)
	track := &issue551Tracker{}
	ops := issue551FaultOps(t, target, "digest", true, track)
	out := runUpdateWithOps(issue551Opts(srv, target), ops)
	if out.Result != "failed" || out.Reason != "replace_failed" {
		t.Fatalf("outcome = %+v", out)
	}
	backup := issue551Backups(t, dir, preexisting)
	if len(backup) != 1 {
		t.Fatalf("retained backups = %v", backup)
	}
	command := issue551RecoveryCommand(t, out.Message)
	if !strings.Contains(command, "perl -e ") || strings.Contains(command, "mv --") || strings.Contains(command, "exit ") {
		t.Fatalf("newline recovery command is not the exact rename command: %q", command)
	}
	if rc, shOut := issue551RunRecoveryShell(t, command, dir, ""); rc != 0 {
		t.Fatalf("newline recovery command failed: rc=%d out=%q command=%q", rc, shOut, command)
	}
	issue551AssertFile(t, target, oldData, 0o751)
	if got := issue551RunTarget(t, target); got != "old-binary-551" {
		t.Fatalf("newline restored output=%q", got)
	}
	if len(issue551Backups(t, dir, preexisting)) != 0 {
		t.Fatalf("newline recovery left backup: %v", backup)
	}
	issue551AssertPreexisting(t, preexisting, preData)
}

func TestIssue551Group1DirectoryUnknownAndMissingStates(t *testing.T) {
	newData := issue551NewData()
	srv := issue551Server(t, newData)
	defer srv.Close()
	style := issue551PathStyles[0]

	t.Run("target-directory", func(t *testing.T) {
		dir, target, preexisting, oldData, preData := issue551Setup(t, style)
		ops := defaultUpdateOps()
		ops.rename = func(oldpath, newpath string) error {
			base := filepath.Base(oldpath)
			if strings.HasPrefix(base, ".xmochi-old-") {
				if err := os.Remove(newpath); err != nil {
					return err
				}
				if err := os.Mkdir(newpath, 0o700); err != nil {
					return err
				}
				return os.Rename(oldpath, newpath)
			}
			if err := os.Rename(oldpath, newpath); err != nil {
				return err
			}
			if strings.HasPrefix(base, ".xmochi-update-") && newpath == target {
				return os.WriteFile(target, issue551CorruptData(), 0o751)
			}
			return nil
		}
		out := runUpdateWithOps(issue551Opts(srv, target), ops)
		if out.Result != "failed" || out.Reason != "replace_failed" {
			t.Fatalf("outcome = %+v", out)
		}
		backups := issue551Backups(t, dir, preexisting)
		if len(backups) != 1 {
			t.Fatalf("expected retained backup, got %v", backups)
		}
		issue551AssertFile(t, backups[0], oldData, 0o751)
		fi, err := os.Lstat(target)
		if err != nil || !fi.IsDir() {
			t.Fatalf("target should be a directory: fi=%v err=%v", fi, err)
		}
		if !strings.Contains(out.Message, "previous binary kept at "+backups[0]) {
			t.Fatalf("message missing kept backup: %q", out.Message)
		}
		if !strings.Contains(out.Message, "is a directory") || !strings.Contains(out.Message, "directory conflict") {
			t.Fatalf("message missing directory conflict guidance: %q", out.Message)
		}
		if strings.Contains(out.Message, "restore manually:") || strings.Contains(out.Message, "mv -- ") {
			t.Fatalf("directory target must not get a direct mv command: %q", out.Message)
		}
		issue551AssertPreexisting(t, preexisting, preData)
	})

	t.Run("target-unknown", func(t *testing.T) {
		dir, target, preexisting, oldData, preData := issue551Setup(t, style)
		unknown := false
		ops := defaultUpdateOps()
		ops.rename = func(oldpath, newpath string) error {
			base := filepath.Base(oldpath)
			if strings.HasPrefix(base, ".xmochi-old-") {
				unknown = true
				return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: syscall.EACCES}
			}
			if err := os.Rename(oldpath, newpath); err != nil {
				return err
			}
			if strings.HasPrefix(base, ".xmochi-update-") && newpath == target {
				return os.WriteFile(target, issue551CorruptData(), 0o751)
			}
			return nil
		}
		ops.lstat = func(path string) (os.FileInfo, error) {
			if unknown && path == target {
				return nil, &os.PathError{Op: "lstat", Path: path, Err: syscall.EACCES}
			}
			return os.Lstat(path)
		}
		out := runUpdateWithOps(issue551Opts(srv, target), ops)
		if out.Result != "failed" || out.Reason != "replace_failed" {
			t.Fatalf("outcome = %+v", out)
		}
		backups := issue551Backups(t, dir, preexisting)
		if len(backups) != 1 {
			t.Fatalf("expected retained backup, got %v", backups)
		}
		issue551AssertFile(t, backups[0], oldData, 0o751)
		if !strings.Contains(out.Message, "previous binary kept at "+backups[0]) {
			t.Fatalf("message missing kept backup: %q", out.Message)
		}
		if !strings.Contains(out.Message, "target "+target+" state could not be confirmed") {
			t.Fatalf("message missing unknown target state: %q", out.Message)
		}
		if strings.Contains(out.Message, "restore manually:") || strings.Contains(out.Message, "mv -- ") {
			t.Fatalf("unknown target must not get a direct mv command: %q", out.Message)
		}
		issue551AssertPreexisting(t, preexisting, preData)
	})

	t.Run("backup-missing", func(t *testing.T) {
		dir, target, preexisting, _, preData := issue551Setup(t, style)
		ops := defaultUpdateOps()
		ops.rename = func(oldpath, newpath string) error {
			base := filepath.Base(oldpath)
			if strings.HasPrefix(base, ".xmochi-old-") {
				if err := os.Remove(oldpath); err != nil {
					return err
				}
				return os.Rename(oldpath, newpath)
			}
			if err := os.Rename(oldpath, newpath); err != nil {
				return err
			}
			if strings.HasPrefix(base, ".xmochi-update-") && newpath == target {
				return os.WriteFile(target, issue551CorruptData(), 0o751)
			}
			return nil
		}
		out := runUpdateWithOps(issue551Opts(srv, target), ops)
		if out.Result != "failed" || out.Reason != "replace_failed" {
			t.Fatalf("outcome = %+v", out)
		}
		backups := issue551Backups(t, dir, preexisting)
		if len(backups) != 0 {
			t.Fatalf("backup should be missing, got %v", backups)
		}
		if !strings.Contains(out.Message, "previous binary backup is missing at ") {
			t.Fatalf("message missing missing-backup state: %q", out.Message)
		}
		if strings.Contains(out.Message, "previous binary kept at") || strings.Contains(out.Message, "restore manually:") || strings.Contains(out.Message, "mv -- ") {
			t.Fatalf("missing backup must not be offered as restore source: %q", out.Message)
		}
		issue551AssertPreexisting(t, preexisting, preData)
	})

	t.Run("backup-unknown", func(t *testing.T) {
		dir, target, preexisting, oldData, preData := issue551Setup(t, style)
		unknown := false
		ops := defaultUpdateOps()
		ops.rename = func(oldpath, newpath string) error {
			base := filepath.Base(oldpath)
			if strings.HasPrefix(base, ".xmochi-old-") {
				unknown = true
				return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: syscall.EACCES}
			}
			if err := os.Rename(oldpath, newpath); err != nil {
				return err
			}
			if strings.HasPrefix(base, ".xmochi-update-") && newpath == target {
				return os.WriteFile(target, issue551CorruptData(), 0o751)
			}
			return nil
		}
		ops.lstat = func(path string) (os.FileInfo, error) {
			if unknown && path != target && strings.HasPrefix(filepath.Base(path), ".xmochi-old-") && path != preexisting {
				return nil, &os.PathError{Op: "lstat", Path: path, Err: syscall.EACCES}
			}
			return os.Lstat(path)
		}
		out := runUpdateWithOps(issue551Opts(srv, target), ops)
		if out.Result != "failed" || out.Reason != "replace_failed" {
			t.Fatalf("outcome = %+v", out)
		}
		backups := issue551Backups(t, dir, preexisting)
		if len(backups) != 1 {
			t.Fatalf("expected backup file still present, got %v", backups)
		}
		issue551AssertFile(t, backups[0], oldData, 0o751)
		if !strings.Contains(out.Message, "previous binary backup state could not be confirmed at "+backups[0]) {
			t.Fatalf("message missing unknown-backup state: %q", out.Message)
		}
		if strings.Contains(out.Message, "previous binary kept at") || strings.Contains(out.Message, "previous binary backup is missing") || strings.Contains(out.Message, "restore manually:") || strings.Contains(out.Message, "mv -- ") {
			t.Fatalf("unknown backup must not be asserted present/missing or get mv: %q", out.Message)
		}
		issue551AssertPreexisting(t, preexisting, preData)
	})

	t.Run("safe-command-refuses-directory", func(t *testing.T) {
		issue551RequirePerl(t)
		dir, target, preexisting, oldData, preData := issue551Setup(t, style)
		track := &issue551Tracker{}
		ops := issue551FaultOps(t, target, "digest", true, track)
		out := runUpdateWithOps(issue551Opts(srv, target), ops)
		if out.Result != "failed" || out.Reason != "replace_failed" {
			t.Fatalf("outcome = %+v", out)
		}
		backups := issue551Backups(t, dir, preexisting)
		if len(backups) != 1 {
			t.Fatalf("expected retained backup, got %v", backups)
		}
		backup := backups[0]
		command := issue551RecoveryCommand(t, out.Message)
		if err := os.Remove(target); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(target, 0o700); err != nil {
			t.Fatal(err)
		}
		rc, shOut := issue551RunRecoveryShell(t, command, dir, "")
		if rc == 0 {
			t.Fatalf("recovery command unexpectedly succeeded with directory target: out=%q command=%q", shOut, command)
		}
		if !strings.Contains(shOut, "restore rename failed") {
			t.Fatalf("rename failure message missing from stderr: %q", shOut)
		}
		fi, err := os.Lstat(target)
		if err != nil || !fi.IsDir() {
			t.Fatalf("directory target changed: fi=%v err=%v", fi, err)
		}
		issue551AssertFile(t, backup, oldData, 0o751)
		entries, err := os.ReadDir(target)
		if err != nil || len(entries) != 0 {
			t.Fatalf("backup was moved into directory: entries=%v err=%v", entries, err)
		}
		issue551AssertPreexisting(t, preexisting, preData)
	})

	t.Run("race-target-becomes-directory-during-rename", func(t *testing.T) {
		realPerl := issue551RequirePerl(t)
		dir, target, preexisting, oldData, preData := issue551Setup(t, style)
		track := &issue551Tracker{}
		ops := issue551FaultOps(t, target, "digest", true, track)
		out := runUpdateWithOps(issue551Opts(srv, target), ops)
		if out.Result != "failed" || out.Reason != "replace_failed" {
			t.Fatalf("outcome = %+v", out)
		}
		backups := issue551Backups(t, dir, preexisting)
		if len(backups) != 1 {
			t.Fatalf("expected retained backup, got %v", backups)
		}
		backup := backups[0]
		command := issue551RecoveryCommand(t, out.Message)
		if !strings.Contains(command, "perl -e ") || strings.Contains(command, "mv --") || strings.Contains(command, "exit ") {
			t.Fatalf("recovery command is not the exact rename command: %q", command)
		}
		binDir := t.TempDir()
		wrapperPath := filepath.Join(binDir, "perl")
		wrapper := "#!/bin/sh\nif [ -n \"${XM551_RACE_TARGET:-}\" ]; then rm -f \"$XM551_RACE_TARGET\"; mkdir \"$XM551_RACE_TARGET\" || exit 99; fi\nexec " + posixShellQuote(realPerl) + " \"$@\"\n"
		if err := os.WriteFile(wrapperPath, []byte(wrapper), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(wrapperPath, 0o755); err != nil {
			t.Fatal(err)
		}
		pathEnv := binDir + ":/usr/bin:/bin:/usr/sbin:/sbin"
		rc, shOut := issue551RunRecoveryShell(t, command, dir, pathEnv, "XM551_RACE_TARGET="+target)
		if rc == 0 {
			t.Fatalf("recovery command succeeded even though target became directory before rename: out=%q command=%q", shOut, command)
		}
		if !strings.Contains(shOut, "restore rename failed") {
			t.Fatalf("real rename failure not observed: %q", shOut)
		}
		fi, err := os.Lstat(target)
		if err != nil || !fi.IsDir() {
			t.Fatalf("target should be directory created by wrapper: fi=%v err=%v", fi, err)
		}
		entries, err := os.ReadDir(target)
		if err != nil || len(entries) != 0 {
			t.Fatalf("backup was moved into directory during race: entries=%v err=%v", entries, err)
		}
		issue551AssertFile(t, backup, oldData, 0o751)
		issue551AssertPreexisting(t, preexisting, preData)
	})
}

func TestIssue551Group1ManualRecoveryToolUnavailable(t *testing.T) {
	newData := issue551NewData()
	srv := issue551Server(t, newData)
	defer srv.Close()
	dir, target, preexisting, oldData, preData := issue551Setup(t, issue551PathStyles[0])
	track := &issue551Tracker{}
	ops := issue551FaultOps(t, target, "digest", true, track)
	ops.lookPath = func(string) (string, error) {
		return "", errors.New("executable file not found in $PATH")
	}
	out := runUpdateWithOps(issue551Opts(srv, target), ops)
	if out.Result != "failed" || out.Reason != "replace_failed" {
		t.Fatalf("outcome = %+v", out)
	}
	backups := issue551Backups(t, dir, preexisting)
	if len(backups) != 1 {
		t.Fatalf("expected retained backup, got %v", backups)
	}
	backup := backups[0]
	issue551AssertFile(t, backup, oldData, 0o751)
	if !strings.Contains(out.Message, "previous binary kept at "+backup) {
		t.Fatalf("missing retained backup path: %q", out.Message)
	}
	if !strings.Contains(out.Message, `optional recovery tool "perl" is not available in PATH`) || !strings.Contains(out.Message, "exact single-target rename") || !strings.Contains(out.Message, "do not move it into a directory") {
		t.Fatalf("missing tool-unavailable guidance: %q", out.Message)
	}
	if strings.Contains(out.Message, "restore manually:") || strings.Contains(out.Message, "mv --") || strings.Contains(out.Message, "perl -e") {
		t.Fatalf("unavailable tool must not emit a recovery command: %q", out.Message)
	}
	issue551AssertPreexisting(t, preexisting, preData)
}

func TestIssue551Group2InitialReplaceFailureCleansOnlyOwnFiles(t *testing.T) {
	newData := issue551NewData()
	srv := issue551Server(t, newData)
	defer srv.Close()
	dir, target, preexisting, oldData, preData := issue551Setup(t, issue551PathStyles[0])
	track := &issue551Tracker{}
	ops := defaultUpdateOps()
	ops.rename = func(oldpath, newpath string) error {
		base := filepath.Base(oldpath)
		track.renameCalls = append(track.renameCalls, base+" -> "+filepath.Base(newpath))
		if strings.HasPrefix(base, ".xmochi-update-") {
			return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: syscall.EACCES}
		}
		return os.Rename(oldpath, newpath)
	}
	ops.remove = func(path string) error {
		track.removeCalls++
		return os.Remove(path)
	}
	out := runUpdateWithOps(issue551Opts(srv, target), ops)
	if out.Result != "failed" || out.Reason != "replace_failed" {
		t.Fatalf("outcome = %+v", out)
	}
	if !strings.HasPrefix(out.Message, "replace executable: ") {
		t.Fatalf("message=%q", out.Message)
	}
	if len(track.renameCalls) != 1 {
		t.Fatalf("expected only initial replace rename, calls=%v", track.renameCalls)
	}
	if track.removeCalls != 1 {
		t.Fatalf("expected one cleanup of this call's backup, got %d", track.removeCalls)
	}
	issue551AssertFile(t, target, oldData, 0o751)
	if got := issue551RunTarget(t, target); got != "old-binary-551" {
		t.Fatalf("target changed after initial failure: %q", got)
	}
	backups := issue551Backups(t, dir, preexisting)
	if len(backups) != 0 {
		t.Fatalf("initial failure left backup: %v", backups)
	}
	if staging := issue551Staging(t, dir); len(staging) != 0 {
		t.Fatalf("initial failure left staging: %v", staging)
	}
	issue551AssertPreexisting(t, preexisting, preData)
}

func TestIssue551Group2SuccessCleanupStates(t *testing.T) {
	newData := issue551NewData()
	srv := issue551Server(t, newData)
	defer srv.Close()
	style := issue551PathStyles[0]

	t.Run("success-cleanup-confirmed-deleted", func(t *testing.T) {
		dir, target, preexisting, _, preData := issue551Setup(t, style)
		track := &issue551Tracker{}
		ops := defaultUpdateOps()
		ops.removeBackup = func(path string) error {
			track.removeBackupCalls++
			return os.Remove(path)
		}
		out := runUpdateWithOps(issue551Opts(srv, target), ops)
		if out.Result != "updated" || out.Reason != "" || out.Warning != "" {
			t.Fatalf("outcome = %+v", out)
		}
		if track.removeBackupCalls != 1 {
			t.Fatalf("removeBackup calls=%d want 1", track.removeBackupCalls)
		}
		issue551AssertFile(t, target, newData, 0o751)
		if backups := issue551Backups(t, dir, preexisting); len(backups) != 0 {
			t.Fatalf("success left backup: %v", backups)
		}
		if staging := issue551Staging(t, dir); len(staging) != 0 {
			t.Fatalf("success left staging: %v", staging)
		}
		issue551AssertPreexisting(t, preexisting, preData)
	})

	t.Run("cleanup-confirmed-residual-warning", func(t *testing.T) {
		dir, target, preexisting, oldData, preData := issue551Setup(t, style)
		track := &issue551Tracker{}
		ops := defaultUpdateOps()
		ops.removeBackup = func(path string) error {
			track.removeBackupCalls++
			return &os.PathError{Op: "remove", Path: path, Err: syscall.EACCES}
		}
		out := runUpdateWithOps(issue551Opts(srv, target), ops)
		if out.Result != "updated" || out.Reason != "" {
			t.Fatalf("outcome = %+v", out)
		}
		if track.removeBackupCalls != 1 {
			t.Fatalf("removeBackup calls=%d want 1", track.removeBackupCalls)
		}
		backups := issue551Backups(t, dir, preexisting)
		if len(backups) != 1 {
			t.Fatalf("expected residual backup, got %v", backups)
		}
		issue551AssertFile(t, backups[0], oldData, 0o751)
		if out.Warning != "previous executable backup could not be removed: "+backups[0] {
			t.Fatalf("warning=%q want residual path %q", out.Warning, backups[0])
		}
		issue551AssertFile(t, target, newData, 0o751)
		issue551AssertPreexisting(t, preexisting, preData)
	})

	t.Run("cleanup-error-but-confirmed-gone-no-warning", func(t *testing.T) {
		dir, target, preexisting, _, preData := issue551Setup(t, style)
		track := &issue551Tracker{}
		ops := defaultUpdateOps()
		ops.removeBackup = func(path string) error {
			track.removeBackupCalls++
			if err := os.Remove(path); err != nil {
				return err
			}
			return &os.PathError{Op: "remove", Path: path, Err: syscall.EACCES}
		}
		out := runUpdateWithOps(issue551Opts(srv, target), ops)
		if out.Result != "updated" || out.Reason != "" || out.Warning != "" {
			t.Fatalf("outcome = %+v", out)
		}
		if track.removeBackupCalls != 1 {
			t.Fatalf("removeBackup calls=%d want 1", track.removeBackupCalls)
		}
		if backups := issue551Backups(t, dir, preexisting); len(backups) != 0 {
			t.Fatalf("backup should be gone: %v", backups)
		}
		issue551AssertFile(t, target, newData, 0o751)
		issue551AssertPreexisting(t, preexisting, preData)
	})

	t.Run("cleanup-unknown-real-eacces", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("real EACCES permission state requires non-root")
		}
		dir, target, preexisting, _, preData := issue551Setup(t, style)
		track := &issue551Tracker{}
		ops := defaultUpdateOps()
		ops.removeBackup = func(path string) error {
			track.removeBackupCalls++
			if err := os.Remove(path); err != nil {
				return err
			}
			if err := os.Chmod(dir, 0o600); err != nil {
				return err
			}
			return os.Remove(path)
		}
		defer func() { _ = os.Chmod(dir, 0o700) }()
		out := runUpdateWithOps(issue551Opts(srv, target), ops)
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if out.Result != "updated" || out.Reason != "" {
			t.Fatalf("outcome = %+v", out)
		}
		if track.removeBackupCalls != 1 {
			t.Fatalf("removeBackup calls=%d want 1", track.removeBackupCalls)
		}
		if out.Warning == "" {
			t.Fatal("unknown cleanup state must warn")
		}
		if !strings.Contains(out.Warning, "cleanup state is unknown") || !strings.Contains(out.Warning, "cannot confirm") || !strings.Contains(out.Warning, ".xmochi-old-") || !strings.Contains(out.Warning, dir) {
			t.Fatalf("unknown warning missing path/uncertainty: %q", out.Warning)
		}
		if strings.Contains(out.Warning, "could not be removed") || strings.Contains(out.Warning, "previous binary kept") {
			t.Fatalf("unknown warning must not assert retained/removed: %q", out.Warning)
		}
		if backups := issue551Backups(t, dir, preexisting); len(backups) != 0 {
			t.Fatalf("backup actually gone, got %v", backups)
		}
		issue551AssertFile(t, target, newData, 0o751)
		issue551AssertPreexisting(t, preexisting, preData)
	})
}

func TestIssue551Group2RetryPreservesRetainedAndManualRestore(t *testing.T) {
	issue551RequirePerl(t)
	newData := issue551NewData()
	srv := issue551Server(t, newData)
	defer srv.Close()
	dir, target, preexisting, oldData, preData := issue551Setup(t, issue551PathStyles[0])
	track := &issue551Tracker{}
	ops := issue551FaultOps(t, target, "mode", true, track)
	out := runUpdateWithOps(issue551Opts(srv, target), ops)
	if out.Result != "failed" || out.Reason != "replace_failed" {
		t.Fatalf("outcome = %+v", out)
	}
	backups := issue551Backups(t, dir, preexisting)
	if len(backups) != 1 {
		t.Fatalf("expected retained backup, got %v", backups)
	}
	backup := backups[0]
	issue551AssertFile(t, backup, oldData, 0o751)
	issue551AssertFile(t, target, newData, 0o700)
	command := issue551RecoveryCommand(t, out.Message)

	retry := runUpdateWithOps(issue551Opts(srv, target), defaultUpdateOps())
	if retry.Result != "updated" || retry.Reason != "" || retry.Warning != "" {
		t.Fatalf("retry outcome = %+v", retry)
	}
	backupsAfterRetry := issue551Backups(t, dir, preexisting)
	if len(backupsAfterRetry) != 1 || backupsAfterRetry[0] != backup {
		t.Fatalf("retry changed retained backup: before=%v after=%v", backups, backupsAfterRetry)
	}
	issue551AssertFile(t, backup, oldData, 0o751)
	issue551AssertFile(t, target, newData, 0o700)
	issue551AssertPreexisting(t, preexisting, preData)

	if rc, shOut := issue551RunRecoveryShell(t, command, dir, ""); rc != 0 {
		t.Fatalf("manual restore command failed: rc=%d out=%q command=%q", rc, shOut, command)
	}
	issue551AssertFile(t, target, oldData, 0o751)
	if got := issue551RunTarget(t, target); got != "old-binary-551" {
		t.Fatalf("restored target output=%q", got)
	}
	if backups := issue551Backups(t, dir, preexisting); len(backups) != 0 {
		t.Fatalf("manual restore left backup: %v", backups)
	}
	issue551AssertPreexisting(t, preexisting, preData)

	final := runUpdateWithOps(issue551Opts(srv, target), defaultUpdateOps())
	if final.Result != "updated" || final.Reason != "" || final.Warning != "" {
		t.Fatalf("final update outcome = %+v", final)
	}
	issue551AssertFile(t, target, newData, 0o751)
	if got := issue551RunTarget(t, target); got != "new-binary-551" {
		t.Fatalf("final target output=%q", got)
	}
	if backups := issue551Backups(t, dir, preexisting); len(backups) != 0 {
		t.Fatalf("final update left backup: %v", backups)
	}
	issue551AssertPreexisting(t, preexisting, preData)
}
