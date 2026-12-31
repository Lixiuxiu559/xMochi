package core

// UninstallItem is one path shown in the uninstall plan/result. Action is the
// reviewed intent ("delete" or "retain"); Status is the observed outcome after
// execution (planned, deleted, pending_cleanup, failed, retained, skipped).
type UninstallItem struct {
	Path    string `json:"path"`
	Kind    string `json:"kind"`
	Action  string `json:"action"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

// UninstallProblem is a pre-execution validation failure tied to one path.
type UninstallProblem struct {
	Code    string `json:"code"`
	Path    string `json:"path"`
	Message string `json:"message"`
}

// UninstallOutput is the public CLI result for `xmochi uninstall`.
type UninstallOutput struct {
	Schema         int                `json:"schema"`
	Command        string             `json:"command"`
	Run            string             `json:"run"`
	Project        *string            `json:"project"`
	Status         string             `json:"status"`
	Exit           int                `json:"exit"`
	Reasons        []string           `json:"reasons"`
	Purge          bool               `json:"purge"`
	Result         string             `json:"result"`
	Message        string             `json:"message,omitempty"`
	Executable     string             `json:"executable,omitempty"`
	StateDir       string             `json:"stateDir,omitempty"`
	CacheDir       string             `json:"cacheDir,omitempty"`
	Projects       []string           `json:"projects,omitempty"`
	Impact         []string           `json:"impact,omitempty"`
	Items          []UninstallItem    `json:"items"`
	Retained       []string           `json:"retained,omitempty"`
	Problems       []UninstallProblem `json:"problems,omitempty"`
	PendingCleanup []string           `json:"pendingCleanup,omitempty"`
	Recovery       string             `json:"recovery,omitempty"`
}
