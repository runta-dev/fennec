package diskguard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// RequestKey identifies a board request by lowercase project prefix and number.
type RequestKey struct {
	Prefix string
	Number int
}

// Config controls disk guard thresholds, cache caps, and testable hooks.
type Config struct {
	Home                 string
	MountPath            string
	TmpDir               string
	ThresholdPct         int
	GoCacheCapMB         int64
	GoCachePressureCapMB int64
	// SharedGoCaches are Go build caches owned by other accounts on the same
	// disk (the self-hosted CI runner's HOME is /var/lib/fennec-ci). They count
	// against the Go budget and are trimmed oldest-first like ~/.cache/go-build,
	// never removed wholesale, so CI keeps a warm cache.
	SharedGoCaches           []string
	CargoTargetCapMB         int64
	CargoTargetPressureCapMB int64
	NpmCacheCapMB            int64
	MiseCachePressureCapMB   int64
	UvCacheCapMB             int64
	UvCachePressureCapMB     int64
	BrowserComputerDir       string
	LogMaxBytes              int64
	RelayLogMaxBytes         int64
	DryRun                   bool
	ForcePressure            bool
	// CriticalPressure is set when disk usage is >= 90% or free space is < 3 GiB
	// (or ForcePressure is set), allowing deeper reclaim of regenerable caches.
	CriticalPressure bool

	Now         func() time.Time
	DiskUsage   func(path string) (DiskStats, error)
	ActivePaths func() []string
	ProcRunning func(names ...string) bool
	RunCmd      func(ctx context.Context, name string, args ...string) (string, error)
}

func (c Config) withDefaults() Config {
	if c.Home == "" {
		c.Home, _ = os.UserHomeDir()
	}
	if c.MountPath == "" {
		c.MountPath = "/"
	}
	if c.TmpDir == "" {
		c.TmpDir = "/tmp"
	}
	if c.ThresholdPct <= 0 {
		c.ThresholdPct = 85
	}
	if c.GoCacheCapMB <= 0 {
		c.GoCacheCapMB = 2048
	}
	if c.GoCachePressureCapMB <= 0 {
		c.GoCachePressureCapMB = 512
	}
	if c.CargoTargetCapMB <= 0 {
		c.CargoTargetCapMB = 6144
	}
	if c.CargoTargetPressureCapMB <= 0 {
		c.CargoTargetPressureCapMB = 2048
	}
	if c.NpmCacheCapMB <= 0 {
		c.NpmCacheCapMB = 512
	}
	if c.MiseCachePressureCapMB <= 0 {
		c.MiseCachePressureCapMB = 256
	}
	if c.UvCacheCapMB <= 0 {
		c.UvCacheCapMB = 512
	}
	if c.UvCachePressureCapMB <= 0 {
		c.UvCachePressureCapMB = 256
	}
	if c.BrowserComputerDir == "" {
		c.BrowserComputerDir = defaultBrowserComputerDir
	}
	if c.LogMaxBytes <= 0 {
		c.LogMaxBytes = 5 * 1024 * 1024
	}
	if c.RelayLogMaxBytes <= 0 {
		c.RelayLogMaxBytes = 32 * 1024 * 1024
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.DiskUsage == nil {
		c.DiskUsage = defaultDiskUsage
	}
	if c.ActivePaths == nil {
		c.ActivePaths = defaultActivePaths
	}
	if c.ProcRunning == nil {
		c.ProcRunning = defaultProcRunning
	}
	if c.RunCmd == nil {
		c.RunCmd = defaultRunCmd
	}
	return c
}

func defaultRunCmd(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return out.String(), err
}

// StepResult records what a single cleanup step reclaimed.
type StepResult struct {
	Name       string   `json:"name"`
	Removed    int      `json:"removed"`
	FreedBytes int64    `json:"freed_bytes"`
	Skipped    string   `json:"skipped,omitempty"`
	Details    []string `json:"details,omitempty"`
}

// DirUsage summarizes a top-level directory size for diagnostics.
type DirUsage struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}

// Report is the full outcome of a disk guard run.
type Report struct {
	Timestamp          time.Time    `json:"timestamp"`
	ThresholdPct       int          `json:"threshold_pct"`
	Pressure           bool         `json:"pressure"`
	DryRun             bool         `json:"dry_run"`
	Before             DiskStats    `json:"before"`
	After              DiskStats    `json:"after"`
	FreedMB            int64        `json:"freed_mb"`
	StillOverThreshold bool         `json:"still_over_threshold"`
	Steps              []StepResult `json:"steps"`
	TopDirs            []DirUsage   `json:"top_dirs,omitempty"`
}

// ProtectedPaths returns absolute paths that must never be deleted or modified by cleanup.
func ProtectedPaths(home string) []string {
	var paths []string
	// Persistent cloud browser profile (FEN-647: holds Google login).
	paths = append(paths, "/var/lib/fennec-browser")
	if home != "" {
		h := filepath.Clean(home)
		paths = append(paths,
			filepath.Join(h, ".fen"),
			filepath.Join(h, ".local", "fennec", "previews"),
			filepath.Join(h, ".claude"),
			filepath.Join(h, ".codex"),
			filepath.Join(h, ".gemini"),
			filepath.Join(h, ".ssh"),
			filepath.Join(h, ".config"),
		)
	}
	return paths
}

