package threadscheduler

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/ingestion"
)

type tailFixture struct {
	at   time.Time
	data []byte
}

func (f *tailFixture) Tail(address, session string, n int64) (time.Time, []byte, error) {
	return f.at, f.data, nil
}

// patrolOn returns a patrol over a project with one running thread, whose
// session the test describes, and a clock d after the run started.
func patrolOn(t *testing.T, session Session, d time.Duration) (Patrol, board.Request, *[]Session) {
	t.Helper()
	s, _, p, r := runningOnCloud(t)
	session.ID = r.Session
	list := []Session{session}
	now := r.Runs[len(r.Runs)-1].Started.Add(d)
	pt := Patrol{Store: s.Store, Project: p.ID, Now: func() time.Time { return now },
		Sessions: func(context.Context) ([]Session, error) { return list, nil }}
	return pt, r, &list
}

func wakes(t *testing.T, pt Patrol) []board.MainMessage {
	t.Helper()
	c, err := pt.Store.Main(pt.Project)
	if err != nil {
		t.Fatal(err)
	}
	var out []board.MainMessage
	for _, m := range c.Messages {
		if m.Quiet {
			out = append(out, m)
		}
	}
	if len(c.Visible().Messages) != 0 {
		t.Fatalf("patrol wrote visible messages: %+v", c.Visible().Messages)
	}
	return out
}

