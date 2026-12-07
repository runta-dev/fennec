package threadrunner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"fennec/internal/board"
	"fennec/internal/ingestion"
)

// Declared watchers (FEN-441): the owner agent's own watchers, as the person
// approved them (board.Watcher). Each runs as an ingestion under the same
// supervisor as the board patrol, so they add no timer or goroutine of their
// own while idle: the supervisor's 15 s round starts a check when one is due.
// A check is cheap (a thread's status from the board, a timer, or the
// command the person approved); it wakes the owner agent with a quiet
// message only when its wake rule holds, and retires the watcher when a
// retire rule does.

// Watcher is one declared watcher as an ingestion.
type Watcher struct {
	Store         board.Store
	Project       string
	Decl          board.Watcher
	Now           func() time.Time
	Execute       func(context.Context, []string, string) ([]byte, error)
	ExecuteScript func(context.Context, board.Watcher, string, string, []string, io.Writer, io.Writer) error
	// script is a script trigger's state across its runs (crash backoff,
	// fire rate); set when it is registered.
	script *scriptState
	// Logf writes to its log in the supervisor (shown in its details).
	Logf func(format string, args ...any)
}

func (w Watcher) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

func NewWatcher(store board.Store, project string, declaration board.Watcher) Watcher {
	return Watcher{Store: store, Project: project, Decl: declaration, script: &scriptState{}}
}

// Spec registers it on its cadence; its first check waits First (else
// Every) after it became active, or Every after its last check, so a restart
// of the thread service doesn't check everything at once. It has no
// idle/volume checks: a watcher that sees nothing is doing its job.
func (w Watcher) Spec() ingestion.Spec {
	d := w.Decl
	if d.Watch.Kind == board.WatchScript {
		return w.scriptSpec()
	}
	maxRun := 30 * time.Second
	if d.Watch.Kind == board.WatchCommand {
		maxRun = min(max(d.Every.D()/2, time.Minute), 5*time.Minute)
	}
	return ingestion.Spec{Name: d.Name, Project: w.Project, Title: d.Title, Cadence: d.Every.D(), MaxRun: maxRun,
		ProbeTimeout: 10 * time.Second, LowRatio: -1, Start: d.NextCheck()}
}

func (w Watcher) command(run string) ingestion.Command {
	if w.Execute == nil {
		run = selfCommand(run)
	}
	return ingestion.Command{Def: w.Spec(), RunArgs: []string{"sh", "-c", run}, Dir: w.Decl.Watch.Dir, Execute: w.Execute}
}

// selfCommand runs a command that starts with "fennec-terminal " (a
// ready-made sensor, #546) with this very binary: the thread service's PATH
// doesn't have it, and the sensor should match the service's version.
func selfCommand(run string) string {
	const name = "fennec-terminal "
	if !strings.HasPrefix(run, name) {
		return run
	}
	self, err := os.Executable()
	if err != nil || filepath.Base(self) != "fennec-terminal" {
		return run
	}
	return "'" + strings.ReplaceAll(self, "'", `'\''`) + "' " + strings.TrimPrefix(run, name)
}

// Probe checks a command watcher's probe, and that a thread watcher's
// thread still exists.
func (w Watcher) Probe(ctx context.Context) error {
	switch w.Decl.Watch.Kind {
	case board.WatchCommand:
		if w.Decl.Watch.Probe == "" {
			return nil
		}
		return ingestion.Command{ProbeArgs: []string{"sh", "-c", w.Decl.Watch.Probe}, Dir: w.Decl.Watch.Dir, Execute: w.Execute}.Probe(ctx)
	case board.WatchThread:
		_, err := w.thread()
		return err
	}
	return nil
}

func (w Watcher) thread() (board.Request, error) {
	p, err := w.Store.Project(w.Project)
	if err != nil {
		return board.Request{}, err
	}
	ref := strings.TrimSpace(w.Decl.Watch.Ref)
	if len(ref) > len(p.Key)+1 && strings.EqualFold(ref[:len(p.Key)+1], p.Key+"-") {
		ref = ref[len(p.Key)+1:]
	}
	var n int
	if _, err := fmt.Sscanf(strings.TrimPrefix(ref, "#"), "%d", &n); err != nil || n < 1 {
		return board.Request{}, fmt.Errorf("%q is not a thread of this project", w.Decl.Watch.Ref)
	}
	return w.Store.Request(w.Project, n)
}

// statusName is a thread status as people say it.
func statusName(s string) string {
	switch s {
	case board.Resolved:
		return "done"
	case board.NeedsYou:
		return "needs-you"
	}
	return s
}

