package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

const (
	cacheSchemaVersion = 1
	maxCacheBytes      = 64 << 10
)

// AutoCheckConfig controls the best-effort interactive update notification.
type AutoCheckConfig struct {
	CurrentVersion string
	Args           []string
	Interactive    bool
	Getenv         func(string) string
	CacheDir       string
	APIURL         string
	Now            time.Time
	Stderr         io.Writer
	Timeout        time.Duration
}

type updateCheckCache struct {
	Schema        int    `json:"schema"`
	CheckedAt     string `json:"checkedAt"`
	LatestVersion string `json:"latestVersion,omitempty"`
}

var ciEnvNames = []string{
	"CI",
	"GITHUB_ACTIONS",
	"GITLAB_CI",
	"TRAVIS",
	"CIRCLECI",
	"BUILDKITE",
	"JENKINS_URL",
	"TEAMCITY_VERSION",
	"TF_BUILD",
	"APPVEYOR",
	"CODEBUILD_BUILD_ID",
}

func envLookup(getenv func(string) string, key string) string {
	if getenv == nil {
		return os.Getenv(key)
	}
	return getenv(key)
}

func allowlistedCommand(args []string) string {
	for _, a := range args {
		if a == "--json" {
			continue
		}
		return a
	}
	return ""
}

// AutoCheckEligible reports whether the best-effort update notification may
// run. It is disabled for non-interactive sessions, JSON mode, CI, opt-out,
// development/non-semantic versions, and update/help/unknown command paths.
func AutoCheckEligible(currentVersion string, args []string, interactive bool, getenv func(string) string) bool {
	if !interactive {
		return false
	}
	for _, a := range args {
		if a == "--json" {
			return false
		}
	}
	if strings.TrimSpace(envLookup(getenv, EnvNoUpdateCheck)) == "1" {
		return false
	}
	for _, name := range ciEnvNames {
		if strings.TrimSpace(envLookup(getenv, name)) != "" {
			return false
		}
	}
	if _, ok := core.ParseSemver(currentVersion); !ok {
		return false
	}
	cmd := allowlistedCommand(args)
	switch cmd {
	case "init", "check", "baseline", "sonar", "version", "--version", "-version":
		return true
	default:
		return false
	}
}

func readCheckCache(cacheDir string) (time.Time, string, bool) {
	path := filepath.Join(cacheDir, updateCheckCacheFile)
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || isReparseOrSymlink(fi) {
		return time.Time{}, "", false
	}
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, "", false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxCacheBytes+1))
	if err != nil || len(data) > maxCacheBytes {
		return time.Time{}, "", false
	}
	var c updateCheckCache
	if err := json.Unmarshal(data, &c); err != nil || c.Schema != cacheSchemaVersion {
		return time.Time{}, "", false
	}
	t, err := time.Parse(time.RFC3339Nano, c.CheckedAt)
	if err != nil {
		return time.Time{}, "", false
	}
	return t, c.LatestVersion, true
}

func cacheIsFresh(cacheDir string, now time.Time) bool {
	checkedAt, _, ok := readCheckCache(cacheDir)
	if !ok {
		return false
	}
	if checkedAt.After(now.Add(5 * time.Minute)) {
		return false
	}
	return now.Sub(checkedAt) < CheckInterval
}

func writeCheckCache(cacheDir string, now time.Time, latest string) error {
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return err
	}
	fi, err := os.Lstat(cacheDir)
	if err != nil || !fi.IsDir() || isReparseOrSymlink(fi) {
		return fmt.Errorf("invalid cache directory")
	}
	target := filepath.Join(cacheDir, updateCheckCacheFile)
	if fi, err := os.Lstat(target); err == nil {
		if isReparseOrSymlink(fi) || !fi.Mode().IsRegular() {
			return fmt.Errorf("invalid cache target")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	data, err := json.Marshal(updateCheckCache{
		Schema:        cacheSchemaVersion,
		CheckedAt:     now.UTC().Format(time.RFC3339Nano),
		LatestVersion: latest,
	})
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(cacheDir, ".update-check-*")
	if err != nil {
		return err
	}
	path := f.Name()
	cleanup := func(e error) error {
		_ = f.Close()
		_ = os.Remove(path)
		return e
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		return cleanup(err)
	}
	if err := f.Chmod(0o600); err != nil {
		return cleanup(err)
	}
	if err := f.Sync(); err != nil {
		return cleanup(err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	if err := renameReplace(path, target); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

// AutoCheck queries the latest formal Release at most once per 24 hours and
// prints a single reminder to Stderr when a newer semantic version exists.
// Every failure, timeout or cache error is silently ignored.
func AutoCheck(cfg AutoCheckConfig) {
	if !AutoCheckEligible(cfg.CurrentVersion, cfg.Args, cfg.Interactive, cfg.Getenv) {
		return
	}
	current, ok := core.ParseSemver(cfg.CurrentVersion)
	if !ok {
		return
	}
	if cfg.CacheDir == "" {
		return
	}
	now := cfg.Now
	if now.IsZero() {
		now = time.Now()
	}
	unlock, ok := acquireCheckLock(cfg.CacheDir)
	if !ok {
		return
	}
	defer unlock()
	if cacheIsFresh(cfg.CacheDir, now) {
		return
	}
	apiURL := cfg.APIURL
	if apiURL == "" {
		apiURL = DefaultReleaseAPIURL
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = AutoCheckTimeout
	}
	// Persist the check time before any network request so concurrent or
	// subsequent invocations observe the 24-hour window even if this process
	// times out or fails while fetching.
	if err := writeCheckCache(cfg.CacheDir, now, ""); err != nil {
		return
	}
	release, err := fetchLatestRelease(context.Background(), apiURL, timeout)
	latest := ""
	if err == nil {
		latest = release.Tag
	}
	if werr := writeCheckCache(cfg.CacheDir, now, latest); werr != nil {
		return
	}
	if err != nil {
		return
	}
	parsed, ok := core.ParseSemver(release.Tag)
	if !ok {
		return
	}
	if parsed.Compare(current) <= 0 {
		return
	}
	if cfg.Stderr != nil {
		fmt.Fprintf(cfg.Stderr, "xmochi: a newer release %s is available (current %s). Run 'xmochi update' to update.\n", release.Tag, cfg.CurrentVersion)
	}
}
