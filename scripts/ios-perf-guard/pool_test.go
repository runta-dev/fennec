package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPoolMergesRoundsPerMetric(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("launch-release-1.json", `{"metrics":{"cold_ms":{"values":[100,300]},"warm_ms":{"values":[5]}}}`)
	write("launch-release-2.json", `{"metrics":{"cold_ms":{"values":[200,400]}}}`)
	write("other.json", `{"metrics":{"cold_ms":{"values":[9999]}}}`)
	pooled, err := poolReports(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := pooled["cold_ms"], (pooledMetric{N: 4, Median: 250, P95: 400, Worst: 400}); got != want {
		t.Errorf("cold_ms = %+v, want %+v", got, want)
	}
	if got, want := pooled["warm_ms"], (pooledMetric{N: 1, Median: 5, P95: 5, Worst: 5}); got != want {
		t.Errorf("warm_ms = %+v, want %+v", got, want)
	}
}
