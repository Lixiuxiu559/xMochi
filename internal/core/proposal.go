package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Location is one concrete source location inside an aggregated identity.
type Location struct {
	Line   *int `json:"line"`
	Column *int `json:"column"`
}

// ProposalEntry is the canonical baseline entry shape emitted in a historical
// baseline candidate. ControlPath is nil when identity context is unknown and
// an empty non-nil slice when the finding is proven unconditional. Locations
// preserves every occurrence location (and multiplicity) for the single
// identity entry; old baseline records without locations remain valid.
type ProposalEntry struct {
	Path            string     `json:"path"`
	Line            *int       `json:"line"`
	Column          *int       `json:"column"`
	Locations       []Location `json:"locations,omitempty"`
	Object          string     `json:"object"`
	Expression      string     `json:"expression"`
	ControlPath     [][]string `json:"controlPath"`
	Count           int        `json:"count"`
	Severity        string     `json:"severity"`
	Basis           string     `json:"basis"`
	Fix             string     `json:"fix"`
	IdentityVersion string     `json:"identityVersion"`
}

type ProposalPartition struct {
	ID              string   `json:"id"`
	Module          string   `json:"module"`
	Analysis        string   `json:"analysis"`
	Rule            string   `json:"rule"`
	Version         string   `json:"version"`
	IdentityVersion string   `json:"identityVersion"`
	Scope           []string `json:"scope"`
}

type ProposalFileState struct {
	Mode   *string `json:"mode"`
	Digest *string `json:"digest"`
	Unsafe *string `json:"unsafe"`
}

type ProposalChange struct {
	Path      string             `json:"path"`
	Change    string             `json:"change"`
	History   *ProposalFileState `json:"history"`
	Workspace *ProposalFileState `json:"workspace"`
}

type BaselineProposal struct {
	ID                 string          `json:"id"`
	Project            string          `json:"project"`
	Check              string          `json:"check"`
	Module             string          `json:"module"`
	Analysis           string          `json:"analysis"`
	Rule               string          `json:"rule"`
	Version            string          `json:"version"`
	IdentityVersion    string          `json:"identityVersion"`
	Scope              []string        `json:"scope"`
	RuleDigest         string          `json:"ruleDigest"`
	Profile            string          `json:"profile"`
	Tool               string          `json:"tool"`
	Adapter            string          `json:"adapter"`
	History            string          `json:"history"`
	HistoryArg         string          `json:"historyArg"`
	Parent             *int            `json:"parent"`
	ParentDigest       *string         `json:"parentDigest"`
	OldPartitionDigest *string         `json:"oldPartitionDigest"`
	NewPartitionDigest string          `json:"newPartitionDigest"`
	EntriesDigest      string          `json:"entriesDigest"`
	ChangesDigest      string          `json:"changesDigest"`
	Receipt            string          `json:"receipt"`
	ReceiptDigest      string          `json:"receiptDigest"`
	Input              string          `json:"input"`
	ReportDigest       string          `json:"reportDigest"`
	EntryCount         int             `json:"entryCount"`
	Entries            []ProposalEntry `json:"entries"`
	Reason             string          `json:"reason"`
}

type ProposalProblem struct {
	Code   string  `json:"code"`
	Module *string `json:"module"`
	Check  *string `json:"check"`
	Path   *string `json:"path"`
	Next   string  `json:"next"`
}

type BaselineProposalOutput struct {
	Schema       int               `json:"schema"`
	Command      string            `json:"command"`
	Run          string            `json:"run"`
	Project      *string           `json:"project"`
	Status       string            `json:"status"`
	Exit         int               `json:"exit"`
	Reasons      []string          `json:"reasons"`
	Proposal     *BaselineProposal `json:"proposal"`
	Parent       *int              `json:"parent"`
	ParentDigest *string           `json:"parentDigest"`
	Changes      []ProposalChange  `json:"changes"`
	Problems     []ProposalProblem `json:"problems,omitempty"`
}

