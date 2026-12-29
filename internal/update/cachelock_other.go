//go:build !darwin && !linux && !windows

package update

// acquireCheckLock is intentionally unavailable on platforms where the current
// release does not provide a supported build. Automatic checks silently skip
// rather than adding a new platform lock implementation.
func acquireCheckLock(cacheDir string) (func(), bool) {
	return nil, false
}
