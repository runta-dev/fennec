package threadrunner

import (
	"testing"
	"time"

	"fennec/internal/board"
)

// runningOnCloud dispatches one request on the cloud and returns it running in
// a live session that the test then describes through ex.sessions.
func runningOnCloud(t *testing.T) (Runner, *executorFixture, board.Project, board.Request) {
	t.Helper()
	store := board.Store{Home: t.TempDir(), Role: "cloud"}
	p, err := store.CreateProject(board.Project{Name: "Work", Workers: []board.Worker{{Agent: "claude", On: true}}})
	if err != nil {
		t.Fatal(err)
	}
	if err = store.SetRouting(board.Routing{Locations: map[string]string{"claude": "cloud"}}); err != nil {
		t.Fatal(err)
	}
	r, _ := store.CreateRequest(p.ID, "me", "Tag threads", "")
	ex := &executorFixture{}
	s := Runner{Store: store, Executor: ex}
	step(t, s)
	if r, err = store.Request(p.ID, r.Number); err != nil || r.Status != board.Working || r.Runs[len(r.Runs)-1].State != "running" {
		t.Fatalf("not running: %+v %v", r, err)
	}
	return s, ex, p, r
}

func agentIs(ex *executorFixture, r board.Request, status string, at time.Time) {
	ex.sessions = []Session{{ID: r.Session, State: "live", Status: status, StatusAt: at}}
}

// later moves the scheduler's clock forward from the run's delivery.
func later(s *Runner, d time.Duration) time.Time {
	at := time.Now().Add(d)
	s.Now = func() time.Time { return at }
	return at
}

func TestAgentThatStoppedWithoutReplyingStalls(t *testing.T) {
	s, ex, p, r := runningOnCloud(t)
	// THI-17: the agent ended its turn waiting for a build that never
	// reported back, and the request showed as running for 13 hours.
	agentIs(ex, r, "done", time.Now().Add(time.Minute))
	later(&s, StallAfter+2*time.Minute)
	step(t, s)
	got, _ := s.Store.Request(p.ID, r.Number)
	if got.Status != board.NeedsYou || got.Failure != board.StalledFailure {
		t.Fatalf("still shown as running: %+v", got)
	}
}

func TestBrieflyIdleAgentKeepsRunning(t *testing.T) {
	s, ex, p, r := runningOnCloud(t)
	// Stopped 20 minutes in (e.g. to wait for a build); seen 5 minutes later.
	agentIs(ex, r, "done", time.Now().Add(20*time.Minute))
	later(&s, 25*time.Minute)
	step(t, s)
	if got, _ := s.Store.Request(p.ID, r.Number); got.Status != board.Working {
		t.Fatalf("stalled within the grace period: %+v", got)
	}
}

func TestWorkingAgentNeverStalls(t *testing.T) {
	for _, status := range []string{"working", ""} {
		s, ex, p, r := runningOnCloud(t)
		agentIs(ex, r, status, time.Now().Add(time.Minute))
		later(&s, 24*time.Hour)
		step(t, s)
		if got, _ := s.Store.Request(p.ID, r.Number); got.Status != board.Working {
			t.Fatalf("%q agent stalled: %+v", status, got)
		}
	}
}

// TASK-14: a Cursor agent never reports a status, so its live terminal moved
// nothing on the board and its thread's updated time stuck at its last
// message while the agent worked. A working agent keeps it fresh too.
func TestAgentAtWorkKeepsItsThreadFresh(t *testing.T) {
	for _, status := range []string{"", "working"} {
		s, ex, p, r := runningOnCloud(t)
		ex.sessions = []Session{{ID: r.Session, State: "live", Status: status}}
		at := r.Updated.Add(board.ActivityEvery)
		s.Now = func() time.Time { return at }
		s.Store.Now = s.Now
		step(t, s)
		got, _ := s.Store.Request(p.ID, r.Number)
		if !got.Updated.Equal(at) || got.Status != board.Working || got.Runs[len(got.Runs)-1].State != "running" {
			t.Fatalf("%q agent at work left its thread stale: %+v", status, got)
		}
		// The scheduler steps every 2 s; the thread is rewritten at most
		// once every ActivityEvery.
		first := at
		at = at.Add(board.ActivityEvery - time.Second)
		step(t, s)
		if got, _ = s.Store.Request(p.ID, r.Number); !got.Updated.Equal(first) {
			t.Fatalf("%q agent: touched again within ActivityEvery: %v", status, got.Updated)
		}
	}
}

