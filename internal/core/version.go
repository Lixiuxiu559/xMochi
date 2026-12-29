package core

import "strings"

// Version is the CLI version string. Release builds inject a semantic version
// at build time, for example:
//
//	go build -ldflags "-X github.com/Lixiuxiu559/xMochi/internal/core.Version=v1.2.3" ./cmd/xmochi
//
// The default value identifies an unversioned development build.
var Version = "dev"

// Semver is a parsed semantic version (major.minor.patch with optional
// prerelease and build metadata). Numeric components are kept as validated
// decimal strings so comparison remains exact without integer overflow.
type Semver struct {
	Major string
	Minor string
	Patch string
	Pre   []string
	Build string
}

func isNumericIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func validIdentPart(s string, allowLeadingZero bool) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '-' {
			continue
		}
		return false
	}
	if !allowLeadingZero && isNumericIdent(s) && len(s) > 1 && s[0] == '0' {
		return false
	}
	return true
}

func validIdentifierList(s string, allowLeadingZero bool) bool {
	if s == "" {
		return false
	}
	for _, part := range strings.Split(s, ".") {
		if !validIdentPart(part, allowLeadingZero) {
			return false
		}
	}
	return true
}

// ParseSemver parses an optional leading "v" or "V" followed by a strict
// semantic version. Development or otherwise non-semantic strings are rejected.
func ParseSemver(raw string) (Semver, bool) {
	var v Semver
	if raw == "" || strings.TrimSpace(raw) != raw {
		return v, false
	}
	s := raw
	if s[0] == 'v' || s[0] == 'V' {
		s = s[1:]
	}
	if s == "" {
		return v, false
	}
	if i := strings.IndexByte(s, '+'); i >= 0 {
		build := s[i+1:]
		if !validIdentifierList(build, true) {
			return v, false
		}
		v.Build = build
		s = s[:i]
	}
	if i := strings.IndexByte(s, '-'); i >= 0 {
		pre := s[i+1:]
		if !validIdentifierList(pre, false) {
			return v, false
		}
		v.Pre = strings.Split(pre, ".")
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return v, false
	}
	for _, p := range parts {
		if !isNumericIdent(p) || (len(p) > 1 && p[0] == '0') {
			return v, false
		}
	}
	v.Major, v.Minor, v.Patch = parts[0], parts[1], parts[2]
	return v, true
}

func compareNumericIdent(a, b string) int {
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

// Compare compares two parsed semantic versions by precedence. Build metadata
// is ignored, and a prerelease version has lower precedence than its normal
// release counterpart.
func (a Semver) Compare(b Semver) int {
	if c := compareNumericIdent(a.Major, b.Major); c != 0 {
		return c
	}
	if c := compareNumericIdent(a.Minor, b.Minor); c != 0 {
		return c
	}
	if c := compareNumericIdent(a.Patch, b.Patch); c != 0 {
		return c
	}
	if len(a.Pre) == 0 && len(b.Pre) == 0 {
		return 0
	}
	if len(a.Pre) == 0 {
		return 1
	}
	if len(b.Pre) == 0 {
		return -1
	}
	for i := 0; i < len(a.Pre) && i < len(b.Pre); i++ {
		ap, bp := a.Pre[i], b.Pre[i]
		an, bn := isNumericIdent(ap), isNumericIdent(bp)
		switch {
		case an && bn:
			if c := compareNumericIdent(ap, bp); c != 0 {
				return c
			}
		case an:
			return -1
		case bn:
			return 1
		default:
			if ap < bp {
				return -1
			}
			if ap > bp {
				return 1
			}
		}
	}
	if len(a.Pre) < len(b.Pre) {
		return -1
	}
	if len(a.Pre) > len(b.Pre) {
		return 1
	}
	return 0
}

// CompareSemver parses two version strings and returns -1, 0 or 1 by semantic
// version precedence. The boolean is false if either side is not a semantic
// version (for example the default development version "dev").
func CompareSemver(a, b string) (int, bool) {
	va, ok := ParseSemver(a)
	if !ok {
		return 0, false
	}
	vb, ok := ParseSemver(b)
	if !ok {
		return 0, false
	}
	return va.Compare(vb), true
}
