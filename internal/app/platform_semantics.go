package app

import (
	"os"
	"path"
	"strings"
)

// snapshotToolIdentityExecutableAllowed applies platform-observable execution
// semantics to a tool identity. POSIX keeps the real executable permission-bit
// requirement; Windows executable status is determined by the platform object/
// extension rules already used by tool resolution and snapshot synthesis, so
// POSIX-style mode bits (0666/0444) must not reject a matching trusted object.
func snapshotToolIdentityExecutableAllowed(goos string, identityMode uint32) bool {
	if goos == "windows" {
		return true
	}
	return identityMode&0o111 != 0
}

func windowsRunnableSnapshotExtension(rel string) bool {
	switch strings.ToLower(path.Ext(rel)) {
	case ".exe", ".com", ".bat", ".cmd":
		return true
	default:
		return false
	}
}

// snapshotEntryModeExecutable reports whether a captured snapshot mode is
// executable for a workspace-relative entry on the current platform. POSIX
// requires the real executable bit (100755); Windows also accepts Git index
// 100644 for runnable Windows executable/script extensions.
func snapshotEntryModeExecutable(goos, rel, mode string) bool {
	if mode == "100755" {
		return true
	}
	if goos == "windows" && mode == "100644" && windowsRunnableSnapshotExtension(rel) {
		return true
	}
	return false
}

// snapshotBindingModeMatches compares an authorized InputBinding mode against
// the actual snapshot mode. POSIX requires exact equality; Windows treats
// 100644/100755 as equivalent only for runnable Windows extensions (Git index
// and worktree snapshots may differ in the executable bit for .exe/.cmd).
func snapshotBindingModeMatches(goos, rel, actual, want string) bool {
	if actual == want {
		return true
	}
	if goos == "windows" && windowsRunnableSnapshotExtension(rel) {
		valid := func(m string) bool { return m == "100644" || m == "100755" }
		return valid(actual) && valid(want)
	}
	return false
}

// observableFileMode converts a requested permission into the mode a platform
// stat call is expected to report after writing a normal file. POSIX keeps
// exact permission bits (0700/0600/original config modes); Windows reports
// normal writable files as 0666 and read-only files as 0444.
func observableFileMode(goos string, perm os.FileMode) os.FileMode {
	p := perm.Perm()
	if goos == "windows" {
		if p&0o222 == 0 {
			return 0o444
		}
		return 0o666
	}
	return p
}
