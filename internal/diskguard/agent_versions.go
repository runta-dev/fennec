package diskguard

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Under critical pressure the guard also reclaims two caches the owner allowed
// in FEN-1251, both regenerable and outside session records and source:
//
//   - old agent installations: every agent update installs into a fresh
//     ~/.local/fennec/agent-versions/<agent>.XXXXXX prefix and keeps the old
//     one for processes still running it (internal/setup), and Claude Code's
//     own updater keeps ~/.local/share/claude/versions/<version>. Each agent
//     keeps its active version and the one before it; anything in use or
//     touched within the hour stays.
//   - the pnpm store: only `pnpm store prune`, which drops packages no
//     project references, never the store itself.

const (
	agentVersionAge   = time.Hour
	pnpmPruneTimeout  = 10 * time.Minute
	pnpmPruneMinBytes = 64 << 20
)

type versionEntry struct {
	path    string
	modTime time.Time
}

// TrimOldAgentVersions removes agent installations other than each agent's
// active version and the one before it.
func TrimOldAgentVersions(cfg Config, activePaths []string) StepResult {
	cfg = cfg.withDefaults()
	res := StepResult{Name: "agent_versions"}
	if !cfg.CriticalPressure {
		res.Skipped = "no critical pressure"
		return res
	}
	active := activeAgentTargets(cfg.Home)
	groups := map[string][]versionEntry{}
	// Fennec's installs: the group is the name without mktemp's suffix.
	fennecRoot := filepath.Join(cfg.Home, ".local", "fennec", "agent-versions")
	if entries, err := os.ReadDir(fennecRoot); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			name := e.Name()
			dot := strings.LastIndexByte(name, '.')
			if dot <= 0 {
				continue
			}
			p := filepath.Join(fennecRoot, name)
			groups["fennec/"+name[:dot]] = append(groups["fennec/"+name[:dot]], versionEntry{p, newestModTime(p)})
		}
	}
	// Claude Code's updater: one executable per version.
	claudeRoot := filepath.Join(cfg.Home, ".local", "share", "claude", "versions")
	if entries, err := os.ReadDir(claudeRoot); err == nil {
		for _, e := range entries {
			p := filepath.Join(claudeRoot, e.Name())
			info, err := os.Lstat(p)
			if err != nil || info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			groups["claude-native"] = append(groups["claude-native"], versionEntry{p, newestModTime(p)})
		}
	}

	now := cfg.Now()
	names := make([]string, 0, len(groups))
	for name := range groups {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		for _, v := range staleVersions(groups[name], active) {
			if pathInUse(v.path, activePaths) || now.Sub(v.modTime) < agentVersionAge {
				continue
			}
			sz := dirSize(v.path)
			if err := safeRemoveAll(v.path, cfg.Home, cfg.DryRun); err == nil {
				res.FreedBytes += sz
				res.Removed++
				res.Details = append(res.Details, v.path)
			}
		}
	}
	return res
}

// staleVersions returns the entries other than the active one(s) and the
// newest remaining one (the version before the active one). Without an
// active entry, the newest two stay.
func staleVersions(entries []versionEntry, active []string) []versionEntry {
	sorted := append([]versionEntry(nil), entries...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].modTime.After(sorted[j].modTime) })
	keep := make([]bool, len(sorted))
	kept := 0
	for i, v := range sorted {
		if pathInUse(v.path, active) {
			keep[i] = true
			kept = 1
		}
	}
	previous := 1
	if kept == 0 {
		previous = 2
	}
	for i := range sorted {
		if previous == 0 {
			break
		}
		if !keep[i] {
			keep[i] = true
			previous--
		}
	}
	var stale []versionEntry
	for i, v := range sorted {
		if !keep[i] {
			stale = append(stale, v)
		}
	}
	return stale
}

// activeAgentTargets resolves the agent commands on PATH to the installation
// each one runs.
func activeAgentTargets(home string) []string {
	var out []string
	for _, dir := range []string{
		filepath.Join(home, ".local", "fennec", "agents", "bin"),
		filepath.Join(home, ".local", "bin"),
	} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if target, err := filepath.EvalSymlinks(filepath.Join(dir, e.Name())); err == nil {
				out = append(out, target)
			}
		}
	}
	return out
}

// PrunePnpmStore runs `pnpm store prune` for each pnpm store version that
// holds packages, with the pnpm major that owns it, through Fennec's own Node
// and corepack (the guard's systemd PATH has neither).
func PrunePnpmStore(ctx context.Context, cfg Config, activePaths []string) StepResult {
	cfg = cfg.withDefaults()
	res := StepResult{Name: "pnpm_store"}
	if !cfg.CriticalPressure {
		res.Skipped = "no critical pressure"
		return res
	}
	storeRoot := filepath.Join(cfg.Home, ".local", "share", "pnpm", "store")
	entries, err := os.ReadDir(storeRoot)
	if err != nil {
		return res
	}
	node := filepath.Join(cfg.Home, ".local", "fennec", "node", "bin", "node")
	corepack := filepath.Join(cfg.Home, ".local", "fennec", "node", "bin", "corepack")
	for _, e := range entries {
		major, err := strconv.Atoi(strings.TrimPrefix(e.Name(), "v"))
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "v") || err != nil || major <= 0 {
			continue
		}
		dir := filepath.Join(storeRoot, e.Name())
		before := dirSize(dir)
		if before < pnpmPruneMinBytes {
			continue
		}
		// An install in progress may hold packages it has not linked yet.
		if cfg.ProcRunning("pnpm") || pathInUse(dir, activePaths) {
			res.Skipped = "pnpm is running"
			return res
		}
		if _, err := os.Stat(corepack); err != nil {
			res.Skipped = "no corepack at " + corepack
			return res
		}
		if cfg.DryRun {
			res.Details = append(res.Details, "would prune "+dir)
			continue
		}
		runCtx, cancel := context.WithTimeout(ctx, pnpmPruneTimeout)
		out, err := cfg.RunCmd(runCtx, "env", "COREPACK_ENABLE_DOWNLOAD_PROMPT=0", node, corepack,
			"pnpm@"+strconv.Itoa(major), "store", "prune", "--store-dir", storeRoot)
		cancel()
		if err != nil {
			res.Details = append(res.Details, "prune "+dir+" failed: "+lastLine(out))
			continue
		}
		freed := before - dirSize(dir)
		if freed < 0 {
			freed = 0
		}
		res.FreedBytes += freed
		res.Removed++
		res.Details = append(res.Details, dir+": "+lastLine(out))
	}
	return res
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
