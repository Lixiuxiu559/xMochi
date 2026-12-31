//go:build linux

package uninstall

import (
	"errors"
	"strings"
	"syscall"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

// checkPrivateIsolationParentACL rejects extended POSIX ACLs conservatively:
// mode/owner/sticky bits alone cannot represent named-user/group ACL grants,
// so an ACL-bearing parent is treated as uncertain and rejected on the safe
// side. Filesystems without xattr support report no ACL.
func checkPrivateIsolationParentACL(path string) error {
	sz, err := syscall.Listxattr(path, nil)
	if err != nil {
		if errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.ENOSYS) || errors.Is(err, syscall.EOPNOTSUPP) {
			return nil
		}
		return core.NewError("untrusted_source", "无法确认父目录 "+path+" 扩展 ACL（Listxattr 失败），属性不确定按安全侧拒绝："+err.Error())
	}
	if sz <= 0 {
		return nil
	}
	buf := make([]byte, sz)
	n, err := syscall.Listxattr(path, buf)
	if err != nil {
		if errors.Is(err, syscall.ERANGE) {
			return core.NewError("untrusted_source", "父目录 "+path+" 扩展 ACL 在查询期间变化，属性不确定按安全侧拒绝")
		}
		return core.NewError("untrusted_source", "无法读取父目录 "+path+" 扩展 ACL，属性不确定按安全侧拒绝："+err.Error())
	}
	for _, name := range strings.Split(string(buf[:n]), "\x00") {
		if strings.HasPrefix(name, "system.posix_acl_") {
			return core.NewError("untrusted_source", "父目录 "+path+" 存在扩展 POSIX ACL，其他 UID 可能获得写权限，权限归属不确定按安全侧拒绝")
		}
	}
	return nil
}
