package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Budget is one guarded number: the worst sample must stay within Worst,
// and the median must not regress against recent passing runs.
type Budget struct {
	Metric string
	Worst  float64
	// Slack below which a slowdown is noise (ms, or the metric's unit).
	Slack float64
	Label string
}

// budgets are what Fennec promises. Desktop numbers are CPU time to the
// frame showing the result on the account's real data in a background
// window; board numbers are the cloud board's own time; mac numbers are
// the Mac's real path to the cloud.
var budgets = []Budget{
	{"desktop.send_to_bubble_ms", 200, 20, "Send: Enter to the message on screen"},
	{"desktop.open_channel_ms", 200, 20, "Open a channel (cached)"},
	{"desktop.switch_project_ms", 200, 20, "Switch project"},
	{"desktop.open_thread_ms", 300, 30, "Open a thread"},
	{"desktop.tab_sessions_ms", 250, 25, "Open Sessions"},
	{"desktop.tab_roadmap_ms", 250, 25, "Open Roadmap"},
	{"desktop.tab_routines_ms", 250, 25, "Open Routines"},
	{"desktop.scroll_worst_frame_ms", 50, 8, "Scroll a long channel: worst frame"},
	{"desktop.scroll_p95_frame_ms", 16.7, 3, "Scroll a long channel: 95th percentile frame"},
	{"desktop.cold_start_ms", 3000, 300, "Cold start to the first channel"},
	{"desktop.idle_animation_frames_per_s", 0.5, 0.5, "Idle: animation frames asked for per second"},
	{"desktop.idle_main_cpu_pct", 3, 1, "Idle: main-thread CPU %"},
	{"board.post_message_ms", 300, 15, "Cloud board: store a sent message"},
	{"board.wait_wakes_ms", 50, 10, "Cloud board: wake the channel's long poll"},
	{"board.channel_page_ms", 80, 10, "Cloud board: first channel page"},
	{"board.older_page_ms", 80, 10, "Cloud board: older channel page"},
	{"board.project_list_ms", 100, 10, "Cloud board: project list"},
	{"board.thread_list_ms", 150, 15, "Cloud board: thread list"},
	{"mac.send_round_trip_ms", 1000, 150, "Mac → cloud send round trip"},
	{"mac.channel_head_ms", 1000, 150, "Mac → cloud channel read"},
}

// Run is one line of history.jsonl.
type Run struct {
	At      string             `json:"at"`
	Source  string             `json:"source"`
	Passed  bool               `json:"passed"`
	Medians map[string]float64 `json:"medians"`
	Worst   map[string]float64 `json:"worst"`
	Failed  []Finding          `json:"failed,omitempty"`
	Skipped []string           `json:"skipped,omitempty"`
}

// Finding is a metric over its budget or slower than before.
type Finding struct {
	Metric   string  `json:"metric"`
	Label    string  `json:"label"`
	Kind     string  `json:"kind"` // "budget", "regression" or "missing"
	Value    float64 `json:"value_ms"`
	Limit    float64 `json:"limit_ms"`
	Baseline float64 `json:"baseline_ms,omitempty"`
	// The commits between the last run that was fine and this one.
	Since string `json:"since,omitempty"`
	Until string `json:"until,omitempty"`
}

// desktopMetrics folds the desktop suite's samples into metrics.
func desktopMetrics(report map[string]any) map[string][]float64 {
	out := map[string][]float64{}
	names := map[string]string{
		"send": "desktop.send_to_bubble_ms", "open": "desktop.open_channel_ms", "switch": "desktop.switch_project_ms",
		"thread": "desktop.open_thread_ms", "sessions": "desktop.tab_sessions_ms", "roadmap": "desktop.tab_roadmap_ms",
		"routines": "desktop.tab_routines_ms", "cold_start": "desktop.cold_start_ms",
	}
	samples, _ := report["samples"].([]any)
	for _, raw := range samples {
		s, _ := raw.(map[string]any)
		op, _ := s["operation"].(string)
		ms, _ := s["milliseconds"].(float64)
		if op == "scroll" {
			out["desktop.scroll_worst_frame_ms"] = append(out["desktop.scroll_worst_frame_ms"], ms)
			if p95, ok := s["frame_p95_ms"].(float64); ok {
				out["desktop.scroll_p95_frame_ms"] = append(out["desktop.scroll_p95_frame_ms"], p95)
			}
		} else if name, ok := names[op]; ok {
			out[name] = append(out[name], ms)
		}
	}
	if idle, ok := report["idle"].(map[string]any); ok {
		if v, ok := idle["animation_frames_per_s"].(float64); ok {
			out["desktop.idle_animation_frames_per_s"] = []float64{v}
		}
		if v, ok := idle["main_thread_cpu_pct"].(float64); ok {
			out["desktop.idle_main_cpu_pct"] = []float64{v}
		}
	}
	return out
}

