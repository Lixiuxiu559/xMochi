package adapter

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

type SnapshotFile = core.SnapshotFile
type Snapshot = core.Snapshot
type CaptureResult = core.CaptureResult
type DriftResult = core.DriftResult

func gitEnv() []string {
	return gitEnvWithSelection(nil)
}

func gitEnvWithSelection(selection map[string]string) []string {
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
		"LC_ALL=C",
		"LANG=C",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_NO_LAZY_FETCH=1",
		"GIT_CONFIG_NOSYSTEM=1",
	}
	for _, key := range []string{"GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES"} {
		if value, ok := selection[key]; ok {
			env = append(env, key+"="+value)
		}
	}
	return env
}

// stagedGitEnv builds the controlled Git environment for staged snapshot
// capture. Only the index and object-store selection variables are inherited
// from the caller. When the caller's working directory and root are the same
// directory, raw values pass through so Git applies its own path and quoting
// semantics (including symlink parent components, Windows drive forms, and
// C-style alternates). Otherwise relative paths are anchored to the caller's
// working directory without lexical Clean/Join folding.
func stagedGitEnv(root string) ([]string, *XError) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, xerr("git_error", "cannot resolve caller working directory for staged Git environment")
	}
	raw := map[string]string{}
	for _, key := range []string{"GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES"} {
		if value, ok := os.LookupEnv(key); ok {
			raw[key] = value
		}
	}
	if sameDirectory(cwd, root) {
		return gitEnvWithSelection(raw), nil
	}
	windows := runtime.GOOS == "windows"
	selection := map[string]string{}
	for _, key := range []string{"GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES"} {
		value, ok := raw[key]
		if !ok {
			continue
		}
		if key == "GIT_ALTERNATE_OBJECT_DIRECTORIES" {
			resolved, xe := resolveAlternateObjectDirectories(cwd, value, windows)
			if xe != nil {
				return nil, xe
			}
			selection[key] = resolved
			continue
		}
		resolved, xe := resolveStagedEnvPath(cwd, value, windows)
		if xe != nil {
			return nil, xe
		}
		selection[key] = resolved
	}
	return gitEnvWithSelection(selection), nil
}

func sameDirectory(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	if ai, err := os.Stat(a); err == nil {
		if bi, err := os.Stat(b); err == nil && os.SameFile(ai, bi) {
			return true
		}
	}
	if runtime.GOOS == "windows" {
		trim := func(v string) string { return strings.TrimRight(v, "\\/") }
		return strings.EqualFold(trim(a), trim(b))
	}
	return false
}

func resolveStagedEnvPath(cwd, value string, windows bool) (string, *XError) {
	if value == "" {
		return "", nil
	}
	if windows {
		return resolveWindowsStagedEnvPath(cwd, value)
	}
	if strings.HasPrefix(value, "/") {
		return value, nil
	}
	if cwd == "" {
		return "", xerr("git_error", "cannot resolve staged relative path: caller working directory unavailable")
	}
	if strings.HasSuffix(cwd, "/") {
		return cwd + value, nil
	}
	return cwd + "/" + value, nil
}

