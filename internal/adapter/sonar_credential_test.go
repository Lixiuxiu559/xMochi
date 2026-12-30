package adapter

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func credTestEnv(t *testing.T) *Env {
	t.Helper()
	base := canonicalTempBase(t)
	state := filepath.Join(base, "state")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	return &Env{Cwd: base, StateDir: state, CacheDir: filepath.Join(base, "cache")}
}

func writeCredTestFile(t *testing.T, p, data string, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), perm); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, perm); err != nil {
		t.Fatal(err)
	}
}

func TestReadCredentialScopedAndProtected(t *testing.T) {
	env := credTestEnv(t)
	path := filepath.Join(env.StateDir, "sonar", "credentials", "A", "s1", "a.json")
	const secret = "SYNTH_SECRET_VALUE_534"

	if _, err := env.ReadCredential("A", "s1", "a"); err == nil || codeOf(err) != "credential_missing" {
		t.Fatalf("missing credential should return credential_missing: %v", err)
	}
	if _, err := env.ReadCredential("A", "s1", "a"); err != nil && strings.Contains(err.Error(), secret) {
		t.Fatal("credential error leaked secret")
	}

	valid := `{"schema":1,"project":"A","service":"s1","key":"a","identity":"scan-bot","scopes":["scan","gate"],"token":"` + secret + `"}`
	writeCredTestFile(t, path, valid, 0o600)
	rec, err := env.ReadCredential("A", "s1", "a")
	if err != nil || rec.Project != "A" || rec.Service != "s1" || rec.Key != "a" || rec.Identity != "scan-bot" ||
		rec.Token != secret || len(rec.Scopes) != 2 {
		t.Fatalf("valid credential read failed: %+v err=%v", rec, err)
	}

	// Target mismatch, unknown fields, malformed or unsafe values are invalid.
	badRecords := []string{
		`{"schema":1,"project":"B","service":"s1","key":"a","identity":"scan-bot","scopes":["scan","gate"],"token":"` + secret + `"}`,
		`{"schema":1,"project":"A","service":"s2","key":"a","identity":"scan-bot","scopes":["scan","gate"],"token":"` + secret + `"}`,
		`{"schema":1,"project":"A","service":"s1","key":"b","identity":"scan-bot","scopes":["scan","gate"],"token":"` + secret + `"}`,
		`{"schema":1,"project":"A","service":"s1","key":"a","identity":"scan-bot","scopes":["scan","gate"],"token":"` + secret + `","extra":1}`,
		`{"schema":1,"project":"A","service":"s1","key":"a","identity":"scan-bot","scopes":["unknown"],"token":"` + secret + `"}`,
		`{"schema":1,"project":"A","service":"s1","key":"a","identity":"scan-bot","scopes":["scan","scan"],"token":"` + secret + `"}`,
		`{"schema":1,"project":"A","service":"s1","key":"a","identity":"scan-bot","scopes":[],"token":"` + secret + `"}`,
		`{"schema":1,"project":"A","service":"s1","key":"a","identity":"","scopes":["scan","gate"],"token":"` + secret + `"}`,
		`{"schema":1,"project":"A","service":"s1","key":"a","identity":"scan-bot","scopes":["scan","gate"],"token":"bad token"}`,
		`{"schema":1,"project":"A","service":"s1","key":"a","identity":"scan-bot","scopes":["scan","gate"],"token":"` + secret + `","token":"dup"}`,
	}
	for i, bad := range badRecords {
		writeCredTestFile(t, path, bad, 0o600)
		if _, err := env.ReadCredential("A", "s1", "a"); err == nil || codeOf(err) != "credential_invalid" {
			t.Fatalf("bad credential record %d not rejected: %v", i, err)
		} else if strings.Contains(err.Error(), secret) {
			t.Fatalf("bad credential error %d leaked token", i)
		}
	}

	if runtime.GOOS != "windows" {
		writeCredTestFile(t, path, valid, 0o644)
		if _, err := env.ReadCredential("A", "s1", "a"); err == nil || codeOf(err) != "credential_invalid" {
			t.Fatalf("group/other readable credential must be rejected: %v", err)
		}
		writeCredTestFile(t, path, valid, 0o600)
		link := filepath.Join(env.StateDir, "sonar", "credentials", "A", "s1", "sym.json")
		if err := os.Symlink(path, link); err == nil {
			if _, err := env.ReadCredential("A", "s1", "sym"); err == nil || codeOf(err) != "credential_invalid" {
				t.Fatalf("symlink credential must be rejected: %v", err)
			}
		}
	}

	// Unsafe target segments never construct a path.
	for _, key := range []string{"../a", "a/b", ""} {
		if _, err := env.ReadCredential("A", "s1", key); err == nil || codeOf(err) != "credential_invalid" {
			t.Fatalf("unsafe key %q not rejected: %v", key, err)
		}
	}
}

func codeOf(err error) string {
	if xe, ok := err.(*XError); ok {
		return xe.Code
	}
	return ""
}