// IsProtected returns true if path is a protected root, user data dir, or browser profile.
func IsProtected(path, home string) bool {
	if path == "" {
		return true
	}
	clean := filepath.Clean(path)
	if clean == "/" || clean == "." {
		return true
	}
	if home != "" {
		h := filepath.Clean(home)
		if clean == h || clean == filepath.Join(h, "repos") {
			return true
		}
	}
	for _, p := range ProtectedPaths(home) {
		p = filepath.Clean(p)
		if clean == p || strings.HasPrefix(clean, p+string(filepath.Separator)) || strings.HasPrefix(p, clean+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func safeRemoveAll(path, home string, dryRun bool) error {
	if IsProtected(path, home) {
		return fmt.Errorf("refusing to remove protected path: %s", path)
	}
	if dryRun {
		return nil
	}
	return os.RemoveAll(path)
}

func pathInUse(target string, activePaths []string) bool {
	clean := filepath.Clean(target)
	prefix := clean + string(filepath.Separator)
	for _, a := range activePaths {
		ac := filepath.Clean(a)
		if ac == clean || strings.HasPrefix(ac, prefix) {
			return true
		}
	}
	return false
}

// LoadRequestStatuses reads all board projects and returns (lowercaseKey, number) -> status.
func LoadRequestStatuses(home string) map[RequestKey]string {
	out := map[RequestKey]string{}
	projectsRoot := filepath.Join(home, ".fen", "board", "projects")
	entries, err := os.ReadDir(projectsRoot)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		projDir := filepath.Join(projectsRoot, e.Name())
		prefix := projectPrefix(projDir, e.Name())
		reqDir := filepath.Join(projDir, "requests")
		files, err := os.ReadDir(reqDir)
		if err != nil {
			continue
		}
		for _, f := range files {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".json") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(reqDir, f.Name()))
			if err != nil {
				continue
			}
			var req struct {
				Number int    `json:"number"`
				Status string `json:"status"`
			}
			if err := json.Unmarshal(raw, &req); err != nil || req.Number <= 0 {
				continue
			}
			out[RequestKey{Prefix: prefix, Number: req.Number}] = strings.ToLower(strings.TrimSpace(req.Status))
		}
	}
	return out
}

func projectPrefix(projDir, dirName string) string {
	raw, err := os.ReadFile(filepath.Join(projDir, "project.json"))
	if err == nil {
		var p struct {
			Key string `json:"key"`
		}
		if json.Unmarshal(raw, &p) == nil && strings.TrimSpace(p.Key) != "" {
			return strings.ToLower(strings.TrimSpace(p.Key))
		}
	}
	base := strings.SplitN(dirName, "-", 2)[0]
	if len(base) >= 3 {
		return strings.ToLower(base[:3])
	}
	return strings.ToLower(base)
}

var requestTokenRe = regexp.MustCompile(`(?i)(?:^|[-_])([a-z]{2,6})[-_]?(\d+)[a-z]*(?:$|[-_.])`)

// MatchRequestStatus extracts a known board request key from a directory or tag name.
func MatchRequestStatus(name string, statuses map[RequestKey]string) (RequestKey, string, bool) {
	matches := requestTokenRe.FindAllStringSubmatch(name, -1)
	for _, m := range matches {
		prefix := strings.ToLower(m[1])
		num, err := strconv.Atoi(m[2])
		if err != nil || num <= 0 {
			continue
		}
		k := RequestKey{Prefix: prefix, Number: num}
		if st, ok := statuses[k]; ok {
			return k, st, true
		}
	}
	return RequestKey{}, "", false
}

func isFinishedStatus(status string) bool {
	return status == "done" || status == "resolved" || status == "closed"
}

func hasRequestToken(name string, statuses map[RequestKey]string) bool {
	for _, match := range requestTokenRe.FindAllStringSubmatch(name, -1) {
		prefix := strings.ToLower(match[1])
		if prefix == "fen" {
			return true
		}
		for key := range statuses {
			if key.Prefix == prefix {
				return true
			}
		}
	}
	return false
}

// ReclaimWorktrees removes rebuildable build outputs and clean, pushed worktrees
// belonging to finished (done/resolved) requests.
func ReclaimWorktrees(ctx context.Context, cfg Config, statuses map[RequestKey]string, activePaths []string) StepResult {
	cfg = cfg.withDefaults()
	res := StepResult{Name: "worktrees"}
	reposRoot := filepath.Join(cfg.Home, "repos")
	owners, err := os.ReadDir(reposRoot)
	if err != nil {
		res.Skipped = "no repos dir"
		return res
	}
	cargoBusy := cfg.ProcRunning("cargo", "rustc")
	pruneRepos := map[string]bool{}

	for _, owner := range owners {
		if !owner.IsDir() {
			continue
		}
		ownerDir := filepath.Join(reposRoot, owner.Name())
		entries, err := os.ReadDir(ownerDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			name := e.Name()
			if isProtectedRepoName(name) {
				continue
			}
			key, status, ok := MatchRequestStatus(name, statuses)
			if !ok || !isFinishedStatus(status) {
				continue
			}
			full := filepath.Join(ownerDir, name)
			if pathInUse(full, activePaths) {
				continue
			}

			// Step 1: Always reclaim heavy rebuildable build outputs inside finished thread dirs,
			// even if the worktree itself has unpushed commits that we preserve.
			for _, rel := range []string{"target", "desktop/target", "node_modules", "website/node_modules", "dashboard/node_modules"} {
				if (rel == "target" || rel == "desktop/target") && cargoBusy {
					continue
				}
				sub := filepath.Join(full, rel)
				info, err := os.Lstat(sub)
				if err != nil || !info.IsDir() {
					continue
				}
				if pathInUse(sub, activePaths) {
					continue
				}
				sz := dirSize(sub)
				if err := safeRemoveAll(sub, cfg.Home, cfg.DryRun); err == nil {
					res.FreedBytes += sz
					res.Removed++
					res.Details = append(res.Details, fmt.Sprintf("build:%s/%s (%dMB)", name, rel, sz/(1024*1024)))
				}
			}

			// Step 2: If it is a git checkout/worktree with clean status and no unpushed commits, remove it.
			gitPath := filepath.Join(full, ".git")
			gitInfo, err := os.Lstat(gitPath)
			if err != nil {
				continue
			}
			if !isCleanAndPushed(ctx, cfg, full) {
				continue
			}
			sz := dirSize(full)
			if !cfg.DryRun {
				removeVendorSymlinks(full)
			}
			if !gitInfo.IsDir() {
				if mainRepo := resolveMainRepo(full); mainRepo != "" {
					pruneRepos[mainRepo] = true
					if !cfg.DryRun {
						if _, err := cfg.RunCmd(ctx, "git", "-C", mainRepo, "worktree", "remove", "--force", full); err != nil {
							_ = safeRemoveAll(full, cfg.Home, cfg.DryRun)
						}
					}
					res.FreedBytes += sz
					res.Removed++
					res.Details = append(res.Details, fmt.Sprintf("worktree:%s (%s-%d %s, %dMB)", name, strings.ToUpper(key.Prefix), key.Number, status, sz/(1024*1024)))
					continue
				}
			}
			if err := safeRemoveAll(full, cfg.Home, cfg.DryRun); err == nil {
				res.FreedBytes += sz
				res.Removed++
				res.Details = append(res.Details, fmt.Sprintf("checkout:%s (%s-%d %s, %dMB)", name, strings.ToUpper(key.Prefix), key.Number, status, sz/(1024*1024)))
			}
		}
	}

	if !cfg.DryRun {
		for repo := range pruneRepos {
			_, _ = cfg.RunCmd(ctx, "git", "-C", repo, "worktree", "prune")
		}
	}
	return res
}

