// Command release builds and verifies xMochi release archives and checksums.
// It is used by the tagged release workflow and can be run locally:
//
//	go run ./scripts/release check-tag v0.1.0
//	go run ./scripts/release build --tag v0.1.0 --out dist
//	go run ./scripts/release verify --tag v0.1.0 --dir dist
package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
)

const (
	modulePath    = "github.com/Lixiuxiu559/xMochi"
	versionPkg    = modulePath + "/internal/core.Version"
	checksumsFile = "checksums.txt"
	maxBinarySize = 256 << 20
)

var formalTagRE = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

type target struct {
	goos   string
	goarch string
	asset  string
	inner  string
}

var releaseTargets = []target{
	{"darwin", "amd64", "xmochi_darwin_amd64.tar.gz", "xmochi"},
	{"darwin", "arm64", "xmochi_darwin_arm64.tar.gz", "xmochi"},
	{"linux", "amd64", "xmochi_linux_amd64.tar.gz", "xmochi"},
	{"linux", "arm64", "xmochi_linux_arm64.tar.gz", "xmochi"},
	{"windows", "amd64", "xmochi_windows_amd64.zip", "xmochi.exe"},
	{"windows", "arm64", "xmochi_windows_arm64.zip", "xmochi.exe"},
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: release check-tag <tag> | build --tag <tag> --out <dir> | verify --tag <tag> --dir <dir>")
	}
	switch args[0] {
	case "check-tag":
		if len(args) != 2 {
			return errors.New("usage: check-tag <tag>")
		}
		if err := validateTag(args[1]); err != nil {
			return err
		}
		fmt.Println(args[1])
		return nil
	case "build":
		tag, out, err := parseTagAndDir(args[1:], "--out")
		if err != nil {
			return err
		}
		return buildRelease(tag, out)
	case "verify":
		tag, dir, err := parseTagAndDir(args[1:], "--dir")
		if err != nil {
			return err
		}
		return verifyReleaseDir(tag, dir)
	default:
		return fmt.Errorf("unknown subcommand %q", args[0])
	}
}

func parseTagAndDir(args []string, dirFlag string) (string, string, error) {
	var tag, dir string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--tag":
			if i+1 >= len(args) {
				return "", "", errors.New("--tag requires a value")
			}
			i++
			tag = args[i]
		case dirFlag:
			if i+1 >= len(args) {
				return "", "", fmt.Errorf("%s requires a value", dirFlag)
			}
			i++
			dir = args[i]
		default:
			return "", "", fmt.Errorf("unknown argument %q", args[i])
		}
	}
	if tag == "" || dir == "" {
		return "", "", fmt.Errorf("both --tag and %s are required", dirFlag)
	}
	if err := validateTag(tag); err != nil {
		return "", "", err
	}
	return tag, dir, nil
}

func validateTag(tag string) error {
	if !formalTagRE.MatchString(tag) {
		return fmt.Errorf("tag %q is not a formal semantic version tag (expected vX.Y.Z without pre-release or build metadata)", tag)
	}
	return nil
}

func expectedNames() []string {
	names := make([]string, 0, len(releaseTargets)+1)
	for _, t := range releaseTargets {
		names = append(names, t.asset)
	}
	names = append(names, checksumsFile)
	sort.Strings(names)
	return names
}

