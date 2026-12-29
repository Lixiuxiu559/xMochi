package update

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testGetenv(vals map[string]string) func(string) string {
	return func(k string) string { return vals[k] }
}

func TestAutoCheckEligible(t *testing.T) {
	cases := []struct {
		name        string
		version     string
		args        []string
		interactive bool
		env         map[string]string
		want        bool
	}{
		{"normal-version", "v1.0.0", []string{"version"}, true, map[string]string{}, true},
		{"normal-check", "v1.0.0", []string{"check", "--full"}, true, nil, true},
		{"json-before", "v1.0.0", []string{"--json", "version"}, true, nil, false},
		{"json-after", "v1.0.0", []string{"version", "--json"}, true, nil, false},
		{"non-interactive", "v1.0.0", []string{"version"}, false, nil, false},
		{"dev-build", "dev", []string{"version"}, true, nil, false},
		{"invalid-version", "v1.2", []string{"version"}, true, nil, false},
		{"ci-env", "v1.0.0", []string{"version"}, true, map[string]string{"CI": "1"}, false},
		{"github-actions", "v1.0.0", []string{"version"}, true, map[string]string{"GITHUB_ACTIONS": "true"}, false},
		{"gitlab-ci", "v1.0.0", []string{"version"}, true, map[string]string{"GITLAB_CI": "true"}, false},
		{"opt-out", "v1.0.0", []string{"version"}, true, map[string]string{EnvNoUpdateCheck: "1"}, false},
		{"update-command", "v1.0.0", []string{"update"}, true, nil, false},
		{"help-command", "v1.0.0", []string{"help"}, true, nil, false},
		{"help-flag", "v1.0.0", []string{"--help"}, true, nil, false},
		{"unknown-command", "v1.0.0", []string{"bogus"}, true, nil, false},
		{"no-command", "v1.0.0", nil, true, nil, false},
	}
	for _, c := range cases {
		if got := AutoCheckEligible(c.version, c.args, c.interactive, testGetenv(c.env)); got != c.want {
			t.Fatalf("%s: eligible=%v want %v", c.name, got, c.want)
		}
	}
}

func TestAutoCheckPromptCacheAnd24HourLimit(t *testing.T) {
	var hits int32
	tag := "v1.2.0"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		switch r.URL.Path {
		case "/releases/latest":
			fmt.Fprintf(w, `{"tag_name":%q,"draft":false,"prerelease":false}`, tag)
		case "/download/v1.2.0/checksums.txt":
			t.Errorf("auto check must not download assets")
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	base := evalTemp(t)
	cacheDir := filepath.Join(base, "cache", "xmochi")
	var stderr bytes.Buffer
	t0 := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	cfg := AutoCheckConfig{
		CurrentVersion: "v1.1.0", Args: []string{"version"}, Interactive: true,
		Getenv: testGetenv(map[string]string{}), CacheDir: cacheDir,
		APIURL: srv.URL + "/releases/latest", Now: t0, Stderr: &stderr, Timeout: 2 * time.Second,
	}
	AutoCheck(cfg)
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("first check hits=%d", hits)
	}
	if !strings.Contains(stderr.String(), "v1.2.0") || !strings.Contains(stderr.String(), "xmochi update") {
		t.Fatalf("update hint missing from stderr: %q", stderr.String())
	}
	cachePath := filepath.Join(cacheDir, updateCheckCacheFile)
	raw, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatalf("cache not written: %v", err)
	}
	var cached map[string]any
	if err := json.Unmarshal(raw, &cached); err != nil {
		t.Fatalf("cache not valid JSON: %v", err)
	}
	if strings.Contains(string(raw), base) || cached["latestVersion"] != "v1.2.0" {
		t.Fatalf("cache contains unexpected data: %s", raw)
	}
	if fi, _ := os.Lstat(cachePath); fi == nil || !fi.Mode().IsRegular() {
		t.Fatalf("cache file missing: %v", fi)
	}
	assertPrivatePathMode(t, cachePath, 0o600)

	// Within 24 hours: no request and no repeated reminder.
	stderr.Reset()
	cfg.Now = t0.Add(23*time.Hour + 59*time.Minute)
	AutoCheck(cfg)
	if atomic.LoadInt32(&hits) != 1 || stderr.Len() != 0 {
		t.Fatalf("cache window not respected: hits=%d stderr=%q", hits, stderr.String())
	}

	// After 24 hours: query again with updated release.
	tag = "v1.3.0"
	cfg.Now = t0.Add(24*time.Hour + time.Minute)
	AutoCheck(cfg)
	if atomic.LoadInt32(&hits) != 2 || !strings.Contains(stderr.String(), "v1.3.0") {
		t.Fatalf("second check wrong: hits=%d stderr=%q", hits, stderr.String())
	}
}

