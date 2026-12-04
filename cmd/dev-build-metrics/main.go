package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type buildEvent struct {
	Event     string    `json:"event"`
	At        time.Time `json:"at"`
	SHA       string    `json:"source_sha"`
	ID        string    `json:"build_id"`
	Duration  int64     `json:"duration_ms"`
	Cache     string    `json:"cache_state"`
	Threads   []string  `json:"covered_threads"`
	Exit      int       `json:"exit_code"`
	Preempted bool      `json:"preempted"`
	Desktop   bool      `json:"desktop"`
	Failure   string    `json:"failure_reason"`
	Waiting   int       `json:"waiting_count"`
	Compile   *struct {
		Verdict      string `json:"verdict"`
		RebuiltUnits int    `json:"rebuilt_units"`
		Triggers     []struct {
			SHA     string   `json:"sha"`
			Subject string   `json:"subject"`
			Crates  []string `json:"crates"`
		} `json:"triggers"`
	} `json:"compile"`
}

// push is one main push from GitHub's repository activity API, written to
// pushes.jsonl by the cloud batch service: the verified push time.
type push struct {
	After    string    `json:"after"`
	Before   string    `json:"before"`
	PushedAt time.Time `json:"pushed_at"`
	Type     string    `json:"type"`
}

// pushTarget is the push-to-installable goal; a push still waiting longer
// than this counts as a (lower-bound) sample instead of being left out.
const pushTarget = 10 * time.Minute

type request struct {
	Thread   string    `json:"thread"`
	QueuedAt time.Time `json:"queued_at"`
	PushedAt time.Time `json:"pushed_at"`
}

func lines(path string, consume func(buildEvent)) error {
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	reader := bufio.NewReader(file)
	for {
		line, err := reader.ReadBytes('\n')
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		var event buildEvent
		if err := json.Unmarshal(line, &event); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		consume(event)
	}
}

func percentile(values []int64) *int64 {
	if len(values) == 0 {
		return nil
	}
	sort.Slice(values, func(left, right int) bool { return values[left] < values[right] })
	value := values[int(math.Ceil(float64(len(values))*0.95))-1]
	return &value
}

