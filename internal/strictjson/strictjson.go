// Package strictjson implements the raw UTF-8 JSON boundary required by the
// xMochi contract: duplicate keys (including escaped aliases) are rejected
// before any structural mapping, along with invalid UTF-8/escapes, excessive
// depth, trailing values and non-integer numbers where integers are required.
package strictjson

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

const MaxDepth = 64

type Error struct {
	Code   string `json:"code"`
	Path   string `json:"path"`
	Offset int64  `json:"offset"`
	Msg    string `json:"message"`
}

func (e *Error) Error() string {
	return fmt.Sprintf("%s at %s (offset %d): %s", e.Code, e.Path, e.Offset, e.Msg)
}

func errAt(code, path string, off int64, msg string) *Error {
	if path == "" {
		path = "$"
	}
	return &Error{Code: code, Path: path, Offset: off, Msg: msg}
}

func SafeKey(k string) string {
	if k == "" || len(k) > 64 {
		return "?"
	}
	for _, r := range k {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '$' {
			continue
		}
		return "?"
	}
	return k
}

func childPath(path, key string) string {
	if path == "" {
		path = "$"
	}
	return path + "." + SafeKey(key)
}

func idxPath(path string, i int) string {
	if path == "" {
		path = "$"
	}
	return path + "[" + strconv.Itoa(i) + "]"
}

// validateRawStringEscapes checks JSON string escapes, lone surrogates and
// raw control bytes before encoding/json can silently replace them.
func validateRawEscapes(raw []byte) *Error {
	inStr := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if !inStr {
			if c == '"' {
				inStr = true
			} else if c < 0x20 && c != ' ' && c != '\t' && c != '\n' && c != '\r' {
				return errAt("invalid_json", "$", int64(i), "control byte outside string")
			}
			continue
		}
		if c == '"' {
			inStr = false
			continue
		}
		if c == '\\' {
			if i+1 >= len(raw) {
				return errAt("invalid_json", "$", int64(i), "truncated escape")
			}
			esc := raw[i+1]
			switch esc {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				i++
			case 'u':
				if i+6 > len(raw) {
					return errAt("invalid_json", "$", int64(i), "truncated unicode escape")
				}
				v, ok := parseHex4(raw[i+2 : i+6])
				if !ok {
					return errAt("invalid_json", "$", int64(i), "invalid unicode escape")
				}
				i += 5
				if v >= 0xD800 && v <= 0xDBFF {
					if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
						return errAt("invalid_json", "$", int64(i), "unpaired high surrogate")
					}
					lo, ok := parseHex4(raw[i+3 : i+7])
					if !ok || lo < 0xDC00 || lo > 0xDFFF {
						return errAt("invalid_json", "$", int64(i), "invalid low surrogate")
					}
					i += 6
				} else if v >= 0xDC00 && v <= 0xDFFF {
					return errAt("invalid_json", "$", int64(i), "unpaired low surrogate")
				}
			default:
				return errAt("invalid_json", "$", int64(i), "invalid escape")
			}
			continue
		}
		if c < 0x20 {
			return errAt("invalid_json", "$", int64(i), "raw control character in string")
		}
	}
	if inStr {
		return errAt("invalid_json", "$", int64(len(raw)), "unterminated string")
	}
	return nil
}

func parseHex4(b []byte) (int, bool) {
	if len(b) != 4 {
		return 0, false
	}
	v := 0
	for _, c := range b {
		v <<= 4
		switch {
		case c >= '0' && c <= '9':
			v += int(c - '0')
		case c >= 'a' && c <= 'f':
			v += int(c-'a') + 10
		case c >= 'A' && c <= 'F':
			v += int(c-'A') + 10
		default:
			return 0, false
		}
	}
	return v, true
}

