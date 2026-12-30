package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

const (
	// DefaultReleaseAPIURL returns the latest published formal GitHub Release.
	DefaultReleaseAPIURL = "https://api.github.com/repos/Lixiuxiu559/xMochi/releases/latest"
	// DefaultDownloadBaseURL is the fixed-tag release asset download root.
	DefaultDownloadBaseURL = "https://github.com/Lixiuxiu559/xMochi/releases/download"

	EnvUpdateAPIURL      = "XMOCHI_UPDATE_API_URL"
	EnvDownloadBaseURL   = "XMOCHI_RELEASE_DOWNLOAD_BASE_URL"
	EnvNoUpdateCheck     = "XMOCHI_NO_UPDATE_CHECK"
	CheckInterval        = 24 * time.Hour
	AutoCheckTimeout     = 2 * time.Second
	MetadataTimeout      = 15 * time.Second
	DownloadTimeout      = 60 * time.Second
	maxMetadataBytes     = 1 << 20
	maxChecksumsBytes    = 1 << 20
	maxAssetBytes        = 256 << 20
	maxBinaryBytes       = 256 << 20
	checksumsAssetName   = "checksums.txt"
	updateCheckCacheFile = "update-check.json"
)

// Release is the metadata of the resolved formal GitHub Release.
type Release struct {
	Tag string
}

// Options controls an explicit update. Timestamps and paths are injected so
// tests can run against local release servers and temporary executables.
type Options struct {
	CurrentVersion  string
	APIURL          string
	DownloadBaseURL string
	GOOS            string
	GOARCH          string
	ExecutablePath  string
	MetadataTimeout time.Duration
	DownloadTimeout time.Duration
}

// Outcome is the non-schema result of an explicit update run.
type Outcome struct {
	Result         string // updated, up_to_date, local_newer, failed
	Reason         string // empty on success
	Message        string
	CurrentVersion string
	LatestVersion  string
	Asset          string
	InstalledPath  string
	Checksum       string
	Warning        string
}

type codedError struct {
	code    string
	message string
}

func (e *codedError) Error() string { return e.message }

func failf(code, format string, args ...any) *codedError {
	return &codedError{code: code, message: fmt.Sprintf(format, args...)}
}

func reasonOf(err error) (string, string) {
	var ce *codedError
	if errors.As(err, &ce) {
		return ce.code, ce.message
	}
	return "update_failed", err.Error()
}

// APIURLFromEnv returns the configured release metadata URL override, or the
// public GitHub latest-release API URL by default.
func APIURLFromEnv() string {
	if v := strings.TrimSpace(os.Getenv(EnvUpdateAPIURL)); v != "" {
		return v
	}
	return DefaultReleaseAPIURL
}

// DownloadBaseURLFromEnv returns the configured fixed-tag download base URL
// override, or the public GitHub Releases download root by default.
func DownloadBaseURLFromEnv() string {
	if v := strings.TrimSpace(os.Getenv(EnvDownloadBaseURL)); v != "" {
		return v
	}
	return DefaultDownloadBaseURL
}

// AssetName returns the unified release asset name for a platform. Naming is
// shared with install.sh, install.ps1 and the explicit updater.
func AssetName(goos, goarch string) (string, bool) {
	if goarch != "amd64" && goarch != "arm64" {
		return "", false
	}
	switch goos {
	case "darwin", "linux":
		return "xmochi_" + goos + "_" + goarch + ".tar.gz", true
	case "windows":
		return "xmochi_" + goos + "_" + goarch + ".zip", true
	default:
		return "", false
	}
}

// SupportedRuntime reports the build targets currently produced and tested.
func SupportedRuntime(goos, goarch string) bool {
	return (goos == "darwin" || goos == "linux" || goos == "windows") && (goarch == "amd64" || goarch == "arm64")
}

// ParseChecksums parses checksums.txt lines in "<sha256>  <filename>" (or
// "<sha256> *<filename>") format and rejects malformed or duplicate entries.
func ParseChecksums(data []byte) (map[string]string, error) {
	out := map[string]string{}
	for lineNo, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return nil, fmt.Errorf("line %d: expected checksum and filename", lineNo+1)
		}
		hash := strings.ToLower(fields[0])
		if !isLowerHex64(hash) {
			return nil, fmt.Errorf("line %d: invalid SHA-256 digest", lineNo+1)
		}
		name := strings.TrimPrefix(fields[1], "*")
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\") {
			return nil, fmt.Errorf("line %d: invalid asset filename", lineNo+1)
		}
		if _, dup := out[name]; dup {
			return nil, fmt.Errorf("line %d: duplicate entry for %s", lineNo+1, name)
		}
		out[name] = hash
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("checksums file is empty")
	}
	return out, nil
}

func isLowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func fetchLatestRelease(ctx context.Context, apiURL string, timeout time.Duration) (Release, error) {
	if timeout <= 0 {
		timeout = MetadataTimeout
	}
	u, err := url.Parse(apiURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Release{}, failf("release_fetch_failed", "release metadata URL is invalid")
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, apiURL, nil)
	if err != nil {
		return Release{}, failf("release_fetch_failed", "cannot create release metadata request")
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "xmochi")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(reqCtx.Err(), context.DeadlineExceeded) || os.IsTimeout(err) {
			return Release{}, failf("release_fetch_failed", "release metadata request timed out")
		}
		return Release{}, failf("release_fetch_failed", "release metadata request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return Release{}, failf("no_release", "no published formal GitHub Release is available")
	}
	if resp.StatusCode != http.StatusOK {
		return Release{}, failf("release_fetch_failed", "release metadata request returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMetadataBytes+1))
	if err != nil {
		return Release{}, failf("release_fetch_failed", "failed to read release metadata: %v", err)
	}
	if len(body) > maxMetadataBytes {
		return Release{}, failf("invalid_release", "release metadata response is too large")
	}
	var raw struct {
		TagName    string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return Release{}, failf("invalid_release", "release metadata is not valid JSON")
	}
	if raw.Draft || raw.Prerelease {
		return Release{}, failf("no_release", "no published formal GitHub Release is available (latest entry is draft or prerelease)")
	}
	tag := raw.TagName
	if tag == "" || strings.TrimSpace(tag) != tag {
		return Release{}, failf("invalid_release", "release metadata has no valid tag_name")
	}
	if _, ok := core.ParseSemver(tag); !ok {
		return Release{}, failf("invalid_release", "release tag %q is not a semantic version", tag)
	}
	return Release{Tag: tag}, nil
}

var errAssetNotFound = errors.New("release asset not found")

func downloadURL(ctx context.Context, client *http.Client, rawURL string, limit int64) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("invalid download URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "xmochi")
	req.Header.Set("Accept", "application/octet-stream")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, errAssetNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response exceeds size limit")
	}
	return data, nil
}

func fetchVerifiedBinary(ctx context.Context, client *http.Client, downloadBase, tag, assetName string, maxAsset int64) ([]byte, string, error) {
	base := strings.TrimRight(downloadBase, "/")
	if base == "" {
		base = DefaultDownloadBaseURL
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, "", failf("download_failed", "release download base URL is invalid")
	}
	tagPath := url.PathEscape(tag)
	checksumURL := base + "/" + tagPath + "/" + checksumsAssetName
	checksumData, err := downloadURL(ctx, client, checksumURL, maxChecksumsBytes)
	if err != nil {
		if errors.Is(err, errAssetNotFound) {
			return nil, "", failf("asset_unavailable", "release %s does not provide checksums.txt", tag)
		}
		return nil, "", failf("download_failed", "failed to download checksums.txt for %s: %v", tag, err)
	}
	sums, err := ParseChecksums(checksumData)
	if err != nil {
		return nil, "", failf("checksum_invalid", "checksums.txt is invalid: %v", err)
	}
	expected, ok := sums[assetName]
	if !ok {
		return nil, "", failf("asset_unavailable", "release %s has no asset matching %s", tag, assetName)
	}
	assetURL := base + "/" + tagPath + "/" + assetName
	assetData, err := downloadURL(ctx, client, assetURL, maxAsset)
	if err != nil {
		if errors.Is(err, errAssetNotFound) {
			return nil, "", failf("asset_unavailable", "release %s does not provide asset %s", tag, assetName)
		}
		return nil, "", failf("download_failed", "failed to download asset %s: %v", assetName, err)
	}
	actual := sha256Hex(assetData)
	if actual != expected {
		return nil, "", failf("checksum_mismatch", "SHA-256 mismatch for %s (expected %s, got %s)", assetName, expected, actual)
	}
	binary, err := extractBinary(assetName, assetData)
	if err != nil {
		return nil, "", failf("invalid_asset", "asset %s is not a valid release archive: %v", assetName, err)
	}
	return binary, actual, nil
}

func cleanArchiveEntry(name string) (string, bool) {
	if name == "" || strings.ContainsRune(name, 0) {
		return "", false
	}
	if name == "." || name == "./" {
		return ".", true
	}
	trimmed := strings.TrimPrefix(name, "./")
	if trimmed == "" || strings.HasPrefix(trimmed, "/") || strings.Contains(trimmed, "\\") {
		return "", false
	}
	for _, part := range strings.Split(trimmed, "/") {
		if part == "" || part == "." || part == ".." {
			return "", false
		}
	}
	return trimmed, true
}

func extractBinary(assetName string, archive []byte) ([]byte, error) {
	switch {
	case strings.HasSuffix(assetName, ".tar.gz"):
		return extractTarGzip(assetName, archive)
	case strings.HasSuffix(assetName, ".zip"):
		return extractZip(assetName, archive)
	default:
		return nil, fmt.Errorf("unsupported archive format")
	}
}

func extractTarGzip(assetName string, archive []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("invalid gzip stream")
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var out []byte
	found := false
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("invalid tar archive")
		}
		name, ok := cleanArchiveEntry(hdr.Name)
		if !ok {
			return nil, fmt.Errorf("unsafe archive entry")
		}
		if name != assetBinaryNameForAsset(assetName) {
			continue
		}
		if found {
			return nil, fmt.Errorf("archive contains duplicate executable")
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			return nil, fmt.Errorf("archive executable is not a regular file")
		}
		data, err := io.ReadAll(io.LimitReader(tr, maxBinaryBytes+1))
		if err != nil {
			return nil, fmt.Errorf("cannot read archive executable")
		}
		if len(data) == 0 || int64(len(data)) > maxBinaryBytes {
			return nil, fmt.Errorf("archive executable has invalid size")
		}
		out = data
		found = true
	}
	if !found {
		return nil, fmt.Errorf("archive does not contain the expected executable")
	}
	return out, nil
}

