package board

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func ciFix() Watcher {
	return Watcher{Name: "ci-main", Title: "CI on main", What: "Looks at the latest CI run on main",
		Watch: WatchSource{Kind: WatchCommand, Run: "fennec-terminal sense ci --repo o/n"}, Every: Span(30 * time.Minute),
		From: "FEN-1", Fix: &FixRule{Title: "Fix CI on main", Brief: "Make CI on main pass.",
			Known: []string{"go test ./internal/cloudops TestOperationsGolden (FEN-450)"}}}
}

func TestFixWatcherFilesOnceAndAgainWhenItComesBack(t *testing.T) {
	s, p := watcherProject(t)
	doneFirst(t, s, p.ID) // the one-off FEN-1 is done: the trigger takes over
	if _, err := s.ProposeWatcher(p.ID, ProposeCreate, ciFix(), "You had me fix CI (FEN-1): from now on I file the fix myself.", 0); err != nil {
		t.Fatal(err)
	}
	out := "check-english: desktop/src/app/segment_slide.rs:14\thttps://github.com/o/n/actions/runs/1\nmake check: gofmt\thttps://github.com/o/n/actions/runs/1\n2\n"
	res, err := s.FileFix(p.ID, "ci-main", out)
	if err != nil || res.Filed == 0 || len(res.New) != 3 {
		t.Fatalf("first: %+v %v", res, err)
	}
	r, _ := s.Request(p.ID, res.Filed)
	body := r.Messages[0].Body
	for _, want := range []string{"segment_slide.rs:14", "actions/runs/1", "TestOperationsGolden", "Learned from FEN-1", "Make CI on main pass."} {
		if !strings.Contains(body, want) {
			t.Fatalf("body lacks %q:\n%s", want, body)
		}
	}
	if r.Author != "shiqi" || r.Trigger != "ci-main" {
		t.Fatalf("author %q, trigger %q", r.Author, r.Trigger)
	}
	// The same failures in a later run (another link): already being fixed.
	again := strings.ReplaceAll(out, "runs/1", "runs/2")
	res2, err := s.FileFix(p.ID, "ci-main", again)
	if err != nil || res2.Filed != 0 || len(res2.Covered) != 2 {
		t.Fatalf("second: %+v %v", res2, err)
	}
	// FEN-835: a new failure beside them goes to the open thread, not a
	// second one.
	res3, _ := s.FileFix(p.ID, "ci-main", "go test ./internal/x TestY\t\n"+again)
	if res3.Filed != 0 || len(res3.New) != 0 || res3.Covered["go test ./internal/x TestY"] != res.Filed {
		t.Fatalf("third: %+v", res3)
	}
	if r, _ := s.Request(p.ID, res.Filed); !strings.Contains(r.Messages[len(r.Messages)-1].Body, "TestY") {
		t.Fatalf("not handed to the open thread: %+v", r.Messages[len(r.Messages)-1])
	}
	if res3b, _ := s.FileFix(p.ID, "ci-main", "go test ./internal/x TestY\t\n"+again); res3b.Filed != 0 || len(res3b.Covered) != 3 {
		t.Fatalf("third again: %+v", res3b)
	}
	// The first thread done, the failure comes back: filed again, naming it.
	first, _ := s.Request(p.ID, res.Filed)
	first.Status = Review // as if its agent reported
	if err := writeJSON(s.requestPath(p.ID, res.Filed), first); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Change(p.ID, res.Filed, Resolved); err != nil {
		t.Fatal(err)
	}
	res4, _ := s.FileFix(p.ID, "ci-main", again)
	if res4.Filed == 0 || res4.Again["make check: gofmt"] != res.Filed {
		t.Fatalf("back again: %+v", res4)
	}
	// #572: the channel heard nothing; the trigger's activity has each.
	c, _ := s.Main(p.ID)
	for _, m := range c.Messages {
		if m.Agent && m.Proposal == nil { // the notice of the trigger itself is fine
			t.Fatalf("posted to the channel: %+v", m)
		}
	}
	// FEN-466: the fire handed to the open thread too.
	feed, _ := s.Ingestions(p.ID)
	var verbs []string
	for _, e := range feed.Events {
		if e.Ingestion == "ci-main" && e.Code == "fix" {
			verbs = append(verbs, e.Verb)
		}
	}
	if strings.Join(verbs, " ") != "filed handed handed filed" {
		t.Fatalf("activity: %v", verbs)
	}
	// #574: fixed twice, back a third time: raised as demand for a root
	// fix, not filed again.
	r4, _ := s.Request(p.ID, res4.Filed)
	r4.Status = Review
	writeJSON(s.requestPath(p.ID, res4.Filed), r4)
	if _, err := s.Change(p.ID, res4.Filed, Resolved); err != nil {
		t.Fatal(err)
	}
	res5, _ := s.FileFix(p.ID, "ci-main", again)
	if res5.Filed != 0 || len(res5.Root) != 2 {
		t.Fatalf("root: %+v", res5)
	}
	b0, _ := s.WatcherBook(p.ID)
	if b0.Demand == nil || len(b0.Demand.Pending) == 0 || b0.Demand.Pending[len(b0.Demand.Pending)-1].Kind != "fix_recurring" {
		t.Fatalf("no demand review asked for: %+v", b0.Demand)
	}
	// Seen again while that waits: still not filed.
	if res6, _ := s.FileFix(p.ID, "ci-main", again); res6.Filed != 0 || len(res6.Root) != 2 {
		t.Fatalf("again: %+v", res6)
	}
	b, _ := s.WatcherBook(p.ID)
	// Five fires (the root one seen again is the same news, once).
	if l := b.Ledger["ci-main"]; l == nil || l.Fired != 5 || l.Acted != 5 {
		t.Fatalf("ledger %+v", b.Ledger["ci-main"])
	}
}