func isProtectedRepoName(name string) bool {
	switch name {
	case "fennec", "runta", "magpie", "fennec-perf-guard", "fennec-ios-perf-guard", "kiln", "strata", "shiqimei.github.io":
		return true
	}
	return false
}

var vendorSymlinkRe = regexp.MustCompile(`^[ T]{2} desktop/vendor/(ghostty|herdr-core)$`)

func isCleanAndPushed(ctx context.Context, cfg Config, dir string) bool {
	stOut, err := cfg.RunCmd(ctx, "git", "-C", dir, "status", "--porcelain")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(stOut, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if vendorSymlinkRe.MatchString(line) {
			continue
		}
		return false
	}
	unpushed, err := cfg.RunCmd(ctx, "git", "-C", dir, "log", "HEAD", "--not", "--remotes", "--oneline")
	if err != nil {
		return false
	}
	return strings.TrimSpace(unpushed) == ""
}

func removeVendorSymlinks(dir string) {
	for _, rel := range []string{"desktop/vendor/ghostty", "desktop/vendor/herdr-core"} {
		p := filepath.Join(dir, rel)
		if info, err := os.Lstat(p); err == nil && info.Mode()&os.ModeSymlink != 0 {
			_ = os.Remove(p)
		}
	}
}

func resolveMainRepo(worktreeDir string) string {
	raw, err := os.ReadFile(filepath.Join(worktreeDir, ".git"))
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(raw))
	const prefix = "gitdir:"
	if !strings.HasPrefix(line, prefix) {
		return ""
	}
	gitDir := strings.TrimSpace(strings.TrimPrefix(line, prefix))
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(worktreeDir, gitDir)
	}
	gitDir = filepath.Clean(gitDir)
	// Expected: <mainRepo>/.git/worktrees/<name>
	marker := string(filepath.Separator) + ".git" + string(filepath.Separator) + "worktrees" + string(filepath.Separator)
	idx := strings.Index(gitDir, marker)
	if idx <= 0 {
		return ""
	}
	return gitDir[:idx]
}

const (
	recentBuildGuard        = 30 * time.Minute
	criticalCargoBuildGuard = 5 * time.Minute
)

func threadBuildCaches(ctx context.Context, home string) (goCaches, cargoTargets []string, err error) {
	roots, err := filepath.Glob(filepath.Join(home, ".cache", "fen*"))
	if err != nil {
		return nil, nil, err
	}
	for _, root := range roots {
		err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if walkErr != nil || !entry.IsDir() {
				return nil
			}
			if isGoBuildCache(path) {
				goCaches = append(goCaches, path)
				return filepath.SkipDir
			}
			if info, err := os.Lstat(filepath.Join(path, ".rustc_info.json")); err == nil && info.Mode().IsRegular() {
				cargoTargets = append(cargoTargets, path)
				return filepath.SkipDir
			}
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
	}
	return goCaches, cargoTargets, nil
}

const goCacheReadmePrefix = "This directory holds cached build artifacts from the Go build system."

func isGoBuildCache(dir string) bool {
	readme, _ := os.ReadFile(filepath.Join(dir, "README"))
	return bytes.HasPrefix(readme, []byte(goCacheReadmePrefix))
}

// sharedGoCaches returns the configured shared caches that really are Go build
// caches and are not the user's own cache or a protected path.
func sharedGoCaches(cfg Config, own string) []string {
	var out []string
	for _, dir := range cfg.SharedGoCaches {
		dir = filepath.Clean(dir)
		if dir == own || IsProtected(dir, cfg.Home) || !isGoBuildCache(dir) {
			continue
		}
		out = append(out, dir)
	}
	return out
}

// TrimGoCache enforces a size cap on ~/.cache/go-build, shared caches such as
// the CI runner's, and idle per-thread caches by removing oldest entries first.
func TrimGoCache(ctx context.Context, cfg Config, activePaths []string, pressure bool) StepResult {
	cfg = cfg.withDefaults()
	res := StepResult{Name: "go_cache"}
	cacheDir := filepath.Join(cfg.Home, ".cache", "go-build")
	if cfg.ProcRunning("go", "compile", "link", "vet") {
		res.Skipped = "Go build running"
		return res
	}
	customCaches, _, err := threadBuildCaches(ctx, cfg.Home)
	if err != nil {
		res.Skipped = err.Error()
		return res
	}
	now := cfg.Now()
	capBytes := cfg.GoCacheCapMB * 1024 * 1024
	maxAge := 24 * time.Hour
	recentGuard := recentBuildGuard
	if pressure {
		capBytes = cfg.GoCachePressureCapMB * 1024 * 1024
		maxAge = 6 * time.Hour
	}

	type fileEntry struct {
		path    string
		size    int64
		modTime time.Time
		custom  bool
		held    bool
	}
	var files []fileEntry
	var total int64
	shared := sharedGoCaches(cfg, cacheDir)
	roots := append(append([]string{cacheDir}, shared...), customCaches...)
	for i, root := range roots {
		custom := i > len(shared)
		held := pathInUse(root, activePaths) || (custom && now.Sub(newestModTime(root)) < recentBuildGuard)
		walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			if err != nil || d.IsDir() {
				return nil
			}
			name := d.Name()
			if name == "README" || name == "trim.txt" {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			sz := info.Size()
			total += sz
			files = append(files, fileEntry{path: p, size: sz, modTime: info.ModTime(), custom: custom, held: held})
			return nil
		})
		if walkErr != nil {
			res.Skipped = walkErr.Error()
			return res
		}
	}

	sort.Slice(files, func(i, j int) bool {
		return files[i].modTime.Before(files[j].modTime)
	})

	for _, f := range files {
		if err := ctx.Err(); err != nil {
			res.Skipped = err.Error()
			return res
		}
		age := now.Sub(f.modTime)
		if f.held || age < recentGuard {
			continue
		}
		if !f.custom && total <= capBytes && age < maxAge {
			continue
		}
		if !cfg.DryRun {
			if err := os.Remove(f.path); err != nil {
				continue
			}
		}
		total -= f.size
		res.FreedBytes += f.size
		res.Removed++
	}
	if total > capBytes {
		res.Details = append(res.Details, fmt.Sprintf("held-recent:%dMB over cap", (total-capBytes)/(1024*1024)))
	}
	return res
}

