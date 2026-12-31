package core

// Core value types shared by the orchestration layer, adapters and pure
// decision code. No type in this package performs I/O.

type Module struct {
	ID        string    `json:"id"`
	Root      string    `json:"root"`
	DependsOn *[]string `json:"dependsOn"` // nil encodes JSON null (unknown dependencies)
}

func (m Module) DepsKnown() bool { return m.DependsOn != nil }

type MetricReq struct {
	Name     string  `json:"name"`
	Required bool    `json:"required"`
	Unit     string  `json:"unit"`
	Op       *string `json:"op,omitempty"`
	Limit    *string `json:"limit,omitempty"`
}

type AttachmentReq struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type Check struct {
	ID             string          `json:"id"`
	Module         string          `json:"module"`
	Analysis       string          `json:"analysis"`
	Rule           string          `json:"rule"`
	Version        string          `json:"version"`
	Source         *string         `json:"source,omitempty"`
	Required       bool            `json:"required"`
	Scope          []string        `json:"scope"`
	Requires       []string        `json:"requires,omitempty"`
	Argv           []string        `json:"argv"`
	Inputs         []string        `json:"inputs,omitempty"`
	Report         *string         `json:"report"`
	Tests          bool            `json:"tests"`
	FindingExits   []int           `json:"findingExits"`
	Severity       string          `json:"severity"`
	TimeoutSeconds int             `json:"timeoutSeconds"`
	Metrics        []MetricReq     `json:"metrics,omitempty"`
	Attachments    []AttachmentReq `json:"attachments,omitempty"`
	RemoteRequired bool            `json:"remoteRequired,omitempty"`
	// ProjectMetric declares an independent check whose definition is the
	// Sonar project's overall gate metric only. It declares no file scope or
	// coverage claim and must not be used for file-scoped checks.
	ProjectMetric bool `json:"projectMetric,omitempty"`
}

type Config struct {
	Schema  int                `json:"schema"`
	Project string             `json:"project"`
	Target  *string            `json:"target"`
	Modules []Module           `json:"modules"`
	Checks  []Check            `json:"checks"`
	Sonar   *PublicSonarTarget `json:"sonar,omitempty"`
}

// PublicSonarTarget carries only public service/key selection in the
// repository configuration. It never contains credentials and never
// authorizes any remote action by itself.
type PublicSonarTarget struct {
	Service string `json:"service"`
	Key     string `json:"key"`
}

type TrustCheck struct {
	Argv            []string          `json:"argv"`
	Tool            string            `json:"tool"`
	Adapter         string            `json:"adapter"`
	RuleDigest      string            `json:"ruleDigest,omitempty"`
	Profile         string            `json:"profile,omitempty"`
	IdentityVersion string            `json:"identityVersion,omitempty"`
	ToolIdentity    *ToolIdentity     `json:"toolIdentity,omitempty"`
	InputBinding    map[string]string `json:"inputBinding,omitempty"`
	ExecutionFiles  map[string]string `json:"executionFiles,omitempty"`
	Scope           []string          `json:"scope,omitempty"`
	ProjectMetric   *bool             `json:"projectMetric,omitempty"`
	Environment     map[string]string `json:"environment,omitempty"`
	Dependencies    map[string]string `json:"dependencies,omitempty"`
	Severity        string            `json:"severity,omitempty"`
	Required        *bool             `json:"required,omitempty"`
	Tests           *bool             `json:"tests,omitempty"`
	TimeoutSeconds  *int              `json:"timeoutSeconds,omitempty"`
	FindingExits    []int             `json:"findingExits,omitempty"`
	Attachments     []AttachmentReq   `json:"attachments,omitempty"`
	Metrics         []MetricReq       `json:"metrics,omitempty"`
}

type TrustProject struct {
	Root            string                `json:"root"`
	Producer        string                `json:"producer,omitempty"`
	Profile         string                `json:"profile,omitempty"`
	BaselinePath    string                `json:"baselinePath,omitempty"`
	IdentityVersion string                `json:"identityVersion,omitempty"`
	HistoryCommits  []string              `json:"historyCommits,omitempty"`
	Checks          map[string]TrustCheck `json:"checks"`
}

