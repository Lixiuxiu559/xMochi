package strictjson

import (
	"strings"
	"testing"
)

func TestDuplicateKeysRaw(t *testing.T) {
	cases := []string{
		`{"complete":false,"complete":true}`,
		`{"complete":true,"complete":false}`,
		`{"item":{"complete":true,"\u0063omplete":false}}`,
		`{"item":{"\u0063omplete":false,"complete":true}}`,
	}
	for _, raw := range cases {
		_, e := Parse([]byte(raw))
		if e == nil || e.Code != "duplicate_key" {
			t.Fatalf("expected duplicate_key for %s, got %v", raw, e)
		}
	}
	// Single key and same key in different objects remain valid.
	ok := []string{
		`{"complete":true}`,
		`{"a":{"complete":true},"b":{"complete":false}}`,
	}
	for _, raw := range ok {
		if _, e := Parse([]byte(raw)); e != nil {
			t.Fatalf("unexpected error for %s: %v", raw, e)
		}
	}
}

func TestTrailingAndEncoding(t *testing.T) {
	for _, raw := range []string{`{"a":1}{"b":2}`, `{"a":1} null`, `{"a":1`} {
		if _, e := Parse([]byte(raw)); e == nil {
			t.Fatalf("expected error for %s", raw)
		}
	}
	if _, e := Parse([]byte{'"', 0xff, '"'}); e == nil || e.Code != "invalid_utf8" {
		t.Fatalf("expected invalid_utf8, got %v", e)
	}
	if _, e := Parse([]byte(`{"a":"\ud800"}`)); e == nil || e.Code != "invalid_json" {
		t.Fatalf("expected surrogate rejection, got %v", e)
	}
}

func TestDepthLimit(t *testing.T) {
	raw := strings.Repeat(`{"a":`, MaxDepth+2) + "1" + strings.Repeat("}", MaxDepth+2)
	_, e := Parse([]byte(raw))
	if e == nil || e.Code != "depth_exceeded" {
		t.Fatalf("expected depth_exceeded, got %v", e)
	}
}
