package adapter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/Lixiuxiu559/xMochi/internal/core"
	sj "github.com/Lixiuxiu559/xMochi/internal/strictjson"
)

var skipDirs = map[string]bool{
	".git": true, "node_modules": true, "vendor": true, "target": true,
	"build": true, "dist": true, ".xmochi": true, "out": true, ".idea": true, ".vscode": true,
}

func dirExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

func relSlash(root, p string) string {
	r, err := filepath.Rel(root, p)
	if err != nil {
		return "."
	}
	return filepath.ToSlash(r)
}

func moduleIDForDir(rel string) string {
	if rel == "." || rel == "" {
		return "root"
	}
	id := strings.ReplaceAll(rel, "/", "-")
	if !SafeSegment(id) {
		id = "module"
	}
	return id
}

// Discover performs read-only static discovery of project modules.
func Discover(root string) (*core.Discovery, error) {
	disc := &core.Discovery{ExistingEntries: map[string][]string{}}
	scan := newToolScan(root)
	type rawMod struct {
		dir      string
		rel      string
		manifest string
		mod      core.DiscoveredModule
	}
	var found []rawMod
	// Walk shallowly; manifests mark module roots. The same read-only walk
	// collects tool clue candidates without changing module discovery.
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, werr error) error {
		if werr != nil {
			scan.addUnreadable(p, werr)
			return nil
		}
		if p == root {
			return nil
		}
		if d.IsDir() {
			if skipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".") && d.Name() != "." {
				return filepath.SkipDir
			}
			depth := len(strings.Split(relSlash(root, p), "/"))
			if depth > 4 {
				scan.addDepthLimited(p)
				return filepath.SkipDir
			}
			return nil
		}
		scan.observeFile(p, d)
		name := d.Name()
		isManifest := name == "pom.xml" || name == "build.gradle" || name == "build.gradle.kts" ||
			name == "package.json" || name == "go.mod" || name == "pyproject.toml" ||
			name == "requirements.txt" || name == "Cargo.toml" || name == "composer.json" ||
			strings.HasSuffix(name, ".csproj") || strings.HasSuffix(name, ".vbproj")
		if !isManifest {
			return nil
		}
		scan.addManifest(p, name)
		dir := filepath.Dir(p)
		rel := relSlash(root, dir)
		// Avoid duplicate module for same dir (prefer primary manifest).
		for _, f := range found {
			if f.dir == dir {
				return nil
			}
		}
		m := parseManifest(root, dir, rel, p)
		found = append(found, rawMod{dir: dir, rel: rel, manifest: p, mod: m})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(found, func(i, j int) bool { return found[i].rel < found[j].rel })
	// First pass: assign IDs and map package names to IDs.
	usedIDs := map[string]bool{}
	pkgNameToID := map[string]string{}
	for i := range found {
		if found[i].mod.ID == "" {
			found[i].mod.ID = moduleIDForDir(found[i].rel)
		}
		base := found[i].mod.ID
		n := 2
		for usedIDs[found[i].mod.ID] {
			found[i].mod.ID = base + "-" + string(rune('0'+n))
			n++
		}
		usedIDs[found[i].mod.ID] = true
		// package name mapping for JS monorepos
		if found[i].mod.Language == "JavaScript" || found[i].mod.Language == "TypeScript" {
			if data, err := os.ReadFile(filepath.Join(found[i].dir, "package.json")); err == nil {
				if v, se := sj.Parse(data); se == nil {
					if o, ok := v.(map[string]any); ok {
						if name, ok := o["name"].(string); ok && name != "" {
							pkgNameToID[name] = found[i].mod.ID
						}
					}
				}
			}
		}
	}
	// Second pass: resolve internal package dependencies to module IDs.
	for i := range found {
		deps := found[i].mod.DependsOn
		resolved := []string{}
		seen := map[string]bool{}
		for _, d := range deps {
			if id, ok := pkgNameToID[d]; ok && id != found[i].mod.ID && !seen[id] {
				seen[id] = true
				resolved = append(resolved, id)
			}
		}
		sort.Strings(resolved)
		found[i].mod.DependsOn = resolved
		if found[i].mod.Unknown {
			disc.Warnings = append(disc.Warnings, core.InitChange{
				Module: found[i].mod.ID, ID: found[i].mod.ID, Action: "unknown_module",
				Reason: found[i].mod.UnknownReason, Required: false,
				Next: "提供可识别的项目清单或手工补充模块配置后再接入",
			})
		}
		disc.Modules = append(disc.Modules, found[i].mod)
		if entries := disc.ExistingEntries[found[i].mod.ID]; len(entries) > 0 {
			disc.ExistingEntries[found[i].mod.ID] = entries
		}
	}
	if len(disc.Modules) == 0 {
		disc.Warnings = append(disc.Warnings, core.InitChange{
			Module: "root", ID: "root", Action: "unknown_module",
			Reason: "未发现可识别的项目清单", Required: false,
			Next: "在项目根提供构建/依赖清单，或手工创建 .xmochi/project.json",
		})
	}
	disc.ToolHints = buildToolHints(root, scan, disc.Modules)
	return disc, nil
}

