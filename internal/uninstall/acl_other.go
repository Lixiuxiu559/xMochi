//go:build !windows && !linux && !darwin

package uninstall

// checkPrivateIsolationParentACL is conservative on platforms without the
// mode/sticky/owner ACL probe implemented for darwin/linux.
func checkPrivateIsolationParentACL(path string) error {
	return nil
}
