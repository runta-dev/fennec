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

// Budget is one guarded metric: its p95 must stay within Limit, and its
// median must not regress by more than 20% (+ Slack) for two consecutive runs.
type Budget struct {
	Metric   string
	Category string
	Limit    float64
	// Slack below which a slowdown is noise (ms, or the metric's unit).
	Slack float64
	Unit  string
	Label string
}

var budgets = []Budget{
	// UI — Menubar
	{"menubar.popup_cold_ms", "ui_menubar", 1500, 150, "ms", "Menubar: cold WebView to interactive"},
	{"menubar.popup_open_ms", "ui_menubar", 200, 20, "ms", "Menubar: popup open to interactive"},

	// Main batch build pipeline on Jarvis (O3·KR1, FEN-829): trailing 24h of
	// the batch build log; every sample, so the judge's p95 is the KR's p95.
	// Skipped (not failed) on a day without builds or pushes.
	{"build.push_to_installable_s", "build_pipeline", 600, 60, "s", "Build: push to installable package (p95, 24h)"},
	{"build.warm_build_s", "build_pipeline", 300, 30, "s", "Build: warm-cache build (p95, 24h)"},
	{"build.waiting_peak", "build_pipeline", 3, 1, "count", "Build: peak requests waiting for a package (24h)"},
	// Jarvis internal disk under 15 GiB made the guard remove CI caches or
	// DerivedData; more than six such runs a day means caches no longer fit.
	{"build.disk_guard_runs", "build_pipeline", 6, 2, "count", "Build: Jarvis internal-disk guard cleanup runs (24h)"},

	// Cloud computer-use / browser-use (FEN-712, cloud-local isolated profile)
	{"computer_use.open_tab_ms", "computer_use", 100, 15, "ms", "Computer use: open CDP tab"},
	{"computer_use.spa_ready_ms", "computer_use", 500, 50, "ms", "Computer use: SPA readiness wait (250ms hydration)"},
	{"computer_use.snapshot_ms", "computer_use", 50, 10, "ms", "Computer use: interactive DOM snapshot"},
	{"computer_use.form_action_ms", "computer_use", 450, 50, "ms", "Computer use: resilient form fill + delayed submit"},
	{"computer_use.screenshot_ms", "computer_use", 250, 30, "ms", "Computer use: rich page JPEG screenshot"},
	{"computer_use.bg_screenshot_ms", "computer_use", 250, 30, "ms", "Computer use: background tab screenshot"},
	{"computer_use.file_transfer_ms", "computer_use", 400, 50, "ms", "Computer use: staged upload + managed download"},
	{"computer_use.desktop_rfb_ms", "computer_use", 300, 30, "ms", "Computer use: desktop RFB JPEG screenshot"},
}

// Run is one line of history.jsonl.
type Run struct {
	At          string             `json:"at"`
	Source      string             `json:"source"`
	Passed      bool               `json:"passed"`
	StatusLine  string             `json:"status_line"`
	Medians     map[string]float64 `json:"medians"`
	P95         map[string]float64 `json:"p95"`
	Worst       map[string]float64 `json:"worst"`
	Counts      map[string]int     `json:"counts,omitempty"`
	Failed      []Finding          `json:"failed,omitempty"`
	Warnings    []Finding          `json:"warnings,omitempty"`
	DataChanges []Finding          `json:"data_changes,omitempty"`
	Skipped     []string           `json:"skipped,omitempty"`
}

// Finding is a metric over its budget, missing, or slower than baseline.
type Finding struct {
	Metric   string  `json:"metric"`
	Label    string  `json:"label"`
	Kind     string  `json:"kind"` // "budget", "regression", "regression_pending", "data_change", or "missing"
	Value    float64 `json:"value_ms"`
	Limit    float64 `json:"limit_ms"`
	Baseline float64 `json:"baseline_ms,omitempty"`
	// The commits between the last run that was fine and this one.
	Since string `json:"since,omitempty"`
	Until string `json:"until,omitempty"`
	// FEN-676: matched-fixture comparison against a baseline or parent commit.
	CompareCommit string  `json:"compare_commit,omitempty"`
	CompareValue  float64 `json:"compare_value_ms,omitempty"`
}

type stringListFlag []string

func (s *stringListFlag) String() string { return strings.Join(*s, ",") }
func (s *stringListFlag) Set(v string) error {
	if v != "" {
		*s = append(*s, v)
	}
	return nil
}

