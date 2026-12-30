package app

import (
	"errors"
	"os"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

type Backend interface {
	Root() string
	StatePath() string
	CacheRoot() string
	ClockNow() time.Time
	NewRunID() string
	EnsureStateDir() error
	EnsureCacheDir() error
	CreateScratchDir(prefix string) (string, error)
	CleanupDir(path string) error
	AcquireLock(name string) (func(), error)
	AcquireSharedLock(name string) (func(), error)
	ReadConfig(root string) (*core.Config, []byte, bool, error)
	ReadConfigStaged(root string) (*core.Config, []byte, bool, error)
	ParseConfigRaw(raw []byte) (*core.Config, *core.Error)
	ReadTrust() (*core.TrustFile, []byte, bool, error)
	ReadTrustedRegistration(project, producer string) (*core.Registration, []byte, bool, error)
	ReadSealedReceiptHistory(project, producer string) (maxGeneration int, runs []string, err error)
	ListRegistrationProducers(project string) ([]string, error)
	ScanSealedCandidates(project, producer string) ([]string, error)
	LocateCandidate(project, producer, path string) (string, error)
	VerifyReceiptStructure(project, producer string, reg *core.Registration, dir string, now time.Time) (*core.ReceiptEvidence, *core.Error)
	PublishReceipt(project, producer string, reg *core.Registration, receipt *core.Receipt, inputBytes, reportRaw []byte, artifacts map[string][]byte) (string, error)
	StageReceipt(project, producer string, reg *core.Registration, receipt *core.Receipt, inputBytes, reportRaw []byte, artifacts map[string][]byte) (string, error)
	CommitStagedReceipt(token string) (string, error)
	DiscardStagedReceipt(token string) error
	LoadBaseline(path string) (*core.Baseline, []byte, error)
	SavePlan(p *core.Plan) error
	FindPlan(run string) (*core.Plan, string, error)
	WriteProjectFile(root, rel string, data []byte, perm os.FileMode) ([]string, error)
	WriteProjectFileStatus(root, rel string, data []byte, perm os.FileMode) ([]string, bool, error)
	RemoveWorkspaceFile(root, rel string) error
	StatWorkspaceFileMode(root, rel string) (os.FileMode, bool, error)
	StatStateFileMode(rel string) (os.FileMode, bool, error)
	WriteStateFile(rel string, data []byte, perm os.FileMode) ([]string, error)
	WriteStateFileStatus(rel string, data []byte, perm os.FileMode) ([]string, bool, error)
	RemoveStateFile(rel string) error
	ReadStateFileRaw(rel string) ([]byte, bool, error)
	ReadWorkspaceFileBinding(root, rel string) (string, string, string)
	ParseTrustRaw(raw []byte) (*core.TrustFile, *core.Error)
	ParseRegistrationRaw(raw []byte) (*core.Registration, *core.Error)
	ToolAvailable(root, argv0 string) bool
	ResolveToolIdentity(root, argv0 string) (*core.ToolIdentity, *core.Error)
	StaticWorkspaceSnapshot(root string) (*core.Snapshot, *core.Error)
	RemoveEmptyDirs(dirs []string)
	DiscoverModules(root string) (*core.Discovery, error)
	CaptureInitialScope(root string, cfg *core.Config, mode string, baseArg *string) *core.CaptureResult
	ResolveHistory(root, rev string) (string, bool)
	CaptureHistory(root, oid string) (*core.Snapshot, *core.Error)
	CaptureWorkspace(root string) (*core.Snapshot, *core.Error)
	SaveProposal(project, id, binding string, data []byte) (string, error)
	CaptureRecheckScope(root string, cfg *core.Config, sc core.PlanScope) *core.CaptureResult
	VerifyBase(root, oid string, allowTree bool) bool
	DetectInputDrift(root string, res *core.CaptureResult) core.DriftResult
	Materialize(snap *core.Snapshot, dest string) error
	RunProcessExec(spec core.ExecSpec) core.ExecResult
	ParseReportRaw(raw []byte) (*core.Report, *core.Error)
	ReadWorkFile(dir, name string) ([]byte, bool)
	ReadFileNoSymlinkAbs(path string) ([]byte, error)
	ReadExecutionFileAbs(path string) ([]byte, error)
	ReadExecutionRelative(root, rel string) ([]byte, string, error)
	ReadServices() (*core.ServiceRegistry, []byte, bool, error)
	WriteServices(*core.ServiceRegistry) error
	ReadBinding(project string) (*core.BindingRecord, bool, error)
	WriteBinding(*core.BindingRecord) error
	ReadFacts(project, source, service, key string) ([]core.FactRecord, error)
	ReadCredential(project, service, key string) (*core.CredentialRecord, error)
	ReadAutoAuthorization(project string) (*core.AutoScanAuthorization, error)
	WriteAutoAuthorization(*core.AutoScanAuthorization) error
	ReadRepoAuthorization(project string) (*core.RepoAuthorization, error)
	WriteRepoAuthorization(*core.RepoAuthorization) error
	WorktreeRepoIdentity(root string) (*core.WorktreeIdentity, string)
	PeekReceiptCheck(dir string) (string, bool)
}

type App struct {
	b Backend
}

func New(b Backend) *App { return &App{b: b} }

func errCode(err error) string {
	if err == nil {
		return ""
	}
	var xe *core.Error
	if errors.As(err, &xe) {
		return xe.Code
	}
	if errors.Is(err, os.ErrNotExist) {
		return "not_found"
	}
	return "error"
}

func ptrStr(s string) *string { return &s }
func ptrInt(i int) *int       { return &i }

func strOrNil(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
