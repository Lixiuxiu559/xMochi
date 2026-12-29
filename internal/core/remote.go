package core

import (
	"regexp"
	"time"
)

// Remote resolver implementing deterministic, no-probe offline status
// evaluation for remote service facts.

type BindingSnapshot struct {
	Project    string
	HasRecord  bool
	Service    *string
	Key        *string
	Revision   *int
	Ambiguous  bool
	Unverified bool
}

type TrustSnapshot struct {
	Service    string
	Exists     bool
	Trusted    bool
	Revoked    bool
	Revision   *int
	Unverified bool
}

type RemoteTask struct {
	Project  string
	Binding  BindingSnapshot
	Trust    TrustSnapshot // trust snapshot for the fixed binding service
	Identity string
}

type RemoteCurrent struct {
	Binding  BindingSnapshot
	Trust    TrustSnapshot // trust snapshot for the fixed service
	Identity string
}

type RemoteInput struct {
	Task           RemoteTask
	Current        RemoteCurrent
	OpsFacts       []FactRecord
	CredFacts      []FactRecord
	ClockTrusted   bool
	ClockRegressed bool
	Now            time.Time
}

func fixedRemoteOutput(in RemoteInput, state string, reasons []string, obs, valid *string) RemoteStatus {
	out := RemoteStatus{
		State:   state,
		Reasons: dedupStrings(reasons),
	}
	out.Service = cloneStr(in.Task.Binding.Service)
	out.Key = cloneStr(in.Task.Binding.Key)
	out.BindingRevision = cloneInt(in.Task.Binding.Revision)
	out.TrustRevision = cloneInt(in.Task.Trust.Revision)
	if !remoteTargetOK(in.Task.Binding) {
		out.Service = nil
		out.Key = nil
		out.TrustRevision = nil
	}
	out.ObservedAt = obs
	out.ValidUntil = valid
	if out.Reasons == nil {
		out.Reasons = []string{}
	}
	return out
}

