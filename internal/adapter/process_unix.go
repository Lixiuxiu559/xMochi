//go:build !windows

package adapter

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func lookPathSafe(name, pathEnv string) (string, bool) {
	if name == "" || strings.Contains(name, "/") {
		return "", false
	}
	for _, dir := range filepath.SplitList(pathEnv) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		cand := filepath.Join(dir, name)
		fi, err := os.Stat(cand)
		if err != nil || fi.IsDir() || fi.Mode().Perm()&0o111 == 0 {
			continue
		}
		return cand, true
	}
	return "", false
}

func resolveExecutable(dir, name string) (string, string) {
	if name == "" {
		return "", "empty argv0"
	}
	if strings.ContainsRune(name, 0) {
		return "", "NUL in argv0"
	}
	if filepath.IsAbs(name) {
		fi, err := os.Stat(name)
		if err != nil {
			if os.IsNotExist(err) {
				return "", "missing"
			}
			return "", err.Error()
		}
		if fi.IsDir() {
			return "", "not a file"
		}
		return name, ""
	}
	if strings.Contains(name, "/") {
		cand := filepath.Join(dir, filepath.FromSlash(name))
		rel, err := filepath.Rel(dir, cand)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "", "executable escapes working directory"
		}
		if err := checkNoSymlinkPath(cand); err != nil {
			return "", err.Error()
		}
		fi, err := os.Lstat(cand)
		if err != nil {
			if os.IsNotExist(err) {
				return "", "missing"
			}
			return "", err.Error()
		}
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			return "", "unsafe executable file"
		}
		if fi.Mode().Perm()&0o111 == 0 {
			return "", "executable permission missing"
		}
		return cand, ""
	}
	pathEnv := os.Getenv("PATH")
	exe, ok := lookPathSafe(name, pathEnv)
	if !ok {
		return "", "missing"
	}
	return exe, ""
}

func buildExecEnv(execTmp string, extra []string) []string {
	home := filepath.Join(execTmp, "home")
	tmp := filepath.Join(execTmp, "tmp")
	gocache := filepath.Join(execTmp, "gocache")
	gopath := filepath.Join(execTmp, "gopath")
	tmpOut := filepath.Join(execTmp, "output")
	for _, d := range []string{home, tmp, gocache, gopath, tmpOut} {
		_ = os.MkdirAll(d, 0o700)
	}
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"TMPDIR=" + tmp,
		"TMP=" + tmp,
		"TEMP=" + tmp,
		"GOCACHE=" + gocache,
		"GOPATH=" + gopath,
		"GOMODCACHE=" + filepath.Join(gopath, "pkg", "mod"),
		"GOTOOLCHAIN=local",
		"GOPROXY=off",
		"LANG=C.UTF-8",
		"LC_ALL=C.UTF-8",
		"TZ=UTC",
		"XDG_CACHE_HOME=" + filepath.Join(execTmp, "cache"),
		"XDG_CONFIG_HOME=" + filepath.Join(execTmp, "config"),
		"XDG_DATA_HOME=" + filepath.Join(execTmp, "data"),
	}
	return append(env, extra...)
}

func groupAlive(pgid int) bool {
	if pgid <= 0 {
		return false
	}
	err := syscall.Kill(-pgid, 0)
	if err == nil {
		return true
	}
	return !errors.Is(err, syscall.ESRCH)
}

func signalGroup(pgid int, sig syscall.Signal) {
	if pgid > 0 {
		_ = syscall.Kill(-pgid, sig)
	}
}

type unixProcessTree struct {
	cmd  *exec.Cmd
	pgid int
}

func startManagedProcess(exe string, argv []string, dir string, env []string, stdout, stderr *os.File) (managedProcess, error) {
	cmd := &exec.Cmd{
		Path:        exe,
		Args:        append([]string(nil), argv...),
		Dir:         dir,
		Env:         env,
		Stdout:      stdout,
		Stderr:      stderr,
		SysProcAttr: &syscall.SysProcAttr{Setpgid: true},
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &unixProcessTree{cmd: cmd, pgid: cmd.Process.Pid}, nil
}

func (p *unixProcessTree) Wait() error { return p.cmd.Wait() }
func (p *unixProcessTree) SignalTerminate() {
	signalGroup(p.pgid, syscall.SIGTERM)
}
func (p *unixProcessTree) SignalKill() {
	signalGroup(p.pgid, syscall.SIGKILL)
}
func (p *unixProcessTree) HasLiveMembers() bool {
	return groupAlive(p.pgid)
}
func (p *unixProcessTree) WaitEmpty(d time.Duration) bool {
	deadline := time.Now().Add(d)
	for {
		if !groupAlive(p.pgid) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
}
func (p *unixProcessTree) Close() {}
