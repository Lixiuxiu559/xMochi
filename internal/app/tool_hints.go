package app

import (
	"fmt"
	"strings"

	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func toolHintStatusLabel(status string) string {
	switch status {
	case core.ToolHintStatusDeclaredOnly:
		return "仅声明"
	case core.ToolHintStatusEntryFound:
		return "发现入口"
	case core.ToolHintStatusNotFound:
		return "未找到"
	case core.ToolHintStatusIndeterminate:
		return "无法判断"
	default:
		return status
	}
}

func toolHintSourceLabel(source string) string {
	switch source {
	case core.ToolHintSourceProjectLocal:
		return "项目本地"
	case core.ToolHintSourcePath:
		return "仅 PATH"
	default:
		return ""
	}
}

func toolHintHasWrapper(h core.ToolHint) bool {
	for _, e := range h.Entries {
		if e.OnlyWrapper {
			return true
		}
	}
	return false
}

func toolHintHasLocalEntry(h core.ToolHint) bool {
	for _, e := range h.Entries {
		if e.Source == core.ToolHintSourceProjectLocal && !e.OnlyWrapper {
			return true
		}
	}
	return false
}

func toolHintHasPathEntry(h core.ToolHint) bool {
	for _, e := range h.Entries {
		if e.Source == core.ToolHintSourcePath && e.Executable {
			return true
		}
	}
	return false
}

func toolHintHasUnconfirmedLocal(h core.ToolHint) bool {
	for _, e := range h.Entries {
		if e.Source == core.ToolHintSourceProjectLocal && !e.OnlyWrapper && !e.Executable {
			return true
		}
	}
	return false
}

func toolHintHasIgnoredLocal(h core.ToolHint) bool {
	for _, e := range h.Entries {
		if e.Source == core.ToolHintSourceProjectLocal && e.IgnoredDir {
			return true
		}
	}
	return false
}

func toolHintLocalCaveatPhrase(h core.ToolHint) string {
	ignored := toolHintHasIgnoredLocal(h)
	unconfirmed := toolHintHasUnconfirmedLocal(h)
	switch {
	case ignored && unconfirmed:
		return "不保证快照可用/未确认可执行"
	case ignored:
		return "不保证快照可用"
	case unconfirmed:
		return "未确认可执行"
	}
	return ""
}

func toolHintLocalPartial(h core.ToolHint) bool {
	if h.ModuleCount <= 0 {
		return false
	}
	seen := map[string]bool{}
	for _, e := range h.Entries {
		if e.Source != core.ToolHintSourceProjectLocal || e.OnlyWrapper {
			continue
		}
		for _, m := range e.Modules {
			seen[m] = true
		}
	}
	return len(seen) > 0 && len(seen) < h.ModuleCount
}

func toolHintIndeterminateReason(h core.ToolHint) string {
	lim := strings.Join(h.Limitations, "\n")
	switch {
	case strings.Contains(lim, "解析/读取失败"):
		return "清单/配置无法读取或解析，需修复后重跑 init。"
	case strings.Contains(lim, "不可读路径"):
		return "扫描范围存在不可读路径，需确认范围后重跑 init。"
	case strings.Contains(lim, "扫描深度上限"):
		return "扫描范围受限，需确认范围后重跑 init。"
	case toolHintHasWrapper(h) && !toolHintHasLocalEntry(h) && !toolHintHasPathEntry(h):
		return "仅发现 wrapper（mvnw/gradlew），无法确认插件/依赖，需确认项目配置。"
	case strings.Contains(lim, "共享线索归属") || strings.Contains(lim, "归属") ||
		strings.Contains(lim, "未发现 Java 清单") || strings.Contains(lim, "未发现 JS/TS 清单"):
		return "共享配置归属不清，需确认项目配置。"
	default:
		return "需确认项目配置后重跑 init。"
	}
}

func compactToolHintSentence(h core.ToolHint) string {
	switch h.Status {
	case core.ToolHintStatusEntryFound:
		hasLocal := toolHintHasLocalEntry(h)
		hasPath := toolHintHasPathEntry(h)
		caveat := toolHintLocalCaveatPhrase(h)
		switch {
		case hasLocal && hasPath:
			if caveat != "" {
				return "部分模块/项目本地与仅本机入口并存（项目本地入口" + caveat + "），需逐项确认项目配置。"
			}
			return "部分模块/项目本地与仅本机入口并存，需逐项确认项目配置。"
		case hasLocal:
			partial := toolHintLocalPartial(h)
			switch {
			case partial && caveat != "":
				return "部分模块发现入口（项目本地，" + caveat + "），需逐项确认项目配置。"
			case partial:
				return "部分模块发现入口（项目本地），需逐项确认项目配置。"
			case caveat != "":
				return "发现入口（项目本地，" + caveat + "），需确认项目配置/接入。"
			default:
				return "发现入口（项目本地），需确认项目配置/接入。"
			}
		case hasPath:
			if toolHintHasWrapper(h) {
				return "仅发现 wrapper 与只在本机找到命令，需确认项目配置。"
			}
			return "只在本机找到命令，需确认项目配置。"
		default:
			return "发现入口，需确认项目配置。"
		}
	case core.ToolHintStatusDeclaredOnly:
		return "仅声明/配置，未发现可用入口，需补齐后重跑 init。"
	case core.ToolHintStatusNotFound:
		return "未找到相关声明或入口，可补齐后重跑 init。"
	case core.ToolHintStatusIndeterminate:
		return "无法判断：" + toolHintIndeterminateReason(h)
	default:
		return "无法判断：需确认项目配置后重跑 init。"
	}
}

// ToolHintCompactLine renders one concise sentence per tool for compact
// interactive summaries. It intentionally omits declaration/entry/shared
// counts, evidence paths and detailed limitations (kept in detail views).
func ToolHintCompactLine(hints []core.ToolHint) string {
	if len(hints) == 0 {
		return ""
	}
	parts := make([]string, 0, len(hints))
	for _, h := range hints {
		label := h.Label
		if label == "" {
			label = h.Tool
		}
		if h.ModuleCount > 0 {
			label += fmt.Sprintf("（%d 个模块）", h.ModuleCount)
		}
		parts = append(parts, label+"："+compactToolHintSentence(h))
	}
	return "只读工具线索: " + strings.Join(parts, " ") + "（只读线索）"
}

type toolHintDeclGroup struct {
	kind    string
	detail  string
	shared  bool
	paths   []string
	modules []string
}

// ToolHintDetailLines renders complete read-only evidence for previews and
// interactive detail views. Repeated identical declarations are aggregated
// with all paths/modules retained to avoid per-module line spam. It never
// executes or authorizes anything.
func ToolHintDetailLines(hints []core.ToolHint) []string {
	var lines []string
	for _, h := range hints {
		label := h.Label
		if label == "" {
			label = h.Tool
		}
		head := fmt.Sprintf("只读工具线索 %s [%s]", label, toolHintStatusLabel(h.Status))
		if src := toolHintSourceLabel(h.Source); src != "" {
			head += "（来源: " + src + "）"
		}
		if h.ReadOnly {
			head += "（只读线索；未执行工具/构建，后续执行需明确授权确认）"
		}
		lines = append(lines, head)
		if h.Summary != "" {
			lines = append(lines, "  摘要: "+h.Summary)
		}
		if h.Next != "" {
			lines = append(lines, "  下一步: "+h.Next)
		}
		lines = append(lines, fmt.Sprintf("  模块数: %d；共享线索: %d；声明: %d；入口: %d", h.ModuleCount, h.SharedClueCount, len(h.Declarations), len(h.Entries)))
		var declGroups []*toolHintDeclGroup
		byDeclKey := map[string]*toolHintDeclGroup{}
		for _, d := range h.Declarations {
			key := d.Kind + "\x00" + d.Detail + "\x00" + fmt.Sprintf("%t", d.Shared)
			g := byDeclKey[key]
			if g == nil {
				g = &toolHintDeclGroup{kind: d.Kind, detail: d.Detail, shared: d.Shared}
				byDeclKey[key] = g
				declGroups = append(declGroups, g)
			}
			g.paths = append(g.paths, d.Path)
			g.modules = append(g.modules, d.Modules...)
		}
		for _, g := range declGroups {
			paths := sortedUniqueStringsCopy(g.paths)
			mods := sortedUniqueStringsCopy(g.modules)
			if len(paths) == 1 {
				line := fmt.Sprintf("  声明: %s [%s]", paths[0], g.kind)
				if g.detail != "" {
					line += " — " + g.detail
				}
				if len(mods) > 0 {
					line += "；模块=" + strings.Join(mods, ", ")
				}
				if g.shared {
					line += "；共享=是"
				}
				lines = append(lines, line)
				continue
			}
			line := fmt.Sprintf("  声明聚合 [%s] x%d", g.kind, len(paths))
			if g.detail != "" {
				line += " — " + g.detail
			}
			line += "；路径=" + strings.Join(paths, ", ")
			if len(mods) > 0 {
				line += "；模块=" + strings.Join(mods, ", ")
			}
			if g.shared {
				line += "；共享=是"
			}
			lines = append(lines, line)
		}
		for _, e := range h.Entries {
			flags := []string{}
			if e.Executable {
				flags = append(flags, "可执行线索=true")
			} else if e.Symlink {
				flags = append(flags, "符号链接=true", "未确认可执行")
			} else {
				flags = append(flags, "未确认可执行")
			}
			if e.OnlyWrapper {
				flags = append(flags, "仅wrapper=true")
			}
			if e.IgnoredDir {
				flags = append(flags, "忽略/跳过依赖目录=true")
			}
			if e.SnapshotGuaranteed != nil && !*e.SnapshotGuaranteed {
				flags = append(flags, "快照不可保证")
			}
			if e.NeedsAuthorization {
				flags = append(flags, "需后续显式授权确认")
			}
			line := fmt.Sprintf("  入口: %s [%s/%s] — %s", e.Path, e.Source, e.Kind, strings.Join(flags, "；"))
			if e.Detail != "" {
				line += "；" + e.Detail
			}
			if len(e.Modules) > 0 {
				line += "；模块=" + strings.Join(e.Modules, ", ")
			}
			if e.Shared {
				line += "；共享=是"
			}
			lines = append(lines, line)
		}
		for _, lim := range h.Limitations {
			lines = append(lines, "  范围/限制: "+lim)
		}
	}
	return lines
}