type cargoCandidate struct {
	path     string
	size     int64
	newest   time.Time
	priority int
}

// TrimCargoTargets prunes stale incremental/build subdirs and enforces a size cap
// across shared Cargo target directories when no cargo/rustc is running.
func TrimCargoTargets(ctx context.Context, cfg Config, activePaths []string, pressure bool) StepResult {
	cfg = cfg.withDefaults()
	res := StepResult{Name: "cargo_targets"}
	if cfg.ProcRunning("cargo", "rustc") {
		res.Skipped = "cargo or rustc running"
		return res
	}
	now := cfg.Now()
	incMaxAge := 12 * time.Hour
	buildMaxAge := 24 * time.Hour
	capBytes := cfg.CargoTargetCapMB * 1024 * 1024
	if pressure {
		// Incremental sessions only speed up the next compile. Every worktree
		// sharing the target adds its own sessions (FEN-808: 6.6 GiB of them,
		// all under 30 minutes old, so nothing could be freed at 95%). With no
		// cargo/rustc running and the target not open, drop them regardless of
		// age; finished build outputs keep their recent-build protection.
		incMaxAge = 0
		buildMaxAge = 2 * time.Hour
		capBytes = cfg.CargoTargetPressureCapMB * 1024 * 1024
	}

	targets := []string{
		filepath.Join(cfg.Home, ".cache", "cargo-target"),
		filepath.Join(cfg.Home, "repos", "runta-dev", "fennec", "desktop", "target"),
		filepath.Join(cfg.Home, "repos", "runta-dev", "runta", "target"),
	}
	_, customTargets, err := threadBuildCaches(ctx, cfg.Home)
	if err != nil {
		res.Skipped = err.Error()
		return res
	}
	custom := map[string]bool{}
	for _, target := range customTargets {
		custom[target] = true
		targets = append(targets, target)
	}

	var candidates []cargoCandidate
	var totalBytes int64
	for _, target := range targets {
		if _, err := os.Stat(target); err != nil {
			continue
		}
		if pathInUse(target, activePaths) {
			totalBytes += dirSize(target)
			res.Details = append(res.Details, "in-use:"+target)
			continue
		}
		if custom[target] {
			size := dirSize(target)
			totalBytes += size
			candidates = append(candidates, cargoCandidate{path: target, size: size, newest: newestModTime(target), priority: 2})
			continue
		}
		total, found, err := scanCargoTarget(ctx, target)
		if err != nil {
			res.Skipped = err.Error()
			return res
		}
		totalBytes += total
		candidates = append(candidates, found...)
	}

	var fresh []cargoCandidate
	for _, c := range candidates {
		if err := ctx.Err(); err != nil {
			res.Skipped = err.Error()
			return res
		}
		maxAge := buildMaxAge
		if c.priority == 0 {
			maxAge = incMaxAge
		}
		if c.priority == 2 {
			maxAge = recentBuildGuard
		}
		if now.Sub(c.newest) < maxAge {
			fresh = append(fresh, c)
			continue
		}
		if err := safeRemoveAll(c.path, cfg.Home, cfg.DryRun); err == nil {
			res.FreedBytes += c.size
			totalBytes -= c.size
			res.Removed++
		} else {
			fresh = append(fresh, c)
		}
	}
	candidates = fresh

	if totalBytes > capBytes {
		buildGuard := recentBuildGuard
		if cfg.CriticalPressure {
			buildGuard = criticalCargoBuildGuard
		}
		sort.Slice(candidates, func(i, j int) bool {
			if candidates[i].priority != candidates[j].priority {
				return candidates[i].priority < candidates[j].priority
			}
			return candidates[i].newest.Before(candidates[j].newest)
		})
		for _, c := range candidates {
			if err := ctx.Err(); err != nil {
				res.Skipped = err.Error()
				return res
			}
			if totalBytes <= capBytes {
				break
			}
			guard := recentBuildGuard
			if c.priority == 1 {
				guard = buildGuard
			}
			if now.Sub(c.newest) < guard {
				continue
			}
			if err := safeRemoveAll(c.path, cfg.Home, cfg.DryRun); err == nil {
				res.FreedBytes += c.size
				totalBytes -= c.size
				res.Removed++
			}
		}
		if totalBytes > capBytes {
			res.Details = append(res.Details, fmt.Sprintf("held-recent:%dMB over cap", (totalBytes-capBytes)/(1024*1024)))
		}
	}
	return res
}

func scanCargoTarget(ctx context.Context, target string) (int64, []cargoCandidate, error) {
	byPath := map[string]*cargoCandidate{}
	var total int64
	err := filepath.WalkDir(target, func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return nil
		}
		if !entry.IsDir() {
			total += info.Size()
		}

		rel, err := filepath.Rel(target, path)
		if err != nil || rel == "." {
			return nil
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		var candidatePath string
		priority := 0
		if len(parts) >= 3 && (parts[0] == "debug" || parts[0] == "release") && parts[1] == "incremental" {
			candidatePath = filepath.Join(target, filepath.FromSlash(strings.Join(parts[:3], "/")))
		} else if len(parts) >= 4 && (parts[0] == "debug" || parts[0] == "release") && parts[1] == "build" {
			candidatePath = filepath.Join(target, filepath.FromSlash(strings.Join(parts[:4], "/")))
			priority = 1
		}
		if candidatePath == "" || (path == candidatePath && !entry.IsDir()) {
			return nil
		}
		candidate := byPath[candidatePath]
		if candidate == nil {
			candidate = &cargoCandidate{path: candidatePath, newest: info.ModTime(), priority: priority}
			byPath[candidatePath] = candidate
		}
		if !entry.IsDir() {
			candidate.size += info.Size()
		}
		if info.ModTime().After(candidate.newest) {
			candidate.newest = info.ModTime()
		}
		return nil
	})
	if err != nil {
		return 0, nil, err
	}
	candidates := make([]cargoCandidate, 0, len(byPath))
	for _, candidate := range byPath {
		candidates = append(candidates, *candidate)
	}
	return total, candidates, nil
}

