package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func tarGzWithFile(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func zipWithFile(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, err := zw.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func evalTemp(t *testing.T) string {
	t.Helper()
	p := t.TempDir()
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

func writeTarget(t *testing.T, dir, name string, data []byte, mode os.FileMode) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
	return p
}

func assertTargetUnchanged(t *testing.T, path string, want []byte, mode os.FileMode) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("target content changed: got %q want %q", got, want)
	}
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != mode {
		t.Fatalf("target mode changed: got %o want %o", fi.Mode().Perm(), mode)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != filepath.Base(path) {
		t.Fatalf("unexpected files left beside target: %v", entries)
	}
}

func TestAssetNamesAndSupportedRuntime(t *testing.T) {
	cases := []struct {
		goos, goarch string
		want         string
		ok           bool
		supported    bool
	}{
		{"darwin", "arm64", "xmochi_darwin_arm64.tar.gz", true, true},
		{"darwin", "amd64", "xmochi_darwin_amd64.tar.gz", true, true},
		{"linux", "arm64", "xmochi_linux_arm64.tar.gz", true, true},
		{"linux", "amd64", "xmochi_linux_amd64.tar.gz", true, true},
		{"windows", "amd64", "xmochi_windows_amd64.zip", true, false},
		{"windows", "arm64", "xmochi_windows_arm64.zip", true, false},
		{"freebsd", "amd64", "", false, false},
		{"darwin", "386", "", false, false},
	}
	for _, c := range cases {
		got, ok := AssetName(c.goos, c.goarch)
		if got != c.want || ok != c.ok {
			t.Fatalf("AssetName(%s,%s)=%q,%v want %q,%v", c.goos, c.goarch, got, ok, c.want, c.ok)
		}
		if SupportedRuntime(c.goos, c.goarch) != c.supported {
			t.Fatalf("SupportedRuntime(%s,%s) wrong", c.goos, c.goarch)
		}
	}
}

func TestParseChecksums(t *testing.T) {
	h := strings.Repeat("a", 64)
	got, err := ParseChecksums([]byte(h + "  xmochi_linux_amd64.tar.gz\n" + strings.Repeat("B", 64) + " *xmochi_darwin_arm64.tar.gz\n\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got["xmochi_linux_amd64.tar.gz"] != h || got["xmochi_darwin_arm64.tar.gz"] != strings.Repeat("b", 64) {
		t.Fatalf("parsed checksums wrong: %v", got)
	}
	bad := [][]byte{
		[]byte(""),
		[]byte("nothex  file\n"),
		[]byte(h + "\n"),
		[]byte(h + "  a\n" + h + "  a\n"),
		[]byte(h + "  ../escape\n"),
		[]byte(h + "  dir/file\n"),
		[]byte(h + "  a b\n"),
	}
	for _, raw := range bad {
		if _, err := ParseChecksums(raw); err == nil {
			t.Fatalf("bad checksums accepted: %q", raw)
		}
	}
}

func TestFetchLatestReleaseMetadata(t *testing.T) {
	type requestInfo struct {
		method, ua, accept, path string
		hasAuth                  bool
	}
	var mu sync.Mutex
	var infos []requestInfo
	handler := func(status int, body string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			infos = append(infos, requestInfo{r.Method, r.UserAgent(), r.Header.Get("Accept"), r.URL.Path, r.Header.Get("Authorization") != ""})
			mu.Unlock()
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}))
	}
	srv := handler(200, `{"tag_name":"v1.2.3","draft":false,"prerelease":false}`)
	defer srv.Close()
	rel, err := fetchLatestRelease(t.Context(), srv.URL+"/repos/Lixiuxiu559/xMochi/releases/latest", 2*time.Second)
	if err != nil || rel.Tag != "v1.2.3" {
		t.Fatalf("fetch failed: %+v %v", rel, err)
	}
	mu.Lock()
	info := infos[len(infos)-1]
	mu.Unlock()
	if info.method != http.MethodGet || info.path != "/repos/Lixiuxiu559/xMochi/releases/latest" || info.hasAuth || info.ua != "xmochi" || info.accept != "application/vnd.github+json" {
		t.Fatalf("release metadata request wrong: %+v", info)
	}

	badCases := []struct {
		status int
		body   string
		code   string
	}{
		{404, `{}`, "no_release"},
		{200, `{"tag_name":"v1.2.3","draft":true,"prerelease":false}`, "no_release"},
		{200, `{"tag_name":"v1.2.3","draft":false,"prerelease":true}`, "no_release"},
		{200, `{"tag_name":"latest","draft":false,"prerelease":false}`, "invalid_release"},
		{200, `{"tag_name":"","draft":false,"prerelease":false}`, "invalid_release"},
		{200, `{bad json`, "invalid_release"},
		{500, `{}`, "release_fetch_failed"},
	}
	for _, bc := range badCases {
		s := handler(bc.status, bc.body)
		_, err := fetchLatestRelease(t.Context(), s.URL, 2*time.Second)
		s.Close()
		if err == nil {
			t.Fatalf("case %d %s unexpectedly succeeded", bc.status, bc.body)
		}
		code, _ := reasonOf(err)
		if code != bc.code {
			t.Fatalf("case %d %s code=%s want %s (%v)", bc.status, bc.body, code, bc.code, err)
		}
	}

	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
	}))
	defer slow.Close()
	start := time.Now()
	_, err = fetchLatestRelease(t.Context(), slow.URL, 80*time.Millisecond)
	if err == nil {
		t.Fatal("timeout case unexpectedly succeeded")
	}
	if code, _ := reasonOf(err); code != "release_fetch_failed" {
		t.Fatalf("timeout reason=%s", code)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("metadata timeout took too long: %s", time.Since(start))
	}
}

