package diskguard

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	defaultBrowserComputerDir = "/var/lib/fennec-browser/.fennec-computer"
	browserProfileAge         = time.Hour
	browserProfilePressureAge = 15 * time.Minute
	latencyProfileAge         = 24 * time.Hour
	latencyProfilePressureAge = 2 * time.Hour

	macRelayReportKeepMin     = 2
	macRelayReportMaxAge      = 72 * time.Hour
	macRelayReportPressureAge = 24 * time.Hour

	uvPruneTimeout = 5 * time.Minute

	relayLogRetainAge  = 48 * time.Hour
	relayLog1ExpireAge = 72 * time.Hour
)

func isReservedBrowserComputerEntry(name string) bool {
	switch name {
	case "profile", "transfers", "perf-guard-profile":
		return true
	}
	return strings.HasPrefix(name, "backup-") || strings.HasPrefix(name, "runtime-")
}

// CleanBrowserTestProfiles removes throwaway Chrome profile directories under
// /var/lib/fennec-browser/.fennec-computer left behind by finished (done/resolved)
// threads when no process is using them. The user's persistent shared profile
// ("profile"), backups, transfers, runtime sockets, and active/working/unknown
// thread profiles are never touched.
func CleanBrowserTestProfiles(cfg Config, statuses map[RequestKey]string, activePaths []string, pressure bool) StepResult {
	cfg = cfg.withDefaults()
	res := StepResult{Name: "browser_test_profiles"}
	root := filepath.Clean(cfg.BrowserComputerDir)
	entries, err := os.ReadDir(root)
	if err != nil {
		return res
	}
	now := cfg.Now()
	minAge := browserProfileAge
	latencyAge := latencyProfileAge
	if pressure {
		minAge = browserProfilePressureAge
		latencyAge = latencyProfilePressureAge
	}
	for _, e := range entries {
		if !e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		name := e.Name()
		if isReservedBrowserComputerEntry(name) {
			continue
		}
		full := filepath.Clean(filepath.Join(root, name))
		if filepath.Dir(full) != root || filepath.Base(full) == "profile" {
			continue
		}
		if pathInUse(full, activePaths) {
			continue
		}
		age := now.Sub(newestModTime(full))
		eligible := false
		if name == "latency-profile" {
			eligible = age >= latencyAge
		} else if _, status, ok := MatchRequestStatus(name, statuses); ok && isFinishedStatus(status) {
			eligible = age >= minAge
		}
		if !eligible {
			continue
		}
		sz := dirSize(full)
		if !cfg.DryRun {
			if err := os.RemoveAll(full); err != nil {
				res.Details = append(res.Details, "failed "+name+": "+err.Error())
				continue
			}
		}
		res.Removed++
		res.FreedBytes += sz
		res.Details = append(res.Details, fmt.Sprintf("profile:%s (%dMB)", name, sz/(1024*1024)))
	}
	return res
}

// CleanMacRelayReports removes expired sample-* directories under
// ~/.local/state/fennec/mac-relay-reports while keeping the newest two samples,
// any sample in use, and non-sample investigation folders.
func CleanMacRelayReports(cfg Config, activePaths []string, pressure bool) StepResult {
	cfg = cfg.withDefaults()
	res := StepResult{Name: "mac_relay_reports"}
	root := filepath.Join(cfg.Home, ".local", "state", "fennec", "mac-relay-reports")
	entries, err := os.ReadDir(root)
	if err != nil {
		return res
	}
	type sampleDir struct {
		name    string
		path    string
		modTime time.Time
	}
	var samples []sampleDir
	for _, e := range entries {
		if !e.IsDir() || e.Type()&os.ModeSymlink != 0 || !strings.HasPrefix(e.Name(), "sample-") {
			continue
		}
		full := filepath.Join(root, e.Name())
		samples = append(samples, sampleDir{
			name:    e.Name(),
			path:    full,
			modTime: newestModTime(full),
		})
	}
	sort.Slice(samples, func(i, j int) bool {
		return samples[i].modTime.After(samples[j].modTime)
	})
	now := cfg.Now()
	maxAge := macRelayReportMaxAge
	if pressure {
		maxAge = macRelayReportPressureAge
	}
	for i, s := range samples {
		if i < macRelayReportKeepMin {
			continue
		}
		if pathInUse(s.path, activePaths) {
			continue
		}
		age := now.Sub(s.modTime)
		if age < maxAge || age < time.Hour {
			continue
		}
		sz := dirSize(s.path)
		if err := safeRemoveAll(s.path, cfg.Home, cfg.DryRun); err == nil {
			res.Removed++
			res.FreedBytes += sz
			res.Details = append(res.Details, fmt.Sprintf("%s (%dMB)", s.name, sz/(1024*1024)))
		}
	}
	return res
}

