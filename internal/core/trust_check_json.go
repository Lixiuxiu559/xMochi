package core

import "encoding/json"

// MarshalJSON keeps the optional scope visible for new project-metric
// JSON-v1 bindings while preserving the existing field shape for all other
// trust checks. For project-metric entries the exact JSON produced by the
// struct alias is kept verbatim and `"scope":[]` is injected before the closing
// brace, so large integers such as ToolIdentity.ModTimeNanos never pass through
// float64 via map[string]any.
func (t TrustCheck) MarshalJSON() ([]byte, error) {
	type alias TrustCheck
	raw, err := json.Marshal(alias(t))
	if err != nil {
		return nil, err
	}
	if t.ProjectMetric == nil || len(t.Scope) > 0 {
		return raw, nil
	}
	if len(raw) < 2 || raw[0] != '{' || raw[len(raw)-1] != '}' {
		return raw, nil
	}
	out := make([]byte, 0, len(raw)+len(`"scope":[],`))
	out = append(out, raw[:len(raw)-1]...)
	out = append(out, ',')
	out = append(out, `"scope":[]}`...)
	return out, nil
}
