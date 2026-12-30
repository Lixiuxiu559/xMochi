package winapi

import (
	"errors"
	"fmt"
)

// ErrUnsafeACL reports a protected path whose ACL violates the required
// owner-only access policy.
var ErrUnsafeACL = errors.New("path ACL allows untrusted writes")

// ACLEntry is the platform-independent representation of one DACL ACE used by
// the owner-only access policy checks.
type ACLEntry struct {
	Allowed   bool // ACCESS_ALLOWED_ACE / ACCESS_ALLOWED_OBJECT_ACE
	SID       string
	Mask      uint32
	Inherited bool
	// UnsafeAllow marks an ACE type that may grant access but cannot be
	// safely evaluated (callback allow, compound/object variants, unknown or
	// malformed semantic types). Credential read policy rejects it
	// conservatively while ordinary write policy keeps its prior behavior.
	UnsafeAllow bool
}

// ACLPolicyOptions selects which access classes must be restricted to trusted
// principals (the current user, SYSTEM, Administrators, CREATOR OWNER and
// OWNER RIGHTS). Ordinary protected paths only require write restriction;
// credential files additionally require read restriction.
type ACLPolicyOptions struct {
	RequireOwnerOnlyWrite bool
	RequireOwnerOnlyRead  bool
}

// Write-capable access rights preserved from the existing protected-path check.
const aclWriteMask = 0x00000002 | 0x00000004 | 0x00000010 | 0x00000040 | 0x00000100 |
	0x00010000 | 0x00040000 | 0x00080000 | 0x02000000 | 0x10000000 | 0x40000000

// Read-capable access rights including data/EA/attributes, standard read
// control, synchronization, maximum-allowed and generic read/all masks.
const aclReadMask = 0x00000001 | 0x00000008 | 0x00000080 | 0x00020000 |
	0x00100000 | 0x02000000 | 0x10000000 | 0x80000000

func trustedOwnerSID(sid, current string) bool {
	if sid == current {
		return true
	}
	switch sid {
	case "S-1-5-18", // SYSTEM
		"S-1-5-32-544", // BUILTIN\Administrators
		"S-1-3-0",      // CREATOR OWNER
		"S-1-3-4":      // OWNER RIGHTS
		return true
	}
	return false
}

// EvaluateACLPolicy is the pure ACL decision used by both the existing write
// restriction check and the dedicated credential read restriction check. It
// conservatively rejects any allowed ACE for an untrusted SID; inherited ACEs
// are evaluated exactly like explicit ACEs.
func EvaluateACLPolicy(ownerSID, currentSID string, daclPresent bool, entries []ACLEntry, policy ACLPolicyOptions) error {
	if ownerSID == "" {
		return fmt.Errorf("%w: missing owner", ErrUnsafeACL)
	}
	if currentSID == "" {
		return fmt.Errorf("%w: cannot determine current user SID", ErrUnsafeACL)
	}
	if !trustedOwnerSID(ownerSID, currentSID) {
		return fmt.Errorf("%w: owner %s is not the current user", ErrUnsafeACL, ownerSID)
	}
	if !daclPresent {
		return fmt.Errorf("%w: null DACL", ErrUnsafeACL)
	}
	for _, e := range entries {
		if e.UnsafeAllow {
			if policy.RequireOwnerOnlyRead {
				return fmt.Errorf("%w: ACE type cannot be safely evaluated for read restriction", ErrUnsafeACL)
			}
			// Ordinary write-only protected paths keep their previous behavior
			// of ignoring ACE types they do not classify.
			continue
		}
		if !e.Allowed {
			continue // denied ACEs do not grant access in this conservative model
		}
		writeRelevant := policy.RequireOwnerOnlyWrite && e.Mask&aclWriteMask != 0
		readRelevant := policy.RequireOwnerOnlyRead && e.Mask&aclReadMask != 0
		if !writeRelevant && !readRelevant {
			continue
		}
		if e.SID == "" {
			return fmt.Errorf("%w: null SID", ErrUnsafeACL)
		}
		if trustedOwnerSID(e.SID, currentSID) {
			continue
		}
		if writeRelevant {
			return fmt.Errorf("%w: ACE grants write to %s", ErrUnsafeACL, e.SID)
		}
		if readRelevant {
			return fmt.Errorf("%w: ACE grants read to %s", ErrUnsafeACL, e.SID)
		}
	}
	return nil
}