func TestExtractBinaryTarAndZip(t *testing.T) {
	content := []byte("binary-content")
	tgz := tarGzWithFile(t, "xmochi", content)
	got, err := extractBinary("xmochi_darwin_arm64.tar.gz", tgz)
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("tar extract failed: %v %q", err, got)
	}
	// ./prefix and directory entries are tolerated, wrong architecture binary name is not.
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0o755})
	_ = tw.WriteHeader(&tar.Header{Name: "./xmochi", Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg})
	_, _ = tw.Write(content)
	_ = tw.Close()
	_ = gz.Close()
	got, err = extractBinary("xmochi_linux_amd64.tar.gz", buf.Bytes())
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("relative tar extract failed: %v %q", err, got)
	}
	zipped := zipWithFile(t, "xmochi.exe", content)
	got, err = extractBinary("xmochi_windows_amd64.zip", zipped)
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("zip extract failed: %v %q", err, got)
	}
	if _, err := extractBinary("xmochi_linux_amd64.tar.gz", tarGzWithFile(t, "xmochi.exe", content)); err == nil {
		t.Fatal("wrong executable name accepted")
	}
	if _, err := extractBinary("xmochi_windows_amd64.zip", zipWithFile(t, "xmochi", content)); err == nil {
		t.Fatal("zip without xmochi.exe accepted")
	}
}