type TrustFile struct {
	Schema   int                     `json:"schema"`
	Projects map[string]TrustProject `json:"projects"`
}

type Registration struct {
	Schema        int      `json:"schema"`
	Project       string   `json:"project"`
	Producer      string   `json:"producer"`
	Generation    int      `json:"generation"`
	Enabled       bool     `json:"enabled"`
	Checks        []string `json:"checks"`
	Profile       string   `json:"profile"`
	MaxAgeSeconds int      `json:"maxAgeSeconds"`
	RevokedRuns   []string `json:"revokedRuns"`
}

// Requirements is the merged effective standard for a check.
type Requirements struct {
	Report         string
	Required       bool
	TestsRequired  bool
	Severity       string
	FindingExits   []int
	Attachments    []AttachmentReq
	Metrics        []MetricReq
	TimeoutSeconds int
}

// ---- machine-readable outputs -------------------------------------------

type Counts struct {
	Existing  int `json:"existing"`
	New       int `json:"new"`
	Fixed     int `json:"fixed"`
	Uncertain int `json:"uncertain"`
}

type Issue struct {
	Class    string `json:"class"`
	Severity string `json:"severity"`
	Path     string `json:"path"`
	Line     *int   `json:"line"`
	Column   *int   `json:"column"`
	Object   string `json:"object"`
	Basis    string `json:"basis"`
	Fix      string `json:"fix"`
}

type MetricOut struct {
	Name   string   `json:"name"`
	Value  *float64 `json:"value"`
	Unit   string   `json:"unit"`
	Source *string  `json:"source"`
	Reason *string  `json:"reason"`
}

type Item struct {
	ID          string      `json:"id"`
	Module      string      `json:"module"`
	Analysis    string      `json:"analysis"`
	Rule        string      `json:"rule"`
	Version     string      `json:"version"`
	Required    bool        `json:"required"`
	Tool        *string     `json:"tool"`
	Environment []string    `json:"environment"`
	Expected    []string    `json:"expected"`
	Covered     []string    `json:"covered"`
	Input       *string     `json:"input"`
	State       string      `json:"state"`
	Source      string      `json:"source"`
	Receipt     *string     `json:"receipt"`
	Producer    *string     `json:"producer"`
	Generation  *int        `json:"generation"`
	ChildExit   *int        `json:"childExit"`
	Tests       *int        `json:"tests"`
	Reason      *string     `json:"reason"`
	Next        string      `json:"next,omitempty"`
	Counts      Counts      `json:"counts"`
	Issues      []Issue     `json:"issues"`
	Metrics     []MetricOut `json:"metrics"`
	blocking    bool
	uncertain   bool
}

func (it *Item) SetBlocking(v bool)  { it.blocking = v }
func (it Item) Blocking() bool       { return it.blocking }
func (it *Item) SetUncertain(v bool) { it.uncertain = v }
func (it Item) Uncertain() bool      { return it.uncertain }

type Impact struct {
	Module string   `json:"module"`
	Path   string   `json:"path"`
	Reason string   `json:"reason"`
	Via    []string `json:"via"`
	Layers []string `json:"layers,omitempty"`
}

type Scope struct {
	Requested string   `json:"requested"`
	Actual    *string  `json:"actual"`
	BaseArg   *string  `json:"baseArg"`
	Base      *string  `json:"base"`
	Target    *string  `json:"target"`
	Reason    *string  `json:"reason"`
	Changes   []string `json:"changes"`
	Modules   []string `json:"modules"`
	Impact    []Impact `json:"impact"`
}

type RemoteStatus struct {
	State           string   `json:"state"`
	Service         *string  `json:"service"`
	Key             *string  `json:"key"`
	BindingRevision *int     `json:"bindingRevision"`
	TrustRevision   *int     `json:"trustRevision"`
	Reasons         []string `json:"reasons"`
	ObservedAt      *string  `json:"observedAt"`
	ValidUntil      *string  `json:"validUntil"`
}

