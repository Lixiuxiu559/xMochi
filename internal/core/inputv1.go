package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// CanonicalDecimal normalizes a plain decimal literal according to the
// input/v1 contract (no plus sign, no exponent, no leading integer zeros, no
// trailing fraction zeros, zero is "0", fractional magnitudes keep a leading 0).
func CanonicalDecimal(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || s != raw {
		return "", errors.New("decimal has surrounding whitespace")
	}
	if strings.ContainsAny(s, "eE ") {
		return "", errors.New("decimal contains forbidden character")
	}
	neg := false
	if strings.HasPrefix(s, "+") {
		s = s[1:]
	} else if strings.HasPrefix(s, "-") {
		neg = true
		s = s[1:]
	}
	if strings.Contains(s, "+") {
		return "", errors.New("decimal contains forbidden character")
	}
	if s == "" {
		return "", errors.New("empty decimal")
	}
	intPart := s
	fracPart := ""
	if i := strings.IndexByte(s, '.'); i >= 0 {
		intPart = s[:i]
		fracPart = s[i+1:]
		if strings.Contains(fracPart, ".") || fracPart == "" {
			return "", errors.New("invalid decimal fraction")
		}
	}
	for _, c := range intPart + fracPart {
		if c < '0' || c > '9' {
			return "", errors.New("invalid decimal digit")
		}
	}
	intPart = strings.TrimLeft(intPart, "0")
	if intPart == "" {
		intPart = "0"
	}
	fracPart = strings.TrimRight(fracPart, "0")
	var out string
	if fracPart == "" {
		out = intPart
	} else {
		out = intPart + "." + fracPart
	}
	if out == "0" {
		return "0", nil
	}
	if neg {
		out = "-" + out
	}
	return out, nil
}

func writeU(b []byte, v uint64) []byte {
	var x [8]byte
	binary.BigEndian.PutUint64(x[:], v)
	return append(b, x[:]...)
}

func writeS(b []byte, s string) []byte {
	b = writeU(b, uint64(len(s)))
	return append(b, s...)
}

func writeOptS(b []byte, s *string) []byte {
	if s == nil {
		return writeU(b, ^uint64(0))
	}
	return writeS(b, *s)
}

func writeB(b []byte, v bool) []byte {
	if v {
		return append(b, 1)
	}
	return append(b, 0)
}

func writeArrayHeader(b []byte, n int) []byte { return writeU(b, uint64(n)) }

func writeAStrings(b []byte, xs []string) []byte {
	b = writeArrayHeader(b, len(xs))
	for _, s := range xs {
		b = writeS(b, s)
	}
	return b
}

func compareStrings(a, b string) int { return bytes.Compare([]byte(a), []byte(b)) }

func compareOptStrings(a, b *string) int {
	if a == nil && b == nil {
		return 0
	}
	if a == nil {
		return -1
	}
	if b == nil {
		return 1
	}
	return compareStrings(*a, *b)
}

// EncodeInput produces the exact input/v1 byte sequence.
func EncodeInput(in LogicalInput) ([]byte, error) {
	if !utf8.ValidString(in.Profile) {
		return nil, errors.New("profile is not valid UTF-8")
	}
	var b []byte
	b = writeS(b, "input/v1")
	b = writeS(b, in.Profile)
	b = writeS(b, in.Project)
	b = writeS(b, in.Module)
	b = writeS(b, in.Check)
	b = writeS(b, in.Analysis)
	b = writeS(b, in.Rule)
	b = writeS(b, in.Version)
	b = writeS(b, in.RuleDigest)
	b = writeAStrings(b, in.Argv)
	b = writeS(b, in.Tool)
	b = writeS(b, in.Adapter)
	b = writeS(b, in.EnvironmentDigest)
	b = writeS(b, in.DependencyDigest)
	b = writeS(b, in.Mode)
	b = writeOptS(b, in.Base)
	b = writeAStrings(b, in.Changes)
	b = writeAStrings(b, in.Objects)
	b = writeAStrings(b, in.Tests)
	b = writeU(b, uint64(len(in.Files)))
	for _, f := range in.Files {
		b = writeS(b, f.Path)
		b = writeS(b, f.Kind)
		b = writeOptS(b, f.Mode)
		b = writeOptS(b, f.ContentDigest)
	}
	// requirements tuple
	b = writeS(b, in.Report)
	b = writeB(b, in.Required)
	b = writeB(b, in.TestsRequired)
	b = writeS(b, in.Severity)
	b = writeU(b, uint64(len(in.FindingExits)))
	for _, x := range in.FindingExits {
		b = writeU(b, uint64(x))
	}
	b = writeU(b, uint64(len(in.Attachments)))
	for _, a := range in.Attachments {
		b = writeS(b, a.Kind)
		b = writeS(b, a.Name)
	}
	b = writeU(b, uint64(len(in.Metrics)))
	for _, m := range in.Metrics {
		b = writeS(b, m.Name)
		b = writeS(b, m.Unit)
		b = writeB(b, m.Required)
		b = writeOptS(b, m.Op)
		b = writeOptS(b, m.Limit)
	}
	return b, nil
}

