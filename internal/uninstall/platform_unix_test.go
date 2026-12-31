//go:build !windows

package uninstall

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

type fakeStatFileInfo struct {
	name string
	mode os.FileMode
	st   syscall.Stat_t
}

func (f fakeStatFileInfo) Name() string       { return f.name }
func (f fakeStatFileInfo) Size() int64        { return 0 }
func (f fakeStatFileInfo) Mode() os.FileMode  { return f.mode }
func (f fakeStatFileInfo) ModTime() time.Time { return time.Unix(0, 0) }
func (f fakeStatFileInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeStatFileInfo) Sys() any           { return &f.st }

func fileSHAForTest(t *testing.T, path string) [32]byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(b)
}

func TestPOSIXPrivateParentSemantics(t *testing.T) {
	euid := uint32(os.Geteuid())
	other := euid + 4242
	if other == 0 || other == euid {
		other = euid + 1
	}
	cases := []struct {
		name    string
		uid     uint32
		mode    os.FileMode
		wantErr bool
	}{
		{"owner-0755-safe", euid, os.ModeDir | 0o755, false},
		{"owner-0700-safe", euid, os.ModeDir | 0o700, false},
		{"owner-group-writable-no-sticky-reject", euid, os.ModeDir | 0o775, true},
		{"owner-other-writable-no-sticky-reject", euid, os.ModeDir | 0o707, true},
		{"other-owner-no-sticky-reject", other, os.ModeDir | 0o755, true},
		{"owner-sticky-writable-safe", euid, os.ModeDir | os.ModeSticky | 0o777, false},
		{"root-sticky-world-writable-safe", 0, os.ModeDir | os.ModeSticky | 0o777, false},
		{"other-nonroot-sticky-reject", other, os.ModeDir | os.ModeSticky | 0o777, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fi := fakeStatFileInfo{name: "dir", mode: tc.mode, st: syscall.Stat_t{Uid: tc.uid}}
			err := checkPrivateIsolationParentInfo("/fake/parent", fi)
			if tc.wantErr && err == nil {
				t.Fatalf("expected rejection for owner=%d mode=%v", tc.uid, tc.mode)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("expected safe for owner=%d mode=%v: %v", tc.uid, tc.mode, err)
			}
			if tc.wantErr && err != nil {
				msg := err.Error()
				for _, want := range []string{"owner=", "euid=", "mode=", "sticky="} {
					if !strings.Contains(msg, want) {
						t.Fatalf("rejection reason missing %q: %s", want, msg)
					}
				}
			}
		})
	}
}

