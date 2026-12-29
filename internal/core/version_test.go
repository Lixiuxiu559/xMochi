package core

import "testing"

func TestParseSemverValid(t *testing.T) {
	valid := []string{
		"0.0.0", "v1.2.3", "V1.2.3", "1.0.0-alpha", "1.0.0-alpha.1",
		"1.0.0-0.3.7", "1.0.0-x.7.z.92", "1.0.0+build.1",
		"1.0.0-beta.2+exp.sha.5114f85", "999999999999999999999999.0.0",
	}
	for _, s := range valid {
		if _, ok := ParseSemver(s); !ok {
			t.Fatalf("valid semver %q rejected", s)
		}
	}
}

func TestParseSemverInvalid(t *testing.T) {
	invalid := []string{
		"", "dev", "v", "vv1.2.3", "1", "1.2", "1.2.3.4", "1..3",
		"01.2.3", "1.02.3", "1.2.03", "1.2.3-", "1.2.3-01",
		"1.2.3+", "1.2.3-alpha..1", "1.2.3-alpha_1",
		"1.2.3 ", " 1.2.3", "1.2.3+bad_meta",
	}
	for _, s := range invalid {
		if _, ok := ParseSemver(s); ok {
			t.Fatalf("invalid semver %q accepted", s)
		}
	}
}

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v1.2.3", "1.2.3", 0},
		{"1.2.3+build.1", "1.2.3+build.2", 0},
		{"1.9.0", "1.10.0", -1},
		{"v2.0.0", "v1.99.99", 1},
		{"v2.0.0-alpha", "v2.0.0", -1},
		{"v2.0.0-alpha", "v2.0.0-alpha.1", -1},
		{"v2.0.0-alpha.1", "v2.0.0-alpha.beta", -1},
		{"v2.0.0-alpha.beta", "v2.0.0-beta", -1},
		{"v2.0.0-beta", "v2.0.0-beta.2", -1},
		{"v2.0.0-beta.2", "v2.0.0-beta.11", -1},
		{"v2.0.0-beta.11", "v2.0.0-rc.1", -1},
		{"v2.0.0-rc.1", "v2.0.0", -1},
		{"v2.0.0-1", "v2.0.0-alpha", -1},
	}
	for _, c := range cases {
		got, ok := CompareSemver(c.a, c.b)
		if !ok || got != c.want {
			t.Fatalf("CompareSemver(%q,%q)=%d,%v want %d,true", c.a, c.b, got, ok, c.want)
		}
		inv, ok := CompareSemver(c.b, c.a)
		if !ok || inv != -c.want {
			t.Fatalf("CompareSemver(%q,%q)=%d,%v want %d,true", c.b, c.a, inv, ok, -c.want)
		}
	}
	if _, ok := CompareSemver("dev", "v1.0.0"); ok {
		t.Fatal("dev version must not be semantically comparable")
	}
	if _, ok := CompareSemver("v1.0.0", "not-semver"); ok {
		t.Fatal("invalid release version must not be semantically comparable")
	}
}
