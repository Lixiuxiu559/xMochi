package adapter

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/core"
	sj "github.com/Lixiuxiu559/xMochi/internal/strictjson"
)

const maxJSONBytes = 64 << 20

type Env struct {
	Cwd      string
	StateDir string
	CacheDir string
	Clock    func() time.Time
}

func canonicalAbs(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real, nil
	}
	// Path may not exist yet: canonicalize the longest existing parent.
	parent := filepath.Dir(abs)
	base := filepath.Base(abs)
	if real, err := filepath.EvalSymlinks(parent); err == nil {
		return filepath.Join(real, base), nil
	}
	return filepath.Clean(abs), nil
}

func absClean(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.Clean(abs), nil
}

// statePathTestHook is a test-only deterministic barrier for simulating a
// path identity change between verification and permission modification.
var statePathTestHook func(stage, path string)

type stateDirStep struct {
	name string
	info os.FileInfo
}

func splitStatePath(abs string) (root string, parts []string) {
	root = string(filepath.Separator)
	if vol := filepath.VolumeName(abs); vol != "" {
		root = vol + string(filepath.Separator)
	}
	rest := strings.TrimPrefix(abs, root)
	for _, p := range strings.Split(rest, string(filepath.Separator)) {
		if p == "" || p == "." {
			continue
		}
		parts = append(parts, p)
	}
	return root, parts
}

func stateOpenErr(component string, err error) error {
	if err == nil {
		return nil
	}
	if os.IsNotExist(err) {
		return err
	}
	if isUnsafeLinkError(err) {
		return xerr("unsafe_link", "state path contains a symlink: "+component)
	}
	if errors.Is(err, syscall.ENOTDIR) {
		return xerr("invalid_file", "state path is not a directory: "+component)
	}
	return err
}

func verifyStateChain(root string, parts []string, expected []stateDirStep) error {
	if len(parts) != len(expected) {
		return xerr("identity_changed", "state path identity chain incomplete")
	}
	cur, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	for i, part := range parts {
		fi, lerr := cur.Lstat(part)
		if lerr != nil || isLinkOrReparse(fi) || !fi.IsDir() || !os.SameFile(fi, expected[i].info) {
			cur.Close()
			return xerr("identity_changed", "state path identity changed at "+part)
		}
		child, oerr := cur.OpenRoot(part)
		if oerr != nil {
			cur.Close()
			return xerr("identity_changed", "state path cannot be revalidated at "+part)
		}
		cinfo, serr := child.Stat(".")
		if serr != nil || !os.SameFile(cinfo, expected[i].info) {
			child.Close()
			cur.Close()
			return xerr("identity_changed", "state path identity changed after open at "+part)
		}
		cur.Close()
		cur = child
	}
	cur.Close()
	return nil
}

