package threadscheduler

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/ingestion"
)

func TestParseScriptLine(t *testing.T) {
	for _, c := range []struct {
		line          string
		ok, fire, ret bool
		summary, next string
	}{
		{"FIRE disk at 91%", true, true, false, "disk at 91%", ""},
		{"FIRE", true, true, false, "", ""},
		{"NEXT 2h", true, false, false, "", "2h"},
		{"RETIRE done", true, false, true, "", ""},
		{`{"fire":"CI failed","link":"https://x","key":"7"}`, true, true, false, "CI failed", ""},
		{`{"fire":true}`, true, true, false, "", ""},
		{`{"next":"30m"}`, true, false, false, "", "30m"},
		{`{"retire":true}`, true, false, true, "", ""},
		{`{"fire":false,"level":"info"}`, false, false, false, "", ""},
		{`{"msg":"just a json log"}`, false, false, false, "", ""},
		{"fired the build", false, false, false, "", ""},
		{"firewall up", false, false, false, "", ""},
	} {
		l, ok := parseScriptLine(c.line)
		if ok != c.ok || l.fire != c.fire || l.retire != c.ret || l.summary != c.summary || l.Next != c.next {
			t.Errorf("%q → ok %v %+v", c.line, ok, l)
		}
	}
}

func script(t *testing.T, s board.Store, p string, w board.Watcher) Watcher {
	t.Helper()
	w.Watch.Kind = board.WatchScript
	d := declare(t, s, p, w)
	return Watcher{Store: s, Project: p, Decl: d, script: &scriptState{}}
}

func runOnce(t *testing.T, w Watcher) (ingestion.Result, error) {
	t.Helper()
	f, _ := w.Store.Watchers(w.Project)
	w.Decl = *f.Find(w.Decl.Name)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return w.Run(ctx)
}

// A polled bash check: fires with a key; the same key polled again stays
// quiet; NEXT sets when it runs again; the env tells it who it is.
func TestScriptTriggerPolledFiresOncePerKey(t *testing.T) {
	s, p, _ := watcherBoard(t)
	w := script(t, s, p.ID, board.Watcher{Name: "disk", Title: "Disk", Wake: board.WakeRule{Note: "free some space"},
		Watch: board.WatchSource{Run: `echo "checking $FENNEC_TRIGGER in $FENNEC_PROJECT"; test -d "$FENNEC_TRIGGER_STATE" || exit 3; ` +
			`echo '{"fire":"disk at 91%","key":"day-1","detail":"/ 91% used","data":{"pct":91}}'; echo NEXT 2h`}})
	spec := w.Spec()
	if spec.MaxRun != 0 || spec.Cadence != 0 || time.Since(spec.Start) > time.Minute {
		t.Fatalf("a new script runs at once and may run long: %+v", spec)
	}
	res, err := runOnce(t, w)
	if err != nil || res.Items != 1 || res.Next != 2*time.Hour || !strings.Contains(res.Output, "checking disk in "+p.ID) {
		t.Fatalf("run %+v %v", res, err)
	}
	wakes := quietWakes(t, s, p.ID)
	if len(wakes) != 1 || wakes[0].Wake.Ingestion != "disk" || !strings.Contains(wakes[0].Body, "It reported: disk at 91%") ||
		!strings.Contains(wakes[0].Body, "/ 91% used") || !strings.Contains(wakes[0].Body, `"pct":91`) || !strings.Contains(wakes[0].Body, "free some space") {
		t.Fatalf("wakes %+v", wakes)
	}
	if res, err = runOnce(t, w); err != nil || res.Items != 0 || len(quietWakes(t, s, p.ID)) != 1 {
		t.Fatalf("the same key fired again: %+v %v", res, err)
	}
	f, _ := s.Watchers(p.ID)
	d := f.Find("disk")
	if d.Stats.Checks != 2 || d.Stats.Wakes != 1 || d.Stats.Next == nil || time.Until(*d.Stats.Next) < time.Hour {
		t.Fatalf("stats %+v", d.Stats)
	}
	// A restart of the thread service keeps its NEXT.
	if st := (Watcher{Store: s, Project: p.ID, Decl: *d}).Spec().Start; !st.Equal(*d.Stats.Next) {
		t.Fatalf("start %v, next %v", st, d.Stats.Next)
	}
	log, _ := os.ReadFile(filepath.Join(s.TriggerDir(p.ID, "disk"), "output.log"))
	if !strings.Contains(string(log), "checking disk") {
		t.Fatalf("log %q", log)
	}
}

