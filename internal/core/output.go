package core

import "encoding/json"

// MarshalJSON emits payload fields only when a scope (or explicit payload
// marker) is present; parse/usage errors therefore contain exactly the public
// fields while scoped failures include null snapshot/baseline and empty items.
func (o CheckOutput) MarshalJSON() ([]byte, error) {
	m := map[string]any{
		"schema":  o.Schema,
		"command": o.Command,
		"run":     o.Run,
		"project": o.Project,
		"status":  o.Status,
		"exit":    o.Exit,
		"reasons": nonNilStrings(o.Reasons),
	}
	if o.Notice != "" {
		m["notice"] = o.Notice
	}
	if o.Scope != nil {
		m["scope"] = o.Scope
		if o.Snapshot != nil {
			m["snapshot"] = *o.Snapshot
		} else {
			m["snapshot"] = nil
		}
		if o.Baseline == nil {
			m["baseline"] = nil
		} else {
			m["baseline"] = o.Baseline
		}
		if o.Remote == nil {
			m["remote"] = nil
		} else {
			m["remote"] = o.Remote
		}
		if o.RemoteRun != nil {
			m["remoteRun"] = o.RemoteRun
		}
		if o.Items == nil {
			m["items"] = []Item{}
		} else {
			m["items"] = o.Items
		}
	}
	return json.Marshal(m)
}

func nonNilStrings(xs []string) []string {
	if xs == nil {
		return []string{}
	}
	return xs
}
