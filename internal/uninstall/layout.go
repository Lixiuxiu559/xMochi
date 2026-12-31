package uninstall

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/adapter"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

const (
	maxReceiptJSONBytes = 64 << 20
	maxInputBytes       = 64 << 20
	maxReportBytes      = 64 << 20
	maxArtifactBytes    = 256 << 20
)

type layoutBuilder struct {
	addProblem            func(code, path, msg string)
	addRetained           func(path, kind, reason, msg string)
	addDeleteFile         func(path, kind string, fi os.FileInfo) bool
	addDeleteMetadataFile func(path, kind string, fi os.FileInfo) bool
	addDeleteEmptyDir     func(path, kind string, fi os.FileInfo) bool
	recordLayoutDir       func(path string, fi os.FileInfo)
}

func (b *layoutBuilder) problem(code, path, msg string) {
	b.addProblem(code, path, msg)
}

func (b *layoutBuilder) retain(path, kind, reason, msg string) {
	b.addRetained(path, kind, reason, msg)
}

func (b *layoutBuilder) expectDir(path, kind string) (os.FileInfo, bool, bool) {
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, true
		}
		b.problem("invalid_file", path, "无法检查布局目录："+err.Error())
		return nil, true, false
	}
	if isReparseOrSymlink(fi) {
		b.problem("unsafe_link", path, "布局路径是符号链接或重解析点")
		return nil, true, false
	}
	if !fi.IsDir() {
		b.problem("invalid_file", path, "已知布局目录不是目录")
		return nil, true, false
	}
	layoutErr := checkLayoutDirSafe(path, fi)
	if layoutErr != nil {
		b.problem(codeOf(layoutErr, "untrusted_source"), path, layoutErr.Error())
	}
	parentErr := checkPrivateIsolationParent(path)
	if parentErr != nil {
		b.problem(codeOf(parentErr, "untrusted_source"), path, parentErr.Error())
	}
	if layoutErr != nil || parentErr != nil {
		return nil, true, false
	}
	b.recordLayoutDir(path, fi)
	return fi, true, true
}

func (b *layoutBuilder) finishDir(path, kind string, fi os.FileInfo, retained bool) bool {
	if retained {
		b.retain(path, kind, "not_empty", "目录含未删除或未知子项，保留不删除")
		return true
	}
	b.addDeleteEmptyDir(path, kind, fi)
	return false
}

func (b *layoutBuilder) scanKnownFile(path, kind string, ownerOnly bool, validate func() (bool, string)) bool {
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false
		}
		b.problem("invalid_file", path, "无法检查已知布局文件："+err.Error())
		return true
	}
	if isReparseOrSymlink(fi) {
		b.problem("unsafe_link", path, "已知布局文件是符号链接或重解析点")
		return true
	}
	if !fi.Mode().IsRegular() {
		b.problem("invalid_file", path, "已知布局文件不是普通文件")
		return true
	}
	if err := checkLayoutFileSafe(path, fi, ownerOnly); err != nil {
		b.retain(path, kind, "layout_mismatch", "文件权限或属主不符合 v0.4.1 布局，保留不删除")
		return true
	}
	if ok, _ := validate(); !ok {
		b.retain(path, kind, "layout_mismatch", "文件内容不符合 v0.4.1 可识别 schema，保留不删除")
		return true
	}
	if !b.addDeleteFile(path, kind, fi) {
		return true
	}
	return false
}

// retainUnknownTree reports every existing descendant as retained without
// following links and without deleting anything. Links inside a known layout
// scope are preflight conflicts; callers never enter facts/locks with it.
func (b *layoutBuilder) retainUnknownTree(path, kind string) bool {
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false
		}
		b.problem("invalid_file", path, "无法检查未知布局条目："+err.Error())
		return true
	}
	if isReparseOrSymlink(fi) {
		b.problem("unsafe_link", path, "布局内包含符号链接或重解析点")
		return true
	}
	b.retain(path, kind, "unknown_entry", "非 v0.4.1 可识别布局，保留不删除")
	if !fi.IsDir() {
		return true
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		b.problem("invalid_file", path, "无法读取未知布局目录："+err.Error())
		return true
	}
	for _, ent := range entries {
		b.retainUnknownTree(filepath.Join(path, ent.Name()), kind)
	}
	return true
}

func (b *layoutBuilder) retainTopLevelUnknown(path, kind string) bool {
	return b.retainUnknownTree(path, kind)
}

func scanPurgeLayout(b *layoutBuilder, stateDir, cacheDir string) {
	if cacheDir != "" {
		scanCacheLayout(b, cacheDir)
	}
	if stateDir != "" {
		scanStateLayout(b, stateDir)
	}
}