// Run is one check.
func (w Watcher) Run(ctx context.Context) (ingestion.Result, error) {
	// The declaration as it is now (stats included); the supervisor holds
	// the one it was registered with.
	f, err := w.Store.Watchers(w.Project)
	if err != nil {
		return ingestion.Result{}, err
	}
	cur := f.Find(w.Decl.Name)
	if cur == nil || cur.State != board.WatcherActive {
		return ingestion.Result{Output: "retired"}, nil
	}
	d := *cur
	w.Decl = d
	now := w.now()
	if why, until := expired(d, now); why != "" {
		w.retire(why, until)
		return ingestion.Result{Output: "retired: " + why}, nil
	}

	if d.Watch.Kind == board.WatchScript {
		if w.Execute != nil && w.ExecuteScript == nil {
			return ingestion.Result{}, fmt.Errorf("streaming scripts require a remote streaming executor")
		}
		return w.runScript(ctx, d)
	}

	var res ingestion.Result
	seen, saw := "", ""
	threadDone := false
	switch d.Watch.Kind {
	case board.WatchTimer:
		res.Items, saw = 1, "time's up"
	case board.WatchThread:
		req, err := w.thread()
		if err != nil {
			w.Store.RecordWatcherCheck(w.Project, d.Name, 0, "", false, true)
			return res, err
		}
		seen = statusName(req.Status)
		threadDone = req.Status == board.Resolved
		saw = fmt.Sprintf("%s is %s (%s)", d.Watch.Ref, seen, req.Title)
		res.Items = 1
	case board.WatchCommand:
		out, err := w.command(d.Watch.Run).Run(ctx)
		res = out
		if err != nil {
			w.Store.RecordWatcherCheck(w.Project, d.Name, 0, "", false, true)
			return res, err
		}
		sum := sha256.Sum256([]byte(out.Output))
		seen = hex.EncodeToString(sum[:8])
		saw = fmt.Sprintf("%d item(s); output:\n%s", out.Items, out.Output)
	}

	wake := false
	first := d.Stats.Checks == 0 && d.Stats.Seen == ""
	switch d.Wake.On {
	case board.WakeEvery:
		wake = true
	case board.WakeChange:
		wake = !first && seen != d.Stats.Seen
	case board.WakeItems:
		wake = res.Items > 0
	case board.WakeStatus:
		statuses, _ := board.ThreadStatuses(d.Wake.Statuses)
		names := make([]string, 0, len(statuses))
		for _, s := range statuses {
			names = append(names, statusName(s))
		}
		// Entering one of them, not every check while it stays there.
		wake = slices.Contains(names, seen) && seen != d.Stats.Seen
	}
	if wake && d.Fix != nil {
		// #546: a standing fix files its own thread; the owner agent isn't
		// woken. A failure already being fixed files nothing.
		r, err := w.Store.FileFix(w.Project, d.Name, res.Output)
		switch {
		case err != nil:
			log.Printf("watcher %s/%s: fix: %v", w.Project, d.Name, err)
			wake = false
		case r.Filed == 0:
			wake = false
			saw = fmt.Sprintf("nothing new to file (%d already being fixed)", len(r.Covered))
		default:
			saw = fmt.Sprintf("filed #%d for %d failure(s)", r.Filed, len(r.New))
		}
	} else if wake {
		if err := w.wake(d, saw, now); err != nil {
			log.Printf("watcher %s/%s: wake owner: %v", w.Project, d.Name, err)
			wake = false
		}
	}
	after, err := w.Store.RecordWatcherCheck(w.Project, d.Name, res.Items, seen, wake, false)
	if err != nil {
		return res, err
	}
	switch {
	case d.Retire.Wakes > 0 && after.Stats.Wakes >= d.Retire.Wakes:
		w.retire(fmt.Sprintf("woke Fennec %d time(s)", after.Stats.Wakes), nil)
	case d.Retire.ThreadDone && threadDone:
		w.retire(d.Watch.Ref+" is done", nil)
	}
	if res.Output == "" {
		res.Output = saw
	}
	return res, nil
}

// expired says which time rule retires d now, if any, and the end time
// when that rule is one. FEN-467: the time goes to clients as a timestamp,
// so they show it in the person's own time zone, never as "UTC" text.
func expired(d board.Watcher, now time.Time) (string, *time.Time) {
	if d.Retire.Until != nil && !now.Before(*d.Retire.Until) {
		return "reached " + d.Retire.Until.UTC().Format(time.RFC3339), d.Retire.Until
	}
	if d.Retire.After > 0 && d.Activated != nil && now.Sub(*d.Activated) >= d.Retire.After.D() {
		return "ran its " + d.Retire.After.String(), nil
	}
	return "", nil
}