func sha256HexBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func buildRelease(tag, outDir string) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	for _, probe := range []string{"go.mod", filepath.Join("cmd", "xmochi", "main.go")} {
		if _, err := os.Stat(filepath.Join(root, probe)); err != nil {
			return fmt.Errorf("run from the repository root: missing %s", probe)
		}
	}
	absOut, err := filepath.Abs(outDir)
	if err != nil {
		return err
	}
	if fi, err := os.Stat(absOut); err == nil {
		if !fi.IsDir() {
			return fmt.Errorf("output path %s is not a directory", absOut)
		}
		entries, rerr := os.ReadDir(absOut)
		if rerr != nil {
			return rerr
		}
		if len(entries) != 0 {
			return fmt.Errorf("output directory %s is not empty", absOut)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(absOut), 0o755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(filepath.Dir(absOut), ".xmochi-release-*")
	if err != nil {
		return err
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(stage)
		}
	}()
	binDir := filepath.Join(stage, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		return err
	}
	for _, t := range releaseTargets {
		binName := "xmochi"
		if t.goos == "windows" {
			binName = "xmochi.exe"
		}
		binPath := filepath.Join(binDir, t.goos+"_"+t.goarch, binName)
		if err := os.MkdirAll(filepath.Dir(binPath), 0o700); err != nil {
			return err
		}
		if err := goBuild(root, t, tag, binPath); err != nil {
			return err
		}
		data, err := os.ReadFile(binPath)
		if err != nil {
			return err
		}
		if len(data) == 0 {
			return fmt.Errorf("%s: built binary is empty", t.asset)
		}
		if !bytes.Contains(data, []byte(tag)) {
			return fmt.Errorf("%s: built binary does not embed version %s", t.asset, tag)
		}
		if t.goos == runtime.GOOS && t.goarch == runtime.GOARCH {
			if err := verifyNativeVersion(binPath, tag); err != nil {
				return err
			}
		}
		var archive []byte
		if t.goos == "windows" {
			archive, err = makeZip(t.inner, data)
		} else {
			archive, err = makeTarGz(t.inner, data)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", t.asset, err)
		}
		assetPath := filepath.Join(stage, t.asset)
		if err := os.WriteFile(assetPath, archive, 0o644); err != nil {
			return err
		}
		if err := os.Chmod(assetPath, 0o644); err != nil {
			return err
		}
	}
	var lines strings.Builder
	assetNames := make([]string, 0, len(releaseTargets))
	for _, t := range releaseTargets {
		assetNames = append(assetNames, t.asset)
	}
	sort.Strings(assetNames)
	for _, name := range assetNames {
		sum, err := sha256File(filepath.Join(stage, name))
		if err != nil {
			return err
		}
		lines.WriteString(sum)
		lines.WriteString("  ")
		lines.WriteString(name)
		lines.WriteByte('\n')
	}
	checksumsPath := filepath.Join(stage, checksumsFile)
	if err := os.WriteFile(checksumsPath, []byte(lines.String()), 0o644); err != nil {
		return err
	}
	if err := os.Chmod(checksumsPath, 0o644); err != nil {
		return err
	}
	if err := os.RemoveAll(binDir); err != nil {
		return err
	}
	// Verify the complete staging directory before publishing it.
	if err := verifyReleaseDir(tag, stage); err != nil {
		return err
	}
	if err := os.Chmod(stage, 0o755); err != nil {
		return err
	}
	if fi, err := os.Stat(absOut); err == nil && fi.IsDir() {
		if err := os.Remove(absOut); err != nil {
			return fmt.Errorf("cannot replace empty output directory %s: %w", absOut, err)
		}
	}
	if err := os.Rename(stage, absOut); err != nil {
		return err
	}
	published = true
	return nil
}

func goBuild(root string, t target, tag, out string) error {
	cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false",
		"-ldflags", "-X "+versionPkg+"="+tag, "-o", out, "./cmd/xmochi")
	cmd.Dir = root
	env := os.Environ()
	env = setEnv(env, "GOOS", t.goos)
	env = setEnv(env, "GOARCH", t.goarch)
	env = setEnv(env, "CGO_ENABLED", "0")
	cmd.Env = env
	outBytes, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("build %s/%s: %v: %s", t.goos, t.goarch, err, strings.TrimSpace(string(outBytes)))
	}
	return nil
}

func setEnv(env []string, key, value string) []string {
	prefix := key + "="
	for i, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			env[i] = prefix + value
			return env
		}
	}
	return append(env, prefix+value)
}

func verifyNativeVersion(binPath, tag string) error {
	cmd := exec.Command(binPath, "version")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("run built binary version: %v: %s", err, strings.TrimSpace(string(out)))
	}
	got := strings.TrimSpace(string(out))
	want := "xmochi " + tag
	if got != want {
		return fmt.Errorf("built binary version output %q, want %q", got, want)
	}
	return nil
}

var fixedArchiveTime = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