func scanCacheLayout(b *layoutBuilder, cacheDir string) {
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		b.problem("invalid_file", cacheDir, "无法读取缓存根："+err.Error())
		return
	}
	for _, ent := range entries {
		name := ent.Name()
		path := filepath.Join(cacheDir, name)
		switch {
		case name == "update-check.json":
			b.scanKnownFile(path, "cache-file", false, func() (bool, string) { return validateUpdateCheckFile(path) })
		case name == "update-check.lock":
			fi, lerr := os.Lstat(path)
			if lerr == nil {
				if isReparseOrSymlink(fi) {
					b.problem("unsafe_link", path, "缓存锁是符号链接或重解析点")
					continue
				}
				b.retain(path, "cache-lock", "lock_preserved", "自动更新缓存锁保留，不删除锁文件")
			} else if !errors.Is(lerr, os.ErrNotExist) {
				b.problem("invalid_file", path, "无法检查缓存锁："+lerr.Error())
			}
		case name == "runs":
			scanRunsDir(b, path)
		case isUpdateCheckTempName(name):
			b.scanKnownFile(path, "cache-file", true, func() (bool, string) {
				return validateUpdateCheckFile(path)
			})
		default:
			b.retainTopLevelUnknown(path, "cache-entry")
		}
	}
}

var scratchNamePatterns = []*regexp.Regexp{
	regexp.MustCompile(`^(?:run|proposal)-[A-Za-z0-9_-]{1,24}-[A-Za-z0-9_-]{1,24}-[0-9]{1,10}$`),
	regexp.MustCompile(`^(?:sonar|init-probe)-[A-Za-z0-9_-]{1,24}-[0-9]{1,10}$`),
}

func isKnownScratchName(name string) bool {
	for _, re := range scratchNamePatterns {
		if re.MatchString(name) {
			return true
		}
	}
	return false
}

func scanRunsDir(b *layoutBuilder, path string) {
	fi, present, safe := b.expectDir(path, "cache-tree")
	if !present || !safe {
		return
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		b.problem("invalid_file", path, "无法读取 runs 目录："+err.Error())
		return
	}
	retained := false
	for _, ent := range entries {
		name := ent.Name()
		child := filepath.Join(path, name)
		cfi, lerr := os.Lstat(child)
		if lerr != nil {
			b.problem("invalid_file", child, "无法检查 runs 条目："+lerr.Error())
			retained = true
			continue
		}
		if isReparseOrSymlink(cfi) {
			b.problem("unsafe_link", child, "runs 内包含符号链接或重解析点")
			retained = true
			continue
		}
		if !cfi.IsDir() || !isKnownScratchName(name) {
			retained = b.retainUnknownTree(child, "cache-entry") || retained
			continue
		}
		if err := checkLayoutDirSafe(child, cfi); err != nil {
			b.problem(codeOf(err, "untrusted_source"), child, err.Error())
			retained = true
			continue
		}
		b.recordLayoutDir(child, cfi)
		sub, serr := os.ReadDir(child)
		if serr != nil {
			b.problem("invalid_file", child, "无法读取临时目录："+serr.Error())
			retained = true
			continue
		}
		if len(sub) == 0 {
			b.addDeleteEmptyDir(child, "cache-scratch", cfi)
			continue
		}
		b.retain(child, "cache-scratch", "unverified_scratch_contents", "临时目录内容无法逐项证明 v0.4.1 归属，保留不删除")
		for _, subEnt := range sub {
			b.retainUnknownTree(filepath.Join(child, subEnt.Name()), "cache-entry")
		}
		retained = true
	}
	b.finishDir(path, "cache-tree", fi, retained)
}

// isUpdateCheckTempName matches the exact Go os.CreateTemp(".update-check-*")
// naming rule used by v0.4.1: prefix plus a canonical decimal uint32.
func isUpdateCheckTempName(name string) bool {
	const prefix = ".update-check-"
	if !strings.HasPrefix(name, prefix) {
		return false
	}
	suffix := strings.TrimPrefix(name, prefix)
	if suffix == "" {
		return false
	}
	v, err := strconv.ParseUint(suffix, 10, 32)
	if err != nil || strconv.FormatUint(v, 10) != suffix {
		return false
	}
	return true
}

func scanStateLayout(b *layoutBuilder, stateDir string) {
	entries, err := os.ReadDir(stateDir)
	if err != nil {
		b.problem("invalid_file", stateDir, "无法读取状态根："+err.Error())
		return
	}
	byName := map[string]bool{}
	for _, ent := range entries {
		byName[ent.Name()] = true
	}
	for _, name := range []string{"trust.json", "registry", "sealed", "plans", "proposals", "repos", "receipt-staging", "sonar"} {
		if !byName[name] {
			continue
		}
		path := filepath.Join(stateDir, name)
		switch name {
		case "trust.json":
			b.scanKnownFile(path, "state-file", false, func() (bool, string) { return validateTrustFile(path) })
		case "registry":
			scanRegistry(b, path)
		case "sealed":
			scanSealed(b, path)
		case "plans":
			scanPlans(b, path)
		case "proposals":
			scanProposals(b, path)
		case "repos":
			scanRepos(b, path)
		case "receipt-staging":
			scanStaging(b, path)
		case "sonar":
			scanSonarLayout(b, path)
		}
	}
	for _, ent := range entries {
		name := ent.Name()
		switch name {
		case "trust.json", "registry", "sealed", "plans", "proposals", "repos", "receipt-staging", "sonar", "locks", "init-transaction.json":
			continue
		}
		b.retainTopLevelUnknown(filepath.Join(stateDir, name), "state-entry")
	}
	locksPath := filepath.Join(stateDir, "locks")
	lfi, lerr := os.Lstat(locksPath)
	if lerr == nil {
		if isReparseOrSymlink(lfi) {
			b.problem("unsafe_link", locksPath, "状态根并发锁目录是符号链接或重解析点")
		} else if !lfi.IsDir() {
			b.problem("invalid_file", locksPath, "锁路径不是目录")
		} else {
			b.retain(locksPath, "lock-dir", "locks_preserved", "状态根并发锁目录保留，不删除锁文件")
		}
	} else if errors.Is(lerr, os.ErrNotExist) {
		b.retain(locksPath, "lock-dir", "locks_preserved", "状态根并发锁目录保留，不删除锁文件")
	} else {
		b.problem("invalid_file", locksPath, "无法检查锁目录："+lerr.Error())
	}
}