// BuildProposalEntries converts validated report findings into deterministic
// baseline entries. Findings without a proven stable identity are rejected
// rather than guessed into a trusted historical record.
func BuildProposalEntries(findings []Finding, identityVersion string) ([]ProposalEntry, *Error) {
	if identityVersion == "" {
		return nil, NewError("invalid_identity_version", "identityVersion is empty")
	}
	type prepared struct {
		entry ProposalEntry
		key   string
	}
	preps := make([]prepared, 0, len(findings))
	for _, f := range findings {
		if f.Object == "" || f.Expression == "" || !f.ControlKnown {
			return nil, NewError("identity_uncertain", "finding lacks proven stable identity or control context")
		}
		iv := f.IdentityVersion
		if iv == "" {
			iv = identityVersion
		}
		if iv != identityVersion {
			return nil, NewError("identity_uncertain", "finding identityVersion differs from trusted profile")
		}
		var cp [][]string
		if len(f.ControlPath) == 0 {
			cp = [][]string{}
		} else {
			cp = make([][]string, 0, len(f.ControlPath))
			for _, step := range f.ControlPath {
				if step.Kind == "" || step.Expr == "" || (step.Branch != "then" && step.Branch != "else") {
					return nil, NewError("identity_uncertain", "finding has invalid control path step")
				}
				cp = append(cp, []string{step.Kind, step.Expr, step.Branch})
			}
		}
		sev := f.Severity
		if sev == "" {
			sev = "error"
		}
		ent := ProposalEntry{
			Path: f.Path, Object: f.Object, Expression: f.Expression, ControlPath: cp,
			Severity: sev, Basis: f.Basis, Fix: f.Fix, IdentityVersion: iv,
		}
		if f.Line != nil {
			v := *f.Line
			ent.Line = &v
		}
		if f.Column != nil {
			v := *f.Column
			ent.Column = &v
		}
		// Shared identity key: path, object, expression and full control path
		// with the same identityVersion (checked above); location/diagnostic
		// text are not identity.
		key := f.Path + "\x00" + f.Object + "\x00" + f.Expression + "\x00" + controlStrings(cp) + "\x00" + iv
		preps = append(preps, prepared{entry: ent, key: key})
	}
	// Sort by deterministic full tuple before grouping so representative
	// diagnostics and positions are independent of input order.
	sort.SliceStable(preps, func(i, j int) bool {
		a, b := preps[i].entry, preps[j].entry
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if lineValue(a.Line) != lineValue(b.Line) {
			return lineValue(a.Line) < lineValue(b.Line)
		}
		if lineValue(a.Column) != lineValue(b.Column) {
			return lineValue(a.Column) < lineValue(b.Column)
		}
		if a.Object != b.Object {
			return a.Object < b.Object
		}
		if a.Expression != b.Expression {
			return a.Expression < b.Expression
		}
		if ca, cb := controlStrings(a.ControlPath), controlStrings(b.ControlPath); ca != cb {
			return ca < cb
		}
		if a.Severity != b.Severity {
			return a.Severity < b.Severity
		}
		if a.Basis != b.Basis {
			return a.Basis < b.Basis
		}
		if a.Fix != b.Fix {
			return a.Fix < b.Fix
		}
		return a.IdentityVersion < b.IdentityVersion
	})
	out := make([]ProposalEntry, 0, len(preps))
	index := map[string]int{}
	for _, pr := range preps {
		loc := Location{}
		if pr.entry.Line != nil {
			v := *pr.entry.Line
			loc.Line = &v
		}
		if pr.entry.Column != nil {
			v := *pr.entry.Column
			loc.Column = &v
		}
		if at, ok := index[pr.key]; ok {
			out[at].Locations = append(out[at].Locations, loc)
			out[at].Count++
			continue
		}
		ent := pr.entry
		ent.Locations = []Location{loc}
		ent.Count = 1
		index[pr.key] = len(out)
		out = append(out, ent)
	}
	for i := range out {
		sortLocations(out[i].Locations)
		if len(out[i].Locations) > 0 {
			first := out[i].Locations[0]
			if first.Line != nil {
				v := *first.Line
				out[i].Line = &v
			} else {
				out[i].Line = nil
			}
			if first.Column != nil {
				v := *first.Column
				out[i].Column = &v
			} else {
				out[i].Column = nil
			}
		}
		out[i].Count = len(out[i].Locations)
	}
	SortProposalEntries(out)
	return out, nil
}

func lineValue(p *int) int {
	if p == nil {
		return -1
	}
	return *p
}

func sortLocations(locs []Location) {
	sort.SliceStable(locs, func(i, j int) bool {
		li, lj := lineValue(locs[i].Line), lineValue(locs[j].Line)
		if li != lj {
			return li < lj
		}
		return lineValue(locs[i].Column) < lineValue(locs[j].Column)
	})
}

func proposalEntryKey(e ProposalEntry) string {
	b, _ := json.Marshal(e)
	return string(b)
}

func controlStrings(cp [][]string) string {
	var b strings.Builder
	for _, s := range cp {
		for _, x := range s {
			b.WriteString(strconv.Itoa(len(x)))
			b.WriteByte(':')
			b.WriteString(x)
		}
		b.WriteByte('|')
	}
	return b.String()
}