// TrimPackageCaches trims npm (_npx/_cacache) and mise download caches when over budget.
func TrimPackageCaches(cfg Config, pressure bool) StepResult {
	cfg = cfg.withDefaults()
	res := StepResult{Name: "pkg_caches"}
	now := cfg.Now()

	npxAge := 24 * time.Hour
	if pressure {
		npxAge = 1 * time.Hour
	}
	npxDir := filepath.Join(cfg.Home, ".npm", "_npx")
	if entries, err := os.ReadDir(npxDir); err == nil {
		for _, e := range entries {
			p := filepath.Join(npxDir, e.Name())
			if now.Sub(newestModTime(p)) >= npxAge {
				sz := dirSize(p)
				if err := safeRemoveAll(p, cfg.Home, cfg.DryRun); err == nil {
					res.FreedBytes += sz
					res.Removed++
				}
			}
		}
	}

	npmDir := filepath.Join(cfg.Home, ".npm")
	if dirSize(npmDir) > cfg.NpmCacheCapMB*1024*1024 {
		cacache := filepath.Join(npmDir, "_cacache")
		if _, err := os.Stat(cacache); err == nil {
			sz := dirSize(cacache)
			if err := safeRemoveAll(cacache, cfg.Home, cfg.DryRun); err == nil {
				res.FreedBytes += sz
				res.Removed++
			}
		}
	}

	if pressure {
		miseCache := filepath.Join(cfg.Home, ".cache", "mise")
		if sz := dirSize(miseCache); sz > cfg.MiseCachePressureCapMB*1024*1024 {
			if entries, err := os.ReadDir(miseCache); err == nil {
				for _, e := range entries {
					p := filepath.Join(miseCache, e.Name())
					esz := dirSize(p)
					if err := safeRemoveAll(p, cfg.Home, cfg.DryRun); err == nil {
						res.FreedBytes += esz
						res.Removed++
					}
				}
			}
		}
	}

	// Reclaim stale macOS delivery staging directories (>2h old, FEN-1165).
	deliveryStage := filepath.Join(cfg.Home, ".cache", "fennec-delivery", "stage")
	if entries, err := os.ReadDir(deliveryStage); err == nil {
		for _, e := range entries {
			p := filepath.Join(deliveryStage, e.Name())
			if now.Sub(newestModTime(p)) >= 2*time.Hour {
				sz := dirSize(p)
				if err := safeRemoveAll(p, cfg.Home, cfg.DryRun); err == nil {
					res.FreedBytes += sz
					res.Removed++
				}
			}
		}
	}

	// Under critical pressure, clear regenerable Go module zip downloads and
	// Cargo .crate tarballs (unpacked modules/sources remain intact, FEN-1165).
	if cfg.CriticalPressure {
		if !cfg.ProcRunning("go") {
			goModDownloads := []string{
				filepath.Join(cfg.Home, "go", "pkg", "mod", "cache", "download"),
				"/var/lib/fennec-ci/go/pkg/mod/cache/download",
			}
			for _, dl := range goModDownloads {
				if _, err := os.Stat(dl); err == nil {
					sz := dirSize(dl)
					if err := safeRemoveAll(dl, cfg.Home, cfg.DryRun); err == nil {
						res.FreedBytes += sz
						res.Removed++
					}
				}
			}
		}
		if !cfg.ProcRunning("cargo", "rustc") {
			cargoCrateCache := filepath.Join(cfg.Home, ".cargo", "registry", "cache")
			if _, err := os.Stat(cargoCrateCache); err == nil {
				sz := dirSize(cargoCrateCache)
				if err := safeRemoveAll(cargoCrateCache, cfg.Home, cfg.DryRun); err == nil {
					res.FreedBytes += sz
					res.Removed++
				}
			}
		}
	}
	return res
}

var transientTmpPrefixes = []string{
	"go-build",
	"go-link-",
	"perf-guard.",
	"ios-perf-guard.",
	"puppeteer_dev_chrome_profile-",
	"com.google.Chrome.",
}

// CleanTmp removes orphaned temporary build/test/profile directories in /tmp,
// /tmp/claude-0 (including session subdirs under /tmp/claude-0/s), and the CI
// runner's systemd PrivateTmp.
func CleanTmp(cfg Config, statuses map[RequestKey]string, activePaths []string, pressure bool) StepResult {
	cfg = cfg.withDefaults()
	res := StepResult{Name: "tmp"}
	now := cfg.Now()

	transientAge := 2 * time.Hour
	claudeAge := 12 * time.Hour
	generalAge := 48 * time.Hour
	if pressure {
		transientAge = 15 * time.Minute
		claudeAge = 2 * time.Hour
		generalAge = 12 * time.Hour
	}

	cleanDir := func(base string, isClaude bool) {
		entries, err := os.ReadDir(base)
		if err != nil {
			return
		}
		for _, e := range entries {
			name := e.Name()
			if !isClaude && (isSystemTmpName(name) || name == "claude-0") {
				continue
			}
			// /tmp/claude-0/s holds per-session subdirectories that are cleaned
			// individually below; treating "s" as one unit kept it forever (FEN-1165).
			if isClaude && name == "s" && filepath.Base(base) == "claude-0" {
				continue
			}
			full := filepath.Join(base, name)
			if pathInUse(full, activePaths) {
				continue
			}
			age := now.Sub(newestModTime(full))
			shouldDelete := false
			if hasRequestToken(name, statuses) {
				_, status, known := MatchRequestStatus(name, statuses)
				shouldDelete = known && isFinishedStatus(status) && age >= time.Hour
			} else if isClaude {
				shouldDelete = age >= claudeAge
			} else if hasAnyPrefix(name, transientTmpPrefixes) {
				shouldDelete = age >= transientAge
			} else if age >= generalAge {
				shouldDelete = true
			}
			if !shouldDelete {
				continue
			}
			sz := dirSize(full)
			if err := safeRemoveAll(full, cfg.Home, cfg.DryRun); err == nil {
				res.FreedBytes += sz
				res.Removed++
			}
		}
	}

	cleanDir(cfg.TmpDir, false)
	cleanDir(filepath.Join(cfg.TmpDir, "claude-0"), true)
	cleanDir(filepath.Join(cfg.TmpDir, "claude-0", "s"), true)
	// Clean orphaned build/test dirs inside fennec-linux-runner's PrivateTmp
	// when no CI worker is actively running (FEN-1165).
	if !cfg.ProcRunning("Runner.Worker") {
		if matches, err := filepath.Glob(filepath.Join(cfg.TmpDir, "systemd-private-*-fennec-linux-runner.service-*", "tmp")); err == nil {
			for _, m := range matches {
				cleanDir(m, false)
			}
		}
	}
	return res
}

