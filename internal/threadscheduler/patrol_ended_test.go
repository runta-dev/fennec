package threadscheduler

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/ingestion"
)

// fen384Tail is FEN-384's Claude Code log as it ended (FEN-446): tool calls,
// the closing words "Committing:", then Claude Code's synthetic
// "API Error: Connection lost mid-response" reply. herdr-core reported the
// session as status "error" with that message from then on.
func fen384Tail(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/fen384-api-error.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	return append([]byte(`{"cut line`+"\n"), data...)
}

const fen384Error = "API Error: Connection lost mid-response. The response above may be incomplete."

var fen384At = time.Date(2026, 12, 1, 7, 37, 35, 488e6, time.UTC)

func TestLogTurnEndedOnFEN384(t *testing.T) {
	e, ok := LogTurnEnded(fen384Tail(t))
	if !ok || e.Why != EndedAPIError || e.Text != fen384Error || e.Streak != 1 || !e.At.Equal(fen384At) {
		t.Fatalf("%v %+v", ok, e)
	}
}

// endedPatrol is a patrol over one running thread whose session ended like
// FEN-384's, looked at 2 minutes after the error (long before stuck).
func endedPatrol(t *testing.T, s Session, tail []byte) (Patrol, board.Request) {
	t.Helper()
	pt, r, _ := patrolOn(t, s, 0)
	errAt := r.Runs[len(r.Runs)-1].Started.Add(5 * time.Minute)
	pt.Now = func() time.Time { return errAt.Add(2 * time.Minute) }
	pt.Log = &tailFixture{at: errAt, data: tail}
	return pt, r
}

func lastMessage(t *testing.T, pt Patrol, n int) board.Message {
	t.Helper()
	r, err := pt.Store.Request(pt.Project, n)
	if err != nil || len(r.Messages) == 0 {
		t.Fatal(r, err)
	}
	return r.Messages[len(r.Messages)-1]
}

func TestPatrolNudgesFEN384(t *testing.T) {
	now := time.Now()
	s := Session{State: "live", Status: "error", App: "claude-code", Msg: fen384Error, Address: "t1", StatusAt: now}
	pt, r := endedPatrol(t, s, fen384Tail(t))
	errAt := pt.now().Add(-2 * time.Minute)
	pt.Sessions = staticSessions(Session{ID: r.Session, State: "live", Status: "error", App: "claude-code", Msg: fen384Error, Address: "t1", StatusAt: errAt})
	patrolRun(t, pt)
	// The patrol nudged it itself: no owner wake, a follow-up in the thread.
	if w := wakes(t, pt); len(w) != 0 {
		t.Fatalf("woke the owner: %+v", w)
	}
	m := lastMessage(t, pt, r.Number)
	if !m.FollowUp || !strings.Contains(m.Body, fen384Error) || !strings.Contains(m.Body, "carry on") || m.Author != r.Author {
		t.Fatalf("nudge %+v", m)
	}
	f, _ := pt.Store.Ingestions(pt.Project)
	if len(f.Events) != 2 || f.Events[0].Kind != board.IngestionFinding || f.Events[0].Code != "ended" ||
		f.Events[1].Kind != board.IngestionAction || f.Events[1].Verb != "follow_up" || f.Events[1].Code != "ended" || f.Events[1].Ingestion != PatrolName {
		t.Fatalf("feed %+v", f.Events)
	}
	// Recorded like other actions: the Watchers card shows the catch.
	pt.Store.SetIngestionStatus(pt.Project, ingestion.Status{Name: PatrolName, Project: pt.Project, Health: ingestion.OK})
	f, _ = pt.Store.Ingestions(pt.Project)
	if c := f.List().Caught; c[PatrolName].Action == nil {
		t.Fatalf("caught %+v", c)
	}
	// Nothing changed (the follow-up is still on its way): no second nudge.
	patrolRun(t, pt)
	r2, _ := pt.Store.Request(pt.Project, r.Number)
	if len(r2.Messages) != len(r.Messages)+1 {
		t.Fatalf("nudged twice: %d messages", len(r2.Messages))
	}
}

func staticSessions(s ...Session) func(context.Context) ([]Session, error) {
	return func(context.Context) ([]Session, error) { return s, nil }
}

// herdr-core may keep saying working after the error; the log alone shows it.
func TestPatrolSeesTheErrorInTheLogWhileHerdrSaysWorking(t *testing.T) {
	pt, r := endedPatrol(t, Session{}, fen384Tail(t))
	pt.Sessions = staticSessions(Session{ID: r.Session, State: "live", Status: "working", App: "claude-code", Address: "t1", StatusAt: r.Runs[0].Started})
	patrolRun(t, pt)
	if m := lastMessage(t, pt, r.Number); !m.FollowUp || !strings.Contains(m.Body, "Connection lost") {
		t.Fatalf("not nudged: %+v", m)
	}
}