func judge(args []string) error {
	fs := flag.NewFlagSet("judge", flag.ExitOnError)
	dir := fs.String("results", "", "results directory: history.jsonl, latest.json, latest.md, runs/")
	source := fs.String("source", "", "commit this run measured")
	fs.Parse(args)
	inputs := fs.Args()
	if *dir == "" || len(inputs) == 0 {
		return fmt.Errorf("usage: judge -results DIR -source SHA report.json...")
	}
	values := map[string][]float64{}
	var notes []string
	for _, path := range inputs {
		raw, err := os.ReadFile(path)
		if err != nil {
			notes = append(notes, fmt.Sprintf("%s: %v", filepath.Base(path), err))
			continue
		}
		var report map[string]any
		if err := json.Unmarshal(raw, &report); err != nil {
			notes = append(notes, fmt.Sprintf("%s: %v", filepath.Base(path), err))
			continue
		}
		if f, ok := report["failure"].(string); ok && f != "" {
			notes = append(notes, fmt.Sprintf("%s: %s", report["kind"], f))
		}
		if report["kind"] == "desktop" {
			for k, v := range desktopMetrics(report) {
				values[k] = append(values[k], v...)
			}
			continue
		}
		metrics, _ := report["metrics"].(map[string]any)
		for name, m := range metrics {
			list, _ := m.(map[string]any)["values"].([]any)
			for _, v := range list {
				if f, ok := v.(float64); ok {
					values[name] = append(values[name], f)
				}
			}
		}
	}
	history := readHistory(filepath.Join(*dir, "history.jsonl"))
	run := Run{At: time.Now().UTC().Format(time.RFC3339), Source: *source, Medians: map[string]float64{}, Worst: map[string]float64{}}
	for _, b := range budgets {
		v := values[b.Metric]
		if len(v) == 0 {
			// Mac probe needs the Mac online; it doesn't fail the run.
			if strings.HasPrefix(b.Metric, "mac.") {
				run.Skipped = append(run.Skipped, b.Metric)
			} else {
				run.Failed = append(run.Failed, Finding{Metric: b.Metric, Label: b.Label, Kind: "missing"})
			}
			continue
		}
		sort.Float64s(v)
		med, worst := median(v), v[len(v)-1]
		run.Medians[b.Metric], run.Worst[b.Metric] = med, worst
		if worst > b.Worst {
			f := Finding{Metric: b.Metric, Label: b.Label, Kind: "budget", Value: worst, Limit: b.Worst}
			f.Since, f.Until = lastGood(history, b.Metric, b, false), *source
			run.Failed = append(run.Failed, f)
			continue
		}
		// Slower than the last five fine runs by 30% and more than the slack.
		base := baseline(history, b.Metric)
		if !math.IsNaN(base) && med > base*1.3 && med-base > b.Slack {
			f := Finding{Metric: b.Metric, Label: b.Label, Kind: "regression", Value: med, Limit: base * 1.3, Baseline: base}
			f.Since, f.Until = lastGood(history, b.Metric, b, true), *source
			run.Failed = append(run.Failed, f)
		}
	}
	run.Passed = len(run.Failed) == 0
	if err := os.MkdirAll(filepath.Join(*dir, "runs"), 0755); err != nil {
		return err
	}
	line, _ := json.Marshal(run)
	f, err := os.OpenFile(filepath.Join(*dir, "history.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	f.Write(append(line, '\n'))
	f.Close()
	pretty, _ := json.MarshalIndent(map[string]any{"run": run, "notes": notes}, "", "  ")
	os.WriteFile(filepath.Join(*dir, "latest.json"), append(pretty, '\n'), 0644)
	stamp := strings.NewReplacer(":", "", "-", "").Replace(run.At)
	os.WriteFile(filepath.Join(*dir, "runs", stamp+".json"), append(pretty, '\n'), 0644)
	md := summary(run, notes)
	os.WriteFile(filepath.Join(*dir, "latest.md"), []byte(md), 0644)
	fmt.Print(md)
	if !run.Passed {
		return fmt.Errorf("%d check(s) failed", len(run.Failed))
	}
	return nil
}

func readHistory(path string) []Run {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var runs []Run
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 1<<20), 1<<22)
	for s.Scan() {
		var r Run
		if json.Unmarshal(s.Bytes(), &r) == nil {
			runs = append(runs, r)
		}
	}
	return runs
}

