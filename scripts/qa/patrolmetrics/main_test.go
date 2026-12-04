package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sample(now time.Time) record {
	return record{Schema: 1, Thread: "FEN-1", CompletedAt: now.In(singapore), TimeBasis: "observed", Scene: sceneIDs[0], Version: "0.5.35", Result: "pass", Evidence: "live", Source: "test report", Findings: []finding{}}
}

func TestWindowsAndCoverage(t *testing.T) {
	now := time.Date(2026, 12, 4, 15, 0, 0, 0, singapore)
	pass := sample(now.Add(-time.Hour))
	fail := sample(now.Add(-2 * time.Hour))
	fail.Result = "fail"
	blocked := sample(now.Add(-3 * time.Hour))
	blocked.Result, blocked.Scene = "blocked", sceneIDs[1]
	boundary := sample(now.Add(-24 * time.Hour))
	future := sample(now.Add(time.Second))
	result := summarize([]record{pass, fail, blocked, boundary, future}, now, 24*time.Hour)
	if result.Pass != 1 || result.Fail != 1 || result.Blocked != 1 || result.PassRate == nil || *result.PassRate != .5 || result.CoveredScenes != 1 || result.RecordedScenes != 2 {
		t.Fatalf("unexpected window: %+v", result)
	}
	if result := summarize([]record{blocked}, now, 24*time.Hour); result.Status != "no_data" || result.PassRate != nil || result.Blocked != 1 {
		t.Fatalf("blocked-only window must not be zero percent: %+v", result)
	}
	if result := summarize([]record{boundary}, now, 7*24*time.Hour); result.Pass != 1 {
		t.Fatalf("7-day window lost yesterday: %+v", result)
	}
}

func TestAppendRetryConflictAndCorruption(t *testing.T) {
	now := time.Now().In(singapore).Truncate(time.Second)
	path := filepath.Join(t.TempDir(), "results.jsonl")
	entry := sample(now)
	if appended, err := appendRecord(path, entry, now); err != nil || !appended {
		t.Fatalf("append: %v %v", appended, err)
	}
	if appended, err := appendRecord(path, entry, now); err != nil || appended {
		t.Fatalf("retry: %v %v", appended, err)
	}
	entry.Version = "different"
	if _, err := appendRecord(path, entry, now); err == nil {
		t.Fatal("accepted conflicting retry")
	}
	if err := os.WriteFile(path, []byte("{broken\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"rate", path}, nil, &bytes.Buffer{}, now); err == nil {
		t.Fatal("corruption became a rate")
	}
}

func TestMissingLedgerIsReadOnlyAndInvalidEvidenceRejected(t *testing.T) {
	now := time.Now().In(singapore).Truncate(time.Second)
	path := filepath.Join(t.TempDir(), "missing", "results.jsonl")
	var output bytes.Buffer
	if err := run([]string{"rate", path}, nil, &output, now); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), `"status":"no_data"`) || !strings.Contains(output.String(), `"pass_rate":null`) {
		t.Fatal(output.String())
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("rate created files")
	}
	entry := sample(now)
	entry.Evidence = "fixture"
	raw, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decode(raw, now); err == nil {
		t.Fatal("fixture became a pass")
	}
	entry.Result = "blocked"
	if err := entry.validate(now); err == nil {
		t.Fatal("accepted blocker without reason")
	}
}
