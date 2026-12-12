package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fennec/internal/agent"
	"fennec/internal/launcher"
	"fmt"
	"io"
	"os"
	"time"
)

const fenTakeoverUsage = "usage: fen takeover [agent on [--dry-run] | agent off | routing]"

var (
	takeoverEntryPath   = agent.EntryPath
	takeoverUserHomeDir = os.UserHomeDir
	takeoverCallControl = func(method string, params map[string]any, output io.Writer) error {
		ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
		defer cancel()
		if err := ensureControl(ctx); err != nil {
			return err
		}
		data, err := json.Marshal(params)
		if err != nil {
			return err
		}
		return callControl([]string{method}, bytes.NewReader(data), output)
	}
)

func fenTakeoverCommand(args []string, jsonOutput bool, output, notice io.Writer) error {
	dryRun := false
	positional := make([]string, 0, len(args))
	for _, arg := range args {
		switch arg {
		case "--dry-run":
			dryRun = true
		case "--json":
			jsonOutput = true
		default:
			positional = append(positional, arg)
		}
	}
	if len(positional) == 0 {
		if dryRun {
			return fmt.Errorf(fenTakeoverUsage)
		}
		return takeoverCallControl("takeover.get", map[string]any{}, output)
	}
	if len(positional) == 1 && positional[0] == "routing" {
		if dryRun {
			return fmt.Errorf(fenTakeoverUsage)
		}
		return takeoverCallControl("takeover.routing", map[string]any{}, output)
	}
	if len(positional) != 2 || (positional[1] != "on" && positional[1] != "off") {
		return fmt.Errorf(fenTakeoverUsage)
	}
	agentID := positional[0]
	enabled := positional[1] == "on"
	if !enabled {
		if dryRun {
			return fmt.Errorf(fenTakeoverUsage)
		}
		return takeoverCallControl("takeover.set", map[string]any{"agent": agentID, "enabled": false}, output)
	}
	if !launcher.Supported[agentID] && agentID != agent.CodexDesktopID {
		return fmt.Errorf("unsupported takeover agent %q", agentID)
	}
	if agentID == agent.CodexDesktopID {
		if dryRun {
			if jsonOutput {
				return json.NewEncoder(output).Encode(map[string]any{
					"dry_run": true,
					"agent":   agentID,
					"action":  "desktop_bridge",
				})
			}
			_, err := fmt.Fprint(output, "Codex Desktop uses the local bridge; no CLI entry will be replaced.\nDry run: no files were modified.\n")
			return err
		}
		return takeoverCallControl("takeover.set", map[string]any{"agent": agentID, "enabled": true}, output)
	}
	home, _ := takeoverUserHomeDir()
	entry, _ := takeoverEntryPath(agentID)
	plan := launcher.PlanEntryReplacement(agentID, entry, home, os.Getenv("PATH"))
	if dryRun {
		if jsonOutput {
			return json.NewEncoder(output).Encode(struct {
				DryRun bool `json:"dry_run"`
				launcher.EntryPlan
			}{
				DryRun:    true,
				EntryPlan: plan,
			})
		}
		return writeTakeoverPlan(output, plan, true)
	}
	if notice != nil {
		_ = writeTakeoverPlan(notice, plan, false)
	}
	return takeoverCallControl("takeover.set", map[string]any{"agent": agentID, "enabled": true}, output)
}

func writeTakeoverPlan(w io.Writer, plan launcher.EntryPlan, dryRun bool) error {
	var err error
	switch plan.Action {
	case launcher.EntryActionReplaceRegular:
		_, err = fmt.Fprintf(w, "Entry to replace: %s\nOriginal backup:  %s\nMetadata backup:  %s\n",
			plan.Entry, plan.BackupOriginal, plan.BackupRecord)
	case launcher.EntryActionReplaceSymlink:
		if plan.LinkTarget != "" {
			_, err = fmt.Fprintf(w, "Entry to replace: %s -> %s\nMetadata backup:  %s\n",
				plan.Entry, plan.LinkTarget, plan.BackupRecord)
		} else {
			_, err = fmt.Fprintf(w, "Entry to replace: %s\nMetadata backup:  %s\n",
				plan.Entry, plan.BackupRecord)
		}
	case launcher.EntryActionAlreadyWrapped:
		if plan.BackupOriginal != "" {
			_, err = fmt.Fprintf(w, "Entry already wrapped: %s\nOriginal backup:       %s\nMetadata backup:       %s\n",
				plan.Entry, plan.BackupOriginal, plan.BackupRecord)
		} else {
			_, err = fmt.Fprintf(w, "Entry already wrapped: %s\nMetadata backup:       %s\n",
				plan.Entry, plan.BackupRecord)
		}
	case launcher.EntryActionSkipOutsideHome:
		if plan.OutsideSymlink != "" && plan.OutsideSymlink != plan.Entry {
			_, err = fmt.Fprintf(w, "Warning: skipping entry replacement for %s because it is accessed through a symlink outside your home directory (%s -> %s).\nReplacing it could affect other accounts and services on this machine.\nFennec will rely on user-scoped shims (%s) and shell integration instead.\n",
				plan.Entry, plan.OutsideSymlink, plan.LinkTarget, plan.ShimPath)
		} else {
			_, err = fmt.Fprintf(w, "Warning: skipping entry replacement for %s (-> %s) because it is a symlink outside your home directory.\nReplacing it could affect other accounts and services on this machine.\nFennec will rely on user-scoped shims (%s) and shell integration instead.\n",
				plan.Entry, plan.LinkTarget, plan.ShimPath)
		}
	case launcher.EntryActionSkipSelfUpdating:
		_, err = fmt.Fprintf(w, "Skipping entry replacement for %s (managed by the agent's own updater).\nFennec will rely on user-scoped shims (%s) and shell integration instead.\n",
			plan.Entry, plan.ShimPath)
	default:
		_, err = fmt.Fprintf(w, "No local entry found for %s; Fennec will use shims (%s) and shell integration.\n",
			plan.Agent, plan.ShimPath)
	}
	if err != nil {
		return err
	}
	if dryRun {
		_, err = fmt.Fprintln(w, "Dry run: no files were modified.")
	}
	return err
}
