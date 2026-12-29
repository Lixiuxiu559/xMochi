//go:build windows

package adapter

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Lixiuxiu559/xMochi/internal/winapi"
)

func setTestUserDirs(t *testing.T, home string) (cfgDir, cacheDir string) {
	t.Helper()
	cfgDir = filepath.Join(home, "AppData", "Roaming")
	cacheDir = filepath.Join(home, "AppData", "Local")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", cfgDir)
	t.Setenv("LOCALAPPDATA", cacheDir)
	return cfgDir, cacheDir
}

func dirModeEquals(fi os.FileInfo, mode os.FileMode) bool {
	return fi != nil && fi.IsDir()
}

func fileModeEquals(fi os.FileInfo, mode os.FileMode) bool {
	return fi != nil && fi.Mode().IsRegular()
}

func stateFIFORejection(t *testing.T, base string) {
	t.Helper()
	// Named pipes are not regular filesystem entries on Windows; directory
	// junction and reparse checks cover the equivalent unsafe path boundary.
}

var _ = winapi.CheckUserOnlyACL