func TestFixNeedsAnItemsCommand(t *testing.T) {
	w := ciFix()
	w.Watch = WatchSource{Kind: WatchTimer}
	w.Wake.On = ""
	if err := w.Normalize(); err == nil {
		t.Fatal("a timer took fix")
	}
	w = ciFix()
	w.Fix.Title = ""
	if err := w.Normalize(); err == nil {
		t.Fatal("fix without a title")
	}
}

func TestFixSignatureDropsWhatChangesBetweenRuns(t *testing.T) {
	a := FixSignature("go test ./x TestA failed in 1.2s at https://github.com/o/n/actions/runs/123 (sha 0e9b63c89e577a81eba35d6c2810d2b7f0418832)")
	b := FixSignature("go test ./x TestA failed in 3.4s at https://github.com/o/n/actions/runs/456 (sha 073e1242daa0ba24c563e375be6f765270da1ef7)")
	if a != b {
		t.Fatalf("%q != %q", a, b)
	}
}

func demandIdea(key string) DemandIdea {
	return DemandIdea{Key: key, Source: DemandTail, Title: "Fix the watcher crash at shutdown",
		Evidence: []DemandEvidence{{Ref: "FEN-1", Text: "watch_linux.go panics now and then when a test ends"}}}
}

func TestDemandCardFilesTheThreadOnApproval(t *testing.T) {
	s, p := watcherProject(t)
	m, err := s.ProposeDemand(p.ID, demandIdea("tail:watch_linux.go"), "Close the inotify fd only after the reader stopped.", 0)
	if err != nil {
		t.Fatal(err)
	}
	if m.Proposal == nil || m.Proposal.Action != ProposeRequest || m.Proposal.Demand == nil {
		t.Fatalf("%+v", m.Proposal)
	}
	// The same key again is refused.
	if _, err := s.ProposeDemand(p.ID, demandIdea("tail:watch_linux.go"), "again", 0); err == nil {
		t.Fatal("proposed twice")
	}
	out, err := s.DecideWatcher(p.ID, m.ID, DecideApprove, "shiqi", "")
	if err != nil {
		t.Fatal(err)
	}
	n := out.Proposal.Demand.Thread
	r, err := s.Request(p.ID, n)
	if err != nil || r.Title != "Fix the watcher crash at shutdown" || !strings.Contains(r.Messages[0].Body, "FEN-1: watch_linux.go") || r.Trigger != DemandReviewName {
		t.Fatalf("%d %+v %v", n, r, err)
	}
	if _, err := s.DecideWatcher(p.ID, m.ID, DecideReject, "shiqi", ""); !errors.Is(err, ErrDecided) {
		t.Fatalf("decided twice: %v", err)
	}
	b, _ := s.WatcherBook(p.ID)
	if src := b.Demand.Sources[DemandTail]; src == nil || src.Fired != 1 || src.Accepted != 1 || src.Weight <= 0.99 {
		t.Fatalf("source %+v", b.Demand.Sources[DemandTail])
	}
	if c := b.Demand.Candidates["tail:watch_linux.go"]; c == nil || c.State != DemandAccepted {
		t.Fatalf("candidate %+v", c)
	}
	if l := b.Ledger[DemandReviewName]; l == nil || l.Accepted != 1 {
		t.Fatalf("ledger %+v", l)
	}
}