func findUvBinary(home string) string {
	candidate := filepath.Join(home, ".local", "bin", "uv")
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
		return candidate
	}
	if p, err := exec.LookPath("uv"); err == nil {
		return p
	}
	return ""
}

// TrimUvCache prunes ~/.cache/uv via `uv cache prune` when it exceeds the cap
// and no uv process is running. Under pressure it escalates to `--ci`, and under
// critical pressure to `uv cache clean` if still over cap after the recent-build guard.
func TrimUvCache(ctx context.Context, cfg Config, activePaths []string, pressure bool) StepResult {
	cfg = cfg.withDefaults()
	res := StepResult{Name: "uv_cache"}
	cacheDir := filepath.Join(cfg.Home, ".cache", "uv")
	if _, err := os.Stat(cacheDir); err != nil {
		return res
	}
	capBytes := cfg.UvCacheCapMB * 1024 * 1024
	if pressure {
		capBytes = cfg.UvCachePressureCapMB * 1024 * 1024
	}
	before := dirSize(cacheDir)
	if before <= capBytes {
		return res
	}
	if cfg.ProcRunning("uv") || pathInUse(cacheDir, activePaths) {
		res.Skipped = "uv is running"
		return res
	}
	uvBin := findUvBinary(cfg.Home)
	if uvBin == "" {
		res.Skipped = "uv not installed"
		return res
	}
	if cfg.DryRun {
		res.Details = append(res.Details, fmt.Sprintf("would prune %s (%dMB > %dMB)", cacheDir, before/(1024*1024), capBytes/(1024*1024)))
		return res
	}
	runUv := func(args ...string) (string, error) {
		runCtx, cancel := context.WithTimeout(ctx, uvPruneTimeout)
		defer cancel()
		return cfg.RunCmd(runCtx, uvBin, args...)
	}
	if out, err := runUv("cache", "prune", "--cache-dir", cacheDir); err != nil {
		res.Details = append(res.Details, "prune failed: "+lastLine(out))
		return res
	}
	after := dirSize(cacheDir)
	idle := cfg.Now().Sub(newestModTime(cacheDir)) >= recentBuildGuard
	if after > capBytes && pressure && idle {
		_, _ = runUv("cache", "prune", "--ci", "--cache-dir", cacheDir)
		after = dirSize(cacheDir)
	}
	if after > capBytes && cfg.CriticalPressure && idle {
		_, _ = runUv("cache", "clean", "--cache-dir", cacheDir)
		after = dirSize(cacheDir)
	}
	freed := before - after
	if freed < 0 {
		freed = 0
	}
	if freed > 0 {
		res.Removed++
		res.FreedBytes = freed
	}
	return res
}

// trimRelayLogInPlace trims a relay log in-place (preserving its inode so a
// running relay-serve with an O_APPEND fd keeps writing cleanly) by keeping
// lines within retainAge, capped at maxKeepBytes.
func trimRelayLogInPlace(path string, now time.Time, retainAge time.Duration, maxKeepBytes int64) (int64, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	origSize := int64(len(data))
	cutoff := now.Add(-retainAge)

	// Find the first line whose leading RFC3339 timestamp is >= cutoff.
	keepStart := len(data)
	pos := 0
	for pos < len(data) {
		end := bytes.IndexByte(data[pos:], '\n')
		var line []byte
		next := len(data)
		if end >= 0 {
			line = data[pos : pos+end]
			next = pos + end + 1
		} else {
			line = data[pos:]
		}
		if ts, ok := parseRelayLogLineTime(line); ok && !ts.Before(cutoff) {
			keepStart = pos
			break
		}
		pos = next
	}
	tail := data[keepStart:]
	if maxKeepBytes > 0 && int64(len(tail)) > maxKeepBytes {
		tail = tail[int64(len(tail))-maxKeepBytes:]
		if idx := bytes.IndexByte(tail, '\n'); idx >= 0 && idx+1 < len(tail) {
			tail = tail[idx+1:]
		}
	}
	if int64(len(tail)) >= origSize {
		return 0, nil
	}
	if err := os.WriteFile(path, tail, 0o600); err != nil {
		return 0, err
	}
	return origSize - int64(len(tail)), nil
}

func parseRelayLogLineTime(line []byte) (time.Time, bool) {
	space := bytes.IndexByte(line, ' ')
	if space <= 0 {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, string(line[:space]))
	return t, err == nil
}

func firstRelayLogTime(path string) (time.Time, bool) {
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, false
	}
	defer f.Close()
	buf := make([]byte, 128)
	n, _ := f.Read(buf)
	if n <= 0 {
		return time.Time{}, false
	}
	line := buf[:n]
	if nl := bytes.IndexByte(line, '\n'); nl >= 0 {
		line = line[:nl]
	}
	return parseRelayLogLineTime(line)
}