func cloneStr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
func cloneInt(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func dedupStrings(xs []string) []string {
	out := make([]string, 0, len(xs))
	seen := map[string]bool{}
	for _, x := range xs {
		if x == "" || seen[x] {
			continue
		}
		seen[x] = true
		out = append(out, x)
	}
	return out
}

func remoteTargetOK(b BindingSnapshot) bool {
	return b.Service != nil && b.Key != nil && *b.Service != "" && *b.Key != ""
}

func bindingChange(task RemoteTask, cur RemoteCurrent) bool {
	if !task.Binding.HasRecord && !cur.Binding.HasRecord {
		return false
	}
	if remoteTargetOK(task.Binding) {
		if !cur.Binding.HasRecord || !remoteTargetOK(cur.Binding) {
			return true // unbound / cleared target
		}
		if *task.Binding.Service != *cur.Binding.Service || *task.Binding.Key != *cur.Binding.Key {
			return true
		}
	}
	if task.Binding.Revision != nil && cur.Binding.Revision != nil && *task.Binding.Revision != *cur.Binding.Revision {
		return true
	}
	return false
}

func trustChange(task RemoteTask, cur RemoteCurrent) bool {
	if task.Trust.Revision != nil && cur.Trust.Revision != nil && *task.Trust.Revision != *cur.Trust.Revision {
		return true
	}
	if task.Trust.Exists && !cur.Trust.Exists {
		return true
	}
	return false
}

func changeReasons(task RemoteTask, cur RemoteCurrent) []string {
	var reasons []string
	if bindingChange(task, cur) {
		reasons = append(reasons, "binding_changed")
	}
	if trustChange(task, cur) {
		reasons = append(reasons, "trust_changed")
	}
	if task.Identity != "" && cur.Identity != "" && task.Identity != cur.Identity {
		reasons = append(reasons, "identity_changed")
	}
	return reasons
}

func ResolveRemote(in RemoteInput) RemoteStatus {
	t := in.Task
	cur := in.Current
	// 1 ambiguous
	if t.Binding.Ambiguous || cur.Binding.Ambiguous {
		out := fixedRemoteOutput(in, "ambiguous", []string{"ambiguous_target"}, nil, nil)
		out.Service = nil
		out.Key = nil
		out.TrustRevision = nil
		return out
	}
	taskHasTarget := remoteTargetOK(t.Binding)
	if !taskHasTarget {
		if t.Binding.Unverified {
			out := fixedRemoteOutput(in, "unverified", []string{"binding_unverified"}, nil, nil)
			out.Service = nil
			out.Key = nil
			out.TrustRevision = nil
			return out
		}
		// 4 unbound: pure local, no remote target is involved.
		return fixedRemoteOutput(in, "unbound", []string{"unbound"}, nil, nil)
	}

	trustState := remoteTrustState(t, cur)
	// 2 untrusted (with provable change reasons appended)
	if trustState == "trust_revoked" || trustState == "trust_missing" {
		reasons := []string{trustState}
		reasons = append(reasons, changeReasons(t, cur)...)
		return fixedRemoteOutput(in, "untrusted", reasons, nil, nil)
	}
	if trustState == "trust_unverified" {
		// Provable change reasons take priority over unverified facts.
		if ch := changeReasons(t, cur); len(ch) > 0 {
			return fixedRemoteOutput(in, "changed", ch, nil, nil)
		}
		return fixedRemoteOutput(in, "unverified", []string{"trust_unverified"}, nil, nil)
	}
	if cur.Binding.Unverified {
		if ch := changeReasons(t, cur); len(ch) > 0 {
			return fixedRemoteOutput(in, "changed", ch, nil, nil)
		}
		return fixedRemoteOutput(in, "unverified", []string{"binding_unverified"}, nil, nil)
	}
	// 3 changed
	if ch := changeReasons(t, cur); len(ch) > 0 {
		return fixedRemoteOutput(in, "changed", ch, nil, nil)
	}
	// 7-10 facts
	if !in.ClockTrusted || in.ClockRegressed {
		return fixedRemoteOutput(in, "unverified", []string{"clock_unverified"}, nil, nil)
	}
	opsValid, opsErrs, opsCandidates := evalFacts(in.OpsFacts, t, in.Now, func(s string) bool { return s == "unavailable" })
	credValid, credErrs, credCandidates := evalFacts(in.CredFacts, t, in.Now, func(s string) bool {
		return s == "credential_missing" || s == "credential_invalid"
	})
	// 7 fact_conflict: multiple mutually exclusive currently valid facts in one source class.
	if len(opsValid) > 1 || len(credValid) > 1 {
		return fixedRemoteOutput(in, "unverified", []string{"fact_conflict"}, nil, nil)
	}
	// 8 unavailable (with optional cred reason appended)
	if len(opsValid) == 1 {
		ov := opsValid[0]
		reasons := []string{"unavailable"}
		if len(credValid) == 1 {
			reasons = append(reasons, credValid[0].State)
		}
		obs := FormatRFC3339UTC(ov.ObservedAt)
		valid := FormatRFC3339UTC(ov.ValidUntil)
		return fixedRemoteOutput(in, "unavailable", reasons, &obs, &valid)
	}
	// 9 credential missing/invalid
	if len(credValid) == 1 {
		cv := credValid[0]
		obs := FormatRFC3339UTC(cv.ObservedAt)
		valid := FormatRFC3339UTC(cv.ValidUntil)
		return fixedRemoteOutput(in, cv.State, []string{cv.State}, &obs, &valid)
	}
	// 10 unverified errors in priority order.
	if opsCandidates == 0 && credCandidates == 0 {
		return fixedRemoteOutput(in, "unverified", []string{"fact_missing"}, nil, nil)
	}
	allErrs := append(append([]string{}, opsErrs...), credErrs...)
	reasons := filterFactErrors(allErrs)
	if len(reasons) == 0 {
		reasons = []string{"fact_missing"}
	}
	return fixedRemoteOutput(in, "unverified", reasons, nil, nil)
}

type validFact struct {
	ObservedAt time.Time
	ValidUntil time.Time
	State      string
	Fact       FactRecord
}

func evalFacts(facts []FactRecord, t RemoteTask, now time.Time, want func(string) bool) ([]validFact, []string, int) {
	var valid []validFact
	var errs []string
	candidates := 0
	for _, f := range facts {
		if !f.FromScopeDir && f.Project != "" && f.Project != t.Project {
			continue // unrelated project records are ignored completely
		}
		candidates++
		if !f.Trusted {
			errs = append(errs, "fact_untrusted")
			continue
		}
		if f.ReadError != "" {
			errs = append(errs, "fact_invalid")
			continue
		}
		if f.Project != t.Project || t.Binding.Service == nil || t.Binding.Key == nil ||
			f.Service != *t.Binding.Service || f.Key != *t.Binding.Key ||
			(t.Binding.Revision != nil && f.BindingRevision != *t.Binding.Revision) ||
			(t.Trust.Revision != nil && f.TrustRevision != *t.Trust.Revision) ||
			(t.Identity != "" && f.Identity != "" && f.Identity != t.Identity) {
			errs = append(errs, "fact_mismatch")
			continue
		}
		if f.Issuer == "" || f.MaxDurationSeconds <= 0 || !want(f.State) {
			errs = append(errs, "fact_invalid")
			continue
		}
		obs, ok1 := ParseFactTime(f.ObservedAt)
		validUntil, ok2 := ParseFactTime(f.ValidUntil)
		if !ok1 || !ok2 {
			errs = append(errs, "fact_invalid")
			continue
		}
		dur := validUntil.Sub(obs)
		if dur <= 0 || dur > time.Duration(f.MaxDurationSeconds)*time.Second {
			errs = append(errs, "fact_invalid")
			continue
		}
		if obs.After(now) {
			errs = append(errs, "fact_future")
			continue
		}
		if !now.Before(validUntil) {
			errs = append(errs, "fact_expired")
			continue
		}
		valid = append(valid, validFact{ObservedAt: obs, ValidUntil: validUntil, State: f.State, Fact: f})
	}
	return valid, errs, candidates
}

func filterFactErrors(errs []string) []string {
	order := []string{"fact_untrusted", "fact_mismatch", "fact_invalid", "fact_future", "fact_expired"}
	set := map[string]bool{}
	for _, e := range errs {
		set[e] = true
	}
	out := []string{}
	for _, o := range order {
		if set[o] {
			out = append(out, o)
		}
	}
	return out
}

func remoteTrustState(t RemoteTask, cur RemoteCurrent) string {
	if cur.Trust.Unverified {
		return "trust_unverified"
	}
	if cur.Trust.Exists {
		if cur.Trust.Revoked {
			return "trust_revoked"
		}
		if cur.Trust.Trusted {
			return ""
		}
		return "trust_missing"
	}
	if t.Trust.Unverified {
		return "trust_unverified"
	}
	if t.Trust.Exists {
		if t.Trust.Revoked {
			return "trust_revoked"
		}
		if t.Trust.Trusted {
			return ""
		}
		return "trust_missing"
	}
	return "trust_missing"
}

var rfc3339WithZone = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$`)

func ParseFactTime(s string) (time.Time, bool) {
	if !rfc3339WithZone.MatchString(s) {
		return time.Time{}, false
	}
	tm, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, false
	}
	return tm, true
}

func FormatRFC3339UTC(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}
