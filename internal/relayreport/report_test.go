package relayreport

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCopiedLogsPreserveSameTimestampRecordMultiplicity(t *testing.T) {
	directory := t.TempDir()
	line := "2026/12/03 12:00:00.123456 device relay retry: phase=bridge_wait error=EOF\n"
	for _, name := range []string{"mac.log", "mac-copy.log"} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(line+line), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var output bytes.Buffer
	if err := Command([]string{"--mac-log", filepath.Join(directory, "mac*.log"), "--device", "device", "--end", "2026-12-04T01:35:00+08:00"}, &output); err != nil {
		t.Fatal(err)
	}
	var result report
	if err := json.Unmarshal(output.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Legacy["bridge_failures"] != 2 {
		t.Fatalf("lost repeated workers or doubled copied logs: %+v", result.Legacy)
	}
}

func fixtureReport(start time.Time, duration time.Duration) report {
	return report{Start: start, End: start.Add(duration), Reasons: map[string]int{}, Outages: []outage{}}
}

func TestLegacyOnlyIsUnknownNotZero(t *testing.T) {
	result := fixtureReport(time.Now(), 24*time.Hour)
	analyze(&result, nil, nil)
	if result.Online != nil || result.Complete || result.Unobserved != 86400 {
		t.Fatalf("missing observations fabricated zero: %+v", result)
	}
}

func TestFailureEpisodeCountsOnceAndUsesConfirmedRecovery(t *testing.T) {
	start := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	online := true
	entries := []sample{}
	for index := range 7 {
		at := start.Add(time.Duration(index) * 10 * time.Second)
		entries = append(entries, sample{Started: at.Add(-time.Second), Finished: at, Healthy: index == 0 || index >= 5, NetworkOnline: &online, Reason: "eof"})
	}
	result := fixtureReport(start, time.Minute)
	analyze(&result, entries, []powerEvent{{At: start.Add(-time.Hour)}})
	if result.Online == nil || *result.Online != 1 || len(result.Outages) != 1 || result.Outages[0].Duration == nil || *result.Outages[0].Duration != 40 {
		t.Fatalf("wrong episode accounting: %+v", result)
	}
}

func TestSleepAndMissingPowerEvidenceAreNotOnline(t *testing.T) {
	start := time.Now()
	online := true
	entries := []sample{
		{Started: start, Finished: start, Healthy: true, NetworkOnline: &online},
		{Started: start.Add(time.Second), Finished: start.Add(10 * time.Second), NetworkOnline: &online, Reason: "eof"},
		{Started: start.Add(19 * time.Second), Finished: start.Add(20 * time.Second), Healthy: true, NetworkOnline: &online},
	}
	result := fixtureReport(start, 20*time.Second)
	analyze(&result, entries, []powerEvent{{At: start.Add(time.Second), Asleep: true}, {At: start.Add(15 * time.Second)}})
	if result.ObservedOffline != 1 || result.ObservedOnline != 0 {
		t.Fatalf("sleep misclassified: %+v", result)
	}
	result = fixtureReport(start, 20*time.Second)
	analyze(&result, entries, nil)
	if result.Online != nil || result.ObservedUnknown != 1 {
		t.Fatalf("missing power evidence hidden: %+v", result)
	}
}

func TestGapDoesNotInventRecoveryDurationOrZero(t *testing.T) {
	start := time.Now()
	online := true
	entries := []sample{
		{Started: start, Finished: start, Healthy: true, NetworkOnline: &online},
		{Started: start.Add(time.Second), Finished: start.Add(10 * time.Second), NetworkOnline: &online, Reason: "eof"},
		{Started: start.Add(10 * time.Minute), Finished: start.Add(10 * time.Minute), Healthy: true, NetworkOnline: &online},
	}
	result := fixtureReport(start, 10*time.Minute)
	analyze(&result, entries, []powerEvent{{At: start.Add(-time.Hour)}})
	if result.Online != nil || result.Complete || len(result.Outages) != 1 || result.Outages[0].Duration != nil || !result.Outages[0].Censored {
		t.Fatalf("gap treated as observed recovery: %+v", result)
	}
}

func TestRecoveryAcrossWindowBoundaryIsCounted(t *testing.T) {
	start := time.Now()
	online := true
	entries := []sample{
		{Finished: start.Add(-20 * time.Second), Healthy: true, NetworkOnline: &online},
		{Finished: start.Add(-10 * time.Second), NetworkOnline: &online, Reason: "eof"},
		{Finished: start.Add(10 * time.Second), Healthy: true, NetworkOnline: &online},
	}
	result := fixtureReport(start, 10*time.Second)
	analyze(&result, entries, []powerEvent{{At: start.Add(-time.Hour)}})
	if result.ObservedOnline != 1 {
		t.Fatalf("recovery crossing midnight was lost: %+v", result)
	}
}