func run() error {
	state := flag.String("state", "", "build state directory")
	window := flag.Duration("window", 24*time.Hour, "observation window")
	repo := flag.String("repo", "", "repository for ancestry checks; required for push-to-installable")
	format := flag.String("format", "json", "json (one line) or perf-guard (a nightly perf-guard report)")
	guardLog := flag.String("disk-guard", "", "internal-disk guard log; default disk-guard.jsonl in the build lock directory")
	flag.Parse()
	if *format != "json" && *format != "perf-guard" {
		return fmt.Errorf("unknown format %q", *format)
	}
	if *state == "" || *window <= 0 {
		return fmt.Errorf("state and a positive window are required")
	}
	now := time.Now().In(time.FixedZone("UTC+8", 8*60*60))
	since := now.Add(-*window)
	requests := map[string]request{}
	files, err := filepath.Glob(filepath.Join(*state, "requests", "*.json"))
	if err != nil {
		return err
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var entry request
		if err := json.Unmarshal(data, &entry); err != nil {
			return err
		}
		requests[entry.Thread] = entry
	}
	var warm, pushReady []int64
	var successes []buildEvent
	verdicts := map[string]int{}
	var slow []map[string]any
	ready := map[string]time.Time{}
	seen := map[string]bool{}
	completed, failed, preemptions, queueSamples, peak := 0, 0, 0, 0, 0
	err = lines(filepath.Join(*state, "builds.jsonl"), func(event buildEvent) {
		if event.At.Before(since) || event.At.After(now) || !event.Desktop {
			return
		}
		if event.Event != "finish" && event.Event != "reuse" {
			return
		}
		if event.Event == "finish" && !seen[event.ID] {
			seen[event.ID] = true
			completed++
			if event.Preempted {
				preemptions++
			} else if event.Exit != 0 || event.Failure != "" {
				failed++
			}
			if event.Exit == 0 && event.Failure == "" && !event.Preempted && event.Cache == "warm" && event.Duration > 0 {
				warm = append(warm, event.Duration)
			}
			if event.Compile != nil {
				verdicts[event.Compile.Verdict]++
				if event.Duration > 5*60*1000 {
					var causes []string
					for _, cause := range event.Compile.Triggers {
						causes = append(causes, cause.SHA[:min(12, len(cause.SHA))]+" "+cause.Subject+" -> "+strings.Join(cause.Crates, ","))
					}
					slow = append(slow, map[string]any{"build_id": event.ID, "source_sha": event.SHA, "duration_ms": event.Duration, "verdict": event.Compile.Verdict, "rebuilt_units": event.Compile.RebuiltUnits, "triggers": causes})
				}
			}
		}
		if event.Preempted || event.Exit != 0 || event.Failure != "" {
			return
		}
		successes = append(successes, event)
		for _, thread := range event.Threads {
			entry, exists := requests[thread]
			if !exists || entry.PushedAt.IsZero() || event.At.Before(entry.PushedAt) || event.At.Before(entry.QueuedAt) {
				continue
			}
			if previous, exists := ready[thread]; !exists || event.At.Before(previous) {
				ready[thread] = event.At
			}
		}
	})
	if err != nil {
		return err
	}
	for thread, at := range ready {
		pushReady = append(pushReady, at.Sub(requests[thread].PushedAt).Milliseconds())
	}
	// Verified GitHub push times: each push is ready at the first successful
	// Desktop artifact, published after the push, whose source contains it.
	pushSince := since
	if data, err := os.ReadFile(filepath.Join(*state, "push-tracking-since")); err == nil {
		if tracked, err := time.Parse(time.RFC3339, strings.TrimSpace(string(data))); err == nil && tracked.After(pushSince) {
			pushSince = tracked
		}
	}
	pushes, err := readPushes(filepath.Join(*state, "pushes.jsonl"))
	if err != nil {
		return err
	}
	var perPush []int64
	pushCount, pending, pendingOver := 0, 0, 0
	oldestPending := int64(0)
	if *repo != "" {
		sort.Slice(successes, func(left, right int) bool { return successes[left].At.Before(successes[right].At) })
		contains := map[[2]string]bool{}
		ancestor := func(sha, artifact string) bool {
			if sha == artifact {
				return true
			}
			key := [2]string{sha, artifact}
			if value, ok := contains[key]; ok {
				return value
			}
			value := exec.Command("git", "-C", *repo, "merge-base", "--is-ancestor", sha, artifact).Run() == nil
			contains[key] = value
			return value
		}
		for _, entry := range pushes {
			if entry.PushedAt.Before(pushSince) || entry.PushedAt.After(now) {
				continue
			}
			pushCount++
			found := false
			for _, artifact := range successes {
				if !artifact.At.Before(entry.PushedAt) && ancestor(entry.After, artifact.SHA) {
					perPush = append(perPush, artifact.At.Sub(entry.PushedAt).Milliseconds())
					found = true
					break
				}
			}
			if !found {
				pending++
				age := now.Sub(entry.PushedAt)
				oldestPending = max(oldestPending, age.Milliseconds())
				if age >= pushTarget {
					pendingOver++
					perPush = append(perPush, age.Milliseconds())
				}
			}
		}
	}
	err = lines(filepath.Join(*state, "batch-events.jsonl"), func(event buildEvent) {
		if event.Event != "queue" || event.At.Before(since) || event.At.After(now) {
			return
		}
		queueSamples++
		if event.Waiting > peak {
			peak = event.Waiting
		}
	})
	if err != nil {
		return err
	}
	var peakValue *int
	if queueSamples > 0 {
		peakValue = &peak
	}
	missingPush := 0
	for _, entry := range requests {
		if entry.PushedAt.IsZero() {
			missingPush++
		}
	}
	var pushP95 *int64
	if *repo != "" {
		pushP95 = percentile(append([]int64(nil), perPush...))
	}
	guard, err := readDiskGuard(*state, *guardLog, since, now)
	if err != nil {
		return err
	}
	summary := map[string]any{
		"disk_guard": guard,
		"schema":     1, "at": now, "since": since, "state": *state,
		"push_to_installable_p95_ms": pushP95, "push_to_installable_samples": len(perPush),
		"pushes": pushCount, "pushes_pending": pending, "pushes_pending_over_target": pendingOver,
		"oldest_pending_push_ms": oldestPending, "push_since": pushSince,
		"push_boundary":    "GitHub main push activity timestamp to successful signed Desktop artifact publication containing it; pushes still waiting longer than 10 minutes count with their current age",
		"compile_verdicts": verdicts, "slow_builds": slow,
		"completed_builds": completed, "failed_builds": failed, "preemptions": preemptions,
		"warm_build_p95_ms": percentile(warm), "warm_build_samples": len(warm),
		// Kept for existing readers: the same per-push value when push times
		// are available, else the legacy per-request value.
		"push_to_ready_p95_ms": legacyOr(pushP95, percentile(pushReady), *repo != ""), "push_to_ready_samples": len(pushReady),
		"requests_missing_push_time": missingPush, "registered_requests": len(requests),
		"observed_waiting_peak": peakValue, "queue_samples": queueSamples,
		"continuous_queue_coverage": false, "ready_boundary": "successful signed artifact publication; excludes installation",
	}
	if *format == "json" {
		return json.NewEncoder(os.Stdout).Encode(summary)
	}
	host, _ := os.Hostname()
	metrics := map[string]any{}
	seconds := func(values []int64) []float64 {
		out := make([]float64, 0, len(values))
		for _, value := range values {
			out = append(out, float64(value)/1000)
		}
		return out
	}
	if len(warm) > 0 {
		metrics["build.warm_build_s"] = map[string]any{"unit": "s", "values": seconds(warm)}
	}
	if len(perPush) > 0 {
		metrics["build.push_to_installable_s"] = map[string]any{"unit": "s", "values": seconds(perPush)}
	}
	metrics["build.disk_guard_runs"] = map[string]any{"unit": "count", "values": []float64{float64(guard.Runs)}}
	if peakValue != nil {
		metrics["build.waiting_peak"] = map[string]any{"unit": "count", "values": []float64{float64(*peakValue)}}
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{
		"kind": "build_pipeline", "host": host, "at": now.UTC().Format(time.RFC3339),
		"boundary": "trailing window of the Jarvis main batch build log; see summary", "summary": summary, "metrics": metrics,
	})
}

