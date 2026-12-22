package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"time"
)

func writeMetrics(out, kind, source, host string, samples map[string][]float64, extra map[string]any) error {
	metrics := map[string]any{}
	for name, values := range samples {
		sort.Float64s(values)
		med := median(values)
		p95 := percentile(values, 0.95)
		worst := values[len(values)-1]
		metrics[name] = map[string]any{"n": len(values), "median": med, "p95": p95, "worst": worst, "values": values}
		fmt.Printf("%s median %.1f p95 %.1f worst %.1f (n=%d)\n", name, med, p95, worst, len(values))
	}
	report := map[string]any{"kind": kind, "source": source, "host": host, "at": time.Now().UTC().Format(time.RFC3339), "metrics": metrics}
	for k, v := range extra {
		report[k] = v
	}
	raw, _ := json.MarshalIndent(report, "", "  ")
	return os.WriteFile(out, append(raw, '\n'), 0600)
}

func median(sorted []float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	return (sorted[(len(sorted)-1)/2] + sorted[len(sorted)/2]) / 2
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil(float64(len(sorted))*p)) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}
