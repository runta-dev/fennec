package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	// A sync failure starting right after daemon startup (channel warming up)
	// or right before daemon startup (in-flight request canceled at shutdown)
	// belongs to the restart rather than an unexpected outage.
	daemonStartGrace    = 10 * time.Second
	daemonShutdownGrace = 10 * time.Second
)

type offlineEpisode struct {
	Start            time.Time
	End              time.Time
	Recovered        bool
	HadRestart       bool
	AfterDaemonStart bool
	EndedByRestart   bool
	Reasons          []string
}

type stabilitySummary struct {
	WindowHours        float64
	TotalEpisodes      int
	UnexpectedEpisodes int
	RestartEpisodes    int
	MaxDurationS       float64
	RecoveryP95S       float64
	UnrecoveredCount   int
}

func stabilityProbe(args []string) error {
	fs := flag.NewFlagSet("stability", flag.ExitOnError)
	sshAlias := fs.String("ssh", "", "SSH alias of the Mac to read ~/.config/fennec/logs from")
	logDir := fs.String("logs", "", "local directory containing fennec-YYYY-MM-DD.log files")
	logFile := fs.String("log-file", "", "single local Mac daemon log file to analyze")
	out := fs.String("out", "", "results JSON to write")
	source := fs.String("source", "", "source commit")
	window := fs.Duration("window", 24*time.Hour, "trailing time window to summarize")
	endFlag := fs.String("end", "", "window end in RFC3339 (defaults to now)")
	zoneFlag := fs.String("zone", "", "timezone for local log timestamps (IANA name or +HHMM offset)")
	fs.Parse(args)
	if *out == "" || (*sshAlias == "" && *logDir == "" && *logFile == "") {
		return fmt.Errorf("-out and one of -ssh, -logs, or -log-file are required")
	}

	now := time.Now()
	if *endFlag != "" {
		parsed, err := time.Parse(time.RFC3339, *endFlag)
		if err != nil {
			return fmt.Errorf("parse -end %q: %w", *endFlag, err)
		}
		now = parsed
	}
	var data []byte
	var err error
	host := *sshAlias
	// The daemon stamps its log in the Mac's local time.
	loc := time.Local
	if *endFlag != "" && *sshAlias == "" {
		loc = now.Location()
	}
	if *zoneFlag != "" {
		if l, loadErr := time.LoadLocation(*zoneFlag); loadErr == nil {
			loc = l
		} else if l, offErr := parseZoneOffset(*zoneFlag); offErr == nil {
			loc = l
		} else {
			return fmt.Errorf("parse -zone %q: %w", *zoneFlag, loadErr)
		}
	}
	switch {
	case *logFile != "":
		host = "local"
		data, err = os.ReadFile(*logFile)
	case *logDir != "":
		host = "local"
		data, err = readLocalFennecLogs(*logDir, now, *window)
	default:
		data, loc, err = readRemoteFennecLogs(*sshAlias, now, *window)
	}
	if err != nil {
		return err
	}

	summary := analyzeStabilityLogs(bytes.NewReader(data), now.Add(-*window), now, loc)
	report := map[string]any{
		"kind":     "mac_stability",
		"host":     host,
		"at":       now.UTC().Format(time.RFC3339),
		"source":   *source,
		"boundary": "mac_daemon_logs_24h",
		"summary":  summary,
		"metrics": map[string]any{
			"mac.offline_episodes_24h": map[string]any{
				"unit":   "count",
				"values": []float64{float64(summary.UnexpectedEpisodes)},
			},
			"mac.offline_max_duration_s": map[string]any{
				"unit":   "s",
				"values": []float64{summary.MaxDurationS},
			},
			"mac.offline_recovery_p95_s": map[string]any{
				"unit":   "s",
				"values": []float64{summary.RecoveryP95S},
			},
		},
	}
	raw, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(*out, raw, 0644)
}

func logDatesForWindow(now time.Time, window time.Duration) []string {
	start := now.Add(-window - 24*time.Hour)
	seen := map[string]bool{}
	var dates []string
	for d := start; !d.After(now.Add(24 * time.Hour)); d = d.Add(24 * time.Hour) {
		day := d.Format("2006-01-02")
		if !seen[day] {
			seen[day] = true
			dates = append(dates, day)
		}
	}
	sort.Strings(dates)
	return dates
}

func readLocalFennecLogs(dir string, now time.Time, window time.Duration) ([]byte, error) {
	var buf bytes.Buffer
	for _, day := range logDatesForWindow(now, window) {
		p := filepath.Join(dir, "fennec-"+day+".log")
		raw, err := os.ReadFile(p)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		buf.Write(raw)
		if len(raw) > 0 && raw[len(raw)-1] != '\n' {
			buf.WriteByte('\n')
		}
	}
	return buf.Bytes(), nil
}