func TestPOSIXSharedParentPreflightZeroChangeAndSafePaths(t *testing.T) {
	for _, mode := range []os.FileMode{0o777, 0o775, 0o702} {
		t.Run("unsafe-"+mode.String(), func(t *testing.T) {
			f := newUninstallFixture(t)
			f.addInstallSentinels(t)
			exeBefore := fileSHAForTest(t, f.exe)
			sentinels := []string{".xmochi-old-sentinel", ".xmochi-update-sentinel", ".xmochi-install-sentinel", "unrelated.txt"}
			if err := os.Chmod(f.installDir, mode); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(f.installDir, 0o755) })
			plan := Build(f.config(false))
			out := plan.Output()
			if !plan.PreflightFailed() || out.Exit != 2 || out.Result != "preflight_failed" {
				t.Fatalf("expected shared-parent preflight rejection: %+v", out)
			}
			found := false
			for _, p := range out.Problems {
				if p.Path == f.installDir && strings.Contains(p.Message, "owner=") && strings.Contains(p.Message, "mode=") && strings.Contains(p.Message, "sticky=false") && (strings.Contains(p.Message, "group/other") || strings.Contains(p.Message, "其他 UID") || strings.Contains(p.Message, "owner")) {
					found = true
				}
			}
			if !found {
				t.Fatalf("missing detailed shared-parent problem for %s: %+v", f.installDir, out.Problems)
			}
			got := Execute(plan, nil)
			if got.Exit != 2 || got.Result != "preflight_failed" {
				t.Fatalf("execute preflight failure expected: %+v", got)
			}
			if fileSHAForTest(t, f.exe) != exeBefore {
				t.Fatal("unsafe parent changed executable")
			}
			for _, n := range sentinels {
				mustExist(t, filepath.Join(f.installDir, n), true)
			}
			for _, p := range []string{f.stateDir, f.cacheDir} {
				if _, err := os.Lstat(p); !os.IsNotExist(err) {
					t.Fatalf("preflight rejection created %s", p)
				}
			}
			entries, _ := os.ReadDir(f.installDir)
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), ".xmochi-uninstall-") {
					t.Fatalf("unsafe parent left private dir %s", e.Name())
				}
			}
		})
	}

	t.Run("safe-owner-0755", func(t *testing.T) {
		f := newUninstallFixture(t)
		f.addInstallSentinels(t)
		if err := os.Chmod(f.installDir, 0o755); err != nil {
			t.Fatal(err)
		}
		plan := Build(f.config(false))
		if plan.PreflightFailed() {
			t.Fatalf("safe owner-only parent rejected: %+v", plan.Output().Problems)
		}
		got := Execute(plan, nil)
		if got.Exit != 0 || got.Result != "uninstalled" {
			t.Fatalf("safe owner-only parent failed: %+v", got)
		}
		mustExist(t, f.exe, false)
	})

	t.Run("safe-owner-sticky-1777", func(t *testing.T) {
		f := newUninstallFixture(t)
		f.addInstallSentinels(t)
		if err := os.Chmod(f.installDir, os.ModeSticky|0o777); err != nil {
			t.Fatal(err)
		}
		plan := Build(f.config(false))
		if plan.PreflightFailed() {
			t.Fatalf("safe sticky parent rejected: %+v", plan.Output().Problems)
		}
		got := Execute(plan, nil)
		if got.Exit != 0 || got.Result != "uninstalled" {
			t.Fatalf("safe sticky parent failed: %+v", got)
		}
		mustExist(t, f.exe, false)
	})

	t.Run("system-root-sticky-if-present", func(t *testing.T) {
		p := "/tmp"
		if runtime.GOOS == "darwin" {
			p = "/private/tmp"
		}
		fi, err := os.Lstat(p)
		if err != nil {
			t.Skipf("no %s: %v", p, err)
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != 0 || fi.Mode()&os.ModeSticky == 0 {
			t.Skipf("%s is not root-owned sticky (%v)", p, fi.Mode())
		}
		if err := checkPrivateIsolationParent(p); err != nil {
			t.Fatalf("root-owned sticky dir %s should be accepted by predicate: %v", p, err)
		}
	})
}

