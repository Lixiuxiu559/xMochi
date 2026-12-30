//go:build windows

package adapter

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	createSuspended       = 0x00000004
	createNewProcessGroup = 0x00000200
	processSetQuota       = 0x0100
	processTerminate      = 0x0001
	processQueryLimited   = 0x1000
	threadSuspendResume   = 0x0002
	th32csSnapThread      = 0x00000004
	ctrlBreakEvent        = 1
	jobObjectBasicAccount = 1
	jobObjectExtendedInfo = 9
	jobLimitKillOnClose   = 0x00002000

	// jobExitAccountingGrace bounds only the known Windows transient where a
	// completed direct child is still reflected in Job accounting.
	jobExitAccountingGrace = 100 * time.Millisecond
)

var (
	kernel32                 = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW     = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJob    = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJob   = kernel32.NewProc("AssignProcessToJobObject")
	procTerminateJobObject   = kernel32.NewProc("TerminateJobObject")
	procQueryInformationJob  = kernel32.NewProc("QueryInformationJobObject")
	procGenerateConsoleEvent = kernel32.NewProc("GenerateConsoleCtrlEvent")
	procCreateToolhelp32     = kernel32.NewProc("CreateToolhelp32Snapshot")
	procThread32First        = kernel32.NewProc("Thread32First")
	procThread32Next         = kernel32.NewProc("Thread32Next")
	procOpenThread           = kernel32.NewProc("OpenThread")
	procResumeThread         = kernel32.NewProc("ResumeThread")
)

type jobBasicLimitInformation struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type jobIOCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

type jobExtendedLimitInformation struct {
	BasicLimitInformation jobBasicLimitInformation
	IoInfo                jobIOCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

type jobBasicAccountingInformation struct {
	TotalUserTime             int64
	TotalKernelTime           int64
	ThisPeriodTotalUserTime   int64
	ThisPeriodTotalKernelTime int64
	TotalPageFaultCount       uint32
	TotalProcesses            uint32
	ActiveProcesses           uint32
	TotalTerminatedProcesses  uint32
}

type threadEntry32 struct {
	Size           uint32
	Usage          uint32
	ThreadID       uint32
	OwnerProcessID uint32
	BasePriority   int32
	DeltaPriority  int32
	Flags          uint32
}

func isRunnableExtension(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".exe" || ext == ".com"
}

func pathextList() []string {
	raw := os.Getenv("PATHEXT")
	if strings.TrimSpace(raw) == "" {
		raw = ".COM;.EXE;.BAT;.CMD"
	}
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ";") {
		ext := strings.ToLower(strings.TrimSpace(part))
		if ext == "" {
			continue
		}
		if !strings.HasPrefix(ext, ".") {
			ext = "." + ext
		}
		if ext != ".exe" && ext != ".com" {
			continue
		}
		if seen[ext] {
			continue
		}
		seen[ext] = true
		out = append(out, ext)
	}
	if len(out) == 0 {
		out = []string{".com", ".exe"}
	}
	return out
}

func pathCandidates(base string, forPathLookup bool) []string {
	if isRunnableExtension(base) {
		return []string{base}
	}
	if ext := filepath.Ext(base); ext != "" {
		// A non-executable extension is never searched with another suffix.
		return []string{base}
	}
	var out []string
	if !forPathLookup {
		// An explicit relative/absolute path may name a PE file without the
		// .exe suffix; CreateProcess accepts it and tests/tools rely on it.
		out = append(out, base)
	}
	for _, ext := range pathextList() {
		out = append(out, base+ext)
	}
	return out
}

func isPEFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var magic [2]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return false
	}
	return magic[0] == 'M' && magic[1] == 'Z'
}

func checkWindowsExecutableFile(path string, checkParents, explicit bool) (string, string) {
	if checkParents {
		if err := checkNoSymlinkPath(path); err != nil {
			return "", err.Error()
		}
	}
	fi, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "missing"
		}
		return "", err.Error()
	}
	if fi.IsDir() {
		return "", "not a file"
	}
	if isLinkOrReparse(fi) || !fi.Mode().IsRegular() {
		return "", "unsafe executable file"
	}
	if !isRunnableExtension(path) {
		if explicit && filepath.Ext(path) == "" && isPEFile(path) {
			return path, ""
		}
		return "", "unsupported executable type"
	}
	return path, ""
}

