package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// ComputePlanDigest hashes the canonical JSON of a plan excluding its digest
// field. The JSON encoder sorts map keys, so this is deterministic across runs.
func ComputePlanDigest(p *Plan) string {
	c := *p
	c.Digest = ""
	b, _ := json.Marshal(&c)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func ComputeSnapshotDigest(project, requested, actual string, target, base *string, files map[string]string, policy string) string {
	type fileEnt struct {
		P string `json:"p"`
		D string `json:"d"`
	}
	var list []fileEnt
	for p, d := range files {
		list = append(list, fileEnt{P: p, D: d})
	}
	// sort by path byte order
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j].P < list[j-1].P; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
	obj := map[string]any{
		"schema":        "snapshot/v1",
		"project":       project,
		"requested":     requested,
		"actual":        actual,
		"target":        target,
		"base":          base,
		"policyVersion": policy,
		"files":         list,
	}
	b, _ := json.Marshal(obj)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
