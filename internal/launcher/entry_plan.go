package launcher

import (
	"encoding/json"
	"errors"
	"fennec/internal/agentcmd"
	"os"
	"path/filepath"
	"strings"
)

// ErrOutsideHomeSymlink reports an entry accessed through a symlink outside the
// user's home directory (such as /usr/local/bin or /usr/bin). Replacing it
// could affect other accounts and services on the machine, so Fennec leaves it
// untouched and relies on per-user shims and shell integration instead.
var ErrOutsideHomeSymlink = errors.New("entry is accessed through a symlink outside the user's home directory; leaving untouched and relying on shims")

// Entry plan actions returned by PlanEntryReplacement.
const (
	EntryActionReplaceRegular   = "replace_regular"
	EntryActionReplaceSymlink   = "replace_symlink"
	EntryActionAlreadyWrapped   = "already_wrapped"
	EntryActionSkipOutsideHome  = "skip_outside_home"
	EntryActionSkipSelfUpdating = "skip_self_updating"
	EntryActionShimsOnly        = "shims_only"
)

// EntryPlan describes what enabling takeover for an agent will do to the
// discovered PATH entry, including backup paths and any skip reason.
type EntryPlan struct {
	Agent          string `json:"agent"`
	Action         string `json:"action"`
	Entry          string `json:"entry,omitempty"`
	LinkTarget     string `json:"link_target,omitempty"`
	OutsideSymlink string `json:"outside_symlink,omitempty"`
	BackupOriginal string `json:"backup_original,omitempty"`
	BackupRecord   string `json:"backup_record,omitempty"`
	ShimPath       string `json:"shim_path,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

// OutsideHomeSymlink reports whether entry is a symlink outside home (for
// example /usr/local/bin/codex -> ...) or is the target of a symlink in an
// outside-home PATH/system bin directory pointing to entry.
func OutsideHomeSymlink(entry, home, searchPath string) (symlinkPath, target string, outside bool) {
	if home == "" || !filepath.IsAbs(home) || entry == "" || !filepath.IsAbs(entry) {
		return "", "", false
	}
	if info, err := os.Lstat(entry); err == nil && info.Mode()&os.ModeSymlink != 0 && !isPathWithin(entry, home) {
		resolved, evalErr := filepath.EvalSymlinks(entry)
		if evalErr != nil {
			resolved, _ = os.Readlink(entry)
		}
		return entry, resolved, true
	}
	entryInfo, statErr := os.Stat(entry)
	entryReal, realErr := filepath.EvalSymlinks(entry)
	cleanEntry := filepath.Clean(entry)
	base := filepath.Base(cleanEntry)
	for _, dir := range outsideHomeBinDirs(home, searchPath) {
		candidate := filepath.Join(dir, base)
		if filepath.Clean(candidate) == cleanEntry {
			continue
		}
		linfo, lerr := os.Lstat(candidate)
		if lerr != nil || linfo.Mode()&os.ModeSymlink == 0 {
			continue
		}
		if statErr == nil {
			if cinfo, cerr := os.Stat(candidate); cerr == nil && os.SameFile(cinfo, entryInfo) {
				resolved, evalErr := filepath.EvalSymlinks(candidate)
				if evalErr != nil {
					resolved, _ = os.Readlink(candidate)
				}
				return candidate, resolved, true
			}
		}
		if realErr == nil {
			if cReal, cerr := filepath.EvalSymlinks(candidate); cerr == nil && cReal == entryReal {
				return candidate, cReal, true
			}
		}
	}
	return "", "", false
}

// PlanEntryReplacement inspects entry without modifying any files and returns
// the exact replacement or skip plan for agent.
func PlanEntryReplacement(agent, entry, home, searchPath string) EntryPlan {
	plan := EntryPlan{Agent: agent}
	if home != "" && filepath.IsAbs(home) && Supported[agent] {
		plan.ShimPath = filepath.Join(home, ".local/share/fennec/shims", agentcmd.BinaryName(agent))
	}
	if entry == "" {
		plan.Action = EntryActionShimsOnly
		return plan
	}
	plan.Entry = entry
	if data, err := os.ReadFile(entry + ".fennec-original.json"); err == nil {
		var old entryRecord
		if json.Unmarshal(data, &old) == nil {
			if !old.Moved {
				if _, _, _, store := versionStore(old.Target); store {
					plan.Action = EntryActionSkipSelfUpdating
					plan.LinkTarget = old.Target
					plan.Reason = ErrSelfUpdatingEntry.Error()
					return plan
				}
			}
			plan.Action = EntryActionAlreadyWrapped
			plan.BackupRecord = entry + ".fennec-original.json"
			if old.Moved {
				plan.BackupOriginal = MovedName(entry)
			}
			return plan
		}
	}
	if symlinkPath, target, outside := OutsideHomeSymlink(entry, home, searchPath); outside {
		plan.Action = EntryActionSkipOutsideHome
		plan.OutsideSymlink = symlinkPath
		plan.LinkTarget = target
		plan.Reason = ErrOutsideHomeSymlink.Error()
		return plan
	}
	info, err := os.Lstat(entry)
	if err != nil {
		plan.Action = EntryActionShimsOnly
		return plan
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, evalErr := filepath.EvalSymlinks(entry)
		if evalErr != nil {
			target, _ = os.Readlink(entry)
		}
		if evalErr == nil {
			if _, _, _, store := versionStore(target); store {
				plan.Action = EntryActionSkipSelfUpdating
				plan.LinkTarget = target
				plan.Reason = ErrSelfUpdatingEntry.Error()
				return plan
			}
		}
		plan.Action = EntryActionReplaceSymlink
		plan.LinkTarget = target
		plan.BackupRecord = entry + ".fennec-original.json"
		return plan
	}
	if info.Mode().IsRegular() && info.Mode()&0111 != 0 {
		plan.Action = EntryActionReplaceRegular
		plan.BackupOriginal = MovedName(entry)
		plan.BackupRecord = entry + ".fennec-original.json"
		return plan
	}
	plan.Action = EntryActionShimsOnly
	return plan
}

func isPathWithin(path, dir string) bool {
	if path == "" || dir == "" || !filepath.IsAbs(path) || !filepath.IsAbs(dir) {
		return false
	}
	cleanPath := filepath.Clean(path)
	cleanDir := filepath.Clean(dir)
	if rel, err := filepath.Rel(cleanDir, cleanPath); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return true
	}
	evalDir, err1 := filepath.EvalSymlinks(cleanDir)
	evalParent, err2 := filepath.EvalSymlinks(filepath.Dir(cleanPath))
	if err1 == nil && err2 == nil {
		resolvedPath := filepath.Join(evalParent, filepath.Base(cleanPath))
		if rel, err := filepath.Rel(evalDir, resolvedPath); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func outsideHomeBinDirs(home, searchPath string) []string {
	candidates := filepath.SplitList(searchPath)
	candidates = append(candidates, "/usr/local/bin", "/usr/bin")
	seen := map[string]bool{}
	dirs := make([]string, 0, len(candidates))
	for _, dir := range candidates {
		if !filepath.IsAbs(dir) {
			continue
		}
		clean := filepath.Clean(dir)
		if seen[clean] || isPathWithin(clean, home) {
			continue
		}
		seen[clean] = true
		dirs = append(dirs, clean)
	}
	return dirs
}