// A crash is a failed run restarted after a backoff that doubles; RETIRE
// ends the trigger for good.
func TestScriptTriggerCrashBacksOffAndRetireEnds(t *testing.T) {
	s, p, _ := watcherBoard(t)
	w := script(t, s, p.ID, board.Watcher{Name: "flaky", Title: "Flaky", Watch: board.WatchSource{Run: `echo oops >&2; exit 2`}})
	res, err := runOnce(t, w)
	if err == nil || res.Next != 15*time.Second || !strings.Contains(err.Error(), "oops") {
		t.Fatalf("crash 1: %+v %v", res, err)
	}
	if res, _ = runOnce(t, w); res.Next != 30*time.Second {
		t.Fatalf("crash 2: %+v", res)
	}
	r := script(t, s, p.ID, board.Watcher{Name: "once", Title: "Once", Watch: board.WatchSource{Run: `echo "FIRE time to recheck"; echo "RETIRE rechecked"; sleep 30`}})
	start := time.Now()
	res, err = runOnce(t, r)
	if err != nil || res.Items != 1 || time.Since(start) > 10*time.Second {
		t.Fatalf("retire: %+v %v (took %s)", res, err, time.Since(start))
	}
	f, _ := s.Watchers(p.ID)
	if d := f.Find("once"); d.State != board.WatcherRetired || d.RetiredWhy != "rechecked" {
		t.Fatalf("%+v", d)
	}
}

// A long-running process fires while it runs, and the supervisor counts it
// healthy while it is alive (no max run, no missing heartbeat).
func TestScriptTriggerLongRunningFiresWhileAlive(t *testing.T) {
	s, p, _ := watcherBoard(t)
	logFile := filepath.Join(t.TempDir(), "app.log")
	os.WriteFile(logFile, nil, 0600)
	w := script(t, s, p.ID, board.Watcher{Name: "errors", Title: "Errors",
		Watch: board.WatchSource{Run: `tail -n0 -F ` + logFile + ` | while read -r l; do case "$l" in *ERROR*) echo "FIRE $l";; esac; done`}})
	// The clock is read by the supervisor's probe goroutines too.
	var now atomic.Int64
	now.Store(time.Now().UnixNano())
	sup := &ingestion.Supervisor{Now: func() time.Time { return time.Unix(0, now.Load()) }}
	sup.Register(w)
	sup.Check(context.Background())
	defer sup.Unregister(w.Spec().Key())
	time.Sleep(500 * time.Millisecond)
	f, _ := os.OpenFile(logFile, os.O_APPEND|os.O_WRONLY, 0600)
	f.WriteString("ok\nERROR db down\n")
	f.Close()
	deadline := time.Now().Add(10 * time.Second)
	for len(quietWakes(t, s, p.ID)) == 0 && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	wakes := quietWakes(t, s, p.ID)
	if len(wakes) != 1 || !strings.Contains(wakes[0].Body, "It reported: ERROR db down") {
		t.Fatalf("wakes %+v", wakes)
	}
	now.Add(int64(6 * time.Hour))
	sup.Check(context.Background())
	if st := sup.Status(p.ID); len(st) != 1 || st[0].Health != ingestion.OK || st[0].Running.IsZero() {
		t.Fatalf("a live process is healthy: %+v", st)
	}
}