func TestRunUpdateReplacesCurrentExecutableOnly(t *testing.T) {
	assetName := "xmochi_darwin_arm64.tar.gz"
	oldData := []byte("old-binary")
	newData := []byte("#!/bin/sh\necho new-binary\n")
	archive := tarGzWithFile(t, "xmochi", newData)
	sum := sha256Hex(archive)
	var mu sync.Mutex
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/releases/latest":
			_, _ = w.Write([]byte(`{"tag_name":"v1.2.0","draft":false,"prerelease":false}`))
		case "/download/v1.2.0/checksums.txt":
			fmt.Fprintf(w, "%s  %s\n", sum, assetName)
		case "/download/v1.2.0/" + assetName:
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	base := evalTemp(t)
	target := writeTarget(t, filepath.Join(base, "binA"), "xmochi", oldData, 0o700)
	other := writeTarget(t, filepath.Join(base, "binB"), "xmochi", oldData, 0o755)
	out := RunUpdate(Options{
		CurrentVersion: "v1.1.0", APIURL: srv.URL + "/releases/latest",
		DownloadBaseURL: srv.URL + "/download", GOOS: "darwin", GOARCH: "arm64",
		ExecutablePath: target, MetadataTimeout: 2 * time.Second, DownloadTimeout: 2 * time.Second,
	})
	if out.Result != "updated" || out.Reason != "" || out.InstalledPath != target || out.Asset != assetName || out.Checksum != sum {
		t.Fatalf("update outcome wrong: %+v", out)
	}
	got, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(got, newData) {
		t.Fatalf("target not updated: %q %v", got, err)
	}
	fi, err := os.Lstat(target)
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("target permissions not preserved: %v %v", fi.Mode().Perm(), err)
	}
	entries, _ := os.ReadDir(filepath.Dir(target))
	if len(entries) != 1 || entries[0].Name() != "xmochi" {
		t.Fatalf("update left staging files behind: %v", entries)
	}
	assertTargetUnchanged(t, other, oldData, 0o755)
	mu.Lock()
	defer mu.Unlock()
	var sawChecksums, sawAsset bool
	for _, p := range paths {
		if p == "/releases/latest" {
			continue
		}
		if strings.Contains(p, "/latest/") || !strings.HasPrefix(p, "/download/v1.2.0/") {
			t.Fatalf("download did not use fixed tag path: %s", p)
		}
		switch p {
		case "/download/v1.2.0/checksums.txt":
			sawChecksums = true
		case "/download/v1.2.0/" + assetName:
			sawAsset = true
		}
	}
	if !sawChecksums || !sawAsset {
		t.Fatalf("expected fixed-tag checksums and asset requests, got %v", paths)
	}
}

func TestRunUpdateVersionComparisonsAndNoDowngrade(t *testing.T) {
	assetName := "xmochi_darwin_arm64.tar.gz"
	archive := tarGzWithFile(t, "xmochi", []byte("new"))
	sum := sha256Hex(archive)
	cases := []struct {
		name     string
		current  string
		tag      string
		want     string
		download bool
		reason   string
	}{
		{"equal-with-v-prefix", "1.2.0", "v1.2.0", "up_to_date", false, ""},
		{"local-newer", "v1.2.1", "v1.2.0", "local_newer", false, ""},
		{"local-newer-than-prerelease", "v1.2.0", "v1.2.0-rc.1", "local_newer", false, ""},
		{"same-prerelease", "v1.2.0-rc.1", "v1.2.0-rc.1", "up_to_date", false, ""},
		{"prerelease-to-rc", "v1.2.0-beta.2", "v1.2.0-rc.1", "updated", true, ""},
		{"dev-build", "dev", "v1.2.0", "failed", false, "incomparable_version"},
		{"non-semver", "1.2", "v1.2.0", "failed", false, "incomparable_version"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var downloads int
			var mu sync.Mutex
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/releases/latest":
					_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": c.tag, "draft": false, "prerelease": false})
				case "/download/" + c.tag + "/checksums.txt":
					mu.Lock()
					downloads++
					mu.Unlock()
					fmt.Fprintf(w, "%s  %s\n", sum, assetName)
				case "/download/" + c.tag + "/" + assetName:
					mu.Lock()
					downloads++
					mu.Unlock()
					_, _ = w.Write(archive)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			base := evalTemp(t)
			old := []byte("old-binary")
			target := writeTarget(t, filepath.Join(base, "bin"), "xmochi", old, 0o755)
			out := RunUpdate(Options{
				CurrentVersion: c.current, APIURL: srv.URL + "/releases/latest",
				DownloadBaseURL: srv.URL + "/download", GOOS: "darwin", GOARCH: "arm64",
				ExecutablePath: target, MetadataTimeout: 2 * time.Second, DownloadTimeout: 2 * time.Second,
			})
			if out.Result != c.want || out.Reason != c.reason {
				t.Fatalf("outcome=%+v want result=%s reason=%s", out, c.want, c.reason)
			}
			mu.Lock()
			dl := downloads
			mu.Unlock()
			if c.download && dl != 2 {
				t.Fatalf("expected checksums and asset downloads, got %d", dl)
			}
			if !c.download && dl != 0 {
				t.Fatalf("unexpected downloads for %s: %d", c.name, dl)
			}
			if !c.download {
				assertTargetUnchanged(t, target, old, 0o755)
			}
			if c.want == "updated" {
				got, _ := os.ReadFile(target)
				if !bytes.Equal(got, []byte("new")) {
					t.Fatalf("target not updated: %q", got)
				}
			}
		})
	}
}