func loadReports(inputs []string) (map[string][]float64, []string, []map[string]any) {
	values := map[string][]float64{}
	var notes []string
	var provenance []map[string]any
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
		prov := map[string]any{
			"file":     filepath.Base(path),
			"kind":     report["kind"],
			"host":     report["host"],
			"at":       report["at"],
			"source":   report["source"],
			"boundary": report["boundary"],
		}
		if fx, ok := report["fixture"]; ok {
			prov["fixture"] = fx
		}
		provenance = append(provenance, prov)
		if f, ok := report["failure"].(string); ok && f != "" {
			notes = append(notes, fmt.Sprintf("%s: %s", report["kind"], f))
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
	return values, notes, provenance
}

func judge(args []string) error {
	fs := flag.NewFlagSet("judge", flag.ExitOnError)
	dir := fs.String("results", "", "results directory: history.jsonl, latest.json, latest.md, runs/")
	source := fs.String("source", "", "commit this run measured")
	compareSource := fs.String("compare-source", "", "baseline/parent commit measured on the same fixture")
	var comparePaths stringListFlag
	fs.Var(&comparePaths, "compare", "matched-fixture comparison report JSON (repeatable)")
	fs.Parse(args)
	inputs := fs.Args()
	if *dir == "" || len(inputs) == 0 {
		return fmt.Errorf("usage: judge -results DIR -source SHA [-compare-source SHA -compare report.json]... report.json...")
	}
	values, notes, provenance := loadReports(inputs)
	compareValues := map[string][]float64{}
	if len(comparePaths) > 0 {
		cv, cnotes, _ := loadReports(comparePaths)
		compareValues = cv
		notes = append(notes, cnotes...)
	}
	history := readHistory(filepath.Join(*dir, "history.jsonl"))
	run := Run{
		At:      time.Now().UTC().Format(time.RFC3339),
		Source:  *source,
		Medians: map[string]float64{},
		P95:     map[string]float64{},
		Worst:   map[string]float64{},
		Counts:  map[string]int{},
	}
	for _, b := range budgets {
		v := values[b.Metric]
		if len(v) == 0 {
			if strings.HasPrefix(b.Metric, "build.") {
				run.Skipped = append(run.Skipped, b.Metric)
			} else {
				run.Failed = append(run.Failed, Finding{Metric: b.Metric, Label: b.Label, Kind: "missing"})
			}
			continue
		}
		sort.Float64s(v)
		med := median(v)
		p95 := percentile(v, 0.95)
		worst := v[len(v)-1]
		run.Medians[b.Metric] = med
		run.P95[b.Metric] = p95
		run.Worst[b.Metric] = worst
		run.Counts[b.Metric] = len(v)
		if p95 > b.Limit {
			f := Finding{Metric: b.Metric, Label: b.Label, Kind: "budget", Value: p95, Limit: b.Limit}
			f.Since, f.Until = lastGood(history, b.Metric, b), *source
			run.Failed = append(run.Failed, f)
			continue
		}
		// Slower than the last five clean runs by >20% and more than Slack.
		// Require two consecutive slow runs to avoid failing on single-run jitter.
		base := baseline(history, b.Metric)
		if !math.IsNaN(base) && med > base*1.20 && med-base > b.Slack {
			since := lastGood(history, b.Metric, b)
			if len(history) > 0 && wasSlow(history[len(history)-1], b.Metric) {
				// FEN-676: if a matched-fixture comparison against a baseline/parent
				// commit was supplied, distinguish real code regressions from data
				// growth (where the baseline commit is equally slow on today's fixture).
				if cv := compareValues[b.Metric]; len(cv) > 0 {
					sortedCmp := append([]float64(nil), cv...)
					sort.Float64s(sortedCmp)
					cmpMed := median(sortedCmp)
					cmpSha := *compareSource
					if cmpSha == "" {
						cmpSha = since
					}
					if med > cmpMed*1.20 && med-cmpMed > b.Slack {
						run.Failed = append(run.Failed, Finding{
							Metric: b.Metric, Label: b.Label, Kind: "regression",
							Value: med, Limit: base * 1.20, Baseline: base,
							Since: since, Until: *source,
							CompareCommit: cmpSha, CompareValue: cmpMed,
						})
					} else {
						run.DataChanges = append(run.DataChanges, Finding{
							Metric: b.Metric, Label: b.Label, Kind: "data_change",
							Value: med, Limit: base * 1.20, Baseline: base,
							Since: since, Until: *source,
							CompareCommit: cmpSha, CompareValue: cmpMed,
						})
					}
					continue
				}
				run.Failed = append(run.Failed, Finding{
					Metric: b.Metric, Label: b.Label, Kind: "regression",
					Value: med, Limit: base * 1.20, Baseline: base,
					Since: since, Until: *source,
				})
			} else {
				run.Warnings = append(run.Warnings, Finding{
					Metric: b.Metric, Label: b.Label, Kind: "regression_pending",
					Value: med, Limit: base * 1.20, Baseline: base,
					Since: since, Until: *source,
				})
			}
		}
	}
	run.Passed = len(run.Failed) == 0
	run.StatusLine = buildStatusLine(run)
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
	doc := map[string]any{
		"status_line": run.StatusLine,
		"run":         run,
		"provenance":  provenance,
		"notes":       notes,
	}
	pretty, _ := json.MarshalIndent(doc, "", "  ")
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

func buildStatusLine(run Run) string {
	measured := len(run.Medians)
	if run.Passed {
		return fmt.Sprintf("STATUS: PASS | commit=%s | 0 failed | %d checks", short(run.Source), measured)
	}
	names := make([]string, 0, len(run.Failed))
	for _, f := range run.Failed {
		names = append(names, f.Metric)
	}
	return fmt.Sprintf("STATUS: FAIL | commit=%s | %d failed: %s", short(run.Source), len(run.Failed), strings.Join(names, ", "))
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

// baseline is the median of the metric's medians in the last five clean runs
// (neither failed nor warned for that metric); NaN without any.
func baseline(history []Run, metric string) float64 {
	var v []float64
	for i := len(history) - 1; i >= 0 && len(v) < 5; i-- {
		r := history[i]
		m, ok := r.Medians[metric]
		if !ok || flagged(r, metric) || warned(r, metric) {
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

func warned(r Run, metric string) bool {
	for _, w := range r.Warnings {
		if w.Metric == metric {
			return true
		}
	}
	return false
}

func wasSlow(r Run, metric string) bool {
	for _, w := range r.Warnings {
		if w.Metric == metric && w.Kind == "regression_pending" {
			return true
		}
	}
	for _, f := range r.Failed {
		if f.Metric == metric && f.Kind == "regression" {
			return true
		}
	}
	return false
}

// lastGood is the commit of the newest run where the metric was clean and
// within its budget: the slowdown came in after it.
func lastGood(history []Run, metric string, b Budget) string {
	for i := len(history) - 1; i >= 0; i-- {
		r := history[i]
		if _, ok := r.Medians[metric]; !ok || flagged(r, metric) || warned(r, metric) {
			continue
		}
		val := r.P95[metric]
		if val == 0 {
			val = r.Worst[metric]
		}
		if val <= b.Limit {
			return r.Source
		}
	}
	return ""
}

func summary(run Run, notes []string) string {
	var b strings.Builder
	b.WriteString(run.StatusLine)
	b.WriteString("\n\n")
	status := "PASS"
	if !run.Passed {
		status = "FAIL"
	}
	fmt.Fprintf(&b, "# Fennec performance guard: %s\n\n%s, commit `%s`\n\n", status, run.At, short(run.Source))
	failedSet := map[string]bool{}
	for _, f := range run.Failed {
		failedSet[f.Metric] = true
		switch f.Kind {
		case "missing":
			fmt.Fprintf(&b, "- FAIL %s (`%s`): no samples\n", f.Label, f.Metric)
		case "budget":
			fmt.Fprintf(&b, "- FAIL %s (`%s`): p95 %.1f > budget %.1f; slow since `%s`..`%s`\n", f.Label, f.Metric, f.Value, f.Limit, short(f.Since), short(f.Until))
		default:
			if f.CompareCommit != "" {
				fmt.Fprintf(&b, "- FAIL %s (`%s`): median %.1f vs %.1f baseline (+%.0f%%, 2 consecutive runs; same-fixture `%s`: %.1f); slow since `%s`..`%s`\n", f.Label, f.Metric, f.Value, f.Baseline, (f.Value/f.Baseline-1)*100, short(f.CompareCommit), f.CompareValue, short(f.Since), short(f.Until))
			} else {
				fmt.Fprintf(&b, "- FAIL %s (`%s`): median %.1f vs %.1f baseline (+%.0f%%, 2 consecutive runs); slow since `%s`..`%s`\n", f.Label, f.Metric, f.Value, f.Baseline, (f.Value/f.Baseline-1)*100, short(f.Since), short(f.Until))
			}
		}
	}
	for _, w := range run.Warnings {
		fmt.Fprintf(&b, "- WARN %s (`%s`): median %.1f vs %.1f baseline (+%.0f%%, 1st slow run); since `%s`..`%s`\n", w.Label, w.Metric, w.Value, w.Baseline, (w.Value/w.Baseline-1)*100, short(w.Since), short(w.Until))
	}
	dataChangeSet := map[string]bool{}
	for _, dc := range run.DataChanges {
		dataChangeSet[dc.Metric] = true
		fmt.Fprintf(&b, "- DATA CHANGE %s (`%s`): median %.1f vs %.1f historical baseline (+%.0f%%), but `%s` on the same fixture measured %.1f (data change, not code regression)\n", dc.Label, dc.Metric, dc.Value, dc.Baseline, (dc.Value/dc.Baseline-1)*100, short(dc.CompareCommit), dc.CompareValue)
	}
	b.WriteString("\n| Check | Category | Median | p95 | Worst | Budget | Status |\n| --- | --- | ---: | ---: | ---: | ---: | --- |\n")
	for _, bd := range budgets {
		if m, ok := run.Medians[bd.Metric]; ok {
			st := "PASS"
			if failedSet[bd.Metric] {
				st = "FAIL"
			} else if warned(run, bd.Metric) {
				st = "WARN"
			} else if dataChangeSet[bd.Metric] {
				st = "DATA CHANGE"
			}
			fmt.Fprintf(&b, "| %s | %s | %.1f | %.1f | %.1f | %.1f | %s |\n", bd.Label, bd.Category, m, run.P95[bd.Metric], run.Worst[bd.Metric], bd.Limit, st)
		}
	}
	if len(run.Skipped) > 0 {
		fmt.Fprintf(&b, "\nSkipped (no build samples): `%s`", strings.Join(run.Skipped, "`, `"))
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