// #546 on a script: a fire files the fix with the failures, the link and the
// detail, instead of waking the owner agent; the same run doesn't file twice.
func TestScriptTriggerStandingFixGetsTheDetails(t *testing.T) {
	s, p, _ := watcherBoard(t)
	line := `{"fire":"CI failed on main: Check","key":"run-42","link":"https://github.com/o/r/actions/runs/42",` +
		`"failures":["Check / test: go test ./internal/x TestY"],"detail":"failed jobs: Check / test (step: go test)"}`
	w := script(t, s, p.ID, board.Watcher{Name: "ci", Title: "CI", Fix: &board.FixRule{Title: "Fix CI on main"},
		Watch: board.WatchSource{Run: "echo '" + line + "'"}, Every: board.Span(10 * time.Minute)})
	if spec := w.Spec(); spec.MaxRun != 5*time.Minute || spec.Cadence != 10*time.Minute {
		t.Fatalf("a polled check has a max run: %+v", spec)
	}
	res, err := runOnce(t, w)
	if err != nil || res.Items != 1 || res.Next != 10*time.Minute || len(quietWakes(t, s, p.ID)) != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	reqs, _ := s.Requests(p.ID)
	n := 0
	for _, r := range reqs {
		if strings.HasPrefix(r.Title, "Fix CI on main") {
			n = r.Number
		}
	}
	fix, err := s.Request(p.ID, n)
	if err != nil {
		t.Fatalf("no fix filed: %+v", reqs)
	}
	body := fix.Messages[0].Body
	for _, want := range []string{"go test ./internal/x TestY", "https://github.com/o/r/actions/runs/42", "failed jobs: Check / test (step: go test)"} {
		if !strings.Contains(body, want) {
			t.Fatalf("fix body lacks %q:\n%s", want, body)
		}
	}
	if res, _ = runOnce(t, w); res.Items != 0 {
		t.Fatal("the same failed run filed twice")
	}
	// FEN-466: recorded as filed, in the activity and the ledger.
	feed, _ := s.Ingestions(p.ID)
	var fired []board.IngestionEvent
	for _, e := range feed.Events {
		if e.Ingestion == "ci" && e.Code == "fix" {
			fired = append(fired, e)
		}
	}
	if len(fired) != 1 || fired[0].Verb != board.FixFiled || fired[0].Number != n || fired[0].Ref != fmt.Sprintf("FEN-%d", n) {
		t.Fatalf("filed fire: %+v", fired)
	}
	book, _ := s.WatcherBook(p.ID)
	if l := book.Ledger["ci"]; l == nil || l.Fired != 1 || l.Acted != 1 {
		t.Fatalf("ledger: %+v", l)
	}
}

// FEN-466, as seen on ci-main-standing-fix: while the thread it was learned
// from (FEN-455) was open, two CI fires were handed to it and recorded
// nowhere but the script's log: no activity, ledger "fired 0", no time on
// the Triggers row. Every fire is in the activity (what fired it, what
// Fennec did) and the ledger, handed over or filed.
func TestScriptStandingFixRecordsEveryFire(t *testing.T) {
	s, p, open := watcherBoard(t) // FEN-1, working
	fire := func(run string) string {
		return `{"fire":"CI failed on main: Check","key":"` + run + `","link":"https://github.com/o/r/actions/runs/` + run + `",` +
			`"failures":["Check / check: make test"]}`
	}
	w := script(t, s, p.ID, board.Watcher{Name: "ci", Title: "CI", From: fmt.Sprintf("FEN-%d", open.Number),
		Fix: &board.FixRule{Title: "Fix CI on main"}, Watch: board.WatchSource{Run: "echo '" + fire("41") + "'"}, Every: board.Span(10 * time.Minute)})
	res, err := runOnce(t, w)
	if err != nil || res.Items != 1 {
		t.Fatalf("a fire handed to the open thread still counts: %+v %v", res, err)
	}
	if reqs, _ := s.Requests(p.ID); len(reqs) != 1 {
		t.Fatalf("filed while FEN-%d is open: %d threads", open.Number, len(reqs))
	}
	fires := func() []board.IngestionEvent {
		feed, _ := s.Ingestions(p.ID)
		var out []board.IngestionEvent
		for _, e := range feed.Events {
			if e.Ingestion == "ci" && e.Code == "fix" {
				out = append(out, e)
			}
		}
		return out
	}
	got := fires()
	if len(got) != 1 || got[0].Verb != board.FixHanded || got[0].Ref != "FEN-1" || got[0].Number != 1 ||
		!strings.HasPrefix(got[0].Detail, "CI failed on main: Check\n") || !strings.Contains(got[0].Detail, "make test") {
		t.Fatalf("handed fire: %+v", got)
	}
	book, _ := s.WatcherBook(p.ID)
	if l := book.Ledger["ci"]; l == nil || l.Fired != 1 || l.Acted != 1 || l.LastFired.IsZero() {
		t.Fatalf("ledger: %+v", l)
	}
	// The same run polled again: nothing new anywhere.
	if res, _ = runOnce(t, w); res.Items != 0 || len(fires()) != 1 {
		t.Fatalf("the same run recorded twice: %+v", fires())
	}
	// Once FEN-1 is done the next run is filed (TestScriptTriggerStandingFixGetsTheDetails).
}

