//go:build !windows

package adapter

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func setTestUserDirs(t *testing.T, home string) (cfgDir, cacheDir string) {
	t.Helper()
	t.Setenv("HOME", home)
	if runtime.GOOS == "darwin" {
		cfgDir = filepath.Join(home, "Library", "Application Support")
		cacheDir = filepath.Join(home, "Library", "Caches")
	} else {
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
		t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
		cfgDir = filepath.Join(home, ".config")
		cacheDir = filepath.Join(home, ".cache")
	}
	return cfgDir, cacheDir
}

func dirModeEquals(fi os.FileInfo, mode os.FileMode) bool {
	return fi != nil && fi.Mode().Perm() == mode
}

func fileModeEquals(fi os.FileInfo, mode os.FileMode) bool {
	return fi != nil && fi.Mode().Perm() == mode
}