func lookPathSafe(name, pathEnv string) (string, bool) {
	if name == "" || strings.ContainsAny(name, `/\:`) {
		return "", false
	}
	for _, dir := range filepath.SplitList(pathEnv) {
		dir = strings.TrimSpace(dir)
		dir = strings.Trim(dir, `"`)
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		for _, cand := range pathCandidates(filepath.Join(dir, name), true) {
			fi, err := os.Lstat(cand)
			if err != nil {
				continue
			}
			if fi.IsDir() || isLinkOrReparse(fi) || !fi.Mode().IsRegular() {
				continue
			}
			if !isRunnableExtension(cand) {
				continue
			}
			return cand, true
		}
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
	if strings.ContainsAny(name, "\r\n") {
		return "", "invalid character in argv0"
	}
	if filepath.IsAbs(name) {
		if filepath.VolumeName(name) == "" {
			return "", "unsafe executable path"
		}
		for _, cand := range pathCandidates(name, false) {
			exe, reason := checkWindowsExecutableFile(cand, true, true)
			if exe != "" || reason != "missing" {
				return exe, reason
			}
		}
		return "", "missing"
	}
	if filepath.VolumeName(name) != "" || strings.HasPrefix(name, `\`) || strings.HasPrefix(name, `/`) {
		return "", "executable escapes working directory"
	}
	if strings.ContainsAny(name, `/\`) {
		normalized := strings.ReplaceAll(name, "/", `\`)
		if strings.Contains(normalized, ":") || !filepath.IsLocal(normalized) {
			return "", "executable escapes working directory"
		}
		base := filepath.Join(dir, normalized)
		for _, cand := range pathCandidates(base, false) {
			exe, reason := checkWindowsExecutableFile(cand, true, true)
			if exe != "" || reason != "missing" {
				return exe, reason
			}
		}
		return "", "missing"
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
	appdata := filepath.Join(execTmp, "appdata")
	localappdata := filepath.Join(execTmp, "localappdata")
	for _, d := range []string{home, tmp, gocache, gopath, tmpOut, appdata, localappdata} {
		_ = os.MkdirAll(d, 0o700)
	}
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"PATHEXT=" + os.Getenv("PATHEXT"),
		"HOME=" + home,
		"USERPROFILE=" + home,
		"APPDATA=" + appdata,
		"LOCALAPPDATA=" + localappdata,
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
	for _, key := range []string{"SystemRoot", "SystemDrive", "ComSpec", "NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE"} {
		if v := os.Getenv(key); v != "" {
			env = append(env, key+"="+v)
		}
	}
	if sr := os.Getenv("SystemRoot"); sr != "" {
		env = append(env, "windir="+sr)
		env = append(env, "PSModulePath="+filepath.Join(sr, "system32", "WindowsPowerShell", "v1.0", "Modules"))
	}
	return append(env, extra...)
}

func createJobObject() (syscall.Handle, error) {
	r1, _, callErr := procCreateJobObjectW.Call(0, 0)
	if r1 == 0 {
		if callErr == nil {
			callErr = syscall.EINVAL
		}
		return 0, callErr
	}
	job := syscall.Handle(r1)
	var info jobExtendedLimitInformation
	info.BasicLimitInformation.LimitFlags = jobLimitKillOnClose
	r1, _, callErr = procSetInformationJob.Call(uintptr(job), jobObjectExtendedInfo, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
	if r1 == 0 {
		syscall.CloseHandle(job)
		if callErr == nil {
			callErr = syscall.EINVAL
		}
		return 0, callErr
	}
	return job, nil
}

func assignProcessToJob(job, proc syscall.Handle) error {
	r1, _, callErr := procAssignProcessToJob.Call(uintptr(job), uintptr(proc))
	if r1 == 0 {
		if callErr == nil {
			callErr = syscall.EINVAL
		}
		return callErr
	}
	return nil
}

func resumeSuspendedProcess(pid uint32) error {
	snap, _, callErr := procCreateToolhelp32.Call(th32csSnapThread, 0)
	if snap == 0 || syscall.Handle(snap) == syscall.InvalidHandle {
		if callErr == nil {
			callErr = syscall.EINVAL
		}
		return callErr
	}
	defer syscall.CloseHandle(syscall.Handle(snap))
	entry := threadEntry32{Size: uint32(unsafe.Sizeof(threadEntry32{}))}
	r1, _, callErr := procThread32First.Call(snap, uintptr(unsafe.Pointer(&entry)))
	if r1 == 0 {
		if callErr == nil {
			callErr = syscall.EINVAL
		}
		return callErr
	}
	for {
		if entry.OwnerProcessID == pid {
			h, _, openErr := procOpenThread.Call(threadSuspendResume, 0, uintptr(entry.ThreadID))
			if h == 0 {
				if openErr == nil {
					openErr = syscall.EINVAL
				}
				return openErr
			}
			thread := syscall.Handle(h)
			res, _, resumeErr := procResumeThread.Call(uintptr(thread))
			syscall.CloseHandle(thread)
			if res == ^uintptr(0) {
				if resumeErr == nil {
					resumeErr = syscall.EINVAL
				}
				return resumeErr
			}
			return nil
		}
		entry.Size = uint32(unsafe.Sizeof(threadEntry32{}))
		r1, _, _ = procThread32Next.Call(snap, uintptr(unsafe.Pointer(&entry)))
		if r1 == 0 {
			break
		}
	}
	return errors.New("suspended process main thread not found")
}

type windowsProcessTree struct {
	cmd        *exec.Cmd
	job        syscall.Handle
	procHandle syscall.Handle
	pid        uint32
	closed     bool
}

func startManagedProcess(exe string, argv []string, dir string, env []string, stdout, stderr *os.File) (managedProcess, error) {
	job, err := createJobObject()
	if err != nil {
		return nil, err
	}
	cmd := &exec.Cmd{
		Path:        exe,
		Args:        append([]string(nil), argv...),
		Dir:         dir,
		Env:         env,
		Stdout:      stdout,
		Stderr:      stderr,
		SysProcAttr: &syscall.SysProcAttr{CreationFlags: createSuspended | createNewProcessGroup},
	}
	if err := cmd.Start(); err != nil {
		syscall.CloseHandle(job)
		return nil, err
	}
	pid := uint32(cmd.Process.Pid)
	fail := func(e error) (managedProcess, error) {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		syscall.CloseHandle(job)
		return nil, e
	}
	procH, err := syscall.OpenProcess(processSetQuota|processTerminate|processQueryLimited, false, pid)
	if err != nil {
		return fail(fmt.Errorf("open child process: %w", err))
	}
	if err := assignProcessToJob(job, procH); err != nil {
		syscall.CloseHandle(procH)
		return fail(fmt.Errorf("assign process to job object: %w", err))
	}
	if err := resumeSuspendedProcess(pid); err != nil {
		syscall.CloseHandle(procH)
		return fail(fmt.Errorf("resume child process: %w", err))
	}
	return &windowsProcessTree{cmd: cmd, job: job, procHandle: procH, pid: pid}, nil
}

func (p *windowsProcessTree) Wait() error { return p.cmd.Wait() }

func (p *windowsProcessTree) SignalTerminate() {
	// No SIGTERM on Windows: send CTRL_BREAK to the new process group so
	// console programs can shut down; the grace timer escalates to force.
	_, _, _ = procGenerateConsoleEvent.Call(ctrlBreakEvent, uintptr(p.pid))
}

func (p *windowsProcessTree) SignalKill() {
	if !p.closed {
		_, _, _ = procTerminateJobObject.Call(uintptr(p.job), 1)
	}
}

type jobMemberState uint8

const (
	jobMembersNone jobMemberState = iota
	jobMembersDirectExitedTransient
	jobMembersLive
)

func classifyJobMembers(ok bool, total, active uint32) jobMemberState {
	if !ok {
		// Treat an unavailable Job query as live: inability to verify must not
		// silently pass the process boundary.
		return jobMembersLive
	}
	if active == 0 {
		return jobMembersNone
	}
	if total == 1 && active == 1 {
		return jobMembersDirectExitedTransient
	}
	return jobMembersLive
}

type jobAccountingQuery func() (ok bool, total, active uint32)
type jobEmptyWaiter func(time.Duration) bool

func liveMembersAfterDirectWait(query jobAccountingQuery, waitEmpty jobEmptyWaiter) bool {
	ok, total, active := query()
	switch classifyJobMembers(ok, total, active) {
	case jobMembersNone:
		return false
	case jobMembersDirectExitedTransient:
		return !waitEmpty(jobExitAccountingGrace)
	default:
		return true
	}
}

func (p *windowsProcessTree) jobAccounting() (bool, uint32, uint32) {
	if p.closed || p.job == 0 {
		return true, 0, 0
	}
	var acct jobBasicAccountingInformation
	r1, _, _ := procQueryInformationJob.Call(uintptr(p.job), jobObjectBasicAccount, uintptr(unsafe.Pointer(&acct)), unsafe.Sizeof(acct), 0)
	if r1 == 0 {
		return false, 0, 0
	}
	return true, acct.TotalProcesses, acct.ActiveProcesses
}

func (p *windowsProcessTree) HasLiveMembers() bool {
	ok, total, active := p.jobAccounting()
	return classifyJobMembers(ok, total, active) != jobMembersNone
}

func (p *windowsProcessTree) HasLiveMembersAfterWait() bool {
	return liveMembersAfterDirectWait(p.jobAccounting, p.WaitEmpty)
}

func (p *windowsProcessTree) WaitEmpty(d time.Duration) bool {
	deadline := time.Now().Add(d)
	for {
		if !p.HasLiveMembers() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (p *windowsProcessTree) Close() {
	if p.closed {
		return
	}
	p.closed = true
	if p.job != 0 {
		syscall.CloseHandle(p.job)
		p.job = 0
	}
	if p.procHandle != 0 {
		syscall.CloseHandle(p.procHandle)
		p.procHandle = 0
	}
}
