package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func line(n int) []string {
	var c []string
	for i := 1; i <= n; i++ {
		c = append(c, fmt.Sprintf("c%02d", i))
	}
	return c
}

// breaksAt: commits at index >= k fail (c01 is index 1, good is 0).
func breaksAt(k int, calls *int) Prober {
	var mu sync.Mutex
	return func(_ context.Context, sha string) Outcome {
		mu.Lock()
		*calls++
		mu.Unlock()
		var i int
		fmt.Sscanf(sha, "c%d", &i)
		if i >= k {
			return Fail
		}
		return Pass
	}
}

func TestBisectFindsFirstBadCommit(t *testing.T) {
	for _, n := range []int{1, 2, 7, 30} {
		for k := 1; k <= n; k++ {
			for _, par := range []int{1, 2, 3} {
				calls := 0
				r := Bisect(context.Background(), "good", line(n), par, breaksAt(k, &calls))
				want := fmt.Sprintf("c%02d", k)
				if r.Status != Located || r.FirstBad != want {
					t.Fatalf("n=%d k=%d par=%d: %+v, want located %s", n, k, par, r, want)
				}
				if k > 1 && r.Parent != fmt.Sprintf("c%02d", k-1) || k == 1 && r.Parent != "good" {
					t.Fatalf("n=%d k=%d: parent %s", n, k, r.Parent)
				}
			}
		}
	}
}

func TestBisectProbeCountStaysLogarithmic(t *testing.T) {
	calls := 0
	r := Bisect(context.Background(), "good", line(30), 2, breaksAt(17, &calls))
	// 1 confirm + ceil(log3(30)) rounds of 2 + 2 verify ≈ 11.
	if r.Status != Located || calls > 12 {
		t.Fatalf("%d probes for 30 commits: %+v", calls, r)
	}
}

func TestBisectFlakyWhenBadPassesOnRerun(t *testing.T) {
	r := Bisect(context.Background(), "good", line(5), 2, func(context.Context, string) Outcome { return Pass })
	if r.Status != NotReproduced {
		t.Fatalf("always passing: %s", r.Status)
	}
	// Bad head passes once, then fails: same commit, both outcomes.
	var mu sync.Mutex
	seen := map[string]int{}
	r = Bisect(context.Background(), "good", line(5), 1, func(_ context.Context, sha string) Outcome {
		mu.Lock()
		defer mu.Unlock()
		seen[sha]++
		if sha == "c05" && seen[sha] == 1 {
			return Pass
		}
		if sha == "c05" {
			return Fail
		}
		return Pass
	})
	if r.Status != Flaky {
		t.Fatalf("pass then fail on the bad head: %s", r.Status)
	}
}

func TestBisectFlakyWhenVerificationDisagrees(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]int{}
	// c03 fails the first time only: bisection lands on it, the recheck passes.
	r := Bisect(context.Background(), "good", line(6), 1, func(_ context.Context, sha string) Outcome {
		mu.Lock()
		defer mu.Unlock()
		seen[sha]++
		if sha == "c06" || sha == "c03" && seen[sha] == 1 {
			return Fail
		}
		return Pass
	})
	if r.Status != Flaky || !r.Mixed {
		t.Fatalf("got %+v", r)
	}
}

