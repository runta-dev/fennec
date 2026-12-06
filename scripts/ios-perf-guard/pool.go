package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

type pooledMetric struct {
	N      int     `json:"n"`
	Median float64 `json:"median"`
	P95    float64 `json:"p95"`
	Worst  float64 `json:"worst"`
}

// pool prints every metric's samples from DIR/launch-*-*.json pooled across
// rounds: count, median, p95 and worst (launch-rounds.sh, FEN-1093).
func pool(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: ios-perf-guard pool DIR")
	}
	pooled, err := poolReports(args[0])
	if err != nil {
		return err
	}
	return writePooled(os.Stdout, pooled)
}

func poolReports(dir string) (map[string]pooledMetric, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "launch-*-*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	samples := map[string][]float64{}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var report struct {
			Metrics map[string]struct {
				Values []float64 `json:"values"`
			} `json:"metrics"`
		}
		if err := json.Unmarshal(data, &report); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		for name, metric := range report.Metrics {
			samples[name] = append(samples[name], metric.Values...)
		}
	}
	pooled := map[string]pooledMetric{}
	for name, values := range samples {
		if len(values) == 0 {
			continue
		}
		sort.Float64s(values)
		pooled[name] = pooledMetric{
			N:      len(values),
			Median: round2(median(values)),
			P95:    round2(percentile(values, 0.95)),
			Worst:  round2(values[len(values)-1]),
		}
	}
	return pooled, nil
}

func writePooled(w io.Writer, pooled map[string]pooledMetric) error {
	data, err := json.MarshalIndent(pooled, "", " ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(data))
	return err
}
