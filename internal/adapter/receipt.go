package adapter

import (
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

// PublishReceipt writes an immutable sealed receipt directory atomically
// (files exclusive, report/input/artifacts before receipt.json, fsync + readonly).
func (e *Env) PublishReceipt(project, producer string, reg *core.Registration, receipt *Receipt, inputBytes, reportRaw []byte, artifacts map[string][]byte) (string, error) {
	if reg == nil || reg.Project != project || reg.Producer != producer || !reg.Enabled {
		return "", xerr("untrusted_receipt", "producer registration not enabled")
	}
	if !SafeSegment(receipt.Run) || !SafeSegment(receipt.Check) || !SafeSegment(receipt.Report) {
		return "", xerr("invalid_value", "invalid receipt segment")
	}
	root := e.SealedRoot(project, producer)
	if err := e.EnsureStateDir(); err != nil {
		return "", err
	}
	// Create root/parents with 0700, rejecting symlinks and unsafe modes.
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
	runDir := filepath.Join(root, receipt.Run)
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
		if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			return "", xerr("unsafe_link", "sealed run path is not a safe directory")
		}
		if err := e.CheckProtected(runDir, true); err != nil {
			return "", err
		}
	}
	checkDir := filepath.Join(runDir, receipt.Check)
	if err := os.Mkdir(checkDir, 0o700); err != nil {
		if createdRun {
			_ = os.Remove(runDir)
		}
		return "", err
	}
	fail := func(err error) (string, error) {
		_ = os.RemoveAll(checkDir)
		if createdRun {
			_ = os.Remove(runDir)
		}
		return "", err
	}
	// Determine report/artifact names and receipt metadata.
	artifactList := make([]ReceiptArtifact, 0, len(artifacts))
	for name, data := range artifacts {
		if !SafeSegment(name) || name == receipt.Report || name == "receipt.json" || name == "inputs.bin" {
			return fail(xerr("invalid_value", "invalid artifact name"))
		}
		digest := core.DigestBytes(data)
		kind := "attachment"
		// Preserve caller-provided kind if encoded in receipt template artifacts.
		for _, a := range receipt.Artifacts {
			if a.Name == name {
				kind = a.Kind
			}
		}
		artifactList = append(artifactList, ReceiptArtifact{Name: name, Digest: digest, Kind: kind})
	}
	// Preserve declared attachments even if empty map? All required artifacts
	// must be supplied by caller; only write provided files.
	sort.Slice(artifactList, func(i, j int) bool { return artifactList[i].Name < artifactList[j].Name })
	receipt.Artifacts = artifactList
	receipt.ReportDigest = core.DigestBytes(reportRaw)
	receipt.Project = project
	receipt.Producer = producer
	receipt.Generation = reg.Generation
	receipt.Profile = reg.Profile
	receipt.Schema = 1
	if err := writeExclusive(filepath.Join(checkDir, "inputs.bin"), inputBytes, 0o444); err != nil {
		return fail(err)
	}
	if err := writeExclusive(filepath.Join(checkDir, receipt.Report), reportRaw, 0o444); err != nil {
		return fail(err)
	}
	for _, a := range artifactList {
		if err := writeExclusive(filepath.Join(checkDir, a.Name), artifacts[a.Name], 0o444); err != nil {
			return fail(err)
		}
	}
	raw, err := json.Marshal(receipt)
	if err != nil {
		return fail(err)
	}
	if err := writeExclusive(filepath.Join(checkDir, "receipt.json"), append(raw, '\n'), 0o444); err != nil {
		return fail(err)
	}
	_ = syncDir(checkDir)
	_ = os.Chmod(checkDir, 0o555)
	_ = syncDir(runDir)
	_ = syncDir(root)
	return checkDir, nil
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