// walkStateDir traverses the state path one component at a time from an opened
// filesystem root handle. Each child is opened relative to the current opened
// parent, verified to be the same directory object (os.SameFile) that was
// checked before opening, and the previous handles are closed as we descend.
// Missing components are created only relative to the verified parent handle.
// Permission changes use a file handle to the final verified directory and
// revalidate the complete path identity immediately before chmod.
func walkStateDir(path string, perm os.FileMode, create, chmodFinal bool) error {
	if path == "" {
		return errors.New("directory path unset")
	}
	abs, err := absClean(path)
	if err != nil {
		return err
	}
	root, parts := splitStatePath(abs)
	cur, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer func() {
		if cur != nil {
			cur.Close()
		}
	}()
	var chain []stateDirStep
	created := false
	for idx, part := range parts {
		fi, lerr := cur.Lstat(part)
		if lerr != nil {
			if create && os.IsNotExist(lerr) {
				if err := verifyStateChain(root, parts[:idx], chain); err != nil {
					return err
				}
				if statePathTestHook != nil {
					statePathTestHook("before-mkdir", abs)
				}
				if err := verifyStateChain(root, parts[:idx], chain); err != nil {
					return err
				}
				merr := cur.Mkdir(part, perm)
				if merr != nil && !os.IsExist(merr) {
					return stateOpenErr(part, merr)
				}
				if merr == nil {
					created = true
				}
				fi, lerr = cur.Lstat(part)
			}
			if lerr != nil {
				return stateOpenErr(part, lerr)
			}
		}
		if isLinkOrReparse(fi) {
			return xerr("unsafe_link", "state path contains a symlink: "+part)
		}
		if !fi.IsDir() {
			return xerr("invalid_file", "state path is not a directory: "+part)
		}
		child, oerr := cur.OpenRoot(part)
		if oerr != nil {
			return stateOpenErr(part, oerr)
		}
		cinfo, serr := child.Stat(".")
		if serr != nil {
			child.Close()
			return serr
		}
		if !os.SameFile(fi, cinfo) {
			child.Close()
			return xerr("identity_changed", "state path component identity changed: "+part)
		}
		old := cur
		cur = child
		old.Close()
		chain = append(chain, stateDirStep{name: part, info: cinfo})
	}
	if chmodFinal {
		if statePathTestHook != nil {
			statePathTestHook("before-chmod", abs)
		}
		if err := verifyStateChain(root, parts, chain); err != nil {
			return err
		}
		f, ferr := cur.Open(".")
		if ferr != nil {
			return ferr
		}
		st, serr := f.Stat()
		if serr != nil {
			f.Close()
			return serr
		}
		if len(chain) == 0 || !os.SameFile(chain[len(chain)-1].info, st) {
			f.Close()
			return xerr("identity_changed", "state root directory identity changed before chmod")
		}
		if cerr := f.Chmod(perm.Perm()); cerr != nil {
			f.Close()
			return cerr
		}
		if cerr := f.Close(); cerr != nil {
			return cerr
		}
	} else if err := verifyStateChain(root, parts, chain); err != nil {
		return err
	}
	if err := protectDirPlatform(abs, perm, created, create || chmodFinal); err != nil {
		return err
	}
	return nil
}

func validateDirNoSymlink(path string) error {
	return walkStateDir(path, 0, false, false)
}

func ensureDirNoSymlink(path string, perm os.FileMode, chmodFinal bool) error {
	return walkStateDir(path, perm, true, chmodFinal)
}

func NewEnv() (*Env, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	cwd, err = canonicalAbs(cwd)
	if err != nil {
		return nil, err
	}
	baseCfg, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	state := filepath.Join(baseCfg, "xmochi")
	state, err = absClean(state)
	if err != nil {
		return nil, err
	}
	if verr := validateDirNoSymlink(state); verr != nil && !os.IsNotExist(unwrapPathErr(verr)) {
		return nil, verr
	}
	baseCache, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	cache := filepath.Join(baseCache, "xmochi")
	cache, err = absClean(cache)
	if err != nil {
		return nil, err
	}
	return &Env{Cwd: cwd, StateDir: state, CacheDir: cache, Clock: time.Now}, nil
}

func (e *Env) EnsureStateDir() error {
	if e.StateDir == "" {
		return errors.New("state dir unset")
	}
	return ensureDirNoSymlink(e.StateDir, 0o700, true)
}

func (e *Env) stateDirExistsAndSafe() (bool, error) {
	if e.StateDir == "" {
		return false, errors.New("state dir unset")
	}
	if err := validateDirNoSymlink(e.StateDir); err != nil {
		if os.IsNotExist(unwrapPathErr(err)) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (e *Env) Now() time.Time {
	if e.Clock != nil {
		return e.Clock()
	}
	return time.Now()
}

// checkNoSymlinkPath ensures no existing component of absPath is a symlink
// or Windows reparse point.
func checkNoSymlinkPath(absPath string) error {
	absPath = filepath.Clean(absPath)
	root, parts := splitStatePath(absPath)
	cur := root
	for _, part := range parts {
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if isLinkOrReparse(fi) {
			return &XError{Code: "unsafe_link", Message: "path contains a symlink: " + cur}
		}
	}
	return nil
}

func readNoSymlink(path string, max int64) ([]byte, error) {
	if err := checkNoSymlinkPath(path); err != nil {
		return nil, err
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if isLinkOrReparse(fi) {
		return nil, &XError{Code: "unsafe_link", Message: "refusing to follow symlink: " + filepath.Base(path)}
	}
	if !fi.Mode().IsRegular() {
		return nil, &XError{Code: "invalid_file", Message: "not a regular file: " + filepath.Base(path)}
	}
	f, err := openReadNoFollow(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, &XError{Code: "invalid_file", Message: "not a regular file"}
	}
	if st.Size() > max {
		return nil, &XError{Code: "file_too_large", Message: "file exceeds size limit"}
	}
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, &XError{Code: "file_too_large", Message: "file exceeds size limit"}
	}
	return data, nil
}

func readFileInBase(base, rel string) ([]byte, error) {
	if !SafeRelPath(rel) && rel != "." {
		return nil, xerr("invalid_path", "path escapes project root")
	}
	p := filepath.Join(base, filepath.FromSlash(rel))
	if err := checkNoSymlinkPath(p); err != nil {
		return nil, err
	}
	return readNoSymlink(p, maxJSONBytes)
}

func writeExclusive(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := ensureDirNoSymlink(dir, 0o700, false); err != nil {
		return err
	}
	if err := checkNoSymlinkPath(path); err != nil {
		return err
	}
	f, err := writeExclusiveOpen(path, mode)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(path)
		}
	}()
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := syncDir(dir); err != nil {
		return err
	}
	ok = true
	return nil
}