func TestAgentNotAtWorkLeavesItsThreadAlone(t *testing.T) {
	for _, session := range []Session{
		{State: "live", Status: "done", StatusAt: time.Now()},
		{State: "live", Status: "idle", StatusAt: time.Now()},
		{State: "live", Status: "working", App: "claude-code", Background: true, StatusAt: time.Now()},
	} {
		s, ex, p, r := runningOnCloud(t)
		session.ID = r.Session
		ex.sessions = []Session{session}
		at := r.Updated.Add(board.ActivityEvery)
		s.Now = func() time.Time { return at }
		s.Store.Now = s.Now
		step(t, s)
		if got, _ := s.Store.Request(p.ID, r.Number); !got.Updated.Equal(r.Updated) {
			t.Fatalf("%+v: refreshed a thread whose agent is not at work: %v", session, got.Updated)
		}
	}
}

func TestIdleSinceBeforeDeliveryCountsFromDelivery(t *testing.T) {
	s, ex, p, r := runningOnCloud(t)
	// The agent's idle status predates the prompt: its age says nothing about
	// how long the run has been waiting, which is only seconds.
	agentIs(ex, r, "idle", time.Now().Add(-24*time.Hour))
	step(t, s)
	if got, _ := s.Store.Request(p.ID, r.Number); got.Status != board.Working {
		t.Fatalf("stalled a run delivered seconds ago: %+v", got)
	}
	// THI-39: a prompt that never started a turn leaves the agent idle from
	// before delivery. Once the grace period passes, that run is not running.
	later(&s, StallAfter+time.Minute)
	step(t, s)
	if got, _ := s.Store.Request(p.ID, r.Number); got.Status != board.NeedsYou {
		t.Fatalf("never-started run still shown as running: %+v", got)
	}
}

func TestStalledAgentThatResumesIsRunningAgain(t *testing.T) {
	s, ex, p, r := runningOnCloud(t)
	agentIs(ex, r, "done", time.Now().Add(time.Minute))
	at := later(&s, StallAfter+2*time.Minute)
	step(t, s)
	if got, _ := s.Store.Request(p.ID, r.Number); got.Status != board.NeedsYou {
		t.Fatalf("not stalled: %+v", got)
	}
	agentIs(ex, r, "working", at)
	step(t, s)
	got, _ := s.Store.Request(p.ID, r.Number)
	if got.Status != board.Working || got.Failure != "" || got.Runs[len(got.Runs)-1].State != "running" {
		t.Fatalf("resumed agent not running: %+v", got)
	}
	if ex.starts != 1 {
		t.Fatalf("resuming relaunched the agent: %d starts", ex.starts)
	}
}

// FEN-306: a new request starts beside a running one; there is no slot to
// wait for.
func TestNextRequestStartsBesideARunningOne(t *testing.T) {
	s, _, p, r := runningOnCloud(t)
	next, _ := s.Store.CreateRequest(p.ID, "me", "Next", "")
	step(t, s)
	if got, _ := s.Store.Request(p.ID, next.Number); got.Status != board.Working {
		t.Fatalf("next request held back: %+v", got)
	}
	if got, _ := s.Store.Request(p.ID, r.Number); got.Status != board.Working {
		t.Fatalf("running request disturbed: %+v", got)
	}
}