func TestAutoCheckSilentFailureAndCaching(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(500)
	}))
	defer srv.Close()
	base := evalTemp(t)
	cacheDir := filepath.Join(base, "cache")
	var stderr bytes.Buffer
	t0 := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	cfg := AutoCheckConfig{
		CurrentVersion: "v1.1.0", Args: []string{"check"}, Interactive: true,
		Getenv: testGetenv(nil), CacheDir: cacheDir, APIURL: srv.URL,
		Now: t0, Stderr: &stderr, Timeout: time.Second,
	}
	AutoCheck(cfg)
	if atomic.LoadInt32(&hits) != 1 || stderr.Len() != 0 {
		t.Fatalf("failure not silent or not queried: hits=%d stderr=%q", hits, stderr.String())
	}
	cfg.Now = t0.Add(time.Hour)
	AutoCheck(cfg)
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("failure timestamp not cached: hits=%d", hits)
	}
	// Cache remains valid JSON without latestVersion.
	raw, err := os.ReadFile(filepath.Join(cacheDir, updateCheckCacheFile))
	if err != nil || !json.Valid(raw) {
		t.Fatalf("failure cache invalid: %v %s", err, raw)
	}
	cfg.Now = t0.Add(25 * time.Hour)
	AutoCheck(cfg)
	if atomic.LoadInt32(&hits) != 2 {
		t.Fatalf("expired cache should query again: hits=%d", hits)
	}
}

func TestAutoCheckNoQueryPaths(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		_, _ = w.Write([]byte(`{"tag_name":"v9.9.9"}`))
	}))
	defer srv.Close()
	cases := []struct {
		name        string
		version     string
		args        []string
		interactive bool
		env         map[string]string
	}{
		{"non-interactive", "v1.0.0", []string{"version"}, false, nil},
		{"json", "v1.0.0", []string{"--json", "version"}, true, nil},
		{"ci", "v1.0.0", []string{"version"}, true, map[string]string{"CI": "true"}},
		{"opt-out", "v1.0.0", []string{"version"}, true, map[string]string{EnvNoUpdateCheck: "1"}},
		{"dev-build", "dev", []string{"version"}, true, nil},
		{"update", "v1.0.0", []string{"update"}, true, nil},
		{"help", "v1.0.0", []string{"--help"}, true, nil},
		{"unknown", "v1.0.0", []string{"nope"}, true, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cacheDir := filepath.Join(evalTemp(t), "cache")
			var stderr bytes.Buffer
			AutoCheck(AutoCheckConfig{
				CurrentVersion: c.version, Args: c.args, Interactive: c.interactive,
				Getenv: testGetenv(c.env), CacheDir: cacheDir, APIURL: srv.URL,
				Now: time.Now(), Stderr: &stderr, Timeout: time.Second,
			})
			if atomic.LoadInt32(&hits) != 0 || stderr.Len() != 0 {
				t.Fatalf("disabled path queried or printed: hits=%d stderr=%q", hits, stderr.String())
			}
			if _, err := os.Stat(cacheDir); !os.IsNotExist(err) {
				t.Fatalf("disabled path created cache dir: %v", err)
			}
		})
	}
}

func TestAutoCheckEqualOrOlderReleaseNoPrompt(t *testing.T) {
	for _, current := range []string{"v1.2.0", "v1.3.0"} {
		var hits int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&hits, 1)
			_, _ = w.Write([]byte(`{"tag_name":"v1.2.0","draft":false,"prerelease":false}`))
		}))
		cacheDir := filepath.Join(evalTemp(t), "cache")
		var stderr bytes.Buffer
		AutoCheck(AutoCheckConfig{
			CurrentVersion: current, Args: []string{"version"}, Interactive: true,
			Getenv: testGetenv(nil), CacheDir: cacheDir, APIURL: srv.URL,
			Now: time.Now(), Stderr: &stderr, Timeout: time.Second,
		})
		srv.Close()
		if atomic.LoadInt32(&hits) != 1 || stderr.Len() != 0 {
			t.Fatalf("current=%s hits=%d stderr=%q", current, hits, stderr.String())
		}
	}
}

