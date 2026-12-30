package adapter

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

// ReadStateFileRaw reads one protected state file; missing files return
// present=false and nil error without creating state directories.
func (e *Env) ReadStateFileRaw(rel string) ([]byte, bool, error) {
	if e.StateDir == "" {
		return nil, false, xerr("state_error", "state dir unset")
	}
	if !SafeRelPath(rel) || rel == "." {
		return nil, false, xerr("invalid_path", "invalid state file path")
	}
	if ok, serr := e.stateDirExistsAndSafe(); serr != nil {
		return nil, false, serr
	} else if !ok {
		return nil, false, nil
	}
	full := filepath.Join(e.StateDir, filepath.FromSlash(rel))
	if err := e.CheckProtected(full, false); err != nil {
		if os.IsNotExist(unwrapPathErr(err)) {
			return nil, false, nil
		}
		return nil, false, err
	}
	data, err := readNoSymlink(full, maxJSONBytes)
	if err != nil {
		if os.IsNotExist(unwrapPathErr(err)) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return data, true, nil
}

func (e *Env) StatStateFileMode(rel string) (os.FileMode, bool, error) {
	if e.StateDir == "" {
		return 0, false, xerr("state_error", "state dir unset")
	}
	if !SafeRelPath(rel) || rel == "." {
		return 0, false, xerr("invalid_path", "invalid state file path")
	}
	if ok, serr := e.stateDirExistsAndSafe(); serr != nil {
		return 0, false, serr
	} else if !ok {
		return 0, false, nil
	}
	full := filepath.Join(e.StateDir, filepath.FromSlash(rel))
	if err := e.CheckProtected(full, false); err != nil {
		if os.IsNotExist(unwrapPathErr(err)) {
			return 0, false, nil
		}
		return 0, false, err
	}
	fi, err := os.Lstat(full)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, false, nil
		}
		return 0, false, err
	}
	if isLinkOrReparse(fi) || !fi.Mode().IsRegular() {
		return 0, false, xerr("invalid_file", "state target is not a regular file")
	}
	return fi.Mode().Perm(), true, nil
}

func (e *Env) StatWorkspaceFileMode(root, rel string) (os.FileMode, bool, error) {
	if !SafeRelPath(rel) || rel == "." {
		return 0, false, xerr("invalid_path", "invalid workspace file path")
	}
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := checkNoSymlinkPath(full); err != nil {
		return 0, false, err
	}
	fi, err := os.Lstat(full)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, false, nil
		}
		return 0, false, err
	}
	if isLinkOrReparse(fi) || !fi.Mode().IsRegular() {
		return 0, false, xerr("invalid_file", "workspace target is not a regular file")
	}
	return fi.Mode().Perm(), true, nil
}

// ReadWorkspaceFileBinding reads a workspace file (no symlinks) and returns
// its snapshot mode and content digest for live binding verification.
func (e *Env) ReadWorkspaceFileBinding(root, rel string) (string, string, string) {
	if !SafeRelPath(rel) || rel == "." {
		return "", "", "invalid_path"
	}
	rootHandle, err := os.OpenRoot(root)
	if err != nil {
		return "", "", "unreadable"
	}
	defer rootHandle.Close()
	f, unsafe := readWorkspaceEntry(rootHandle, rel)
	if unsafe != "" {
		return "", "", unsafe
	}
	if f == nil {
		return "", "", "missing_input"
	}
	return f.Mode, f.Digest, ""
}

// StaticWorkspaceSnapshot performs a pure local-filesystem scan (no Git and
// no external commands). It records file modes, content digests and unsafe
// entries. Used for review/confirmation before any executable path.
func (e *Env) StaticWorkspaceSnapshot(root string) (*core.Snapshot, *core.Error) {
	snap, err := captureWorkspace(root, false)
	if err != nil {
		var xe *core.Error
		if errors.As(err, &xe) {
			return nil, xe
		}
		return nil, xerr("snapshot_error", err.Error())
	}
	return snap, nil
}

// ResolveToolIdentity resolves argv[0] read-only to an actual executable and
// returns its absolute path, file identity and content digest. It never
// executes the tool or creates files.
func (e *Env) ResolveToolIdentity(root, argv0 string) (*core.ToolIdentity, *core.Error) {
	exe, reason := resolveExecutable(root, argv0)
	if exe == "" {
		if reason == "missing" {
			return nil, xerr("missing_tool", "executable not found: "+argv0)
		}
		return nil, xerr("untrusted_command", "executable path is not safe or not executable: "+reason)
	}
	exeAbs, err := filepath.Abs(exe)
	if err != nil {
		return nil, xerr("untrusted_command", "cannot resolve executable path")
	}
	fi, err := os.Stat(exeAbs)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, xerr("missing_tool", "executable not found: "+argv0)
		}
		return nil, xerr("untrusted_command", "cannot inspect executable: "+err.Error())
	}
	if !fi.Mode().IsRegular() || !hasExecutablePermission(fi) {
		return nil, xerr("untrusted_command", "executable path is not a regular executable file")
	}
	real := exeAbs
	if r, rerr := filepath.EvalSymlinks(exeAbs); rerr == nil {
		real = r
	}
	rfi, err := os.Stat(real)
	if err != nil || !rfi.Mode().IsRegular() {
		return nil, xerr("untrusted_command", "untrusted executable target is not a regular file")
	}
	f, err := os.Open(real)
	if err != nil {
		return nil, xerr("untrusted_command", "cannot read executable digest: "+err.Error())
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, xerr("untrusted_command", "cannot read executable digest: "+err.Error())
	}
	dev, ino := fileSystemIdentity(rfi)
	return &core.ToolIdentity{
		Path: exeAbs, RealPath: real, Mode: uint32(rfi.Mode().Perm()),
		Size: rfi.Size(), ModTimeNanos: rfi.ModTime().UnixNano(),
		Dev: dev, Ino: ino, Digest: hex.EncodeToString(h.Sum(nil)),
	}, nil
}

// verifyExecutableIdentityPath re-checks a resolved executable object right
// before it is spawned so a path replacement between authorization and start
// is rejected. It returns a non-empty reason on mismatch.
func verifyExecutableIdentityPath(path string, expected *core.ToolIdentity) string {
	if path == "" || expected == nil {
		return "untrusted executable identity missing"
	}
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() || !hasExecutablePermission(fi) {
		return "untrusted executable missing or not executable"
	}
	real := path
	if r, rerr := filepath.EvalSymlinks(path); rerr == nil {
		real = r
	}
	rfi, err := os.Stat(real)
	if err != nil || !rfi.Mode().IsRegular() {
		return "untrusted executable target is not a regular file"
	}
	f, err := os.Open(real)
	if err != nil {
		return "untrusted executable unreadable"
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "untrusted executable unreadable"
	}
	digest := hex.EncodeToString(h.Sum(nil))
	dev, ino := fileSystemIdentity(rfi)
	if expected.RealPath != "" && filepath.Clean(real) != filepath.Clean(expected.RealPath) {
		return "untrusted executable real path changed"
	}
	if uint32(rfi.Mode().Perm()) != expected.Mode || rfi.Size() != expected.Size ||
		rfi.ModTime().UnixNano() != expected.ModTimeNanos || digest != expected.Digest {
		return "untrusted executable identity changed"
	}
	if expected.Dev != "" && dev != expected.Dev {
		return "untrusted executable device identity changed"
	}
	if expected.Ino != "" && ino != expected.Ino {
		return "untrusted executable file identity changed"
	}
	return ""
}
