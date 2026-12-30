package core

import "strings"

// Built-in Go format check adapter identifiers. They are intentionally distinct
// from the generic json-v1 contract so existing json-v1 configurations keep
// their original strict validation.
const (
	GoFormatReport  = "gofmt-v1"
	GoFormatAdapter = "gofmt@1"
	GoFormatTool    = "gofmt@1"
)

// GoFormatRuleDigest returns the stable rule digest bound in local trust policy
// for the built-in gofmt -l adapter. It identifies the adapter semantics only;
// the operator still has to approve the exact argv, scope, tool and adapter.
func GoFormatRuleDigest() string {
	return DigestBytes([]byte("xmochi-builtin-rule:gofmt-l:v1"))
}

// IsGofmtExecutableName reports whether argv[0] names the real gofmt tool
// (optionally with a directory path).
func IsGofmtExecutableName(name string) bool {
	if name == "" || strings.ContainsRune(name, 0) {
		return false
	}
	base := name
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		base = name[i+1:]
	}
	return base == "gofmt" || base == "gofmt.exe"
}

// IsGofmtArgv reports whether argv is the read-only gofmt -l form accepted by
// the built-in adapter. The adapter appends explicit Go files after "--"; it
// refuses flags that could rewrite files or read stdin.
func IsGofmtArgv(argv []string) bool {
	return len(argv) == 2 && argv[1] == "-l" && IsGofmtExecutableName(argv[0])
}
