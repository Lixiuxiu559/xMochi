package adapter

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

type Receipt = core.Receipt
type ReceiptArtifact = core.ReceiptArtifact
type ReceiptEvidence = core.ReceiptEvidence

func candidateDirFromPath(path string) (string, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if fi.IsDir() {
		if _, err := os.Lstat(filepath.Join(path, "receipt.json")); err == nil {
			return filepath.Clean(path), nil
		}
		return "", xerr("untrusted_receipt", "directory has no receipt.json")
	}
	if filepath.Base(path) == "receipt.json" {
		return filepath.Dir(filepath.Clean(path)), nil
	}
	return "", xerr("untrusted_receipt", "reuse path is not a receipt directory")
}

// LocateCandidate validates that hint (or a sealed directory) sits exactly at
// state/sealed/<project>/<producer>/<run>/<check> under a real protected root.
func (e *Env) LocateCandidate(project, producer string, path string) (string, error) {
	if !SafeSegment(project) || !SafeSegment(producer) {
		return "", xerr("invalid_value", "invalid segment")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	dir, err := candidateDirFromPath(abs)
	if err != nil {
		return "", err
	}
	base := e.SealedRoot(project, producer)
	rel, err := filepath.Rel(base, dir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", xerr("untrusted_receipt", "candidate is not inside the registered sealed root")
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) != 2 || !SafeSegment(parts[0]) || !SafeSegment(parts[1]) {
		return "", xerr("untrusted_receipt", "candidate path is not run/check layout")
	}
	if err := e.CheckProtected(dir, true); err != nil {
		return "", err
	}
	return dir, nil
}

func (e *Env) ListRegistrationProducers(project string) ([]string, error) {
	if ok, serr := e.stateDirExistsAndSafe(); serr != nil {
		return nil, serr
	} else if !ok {
		return nil, nil
	}
	dir := filepath.Join(e.StateDir, "registry", project)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		name := strings.TrimSuffix(ent.Name(), ".json")
		if SafeSegment(name) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out, nil
}

// ScanSealedCandidates returns all run/check directories under a producer's
// registered root, sorted deterministically.
func (e *Env) ScanSealedCandidates(project, producer string) ([]string, error) {
	root := e.SealedRoot(project, producer)
	if err := e.CheckProtected(root, false); err != nil {
		if os.IsNotExist(unwrapPathErr(err)) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	runs, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	for _, run := range runs {
		if !run.IsDir() || !SafeSegment(run.Name()) {
			continue
		}
		runDir := filepath.Join(root, run.Name())
		checks, err := os.ReadDir(runDir)
		if err != nil {
			continue
		}
		for _, chk := range checks {
			if !chk.IsDir() || !SafeSegment(chk.Name()) {
				continue
			}
			d := filepath.Join(runDir, chk.Name())
			if _, err := os.Lstat(filepath.Join(d, "receipt.json")); err == nil {
				out = append(out, d)
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

// ReadSealedReceiptHistory inspects all sealed receipts for a project and
// producer without following links. It returns the highest recorded
// generation and the sorted unique run IDs so a missing registration can be
// rebuilt with a non-reusable generation while preserving revocation evidence.
// Any corrupt/unreadable/unsafe history is an error (caller must refuse auto
// rebuild rather than risk resurrecting an old receipt).
func (e *Env) ReadSealedReceiptHistory(project, producer string) (int, []string, error) {
	if !SafeSegment(project) || !SafeSegment(producer) {
		return 0, nil, xerr("invalid_value", "invalid project or producer segment")
	}
	if ok, serr := e.stateDirExistsAndSafe(); serr != nil {
		return 0, nil, serr
	} else if !ok {
		return 0, nil, nil
	}
	root := e.SealedRoot(project, producer)
	if err := e.CheckProtected(root, false); err != nil {
		if os.IsNotExist(unwrapPathErr(err)) {
			return 0, nil, nil
		}
		return 0, nil, err
	}
	fi, err := os.Lstat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil, nil
		}
		return 0, nil, err
	}
	if isLinkOrReparse(fi) || !fi.IsDir() {
		return 0, nil, xerr("untrusted_receipt", "sealed history root is not a safe directory")
	}
	maxGen := 0
	runSet := map[string]bool{}
	runs, err := os.ReadDir(root)
	if err != nil {
		return 0, nil, err
	}
	for _, run := range runs {
		if !SafeSegment(run.Name()) || run.Type()&os.ModeSymlink != 0 || !run.IsDir() {
			return 0, nil, xerr("untrusted_receipt", "sealed history contains unexpected entry")
		}
		runDir := filepath.Join(root, run.Name())
		if err := e.CheckProtected(runDir, true); err != nil {
			return 0, nil, err
		}
		checks, cerr := os.ReadDir(runDir)
		if cerr != nil {
			return 0, nil, cerr
		}
		if len(checks) == 0 {
			return 0, nil, xerr("untrusted_receipt", "sealed history contains an empty run directory")
		}
		for _, chk := range checks {
			if !SafeSegment(chk.Name()) || chk.Type()&os.ModeSymlink != 0 || !chk.IsDir() {
				return 0, nil, xerr("untrusted_receipt", "sealed history contains unexpected check entry")
			}
			d := filepath.Join(runDir, chk.Name())
			if err := e.CheckProtected(d, true); err != nil {
				return 0, nil, err
			}
			raw, rerr := readNoSymlink(filepath.Join(d, "receipt.json"), maxJSONBytes)
			if rerr != nil {
				return 0, nil, xerr("untrusted_receipt", "sealed history receipt unreadable or missing")
			}
			rc, rxe := ParseReceipt(raw)
			if rxe != nil {
				return 0, nil, rxe
			}
			if rc.Project != project || rc.Producer != producer || rc.Run != run.Name() || rc.Check != chk.Name() || rc.Generation <= 0 {
				return 0, nil, xerr("untrusted_receipt", "sealed history receipt identity/generation invalid")
			}
			if rc.Generation > maxGen {
				maxGen = rc.Generation
			}
			runSet[rc.Run] = true
		}
	}
	outRuns := make([]string, 0, len(runSet))
	for r := range runSet {
		outRuns = append(outRuns, r)
	}
	sort.Strings(outRuns)
	return maxGen, outRuns, nil
}

func parseReceiptTime(s string) (time.Time, bool) {
	return core.ParseFactTime(s)
}

// VerifyReceiptStructure reads and validates a sealed receipt's static
// structure, registration linkage, age and report/artifact digests. Semantic
// compatibility with the current check input is verified by the caller.
func (e *Env) VerifyReceiptStructure(project, producer string, reg *core.Registration, dir string, now time.Time) (*ReceiptEvidence, *XError) {
	if reg == nil {
		return nil, xerr("untrusted_receipt", "registration missing")
	}
	if reg.Project != project || reg.Producer != producer {
		return nil, xerr("untrusted_receipt", "registration identity mismatch")
	}
	if !reg.Enabled {
		return nil, xerr("stale_report", "producer registration disabled")
	}
	if reg.Profile == "" || reg.MaxAgeSeconds <= 0 {
		return nil, xerr("untrusted_receipt", "registration profile or maxAge invalid")
	}
	base := e.SealedRoot(project, producer)
	rel, err := filepath.Rel(base, dir)
	if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, xerr("untrusted_receipt", "receipt outside sealed root")
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) != 2 || !SafeSegment(parts[0]) || !SafeSegment(parts[1]) {
		return nil, xerr("untrusted_receipt", "receipt layout invalid")
	}
	runDir, checkDir := parts[0], parts[1]
	if err := e.CheckProtected(dir, true); err != nil {
		return nil, xerr("untrusted_receipt", err.Error())
	}
	raw, rerr := readNoSymlink(filepath.Join(dir, "receipt.json"), maxJSONBytes)
	if rerr != nil {
		return nil, xerr("untrusted_receipt", "receipt unreadable")
	}
	rc, xe := ParseReceipt(raw)
	if xe != nil {
		return nil, xe
	}
	if rc.Project != project || rc.Producer != producer || rc.Run != runDir || rc.Check != checkDir {
		return nil, xerr("stale_report", "receipt path/identity mismatch")
	}
	if rc.Generation != reg.Generation {
		return nil, xerr("stale_report", "receipt generation does not match registration")
	}
	if rc.Profile != reg.Profile {
		return nil, xerr("stale_report", "receipt profile does not match registration")
	}
	allowedCheck := false
	for _, c := range reg.Checks {
		if c == rc.Check {
			allowedCheck = true
			break
		}
	}
	if !allowedCheck {
		return nil, xerr("stale_report", "check not authorized for producer")
	}
	for _, r := range reg.RevokedRuns {
		if r == rc.Run {
			return nil, xerr("stale_report", "receipt run revoked")
		}
	}
	started, ok1 := parseReceiptTime(rc.Started)
	finished, ok2 := parseReceiptTime(rc.Finished)
	if !ok1 || !ok2 {
		return nil, xerr("stale_report", "receipt time not valid RFC3339 with timezone")
	}
	if finished.Before(started) {
		return nil, xerr("stale_report", "receipt finished before started")
	}
	if started.After(now) || finished.After(now) {
		return nil, xerr("stale_report", "receipt time is in the future")
	}
	// now < finished + maxAgeSeconds: equal to expiry is rejected.
	maxAge := time.Duration(reg.MaxAgeSeconds) * time.Second
	if !now.Before(finished.Add(maxAge)) {
		return nil, xerr("stale_report", "receipt expired")
	}
	// Sealed input manifest original bytes must exist and match the
	// receipt's declared input digest and canonical input/v1 encoding.
	inputRaw, ierr := readNoSymlink(filepath.Join(dir, "inputs.bin"), maxJSONBytes)
	if ierr != nil {
		return nil, xerr("stale_report", "sealed inputs.bin missing or unreadable")
	}
	if core.DigestBytes(inputRaw) != rc.Input {
		return nil, xerr("stale_report", "sealed inputs.bin digest mismatch")
	}
	if _, derr := core.DecodeInput(inputRaw); derr != nil {
		return nil, xerr("stale_report", "sealed inputs.bin is not canonical input/v1: "+derr.Error())
	}
	// Report file.
	reportPath := filepath.Join(dir, rc.Report)
	reportRaw, rerr := readNoSymlink(reportPath, maxJSONBytes)
	if rerr != nil {
		return nil, xerr("untrusted_receipt", "receipt report unreadable")
	}
	if core.DigestBytes(reportRaw) != rc.ReportDigest {
		return nil, xerr("stale_report", "report digest mismatch")
	}
	rep, xe2 := ParseReport(reportRaw)
	if xe2 != nil {
		return nil, xe2
	}
	if !rc.Complete || !rep.Complete {
		return nil, xerr("incomplete_report", "receipt/report marked incomplete")
	}
	// Artifacts listed by receipt must exist and match digest.
	artMap := map[string]ReceiptArtifact{}
	for _, a := range rc.Artifacts {
		if !SafeSegment(a.Name) || a.Name == rc.Report || a.Name == "receipt.json" {
			return nil, xerr("untrusted_receipt", "invalid artifact name")
		}
		p := filepath.Join(dir, a.Name)
		data, err := readNoSymlink(p, maxJSONBytes*4)
		if err != nil {
			return nil, xerr("missing_attachment", "artifact missing or unreadable: "+a.Name)
		}
		if core.DigestBytes(data) != a.Digest {
			return nil, xerr("missing_attachment", "artifact digest mismatch: "+a.Name)
		}
		artMap[a.Name] = a
	}
	return &ReceiptEvidence{
		Receipt: rc, ReceiptRaw: raw, Report: rep, ReportRaw: reportRaw, InputRaw: inputRaw,
		ReportPath: reportPath, Dir: dir, Producer: producer,
		ProducerRoot: base, Registration: reg, Artifacts: artMap,
	}, nil
}

// StageReceipt writes a complete receipt into the private, non-discoverable
// receipt-staging tree outside state/sealed. Nothing becomes visible to
// ScanSealedCandidates, LocateCandidate or reuse until CommitStagedReceipt
// atomically renames the staged directory into the sealed layout.
func (e *Env) StageReceipt(project, producer string, reg *core.Registration, receipt *Receipt, inputBytes, reportRaw []byte, artifacts map[string][]byte) (string, error) {
	if reg == nil || reg.Project != project || reg.Producer != producer || !reg.Enabled {
		return "", xerr("untrusted_receipt", "producer registration not enabled")
	}
	if !SafeSegment(project) || !SafeSegment(producer) || !SafeSegment(receipt.Run) || !SafeSegment(receipt.Check) || !SafeSegment(receipt.Report) {
		return "", xerr("invalid_value", "invalid receipt segment")
	}
	if err := e.EnsureStateDir(); err != nil {
		return "", err
	}
	stagingRoot := filepath.Join(e.StateDir, "receipt-staging")
	if err := ensureDirNoSymlink(stagingRoot, 0o700, false); err != nil {
		return "", err
	}
	if err := e.CheckProtected(stagingRoot, true); err != nil {
		return "", err
	}
	// Determine report/artifact names and receipt metadata before writing.
	artifactList := make([]ReceiptArtifact, 0, len(artifacts))
	for name, data := range artifacts {
		if !SafeSegment(name) || name == receipt.Report || name == "receipt.json" || name == "inputs.bin" {
			return "", xerr("invalid_value", "invalid artifact name")
		}
		digest := core.DigestBytes(data)
		kind := "attachment"
		for _, a := range receipt.Artifacts {
			if a.Name == name {
				kind = a.Kind
			}
		}
		artifactList = append(artifactList, ReceiptArtifact{Name: name, Digest: digest, Kind: kind})
	}
	sort.Slice(artifactList, func(i, j int) bool { return artifactList[i].Name < artifactList[j].Name })
	receipt.Artifacts = artifactList
	receipt.ReportDigest = core.DigestBytes(reportRaw)
	receipt.Project = project
	receipt.Producer = producer
	receipt.Generation = reg.Generation
	receipt.Profile = reg.Profile
	receipt.Schema = 1

	var stagedDir, token string
	for attempt := 0; attempt < 8; attempt++ {
		var rnd [16]byte
		if _, err := rand.Read(rnd[:]); err != nil {
			return "", err
		}
		token = hex.EncodeToString(rnd[:])
		stagedDir = filepath.Join(stagingRoot, token)
		if err := os.Mkdir(stagedDir, 0o700); err == nil {
			break
		} else if !os.IsExist(err) {
			return "", err
		}
		stagedDir = ""
	}
	if stagedDir == "" {
		return "", xerr("state_error", "cannot allocate receipt staging directory")
	}
	fail := func(err error) (string, error) {
		// Keep any residual staging content hidden outside state/sealed; the
		// original failure remains the actionable result.
		_ = e.removeStagedDir(stagingRoot, stagedDir)
		return "", err
	}
	if err := writeExclusive(filepath.Join(stagedDir, "inputs.bin"), inputBytes, 0o444); err != nil {
		return fail(err)
	}
	if err := writeExclusive(filepath.Join(stagedDir, receipt.Report), reportRaw, 0o444); err != nil {
		return fail(err)
	}
	for _, a := range artifactList {
		if err := writeExclusive(filepath.Join(stagedDir, a.Name), artifacts[a.Name], 0o444); err != nil {
			return fail(err)
		}
	}
	raw, err := json.Marshal(receipt)
	if err != nil {
		return fail(err)
	}
	if err := writeExclusive(filepath.Join(stagedDir, "receipt.json"), append(raw, '\n'), 0o444); err != nil {
		return fail(err)
	}
	if err := syncDir(stagedDir); err != nil {
		return fail(err)
	}
	// Keep the staging directory owner-writable until the atomic rename;
	// files are already read-only (0444) and the directory stays owner-only.
	if err := syncDir(stagingRoot); err != nil {
		return fail(err)
	}
	if err := verifyStagedReceiptDir(stagedDir, project, producer, receipt); err != nil {
		return fail(err)
	}
	return token, nil
}

// CommitStagedReceipt atomically publishes a previously verified staging
// directory into the sealed root. The final path only appears after all files
// are complete; failures leave the staged content hidden outside state/sealed.
func (e *Env) CommitStagedReceipt(token string) (string, error) {
	if !SafeSegment(token) {
		return "", xerr("invalid_value", "invalid staged receipt token")
	}
	if ok, serr := e.stateDirExistsAndSafe(); serr != nil {
		return "", serr
	} else if !ok {
		return "", xerr("untrusted_receipt", "state directory unavailable")
	}
	stagingRoot := filepath.Join(e.StateDir, "receipt-staging")
	stagedDir := filepath.Join(stagingRoot, token)
	if err := checkNoSymlinkPath(stagedDir); err != nil {
		return "", err
	}
	if err := e.CheckProtected(stagingRoot, true); err != nil {
		return "", err
	}
	fi, err := os.Lstat(stagedDir)
	if err != nil {
		if os.IsNotExist(err) {
			return "", xerr("untrusted_receipt", "staged receipt not found")
		}
		return "", err
	}
	if isLinkOrReparse(fi) || !fi.IsDir() {
		return "", xerr("unsafe_link", "staged receipt path is not a real directory")
	}
	raw, rerr := readNoSymlink(filepath.Join(stagedDir, "receipt.json"), maxJSONBytes)
	if rerr != nil {
		return "", xerr("untrusted_receipt", "staged receipt metadata unreadable")
	}
	rc, xe := ParseReceipt(raw)
	if xe != nil {
		return "", xe
	}
	if rc.Project == "" || rc.Producer == "" || !SafeSegment(rc.Project) || !SafeSegment(rc.Producer) || !SafeSegment(rc.Run) || !SafeSegment(rc.Check) || !SafeSegment(rc.Report) {
		return "", xerr("untrusted_receipt", "staged receipt metadata segments invalid")
	}
	if err := verifyStagedReceiptDir(stagedDir, rc.Project, rc.Producer, rc); err != nil {
		return "", err
	}
	root := e.SealedRoot(rc.Project, rc.Producer)
	if err := e.EnsureStateDir(); err != nil {
		return "", err
	}
	sealBase := filepath.Join(e.StateDir, "sealed")
	if err := ensureDirNoSymlink(sealBase, 0o700, false); err != nil {
		return "", err
	}
	if err := checkNoSymlinkPath(root); err != nil {
		return "", err
	}
	if err := ensureDirNoSymlink(root, 0o700, false); err != nil {
		return "", err
	}
	if err := e.CheckProtected(root, true); err != nil {
		return "", err
	}
	runDir := filepath.Join(root, rc.Run)
	createdRun := false
	if err := os.Mkdir(runDir, 0o700); err == nil {
		createdRun = true
	} else if !os.IsExist(err) {
		return "", err
	} else {
		fi, lerr := os.Lstat(runDir)
		if lerr != nil {
			return "", lerr
		}
		if isLinkOrReparse(fi) || !fi.IsDir() {
			return "", xerr("unsafe_link", "sealed run path is not a safe directory")
		}
		if err := e.CheckProtected(runDir, true); err != nil {
			return "", err
		}
	}
	checkDir := filepath.Join(runDir, rc.Check)
	if _, err := os.Lstat(checkDir); err == nil {
		if createdRun {
			_ = os.Remove(runDir)
		}
		return "", xerr("untrusted_receipt", "sealed receipt already exists")
	} else if !os.IsNotExist(err) {
		if createdRun {
			_ = os.Remove(runDir)
		}
		return "", err
	}
	if err := os.Rename(stagedDir, checkDir); err != nil {
		if createdRun {
			_ = os.Remove(runDir)
		}
		return "", err
	}
	_ = os.Chmod(checkDir, 0o555)
	_ = syncDir(runDir)
	_ = syncDir(root)
	return checkDir, nil
}

// DiscardStagedReceipt safely removes staged content without following or
// chmodding any link/reparse point inside it. On cleanup failure the residual
// remains under the private non-discoverable staging root and can never be
// discovered or reused from state/sealed.
func (e *Env) DiscardStagedReceipt(token string) error {
	if !SafeSegment(token) {
		return xerr("invalid_value", "invalid staged receipt token")
	}
	if ok, serr := e.stateDirExistsAndSafe(); serr != nil {
		return serr
	} else if !ok {
		return nil
	}
	stagingRoot := filepath.Join(e.StateDir, "receipt-staging")
	stagedDir := filepath.Join(stagingRoot, token)
	if _, err := os.Lstat(stagedDir); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return e.removeStagedDir(stagingRoot, stagedDir)
}

func (e *Env) removeStagedDir(stagingRoot, stagedDir string) error {
	rel, err := filepath.Rel(stagingRoot, stagedDir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return xerr("invalid_path", "staged receipt path escapes staging root")
	}
	if err := checkNoSymlinkPath(stagedDir); err != nil {
		return err
	}
	return removeTreeNoLink(stagedDir)
}

func removeTreeNoLink(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if isLinkOrReparse(fi) {
		return xerr("unsafe_link", "refusing to traverse link/reparse point in staged receipt")
	}
	switch {
	case fi.IsDir():
		entries, rerr := os.ReadDir(path)
		if rerr != nil {
			return rerr
		}
		for _, ent := range entries {
			if err := removeTreeNoLink(filepath.Join(path, ent.Name())); err != nil {
				return err
			}
		}
		if err := os.Chmod(path, 0o700); err != nil {
			return err
		}
		return os.Remove(path)
	case fi.Mode().IsRegular():
		if err := os.Chmod(path, 0o600); err != nil {
			return err
		}
		return os.Remove(path)
	default:
		return xerr("invalid_file", "unexpected entry type in staged receipt")
	}
}

func verifyStagedReceiptDir(stagedDir, project, producer string, expected *Receipt) error {
	if expected == nil {
		return xerr("untrusted_receipt", "staged receipt expectation missing")
	}
	if err := checkNoSymlinkPath(stagedDir); err != nil {
		return err
	}
	fi, err := os.Lstat(stagedDir)
	if err != nil || isLinkOrReparse(fi) || !fi.IsDir() {
		return xerr("untrusted_receipt", "staged receipt directory invalid")
	}
	raw, err := readNoSymlink(filepath.Join(stagedDir, "receipt.json"), maxJSONBytes)
	if err != nil {
		return xerr("untrusted_receipt", "staged receipt metadata unreadable")
	}
	rc, xe := ParseReceipt(raw)
	if xe != nil {
		return xe
	}
	if rc.Project != project || rc.Producer != producer || rc.Run != expected.Run || rc.Check != expected.Check ||
		rc.Schema != 1 || rc.Generation != expected.Generation || rc.Profile != expected.Profile ||
		rc.Report != expected.Report || rc.ReportDigest != expected.ReportDigest || rc.Input != expected.Input {
		return xerr("untrusted_receipt", "staged receipt metadata mismatch")
	}
	if len(rc.Artifacts) != len(expected.Artifacts) {
		return xerr("untrusted_receipt", "staged receipt artifact count mismatch")
	}
	for i := range rc.Artifacts {
		if rc.Artifacts[i] != expected.Artifacts[i] {
			return xerr("untrusted_receipt", "staged receipt artifact metadata mismatch")
		}
	}
	allowed := map[string]bool{"receipt.json": true, "inputs.bin": true, rc.Report: true}
	for _, a := range rc.Artifacts {
		if !SafeSegment(a.Name) || a.Name == rc.Report || a.Name == "receipt.json" || a.Name == "inputs.bin" {
			return xerr("untrusted_receipt", "staged receipt artifact name invalid")
		}
		allowed[a.Name] = true
	}
	entries, derr := os.ReadDir(stagedDir)
	if derr != nil {
		return xerr("untrusted_receipt", "staged receipt directory unreadable")
	}
	seen := map[string]bool{}
	for _, ent := range entries {
		name := ent.Name()
		if !allowed[name] || seen[name] {
			return xerr("untrusted_receipt", "unexpected staged receipt entry")
		}
		seen[name] = true
		p := filepath.Join(stagedDir, name)
		fi, lerr := os.Lstat(p)
		if lerr != nil || isLinkOrReparse(fi) || !fi.Mode().IsRegular() {
			return xerr("untrusted_receipt", "staged receipt entry is not a regular file")
		}
	}
	if len(seen) != len(allowed) {
		return xerr("untrusted_receipt", "staged receipt files incomplete")
	}
	inRaw, ierr := readNoSymlink(filepath.Join(stagedDir, "inputs.bin"), maxJSONBytes)
	if ierr != nil || core.DigestBytes(inRaw) != rc.Input {
		return xerr("untrusted_receipt", "staged receipt inputs digest mismatch")
	}
	if _, derr := core.DecodeInput(inRaw); derr != nil {
		return xerr("untrusted_receipt", "staged receipt inputs invalid")
	}
	repRaw, rerr := readNoSymlink(filepath.Join(stagedDir, rc.Report), maxJSONBytes)
	if rerr != nil || core.DigestBytes(repRaw) != rc.ReportDigest {
		return xerr("untrusted_receipt", "staged receipt report digest mismatch")
	}
	for _, a := range rc.Artifacts {
		adata, aerr := readNoSymlink(filepath.Join(stagedDir, a.Name), maxJSONBytes*4)
		if aerr != nil || core.DigestBytes(adata) != a.Digest {
			return xerr("untrusted_receipt", "staged receipt artifact digest mismatch")
		}
	}
	return nil
}

// PublishReceipt preserves the existing one-call interface for other callers
// by staging and immediately committing atomically.
func (e *Env) PublishReceipt(project, producer string, reg *core.Registration, receipt *Receipt, inputBytes, reportRaw []byte, artifacts map[string][]byte) (string, error) {
	token, err := e.StageReceipt(project, producer, reg, receipt, inputBytes, reportRaw, artifacts)
	if err != nil {
		return "", err
	}
	dir, cerr := e.CommitStagedReceipt(token)
	if cerr != nil {
		_ = e.DiscardStagedReceipt(token)
		return "", cerr
	}
	return dir, nil
}

var _ = errors.New

// PeekReceiptCheck reads only the check id from an existing receipt so the
// caller can avoid attributing one check's rejection reason to another.
func (e *Env) PeekReceiptCheck(dir string) (string, bool) {
	raw, err := readNoSymlink(filepath.Join(dir, "receipt.json"), maxJSONBytes)
	if err != nil {
		return "", false
	}
	rc, xe := ParseReceipt(raw)
	if xe != nil {
		return "", false
	}
	return rc.Check, true
}
