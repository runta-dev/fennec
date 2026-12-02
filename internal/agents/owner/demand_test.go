package owner

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

var projectNeedFixtures = []string{"发版依赖账号验证", "上架前提是先完成隐私政策", "The launch prerequisite is account verification", "Our goal is to support offline work"}

func pendingDemand(t *testing.T, s board.Store, p board.Project) []board.MainMessage {
	t.Helper()
	var out []board.MainMessage
	for _, m := range mustMain(t, s, p).MainPending() {
		if m.Quiet && m.Wake != nil && m.Wake.Kind == "agenda" && m.Wake.Demand {
			out = append(out, m)
		}
	}
	return out
}

func demandTick(r Runner, p board.Project, now time.Time) {
	r.Agenda.Off = false
	r.tickReviews(now, []string{p.ID})
	r.tickAgenda(now, []string{p.ID})
}

// report files a thread and its agent's report.
func report(t *testing.T, s board.Store, p board.Project, title, body string) int {
	t.Helper()
	r, err := s.CreateRequest(p.ID, "shiqimei", title, title)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reply(p.ID, r.Number, "claude", "claude", body); err != nil {
		t.Fatal(err)
	}
	return r.Number
}

// FEN-451: the cheap pass finds loose ends agents left (the same failure
// named in two threads is one candidate), what blocked several threads,
// and a kind of thread that keeps coming back; ordinary reports give
// nothing. Only new candidates wake the owner agent; a run with nothing
// new calls no model.
func TestDemandReviewFindsWhatReportsLeftOpen(t *testing.T) {
	r, s, p, now := reviewRunner(t)
	report(t, s, p, "Rename the post tool", "Done, pushed to main.\n\nTwo failures I didn't fix (they fail the same way on main without this change):\n- `internal/cloudops` TestOperationsGolden\n- `go run ./cmd/check-english` flags `desktop/src/app/segment_slide.rs:14`")
	report(t, s, p, "Watcher ledger", "Pushed. `go test ./internal/cloudops` 在 main 上本来就失败，和这次无关。")
	report(t, s, p, "Split the owner agent", "Done.\n\n**顺带发现的一个老问题（这次没修）**\n\n`watch_linux.go` 在测试里偶尔会 panic：测试结束时 ctx 取消，关掉了 inotify 的 fd。要修的话我可以另开一个线程。")
	report(t, s, p, "Watcher icons", "Pushed to main. **MacBook 还没装上**：MacBook 一直连不上。")
	report(t, s, p, "Patrol fix", "Pushed. Not installed: the MacBook is unreachable (connection refused).")
	report(t, s, p, "Fennec CI 问题", "Fixed the workflow.")
	report(t, s, p, "CI 又挂了", "Fixed gofmt.")
	report(t, s, p, "Copy change", "Changed the button label. Nothing else.")

	// The first look starts the clock: the first run comes after a settle.
	demandTick(r, p, *now)
	if len(pendingDemand(t, s, p)) != 0 {
		t.Fatal("a demand review at the first look")
	}
	*now = now.Add(11 * time.Minute)
	demandTick(r, p, *now)
	got := pendingDemand(t, s, p)
	if len(got) != 1 {
		t.Fatalf("%d demand reviews", len(got))
	}
	body := got[0].Body
	for _, want := range []string{"tail:testoperationsgolden", "NR-1", "NR-2", "tail:segment_slide.rs", "tail:watch_linux.go", "panic", "blocked:macbook", "recur:nr-6"} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "button label") {
		t.Errorf("an ordinary report became a candidate:\n%s", body)
	}
	b, _ := s.WatcherBook(p.ID)
	if c := b.Demand.Candidates["tail:testoperationsgolden"]; c == nil || c.Refs() != 2 || c.State != board.DemandGiven {
		t.Fatalf("cloudops candidate %+v", c)
	}
	if n := len(b.Demand.Runs); n != 1 || b.Demand.Runs[0].Outcome != "pending" {
		t.Fatalf("runs %+v", b.Demand.Runs)
	}
	s.TakeMain(p.ID)

	// A day later nothing new: no wake, recorded quiet.
	*now = now.Add(24*time.Hour + time.Minute)
	demandTick(r, p, *now)
	if len(pendingDemand(t, s, p)) != 0 {
		t.Fatal("a wake with nothing new")
	}
	b, _ = s.WatcherBook(p.ID)
	if last := b.Demand.Runs[len(b.Demand.Runs)-1]; last.Outcome != "quiet" || last.Given != 0 {
		t.Fatalf("quiet run %+v", last)
	}

	// New evidence for a candidate already given: given again, once the
	// event that brought it settles.
	n := report(t, s, p, "Knowledge tool", "Pushed. TestOperationsGolden fails on main too, not from this change.")
	r.demandTrigger(p.ID, board.WatcherTrigger{Kind: "thread_done", Ref: "NR-" + itoa(n), At: *now})
	*now = now.Add(11 * time.Minute)
	demandTick(r, p, *now)
	*now = now.Add(3 * time.Hour)
	demandTick(r, p, *now)
	got = pendingDemand(t, s, p)
	if len(got) != 1 || !strings.Contains(got[0].Body, "tail:testoperationsgolden") || strings.Contains(got[0].Body, "blocked:macbook") {
		t.Fatalf("new evidence: %+v", got)
	}
}

