package adapter

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Lixiuxiu559/xMochi/internal/core"
	sj "github.com/Lixiuxiu559/xMochi/internal/strictjson"
)

func canonicalReal(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(real), nil
	}
	return filepath.Clean(abs), nil
}

func readSmallRegularNoLink(path string, max int64) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, xerr("unsafe_link", "expected regular metadata file")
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
	if !st.Mode().IsRegular() || st.Size() > max {
		return nil, xerr("invalid_file", "metadata file invalid or too large")
	}
	buf, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(buf)) > max {
		return nil, xerr("invalid_file", "metadata file too large")
	}
	return buf, nil
}

func resolveGitPath(root, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !filepath.IsAbs(raw) {
		raw = filepath.Join(root, raw)
	}
	return filepath.Clean(raw)
}

// parseCombinedWorktreeMetadata splits the single combined rev-parse output
// only when it contains exactly the five newline-terminated records. Any
// additional newline is ambiguous (a legal path component may itself contain
// newlines), so callers must fall back to the independent reads instead of
// guessing field boundaries.
func parseCombinedWorktreeMetadata(out []byte) (inside, bare, topRaw, gitDirRaw, commonRaw string, ambiguous, ok bool) {
	raw := strings.TrimSuffix(string(out), "\n")
	rawLines := strings.Split(raw, "\n")
	if len(rawLines) < 5 {
		return "", "", "", "", "", false, false
	}
	if len(rawLines) > 5 {
		return "", "", "", "", "", true, false
	}
	lines := make([]string, 5)
	for i, line := range rawLines {
		lines[i] = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
	}
	return lines[0], lines[1], lines[2], lines[3], lines[4], false, true
}

// readLegacyWorktreeMetadata preserves the independent five-probe Git
// contract for outputs that cannot be split unambiguously, including legal
// Unix paths containing embedded newlines. Execution-level failures stay
// collapsed to repo_unavailable at this inspect boundary as before.
func readLegacyWorktreeMetadata(canonRoot string) (inside, bare, topRaw, gitDirRaw, commonRaw string, xe *XError) {
	gitOut := func(args ...string) (string, *XError) {
		out, code, stderr, gerr := runGit(context.Background(), canonRoot, nil, args...)
		if gerr != nil {
			return "", xerr("repo_unavailable", "not a git work tree")
		}
		if code != 0 {
			return "", xerr("repo_unavailable", strings.TrimSpace(stderr))
		}
		return strings.TrimSpace(string(out)), nil
	}
	var err *XError
	if inside, err = gitOut("rev-parse", "--is-inside-work-tree"); err != nil {
		return "", "", "", "", "", err
	}
	if bare, err = gitOut("rev-parse", "--is-bare-repository"); err != nil {
		return "", "", "", "", "", err
	}
	if topRaw, err = gitOut("rev-parse", "--show-toplevel"); err != nil {
		return "", "", "", "", "", err
	}
	if gitDirRaw, err = gitOut("rev-parse", "--git-dir"); err != nil {
		return "", "", "", "", "", err
	}
	if commonRaw, err = gitOut("rev-parse", "--git-common-dir"); err != nil {
		return "", "", "", "", "", err
	}
	return inside, bare, topRaw, gitDirRaw, commonRaw, nil
}

func readWorktreeMetadata(canonRoot string) (inside, bare, topRaw, gitDirRaw, commonRaw string, xe *XError) {
	out, code, stderr, gerr := runGit(context.Background(), canonRoot, nil,
		"rev-parse", "--is-inside-work-tree", "--is-bare-repository",
		"--show-toplevel", "--git-dir", "--git-common-dir")
	if gerr != nil {
		return "", "", "", "", "", xerr("repo_unavailable", "not a git work tree")
	}
	if code != 0 {
		return "", "", "", "", "", xerr("repo_unavailable", strings.TrimSpace(stderr))
	}
	if !strings.HasSuffix(string(out), "\n") {
		return "", "", "", "", "", xerr("repo_unavailable", "git worktree metadata incomplete")
	}
	inside, bare, topRaw, gitDirRaw, commonRaw, ambiguous, ok := parseCombinedWorktreeMetadata(out)
	if ok {
		return inside, bare, topRaw, gitDirRaw, commonRaw, nil
	}
	if ambiguous {
		return readLegacyWorktreeMetadata(canonRoot)
	}
	return "", "", "", "", "", xerr("repo_unavailable", "git worktree metadata unavailable")
}

