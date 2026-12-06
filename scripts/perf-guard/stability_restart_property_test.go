package main

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// A sync failure that a daemon start ends within the shutdown grace, or that
// begins as the channel warms up right after a start, counts as a restart;
// a failure with no daemon start nearby counts as an unexpected outage.
func TestPropertyStabilityAttributesFailuresAroundDaemonStarts(t *testing.T) {
	proptest.Run(t, 200, func(t *testing.T, r *rand.Rand) {
		loc := time.FixedZone("mac", 8*3600)
		from := time.Date(2026, 12, 5, 0, 0, 0, 0, loc)
		at := from.Add(time.Hour)
		stamp := func(ts time.Time, text string) string {
			return ts.Format("2006/01/02 15:04:05.000000") + " " + text
		}
		var lines []string
		wantUnexpected, wantRestart := 0, 0
		for range 1 + r.Intn(8) {
			at = at.Add(time.Duration(5+r.Intn(60)) * time.Minute)
			switch r.Intn(3) {
			case 0:
				d := time.Duration(11+r.Intn(120)) * time.Second
				lines = append(lines,
					stamp(at, "board sync failing: sync: Connecting to the cloud computer (context deadline exceeded)"),
					stamp(at.Add(d), fmt.Sprintf("board sync recovered after %s", d)))
				wantUnexpected++
			case 1:
				warm := at.Add(time.Duration(r.Intn(10_000)) * time.Millisecond)
				d := time.Duration(1+r.Intn(30)) * time.Second
				lines = append(lines,
					stamp(at, fmt.Sprintf("fennec daemon starting: pid=%d", 100+r.Intn(9000))),
					stamp(warm, "board sync failing: channel ready=false authorized=true"),
					stamp(warm.Add(d), fmt.Sprintf("board sync recovered after %s", d)))
				wantRestart++
			default:
				lines = append(lines,
					stamp(at, "board sync failing: sync: Connecting to the cloud computer (context canceled)"),
					stamp(at.Add(time.Duration(r.Intn(10_000))*time.Millisecond), fmt.Sprintf("fennec daemon starting: pid=%d", 100+r.Intn(9000))))
				wantRestart++
			}
		}
		got := analyzeStabilityLogs(strings.NewReader(strings.Join(lines, "\n")), from, at.Add(time.Hour), loc)
		if got.UnexpectedEpisodes != wantUnexpected || got.RestartEpisodes != wantRestart {
			t.Fatalf("got %d unexpected and %d restart episodes, want %d and %d:\n%s", got.UnexpectedEpisodes, got.RestartEpisodes, wantUnexpected, wantRestart, strings.Join(lines, "\n"))
		}
	})
}
