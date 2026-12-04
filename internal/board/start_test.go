package board

import (
	"errors"
	"testing"
	"time"
)

// FEN-332: a new request is Working at once, with a run in state starting,
// routed to where its agent runs.
func TestCreateRequestStartsARunAtOnce(t *testing.T) {
	s := testStore(t)
	s.Role = "cloud"
	s.RunID = RunIDs("calm-fox", "green-leaf", "blue-bird")
	p, _ := s.CreateProject(Project{Name: "Start"})
	r, err := s.CreateRequest(p.ID, "me", "Fix it", "Body")
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != Working || r.Session != "calm-fox" || r.Agent != "claude" || r.RunLocation != "cloud" || r.Delivered != 1 || r.Failure != "" || !r.Starting() {
		t.Fatalf("not started: %+v", r)
	}
	if len(r.Runs) != 1 {
		t.Fatalf("runs: %+v", r.Runs)
	}
	run := r.Runs[0]
	if run.ID != "calm-fox" || run.Session != "calm-fox" || run.Agent != "claude" || run.Location != "cloud" || run.State != "starting" ||
		len(run.InputUIDs) != 1 || run.InputUIDs[0] != r.Messages[0].UID || run.Started.IsZero() {
		t.Fatalf("run: %+v", run)
	}
	if saved, _ := s.Request(p.ID, r.Number); saved.Session != "calm-fox" || !saved.Starting() {
		t.Fatalf("saved: %+v", saved)
	}
	// The agent the request asked for wins over the project's worker.
	if r, _ = s.CreateRequestForAgent(p.ID, "me", "For codex", "", nil, "codex"); r.Agent != "codex" || r.Runs[0].Agent != "codex" || r.Session != "green-leaf" {
		t.Fatalf("asked-for agent: %+v", r)
	}
	// Routed to the Mac, the run starts there.
	if err = s.SetRouting(Routing{Locations: map[string]string{"claude": "local"}}); err != nil {
		t.Fatal(err)
	}
	if r, _ = s.CreateRequestWith(p.ID, "me", "On the Mac", "", nil, Choice{Location: "local"}); r.RunLocation != "local" || r.Runs[0].Location != "local" || r.Session != "blue-bird" {
		t.Fatalf("routed: %+v", r)
	}
	// Without a route, the computer that filed it runs it.
	local := testStore(t)
	local.Role = "local"
	lp, _ := local.CreateProject(Project{Name: "Start"})
	if r, _ = local.CreateRequest(lp.ID, "me", "Filed on the Mac", ""); r.RunLocation != "local" || r.Runs[0].Location != "local" || !r.Starting() {
		t.Fatalf("filed on the Mac: %+v", r)
	}
}

// launcherCalls installs a Launcher that reports each run it is given and
// holds it until the test lets it go.
func launcherCalls(t *testing.T) (calls chan Request, proceed func()) {
	t.Helper()
	before := Launcher
	calls = make(chan Request, 8)
	gate := make(chan struct{})
	Launcher = func(_ Store, _ Project, r Request) {
		calls <- r
		<-gate
	}
	t.Cleanup(func() {
		select {
		case <-gate:
		default:
			close(gate)
		}
		WaitLaunches()
		Launcher = before
	})
	return calls, func() {
		gate <- struct{}{}
		WaitLaunches()
	}
}

