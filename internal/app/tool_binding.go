package app

import (
	"encoding/json"
	"path"
	"sort"
	"strings"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func toolIdentityDigest(ti *core.ToolIdentity) string {
	if ti == nil {
		return ""
	}
	b, err := json.Marshal(ti)
	if err != nil {
		return ""
	}
	return core.DigestBytes(b)
}

func inputBindingDigest(binding map[string]string) string {
	if len(binding) == 0 {
		return ""
	}
	keys := make([]string, 0, len(binding))
	for k := range binding {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte(0)
		b.WriteString(binding[k])
		b.WriteByte(0)
	}
	return core.DigestBytes([]byte(b.String()))
}

func cloneInputBinding(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneToolIdentity(in *core.ToolIdentity) *core.ToolIdentity {
	if in == nil {
		return nil
	}
	cp := *in
	return &cp
}

func toolIdentityEqual(a, b *core.ToolIdentity) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// buildCheckInputBinding binds declared rule/input files and workspace path
// operands (scripts) by mode and content digest.
func buildCheckInputBinding(snap *core.Snapshot, chk core.Check) (map[string]string, *core.Error) {
	required := []string{}
	candidates := map[string]bool{}
	if chk.Source != nil && !strings.HasPrefix(*chk.Source, "xmochi-template:") {
		required = append(required, *chk.Source)
		candidates[*chk.Source] = true
	}
	for _, in := range chk.Inputs {
		required = append(required, in)
		candidates[in] = true
	}
	for i, tok := range chk.Argv {
		if tok == "" || tok == "--" || strings.HasPrefix(tok, "-") {
			continue
		}
		if i == 0 {
			// argv[0] without a slash is resolved from PATH (tool identity);
			// a relative workspace executable is also a bound workspace input.
			if !strings.Contains(tok, "/") {
				continue
			}
		}
		clean := path.Clean(strings.ReplaceAll(tok, "\\", "/"))
		if !safeRelPath(clean) {
			continue
		}
		if _, ok := snap.Files[clean]; ok {
			candidates[clean] = true
		}
	}
	for _, r := range required {
		clean := path.Clean(strings.ReplaceAll(r, "\\", "/"))
		if reason, unsafe := snap.Unsafe[clean]; unsafe {
			return nil, core.NewError(reason, "输入路径不安全: "+clean)
		}
		if _, ok := snap.Files[clean]; !ok {
			return nil, core.NewError("missing_input", "输入文件缺失: "+r)
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(candidates))
	for k := range candidates {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := map[string]string{}
	for _, k := range keys {
		if _, ok := snap.Unsafe[k]; ok {
			return nil, core.NewError("untrusted_command", "输入路径不安全: "+k)
		}
		f := snap.Files[k]
		if f == nil {
			continue
		}
		out[k] = core.EncodeInputBindingValue(f.Mode, f.Digest)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func verifyInputBindingLive(b Backend, root string, binding map[string]string) (string, string) {
	if len(binding) == 0 {
		return "", ""
	}
	keys := make([]string, 0, len(binding))
	for k := range binding {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, rel := range keys {
		wantMode, wantDigest, ok := core.ParseInputBindingValue(binding[rel])
		if !ok {
			return "untrusted_command", "受信输入绑定值无效: " + rel + "；请重新运行 xmochi init 审阅授权"
		}
		mode, digest, code := b.ReadWorkspaceFileBinding(root, rel)
		if code != "" {
			return "untrusted_command", "受信输入文件缺失或不可读（" + code + "）: " + rel + "；请核对文件后重新运行 xmochi init 审阅授权"
		}
		if mode != wantMode || digest != wantDigest {
			return "untrusted_command", "受信输入文件内容或执行模式已变化: " + rel + "；请重新运行 xmochi init 审阅授权"
		}
	}
	return "", ""
}

func safeRelPath(p string) bool {
	if p == "" || strings.Contains(p, "\\") || strings.HasPrefix(p, "/") || strings.ContainsRune(p, 0) {
		return false
	}
	clean := path.Clean(p)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}

func toolFailureNext(argv []string, code string) string {
	name := "所需工具"
	if len(argv) > 0 {
		name = displayGofmtPath(argv[0])
	}
	if code == "missing_tool" {
		if len(argv) > 0 && core.IsGofmtExecutableName(argv[0]) {
			return "未找到 gofmt；请安装 Go 工具链并确保 gofmt 在 PATH 中（不会自动安装），或修正受信 argv/入口后重试；如已更新授权请重新运行 xmochi init 审阅"
		}
		return "未找到工具 " + name + "；请安装并确保其可在 PATH 中执行（不会自动安装），或修正受信 argv/入口后重试；如已更新授权请重新运行 xmochi init 审阅"
	}
	return "核对工具 " + name + " 的路径、可执行权限、内容与受信记录；请重新运行 xmochi init 审阅授权后再试（不会自动替换工具）"
}

func (a *App) verifyLiveToolAndBinding(root string, ce *checkEntry, rc *resolvedCheck, requireTool bool) (string, string) {
	if code, msg := verifyInputBindingLive(a.b, root, rc.InputBinding); code != "" {
		return code, msg
	}
	if len(rc.Argv) == 0 {
		return "", ""
	}
	cur, txe := a.b.ResolveToolIdentity(root, rc.Argv[0])
	if txe != nil {
		if !requireTool && txe.Code == "missing_tool" {
			return "", ""
		}
		return txe.Code, toolFailureNext(rc.Argv, txe.Code)
	}
	if rc.ToolIdentity != nil && !toolIdentityEqual(rc.ToolIdentity, cur) {
		return "untrusted_command", "工具身份与受信记录不一致（路径、可执行权限、大小、时间或内容变化）：请重新运行 xmochi init 审阅授权后再检查（不会自动替换工具）"
	}
	if ce != nil && ce.currentTool != nil && !toolIdentityEqual(ce.currentTool, cur) {
		return "untrusted_command", "工具在运行期间发生身份变化：已停止后续启动；请重新运行 xmochi init 审阅授权后再检查"
	}
	return "", ""
}
