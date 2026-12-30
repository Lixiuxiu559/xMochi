package app

import "os"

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