// expectLaunch waits for the launcher to be called with r's run, checks that
// the run's start lock is held while it runs and free after, and that it was
// called only once.
func expectLaunch(t *testing.T, s Store, calls chan Request, proceed func(), r Request) {
	t.Helper()
	select {
	case got := <-calls:
		if got.Number != r.Number || got.Session != r.Session || !got.Starting() {
			t.Fatalf("launched %+v, want %s-%d run %s", got, r.Title, r.Number, r.Session)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("launcher not called for run %s", r.Session)
	}
	if _, err := s.TryStartLock(r.Session); !errors.Is(err, ErrStarting) {
		t.Fatal("start lock free while the launcher runs", err)
	}
	proceed()
	release, err := s.TryStartLock(r.Session)
	if err != nil {
		t.Fatal("start lock still held after the launch", err)
	}
	release()
	select {
	case again := <-calls:
		t.Fatalf("launched again: %+v", again)
	default:
	}
}

func TestLauncherStartsEveryNewRunOnce(t *testing.T) {
	calls, proceed := launcherCalls(t)
	s := testStore(t)
	s.Role = "cloud"
	s.RunID = RunIDs("calm-fox", "green-leaf", "blue-bird", "quiet-elk")
	p, _ := s.CreateProject(Project{Name: "Launch"})

	r, err := s.CreateRequest(p.ID, "me", "Fix it", "")
	if err != nil || r.Session != "calm-fox" {
		t.Fatal(r, err)
	}
	expectLaunch(t, s, calls, proceed, r)

	// A reply to a needs-you answer starts the next run.
	if _, err = s.Complete(p.ID, r.Number, "calm-fox", "claude", "Which one?", NeedsYou); err != nil {
		t.Fatal(err)
	}
	if r, err = s.FollowUp(p.ID, r.Number, "me", "The first", nil); err != nil || r.Session != "green-leaf" {
		t.Fatal(r, err)
	}
	expectLaunch(t, s, calls, proceed, r)

	// A reply that arrives while the run works starts the next run when it
	// reports.
	if _, err = s.FollowUp(p.ID, r.Number, "me", "And the second", nil); err != nil {
		t.Fatal(err)
	}
	if r, err = s.Complete(p.ID, r.Number, "green-leaf", "claude", "Done the first", NeedsYou); err != nil || r.Session != "blue-bird" || !r.Starting() {
		t.Fatal(r, err)
	}
	expectLaunch(t, s, calls, proceed, r)

	// A retry starts a new run too.
	if _, err = s.Complete(p.ID, r.Number, "blue-bird", "claude", "Stuck", Failed); err != nil {
		t.Fatal(err)
	}
	if r, err = s.Retry(p.ID, r.Number); err != nil || r.Session != "quiet-elk" {
		t.Fatal(r, err)
	}
	expectLaunch(t, s, calls, proceed, r)
}

// A run routed to the other computer is started there, not here.
func TestLauncherLeavesRunsRoutedElsewhere(t *testing.T) {
	calls, _ := launcherCalls(t)
	for _, c := range []struct{ role, route string }{{"cloud", "local"}, {"local", "cloud"}} {
		s := testStore(t)
		s.Role = c.role
		p, _ := s.CreateProject(Project{Name: "Elsewhere"})
		if err := s.SetRouting(Routing{Locations: map[string]string{"claude": c.route}}); err != nil {
			t.Fatal(err)
		}
		r, err := s.CreateRequestWith(p.ID, "me", "Not here", "", nil, Choice{Location: c.route})
		if err != nil || r.RunLocation != c.route || !r.Starting() {
			t.Fatal(r, err)
		}
		WaitLaunches()
		select {
		case got := <-calls:
			t.Fatalf("%s store launched a run routed to %s: %+v", c.role, c.route, got)
		default:
		}
		release, err := s.TryStartLock(r.Session)
		if err != nil {
			t.Fatal("start lock held for a run routed elsewhere", err)
		}
		release()
	}
}

func TestStartLockIsExclusive(t *testing.T) {
	s := testStore(t)
	release, err := s.TryStartLock("calm-fox")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.TryStartLock("calm-fox"); !errors.Is(err, ErrStarting) {
		t.Fatal("second start lock", err)
	}
	other, err := s.TryStartLock("green-leaf")
	if err != nil {
		t.Fatal("another run's lock", err)
	}
	other()
	release()
	if release, err = s.TryStartLock("calm-fox"); err != nil {
		t.Fatal("lock not freed", err)
	}
	release()
	if _, err = s.TryStartLock("../escape"); !errors.Is(err, ErrInvalid) {
		t.Fatal("invalid run id", err)
	}
}

func TestFailStartFailsOnlyAStartingRun(t *testing.T) {
	s := testStore(t)
	s.RunID = RunIDs("calm-fox")
	p, _ := s.CreateProject(Project{Name: "Fail"})
	r, _ := s.CreateRequest(p.ID, "me", "Images", "")
	if _, err := s.FailStart(p.ID, r.Number, "other-run", "No images"); !errors.Is(err, ErrConflict) {
		t.Fatal("failed another run", err)
	}
	got, err := s.FailStart(p.ID, r.Number, "calm-fox", "No images")
	if err != nil || got.Status != Failed || got.Failure != "No images" || got.Runs[0].State != "not_started" || got.Runs[0].Finished == nil || got.Starting() {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err = s.FailStart(p.ID, r.Number, "calm-fox", "No images"); !errors.Is(err, ErrConflict) {
		t.Fatal("failed twice", err)
	}
}

// Requests an older build left queued get their run from StartLeftovers,
// once.
func TestStartLeftoversStartsLegacyQueuedRequests(t *testing.T) {
	s := testStore(t)
	s.RunID = RunIDs("green-leaf")
	p, _ := s.CreateProject(Project{Name: "Legacy"})
	// What an older build wrote: queued, no run yet.
	at := "2026-11-19T09:00:00Z"
	value := map[string]any{
		"number": 1, "title": "Waiting since the update", "status": LegacyQueued, "author": "me",
		"created": at, "updated": at, "queued_at": at,
		"messages": []map[string]any{{"uid": "0123456789abcdef0123456789abcdef", "id": 1, "author": "me", "body": "body", "at": at}},
	}
	unlock, err := s.lock()
	if err != nil {
		t.Fatal(err)
	}
	err = s.commit(s.requestPath(p.ID, 1), value)
	unlock()
	if err != nil {
		t.Fatal(err)
	}
	r, _ := s.Request(p.ID, 1)
	if r.Status != LegacyQueued || len(r.Runs) != 0 || len(r.Messages) != 1 {
		t.Fatalf("legacy file not seen: %+v", r)
	}
	if list, _ := s.Requests(p.ID); len(list) != 1 || list[0].Status != LegacyQueued {
		t.Fatalf("legacy request not listed: %+v", list)
	}
	n, err := s.StartLeftovers()
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	got, _ := s.Request(p.ID, r.Number)
	if got.Status != Working || got.Session != "green-leaf" || got.Agent != "claude" || got.RunLocation != "cloud" || got.Delivered != 1 ||
		len(got.Runs) != 1 || got.Runs[0].InputUIDs[0] != r.Messages[0].UID || !got.Starting() {
		t.Fatalf("not started: %+v", got)
	}
	if n, err = s.StartLeftovers(); err != nil || n != 0 {
		t.Fatal("started twice", n, err)
	}
	if again, _ := s.Request(p.ID, r.Number); again.Session != "green-leaf" || len(again.Runs) != 1 {
		t.Fatalf("restarted: %+v", again)
	}
}
