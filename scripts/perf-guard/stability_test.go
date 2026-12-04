package main

import (
	"strings"
	"testing"
	"time"
)

func TestAnalyzeStabilityLogsExcludesPlannedRestartsAndMeasuresOutages(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	from := time.Date(2026, 12, 3, 0, 0, 0, 0, loc)
	to := time.Date(2026, 12, 3, 17, 0, 0, 0, loc)

	logData := strings.Join([]string{
		// Planned restart / dev-build install: excluded from unexpected offline count.
		`2026/12/03 15:21:04.424597 board sync failing: sync: Connecting to the cloud computer (Post "http://board.fennec/v1/sync": context canceled)`,
		`2026/12/03 15:21:04.651512 fennec daemon starting: pid=62110`,
		`2026/12/03 15:21:06.657821 board sync failing: channel ready=false authorized=true`,
		`2026/12/03 15:21:34.255446 board sync recovered after 28s`,
		// Short unexpected timeout (10s).
		`2026/12/03 15:40:00.000000 board sync failing: sync: Connecting to the cloud computer (Post "http://board.fennec/v1/sync": context deadline exceeded)`,
		`2026/12/03 15:40:10.000000 board sync recovered after 10s`,
		// Long stuck episode that required a restart (213s): NOT excluded because api.runta.com failed.
		`2026/12/03 16:10:56.446020 board sync failing: sync: Connecting to the cloud computer (Post "http://board.fennec/v1/sync": EOF)`,
		`2026/12/03 16:10:57.311461 board sync failing: transport: Get "https://api.runta.com/v2/ssh-keys": context canceled`,
		`2026/12/03 16:14:16.351514 fennec daemon starting: pid=89436`,
		`2026/12/03 16:14:18.357868 board sync failing: channel ready=false authorized=true`,
		`2026/12/03 16:14:29.761113 board sync recovered after 11s`,
	}, "\n")

	got := analyzeStabilityLogs(strings.NewReader(logData), from, to, loc)
	if got.TotalEpisodes != 3 {
		t.Fatalf("TotalEpisodes=%d, want 3", got.TotalEpisodes)
	}
	if got.RestartEpisodes != 1 {
		t.Fatalf("RestartEpisodes=%d, want 1", got.RestartEpisodes)
	}
	if got.UnexpectedEpisodes != 2 {
		t.Fatalf("UnexpectedEpisodes=%d, want 2", got.UnexpectedEpisodes)
	}
	if got.MaxDurationS != 213 {
		t.Fatalf("MaxDurationS=%v, want 213", got.MaxDurationS)
	}
	if got.RecoveryP95S != 213 {
		t.Fatalf("RecoveryP95S=%v, want 213", got.RecoveryP95S)
	}
}

// FEN-836: the Mac stamps its log in its own zone; the cloud runs in UTC.
// The window must cover the Mac's most recent hours, not the ones 8 hours
// earlier.
func TestAnalyzeStabilityLogsReadsTimestampsInTheMacZone(t *testing.T) {
	mac, err := parseZoneOffset("+0800\n")
	if err != nil {
		t.Fatal(err)
	}
	to := time.Date(2026, 12, 3, 21, 17, 0, 0, time.UTC) // 2026-12-04 05:17 (UTC+8)
	from := to.Add(-2 * time.Hour)
	logData := strings.Join([]string{
		// 2026-12-03 13:30 UTC: outside the last two hours.
		`2026/12/03 21:30:00.000000 board sync failing: sync: Connecting to the cloud computer (Post "http://board.fennec/v1/sync": context deadline exceeded)`,
		`2026/12/03 21:38:20.000000 board sync recovered after 8m20s`,
		// 2026-12-03 20:00 UTC: inside it.
		`2026/12/04 04:00:00.000000 board sync failing: sync: Connecting to the cloud computer (Post "http://board.fennec/v1/sync": context deadline exceeded)`,
		`2026/12/04 04:00:07.000000 board sync recovered after 7s`,
	}, "\n")
	got := analyzeStabilityLogs(strings.NewReader(logData), from, to, mac)
	if got.UnexpectedEpisodes != 1 || got.MaxDurationS != 7 {
		t.Fatalf("got %+v, want the one episode at 04:00 (UTC+8) of 7 s", got)
	}
}