// atomicSyncDirHook is a package-internal test seam simulating a directory
// fsync failure after rename.
var atomicSyncDirHook func(dir string) error

// WriteFileAtomicStatus writes temp + fsync + rename in the target directory,
// rejecting symlink targets and preserving the old file on failure. replaced
// reports whether the rename to the target path succeeded, even when a later
// directory fsync fails; callers must register an undo in that case.
func WriteFileAtomicStatus(root, rel string, data []byte, perm os.FileMode) (createdDirs []string, replaced bool, err error) {
	if !SafeRelPath(rel) {
		return nil, false, xerr("invalid_path", "path escapes project root")
	}
	full := filepath.Join(root, filepath.FromSlash(rel))
	dir := filepath.Dir(full)
	if err := checkNoSymlinkPath(dir); err != nil {
		return nil, false, err
	}
	var missing []string
	cur := dir
	for {
		_, statErr := os.Lstat(cur)
		if statErr == nil {
			break
		}
		if !os.IsNotExist(statErr) {
			return nil, false, statErr
		}
		missing = append(missing, cur)
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	createdSet := map[string]bool{}
	for i := len(missing) - 1; i >= 0; i-- {
		if err := os.Mkdir(missing[i], 0o755); err != nil {
			if fi, e := os.Lstat(missing[i]); e != nil || !fi.IsDir() {
				for _, d := range missing {
					if createdSet[d] {
						createdDirs = append(createdDirs, d)
					}
				}
				return createdDirs, false, err
			}
		} else {
			createdSet[missing[i]] = true
		}
	}
	for _, d := range missing {
		if createdSet[d] {
			createdDirs = append(createdDirs, d)
		}
	}
	if err := checkNoSymlinkPath(full); err != nil {
		return createdDirs, false, err
	}
	if fi, err := os.Lstat(full); err == nil {
		if isLinkOrReparse(fi) {
			return createdDirs, false, xerr("unsafe_link", "refusing symlink target")
		}
		if !fi.Mode().IsRegular() {
			return createdDirs, false, xerr("invalid_file", "target is not a regular file")
		}
	} else if !os.IsNotExist(err) {
		return createdDirs, false, err
	}
	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	tmp := filepath.Join(dir, "."+filepath.Base(full)+".tmp-"+hex.EncodeToString(rnd[:]))
	f, err := writeExclusiveOpen(tmp, perm)
	if err != nil {
		return createdDirs, false, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		f.Close()
		return createdDirs, false, err
	}
	if err := f.Chmod(perm); err != nil {
		f.Close()
		return createdDirs, false, err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return createdDirs, false, err
	}
	if err := f.Close(); err != nil {
		return createdDirs, false, err
	}
	if err := renameReplace(tmp, full); err != nil {
		return createdDirs, false, err
	}
	cleanup = false
	if atomicSyncDirHook != nil {
		if err := atomicSyncDirHook(dir); err != nil {
			return createdDirs, true, err
		}
	} else if err := syncDir(dir); err != nil {
		return createdDirs, true, err
	}
	return createdDirs, true, nil
}

// WriteFileAtomic writes temp + fsync + rename in the target directory,
// rejecting symlink targets and preserving the old file on failure.
func WriteFileAtomic(root, rel string, data []byte, perm os.FileMode) (createdDirs []string, err error) {
	createdDirs, _, err = WriteFileAtomicStatus(root, rel, data, perm)
	return createdDirs, err
}

func cleanupEmptyDirs(dirs []string) {
	for _, d := range dirs {
		_ = os.Remove(d) // only succeeds when empty
	}
}

// openNamedLock validates and opens one OS lock file outside the workspace.
func (e *Env) openNamedLock(name string) (*os.File, error) {
	if !SafeSegment(name) {
		return nil, xerr("invalid_value", "invalid lock name")
	}
	if err := e.EnsureStateDir(); err != nil {
		return nil, err
	}
	lockDir := filepath.Join(e.StateDir, "locks")
	if err := ensureDirNoSymlink(lockDir, 0o700, false); err != nil {
		return nil, err
	}
	p := filepath.Join(lockDir, name+".lock")
	if fi, err := os.Lstat(p); err == nil {
		if isLinkOrReparse(fi) {
			return nil, xerr("unsafe_link", "lock path is a symlink")
		}
		if !fi.Mode().IsRegular() {
			return nil, xerr("invalid_file", "lock path is not a regular file")
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	return openLockFile(p)
}

// AcquireLock uses an OS exclusive lock outside the workspace.
func (e *Env) AcquireLock(name string) (func(), error) {
	f, err := e.openNamedLock(name)
	if err != nil {
		return nil, err
	}
	if err := lockExclusiveNoWait(f); err != nil {
		_ = f.Close()
		if errors.Is(err, errLockBusy) {
			return nil, xerr("lock_busy", "project write lock is held by another process")
		}
		return nil, err
	}
	return func() {
		_ = unlockFile(f)
		_ = f.Close()
	}, nil
}

// AcquireSharedLock uses an OS shared lock outside the workspace so multiple
// readers can hold a consistent committed view concurrently while a writer is
// excluded. It never blocks.
func (e *Env) AcquireSharedLock(name string) (func(), error) {
	f, err := e.openNamedLock(name)
	if err != nil {
		return nil, err
	}
	if err := lockSharedNoWait(f); err != nil {
		_ = f.Close()
		if errors.Is(err, errLockBusy) {
			return nil, xerr("lock_busy", "shared read lock is held exclusively by another process")
		}
		return nil, err
	}
	return func() {
		_ = unlockFile(f)
		_ = f.Close()
	}, nil
}

// WriteStateFile writes a protected state file relative to the state root with
// owner-only permissions. Parent directories are created with 0700 and the
// path is checked for symlinks/reparse points before and during the atomic
// write. The returned createdDirs are ordered child-first for rollback.
func (e *Env) WriteStateFile(rel string, data []byte, perm os.FileMode) ([]string, error) {
	created, _, err := e.WriteStateFileStatus(rel, data, perm)
	return created, err
}

// WriteStateFileStatus is WriteStateFile plus whether the target rename
// replaced/created the file even if the subsequent directory fsync failed.
func (e *Env) WriteStateFileStatus(rel string, data []byte, perm os.FileMode) ([]string, bool, error) {
	if e.StateDir == "" {
		return nil, false, xerr("state_error", "state dir unset")
	}
	if !SafeRelPath(rel) || rel == "." {
		return nil, false, xerr("invalid_path", "invalid state file path")
	}
	if err := e.EnsureStateDir(); err != nil {
		return nil, false, err
	}
	full := filepath.Join(e.StateDir, filepath.FromSlash(rel))
	if err := e.CheckProtected(full, false); err != nil {
		return nil, false, err
	}
	parent := filepath.Dir(full)
	var createdParents []string
	for cur := parent; ; {
		fi, serr := os.Lstat(cur)
		if serr == nil {
			if isLinkOrReparse(fi) || !fi.IsDir() {
				return nil, false, xerr("invalid_file", "state parent is not a safe directory")
			}
			break
		}
		if !os.IsNotExist(serr) {
			return nil, false, serr
		}
		createdParents = append(createdParents, cur)
		next := filepath.Dir(cur)
		if next == cur {
			break
		}
		cur = next
	}
	if err := ensureDirNoSymlink(parent, 0o700, false); err != nil {
		cleanupEmptyDirs(createdParents)
		return nil, false, err
	}
	if err := e.CheckProtected(full, false); err != nil {
		cleanupEmptyDirs(createdParents)
		return nil, false, err
	}
	created, replaced, err := WriteFileAtomicStatus(e.StateDir, rel, data, perm)
	allCreated := append(createdParents, created...)
	if err != nil {
		if !replaced {
			cleanupEmptyDirs(allCreated)
		}
		return allCreated, replaced, err
	}
	return allCreated, true, nil
}

// RemoveStateFile removes one protected regular state file without following
// symlinks. Missing files are treated as already removed.
func (e *Env) RemoveStateFile(rel string) error {
	if e.StateDir == "" {
		return xerr("state_error", "state dir unset")
	}
	if !SafeRelPath(rel) || rel == "." {
		return xerr("invalid_path", "invalid state file path")
	}
	if ok, serr := e.stateDirExistsAndSafe(); serr != nil {
		return serr
	} else if !ok {
		return nil
	}
	full := filepath.Join(e.StateDir, filepath.FromSlash(rel))
	if err := e.CheckProtected(full, false); err != nil {
		if os.IsNotExist(unwrapPathErr(err)) {
			return nil
		}
		return err
	}
	fi, err := os.Lstat(full)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if isLinkOrReparse(fi) || !fi.Mode().IsRegular() {
		return xerr("invalid_file", "state target is not a regular file")
	}
	if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := syncDir(filepath.Dir(full)); err != nil {
		return err
	}
	return nil
}

// RemoveWorkspaceFile safely removes a regular file under the workspace root
// without following symlinks. Used only to roll back a newly created file in
// an all-or-nothing init transaction.
func (e *Env) RemoveWorkspaceFile(root, rel string) error {
	if !SafeRelPath(rel) || rel == "." {
		return xerr("invalid_path", "invalid workspace file path")
	}
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := checkNoSymlinkPath(full); err != nil {
		return err
	}
	fi, err := os.Lstat(full)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if isLinkOrReparse(fi) || !fi.Mode().IsRegular() {
		return xerr("invalid_file", "workspace target is not a regular file")
	}
	if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := syncDir(filepath.Dir(full)); err != nil {
		return err
	}
	return nil
}

func (e *Env) ToolAvailable(root, argv0 string) bool {
	exe, reason := resolveExecutable(root, argv0)
	return exe != "" && reason == ""
}

func (e *Env) ReadConfig(root string) (*core.Config, []byte, bool, error) {
	data, err := readFileInBase(root, ".xmochi/project.json")
	if err != nil {
		if os.IsNotExist(unwrapPathErr(err)) {
			return nil, nil, false, nil
		}
		if xe, ok := err.(*XError); ok && xe.Code == "invalid_file" && strings.Contains(xe.Message, ".xmochi") {
			// Missing .xmochi directory bubbles as os.IsNotExist from Lstat.
			return nil, nil, false, nil
		}
		return nil, nil, false, err
	}
	cfg, xe := ParseConfig(data)
	if xe != nil {
		return nil, data, true, xe
	}
	return cfg, data, true, nil
}

func unwrapPathErr(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe
	}
	return err
}

func (e *Env) TrustPath() string { return filepath.Join(e.StateDir, "trust.json") }

func (e *Env) ReadTrust() (*core.TrustFile, []byte, bool, error) {
	ok, serr := e.stateDirExistsAndSafe()
	if serr != nil {
		return nil, nil, false, serr
	}
	if !ok {
		return nil, nil, false, nil
	}
	p := e.TrustPath()
	data, err := readNoSymlink(p, maxJSONBytes)
	if err != nil {
		if os.IsNotExist(unwrapPathErr(err)) {
			return nil, nil, false, nil
		}
		return nil, nil, false, err
	}
	tf, xe := ParseTrust(data)
	if xe != nil {
		return nil, data, true, xe
	}
	return tf, data, true, nil
}

func (e *Env) RegistrationPath(project, producer string) string {
	return filepath.Join(e.StateDir, "registry", project, producer+".json")
}

func (e *Env) SealedRoot(project, producer string) string {
	return filepath.Join(e.StateDir, "sealed", project, producer)
}

func (e *Env) CheckProtected(path string, mustExist bool) error {
	rel, err := filepath.Rel(e.StateDir, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return xerr("untrusted_source", "path is not inside protected state dir")
	}
	if err := checkNoSymlinkPath(path); err != nil {
		return err
	}
	// Check state dir and every existing component under it.
	cur := e.StateDir
	components := []string{cur}
	for _, seg := range strings.Split(rel, string(filepath.Separator)) {
		if seg == "" || seg == "." {
			continue
		}
		cur = filepath.Join(cur, seg)
		components = append(components, cur)
	}
	for _, c := range components {
		fi, err := os.Lstat(c)
		if err != nil {
			if os.IsNotExist(err) && !mustExist {
				continue
			}
			return err
		}
		if isLinkOrReparse(fi) {
			return xerr("unsafe_link", "protected path contains symlink")
		}
		if err := checkProtectedPathPlatform(c, fi); err != nil {
			return err
		}
	}
	return nil
}

func (e *Env) ReadTrustedRegistration(project, producer string) (*core.Registration, []byte, bool, error) {
	if !SafeSegment(project) || !SafeSegment(producer) {
		return nil, nil, false, xerr("invalid_value", "invalid project or producer segment")
	}
	if ok, serr := e.stateDirExistsAndSafe(); serr != nil {
		return nil, nil, false, serr
	} else if !ok {
		return nil, nil, false, nil
	}
	p := e.RegistrationPath(project, producer)
	if err := e.CheckProtected(p, true); err != nil {
		if os.IsNotExist(unwrapPathErr(err)) {
			return nil, nil, false, nil
		}
		return nil, nil, false, err
	}
	data, err := readNoSymlink(p, maxJSONBytes)
	if err != nil {
		if os.IsNotExist(unwrapPathErr(err)) {
			return nil, nil, false, nil
		}
		return nil, nil, false, err
	}
	reg, xe := ParseRegistration(data)
	if xe != nil {
		return nil, data, true, xe
	}
	return reg, data, true, nil
}

func (e *Env) LoadBaseline(p string) (*core.Baseline, []byte, error) {
	data, err := readNoSymlink(p, maxJSONBytes)
	if err != nil {
		if os.IsNotExist(unwrapPathErr(err)) {
			return nil, nil, xerr("baseline_unverified", "baseline file missing")
		}
		if xe, ok := err.(*XError); ok {
			return nil, nil, xerr("baseline_unverified", xe.Message)
		}
		return nil, nil, xerr("baseline_unverified", "baseline unreadable")
	}
	b, xe := ParseBaseline(data)
	if xe != nil {
		return nil, data, xerr("baseline_unverified", xe.Error())
	}
	return b, data, nil
}

// ---- plans ---------------------------------------------------------------

func (e *Env) PlanPath(project, run string) string {
	return filepath.Join(e.StateDir, "plans", project, run+".json")
}

func (e *Env) SavePlan(p *core.Plan) error {
	if !SafeSegment(p.Project) || !SafeSegment(p.Run) {
		return xerr("invalid_value", "invalid plan project/run")
	}
	if err := e.EnsureStateDir(); err != nil {
		return err
	}
	p.Digest = core.ComputePlanDigest(p)
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	path := e.PlanPath(p.Project, p.Run)
	// Ensure parent dirs exist with 0700 and no symlinks.
	dir := filepath.Dir(path)
	if err := ensureDirNoSymlink(dir, 0o700, false); err != nil {
		return err
	}
	if err := checkNoSymlinkPath(path); err != nil {
		return err
	}
	return writeExclusive(path, append(b, '\n'), 0o600)
}

func (e *Env) LoadPlanFile(path string) (*core.Plan, error) {
	raw, err := readNoSymlink(path, maxJSONBytes)
	if err != nil {
		return nil, err
	}
	tree, se := sj.Parse(raw)
	if se != nil {
		return nil, fromSJ(se)
	}
	root, e2 := sj.AsObject(tree, "$")
	if e2 != nil {
		return nil, fromSJ(e2)
	}
	if xe := requireKeys(root, "$", []string{"schema", "run", "project", "scope", "config", "trust", "trustDigest", "baselineRevision", "worktree", "items", "planDigest"}, []string{"schema", "run", "project", "scope", "config", "trust", "trustDigest", "items", "planDigest"}); xe != nil {
		return nil, xe
	}
	so, e2 := sj.AsObject(root["scope"], "$.scope")
	if e2 != nil {
		return nil, fromSJ(e2)
	}
	if xe := requireKeys(so, "$.scope", []string{"requested", "actual", "baseArg", "base", "target", "reason"}, []string{"requested", "actual", "baseArg", "base", "target", "reason"}); xe != nil {
		return nil, xe
	}
	var p core.Plan
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, xerr("invalid_plan", "plan JSON cannot be mapped")
	}
	if p.Schema != 1 || p.Run == "" || p.Project == "" || p.Digest == "" {
		return nil, xerr("invalid_plan", "plan required fields missing")
	}
	if got := core.ComputePlanDigest(&p); got != p.Digest {
		return nil, xerr("invalid_plan", "plan integrity digest mismatch")
	}
	// Validate scope/baseArg presence and mode consistency.
	if err := ValidatePlanScope(p.Scope); err != nil {
		return nil, err
	}
	return &p, nil
}

func ValidatePlanScope(sc core.PlanScope) *XError {
	switch sc.Requested {
	case "incremental", "full", "staged", "base":
	default:
		return xerr("invalid_plan", "unknown plan requested mode")
	}
	if sc.Requested == "base" {
		if sc.BaseArg == nil || *sc.BaseArg == "" {
			return xerr("invalid_plan", "base plan requires non-empty baseArg")
		}
	} else if sc.BaseArg != nil {
		return xerr("invalid_plan", "non-base plan must have null baseArg")
	}
	if sc.Actual != nil {
		switch *sc.Actual {
		case "incremental", "full", "staged", "base":
		default:
			return xerr("invalid_plan", "unknown plan actual mode")
		}
	}
	return nil
}

func (e *Env) FindPlan(run string) (*core.Plan, string, error) {
	if !SafeSegment(run) {
		return nil, "", xerr("invalid_plan", "invalid run id")
	}
	if ok, serr := e.stateDirExistsAndSafe(); serr != nil {
		return nil, "", serr
	} else if !ok {
		return nil, "", xerr("invalid_plan", "plan not found")
	}
	plansDir := filepath.Join(e.StateDir, "plans")
	if err := checkNoSymlinkPath(plansDir); err != nil {
		return nil, "", err
	}
	entries, err := os.ReadDir(plansDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, "", xerr("invalid_plan", "plan not found")
		}
		return nil, "", err
	}
	var found []string
	for _, ent := range entries {
		if !ent.IsDir() || !SafeSegment(ent.Name()) {
			continue
		}
		p := filepath.Join(plansDir, ent.Name(), run+".json")
		if _, err := os.Lstat(p); err == nil {
			found = append(found, p)
		}
	}
	sort.Strings(found)
	if len(found) == 0 {
		return nil, "", xerr("invalid_plan", "plan not found")
	}
	if len(found) > 1 {
		return nil, "", xerr("invalid_plan", "ambiguous plan run id")
	}
	p, err := e.LoadPlanFile(found[0])
	if err != nil {
		if xe, ok := err.(*XError); ok && xe.Code == "invalid_plan" {
			return nil, found[0], xe
		}
		return nil, found[0], xerr("invalid_plan", "plan cannot be loaded: "+err.Error())
	}
	return p, found[0], nil
}

func (e *Env) NewRunID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("r%d", time.Now().UnixNano())
	}
	return "r" + hex.EncodeToString(b[:])
}

func (e *Env) EnsureCacheDir() error {
	if e.CacheDir == "" {
		return errors.New("cache dir unset")
	}
	return ensureDirNoSymlink(e.CacheDir, 0o700, false)
}

func isPathWithin(base, p string) bool {
	if base == "" || p == "" {
		return false
	}
	rel, err := filepath.Rel(base, p)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (e *Env) CleanupDir(path string) error {
	if path == "" {
		return nil
	}
	if !isPathWithin(e.CacheDir, path) && !isPathWithin(e.StateDir, path) {
		return xerr("invalid_path", "refusing to clean outside private roots")
	}
	return os.RemoveAll(path)
}