// RemoteRun describes an explicitly authorized remote scan and gate readback.
// It contains only fixed status enums and safe reason codes, never server
// supplied diagnostics, identities, tokens or secret references.
type RemoteRun struct {
	State          string   `json:"state"`
	Gate           *string  `json:"gate"`
	Reasons        []string `json:"reasons"`
	Next           string   `json:"next,omitempty"`
	ScannerVersion *string  `json:"scannerVersion,omitempty"`
}

type CheckOutput struct {
	Schema    int           `json:"schema"`
	Command   string        `json:"command"`
	Run       string        `json:"run"`
	Project   *string       `json:"project"`
	Status    string        `json:"status"`
	Exit      int           `json:"exit"`
	Reasons   []string      `json:"reasons"`
	Scope     *Scope        `json:"scope,omitempty"`
	Snapshot  *string       `json:"snapshot,omitempty"`
	HasSnap   bool          `json:"-"`
	Baseline  any           `json:"baseline,omitempty"`
	HasBase   bool          `json:"-"`
	Remote    *RemoteStatus `json:"remote,omitempty"`
	RemoteRun *RemoteRun    `json:"remoteRun,omitempty"`
	Notice    string        `json:"notice,omitempty"`
	Items     []Item        `json:"items,omitempty"`
	ItemsSet  bool          `json:"-"`
}

type InitChange struct {
	Module   string `json:"module"`
	ID       string `json:"id"`
	Action   string `json:"action"`
	Reason   string `json:"reason"`
	Required bool   `json:"required"`
	Next     string `json:"next"`
}

type InitOutput struct {
	Schema     int          `json:"schema"`
	Command    string       `json:"command"`
	Run        string       `json:"run"`
	Project    *string      `json:"project"`
	Status     string       `json:"status"`
	Exit       int          `json:"exit"`
	Reasons    []string     `json:"reasons"`
	PlanDigest *string      `json:"planDigest"`
	Changes    []InitChange `json:"changes"`
	Gaps       []InitChange `json:"gaps"`
	Applied    bool         `json:"applied"`
	Recovered  bool         `json:"recovered,omitempty"`
	// ToolHints carries internal, read-only tool discovery clues for human
	// rendering by the CLI. It is excluded from the public JSON contract and
	// planDigest and never authorizes or executes anything.
	ToolHints []ToolHint `json:"-"`
}

// PublicError is the minimal output for parse/usage errors.
type PublicError struct {
	Schema  int      `json:"schema"`
	Command string   `json:"command"`
	Run     string   `json:"run"`
	Project *string  `json:"project"`
	Status  string   `json:"status"`
	Exit    int      `json:"exit"`
	Reasons []string `json:"reasons"`
}

// ---- trusted check execution inputs -------------------------------------

type LogicalInput struct {
	Profile           string
	Project           string
	Module            string
	Check             string
	Analysis          string
	Rule              string
	Version           string
	RuleDigest        string
	Argv              []string
	Tool              string
	Adapter           string
	EnvironmentDigest string
	DependencyDigest  string
	Mode              string
	Base              *string
	Changes           []string
	Objects           []string
	Tests             []string
	Files             []InputFile
	Report            string
	Required          bool
	TestsRequired     bool
	Severity          string
	FindingExits      []int
	Attachments       []AttachmentReq
	Metrics           []MetricReq
}

type InputFile struct {
	Path          string
	Kind          string
	Mode          *string
	ContentDigest *string
}

// ---- baseline -----------------------------------------------------------

type ControlStep struct {
	Kind   string
	Expr   string
	Branch string
}

type BaselineEntry struct {
	Path            string
	Line            *int
	Column          *int
	Locations       []Location
	Object          string
	Expression      string
	ControlPath     []ControlStep
	ControlKnown    bool
	Count           int
	Severity        string
	Basis           string
	Fix             string
	IdentityVersion string
}

type BaselinePartition struct {
	ID              string
	Module          string
	Analysis        string
	Rule            string
	Version         string
	IdentityVersion string
	Scope           []string
	Entries         []BaselineEntry
}

type Baseline struct {
	Schema   int
	Project  string
	Revision int
	Checks   []BaselinePartition
}

// ---- evidence -----------------------------------------------------------