// THI-69: the agent's terminal ended mid-run (Herdr's default listing hides
// finished terminals, so the scheduler never saw it). The request must stop
// showing as running and release its slot.
func TestRunWhoseSessionFinishedIsNotRunning(t *testing.T) {
	s, ex, p, r := runningOnCloud(t)
	ex.sessions = []Session{{ID: r.Session, State: "finished", Status: "working"}}
	step(t, s)
	if got, _ := s.Store.Request(p.ID, r.Number); got.Status != board.Failed {
		t.Fatalf("finished session still shown as running: %+v", got)
	}
}

func TestEarlierFinishedTerminalDoesNotHideTheLiveOne(t *testing.T) {
	s, ex, p, r := runningOnCloud(t)
	// A reused thread session keeps its earlier, finished terminal around.
	for _, order := range [][]string{{"live", "finished"}, {"finished", "live"}} {
		ex.sessions = []Session{{ID: r.Session, State: order[0], Status: "working"}, {ID: r.Session, State: order[1], Status: "working"}}
		step(t, s)
		if got, _ := s.Store.Request(p.ID, r.Number); got.Status != board.Working {
			t.Fatalf("%v: live run treated as ended: %+v", order, got)
		}
	}
}

func TestRunWhoseSessionVanishedIsNotRunning(t *testing.T) {
	s, ex, p, r := runningOnCloud(t)
	ex.sessions = nil
	step(t, s)
	if got, _ := s.Store.Request(p.ID, r.Number); got.Status != board.Working {
		t.Fatalf("absent right after launch must wait for the listing: %+v", got)
	}
	later(&s, StallAfter+time.Minute)
	step(t, s)
	if got, _ := s.Store.Request(p.ID, r.Number); got.Status != board.Failed {
		t.Fatalf("vanished session still shown as running: %+v", got)
	}
}

func TestUnavailableListingNeverEndsARun(t *testing.T) {
	s, ex, p, r := runningOnCloud(t)
	ex.unavailable = true
	later(&s, 24*time.Hour)
	_ = s.Step(t.Context())
	if got, _ := s.Store.Request(p.ID, r.Number); got.Status != board.Working {
		t.Fatalf("failed listing ended a run: %+v", got)
	}
}

func TestDoneClaudeCodeStallsQuickly(t *testing.T) {
	s, ex, p, r := runningOnCloud(t)
	// THI-141: THI-125's agent said it would continue after an SSH check it
	// never started. Claude Code shows working while anything it started in
	// the background is open, so done means nothing will wake it.
	stopped := time.Now().Add(time.Minute)
	ex.sessions = []Session{{ID: r.Session, State: "live", Status: "done", App: "claude-code", StatusAt: stopped}}
	s.Now = func() time.Time { return stopped.Add(QuietStallAfter - 10*time.Second) }
	step(t, s)
	if got, _ := s.Store.Request(p.ID, r.Number); got.Status != board.Working {
		t.Fatalf("stalled before the quiet grace period: %+v", got)
	}
	s.Now = func() time.Time { return stopped.Add(QuietStallAfter + 10*time.Second) }
	step(t, s)
	if got, _ := s.Store.Request(p.ID, r.Number); got.Status != board.NeedsYou || got.Failure != board.StalledFailure {
		t.Fatalf("done Claude Code still shown as running: %+v", got)
	}
}

func TestClaudeCodeWithBackgroundWorkNeverStalls(t *testing.T) {
	s, ex, p, r := runningOnCloud(t)
	ex.sessions = []Session{{ID: r.Session, State: "live", Status: "working", App: "claude-code", Background: true, StatusAt: time.Now()}}
	later(&s, 24*time.Hour)
	step(t, s)
	if got, _ := s.Store.Request(p.ID, r.Number); got.Status != board.Working {
		t.Fatalf("agent waiting on a background shell stalled: %+v", got)
	}
}