func scanRegistry(b *layoutBuilder, root string) {
	fi, present, safe := b.expectDir(root, "state-tree")
	if !present || !safe {
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		b.problem("invalid_file", root, "无法读取 registry："+err.Error())
		return
	}
	retained := false
	for _, ent := range entries {
		project := ent.Name()
		dir := filepath.Join(root, project)
		lfi, lerr := os.Lstat(dir)
		if lerr != nil {
			b.problem("invalid_file", dir, "无法检查登记目录："+lerr.Error())
			retained = true
			continue
		}
		if isReparseOrSymlink(lfi) {
			b.problem("unsafe_link", dir, "登记目录是符号链接或重解析点")
			retained = true
			continue
		}
		if !lfi.IsDir() || !adapter.SafeSegment(project) {
			retained = b.retainUnknownTree(dir, "state-entry") || retained
			continue
		}
		pfi, pPresent, pSafe := b.expectDir(dir, "state-tree")
		if !pPresent || !pSafe {
			retained = true
			continue
		}
		pEntries, perr := os.ReadDir(dir)
		if perr != nil {
			b.problem("invalid_file", dir, "无法读取登记项目目录："+perr.Error())
			retained = true
			continue
		}
		projectRetained := false
		for _, fent := range pEntries {
			fname := fent.Name()
			fpath := filepath.Join(dir, fname)
			if !strings.HasSuffix(fname, ".json") {
				projectRetained = b.retainUnknownTree(fpath, "state-entry") || projectRetained
				continue
			}
			producer := strings.TrimSuffix(fname, ".json")
			if !adapter.SafeSegment(producer) {
				projectRetained = b.retainUnknownTree(fpath, "state-entry") || projectRetained
				continue
			}
			if b.scanKnownFile(fpath, "state-file", false, func() (bool, string) {
				return validateRegistrationFile(fpath, project, producer)
			}) {
				projectRetained = true
			}
		}
		if b.finishDir(dir, "state-tree", pfi, projectRetained) {
			retained = true
		}
	}
	b.finishDir(root, "state-tree", fi, retained)
}

func scanPlans(b *layoutBuilder, root string) {
	fi, present, safe := b.expectDir(root, "state-tree")
	if !present || !safe {
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		b.problem("invalid_file", root, "无法读取 plans："+err.Error())
		return
	}
	retained := false
	for _, ent := range entries {
		project := ent.Name()
		dir := filepath.Join(root, project)
		lfi, lerr := os.Lstat(dir)
		if lerr != nil {
			b.problem("invalid_file", dir, "无法检查计划目录："+lerr.Error())
			retained = true
			continue
		}
		if isReparseOrSymlink(lfi) {
			b.problem("unsafe_link", dir, "计划目录是符号链接或重解析点")
			retained = true
			continue
		}
		if !lfi.IsDir() || !adapter.SafeSegment(project) {
			retained = b.retainUnknownTree(dir, "state-entry") || retained
			continue
		}
		pfi, pPresent, pSafe := b.expectDir(dir, "state-tree")
		if !pPresent || !pSafe {
			retained = true
			continue
		}
		pEntries, perr := os.ReadDir(dir)
		if perr != nil {
			b.problem("invalid_file", dir, "无法读取计划项目目录："+perr.Error())
			retained = true
			continue
		}
		projectRetained := false
		for _, fent := range pEntries {
			fname := fent.Name()
			fpath := filepath.Join(dir, fname)
			if !strings.HasSuffix(fname, ".json") {
				projectRetained = b.retainUnknownTree(fpath, "state-entry") || projectRetained
				continue
			}
			run := strings.TrimSuffix(fname, ".json")
			if !adapter.SafeSegment(run) {
				projectRetained = b.retainUnknownTree(fpath, "state-entry") || projectRetained
				continue
			}
			if b.scanKnownFile(fpath, "state-file", false, func() (bool, string) {
				return validatePlanFile(fpath, project, run)
			}) {
				projectRetained = true
			}
		}
		if b.finishDir(dir, "state-tree", pfi, projectRetained) {
			retained = true
		}
	}
	b.finishDir(root, "state-tree", fi, retained)
}

var proposalFileRE = regexp.MustCompile(`^([0-9a-f]{64})(?:--([0-9a-f]{64}))?\.json$`)