func TestPOSIXSharedParentRejectsVerifyPermissionsAndPurgeRoots(t *testing.T) {
	base := realTemp(t)
	unsafe := filepath.Join(base, "shared")
	if err := os.Mkdir(unsafe, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(unsafe, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := checkPrivateIsolationParent(unsafe); err == nil {
		t.Fatal("shared dir 0777 without sticky should be rejected")
	}
	// checkPlannedPrivateParents covers arbitrary purge parents.
	items := []deleteItem{
		{path: filepath.Join(unsafe, "trust.json")},
		{path: filepath.Join(unsafe, "empty-dir"), isDir: true},
	}
	var got []struct{ code, path, msg string }
	checkPlannedPrivateParents(items, func(code, path, msg string) {
		got = append(got, struct{ code, path, msg string }{code, path, msg})
	})
	if len(got) != 1 || got[0].path != unsafe || !strings.Contains(got[0].msg, "owner=") || !strings.Contains(got[0].msg, "sticky=false") {
		t.Fatalf("purge parent coverage problems wrong: %+v", got)
	}

	// Purge state/cache roots that are group/other writable are rejected before
	// any deletion and include the detailed shared-parent reason.
	f := newUninstallFixture(t)
	mkdirTest(t, f.stateDir, 0o700)
	writeTestFile(t, filepath.Join(f.stateDir, "trust.json"), `{"schema":1,"projects":{}}`+"\n", 0o600)
	mkdirTest(t, f.cacheDir, 0o700)
	writeTestFile(t, filepath.Join(f.cacheDir, "update-check.json"), `{"schema":1,"checkedAt":"2026-01-01T00:00:00Z"}`+"\n", 0o600)
	exeBefore := fileSHAForTest(t, f.exe)
	if err := os.Chmod(f.cacheDir, 0o777); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(f.cacheDir, 0o700) })
	plan := Build(f.config(true))
	out := plan.Output()
	if !plan.PreflightFailed() || out.Exit != 2 {
		t.Fatalf("expected purge cache shared-parent rejection: %+v", out)
	}
	hasDetailed := false
	for _, p := range out.Problems {
		if p.Path == f.cacheDir && strings.Contains(p.Message, "owner=") && strings.Contains(p.Message, "sticky=false") {
			hasDetailed = true
		}
	}
	if !hasDetailed {
		t.Fatalf("purge cache root rejection missing shared-parent detail: %+v", out.Problems)
	}
	gotOut := Execute(plan, nil)
	if gotOut.Exit != 2 || gotOut.Result != "preflight_failed" {
		t.Fatalf("execute purge preflight unexpected: %+v", gotOut)
	}
	if fileSHAForTest(t, f.exe) != exeBefore {
		t.Fatal("purge preflight changed exe")
	}
	mustExist(t, filepath.Join(f.stateDir, "trust.json"), true)
	mustExist(t, filepath.Join(f.cacheDir, "update-check.json"), true)

	// Nested purge layout directories that are shared parents are rejected with
	// the same detailed owner/mode/sticky reason.
	t.Run("purge-nested-layout-parent", func(t *testing.T) {
		f := newUninstallFixture(t)
		mkdirTest(t, f.stateDir, 0o700)
		writeTestFile(t, filepath.Join(f.stateDir, "trust.json"), `{"schema":1,"projects":{}}`+"\n", 0o600)
		mkdirTest(t, f.cacheDir, 0o700)
		unsafeLayout := filepath.Join(f.stateDir, "registry")
		mkdirTest(t, unsafeLayout, 0o777)
		if err := os.Chmod(unsafeLayout, 0o777); err != nil {
			t.Fatal(err)
		}
		plan := Build(f.config(true))
		out := plan.Output()
		if !plan.PreflightFailed() || out.Exit != 2 {
			t.Fatalf("unsafe nested layout parent should be rejected: %+v", out)
		}
		hasDetailed := false
		for _, p := range out.Problems {
			if p.Path == unsafeLayout && strings.Contains(p.Message, "owner=") && strings.Contains(p.Message, "sticky=false") && (strings.Contains(p.Message, "group/other") || strings.Contains(p.Message, "其他 UID")) {
				hasDetailed = true
			}
		}
		if !hasDetailed {
			t.Fatalf("nested layout rejection missing detailed shared-parent reason %s: %+v", unsafeLayout, out.Problems)
		}
		mustExist(t, filepath.Join(f.stateDir, "trust.json"), true)
		mustExist(t, f.exe, true)
	})
}