// THI-173: Claude Code can leave its root status at done while a background
// shell it started is still open, reporting the shell only as its own record
// (herdr-core's "records"). That agent is waiting, not stopped.
func TestClaudeCodeDoneWithWorkingRecordNeverStalls(t *testing.T) {
	s, ex, p, r := runningOnCloud(t)
	listed := NewSession(r.Session, "t1", "live", "", []byte(`{"app":"claude-code","state":"done"}`),
		[]byte(`{"bnye50fsb":{"app":"claude-code","state":"working","title":"Wait for THI-150 to finish"}}`), time.Now().UnixMilli())
	if listed.Status != "working" || !listed.Background || listed.Busy() {
		t.Fatalf("done root with a working record: %+v", listed)
	}
	ex.sessions = []Session{listed}
	later(&s, 24*time.Hour)
	step(t, s)
	if got, _ := s.Store.Request(p.ID, r.Number); got.Status != board.Working {
		t.Fatalf("agent waiting on a background record stalled: %+v", got)
	}
}

func TestStalledRunWithWorkingRecordRunsAgain(t *testing.T) {
	s, ex, p, r := runningOnCloud(t)
	stoppedAt := time.Now()
	agentIs(ex, r, "done", stoppedAt)
	ex.sessions[0].App = "claude-code"
	s.Now = func() time.Time { return stoppedAt.Add(QuietStallAfter + time.Minute) }
	step(t, s)
	if got, _ := s.Store.Request(p.ID, r.Number); got.Failure != board.StalledFailure {
		t.Fatalf("setup: not stalled: %+v", got)
	}
	ex.sessions = []Session{NewSession(r.Session, "t1", "live", "", []byte(`{"app":"claude-code","state":"done"}`),
		[]byte(`{"b1":{"app":"claude-code","state":"working"}}`), stoppedAt.UnixMilli())}
	step(t, s)
	if got, _ := s.Store.Request(p.ID, r.Number); got.Status != board.Working || got.Runs[len(got.Runs)-1].State != "running" {
		t.Fatalf("stalled run with a working record not running again: %+v", got)
	}
}

func TestNewSessionIgnoresFinishedRecords(t *testing.T) {
	for _, records := range []string{``, `null`, `{}`, `{"b1":{"app":"claude-code","state":"done"}}`} {
		got := NewSession("s", "t1", "live", "", []byte(`{"app":"claude-code","state":"done"}`), []byte(records), 1)
		if got.Status != "done" || got.Background {
			t.Errorf("records %q: %+v", records, got)
		}
	}
	// A busy root stays busy whatever its records say.
	if got := NewSession("s", "t1", "live", "", []byte(`{"app":"claude-code","state":"working","msg":"Writing x"}`), []byte(`{"b1":{"state":"working"}}`), 1); !got.Busy() {
		t.Errorf("mid-turn agent not busy: %+v", got)
	}
}

func TestAgentApp(t *testing.T) {
	if got := AgentApp([]byte(`{"app":"claude-code","state":"done"}`)); got != "claude-code" {
		t.Fatalf("AgentApp = %q", got)
	}
}

// THI-163: an agent that asks a question in its session (Claude Code's
// AskUserQuestion; herdr-core status "blocked") needs the person right away,
// and is running again once the answer lets it work.
func TestAskingAgentNeedsYouUntilAnswered(t *testing.T) {
	s, ex, p, r := runningOnCloud(t)
	agentIs(ex, r, "blocked", time.Now())
	step(t, s)
	got, _ := s.Store.Request(p.ID, r.Number)
	if got.Status != board.NeedsYou || got.Failure != board.AskingFailure || !got.Asking() {
		t.Fatalf("asking agent still shown as running: %+v", got)
	}
	// Still asking a day later: stays a question, never becomes a stall.
	later(&s, 24*time.Hour)
	step(t, s)
	if got, _ = s.Store.Request(p.ID, r.Number); got.Failure != board.AskingFailure {
		t.Fatalf("open question changed: %+v", got)
	}
	agentIs(ex, r, "working", time.Now())
	step(t, s)
	got, _ = s.Store.Request(p.ID, r.Number)
	if got.Status != board.Working || got.Failure != "" || got.Runs[len(got.Runs)-1].State != "running" || ex.starts != 1 {
		t.Fatalf("answered agent not running: %+v (%d starts)", got, ex.starts)
	}
}

