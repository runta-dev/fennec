package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestThreadNumber(t *testing.T) {
	for holder, want := range map[string]int{
		"FEN-672":         672,
		"FEN-672-ui":      672,
		"FEN-6720":        6720,
		"perf-input-4242": 0,
		"BLO-12":          0,
		"FEN-":            0,
		"xFEN-1":          0,
	} {
		if got := threadNumber("FEN", holder); got != want {
			t.Errorf("threadNumber(%q) = %d, want %d", holder, got, want)
		}
	}
}

func TestSessionEnded(t *testing.T) {
	at := time.Date(2026, 12, 3, 2, 37, 53, 0, time.UTC)
	for _, test := range []struct {
		name  string
		runs  []Run
		ended bool
	}{
		{"running", []Run{{State: "stopped", Finished: &at}, {State: "running"}}, false},
		{"asking", []Run{{State: "asking"}}, false},
		{"stopped", []Run{{State: "resolved", Finished: &at}, {State: "stopped", Finished: &at}}, true},
		{"stalled", []Run{{State: "stalled", Finished: &at}}, true},
		{"never ran", nil, true},
	} {
		ended, reason := sessionEnded(Thread{Number: 1, Runs: test.runs})
		if ended != test.ended {
			t.Errorf("%s: ended = %v (%s)", test.name, ended, reason)
		}
		if test.name == "stopped" && reason != "its thread has no running session (last run stopped at 2026-12-03 10:37 (UTC+8))" {
			t.Errorf("reason = %q", reason)
		}
	}
}

// A lease held by an ended thread is reclaimed with its exact holder and
// acquire time; a running thread, a non-thread holder and an unreadable
// thread are left alone.
func TestSweepReclaimsOnlyEndedThreads(t *testing.T) {
	threads := map[string]string{
		"672": `{"number":672,"runs":[{"state":"stopped","started":"2026-12-02T22:48:49Z","finished":"2026-12-03T02:37:53Z"}]}`,
		"686": `{"number":686,"runs":[{"state":"running","started":"2026-12-03T03:08:25Z"}]}`,
	}
	var remote []string
	s := sweeper{
		ssh: []string{"ssh", "jarvis"}, tool: "fts", terminal: "ft", project: "p", prefix: "FEN",
		run: func(name string, args ...string) (string, error) {
			if name == "ft" {
				if raw, ok := threads[args[3]]; ok {
					return raw, nil
				}
				return "", errors.New("not found")
			}
			cmd := args[len(args)-1]
			remote = append(remote, cmd)
			if cmd == "fts holders" {
				return "vm1\tFEN-686\t1764728000\t1764729000\t2026-12-03 10:30:33 (UTC+8)\n" +
					"vm2\tFEN-672\t1764715798\t1764715798\t2026-12-03 06:49:58 (UTC+8)\n" +
					"jarvis\tperf-input-99\t1764728000\t1764728000\t?\n", nil
			}
			return "", nil
		},
	}
	if err := s.sweep(); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"fts reclaim-stale 2>&1",
		"fts holders",
		"fts reclaim 'vm2' --holder 'FEN-672' --acquired 1764715798 --reason 'its thread has no running session (last run stopped at 2026-12-03 10:37 (UTC+8))' 2>&1",
	}
	if strings.Join(remote, "\n") != strings.Join(want, "\n") {
		t.Fatalf("remote commands:\n%s\nwant:\n%s", strings.Join(remote, "\n"), strings.Join(want, "\n"))
	}
}

func TestShellQuote(t *testing.T) {
	if got := shellQuote(`it's`); got != `'it'\''s'` {
		t.Fatal(got)
	}
}
