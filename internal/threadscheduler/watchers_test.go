package threadscheduler

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/ingestion"
)

func declare(t *testing.T, s board.Store, p string, w board.Watcher) board.Watcher {
	t.Helper()
	if _, err := s.ProposeWatcher(p, board.ProposeCreate, w, "why", 0); err != nil {
		t.Fatal(err)
	}
	f, _ := s.Watchers(p)
	return *f.Find(w.Name)
}

func watcherBoard(t *testing.T) (board.Store, board.Project, board.Request) {
	t.Helper()
	s := board.Store{Home: t.TempDir(), Role: "cloud"}
	p, err := s.CreateProject(board.Project{Name: "Fennec", Key: "FEN"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.CreateRequest(p.ID, "shiqi", "Deploy fix", "Fix the deploy.")
	if err != nil {
		t.Fatal(err)
	}
	return s, p, r
}

func quietWakes(t *testing.T, s board.Store, p string) []board.MainMessage {
	t.Helper()
	c, err := s.Main(p)
	if err != nil {
		t.Fatal(err)
	}
	var out []board.MainMessage
	for _, m := range c.Messages {
		if m.Quiet {
			out = append(out, m)
		}
	}
	return out
}

func check(t *testing.T, s board.Store, p, name string) ingestion.Result {
	t.Helper()
	f, _ := s.Watchers(p)
	d := f.Find(name)
	res, err := Watcher{Store: s, Project: p, Decl: *d}.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestTimerWatcherWakesOnceThenRetires(t *testing.T) {
	s, p, _ := watcherBoard(t)
	d := declare(t, s, p.ID, board.Watcher{Name: "fen-1-recheck", Title: "Recheck FEN-1", Watch: board.WatchSource{Kind: board.WatchTimer},
		Every: board.Span(time.Hour), First: board.Span(24 * time.Hour), Wake: board.WakeRule{Note: "look at the deploy log"}, Retire: board.RetireRule{Wakes: 1}})
	spec := Watcher{Store: s, Project: p.ID, Decl: d}.Spec()
	if want := d.Activated.Add(24 * time.Hour); !spec.Start.Equal(want) || spec.Cadence != time.Hour || spec.LowRatio >= 0 || spec.IdleAfter != 0 {
		t.Fatalf("spec %+v (start want %v)", spec, want)
	}
	check(t, s, p.ID, "fen-1-recheck")
	wakes := quietWakes(t, s, p.ID)
	if len(wakes) != 1 || wakes[0].Wake.Kind != "watcher" || wakes[0].Wake.Ingestion != "fen-1-recheck" ||
		!strings.Contains(wakes[0].Body, "look at the deploy log") || !strings.Contains(wakes[0].Body, "wake 1") {
		t.Fatalf("wakes %+v", wakes)
	}
	f, _ := s.Watchers(p.ID)
	w := f.Find("fen-1-recheck")
	if w.State != board.WatcherRetired || w.Stats.Wakes != 1 || w.Stats.Checks != 1 || !strings.Contains(w.RetiredWhy, "1 time") {
		t.Fatalf("after: %+v", w)
	}
	// A retired watcher's late run does nothing.
	if res, err := (Watcher{Store: s, Project: p.ID, Decl: d}).Run(context.Background()); err != nil || res.Output != "retired" {
		t.Fatalf("late run %+v %v", res, err)
	}
	if len(quietWakes(t, s, p.ID)) != 1 {
		t.Fatal("woke again")
	}
}

func TestThreadWatcherWakesOnChangeAndStatus(t *testing.T) {
	s, p, r := watcherBoard(t)
	ref := "FEN-" + strconv.Itoa(r.Number)
	declare(t, s, p.ID, board.Watcher{Name: "moves", Title: "FEN-1 moves", Watch: board.WatchSource{Kind: board.WatchThread, Ref: ref},
		Every: board.Span(time.Hour), Wake: board.WakeRule{On: board.WakeChange}, Retire: board.RetireRule{ThreadDone: true}})
	declare(t, s, p.ID, board.Watcher{Name: "in-review", Title: "FEN-1 in review", Watch: board.WatchSource{Kind: board.WatchThread, Ref: ref},
		Every: board.Span(time.Hour), Wake: board.WakeRule{On: board.WakeStatus, Statuses: []string{"review"}}})
	check(t, s, p.ID, "moves")
	check(t, s, p.ID, "in-review")
	if n := len(quietWakes(t, s, p.ID)); n != 0 {
		t.Fatalf("the first look only records (%d wakes)", n)
	}
	check(t, s, p.ID, "moves")
	if n := len(quietWakes(t, s, p.ID)); n != 0 {
		t.Fatal("unchanged woke")
	}
	if _, err := s.Complete(p.ID, r.Number, r.Session, "claude", "Done.", board.Resolved); err != nil {
		t.Fatal(err)
	}
	check(t, s, p.ID, "moves")
	check(t, s, p.ID, "in-review")
	check(t, s, p.ID, "in-review")
	wakes := quietWakes(t, s, p.ID)
	if len(wakes) != 2 || wakes[0].Wake.Number != r.Number || !strings.Contains(wakes[0].Body, "is review") {
		t.Fatalf("wakes %+v", wakes)
	}
	if _, err := s.Change(p.ID, r.Number, board.Resolved); err != nil {
		t.Fatal(err)
	}
	check(t, s, p.ID, "moves")
	f, _ := s.Watchers(p.ID)
	if w := f.Find("moves"); w.State != board.WatcherRetired || !strings.Contains(w.RetiredWhy, "done") {
		t.Fatalf("moves %+v", w)
	}
	if w := f.Find("in-review"); w.State != board.WatcherActive {
		t.Fatalf("in-review %+v", w)
	}
	feed, _ := s.Ingestions(p.ID)
	var codes []string
	for _, e := range feed.Events {
		codes = append(codes, e.Ingestion+":"+e.Code)
	}
	if !strings.Contains(strings.Join(codes, " "), "moves:watcher") || !strings.Contains(strings.Join(codes, " "), "moves:retired") {
		t.Fatalf("feed %v", codes)
	}
}

func TestCommandWatcherWakesOnItemsAndRetiresByTime(t *testing.T) {
	s, p, _ := watcherBoard(t)
	declare(t, s, p.ID, board.Watcher{Name: "inbox", Title: "Inbox", Watch: board.WatchSource{Kind: board.WatchCommand, Run: "echo checking; echo 2"},
		Every: board.Span(time.Hour), Retire: board.RetireRule{After: board.Span(48 * time.Hour)}})
	res := check(t, s, p.ID, "inbox")
	if res.Items != 2 {
		t.Fatalf("items %+v", res)
	}
	wakes := quietWakes(t, s, p.ID)
	if len(wakes) != 1 || !strings.Contains(wakes[0].Body, "2 item(s)") {
		t.Fatalf("wakes %+v", wakes)
	}
	f, _ := s.Watchers(p.ID)
	d := *f.Find("inbox")
	at := d.Activated.Add(49 * time.Hour)
	if _, err := (Watcher{Store: s, Project: p.ID, Decl: d, Now: func() time.Time { return at }}).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	f, _ = s.Watchers(p.ID)
	if w := f.Find("inbox"); w.State != board.WatcherRetired || len(quietWakes(t, s, p.ID)) != 1 {
		t.Fatalf("after its 48 h: %+v", w)
	}
}

func TestWatchersRegisterWithTheSupervisor(t *testing.T) {
	s, p, _ := watcherBoard(t)
	sup := &ingestion.Supervisor{}
	var ws watcherSync
	run := func() map[string]bool {
		want := map[string]bool{}
		ws.sync(sup, s, []string{p.ID}, want)
		for _, k := range sup.Keys() {
			if !want[k] {
				sup.Unregister(k)
			}
		}
		return want
	}
	run()
	if len(sup.Keys()) != 0 {
		t.Fatal(sup.Keys())
	}
	w := board.Watcher{Name: "a", Title: "A", Watch: board.WatchSource{Kind: board.WatchTimer}, Every: board.Span(time.Hour), Retire: board.RetireRule{Wakes: 1}}
	// #494: a new watcher starts at once, no approval.
	s.ProposeWatcher(p.ID, board.ProposeCreate, w, "why", 0)
	run()
	if keys := sup.Keys(); len(keys) != 1 || keys[0] != p.ID+"/a" {
		t.Fatal(keys)
	}
	// Its first check waits an hour: nothing runs now.
	sup.Check(context.Background())
	if st := sup.Status(p.ID); len(st) != 1 || st[0].Running.IsZero() == false || st[0].Health != ingestion.Starting {
		t.Fatalf("status %+v", st)
	}
	s.RecordWatcherCheck(p.ID, "a", 1, "", false, false) // stats only: no new registration
	run()
	if len(sup.Keys()) != 1 {
		t.Fatal(sup.Keys())
	}
	s.RetireWatcher(p.ID, "a", "test")
	run()
	if len(sup.Keys()) != 0 {
		t.Fatal("retired still registered")
	}
}

// #546: a standing fix files a thread for what it saw instead of waking the
// owner agent, and files nothing for a failure its thread still works on.
func TestFixWatcherFilesAThreadInsteadOfWaking(t *testing.T) {
	s, p, _ := watcherBoard(t)
	declare(t, s, p.ID, board.Watcher{Name: "ci-main", Title: "CI on main", From: "FEN-257",
		Watch: board.WatchSource{Kind: board.WatchCommand, Run: "printf 'make check: gofmt\\thttps://ci/runs/1\\n1\\n'"},
		Every: board.Span(30 * time.Minute), Fix: &board.FixRule{Title: "Fix CI on main"}})
	check(t, s, p.ID, "ci-main")
	if w := quietWakes(t, s, p.ID); len(w) != 0 {
		t.Fatalf("woke the owner agent: %+v", w)
	}
	list, _ := s.Requests(p.ID)
	if len(list) != 2 || list[0].Title != "Fix CI on main: make check: gofmt" && list[1].Title != "Fix CI on main: make check: gofmt" {
		t.Fatalf("threads %+v", list)
	}
	check(t, s, p.ID, "ci-main")
	if list, _ := s.Requests(p.ID); len(list) != 2 {
		t.Fatalf("filed the same failure twice: %d threads", len(list))
	}
}

func TestSelfCommandRunsSensorsWithThisBinary(t *testing.T) {
	if got := selfCommand("echo 1"); got != "echo 1" {
		t.Fatal(got)
	}
	// The test binary isn't fennec-terminal: left as it is.
	if got := selfCommand("fennec-terminal sense ci --repo o/n"); got != "fennec-terminal sense ci --repo o/n" {
		t.Fatal(got)
	}
}

// FEN-467: a watcher that reaches its end time tells clients when as a
// timestamp, so they show it in the person's time zone, not as UTC text.
func TestWatcherEndTimeReachesClientsAsATimestamp(t *testing.T) {
	s, p, _ := watcherBoard(t)
	until := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	declare(t, s, p.ID, board.Watcher{Name: "deploy", Title: "Deploy", Watch: board.WatchSource{Kind: board.WatchTimer},
		Every: board.Span(time.Hour), Retire: board.RetireRule{Until: &until}})
	f, _ := s.Watchers(p.ID)
	at := until.Add(time.Minute)
	if _, err := (Watcher{Store: s, Project: p.ID, Decl: *f.Find("deploy"), Now: func() time.Time { return at }}).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	feed, err := s.Ingestions(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	var retired *board.IngestionEvent
	for i, e := range feed.Events {
		if e.Code == "retired" {
			retired = &feed.Events[i]
		}
	}
	if retired == nil || retired.Until == nil || !retired.Until.Equal(until) {
		t.Fatalf("retired event %+v", retired)
	}
	if strings.Contains(retired.Detail, "UTC") || strings.Contains(retired.Text, "UTC") {
		t.Fatalf("UTC text reaches the client: %+v", retired)
	}
}