func proposalEntryLess(a, b ProposalEntry) bool {
	if a.Path != b.Path {
		return a.Path < b.Path
	}
	if lineValue(a.Line) != lineValue(b.Line) {
		return lineValue(a.Line) < lineValue(b.Line)
	}
	if lineValue(a.Column) != lineValue(b.Column) {
		return lineValue(a.Column) < lineValue(b.Column)
	}
	if a.Object != b.Object {
		return a.Object < b.Object
	}
	if a.Expression != b.Expression {
		return a.Expression < b.Expression
	}
	if ca, cb := controlStrings(a.ControlPath), controlStrings(b.ControlPath); ca != cb {
		return ca < cb
	}
	if a.Severity != b.Severity {
		return a.Severity < b.Severity
	}
	if a.Basis != b.Basis {
		return a.Basis < b.Basis
	}
	if a.Fix != b.Fix {
		return a.Fix < b.Fix
	}
	return a.IdentityVersion < b.IdentityVersion
}

func SortProposalEntries(entries []ProposalEntry) {
	sort.SliceStable(entries, func(i, j int) bool { return proposalEntryLess(entries[i], entries[j]) })
}

func ProposalEntriesDigest(entries []ProposalEntry) string {
	if entries == nil {
		entries = []ProposalEntry{}
	}
	b, _ := json.Marshal(entries)
	return DigestBytes(b)
}

// BaselinePartitionDigest canonicalizes a loaded baseline partition into the
// same entry shape used by proposal candidates, so old and new partition
// summaries can be compared and audited deterministically.
func BaselinePartitionDigest(part BaselinePartition) string {
	entries := make([]ProposalEntry, 0, len(part.Entries))
	for _, e := range part.Entries {
		pe := ProposalEntry{
			Path: e.Path, Object: e.Object, Expression: e.Expression,
			Count: e.Count, Severity: e.Severity, Basis: e.Basis, Fix: e.Fix,
			IdentityVersion: e.IdentityVersion,
		}
		if e.Line != nil {
			v := *e.Line
			pe.Line = &v
		}
		if e.Column != nil {
			v := *e.Column
			pe.Column = &v
		}
		if len(e.Locations) > 0 {
			pe.Locations = make([]Location, 0, len(e.Locations))
			for _, loc := range e.Locations {
				nl := Location{}
				if loc.Line != nil {
					v := *loc.Line
					nl.Line = &v
				}
				if loc.Column != nil {
					v := *loc.Column
					nl.Column = &v
				}
				pe.Locations = append(pe.Locations, nl)
			}
		}
		if e.ControlKnown {
			if len(e.ControlPath) == 0 {
				pe.ControlPath = [][]string{}
			} else {
				pe.ControlPath = make([][]string, 0, len(e.ControlPath))
				for _, s := range e.ControlPath {
					pe.ControlPath = append(pe.ControlPath, []string{s.Kind, s.Expr, s.Branch})
				}
			}
		}
		entries = append(entries, pe)
	}
	SortProposalEntries(entries)
	return ProposalPartitionDigest(part.ID, part.Module, part.Analysis, part.Rule, part.Version, part.IdentityVersion, part.Scope, entries)
}

func ProposalPartitionDigest(id, module, analysis, rule, version, identityVersion string, scope []string, entries []ProposalEntry) string {
	obj := struct {
		Partition ProposalPartition `json:"partition"`
		Entries   []ProposalEntry   `json:"entries"`
	}{
		Partition: ProposalPartition{ID: id, Module: module, Analysis: analysis, Rule: rule, Version: version, IdentityVersion: identityVersion, Scope: nonNilStringSlice(scope)},
		Entries:   nonNilProposalEntries(entries),
	}
	b, _ := json.Marshal(obj)
	return DigestBytes(b)
}

func nonNilStringSlice(xs []string) []string {
	if xs == nil {
		return []string{}
	}
	return xs
}

func nonNilProposalEntries(xs []ProposalEntry) []ProposalEntry {
	if xs == nil {
		return []ProposalEntry{}
	}
	return xs
}

func snapshotState(s *Snapshot, p string) (*ProposalFileState, bool) {
	if s == nil {
		return nil, false
	}
	if f, ok := s.Files[p]; ok && f != nil {
		m := f.Mode
		d := f.Digest
		return &ProposalFileState{Mode: &m, Digest: &d}, true
	}
	if reason, ok := s.Unsafe[p]; ok {
		r := reason
		return &ProposalFileState{Unsafe: &r}, true
	}
	return nil, false
}

func fileStateEqual(a, b *ProposalFileState) bool {
	if a == nil || b == nil {
		return a == b
	}
	eqStr := func(x, y *string) bool {
		if x == nil || y == nil {
			return x == y
		}
		return *x == *y
	}
	return eqStr(a.Mode, b.Mode) && eqStr(a.Digest, b.Digest) && eqStr(a.Unsafe, b.Unsafe)
}

