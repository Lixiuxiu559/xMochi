package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

// ResolveHistoryCommit resolves REV to a single commit object id using the
// existing read-only Git helper. No refs, branches or worktrees are modified.
func ResolveHistoryCommit(root, rev string) (string, bool) {
	if rev == "" || strings.ContainsRune(rev, 0) {
		return "", false
	}
	return gitResolveCommit(root, rev)
}

// CaptureCommitSnapshot reads the immutable tree of an existing commit object
// without touching refs or the worktree. Symlinks and submodules are recorded
// as unsafe inputs instead of being followed.
func CaptureCommitSnapshot(root, oid string) (*core.Snapshot, *core.Error) {
	if !isObjectID(oid) {
		return nil, xerr("invalid_history", "history revision is not a full commit object id")
	}
	typ, ok := gitObjectType(root, oid)
	if !ok || typ != "commit" {
		return nil, xerr("invalid_history", "history revision is not an existing commit object")
	}
	out, code, stderr, err := runGit(context.Background(), root, nil, "ls-tree", "-r", "-z", oid)
	if err != nil {
		return nil, xerr("git_unavailable", err.Error())
	}
	if code != 0 {
		return nil, xerr("git_error", strings.TrimSpace(stderr))
	}
	snap := &core.Snapshot{Files: map[string]*core.SnapshotFile{}, Unsafe: map[string]string{}, Mode: "history"}
	seen := map[string]bool{}
	for _, rec := range bytes.Split(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		tab := bytes.IndexByte(rec, '\t')
		if tab < 0 {
			return nil, xerr("git_error", "malformed ls-tree entry")
		}
		meta := strings.Fields(string(rec[:tab]))
		if len(meta) != 3 {
			return nil, xerr("git_error", "malformed ls-tree metadata")
		}
		mode, typ, blobOID := meta[0], meta[1], meta[2]
		pb := rec[tab+1:]
		if !utf8.Valid(pb) {
			return nil, xerr("invalid_path", "history tree path is not valid UTF-8")
		}
		p := string(pb)
		if !SafeRelPath(p) || seen[p] {
			return nil, xerr("unsafe_path", "history tree contains invalid or duplicate path")
		}
		seen[p] = true
		switch mode {
		case "100644", "100755":
			if typ != "blob" || !isObjectID(blobOID) {
				return nil, xerr("unsupported_type", "history file entry is not a blob object")
			}
			blob, bcode, _, berr := runGit(context.Background(), root, nil, "cat-file", "blob", blobOID)
			if berr != nil {
				return nil, xerr("git_unavailable", berr.Error())
			}
			if bcode != 0 {
				return nil, xerr("missing_object", "history blob object is missing: "+p)
			}
			snap.Files[p] = &core.SnapshotFile{Path: p, Mode: mode, Digest: core.DigestBytes(blob), Content: blob}
		case "120000":
			snap.Unsafe[p] = "unsafe_link"
		case "160000":
			snap.Unsafe[p] = "submodule_unresolved"
		default:
			snap.Unsafe[p] = "unsupported_type"
		}
	}
	return snap, nil
}

// CaptureWorkspaceSnapshot returns the same git-aware workspace snapshot used
// by check, without modifying the index or worktree.
func CaptureWorkspaceSnapshot(root string) (*core.Snapshot, *core.Error) {
	snap, err := captureWorkspace(root, true)
	if err != nil {
		return nil, asXError(err)
	}
	return snap, nil
}

// normalizeProposalDoc removes evidence binding fields so two candidate files
// for the same logical candidate can be compared for equivalence.
func normalizeProposalDoc(raw []byte) ([]byte, bool) {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, false
	}
	p, ok := doc["proposal"].(map[string]any)
	if !ok {
		return nil, false
	}
	delete(p, "receipt")
	delete(p, "receiptDigest")
	b, err := json.Marshal(doc)
	if err != nil {
		return nil, false
	}
	return b, true
}

func sameLogicalProposal(a, b []byte) bool {
	na, ok1 := normalizeProposalDoc(a)
	nb, ok2 := normalizeProposalDoc(b)
	return ok1 && ok2 && bytes.Equal(na, nb)
}

// SaveProposal persists a candidate in the protected private state area.
// The logical candidate id and evidence binding version are distinct:
// <id>.json is the first original for that logical id (kept immutable), while
// a later authorized evidence binding for the same logical candidate is stored
// as <id>--<binding>.json without overwriting the old original. Identical
// bytes are idempotent; genuinely conflicting content is rejected.
func (e *Env) SaveProposal(project, id, binding string, data []byte) (string, error) {
	if !SafeSegment(project) || !SafeSegment(id) {
		return "", xerr("invalid_value", "invalid proposal project or id")
	}
	if !SafeSegment(binding) {
		return "", xerr("invalid_value", "invalid proposal evidence binding")
	}
	if err := e.EnsureStateDir(); err != nil {
		return "", err
	}
	dir := filepath.Join(e.StateDir, "proposals", project)
	if err := ensureDirNoSymlink(dir, 0o700, false); err != nil {
		return "", err
	}
	comparePath := func(p string) (string, error) {
		if err := checkNoSymlinkPath(p); err != nil {
			return "", err
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return "", err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return "", xerr("unsafe_link", "proposal path is a symlink")
		}
		if !fi.Mode().IsRegular() {
			return "", xerr("invalid_file", "proposal path is not a regular file")
		}
		old, rerr := readNoSymlink(p, maxJSONBytes*16)
		if rerr != nil {
			return "", rerr
		}
		if bytes.Equal(old, data) {
			return p, nil
		}
		if sameLogicalProposal(old, data) {
			return "", xerr("proposal_exists", "same logical proposal exists with different evidence binding at "+filepath.Base(p))
		}
		return "", xerr("proposal_conflict", "existing proposal differs for the same id")
	}
	codeOf := func(err error) string {
		var xe *core.Error
		if errors.As(err, &xe) {
			return xe.Code
		}
		return ""
	}
	primary := filepath.Join(dir, id+".json")
	if _, err := os.Lstat(primary); err == nil {
		got, cerr := comparePath(primary)
		if cerr == nil || codeOf(cerr) != "proposal_exists" {
			return got, cerr
		}
	} else if !os.IsNotExist(err) {
		return "", err
	} else {
		if err := writeExclusive(primary, data, 0o600); err == nil {
			return primary, nil
		} else if !os.IsExist(err) {
			return "", err
		}
		got, cerr := comparePath(primary)
		if cerr == nil || codeOf(cerr) != "proposal_exists" {
			return got, cerr
		}
	}
	versioned := filepath.Join(dir, id+"--"+binding+".json")
	if _, err := os.Lstat(versioned); err == nil {
		return comparePath(versioned)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if err := writeExclusive(versioned, data, 0o600); err != nil {
		if os.IsExist(err) {
			return comparePath(versioned)
		}
		return "", err
	}
	return versioned, nil
}