func TestBisectInfraAndTimeout(t *testing.T) {
	r := Bisect(context.Background(), "good", line(4), 2, func(context.Context, string) Outcome { return Error })
	if r.Status != Infra {
		t.Fatalf("errors: %s", r.Status)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r = Bisect(ctx, "good", line(4), 2, func(context.Context, string) Outcome { return Error })
	if r.Status != TimedOut {
		t.Fatalf("cancelled: %s", r.Status)
	}
}

const sampleLog = "check\tLinux checks\t2026-12-03T15:39:55.1234567Z === RUN   TestMainSendLatency\n" +
	"check\tLinux checks\t2026-12-03T15:39:55.1234567Z     latency_test.go:88: parked wait woke 342ms after the post\n" +
	"check\tLinux checks\t2026-12-03T15:39:55.1234567Z --- FAIL: TestMainSendLatency (2.10s)\n" +
	"check\tLinux checks\t2026-12-03T15:39:55.1234567Z --- FAIL: TestMainSendLatency/sub (0.10s)\n" +
	"check\tLinux checks\t2026-12-03T15:39:55.1234567Z FAIL\tfennec/internal/board\t12.3s\n" +
	"check\tLinux checks\t2026-12-03T15:39:56.1234567Z --- FAIL: TestIdleIsSuspicious (0.20s)\n" +
	"check\tLinux checks\t2026-12-03T15:39:56.1234567Z FAIL\tfennec/internal/ingestion\t1.3s\n" +
	"macOS arm64 desktop tests\tRun Desktop cargo tests\t2026-12-03T15:40:00.0000000Z test app::triggers_live_tests::integrations_have_a_chrome_entry ... FAILED\n" +
	"macOS arm64 desktop tests\tRun Desktop cargo tests\t2026-12-03T15:40:00.0000000Z test app::triggers_live_tests::integration_rows_right_align ... FAILED\n" +
	"macOS arm64 package check\tBuild\t2026-12-03T15:40:00.0000000Z ##[error]Process completed with exit code 1.\n"

func TestParseUnits(t *testing.T) {
	checks := map[string]Check{
		"check":                     {Platform: "linux", Command: "sh scripts/check-linux.sh", GoFlags: "-race", Env: "FENNEC_BOARD_PERF=1"},
		"macOS arm64 desktop tests": {Platform: "macos", Command: "sh scripts/check-macos.sh desktop", Submodules: true},
		"macOS arm64 package check": {Platform: "macos", Command: "sh scripts/check-macos.sh package", RetryWide: true},
	}
	jobs := map[string]string{"check": "u1", "macOS arm64 desktop tests": "u2", "macOS arm64 package check": "u3"}
	units := ParseUnits(sampleLog, jobs, checks)
	got := []string{}
	for _, u := range units {
		got = append(got, u.Kind+"|"+u.Sig()+"|"+u.Platform+"|"+u.Repro)
	}
	want := []string{
		"go|check / fennec/internal/board: TestMainSendLatency|linux|FENNEC_BOARD_PERF=1 go test -race -count=1 -timeout 15m -run '^(TestMainSendLatency)$' ./internal/board",
		"go|check / fennec/internal/ingestion: TestIdleIsSuspicious|linux|FENNEC_BOARD_PERF=1 go test -race -count=1 -timeout 15m -run '^(TestIdleIsSuspicious)$' ./internal/ingestion",
		"cargo|macOS arm64 desktop tests: app::triggers_live_tests::integration_rows_right_align,app::triggers_live_tests::integrations_have_a_chrome_entry|macos|cd desktop && cargo test --workspace --locked -- --exact app::triggers_live_tests::integrations_have_a_chrome_entry app::triggers_live_tests::integration_rows_right_align",
		"job|macOS arm64 package check|macos|sh scripts/check-macos.sh package",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("units:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !units[2].Submodules || units[0].JobURL != "u1" || len(units[0].Log) == 0 {
		t.Fatalf("details: %+v", units[2])
	}
	if units[3].Wide != "" {
		t.Fatalf("a whole-job unit has no wider command: %q", units[2].Wide)
	}
}

func TestThreadOfMessage(t *testing.T) {
	cases := map[string]int{
		"fix(preview): skip legacy regex scans (FEN-812)":                  812,
		"Record cloud download validation\n\nPart of fen-792, see FEN-789": 792,
		"fix(ui): keep send buttons circular":                              0,
		"chore: bump FEN-12a":                                              0,
	}
	for msg, want := range cases {
		if got := ThreadOfMessage(msg, "FEN"); got != want {
			t.Errorf("%q: %d, want %d", msg, got, want)
		}
	}
}

func TestThreadOfMirrorPicksTheEarliestMention(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sha := "ff7491f2e82b1506f633711f96f05eff8a52aa47"
	write("FEN-812.md", "# FEN-812\n\n## Linked requests\n\n- something\n\n## Shiqi Mei, 2026-12-03 23:48 (UTC+8)\n\nlook\n\n## codex (agent), 2026-12-04 00:42 (UTC+8)\n\npushed main: ff7491f2e82b1506f633711f96f05eff8a52aa47\n")
	// A later thread quoting it, and a linked-request quote before any message.
	write("FEN-813.md", "# FEN-813\n\n## Linked requests\n\n- mentioned ff7491f2 early\n\n## claude (agent), 2026-12-04 01:10 (UTC+8)\n\nff7491f2 fixed it\n")
	// This tool's own message does not count.
	write("FEN-900.md", "# FEN-900\n\n## nightly-bisect, 2026-12-03 20:00 (UTC+8)\n\nff7491f2 broke it\n")
	// Hash inside another word.
	write("FEN-901.md", "# FEN-901\n\n## x, 2026-12-03 19:00 (UTC+8)\n\nabcff7491f2\n")
	committed := time.Date(2026, 12, 3, 16, 30, 0, 0, time.UTC) // 00:30 (UTC+8)
	if got := ThreadOfMirror(dir, sha, "FEN", "nightly-bisect", committed, 0); got != 812 {
		t.Fatalf("got FEN-%d, want FEN-812", got)
	}
	if got := ThreadOfMirror(dir, sha, "FEN", "nightly-bisect", committed, 812); got != 0 {
		t.Fatalf("skipped thread: FEN-%d", got)
	}
	// Mentioned only by threads that diagnose it (no push words), or long after: no thread.
	write("FEN-902.md", "# FEN-902\n\n## a (agent), 2026-12-04 00:24 (UTC+8)\n\n- root cause: 1234abcd5678 slowed every wait\n")
	write("FEN-903.md", "# FEN-903\n\n## a (agent), 2026-12-05 09:00 (UTC+8)\n\npushed main: 1234abcd5678\n")
	if got := ThreadOfMirror(dir, "1234abcd5678", "FEN", "nightly-bisect", committed, 0); got != 0 {
		t.Fatalf("diagnosis or late mention: FEN-%d", got)
	}
	if got := ThreadOfMirror(dir, "0123456789abcdef", "FEN", "nightly-bisect", committed, 0); got != 0 {
		t.Fatalf("unknown commit: FEN-%d", got)
	}
}

func TestSplitPoints(t *testing.T) {
	cases := []struct {
		lo, hi, k int
		want      string
	}{
		{0, 10, 2, "[3 6]"},
		{0, 2, 3, "[1]"},
		{4, 5, 2, "[]"},
		{0, 30, 1, "[15]"},
	}
	for _, c := range cases {
		if got := fmt.Sprint(splitPoints(c.lo, c.hi, c.k)); got != c.want {
			t.Errorf("splitPoints(%d,%d,%d) = %s, want %s", c.lo, c.hi, c.k, got, c.want)
		}
	}
}

func TestFinishRates(t *testing.T) {
	rec := Record{Units: []UnitReport{{Status: "located"}, {Status: "flaky"}, {Status: "unlocated"}, {Status: "located"}}}
	finish(&rec, Run{})
	if rec.Failures != 4 || rec.Located != 2 || rec.Flaky != 1 || rec.Unlocated != 1 || rec.AutoRate != 0.75 || rec.OK {
		t.Fatalf("%+v", rec)
	}
}

func TestThreadOfRunTakesTheThreadOpenedForIt(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	url := "https://github.com/runta-dev/fennec/actions/runs/47155043756"
	// A thread that mentions it later, while doing something else.
	write("FEN-784.md", "# FEN-784\n\n## a, 2026-12-03 20:00 (UTC+8)\n\nrelease\n\n## kimi, 2026-12-04 00:54 (UTC+8)\n\nsee "+url+"\n")
	// The CI failure monitor's thread for the run.
	write("FEN-819.md", "# FEN-819\n\n## Linked requests\n\n- quote\n\n## shiqimei, 2026-12-04 01:01 (UTC+8)\n\nRun: "+url+"\n")
	write("FEN-821.md", "# FEN-821\n\n## Shiqi Mei, 2026-12-04 01:01 (UTC+8)\n\nnightly: "+url+"\n")
	if got := ThreadOfRun(dir, "FEN", 47155043756, 817); got != 819 {
		t.Fatalf("got FEN-%d, want FEN-819", got)
	}
	if got := ThreadOfRun(dir, "FEN", 1, 817); got != 0 {
		t.Fatalf("other run: FEN-%d", got)
	}
}

func TestEnvFailure(t *testing.T) {
	log := "macos\tDesktop tests\t2026-12-03T16:54:30.4784730Z error: failed to open: /Users/x/.cache/fennec-ci/target/debug/.cargo-build-lock\n" +
		"macos\tDesktop tests\t2026-12-03T16:54:30.4785260Z   Operation not permitted (os error 1)\n" +
		"macos\tiOS tests\t2026-12-03T16:54:30.5623330Z mkdir: /Users/x/.cache/fennec-ci/ios: Operation not permitted\n"
	checks := map[string]Check{"macos / Desktop tests": {Platform: "macos", Command: "sh scripts/check-macos.sh desktop"}, "macos / iOS tests": {Platform: "macos", Command: "bash scripts/check-ios.sh"}}
	units := ParseUnits(log, map[string]string{"macos": "u"}, checks)
	if len(units) != 2 || units[0].Job != "macos / Desktop tests" || units[1].Job != "macos / iOS tests" {
		t.Fatalf("per step: %+v", units)
	}
	for _, u := range units {
		if !u.Env() || u.JobURL != "u" {
			t.Fatalf("not an environment failure: %+v", u)
		}
	}
	if (Unit{Kind: "go", Log: []string{"permission denied"}}).Env() {
		t.Fatal("a failing test is never an environment failure")
	}
}
