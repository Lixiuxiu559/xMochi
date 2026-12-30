package adapter

import (
	"os"
	"path/filepath"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

// Backend wrappers expose package-level adapter operations as methods so the
// app layer can depend on a minimal interface instead of importing this package.

func (e *Env) Root() string        { return e.Cwd }
func (e *Env) CacheRoot() string   { return e.CacheDir }
func (e *Env) StatePath() string   { return e.StateDir }
func (e *Env) ClockNow() time.Time { return e.Now() }

func (e *Env) RunProcessExec(spec core.ExecSpec) core.ExecResult {
	return RunProcess(spec)
}

func (e *Env) CaptureInitialScope(root string, cfg *core.Config, mode string, baseArg *string) *core.CaptureResult {
	return CaptureInitial(root, cfg, mode, baseArg)
}

func (e *Env) CaptureRecheckScope(root string, cfg *core.Config, sc core.PlanScope) *core.CaptureResult {
	return CaptureRecheck(root, cfg, sc)
}

func (e *Env) VerifyBase(root, oid string, allowTree bool) bool {
	return VerifyBaseObject(root, oid, allowTree)
}

func (e *Env) DetectInputDrift(root string, res *core.CaptureResult) core.DriftResult {
	return DetectDrift(root, res)
}

func (e *Env) Materialize(snap *core.Snapshot, dest string) error {
	return MaterializeSnapshot(snap, dest)
}

func (e *Env) DiscoverModules(root string) (*core.Discovery, error) {
	return Discover(root)
}

func (e *Env) WriteProjectFile(root, rel string, data []byte, perm os.FileMode) ([]string, error) {
	return WriteFileAtomic(root, rel, data, perm)
}

func (e *Env) WriteProjectFileStatus(root, rel string, data []byte, perm os.FileMode) ([]string, bool, error) {
	return WriteFileAtomicStatus(root, rel, data, perm)
}

func (e *Env) RemoveEmptyDirs(dirs []string) { cleanupEmptyDirs(dirs) }

func (e *Env) ParseConfigRaw(raw []byte) (*core.Config, *core.Error) {
	cfg, xe := ParseConfig(raw)
	return cfg, xe
}

func (e *Env) ParseReportRaw(raw []byte) (*core.Report, *core.Error) {
	r, xe := ParseReport(raw)
	return r, xe
}

func (e *Env) ParseTrustRaw(raw []byte) (*core.TrustFile, *core.Error) {
	t, xe := ParseTrust(raw)
	return t, xe
}

func (e *Env) ParseRegistrationRaw(raw []byte) (*core.Registration, *core.Error) {
	r, xe := ParseRegistration(raw)
	return r, xe
}

func (e *Env) ReadWorkFile(dir, name string) ([]byte, bool) {
	if !SafeSegment(name) {
		return nil, false
	}
	for _, cand := range []string{filepath.Join(dir, name), filepath.Join(dir, "artifacts", name)} {
		fi, err := os.Lstat(cand)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			continue
		}
		data, err := readNoSymlink(cand, maxJSONBytes*4)
		if err == nil {
			return data, true
		}
	}
	return nil, false
}

// CreateScratchDir creates a private per-check directory under cache.
func (e *Env) CreateScratchDir(prefix string) (string, error) {
	if err := e.EnsureCacheDir(); err != nil {
		return "", err
	}
	base := filepath.Join(e.CacheDir, "runs")
	if err := ensureDirNoSymlink(base, 0o700, false); err != nil {
		return "", err
	}
	return os.MkdirTemp(base, prefix+"-")
}

func (e *Env) ReadFileNoSymlinkAbs(path string) ([]byte, error) {
	return readNoSymlink(path, maxJSONBytes)
}

// ReadExecutionRelative reads one explicitly approved project-relative
// execution file from the current workspace without following symlinks,
// returning its current bytes and git-style mode (100644/100755).
func (e *Env) ReadExecutionRelative(root, rel string) ([]byte, string, error) {
	if !SafeRelPath(rel) {
		return nil, "", xerr("invalid_path", "execution file path is not a safe relative path")
	}
	rootHandle, err := os.OpenRoot(root)
	if err != nil {
		return nil, "", err
	}
	defer rootHandle.Close()
	f, unsafe := readWorkspaceEntry(rootHandle, rel)
	if f == nil {
		if unsafe != "" {
			return nil, "", xerr(unsafe, "execution file cannot be read safely: "+unsafe)
		}
		return nil, "", os.ErrNotExist
	}
	return append([]byte(nil), f.Content...), f.Mode, nil
}

// ReadExecutionFileAbs reads an explicitly approved absolute execution file:
// system ancestor symlinks are resolved once, then the final regular file bytes
// are read without following a final symlink.
func (e *Env) ReadExecutionFileAbs(path string) ([]byte, error) {
	if !filepath.IsAbs(path) {
		return nil, xerr("invalid_path", "execution file path must be absolute")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	return readNoSymlink(resolved, maxJSONBytes)
}

func (e *Env) ResolveHistory(root, rev string) (string, bool) {
	return ResolveHistoryCommit(root, rev)
}

func (e *Env) CaptureHistory(root, oid string) (*core.Snapshot, *core.Error) {
	return CaptureCommitSnapshot(root, oid)
}

func (e *Env) CaptureWorkspace(root string) (*core.Snapshot, *core.Error) {
	return CaptureWorkspaceSnapshot(root)
}