func isSystemTmpName(name string) bool {
	if name == "claude-0" || strings.HasPrefix(name, ".X") || strings.HasPrefix(name, ".font-") || strings.HasPrefix(name, ".ICE-") {
		return true
	}
	for _, p := range []string{"systemd-", "tmux-", "ssh-"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// DockerImage describes a local Docker image for obsolete-image selection.
type DockerImage struct {
	Repository string
	Tag        string
	ID         string
	CreatedAt  time.Time
}

// SelectObsoleteDockerImages returns image refs/IDs that can be safely removed:
//   - older tags when a repository has >= 2 tags and the older tag has no container using it
//   - fennec-cloud:fen<N> test images whose board request is finished and unused
func SelectObsoleteDockerImages(images []DockerImage, inUseIDs map[string]bool, statuses map[RequestKey]string) []string {
	byRepo := map[string][]DockerImage{}
	for _, img := range images {
		if img.Repository == "" || img.Repository == "<none>" || img.Tag == "" || img.Tag == "<none>" {
			continue
		}
		byRepo[img.Repository] = append(byRepo[img.Repository], img)
	}
	seen := map[string]bool{}
	var drop []string
	add := func(ref string) {
		if !seen[ref] {
			seen[ref] = true
			drop = append(drop, ref)
		}
	}

	for repo, list := range byRepo {
		sort.Slice(list, func(i, j int) bool {
			return list[i].CreatedAt.After(list[j].CreatedAt)
		})
		for i, img := range list {
			if inUseIDs[img.ID] {
				continue
			}
			ref := img.Repository + ":" + img.Tag
			if repo == "fennec-cloud" {
				if _, st, ok := MatchRequestStatus(img.Tag, statuses); ok && isFinishedStatus(st) {
					add(ref)
					continue
				}
			}
			if i > 0 {
				add(ref)
			}
		}
	}
	sort.Strings(drop)
	return drop
}

// byocTestPrefixes name the containers and volumes that deploy/byoc tests
// create. The tests remove them with t.Cleanup, which never runs when the
// test binary is killed (timeout, cancelled job, OOM, agent interrupt), so a
// killed run leaks a container, a ~1.6 GB home volume and the image it pins.
var byocTestPrefixes = []string{"fennec-byoc-test-", "fennec-byoc-e2e-"}

// orphanTestAge is well past the BYOC tests' own -timeout (15m/25m).
const orphanTestAge = 2 * time.Hour

// DockerObject is a named container or volume with its creation time.
type DockerObject struct {
	Name      string
	CreatedAt time.Time
}

// SelectOrphanTestObjects returns BYOC test containers or volumes old enough
// that no live test can own them. Nothing is selected while a byoc test binary
// runs, and objects with an unknown creation time are kept.
func SelectOrphanTestObjects(objects []DockerObject, now time.Time, testRunning bool) []string {
	if testRunning {
		return nil
	}
	var drop []string
	for _, o := range objects {
		if !hasAnyPrefix(o.Name, byocTestPrefixes) || o.CreatedAt.IsZero() || now.Sub(o.CreatedAt) < orphanTestAge {
			continue
		}
		drop = append(drop, o.Name)
	}
	sort.Strings(drop)
	return drop
}

func removeOrphanTestObjects(ctx context.Context, cfg Config, res *StepResult) {
	if cfg.ProcRunning("byoc.test") {
		return
	}
	now := cfg.Now()
	var containers []DockerObject
	if out, err := cfg.RunCmd(ctx, "docker", "ps", "-a", "--filter", "name=fennec-byoc-", "--format", "{{.Names}}\t{{.CreatedAt}}"); err == nil {
		for _, line := range strings.Split(out, "\n") {
			if name, created, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok {
				containers = append(containers, DockerObject{Name: name, CreatedAt: parseDockerTime(created)})
			}
		}
	}
	for _, name := range SelectOrphanTestObjects(containers, now, false) {
		if !cfg.DryRun {
			if _, err := cfg.RunCmd(ctx, "docker", "rm", "-f", name); err != nil {
				continue
			}
		}
		res.Removed++
		res.Details = append(res.Details, "rm-orphan-test:"+name)
	}

	out, err := cfg.RunCmd(ctx, "docker", "volume", "ls", "-q", "--filter", "dangling=true")
	if err != nil {
		return
	}
	var names []string
	for _, name := range strings.Fields(out) {
		if hasAnyPrefix(name, byocTestPrefixes) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return
	}
	var volumes []DockerObject
	args := append([]string{"volume", "inspect", "--format", "{{.Name}}\t{{.CreatedAt}}"}, names...)
	if out, err := cfg.RunCmd(ctx, "docker", args...); err == nil {
		for _, line := range strings.Split(out, "\n") {
			if name, created, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok {
				volumes = append(volumes, DockerObject{Name: name, CreatedAt: parseDockerTime(created)})
			}
		}
	}
	for _, name := range SelectOrphanTestObjects(volumes, now, false) {
		if !cfg.DryRun {
			if _, err := cfg.RunCmd(ctx, "docker", "volume", "rm", name); err != nil {
				continue
			}
		}
		res.Removed++
		res.Details = append(res.Details, "volume-rm-orphan-test:"+name)
	}
}

// CleanDocker prunes Docker build cache, orphaned BYOC test containers and
// volumes, dangling images, superseded tags, and resolved test images.
func CleanDocker(ctx context.Context, cfg Config, statuses map[RequestKey]string, pressure bool) StepResult {
	cfg = cfg.withDefaults()
	res := StepResult{Name: "docker"}
	if _, err := exec.LookPath("docker"); err != nil {
		res.Skipped = "docker not installed"
		return res
	}
	// Before the image prune, so images pinned only by an orphan go too.
	removeOrphanTestObjects(ctx, cfg, &res)
	if !cfg.DryRun {
		if pressure {
			_, _ = cfg.RunCmd(ctx, "docker", "builder", "prune", "-af")
		} else {
			_, _ = cfg.RunCmd(ctx, "docker", "builder", "prune", "-f", "--keep-storage=1GB")
		}
		// A CI job builds an image and only then starts a container from it
		// (BYOC verify compiles its test binary in between), so while any
		// job runs an untagged-by-container image is not unused (FEN-1251).
		if cfg.CriticalPressure && !cfg.ProcRunning("byoc.test", "docker", "Runner.Worker") {
			_, _ = cfg.RunCmd(ctx, "docker", "image", "prune", "-af")
			_, _ = cfg.RunCmd(ctx, "docker", "volume", "prune", "-f")
		} else {
			_, _ = cfg.RunCmd(ctx, "docker", "image", "prune", "-f")
		}
	}

	inUse := map[string]bool{}
	if psOut, err := cfg.RunCmd(ctx, "docker", "ps", "-aq"); err == nil {
		ids := strings.Fields(psOut)
		if len(ids) > 0 {
			args := append([]string{"inspect", "--format", "{{.Image}}"}, ids...)
			if inspOut, err := cfg.RunCmd(ctx, "docker", args...); err == nil {
				for _, line := range strings.Split(inspOut, "\n") {
					if id := strings.TrimSpace(line); id != "" {
						inUse[id] = true
					}
				}
			}
		}
	}

	imgOut, err := cfg.RunCmd(ctx, "docker", "images", "--no-trunc", "--format", "{{.Repository}}\t{{.Tag}}\t{{.ID}}\t{{.CreatedAt}}")
	if err != nil {
		return res
	}
	var imgs []DockerImage
	for _, line := range strings.Split(imgOut, "\n") {
		parts := strings.Split(line, "\t")
		if len(parts) < 4 {
			continue
		}
		created := parseDockerTime(parts[3])
		imgs = append(imgs, DockerImage{
			Repository: parts[0],
			Tag:        parts[1],
			ID:         parts[2],
			CreatedAt:  created,
		})
	}
	for _, ref := range SelectObsoleteDockerImages(imgs, inUse, statuses) {
		if !cfg.DryRun {
			if _, err := cfg.RunCmd(ctx, "docker", "rmi", ref); err != nil {
				continue
			}
		}
		res.Removed++
		res.Details = append(res.Details, "rmi:"+ref)
	}
	return res
}

func parseDockerTime(s string) time.Time {
	s = strings.TrimSpace(s)
	// Docker prints e.g. "2026-12-02 06:15:30 +0000 UTC"
	fields := strings.Fields(s)
	if len(fields) >= 3 {
		if t, err := time.Parse("2006-01-02 15:04:05 -0700", strings.Join(fields[:3], " ")); err == nil {
			return t
		}
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	return time.Time{}
}

// CleanOldTerminalBinaries removes unused fennec-terminal version dirs older than 1 hour.
func CleanOldTerminalBinaries(cfg Config, activePaths []string) StepResult {
	cfg = cfg.withDefaults()
	res := StepResult{Name: "terminal_binaries"}
	termRoot := filepath.Join(cfg.Home, ".local", "fennec", "terminal")
	entries, err := os.ReadDir(termRoot)
	if err != nil {
		return res
	}
	keep := map[string]bool{}
	if target, err := os.Readlink(filepath.Join(cfg.Home, ".local", "fennec", "bin", "fennec-terminal")); err == nil {
		keep[filepath.Clean(filepath.Dir(target))] = true
	}
	now := cfg.Now()
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		full := filepath.Clean(filepath.Join(termRoot, e.Name()))
		if keep[full] || pathInUse(full, activePaths) {
			continue
		}
		info, err := e.Info()
		if err != nil || now.Sub(info.ModTime()) < time.Hour {
			continue
		}
		sz := dirSize(full)
		if err := safeRemoveAll(full, cfg.Home, cfg.DryRun); err == nil {
			res.FreedBytes += sz
			res.Removed++
		}
	}
	return res
}

// RotateLogs caps sweep/guard log files and vacuums systemd journal to 100M.
func RotateLogs(ctx context.Context, cfg Config) StepResult {
	cfg = cfg.withDefaults()
	res := StepResult{Name: "logs"}
	logFiles := []string{
		filepath.Join(cfg.Home, ".local", "state", "cloud-disk-sweep.log"),
		filepath.Join(cfg.Home, ".local", "state", "cloud-disk-guard.log"),
	}
	keepBytes := cfg.LogMaxBytes / 4
	if keepBytes <= 0 {
		keepBytes = 1024 * 1024
	}
	for _, lf := range logFiles {
		info, err := os.Stat(lf)
		if err != nil || info.Size() <= cfg.LogMaxBytes {
			continue
		}
		freed := info.Size() - keepBytes
		if !cfg.DryRun {
			if err := truncateKeepTail(lf, keepBytes); err != nil {
				continue
			}
		}
		res.FreedBytes += freed
		res.Removed++
	}
	now := cfg.Now()
	relayKeepCap := cfg.RelayLogMaxBytes / 2
	if relayKeepCap <= 0 {
		relayKeepCap = 16 * 1024 * 1024
	}
	if relayLogs, err := filepath.Glob(filepath.Join(cfg.Home, ".local", "fennec", "relay-*", "log")); err == nil {
		for _, rl := range relayLogs {
			info, err := os.Stat(rl)
			if err == nil && info.Size() > cfg.RelayLogMaxBytes {
				if cfg.DryRun {
					res.FreedBytes += info.Size() - relayKeepCap
					res.Removed++
				} else if freed, err := trimRelayLogInPlace(rl, now, relayLogRetainAge, relayKeepCap); err == nil && freed > 0 {
					res.FreedBytes += freed
					res.Removed++
				}
			}
			rot := rl + ".1"
			if rotInfo, err := os.Stat(rot); err == nil {
				logCoversRetain := false
				if first, ok := firstRelayLogTime(rl); ok && now.Sub(first) >= relayLogRetainAge {
					logCoversRetain = true
				}
				if logCoversRetain || now.Sub(rotInfo.ModTime()) >= relayLog1ExpireAge {
					if err := safeRemoveAll(rot, cfg.Home, cfg.DryRun); err == nil {
						res.FreedBytes += rotInfo.Size()
						res.Removed++
					}
				}
			}
		}
	}
	if !cfg.DryRun {
		_, _ = cfg.RunCmd(ctx, "journalctl", "--vacuum-size=100M")
	}
	return res
}

func truncateKeepTail(path string, keep int64) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if int64(len(data)) <= keep {
		return nil
	}
	tail := data[int64(len(data))-keep:]
	if idx := bytes.IndexByte(tail, '\n'); idx >= 0 && idx+1 < len(tail) {
		tail = tail[idx+1:]
	}
	return os.WriteFile(path, tail, 0o644)
}

// Run executes the full disk guard cycle and returns a structured Report.
func Run(ctx context.Context, cfg Config) (Report, error) {
	cfg = cfg.withDefaults()
	before, err := cfg.DiskUsage(cfg.MountPath)
	if err != nil {
		return Report{}, err
	}
	pressure := cfg.ForcePressure || before.UsePct >= cfg.ThresholdPct
	if before.UsePct >= 90 || before.AvailMB < 3072 || cfg.ForcePressure {
		cfg.CriticalPressure = true
	}
	statuses := LoadRequestStatuses(cfg.Home)
	activePaths := cfg.ActivePaths()

	steps := []StepResult{
		ReclaimWorktrees(ctx, cfg, statuses, activePaths),
		TrimCargoTargets(ctx, cfg, activePaths, pressure),
		TrimGoCache(ctx, cfg, activePaths, pressure),
		TrimPackageCaches(cfg, pressure),
		TrimUvCache(ctx, cfg, activePaths, pressure),
		CleanTmp(cfg, statuses, activePaths, pressure),
		CleanBrowserTestProfiles(cfg, statuses, activePaths, pressure),
		CleanMacRelayReports(cfg, activePaths, pressure),
		TrimFinishedThreadCaches(ctx, cfg, statuses, activePaths),
		CleanOldTerminalBinaries(cfg, activePaths),
		TrimOldAgentVersions(cfg, activePaths),
		PrunePnpmStore(ctx, cfg, activePaths),
		CleanDocker(ctx, cfg, statuses, pressure),
		RotateLogs(ctx, cfg),
	}

	after, err := cfg.DiskUsage(cfg.MountPath)
	if err != nil {
		after = before
	}
	freedMB := int64(after.AvailMB) - int64(before.AvailMB)
	if freedMB < 0 {
		freedMB = 0
	}
	rep := Report{
		Timestamp:          cfg.Now().UTC(),
		ThresholdPct:       cfg.ThresholdPct,
		Pressure:           pressure,
		DryRun:             cfg.DryRun,
		Before:             before,
		After:              after,
		FreedMB:            freedMB,
		StillOverThreshold: after.UsePct >= cfg.ThresholdPct,
		Steps:              steps,
	}
	return rep, nil
}

// TopConsumers measures the largest known directories for explicit diagnostic reports.
func TopConsumers(cfg Config) []DirUsage {
	cfg = cfg.withDefaults()
	candidates := []string{
		filepath.Join(cfg.Home, "repos"),
		filepath.Join(cfg.Home, ".local"),
		filepath.Join(cfg.Home, ".fen"),
		filepath.Join(cfg.Home, ".cache"),
		filepath.Join(cfg.Home, "go"),
		filepath.Join(cfg.Home, ".cargo"),
		filepath.Join(cfg.Home, ".npm"),
		cfg.TmpDir,
	}
	if cfg.Home == "/root" {
		candidates = append(candidates, "/var/lib/containerd")
	}
	var out []DirUsage
	for _, p := range candidates {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		out = append(out, DirUsage{Path: p, Bytes: dirSize(p)})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Bytes > out[j].Bytes
	})
	if len(out) > 6 {
		out = out[:6]
	}
	return out
}

