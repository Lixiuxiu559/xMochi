package adapter

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

type ExecSpec = core.ExecSpec
type ExecResult = core.ExecResult

type streamResult struct {
	data      []byte
	truncated bool
	done      bool
}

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

func buildExecEnv(execTmp string) []string {
	home := filepath.Join(execTmp, "home")
	tmp := filepath.Join(execTmp, "tmp")
	gocache := filepath.Join(execTmp, "gocache")
	gopath := filepath.Join(execTmp, "gopath")
	tmpOut := filepath.Join(execTmp, "output")
	for _, d := range []string{home, tmp, gocache, gopath, tmpOut} {
		_ = os.MkdirAll(d, 0o700)
	}
	return []string{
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
}

func readStream(f *os.File, max int64, resCh chan<- streamResult, overflowCh chan<- struct{}) {
	defer f.Close()
	var data []byte
	truncated := false
	signaled := false
	buf := make([]byte, 32*1024)
	for {
		n, err := f.Read(buf)
		if n > 0 {
			if int64(len(data))+int64(n) > max {
				remain := int(max) - len(data)
				if remain > 0 {
					data = append(data, buf[:remain]...)
				}
				truncated = true
				if !signaled {
					signaled = true
					select {
					case overflowCh <- struct{}{}:
					default:
					}
				}
			} else {
				data = append(data, buf[:n]...)
			}
		}
		if err != nil {
			break
		}
	}
	select {
	case resCh <- streamResult{data: data, truncated: truncated, done: true}:
	default:
	}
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

func waitGroupEmpty(pgid int, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for {
		if !groupAlive(pgid) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// RunProcess executes a native check inside a clean process boundary with
// capped streams, a process group and bounded cleanup.
func RunProcess(spec ExecSpec) ExecResult {
	var res ExecResult
	if len(spec.Argv) == 0 {
		res.StartError = "empty argv"
		return res
	}
	if spec.Timeout <= 0 {
		spec.Timeout = 30 * time.Minute
	}
	if spec.Grace <= 0 {
		spec.Grace = 5 * time.Second
	}
	if spec.MaxStdout <= 0 {
		spec.MaxStdout = 64 << 20
	}
	if spec.MaxStderr <= 0 {
		spec.MaxStderr = 64 << 10
	}
	if spec.ScratchRoot == "" {
		res.StartError = "scratch root unset"
		return res
	}
	if err := os.MkdirAll(spec.ScratchRoot, 0o700); err != nil {
		res.StartError = err.Error()
		return res
	}
	execTmp, err := os.MkdirTemp(spec.ScratchRoot, "exec-")
	if err != nil {
		res.StartError = err.Error()
		return res
	}
	res.ExecTmp = execTmp
	defer func() {
		// Caller may override cleanup when boundary unconfirmed.
	}()
	if spec.Cancel != nil {
		select {
		case <-spec.Cancel:
			res.Canceled = true
			_ = os.RemoveAll(execTmp)
			return res
		default:
		}
	}
	exe, reason := resolveExecutable(spec.Dir, spec.Argv[0])
	if exe == "" {
		if reason == "missing" {
			res.MissingTool = true
		} else {
			res.StartError = reason
		}
		_ = os.RemoveAll(execTmp)
		return res
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		res.StartError = err.Error()
		_ = os.RemoveAll(execTmp)
		return res
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		outR.Close()
		outW.Close()
		res.StartError = err.Error()
		_ = os.RemoveAll(execTmp)
		return res
	}
	cmd := &exec.Cmd{
		Path:        exe,
		Args:        append([]string(nil), spec.Argv...),
		Dir:         spec.Dir,
		Env:         buildExecEnv(execTmp),
		Stdout:      outW,
		Stderr:      errW,
		SysProcAttr: &syscall.SysProcAttr{Setpgid: true},
	}
	if err := cmd.Start(); err != nil {
		outR.Close()
		outW.Close()
		errR.Close()
		errW.Close()
		if os.IsNotExist(err) {
			res.MissingTool = true
		} else {
			res.StartError = err.Error()
		}
		_ = os.RemoveAll(execTmp)
		return res
	}
	_ = outW.Close()
	_ = errW.Close()
	pgid := cmd.Process.Pid
	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()
	outCh := make(chan streamResult, 1)
	errCh := make(chan streamResult, 1)
	overflowCh := make(chan struct{}, 1)
	go readStream(outR, spec.MaxStdout, outCh, overflowCh)
	go readStream(errR, spec.MaxStderr, errCh, overflowCh)

	abort := func(flag *bool) {
		*flag = true
		signalGroup(pgid, syscall.SIGTERM)
		timer := time.NewTimer(spec.Grace)
		defer timer.Stop()
		select {
		case <-waitCh:
			res.HasExit = true
		case <-timer.C:
			signalGroup(pgid, syscall.SIGKILL)
			timer2 := time.NewTimer(2 * time.Second)
			select {
			case <-waitCh:
				res.HasExit = true
			case <-timer2.C:
			}
			timer2.Stop()
		}
		// Always clear the entire group after the grace period.
		signalGroup(pgid, syscall.SIGKILL)
	}

	timer := time.NewTimer(spec.Timeout)
	defer timer.Stop()
	var waitErr error
	waited := false
	for !waited {
		select {
		case waitErr = <-waitCh:
			res.HasExit = true
			waited = true
		case <-timer.C:
			abort(&res.TimedOut)
			// waitCh may have been consumed inside abort
			select {
			case waitErr = <-waitCh:
			default:
			}
			waited = true
		case <-spec.Cancel:
			abort(&res.Canceled)
			select {
			case waitErr = <-waitCh:
			default:
			}
			waited = true
		case <-overflowCh:
			abort(&res.OutputLimit)
			select {
			case waitErr = <-waitCh:
			default:
			}
			waited = true
		}
	}

	// Collect stream results; descendants that escaped the group and hold the
	// pipes open are treated as an abnormal process boundary.
	if !res.TimedOut && !res.Canceled && !res.OutputLimit && groupAlive(pgid) {
		// Parent may have exited while descendants are alive.
		res.ProcessLeak = true
		signalGroup(pgid, syscall.SIGKILL)
	}
	readTimeout := 1 * time.Second
	if res.TimedOut || res.Canceled || res.OutputLimit || res.ProcessLeak {
		readTimeout = 2 * time.Second
	}
	var outDone, errDone bool
	deadline := time.NewTimer(readTimeout)
	defer deadline.Stop()
	for !outDone || !errDone {
		select {
		case sr := <-outCh:
			res.Stdout = sr.data
			outDone = true
		case sr := <-errCh:
			res.Stderr = sr.data
			res.StderrTruncated = sr.truncated
			errDone = true
		case <-deadline.C:
			res.ProcessLeak = true
			res.CleanupUnconfirmed = true
			outDone, errDone = true, true
		}
	}
	// Ensure group is empty; any survivor means cleanup cannot be confirmed.
	if groupAlive(pgid) {
		signalGroup(pgid, syscall.SIGKILL)
	}
	if !waitGroupEmpty(pgid, 2*time.Second) {
		res.CleanupUnconfirmed = true
		res.LeftoverDir = execTmp
		res.BoundaryNote = "process group still has live members after cleanup"
	} else if res.CleanupUnconfirmed {
		// escaped descendant kept pipes open; keep isolated directory
		res.LeftoverDir = execTmp
		res.BoundaryNote = "descendant held pipes open after parent exit"
	}
	if res.HasExit && waitErr != nil {
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			res.ExitCode = ee.ExitCode()
		} else {
			res.ExitCode = -1
		}
	} else if res.HasExit {
		res.ExitCode = 0
	}
	if res.LeftoverDir == "" {
		_ = os.RemoveAll(execTmp)
		res.ExecTmp = ""
	}
	return res
}