func TestAutoCheckCorruptCacheFallsBackToQuery(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		_, _ = w.Write([]byte(`{"tag_name":"v1.2.0"}`))
	}))
	defer srv.Close()
	base := evalTemp(t)
	cacheDir := filepath.Join(base, "cache")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, updateCheckCacheFile), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	AutoCheck(AutoCheckConfig{
		CurrentVersion: "v1.1.0", Args: []string{"version"}, Interactive: true,
		Getenv: testGetenv(nil), CacheDir: cacheDir, APIURL: srv.URL,
		Now: time.Now(), Stderr: &stderr, Timeout: time.Second,
	})
	if atomic.LoadInt32(&hits) != 1 || !strings.Contains(stderr.String(), "v1.2.0") {
		t.Fatalf("corrupt cache did not trigger query/prompt: hits=%d stderr=%q", hits, stderr.String())
	}
}

func TestAutoCheckLockContentionSilentAndRetryAfterRelease(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		_, _ = w.Write([]byte(`{"tag_name":"v1.2.0","draft":false,"prerelease":false}`))
	}))
	defer srv.Close()
	base := evalTemp(t)
	cacheDir := filepath.Join(base, "cache")
	t0 := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	var stderr bytes.Buffer
	cfg := AutoCheckConfig{
		CurrentVersion: "v1.1.0", Args: []string{"version"}, Interactive: true,
		Getenv: testGetenv(nil), CacheDir: cacheDir, APIURL: srv.URL,
		Now: t0, Stderr: &stderr, Timeout: time.Second,
	}
	unlock, ok := acquireCheckLock(cacheDir)
	if !ok {
		t.Fatal("could not acquire test lock")
	}
	AutoCheck(cfg)
	if atomic.LoadInt32(&hits) != 0 || stderr.Len() != 0 {
		t.Fatalf("lock contention must be silent: hits=%d stderr=%q", hits, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(cacheDir, updateCheckCacheFile)); !os.IsNotExist(err) {
		t.Fatalf("lock contention must not create cache: %v", err)
	}
	unlock()
	// After release, the same invocation succeeds normally.
	AutoCheck(cfg)
	if atomic.LoadInt32(&hits) != 1 || !strings.Contains(stderr.String(), "v1.2.0") {
		t.Fatalf("after lock release expected one query and reminder: hits=%d stderr=%q", hits, stderr.String())
	}
}

func TestAutoCheckFreshCacheAfterLockAndPrivateModes(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		_, _ = w.Write([]byte(`{"tag_name":"v9.9.9","draft":false,"prerelease":false}`))
	}))
	defer srv.Close()
	base := evalTemp(t)
	cacheDir := filepath.Join(base, "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	if err := writeCheckCache(cacheDir, t0, "v1.2.0"); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	AutoCheck(AutoCheckConfig{
		CurrentVersion: "v1.1.0", Args: []string{"version"}, Interactive: true,
		Getenv: testGetenv(nil), CacheDir: cacheDir, APIURL: srv.URL,
		Now: t0.Add(time.Hour), Stderr: &stderr, Timeout: time.Second,
	})
	if atomic.LoadInt32(&hits) != 0 || stderr.Len() != 0 {
		t.Fatalf("fresh cache after lock must skip request/prompt: hits=%d stderr=%q", hits, stderr.String())
	}
	fi, err := os.Lstat(cacheDir)
	if err != nil || !fi.IsDir() {
		t.Fatalf("cache dir missing: %v %v", fi, err)
	}
	assertPrivatePathMode(t, cacheDir, 0o700)
	lfi, err := os.Lstat(filepath.Join(cacheDir, checkLockFileName))
	if err != nil || !lfi.Mode().IsRegular() {
		t.Fatalf("lock file must be regular: %v %v", lfi, err)
	}
	assertPrivatePathMode(t, filepath.Join(cacheDir, checkLockFileName), 0o600)
}