type Finding struct {
	Path            string
	Line            *int
	Column          *int
	Severity        string
	Object          string
	Expression      string
	ControlPath     []ControlStep
	ControlKnown    bool
	IdentityVersion string
	Basis           string
	Fix             string
}

type ReportTests struct {
	Executed int
	Skipped  int
	Failed   int
}

type ReportMetric struct {
	Name   string
	Value  *float64
	Unit   string
	Source *string
}

type Report struct {
	Complete    bool
	Analysis    string
	Rule        string
	Version     string
	Tool        string
	Environment []string
	Covered     []string
	Tests       *ReportTests
	Total       int
	Findings    []Finding
	Metrics     []ReportMetric
}

// ---- init discovery -----------------------------------------------------

type DiscoveredModule struct {
	ID            string
	Root          string
	Language      string
	Version       string
	Framework     string
	Build         string
	Dependencies  []string
	DependsOn     []string
	DepsKnown     bool
	Sources       []string
	Scope         []string
	Entrypoints   []string
	Unknown       bool
	UnknownReason string
}

type Discovery struct {
	Modules         []DiscoveredModule
	ExistingEntries map[string][]string
	Warnings        []InitChange
	// ToolHints contains read-only Checkstyle/ESLint discovery clues. It is
	// metadata only and never changes modules, checks, plan digests or gaps.
	ToolHints []ToolHint
}

// Read-only tool hint status values. They are additive metadata for init
// preview/interactive output and never block or authorize execution.
const (
	ToolHintStatusDeclaredOnly  = "declared_only"
	ToolHintStatusEntryFound    = "entry_found"
	ToolHintStatusNotFound      = "not_found"
	ToolHintStatusIndeterminate = "indeterminate"
)

const (
	ToolHintSourceProjectLocal = "project_local"
	ToolHintSourcePath         = "path"
)

// ToolHintClue is one read-only declaration/config clue path.
type ToolHintClue struct {
	Path    string   `json:"path"`
	Kind    string   `json:"kind"`
	Detail  string   `json:"detail,omitempty"`
	Modules []string `json:"modules,omitempty"`
	Shared  bool     `json:"shared,omitempty"`
}

// ToolHintEntry is one read-only executable/wrapper entry clue. Entries are
// never executed or authorized by discovery.
type ToolHintEntry struct {
	Path               string   `json:"path"`
	Kind               string   `json:"kind"`
	Source             string   `json:"source"`
	Detail             string   `json:"detail,omitempty"`
	Modules            []string `json:"modules,omitempty"`
	Shared             bool     `json:"shared,omitempty"`
	Executable         bool     `json:"executable"`
	Symlink            bool     `json:"symlink,omitempty"`
	IgnoredDir         bool     `json:"ignoredDir,omitempty"`
	SnapshotGuaranteed *bool    `json:"snapshotGuaranteed,omitempty"`
	OnlyWrapper        bool     `json:"onlyWrapper,omitempty"`
	NeedsAuthorization bool     `json:"needsAuthorization"`
}

// ToolHint aggregates read-only clues for one tool.
type ToolHint struct {
	Tool            string          `json:"tool"`
	Label           string          `json:"label"`
	Status          string          `json:"status"`
	ReadOnly        bool            `json:"readOnly"`
	Source          string          `json:"source,omitempty"`
	Summary         string          `json:"summary"`
	Next            string          `json:"next"`
	ModuleCount     int             `json:"moduleCount"`
	SharedClueCount int             `json:"sharedClueCount"`
	Declarations    []ToolHintClue  `json:"declarations,omitempty"`
	Entries         []ToolHintEntry `json:"entries,omitempty"`
	Limitations     []string        `json:"limitations,omitempty"`
}

// ---- persisted run plan -------------------------------------------------

type PlanScope struct {
	Requested string  `json:"requested"`
	Actual    *string `json:"actual"`
	BaseArg   *string `json:"baseArg"`
	Base      *string `json:"base"`
	Target    *string `json:"target"`
	Reason    *string `json:"reason"`
}

type PlanItem struct {
	ID       string   `json:"id"`
	Input    string   `json:"input"`
	Mode     string   `json:"mode"`
	Objects  []string `json:"objects"`
	Tests    []string `json:"tests"`
	Checksum string   `json:"checksum"`
}