func readPushes(path string) ([]push, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var pushes []push
	for _, line := range strings.Split(string(data), "\n") {
		var entry push
		if strings.TrimSpace(line) == "" || json.Unmarshal([]byte(line), &entry) != nil || len(entry.After) != 40 {
			continue
		}
		pushes = append(pushes, entry)
	}
	return pushes, nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func legacyOr(perPush, perRequest *int64, havePushes bool) *int64 {
	if havePushes {
		return perPush
	}
	return perRequest
}

// diskGuard summarizes scripts/macos-disk-guard.sh removals in the window.
type diskGuard struct {
	Log          string   `json:"log"`
	Runs         int      `json:"runs"`
	Removals     int      `json:"removals"`
	FreedKiB     int64    `json:"freed_kib"`
	MinFreeKiB   *int64   `json:"min_free_before_kib"`
	RemovedPaths []string `json:"removed_paths,omitempty"`
}

func readDiskGuard(state, path string, since, now time.Time) (diskGuard, error) {
	if path == "" {
		directory := state
		if data, err := os.ReadFile(filepath.Join(state, "lock-dir")); err == nil && strings.TrimSpace(string(data)) != "" {
			directory = strings.TrimSpace(string(data))
		}
		path = filepath.Join(directory, "disk-guard.jsonl")
	}
	guard := diskGuard{Log: path}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return guard, nil
	}
	if err != nil {
		return guard, err
	}
	runs := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		var entry struct {
			At         time.Time `json:"at"`
			Path       string    `json:"path"`
			SizeKiB    int64     `json:"size_kib"`
			FreeBefore int64     `json:"free_before_kib"`
		}
		if strings.TrimSpace(line) == "" || json.Unmarshal([]byte(line), &entry) != nil || entry.At.Before(since) || entry.At.After(now) {
			continue
		}
		runs[entry.At.String()] = true
		guard.Removals++
		guard.FreedKiB += entry.SizeKiB
		if guard.MinFreeKiB == nil || entry.FreeBefore < *guard.MinFreeKiB {
			value := entry.FreeBefore
			guard.MinFreeKiB = &value
		}
		if len(guard.RemovedPaths) < 20 {
			guard.RemovedPaths = append(guard.RemovedPaths, entry.Path)
		}
	}
	guard.Runs = len(runs)
	return guard, nil
}