func TestPatrolEndedWaitsAMinute(t *testing.T) {
	pt, r := endedPatrol(t, Session{}, nil)
	errAt := pt.now().Add(-30 * time.Second)
	pt.Sessions = staticSessions(Session{ID: r.Session, State: "live", Status: "error", Msg: "API Error: 529 overloaded", Address: "t1", StatusAt: errAt})
	patrolRun(t, pt)
	if f, _ := pt.Store.Ingestions(pt.Project); len(f.Events) != 0 {
		t.Fatalf("too early: %+v", f.Events)
	}
}

func TestPatrolEndedLeavesOtherSessionsAlone(t *testing.T) {
	toolRunning := fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"role":"assistant","stop_reason":"tool_use","content":[{"type":"tool_use","name":"Bash","input":{}}]}}`, fen384At.Format(time.RFC3339Nano))
	endTurn := fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"Waiting on the build."}]}}`, fen384At.Format(time.RFC3339Nano))
	for name, c := range map[string]struct {
		s    Session
		tail string
	}{
		"a tool is running":     {Session{Status: "working"}, toolRunning},
		"background shell open": {Session{Status: "working", Background: true}, endTurn},
		// FEN-445: its agent ended its turn to wait on a jarvis build, and
		// herdr-core said working without a background record.
		"a finished turn":         {Session{Status: "working"}, endTurn},
		"done is the scheduler's": {Session{Status: "done"}, string(fen384Tail(t))},
		"asking":                  {Session{Status: "blocked"}, string(fen384Tail(t))},
	} {
		pt, r := endedPatrol(t, Session{}, []byte(c.tail))
		c.s.ID, c.s.State, c.s.Address, c.s.StatusAt = r.Session, "live", "t1", pt.now()
		pt.Sessions = staticSessions(c.s)
		patrolRun(t, pt)
		f, _ := pt.Store.Ingestions(pt.Project)
		for _, e := range f.Events {
			if e.Code == "ended" {
				t.Fatalf("%s: %+v", name, f.Events)
			}
		}
	}
}

func claudeLine(typ string, at time.Time, content string, extra string) string {
	return fmt.Sprintf(`{"type":%q,"timestamp":%q%s,"message":{"role":%q,"content":%s}}`, typ, at.UTC().Format(time.RFC3339Nano), extra, typ, content)
}

// errorTurns is a log ending in n API-error turns in a row: the first after
// work, each later one right after a nudge.
func errorTurns(n int, at time.Time) []byte {
	lines := []string{
		claudeLine("user", at, `"do the work"`, ""),
		claudeLine("assistant", at, `[{"type":"tool_use","name":"Bash","input":{}}]`, ""),
		claudeLine("user", at, `[{"type":"tool_result","content":"ok"}]`, ""),
	}
	for i := 0; i < n; i++ {
		if i > 0 {
			lines = append(lines, claudeLine("user", at, `"Your last turn ended with … carry on"`, ""))
		}
		lines = append(lines, claudeLine("assistant", at.Add(time.Duration(i)*time.Second), `[{"type":"text","text":"API Error: 529 overloaded"}]`, `,"isApiErrorMessage":true`))
		lines = append(lines, `{"type":"api-request","timestamp":"x"}`)
	}
	return []byte(strings.Join(lines, "\n"))
}

func TestLogTurnEndedCountsFailedNudges(t *testing.T) {
	for n := 1; n <= 4; n++ {
		if e, ok := LogTurnEnded(errorTurns(n, fen384At)); !ok || e.Streak != n || e.Why != EndedAPIError {
			t.Fatalf("n=%d: %v %+v", n, ok, e)
		}
	}
	// A turn that did work after a nudge ends the streak.
	tail := string(errorTurns(2, fen384At)) + "\n" + strings.Join([]string{
		claudeLine("user", fen384At, `"carry on"`, ""),
		claudeLine("assistant", fen384At, `[{"type":"tool_use","name":"Bash","input":{}}]`, ""),
		claudeLine("user", fen384At, `[{"type":"tool_result","content":"ok"}]`, ""),
		claudeLine("assistant", fen384At, `[{"type":"text","text":"API Error: Connection lost mid-response."}]`, `,"isApiErrorMessage":true`),
	}, "\n")
	if e, _ := LogTurnEnded([]byte(tail)); e.Streak != 1 {
		t.Fatalf("streak %d", e.Streak)
	}
	// Interrupted turns.
	if e, ok := LogTurnEnded([]byte(claudeLine("user", fen384At, `[{"type":"text","text":"[Request interrupted by user]"}]`, ""))); !ok || e.Why != EndedInterrupted {
		t.Fatalf("%v %+v", ok, e)
	}
}

