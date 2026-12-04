package board

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"fennec/internal/ingestion"
)

func recheck(name string) Watcher {
	return Watcher{Name: name, Title: "Recheck FEN-1 tomorrow", What: "Looks at FEN-1 once more a day after it is done",
		Watch: WatchSource{Kind: WatchThread, Ref: "FEN-1"}, Every: Span(24 * time.Hour), Wake: WakeRule{On: WakeEvery, Note: "check the deploy"},
		Retire: RetireRule{Wakes: 1}, Expect: "once, tomorrow"}
}

func watcherProject(t *testing.T) (Store, Project) {
	t.Helper()
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Fennec"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRequest(p.ID, "shiqi", "Deploy fix", "Fix the deploy."); err != nil {
		t.Fatal(err)
	}
	return s, p
}

func TestCreateWatchersBeyondFormerProjectLimit(t *testing.T) {
	store, project := watcherProject(t)
	for index := 1; index <= 25; index++ {
		name := "recheck-" + strconv.Itoa(index)
		message, err := store.ProposeWatcher(project.ID, ProposeCreate, recheck(name), "Check the deploy", 0)
		if err != nil {
			t.Fatalf("create watcher %d: %v", index, err)
		}
		if proposal := card(t, store, project, message.ID); proposal.State != ProposalStarted {
			t.Fatalf("watcher %d did not start: %+v", index, proposal)
		}
	}
	file, err := store.Watchers(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(file.Active()); got != 25 {
		t.Fatalf("active watchers = %d, want 25", got)
	}
	if _, err := store.ProposeWatcher(project.ID, ProposeCreate, recheck("recheck-21"), "Duplicate", 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate watcher: %v", err)
	}
}

func TestSpanReadsDaysAndWritesThemBack(t *testing.T) {
	for in, want := range map[string]time.Duration{"7d": 7 * 24 * time.Hour, "1d12h": 36 * time.Hour, "90m": 90 * time.Minute, "2h30m": 150 * time.Minute, "": 0} {
		got, err := ParseSpan(in)
		if err != nil || got.D() != want {
			t.Fatalf("%q = %v, %v", in, got.D(), err)
		}
	}
	if _, err := ParseSpan("soon"); err == nil {
		t.Fatal("soon parsed")
	}
	data, _ := json.Marshal(struct{ Every Span }{Span(36 * time.Hour)})
	if string(data) != `{"Every":"1d12h"}` {
		t.Fatal(string(data))
	}
	var back struct{ Every Span }
	if json.Unmarshal(data, &back) != nil || back.Every.D() != 36*time.Hour {
		t.Fatal(back)
	}
}

func TestWatcherDeclarationIsChecked(t *testing.T) {
	bad := map[string]func(*Watcher){
		"name":       func(w *Watcher) { w.Name = "Bad Name" },
		"reserved":   func(w *Watcher) { w.Name = "board-patrol" },
		"title":      func(w *Watcher) { w.Title = "" },
		"no ref":     func(w *Watcher) { w.Watch.Ref = "" },
		"kind":       func(w *Watcher) { w.Watch.Kind = "inbox" },
		"too often":  func(w *Watcher) { w.Every = Span(time.Minute) },
		"items":      func(w *Watcher) { w.Wake.On = WakeItems },
		"statuses":   func(w *Watcher) { w.Wake = WakeRule{On: WakeStatus} },
		"timer wake": func(w *Watcher) { w.Watch = WatchSource{Kind: WatchTimer}; w.Wake.On = WakeChange },
		"done timer": func(w *Watcher) { w.Watch = WatchSource{Kind: WatchTimer}; w.Retire.ThreadDone = true },
	}
	for name, change := range bad {
		w := recheck("a")
		change(&w)
		if err := w.Normalize(); err == nil {
			t.Fatalf("%s: accepted %+v", name, w)
		}
	}
	w := recheck("a")
	w.Wake.On = ""
	if err := w.Normalize(); err != nil || w.Wake.On != WakeChange {
		t.Fatalf("default wake for a thread: %q, %v", w.Wake.On, err)
	}
}

func card(t *testing.T, s Store, p Project, id int) WatcherProposal {
	t.Helper()
	c, err := s.Main(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range c.Messages {
		if m.ID == id && m.Proposal != nil {
			if !m.Agent || strings.TrimSpace(m.Body) == "" {
				t.Fatalf("card %+v", m)
			}
			return *m.Proposal
		}
	}
	t.Fatalf("no card #%d", id)
	return WatcherProposal{}
}

func TestCreateStartsAtOnceWithANotice(t *testing.T) {
	s, p := watcherProject(t)
	m, err := s.ProposeWatcher(p.ID, ProposeCreate, recheck("fen-1-recheck"), "FEN-1 只能明天才知道部署是否成功。", 0)
	if err != nil {
		t.Fatal(err)
	}
	if pr := card(t, s, p, m.ID); pr.State != ProposalStarted || pr.Action != ProposeCreate || pr.At == nil || pr.Watcher.Expect != "once, tomorrow" {
		t.Fatalf("notice %+v", pr)
	}
	f, _ := s.Watchers(p.ID)
	w := f.Find("fen-1-recheck")
	if w == nil || w.State != WatcherActive || w.Activated == nil || w.Rev != 1 || w.Proposal != m.ID || len(f.Active()) != 1 {
		t.Fatalf("not started at once: %+v", w)
	}
	if _, err := s.ProposeWatcher(p.ID, ProposeCreate, recheck("fen-1-recheck"), "again", 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a second watcher with the same name: %v", err)
	}
	if _, err := s.DecideWatcher(p.ID, m.ID, DecideApprove, "shiqi", ""); !errors.Is(err, ErrDecided) {
		t.Fatalf("approving a notice: %v", err)
	}
	if _, err := s.DecideWatcher(p.ID, m.ID, DecideReject, "shiqi", ""); !errors.Is(err, ErrDecided) {
		t.Fatalf("rejecting a notice (Stop is its only button): %v", err)
	}
	if book, _ := s.WatcherBook(p.ID); book.Ledger["fen-1-recheck"] != nil && len(book.Ledger["fen-1-recheck"].Feedback) != 0 {
		t.Fatalf("starting is no feedback: %+v", book)
	}
}

func TestStopIsKeptAndCountsAgainstTheWatcher(t *testing.T) {
	s, p := watcherProject(t)
	m, _ := s.ProposeWatcher(p.ID, ProposeCreate, recheck("fen-1-recheck"), "why", 0)
	if _, err := s.DecideWatcher(p.ID, m.ID, DecideStop, "shiqi", ""); err != nil {
		t.Fatal(err)
	}
	f, _ := s.Watchers(p.ID)
	if w := f.Find("fen-1-recheck"); w == nil || w.State != WatcherRetired || w.RetiredWhy != "stopped by the person" || len(f.Rejected) != 1 || !f.Rejected[0].Stopped {
		t.Fatalf("after stop: %+v", f)
	}
	if _, err := s.DecideWatcher(p.ID, m.ID, DecideStop, "shiqi", ""); err != nil {
		t.Fatalf("a second click only keeps it stopped: %v", err)
	}
	// The one-click stop comes first; the reason may follow.
	if _, err := s.DecideWatcher(p.ID, m.ID, DecideReject, "shiqi", "部署后我自己会看，不用提醒"); err != nil {
		t.Fatal(err)
	}
	if pr := card(t, s, p, m.ID); pr.State != ProposalStopped || pr.Reason != "部署后我自己会看，不用提醒" || pr.By != "shiqi" {
		t.Fatalf("notice %+v", pr)
	}
	if _, err := s.DecideWatcher(p.ID, m.ID, DecideApprove, "shiqi", ""); !errors.Is(err, ErrDecided) {
		t.Fatalf("approving a stopped notice: %v", err)
	}
	s.DecideWatcher(p.ID, m.ID, DecideStop, "shiqi", "")
	if pr := card(t, s, p, m.ID); pr.Reason == "" {
		t.Fatal("a repeated click lost the reason")
	}
	data, err := os.ReadFile(filepath.Join(s.KnowledgePath(p.ID), "watcher-proposals-rejected.md"))
	if err != nil || !strings.Contains(string(data), "部署后我自己会看") || !strings.Contains(string(data), "· stopped ") {
		t.Fatalf("knowledge %q, %v", data, err)
	}
	// One place for the person's feedback: the ledger (FEN-442's weight).
	book, _ := s.WatcherBook(p.ID)
	l := book.Ledger["fen-1-recheck"]
	if l == nil || l.Negative != 1 || l.Positive != 0 || len(l.Feedback) != 1 || l.Feedback[0].Kind != FeedbackStopped {
		t.Fatalf("ledger %+v", l)
	}
	f, _ = s.Watchers(p.ID)
	if r := f.RejectedLike(ProposeCreate, recheck("another-name")); r == nil || !r.Stopped {
		t.Fatal("a watcher on the same thread is not recognised as stopped")
	}
	other := recheck("x")
	other.Watch.Ref = "FEN-2"
	if f.RejectedLike(ProposeCreate, other) != nil {
		t.Fatal("another thread counted as stopped")
	}
}

func TestRetireAndUpdateNeedApprovalAndKeepStats(t *testing.T) {
	s, p := watcherProject(t)
	w := recheck("a")
	w.Retire = RetireRule{After: Span(7 * 24 * time.Hour)}
	w.Wake.On = WakeChange
	s.ProposeWatcher(p.ID, ProposeCreate, w, "why", 0)
	if _, err := s.RecordWatcherCheck(p.ID, "a", 1, "working", false, false); err != nil {
		t.Fatal(err)
	}
	next := w
	next.Every = Span(6 * time.Hour)
	up, err := s.ProposeWatcher(p.ID, ProposeUpdate, next, "every 6 h is enough", 0)
	if err != nil {
		t.Fatal(err)
	}
	if pr := card(t, s, p, up.ID); pr.State != ProposalPending {
		t.Fatalf("an update waits for the person: %+v", pr)
	}
	f, _ := s.Watchers(p.ID)
	if cur := f.Find("a"); cur.Every.D() != 24*time.Hour || cur.State != WatcherActive || cur.Proposal != up.ID {
		t.Fatalf("changed before approval: %+v", cur)
	}
	s.DecideWatcher(p.ID, up.ID, DecideApprove, "shiqi", "")
	f, _ = s.Watchers(p.ID)
	cur := f.Find("a")
	if cur.Every.D() != 6*time.Hour || cur.Stats.Checks != 1 || cur.Rev != 2 || cur.Activated == nil {
		t.Fatalf("after the update: %+v", cur)
	}
	if _, err := s.DecideWatcher(p.ID, up.ID, DecideStop, "shiqi", ""); !errors.Is(err, ErrDecided) {
		t.Fatalf("Stop on a card: %v", err)
	}
	// A second retire card replaces one still waiting.
	first, _ := s.ProposeWatcher(p.ID, ProposeRetire, Watcher{Name: "a"}, "nothing happens", 0)
	second, _ := s.ProposeWatcher(p.ID, ProposeRetire, Watcher{Name: "a"}, "really nothing", 0)
	if pr := card(t, s, p, first.ID); pr.State != ProposalSuperseded {
		t.Fatalf("older card %+v", pr)
	}
	if _, err := s.DecideWatcher(p.ID, first.ID, DecideApprove, "shiqi", ""); !errors.Is(err, ErrDecided) {
		t.Fatalf("approving a replaced card: %v", err)
	}
	s.DecideWatcher(p.ID, second.ID, DecideApprove, "shiqi", "")
	f, _ = s.Watchers(p.ID)
	if cur := f.Find("a"); cur.State != WatcherRetired || cur.Retired == nil || len(f.Active()) != 0 {
		t.Fatalf("after retire: %+v", cur)
	}
}

func TestProposalCardsInHistoryAndOverHTTP(t *testing.T) {
	s, p := watcherProject(t)
	m, _ := s.ProposeWatcher(p.ID, ProposeCreate, recheck("a"), "why", 0)
	var b strings.Builder
	c, _ := s.Main(p.ID)
	FormatMainMessage(&b, c.Messages[len(c.Messages)-1], "owner agent", time.UTC)
	if !strings.Contains(b.String(), `[watcher proposal: create "a" (thread FEN-1), every 1d, retires after 1 wake(s) — started at once (no approval needed); the person can stop it from the Triggers tab]`) {
		t.Fatal(b.String())
	}
	h := s.Handler()
	post := func(path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
		r.Host = "board.fennec"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := post("/v1/projects/"+p.ID+"/main/proposals/999", `{"decision":"stop","author":"shiqi"}`); w.Code != http.StatusNotFound {
		t.Fatalf("unknown notice: %d", w.Code)
	}
	if w := post("/v1/projects/"+p.ID+"/main/proposals/"+strconv.Itoa(m.ID), `{"decision":"maybe"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("bad decision: %d", w.Code)
	}
	if w := post("/v1/projects/"+p.ID+"/main/proposals/"+strconv.Itoa(m.ID), `{"decision":"approve","author":"shiqi"}`); w.Code != http.StatusConflict {
		t.Fatalf("approving a notice: %d", w.Code)
	}
	w := post("/v1/projects/"+p.ID+"/main/proposals/"+strconv.Itoa(m.ID), `{"decision":"stop","author":"shiqi"}`)
	var got MainMessage
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Proposal == nil || got.Proposal.State != ProposalStopped {
		t.Fatalf("stop: %d %s", w.Code, w.Body)
	}
	if f, _ := s.Watchers(p.ID); len(f.Active()) != 0 {
		t.Fatalf("still running: %+v", f)
	}
	if w := post("/v1/projects/"+p.ID+"/main/watchers/settings", `{"auto_low_risk":true}`); w.Code == http.StatusOK {
		t.Fatal("the auto_low_risk setting is gone")
	}
}

// FEN-456: the notice has no Stop any more; the trigger's detail page stops
// it by name. With its notice in the channel the notice reads "stopped";
// without one it is retired and kept the same way.
func TestStopWatcherFromItsDetailPage(t *testing.T) {
	s, p := watcherProject(t)
	m, _ := s.ProposeWatcher(p.ID, ProposeCreate, recheck("a"), "why", 0)
	h := s.Handler()
	post := func(path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
		r.Host = "board.fennec"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := post("/v1/projects/"+p.ID+"/ingestions/nope/stop", `{}`); w.Code != http.StatusNotFound {
		t.Fatalf("unknown trigger: %d", w.Code)
	}
	if w := post("/v1/projects/"+p.ID+"/ingestions/a/stop", `{"author":"shiqi"}`); w.Code != http.StatusOK {
		t.Fatalf("stop: %d %s", w.Code, w.Body)
	}
	c, _ := s.Main(p.ID)
	for _, msg := range c.Messages {
		if msg.ID == m.ID && (msg.Proposal == nil || msg.Proposal.State != ProposalStopped || msg.Proposal.By != "shiqi") {
			t.Fatalf("notice after stop: %+v", msg.Proposal)
		}
	}
	f, _ := s.Watchers(p.ID)
	if len(f.Active()) != 0 || len(f.Rejected) != 1 || !f.Rejected[0].Stopped {
		t.Fatalf("after stop: %+v", f)
	}
	if w := post("/v1/projects/"+p.ID+"/ingestions/a/stop", `{}`); w.Code != http.StatusConflict {
		t.Fatalf("stopping twice: %d", w.Code)
	}

	// No notice (approved through a card, or the notice is gone).
	b := recheck("b")
	b.Watch.Ref = "FEN-2"
	s.ProposeWatcher(p.ID, ProposeCreate, b, "why", 0)
	s.changeWatchers(p.ID, func(f *WatcherFile) error { f.Find("b").Proposal = 0; return nil })
	if err := s.StopWatcher(p.ID, "b", "shiqi"); err != nil {
		t.Fatal(err)
	}
	f, _ = s.Watchers(p.ID)
	if w := f.Find("b"); w == nil || w.State != WatcherRetired || w.RetiredWhy != "stopped by the person" || len(f.Rejected) != 2 || !f.Rejected[1].Stopped {
		t.Fatalf("after stop without a notice: %+v", f)
	}
	if book, _ := s.WatcherBook(p.ID); book.Ledger["b"] == nil || book.Ledger["b"].Negative == 0 {
		t.Fatalf("the stop counts against it: %+v", book)
	}
	l := IngestionList{Ingestions: []ingestion.Status{{Name: "b"}}}.WithFaces(f)
	if l.Faces["b"].State != WatcherRetired || l.Faces["b"].Script != "" {
		t.Fatalf("face state: %+v", l.Faces)
	}
}

func TestRetireAndStopClosePendingProposals(t *testing.T) {
	s, p := watcherProject(t)
	if _, err := s.ProposeWatcher(p.ID, ProposeCreate, recheck("a"), "watch a", 0); err != nil {
		t.Fatal(err)
	}
	w := recheck("a")
	w.Every = Span(6 * time.Hour)
	up, err := s.ProposeWatcher(p.ID, ProposeUpdate, w, "fix schedule", 0)
	if err != nil {
		t.Fatal(err)
	}
	done, err := s.RetireWatcher(p.ID, "a", "one-shot fired")
	if err != nil || !done {
		t.Fatalf("RetireWatcher: done=%v err=%v", done, err)
	}
	if pr := card(t, s, p, up.ID); pr.State != ProposalClosed {
		t.Fatalf("pending update after retire: got %q, want %q", pr.State, ProposalClosed)
	}

	b := recheck("b")
	b.Watch.Ref = "FEN-2"
	if _, err := s.ProposeWatcher(p.ID, ProposeCreate, b, "watch b", 0); err != nil {
		t.Fatal(err)
	}
	b.Every = Span(3 * time.Hour)
	upB, err := s.ProposeWatcher(p.ID, ProposeUpdate, b, "update b", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.StopWatcher(p.ID, "b", "shiqi"); err != nil {
		t.Fatal(err)
	}
	if pr := card(t, s, p, upB.ID); pr.State != ProposalClosed {
		t.Fatalf("pending update after stop: got %q, want %q", pr.State, ProposalClosed)
	}
}

func TestApproveStalePendingProposalAfterWatcherRetired(t *testing.T) {
	s, p := watcherProject(t)
	if _, err := s.ProposeWatcher(p.ID, ProposeCreate, recheck("a"), "watch a", 0); err != nil {
		t.Fatal(err)
	}
	w := recheck("a")
	w.Every = Span(6 * time.Hour)
	up, err := s.ProposeWatcher(p.ID, ProposeUpdate, w, "fix schedule", 0)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a legacy channel where the watcher was retired while the proposal stayed pending.
	if _, err := s.changeWatchers(p.ID, func(f *WatcherFile) error {
		cur := f.Find("a")
		now := s.now()
		cur.State, cur.Retired, cur.RetiredWhy, cur.Rev = WatcherRetired, &now, "fired", cur.Rev+1
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	out, err := s.DecideWatcher(p.ID, up.ID, DecideApprove, "shiqi", "")
	if err != nil {
		t.Fatalf("approving stale pending proposal: %v", err)
	}
	if out.Proposal == nil || out.Proposal.State != ProposalClosed {
		t.Fatalf("stale proposal state: %+v", out.Proposal)
	}
	if pr := card(t, s, p, up.ID); pr.State != ProposalClosed {
		t.Fatalf("persisted stale proposal state: got %q, want %q", pr.State, ProposalClosed)
	}
}

func TestSupersededProposalIncludedInAfterDelta(t *testing.T) {
	s, p := watcherProject(t)
	if _, err := s.ProposeWatcher(p.ID, ProposeCreate, recheck("a"), "watch a", 0); err != nil {
		t.Fatal(err)
	}
	first, err := s.ProposeWatcher(p.ID, ProposeRetire, Watcher{Name: "a"}, "first retire", 0)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.ProposeWatcher(p.ID, ProposeRetire, Watcher{Name: "a"}, "second retire", 0)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Main(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	delta := c.After(first.ID)
	var sawFirst, sawSecond bool
	for _, m := range delta.Messages {
		if m.ID == first.ID && m.Proposal != nil && m.Proposal.State == ProposalSuperseded {
			sawFirst = true
		}
		if m.ID == second.ID && m.Proposal != nil && m.Proposal.State == ProposalPending {
			sawSecond = true
		}
	}
	if !sawFirst || !sawSecond {
		t.Fatalf("After(%d) should include superseded #%d and pending #%d: got %+v", first.ID, first.ID, second.ID, delta.Messages)
	}
}
