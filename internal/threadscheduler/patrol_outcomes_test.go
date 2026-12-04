package threadscheduler

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

func logLine(kind string, at time.Time, content string) string {
	return `{"type":"` + kind + `","timestamp":"` + at.UTC().Format(time.RFC3339Nano) + `","message":{"content":` + content + `}}`
}

var (
	l0        = time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	buildCall = logLine("assistant", l0, `[{"type":"tool_use","id":"t2","name":"Bash","input":{"command":"cargo build --release","description":"Build"}}]`)
	lsCall    = logLine("assistant", l0.Add(-time.Minute), `[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls"}}]`)
	lsResult  = logLine("user", l0.Add(-50*time.Second), `[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]`)
)

// FEN-442: a tool call with no result yet is a command still running.
func TestPendingTool(t *testing.T) {
	tail := []byte("cut line\n" + lsCall + "\n" + lsResult + "\n" + buildCall + "\n")
	if got, at := PendingTool(tail); got != "Bash: cargo build --release" || !at.Equal(l0) {
		t.Fatalf("pending %q %v", got, at)
	}
	done := logLine("user", l0.Add(time.Minute), `[{"type":"tool_result","tool_use_id":"t2","content":"Finished"}]`)
	if got, _ := PendingTool([]byte(string(tail) + done + "\n")); got != "" {
		t.Fatalf("a finished command is still running: %q", got)
	}
	ask := logLine("assistant", l0, `[{"type":"tool_use","id":"t3","name":"AskUserQuestion","input":{}}]`)
	if got, _ := PendingTool([]byte(ask)); got != "" {
		t.Fatalf("a question is not a command: %q", got)
	}
}

// Outcomes are judged from what the session shows after the nudge.
func TestJudgeOutcome(t *testing.T) {
	nudged := l0
	quiet := board.WatcherOutcome{Kind: "stuck", Verb: "follow_up", At: nudged, Gap: 25}
	busy := quiet
	busy.Running = "Bash: cargo build --release"
	cases := []struct {
		name string
		o    board.WatcherOutcome
		ev   Evidence
		at   time.Duration
		want string
	}{
		{"too early", quiet, Evidence{Seen: true}, time.Minute, ""},
		{"nothing running, moved only after the nudge", quiet, Evidence{Seen: true, Moved: true}, 5 * time.Minute, board.OutcomePositive},
		{"the agent says it was stuck", quiet, Evidence{Seen: true, Moved: true, Reply: "Sorry, I was stuck waiting on a prompt; resuming."}, 5 * time.Minute, board.OutcomePositive},
		{"a command was still running", busy, Evidence{Seen: true, Moved: true}, 5 * time.Minute, board.OutcomeNegative},
		{"the agent says it was running a build", quiet, Evidence{Seen: true, Moved: true, Reply: "The release build is still running; I'll report when it finishes."}, 5 * time.Minute, board.OutcomeNegative},
		{"中文：还在跑", quiet, Evidence{Seen: true, Moved: true, Reply: "采样还在跑，大概还要 10 分钟。"}, 5 * time.Minute, board.OutcomeNegative},
		{"a running command that hung, by the agent's words", busy, Evidence{Seen: true, Moved: true, Reply: "The command hung; I killed it and moved on."}, 5 * time.Minute, board.OutcomePositive},
		{"nothing to tell within an hour", quiet, Evidence{}, 61 * time.Minute, board.OutcomeUnclear},
	}
	for _, tc := range cases {
		verdict, why, done := JudgeOutcome(tc.o, tc.ev, nudged.Add(tc.at))
		if verdict != tc.want || done != (tc.want != "") {
			t.Errorf("%s: %q (%s), want %q", tc.name, verdict, why, tc.want)
		}
	}
}

// The patrol's stuck check follows the logic version in force, and a
// finding says whether a command is still running (FEN-442: the first
// real case of a watcher whose logic is changed from its outcomes).
func TestPatrolStuckFollowsItsLogic(t *testing.T) {
	pt, r, _ := patrolOn(t, Session{State: "live", Status: "working", StatusAt: time.Now(), Address: "a"}, 40*time.Minute)
	started := r.Runs[len(r.Runs)-1].Started
	call := logLine("assistant", started.Add(5*time.Minute), `[{"type":"tool_use","id":"t9","name":"Bash","input":{"command":"go test ./... -count=1"}}]`)
	pt.Log = &tailFixture{data: []byte(call + "\n")}
	patrolRun(t, pt)
	w := wakes(t, pt)
	if len(w) != 1 || w[0].Wake.Running != "Bash: go test ./... -count=1" || w[0].Wake.Version != 1 || !strings.Contains(w[0].Body, "A command is still running") {
		t.Fatalf("v1 finding %+v", w)
	}
	// v2: a running command may be silent for 90 min.
	if _, err := pt.Store.ApplyWatcherLogic(pt.Project, PatrolName, json.RawMessage(`{"stuck":{"after":"20m","command_running":"longer","command_after":"90m"}}`), 0, "shiqimei", "test"); err != nil {
		t.Fatal(err)
	}
	pt.Store.DedupFindings(pt.Project, map[string]string{})
	patrolRun(t, pt)
	if w := wakes(t, pt); len(w) != 1 {
		t.Fatalf("v2 still reports a running command after 40 min: %d wakes", len(w))
	}
	// With nothing running, v2 reports it as before, as v2.
	pt.Log = &tailFixture{data: []byte(call + "\n" + logLine("user", started.Add(6*time.Minute), `[{"type":"tool_result","tool_use_id":"t9","content":"ok"}]`) + "\n")}
	patrolRun(t, pt)
	w = wakes(t, pt)
	if len(w) != 2 || w[1].Wake.Running != "" || w[1].Wake.Version != 2 || !strings.Contains(w[1].Body, "No foreground command is running") {
		t.Fatalf("v2 finding %+v", w)
	}
}

// The patrol judges pending outcomes from the session after the nudge.
func TestPatrolJudgesOutcomes(t *testing.T) {
	pt, r, _ := patrolOn(t, Session{State: "live", Status: "working", StatusAt: time.Now(), Address: "a"}, 10*time.Minute)
	nudge := r.Runs[len(r.Runs)-1].Started.Add(2 * time.Minute)
	o, err := pt.Store.AddWatcherOutcome(pt.Project, board.WatcherOutcome{Watcher: PatrolName, Version: 1, Ref: "x", Number: r.Number, Kind: "stuck", Verb: "follow_up", At: nudge, Gap: 21})
	if err != nil {
		t.Fatal(err)
	}
	reply := logLine("assistant", nudge.Add(time.Minute), `[{"type":"text","text":"I was stuck on a permission prompt, carrying on now."}]`)
	pt.Log = &tailFixture{data: []byte(reply + "\n")}
	patrolRun(t, pt)
	f, _ := pt.Store.WatcherLogic(pt.Project)
	if got := f.Outcomes[0]; got.ID != o.ID || got.Verdict != board.OutcomePositive || !strings.Contains(got.Reply, "stuck on a permission prompt") {
		t.Fatalf("outcome %+v", got)
	}
}
