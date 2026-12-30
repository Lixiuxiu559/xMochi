package app

import (
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

type worktreeShare struct {
	Shared    bool
	Salt      string
	CommonDir string
	Identity  string
}

// sharedRepoAccess decides whether currentRoot may reuse the trusted project
// boundary rooted at trustRoot through one explicit, protected repository
// authorization and Git's registered worktree membership with real common-dir
// identity.
func (a *App) sharedRepoAccess(project, currentRoot, trustRoot string) (*worktreeShare, string) {
	if canonicalPath(currentRoot) == canonicalPath(trustRoot) {
		return &worktreeShare{}, ""
	}
	rec, err := a.b.ReadRepoAuthorization(project)
	if err != nil || rec == nil || !rec.Enabled || rec.Project != project {
		return nil, "untrusted_command"
	}
	if canonicalPath(rec.Root) != canonicalPath(trustRoot) {
		return nil, "untrusted_command"
	}
	cur, curReason := a.b.WorktreeRepoIdentity(currentRoot)
	if curReason != "" || cur == nil {
		return nil, "untrusted_command"
	}
	pri, priReason := a.b.WorktreeRepoIdentity(trustRoot)
	if priReason != "" || pri == nil {
		return nil, "untrusted_command"
	}
	if cur.RepoIdentity != rec.RepoIdentity || pri.RepoIdentity != rec.RepoIdentity ||
		cur.CommonDir != rec.RepoCommonDir || pri.CommonDir != rec.RepoCommonDir ||
		cur.RepoIdentity != pri.RepoIdentity || cur.CommonDir != pri.CommonDir {
		return nil, "untrusted_command"
	}
	if cur.Root != canonicalPath(currentRoot) || pri.Root != canonicalPath(trustRoot) {
		return nil, "untrusted_command"
	}
	salt := core.DigestBytes([]byte("xmochi-worktree-scope-v1\x00" + cur.RepoIdentity + "\x00" + canonicalPath(currentRoot)))
	return &worktreeShare{Shared: true, Salt: salt, CommonDir: cur.CommonDir, Identity: cur.RepoIdentity}, ""
}

func (a *App) validateSharedPublicTarget(project string, cfg *core.Config) string {
	if cfg == nil || cfg.Sonar == nil {
		return ""
	}
	binding, br := a.bindingSnapshot(project)
	if binding.Unverified || binding.Ambiguous || br == nil || !br.Exists || br.Service == nil || br.Key == nil {
		return "untrusted_command"
	}
	if *br.Service != cfg.Sonar.Service || *br.Key != cfg.Sonar.Key {
		return "untrusted_command"
	}
	return ""
}

// effectiveTrustForRoot resolves the protected trust entry for the current
// workspace root. The original single-root binding is kept unchanged; only an
// explicit repository authorization plus live Git member/identity verification
// can extend it to a sibling registered worktree.
func (a *App) effectiveTrustForRoot(project, root string, cfg *core.Config, rawTP *core.TrustProject) (*core.TrustProject, *worktreeShare, string) {
	if rawTP == nil {
		return nil, nil, "untrusted_command"
	}
	share, reason := a.sharedRepoAccess(project, root, rawTP.Root)
	if reason != "" {
		return nil, nil, reason
	}
	if !share.Shared {
		return rawTP, share, ""
	}
	if cfg != nil {
		if cfg.Project != project {
			return nil, share, "untrusted_command"
		}
		if reason := a.validateSharedPublicTarget(project, cfg); reason != "" {
			return nil, share, reason
		}
	}
	cp := *rawTP
	cp.Root = canonicalPath(root)
	return &cp, share, ""
}

func (a *App) repoError(runID string, project *string, code string) map[string]any {
	return map[string]any{
		"schema": 1, "command": "repo", "run": runID, "project": project,
		"status": "incomplete", "exit": 2, "reasons": []string{code},
	}
}

func (a *App) RunRepo(sub string, args []string, runID string) map[string]any {
	if len(args) != 0 {
		return a.repoError(runID, nil, "usage_error")
	}
	project, projPtr, ok := a.projectFromConfig(runID)
	if !ok {
		return a.repoError(runID, nil, "config_missing")
	}
	root := a.b.Root()
	switch sub {
	case "authorize":
		trust, _, tpresent, terr := a.b.ReadTrust()
		if terr != nil || !tpresent || trust == nil {
			return a.repoError(runID, projPtr, "untrusted_command")
		}
		tp, tok := trust.Projects[project]
		if !tok {
			return a.repoError(runID, projPtr, "untrusted_command")
		}
		cfg, _, cpresent, cerr := a.b.ReadConfig(root)
		if cerr != nil || !cpresent || cfg == nil || cfg.Project != project {
			return a.repoError(runID, projPtr, "config_missing")
		}
		if reason := a.validateSharedPublicTarget(project, cfg); reason != "" {
			return a.repoError(runID, projPtr, reason)
		}
		cur, curReason := a.b.WorktreeRepoIdentity(root)
		if curReason != "" || cur == nil {
			code := curReason
			if code == "" {
				code = "repo_unavailable"
			}
			return a.repoError(runID, projPtr, code)
		}
		pri, priReason := a.b.WorktreeRepoIdentity(tp.Root)
		if priReason != "" || pri == nil {
			return a.repoError(runID, projPtr, "repo_unavailable")
		}
		if cur.RepoIdentity != pri.RepoIdentity || cur.CommonDir != pri.CommonDir {
			return a.repoError(runID, projPtr, "repo_mismatch")
		}
		unlock, err := a.acquireStateLockWait("sonar")
		if err != nil {
			return a.repoError(runID, projPtr, errCode(err))
		}
		defer unlock()
		old, rerr := a.b.ReadRepoAuthorization(project)
		if rerr != nil {
			return a.repoError(runID, projPtr, errCode(rerr))
		}
		rev := 1
		if old != nil {
			rev = old.Revision + 1
		}
		rec := &core.RepoAuthorization{
			Schema: 1, Project: project, Root: canonicalPath(tp.Root),
			RepoCommonDir: cur.CommonDir, RepoIdentity: cur.RepoIdentity,
			Enabled: true, Revision: rev,
		}
		if werr := a.b.WriteRepoAuthorization(rec); werr != nil {
			return a.repoError(runID, projPtr, "state_error")
		}
		return map[string]any{
			"schema": 1, "command": "repo", "run": runID, "project": project,
			"status": "pass", "exit": 0, "reasons": []string{},
			"authorization": map[string]any{
				"project": project, "root": rec.Root, "repoCommonDir": rec.RepoCommonDir,
				"repoIdentity": rec.RepoIdentity, "enabled": true, "revision": rev,
				"scope": "registered-worktrees",
			},
			"currentWorktree": map[string]any{
				"root": cur.Root, "commonDir": cur.CommonDir, "repoIdentity": cur.RepoIdentity,
				"isMain": cur.IsMain, "worktreeName": cur.WorktreeName,
			},
			"meaning": "同用户同机对该受信 Git 仓库的已注册 Worktree 共享本项目受信执行授权与本机自动上传授权；独立 clone、复制配置、命令或目标改变不继承；自动上传仍需显式 sonar authorize，仓库级撤销统一停止共享并关闭自动上传。",
		}
	case "revoke":
		unlock, err := a.acquireStateLockWait("sonar")
		if err != nil {
			return a.repoError(runID, projPtr, errCode(err))
		}
		defer unlock()
		rec, rerr := a.b.ReadRepoAuthorization(project)
		if rerr != nil {
			autoRevoked, autoErr := a.disableAutoAuthorizationUnlocked(project)
			out := a.repoError(runID, projPtr, errCode(rerr))
			out["authorityRevoked"] = false
			out["autoRevoked"] = autoRevoked
			if autoErr != "" {
				out["cleanupError"] = autoErr
			}
			return out
		}
		if rec == nil {
			return a.repoError(runID, projPtr, "repo_authorization_missing")
		}
		rec.Enabled = false
		rec.Revision++
		repoWriteErr := a.b.WriteRepoAuthorization(rec)
		if repoWriteErr != nil {
			// Authority update failed. Try to disable the secondary automatic
			// record as a best-effort fail-closed measure, but report the failure.
			autoRevoked, autoErr := a.disableAutoAuthorizationUnlocked(project)
			out := a.repoError(runID, projPtr, "state_error")
			out["authorityRevoked"] = false
			out["autoRevoked"] = autoRevoked
			if autoErr != "" {
				out["cleanupError"] = autoErr
			}
			return out
		}
		autoRevoked, autoErr := a.disableAutoAuthorizationUnlocked(project)
		if autoErr != "" {
			out := a.repoError(runID, projPtr, "state_error")
			out["authorityRevoked"] = true
			out["autoRevoked"] = false
			out["cleanupError"] = autoErr
			return out
		}
		return map[string]any{
			"schema": 1, "command": "repo", "run": runID, "project": project,
			"status": "pass", "exit": 0, "reasons": []string{}, "revoked": project, "autoRevoked": autoRevoked,
			"authorityRevoked": true,
			"authorization": map[string]any{
				"project": project, "root": rec.Root, "repoCommonDir": rec.RepoCommonDir,
				"repoIdentity": rec.RepoIdentity, "enabled": false, "revision": rec.Revision,
				"scope": "registered-worktrees",
			},
		}
	case "status":
		rec, rerr := a.b.ReadRepoAuthorization(project)
		if rerr != nil {
			return a.repoError(runID, projPtr, errCode(rerr))
		}
		autoInfo := map[string]any{"configured": false}
		cur, curReason := a.b.WorktreeRepoIdentity(root)
		curInfo := map[string]any{"valid": curReason == "", "reason": curReason}
		if cur != nil {
			curInfo["root"] = cur.Root
			curInfo["commonDir"] = cur.CommonDir
			curInfo["repoIdentity"] = cur.RepoIdentity
			curInfo["isMain"] = cur.IsMain
			curInfo["worktreeName"] = cur.WorktreeName
		}
		out := map[string]any{
			"schema": 1, "command": "repo", "run": runID, "project": project,
			"status": "pass", "exit": 0, "reasons": []string{},
			"currentWorktree": curInfo,
			"authorization":   map[string]any{"configured": rec != nil, "enabled": rec != nil && rec.Enabled, "valid": false},
			"auto":            autoInfo,
		}
		valid := false
		if rec != nil {
			valid = rec.Enabled && cur != nil && curReason == "" && cur.RepoIdentity == rec.RepoIdentity && cur.CommonDir == rec.RepoCommonDir
			out["authorization"] = map[string]any{
				"configured": true, "enabled": rec.Enabled, "valid": valid, "project": rec.Project,
				"root": rec.Root, "repoCommonDir": rec.RepoCommonDir, "repoIdentity": rec.RepoIdentity,
				"revision": rec.Revision, "scope": "registered-worktrees",
			}
		}
		if auto, aerr := a.b.ReadAutoAuthorization(project); aerr == nil && auto != nil {
			_, autoReason := a.validateAutoAuthorizationIdentity(project, root, auto, true, nil)
			autoValid := auto.Enabled && autoReason == ""
			autoInfo = map[string]any{
				"configured": true, "enabled": auto.Enabled, "valid": autoValid, "revision": auto.Revision,
				"root": auto.Root, "scanner": auto.Scanner, "mappings": len(auto.Mappings),
			}
			out["auto"] = autoInfo
		}
		return out
	default:
		return a.repoError(runID, nil, "usage_error")
	}
}

// disableAutoAuthorizationUnlocked resets the secondary automatic record while
// the caller holds the state lock. It reports (revoked, errorCode).
func (a *App) disableAutoAuthorizationUnlocked(project string) (bool, string) {
	auto, err := a.b.ReadAutoAuthorization(project)
	if err != nil {
		code := errCode(err)
		if code == "" {
			code = "state_error"
		}
		return false, code
	}
	if auto == nil {
		return false, ""
	}
	auto.Enabled = false
	auto.Revision++
	auto.Mappings = []core.AutoEquivalenceMapping{}
	if err := a.b.WriteAutoAuthorization(auto); err != nil {
		code := errCode(err)
		if code == "" {
			code = "state_error"
		}
		return false, code
	}
	return true, ""
}