func makeTarGz(name string, data []byte) ([]byte, error) {
	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	tw := tar.NewWriter(gz)
	hdr := &tar.Header{
		Name:     name,
		Mode:     0o755,
		Size:     int64(len(data)),
		Typeflag: tar.TypeReg,
		ModTime:  fixedArchiveTime,
		Format:   tar.FormatUSTAR,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return nil, err
	}
	if _, err := tw.Write(data); err != nil {
		return nil, err
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func makeZip(name string, data []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	hdr := &zip.FileHeader{Name: name, Method: zip.Deflate}
	hdr.Modified = fixedArchiveTime
	hdr.SetMode(0o755)
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(data); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func verifyArchive(t target, data []byte, tag string) error {
	var bin []byte
	if t.goos == "windows" {
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return fmt.Errorf("%s: invalid zip: %v", t.asset, err)
		}
		if len(zr.File) != 1 {
			return fmt.Errorf("%s: zip must contain exactly one file, got %d entries", t.asset, len(zr.File))
		}
		f := zr.File[0]
		if f.Name != t.inner {
			return fmt.Errorf("%s: zip root entry is %q, want %q", t.asset, f.Name, t.inner)
		}
		if f.FileInfo().IsDir() || f.Mode()&os.ModeSymlink != 0 || !f.Mode().IsRegular() {
			return fmt.Errorf("%s: zip entry is not a regular file", t.asset)
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		bin, err = io.ReadAll(io.LimitReader(rc, maxBinarySize+1))
		cerr := rc.Close()
		if err != nil || cerr != nil {
			return fmt.Errorf("%s: cannot read zip entry", t.asset)
		}
	} else {
		gz, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("%s: invalid gzip: %v", t.asset, err)
		}
		defer gz.Close()
		tr := tar.NewReader(gz)
		count := 0
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return fmt.Errorf("%s: invalid tar: %v", t.asset, err)
			}
			count++
			if hdr.Name != t.inner {
				return fmt.Errorf("%s: tar root entry is %q, want %q", t.asset, hdr.Name, t.inner)
			}
			if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
				return fmt.Errorf("%s: tar entry is not a regular file", t.asset)
			}
			if hdr.Mode&0o777 != 0o755 {
				return fmt.Errorf("%s: tar entry mode is %o, want 755", t.asset, hdr.Mode&0o777)
			}
			bin, err = io.ReadAll(io.LimitReader(tr, maxBinarySize+1))
			if err != nil {
				return fmt.Errorf("%s: cannot read tar entry: %v", t.asset, err)
			}
		}
		if count != 1 {
			return fmt.Errorf("%s: tar must contain exactly one file, got %d entries", t.asset, count)
		}
	}
	if len(bin) == 0 || len(bin) > maxBinarySize {
		return fmt.Errorf("%s: archived binary has invalid size", t.asset)
	}
	if !bytes.Contains(bin, []byte(tag)) {
		return fmt.Errorf("%s: archived binary does not embed version %s", t.asset, tag)
	}
	return nil
}

func verifyReleaseDir(tag, dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	wantNames := expectedNames()
	found := map[string]bool{}
	for _, ent := range entries {
		if ent.IsDir() || !ent.Type().IsRegular() {
			return fmt.Errorf("%s: unexpected non-regular entry %s", dir, ent.Name())
		}
		found[ent.Name()] = true
	}
	if len(found) != len(wantNames) {
		return fmt.Errorf("%s: expected exactly %d release files, got %d", dir, len(wantNames), len(found))
	}
	for _, name := range wantNames {
		if !found[name] {
			return fmt.Errorf("%s: missing release file %s", dir, name)
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, checksumsFile))
	if err != nil {
		return err
	}
	lines := strings.Split(string(raw), "\n")
	if len(lines) == 0 || lines[len(lines)-1] != "" {
		return errors.New("checksums.txt must end with a newline")
	}
	lines = lines[:len(lines)-1]
	assetNames := make([]string, 0, len(releaseTargets))
	for _, t := range releaseTargets {
		assetNames = append(assetNames, t.asset)
	}
	sort.Strings(assetNames)
	if len(lines) != len(assetNames) {
		return fmt.Errorf("checksums.txt has %d lines, want %d", len(lines), len(assetNames))
	}
	for i, line := range lines {
		if strings.Contains(line, "\r") {
			return fmt.Errorf("checksums.txt line %d contains CR", i+1)
		}
		parts := strings.SplitN(line, "  ", 2)
		if len(parts) != 2 {
			return fmt.Errorf("checksums.txt line %d is malformed", i+1)
		}
		hash, name := parts[0], parts[1]
		if len(hash) != 64 || strings.ToLower(hash) != hash || strings.Trim(hash, "0123456789abcdef") != "" {
			return fmt.Errorf("checksums.txt line %d has invalid SHA-256", i+1)
		}
		if strings.ContainsAny(name, "/\\ \t*") || name == "" || name == "." || name == ".." {
			return fmt.Errorf("checksums.txt line %d has invalid filename", i+1)
		}
		if name != assetNames[i] {
			return fmt.Errorf("checksums.txt line %d filename %q is not in required sorted order", i+1, name)
		}
		sum, err := sha256File(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		if sum != hash {
			return fmt.Errorf("checksums.txt digest mismatch for %s", name)
		}
	}
	for _, t := range releaseTargets {
		data, err := os.ReadFile(filepath.Join(dir, t.asset))
		if err != nil {
			return err
		}
		if err := verifyArchive(t, data, tag); err != nil {
			return err
		}
	}
	return nil
}
