package core

import "time"

type SnapshotFile struct {
	Path    string
	Mode    string
	Digest  string
	Content []byte
}

type Snapshot struct {
	Files  map[string]*SnapshotFile
	Unsafe map[string]string
	Mode   string
}

func (s *Snapshot) Manifest() map[string]string {
	m := make(map[string]string, len(s.Files))
	for p, f := range s.Files {
		m[p] = f.Digest
	}
	return m
}

type CaptureResult struct {
	Scope       PlanScope
	Snapshot    *Snapshot
	InvalidBase bool
	BadScope    bool
	Err         *Error
	Layers      map[string][]string
	NetChanges  []string
	GitAware    bool
	BaseKind    string
	IndexSig    string
	// Fixed reference values observed when this run planned its input. Drift
	// checks compare current resolutions against these values even when file
	// manifests/contents remain identical.
	HeadCommit    string
	TargetCommit  string
	BaseArgCommit string
}

type DriftResult struct {
	ChangedPaths []string
	RefsChanged  bool
	IndexChanged bool
	AllAffected  bool
	Err          error
}

type ExecSpec struct {
	Dir         string
	ScratchRoot string
	Argv        []string
	Timeout     time.Duration
	Grace       time.Duration
	MaxStdout   int64
	MaxStderr   int64
	Cancel      <-chan struct{}
	// ExtraEnv supplies narrowly scoped variables to this child only. Local
	// check commands leave it empty; remote scanning uses it for its own token.
	ExtraEnv []string
	// Executable, when set by an authorization boundary, fixes the actual
	// executable path resolved and verified by the caller instead of letting
	// the process boundary re-resolve argv[0].
	Executable string
	// ExpectedIdentity re-checks the fixed executable object immediately
	// before spawning it.
	ExpectedIdentity *ToolIdentity
	// AfterStart is invoked exactly once after the process has started (or
	// when startup aborts before spawning), releasing any short read lock held
	// across the authorization/start critical section.
	AfterStart func()
}

type ExecResult struct {
	ExitCode           int
	HasExit            bool
	MissingTool        bool
	StartError         string
	TimedOut           bool
	Canceled           bool
	OutputLimit        bool
	ProcessLeak        bool
	CleanupUnconfirmed bool
	Stdout             []byte
	Stderr             []byte
	StderrTruncated    bool
	ExecTmp            string
	LeftoverDir        string
	BoundaryNote       string
}

type Receipt struct {
	Schema       int               `json:"schema"`
	Project      string            `json:"project"`
	Run          string            `json:"run"`
	Check        string            `json:"check"`
	Module       string            `json:"module"`
	Analysis     string            `json:"analysis"`
	Rule         string            `json:"rule"`
	Version      string            `json:"version"`
	Input        string            `json:"input"`
	Tool         string            `json:"tool"`
	Producer     string            `json:"producer"`
	Generation   int               `json:"generation"`
	Profile      string            `json:"profile"`
	Started      string            `json:"started"`
	Finished     string            `json:"finished"`
	ChildExit    int               `json:"childExit"`
	Complete     bool              `json:"complete"`
	Report       string            `json:"report"`
	ReportDigest string            `json:"reportDigest"`
	Artifacts    []ReceiptArtifact `json:"artifacts,omitempty"`
}

type ReceiptArtifact struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
	Kind   string `json:"kind"`
}

type ReceiptEvidence struct {
	Receipt      *Receipt
	ReceiptRaw   []byte
	Report       *Report
	ReportRaw    []byte
	InputRaw     []byte
	ReportPath   string
	Dir          string
	Producer     string
	ProducerRoot string
	Registration *Registration
	Artifacts    map[string]ReceiptArtifact
}