// DiffSnapshots returns deterministic differences between the historical
// snapshot and current workspace, including add/remove/modify and unsafe state.
func DiffSnapshots(history, workspace *Snapshot) []ProposalChange {
	paths := map[string]bool{}
	for _, s := range []*Snapshot{history, workspace} {
		if s == nil {
			continue
		}
		for p := range s.Files {
			paths[p] = true
		}
		for p := range s.Unsafe {
			paths[p] = true
		}
	}
	ordered := make([]string, 0, len(paths))
	for p := range paths {
		ordered = append(ordered, p)
	}
	sort.Strings(ordered)
	out := make([]ProposalChange, 0, len(ordered))
	for _, p := range ordered {
		hs, hok := snapshotState(history, p)
		ws, wok := snapshotState(workspace, p)
		if hok && wok && fileStateEqual(hs, ws) {
			continue
		}
		change := ""
		switch {
		case !hok && wok:
			change = "added"
		case hok && !wok:
			change = "removed"
		default:
			change = "modified"
		}
		out = append(out, ProposalChange{Path: p, Change: change, History: hs, Workspace: ws})
	}
	return out
}

func ProposalChangesDigest(changes []ProposalChange) string {
	if changes == nil {
		changes = []ProposalChange{}
	}
	b, _ := json.Marshal(changes)
	return DigestBytes(b)
}

// ComputeProposalDigest hashes the candidate's reviewable baseline content,
// history object, old/new summaries and workspace diff summary. Operational
// receipt path/timestamp bytes are references, not candidate identity, and are
// excluded so identical history/content/diff yields the same digest.
func ComputeProposalDigest(p *BaselineProposal) string {
	if p == nil {
		return ""
	}
	c := *p
	c.ID = ""
	c.Receipt = ""
	c.ReceiptDigest = ""
	b, _ := json.Marshal(&c)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// IsDriveAbsoluteExecutionPath reports whether k is a slash-separated
// Windows drive-absolute path such as C:/dir/file.exe.
func IsDriveAbsoluteExecutionPath(k string) bool {
	if len(k) < 4 || k[1] != ':' || k[2] != '/' {
		return false
	}
	c := k[0]
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}

// IsAbsoluteExecutionPath reports whether a cleaned executionFiles key is an
// absolute path in the current platform's semantics: a POSIX root path on
// Unix-like systems, plus Windows drive-absolute paths on Windows.
func IsAbsoluteExecutionPath(k string) bool {
	if strings.HasPrefix(k, "/") {
		return true
	}
	return runtime.GOOS == "windows" && IsDriveAbsoluteExecutionPath(k)
}

// NormalizeExecutionPathKey canonicalizes the drive letter of a Windows
// drive-absolute execution path for case-insensitive comparison. Keys on
// non-Windows platforms and non-drive keys are returned unchanged.
func NormalizeExecutionPathKey(k string) string {
	if runtime.GOOS != "windows" || !IsDriveAbsoluteExecutionPath(k) {
		return k
	}
	if k[0] >= 'a' && k[0] <= 'z' {
		b := []byte(k)
		b[0] = b[0] - ('a' - 'A')
		return string(b)
	}
	return k
}

// ValidExecutionFilePath validates protected executionFiles manifest keys:
// either a clean absolute path or a clean project-relative slash path
// without traversal, backslashes, control bytes or non-normalized segments.
// POSIX paths may contain colons. On Windows, colons are only accepted as the
// drive letter of a drive-absolute path; alternate data streams, relative
// colons, drive-relative paths and multiple colons are rejected.
func ValidExecutionFilePath(k string) bool {
	if k == "" || len(k) > 4096 || !utf8.ValidString(k) || strings.TrimSpace(k) != k {
		return false
	}
	if strings.ContainsAny(k, "\\") || strings.ContainsRune(k, 0) || strings.HasSuffix(k, "/") || k == "/" {
		return false
	}
	for _, r := range k {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	if path.Clean(k) != k {
		return false
	}
	if runtime.GOOS == "windows" && strings.Contains(k, ":") {
		if !IsDriveAbsoluteExecutionPath(k) || strings.Contains(k[3:], ":") {
			return false
		}
		return true
	}
	if strings.HasPrefix(k, "/") {
		return true
	}
	if k == "." || k == ".." || strings.HasPrefix(k, "../") {
		return false
	}
	for _, seg := range strings.Split(k, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func SnapshotsEquivalent(a, b *Snapshot) bool {
	if a == nil || b == nil {
		return a == b
	}
	if len(a.Files) != len(b.Files) || len(a.Unsafe) != len(b.Unsafe) {
		return false
	}
	for p, f := range a.Files {
		g, ok := b.Files[p]
		if !ok || f == nil || g == nil || f.Mode != g.Mode || f.Digest != g.Digest {
			return false
		}
	}
	for p, r := range a.Unsafe {
		if b.Unsafe[p] != r {
			return false
		}
	}
	return true
}

var _ = fmt.Sprintf