func scanProposals(b *layoutBuilder, root string) {
	fi, present, safe := b.expectDir(root, "state-tree")
	if !present || !safe {
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		b.problem("invalid_file", root, "无法读取 proposals："+err.Error())
		return
	}
	retained := false
	for _, ent := range entries {
		project := ent.Name()
		dir := filepath.Join(root, project)
		lfi, lerr := os.Lstat(dir)
		if lerr != nil {
			b.problem("invalid_file", dir, "无法检查提案目录："+lerr.Error())
			retained = true
			continue
		}
		if isReparseOrSymlink(lfi) {
			b.problem("unsafe_link", dir, "提案目录是符号链接或重解析点")
			retained = true
			continue
		}
		if !lfi.IsDir() || !adapter.SafeSegment(project) {
			retained = b.retainUnknownTree(dir, "state-entry") || retained
			continue
		}
		pfi, pPresent, pSafe := b.expectDir(dir, "state-tree")
		if !pPresent || !pSafe {
			retained = true
			continue
		}
		pEntries, perr := os.ReadDir(dir)
		if perr != nil {
			b.problem("invalid_file", dir, "无法读取提案项目目录："+perr.Error())
			retained = true
			continue
		}
		projectRetained := false
		for _, fent := range pEntries {
			fname := fent.Name()
			fpath := filepath.Join(dir, fname)
			m := proposalFileRE.FindStringSubmatch(fname)
			if m == nil {
				projectRetained = b.retainUnknownTree(fpath, "state-entry") || projectRetained
				continue
			}
			id, binding := m[1], m[2]
			if b.scanKnownFile(fpath, "state-file", false, func() (bool, string) {
				return validateProposalFile(fpath, project, id, binding)
			}) {
				projectRetained = true
			}
		}
		if b.finishDir(dir, "state-tree", pfi, projectRetained) {
			retained = true
		}
	}
	b.finishDir(root, "state-tree", fi, retained)
}

func scanRepos(b *layoutBuilder, root string) {
	fi, present, safe := b.expectDir(root, "state-tree")
	if !present || !safe {
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		b.problem("invalid_file", root, "无法读取 repos："+err.Error())
		return
	}
	retained := false
	for _, ent := range entries {
		name := ent.Name()
		path := filepath.Join(root, name)
		if !strings.HasSuffix(name, ".json") {
			retained = b.retainUnknownTree(path, "state-entry") || retained
			continue
		}
		project := strings.TrimSuffix(name, ".json")
		if !adapter.SafeSegment(project) {
			retained = b.retainUnknownTree(path, "state-entry") || retained
			continue
		}
		if b.scanKnownFile(path, "state-file", false, func() (bool, string) {
			return validateRepoFile(path, project)
		}) {
			retained = true
		}
	}
	b.finishDir(root, "state-tree", fi, retained)
}

var stagingTokenRE = regexp.MustCompile(`^[0-9a-f]{32}$`)

func scanStaging(b *layoutBuilder, root string) {
	fi, present, safe := b.expectDir(root, "state-tree")
	if !present || !safe {
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		b.problem("invalid_file", root, "无法读取 receipt-staging："+err.Error())
		return
	}
	retained := false
	for _, ent := range entries {
		name := ent.Name()
		dir := filepath.Join(root, name)
		lfi, lerr := os.Lstat(dir)
		if lerr != nil {
			b.problem("invalid_file", dir, "无法检查暂存条目："+lerr.Error())
			retained = true
			continue
		}
		if isReparseOrSymlink(lfi) {
			b.problem("unsafe_link", dir, "暂存条目是符号链接或重解析点")
			retained = true
			continue
		}
		if !lfi.IsDir() || !stagingTokenRE.MatchString(name) {
			retained = b.retainUnknownTree(dir, "state-entry") || retained
			continue
		}
		dfi, dPresent, dSafe := b.expectDir(dir, "state-tree")
		if !dPresent || !dSafe {
			retained = true
			continue
		}
		subEntries, subErr := os.ReadDir(dir)
		if subErr != nil {
			b.problem("invalid_file", dir, "无法读取暂存目录："+subErr.Error())
			retained = true
			continue
		}
		if len(subEntries) == 0 {
			b.addDeleteEmptyDir(dir, "state-tree", dfi)
			continue
		}
		rfi, rerr := os.Lstat(filepath.Join(dir, "receipt.json"))
		if rerr == nil && isReparseOrSymlink(rfi) {
			b.problem("unsafe_link", filepath.Join(dir, "receipt.json"), "回执文件是符号链接或重解析点")
			retained = true
			continue
		}
		if rerr == nil && !rfi.Mode().IsRegular() {
			b.problem("invalid_file", filepath.Join(dir, "receipt.json"), "回执文件不是普通文件")
			retained = true
			continue
		}
		expected, ok, _ := validateReceiptDir(dir, "", "", "", "")
		if !ok {
			retained = b.retainUnknownTree(dir, "state-tree") || retained
			continue
		}
		dRetained := b.scanReceiptFiles(dir, "state-file", dfi, expected)
		if b.finishDir(dir, "state-tree", dfi, dRetained) {
			retained = true
		}
	}
	b.finishDir(root, "state-tree", fi, retained)
}