// readRemoteFennecLogs returns the sync lines of the Mac's daemon logs and
// the Mac's time zone, which their timestamps are in. FEN-836: reading them
// in the cloud computer's zone (UTC) moved the 24 h window 8 hours into the
// past on a Mac at UTC+8, so the nightly missed the most recent 8 hours.
func readRemoteFennecLogs(alias string, now time.Time, window time.Duration) ([]byte, *time.Location, error) {
	var files []string
	for _, day := range logDatesForWindow(now, window) {
		files = append(files, fmt.Sprintf("$HOME/.config/fennec/logs/fennec-%s.log", day))
	}
	script := fmt.Sprintf(
		`date +%%z; for f in %s; do [ -f "$f" ] && grep -E '(board|queue) sync (failing|recovered)|fennec daemon starting:' "$f"; done; true`,
		strings.Join(files, " "),
	)
	cmd := exec.Command("ssh", "-o", "ControlMaster=no", "-o", "ControlPath=none", "-o", "BatchMode=yes", "-o", "ConnectTimeout=15", alias, script)
	out, err := cmd.Output()
	if err != nil {
		return nil, nil, fmt.Errorf("read remote logs from %s: %w", alias, err)
	}
	zone, rest, _ := bytes.Cut(out, []byte("\n"))
	loc, err := parseZoneOffset(string(zone))
	if err != nil {
		return nil, nil, fmt.Errorf("read the time zone of %s: %w", alias, err)
	}
	return rest, loc, nil
}

// parseZoneOffset reads `date +%z` output such as "+0800".
func parseZoneOffset(s string) (*time.Location, error) {
	t, err := time.Parse("-0700", strings.TrimSpace(s))
	if err != nil {
		return nil, err
	}
	_, offset := t.Zone()
	return time.FixedZone(strings.TrimSpace(s), offset), nil
}

func parseLogTimestamp(line string, loc *time.Location) (time.Time, bool) {
	if len(line) < 19 {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation("2006/01/02 15:04:05", line[:19], loc)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func isPlannedRestartEpisode(ep offlineEpisode) bool {
	if !ep.HadRestart {
		return false
	}
	for _, r := range ep.Reasons {
		if strings.Contains(r, "api.runta.com") || strings.Contains(r, "network is offline") {
			return false
		}
	}
	if ep.AfterDaemonStart {
		for _, r := range ep.Reasons {
			if strings.Contains(r, "channel ready=false") {
				return true
			}
		}
	}
	if ep.EndedByRestart {
		dur := ep.End.Sub(ep.Start)
		if dur >= 0 && dur <= daemonShutdownGrace {
			return true
		}
	}
	return false
}

// analyzeStabilityLogs summarizes the episodes between from and to of logs
// whose timestamps are in loc.
//
// Sync failure state is process-local: a daemon process that exits after
// logging a failure cannot emit "recovered", and its successor starts healthy
// without logging "recovered". Each "fennec daemon starting:" line therefore
// closes any open episode from the previous process instead of stitching across
// processes, and a failure beginning within daemonStartGrace of a daemon start
// is attributed to that restart.
func analyzeStabilityLogs(r io.Reader, from, to time.Time, loc *time.Location) stabilitySummary {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	var episodes []offlineEpisode
	var cur *offlineEpisode
	var lastDaemonStart time.Time
	for scanner.Scan() {
		line := scanner.Text()
		ts, ok := parseLogTimestamp(line, loc)
		if !ok || ts.After(to) {
			continue
		}
		if strings.Contains(line, "fennec daemon starting:") {
			lastDaemonStart = ts
			if ts.Before(from) {
				continue
			}
			if cur != nil {
				cur.End = ts
				cur.Recovered = false
				cur.HadRestart = true
				cur.EndedByRestart = true
				episodes = append(episodes, *cur)
				cur = nil
			}
			continue
		}
		if ts.Before(from) {
			continue
		}
		switch {
		case syncLogMarker(line, "failing:") != "":
			marker := syncLogMarker(line, "failing:")
			reason := strings.TrimSpace(strings.SplitN(line, marker, 2)[1])
			if cur == nil {
				afterStart := !lastDaemonStart.IsZero() && ts.Sub(lastDaemonStart) >= 0 && ts.Sub(lastDaemonStart) <= daemonStartGrace
				cur = &offlineEpisode{
					Start:            ts,
					HadRestart:       afterStart,
					AfterDaemonStart: afterStart,
					Reasons:          []string{reason},
				}
			} else {
				cur.Reasons = append(cur.Reasons, reason)
			}
		case syncLogMarker(line, "recovered") != "":
			if cur != nil {
				cur.End = ts
				cur.Recovered = true
				episodes = append(episodes, *cur)
				cur = nil
			}
		}
	}
	if cur != nil {
		cur.End = to
		episodes = append(episodes, *cur)
	}

	summary := stabilitySummary{
		WindowHours:   to.Sub(from).Hours(),
		TotalEpisodes: len(episodes),
	}
	var recoveryDurations []float64
	for _, ep := range episodes {
		if isPlannedRestartEpisode(ep) {
			summary.RestartEpisodes++
			continue
		}
		summary.UnexpectedEpisodes++
		dur := ep.End.Sub(ep.Start).Seconds()
		if dur < 0 {
			dur = 0
		}
		if dur > summary.MaxDurationS {
			summary.MaxDurationS = dur
		}
		if ep.Recovered {
			recoveryDurations = append(recoveryDurations, dur)
		} else {
			summary.UnrecoveredCount++
		}
	}
	sort.Float64s(recoveryDurations)
	if len(recoveryDurations) > 0 {
		summary.RecoveryP95S = percentile(recoveryDurations, 0.95)
	}
	return summary
}

func syncLogMarker(line, state string) string {
	// FEN-879 renamed "queue sync" to "board sync" on 2026-12-04; daily logs
	// written before it keep the old prefix for the 7-day retention (FEN-953).
	for _, prefix := range []string{"board sync ", "queue sync "} {
		if strings.Contains(line, prefix+state) {
			return prefix + state
		}
	}
	return ""
}
