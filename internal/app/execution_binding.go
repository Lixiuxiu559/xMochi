package app

import (
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

type executionFileCurrent struct {
	data   []byte
	mode   string
	digest string
}

type executionBinding struct {
	overlay map[string]executionFileCurrent // project-relative path -> verified current bytes
}

func executionBindingIssue(p string, detail string) *proposalIssue {
	return &proposalIssue{Code: "untrusted_command", Path: p, Detail: detail}
}

func isLowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func canonicalExecutionPath(rootSlash, key string) string {
	var out string
	if core.IsAbsoluteExecutionPath(key) {
		out = path.Clean(key)
	} else {
		out = path.Join(rootSlash, key)
	}
	return core.NormalizeExecutionPathKey(out)
}

func projectRelUnderRoot(root, abs string) (string, bool) {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(abs))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	slash := filepath.ToSlash(rel)
	if !core.ValidExecutionFilePath(slash) {
		return "", false
	}
	return slash, true
}

// resolveExecutionBinding enforces the protected per-check executionFiles
// manifest: every declared path must be a clean path with a matching 64-hex
// SHA-256 of the current trusted file; historical same-name content differing
// from the manifest is rejected; missing historical execution files may only be
// provided from current verified bytes in the independent execution copy. It
// also requires argv program/script/config operands to be covered by the
// manifest. Scope/history data is never implicitly treated as executable.
func (a *App) resolveExecutionBinding(root string, tp *core.TrustProject, chk core.Check, rc resolvedCheck, curSnap, histSnap *core.Snapshot) (*executionBinding, *proposalIssue) {
	if tp == nil {
		return nil, executionBindingIssue("", "executionFiles")
	}
	tc, ok := tp.Checks[chk.ID]
	if !ok || len(tc.ExecutionFiles) == 0 {
		return nil, executionBindingIssue("", "executionFiles")
	}
	rootSlash := path.Clean(filepath.ToSlash(root))
	binding := &executionBinding{overlay: map[string]executionFileCurrent{}}
	manifestCanon := map[string]string{}
	keys := make([]string, 0, len(tc.ExecutionFiles))
	for k := range tc.ExecutionFiles {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		want := tc.ExecutionFiles[k]
		if !core.ValidExecutionFilePath(k) || !isLowerHex64(want) {
			return nil, executionBindingIssue("", "executionFiles")
		}
		canon := canonicalExecutionPath(rootSlash, k)
		if prev, dup := manifestCanon[canon]; dup && prev != k {
			return nil, executionBindingIssue("", "executionFiles")
		}
		manifestCanon[canon] = k
		if core.IsAbsoluteExecutionPath(k) {
			data, err := a.b.ReadExecutionFileAbs(k)
			if err != nil {
				return nil, executionBindingIssue("", "executionFiles")
			}
			digest := core.DigestBytes(data)
			if digest != want {
				rel, inside := projectRelUnderRoot(root, k)
				p := ""
				if inside {
					p = rel
				}
				return nil, executionBindingIssue(p, "executionFiles")
			}
			if rel, inside := projectRelUnderRoot(root, k); inside {
				curData, curMode, rerr := a.b.ReadExecutionRelative(root, rel)
				if rerr != nil || (curMode != "100644" && curMode != "100755") || core.DigestBytes(curData) != want {
					return nil, executionBindingIssue(rel, "executionFiles")
				}
				if histSnap != nil {
					if _, unsafe := histSnap.Unsafe[rel]; unsafe {
						return nil, executionBindingIssue(rel, "executionFiles")
					}
					if hf := histSnap.Files[rel]; hf != nil && hf.Digest != want {
						return nil, executionBindingIssue(rel, "executionFiles")
					}
				}
				binding.overlay[rel] = executionFileCurrent{data: append([]byte(nil), curData...), mode: curMode, digest: digest}
			}
			continue
		}
		curData, curMode, rerr := a.b.ReadExecutionRelative(root, k)
		if rerr != nil || (curMode != "100644" && curMode != "100755") {
			return nil, executionBindingIssue(k, "executionFiles")
		}
		if core.DigestBytes(curData) != want {
			return nil, executionBindingIssue(k, "executionFiles")
		}
		if histSnap != nil {
			if _, unsafe := histSnap.Unsafe[k]; unsafe {
				return nil, executionBindingIssue(k, "executionFiles")
			}
			if histFile := histSnap.Files[k]; histFile != nil && histFile.Digest != want {
				return nil, executionBindingIssue(k, "executionFiles")
			}
		}
		binding.overlay[k] = executionFileCurrent{data: curData, mode: curMode, digest: want}
	}
	if issue := validateProposalArgvBinding(rc, root, curSnap, histSnap, manifestCanon); issue != nil {
		return nil, issue
	}
	return binding, nil
}