var (
	rePomVersion = regexp.MustCompile(`(?s)<(?:maven\.compiler\.(?:source|target|release)|java\.version)>\s*([^<\s]+)\s*<`)
	reGradleVer  = regexp.MustCompile(`(?s)(?:sourceCompatibility|targetCompatibility|jvmTarget)\s*=?\s*['"]?([0-9]+(?:\.[0-9]+)?)`)
	reGoVersion  = regexp.MustCompile(`(?m)^go\s+([0-9]+(?:\.[0-9]+)*)`)
	rePyVersion  = regexp.MustCompile(`(?s)(?:python_requires|requires-python)\s*=\s*["']([^"']+)["']`)
)

func parseManifest(root, dir, rel, manifest string) core.DiscoveredModule {
	name := filepath.Base(manifest)
	m := core.DiscoveredModule{
		ID: moduleIDForDir(rel), Root: rel, Sources: []string{relSlash(root, manifest)},
	}
	m.DependsOn = []string{}
	m.DepsKnown = true
	addScope := func(sub ...string) {
		for _, s := range sub {
			full := filepath.Join(dir, filepath.FromSlash(s))
			if dirExists(full) {
				relToRoot := relSlash(root, full)
				if !contains(m.Scope, relToRoot) {
					m.Scope = append(m.Scope, relToRoot)
				}
			}
		}
		if len(m.Scope) == 0 {
			m.Scope = []string{rel}
		}
		sort.Strings(m.Scope)
	}
	switch {
	case name == "package.json":
		data, err := os.ReadFile(manifest)
		if err != nil {
			m.Unknown, m.UnknownReason = true, "package.json 不可读"
			return m
		}
		v, se := sj.Parse(data)
		if se != nil {
			m.Unknown, m.UnknownReason = true, "package.json 不是合法 JSON: "+se.Code
			return m
		}
		o, ok := v.(map[string]any)
		if !ok {
			m.Unknown, m.UnknownReason = true, "package.json 根不是对象"
			return m
		}
		m.Language = "JavaScript"
		if fileExists(filepath.Join(dir, "tsconfig.json")) {
			m.Language = "TypeScript"
		}
		m.Build = "npm"
		if fileExists(filepath.Join(dir, "yarn.lock")) {
			m.Build = "yarn"
		} else if fileExists(filepath.Join(dir, "pnpm-lock.yaml")) {
			m.Build = "pnpm"
		}
		if deps, ok := o["dependencies"].(map[string]any); ok {
			if _, ok := deps["react"]; ok {
				m.Framework = "React"
			}
			for k := range deps {
				m.Dependencies = append(m.Dependencies, k)
				m.DependsOn = append(m.DependsOn, k)
			}
		}
		if deps, ok := o["devDependencies"].(map[string]any); ok {
			if _, ok := deps["react"]; ok && m.Framework == "" {
				m.Framework = "React"
			}
			for k := range deps {
				m.Dependencies = append(m.Dependencies, k)
				m.DependsOn = append(m.DependsOn, k)
			}
		}
		sort.Strings(m.Dependencies)
		if eng, ok := o["engines"].(map[string]any); ok {
			if nv, ok := eng["node"].(string); ok {
				m.Version = "node " + nv
			}
		}
		if sc, ok := o["scripts"].(map[string]any); ok {
			var scripts []string
			for k, v := range sc {
				if s, ok := v.(string); ok {
					scripts = append(scripts, k+": "+s)
				}
			}
			sort.Strings(scripts)
			m.Entrypoints = scripts
		}
		addScope("src", "app", "components", "tests", "test", "__tests__")
	case name == "pom.xml":
		data, err := os.ReadFile(manifest)
		if err != nil {
			m.Unknown, m.UnknownReason = true, "pom.xml 不可读"
			return m
		}
		m.Language, m.Build = "Java", "maven"
		if mm := rePomVersion.FindStringSubmatch(string(data)); len(mm) == 2 {
			m.Version = mm[1]
		}
		if strings.Contains(string(data), "spring") {
			m.Framework = "Spring"
		}
		addScope("src/main/java", "src/test/java", "src")
	case name == "build.gradle" || name == "build.gradle.kts":
		data, _ := os.ReadFile(manifest)
		m.Language, m.Build = "Java", "gradle"
		if strings.Contains(strings.ToLower(string(data)), "kotlin") {
			m.Language = "Kotlin"
		}
		if mm := reGradleVer.FindStringSubmatch(string(data)); len(mm) == 2 {
			m.Version = mm[1]
		}
		addScope("src/main/java", "src/main/kotlin", "src/test", "src")
	case name == "go.mod":
		data, _ := os.ReadFile(manifest)
		m.Language, m.Build = "Go", "go"
		if mm := reGoVersion.FindStringSubmatch(string(data)); len(mm) == 2 {
			m.Version = mm[1]
		}
		addScope(".", "cmd", "internal", "pkg")
		// Only include "." when no specific dirs would be misleading; keep all existing.
	case name == "pyproject.toml" || name == "requirements.txt":
		data, _ := os.ReadFile(manifest)
		m.Language, m.Build = "Python", "pip"
		if mm := rePyVersion.FindStringSubmatch(string(data)); len(mm) == 2 {
			m.Version = mm[1]
		}
		addScope("src", "tests", "test")
	case name == "Cargo.toml":
		m.Language, m.Build = "Rust", "cargo"
		addScope("src", "tests")
	case name == "composer.json":
		m.Language, m.Build = "PHP", "composer"
		addScope("src", "tests")
	case strings.HasSuffix(name, ".csproj"):
		m.Language, m.Build = "C#", "dotnet"
		addScope(".", "src", "tests")
	case strings.HasSuffix(name, ".vbproj"):
		m.Language, m.Build = "VB.NET", "dotnet"
		addScope(".", "src", "tests")
	}
	return m
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// ExistingEntryForTool returns static entry info from a package manifest if
// available (only used for informational gaps, never as trusted evidence).
func TemplateCheckForModule(m core.DiscoveredModule) *core.Check {
	if m.Unknown || m.Language == "" {
		return nil
	}
	lang := m.Language
	analysis := lang
	rule := "tests"
	id := m.ID + "-tests"
	scope := append([]string(nil), m.Scope...)
	if len(scope) == 0 {
		scope = []string{m.Root}
	}
	src := "xmochi-template:tests@1"
	chk := core.Check{
		ID: id, Module: m.ID, Analysis: analysis, Rule: rule, Version: "1",
		Source: &src, Required: true, Scope: scope, Tests: true,
		FindingExits: []int{1}, Severity: "error", TimeoutSeconds: 120,
		Metrics: []core.MetricReq{{Name: "lineCoverage", Required: false, Unit: "%"}},
	}
	return &chk
}

var _ = json.Marshal