func patrolRun(t *testing.T, pt Patrol) {
	t.Helper()
	if _, err := pt.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestPatrolQuietWhenAllIsWell(t *testing.T) {
	pt, _, _ := patrolOn(t, Session{State: "live", Status: "working", StatusAt: time.Now()}, 5*time.Minute)
	patrolRun(t, pt)
	if w := wakes(t, pt); len(w) != 0 {
		t.Fatalf("woke the owner: %+v", w)
	}
	f, _ := pt.Store.Ingestions(pt.Project)
	if len(f.Events) != 0 {
		t.Fatalf("events %+v", f.Events)
	}
}

func TestPatrolStuckWakesOnceUntilActivity(t *testing.T) {
	start := time.Now()
	pt, r, list := patrolOn(t, Session{State: "live", Status: "working", StatusAt: start}, 40*time.Minute)
	patrolRun(t, pt)
	w := wakes(t, pt)
	if len(w) != 1 || w[0].Wake.Kind != "stuck" || w[0].Wake.Number != r.Number || !strings.Contains(w[0].Body, "Tag threads") {
		t.Fatalf("wakes %+v", w)
	}
	f, _ := pt.Store.Ingestions(pt.Project)
	if len(f.Events) != 1 || !strings.Contains(f.Events[0].Text, "stuck") {
		t.Fatalf("feed %+v", f.Events)
	}
	// Dedup: nothing changed, nothing new.
	patrolRun(t, pt)
	if w := wakes(t, pt); len(w) != 1 {
		t.Fatalf("reported again: %d", len(w))
	}
	// New activity, then stuck again: a new key, reported again.
	(*list)[0].StatusAt = start.Add(time.Minute)
	later := pt.now().Add(30 * time.Minute)
	pt.Now = func() time.Time { return later }
	patrolRun(t, pt)
	if w := wakes(t, pt); len(w) != 2 {
		t.Fatalf("a new stall was not reported: %d", len(w))
	}
}

func TestPatrolRepeatsStuckStagesAfterIgnoredWakes(t *testing.T) {
	pt, _, _ := patrolOn(t, Session{State: "live", Status: "working"}, 25*time.Minute)
	now := pt.now()
	pt.Now = func() time.Time { return now }
	if _, err := pt.Store.ChangeLedger(pt.Project, func(book *board.WatcherBook) error {
		book.Ledger[PatrolName] = &board.WatcherLedger{Weight: 0.17, Level: board.WeightPaused, Held: 82, PausedAt: now}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for stage := 0; stage < 20; stage++ {
		patrolRun(t, pt)
		if got := len(wakes(t, pt)); got != stage+1 {
			t.Fatalf("stage %d: got %d wakes", stage, got)
		}
		patrolRun(t, pt)
		if got := len(wakes(t, pt)); got != stage+1 {
			t.Fatalf("duplicate in stage %d: got %d wakes", stage, got)
		}
		if _, err := pt.Store.LedgerActed(pt.Project, PatrolName, false, 3); err != nil {
			t.Fatal(err)
		}
		if _, err := pt.Store.LedgerFeedback(pt.Project, PatrolName, "ignored", -0.5, "owner did not act"); err != nil {
			t.Fatal(err)
		}
		now = now.Add(PatrolCadence)
	}
}

func TestPatrolLongCommandDespiteRecentOutput(t *testing.T) {
	pt, request, sessions := patrolOn(t, Session{State: "live", Status: "working"}, 59*time.Minute)
	started := request.Runs[len(request.Runs)-1].Started
	now := pt.now()
	pt.Now = func() time.Time { return now }
	tail := &tailFixture{at: now, data: []byte(logLine("assistant", started,
		`[{"type":"tool_use","id":"build","name":"Bash","input":{"command":"xcodebuild test"}}]`) + "\n")}
	pt.Log = tail
	(*sessions)[0].StatusAt = now
	patrolRun(t, pt)
	if got := len(wakes(t, pt)); got != 0 {
		t.Fatalf("command under an hour: %d wakes", got)
	}
	now = now.Add(2 * time.Minute)
	tail.at, (*sessions)[0].StatusAt = now, now
	patrolRun(t, pt)
	messages := wakes(t, pt)
	if len(messages) != 1 || messages[0].Wake.Kind != "stuck" || messages[0].Wake.Running != "Bash: xcodebuild test" || messages[0].Wake.Minutes != 61 {
		t.Fatalf("long command wakes: %+v", messages)
	}
	patrolRun(t, pt)
	if got := len(wakes(t, pt)); got != 1 {
		t.Fatalf("duplicate command wake: %d", got)
	}
	now = now.Add(PatrolCadence)
	tail.at, (*sessions)[0].StatusAt = now, now
	patrolRun(t, pt)
	if got := len(wakes(t, pt)); got != 2 {
		t.Fatalf("command not reported in next stage: %d", got)
	}
	tail.data = append(tail.data, []byte(logLine("user", now,
		`[{"type":"tool_result","tool_use_id":"build","content":"finished"}]`)+"\n")...)
	patrolRun(t, pt)
	if got := len(wakes(t, pt)); got != 2 {
		t.Fatalf("finished command reported: %d", got)
	}
}

func TestPatrolProcessGone(t *testing.T) {
	pt, _, list := patrolOn(t, Session{State: "live"}, 10*time.Minute)
	*list = nil
	patrolRun(t, pt)
	if w := wakes(t, pt); len(w) != 1 || w[0].Wake.Kind != "gone" {
		t.Fatalf("wakes %+v", w)
	}
}

func TestPatrolWaitingOnPermission(t *testing.T) {
	start := time.Now()
	pt, _, _ := patrolOn(t, Session{State: "live", Status: "blocked", Kind: "permission", Msg: "Bash: rm -rf build", StatusAt: start}, 10*time.Minute)
	patrolRun(t, pt)
	if w := wakes(t, pt); len(w) != 1 || w[0].Wake.Kind != "permission" || !strings.Contains(w[0].Body, "rm -rf build") {
		t.Fatalf("wakes %+v", w)
	}
}

func claudeResult(at time.Time, text string, isErr bool) string {
	return fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"role":"user","content":[{"type":"tool_result","is_error":%t,"content":%q}]}}`,
		at.UTC().Format(time.RFC3339Nano), isErr, text)
}

func TestPatrolLoopingOnTheSameError(t *testing.T) {
	now := time.Now()
	var lines []string
	lines = append(lines, `{"cut line`)
	for i := 0; i < 4; i++ {
		lines = append(lines, claudeResult(now.Add(time.Duration(i)*time.Minute), "ok", false))
		lines = append(lines, claudeResult(now.Add(time.Duration(i)*time.Minute), fmt.Sprintf("error: build failed at line %d", 40+i), true))
	}
	pt, _, _ := patrolOn(t, Session{State: "live", Status: "working", StatusAt: now, Address: "t1"}, 6*time.Minute)
	pt.Log = &tailFixture{at: now.Add(4 * time.Minute), data: []byte(strings.Join(lines, "\n"))}
	pt.Now = func() time.Time { return now.Add(6 * time.Minute) }
	patrolRun(t, pt)
	w := wakes(t, pt)
	if len(w) != 1 || w[0].Wake.Kind != "looping" || !strings.Contains(w[0].Body, "build failed") {
		t.Fatalf("wakes %+v", w)
	}
}

func TestRepeatedErrorNeedsTheSameError(t *testing.T) {
	now := time.Now()
	tail := strings.Join([]string{
		claudeResult(now, "no such file", true),
		claudeResult(now, "permission denied", true),
		claudeResult(now, "timeout", true),
	}, "\n")
	if _, n, _ := RepeatedError([]byte(tail)); n != 1 {
		t.Fatalf("n %d", n)
	}
}

func TestPatrolConflictInOneCheckout(t *testing.T) {
	s, ex, p, r := runningOnCloud(t)
	r2, _ := s.Store.CreateRequest(p.ID, "me", "Other work", "")
	step(t, s)
	r2, _ = s.Store.Request(p.ID, r2.Number)
	now := time.Now()
	ex.sessions = []Session{
		{ID: r.Session, State: "live", Status: "working", StatusAt: now, Cwd: "/repo"},
		{ID: r2.Session, State: "live", Status: "working", StatusAt: now, Cwd: "/repo"},
	}
	pt := Patrol{Store: s.Store, Project: p.ID, Now: func() time.Time { return now.Add(time.Minute) },
		Sessions: func(context.Context) ([]Session, error) { return ex.sessions, nil }}
	patrolRun(t, pt)
	w := wakes(t, pt)
	if len(w) != 2 || w[0].Wake.Kind != "conflict" || w[1].Wake.Kind != "conflict" {
		t.Fatalf("wakes %+v", w)
	}
	patrolRun(t, pt)
	if len(wakes(t, pt)) != 2 {
		t.Fatal("conflict reported again")
	}
}

type controlFixture struct{ restarted, probed []string }

func (c *controlFixture) Restart(ctx context.Context, key string) error {
	c.restarted = append(c.restarted, key)
	return nil
}
func (c *controlFixture) ProbeNow(ctx context.Context, key string) (ingestion.Probe, error) {
	c.probed = append(c.probed, key)
	return ingestion.Probe{OK: false, Error: "ssh: connect refused"}, nil
}

func TestPersonRequestsRestartAndProbe(t *testing.T) {
	s, _, p, _ := runningOnCloud(t)
	if err := s.Store.RequestIngestion(p.ID, PatrolName, "restart"); err == nil {
		t.Fatal("a request for an ingestion that never reported was taken")
	}
	s.Store.SetIngestionStatus(p.ID, ingestion.Status{Name: PatrolName, Project: p.ID, Health: ingestion.OK})
	for _, a := range []string{"restart", "probe"} {
		if err := s.Store.RequestIngestion(p.ID, PatrolName, a); err != nil {
			t.Fatal(err)
		}
	}
	c := &controlFixture{}
	HandleRequests(context.Background(), c, s.Store)
	HandleRequests(context.Background(), c, s.Store) // taken once
	if len(c.restarted) != 1 || len(c.probed) != 1 || c.restarted[0] != p.ID+"/"+PatrolName {
		t.Fatalf("%+v", c)
	}
	f, _ := s.Store.Ingestions(p.ID)
	if len(f.Events) != 2 || f.Events[1].Verb != "probe" || f.Events[1].Detail != "ssh: connect refused" || len(f.Requests) != 0 {
		t.Fatalf("%+v", f)
	}
}