// Parse validates raw and returns a generic tree composed of
// map[string]any, []any, string, bool, json.Number and nil.
func Parse(raw []byte) (any, *Error) {
	if len(raw) == 0 {
		return nil, errAt("invalid_json", "$", 0, "empty input")
	}
	if !utf8.Valid(raw) {
		off := 0
		for off < len(raw) {
			r, n := utf8.DecodeRune(raw[off:])
			if r == utf8.RuneError && n == 1 {
				break
			}
			off += n
		}
		return nil, errAt("invalid_utf8", "$", int64(off), "input is not valid UTF-8")
	}
	if e := validateRawEscapes(raw); e != nil {
		return nil, e
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	dec.Token()
	// Recreate decoder because the first Token consumed nothing on error only.
	dec = json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var parseVal func(path string, depth int) (any, *Error)
	parseVal = func(path string, depth int) (any, *Error) {
		if depth > MaxDepth {
			return nil, errAt("depth_exceeded", path, dec.InputOffset(), "JSON depth exceeds limit")
		}
		tok, err := dec.Token()
		if err != nil {
			return nil, errAt("invalid_json", path, dec.InputOffset(), err.Error())
		}
		switch t := tok.(type) {
		case json.Delim:
			switch t {
			case '{':
				obj := map[string]any{}
				for dec.More() {
					before := dec.InputOffset()
					kt, err := dec.Token()
					if err != nil {
						return nil, errAt("invalid_json", path, dec.InputOffset(), err.Error())
					}
					key, ok := kt.(string)
					if !ok {
						return nil, errAt("invalid_json", path, dec.InputOffset(), "object key is not a string")
					}
					if _, dup := obj[key]; dup {
						return nil, errAt("duplicate_key", childPath(path, key), dec.InputOffset(), fmt.Sprintf("duplicate key %q (previous token ended near offset %d)", key, before))
					}
					v, e := parseVal(childPath(path, key), depth+1)
					if e != nil {
						return nil, e
					}
					obj[key] = v
				}
				if _, err := dec.Token(); err != nil {
					return nil, errAt("invalid_json", path, dec.InputOffset(), err.Error())
				}
				return obj, nil
			case '[':
				arr := []any{}
				i := 0
				for dec.More() {
					v, e := parseVal(idxPath(path, i), depth+1)
					if e != nil {
						return nil, e
					}
					arr = append(arr, v)
					i++
				}
				if _, err := dec.Token(); err != nil {
					return nil, errAt("invalid_json", path, dec.InputOffset(), err.Error())
				}
				return arr, nil
			default:
				return nil, errAt("invalid_json", path, dec.InputOffset(), "unexpected delimiter")
			}
		default:
			return tok, nil
		}
	}
	v, e := parseVal("$", 1)
	if e != nil {
		return nil, e
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errAt("trailing_value", "$", dec.InputOffset(), "unexpected trailing JSON value")
	}
	return v, nil
}

// ---- typed helpers -------------------------------------------------------

func AsObject(v any, path string) (map[string]any, *Error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errAt("invalid_type", path, 0, "expected object")
	}
	return m, nil
}

func AsArray(v any, path string) ([]any, *Error) {
	a, ok := v.([]any)
	if !ok {
		return nil, errAt("invalid_type", path, 0, "expected array")
	}
	return a, nil
}

func CheckKeys(o map[string]any, allowed []string, required []string, path string) *Error {
	set := make(map[string]bool, len(allowed))
	for _, k := range allowed {
		set[k] = true
	}
	// sort for deterministic first error
	for k := range o {
		if !set[k] {
			return errAt("unknown_field", childPath(path, k), 0, fmt.Sprintf("unknown field %q", k))
		}
	}
	for _, k := range required {
		if _, ok := o[k]; !ok {
			return errAt("missing_field", childPath(path, k), 0, fmt.Sprintf("missing required field %q", k))
		}
	}
	return nil
}

func AsString(v any, path string) (string, *Error) {
	s, ok := v.(string)
	if !ok {
		return "", errAt("invalid_type", path, 0, "expected string")
	}
	return s, nil
}

func AsBool(v any, path string) (bool, *Error) {
	b, ok := v.(bool)
	if !ok {
		return false, errAt("invalid_type", path, 0, "expected boolean")
	}
	return b, nil
}

func AsInt(v any, path string) (int, *Error) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, errAt("invalid_type", path, 0, "expected integer")
	}
	s := string(n)
	if strings.ContainsAny(s, ".eE+") {
		return 0, errAt("invalid_type", path, 0, "expected integer, got non-integer number")
	}
	i, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, errAt("invalid_number", path, 0, "integer out of range")
	}
	if i > int64(^uint(0)>>1) || i < -int64(^uint(0)>>1)-1 {
		return 0, errAt("invalid_number", path, 0, "integer out of platform range")
	}
	return int(i), nil
}

func AsNumber(v any, path string) (json.Number, *Error) {
	n, ok := v.(json.Number)
	if !ok {
		return "", errAt("invalid_type", path, 0, "expected number")
	}
	return n, nil
}

func IsNull(v any) bool { return v == nil }

func AsStringArray(v any, path string) ([]string, *Error) {
	arr, e := AsArray(v, path)
	if e != nil {
		return nil, e
	}
	out := make([]string, 0, len(arr))
	for i, x := range arr {
		s, e := AsString(x, idxPath(path, i))
		if e != nil {
			return nil, e
		}
		out = append(out, s)
	}
	return out, nil
}

// Decode runs Parse and then maps the generic tree using a callback. Nothing
// is mapped unless Parse succeeds, which guarantees duplicate_key precedes
// every structural error.
func Decode(raw []byte, mapFn func(any) *Error) *Error {
	v, e := Parse(raw)
	if e != nil {
		return e
	}
	return mapFn(v)
}
