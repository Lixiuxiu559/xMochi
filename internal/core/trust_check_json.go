package core

import "encoding/json"

// MarshalJSON keeps the optional scope visible for new project-metric
// JSON-v1 bindings while preserving the existing field shape for all other
// trust checks.
func (t TrustCheck) MarshalJSON() ([]byte, error) {
	type alias TrustCheck
	if t.ProjectMetric == nil || len(t.Scope) > 0 {
		return json.Marshal(alias(t))
	}
	raw, err := json.Marshal(alias(t))
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	m["scope"] = []string{}
	return json.Marshal(m)
}