// The bug seen on ci-main-standing-fix: an approved change to every waited
// for the old first check. A change takes effect at once.
func TestApprovedChangeRunsAtOnce(t *testing.T) {
	s, p, _ := watcherBoard(t)
	d := declare(t, s, p.ID, board.Watcher{Name: "ci", Title: "CI", Watch: board.WatchSource{Kind: board.WatchCommand, Run: "echo 0"},
		Every: board.Span(time.Hour), First: board.Span(6 * time.Hour)})
	if st := (Watcher{Decl: d}).Spec().Start; time.Until(st) < 5*time.Hour {
		t.Fatalf("a new older watcher keeps its first delay: %v", st)
	}
	next := d
	next.Every = board.Span(10 * time.Minute)
	m, err := s.ProposeWatcher(p.ID, board.ProposeUpdate, next, "every 10 min", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DecideWatcher(p.ID, m.ID, board.DecideApprove, "shiqi", ""); err != nil {
		t.Fatal(err)
	}
	f, _ := s.Watchers(p.ID)
	got := *f.Find("ci")
	if st := (Watcher{Decl: got}).Spec().Start; time.Until(st) > time.Minute || got.First != 0 {
		t.Fatalf("approved change starts %v (first %s)", st, got.First)
	}
}

// Any runtime: a python file run by its #! line, and node when present.
func TestScriptTriggerAnyRuntime(t *testing.T) {
	s, p, _ := watcherBoard(t)
	py := "#!/usr/bin/env python3\nimport json, os\nprint(json.dumps({'fire': 'from python', 'key': os.environ['FENNEC_TRIGGER']}))\n"
	w := script(t, s, p.ID, board.Watcher{Name: "py", Title: "Py", Watch: board.WatchSource{Files: map[string]string{"check.py": py}}})
	if res, err := runOnce(t, w); err != nil || res.Items != 1 {
		t.Fatalf("python: %+v %v", res, err)
	}
	if _, err := exec.LookPath("node"); err != nil {
		if _, err := os.Stat(filepath.Join(os.Getenv("HOME"), ".local/fennec/node/bin/node")); err != nil {
			t.Skip("no node here")
		}
	}
	js := "console.log(JSON.stringify({fire: 'from node', link: 'https://example.com'}))\n"
	n := script(t, s, p.ID, board.Watcher{Name: "js", Title: "Js", Watch: board.WatchSource{Run: "node watch.js", Files: map[string]string{"watch.js": js}}})
	if res, err := runOnce(t, n); err != nil || res.Items != 1 {
		t.Fatalf("node: %+v %v", res, err)
	}
	if wakes := quietWakes(t, s, p.ID); len(wakes) != 2 || !strings.Contains(wakes[1].Body, "Link: https://example.com") {
		t.Fatalf("%+v", wakes)
	}
}