func TestRunUpdateFailuresPreserveExistingInstallation(t *testing.T) {
	assetName := "xmochi_darwin_arm64.tar.gz"
	newData := []byte("new-binary")
	archive := tarGzWithFile(t, "xmochi", newData)
	goodSum := sha256Hex(archive)
	badArchive := []byte("not-a-tar-gz")
	badArchiveSum := sha256Hex(badArchive)
	old := []byte("old-binary")
	type serverCfg struct {
		metaStatus  int
		metaBody    string
		checksums   *string
		checksumSt  int
		asset       []byte
		assetStatus int
	}
	strp := func(s string) *string { return &s }
	cases := []struct {
		name     string
		cfg      serverCfg
		opts     Options
		wantCode string
	}{
		{
			name:     "no-release-404",
			cfg:      serverCfg{metaStatus: 404, metaBody: `{}`},
			wantCode: "no_release",
		},
		{
			name:     "draft-release",
			cfg:      serverCfg{metaStatus: 200, metaBody: `{"tag_name":"v1.2.0","draft":true,"prerelease":false}`},
			wantCode: "no_release",
		},
		{
			name:     "prerelease-entry",
			cfg:      serverCfg{metaStatus: 200, metaBody: `{"tag_name":"v1.2.0","draft":false,"prerelease":true}`},
			wantCode: "no_release",
		},
		{
			name:     "invalid-release-tag",
			cfg:      serverCfg{metaStatus: 200, metaBody: `{"tag_name":"nightly","draft":false,"prerelease":false}`},
			wantCode: "invalid_release",
		},
		{
			name:     "release-fetch-500",
			cfg:      serverCfg{metaStatus: 500, metaBody: `{}`},
			wantCode: "release_fetch_failed",
		},
		{
			name:     "checksums-missing",
			cfg:      serverCfg{metaStatus: 200, metaBody: `{"tag_name":"v1.2.0"}`, checksumSt: 404},
			wantCode: "asset_unavailable",
		},
		{
			name:     "checksum-mismatch",
			cfg:      serverCfg{metaStatus: 200, metaBody: `{"tag_name":"v1.2.0"}`, checksums: strp(strings.Repeat("0", 64) + "  " + assetName + "\n"), asset: archive},
			wantCode: "checksum_mismatch",
		},
		{
			name:     "checksum-missing-entry",
			cfg:      serverCfg{metaStatus: 200, metaBody: `{"tag_name":"v1.2.0"}`, checksums: strp(goodSum + "  xmochi_linux_amd64.tar.gz\n"), asset: archive},
			wantCode: "asset_unavailable",
		},
		{
			name:     "checksum-malformed",
			cfg:      serverCfg{metaStatus: 200, metaBody: `{"tag_name":"v1.2.0"}`, checksums: strp("not-a-checksum\n"), asset: archive},
			wantCode: "checksum_invalid",
		},
		{
			name:     "asset-missing",
			cfg:      serverCfg{metaStatus: 200, metaBody: `{"tag_name":"v1.2.0"}`, checksums: strp(goodSum + "  " + assetName + "\n"), assetStatus: 404},
			wantCode: "asset_unavailable",
		},
		{
			name:     "asset-download-500",
			cfg:      serverCfg{metaStatus: 200, metaBody: `{"tag_name":"v1.2.0"}`, checksums: strp(goodSum + "  " + assetName + "\n"), assetStatus: 500},
			wantCode: "download_failed",
		},
		{
			name:     "invalid-archive",
			cfg:      serverCfg{metaStatus: 200, metaBody: `{"tag_name":"v1.2.0"}`, checksums: strp(badArchiveSum + "  " + assetName + "\n"), asset: badArchive},
			wantCode: "invalid_asset",
		},
		{
			name:     "unsupported-platform-windows",
			cfg:      serverCfg{metaStatus: 200, metaBody: `{"tag_name":"v1.2.0"}`},
			opts:     Options{GOOS: "windows", GOARCH: "amd64"},
			wantCode: "unsupported_platform",
		},
		{
			name:     "unsupported-arch",
			cfg:      serverCfg{metaStatus: 200, metaBody: `{"tag_name":"v9.9.9"}`},
			opts:     Options{GOOS: "darwin", GOARCH: "386"},
			wantCode: "unsupported_platform",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/releases/latest":
					if c.cfg.metaStatus != 0 {
						w.WriteHeader(c.cfg.metaStatus)
					} else {
						w.WriteHeader(200)
					}
					_, _ = w.Write([]byte(c.cfg.metaBody))
				case "/download/v1.2.0/checksums.txt":
					if c.cfg.checksumSt != 0 {
						w.WriteHeader(c.cfg.checksumSt)
						return
					}
					if c.cfg.checksums == nil {
						http.NotFound(w, r)
						return
					}
					_, _ = w.Write([]byte(*c.cfg.checksums))
				case "/download/v1.2.0/" + assetName:
					if c.cfg.assetStatus != 0 {
						w.WriteHeader(c.cfg.assetStatus)
						return
					}
					if c.cfg.asset == nil {
						http.NotFound(w, r)
						return
					}
					_, _ = w.Write(c.cfg.asset)
				case "/download/v9.9.9/checksums.txt", "/download/v9.9.9/" + assetName:
					// The unsupported-arch case must reject before any download.
					t.Errorf("unexpected download request for unsupported platform: %s", r.URL.Path)
					http.NotFound(w, r)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			base := evalTemp(t)
			target := writeTarget(t, filepath.Join(base, "bin"), "xmochi", old, 0o755)
			opts := c.opts
			if opts.CurrentVersion == "" {
				opts.CurrentVersion = "v1.1.0"
			}
			if opts.APIURL == "" {
				opts.APIURL = srv.URL + "/releases/latest"
			}
			if opts.DownloadBaseURL == "" {
				opts.DownloadBaseURL = srv.URL + "/download"
			}
			if opts.GOOS == "" {
				opts.GOOS = "darwin"
			}
			if opts.GOARCH == "" {
				opts.GOARCH = "arm64"
			}
			opts.ExecutablePath = target
			opts.MetadataTimeout = 2 * time.Second
			opts.DownloadTimeout = 2 * time.Second
			out := RunUpdate(opts)
			if out.Result != "failed" || out.Reason != c.wantCode {
				t.Fatalf("outcome=%+v want failed/%s", out, c.wantCode)
			}
			assertTargetUnchanged(t, target, old, 0o755)
		})
	}
}

func TestRunUpdateRejectsUnsupportedHostRuntime(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test assumes Unix rename semantics")
	}
	out := RunUpdate(Options{CurrentVersion: "v1.1.0", GOOS: "freebsd", GOARCH: "amd64"})
	if out.Result != "failed" || out.Reason != "unsupported_platform" {
		t.Fatalf("outcome wrong: %+v", out)
	}
}

func TestReplaceExecutableWindowsBranchSemantics(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("simulated Windows branch is exercised on Unix only")
	}
	base := evalTemp(t)
	old := []byte("old")
	target := writeTarget(t, base, "xmochi.exe", old, 0o755)
	newData := []byte("new")
	warning, err := replaceExecutable(target, newData, "windows")
	if err != nil || warning != "" {
		t.Fatalf("replace failed: warning=%q err=%v", warning, err)
	}
	got, _ := os.ReadFile(target)
	if !bytes.Equal(got, newData) {
		t.Fatalf("target content=%q", got)
	}
	entries, _ := os.ReadDir(base)
	if len(entries) != 1 || entries[0].Name() != "xmochi.exe" {
		t.Fatalf("leftover files after windows-style replace: %v", entries)
	}
}