func looksLikeExecutionPathToken(val string) bool {
	if val == "" || strings.HasPrefix(val, "-") {
		return false
	}
	for _, r := range val {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return strings.ContainsAny(val, "/\\") || val == "." || val == ".." || strings.HasPrefix(val, "./") || strings.HasPrefix(val, "../")
}

func requireCoveredExecutionOperand(raw, rootSlash string, manifestCanon map[string]string) *proposalIssue {
	if raw == "" || strings.ContainsRune(raw, 0) {
		return executionBindingIssue("", "executionFiles")
	}
	if filepath.IsAbs(raw) {
		pc := core.NormalizeExecutionPathKey(path.Clean(filepath.ToSlash(raw)))
		if !core.IsAbsoluteExecutionPath(pc) {
			return executionBindingIssue("", "executionFiles")
		}
		if _, ok := manifestCanon[pc]; !ok {
			return executionBindingIssue("", "executionFiles")
		}
		return nil
	}
	if strings.Contains(raw, "\\") {
		return executionBindingIssue("", "executionFiles")
	}
	slash := filepath.ToSlash(raw)
	clean := path.Clean(slash)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return executionBindingIssue("", "executionFiles")
	}
	if _, ok := manifestCanon[core.NormalizeExecutionPathKey(path.Join(rootSlash, clean))]; !ok {
		return executionBindingIssue(clean, "executionFiles")
	}
	return nil
}

func isExplicitExecutionOperand(val string, curSnap, histSnap *core.Snapshot, manifestCanon map[string]string, rootSlash string) bool {
	if looksLikeExecutionPathToken(val) {
		return true
	}
	if val == "" || strings.HasPrefix(val, "-") {
		return false
	}
	for _, r := range val {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	if _, ok := manifestCanon[core.NormalizeExecutionPathKey(path.Join(rootSlash, val))]; ok {
		return true
	}
	for _, snap := range []*core.Snapshot{curSnap, histSnap} {
		if snap == nil {
			continue
		}
		if snap.Files[val] != nil || snap.Unsafe[val] != "" {
			return true
		}
	}
	return false
}

func validateProposalArgvBinding(rc resolvedCheck, root string, curSnap, histSnap *core.Snapshot, manifestCanon map[string]string) *proposalIssue {
	argv := rc.Argv
	if len(argv) == 0 || argv[0] == "" {
		return executionBindingIssue("", "executionFiles")
	}
	rootSlash := path.Clean(filepath.ToSlash(root))
	arg0 := argv[0]
	if filepath.IsAbs(arg0) {
		if issue := requireCoveredExecutionOperand(arg0, rootSlash, manifestCanon); issue != nil {
			return issue
		}
	} else if strings.Contains(arg0, "/") {
		if issue := requireCoveredExecutionOperand(arg0, rootSlash, manifestCanon); issue != nil {
			return issue
		}
	} else {
		lp, err := exec.LookPath(arg0)
		if err != nil {
			return executionBindingIssue("", "executionFiles")
		}
		pc := core.NormalizeExecutionPathKey(path.Clean(filepath.ToSlash(lp)))
		if _, ok := manifestCanon[pc]; !ok {
			return executionBindingIssue("", "executionFiles")
		}
	}
	for _, arg := range argv[1:] {
		if arg == "" {
			continue
		}
		if strings.HasPrefix(arg, "-") {
			if idx := strings.IndexByte(arg, '='); idx >= 0 {
				val := arg[idx+1:]
				if val != "" && isExplicitExecutionOperand(val, curSnap, histSnap, manifestCanon, rootSlash) {
					if issue := requireCoveredExecutionOperand(val, rootSlash, manifestCanon); issue != nil {
						return issue
					}
				}
				continue
			}
			if strings.ContainsAny(arg, "/\\") || strings.Contains(arg, "..") {
				return executionBindingIssue("", "executionFiles")
			}
			continue
		}
		if isExplicitExecutionOperand(arg, curSnap, histSnap, manifestCanon, rootSlash) {
			if issue := requireCoveredExecutionOperand(arg, rootSlash, manifestCanon); issue != nil {
				return issue
			}
		}
	}
	return nil
}

func filteredProposalSnapshot(histSnap *core.Snapshot, expected []string, chk core.Check) *core.Snapshot {
	out := &core.Snapshot{Files: map[string]*core.SnapshotFile{}, Unsafe: map[string]string{}, Mode: "history-exec"}
	add := func(p string) {
		if p == "" || out.Files[p] != nil || histSnap == nil {
			return
		}
		if f := histSnap.Files[p]; f != nil {
			out.Files[p] = f
		}
	}
	for _, p := range expected {
		add(p)
	}
	for _, p := range chk.Inputs {
		add(p)
	}
	if chk.Source != nil && !isTemplateSource(*chk.Source) {
		add(*chk.Source)
	}
	return out
}

func (a *App) materializeProposalExecution(histSnap *core.Snapshot, expected []string, chk core.Check, binding *executionBinding, workdir string) *proposalIssue {
	if binding == nil {
		return executionBindingIssue("", "executionFiles")
	}
	filtered := filteredProposalSnapshot(histSnap, expected, chk)
	if err := a.b.Materialize(filtered, workdir); err != nil {
		return &proposalIssue{Code: "snapshot_error"}
	}
	rels := make([]string, 0, len(binding.overlay))
	for rel := range binding.overlay {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	for _, rel := range rels {
		f := binding.overlay[rel]
		perm := os.FileMode(0o644)
		if f.mode == "100755" {
			perm = 0o755
		}
		if _, err := a.b.WriteProjectFile(workdir, rel, f.data, perm); err != nil {
			return executionBindingIssue(rel, "executionFiles")
		}
		abs := filepath.Join(workdir, filepath.FromSlash(rel))
		got, err := a.b.ReadFileNoSymlinkAbs(abs)
		if err != nil || core.DigestBytes(got) != f.digest {
			return executionBindingIssue(rel, "executionFiles")
		}
	}
	return nil
}