func TestDismissedQuestionBecomesAStall(t *testing.T) {
	s, ex, p, r := runningOnCloud(t)
	agentIs(ex, r, "blocked", time.Now())
	step(t, s)
	// The question was dismissed (Esc): the agent's turn is over.
	agentIs(ex, r, "idle", time.Now())
	step(t, s)
	got, _ := s.Store.Request(p.ID, r.Number)
	if got.Status != board.NeedsYou || got.Failure != board.StalledFailure || got.Runs[len(got.Runs)-1].State != "stalled" {
		t.Fatalf("dismissed question still shown as asking: %+v", got)
	}
}

func TestAgentReplyAnswersAskingRun(t *testing.T) {
	s, ex, p, r := runningOnCloud(t)
	agentIs(ex, r, "blocked", time.Now())
	step(t, s)
	if _, err := s.Store.Complete(p.ID, r.Number, r.Session, r.Agent, "done", board.Resolved); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Store.Request(p.ID, r.Number); got.Status != board.Review {
		t.Fatalf("reply after a question not kept: %+v", got)
	}
}

func runningCursorOnCloud(t *testing.T, agent *fakeAgent) (Runner, board.Project, board.Request) {
	t.Helper()
	store := board.Store{Home: t.TempDir(), Role: "cloud"}
	p, err := store.CreateProject(board.Project{Name: "Work", Workers: []board.Worker{{Agent: "cursor", On: true}}})
	if err != nil {
		t.Fatal(err)
	}
	if err = store.SetRouting(board.Routing{Locations: map[string]string{"cursor": "cloud"}}); err != nil {
		t.Fatal(err)
	}
	r, _ := store.CreateRequest(p.ID, "me", "Tag threads", "")
	ex := &agentSteerExecutor{agent: agent}
	s := Runner{Store: store, Executor: ex}
	step(t, s)
	if r, err = store.Request(p.ID, r.Number); err != nil || r.Status != board.Working || r.Runs[len(r.Runs)-1].State != "running" {
		t.Fatalf("not running: %+v %v", r, err)
	}
	ex.sessions = []Session{{ID: r.Session, State: "live", Address: "t1"}}
	return s, p, r
}

func TestIdleCursorRunStalls(t *testing.T) {
	agent := &fakeAgent{statusless: true, readable: true, chrome: "Done.\n\n  → Add a follow-up\n"}
	s, p, r := runningCursorOnCloud(t, agent)
	at := r.Updated.Add(board.ActivityEvery)
	s.Now = func() time.Time { return at }
	s.Store.Now = s.Now
	step(t, s)
	got, _ := s.Store.Request(p.ID, r.Number)
	if got.Status != board.Working || !got.Updated.Equal(r.Updated) {
		t.Fatalf("idle cursor run touched or stalled early: %+v", got)
	}
	at = r.Updated.Add(StallAfter + time.Minute)
	step(t, s)
	got, _ = s.Store.Request(p.ID, r.Number)
	if got.Status != board.NeedsYou || got.Failure != board.StalledFailure || got.Runs[len(got.Runs)-1].State != "stalled" {
		t.Fatalf("idle cursor run still shown as running: %+v", got)
	}
}

func TestBusyCursorRunStaysWorking(t *testing.T) {
	agent := &fakeAgent{statusless: true, readable: true, busy: true}
	s, p, r := runningCursorOnCloud(t, agent)
	at := r.Updated.Add(24 * time.Hour)
	s.Now = func() time.Time { return at }
	s.Store.Now = s.Now
	step(t, s)
	got, _ := s.Store.Request(p.ID, r.Number)
	if got.Status != board.Working || got.Runs[len(got.Runs)-1].State != "running" || !got.Updated.Equal(at) || agent.reads == 0 {
		t.Fatalf("busy cursor run stalled or went stale: %+v (reads=%d)", got, agent.reads)
	}
}
