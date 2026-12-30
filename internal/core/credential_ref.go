package core

import (
	"sort"
	"strconv"
	"strings"
)

// CredentialReferenceDigest returns a stable, non-secret digest identifying a
// scoped credential record (project/service/key/identity/permission scopes/
// token reference). Callers compare it only in memory; it is never a token or
// secret reference suitable for logs or persisted artifacts.
func CredentialReferenceDigest(rec *CredentialRecord) string {
	if rec == nil {
		return ""
	}
	scopes := append([]string(nil), rec.Scopes...)
	sort.Strings(scopes)
	parts := []string{rec.Project, rec.Service, rec.Key, rec.Identity, strings.Join(scopes, "\x00"), rec.Token}
	var b strings.Builder
	b.WriteString("xmochi-credential-ref-v1")
	for _, p := range parts {
		b.WriteByte(0)
		b.WriteString(strconv.Itoa(len(p)))
		b.WriteByte(':')
		b.WriteString(p)
	}
	return DigestBytes([]byte(b.String()))
}