func DigestBytes(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func EncodeDigest(in LogicalInput) ([]byte, string, error) {
	raw, err := EncodeInput(in)
	if err != nil {
		return nil, "", err
	}
	return raw, DigestBytes(raw), nil
}

// EncodeNameValues computes the digest of A((name,value)) for environment or
// dependency bindings. Names must be unique.
func EncodeNameValues(vals map[string]string) (string, error) {
	type kv struct{ k, v string }
	list := make([]kv, 0, len(vals))
	seen := map[string]bool{}
	for k, v := range vals {
		if seen[k] {
			return "", fmt.Errorf("duplicate name %q", k)
		}
		seen[k] = true
		list = append(list, kv{k, v})
	}
	sort.Slice(list, func(i, j int) bool { return compareStrings(list[i].k, list[j].k) < 0 })
	var b []byte
	b = writeU(b, uint64(len(list)))
	for _, p := range list {
		b = writeS(b, p.k)
		b = writeS(b, p.v)
	}
	return DigestBytes(b), nil
}

// ---- strict decoder -----------------------------------------------------

type decoder struct {
	b   []byte
	off int
}

func (d *decoder) need(n int) error {
	if n < 0 || d.off+n > len(d.b) {
		return fmt.Errorf("truncated input at offset %d", d.off)
	}
	return nil
}
func (d *decoder) u() (uint64, error) {
	if err := d.need(8); err != nil {
		return 0, err
	}
	v := binary.BigEndian.Uint64(d.b[d.off : d.off+8])
	d.off += 8
	return v, nil
}
func (d *decoder) boolean() (bool, error) {
	if err := d.need(1); err != nil {
		return false, err
	}
	x := d.b[d.off]
	d.off++
	if x > 1 {
		return false, fmt.Errorf("invalid boolean byte 0x%02x at offset %d", x, d.off-1)
	}
	return x == 1, nil
}
func (d *decoder) str() (string, error) {
	n, err := d.u()
	if err != nil {
		return "", err
	}
	if n == ^uint64(0) {
		return "", fmt.Errorf("null marker in non-null string at offset %d", d.off-8)
	}
	if n > uint64(len(d.b)-d.off) {
		return "", fmt.Errorf("string length %d exceeds remaining bytes at offset %d", n, d.off)
	}
	s := string(d.b[d.off : d.off+int(n)])
	d.off += int(n)
	if !utf8.ValidString(s) {
		return "", fmt.Errorf("invalid UTF-8 string at offset %d", d.off)
	}
	return s, nil
}
func (d *decoder) optStr() (*string, error) {
	if err := d.need(8); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint64(d.b[d.off : d.off+8])
	if n == ^uint64(0) {
		d.off += 8
		return nil, nil
	}
	s, err := d.str()
	if err != nil {
		return nil, err
	}
	return &s, nil
}
func (d *decoder) count(minElementBytes int) (int, error) {
	n, err := d.u()
	if err != nil {
		return 0, err
	}
	rem := uint64(len(d.b) - d.off)
	if minElementBytes > 0 && n > rem/uint64(minElementBytes) {
		return 0, fmt.Errorf("array count %d exceeds remaining input", n)
	}
	if n > uint64(^uint(0)>>1) {
		return 0, errors.New("array count overflow")
	}
	return int(n), nil
}
func (d *decoder) strArray() ([]string, error) {
	n, err := d.count(8)
	if err != nil {
		return nil, err
	}
	out := make([]string, n)
	for i := range out {
		s, err := d.str()
		if err != nil {
			return nil, err
		}
		out[i] = s
	}
	return out, nil
}

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func checkSortedUniqueStrings(xs []string, name string) error {
	for i := range xs {
		if i > 0 {
			c := compareStrings(xs[i-1], xs[i])
			if c > 0 {
				return fmt.Errorf("%s is not sorted at index %d", name, i)
			}
			if c == 0 {
				return fmt.Errorf("%s contains duplicate %q", name, xs[i])
			}
		}
	}
	return nil
}

// DecodeInput strictly validates and decodes canonical input/v1 bytes.
func DecodeInput(raw []byte) (LogicalInput, error) {
	var in LogicalInput
	d := &decoder{b: raw}
	lit, err := d.str()
	if err != nil {
		return in, err
	}
	if lit != "input/v1" {
		return in, fmt.Errorf("unsupported input literal %q", lit)
	}
	if in.Profile, err = d.str(); err != nil {
		return in, err
	}
	if in.Project, err = d.str(); err != nil {
		return in, err
	}
	if in.Module, err = d.str(); err != nil {
		return in, err
	}
	if in.Check, err = d.str(); err != nil {
		return in, err
	}
	if in.Analysis, err = d.str(); err != nil {
		return in, err
	}
	if in.Rule, err = d.str(); err != nil {
		return in, err
	}
	if in.Version, err = d.str(); err != nil {
		return in, err
	}
	if in.RuleDigest, err = d.str(); err != nil {
		return in, err
	}
	if in.Argv, err = d.strArray(); err != nil {
		return in, err
	}
	if in.Tool, err = d.str(); err != nil {
		return in, err
	}
	if in.Adapter, err = d.str(); err != nil {
		return in, err
	}
	if in.EnvironmentDigest, err = d.str(); err != nil {
		return in, err
	}
	if in.DependencyDigest, err = d.str(); err != nil {
		return in, err
	}
	if in.Mode, err = d.str(); err != nil {
		return in, err
	}
	if in.Base, err = d.optStr(); err != nil {
		return in, err
	}
	if in.Changes, err = d.strArray(); err != nil {
		return in, err
	}
	if in.Objects, err = d.strArray(); err != nil {
		return in, err
	}
	if in.Tests, err = d.strArray(); err != nil {
		return in, err
	}
	nFiles, err := d.count(40)
	if err != nil {
		return in, err
	}
	in.Files = make([]InputFile, nFiles)
	for i := range in.Files {
		var f InputFile
		if f.Path, err = d.str(); err != nil {
			return in, err
		}
		if f.Kind, err = d.str(); err != nil {
			return in, err
		}
		if f.Mode, err = d.optStr(); err != nil {
			return in, err
		}
		if f.ContentDigest, err = d.optStr(); err != nil {
			return in, err
		}
		in.Files[i] = f
	}
	if in.Report, err = d.str(); err != nil {
		return in, err
	}
	if in.Required, err = d.boolean(); err != nil {
		return in, err
	}
	if in.TestsRequired, err = d.boolean(); err != nil {
		return in, err
	}
	if in.Severity, err = d.str(); err != nil {
		return in, err
	}
	nExits, err := d.count(8)
	if err != nil {
		return in, err
	}
	in.FindingExits = make([]int, nExits)
	for i := range in.FindingExits {
		u, err := d.u()
		if err != nil {
			return in, err
		}
		if u > uint64(^uint(0)>>1) {
			return in, fmt.Errorf("finding exit overflow")
		}
		in.FindingExits[i] = int(u)
	}
	nAtt, err := d.count(16)
	if err != nil {
		return in, err
	}
	in.Attachments = make([]AttachmentReq, nAtt)
	for i := range in.Attachments {
		a := AttachmentReq{}
		if a.Kind, err = d.str(); err != nil {
			return in, err
		}
		if a.Name, err = d.str(); err != nil {
			return in, err
		}
		in.Attachments[i] = a
	}
	nMet, err := d.count(32)
	if err != nil {
		return in, err
	}
	in.Metrics = make([]MetricReq, nMet)
	for i := range in.Metrics {
		m := MetricReq{}
		if m.Name, err = d.str(); err != nil {
			return in, err
		}
		if m.Unit, err = d.str(); err != nil {
			return in, err
		}
		if m.Required, err = d.boolean(); err != nil {
			return in, err
		}
		if m.Op, err = d.optStr(); err != nil {
			return in, err
		}
		if m.Limit, err = d.optStr(); err != nil {
			return in, err
		}
		in.Metrics[i] = m
	}
	if d.off != len(raw) {
		return in, fmt.Errorf("trailing %d bytes after input/v1 value", len(raw)-d.off)
	}
	if err := ValidateInput(in); err != nil {
		return in, err
	}
	return in, nil
}

// ValidateInput checks canonical ordering, uniqueness and field values.
func ValidateInput(in LogicalInput) error {
	if !isHex64(in.RuleDigest) {
		return fmt.Errorf("ruleDigest must be 64 lowercase hex characters")
	}
	if !isHex64(in.EnvironmentDigest) || !isHex64(in.DependencyDigest) {
		return fmt.Errorf("environmentDigest and dependencyDigest must be 64 lowercase hex characters")
	}
	if err := checkSortedUniqueStrings(in.Changes, "changes"); err != nil {
		return err
	}
	if err := checkSortedUniqueStrings(in.Objects, "objects"); err != nil {
		return err
	}
	if err := checkSortedUniqueStrings(in.Tests, "tests"); err != nil {
		return err
	}
	for i, f := range in.Files {
		if f.Kind != "file" && f.Kind != "deleted" {
			return fmt.Errorf("file %d has invalid kind %q", i, f.Kind)
		}
		if f.Kind == "deleted" {
			if f.Mode != nil || f.ContentDigest != nil {
				return fmt.Errorf("deleted file %q must have null mode and digest", f.Path)
			}
		} else {
			if f.Mode == nil || (*f.Mode != "100644" && *f.Mode != "100755") {
				return fmt.Errorf("file %q has invalid mode", f.Path)
			}
			if f.ContentDigest == nil || !isHex64(*f.ContentDigest) {
				return fmt.Errorf("file %q has invalid contentDigest", f.Path)
			}
		}
	}
	for i := range in.Files {
		if i == 0 {
			continue
		}
		cmp := compareFiles(in.Files[i-1], in.Files[i])
		if cmp > 0 {
			return fmt.Errorf("files are not in canonical order at index %d", i)
		}
		if cmp == 0 || in.Files[i-1].Path == in.Files[i].Path {
			return fmt.Errorf("duplicate file tuple/path %q", in.Files[i].Path)
		}
	}
	switch in.Report {
	case "json-v1":
	case GoFormatReport:
		if in.Adapter != GoFormatAdapter {
			return fmt.Errorf("gofmt report requires adapter %q", GoFormatAdapter)
		}
	default:
		return fmt.Errorf("unsupported requirements report adapter %q", in.Report)
	}
	if in.Severity != "error" && in.Severity != "warning" && in.Severity != "info" {
		return fmt.Errorf("invalid severity %q", in.Severity)
	}
	for i := range in.FindingExits {
		if in.FindingExits[i] <= 0 {
			return fmt.Errorf("findingExits contains non-positive value")
		}
		if i > 0 {
			if in.FindingExits[i-1] > in.FindingExits[i] {
				return fmt.Errorf("findingExits is not sorted")
			}
			if in.FindingExits[i-1] == in.FindingExits[i] {
				return fmt.Errorf("findingExits contains duplicate")
			}
		}
	}
	for i := range in.Attachments {
		if in.Attachments[i].Kind == "" || in.Attachments[i].Name == "" {
			return fmt.Errorf("attachment has empty kind or name")
		}
		if i > 0 {
			p := in.Attachments[i-1]
			c := compareStrings(p.Kind, in.Attachments[i].Kind)
			if c == 0 {
				c = compareStrings(p.Name, in.Attachments[i].Name)
			}
			if c > 0 {
				return fmt.Errorf("attachments are not sorted")
			}
			if c == 0 {
				return fmt.Errorf("duplicate attachment tuple")
			}
		}
	}
	for i := range in.Metrics {
		m := in.Metrics[i]
		if m.Name == "" {
			return fmt.Errorf("metric has empty name")
		}
		if (m.Op == nil) != (m.Limit == nil) {
			return fmt.Errorf("metric %q must have both op and limit or neither", m.Name)
		}
		if m.Op != nil {
			if *m.Op != "gte" && *m.Op != "lte" {
				return fmt.Errorf("metric %q has invalid op %q", m.Name, *m.Op)
			}
			canon, err := CanonicalDecimal(*m.Limit)
			if err != nil || canon != *m.Limit {
				return fmt.Errorf("metric %q limit %q is not canonical decimal", m.Name, *m.Limit)
			}
		}
		if i > 0 {
			if compareStrings(in.Metrics[i-1].Name, m.Name) >= 0 {
				return fmt.Errorf("metrics are not sorted uniquely by name")
			}
		}
	}
	return nil
}

func compareFiles(a, b InputFile) int {
	if c := compareStrings(a.Path, b.Path); c != 0 {
		return c
	}
	if c := compareStrings(a.Kind, b.Kind); c != 0 {
		return c
	}
	if c := compareOptStrings(a.Mode, b.Mode); c != 0 {
		return c
	}
	return compareOptStrings(a.ContentDigest, b.ContentDigest)
}

// CompareStringSlices reports whether a and b are equal.
func EqualStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