func scanSealed(b *layoutBuilder, root string) {
	projectFi, present, safe := b.expectDir(root, "state-tree")
	if !present || !safe {
		return
	}
	projects, err := os.ReadDir(root)
	if err != nil {
		b.problem("invalid_file", root, "无法读取 sealed："+err.Error())
		return
	}
	rootRetained := false
	for _, pent := range projects {
		project := pent.Name()
		projectDir := filepath.Join(root, project)
		pfi, pPresent, pSafe := b.expectDirOrUnknown(projectDir, "state-tree", adapter.SafeSegment(project))
		if !pPresent || !pSafe {
			rootRetained = true
			continue
		}
		producers, perr := os.ReadDir(projectDir)
		if perr != nil {
			b.problem("invalid_file", projectDir, "无法读取 sealed 项目目录："+perr.Error())
			rootRetained = true
			continue
		}
		projectRetained := false
		for _, prEnt := range producers {
			producer := prEnt.Name()
			producerDir := filepath.Join(projectDir, producer)
			prfi, prPresent, prSafe := b.expectDirOrUnknown(producerDir, "state-tree", adapter.SafeSegment(producer))
			if !prPresent || !prSafe {
				projectRetained = true
				continue
			}
			runs, rerr := os.ReadDir(producerDir)
			if rerr != nil {
				b.problem("invalid_file", producerDir, "无法读取 sealed 生产者目录："+rerr.Error())
				projectRetained = true
				continue
			}
			producerRetained := false
			for _, runEnt := range runs {
				run := runEnt.Name()
				runDir := filepath.Join(producerDir, run)
				rfi, rPresent, rSafe := b.expectDirOrUnknown(runDir, "state-tree", adapter.SafeSegment(run))
				if !rPresent || !rSafe {
					producerRetained = true
					continue
				}
				checks, cerr := os.ReadDir(runDir)
				if cerr != nil {
					b.problem("invalid_file", runDir, "无法读取 sealed run 目录："+cerr.Error())
					producerRetained = true
					continue
				}
				runRetained := false
				for _, chkEnt := range checks {
					check := chkEnt.Name()
					checkDir := filepath.Join(runDir, check)
					cfi, cPresent, cSafe := b.expectDirOrUnknown(checkDir, "state-tree", adapter.SafeSegment(check))
					if !cPresent || !cSafe {
						runRetained = true
						continue
					}
					subEntries, subErr := os.ReadDir(checkDir)
					if subErr != nil {
						b.problem("invalid_file", checkDir, "无法读取回执目录："+subErr.Error())
						runRetained = true
						continue
					}
					if len(subEntries) == 0 {
						b.addDeleteEmptyDir(checkDir, "state-tree", cfi)
						continue
					}
					rfi, rerr := os.Lstat(filepath.Join(checkDir, "receipt.json"))
					if rerr == nil && isReparseOrSymlink(rfi) {
						b.problem("unsafe_link", filepath.Join(checkDir, "receipt.json"), "回执文件是符号链接或重解析点")
						runRetained = true
						continue
					}
					if rerr == nil && !rfi.Mode().IsRegular() {
						b.problem("invalid_file", filepath.Join(checkDir, "receipt.json"), "回执文件不是普通文件")
						runRetained = true
						continue
					}
					expected, ok, _ := validateReceiptDir(checkDir, project, producer, run, check)
					if !ok {
						runRetained = b.retainUnknownTree(checkDir, "state-tree") || runRetained
						continue
					}
					cRetained := b.scanReceiptFiles(checkDir, "state-file", cfi, expected)
					if b.finishDir(checkDir, "state-tree", cfi, cRetained) {
						runRetained = true
					}
				}
				if b.finishDir(runDir, "state-tree", rfi, runRetained) {
					producerRetained = true
				}
			}
			if b.finishDir(producerDir, "state-tree", prfi, producerRetained) {
				projectRetained = true
			}
		}
		if b.finishDir(projectDir, "state-tree", pfi, projectRetained) {
			rootRetained = true
		}
	}
	b.finishDir(root, "state-tree", projectFi, rootRetained)
}

func (b *layoutBuilder) expectDirOrUnknown(path, kind string, safeName bool) (os.FileInfo, bool, bool) {
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, true
		}
		b.problem("invalid_file", path, "无法检查布局条目："+err.Error())
		return nil, true, false
	}
	if isReparseOrSymlink(fi) {
		b.problem("unsafe_link", path, "布局内包含符号链接或重解析点")
		return nil, true, false
	}
	if !fi.IsDir() || !safeName {
		b.retainUnknownTree(path, kind)
		return nil, true, false
	}
	return b.expectDir(path, kind)
}

func (b *layoutBuilder) scanReceiptFiles(dir, kind string, dfi os.FileInfo, expected []string) bool {
	expectedSet := map[string]bool{}
	for _, name := range expected {
		expectedSet[name] = true
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		b.problem("invalid_file", dir, "无法读取回执目录："+err.Error())
		return true
	}
	// Delete receipt.json last so a partial failure remains recognizable for
	// an idempotent retry that revalidates the remaining known files.
	for i := 0; i < len(entries); i++ {
		if entries[i].Name() != "receipt.json" {
			continue
		}
		if i != len(entries)-1 {
			ent := entries[i]
			copy(entries[i:], entries[i+1:])
			entries[len(entries)-1] = ent
		}
		break
	}
	retained := false
	for _, ent := range entries {
		name := ent.Name()
		path := filepath.Join(dir, name)
		if !expectedSet[name] {
			retained = b.retainUnknownTree(path, kind) || retained
			continue
		}
		fi, lerr := os.Lstat(path)
		if lerr != nil {
			b.problem("invalid_file", path, "无法检查回执文件："+lerr.Error())
			retained = true
			continue
		}
		if isReparseOrSymlink(fi) {
			b.problem("unsafe_link", path, "回执文件是符号链接或重解析点")
			retained = true
			continue
		}
		if !fi.Mode().IsRegular() {
			b.problem("invalid_file", path, "回执文件不是普通文件")
			retained = true
			continue
		}
		if err := checkLayoutFileSafe(path, fi, false); err != nil {
			b.retain(path, kind, "layout_mismatch", "回执文件权限或属主不符合 v0.4.1 布局，保留不删除")
			retained = true
			continue
		}
		if !b.addDeleteFile(path, kind, fi) {
			retained = true
		}
	}
	return retained
}