// baseline is the median of the metric's medians in the last five runs
// where it was within its budget and not flagged; NaN without any.
func baseline(history []Run, metric string) float64 {
	var v []float64
	for i := len(history) - 1; i >= 0 && len(v) < 5; i-- {
		r := history[i]
		m, ok := r.Medians[metric]
		if !ok || flagged(r, metric) {
			continue
		}
		v = append(v, m)
	}
	if len(v) == 0 {
		return math.NaN()
	}
	sort.Float64s(v)
	return median(v)
}

func flagged(r Run, metric string) bool {
	for _, f := range r.Failed {
		if f.Metric == metric {
			return true
		}
	}
	return false
}

// lastGood is the commit of the newest run where the metric was fine: the
// slowdown came in after it.
func lastGood(history []Run, metric string, b Budget, _ bool) string {
	for i := len(history) - 1; i >= 0; i-- {
		r := history[i]
		if _, ok := r.Medians[metric]; ok && !flagged(r, metric) && r.Worst[metric] <= b.Worst {
			return r.Source
		}
	}
	return ""
}

func summary(run Run, notes []string) string {
	var b strings.Builder
	status := "PASS"
	if !run.Passed {
		status = "FAIL"
	}
	fmt.Fprintf(&b, "# Fennec performance guard: %s\n\n%s, commit `%s`\n\n", status, run.At, short(run.Source))
	for _, f := range run.Failed {
		switch f.Kind {
		case "missing":
			fmt.Fprintf(&b, "- FAIL %s (`%s`): no samples\n", f.Label, f.Metric)
		case "budget":
			fmt.Fprintf(&b, "- FAIL %s (`%s`): worst %.1f ms > budget %.0f ms; slow since `%s`..`%s`\n", f.Label, f.Metric, f.Value, f.Limit, short(f.Since), short(f.Until))
		default:
			fmt.Fprintf(&b, "- FAIL %s (`%s`): median %.1f ms vs %.1f ms before (+%.0f%%); slow since `%s`..`%s`\n", f.Label, f.Metric, f.Value, f.Baseline, (f.Value/f.Baseline-1)*100, short(f.Since), short(f.Until))
		}
	}
	b.WriteString("\n| Check | Median | Worst | Budget |\n| --- | ---: | ---: | ---: |\n")
	for _, bd := range budgets {
		if m, ok := run.Medians[bd.Metric]; ok {
			fmt.Fprintf(&b, "| %s | %.1f | %.1f | %.1f |\n", bd.Label, m, run.Worst[bd.Metric], bd.Worst)
		}
	}
	for _, s := range run.Skipped {
		fmt.Fprintf(&b, "\nSkipped: `%s` (Mac offline)", s)
	}
	for _, n := range notes {
		fmt.Fprintf(&b, "\nNote: %s", n)
	}
	b.WriteString("\n")
	return b.String()
}

func short(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	if sha == "" {
		return "?"
	}
	return sha
}
