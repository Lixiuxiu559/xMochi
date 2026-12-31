//go:build darwin

package uninstall

import (
	"os/exec"
	"strings"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

// checkPrivateIsolationParentACL rejects macOS ACL entries conservatively.
// Mode/owner/sticky bits do not reflect NFSv4-style macOS ACL grants such as
// "everyone allow add_file" on a 0700 directory, so a fixed system ls -led
// probe is used; probe failure or any ACL entry line is treated as uncertain
// and rejected on the safe side.
func checkPrivateIsolationParentACL(path string) error {
	cmd := exec.Command("/bin/ls", "-led", path)
	cmd.Env = []string{"LC_ALL=C", "LANG=C", "PATH=/usr/bin:/bin"}
	out, err := cmd.Output()
	if err != nil {
		return core.NewError("untrusted_source", "无法确认父目录 "+path+" 的 macOS ACL（/bin/ls -led 探测失败），属性不确定按安全侧拒绝："+err.Error())
	}
	lines := make([]string, 0, 2)
	for _, line := range strings.Split(strings.TrimRight(string(out), "\r\n"), "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) > 1 {
		return core.NewError("untrusted_source", "父目录 "+path+" 存在 macOS ACL 条目（ls -led 报告 "+
			itoa(uint64(len(lines)-1))+" 项），其他 UID 可能获得目录项写权限，权限归属不确定按安全侧拒绝")
	}
	return nil
}