type Plan struct {
	Schema      int        `json:"schema"`
	Run         string     `json:"run"`
	Project     string     `json:"project"`
	Scope       PlanScope  `json:"scope"`
	Config      Config     `json:"config"`
	Trust       TrustFile  `json:"trust"`
	TrustDigest string     `json:"trustDigest"`
	BaselineRev *int       `json:"baselineRevision"`
	Worktree    string     `json:"worktree,omitempty"`
	Items       []PlanItem `json:"items"`
	Digest      string     `json:"planDigest"`
}

// WorktreeIdentity describes one Git-registered worktree and its repository
// common-directory real identity. It is derived only from Git metadata.
type WorktreeIdentity struct {
	Root         string
	TopLevel     string
	GitDir       string
	CommonDir    string
	RepoIdentity string
	IsMain       bool
	WorktreeName string
}

// RepoAuthorization is the protected, out-of-workspace, explicitly selected
// authorization allowing registered worktrees of the same trusted Git
// repository (common-directory identity) to reuse the project's trusted
// execution and upload boundaries.
type RepoAuthorization struct {
	Schema        int    `json:"schema"`
	Project       string `json:"project"`
	Root          string `json:"root"`
	RepoCommonDir string `json:"repoCommonDir"`
	RepoIdentity  string `json:"repoIdentity"`
	Enabled       bool   `json:"enabled"`
	Revision      int    `json:"revision"`
}

// ---- sonar offline model ------------------------------------------------

type ServiceRecord struct {
	ID         string
	Origin     string
	Path       string
	Trusted    bool
	Revoked    bool
	Revision   int
	MaxFactAge int
}

type ServiceRegistry struct {
	Schema   int
	Services []ServiceRecord
}

type BindingRecord struct {
	Project    string
	Revision   int
	Service    *string
	Key        *string
	Unreadable bool
	Ambiguous  bool
	Exists     bool
}

type CredentialRecord struct {
	Project  string
	Service  string
	Key      string
	Identity string
	Scopes   []string
	Token    string
}

// AutoScanAuthorization is the protected, out-of-workspace, explicitly
// selected authorization that lets an ordinary check/recheck run one Sonar
// upload for the fixed project target and scanner. It is never inferred from
// a binding, repository configuration, or environment variables.
type AutoScanAuthorization struct {
	Schema           int                      `json:"schema"`
	Project          string                   `json:"project"`
	Root             string                   `json:"root"`
	Service          string                   `json:"service"`
	Key              string                   `json:"key"`
	BindingRevision  int                      `json:"bindingRevision"`
	TrustRevision    int                      `json:"trustRevision"`
	Scanner          string                   `json:"scanner"`
	ScannerDigest    string                   `json:"scannerDigest"`
	Enabled          bool                     `json:"enabled"`
	Revision         int                      `json:"revision"`
	RepoCommonDir    string                   `json:"repoCommonDir,omitempty"`
	RepoIdentity     string                   `json:"repoIdentity,omitempty"`
	RepoAuthRevision int                      `json:"repoAuthRevision,omitempty"`
	Mappings         []AutoEquivalenceMapping `json:"mappings"`
}

// AutoEquivalenceMapping is one explicitly selected, authorization-version
// bound mapping for a pure project-wide single-metric threshold check.
type AutoEquivalenceMapping struct {
	Check                 string `json:"check"`
	SemanticDigest        string `json:"semanticDigest"`
	MetricName            string `json:"metricName"`
	SonarMetricKey        string `json:"sonarMetricKey"`
	Unit                  string `json:"unit"`
	Precision             int    `json:"precision"`
	Scope                 string `json:"scope"`
	AuthorizationRevision int    `json:"authorizationRevision"`
}

type FactRecord struct {
	Source             string // "ops" or "cred"
	Project            string
	Service            string
	Key                string
	BindingRevision    int
	TrustRevision      int
	Identity           string
	Issuer             string
	ObservedAt         string
	ValidUntil         string
	State              string
	MaxDurationSeconds int
	Trusted            bool
	ReadError          string
	FromScopeDir       bool
}
