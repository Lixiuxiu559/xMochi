package adapter

import (
	"errors"
	"os"
	"os/exec"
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

// managedProcess abstracts the platform process boundary: POSIX uses a
// dedicated process group, Windows uses a Job Object with kill-on-close.
type managedProcess interface {
	Wait() error
	SignalTerminate()
	SignalKill()
	HasLiveMembers() bool
	WaitEmpty(d time.Duration) bool
	Close()
}

type postWaitProcess interface {
	HasLiveMembersAfterWait() bool
}

func hasLiveMembersAfterWait(proc managedProcess) bool {
	if p, ok := proc.(postWaitProcess); ok {
		return p.HasLiveMembersAfterWait()
	}
	return proc.HasLiveMembers()
}

// RunProcess executes a native check inside a clean process boundary with
// capped streams, an isolated process tree and bounded cleanup.
func RunProcess(spec ExecSpec) ExecResult {
	var res ExecResult
	released := false
	releaseStart := func() {
		if released {
			return
		}
		released = true
		if spec.AfterStart != nil {
			spec.AfterStart()
			spec.AfterStart = nil
		}
	}
	defer releaseStart()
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
	if spec.Cancel != nil {
		select {
		case <-spec.Cancel:
			res.Canceled = true
			_ = os.RemoveAll(execTmp)
			return res
		default:
		}
	}
	var exe string
	if spec.Executable != "" {
		exe = spec.Executable
		if spec.ExpectedIdentity != nil {
			if reason := verifyExecutableIdentityPath(exe, spec.ExpectedIdentity); reason != "" {
				res.StartError = reason
				_ = os.RemoveAll(execTmp)
				return res
			}
		} else {
			fi, err := os.Stat(exe)
			if err != nil {
				if os.IsNotExist(err) {
					res.MissingTool = true
				} else {
					res.StartError = err.Error()
				}
				_ = os.RemoveAll(execTmp)
				return res
			}
			if !fi.Mode().IsRegular() {
				res.StartError = "unsafe executable file"
				_ = os.RemoveAll(execTmp)
				return res
			}
		}
	} else {
		var reason string
		exe, reason = resolveExecutable(spec.Dir, spec.Argv[0])
		if exe == "" {
			if reason == "missing" {
				res.MissingTool = true
			} else {
				res.StartError = reason
			}
			_ = os.RemoveAll(execTmp)
			return res
		}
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
	proc, err := startManagedProcess(exe, spec.Argv, spec.Dir, buildExecEnv(execTmp, spec.ExtraEnv), outW, errW)
	if err != nil {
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
	releaseStart()
	defer proc.Close()
	_ = outW.Close()
	_ = errW.Close()
	waitCh := make(chan error, 1)
	go func() { waitCh <- proc.Wait() }()
	outCh := make(chan streamResult, 1)
	errCh := make(chan streamResult, 1)
	overflowCh := make(chan struct{}, 1)
	go readStream(outR, spec.MaxStdout, outCh, overflowCh)
	go readStream(errR, spec.MaxStderr, errCh, overflowCh)

	abort := func(flag *bool) {
		*flag = true
		proc.SignalTerminate()
		timer := time.NewTimer(spec.Grace)
		defer timer.Stop()
		select {
		case <-waitCh:
			res.HasExit = true
		case <-timer.C:
			proc.SignalKill()
			timer2 := time.NewTimer(2 * time.Second)
			select {
			case <-waitCh:
				res.HasExit = true
			case <-timer2.C:
			}
			timer2.Stop()
		}
		// Always clear the entire tree after the grace period.
		proc.SignalKill()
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

	// Collect stream results; descendants that released the direct child while
	// keeping the pipes open are treated as an abnormal process boundary. On
	// Windows, Job accounting can briefly retain the already-waited direct child;
	// the optional post-wait check settles only that exact transient.
	if !res.TimedOut && !res.Canceled && !res.OutputLimit && hasLiveMembersAfterWait(proc) {
		res.ProcessLeak = true
		proc.SignalKill()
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
	// Ensure the process tree is empty; any survivor means cleanup cannot be
	// confirmed.
	if proc.HasLiveMembers() {
		proc.SignalKill()
	}
	if !proc.WaitEmpty(2 * time.Second) {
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
	}
	return res
}
