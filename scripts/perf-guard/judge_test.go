package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeReport(t *testing.T, dir, name string, metrics map[string][]float64) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := writeMetrics(path, "board", "", "test", metrics, nil); err != nil {
		t.Fatal(err)
	}
	return path
}

func boardOK(post float64) map[string][]float64 {
	return map[string][]float64{
		"board.post_message_ms": {post, post, post}, "board.wait_wakes_ms": {1}, "board.channel_page_ms": {1},
		"board.older_page_ms": {1}, "board.project_list_ms": {1}, "board.thread_list_ms": {1},
	}
}

func latest(t *testing.T, dir string) Run {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "latest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct{ Run Run }
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Run
}

// A slower median than the recent good runs fails and names the commits
// in between; a missing Desktop report fails as missing, and an offline
// Mac only skips its checks.
func TestJudgeFlagsRegressionsWithTheirCommitRange(t *testing.T) {
	dir := t.TempDir()
	results := filepath.Join(dir, "results")
	for i, sha := range []string{"aaaaaaaa1", "bbbbbbbb2", "cccccccc3"} {
		judge([]string{"-results", results, "-source", sha, writeReport(t, dir, "b.json", boardOK(20+float64(i)))})
	}
	if err := judge([]string{"-results", results, "-source", "dddddddd4", writeReport(t, dir, "b.json", boardOK(60))}); err == nil {
		t.Fatal("a 3x slower post passed")
	}
	run := latest(t, results)
	var found *Finding
	for i, f := range run.Failed {
		if f.Metric == "board.post_message_ms" {
			found = &run.Failed[i]
		}
	}
	if found == nil || found.Kind != "regression" || found.Since != "cccccccc3" || found.Until != "dddddddd4" || found.Baseline != 21 {
		t.Fatalf("post finding %+v", found)
	}
	for _, f := range run.Failed {
		if strings.HasPrefix(f.Metric, "mac.") {
			t.Fatalf("offline Mac failed the run: %+v", f)
		}
	}
	if len(run.Skipped) != 2 {
		t.Fatalf("skipped %v", run.Skipped)
	}
	md, _ := os.ReadFile(filepath.Join(results, "latest.md"))
	if !strings.HasPrefix(string(md), "# Fennec performance guard: FAIL") || !strings.Contains(string(md), "slow since `cccccccc`..`dddddddd`") {
		t.Fatalf("summary:\n%s", md)
	}
	// The regressed run is not a baseline: the next normal run passes the
	// board checks again.
	judge([]string{"-results", results, "-source", "eeeeeeee5", writeReport(t, dir, "b.json", boardOK(22))})
	for _, f := range latest(t, results).Failed {
		if strings.HasPrefix(f.Metric, "board.") {
			t.Fatalf("board check still failing: %+v", f)
		}
	}
}