func (w Watcher) retire(why string, until *time.Time) {
	ok, err := w.Store.RetireWatcher(w.Project, w.Decl.Name, why)
	if err != nil {
		log.Printf("watcher %s/%s: retire: %v", w.Project, w.Decl.Name, err)
		return
	}
	if ok {
		w.Store.AddIngestionEvent(w.Project, board.IngestionEvent{Ingestion: w.Decl.Name, Kind: board.IngestionHealth,
			Text: w.Decl.Title + " retired: " + why, Code: "retired", Detail: why, Until: until})
	}
}

// wake hands the owner agent what the watcher saw, with what it asked to
// be told when it declared it.
func (w Watcher) wake(d board.Watcher, saw string, now time.Time) error {
	var b strings.Builder
	fmt.Fprintf(&b, "## Watcher %s (%s) woke you\n\n", d.Title, d.Name)
	fmt.Fprintf(&b, "Watches: %s, every %s; wakes on %s.\n", d.WatchLine(), d.Every, d.Wake.On)
	if d.Why != "" {
		fmt.Fprintf(&b, "Why you asked for it: %s\n", d.Why)
	}
	fmt.Fprintf(&b, "Saw: %s\n", saw)
	if d.Wake.Note != "" {
		fmt.Fprintf(&b, "What you asked to do now: %s\n", d.Wake.Note)
	}
	wakes := d.Stats.Wakes + 1
	loc := time.UTC
	if p, err := w.Store.Project(w.Project); err == nil {
		loc = p.Location()
	}
	fmt.Fprintf(&b, "This is wake %d; it retires %s.\n", wakes, d.RetireLine(loc))
	n := 0
	if d.Watch.Kind == board.WatchThread {
		if req, err := w.thread(); err == nil {
			n = req.Number
		}
	}
	_, err := w.Store.WakeOwner(w.Project, board.OwnerWake{Ingestion: d.Name, Kind: "watcher", Ref: d.Watch.Ref, Number: n,
		Finding: d.Title + ": " + firstLine(saw)}, b.String())
	if err == nil {
		w.Store.AddIngestionEvent(w.Project, board.IngestionEvent{Ingestion: d.Name, Kind: board.IngestionFinding,
			Ref: d.Watch.Ref, Number: n, Text: d.Title + ": " + firstLine(saw), Code: "watcher", Detail: firstLine(saw)})
	}
	return err
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if r := []rune(s); len(r) > 160 {
		return string(r[:160]) + "…"
	}
	return s
}

// watcherSync registers each project's active declared watchers with the
// supervisor (again when a declaration's Rev changed); keys it no longer
// marks wanted are unregistered by RunPatrols. A project's watchers.json is
// read only when its stamp changed.
type watcherSync struct {
	regs   map[string]int // supervisor key → registered Rev
	stamps map[string]string
}

func (ws *watcherSync) sync(sup *ingestion.Supervisor, store board.Store, projects []string, want map[string]bool) {
	if ws.regs == nil {
		ws.regs, ws.stamps = map[string]int{}, map[string]string{}
	}
	live := map[string]bool{}
	for _, p := range projects {
		live[p] = true
		prefix := p + "/"
		stamp := store.WatchersStamp(p)
		if _, read := ws.stamps[p]; read && stamp == ws.stamps[p] {
			for k := range ws.regs {
				if strings.HasPrefix(k, prefix) {
					want[k] = true
				}
			}
			continue
		}
		f, err := store.Watchers(p)
		if err != nil {
			log.Printf("watchers %s: %v", p, err)
			continue
		}
		ws.stamps[p] = stamp
		old := map[string]int{}
		for k, rev := range ws.regs {
			if strings.HasPrefix(k, prefix) {
				old[k] = rev
				delete(ws.regs, k)
			}
		}
		for _, d := range f.Active() {
			wt := NewWatcher(store, p, d)
			key0 := p + "/" + d.Name
			wt.Logf = func(format string, args ...any) { sup.Logf(key0, format, args...) }
			key := wt.Spec().Key()
			want[key] = true
			rev, had := old[key]
			if had && rev == d.Rev {
				ws.regs[key] = rev
				continue
			}
			if had {
				sup.Unregister(key)
			}
			sup.Register(wt)
			ws.regs[key] = d.Rev
		}
	}
	for p := range ws.stamps {
		if !live[p] {
			delete(ws.stamps, p)
		}
	}
	for k := range ws.regs {
		if !want[k] {
			delete(ws.regs, k)
		}
	}
}