func scanSonarLayout(b *layoutBuilder, root string) {
	fi, present, safe := b.expectDir(root, "state-tree")
	if !present || !safe {
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		b.problem("invalid_file", root, "无法读取 sonar 状态目录："+err.Error())
		return
	}
	retained := false
	for _, ent := range entries {
		name := ent.Name()
		path := filepath.Join(root, name)
		switch name {
		case "services.json":
			if b.scanKnownFile(path, "state-file", false, func() (bool, string) { return validateServicesFile(path) }) {
				retained = true
			}
		case "facts":
			lfi, lerr := os.Lstat(path)
			if lerr == nil {
				if isReparseOrSymlink(lfi) {
					b.problem("unsafe_link", path, "sonar/facts 是符号链接或重解析点")
					retained = true
				} else {
					b.retain(path, "state-tree", "external_facts_preserved", "sonar/facts 可能由外部生产者写入，保留不删除也不追入")
					retained = true
				}
			} else if !errors.Is(lerr, os.ErrNotExist) {
				b.problem("invalid_file", path, "无法检查 sonar/facts："+lerr.Error())
				retained = true
			}
		case "bindings":
			if scanSonarJSONDir(b, path, "bindings") {
				retained = true
			}
		case "auto":
			if scanSonarJSONDir(b, path, "auto") {
				retained = true
			}
		case "credentials":
			if scanSonarCredentials(b, path) {
				retained = true
			}
		default:
			retained = b.retainUnknownTree(path, "state-entry") || retained
		}
	}
	b.finishDir(root, "state-tree", fi, retained)
}

func scanSonarJSONDir(b *layoutBuilder, root, which string) bool {
	fi, present, safe := b.expectDir(root, "state-tree")
	if !present || !safe {
		return present
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		b.problem("invalid_file", root, "无法读取 sonar/"+which+"："+err.Error())
		return true
	}
	retained := false
	for _, ent := range entries {
		name := ent.Name()
		path := filepath.Join(root, name)
		if !strings.HasSuffix(name, ".json") {
			retained = b.retainUnknownTree(path, "state-entry") || retained
			continue
		}
		project := strings.TrimSuffix(name, ".json")
		if !adapter.SafeSegment(project) {
			retained = b.retainUnknownTree(path, "state-entry") || retained
			continue
		}
		var validate func() (bool, string)
		if which == "bindings" {
			validate = func() (bool, string) { return validateBindingFile(path, project) }
		} else {
			validate = func() (bool, string) { return validateAutoFile(path, project) }
		}
		if b.scanKnownFile(path, "state-file", false, validate) {
			retained = true
		}
	}
	return b.finishDir(root, "state-tree", fi, retained)
}

func scanSonarCredentials(b *layoutBuilder, root string) bool {
	fi, present, safe := b.expectDir(root, "state-tree")
	if !present || !safe {
		return present
	}
	projects, err := os.ReadDir(root)
	if err != nil {
		b.problem("invalid_file", root, "无法读取 sonar/credentials："+err.Error())
		return true
	}
	retained := false
	for _, pent := range projects {
		project := pent.Name()
		projectDir := filepath.Join(root, project)
		pfi, pPresent, pSafe := b.expectDirOrUnknown(projectDir, "state-entry", adapter.SafeSegment(project))
		if !pPresent || !pSafe {
			retained = true
			continue
		}
		projectRetained := false
		services, serr := os.ReadDir(projectDir)
		if serr != nil {
			b.problem("invalid_file", projectDir, "无法读取凭据项目目录："+serr.Error())
			projectRetained = true
		} else {
			for _, sent := range services {
				service := sent.Name()
				serviceDir := filepath.Join(projectDir, service)
				sfi, sPresent, sSafe := b.expectDirOrUnknown(serviceDir, "state-entry", adapter.SafeSegment(service))
				if !sPresent || !sSafe {
					projectRetained = true
					continue
				}
				serviceRetained := false
				keys, kerr := os.ReadDir(serviceDir)
				if kerr != nil {
					b.problem("invalid_file", serviceDir, "无法读取凭据服务目录："+kerr.Error())
					serviceRetained = true
				} else {
					for _, kent := range keys {
						name := kent.Name()
						path := filepath.Join(serviceDir, name)
						if !strings.HasSuffix(name, ".json") {
							serviceRetained = b.retainUnknownTree(path, "state-entry") || serviceRetained
							continue
						}
						key := strings.TrimSuffix(name, ".json")
						if !adapter.SafeSegment(key) {
							serviceRetained = b.retainUnknownTree(path, "state-entry") || serviceRetained
							continue
						}
						fi, lerr := os.Lstat(path)
						if lerr != nil {
							if errors.Is(lerr, os.ErrNotExist) {
								continue
							}
							b.problem("invalid_file", path, "无法检查凭据文件："+lerr.Error())
							serviceRetained = true
							continue
						}
						if isReparseOrSymlink(fi) {
							b.problem("unsafe_link", path, "凭据文件是符号链接或重解析点")
							serviceRetained = true
							continue
						}
						if !fi.Mode().IsRegular() {
							b.problem("invalid_file", path, "凭据文件不是普通文件")
							serviceRetained = true
							continue
						}
						if err := checkLayoutFileSafe(path, fi, true); err != nil {
							b.retain(path, "state-file", "layout_mismatch", "凭据文件权限或 ACL 不符合要求，保留不删除")
							serviceRetained = true
							continue
						}
						if !b.addDeleteMetadataFile(path, "state-file", fi) {
							serviceRetained = true
						}
					}
				}
				if b.finishDir(serviceDir, "state-tree", sfi, serviceRetained) {
					projectRetained = true
				}
			}
		}
		if b.finishDir(projectDir, "state-tree", pfi, projectRetained) {
			retained = true
		}
	}
	return b.finishDir(root, "state-tree", fi, retained)
}

