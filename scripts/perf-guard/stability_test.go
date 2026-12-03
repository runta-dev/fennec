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
		`2026/12/03 15:21:04.424597 queue sync failing: sync: Connecting to the cloud computer (Post "http://board.fennec/v1/sync": context canceled)`,
		`2026/12/03 15:21:04.651512 fennec daemon starting: pid=62110`,
		`2026/12/03 15:21:06.657821 queue sync failing: channel ready=false authorized=true`,
		`2026/12/03 15:21:34.255446 queue sync recovered after 28s`,
		// Short unexpected timeout (10s).
		`2026/12/03 15:40:00.000000 queue sync failing: sync: Connecting to the cloud computer (Post "http://board.fennec/v1/sync": context deadline exceeded)`,
		`2026/12/03 15:40:10.000000 queue sync recovered after 10s`,
		// Long stuck episode that required a restart (213s): NOT excluded because api.runta.com failed.
		`2026/12/03 16:10:56.446020 queue sync failing: sync: Connecting to the cloud computer (Post "http://board.fennec/v1/sync": EOF)`,
		`2026/12/03 16:10:57.311461 queue sync failing: transport: Get "https://api.runta.com/v2/ssh-keys": context canceled`,
		`2026/12/03 16:14:16.351514 fennec daemon starting: pid=89436`,
		`2026/12/03 16:14:18.357868 queue sync failing: channel ready=false authorized=true`,
		`2026/12/03 16:14:29.761113 queue sync recovered after 11s`,
	}, "\n")

	got := analyzeStabilityLogs(strings.NewReader(logData), from, to)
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
