package adapter

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"github.com/Lixiuxiu559/xMochi/internal/core"
	sj "github.com/Lixiuxiu559/xMochi/internal/strictjson"
)

// toolScan collects read-only candidates during Discover's existing walk.
// It never executes project tools and never changes module discovery.
type toolScan struct {
	root              string
	manifests         []toolManifest
	eslintConfigs     []string
	checkstyleConfigs []string
	wrappers          []string
	unreadable        []string
	depthLimited      []string
}

type toolManifest struct {
	path string
	name string
}

func newToolScan(root string) *toolScan {
	return &toolScan{root: root}
}

func (s *toolScan) addManifest(path, name string) {
	s.manifests = append(s.manifests, toolManifest{path: path, name: name})
}

func (s *toolScan) observeFile(path string, _ os.DirEntry) {
	name := filepath.Base(path)
	if isWrapperFileName(name) {
		s.wrappers = append(s.wrappers, path)
	}
	if isESLintConfigFileName(name) {
		s.eslintConfigs = append(s.eslintConfigs, path)
	}
	if isCheckstyleConfigFileName(name) {
		s.checkstyleConfigs = append(s.checkstyleConfigs, path)
	}
}

func (s *toolScan) addUnreadable(path string, err error) {
	rel := relSlash(s.root, path)
	if rel == "" {
		rel = "."
	}
	s.unreadable = append(s.unreadable, rel+"（"+err.Error()+"）")
}

func (s *toolScan) addDepthLimited(path string) {
	s.depthLimited = append(s.depthLimited, relSlash(s.root, path))
}

func isWrapperFileName(name string) bool {
	switch strings.ToLower(name) {
	case "mvnw", "mvnw.cmd", "gradlew", "gradlew.bat":
		return true
	}
	return false
}

func isESLintConfigFileName(name string) bool {
	switch strings.ToLower(name) {
	case ".eslintrc", ".eslintrc.js", ".eslintrc.cjs", ".eslintrc.json", ".eslintrc.mjs",
		".eslintrc.yaml", ".eslintrc.yml",
		"eslint.config.js", "eslint.config.cjs", "eslint.config.mjs",
		"eslint.config.ts", "eslint.config.mts", "eslint.config.cts":
		return true
	}
	return false
}

func isCheckstyleConfigFileName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".xml") && strings.Contains(lower, "checkstyle")
}

type moduleInfo struct {
	ID   string
	Root string
}

func moduleInfoList(modules []core.DiscoveredModule) []moduleInfo {
	out := make([]moduleInfo, 0, len(modules))
	for _, m := range modules {
		out = append(out, moduleInfo{ID: m.ID, Root: normalizeToolRel(m.Root)})
	}
	return out
}

func moduleByRootMap(modules []core.DiscoveredModule) map[string]string {
	out := map[string]string{}
	for _, m := range modules {
		out[normalizeToolRel(m.Root)] = m.ID
	}
	return out
}

func normalizeToolRel(p string) string {
	p = filepath.ToSlash(filepath.Clean(p))
	if p == "" || p == "." {
		return "."
	}
	return p
}

func modulesAtDir(byRoot map[string]string, root, dirAbs string) []string {
	rel := normalizeToolRel(relSlash(root, dirAbs))
	if id, ok := byRoot[rel]; ok && id != "" {
		return []string{id}
	}
	return nil
}

func pathWithinToolDir(base, child string) bool {
	base = normalizeToolRel(base)
	child = normalizeToolRel(child)
	if base == "." {
		return true
	}
	return child == base || strings.HasPrefix(child, base+"/")
}

func modulesUnderDir(modules []moduleInfo, root, dirAbs string) []string {
	dirRel := normalizeToolRel(relSlash(root, dirAbs))
	var out []string
	for _, m := range modules {
		if pathWithinToolDir(dirRel, m.Root) {
			out = append(out, m.ID)
		}
	}
	return sortedUniqueStrings(out)
}

func modulesContainingDirDeepest(modules []moduleInfo, root, dirAbs string) []string {
	dirRel := normalizeToolRel(relSlash(root, dirAbs))
	maxDepth := -1
	var out []string
	for _, m := range modules {
		if !pathWithinToolDir(m.Root, dirRel) {
			continue
		}
		depth := 0
		if m.Root != "." {
			depth = strings.Count(m.Root, "/") + 1
		}
		if depth > maxDepth {
			maxDepth = depth
			out = []string{m.ID}
		} else if depth == maxDepth {
			out = append(out, m.ID)
		}
	}
	return sortedUniqueStrings(out)
}

func attributeConfigModules(modules []moduleInfo, root, cfgAbs string, fallbackAll bool) (ids []string, inferred bool, unclear bool) {
	cfgDir := filepath.Dir(cfgAbs)
	if ids = modulesUnderDir(modules, root, cfgDir); len(ids) > 0 {
		return ids, false, false
	}
	if ids = modulesContainingDirDeepest(modules, root, cfgDir); len(ids) > 0 {
		return ids, false, false
	}
	if len(modules) == 0 {
		return nil, false, true
	}
	if fallbackAll {
		for _, m := range modules {
			ids = append(ids, m.ID)
		}
		return sortedUniqueStrings(ids), true, false
	}
	return nil, false, true
}