func extractZip(assetName string, archive []byte) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, fmt.Errorf("invalid zip archive")
	}
	var out []byte
	found := false
	for _, f := range zr.File {
		name, ok := cleanArchiveEntry(f.Name)
		if !ok {
			return nil, fmt.Errorf("unsafe archive entry")
		}
		if name != assetBinaryNameForAsset(assetName) {
			continue
		}
		if found {
			return nil, fmt.Errorf("archive contains duplicate executable")
		}
		if f.FileInfo().IsDir() || f.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("archive executable is not a regular file")
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("cannot open archive executable")
		}
		data, rerr := io.ReadAll(io.LimitReader(rc, maxBinaryBytes+1))
		cerr := rc.Close()
		if rerr != nil || cerr != nil {
			return nil, fmt.Errorf("cannot read archive executable")
		}
		if len(data) == 0 || int64(len(data)) > maxBinaryBytes {
			return nil, fmt.Errorf("archive executable has invalid size")
		}
		out = data
		found = true
	}
	if !found {
		return nil, fmt.Errorf("archive does not contain the expected executable")
	}
	return out, nil
}

func assetBinaryNameForAsset(assetName string) string {
	if strings.HasSuffix(assetName, ".zip") {
		return "xmochi.exe"
	}
	return "xmochi"
}

func resolveExecutablePath(explicit string) (string, error) {
	if explicit == "" {
		p, err := os.Executable()
		if err != nil {
			return "", fmt.Errorf("cannot locate current executable: %w", err)
		}
		explicit = p
	}
	abs, err := filepath.Abs(explicit)
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	fi, err := os.Lstat(abs)
	if err != nil {
		return "", fmt.Errorf("cannot inspect current executable: %w", err)
	}
	if !fi.Mode().IsRegular() || isReparseOrSymlink(fi) {
		return "", fmt.Errorf("current executable is not a regular file")
	}
	if !hasExecutableMode(fi) {
		return "", fmt.Errorf("current executable has no execute permission")
	}
	return abs, nil
}

