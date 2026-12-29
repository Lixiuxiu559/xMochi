package core

import (
	"testing"
	"time"
)

func remoteBase() (RemoteInput, *RemoteInput) {
	service := "s1"
	key := "a"
	rev7, trust4 := 7, 4
	b := BindingSnapshot{Project: "A", HasRecord: true, Service: &service, Key: &key, Revision: &rev7}
	tr := TrustSnapshot{Service: "s1", Exists: true, Trusted: true, Revision: &trust4}
	task := RemoteTask{Project: "A", Binding: b, Trust: tr}
	cur := RemoteCurrent{Binding: b, Trust: tr}
	in := RemoteInput{Task: task, Current: cur, ClockTrusted: true,
		Now: time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC)}
	return in, &in
}

func fact(src, state, obs, valid string, max int) FactRecord {
	return FactRecord{Source: src, Project: "A", Service: "s1", Key: "a", BindingRevision: 7, TrustRevision: 4,
		Issuer: "issuer", ObservedAt: obs, ValidUntil: valid, State: state,
		MaxDurationSeconds: max, Trusted: true, FromScopeDir: true}
}

func TestRemoteUnavailableWithCredentialInvalid(t *testing.T) {
	in, _ := remoteBase()
	in.OpsFacts = []FactRecord{fact("ops", "unavailable", "2026-12-29T08:00:00Z", "2026-12-29T08:05:00Z", 600)}
	in.CredFacts = []FactRecord{fact("cred", "credential_invalid", "2026-12-29T07:59:00Z", "2026-12-29T08:02:00Z", 600)}
	r := ResolveRemote(in)
	if r.State != "unavailable" || len(r.Reasons) != 2 || r.Reasons[0] != "unavailable" || r.Reasons[1] != "credential_invalid" {
		t.Fatalf("08:00 wrong: %+v", r)
	}
	if r.ObservedAt == nil || *r.ObservedAt != "2026-12-29T08:00:00Z" || r.ValidUntil == nil || *r.ValidUntil != "2026-12-29T08:05:00Z" {
		t.Fatalf("08:00 times wrong: %+v", r)
	}
	if r.Service == nil || *r.Service != "s1" || r.BindingRevision == nil || *r.BindingRevision != 7 || r.TrustRevision == nil || *r.TrustRevision != 4 {
		t.Fatalf("fixed target fields wrong: %+v", r)
	}
	// 08:02: credential fact expired exactly at validUntil, service remains.
	in.Now = time.Date(2026, 12, 29, 8, 2, 0, 0, time.UTC)
	r = ResolveRemote(in)
	if r.State != "unavailable" || len(r.Reasons) != 1 || r.Reasons[0] != "unavailable" || *r.ValidUntil != "2026-12-29T08:05:00Z" {
		t.Fatalf("08:02 wrong: %+v", r)
	}
	// 08:05: both expired -> fact_expired, times null.
	in.Now = time.Date(2026, 12, 29, 8, 5, 0, 0, time.UTC)
	r = ResolveRemote(in)
	if r.State != "unverified" || len(r.Reasons) != 1 || r.Reasons[0] != "fact_expired" || r.ObservedAt != nil || r.ValidUntil != nil {
		t.Fatalf("08:05 wrong: %+v", r)
	}
}

func TestRemoteRevokedAndChangedPriority(t *testing.T) {
	in, _ := remoteBase()
	// Current binding revision 8 and trust revoked revision 5.
	rev8, rev5 := 8, 5
	in.Current.Binding.Revision = &rev8
	in.Current.Trust.Revision = &rev5
	in.Current.Trust.Revoked = true
	in.Current.Trust.Trusted = false
	r := ResolveRemote(in)
	if r.State != "untrusted" {
		t.Fatalf("want untrusted, got %+v", r)
	}
	wantReasons := []string{"trust_revoked", "binding_changed", "trust_changed"}
	if len(r.Reasons) != len(wantReasons) {
		t.Fatalf("reasons = %v", r.Reasons)
	}
	for i := range wantReasons {
		if r.Reasons[i] != wantReasons[i] {
			t.Fatalf("reasons = %v", r.Reasons)
		}
	}
	if *r.Service != "s1" || *r.Key != "a" || *r.BindingRevision != 7 || *r.TrustRevision != 4 || r.ObservedAt != nil || r.ValidUntil != nil {
		t.Fatalf("old fixed fields must remain: %+v", r)
	}
	// Only binding revision changes with trust intact.
	in2, _ := remoteBase()
	in2.Current.Binding.Revision = &rev8
	r = ResolveRemote(in2)
	if r.State != "changed" || len(r.Reasons) != 1 || r.Reasons[0] != "binding_changed" {
		t.Fatalf("binding changed wrong: %+v", r)
	}
}