func attributeWrapperModules(modules []moduleInfo, root, wrapperAbs string) (ids []string, inferred bool, unclear bool) {
	dir := filepath.Dir(wrapperAbs)
	if ids = modulesUnderDir(modules, root, dir); len(ids) > 0 {
		return ids, false, false
	}
	if ids = modulesContainingDirDeepest(modules, root, dir); len(ids) > 0 {
		return ids, false, false
	}
	if len(modules) == 0 {
		return nil, false, true
	}
	for _, m := range modules {
		ids = append(ids, m.ID)
	}
	return sortedUniqueStrings(ids), true, false
}

func modulesByIDs(modules []core.DiscoveredModule, ids []string) []moduleInfo {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var out []moduleInfo
	for _, m := range modules {
		if want[m.ID] {
			out = append(out, moduleInfo{ID: m.ID, Root: normalizeToolRel(m.Root)})
		}
	}
	return out
}

func sortedUniqueStrings(xs []string) []string {
	if len(xs) == 0 {
		return nil
	}
	cp := append([]string(nil), xs...)
	sort.Strings(cp)
	out := cp[:0]
	for _, x := range cp {
		if x == "" {
			continue
		}
		if len(out) == 0 || out[len(out)-1] != x {
			out = append(out, x)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func mergeSortedStrings(a, b []string) []string {
	all := make([]string, 0, len(a)+len(b))
	all = append(all, a...)
	all = append(all, b...)
	return sortedUniqueStrings(all)
}

func readToolFile(path string) ([]byte, error) {
	return readNoSymlink(path, maxJSONBytes)
}

func pathHasIgnoredToolDir(rel string) bool {
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if part == "" || part == "." {
			continue
		}
		if skipDirs[part] {
			return true
		}
		if strings.HasPrefix(part, ".") && part != ".." {
			return true
		}
	}
	return false
}

func baseToolLimitations() []string {
	return []string{
		"扫描范围：根目录下深度≤4，跳过隐藏目录及 node_modules/target/build/dist/vendor/.xmochi/out/.idea/.vscode 等忽略目录；仅只读元数据，不执行构建/工具、不联网、不安装、不写授权",
		"入口判定：项目本地优先，其次 PATH；仅复用只读查找/stat，不确认构建图或依赖安装状态，发现入口不等于可运行或通过",
	}
}

func scanToolLimitations(scan *toolScan) []string {
	out := []string{}
	if dirs := sortedUniqueStrings(scan.depthLimited); len(dirs) > 0 {
		shown := dirs
		suffix := ""
		if len(shown) > 8 {
			shown = shown[:8]
			suffix = fmt.Sprintf(" 等 %d 个", len(dirs))
		}
		out = append(out, "扫描深度上限 4：已跳过更深目录（"+strings.Join(shown, ", ")+suffix+"），未扫描其中可能的清单/配置")
	}
	if bad := sortedUniqueStrings(scan.unreadable); len(bad) > 0 {
		shown := bad
		suffix := ""
		if len(shown) > 8 {
			shown = shown[:8]
			suffix = fmt.Sprintf(" 等 %d 项", len(bad))
		}
		out = append(out, "不可读路径："+strings.Join(shown, "; ")+suffix+"（无法确认其中是否有相关清单/配置）")
	}
	return out
}

func addToolClue(m map[string]*core.ToolHintClue, path, kind, detail string, modules []string) {
	path = normalizeToolRel(path)
	mods := sortedUniqueStrings(modules)
	if cur, ok := m[path]; ok {
		if kind != "" && cur.Kind != kind {
			if cur.Kind == "" {
				cur.Kind = kind
			} else if !strings.Contains(cur.Kind, kind) {
				cur.Kind += "," + kind
			}
		}
		if detail != "" && !strings.Contains(cur.Detail, detail) {
			if cur.Detail != "" {
				cur.Detail += "; "
			}
			cur.Detail += detail
		}
		cur.Modules = mergeSortedStrings(cur.Modules, mods)
		cur.Shared = len(cur.Modules) > 1
		return
	}
	m[path] = &core.ToolHintClue{Path: path, Kind: kind, Detail: detail, Modules: mods, Shared: len(mods) > 1}
}

func addToolEntry(m map[string]*core.ToolHintEntry, e core.ToolHintEntry) {
	e.Path = normalizeToolRel(e.Path)
	key := e.Source + "\x00" + e.Path
	e.Modules = sortedUniqueStrings(e.Modules)
	e.Shared = len(e.Modules) > 1
	if cur, ok := m[key]; ok {
		if e.Detail != "" && !strings.Contains(cur.Detail, e.Detail) {
			if cur.Detail != "" {
				cur.Detail += "; "
			}
			cur.Detail += e.Detail
		}
		cur.Modules = mergeSortedStrings(cur.Modules, e.Modules)
		cur.Shared = len(cur.Modules) > 1
		cur.Executable = cur.Executable || e.Executable
		cur.Symlink = cur.Symlink || e.Symlink
		cur.IgnoredDir = cur.IgnoredDir || e.IgnoredDir
		if e.SnapshotGuaranteed != nil && *e.SnapshotGuaranteed == false {
			f := false
			cur.SnapshotGuaranteed = &f
		}
		cur.OnlyWrapper = cur.OnlyWrapper || e.OnlyWrapper
		cur.NeedsAuthorization = cur.NeedsAuthorization || e.NeedsAuthorization
		return
	}
	cp := e
	m[key] = &cp
}

func sortedToolClues(m map[string]*core.ToolHintClue) []core.ToolHintClue {
	out := make([]core.ToolHintClue, 0, len(m))
	for _, c := range m {
		cp := *c
		cp.Modules = sortedUniqueStrings(cp.Modules)
		cp.Shared = len(cp.Modules) > 1
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Detail < out[j].Detail
	})
	return out
}

func entrySourceRank(source string) int {
	if source == core.ToolHintSourceProjectLocal {
		return 0
	}
	if source == core.ToolHintSourcePath {
		return 1
	}
	return 2
}

func sortedToolEntries(m map[string]*core.ToolHintEntry) []core.ToolHintEntry {
	out := make([]core.ToolHintEntry, 0, len(m))
	for _, e := range m {
		cp := *e
		cp.Modules = sortedUniqueStrings(cp.Modules)
		cp.Shared = len(cp.Modules) > 1
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool {
		ri, rj := entrySourceRank(out[i].Source), entrySourceRank(out[j].Source)
		if ri != rj {
			return ri < rj
		}
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}

func sharedToolClueCount(decls []core.ToolHintClue, entries []core.ToolHintEntry) int {
	n := 0
	for _, d := range decls {
		if d.Shared {
			n++
		}
	}
	for _, e := range entries {
		if e.Shared {
			n++
		}
	}
	return n
}

func evidenceModuleIDs(decls []core.ToolHintClue, entries []core.ToolHintEntry) []string {
	var ids []string
	for _, d := range decls {
		ids = append(ids, d.Modules...)
	}
	for _, e := range entries {
		ids = append(ids, e.Modules...)
	}
	return sortedUniqueStrings(ids)
}

func probeLocalToolEntry(abs string) (present, executable, symlink bool, note string) {
	fi, err := os.Lstat(abs)
	if err != nil {
		return false, false, false, ""
	}
	present = true
	if isLinkOrReparse(fi) {
		return true, false, true, "符号链接入口线索（未跟随；未确认可执行）"
	}
	if !fi.Mode().IsRegular() {
		return true, false, false, "入口不是普通文件"
	}
	exe, reason := resolveExecutable(filepath.Dir(abs), "./"+filepath.Base(abs))
	if exe != "" {
		return true, true, false, ""
	}
	switch reason {
	case "executable permission missing":
		return true, false, false, "入口文件存在但缺少可执行权限"
	case "unsupported executable type":
		return true, false, false, "入口扩展名/类型当前平台不视为可执行"
	default:
		return true, false, false, "入口存在但未通过只读可执行检查（" + reason + "）"
	}
}

func pathToolEntryClues(names ...string) []core.ToolHintEntry {
	pathEnv := os.Getenv("PATH")
	var out []core.ToolHintEntry
	for _, name := range names {
		exe, ok := lookPathSafe(name, pathEnv)
		if !ok {
			continue
		}
		out = append(out, core.ToolHintEntry{
			Path: filepath.ToSlash(exe), Kind: "path_binary", Source: core.ToolHintSourcePath,
			Detail:     "PATH 只读入口线索（未执行；后续执行需明确授权确认）",
			Executable: true, NeedsAuthorization: true,
		})
	}
	return out
}

// ---- Checkstyle ---------------------------------------------------------

var (
	reGradleCheckstyleWord   = regexp.MustCompile(`(?i)\bcheckstyle\b`)
	reGradleCheckstylePlugin = regexp.MustCompile(`(?i)(\bid\s*\(?\s*['"]checkstyle['"]|\bapply\s+plugin\s*:\s*['"]checkstyle['"]|\bplugins\s*\{[^}]*\bcheckstyle\b)`)
	reGradleCheckstyleTask   = regexp.MustCompile(`(?i)(\bcheckstyle(?:Main|Test)\b|\btasks\.checkstyle\b|\bcheckstyle\s*\{)`)
	reGradleCheckstyleConfig = regexp.MustCompile(`(?i)(\bconfigFile\b|\bconfigProperties\b|\bcheckstyle\.xml\b)`)
)

func stripGradleComments(s string) string {
	var b strings.Builder
	inLine, inBlock := false, false
	var quote byte
	for i := 0; i < len(s); {
		c := s[i]
		if inLine {
			if c == '\n' {
				inLine = false
				b.WriteByte(c)
			}
			i++
			continue
		}
		if inBlock {
			if c == '*' && i+1 < len(s) && s[i+1] == '/' {
				inBlock = false
				i += 2
				continue
			}
			if c == '\n' {
				b.WriteByte('\n')
			}
			i++
			continue
		}
		if quote != 0 {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(s) {
				i++
				b.WriteByte(s[i])
			} else if c == quote {
				quote = 0
			}
			i++
			continue
		}
		if c == '/' && i+1 < len(s) && s[i+1] == '/' {
			inLine = true
			i += 2
			continue
		}
		if c == '/' && i+1 < len(s) && s[i+1] == '*' {
			inBlock = true
			i += 2
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

func inspectGradleCheckstyle(data []byte) []string {
	text := stripGradleComments(string(data))
	if !reGradleCheckstyleWord.MatchString(text) {
		return nil
	}
	var clues []string
	if reGradleCheckstylePlugin.MatchString(text) {
		clues = append(clues, "plugin: checkstyle")
	}
	if reGradleCheckstyleTask.MatchString(text) {
		clues = append(clues, "task/config: checkstyle")
	}
	if strings.Contains(strings.ToLower(text), "checkstyle.xml") || reGradleCheckstyleConfig.MatchString(text) {
		clues = append(clues, "configFile/checkstyle.xml")
	}
	if len(clues) == 0 {
		clues = append(clues, "reference: checkstyle")
	}
	return clues
}

func inspectPomCheckstyle(data []byte) ([]string, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var stack []string
	var texts []string
	var clues []string
	seen := map[string]bool{}
	add := func(s string) {
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		clues = append(clues, s)
	}
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := strings.ToLower(t.Name.Local)
			stack = append(stack, name)
			texts = append(texts, "")
			if strings.Contains(name, "checkstyle") && name != "artifactid" {
				add("配置元素: " + t.Name.Local)
			}
		case xml.CharData:
			if len(texts) > 0 {
				texts[len(texts)-1] += string(t)
			}
		case xml.EndElement:
			if len(stack) == 0 {
				continue
			}
			idx := len(stack) - 1
			name := stack[idx]
			text := strings.TrimSpace(texts[idx])
			lowerText := strings.ToLower(text)
			switch name {
			case "artifactid":
				if lowerText == "maven-checkstyle-plugin" {
					add("maven-checkstyle-plugin")
				} else if lowerText == "checkstyle" {
					add("artifactId: checkstyle")
				}
			case "configlocation", "configfile", "suppressionslocation", "suppressionsfile", "headerlocation", "propertieslocation":
				if lowerText != "" && (strings.Contains(lowerText, "checkstyle") || strings.HasSuffix(lowerText, ".xml")) {
					add(name + ": " + text)
				}
			}
			if lowerText != "" && strings.Contains(lowerText, "checkstyle") && strings.HasSuffix(lowerText, ".xml") {
				add("配置引用: " + text)
			}
			stack = stack[:idx]
			texts = texts[:idx]
		}
	}
	return clues, nil
}

func validateXMLToolConfig(data []byte) error {
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		_, err := dec.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func buildCheckstyleHint(root string, scan *toolScan, modules []core.DiscoveredModule) (core.ToolHint, bool) {
	byRoot := moduleByRootMap(modules)
	var javaModuleIDs []string
	javaManifestDirs := map[string]bool{}
	declMap := map[string]*core.ToolHintClue{}
	var parseFailures []string

	for _, mf := range scan.manifests {
		name := strings.ToLower(mf.name)
		if name != "pom.xml" && name != "build.gradle" && name != "build.gradle.kts" {
			continue
		}
		dir := filepath.Dir(mf.path)
		javaManifestDirs[dir] = true
		mods := modulesAtDir(byRoot, root, dir)
		javaModuleIDs = append(javaModuleIDs, mods...)
		rel := relSlash(root, mf.path)
		data, err := readToolFile(mf.path)
		if err != nil {
			parseFailures = append(parseFailures, rel+"（无法读取："+err.Error()+"）")
			continue
		}
		var clues []string
		kind := "maven_pom"
		if name == "pom.xml" {
			clues, err = inspectPomCheckstyle(data)
			if err != nil {
				parseFailures = append(parseFailures, rel+"（XML 解析失败："+err.Error()+"）")
				continue
			}
		} else {
			kind = "gradle"
			clues = inspectGradleCheckstyle(data)
		}
		if len(clues) > 0 {
			addToolClue(declMap, rel, kind, strings.Join(clues, "; "), mods)
		}
	}

	javaModules := modulesByIDs(modules, sortedUniqueStrings(javaModuleIDs))
	var attributionLimitations []string
	attributionUnclear := false
	for _, cfg := range scan.checkstyleConfigs {
		rel := relSlash(root, cfg)
		data, err := readToolFile(cfg)
		if err != nil {
			parseFailures = append(parseFailures, rel+"（无法读取："+err.Error()+"）")
			continue
		}
		if err := validateXMLToolConfig(data); err != nil {
			parseFailures = append(parseFailures, rel+"（XML 解析失败："+err.Error()+"）")
			continue
		}
		mods, inferred, unclear := attributeConfigModules(javaModules, root, cfg, true)
		if inferred {
			attributionLimitations = append(attributionLimitations, "共享线索归属："+rel+" 按目录范围推断，可能覆盖更多/更少模块")
		}
		if unclear {
			attributionUnclear = true
			attributionLimitations = append(attributionLimitations, "未发现 Java 清单，Checkstyle 配置 "+rel+" 归属/模块范围无法确定")
		}
		addToolClue(declMap, rel, "checkstyle_config", "checkstyle XML 配置（仅只读识别，未解析配置语义）", mods)
	}

	entryMap := map[string]*core.ToolHintEntry{}
	wrapperFound := false
	for _, w := range scan.wrappers {
		present, executable, symlink, note := probeLocalToolEntry(w)
		if !present {
			continue
		}
		rel := relSlash(root, w)
		wrapperFound = true
		mods, inferred, unclear := attributeWrapperModules(javaModules, root, w)
		if inferred {
			attributionLimitations = append(attributionLimitations, "共享线索归属："+rel+" 按目录范围推断，可能覆盖更多/更少模块")
		}
		if unclear {
			attributionUnclear = true
			attributionLimitations = append(attributionLimitations, "未发现 Java 清单，wrapper "+rel+" 归属/插件依赖无法确认")
		}
		detail := "仅 wrapper 入口线索，不能确认插件/依赖已装或快照可用"
		if note != "" {
			detail += "；" + note
		}
		ignored := pathHasIgnoredToolDir(rel)
		var snap *bool
		if ignored {
			f := false
			snap = &f
		}
		addToolEntry(entryMap, core.ToolHintEntry{
			Path: rel, Kind: "wrapper", Source: core.ToolHintSourceProjectLocal,
			Detail: detail, Modules: mods, Executable: executable, Symlink: symlink,
			IgnoredDir: ignored, SnapshotGuaranteed: snap, OnlyWrapper: true, NeedsAuthorization: true,
		})
	}

	relevant := len(javaManifestDirs) > 0 || len(declMap) > 0 || wrapperFound || len(scan.checkstyleConfigs) > 0 || len(parseFailures) > 0
	if !relevant {
		return core.ToolHint{}, false
	}

	pathEntries := pathToolEntryClues("mvn", "gradle")
	for _, e := range pathEntries {
		addToolEntry(entryMap, e)
	}
	decls := sortedToolClues(declMap)
	entries := sortedToolEntries(entryMap)

	limitations := baseToolLimitations()
	limitations = append(limitations, scanToolLimitations(scan)...)
	for _, pf := range sortedUniqueStrings(parseFailures) {
		limitations = append(limitations, "解析/读取失败："+pf)
	}
	limitations = append(limitations, sortedUniqueStrings(attributionLimitations)...)
	if wrapperFound {
		limitations = append(limitations, "仅发现 wrapper（mvnw/gradlew）：不能确认 Checkstyle 插件/依赖已装或快照可用")
	}
	ignoredEntry := false
	for _, e := range entries {
		if e.IgnoredDir {
			ignoredEntry = true
		}
	}
	if ignoredEntry {
		limitations = append(limitations, "项目本地入口位于忽略/跳过依赖目录（node_modules 等）：不保证进入快照或可执行")
	}
	limitations = sortedUniqueStrings(limitations)

	usablePath := false
	for _, e := range entries {
		if e.Source == core.ToolHintSourcePath && e.Executable {
			usablePath = true
		}
	}
	scopeLimited := len(scan.depthLimited) > 0 || len(scan.unreadable) > 0

	var status, source, summary, next string
	switch {
	case len(parseFailures) > 0:
		status = core.ToolHintStatusIndeterminate
		if usablePath {
			source = core.ToolHintSourcePath
		} else if wrapperFound {
			source = core.ToolHintSourceProjectLocal
		}
		summary = "部分清单/配置不可读或解析失败，无法判断 Checkstyle 声明/入口"
		next = "修复不可读或无法解析的清单/配置后重新运行 xmochi init；不会自动执行、安装或写授权。"
	case len(decls) > 0:
		if usablePath {
			status = core.ToolHintStatusEntryFound
			source = core.ToolHintSourcePath
			summary = fmt.Sprintf("发现声明/配置 %d 项与仅 PATH 可执行线索（mvn/gradle）", len(decls))
			if wrapperFound {
				summary += "，另有仅 wrapper 线索"
			}
			summary += "；不表示项目本地插件/依赖已装，未执行工具"
			next = "仅 PATH 可执行线索不代表项目本地 Checkstyle 已安装；如需检查请显式配置并重新运行 xmochi init 审阅授权，不会自动执行或安装。"
		} else if wrapperFound {
			status = core.ToolHintStatusIndeterminate
			source = core.ToolHintSourceProjectLocal
			summary = fmt.Sprintf("发现声明/配置 %d 项，但仅有 wrapper 入口（mvnw/gradlew）；无法确认插件/依赖已装或快照可用", len(decls))
			next = "确认构建配置中的 Checkstyle 插件/依赖并补齐可用入口后重新运行 xmochi init；不会自动执行或安装。"
		} else if attributionUnclear {
			status = core.ToolHintStatusIndeterminate
			summary = "发现 Checkstyle 配置，但无法确定归属/模块范围，无法判断入口状态"
			next = "确认 Checkstyle 配置归属与 Maven/Gradle 入口后重新运行 xmochi init；不会自动执行、安装或写授权。"
		} else {
			status = core.ToolHintStatusDeclaredOnly
			summary = fmt.Sprintf("发现声明/配置 %d 项，未发现可执行/可用入口", len(decls))
			next = "确认并补齐项目本地 Maven/Gradle Checkstyle 入口或依赖后重新运行 xmochi init；不会自动执行、安装或写授权。"
		}
	case wrapperFound && !usablePath:
		status = core.ToolHintStatusIndeterminate
		source = core.ToolHintSourceProjectLocal
		summary = "仅发现 wrapper 入口（mvnw/gradlew），无法确认 Checkstyle 插件/依赖已装或快照可用"
		next = "仅 wrapper 不能确认 Checkstyle 插件/依赖已装；确认构建配置后重新运行 xmochi init，不会自动执行或安装。"
	case usablePath:
		status = core.ToolHintStatusEntryFound
		source = core.ToolHintSourcePath
		if wrapperFound {
			summary = "仅发现 PATH 可执行线索（mvn/gradle）与 wrapper；项目未声明/未确认 Checkstyle 插件/依赖，不冒充项目已装，未执行工具"
		} else {
			summary = "仅发现 PATH 可执行线索（mvn/gradle）；项目未声明/未确认 Checkstyle 插件/依赖，不冒充项目已装，未执行工具"
		}
		next = "仅 PATH 可执行线索不代表项目已接入 Checkstyle；如需检查请补齐项目配置/入口后重新运行 xmochi init，不会自动执行或安装。"
	case scopeLimited:
		status = core.ToolHintStatusIndeterminate
		summary = "在已扫描范围内未发现 Checkstyle 声明或入口，但扫描范围受限或存在不可读路径，无法判断"
		next = "确认扫描范围/权限或补齐 Maven/Gradle Checkstyle 配置后重新运行 xmochi init；不会自动执行或安装。"
	default:
		status = core.ToolHintStatusNotFound
		summary = "在已扫描范围内未发现 Checkstyle 声明或入口"
		next = "如需 Checkstyle 检查，可补齐 Maven/Gradle Checkstyle 插件或配置后重新运行 xmochi init；不会自动安装或执行。"
	}

	related := mergeSortedStrings(sortedUniqueStrings(javaModuleIDs), evidenceModuleIDs(decls, entries))
	return core.ToolHint{
		Tool: "checkstyle", Label: "Checkstyle", Status: status, ReadOnly: true, Source: source,
		Summary: summary, Next: next, ModuleCount: len(related),
		SharedClueCount: sharedToolClueCount(decls, entries),
		Declarations:    decls, Entries: entries, Limitations: limitations,
	}, true
}

// ---- ESLint -------------------------------------------------------------

var reESLintWord = regexp.MustCompile(`(?i)(^|[^a-z0-9_-])eslint([^a-z0-9_-]|$)`)

func isESLintDependency(name string) bool {
	lower := strings.ToLower(name)
	if lower == "eslint" || lower == "typescript-eslint" {
		return true
	}
	for _, prefix := range []string{"eslint-", "@eslint/", "@typescript-eslint/"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

func inspectPackageJSONESLint(data []byte) ([]string, error) {
	v, se := sj.Parse(data)
	if se != nil {
		return nil, fmt.Errorf("JSON 解析失败：%s", se.Code)
	}
	o, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("package.json 根不是对象")
	}
	var parts []string
	for _, field := range []string{"dependencies", "devDependencies"} {
		deps, ok := o[field].(map[string]any)
		if !ok {
			continue
		}
		var names []string
		for k := range deps {
			if isESLintDependency(k) {
				names = append(names, k)
			}
		}
		sort.Strings(names)
		if len(names) > 0 {
			parts = append(parts, field+": "+strings.Join(names, ", "))
		}
	}
	if sc, ok := o["scripts"].(map[string]any); ok {
		var scripts []string
		for k, v := range sc {
			s, ok := v.(string)
			if !ok {
				continue
			}
			if reESLintWord.MatchString(s) || strings.Contains(strings.ToLower(s), "eslint") {
				scripts = append(scripts, k+"="+s)
			}
		}
		sort.Strings(scripts)
		if len(scripts) > 0 {
			parts = append(parts, "scripts: "+strings.Join(scripts, "; "))
		}
	}
	if cfg, ok := o["eslintConfig"]; ok && cfg != nil {
		parts = append(parts, "eslintConfig")
	}
	return parts, nil
}

func localESLintEntryNames() []string {
	if runtime.GOOS == "windows" {
		return []string{"node_modules/.bin/eslint.exe", "node_modules/.bin/eslint.cmd", "node_modules/.bin/eslint"}
	}
	return []string{"node_modules/.bin/eslint"}
}

func buildESLintHint(root string, scan *toolScan, modules []core.DiscoveredModule) (core.ToolHint, bool) {
	byRoot := moduleByRootMap(modules)
	var jsModuleIDs []string
	jsManifestDirs := map[string]bool{}
	declMap := map[string]*core.ToolHintClue{}
	var parseFailures []string

	for _, mf := range scan.manifests {
		if strings.ToLower(mf.name) != "package.json" {
			continue
		}
		dir := filepath.Dir(mf.path)
		jsManifestDirs[dir] = true
		mods := modulesAtDir(byRoot, root, dir)
		jsModuleIDs = append(jsModuleIDs, mods...)
		rel := relSlash(root, mf.path)
		data, err := readToolFile(mf.path)
		if err != nil {
			parseFailures = append(parseFailures, rel+"（无法读取："+err.Error()+"）")
			continue
		}
		parts, err := inspectPackageJSONESLint(data)
		if err != nil {
			parseFailures = append(parseFailures, rel+"（"+err.Error()+"）")
			continue
		}
		if len(parts) > 0 {
			addToolClue(declMap, rel, "package_json", strings.Join(parts, "; "), mods)
		}
	}

	jsModules := modulesByIDs(modules, sortedUniqueStrings(jsModuleIDs))
	var attributionLimitations []string
	attributionUnclear := false
	for _, cfg := range scan.eslintConfigs {
		rel := relSlash(root, cfg)
		data, err := readToolFile(cfg)
		if err != nil {
			parseFailures = append(parseFailures, rel+"（无法读取："+err.Error()+"）")
			continue
		}
		if strings.HasSuffix(strings.ToLower(filepath.Base(cfg)), ".json") {
			if _, se := sj.Parse(data); se != nil {
				parseFailures = append(parseFailures, rel+"（JSON 解析失败："+se.Code+"）")
				continue
			}
		}
		mods, inferred, unclear := attributeConfigModules(jsModules, root, cfg, true)
		if inferred {
			attributionLimitations = append(attributionLimitations, "共享线索归属："+rel+" 按目录范围推断，可能覆盖更多/更少模块")
		}
		if unclear {
			attributionUnclear = true
			attributionLimitations = append(attributionLimitations, "未发现 JS/TS 清单，ESLint 配置 "+rel+" 归属/模块范围无法确定")
		}
		addToolClue(declMap, rel, "eslint_config", "ESLint 配置（按常见文件名只读识别，未解析 JS 配置语义）", mods)
	}

	entryMap := map[string]*core.ToolHintEntry{}
	localCandidateDirs := map[string]bool{root: true}
	for dir := range jsManifestDirs {
		localCandidateDirs[dir] = true
	}
	entryDirs := make([]string, 0, len(localCandidateDirs))
	for dir := range localCandidateDirs {
		entryDirs = append(entryDirs, dir)
	}
	sort.Strings(entryDirs)
	names := localESLintEntryNames()
	localFound := false
	localUnclear := false
	for _, dir := range entryDirs {
		for _, name := range names {
			abs := filepath.Join(dir, filepath.FromSlash(name))
			present, executable, symlink, note := probeLocalToolEntry(abs)
			if !present {
				continue
			}
			localFound = true
			rel := relSlash(root, abs)
			mods, _, unclear := attributeConfigModules(jsModules, root, abs, true)
			if unclear {
				localUnclear = true
			}
			ignored := pathHasIgnoredToolDir(rel)
			var snap *bool
			if ignored {
				f := false
				snap = &f
			}
			detail := "项目本地入口线索"
			if ignored {
				detail += "（位于被忽略/跳过依赖目录，不保证进入快照或可执行）"
			}
			detail += "；仅只读线索，未执行，后续需显式授权确认"
			if symlink {
				detail += "；符号链接入口未跟随，未确认可执行"
			} else if !executable && note != "" {
				detail += "；" + note
			}
			addToolEntry(entryMap, core.ToolHintEntry{
				Path: rel, Kind: "local_bin", Source: core.ToolHintSourceProjectLocal,
				Detail: detail, Modules: mods, Executable: executable, Symlink: symlink,
				IgnoredDir: ignored, SnapshotGuaranteed: snap, NeedsAuthorization: true,
			})
		}
	}

	relevant := len(jsManifestDirs) > 0 || len(declMap) > 0 || localFound || len(scan.eslintConfigs) > 0 || len(parseFailures) > 0
	if !relevant {
		return core.ToolHint{}, false
	}

	pathEntries := pathToolEntryClues("eslint")
	for _, e := range pathEntries {
		addToolEntry(entryMap, e)
	}
	decls := sortedToolClues(declMap)
	entries := sortedToolEntries(entryMap)

	limitations := baseToolLimitations()
	limitations = append(limitations, scanToolLimitations(scan)...)
	for _, pf := range sortedUniqueStrings(parseFailures) {
		limitations = append(limitations, "解析/读取失败："+pf)
	}
	limitations = append(limitations, sortedUniqueStrings(attributionLimitations)...)
	ignoredEntry := false
	for _, e := range entries {
		if e.IgnoredDir {
			ignoredEntry = true
		}
	}
	if ignoredEntry {
		limitations = append(limitations, "项目本地入口位于忽略/跳过依赖目录（node_modules 等）：不保证进入快照或可执行")
	}

	localEntryFound := false
	localUnconfirmedExec := false
	localIgnoredFound := false
	for _, e := range entries {
		if e.Source != core.ToolHintSourceProjectLocal || e.OnlyWrapper {
			continue
		}
		localEntryFound = true
		if !e.Executable && !e.Symlink {
			localUnconfirmedExec = true
		}
		if e.IgnoredDir {
			localIgnoredFound = true
		}
	}
	if localUnconfirmedExec {
		limitations = append(limitations, "发现项目本地入口文件但未确认可执行（类型/权限/链接），不能视为可用入口")
	}
	limitations = sortedUniqueStrings(limitations)
	usablePath := false
	for _, e := range entries {
		if e.Source == core.ToolHintSourcePath && e.Executable {
			usablePath = true
		}
	}
	scopeLimited := len(scan.depthLimited) > 0 || len(scan.unreadable) > 0

	var status, source, summary, next string
	switch {
	case len(parseFailures) > 0:
		status = core.ToolHintStatusIndeterminate
		if localEntryFound {
			source = core.ToolHintSourceProjectLocal
		} else if usablePath {
			source = core.ToolHintSourcePath
		}
		summary = "部分清单/配置不可读或解析失败，无法判断 ESLint 声明/入口"
		next = "修复不可读或无法解析的清单/配置后重新运行 xmochi init；不会自动执行、安装或写授权。"
	case localEntryFound && (len(jsModuleIDs) == 0 || localUnclear):
		status = core.ToolHintStatusIndeterminate
		source = core.ToolHintSourceProjectLocal
		summary = "发现项目本地 ESLint 入口线索但未发现 JS/TS 清单，无法确定归属/范围"
		next = "确认项目清单与入口归属后重新运行 xmochi init；不会自动执行或安装。"
	case localEntryFound:
		status = core.ToolHintStatusEntryFound
		source = core.ToolHintSourceProjectLocal
		switch {
		case localIgnoredFound && localUnconfirmedExec:
			summary = "发现项目本地入口文件线索（位于忽略/跳过依赖目录，未确认可执行/快照不可保证；仅只读线索，未执行，不声称可运行/通过）"
			next = "项目本地依赖目录入口不保证进入快照或可执行；如需检查请显式配置入口并在重新运行 xmochi init 时审阅授权，不会自动执行或安装。"
		case localIgnoredFound:
			summary = "发现项目本地入口线索（位于忽略/跳过依赖目录，快照不可保证；仅只读线索，未执行，不声称可运行/通过）"
			next = "项目本地依赖目录入口不保证进入快照或可执行；如需检查请显式配置入口并在重新运行 xmochi init 时审阅授权，不会自动执行或安装。"
		case localUnconfirmedExec:
			summary = "发现项目本地入口文件线索（未确认可执行；仅只读线索，未执行，不声称可运行/通过）"
			next = "确认项目本地入口类型与可执行权限后重新运行 xmochi init；不会自动执行或安装。"
		default:
			summary = "发现项目本地入口线索（仅只读线索，未执行，不声称可运行/通过）"
			next = "发现项目本地入口线索但仍需显式配置并在重新运行 xmochi init 时审阅授权；不会自动执行或安装。"
		}
		if usablePath {
			summary += "；PATH 也发现 eslint，但不冒充项目入口"
		}
	case usablePath:
		status = core.ToolHintStatusEntryFound
		source = core.ToolHintSourcePath
		summary = "仅发现 PATH 可执行线索（eslint），不表示项目已声明/已安装，未执行工具"
		next = "仅 PATH 可执行线索不代表项目已接入 ESLint；如需检查请补齐项目入口/配置后重新运行 xmochi init，不会自动执行或安装。"
	case len(decls) > 0:
		if attributionUnclear {
			status = core.ToolHintStatusIndeterminate
			summary = "发现 ESLint 配置，但无法确定归属/模块范围，无法判断入口状态"
			next = "确认 ESLint 配置归属与项目入口后重新运行 xmochi init；不会自动执行、安装或写授权。"
		} else {
			status = core.ToolHintStatusDeclaredOnly
			summary = fmt.Sprintf("发现声明/配置 %d 项，未发现可执行/可用入口", len(decls))
			next = "确认并补齐项目本地 ESLint 依赖/入口（如 node_modules/.bin/eslint 或 PATH eslint）后重新运行 xmochi init；不会自动执行、安装或写授权。"
		}
	case len(jsManifestDirs) > 0:
		if scopeLimited {
			status = core.ToolHintStatusIndeterminate
			summary = "在已扫描范围内未发现 ESLint 声明或入口，但扫描范围受限或存在不可读路径，无法判断"
			next = "确认扫描范围/权限或补齐 ESLint 依赖/配置后重新运行 xmochi init；不会自动执行或安装。"
		} else {
			status = core.ToolHintStatusNotFound
			summary = "在已扫描范围内未发现 ESLint 声明或入口"
			next = "如需 ESLint 检查，可补齐 package.json 依赖/脚本或 ESLint 配置后重新运行 xmochi init；不会自动安装或执行。"
		}
	case localFound:
		status = core.ToolHintStatusIndeterminate
		source = core.ToolHintSourceProjectLocal
		summary = "发现项目本地 ESLint 入口线索但未发现 JS/TS 清单，无法确定归属/范围"
		next = "确认项目清单与入口归属后重新运行 xmochi init；不会自动执行或安装。"
	case scopeLimited:
		status = core.ToolHintStatusIndeterminate
		summary = "在已扫描范围内未发现 ESLint 声明或入口，但扫描范围受限或存在不可读路径，无法判断"
		next = "确认扫描范围/权限后重新运行 xmochi init；不会自动执行或安装。"
	default:
		status = core.ToolHintStatusNotFound
		summary = "在已扫描范围内未发现 ESLint 声明或入口"
		next = "如需 ESLint 检查，可补齐项目依赖/配置后重新运行 xmochi init；不会自动安装或执行。"
	}
	if attributionUnclear && len(limitations) > 0 && len(jsManifestDirs) == 0 && len(parseFailures) == 0 && !localEntryFound && !usablePath {
		status = core.ToolHintStatusIndeterminate
		summary = "发现 ESLint 配置但无法确定归属/范围，无法判断"
		next = "确认项目清单与 ESLint 配置归属后重新运行 xmochi init；不会自动执行或安装。"
	}

	related := mergeSortedStrings(sortedUniqueStrings(jsModuleIDs), evidenceModuleIDs(decls, entries))
	return core.ToolHint{
		Tool: "eslint", Label: "ESLint", Status: status, ReadOnly: true, Source: source,
		Summary: summary, Next: next, ModuleCount: len(related),
		SharedClueCount: sharedToolClueCount(decls, entries),
		Declarations:    decls, Entries: entries, Limitations: limitations,
	}, true
}

func buildToolHints(root string, scan *toolScan, modules []core.DiscoveredModule) []core.ToolHint {
	var out []core.ToolHint
	if h, ok := buildCheckstyleHint(root, scan, modules); ok {
		out = append(out, h)
	}
	if h, ok := buildESLintHint(root, scan, modules); ok {
		out = append(out, h)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