func sha256File(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func verifyFileContent(path string, data []byte) error {
	got, n, err := sha256File(path)
	if err != nil {
		return err
	}
	want := sha256Hex(data)
	if n != int64(len(data)) || got != want {
		return fmt.Errorf("installed file digest does not match downloaded binary")
	}
	return nil
}

func writeStagedFile(dir, pattern string, data []byte, mode os.FileMode) (string, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	path := f.Name()
	cleanup := func(e error) (string, error) {
		_ = f.Close()
		_ = os.Remove(path)
		return "", e
	}
	if _, err := f.Write(data); err != nil {
		return cleanup(err)
	}
	if err := f.Chmod(mode); err != nil {
		return cleanup(err)
	}
	if err := f.Sync(); err != nil {
		return cleanup(err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	if err := verifyFileContent(path, data); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

func copyStagedFile(dir, pattern, src string, mode os.FileMode) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	path := f.Name()
	cleanup := func(e error) (string, error) {
		_ = f.Close()
		_ = os.Remove(path)
		return "", e
	}
	if _, err := io.Copy(f, in); err != nil {
		return cleanup(err)
	}
	if err := f.Chmod(mode); err != nil {
		return cleanup(err)
	}
	if err := f.Sync(); err != nil {
		return cleanup(err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

type updateOps struct {
	lstat        func(string) (os.FileInfo, error)
	rename       func(string, string) error
	remove       func(string) error
	removeBackup func(string) error
	lookPath     func(string) (string, error)
}

func defaultUpdateOps() updateOps {
	return updateOps{
		lstat:        os.Lstat,
		rename:       renameReplace,
		remove:       os.Remove,
		removeBackup: removeBackup,
		lookPath:     exec.LookPath,
	}
}

type pathKind int

const (
	pathMissing pathKind = iota
	pathRegular
	pathDirectory
	pathNonRegular
	pathUnknown
)

func inspectPath(path string, lstat func(string) (os.FileInfo, error)) (pathKind, error) {
	fi, err := lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return pathMissing, err
		}
		return pathUnknown, err
	}
	if fi == nil {
		return pathUnknown, fmt.Errorf("missing file info")
	}
	if fi.IsDir() {
		return pathDirectory, nil
	}
	if fi.Mode().IsRegular() && !isReparseOrSymlink(fi) {
		return pathRegular, nil
	}
	return pathNonRegular, nil
}

func absolutePath(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}

func posixShellQuote(arg string) string {
	return "'" + strings.ReplaceAll(arg, "'", "'\\''") + "'"
}

func safeRestoreCommand(backupPath, targetPath string) string {
	script := `if (@ARGV != 2) { die "xmochi: recovery requires backup and target paths\n"; } my ($src, $dst) = @ARGV; rename($src, $dst) or die "xmochi: restore rename failed: $!\n";`
	return fmt.Sprintf("perl -e %s -- %s %s", posixShellQuote(script), posixShellQuote(backupPath), posixShellQuote(targetPath))
}

func restorePreviousExecutable(target, backupPath, cause string, ops updateOps) error {
	rerr := ops.rename(backupPath, target)
	if rerr == nil {
		return fmt.Errorf("%s (previous binary restored)", cause)
	}
	backupAbs := absolutePath(backupPath)
	targetAbs := absolutePath(target)
	backupKind, backupErr := inspectPath(backupPath, ops.lstat)
	targetKind, targetErr := inspectPath(target, ops.lstat)
	msg := fmt.Sprintf("%s; rollback failed: %v", cause, rerr)
	switch backupKind {
	case pathRegular:
		msg += "; previous binary kept at " + backupAbs
		switch targetKind {
		case pathRegular, pathMissing:
			lookPath := ops.lookPath
			if lookPath == nil {
				lookPath = exec.LookPath
			}
			if _, lerr := lookPath("perl"); lerr == nil {
				msg += "; restore manually: " + safeRestoreCommand(backupAbs, targetAbs)
			} else {
				msg += fmt.Sprintf("; optional recovery tool \"perl\" is not available in PATH (%v); inspect the backup and target paths and restore the backup to the target path manually with an exact single-target rename (do not move it into a directory)", lerr)
			}
		case pathDirectory:
			msg += fmt.Sprintf("; target %s is a directory; inspect the target and backup paths and resolve the directory conflict before restoring the backup manually", targetAbs)
		case pathUnknown:
			msg += fmt.Sprintf("; target %s state could not be confirmed (%v); inspect the target and backup paths before restoring the backup manually", targetAbs, targetErr)
		default:
			msg += fmt.Sprintf("; target %s is not a regular file; inspect the target and backup paths and resolve the target conflict before restoring the backup manually", targetAbs)
		}
	case pathMissing:
		msg += fmt.Sprintf("; previous binary backup is missing at %s; no restore copy from this update is available", backupAbs)
	case pathUnknown:
		msg += fmt.Sprintf("; previous binary backup state could not be confirmed at %s (%v); inspect the backup and target paths before restoring", backupAbs, backupErr)
	default:
		msg += fmt.Sprintf("; previous binary backup at %s is not a regular file; inspect the backup and target paths before restoring", backupAbs)
	}
	return errors.New(msg)
}

func backupCleanupWarning(backupPath string, removeErr error, ops updateOps) string {
	backupAbs := absolutePath(backupPath)
	kind, inspectErr := inspectPath(backupPath, ops.lstat)
	switch kind {
	case pathMissing:
		return ""
	case pathUnknown:
		return fmt.Sprintf("previous executable backup cleanup state is unknown: cannot confirm whether the file was removed at %s (remove error: %v; inspect error: %v); inspect this path manually", backupAbs, removeErr, inspectErr)
	default:
		return "previous executable backup could not be removed: " + backupAbs
	}
}

func replaceExecutable(target string, data []byte, goos string) (string, error) {
	return replaceExecutableWithOps(target, data, goos, defaultUpdateOps())
}

func replaceExecutableWithOps(target string, data []byte, goos string, ops updateOps) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("refusing to install an empty binary")
	}
	fi, err := ops.lstat(target)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() || isReparseOrSymlink(fi) {
		return "", fmt.Errorf("target executable is not a regular file")
	}
	oldMode := fi.Mode().Perm()
	if !hasExecutableMode(fi) {
		return "", fmt.Errorf("target executable has no execute permission")
	}
	dir := filepath.Dir(target)
	tmpPath, err := writeStagedFile(dir, ".xmochi-update-*", data, oldMode)
	if err != nil {
		return "", fmt.Errorf("stage new executable: %w", err)
	}
	defer os.Remove(tmpPath)

	if goos == "windows" {
		return replaceExecutableWindows(target, tmpPath, data)
	}

	backupPath, err := copyStagedFile(dir, ".xmochi-old-*", target, oldMode)
	if err != nil {
		return "", fmt.Errorf("backup current executable: %w", err)
	}
	if err := ops.rename(tmpPath, target); err != nil {
		if rerr := ops.remove(backupPath); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			return "", fmt.Errorf("replace executable: %v; cannot remove unused backup %s: %v", err, absolutePath(backupPath), rerr)
		}
		return "", fmt.Errorf("replace executable: %w", err)
	}
	if err := verifyFileContent(target, data); err != nil {
		return "", restorePreviousExecutable(target, backupPath, fmt.Sprintf("verify installed executable: %v", err), ops)
	}
	nfi, err := ops.lstat(target)
	if err != nil {
		return "", restorePreviousExecutable(target, backupPath, fmt.Sprintf("cannot verify installed executable metadata: %v", err), ops)
	}
	if !executableModeMatches(nfi, oldMode) {
		return "", restorePreviousExecutable(target, backupPath, "installed executable permissions changed", ops)
	}
	warning := ""
	if err := ops.removeBackup(backupPath); err != nil {
		warning = backupCleanupWarning(backupPath, err, ops)
	}
	return warning, nil
}

func replaceExecutableWindows(target, tmpPath string, data []byte) (string, error) {
	dir := filepath.Dir(target)
	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	oldPath := filepath.Join(dir, ".xmochi-old-"+hex.EncodeToString(rnd[:])+filepath.Ext(target))
	if err := renameReplace(target, oldPath); err != nil {
		return "", fmt.Errorf("cannot move running executable aside: %w", err)
	}
	rollback := func(cause error, prefix string) (string, error) {
		_ = os.Remove(target)
		if rerr := renameReplace(oldPath, target); rerr != nil {
			return "", fmt.Errorf("%s: %v; rollback failed: %v (previous binary at %s)", prefix, cause, rerr, oldPath)
		}
		return "", fmt.Errorf("%s: %w (previous binary restored)", prefix, cause)
	}
	if err := renameReplace(tmpPath, target); err != nil {
		return rollback(err, "replace executable")
	}
	if err := verifyFileContent(target, data); err != nil {
		return rollback(err, "verify installed executable")
	}
	nfi, err := os.Lstat(target)
	if err != nil {
		return rollback(err, "cannot verify installed executable metadata")
	}
	if nfi == nil || !nfi.Mode().IsRegular() || isReparseOrSymlink(nfi) {
		return rollback(fmt.Errorf("installed executable is not a regular file"), "verify installed executable")
	}
	warning := ""
	if err := removeBackup(oldPath); err != nil {
		warning = "previous executable could not be removed yet; it is pending cleanup at " + oldPath
	}
	return warning, nil
}

// RunUpdate performs an explicit update from the latest formal GitHub Release
// and atomically replaces the currently running executable path when a newer
// semantic version is available.
func RunUpdate(opts Options) Outcome {
	return runUpdateWithOps(opts, defaultUpdateOps())
}

func runUpdateWithOps(opts Options, ops updateOps) Outcome {
	curRaw := opts.CurrentVersion
	if curRaw == "" {
		curRaw = core.Version
	}
	out := Outcome{CurrentVersion: curRaw, Result: "failed"}
	current, ok := core.ParseSemver(curRaw)
	if !ok {
		out.Reason = "incomparable_version"
		out.Message = fmt.Sprintf("version %q is a development or non-semantic version and cannot be compared; install a release build or inject a semantic version at build time", curRaw)
		return out
	}
	goos, goarch := opts.GOOS, opts.GOARCH
	if goos == "" {
		goos = runtime.GOOS
	}
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	if !SupportedRuntime(goos, goarch) {
		out.Reason = "unsupported_platform"
		out.Message = fmt.Sprintf("platform %s/%s is not a supported xMochi build target (supported: darwin/linux/windows on amd64/arm64)", goos, goarch)
		return out
	}
	assetName, ok := AssetName(goos, goarch)
	if !ok {
		out.Reason = "unsupported_platform"
		out.Message = fmt.Sprintf("platform %s/%s has no release asset naming", goos, goarch)
		return out
	}
	out.Asset = assetName
	apiURL := opts.APIURL
	if apiURL == "" {
		apiURL = DefaultReleaseAPIURL
	}
	metaTimeout := opts.MetadataTimeout
	if metaTimeout <= 0 {
		metaTimeout = MetadataTimeout
	}
	release, err := fetchLatestRelease(context.Background(), apiURL, metaTimeout)
	if err != nil {
		out.Reason, out.Message = reasonOf(err)
		return out
	}
	out.LatestVersion = release.Tag
	latest, ok := core.ParseSemver(release.Tag)
	if !ok {
		out.Reason = "invalid_release"
		out.Message = fmt.Sprintf("release tag %q is not a semantic version", release.Tag)
		return out
	}
	switch cmp := current.Compare(latest); {
	case cmp == 0:
		out.Result = "up_to_date"
		out.Message = fmt.Sprintf("xmochi %s is already up to date (latest release %s)", curRaw, release.Tag)
		return out
	case cmp > 0:
		out.Result = "local_newer"
		out.Message = fmt.Sprintf("local version %s is newer than latest release %s; no downgrade performed", curRaw, release.Tag)
		return out
	}
	target, err := resolveExecutablePath(opts.ExecutablePath)
	if err != nil {
		out.Reason = "update_failed"
		out.Message = err.Error()
		return out
	}
	dlTimeout := opts.DownloadTimeout
	if dlTimeout <= 0 {
		dlTimeout = DownloadTimeout
	}
	client := &http.Client{Timeout: dlTimeout}
	downloadBase := opts.DownloadBaseURL
	if downloadBase == "" {
		downloadBase = DefaultDownloadBaseURL
	}
	binary, assetHash, err := fetchVerifiedBinary(context.Background(), client, downloadBase, release.Tag, assetName, maxAssetBytes)
	if err != nil {
		out.Reason, out.Message = reasonOf(err)
		return out
	}
	warning, err := replaceExecutableWithOps(target, binary, goos, ops)
	if err != nil {
		out.Reason = "replace_failed"
		out.Message = err.Error()
		return out
	}
	out.Result = "updated"
	out.Reason = ""
	out.InstalledPath = target
	out.Checksum = assetHash
	out.Warning = warning
	out.Message = fmt.Sprintf("updated xmochi from %s to %s at %s", curRaw, release.Tag, target)
	return out
}