func resolveWindowsStagedEnvPath(cwd, value string) (string, *XError) {
	if value == "" {
		return "", nil
	}
	// UNC or device-namespace paths are already rooted.
	if len(value) >= 2 && isWindowsPathSeparator(value[0]) && isWindowsPathSeparator(value[1]) {
		return value, nil
	}
	// Drive-absolute path, e.g. C:\dir or C:/dir.
	if len(value) >= 3 && isASCIIAlpha(value[0]) && value[1] == ':' && isWindowsPathSeparator(value[2]) {
		return value, nil
	}
	// Root-relative path, e.g. \Users\... (root of the current drive).
	if isWindowsPathSeparator(value[0]) {
		drive, ok := windowsDrivePrefix(cwd)
		if !ok {
			return "", xerr("git_error", "cannot resolve Windows root-relative staged path without caller drive")
		}
		return drive + value, nil
	}
	// Drive-relative path, e.g. C:..\dir (current directory on drive C).
	if len(value) >= 2 && isASCIIAlpha(value[0]) && value[1] == ':' {
		drive, ok := windowsDrivePrefix(cwd)
		if !ok || !strings.EqualFold(drive, value[:2]) {
			return "", xerr("git_error", "cannot resolve Windows drive-relative staged path for another drive")
		}
		rest := value[2:]
		if rest == "" {
			return cwd, nil
		}
		if strings.HasSuffix(cwd, `\`) || strings.HasSuffix(cwd, "/") {
			return cwd + rest, nil
		}
		return cwd + `\` + rest, nil
	}
	if cwd == "" {
		return "", xerr("git_error", "cannot resolve staged relative path: caller working directory unavailable")
	}
	if strings.HasSuffix(cwd, `\`) || strings.HasSuffix(cwd, "/") {
		return cwd + value, nil
	}
	return cwd + `\` + value, nil
}

func isWindowsPathSeparator(c byte) bool {
	return c == '\\' || c == '/'
}

func isASCIIAlpha(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}

func windowsDrivePrefix(path string) (string, bool) {
	if len(path) >= 2 && isASCIIAlpha(path[0]) && path[1] == ':' {
		return path[:2], true
	}
	return "", false
}

func alternateObjectPathSeparatorFor(windows bool) byte {
	if windows {
		return ';'
	}
	return ':'
}

func alternateObjectPathSeparator() byte {
	return alternateObjectPathSeparatorFor(runtime.GOOS == "windows")
}

func resolveAlternateObjectDirectories(cwd, raw string, windows bool) (string, *XError) {
	sep := alternateObjectPathSeparatorFor(windows)
	entries, xe := splitAlternateObjectDirectories(raw, sep)
	if xe != nil {
		return "", xe
	}
	resolved := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry == "" {
			continue
		}
		pathValue, xe := resolveStagedEnvPath(cwd, entry, windows)
		if xe != nil {
			return "", xe
		}
		resolved = append(resolved, quoteAlternateObjectPath(pathValue, sep))
	}
	return strings.Join(resolved, string(sep)), nil
}

func splitAlternateObjectDirectories(raw string, sep byte) ([]string, *XError) {
	var out []string
	for i := 0; i < len(raw); {
		if raw[i] == '"' {
			value, next, ok := unquoteGitCStyle(raw, i)
			if !ok {
				return nil, xerr("git_error", "invalid quoted path in GIT_ALTERNATE_OBJECT_DIRECTORIES")
			}
			if next < len(raw) && raw[next] != sep {
				return nil, xerr("git_error", "invalid GIT_ALTERNATE_OBJECT_DIRECTORIES entry after quoted path")
			}
			out = append(out, value)
			if next >= len(raw) {
				break
			}
			i = next + 1
			if i == len(raw) {
				out = append(out, "")
			}
			continue
		}
		j := strings.IndexByte(raw[i:], sep)
		if j < 0 {
			out = append(out, raw[i:])
			break
		}
		out = append(out, raw[i:i+j])
		i += j + 1
		if i == len(raw) {
			out = append(out, "")
			break
		}
	}
	return out, nil
}

func unquoteGitCStyle(raw string, start int) (string, int, bool) {
	if start >= len(raw) || raw[start] != '"' {
		return "", start, false
	}
	var b strings.Builder
	i := start + 1
	for i < len(raw) {
		c := raw[i]
		if c == '"' {
			return b.String(), i + 1, true
		}
		if c != '\\' {
			b.WriteByte(c)
			i++
			continue
		}
		i++
		if i >= len(raw) {
			return "", 0, false
		}
		esc := raw[i]
		i++
		switch esc {
		case 'a':
			b.WriteByte('\a')
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'v':
			b.WriteByte('\v')
		case '\\':
			b.WriteByte('\\')
		case '"':
			b.WriteByte('"')
		case '0', '1', '2', '3', '4', '5', '6', '7':
			// Git's C-style unquote requires exactly three octal digits.
			if i+1 >= len(raw) {
				return "", 0, false
			}
			d1, d2 := raw[i], raw[i+1]
			if d1 < '0' || d1 > '7' || d2 < '0' || d2 > '7' {
				return "", 0, false
			}
			value := int(esc-'0')*64 + int(d1-'0')*8 + int(d2-'0')
			if value > 255 {
				return "", 0, false
			}
			i += 2
			b.WriteByte(byte(value))
		default:
			return "", 0, false
		}
	}
	return "", 0, false
}

func quoteAlternateObjectPath(value string, sep byte) string {
	if value == "" {
		return ""
	}
	needsQuote := value[0] == '"'
	if !needsQuote {
		for i := 0; i < len(value); i++ {
			c := value[i]
			if c == '"' || c == sep || c < 0x20 || c == 0x7f {
				needsQuote = true
				break
			}
		}
	}
	if !needsQuote {
		return value
	}
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch c {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\a':
			b.WriteString(`\a`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\v':
			b.WriteString(`\v`)
		default:
			if c < 0x20 || c == 0x7f {
				fmt.Fprintf(&b, "\\%03o", c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func gitBinary() (string, error) {
	p, err := exec.LookPath("git")
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return abs, nil
}

func runGit(ctx context.Context, root string, stdin []byte, args ...string) ([]byte, int, string, error) {
	return runGitWithEnv(ctx, root, gitEnv(), stdin, args...)
}

func runGitWithEnv(ctx context.Context, root string, env []string, stdin []byte, args ...string) ([]byte, int, string, error) {
	bin, err := gitBinary()
	if err != nil {
		return nil, -1, "", xerr("git_unavailable", "git executable not found")
	}
	full := []string{"--no-replace-objects", "-C", root, "-c", "core.quotepath=false", "-c", "core.fsmonitor=false"}
	full = append(full, args...)
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, full...)
	cmd.Env = env
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err = cmd.Run()
	if err == nil {
		return out.Bytes(), 0, errb.String(), nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return out.Bytes(), ee.ExitCode(), errb.String(), nil
	}
	return out.Bytes(), -1, errb.String(), err
}

func gitRepo(root string) bool {
	return gitRepoWithEnv(root, gitEnv())
}

func gitRepoWithEnv(root string, env []string) bool {
	_, code, _, err := runGitWithEnv(context.Background(), root, env, nil, "rev-parse", "--git-dir")
	return err == nil && code == 0
}

func gitResolveCommit(root, rev string) (string, bool) {
	return gitResolveCommitWithEnv(root, rev, gitEnv())
}

func gitResolveCommitWithEnv(root, rev string, env []string) (string, bool) {
	if rev == "" || strings.ContainsRune(rev, 0) {
		return "", false
	}
	out, code, _, err := runGitWithEnv(context.Background(), root, env, nil, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}")
	if err != nil || code != 0 {
		return "", false
	}
	lines := strings.Fields(strings.TrimSpace(string(out)))
	if len(lines) != 1 || !isObjectID(lines[0]) {
		return "", false
	}
	return lines[0], true
}

func isObjectID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func gitObjectType(root, oid string) (string, bool) {
	return gitObjectTypeWithEnv(root, oid, gitEnv())
}

func gitObjectTypeWithEnv(root, oid string, env []string) (string, bool) {
	if !isObjectID(oid) {
		return "", false
	}
	out, code, _, err := runGitWithEnv(context.Background(), root, env, nil, "cat-file", "-t", oid)
	if err != nil || code != 0 {
		return "", false
	}
	return strings.TrimSpace(string(out)), true
}

func VerifyBaseObject(root, oid string, allowTree bool) bool {
	t, ok := gitObjectType(root, oid)
	if !ok {
		return false
	}
	if t == "commit" {
		return true
	}
	return allowTree && t == "tree"
}

func gitShallow(root string) bool {
	out, code, _, err := runGit(context.Background(), root, nil, "rev-parse", "--is-shallow-repository")
	if err != nil || code != 0 {
		return false
	}
	return strings.TrimSpace(string(out)) == "true"
}

func gitEmptyTree(root string) (string, bool) {
	return gitEmptyTreeWithEnv(root, gitEnv())
}

func gitEmptyTreeWithEnv(root string, env []string) (string, bool) {
	out, code, _, err := runGitWithEnv(context.Background(), root, env, []byte{}, "hash-object", "-t", "tree", "--stdin")
	if err != nil || code != 0 {
		return "", false
	}
	oid := strings.TrimSpace(string(out))
	if !isObjectID(oid) {
		return "", false
	}
	return oid, true
}

func splitNULPaths(raw []byte) ([]string, error) {
	if len(raw) == 0 {
		return []string{}, nil
	}
	parts := bytes.Split(raw, []byte{0})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if len(p) == 0 {
			continue
		}
		if !utf8.Valid(p) {
			return nil, xerr("invalid_path", "git returned a path that is not valid UTF-8")
		}
		s := string(p)
		if !SafeRelPath(s) {
			return nil, xerr("unsafe_path", "git returned a path that escapes the project")
		}
		out = append(out, s)
	}
	sort.Strings(out)
	return out, nil
}

func gitDiffNames(root string, cached bool, args ...string) ([]string, error) {
	baseArgs := []string{"--no-optional-locks", "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--name-only", "-z"}
	if cached {
		baseArgs = append(baseArgs, "--cached")
	}
	baseArgs = append(baseArgs, args...)
	baseArgs = append(baseArgs, "--")
	out, code, stderr, err := runGit(context.Background(), root, nil, baseArgs...)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, xerr("git_error", strings.TrimSpace(stderr))
	}
	return splitNULPaths(out)
}

func dedupSorted(xs []string) []string {
	if len(xs) == 0 {
		return []string{}
	}
	sort.Strings(xs)
	out := xs[:0]
	for _, x := range xs {
		if len(out) == 0 || out[len(out)-1] != x {
			out = append(out, x)
		}
	}
	return out
}

func rootBoundaryError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	if isUnsafeLinkError(err) {
		return "unsafe_link"
	}
	return "unreadable"
}

// readWorkspaceEntry reads one regular file from an already opened project-root
// os.Root handle. Every path component is checked with Root.Lstat without
// following links, and the bytes/mode come from a single Root.OpenFile object
// opened with O_NONBLOCK so a race to a FIFO cannot hang or escape the root.
func readWorkspaceEntry(root *os.Root, rel string) (*SnapshotFile, string) {
	if root == nil || !SafeRelPath(rel) || !utf8.ValidString(rel) {
		return nil, "invalid_path"
	}
	access := path.Clean(rel)
	parts := strings.Split(access, "/")
	prefix := ""
	for i, part := range parts {
		if part == "" || part == "." {
			if i == len(parts)-1 && prefix == "" {
				prefix = "."
			} else {
				continue
			}
		} else if prefix == "" || prefix == "." {
			prefix = part
		} else {
			prefix += "/" + part
		}
		fi, err := root.Lstat(prefix)
		if err != nil {
			if rootBoundaryError(err) == "" {
				return nil, ""
			}
			return nil, rootBoundaryError(err)
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return nil, "unsafe_link"
		}
		if i == len(parts)-1 {
			if !fi.Mode().IsRegular() {
				return nil, "unsupported_type"
			}
		} else if !fi.IsDir() {
			return nil, "unreadable"
		}
	}
	f, err := openRootEntryNoBlock(root, access)
	if err != nil {
		if rootBoundaryError(err) == "" {
			return nil, ""
		}
		return nil, rootBoundaryError(err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, "unreadable"
	}
	if !st.Mode().IsRegular() {
		return nil, "unsupported_type"
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, "unreadable"
	}
	mode := fileSnapshotMode(rel, st)
	return &SnapshotFile{Path: rel, Mode: mode, Digest: core.DigestBytes(data), Content: data}, ""
}

func captureWorkspace(root string, gitAware bool) (*Snapshot, error) {
	snap := &Snapshot{Files: map[string]*SnapshotFile{}, Unsafe: map[string]string{}, Mode: "workspace"}
	rootHandle, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer rootHandle.Close()
	if gitAware && gitRepo(root) {
		trackedOut, code, stderr, err := runGit(context.Background(), root, nil, "ls-files", "--cached", "-z", "--")
		if err != nil {
			return nil, err
		}
		if code != 0 {
			return nil, xerr("git_error", strings.TrimSpace(stderr))
		}
		tracked, err := splitNULPaths(trackedOut)
		if err != nil {
			return nil, err
		}
		untrackedOut, code, stderr, err := runGit(context.Background(), root, nil, "ls-files", "--others", "--exclude-standard", "-z", "--")
		if err != nil {
			return nil, err
		}
		if code != 0 {
			return nil, xerr("git_error", strings.TrimSpace(stderr))
		}
		untracked, err := splitNULPaths(untrackedOut)
		if err != nil {
			return nil, err
		}
		all := dedupSorted(append(append([]string{}, tracked...), untracked...))
		for _, p := range all {
			f, unsafe := readWorkspaceEntry(rootHandle, p)
			if unsafe != "" {
				snap.Unsafe[p] = unsafe
				continue
			}
			if f == nil {
				continue // tracked deletion
			}
			snap.Files[p] = f
		}
		return snap, nil
	}
	// Non-git recursive walk rooted in the constrained Root FS; symlinks and
	// special files are recorded as unsafe and never opened or traversed.
	err = fs.WalkDir(rootHandle.FS(), ".", func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if p == "." {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			snap.Unsafe[p] = "unsafe_link"
			return nil
		}
		f, unsafe := readWorkspaceEntry(rootHandle, p)
		if unsafe != "" {
			snap.Unsafe[p] = unsafe
			return nil
		}
		if f != nil {
			snap.Files[p] = f
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return snap, nil
}

func indexIntentToAdd(root string) map[string]bool {
	return indexIntentToAddWithEnv(root, gitEnv())
}

func indexIntentToAddWithEnv(root string, env []string) map[string]bool {
	intent := map[string]bool{}
	statusOut, scode, _, serr := runGitWithEnv(context.Background(), root, env, nil, "status", "--porcelain=v2", "-z", "--untracked-files=no")
	if serr != nil || scode != 0 {
		return intent
	}
	parts := bytes.Split(statusOut, []byte{0})
	for _, rec := range parts {
		if len(rec) < 3 || rec[0] != '1' || rec[1] != ' ' {
			continue
		}
		fields := bytes.SplitN(rec, []byte(" "), 9)
		if len(fields) < 9 {
			continue
		}
		xy := string(fields[1])
		if xy == ".A" || xy == " A" {
			intent[string(fields[8])] = true
		}
	}
	return intent
}

// ReadConfigStaged reads .xmochi/project.json from Git index objects only.
// It never falls back to the worktree config.
func (e *Env) ReadConfigStaged(root string) (*core.Config, []byte, bool, error) {
	env, envErr := stagedGitEnv(root)
	if envErr != nil {
		return nil, nil, false, envErr
	}
	if !gitRepoWithEnv(root, env) {
		return nil, nil, false, xerr("git_unavailable", "staged mode requires a Git repository")
	}
	out, code, stderr, err := runGitWithEnv(context.Background(), root, env, nil, "ls-files", "--cached", "--stage", "-z", "--", ".xmochi/project.json")
	if err != nil {
		return nil, nil, false, xerr("git_unavailable", err.Error())
	}
	if code != 0 {
		return nil, nil, false, xerr("git_error", strings.TrimSpace(stderr))
	}
	entries, xe := parseIndexEntries(out)
	if xe != nil {
		return nil, nil, false, xe
	}
	if len(entries) == 0 {
		return nil, nil, false, nil
	}
	if len(entries) > 1 || entries[0].stage != 0 {
		return nil, nil, false, xerr("index_conflict", "staged config has conflicting index stages")
	}
	ent := entries[0]
	if indexIntentToAddWithEnv(root, env)[ent.path] {
		return nil, nil, false, xerr("missing_object", "staged config is intent-to-add without object")
	}
	switch ent.mode {
	case "100644", "100755":
	case "120000":
		return nil, nil, false, xerr("unsafe_link", "staged config is a symlink")
	case "160000":
		return nil, nil, false, xerr("submodule_unresolved", "staged config is a submodule")
	default:
		return nil, nil, false, xerr("unsupported_type", "staged config has unsupported mode")
	}
	if !isObjectID(ent.oid) || strings.Trim(ent.oid, "0") == "" {
		return nil, nil, false, xerr("missing_object", "staged config object id missing")
	}
	blob, bcode, _, berr := runGitWithEnv(context.Background(), root, env, nil, "cat-file", "blob", ent.oid)
	if berr != nil {
		return nil, nil, false, xerr("git_unavailable", berr.Error())
	}
	if bcode != 0 {
		return nil, nil, false, xerr("missing_object", "staged config object missing")
	}
	cfg, pxe := ParseConfig(blob)
	if pxe != nil {
		return nil, blob, true, pxe
	}
	return cfg, blob, true, nil
}

type indexEntry struct {
	mode, oid, path string
	stage           int
}

func parseIndexEntries(raw []byte) ([]indexEntry, *XError) {
	var out []indexEntry
	if len(raw) == 0 {
		return nil, nil
	}
	for _, rec := range bytes.Split(raw, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		tab := bytes.IndexByte(rec, '\t')
		if tab < 0 {
			return nil, xerr("index_invalid", "malformed git index entry")
		}
		meta := strings.Fields(string(rec[:tab]))
		if len(meta) != 3 {
			return nil, xerr("index_invalid", "malformed git index metadata")
		}
		stage, err := strconv.Atoi(meta[2])
		if err != nil {
			return nil, xerr("index_invalid", "invalid index stage")
		}
		pathBytes := rec[tab+1:]
		if !utf8.Valid(pathBytes) {
			return nil, xerr("invalid_path", "index path is not valid UTF-8")
		}
		p := string(pathBytes)
		if !SafeRelPath(p) {
			return nil, xerr("unsafe_path", "index path escapes project")
		}
		out = append(out, indexEntry{mode: meta[0], oid: meta[1], path: p, stage: stage})
	}
	return out, nil
}

func captureIndex(root, base string, env []string) (*Snapshot, string, []string, *XError) {
	raw, code, stderr, err := runGitWithEnv(context.Background(), root, env, nil, "ls-files", "--cached", "--stage", "-z", "--")
	if err != nil {
		return nil, "", nil, xerr("git_unavailable", err.Error())
	}
	if code != 0 {
		return nil, "", nil, xerr("git_error", strings.TrimSpace(stderr))
	}
	sig := core.DigestBytes(raw)
	entries, xe := parseIndexEntries(raw)
	if xe != nil {
		return nil, "", nil, xe
	}
	// Detect unmerged/conflict stages and intent-to-add entries.
	intent := indexIntentToAddWithEnv(root, env)
	snap := &Snapshot{Files: map[string]*SnapshotFile{}, Unsafe: map[string]string{}, Mode: "index"}
	// Preserve deterministic order.
	sort.Slice(entries, func(i, j int) bool { return entries[i].path < entries[j].path })
	for _, ent := range entries {
		if ent.stage != 0 {
			return nil, "", nil, xerr("index_conflict", "index has unmerged conflict stages")
		}
		if intent[ent.path] {
			return nil, "", nil, xerr("missing_object", "index entry is intent-to-add without object")
		}
		switch ent.mode {
		case "100644", "100755":
			if !isObjectID(ent.oid) || strings.Trim(ent.oid, "0") == "" {
				return nil, "", nil, xerr("missing_object", "index entry has no object id")
			}
			blob, code, _, err := runGitWithEnv(context.Background(), root, env, nil, "cat-file", "blob", ent.oid)
			if err != nil {
				return nil, "", nil, xerr("git_unavailable", err.Error())
			}
			if code != 0 {
				return nil, "", nil, xerr("missing_object", "index object missing: "+ent.path)
			}
			snap.Files[ent.path] = &SnapshotFile{Path: ent.path, Mode: ent.mode, Digest: core.DigestBytes(blob), Content: blob}
		case "120000":
			snap.Unsafe[ent.path] = "unsafe_link"
		case "160000":
			snap.Unsafe[ent.path] = "submodule_unresolved"
		default:
			snap.Unsafe[ent.path] = "unsupported_type"
		}
	}
	var changes []string
	if base != "" {
		treeOut, tcode, tstderr, terr := runGitWithEnv(context.Background(), root, env, nil, "ls-tree", "-r", "-z", base)
		if terr != nil {
			return nil, "", nil, xerr("git_unavailable", terr.Error())
		}
		if tcode != 0 {
			return nil, "", nil, xerr("git_error", strings.TrimSpace(tstderr))
		}
		baseEntries := map[string]string{}
		for _, rec := range bytes.Split(treeOut, []byte{0}) {
			if len(rec) == 0 {
				continue
			}
			tab := bytes.IndexByte(rec, '\t')
			if tab < 0 {
				return nil, "", nil, xerr("git_error", "malformed ls-tree entry")
			}
			meta := strings.Fields(string(rec[:tab]))
			if len(meta) != 3 {
				return nil, "", nil, xerr("git_error", "malformed ls-tree metadata")
			}
			p := string(rec[tab+1:])
			baseEntries[p] = meta[0] + "\x00" + meta[2]
		}
		idxEntries := map[string]string{}
		for _, ent := range entries {
			idxEntries[ent.path] = ent.mode + "\x00" + ent.oid
		}
		changed := map[string]bool{}
		for p, v := range idxEntries {
			if bv, ok := baseEntries[p]; !ok || bv != v {
				changed[p] = true
			}
		}
		for p := range baseEntries {
			if _, ok := idxEntries[p]; !ok {
				changed[p] = true
			}
		}
		for p := range changed {
			changes = append(changes, p)
		}
		sort.Strings(changes)
	}
	return snap, sig, changes, nil
}

func rawToString(b []byte) string { return string(b) }

func computeLayers(root, base, head string) (map[string][]string, error) {
	layers := map[string][]string{}
	add := func(layer string, paths []string) {
		for _, p := range paths {
			for _, existing := range layers[p] {
				if existing == layer {
					goto next
				}
			}
			layers[p] = append(layers[p], layer)
		next:
		}
	}
	if head != "" && base != "" {
		committed, err := gitDiffNames(root, false, base, head)
		if err != nil {
			return nil, err
		}
		add("committed", committed)
		staged, err := gitDiffNames(root, true, head)
		if err != nil {
			return nil, err
		}
		add("staged", staged)
	}
	unstaged, err := gitDiffNames(root, false)
	if err != nil {
		return nil, err
	}
	add("unstaged", unstaged)
	untrackedOut, code, stderr, err := runGit(context.Background(), root, nil, "ls-files", "--others", "--exclude-standard", "-z", "--")
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, xerr("git_error", strings.TrimSpace(stderr))
	}
	untracked, err := splitNULPaths(untrackedOut)
	if err != nil {
		return nil, err
	}
	add("untracked", untracked)
	return layers, nil
}

func localScope(req string, actual, baseArg, base, target, reason *string) core.PlanScope {
	return core.PlanScope{Requested: req, Actual: actual, BaseArg: baseArg, Base: base, Target: target, Reason: reason}
}

func strptr(s string) *string { return &s }

func gitIndexSignature(root string, env []string) (string, *XError) {
	raw, code, stderr, err := runGitWithEnv(context.Background(), root, env, nil, "ls-files", "--cached", "--stage", "-z", "--")
	if err != nil {
		return "", xerr("git_unavailable", err.Error())
	}
	if code != 0 {
		return "", xerr("git_error", strings.TrimSpace(stderr))
	}
	return core.DigestBytes(raw), nil
}

func fixedHeadValue(root string, env []string) (string, bool) {
	if oid, ok := gitResolveCommitWithEnv(root, "HEAD", env); ok {
		return oid, true
	}
	return gitEmptyTreeWithEnv(root, env)
}

func fillWorkspaceGitRefs(root string, res *CaptureResult) *XError {
	if !res.GitAware {
		return nil
	}
	env := gitEnv()
	if head, ok := fixedHeadValue(root, env); ok {
		res.HeadCommit = head
	}
	sig, xe := gitIndexSignature(root, env)
	if xe != nil {
		return xe
	}
	res.IndexSig = sig
	return nil
}

// CaptureInitial resolves the requested scope mode for a fresh check.
func CaptureInitial(root string, cfg *core.Config, mode string, baseArg *string) *CaptureResult {
	res := &CaptureResult{}
	switch mode {
	case "full":
		snap, err := captureWorkspace(root, true)
		if err != nil {
			res.Err = asXError(err)
			return res
		}
		res.Snapshot = snap
		res.Scope = localScope("full", strptr("full"), nil, nil, nil, nil)
		res.GitAware = gitRepo(root)
		if xe := fillWorkspaceGitRefs(root, res); xe != nil {
			res.Err = xe
			return res
		}
		return res
	case "base":
		if baseArg == nil {
			res.Err = xerr("usage_error", "missing --base argument")
			return res
		}
		if *baseArg == "" || !gitRepo(root) {
			scope := localScope("base", nil, baseArg, nil, nil, strptr("invalid_base"))
			scope.Actual = nil
			res.Scope = scope
			res.InvalidBase = true
			return res
		}
		oid, ok := gitResolveCommit(root, *baseArg)
		if !ok {
			scope := localScope("base", nil, baseArg, nil, nil, strptr("invalid_base"))
			scope.Actual = nil
			res.Scope = scope
			res.InvalidBase = true
			return res
		}
		snap, err := captureWorkspace(root, true)
		if err != nil {
			res.Err = asXError(err)
			return res
		}
		changes, err := gitDiffNames(root, false, oid)
		if err != nil {
			res.Err = asXError(err)
			return res
		}
		untracked, err := gitUntracked(root)
		if err != nil {
			res.Err = asXError(err)
			return res
		}
		res.NetChanges = dedupSorted(append(changes, untracked...))
		res.Scope = localScope("base", strptr("base"), baseArg, &oid, nil, nil)
		res.Snapshot = snap
		res.GitAware = true
		res.BaseKind = "commit"
		res.BaseArgCommit = oid
		if xe := fillWorkspaceGitRefs(root, res); xe != nil {
			res.Err = xe
			return res
		}
		return res
	case "staged":
		env, envErr := stagedGitEnv(root)
		if envErr != nil {
			scope := localScope("staged", nil, nil, nil, nil, strptr(envErr.Code))
			scope.Actual = nil
			res.Scope = scope
			res.BadScope = true
			res.Err = envErr
			return res
		}
		if !gitRepoWithEnv(root, env) {
			scope := localScope("staged", nil, nil, nil, nil, strptr("git_unavailable"))
			scope.Actual = nil
			res.Scope = scope
			res.BadScope = true
			return res
		}
		head, ok := gitResolveCommitWithEnv(root, "HEAD", env)
		if !ok {
			// Check whether this is an unborn branch (repo exists, HEAD unresolved).
			empty, eok := gitEmptyTreeWithEnv(root, env)
			if !eok {
				res.Err = xerr("git_error", "cannot compute empty tree for unborn branch")
				return res
			}
			head = empty
			res.BaseKind = "tree"
		} else {
			res.BaseKind = "commit"
		}
		snap, idxSig, changes, xe := captureIndex(root, head, env)
		if xe != nil {
			scope := localScope("staged", nil, nil, nil, nil, strptr(xe.Code))
			scope.Actual = nil
			res.Scope = scope
			res.BadScope = true
			res.Err = xe
			return res
		}
		res.NetChanges = changes
		res.Scope = localScope("staged", strptr("staged"), nil, &head, nil, nil)
		res.Snapshot = snap
		res.GitAware = true
		res.IndexSig = idxSig
		res.HeadCommit = head
		return res
	case "incremental":
		fallback := func(reason string) *CaptureResult {
			snap, err := captureWorkspace(root, true)
			if err != nil {
				res.Err = asXError(err)
				return res
			}
			res.Snapshot = snap
			res.Scope = localScope("incremental", strptr("full"), nil, nil, cfg.Target, strptr(reason))
			res.GitAware = gitRepo(root)
			res.BaseKind = ""
			if xe := fillWorkspaceGitRefs(root, res); xe != nil {
				res.Err = xe
				return res
			}
			// Degraded incremental still fixes whether/how the target ref
			// resolves so later appearance/disappearance or movement is drift.
			if cfg.Target != nil && *cfg.Target != "" {
				if oid, ok := gitResolveCommit(root, *cfg.Target); ok {
					res.TargetCommit = oid
				}
			}
			return res
		}
		if !gitRepo(root) {
			return fallback("no_git")
		}
		head, ok := gitResolveCommit(root, "HEAD")
		if !ok {
			return fallback("unborn")
		}
		if cfg.Target == nil || *cfg.Target == "" {
			return fallback("missing_target")
		}
		target, ok := gitResolveCommit(root, *cfg.Target)
		if !ok {
			return fallback("missing_target")
		}
		mbOut, code, _, err := runGit(context.Background(), root, nil, "merge-base", "--all", head, target)
		if err != nil {
			res.Err = asXError(err)
			return res
		}
		var bases []string
		if code == 0 {
			bases = strings.Fields(strings.TrimSpace(string(mbOut)))
		}
		if code != 0 || len(bases) == 0 {
			if gitShallow(root) {
				return fallback("shallow_history")
			}
			return fallback("no_unique_base")
		}
		if len(bases) > 1 {
			return fallback("no_unique_base")
		}
		baseOid := bases[0]
		if !isObjectID(baseOid) {
			return fallback("no_unique_base")
		}
		snap, err := captureWorkspace(root, true)
		if err != nil {
			res.Err = asXError(err)
			return res
		}
		changes, err := gitDiffNames(root, false, baseOid)
		if err != nil {
			res.Err = asXError(err)
			return res
		}
		untracked, err := gitUntracked(root)
		if err != nil {
			res.Err = asXError(err)
			return res
		}
		layers, err := computeLayers(root, baseOid, head)
		if err != nil {
			res.Err = asXError(err)
			return res
		}
		res.NetChanges = dedupSorted(append(changes, untracked...))
		res.Layers = layers
		res.Scope = localScope("incremental", strptr("incremental"), nil, &baseOid, cfg.Target, nil)
		res.Snapshot = snap
		res.GitAware = true
		res.BaseKind = "commit"
		if xe := fillWorkspaceGitRefs(root, res); xe != nil {
			res.Err = xe
			return res
		}
		res.HeadCommit = head
		res.TargetCommit = target
		return res
	default:
		res.Err = xerr("usage_error", "unknown scope mode")
		return res
	}
}

func gitUntracked(root string) ([]string, error) {
	out, code, stderr, err := runGit(context.Background(), root, nil, "ls-files", "--others", "--exclude-standard", "-z", "--")
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, xerr("git_error", strings.TrimSpace(stderr))
	}
	return splitNULPaths(out)
}

func asXError(err error) *XError {
	if err == nil {
		return nil
	}
	if xe, ok := err.(*XError); ok {
		return xe
	}
	return xerr("git_error", err.Error())
}

// CaptureRecheck recaptures current content using the original fixed scope.
func CaptureRecheck(root string, cfg *core.Config, sc core.PlanScope) *CaptureResult {
	res := &CaptureResult{}
	req := sc.Requested
	actual := ""
	if sc.Actual != nil {
		actual = *sc.Actual
	}
	// Preserve the six original fields verbatim.
	res.Scope = sc
	if req == "full" || (req == "incremental" && actual == "full") {
		snap, err := captureWorkspace(root, true)
		if err != nil {
			res.Err = asXError(err)
			return res
		}
		res.Snapshot = snap
		res.GitAware = gitRepo(root)
		if xe := fillWorkspaceGitRefs(root, res); xe != nil {
			res.Err = xe
			return res
		}
		if req == "incremental" && sc.Target != nil {
			if oid, ok := gitResolveCommit(root, *sc.Target); ok {
				res.TargetCommit = oid
			}
		}
		return res
	}
	if req == "staged" {
		base := ""
		if sc.Base != nil {
			base = *sc.Base
		}
		env, envErr := stagedGitEnv(root)
		if envErr != nil {
			res.Err = envErr
			return res
		}
		snap, idxSig, changes, xe := captureIndex(root, base, env)
		if xe != nil {
			res.Err = xe
			return res
		}
		res.NetChanges = changes
		res.Snapshot = snap
		res.GitAware = true
		res.IndexSig = idxSig
		// Fix the HEAD observed at the start of this staged recheck as the
		// drift baseline while the original scope/base still defines range.
		if curHead, ok := fixedHeadValue(root, env); ok {
			res.HeadCommit = curHead
		}
		if t, ok := gitObjectTypeWithEnv(root, base, env); ok {
			res.BaseKind = t
		}
		return res
	}
	// incremental/base with a fixed commit base.
	if sc.Base == nil || *sc.Base == "" {
		res.Err = xerr("base_unavailable", "fixed base missing")
		return res
	}
	base := *sc.Base
	if !VerifyBaseObject(root, base, false) {
		res.Err = xerr("base_unavailable", "fixed base object unavailable")
		return res
	}
	snap, err := captureWorkspace(root, true)
	if err != nil {
		res.Err = asXError(err)
		return res
	}
	changes, err := gitDiffNames(root, false, base)
	if err != nil {
		res.Err = asXError(err)
		return res
	}
	untracked, err := gitUntracked(root)
	if err != nil {
		res.Err = asXError(err)
		return res
	}
	res.NetChanges = dedupSorted(append(changes, untracked...))
	if req == "incremental" && actual == "incremental" {
		head, ok := gitResolveCommit(root, "HEAD")
		if ok {
			layers, err := computeLayers(root, base, head)
			if err == nil {
				res.Layers = layers
			}
		}
		if sc.Target != nil {
			if target, ok := gitResolveCommit(root, *sc.Target); ok {
				res.TargetCommit = target
			}
		}
	}
	if req == "base" && sc.BaseArg != nil && *sc.BaseArg != "" {
		if curBase, ok := gitResolveCommit(root, *sc.BaseArg); ok {
			res.BaseArgCommit = curBase
		}
	}
	res.Snapshot = snap
	res.GitAware = true
	res.BaseKind = "commit"
	if xe := fillWorkspaceGitRefs(root, res); xe != nil {
		res.Err = xe
		return res
	}
	return res
}

// DetectDrift recaptures current input and reports changed paths vs the
// snapshot used for the run. It also compares the fixed reference/index
// values captured with the original plan so reference movement with identical
// file contents is reported as drift.
func DetectDrift(root string, res *CaptureResult) DriftResult {
	dr := DriftResult{}
	if res == nil || res.Snapshot == nil {
		return dr
	}
	cur := res.Scope.Requested
	actual := ""
	if res.Scope.Actual != nil {
		actual = *res.Scope.Actual
	}
	markRefsChanged := func() {
		dr.RefsChanged = true
		dr.AllAffected = true
	}
	markIndexChanged := func() {
		dr.IndexChanged = true
		dr.AllAffected = true
	}
	var newSnap *Snapshot
	var err error
	if cur == "staged" {
		env, envErr := stagedGitEnv(root)
		if envErr != nil {
			dr.Err = envErr
			dr.AllAffected = true
			return dr
		}
		var xe *XError
		var newSig string
		newSnap, newSig, _, xe = captureIndex(root, "", env)
		if xe != nil {
			dr.Err = xe
			dr.AllAffected = true
			return dr
		}
		if newSig != res.IndexSig {
			markIndexChanged()
		}
		fixedHead := res.HeadCommit
		if fixedHead == "" && res.Scope.Base != nil {
			fixedHead = *res.Scope.Base
		}
		curHead, ok := fixedHeadValue(root, env)
		if ok {
			if fixedHead == "" || curHead != fixedHead {
				markRefsChanged()
			}
		} else if fixedHead != "" {
			markRefsChanged()
		}
	} else {
		gitAwareNow := gitRepo(root)
		newSnap, err = captureWorkspace(root, res.GitAware)
		if err != nil {
			dr.Err = err
			dr.AllAffected = true
			return dr
		}
		if res.GitAware != gitAwareNow {
			markRefsChanged()
		}
		if res.GitAware && gitAwareNow {
			env := gitEnv()
			if res.HeadCommit != "" {
				curHead, ok := fixedHeadValue(root, env)
				if !ok || curHead != res.HeadCommit {
					markRefsChanged()
				}
			}
			curSig, sxe := gitIndexSignature(root, env)
			if sxe != nil {
				dr.Err = sxe
				dr.AllAffected = true
				return dr
			}
			if res.IndexSig != "" && curSig != res.IndexSig {
				markIndexChanged()
			}
		}
		if cur == "incremental" && res.Scope.Target != nil {
			curTarget := ""
			if oid, ok := gitResolveCommit(root, *res.Scope.Target); ok {
				curTarget = oid
			}
			if curTarget != res.TargetCommit {
				markRefsChanged()
			}
		}
		if cur == "base" && res.Scope.BaseArg != nil && *res.Scope.BaseArg != "" {
			curBase := ""
			if oid, ok := gitResolveCommit(root, *res.Scope.BaseArg); ok {
				curBase = oid
			}
			if curBase != res.BaseArgCommit {
				markRefsChanged()
			}
		}
	}
	oldM := res.Snapshot.Manifest()
	newM := newSnap.Manifest()
	set := map[string]bool{}
	for p, d := range oldM {
		if nd, ok := newM[p]; !ok || nd != d {
			set[p] = true
		}
	}
	for p := range newM {
		if _, ok := oldM[p]; !ok {
			set[p] = true
		}
	}
	changed := make([]string, 0, len(set))
	for p := range set {
		changed = append(changed, p)
	}
	sort.Strings(changed)
	dr.ChangedPaths = changed
	// Track a digest of the current net diff for incremental/base so workspace
	// changes that stay outside the manifest are still noticed.
	if (cur == "incremental" && actual == "incremental" || cur == "base") && res.Scope.Base != nil {
		changes, err := gitDiffNames(root, false, *res.Scope.Base)
		if err == nil {
			if untracked, uerr := gitUntracked(root); uerr == nil {
				changes = dedupSorted(append(changes, untracked...))
			}
			oldDiff := core.DigestBytes([]byte(strings.Join(res.NetChanges, "\x00")))
			newDiff := core.DigestBytes([]byte(strings.Join(changes, "\x00")))
			if oldDiff != newDiff {
				markRefsChanged()
				m := map[string]bool{}
				for _, p := range dr.ChangedPaths {
					m[p] = true
				}
				for _, p := range append(changes, res.NetChanges...) {
					m[p] = true
				}
				dr.ChangedPaths = dr.ChangedPaths[:0]
				for p := range m {
					dr.ChangedPaths = append(dr.ChangedPaths, p)
				}
				sort.Strings(dr.ChangedPaths)
			}
		}
	}
	return dr
}

// MaterializeSnapshot copies an immutable snapshot into destDir without
// following links, preserving executable bits.
func MaterializeSnapshot(snap *Snapshot, destDir string) error {
	if err := os.MkdirAll(destDir, 0o700); err != nil {
		return err
	}
	paths := make([]string, 0, len(snap.Files))
	for p := range snap.Files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if !SafeRelPath(p) {
			return xerr("unsafe_path", "snapshot path escapes root: "+p)
		}
		f := snap.Files[p]
		full := filepath.Join(destDir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			return err
		}
		// Verify no symlink appeared in the copy path.
		if err := checkNoSymlinkPath(full); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if f.Mode == "100755" {
			mode = 0o755
		}
		if err := os.WriteFile(full, f.Content, mode); err != nil {
			return err
		}
		// Explicit chmod so umask does not strip exec bit.
		if err := os.Chmod(full, mode); err != nil {
			return err
		}
	}
	return nil
}

func SnapshotManifestDigest(snap *Snapshot) string {
	if snap == nil {
		return ""
	}
	keys := make([]string, 0, len(snap.Files))
	for p := range snap.Files {
		keys = append(keys, p)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, p := range keys {
		f := snap.Files[p]
		io.WriteString(h, p)
		h.Write([]byte{0})
		io.WriteString(h, f.Mode)
		h.Write([]byte{0})
		io.WriteString(h, f.Digest)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

var _ = fmt.Sprintf