// inspectWorktree verifies that root is a Git worktree top-level whose
// repository common directory carries a real filesystem identity, and that
// linked worktrees are bidirectionally registered in Git metadata.
func inspectWorktree(root string) (*core.WorktreeIdentity, *XError) {
	canonRoot, err := canonicalReal(root)
	if err != nil {
		return nil, xerr("repo_unavailable", "workspace root unreadable")
	}
	inside, bare, topRaw, gitDirRaw, commonRaw, xe := readWorktreeMetadata(canonRoot)
	if xe != nil {
		return nil, xe
	}
	if inside != "true" {
		return nil, xerr("repo_unavailable", "not a git work tree")
	}
	if bare != "false" {
		return nil, xerr("repo_unavailable", "bare repository has no worktree")
	}
	if topRaw == "" {
		return nil, xerr("repo_unavailable", "git top-level unavailable")
	}
	top, err := canonicalReal(resolveGitPath(canonRoot, topRaw))
	if err != nil || top != canonRoot {
		return nil, xerr("repo_unavailable", "project root is not the Git worktree top-level")
	}
	if gitDirRaw == "" {
		return nil, xerr("repo_unavailable", "git dir unavailable")
	}
	if commonRaw == "" {
		return nil, xerr("repo_unavailable", "git common dir unavailable")
	}
	gitDir, err := canonicalReal(resolveGitPath(canonRoot, gitDirRaw))
	if err != nil {
		return nil, xerr("repo_unavailable", "git dir unreadable")
	}
	commonDir, err := canonicalReal(resolveGitPath(canonRoot, commonRaw))
	if err != nil {
		return nil, xerr("repo_unavailable", "git common dir unreadable")
	}
	gdfi, gerr := os.Stat(gitDir)
	if gerr != nil || !gdfi.IsDir() {
		return nil, xerr("repo_unavailable", "git dir is not a directory")
	}
	cdfi, cerr := os.Stat(commonDir)
	if cerr != nil || !cdfi.IsDir() {
		return nil, xerr("repo_unavailable", "git common dir is not a directory")
	}
	info := &core.WorktreeIdentity{
		Root: canonRoot, TopLevel: top, GitDir: gitDir, CommonDir: commonDir,
	}
	isMain := sameDirectory(gitDir, commonDir)
	if isMain {
		// The primary worktree's .git entry must itself be the real common
		// directory, not an arbitrary directory whose .git file points at it.
		dotGit := filepath.Join(canonRoot, ".git")
		dfi, derr := os.Lstat(dotGit)
		if derr != nil || !dfi.IsDir() || dfi.Mode()&os.ModeSymlink != 0 {
			return nil, xerr("repo_unavailable", "main worktree .git is not its real common directory")
		}
		dotCanon, cerr := canonicalReal(dotGit)
		if cerr != nil || !sameDirectory(dotCanon, commonDir) {
			return nil, xerr("repo_unavailable", "main worktree .git does not match common dir")
		}
		info.IsMain = true
	} else {
		rel, rerr := filepath.Rel(commonDir, gitDir)
		if rerr != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, xerr("repo_unavailable", "linked worktree git dir outside common dir")
		}
		parts := strings.Split(rel, string(filepath.Separator))
		if len(parts) != 2 || parts[0] != "worktrees" || !SafeSegment(parts[1]) {
			return nil, xerr("repo_unavailable", "linked worktree is not under worktrees registry")
		}
		info.WorktreeName = parts[1]
		// Bidirectional registration: commonDir/worktrees/<name>/gitdir must
		// point at this worktree's .git file and vice versa.
		regGitdirPath := filepath.Join(gitDir, "gitdir")
		regRaw, rerr := readSmallRegularNoLink(regGitdirPath, 4096)
		if rerr != nil {
			return nil, xerr("repo_unavailable", "worktree gitdir registration missing")
		}
		dotGit := filepath.Join(canonRoot, ".git")
		dotGitInfo, derr := os.Lstat(dotGit)
		if derr != nil || dotGitInfo.Mode()&os.ModeSymlink != 0 || !dotGitInfo.Mode().IsRegular() {
			return nil, xerr("repo_unavailable", "linked worktree .git is not a regular file")
		}
		regTarget := resolveGitPath(canonRoot, strings.TrimRight(string(regRaw), "\r\n"))
		if filepath.Clean(regTarget) != filepath.Clean(dotGit) {
			// Also allow equivalent canonical parent path without following
			// the final .git file.
			regParent, perr := canonicalReal(filepath.Dir(regTarget))
			if perr != nil || regParent != canonRoot || filepath.Base(regTarget) != ".git" {
				return nil, xerr("repo_unavailable", "worktree registration does not point at this root")
			}
		}
		dotRaw, derr := readSmallRegularNoLink(dotGit, 4096)
		if derr != nil {
			return nil, xerr("repo_unavailable", "worktree .git file unreadable")
		}
		line := strings.TrimSpace(string(dotRaw))
		if !strings.HasPrefix(line, "gitdir:") {
			return nil, xerr("repo_unavailable", "worktree .git does not contain gitdir pointer")
		}
		ptr := resolveGitPath(canonRoot, strings.TrimSpace(strings.TrimPrefix(line, "gitdir:")))
		ptrCanon, perr := canonicalReal(ptr)
		if perr != nil || !sameDirectory(ptrCanon, gitDir) {
			return nil, xerr("repo_unavailable", "worktree .git pointer mismatch")
		}
		commondirRaw, cer := readSmallRegularNoLink(filepath.Join(gitDir, "commondir"), 4096)
		if cer != nil {
			return nil, xerr("repo_unavailable", "worktree commondir metadata missing")
		}
		cdTarget := resolveGitPath(gitDir, strings.TrimRight(string(commondirRaw), "\r\n"))
		cdCanon, cdErr := canonicalReal(cdTarget)
		if cdErr != nil || !sameDirectory(cdCanon, commonDir) {
			return nil, xerr("repo_unavailable", "worktree commondir metadata mismatch")
		}
	}
	if fi, serr := os.Stat(commonDir); serr != nil || !fi.IsDir() {
		return nil, xerr("repo_unavailable", "git common dir identity unavailable")
	} else {
		key := directoryIdentityKey(commonDir, fi)
		if key == "" {
			key = "path:" + commonDir
		}
		info.RepoIdentity = core.DigestBytes([]byte("xmochi-git-repo-v1\x00" + commonDir + "\x00" + key))
	}
	return info, nil
}