// ---- v0.4.1 schema/ownership validators ----

func validateTrustFile(path string) (bool, string) {
	raw, ok := readRegularLimited(path, 16<<20)
	if !ok {
		return false, "unreadable"
	}
	if _, xe := adapter.ParseTrust(raw); xe != nil {
		return false, xe.Code
	}
	return true, ""
}

func validateRegistrationFile(path, project, producer string) (bool, string) {
	raw, ok := readRegularLimited(path, 16<<20)
	if !ok {
		return false, "unreadable"
	}
	reg, xe := adapter.ParseRegistration(raw)
	if xe != nil || reg == nil || reg.Project != project || reg.Producer != producer {
		return false, "schema_or_identity_mismatch"
	}
	return true, ""
}

func validatePlanFile(path, project, run string) (bool, string) {
	env := &adapter.Env{}
	p, err := env.LoadPlanFile(path)
	if err != nil || p == nil || p.Project != project || p.Run != run {
		return false, "schema_or_identity_mismatch"
	}
	return true, ""
}

func validateProposalFile(path, project, id, binding string) (bool, string) {
	raw, ok := readRegularLimited(path, 16<<20)
	if !ok {
		return false, "unreadable"
	}
	var doc struct {
		Schema   int                    `json:"schema"`
		Proposal *core.BaselineProposal `json:"proposal"`
		Parent   *int                   `json:"parent"`
		Changes  []core.ProposalChange  `json:"changes"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Schema != 1 || doc.Proposal == nil {
		return false, "schema"
	}
	prop := doc.Proposal
	if prop.Project != project || prop.ID != id || core.ComputeProposalDigest(prop) != id {
		return false, "identity_or_digest"
	}
	if binding != "" && prop.ReceiptDigest != binding {
		return false, "binding"
	}
	return true, ""
}

func isHex64Local(s string) bool {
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

func validateRepoFile(path, project string) (bool, string) {
	raw, ok := readRegularLimited(path, 1<<20)
	if !ok {
		return false, "unreadable"
	}
	var doc struct {
		Schema        int    `json:"schema"`
		Project       string `json:"project"`
		Root          string `json:"root"`
		RepoCommonDir string `json:"repoCommonDir"`
		RepoIdentity  string `json:"repoIdentity"`
		Enabled       bool   `json:"enabled"`
		Revision      int    `json:"revision"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Schema != 1 || doc.Project != project {
		return false, "schema_or_identity"
	}
	if doc.Root == "" || !filepath.IsAbs(doc.Root) || doc.RepoCommonDir == "" || !filepath.IsAbs(doc.RepoCommonDir) ||
		!isHex64Local(doc.RepoIdentity) || doc.Revision < 1 {
		return false, "fields"
	}
	return true, ""
}

func validateServicesFile(path string) (bool, string) {
	raw, ok := readRegularLimited(path, 1<<20)
	if !ok {
		return false, "unreadable"
	}
	var doc struct {
		Schema   int `json:"schema"`
		Services *[]struct {
			ID             string `json:"id"`
			Origin         string `json:"origin"`
			Path           string `json:"path"`
			Trusted        bool   `json:"trusted"`
			Revoked        bool   `json:"revoked"`
			Revision       int    `json:"revision"`
			MaxFactSeconds *int   `json:"maxFactSeconds"`
		} `json:"services"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Schema != 1 || doc.Services == nil {
		return false, "schema"
	}
	for _, s := range *doc.Services {
		if !adapter.SafeSegment(s.ID) || s.Origin == "" || s.Path == "" || s.Revision < 0 {
			return false, "service_fields"
		}
		if s.MaxFactSeconds != nil && *s.MaxFactSeconds < 0 {
			return false, "service_fields"
		}
	}
	return true, ""
}

func validateBindingFile(path, project string) (bool, string) {
	raw, ok := readRegularLimited(path, 1<<20)
	if !ok {
		return false, "unreadable"
	}
	var doc struct {
		Schema   int     `json:"schema"`
		Project  string  `json:"project"`
		Revision int     `json:"revision"`
		Service  *string `json:"service"`
		Key      *string `json:"key"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Schema != 1 || doc.Project != project || doc.Revision < 0 {
		return false, "schema_or_identity"
	}
	if doc.Service != nil && !adapter.SafeSegment(*doc.Service) {
		return false, "service"
	}
	if doc.Key != nil && *doc.Key == "" {
		return false, "key"
	}
	return true, ""
}

func validateAutoFile(path, project string) (bool, string) {
	raw, ok := readRegularLimited(path, 1<<20)
	if !ok {
		return false, "unreadable"
	}
	var doc struct {
		Schema           int               `json:"schema"`
		Project          string            `json:"project"`
		Root             string            `json:"root"`
		Service          string            `json:"service"`
		Key              string            `json:"key"`
		BindingRevision  int               `json:"bindingRevision"`
		TrustRevision    int               `json:"trustRevision"`
		Scanner          string            `json:"scanner"`
		ScannerDigest    string            `json:"scannerDigest"`
		Enabled          bool              `json:"enabled"`
		Revision         int               `json:"revision"`
		Mappings         []json.RawMessage `json:"mappings"`
		RepoCommonDir    string            `json:"repoCommonDir"`
		RepoIdentity     string            `json:"repoIdentity"`
		RepoAuthRevision int               `json:"repoAuthRevision"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Schema != 1 || doc.Project != project {
		return false, "schema_or_identity"
	}
	if doc.Root == "" || !filepath.IsAbs(doc.Root) || doc.Service == "" || doc.Key == "" ||
		doc.Scanner == "" || !filepath.IsAbs(doc.Scanner) || !isHex64Local(doc.ScannerDigest) ||
		doc.BindingRevision < 0 || doc.TrustRevision < 0 || doc.Revision < 1 || doc.Mappings == nil {
		return false, "fields"
	}
	if doc.RepoAuthRevision > 0 || doc.RepoIdentity != "" || doc.RepoCommonDir != "" {
		if doc.RepoAuthRevision < 1 || !isHex64Local(doc.RepoIdentity) || doc.RepoCommonDir == "" || !filepath.IsAbs(doc.RepoCommonDir) {
			return false, "repo_fields"
		}
	}
	return true, ""
}

func validateUpdateCheckFile(path string) (bool, string) {
	raw, ok := readRegularLimited(path, 64<<10)
	if !ok {
		return false, "unreadable"
	}
	var doc struct {
		Schema        int    `json:"schema"`
		CheckedAt     string `json:"checkedAt"`
		LatestVersion string `json:"latestVersion"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Schema != 1 {
		return false, "schema"
	}
	if _, err := time.Parse(time.RFC3339Nano, doc.CheckedAt); err != nil {
		return false, "checkedAt"
	}
	return true, ""
}

func validateReceiptDir(dir, project, producer, run, check string) ([]string, bool, string) {
	raw, ok := readRegularLimited(filepath.Join(dir, "receipt.json"), maxReceiptJSONBytes)
	if !ok {
		return nil, false, "receipt_missing_or_unreadable"
	}
	rc, xe := adapter.ParseReceipt(raw)
	if xe != nil || rc == nil {
		return nil, false, "receipt_schema"
	}
	if !adapter.SafeSegment(rc.Project) || !adapter.SafeSegment(rc.Producer) ||
		!adapter.SafeSegment(rc.Run) || !adapter.SafeSegment(rc.Check) ||
		!adapter.SafeSegment(rc.Report) || rc.Report == "receipt.json" || rc.Report == "inputs.bin" {
		return nil, false, "receipt_fields"
	}
	if project != "" && (rc.Project != project || rc.Producer != producer || rc.Run != run || rc.Check != check) {
		return nil, false, "receipt_identity"
	}
	names := []string{"receipt.json", "inputs.bin", rc.Report}
	seen := map[string]bool{"receipt.json": true, "inputs.bin": true, rc.Report: true}
	for _, a := range rc.Artifacts {
		if !adapter.SafeSegment(a.Name) || a.Name == "receipt.json" || a.Name == "inputs.bin" || a.Name == rc.Report || seen[a.Name] {
			return nil, false, "artifact_name"
		}
		seen[a.Name] = true
		names = append(names, a.Name)
	}
	// Existing expected files must still match their receipt digests; missing
	// expected files are tolerated so a retry can finish a partially deleted
	// tree after the last failure. receipt.json itself is required above.
	if exists, digest, herr := hashRegularLimited(filepath.Join(dir, "inputs.bin"), maxInputBytes); herr != nil || (exists && digest != rc.Input) {
		return nil, false, "inputs_digest_or_limit"
	}
	if exists, report, herr := readRegularLimitedExists(filepath.Join(dir, rc.Report), maxReportBytes); herr != nil {
		return nil, false, "report_unreadable_or_limit"
	} else if exists {
		if core.DigestBytes(report) != rc.ReportDigest {
			return nil, false, "report_digest"
		}
		if _, rxe := adapter.ParseReport(report); rxe != nil {
			return nil, false, "report_schema"
		}
	}
	for _, a := range rc.Artifacts {
		if exists, digest, herr := hashRegularLimited(filepath.Join(dir, a.Name), maxArtifactBytes); herr != nil || (exists && digest != a.Digest) {
			return nil, false, "artifact_digest_or_limit"
		}
	}
	return names, true, ""
}
