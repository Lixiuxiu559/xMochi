package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Lixiuxiu559/xMochi/internal/adapter"
	"github.com/Lixiuxiu559/xMochi/internal/app"
	"github.com/Lixiuxiu559/xMochi/internal/core"
)

func runBaseline(a *app.App, env *adapter.Env, jsonMode bool, runID string, args []string) int {
	if len(args) == 0 || args[0] != "propose" {
		return usageError(jsonMode, "baseline", runID, "expected: baseline propose --history REV --check ID")
	}
	args = args[1:]
	history := ""
	checkID := ""
	historySet := false
	checkSet := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--history":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") {
				return usageError(jsonMode, "baseline", runID, "--history requires a revision")
			}
			if historySet {
				return usageError(jsonMode, "baseline", runID, "duplicate --history")
			}
			i++
			history = args[i]
			historySet = true
		case strings.HasPrefix(arg, "--history="):
			if historySet {
				return usageError(jsonMode, "baseline", runID, "duplicate --history")
			}
			history = strings.TrimPrefix(arg, "--history=")
			historySet = true
		case arg == "--check":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") {
				return usageError(jsonMode, "baseline", runID, "--check requires a check id")
			}
			if checkSet {
				return usageError(jsonMode, "baseline", runID, "duplicate --check")
			}
			i++
			checkID = args[i]
			checkSet = true
		case strings.HasPrefix(arg, "--check="):
			if checkSet {
				return usageError(jsonMode, "baseline", runID, "duplicate --check")
			}
			checkID = strings.TrimPrefix(arg, "--check=")
			checkSet = true
		default:
			return usageError(jsonMode, "baseline", runID, "unknown baseline argument: "+arg)
		}
	}
	if !historySet || !checkSet || history == "" || checkID == "" {
		return usageError(jsonMode, "baseline", runID, "both --history and --check are required")
	}
	out := a.RunProposal(app.ProposalRequest{History: history, CheckID: checkID})
	if jsonMode {
		outJSON(out)
	} else {
		fmt.Print(renderProposal(out))
	}
	return out.Exit
}

func renderProposal(o core.BaselineProposalOutput) string {
	var b strings.Builder
	proj := "null"
	if o.Project != nil {
		proj = *o.Project
	}
	fmt.Fprintf(&b, "%s · baseline propose %s · %s · exit %d\n", proj, o.Run, o.Status, o.Exit)
	if len(o.Reasons) > 0 {
		fmt.Fprintf(&b, "reasons: %s\n", strings.Join(o.Reasons, ", "))
	}
	if o.Proposal != nil {
		p := o.Proposal
		fmt.Fprintf(&b, "proposal %s · %s/%s · %s@%s · history %s · reason %s\n",
			p.ID, p.Project, p.Check, p.Rule, p.Version, p.History, p.Reason)
		fmt.Fprintf(&b, "partition module=%s analysis=%s identityVersion=%s scope=%s\n",
			p.Module, p.Analysis, p.IdentityVersion, jsonVal(p.Scope))
		fmt.Fprintf(&b, "parent %s · parentDigest %s · oldPartition %s · newPartition %s\n",
			jsonVal(o.Parent), jsonVal(o.ParentDigest), jsonVal(p.OldPartitionDigest), p.NewPartitionDigest)
		fmt.Fprintf(&b, "receipt %s · input %s · reportDigest %s · receiptDigest %s\n",
			p.Receipt, p.Input, p.ReportDigest, p.ReceiptDigest)
		fmt.Fprintf(&b, "entries %d · entriesDigest %s · changesDigest %s\n", p.EntryCount, p.EntriesDigest, p.ChangesDigest)
		for _, e := range p.Entries {
			loc := e.Path
			if e.Line != nil {
				loc += fmt.Sprintf(":%d", *e.Line)
				if e.Column != nil {
					loc += fmt.Sprintf(":%d", *e.Column)
				}
			}
			fmt.Fprintf(&b, "  entry [%s] %s count=%d object=%s expression=%s controlPath=%s basis=%s\n",
				e.Severity, loc, e.Count, e.Object, e.Expression, jsonVal(e.ControlPath), e.Basis)
		}
	}
	for _, pr := range o.Problems {
		fmt.Fprintf(&b, "problem [%s] module=%s check=%s path=%s next=%s\n",
			pr.Code, jsonVal(pr.Module), jsonVal(pr.Check), jsonVal(pr.Path), pr.Next)
	}
	fmt.Fprintf(&b, "changes %d\n", len(o.Changes))
	for _, c := range o.Changes {
		fmt.Fprintf(&b, "  change %s %s history=%s workspace=%s\n", c.Change, c.Path, jsonVal(c.History), jsonVal(c.Workspace))
	}
	fmt.Fprintf(&b, "%s · exit %d\n", o.Status, o.Exit)
	return b.String()
}

func runSonar(a *app.App, env *adapter.Env, jsonMode bool, runID string, args []string) int {
	if len(args) == 0 {
		return usageError(jsonMode, "sonar", runID, "missing sonar subcommand")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "list", "status":
		out := a.RunSonar(sub, rest, runID)
		if jsonMode {
			outJSON(out)
		} else {
			fmt.Print(renderMap("sonar "+sub, out))
		}
		return mapExit(out)
	case "trust", "revoke", "bind", "unbind", "authorize", "unauthorize", "map", "unmap":
		out := a.RunSonar(sub, rest, runID)
		if jsonMode {
			outJSON(out)
		} else {
			fmt.Print(renderMap("sonar "+sub, out))
		}
		return mapExit(out)
	default:
		return usageError(jsonMode, "sonar", runID, "unknown sonar subcommand: "+sub)
	}
}

func renderMap(label string, v any) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return label + "\n" + string(b) + "\n"
}

func mapExit(v any) int {
	if m, ok := v.(map[string]any); ok {
		if e, ok := m["exit"].(int); ok {
			return e
		}
	}
	return 2
}

func runRepo(a *app.App, env *adapter.Env, jsonMode bool, runID string, args []string) int {
	if len(args) == 0 {
		return usageError(jsonMode, "repo", runID, "missing repo subcommand")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "authorize", "revoke", "status":
		out := a.RunRepo(sub, rest, runID)
		if jsonMode {
			outJSON(out)
		} else {
			fmt.Print(renderMap("repo "+sub, out))
		}
		return mapExit(out)
	default:
		return usageError(jsonMode, "repo", runID, "unknown repo subcommand: "+sub)
	}
}