func TestAutoCheckRecordsCheckTimeBeforeRequest(t *testing.T) {
	base := evalTemp(t)
	cacheDir := filepath.Join(base, "cache")
	t0 := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	if err := writeCheckCache(cacheDir, t0.Add(-48*time.Hour), "v1.0.0"); err != nil {
		t.Fatal(err)
	}
	type seenCache struct {
		checkedAt time.Time
		latest    string
		ok        bool
	}
	seenCh := make(chan seenCache, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checked, latest, ok := readCheckCache(cacheDir)
		seenCh <- seenCache{checkedAt: checked, latest: latest, ok: ok}
		_, _ = w.Write([]byte(`{"tag_name":"v1.2.0","draft":false,"prerelease":false}`))
	}))
	defer srv.Close()
	var stderr bytes.Buffer
	AutoCheck(AutoCheckConfig{
		CurrentVersion: "v1.1.0", Args: []string{"version"}, Interactive: true,
		Getenv: testGetenv(nil), CacheDir: cacheDir, APIURL: srv.URL,
		Now: t0, Stderr: &stderr, Timeout: time.Second,
	})
	seen := <-seenCh
	if !seen.ok || !seen.checkedAt.Equal(t0) || seen.latest != "" {
		t.Fatalf("cache must be persisted with current check time before request: %+v", seen)
	}
	finalAt, finalLatest, ok := readCheckCache(cacheDir)
	if !ok || !finalAt.Equal(t0) || finalLatest != "v1.2.0" {
		t.Fatalf("final cache wrong: %v %q %v", finalAt, finalLatest, ok)
	}
	if !strings.Contains(stderr.String(), "v1.2.0") {
		t.Fatalf("expected newer release reminder, got %q", stderr.String())
	}
}

func TestAutoCheckCacheFailuresAreSilent(t *testing.T) {
	t.Run("cache-parent-is-regular-file", func(t *testing.T) {
		base := evalTemp(t)
		blocker := filepath.Join(base, "blocker")
		if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		cacheDir := filepath.Join(blocker, "xmochi")
		var hits int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&hits, 1)
			_, _ = w.Write([]byte(`{"tag_name":"v9.9.9"}`))
		}))
		defer srv.Close()
		var stderr bytes.Buffer
		AutoCheck(AutoCheckConfig{
			CurrentVersion: "v1.1.0", Args: []string{"version"}, Interactive: true,
			Getenv: testGetenv(nil), CacheDir: cacheDir, APIURL: srv.URL,
			Now: time.Now(), Stderr: &stderr, Timeout: time.Second,
		})
		if atomic.LoadInt32(&hits) != 0 || stderr.Len() != 0 {
			t.Fatalf("blocked cache parent must skip query/prompt: hits=%d stderr=%q", hits, stderr.String())
		}
	})

	t.Run("lock-path-is-directory", func(t *testing.T) {
		base := evalTemp(t)
		cacheDir := filepath.Join(base, "cache")
		if err := os.MkdirAll(filepath.Join(cacheDir, checkLockFileName), 0o700); err != nil {
			t.Fatal(err)
		}
		var hits int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&hits, 1)
			_, _ = w.Write([]byte(`{"tag_name":"v9.9.9"}`))
		}))
		defer srv.Close()
		var stderr bytes.Buffer
		AutoCheck(AutoCheckConfig{
			CurrentVersion: "v1.1.0", Args: []string{"version"}, Interactive: true,
			Getenv: testGetenv(nil), CacheDir: cacheDir, APIURL: srv.URL,
			Now: time.Now(), Stderr: &stderr, Timeout: time.Second,
		})
		if atomic.LoadInt32(&hits) != 0 || stderr.Len() != 0 {
			t.Fatalf("blocked lock path must skip query/prompt: hits=%d stderr=%q", hits, stderr.String())
		}
	})

	t.Run("cache-file-is-directory", func(t *testing.T) {
		base := evalTemp(t)
		cacheDir := filepath.Join(base, "cache")
		if err := os.MkdirAll(filepath.Join(cacheDir, updateCheckCacheFile), 0o700); err != nil {
			t.Fatal(err)
		}
		var hits int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&hits, 1)
			_, _ = w.Write([]byte(`{"tag_name":"v9.9.9"}`))
		}))
		defer srv.Close()
		var stderr bytes.Buffer
		AutoCheck(AutoCheckConfig{
			CurrentVersion: "v1.1.0", Args: []string{"version"}, Interactive: true,
			Getenv: testGetenv(nil), CacheDir: cacheDir, APIURL: srv.URL,
			Now: time.Now(), Stderr: &stderr, Timeout: time.Second,
		})
		if atomic.LoadInt32(&hits) != 0 || stderr.Len() != 0 {
			t.Fatalf("cache write failure before request must skip query/prompt: hits=%d stderr=%q", hits, stderr.String())
		}
		unlock, ok := acquireCheckLock(cacheDir)
		if !ok {
			t.Fatal("lock was not released after cache write failure")
		}
		unlock()
		entries, _ := os.ReadDir(cacheDir)
		for _, ent := range entries {
			if strings.HasPrefix(ent.Name(), ".update-check-") {
				t.Fatalf("staging temp left behind: %s", ent.Name())
			}
		}
	})

	t.Run("post-request-cache-write-failure-suppresses-reminder", func(t *testing.T) {
		base := evalTemp(t)
		cacheDir := filepath.Join(base, "cache")
		if err := os.MkdirAll(cacheDir, 0o700); err != nil {
			t.Fatal(err)
		}
		var hits int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&hits, 1)
			cachePath := filepath.Join(cacheDir, updateCheckCacheFile)
			if err := os.Remove(cachePath); err != nil {
				t.Errorf("remove cache during request: %v", err)
			}
			if err := os.Mkdir(cachePath, 0o700); err != nil {
				t.Errorf("block cache write during request: %v", err)
			}
			_, _ = w.Write([]byte(`{"tag_name":"v1.2.0","draft":false,"prerelease":false}`))
		}))
		defer srv.Close()
		var stderr bytes.Buffer
		AutoCheck(AutoCheckConfig{
			CurrentVersion: "v1.1.0", Args: []string{"version"}, Interactive: true,
			Getenv: testGetenv(nil), CacheDir: cacheDir, APIURL: srv.URL,
			Now: time.Now(), Stderr: &stderr, Timeout: time.Second,
		})
		if atomic.LoadInt32(&hits) != 1 || stderr.Len() != 0 {
			t.Fatalf("post-request cache write failure must be silent: hits=%d stderr=%q", hits, stderr.String())
		}
		unlock, ok := acquireCheckLock(cacheDir)
		if !ok {
			t.Fatal("lock was not released after post-request cache write failure")
		}
		unlock()
		entries, _ := os.ReadDir(cacheDir)
		for _, ent := range entries {
			if strings.HasPrefix(ent.Name(), ".update-check-") {
				t.Fatalf("staging temp left behind: %s", ent.Name())
			}
		}
	})
}

