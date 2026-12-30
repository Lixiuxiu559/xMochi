package winapi

import (
	"errors"
	"strings"
	"testing"
)

func TestEvaluateACLPolicySynthetic(t *testing.T) {
	const (
		owner   = "S-1-5-21-1000-1001"
		other   = "S-1-5-21-1000-2002"
		system  = "S-1-5-18"
		admins  = "S-1-5-32-544"
		creator = "S-1-3-0"
	)
	readWrite := ACLPolicyOptions{RequireOwnerOnlyWrite: true, RequireOwnerOnlyRead: true}
	writeOnly := ACLPolicyOptions{RequireOwnerOnlyWrite: true}
	readOnly := ACLPolicyOptions{RequireOwnerOnlyRead: true}
	allowed := func(sid string, mask uint32, inherited bool) ACLEntry {
		return ACLEntry{Allowed: true, SID: sid, Mask: mask, Inherited: inherited}
	}

	allowCases := []struct {
		name    string
		owner   string
		entries []ACLEntry
	}{
		{"owner full control", owner, []ACLEntry{allowed(owner, 0x10000000, false)}},
		{"trusted system and administrators", owner, []ACLEntry{
			allowed(owner, 0x80000000, false),
			allowed(system, 0x10000000, true),
			allowed(admins, 0x80000000, false),
			allowed(creator, 0x1, true),
		}},
		{"empty dacl denies all", owner, nil},
		{"denied untrusted read ignored like existing model", owner, []ACLEntry{
			{Allowed: false, SID: other, Mask: 0x80000000},
			allowed(owner, 0x80000000, false),
		}},
		{"untrusted write only does not fail read-only check", owner, []ACLEntry{
			allowed(owner, 0x80000000, false),
			allowed(other, 0x2, true),
		}},
	}
	for _, tc := range allowCases {
		t.Run("allow/"+tc.name, func(t *testing.T) {
			policy := readWrite
			if tc.name == "untrusted write only does not fail read-only check" {
				policy = readOnly
			}
			if err := EvaluateACLPolicy(tc.owner, owner, true, tc.entries, policy); err != nil {
				t.Fatalf("expected allow: %v", err)
			}
		})
	}
	t.Run("allow/ordinary write policy ignores callback or unknown ACE types", func(t *testing.T) {
		entries := []ACLEntry{allowed(owner, 0x80000000, false), {UnsafeAllow: true, Inherited: true}}
		if err := EvaluateACLPolicy(owner, owner, true, entries, writeOnly); err != nil {
			t.Fatalf("ordinary write policy behavior changed for unclassified ACE: %v", err)
		}
	})

	denyCases := []struct {
		name    string
		owner   string
		dacl    bool
		entries []ACLEntry
		policy  ACLPolicyOptions
		want    string
	}{
		{"untrusted read data", owner, true, []ACLEntry{allowed(other, 0x1, false)}, readOnly, "grants read"},
		{"untrusted generic read", owner, true, []ACLEntry{allowed(other, 0x80000000, false)}, readWrite, "grants read"},
		{"untrusted read control", owner, true, []ACLEntry{allowed(other, 0x20000, false)}, readOnly, "grants read"},
		{"untrusted generic all", owner, true, []ACLEntry{allowed(other, 0x10000000, false)}, readOnly, "grants read"},
		{"untrusted inherited read", owner, true, []ACLEntry{allowed(other, 0x80, true)}, readOnly, "grants read"},
		{"untrusted write only rejected by write policy", owner, true, []ACLEntry{allowed(other, 0x2, false)}, writeOnly, "grants write"},
		{"untrusted full rejected by either", owner, true, []ACLEntry{allowed(other, 0x40000000, false)}, readOnly, ""},
		{"null dacl", owner, false, nil, readWrite, "null DACL"},
		{"owner missing", "", true, nil, readWrite, "missing owner"},
		{"owner not current", other, true, nil, readWrite, "owner"},
		{"current sid missing", owner, true, []ACLEntry{allowed(owner, 0x80000000, false)}, readWrite, "current user SID"},
		{"callback allow explicit", owner, true, []ACLEntry{allowed(owner, 0x80000000, false), {UnsafeAllow: true}}, readOnly, "cannot be safely evaluated"},
		{"callback allow inherited", owner, true, []ACLEntry{allowed(owner, 0x80000000, false), {UnsafeAllow: true, Inherited: true}}, readWrite, "cannot be safely evaluated"},
		{"callback allow zero mask still conservatively rejected", owner, true, []ACLEntry{{UnsafeAllow: true}}, readOnly, "cannot be safely evaluated"},
		{"unknown potential grant ACE", owner, true, []ACLEntry{{UnsafeAllow: true, Inherited: true}}, readOnly, "cannot be safely evaluated"},
	}
	for _, tc := range denyCases {
		t.Run("deny/"+tc.name, func(t *testing.T) {
			if tc.name == "untrusted full rejected by either" {
				// 0x40000000 is GENERIC_WRITE (write only); read-only policy
				// must not reject it, write policy must.
				if err := EvaluateACLPolicy(tc.owner, owner, tc.dacl, tc.entries, readOnly); err != nil {
					t.Fatalf("write-only right rejected by read-only policy: %v", err)
				}
				if err := EvaluateACLPolicy(tc.owner, owner, tc.dacl, tc.entries, writeOnly); err == nil || !errors.Is(err, ErrUnsafeACL) || !strings.Contains(err.Error(), "grants write") {
					t.Fatalf("write-only right not rejected by write policy: %v", err)
				}
				return
			}
			cur := owner
			if tc.name == "current sid missing" {
				cur = ""
			}
			err := EvaluateACLPolicy(tc.owner, cur, tc.dacl, tc.entries, tc.policy)
			if err == nil || !errors.Is(err, ErrUnsafeACL) || (tc.want != "" && !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("expected %q rejection, got %v", tc.want, err)
			}
		})
	}
}