func TestRemoteUnboundMissingAmbiguousAndClock(t *testing.T) {
	in, _ := remoteBase()
	in.Task.Binding.Service, in.Task.Binding.Key = nil, nil
	in.Current.Binding = in.Task.Binding
	r := ResolveRemote(in)
	if r.State != "unbound" || len(r.Reasons) != 1 || r.Reasons[0] != "unbound" || r.Service != nil || r.Key != nil || r.TrustRevision != nil {
		t.Fatalf("unbound wrong: %+v", r)
	}
	// Missing trust -> untrusted trust_missing.
	in2, _ := remoteBase()
	in2.Current.Trust = TrustSnapshot{Service: "s1"}
	in2.Task.Trust = TrustSnapshot{Service: "s1"}
	r = ResolveRemote(in2)
	if r.State != "untrusted" || len(r.Reasons) != 1 || r.Reasons[0] != "trust_missing" {
		t.Fatalf("trust_missing wrong: %+v", r)
	}
	// Ambiguous target.
	in3, _ := remoteBase()
	in3.Current.Binding.Ambiguous = true
	r = ResolveRemote(in3)
	if r.State != "ambiguous" || len(r.Reasons) != 1 || r.Reasons[0] != "ambiguous_target" || r.Service != nil || r.Key != nil || r.TrustRevision != nil {
		t.Fatalf("ambiguous wrong: %+v", r)
	}
	// Clock regression suppresses timed facts.
	in4, _ := remoteBase()
	in4.ClockRegressed = true
	in4.OpsFacts = []FactRecord{fact("ops", "unavailable", "2026-12-29T08:00:00Z", "2026-12-29T08:05:00Z", 600)}
	r = ResolveRemote(in4)
	if r.State != "unverified" || len(r.Reasons) != 1 || r.Reasons[0] != "clock_unverified" {
		t.Fatalf("clock_unverified wrong: %+v", r)
	}
}

func TestRemoteFactConflictAndReasons(t *testing.T) {
	in, _ := remoteBase()
	in.CredFacts = []FactRecord{
		fact("cred", "credential_invalid", "2026-12-29T07:59:00Z", "2026-12-29T08:02:00Z", 600),
		fact("cred", "credential_missing", "2026-12-29T07:59:00Z", "2026-12-29T08:02:00Z", 600),
	}
	r := ResolveRemote(in)
	if r.State != "unverified" || len(r.Reasons) != 1 || r.Reasons[0] != "fact_conflict" || r.ObservedAt != nil {
		t.Fatalf("fact_conflict wrong: %+v", r)
	}
	// Invalid/missing/mismatch/future/expired reasons in priority order.
	in2, _ := remoteBase()
	in2.OpsFacts = []FactRecord{
		func() FactRecord {
			f := fact("ops", "unavailable", "2026-12-29T08:00:00Z", "2026-12-29T08:05:00Z", 600)
			f.BindingRevision = 9
			return f
		}(),
		func() FactRecord {
			f := fact("ops", "unavailable", "2026-12-29T09:00:00Z", "2026-12-29T09:05:00Z", 600)
			return f
		}(),
	}
	r = ResolveRemote(in2)
	if r.State != "unverified" || len(r.Reasons) != 2 || r.Reasons[0] != "fact_mismatch" || r.Reasons[1] != "fact_future" {
		t.Fatalf("fact error priority wrong: %+v", r)
	}
	// No records -> fact_missing.
	in3, _ := remoteBase()
	r = ResolveRemote(in3)
	if r.State != "unverified" || len(r.Reasons) != 1 || r.Reasons[0] != "fact_missing" {
		t.Fatalf("fact_missing wrong: %+v", r)
	}
	// Unrelated project record ignored -> fact_missing.
	in4, _ := remoteBase()
	other := fact("ops", "unavailable", "2026-12-29T08:00:00Z", "2026-12-29T08:05:00Z", 600)
	other.Project = "B"
	other.FromScopeDir = false
	in4.OpsFacts = []FactRecord{other}
	r = ResolveRemote(in4)
	if r.State != "unverified" || len(r.Reasons) != 1 || r.Reasons[0] != "fact_missing" {
		t.Fatalf("other project should be ignored: %+v", r)
	}
	// Canonical UTC + fractional trimming.
	in5, _ := remoteBase()
	in5.Now = time.Date(2026, 12, 29, 8, 1, 0, 0, time.UTC)
	in5.OpsFacts = []FactRecord{fact("ops", "unavailable", "2026-12-29T16:00:00.500000+08:00", "2026-12-29T16:05:00.250+08:00", 600)}
	r = ResolveRemote(in5)
	if r.ObservedAt == nil || *r.ObservedAt != "2026-12-29T08:00:00.5Z" || r.ValidUntil == nil || *r.ValidUntil != "2026-12-29T08:05:00.25Z" {
		t.Fatalf("time normalization wrong: %+v %v %v", r, r.ObservedAt, r.ValidUntil)
	}
}
