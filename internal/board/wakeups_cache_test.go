package board

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWakeupsPaginatesActivitiesWithoutScanningLogsWhenNoHeatmap(t *testing.T) {
	s := Store{Home: t.TempDir(), Role: "cloud"}
	p, err := s.CreateProject(Project{Name: "Wakeups Fast"})
	if err != nil {
		t.Fatal(err)
	}
	mainDir := s.MainDir(p.ID)
	now := time.Now().UTC().Truncate(time.Second)

	for i := 0; i < 6; i++ {
		if _, err := AddActivity(mainDir, ActivityEntry{
			At:      now.Add(-time.Duration(i+1) * time.Hour),
			Summary: fmt.Sprintf("Activity %d", i),
			Kind:    WakeKindUpdate,
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Make owner-wakes.jsonl, owner-usage.jsonl, and channel.json unreadable
	// directories or invalid JSON to prove includeHeatmap=false skips them.
	if err := os.WriteFile(WakeFile(mainDir), []byte("not-valid-json\n"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(WakeFile(mainDir), 0o600) })
	usagePath := filepath.Join(mainDir, "owner-usage.jsonl")
	if err := os.WriteFile(usagePath, []byte("not-valid-json\n"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(usagePath, 0o600) })

	page1, err := s.Wakeups(p.ID, 0, time.Time{}, 2, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(page1.Events) != 2 || !page1.HasMore || page1.NextBefore == "" {
		t.Fatalf("unexpected page1: %+v", page1)
	}
	if page1.Events[0].Summary != "Activity 0" || page1.Events[1].Summary != "Activity 1" {
		t.Fatalf("wrong order: %+v", page1.Events)
	}

	var beforeNS int64
	_, _ = fmt.Sscanf(page1.NextBefore, "%d", &beforeNS)
	page2, err := s.Wakeups(p.ID, 0, time.Unix(0, beforeNS).UTC(), 2, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(page2.Events) != 2 || !page2.HasMore || page2.Events[0].Summary != "Activity 2" {
		t.Fatalf("unexpected page2: %+v", page2)
	}
}

func TestWakeupsSkipsLegacyUsageOnceWakeLogCoversStartUTC(t *testing.T) {
	s := Store{Home: t.TempDir(), Role: "cloud"}
	p, err := s.CreateProject(Project{Name: "Legacy Skip"})
	if err != nil {
		t.Fatal(err)
	}
	mainDir := s.MainDir(p.ID)
	now := time.Now().UTC().Truncate(time.Second)

	// Write a legacy usage wake 5 days ago.
	usageLine, _ := json.Marshal(map[string]any{
		"at":         now.Add(-5 * 24 * time.Hour),
		"wake_types": []string{"human"},
	})
	usagePath := filepath.Join(mainDir, "owner-usage.jsonl")
	if err := os.MkdirAll(mainDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(usagePath, append(usageLine, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}

	// Only 1 recent wake in owner-wakes.jsonl (does NOT cover 30 days ago) -> legacy IS backfilled.
	if err := AppendWake(mainDir, WakeRecord{ID: "w-recent", At: now.Add(-1 * time.Hour), Summary: "Recent"}); err != nil {
		t.Fatal(err)
	}
	resp, err := s.Wakeups(p.ID, 0, time.Time{}, 50, true)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Total != 2 {
		t.Fatalf("expected legacy backfill when wake log does not cover startUTC; got total=%d", resp.Total)
	}

	// Now prepend a wake older than 30 days so owner-wakes.jsonl covers startUTC -> legacy is skipped.
	oldRec, _ := json.Marshal(WakeRecord{ID: "w-old", At: now.Add(-35 * 24 * time.Hour), Summary: "Old"})
	recentRec, _ := json.Marshal(WakeRecord{ID: "w-recent", At: now.Add(-1 * time.Hour), Summary: "Recent"})
	if err := os.WriteFile(WakeFile(mainDir), append(append(oldRec, '\n'), append(recentRec, '\n')...), 0o600); err != nil {
		t.Fatal(err)
	}
	resp2, err := s.Wakeups(p.ID, 0, time.Time{}, 50, true)
	if err != nil {
		t.Fatal(err)
	}
	if resp2.Total != 1 {
		t.Fatalf("expected legacy usage to be skipped once wake log covers startUTC; got total=%d", resp2.Total)
	}
}

func TestWakeupsCacheInvalidatesOnAppendAndActivityMutation(t *testing.T) {
	s := Store{Home: t.TempDir(), Role: "cloud"}
	p, err := s.CreateProject(Project{Name: "Cache Invalidation"})
	if err != nil {
		t.Fatal(err)
	}
	mainDir := s.MainDir(p.ID)
	now := time.Now().UTC().Truncate(time.Second)

	if err := AppendWake(mainDir, WakeRecord{ID: "w-1", At: now.Add(-2 * time.Hour), Summary: "First"}); err != nil {
		t.Fatal(err)
	}
	r1, err := s.Wakeups(p.ID, 0, time.Time{}, 50, true)
	if err != nil || r1.Total != 1 {
		t.Fatalf("r1: total=%d err=%v", r1.Total, err)
	}

	if err := AppendWake(mainDir, WakeRecord{ID: "w-2", At: now.Add(-1 * time.Hour), Summary: "Second"}); err != nil {
		t.Fatal(err)
	}
	r2, err := s.Wakeups(p.ID, 0, time.Time{}, 50, true)
	if err != nil || r2.Total != 2 {
		t.Fatalf("cache did not invalidate after AppendWake: total=%d err=%v", r2.Total, err)
	}

	act, err := AddActivity(mainDir, ActivityEntry{At: now.Add(-30 * time.Minute), Summary: "Act 1"})
	if err != nil {
		t.Fatal(err)
	}
	r3, err := s.Wakeups(p.ID, 0, time.Time{}, 50, false)
	if err != nil || len(r3.Events) != 1 || r3.Events[0].Summary != "Act 1" {
		t.Fatalf("activity cache miss after AddActivity: %+v %v", r3.Events, err)
	}

	if _, err := EditActivity(mainDir, act.ID, "Act 1 Edited", "", "", false, false, nil, nil, false, nil, false); err != nil {
		t.Fatal(err)
	}
	r4, err := s.Wakeups(p.ID, 0, time.Time{}, 50, false)
	if err != nil || len(r4.Events) != 1 || r4.Events[0].Summary != "Act 1 Edited" {
		t.Fatalf("activity cache stale after EditActivity: %+v %v", r4.Events, err)
	}

	if err := RemoveActivity(mainDir, act.ID); err != nil {
		t.Fatal(err)
	}
	r5, err := s.Wakeups(p.ID, 0, time.Time{}, 50, false)
	if err != nil || len(r5.Events) != 2 {
		t.Fatalf("expected fallback to wake records after RemoveActivity, got %d events (%v)", len(r5.Events), err)
	}
}

func TestScanJSONLFromTailMatchesFullScan(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lines.jsonl")
	want := []string{
		"line-0",
		strings.Repeat("long-", 25),
		"line-2",
		"",
		"line-4-no-trailing-newline",
	}
	content := strings.Join(want, "\n")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, chunkSize := range []int{1, 2, 7, 16, 64, 4096} {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		info, _ := f.Stat()
		var got []string
		scanJSONLFromTail(f, info.Size(), chunkSize, func(lines [][]byte) bool {
			for i := len(lines) - 1; i >= 0; i-- {
				if len(lines[i]) > 0 {
					got = append(got, string(lines[i]))
				}
			}
			return false
		})
		f.Close()
		var wantNonEmpty []string
		for i := len(want) - 1; i >= 0; i-- {
			if want[i] != "" {
				wantNonEmpty = append(wantNonEmpty, want[i])
			}
		}
		if len(got) != len(wantNonEmpty) {
			t.Fatalf("chunkSize=%d: got %v, want %v", chunkSize, got, wantNonEmpty)
		}
		for i := range got {
			if got[i] != wantNonEmpty[i] {
				t.Fatalf("chunkSize=%d idx=%d: got %q, want %q", chunkSize, i, got[i], wantNonEmpty[i])
			}
		}
	}
}

func TestWakeupsTailScanLargeFileMatchesExpectedWindow(t *testing.T) {
	s := Store{Home: t.TempDir(), Role: "cloud"}
	p, err := s.CreateProject(Project{Name: "Large Log"})
	if err != nil {
		t.Fatal(err)
	}
	mainDir := s.MainDir(p.ID)
	if err := os.MkdirAll(mainDir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	var b strings.Builder
	wantIn30d := 0
	// Write 4,000 chronological records across 180 days (~1 MB, well above 256 KB).
	startLocal := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -29)
	for i := 4000; i >= 1; i-- {
		at := now.Add(-time.Duration(i) * time.Hour)
		if !at.Before(startLocal) {
			wantIn30d++
		}
		rec := WakeRecord{
			ID:      fmt.Sprintf("w-%d", i),
			At:      at,
			Causes:  []string{WakeCauseScheduled},
			Summary: fmt.Sprintf("Owner wake summary #%d %s", i, strings.Repeat("detail ", 20)),
		}
		data, _ := json.Marshal(rec)
		b.Write(data)
		b.WriteByte('\n')
	}
	if b.Len() <= wakeTailScanThreshold {
		t.Fatalf("fixture too small (%d bytes)", b.Len())
	}
	if err := os.WriteFile(WakeFile(mainDir), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	resp, err := s.Wakeups(p.ID, 0, time.Time{}, 50, true)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Total != wantIn30d {
		t.Fatalf("tail-scan total=%d, want %d", resp.Total, wantIn30d)
	}
}

func seedWakeupsBenchStore(b *testing.B, withActivities bool) (Store, string) {
	b.Helper()
	s := Store{Home: b.TempDir(), Role: "cloud"}
	p, err := s.CreateProject(Project{Name: "Bench Wakeups"})
	if err != nil {
		b.Fatal(err)
	}
	mainDir := s.MainDir(p.ID)
	if err := os.MkdirAll(mainDir, 0o700); err != nil {
		b.Fatal(err)
	}
	// Seed channel.json with 200 messages (~200 KB) to match real active projects.
	for i := 0; i < 200; i++ {
		if _, err := s.PostMain(p.ID, "", fmt.Sprintf("Channel message %d %s", i, strings.Repeat("body text ", 60)), i%2 == 1); err != nil {
			b.Fatal(err)
		}
	}
	now := time.Now().UTC().Truncate(time.Second)
	var wakeBuf strings.Builder
	// 10,000 chronological wakes across ~180 days (~2.5 MB).
	for i := 10000; i >= 1; i-- {
		at := now.Add(-time.Duration(i) * 26 * time.Minute)
		rec := WakeRecord{
			ID:      fmt.Sprintf("w-%d", i),
			At:      at,
			Causes:  []string{WakeCauseMonitor},
			Summary: fmt.Sprintf("Checked project wake #%d %s", i, strings.Repeat("context ", 18)),
		}
		data, _ := json.Marshal(rec)
		wakeBuf.Write(data)
		wakeBuf.WriteByte('\n')
	}
	if err := os.WriteFile(WakeFile(mainDir), []byte(wakeBuf.String()), 0o600); err != nil {
		b.Fatal(err)
	}
	// Legacy owner-usage.jsonl with 5,000 lines (~1.2 MB).
	var usageBuf strings.Builder
	for i := 5000; i >= 1; i-- {
		at := now.Add(-time.Duration(i) * 40 * time.Minute)
		line, _ := json.Marshal(map[string]any{
			"at":          at,
			"wake_types":  []string{"routine"},
			"message_ids": []int{1, 2},
			"usage":       map[string]int{"input": 1000, "output": 200},
		})
		usageBuf.Write(line)
		usageBuf.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(mainDir, "owner-usage.jsonl"), []byte(usageBuf.String()), 0o600); err != nil {
		b.Fatal(err)
	}
	if withActivities {
		for i := 0; i < 120; i++ {
			if _, err := AddActivity(mainDir, ActivityEntry{
				At:      now.Add(-time.Duration(i+1) * time.Hour),
				Summary: fmt.Sprintf("Owner activity entry #%d", i),
				Kind:    WakeKindUpdate,
			}); err != nil {
				b.Fatal(err)
			}
		}
	}
	return s, p.ID
}

func BenchmarkWakeupsHeatmapCached(b *testing.B) {
	s, project := seedWakeupsBenchStore(b, true)
	if _, err := s.Wakeups(project, -480, time.Time{}, 50, true); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.Wakeups(project, -480, time.Time{}, 50, true); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWakeupsPaginateActivitiesNoHeatmap(b *testing.B) {
	s, project := seedWakeupsBenchStore(b, true)
	before := time.Now().UTC().Add(-20 * time.Hour)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.Wakeups(project, -480, before, 50, false); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWakeupsColdLargeLog(b *testing.B) {
	s, project := seedWakeupsBenchStore(b, false)
	mainDir := s.MainDir(project)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		wakeupsCache.Delete(mainDir)
		if _, err := s.Wakeups(project, -480, time.Time{}, 50, true); err != nil {
			b.Fatal(err)
		}
	}
}
