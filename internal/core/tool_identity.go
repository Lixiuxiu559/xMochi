package core

import "strings"

// ToolIdentity binds a trusted check to the actual executable file that was
// reviewed. Path is the absolute executable path resolved for argv[0];
// RealPath is the evaluated target after following symlinks. Digest, mode,
// size, mtime and platform file identity (dev/inode where available) together
// detect replacement or permission drift.
type ToolIdentity struct {
	Path          string `json:"path"`
	RealPath      string `json:"realPath,omitempty"`
	Mode          uint32 `json:"mode"`
	Size          int64  `json:"size"`
	ModTimeNanos  int64  `json:"modTimeNanos"`
	Dev           string `json:"dev,omitempty"`
	Ino           string `json:"ino,omitempty"`
	Digest        string `json:"digest"`
}

// EncodeInputBindingValue encodes a workspace input's snapshot mode and
// content digest for TrustCheck.InputBinding.
func EncodeInputBindingValue(mode, digest string) string {
	return mode + ":" + digest
}

// ParseInputBindingValue validates and decodes a TrustCheck.InputBinding value.
func ParseInputBindingValue(v string) (string, string, bool) {
	if strings.Count(v, ":") != 1 {
		return "", "", false
	}
	parts := strings.SplitN(v, ":", 2)
	if parts[0] != "100644" && parts[0] != "100755" {
		return "", "", false
	}
	d := parts[1]
	if len(d) != 64 {
		return "", "", false
	}
	for _, c := range d {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return "", "", false
		}
	}
	return parts[0], d, true
}
