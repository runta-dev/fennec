package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// daemonLoadSummary compares the per-round reports scripts/perf-guard/daemon-load.sh
// wrote for two revisions (FEN-1087): the median over rounds of each window's
// daemon calls, board requests and CPU, and how soon the heads loop saw the
// send. It prints a Markdown table and saves it as OUT/summary.md.
//
//	perf-guard daemon-load-summary -out DIR -rounds N BASE_SHA SHA
func daemonLoadSummary(args []string) error {
	fs := flag.NewFlagSet("daemon-load-summary", flag.ExitOnError)
	out := fs.String("out", "", "directory with <sha8>-r<round>.json reports")
	rounds := fs.Int("rounds", 2, "rounds per revision")
	fs.Parse(args)
	if *out == "" || fs.NArg() != 2 || *rounds < 1 {
		return fmt.Errorf("usage: perf-guard daemon-load-summary -out DIR -rounds N BASE_SHA SHA")
	}
	table, err := daemonLoadTable(*out, *rounds, fs.Arg(0), fs.Arg(1))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(*out, "summary.md"), []byte(table), 0o644); err != nil {
		return err
	}
	_, err = io.WriteString(os.Stdout, table)
	return err
}

type daemonLoadWindow struct {
	DaemonCalls   float64 `json:"daemon_calls_n"`
	BoardRequests float64 `json:"board_requests_n"`
	DaemonCPU     float64 `json:"daemon_cpu_pct"`
	BoardCPU      float64 `json:"board_cpu_pct"`
}

type daemonLoadReport struct {
	Idle   daemonLoadWindow `json:"idle"`
	Send   daemonLoadWindow `json:"send"`
	SeenMS *float64         `json:"send_seen_by_heads_ms"`
}

func daemonLoadTable(out string, rounds int, a, b string) (string, error) {
	read := func(sha string) ([]daemonLoadReport, error) {
		var reports []daemonLoadReport
		for round := 1; round <= rounds; round++ {
			data, err := os.ReadFile(filepath.Join(out, fmt.Sprintf("%s-r%d.json", short(sha), round)))
			if err != nil {
				return nil, err
			}
			var report daemonLoadReport
			if err := json.Unmarshal(data, &report); err != nil {
				return nil, err
			}
			reports = append(reports, report)
		}
		return reports, nil
	}
	ra, err := read(a)
	if err != nil {
		return "", err
	}
	rb, err := read(b)
	if err != nil {
		return "", err
	}
	med := func(reports []daemonLoadReport, value func(daemonLoadReport) (float64, bool)) (float64, bool) {
		var values []float64
		for _, r := range reports {
			if v, ok := value(r); ok {
				values = append(values, v)
			}
		}
		sort.Float64s(values)
		return median(values), len(values) > 0
	}
	var lines []string
	lines = append(lines, fmt.Sprintf("| metric | %s | %s | change |", short(a), short(b)), "| --- | ---: | ---: | ---: |")
	windows := []struct {
		name string
		of   func(daemonLoadReport) daemonLoadWindow
	}{
		{"idle", func(r daemonLoadReport) daemonLoadWindow { return r.Idle }},
		{"send", func(r daemonLoadReport) daemonLoadWindow { return r.Send }},
	}
	metrics := []struct {
		label string
		of    func(daemonLoadWindow) float64
	}{
		{"daemon calls", func(w daemonLoadWindow) float64 { return w.DaemonCalls }},
		{"board requests", func(w daemonLoadWindow) float64 { return w.BoardRequests }},
		{"daemon CPU % of one core", func(w daemonLoadWindow) float64 { return w.DaemonCPU }},
		{"board CPU % of one core", func(w daemonLoadWindow) float64 { return w.BoardCPU }},
	}
	for _, window := range windows {
		for _, metric := range metrics {
			value := func(r daemonLoadReport) (float64, bool) { return metric.of(window.of(r)), true }
			va, _ := med(ra, value)
			vb, _ := med(rb, value)
			change := "n/a"
			if va != 0 {
				change = fmt.Sprintf("%+.1f%%", (vb-va)/va*100)
			}
			lines = append(lines, fmt.Sprintf("| %s: %s | %.3f | %.3f | %s |", window.name, metric.label, va, vb, change))
		}
	}
	seen := func(reports []daemonLoadReport) string {
		v, ok := med(reports, func(r daemonLoadReport) (float64, bool) {
			if r.SeenMS == nil {
				return 0, false
			}
			return *r.SeenMS, true
		})
		if !ok {
			return "n/a"
		}
		return fmt.Sprintf("%.1f", v)
	}
	lines = append(lines, fmt.Sprintf("| send seen by the heads loop, ms | %s | %s | |", seen(ra), seen(rb)))
	return strings.Join(lines, "\n") + "\n", nil
}