func (e *Env) WorktreeRepoIdentity(root string) (*core.WorktreeIdentity, string) {
	info, xe := inspectWorktree(root)
	if xe != nil {
		return nil, xe.Code
	}
	return info, ""
}

func (e *Env) repoAuthorizationPath(project string) string {
	return filepath.Join(e.StateDir, "repos", project+".json")
}

func parseRepoAuthorization(raw []byte) (*core.RepoAuthorization, *XError) {
	v, e := sj.Parse(raw)
	if e != nil {
		return nil, fromSJ(e)
	}
	o, e := sj.AsObject(v, "$")
	if e != nil {
		return nil, fromSJ(e)
	}
	allowed := []string{"schema", "project", "root", "repoCommonDir", "repoIdentity", "enabled", "revision"}
	if xe := requireKeys(o, "$", allowed, allowed); xe != nil {
		return nil, xe
	}
	schema, _, xe := getInt(o, "schema", "$", true)
	if xe != nil {
		return nil, xe
	}
	if schema != 1 {
		return nil, xerr("unsupported_schema", "unsupported repo authorization schema")
	}
	r := &core.RepoAuthorization{Schema: 1}
	var err *sj.Error
	if r.Project, err = sj.AsString(o["project"], "$.project"); err != nil {
		return nil, fromSJ(err)
	}
	if r.Root, err = sj.AsString(o["root"], "$.root"); err != nil {
		return nil, fromSJ(err)
	}
	if r.RepoCommonDir, err = sj.AsString(o["repoCommonDir"], "$.repoCommonDir"); err != nil {
		return nil, fromSJ(err)
	}
	if r.RepoIdentity, err = sj.AsString(o["repoIdentity"], "$.repoIdentity"); err != nil {
		return nil, fromSJ(err)
	}
	if r.Enabled, xe = getBool(o, "enabled", "$", true, false); xe != nil {
		return nil, xe
	}
	if r.Revision, _, xe = getInt(o, "revision", "$", true); xe != nil {
		return nil, xe
	}
	if !SafeSegment(r.Project) || r.Root == "" || !filepath.IsAbs(r.Root) || r.RepoCommonDir == "" || !filepath.IsAbs(r.RepoCommonDir) ||
		!isHex64(r.RepoIdentity) || r.Revision < 1 {
		return nil, xerr("invalid_value", "repo authorization fields invalid")
	}
	return r, nil
}

func (e *Env) ReadRepoAuthorization(project string) (*core.RepoAuthorization, error) {
	if !SafeSegment(project) {
		return nil, xerr("repo_authorization_invalid", "invalid project segment")
	}
	if ok, serr := e.stateDirExistsAndSafe(); serr != nil {
		return nil, xerr("repo_authorization_invalid", "state directory unverified")
	} else if !ok {
		return nil, nil
	}
	p := e.repoAuthorizationPath(project)
	if err := e.CheckProtected(p, true); err != nil {
		if os.IsNotExist(unwrapPathErr(err)) {
			return nil, nil
		}
		return nil, xerr("repo_authorization_invalid", "repo authorization path rejected")
	}
	data, err := readNoSymlink(p, maxJSONBytes)
	if err != nil {
		if os.IsNotExist(unwrapPathErr(err)) {
			return nil, nil
		}
		return nil, xerr("repo_authorization_invalid", "repo authorization unreadable")
	}
	rec, xe := parseRepoAuthorization(data)
	if xe != nil {
		return nil, xerr("repo_authorization_invalid", xe.Error())
	}
	if rec.Project != project {
		return nil, xerr("repo_authorization_invalid", "repo authorization project mismatch")
	}
	return rec, nil
}

func (e *Env) WriteRepoAuthorization(rec *core.RepoAuthorization) error {
	if rec == nil || rec.Schema != 1 || !SafeSegment(rec.Project) || rec.Root == "" || rec.RepoCommonDir == "" || !isHex64(rec.RepoIdentity) {
		return xerr("repo_authorization_invalid", "invalid repo authorization")
	}
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	if err := e.EnsureStateDir(); err != nil {
		return err
	}
	_, werr := WriteFileAtomic(e.StateDir, "repos/"+rec.Project+".json", append(b, '\n'), 0o600)
	return werr
}