func TestPOSIXClosePrivateIsolationVerifiesIdentityBeforeRemove(t *testing.T) {
	t.Run("replaced-empty-dir-preserved", func(t *testing.T) {
		f := newUninstallFixture(t)
		f.addInstallSentinels(t)
		plan := Build(f.config(false))
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		var replacementPath, displacedPath string
		BeforePrivateCloseHook = func(privateDir string) {
			BeforePrivateCloseHook = nil
			replacementPath = privateDir
			displacedPath = privateDir + ".displaced"
			if err := os.Rename(privateDir, displacedPath); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(privateDir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		t.Cleanup(func() {
			BeforePrivateCloseHook = nil
			PrivateCloseQueryHook = nil
		})
		got := Execute(plan, nil)
		BeforePrivateCloseHook = nil
		if got.Exit != 2 || got.Result == "uninstalled" || got.Result == "purged" || len(got.PendingCleanup) != 0 {
			t.Fatalf("expected incomplete without pendingCleanup: %+v", got)
		}
		if replacementPath == "" {
			t.Fatal("close hook did not run")
		}
		fi, err := os.Lstat(replacementPath)
		if err != nil || !fi.IsDir() {
			t.Fatalf("replacement empty dir was deleted or changed: fi=%v err=%v", fi, err)
		}
		entries, _ := os.ReadDir(replacementPath)
		if len(entries) != 0 {
			t.Fatalf("replacement empty dir content changed: %v", entries)
		}
		if _, err := os.Lstat(displacedPath); err != nil {
			t.Fatalf("original private dir displaced by hook should remain: %v", err)
		}
		joined, _ := json.Marshal(got)
		if !strings.Contains(string(joined), replacementPath) || strings.Contains(string(joined), "pendingCleanup") {
			t.Fatalf("result must report replacement path without pendingCleanup: %s", joined)
		}
		// Cleanup hook-displaced directory so temp cleanup is straightforward.
		_ = os.Remove(displacedPath)
	})

	t.Run("replaced-dir-with-content-preserved", func(t *testing.T) {
		f := newUninstallFixture(t)
		plan := Build(f.config(false))
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		var replacementPath, displacedPath, sentinel string
		BeforePrivateCloseHook = func(privateDir string) {
			BeforePrivateCloseHook = nil
			replacementPath = privateDir
			displacedPath = privateDir + ".displaced"
			if err := os.Rename(privateDir, displacedPath); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(privateDir, 0o700); err != nil {
				t.Fatal(err)
			}
			sentinel = filepath.Join(privateDir, "replacement-sentinel")
			if err := os.WriteFile(sentinel, []byte("keep-replacement-content\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		t.Cleanup(func() { BeforePrivateCloseHook = nil; PrivateCloseQueryHook = nil })
		got := Execute(plan, nil)
		BeforePrivateCloseHook = nil
		if got.Exit != 2 || len(got.PendingCleanup) != 0 {
			t.Fatalf("expected incomplete without pendingCleanup: %+v", got)
		}
		mustContent(t, sentinel, "keep-replacement-content\n")
		mustExist(t, replacementPath, true)
		joined, _ := json.Marshal(got)
		if !strings.Contains(string(joined), replacementPath) {
			t.Fatalf("replacement path not reported: %s", joined)
		}
		_ = os.RemoveAll(replacementPath)
		_ = os.Remove(displacedPath)
	})

	t.Run("query-failure-preserves-replacement", func(t *testing.T) {
		f := newUninstallFixture(t)
		plan := Build(f.config(false))
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		var replacementPath, displacedPath string
		BeforePrivateCloseHook = func(privateDir string) {
			BeforePrivateCloseHook = nil
			replacementPath = privateDir
			displacedPath = privateDir + ".displaced"
			if err := os.Rename(privateDir, displacedPath); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(privateDir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		PrivateCloseQueryHook = func(path string) (os.FileInfo, error) {
			if path == replacementPath {
				return nil, os.ErrPermission
			}
			return os.Lstat(path)
		}
		t.Cleanup(func() { BeforePrivateCloseHook = nil; PrivateCloseQueryHook = nil })
		got := Execute(plan, nil)
		BeforePrivateCloseHook = nil
		PrivateCloseQueryHook = nil
		if got.Exit != 2 || len(got.PendingCleanup) != 0 {
			t.Fatalf("expected incomplete without pendingCleanup: %+v", got)
		}
		mustExist(t, replacementPath, true)
		joined, _ := json.Marshal(got)
		if !strings.Contains(string(joined), replacementPath) || !strings.Contains(string(joined), "查询") {
			t.Fatalf("query failure result/report missing path or uncertainty: %s", joined)
		}
		_ = os.Remove(displacedPath)
	})

	t.Run("nonempty-private-dir-preserved", func(t *testing.T) {
		f := newUninstallFixture(t)
		plan := Build(f.config(false))
		if plan.PreflightFailed() {
			t.Fatalf("preflight: %+v", plan.Output().Problems)
		}
		var privateDirPath, sentinel string
		BeforePrivateCloseHook = func(privateDir string) {
			BeforePrivateCloseHook = nil
			privateDirPath = privateDir
			sentinel = filepath.Join(privateDir, "keep-sentinel")
			if err := os.WriteFile(sentinel, []byte("nonempty-private\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		t.Cleanup(func() { BeforePrivateCloseHook = nil })
		got := Execute(plan, nil)
		BeforePrivateCloseHook = nil
		if got.Exit != 2 || len(got.PendingCleanup) != 0 || !strings.Contains(got.Reasons[0], "delete_failed") && !strings.Contains(got.Reasons[0], "not_empty") {
			t.Fatalf("expected incomplete for nonempty private dir: %+v", got)
		}
		mustContent(t, sentinel, "nonempty-private\n")
		joined, _ := json.Marshal(got)
		if !strings.Contains(string(joined), privateDirPath) {
			t.Fatalf("nonempty private dir path not reported: %s", joined)
		}
	})
}

func TestPOSIXRestoreFromPrivateBothNamesNewObjectPreserved(t *testing.T) {
	f := newUninstallFixture(t)
	mkdirTest(t, f.stateDir, 0o700)
	trust := filepath.Join(f.stateDir, "trust.json")
	writeTestFile(t, trust, `{"schema":1,"projects":{}}`+"\n", 0o600)
	plan := Build(f.config(true))
	if plan.PreflightFailed() {
		t.Fatalf("preflight: %+v", plan.Output().Problems)
	}
	replacementMoved := "moved-replacement\n"
	newObject := "both-names-new-object\n"
	var movedPath string
	BeforePrivateVerifyHook = func(p string) {
		if filepath.Dir(p) == f.stateDir || strings.HasPrefix(filepath.Dir(p), f.stateDir+string(filepath.Separator)) {
			BeforePrivateVerifyHook = nil
			movedPath = p
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(replacementMoved), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	BeforeRestoreHook = func(original, moved string) {
		if original != trust {
			return
		}
		BeforeRestoreHook = nil
		movedPath = moved
		if err := os.Remove(moved); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(original, []byte(newObject), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(original, moved); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { BeforePrivateVerifyHook = nil; BeforeRestoreHook = nil })
	got := Execute(plan, nil)
	BeforePrivateVerifyHook = nil
	BeforeRestoreHook = nil
	if got.Exit != 2 || got.Result != "conflict" {
		t.Fatalf("expected conflict preserving both new links: %+v", got)
	}
	if movedPath == "" {
		t.Fatal("hooks did not run")
	}
	mustContent(t, trust, newObject)
	mustContent(t, movedPath, newObject)
	joined, _ := json.Marshal(got)
	if !strings.Contains(string(joined), movedPath) && !strings.Contains(string(joined), "trust.json") {
		t.Fatalf("recovery paths not reported: %s", joined)
	}
	// Both names/links must remain; remove the retained private link only in cleanup.
	t.Cleanup(func() {
		_ = os.Remove(movedPath)
		_ = os.Remove(filepath.Dir(movedPath))
	})
}

func TestPOSIXParentACLRejectedWhenSupported(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS ACL fixture")
	}
	base := realTemp(t)
	if err := os.Chmod(base, 0o700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "acl-parent")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	user := os.Getenv("USER")
	if user == "" {
		t.Skip("USER unset")
	}
	if err := exec.Command("/bin/chmod", "+a", user+" allow list", dir).Run(); err != nil {
		t.Skipf("chmod +a unavailable: %v", err)
	}
	if err := checkPrivateIsolationParent(dir); err == nil {
		t.Fatal("parent with macOS ACL should be rejected")
	} else if !strings.Contains(err.Error(), "ACL") {
		t.Fatalf("ACL rejection reason missing ACL detail: %v", err)
	}
	// Build/preflight must reject an executable under an ACL-bearing parent
	// before any modification, with zero filesystem change.
	install := filepath.Join(base, "acl-bin")
	if err := os.Mkdir(install, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(install, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(install, "xmochi")
	writeTestFile(t, exe, "#!/bin/sh\n# acl-exe\n", 0o755)
	if err := exec.Command("/bin/chmod", "+a", user+" allow list", install).Run(); err != nil {
		t.Skipf("chmod +a unavailable on install dir: %v", err)
	}
	before := snapshotTreeForTest(t, install)
	cfg := Config{RunID: "acl-run", Executable: exe, StateDir: filepath.Join(base, "acl-state"), CacheDir: filepath.Join(base, "acl-cache")}
	plan := Build(cfg)
	out := plan.Output()
	if !plan.PreflightFailed() || out.Exit != 2 {
		t.Fatalf("ACL-bearing executable parent should fail preflight: %+v", out)
	}
	found := false
	for _, prob := range out.Problems {
		if strings.Contains(prob.Message, "ACL") {
			found = true
		}
	}
	if !found {
		t.Fatalf("ACL preflight problem missing ACL detail: %+v", out.Problems)
	}
	if after := snapshotTreeForTest(t, install); after != before {
		t.Fatalf("ACL preflight refusal changed files: before=%s after=%s", before, after)
	}
}

type noSysFileInfo struct {
	name string
	mode os.FileMode
}

func (f noSysFileInfo) Name() string       { return f.name }
func (f noSysFileInfo) Size() int64        { return 0 }
func (f noSysFileInfo) Mode() os.FileMode  { return f.mode }
func (f noSysFileInfo) ModTime() time.Time { return time.Unix(0, 0) }
func (f noSysFileInfo) IsDir() bool        { return f.mode.IsDir() }
func (f noSysFileInfo) Sys() any           { return nil }

func TestPOSIXExecutableShiftPermissionSemantics(t *testing.T) {
	euid := uint32(os.Geteuid())
	egid := uint32(os.Getegid())
	other := euid + 4242
	if other == 0 || other == euid {
		other = euid + 1
	}
	dirFI := func(uid uint32, mode os.FileMode, gid uint32) fakeStatFileInfo {
		return fakeStatFileInfo{name: "bin", mode: mode, st: syscall.Stat_t{Uid: uid, Gid: gid}}
	}
	exeFI := func(uid uint32, mode os.FileMode) fakeStatFileInfo {
		return fakeStatFileInfo{name: "xmochi", mode: mode, st: syscall.Stat_t{Uid: uid, Gid: egid}}
	}
	cases := []struct {
		name    string
		parent  os.FileInfo
		exe     os.FileInfo
		wantErr bool
	}{
		{"nonsticky-owner-euid-own-exe-0755-safe", dirFI(euid, os.ModeDir|0o755, egid), exeFI(euid, 0o755), false},
		{"nonsticky-owner-euid-other-exe-0755-safe", dirFI(euid, os.ModeDir|0o755, egid), exeFI(other, 0o755), false},
		{"nonsticky-owner-euid-0555-no-effective-write-reject", dirFI(euid, os.ModeDir|0o555, egid), exeFI(euid, 0o755), true},
		{"sticky-owner-euid-1777-other-exe-safe", dirFI(euid, os.ModeDir|os.ModeSticky|0o1777, egid), exeFI(other, 0o755), false},
		{"sticky-owner-root-1777-own-exe-safe", dirFI(0, os.ModeDir|os.ModeSticky|0o1777, 0), exeFI(euid, 0o755), false},
		{"sticky-owner-root-1777-other-exe-reject-nonroot", dirFI(0, os.ModeDir|os.ModeSticky|0o1777, 0), exeFI(other, 0o755), euid != 0},
		{"sticky-owner-other-nonpriv-reject", dirFI(other, os.ModeDir|os.ModeSticky|0o1777, other), exeFI(euid, 0o755), true},
		{"sticky-owner-root-1770-group-own-exe-safe", dirFI(0, os.ModeDir|os.ModeSticky|0o1770, egid), exeFI(euid, 0o755), false},
		{"sticky-owner-root-1700-no-effective-write-reject", dirFI(0, os.ModeDir|os.ModeSticky|0o1700, 0), exeFI(euid, 0o755), true},
		{"unknown-parent-metadata-reject", noSysFileInfo{name: "bin", mode: os.ModeDir | 0o755}, exeFI(euid, 0o755), true},
		{"unknown-exe-metadata-reject", dirFI(euid, os.ModeDir|0o755, egid), noSysFileInfo{name: "xmochi", mode: 0o755}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkExecutableShiftPermission("/fake/bin", tc.parent, "/fake/bin/xmochi", tc.exe)
			if tc.wantErr && err == nil {
				t.Fatalf("expected rejection for %s", tc.name)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("expected allowed for %s: %v", tc.name, err)
			}
			if tc.wantErr && err != nil {
				msg := err.Error()
				if !strings.Contains(msg, "xmochi") {
					t.Fatalf("rejection missing source path: %s", msg)
				}
				if !strings.Contains(tc.name, "unknown-") {
					for _, want := range []string{"owner=", "euid=", "mode="} {
						if !strings.Contains(msg, want) {
							t.Fatalf("rejection missing %q: %s", want, msg)
						}
					}
				}
				if strings.HasPrefix(tc.name, "sticky-") && !strings.Contains(msg, "sticky=true") {
					t.Fatalf("sticky rejection missing sticky=true: %s", msg)
				}
			}
		})
	}
}

func snapshotTreeForTest(t *testing.T, root string) string {
	t.Helper()
	var entries []string
	err := filepath.Walk(root, func(p string, info os.FileInfo, werr error) error {
		if werr != nil {
			return werr
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return rerr
		}
		if info.IsDir() {
			entries = append(entries, "D "+rel+" "+info.Mode().Perm().String())
			return nil
		}
		b, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		entries = append(entries, "F "+rel+" "+info.Mode().Perm().String()+" "+fmt.Sprintf("%x", sha256.Sum256(b)))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(entries, "\n")
}

func TestPOSIXStickySourceExePreflightZeroChange(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("non-root fixture for sticky non-owner source rejection")
	}
	run := func(t *testing.T, purge bool) {
		f := newUninstallFixture(t)
		f.addInstallSentinels(t)
		mkdirTest(t, f.stateDir, 0o700)
		writeTestFile(t, filepath.Join(f.stateDir, "trust.json"), `{"schema":1,"projects":{}}`+"\n", 0o600)
		writeTestFile(t, filepath.Join(f.stateDir, "registry", "demo", "local-runner.json"), validRegistrationJSON("demo", "local-runner"), 0o600)
		mkdirTest(t, f.cacheDir, 0o700)
		writeTestFile(t, filepath.Join(f.cacheDir, "update-check.json"), `{"schema":1,"checkedAt":"2026-01-01T00:00:00Z"}`+"\n", 0o600)
		mkdirTest(t, filepath.Join(f.project, ".xmochi"), 0o700)
		writeTestFile(t, filepath.Join(f.project, ".xmochi", "project.json"), `{"schema":1}`+"\n", 0o644)
		before := snapshotTreeForTest(t, f.base)
		euid := uint32(os.Geteuid())
		other := euid + 5555
		ExecutableShiftMetadataHook = func(parentPath string, parentFi os.FileInfo, exePath string, exeFi os.FileInfo) (os.FileInfo, os.FileInfo) {
			parent := fakeStatFileInfo{name: filepath.Base(parentPath), mode: os.ModeDir | os.ModeSticky | 0o1777, st: syscall.Stat_t{Uid: 0, Gid: 0}}
			exe := fakeStatFileInfo{name: filepath.Base(exePath), mode: 0o755, st: syscall.Stat_t{Uid: other, Gid: 0}}
			return parent, exe
		}
		t.Cleanup(func() { ExecutableShiftMetadataHook = nil })
		plan := Build(f.config(purge))
		out := plan.Output()
		if !plan.PreflightFailed() || out.Exit != 2 || out.Result != "preflight_failed" {
			t.Fatalf("purge=%v expected shared sticky source preflight rejection: %+v", purge, out)
		}
		found := false
		for _, p := range out.Problems {
			msg := p.Message
			if strings.Contains(msg, f.exe) && strings.Contains(msg, f.installDir) &&
				strings.Contains(msg, "owner=") && strings.Contains(msg, "euid=") && strings.Contains(msg, "mode=") &&
				strings.Contains(msg, "sticky=true") && strings.Contains(msg, "sticky 语义禁止") {
				found = true
			}
		}
		if !found {
			t.Fatalf("purge=%v missing detailed sticky source-owner rejection: %+v", purge, out.Problems)
		}
		got := Execute(plan, nil)
		if got.Exit != 2 || got.Result != "preflight_failed" {
			t.Fatalf("execute preflight failure expected: %+v", got)
		}
		after := snapshotTreeForTest(t, f.base)
		if before != after {
			t.Fatalf("purge=%v preflight refusal changed filesystem:\nbefore=%s\nafter=%s", purge, before, after)
		}
		if _, err := os.Lstat(filepath.Join(f.stateDir, "locks")); !os.IsNotExist(err) {
			t.Fatalf("refusal created locks dir: %v", err)
		}
		entries, _ := os.ReadDir(f.installDir)
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".xmochi-uninstall-") {
				t.Fatalf("refusal left private dir %s", e.Name())
			}
		}
	}
	t.Run("default", func(t *testing.T) { run(t, false) })
	t.Run("purge", func(t *testing.T) { run(t, true) })
}

func TestPOSIXStickySourceExeRejectsBeforeLockOnRevalidate(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("non-root fixture for sticky non-owner source rejection")
	}
	f := newUninstallFixture(t)
	f.addInstallSentinels(t)
	mkdirTest(t, f.stateDir, 0o700)
	writeTestFile(t, filepath.Join(f.stateDir, "trust.json"), `{"schema":1,"projects":{}}`+"\n", 0o600)
	mkdirTest(t, f.cacheDir, 0o700)
	writeTestFile(t, filepath.Join(f.cacheDir, "update-check.json"), `{"schema":1,"checkedAt":"2026-01-01T00:00:00Z"}`+"\n", 0o600)
	plan := Build(f.config(true))
	if plan.PreflightFailed() {
		t.Fatalf("initial preflight should pass: %+v", plan.Output().Problems)
	}
	before := snapshotTreeForTest(t, f.base)
	euid := uint32(os.Geteuid())
	other := euid + 6666
	ExecutableShiftMetadataHook = func(parentPath string, parentFi os.FileInfo, exePath string, exeFi os.FileInfo) (os.FileInfo, os.FileInfo) {
		parent := fakeStatFileInfo{name: filepath.Base(parentPath), mode: os.ModeDir | os.ModeSticky | 0o1777, st: syscall.Stat_t{Uid: 0, Gid: 0}}
		exe := fakeStatFileInfo{name: filepath.Base(exePath), mode: 0o755, st: syscall.Stat_t{Uid: other, Gid: 0}}
		return parent, exe
	}
	t.Cleanup(func() { ExecutableShiftMetadataHook = nil })
	got := Execute(plan, nil)
	ExecutableShiftMetadataHook = nil
	if got.Exit != 2 || got.Result != "conflict" {
		t.Fatalf("expected preflight conflict before lock: %+v", got)
	}
	found := false
	for _, p := range got.Problems {
		if strings.Contains(p.Message, f.exe) && strings.Contains(p.Message, "sticky=true") && strings.Contains(p.Message, "sticky 语义禁止") {
			found = true
		}
	}
	if !found {
		t.Fatalf("revalidate preflight problem detail missing: %+v", got.Problems)
	}
	after := snapshotTreeForTest(t, f.base)
	if before != after {
		t.Fatalf("revalidate refusal changed filesystem:\nbefore=%s\nafter=%s", before, after)
	}
	if _, err := os.Lstat(filepath.Join(f.stateDir, "locks")); !os.IsNotExist(err) {
		t.Fatalf("revalidate refusal created locks dir: %v", err)
	}
}

func TestPOSIXStickyOwnedParentOwnedExePurgeAllows(t *testing.T) {
	f := newUninstallFixture(t)
	f.addInstallSentinels(t)
	mkdirTest(t, f.stateDir, 0o700)
	writeTestFile(t, filepath.Join(f.stateDir, "trust.json"), `{"schema":1,"projects":{}}`+"\n", 0o600)
	mkdirTest(t, f.cacheDir, 0o700)
	writeTestFile(t, filepath.Join(f.cacheDir, "update-check.json"), `{"schema":1,"checkedAt":"2026-01-01T00:00:00Z"}`+"\n", 0o600)
	if err := os.Chmod(f.installDir, os.ModeSticky|0o1777); err != nil {
		t.Fatal(err)
	}
	plan := Build(f.config(true))
	if plan.PreflightFailed() {
		t.Fatalf("owned sticky parent/owned exe should pass: %+v", plan.Output().Problems)
	}
	got := Execute(plan, nil)
	if got.Exit != 0 || got.Result != "purged" {
		t.Fatalf("owned sticky purge failed: %+v", got)
	}
	mustExist(t, f.exe, false)
	mustExist(t, filepath.Join(f.stateDir, "trust.json"), false)
	mustExist(t, filepath.Join(f.cacheDir, "update-check.json"), false)
	mustExist(t, filepath.Join(f.installDir, ".xmochi-old-sentinel"), true)
	if fi, err := os.Lstat(f.installDir); err != nil || fi.Mode()&os.ModeSticky == 0 {
		t.Fatalf("sticky parent mode lost: fi=%v err=%v", fi, err)
	}
}