func TestDemandRejectionKeepsTheReasonAndLowersTheSource(t *testing.T) {
	s, p := watcherProject(t)
	m, err := s.ProposeDemand(p.ID, demandIdea("tail:x"), "Do x.", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DecideWatcher(p.ID, m.ID, DecideReject, "shiqi", ""); err != nil {
		t.Fatal(err)
	}
	// The reason, told afterwards (the "Say why" quote reply).
	out, err := s.DecideWatcher(p.ID, m.ID, DecideReject, "shiqi", "test-only race, not worth a thread")
	if err != nil || out.Proposal.Reason != "test-only race, not worth a thread" {
		t.Fatalf("%+v %v", out.Proposal, err)
	}
	b, _ := s.WatcherBook(p.ID)
	d := b.Demand
	if len(d.Rejected) != 1 || d.Rejected[0].Reason != "test-only race, not worth a thread" {
		t.Fatalf("rejected %+v", d.Rejected)
	}
	if w := d.SourceWeight(DemandTail); w >= 1 {
		t.Fatalf("weight %v", w)
	}
	_, taste, err := s.KnowledgeDoc(p.ID, TasteDoc)
	if err != nil || !strings.Contains(taste, `Rejected the proposal "Fix the watcher crash at shutdown": test-only race`) {
		t.Fatalf("taste:\n%s %v", taste, err)
	}
	// A title like the rejected one, under another key, is refused.
	if _, err := s.ProposeDemand(p.ID, demandIdea("tail:y"), "Do y.", 0); err == nil {
		t.Fatal("a rejected idea came back")
	}
}

func TestDemandCardsPerDay(t *testing.T) {
	s, p := watcherProject(t)
	for i := 0; i < DemandPerDay; i++ {
		idea := DemandIdea{Key: fmt.Sprintf("k%d", i), Title: fmt.Sprintf("Thing number %d to do", i), Evidence: []DemandEvidence{{Ref: "FEN-1", Text: "x"}}}
		if _, err := s.ProposeDemand(p.ID, idea, "Do it.", 0); err != nil {
			t.Fatal(err)
		}
	}
	idea := DemandIdea{Key: "one-more", Title: "Another unrelated idea", Evidence: []DemandEvidence{{Ref: "FEN-1", Text: "x"}}}
	if _, err := s.ProposeDemand(p.ID, idea, "Do it.", 0); !errors.Is(err, ErrDemandDay) {
		t.Fatalf("over the day's share: %v", err)
	}
}

// While the one-off thread it was learned from is open, a fix trigger files
// nothing: that thread works on it.
func TestFixWaitsForTheThreadItWasLearnedFrom(t *testing.T) {
	s, p := watcherProject(t)
	w := ciFix() // From FEN-1, still working
	w.Fix.Known = nil
	if _, err := s.ProposeWatcher(p.ID, ProposeCreate, w, "why", 0); err != nil {
		t.Fatal(err)
	}
	res, err := s.FileFix(p.ID, "ci-main", "make check: gofmt\t\n1\n")
	if err != nil || res.Filed != 0 || res.Covered["make check: gofmt"] != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	r, _ := s.Request(p.ID, 1)
	r.Status = Review
	writeJSON(s.requestPath(p.ID, 1), r)
	s.Change(p.ID, 1, Resolved)
	if res, _ := s.FileFix(p.ID, "ci-main", "make check: gofmt\t\n1\n"); res.Filed == 0 {
		t.Fatalf("after FEN-1 is done: %+v", res)
	}
}

// doneFirst marks FEN-1 done (through review, as its agent would).
func doneFirst(t *testing.T, s Store, project string) {
	t.Helper()
	r, _ := s.Request(project, 1)
	r.Status = Review
	if err := writeJSON(s.requestPath(project, 1), r); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Change(project, 1, Resolved); err != nil {
		t.Fatal(err)
	}
}