func dirSize(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if !d.IsDir() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

func newestModTime(root string) time.Time {
	var newest time.Time
	info, err := os.Lstat(root)
	if err == nil {
		newest = info.ModTime()
	}
	if err != nil || !info.IsDir() {
		return newest
	}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if fi, err := d.Info(); err == nil && fi.ModTime().After(newest) {
			newest = fi.ModTime()
		}
		return nil
	})
	return newest
}

// FormatSummary renders a concise single-line summary for logs and reports.
func (r Report) FormatSummary() string {
	var parts []string
	for _, s := range r.Steps {
		if s.Removed > 0 || s.FreedBytes > 0 {
			parts = append(parts, fmt.Sprintf("%s=%d/%dMB", s.Name, s.Removed, s.FreedBytes/(1024*1024)))
		}
	}
	detail := "none"
	if len(parts) > 0 {
		detail = strings.Join(parts, " ")
	}
	return fmt.Sprintf("disk %d%% -> %d%% (%dMB -> %dMB avail, freed %dMB, pressure=%v, reclaimed: %s)",
		r.Before.UsePct, r.After.UsePct, r.Before.AvailMB, r.After.AvailMB, r.FreedMB, r.Pressure, detail)
}

var errLockBusy = errors.New("another cloud-disk-guard instance is running")

// HeldSummary lists the steps that skipped or held back reclaimable data, so a
// fire that freed nothing says why (FEN-808).
func (r Report) HeldSummary() string {
	var parts []string
	for _, s := range r.Steps {
		notes := append([]string{}, s.Details...)
		if s.Skipped != "" {
			notes = append([]string{"skipped:" + s.Skipped}, notes...)
		}
		if len(notes) > 0 {
			parts = append(parts, s.Name+"("+strings.Join(notes, "; ")+")")
		}
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}
