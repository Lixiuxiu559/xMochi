package uninstall

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

type fileSnapshot struct {
	path     string
	mode     os.FileMode
	size     int64
	digest   string
	identity string
	info     os.FileInfo
}

func splitAbsolute(path string) (string, []string) {
	vol := filepath.VolumeName(path)
	root := string(filepath.Separator)
	if vol != "" {
		root = vol + string(filepath.Separator)
	}
	rest := strings.TrimPrefix(path, root)
	if rest == path {
		rest = strings.TrimPrefix(path, vol)
		rest = strings.TrimLeft(rest, `\/`)
	}
	var parts []string
	for _, part := range strings.Split(rest, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		parts = append(parts, part)
	}
	return root, parts
}

func validatePathBasic(path string) *core.UninstallProblem {
	if path == "" {
		return &core.UninstallProblem{Code: "invalid_path", Path: path, Message: "路径为空"}
	}
	clean := filepath.Clean(path)
	if !filepath.IsAbs(clean) {
		return &core.UninstallProblem{Code: "invalid_path", Path: path, Message: "路径必须是绝对路径"}
	}
	if err := validatePathPlatform(clean); err != nil {
		code := "invalid_path"
		var xe *core.Error
		if errors.As(err, &xe) && xe.Code != "" {
			code = xe.Code
		}
		return &core.UninstallProblem{Code: code, Path: path, Message: err.Error()}
	}
	if filepath.Dir(clean) == clean {
		return &core.UninstallProblem{Code: "invalid_path", Path: path, Message: "拒绝根目录或驱动器/卷根"}
	}
	return nil
}

// inspectPathChain checks every existing path component without following
// symlinks or reparse points and rejects forbidden .xmochi components even in
// suffix components that do not exist yet.
func inspectPathChain(path string, allowMissing bool) (exists bool, fi os.FileInfo, badCode, badPath string, err error) {
	clean := filepath.Clean(path)
	root, parts := splitAbsolute(clean)
	for _, part := range parts {
		if forbiddenComponent(part) {
			return false, nil, "invalid_path", filepath.Join(root, part), core.NewError("invalid_path", "路径包含 .xmochi 组件")
		}
	}
	if len(parts) == 0 {
		return true, nil, "invalid_path", clean, core.NewError("invalid_path", "根目录不允许")
	}
	cur := root
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		info, lerr := os.Lstat(cur)
		if lerr != nil {
			if errors.Is(lerr, os.ErrNotExist) {
				if allowMissing {
					return false, nil, "", "", nil
				}
				return false, nil, "invalid_file", cur, lerr
			}
			return false, nil, "invalid_file", cur, lerr
		}
		if isReparseOrSymlink(info) {
			return false, nil, "unsafe_link", cur, core.NewError("unsafe_link", "路径包含符号链接或重解析点")
		}
		if i < len(parts)-1 && !info.IsDir() {
			return false, nil, "invalid_file", cur, core.NewError("invalid_file", "路径父级不是目录")
		}
		if i == len(parts)-1 {
			return true, info, "", "", nil
		}
	}
	return true, fi, "", "", nil
}

func hashOpenFile(f *os.File) (string, error) {
	if f == nil {
		return "", core.NewError("invalid_file", "file handle missing")
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hashFileNoFollow(path string) (string, error) {
	f, err := openReadNoFollow(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	if st == nil || !st.Mode().IsRegular() || isReparseOrSymlink(st) {
		return "", core.NewError("invalid_file", "not a regular file")
	}
	return hashOpenFile(f)
}

func fingerprintFromStat(path string, fi os.FileInfo, digest string) string {
	return entryFingerprint(path, fi) + "|" + digest
}

func snapshotExecutable(path string, fi os.FileInfo) (fileSnapshot, error) {
	if fi == nil || !fi.Mode().IsRegular() || isReparseOrSymlink(fi) {
		return fileSnapshot{}, core.NewError("invalid_file", "current executable is not a regular file")
	}
	f, err := openReadNoFollow(path)
	if err != nil {
		return fileSnapshot{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return fileSnapshot{}, err
	}
	if !st.Mode().IsRegular() || !os.SameFile(fi, st) {
		return fileSnapshot{}, core.NewError("identity_changed", "executable identity changed while reading")
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return fileSnapshot{}, err
	}
	return fileSnapshot{
		path: path, mode: fi.Mode().Perm(), size: fi.Size(),
		digest: hex.EncodeToString(h.Sum(nil)), identity: fileIdentity(path, fi), info: fi,
	}, nil
}

func (s fileSnapshot) matchesPath(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return core.NewError("identity_changed", "file disappeared after confirmation")
		}
		return err
	}
	if !fi.Mode().IsRegular() || isReparseOrSymlink(fi) {
		return core.NewError("identity_changed", "file type changed after confirmation")
	}
	if s.info != nil && !os.SameFile(s.info, fi) {
		return core.NewError("identity_changed", "file identity changed after confirmation")
	}
	if fi.Mode().Perm() != s.mode || fi.Size() != s.size || fileIdentity(path, fi) != s.identity {
		return core.NewError("identity_changed", "file metadata changed after confirmation")
	}
	digest, err := hashFileNoFollow(path)
	if err != nil {
		return core.NewError("identity_changed", "file content changed or unreadable after confirmation")
	}
	if digest != s.digest {
		return core.NewError("identity_changed", "file content changed after confirmation")
	}
	return nil
}

func rootDirFingerprint(path string, fi os.FileInfo) string {
	if fi == nil || !fi.IsDir() || isReparseOrSymlink(fi) {
		return "invalid"
	}
	return fmt.Sprintf("dir|%04o|%s", fi.Mode().Perm(), fileIdentity(path, fi))
}

func entryFingerprint(path string, fi os.FileInfo) string {
	if fi == nil {
		return "missing"
	}
	kind := "other"
	switch {
	case fi.IsDir():
		kind = "dir"
	case fi.Mode().IsRegular():
		kind = "file"
	}
	return fmt.Sprintf("%s|%04o|%d|%d|%s", kind, fi.Mode().Perm(), fi.Size(), fi.ModTime().UnixNano(), fileIdentity(path, fi))
}

func fileFingerprint(path string, fi os.FileInfo, withDigest bool) (string, error) {
	if fi == nil {
		var err error
		fi, err = os.Lstat(path)
		if err != nil {
			return "", err
		}
	}
	if isReparseOrSymlink(fi) || !fi.Mode().IsRegular() {
		return "", core.NewError("invalid_file", "expected a regular file")
	}
	s := entryFingerprint(path, fi)
	if withDigest {
		d, err := hashFileNoFollow(path)
		if err != nil {
			return "", err
		}
		s += "|" + d
	}
	return s, nil
}

func codeOf(err error, fallback string) string {
	if err == nil {
		return ""
	}
	var xe *core.Error
	if errors.As(err, &xe) && xe.Code != "" {
		return xe.Code
	}
	if errors.Is(err, os.ErrPermission) {
		return "delete_failed"
	}
	return fallback
}

func pathOfErr(err error, fallback string) string {
	var xe *core.Error
	if errors.As(err, &xe) && xe.Path != "" {
		return xe.Path
	}
	return fallback
}