func TestAutoCheckConcurrentColdCacheSingleRequest(t *testing.T) {
	base := evalTemp(t)
	cacheDir := filepath.Join(base, "cache")
	started := make(chan struct{})
	release := make(chan struct{})
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&hits, 1) == 1 {
			close(started)
		}
		<-release
		_, _ = w.Write([]byte(`{"tag_name":"v1.2.0","draft":false,"prerelease":false}`))
	}))
	defer srv.Close()
	t0 := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	var stderr1, stderr2 bytes.Buffer
	cfg1 := AutoCheckConfig{
		CurrentVersion: "v1.1.0", Args: []string{"version"}, Interactive: true,
		Getenv: testGetenv(nil), CacheDir: cacheDir, APIURL: srv.URL,
		Now: t0, Stderr: &stderr1, Timeout: 2 * time.Second,
	}
	cfg2 := cfg1
	cfg2.Stderr = &stderr2
	done := make(chan struct{})
	go func() {
		AutoCheck(cfg1)
		close(done)
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("first check did not reach server")
	}
	// Second process/invocation arrives while the first request is in flight.
	AutoCheck(cfg2)
	if atomic.LoadInt32(&hits) != 1 || stderr2.Len() != 0 {
		close(release)
		<-done
		t.Fatalf("concurrent check must skip silently: hits=%d stderr=%q", hits, stderr2.String())
	}
	close(release)
	<-done
	if atomic.LoadInt32(&hits) != 1 || !strings.Contains(stderr1.String(), "v1.2.0") || strings.Contains(stderr2.String(), "v1.2.0") {
		t.Fatalf("expected one request and one reminder: hits=%d stderr1=%q stderr2=%q", hits, stderr1.String(), stderr2.String())
	}
	_, latest, ok := readCheckCache(cacheDir)
	if !ok || latest != "v1.2.0" {
		t.Fatalf("final cache latest=%q ok=%v", latest, ok)
	}
}
