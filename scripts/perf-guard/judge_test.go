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
		"board.post_message_ms":  {post, post, post, post, post},
		"board.wait_wakes_ms":    {1, 1, 1},
		"board.channel_page_ms":  {1, 1, 1},
		"board.older_page_ms":    {1, 1, 1},
		"board.project_list_ms":  {1, 1, 1},
		"board.thread_list_ms":   {1, 1, 1},
		"board.thread_detail_ms": {1, 1, 1},
		"board.mark_done_ms":     {1, 1, 1},
		"board.routines_ms":      {1, 1, 1},
		"board.roadmap_ms":       {1, 1, 1},
	}
}

func latest(t *testing.T, dir string) (string, Run) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "latest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		StatusLine string `json:"status_line"`
		Run        Run    `json:"run"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.StatusLine, doc.Run
}

// A single >20% median slowdown records a warning without failing; two
// consecutive slow runs fail with Kind="regression" and the commit range.
// Offline Mac metrics are skipped without failing.
func TestJudgeRequiresTwoConsecutiveRegressions(t *testing.T) {
	dir := t.TempDir()
	results := filepath.Join(dir, "results")
	for i, sha := range []string{"aaaaaaaa1", "bbbbbbbb2", "cccccccc3"} {
		judge([]string{"-results", results, "-source", sha, writeReport(t, dir, "b.json", boardOK(20+float64(i)))})
	}
	// First slow run (>20% over 21ms and >15ms slack): warning only for board.post_message_ms.
	judge([]string{"-results", results, "-source", "dddddddd4", writeReport(t, dir, "b.json", boardOK(45))})
	_, run1 := latest(t, results)
	for _, f := range run1.Failed {
		if f.Metric == "board.post_message_ms" {
			t.Fatalf("first slow run should warn, not fail: %+v", f)
		}
	}
	var warned bool
	for _, w := range run1.Warnings {
		if w.Metric == "board.post_message_ms" && w.Kind == "regression_pending" {
			warned = true
		}
	}
	if !warned {
		t.Fatalf("expected regression_pending warning on first slow run, got %+v", run1.Warnings)
	}

	// Second consecutive slow run: must fail as regression with since=cccccccc3..eeeeeeee5.
	if err := judge([]string{"-results", results, "-source", "eeeeeeee5", writeReport(t, dir, "b.json", boardOK(48))}); err == nil {
		t.Fatal("second consecutive slow run passed")
	}
	statusLine, run2 := latest(t, results)
	var found *Finding
	for i, f := range run2.Failed {
		if f.Metric == "board.post_message_ms" {
			found = &run2.Failed[i]
		}
	}
	if found == nil || found.Kind != "regression" || found.Since != "cccccccc3" || found.Until != "eeeeeeee5" || found.Baseline != 21 {
		t.Fatalf("post finding %+v", found)
	}
	if !strings.HasPrefix(statusLine, "STATUS: FAIL | commit=eeeeeeee |") || !strings.Contains(statusLine, "board.post_message_ms") {
		t.Fatalf("unexpected status line: %s", statusLine)
	}
	for _, f := range run2.Failed {
		if strings.HasPrefix(f.Metric, "mac.") {
			t.Fatalf("offline Mac failed the run: %+v", f)
		}
	}
	if len(run2.Skipped) == 0 {
		t.Fatalf("expected skipped mac.* metrics when offline")
	}
	md, _ := os.ReadFile(filepath.Join(results, "latest.md"))
	if !strings.HasPrefix(string(md), "STATUS: FAIL | commit=eeeeeeee |") || !strings.Contains(string(md), "slow since `cccccccc`..`eeeeeeee`") {
		t.Fatalf("summary:\n%s", md)
	}
	// Recovery: the regressed runs are not used as baseline, so the next normal
	// run clears the board failure.
	judge([]string{"-results", results, "-source", "ffffffff6", writeReport(t, dir, "b.json", boardOK(22))})
	_, run3 := latest(t, results)
	for _, f := range run3.Failed {
		if strings.HasPrefix(f.Metric, "board.") {
			t.Fatalf("board check still failing after recovery: %+v", f)
		}
	}
}