func TestPatrolTellsTheOwnerWhenNudgesKeepFailing(t *testing.T) {
	pt, r := endedPatrol(t, Session{}, errorTurns(PatrolNudges+1, fen384At))
	pt.Sessions = staticSessions(Session{ID: r.Session, State: "live", Status: "error", Msg: "API Error: 529 overloaded", Address: "t1", StatusAt: pt.now().Add(-2 * time.Minute)})
	patrolRun(t, pt)
	w := wakes(t, pt)
	if len(w) != 1 || w[0].Wake.Kind != "ended" || !strings.Contains(w[0].Body, "failed to resume") || !strings.Contains(w[0].Body, "529 overloaded") {
		t.Fatalf("wakes %+v", w)
	}
	if m := lastMessage(t, pt, r.Number); m.FollowUp {
		t.Fatalf("nudged again: %+v", m)
	}
}

func TestPatrolNudgesAtMostSoManyTimesARun(t *testing.T) {
	pt, r := endedPatrol(t, Session{}, fen384Tail(t))
	pt.Sessions = staticSessions(Session{ID: r.Session, State: "live", Status: "error", Msg: fen384Error, Address: "t1", StatusAt: pt.now().Add(-2 * time.Minute)})
	proj, _ := pt.Store.Project(pt.Project)
	ref := fmt.Sprintf("%s-%d", proj.Key, r.Number)
	for i := 0; i < PatrolNudgesPerRun; i++ {
		if _, err := pt.Store.AddIngestionEvent(pt.Project, board.IngestionEvent{Ingestion: PatrolName, Kind: board.IngestionAction, Ref: ref,
			Number: r.Number, Text: ref + " stopped on an error → follow-up sent", Code: "ended", Verb: "follow_up"}); err != nil {
			t.Fatal(err)
		}
	}
	patrolRun(t, pt)
	if w := wakes(t, pt); len(w) != 1 || w[0].Wake.Kind != "ended" || !strings.Contains(w[0].Body, fmt.Sprintf("nudged it %d times", PatrolNudgesPerRun)) {
		t.Fatalf("wakes %+v", w)
	}
}

func TestPatrolDoesNotPileUpFollowUps(t *testing.T) {
	pt, r := endedPatrol(t, Session{}, nil)
	pt.Sessions = staticSessions(Session{ID: r.Session, State: "live", Status: "error", Msg: fen384Error, Address: "t1", StatusAt: pt.now().Add(-2 * time.Minute)})
	if _, err := pt.Store.FollowUp(pt.Project, r.Number, "me", "please carry on", nil); err != nil {
		t.Fatal(err)
	}
	patrolRun(t, pt)
	if m := lastMessage(t, pt, r.Number); m.Body != "please carry on" {
		t.Fatalf("nudged on top of a waiting follow-up: %+v", m)
	}
	if f, _ := pt.Store.Ingestions(pt.Project); len(f.Events) != 1 || f.Events[0].Code != "ended" {
		t.Fatalf("feed %+v", f.Events)
	}
}

// herdr-core's listing entry as it was captured in a reproduction of
// FEN-384 (FEN-446): after Claude Code gives up on a dropped connection the
// status is "error" with the error as its message, a state neither the
// scheduler's stall (done / idle) nor the patrol's checks used to look at.
func TestHerdrErrorStatusIsAnEndedTurn(t *testing.T) {
	raw := []byte(`{"app":"claude-code","msg":"API Error: Connection to the API was lost (ECONNRESET). This is usually temporary — try again.","state":"error"}`)
	s := NewSession("sess", "t6ht", "live", "FEN-384", raw, nil, 1796118198312)
	if s.Status != "error" || s.Busy() || stopped(s.Status) || asking(s.Status) {
		t.Fatalf("%+v", s)
	}
	e, ok := turnEnded(s, nil)
	if !ok || e.Why != EndedAgentError || !strings.Contains(e.Text, "ECONNRESET") || !e.At.Equal(time.UnixMilli(1796118198312)) {
		t.Fatalf("%v %+v", ok, e)
	}
	// With Claude Code's log beside it, the log's streak and kind win.
	if e, _ := turnEnded(s, errorTurns(2, fen384At)); e.Why != EndedAPIError || e.Streak != 2 {
		t.Fatalf("%+v", e)
	}
}

func TestPatrolGivesAnInterruptedTurnTime(t *testing.T) {
	tail := []byte(claudeLine("user", fen384At, `[{"type":"text","text":"[Request interrupted by user]"}]`, ""))
	pt, r := endedPatrol(t, Session{}, tail)
	pt.Sessions = staticSessions(Session{ID: r.Session, State: "live", Status: "working", Address: "t1", StatusAt: r.Runs[0].Started})
	at := fen384At.Add(5 * time.Minute)
	pt.Now = func() time.Time { return at }
	patrolRun(t, pt)
	if m := lastMessage(t, pt, r.Number); m.FollowUp {
		t.Fatalf("nudged 5 min after an interrupt: %+v", m)
	}
	at = fen384At.Add(PatrolInterruptedAfter + time.Minute)
	patrolRun(t, pt)
	if m := lastMessage(t, pt, r.Number); !m.FollowUp || !strings.Contains(m.Body, "interrupted") {
		t.Fatalf("not nudged: %+v", m)
	}
}