// FEN-451: a thread that does it covers a candidate.
func TestDemandCandidateCoveredByALaterThread(t *testing.T) {
	r, s, p, now := reviewRunner(t)
	report(t, s, p, "Rename the post tool", "Two failures I didn't fix:\n- `internal/cloudops` TestOperationsGolden")
	*now = now.Add(time.Minute)
	if _, err := s.CreateRequest(p.ID, "shiqimei", "Fix TestOperationsGolden on main", "It fails on main."); err != nil {
		t.Fatal(err)
	}
	found, err := r.scanDemand(p.ID, board.DemandBook{}, nil, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if c := found["tail:testoperationsgolden"]; c == nil || c.State != board.DemandCovered || c.Note != "NR-2" {
		t.Fatalf("%+v", c)
	}
}

// FEN-451: the demand tool posts a card from a candidate's evidence,
// drops and handles candidates, and credits the demand review.
func TestDemandTool(t *testing.T) {
	r, s, p, now := reviewRunner(t)
	report(t, s, p, "Split the owner agent", "Done.\n\n**顺带发现的一个老问题（这次没修）**\n\n`watch_linux.go` 在测试里偶尔会 panic。要修的话我可以另开一个线程。")
	report(t, s, p, "Rename", "TestOperationsGolden fails on main too.")
	demandTick(r, p, *now)
	*now = now.Add(11 * time.Minute)
	demandTick(r, p, *now)
	tools := Tools{Store: s, Author: "shiqimei", Project: p.ID, Credit: r.newCredit(p.ID)}
	out, err := tools.Call("demand", json.RawMessage(`{"action":"propose","key":"tail:watch_linux.go","title":"修文件监听退出时的偶发崩溃","what":"等读取结束再关 inotify 的 fd，并检查事件长度。"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Proposal card #") || !tools.Credit.has(board.DemandReviewName) {
		t.Fatal(out)
	}
	c := mustMain(t, s, p)
	card := c.Messages[len(c.Messages)-1]
	if card.Proposal == nil || card.Proposal.Demand == nil || card.Proposal.Demand.Evidence[0].Ref != "NR-1" || card.Proposal.Demand.Source != board.DemandTail {
		t.Fatalf("%+v", card.Proposal)
	}
	if _, err := tools.Call("demand", json.RawMessage(`{"action":"drop","key":"tail:testoperationsgolden","why":"a standing CI fix covers it"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := tools.Call("demand", json.RawMessage(`{"action":"drop","key":"nope","why":"x"}`)); err == nil {
		t.Fatal("dropped an unknown key")
	}
	b, _ := s.WatcherBook(p.ID)
	if b.Demand.Candidates["tail:testoperationsgolden"].State != board.DemandDropped || b.Demand.Candidates["tail:watch_linux.go"].State != board.DemandProposed {
		t.Fatalf("%+v", b.Demand.Candidates)
	}
}

// FEN-451, #546: the system prompt carries the demand review and the rule
// that makes one-off fixes standing.
func TestSystemPromptHasTheDemandGuide(t *testing.T) {
	prompt := withReviewGuide("x\nWhen the person answers a thread's question here, y")
	for _, want := range []string{"Work progress includes", "Make it standing:", "demand action=propose", "write it into AGENDA.md"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt lacks %q", want)
		}
	}
}

// #570: a thread filed while acting on a trigger's wake records the
// trigger; one the person asked for doesn't.
func TestThreadsRecordTheTriggerThatOpenedThem(t *testing.T) {
	s, p := setup(t)
	woken := []string{"ci-main"}
	tools := Tools{Store: s, Author: "shiqimei", Project: p.ID, Watchers: &woken}
	out, err := tools.Call("thread", json.RawMessage(`{"action":"create","title":"Fix CI","body":"CI fails."}`))
	if err != nil || !strings.Contains(out, "Opened by the trigger ci-main") {
		t.Fatalf("%s %v", out, err)
	}
	if r, _ := s.Request(p.ID, 1); r.Trigger != "ci-main" {
		t.Fatalf("trigger %q", r.Trigger)
	}
	person := Tools{Store: s, Author: "shiqimei", Project: p.ID}
	if _, err := person.Call("thread", json.RawMessage(`{"action":"create","title":"Add dark mode","body":"Please."}`)); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.Request(p.ID, 2); r.Trigger != "" {
		t.Fatalf("a person's thread got trigger %q", r.Trigger)
	}
}

// #572: what triggers did reaches the channel at most once a day, through
// the demand review's run; with nothing done, nothing.
func TestTriggerActivityIsSummedUpOnceADay(t *testing.T) {
	r, s, p, now := reviewRunner(t)
	demandTick(r, p, *now)
	*now = now.Add(11 * time.Minute)
	demandTick(r, p, *now)
	if len(pendingDemand(t, s, p)) != 0 {
		t.Fatal("a wake with nothing to say")
	}
	s.AddIngestionEvent(p.ID, board.IngestionEvent{Ingestion: "ci-main", Kind: board.IngestionFinding, Ref: "NR-1", Number: 1, Text: "CI on main: NR-1", Code: "fix"})
	*now = now.Add(24*time.Hour + time.Minute)
	demandTick(r, p, *now)
	got := pendingDemand(t, s, p)
	if len(got) != 1 || !strings.Contains(got[0].Body, "What the triggers did") || !strings.Contains(got[0].Body, "ci-main") {
		t.Fatalf("summary: %+v", got)
	}
	s.TakeMain(p.ID)
	// More activity a few hours later, an event-driven run: no second summary.
	s.AddIngestionEvent(p.ID, board.IngestionEvent{Ingestion: "ci-main", Kind: board.IngestionAction, Ref: "NR-1", Number: 1, Text: "NR-1 done", Code: "closed"})
	r.demandTrigger(p.ID, board.WatcherTrigger{Kind: "thread_done", Ref: "NR-1", At: *now})
	*now = now.Add(4 * time.Hour)
	demandTick(r, p, *now)
	if got := pendingDemand(t, s, p); len(got) != 0 {
		t.Fatalf("a second summary the same day: %+v", got)
	}
}
