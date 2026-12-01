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

func TestLowRiskIsShortLivedAndRunsNoCommand(t *testing.T) {
	now := time.Now()
	w := recheck("a")
	if !w.LowRisk(now) {
		t.Fatal("a one-shot recheck in 24 h is low risk")
	}
	cmd := w
	cmd.Watch = WatchSource{Kind: WatchCommand, Run: "echo 0"}
	cmd.Wake.On = WakeItems
	if cmd.LowRisk(now) {
		t.Fatal("a command is never low risk")
	}
	often := w
	often.Every = Span(10 * time.Minute)
	if often.LowRisk(now) {
		t.Fatal("checks every 10 min")
	}
	forever := w
	forever.Retire = RetireRule{}
	if forever.LowRisk(now) {
		t.Fatal("never retires")
	}
	long := w
	long.Wake.On, long.Retire = WakeChange, RetireRule{Wakes: 1}
	if long.LowRisk(now) {
		t.Fatal("waking on change with no time bound can live forever")
	}
	long.Retire.After = Span(3 * 24 * time.Hour)
	if !long.LowRisk(now) {
		t.Fatal("bounded to 3 days")
	}
	late := w
	late.First, late.Retire.Wakes = Span(7*24*time.Hour), 2
	if late.LowRisk(now) {
		t.Fatal("first check a week out, second a day later: longer than a week")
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

func TestProposalApprovedStartsTheWatcher(t *testing.T) {
	s, p := watcherProject(t)
	m, err := s.ProposeWatcher(p.ID, ProposeCreate, recheck("fen-1-recheck"), "FEN-1 只能明天才知道部署是否成功。", false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if pr := card(t, s, p, m.ID); pr.State != ProposalPending || pr.Action != ProposeCreate || !pr.LowRisk || pr.Watcher.Expect != "once, tomorrow" {
		t.Fatalf("card %+v", pr)
	}
	f, _ := s.Watchers(p.ID)
	if w := f.Find("fen-1-recheck"); w == nil || w.State != WatcherProposed || len(f.Active()) != 0 {
		t.Fatalf("before approval: %+v", f)
	}
	if _, err := s.ProposeWatcher(p.ID, ProposeCreate, recheck("fen-1-recheck"), "again", false, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a second proposal for the same name: %v", err)
	}
	if _, err := s.DecideWatcher(p.ID, m.ID, DecideApprove, "shiqi", ""); err != nil {
		t.Fatal(err)
	}
	f, _ = s.Watchers(p.ID)
	w := f.Find("fen-1-recheck")
	if w == nil || w.State != WatcherActive || w.Activated == nil || w.Rev != 1 || w.Proposal != m.ID || len(f.Active()) != 1 {
		t.Fatalf("after approval: %+v", w)
	}
	if pr := card(t, s, p, m.ID); pr.State != ProposalApproved || pr.By != "shiqi" || pr.At == nil {
		t.Fatalf("card %+v", pr)
	}
	if _, err := s.DecideWatcher(p.ID, m.ID, DecideReject, "shiqi", "changed my mind"); !errors.Is(err, ErrDecided) {
		t.Fatalf("deciding twice: %v", err)
	}
}

func TestRejectionIsKeptInKnowledge(t *testing.T) {
	s, p := watcherProject(t)
	m, _ := s.ProposeWatcher(p.ID, ProposeCreate, recheck("fen-1-recheck"), "why", false, 0)
	if _, err := s.DecideWatcher(p.ID, m.ID, DecideReject, "shiqi", ""); err != nil {
		t.Fatal(err)
	}
	f, _ := s.Watchers(p.ID)
	if w := f.Find("fen-1-recheck"); w == nil || w.State != WatcherRejected || len(f.Rejected) != 1 {
		t.Fatalf("after rejection: %+v", f)
	}
	// The one-click reject comes first; the reason may follow.
	if _, err := s.DecideWatcher(p.ID, m.ID, DecideReject, "shiqi", "部署后我自己会看，不用提醒"); err != nil {
		t.Fatal(err)
	}
	if pr := card(t, s, p, m.ID); pr.State != ProposalRejected || pr.Reason != "部署后我自己会看，不用提醒" {
		t.Fatalf("card %+v", pr)
	}
	if _, err := s.DecideWatcher(p.ID, m.ID, DecideApprove, "shiqi", ""); !errors.Is(err, ErrDecided) {
		t.Fatalf("approving a rejected card: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(s.KnowledgePath(p.ID), "watcher-proposals-rejected.md"))
	if err != nil || !strings.Contains(string(data), "部署后我自己会看") || !strings.Contains(string(data), "thread:FEN-1") {
		t.Fatalf("knowledge %q, %v", data, err)
	}
	concepts, err := s.Knowledge(p.ID)
	if err != nil || len(concepts) != 3 || concepts[2].Title != "Watcher proposals the person rejected" {
		t.Fatalf("concepts %+v, %v", concepts, err)
	}
	// FEN-449: the reason also lands in TASTE.md, once.
	if taste := concepts[0]; taste.ID != TasteDoc || !strings.Contains(taste.Body, "## Rejected proposals\n\n- Rejected the watcher \"Recheck FEN-1 tomorrow\": 部署后我自己会看，不用提醒") ||
		strings.Count(taste.Body, "部署后") != 1 || len(taste.Changes) != 1 {
		t.Fatalf("TASTE %+v", taste)
	}
	f, _ = s.Watchers(p.ID)
	like := recheck("another-name")
	if r := f.RejectedLike(ProposeCreate, like); r == nil || r.Reason == "" {
		t.Fatal("a proposal on the same thread is not recognised as rejected")
	}
	other := recheck("x")
	other.Watch.Ref = "FEN-2"
	if f.RejectedLike(ProposeCreate, other) != nil {
		t.Fatal("another thread counted as rejected")
	}
	// The name is free again.
	if _, err := s.ProposeWatcher(p.ID, ProposeCreate, recheck("fen-1-recheck"), "why", false, 0); err != nil {
		t.Fatalf("proposing the name again (the tool refuses it, the store doesn't): %v", err)
	}
}

func TestLowRiskWatcherIsCreatedDirectlyOnlyWhenAllowed(t *testing.T) {
	s, p := watcherProject(t)
	m, err := s.ProposeWatcher(p.ID, ProposeCreate, recheck("a"), "why", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	if pr := card(t, s, p, m.ID); pr.State != ProposalAuto {
		t.Fatalf("auto: card %+v", pr)
	}
	f, _ := s.Watchers(p.ID)
	if w := f.Find("a"); w == nil || w.State != WatcherActive || !w.Auto {
		t.Fatalf("auto: %+v", w)
	}
	cmd := recheck("b")
	cmd.Watch, cmd.Wake.On = WatchSource{Kind: WatchCommand, Run: "echo 1"}, WakeItems
	m, _ = s.ProposeWatcher(p.ID, ProposeCreate, cmd, "why", true, 0)
	if pr := card(t, s, p, m.ID); pr.State != ProposalPending || pr.LowRisk {
		t.Fatalf("a command waits for approval even with auto: %+v", pr)
	}
}

func TestRetireAndUpdateNeedApprovalAndKeepStats(t *testing.T) {
	s, p := watcherProject(t)
	w := recheck("a")
	w.Retire = RetireRule{After: Span(7 * 24 * time.Hour)}
	w.Wake.On = WakeChange
	m, _ := s.ProposeWatcher(p.ID, ProposeCreate, w, "why", false, 0)
	s.DecideWatcher(p.ID, m.ID, DecideApprove, "shiqi", "")
	if _, err := s.RecordWatcherCheck(p.ID, "a", 1, "working", false, false); err != nil {
		t.Fatal(err)
	}
	next := w
	next.Every = Span(6 * time.Hour)
	up, err := s.ProposeWatcher(p.ID, ProposeUpdate, next, "every 6 h is enough", false, 0)
	if err != nil {
		t.Fatal(err)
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
	// A second update card replaces one still waiting.
	first, _ := s.ProposeWatcher(p.ID, ProposeRetire, Watcher{Name: "a"}, "nothing happens", false, 0)
	second, _ := s.ProposeWatcher(p.ID, ProposeRetire, Watcher{Name: "a"}, "really nothing", false, 0)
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
	m, _ := s.ProposeWatcher(p.ID, ProposeCreate, recheck("a"), "why", false, 0)
	var b strings.Builder
	c, _ := s.Main(p.ID)
	FormatMainMessage(&b, c.Messages[len(c.Messages)-1], "owner agent")
	if !strings.Contains(b.String(), `[watcher proposal: create "a" (thread FEN-1), every 1d, retires after 1 wake(s) — waiting for the person]`) {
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
	if w := post("/v1/projects/"+p.ID+"/main/proposals/999", `{"decision":"approve","author":"shiqi"}`); w.Code != http.StatusNotFound {
		t.Fatalf("unknown card: %d", w.Code)
	}
	if w := post("/v1/projects/"+p.ID+"/main/proposals/"+strconv.Itoa(m.ID), `{"decision":"maybe"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("bad decision: %d", w.Code)
	}
	w := post("/v1/projects/"+p.ID+"/main/proposals/"+strconv.Itoa(m.ID), `{"decision":"approve","author":"shiqi"}`)
	var got MainMessage
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Proposal == nil || got.Proposal.State != ProposalApproved {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	if w := post("/v1/projects/"+p.ID+"/main/proposals/"+strconv.Itoa(m.ID), `{"decision":"reject","author":"shiqi"}`); w.Code != http.StatusConflict {
		t.Fatalf("decided twice: %d", w.Code)
	}
	if w := post("/v1/projects/"+p.ID+"/main/watchers/settings", `{"auto_low_risk":true}`); w.Code != http.StatusOK {
		t.Fatalf("settings: %d", w.Code)
	}
	if f, _ := s.Watchers(p.ID); !f.Settings.AutoLowRisk || len(f.Active()) != 1 {
		t.Fatalf("file %+v", f)
	}
}