// FEN-612: deterministic startup / 400 errors should never be nudged with a
// blind "carry on" follow-up; escalate straight to the owner to investigate
// the root cause or continue in a fresh thread.
func TestPatrolEscalatesDeterministicErrorWithoutNudging(t *testing.T) {
	for _, errMsg := range []string{
		`API Error: 400 Claude Code: Claude Code's interactive mode didn't start: Bypass Permissions mode and asks to accept`,
		`API Error: 502 Claude Code: Claude Code's interactive mode, on in Settings › Models › Replies, can't answer this request (Claude Code's interactive mode didn't start: exited before it answered magpie's initialize request (exit status 1))`,
	} {
		pt, r := endedPatrol(t, Session{}, nil)
		pt.Sessions = staticSessions(Session{ID: r.Session, State: "live", Status: "error", Msg: errMsg, Address: "t1", StatusAt: pt.now().Add(-2 * time.Minute)})
		patrolRun(t, pt)
		if m := lastMessage(t, pt, r.Number); m.FollowUp {
			t.Fatalf("nudged deterministic error %q: %+v", errMsg, m)
		}
		w := wakes(t, pt)
		if len(w) != 1 || w[0].Wake.Kind != "ended" || !strings.Contains(w[0].Body, "fresh thread") {
			t.Fatalf("expected owner wake with fresh-thread guidance for %q, got %+v", errMsg, w)
		}
	}
}

// FEN-612: when the exact same transient error repeats consecutively without
// progress, stop sending identical nudges and escalate to the owner.
func TestPatrolStopsNudgingOnRepeatedSameError(t *testing.T) {
	pt, r := endedPatrol(t, Session{}, errorTurns(2, fen384At))
	pt.Sessions = staticSessions(Session{ID: r.Session, State: "live", Status: "error", Msg: "API Error: 529 overloaded", Address: "t1", StatusAt: pt.now().Add(-2 * time.Minute)})
	patrolRun(t, pt)
	if m := lastMessage(t, pt, r.Number); m.FollowUp {
		t.Fatalf("sent identical nudge on repeated error: %+v", m)
	}
	w := wakes(t, pt)
	if len(w) != 1 || w[0].Wake.Kind != "ended" || !strings.Contains(w[0].Body, "same error repeated") || !strings.Contains(w[0].Body, "fresh thread") {
		t.Fatalf("wakes %+v", w)
	}
}

// FEN-612: same-error nudge history survives across runs when no agent
// progress message was posted in between.
func TestPatrolStopsNudgingSameErrorAcrossRuns(t *testing.T) {
	pt, r := endedPatrol(t, Session{}, fen384Tail(t))
	pt.Sessions = staticSessions(Session{ID: r.Session, State: "live", Status: "error", Msg: fen384Error, Address: "t1", StatusAt: pt.now().Add(-2 * time.Minute)})
	proj, _ := pt.Store.Project(pt.Project)
	ref := fmt.Sprintf("%s-%d", proj.Key, r.Number)
	// Record an earlier nudge from BEFORE the current run started (simulating
	// a prior run / follow-up that hit the same error with no agent progress).
	earlier := r.Runs[len(r.Runs)-1].Started.Add(-10 * time.Minute)
	if _, err := pt.Store.AddIngestionEvent(pt.Project, board.IngestionEvent{
		Ingestion: PatrolName, Kind: board.IngestionFinding, Ref: ref, Number: r.Number,
		Text: ref + " stopped on an error", Code: "ended", Detail: fen384Error, At: earlier,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := pt.Store.AddIngestionEvent(pt.Project, board.IngestionEvent{
		Ingestion: PatrolName, Kind: board.IngestionAction, Ref: ref, Number: r.Number,
		Text: ref + " stopped on an error → follow-up sent", Code: "ended", Verb: "follow_up",
		Detail: nudgeText(TurnEnd{Why: EndedAPIError, Text: fen384Error}), At: earlier.Add(time.Second),
	}); err != nil {
		t.Fatal(err)
	}
	patrolRun(t, pt)
	if m := lastMessage(t, pt, r.Number); m.FollowUp {
		t.Fatalf("nudged same error again across runs: %+v", m)
	}
	w := wakes(t, pt)
	if len(w) != 1 || w[0].Wake.Kind != "ended" || !strings.Contains(w[0].Body, "same error repeated") {
		t.Fatalf("wakes %+v", w)
	}
}
