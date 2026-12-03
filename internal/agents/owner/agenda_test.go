package owner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

// withAgenda writes the agenda note (AGENDA.md, or GOAL.md before FEN-470).
func withAgenda(t *testing.T, s board.Store, p board.Project, body string) {
	t.Helper()
	dir := s.KnowledgePath(p.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	doc := "---\ntype: Agenda\ntitle: AGENDA.md\n---\n\n" + body
	if err := os.WriteFile(filepath.Join(dir, agendaDoc()+".md"), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ChangeAgenda(p.ID, func(agenda *board.AgendaBook) error {
		agenda.Reviewed = board.AgendaReviewRevision(body)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

const testAgenda = `# Agenda

## OKR
- [ ] O1 Responsive desktop
  - [ ] KR1 daemon 空闲 CPU: 5% → 1%
  - [ ] KR2 发送延迟 p50: 200 ms → 100 ms
  - [x] KR3 冷启动 1 s 以内
## Working
- [ ] [O1·KR1] Keep idle CPU low
  - [ ] 留下的 flaky test (FEN-12)
## Next
## Backlog
## Shipped
`

func agendaRunner(t *testing.T, level string) (Runner, board.Store, board.Project, *time.Time, *string) {
	t.Helper()
	r, s, p, now := reviewRunner(t)
	r.Agenda = AgendaConfig{}
	r.Demand = DemandConfig{Off: true}
	lv := level
	r.Usage = func() *Usage { return fakeUsage(lv, *now) }
	r.Watch = WatchReviewConfig{}
	return r, s, p, now, &lv
}

// fakeUsage is a reading at a level.
func fakeUsage(level string, now time.Time) *Usage {
	reset := now.Add(4 * time.Hour)
	used := map[string]float64{QuotaPlenty: 10, QuotaNormal: 30, QuotaTight: 92}[level]
	if level == QuotaUnknown {
		return nil
	}
	return &Usage{Providers: []UsageProvider{{Provider: "claude", Name: "Claude", Windows: []UsageWindow{{Name: "5h", Used: used, ResetsAt: &reset, WindowSecs: 5 * 3600}}}}}
}

func agendaWakes(t *testing.T, s board.Store, p board.Project) []board.MainMessage {
	t.Helper()
	var out []board.MainMessage
	for _, m := range mustMain(t, s, p).MainPending() {
		if m.Quiet && m.Wake != nil && m.Wake.Kind == "agenda" {
			out = append(out, m)
		}
	}
	return out
}

func book(t *testing.T, s board.Store, p board.Project) board.AgendaBook {
	t.Helper()
	b, err := s.WatcherBook(p.ID)
	if err != nil || b.Agenda == nil {
		t.Fatalf("no agenda book: %v", err)
	}
	return *b.Agenda
}

func TestWindowLevel(t *testing.T) {
	now := t0
	at := func(d time.Duration) *time.Time { x := now.Add(d); return &x }
	five := int64(5 * 3600)
	for _, c := range []struct {
		name string
		w    UsageWindow
		want string
	}{
		{"almost out", UsageWindow{Used: 90, ResetsAt: at(time.Hour), WindowSecs: five}, QuotaTight},
		{"burning fast", UsageWindow{Used: 60, ResetsAt: at(4 * time.Hour), WindowSecs: five}, QuotaTight},
		{"slow burn", UsageWindow{Used: 20, ResetsAt: at(2 * time.Hour), WindowSecs: five}, QuotaPlenty},
		{"resets soon, lots left", UsageWindow{Used: 65, ResetsAt: at(time.Hour)}, QuotaPlenty},
		{"on pace", UsageWindow{Used: 45, ResetsAt: at(2*time.Hour + 30*time.Minute), WindowSecs: five}, QuotaNormal},
		{"no length, mostly left", UsageWindow{Used: 20}, QuotaPlenty},
		{"no length, half", UsageWindow{Used: 50}, QuotaNormal},
		{"unlimited", UsageWindow{Unlimited: true}, QuotaPlenty},
	} {
		if got := windowLevel(c.w, now); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	u := &Usage{Providers: []UsageProvider{
		{Provider: "claude", Name: "Claude", Windows: []UsageWindow{{Name: "5h", Used: 10}, {Name: "7d", Used: 30}}},
		{Provider: "codex", Name: "Codex", Windows: []UsageWindow{{Name: "5h", Used: 95, ResetsAt: at(3 * time.Hour)}}},
	}}
	if got := u.Level(now); got != QuotaPlenty {
		t.Fatalf("level = %s", got)
	}
	line := u.Line(now, time.FixedZone("UTC+8", 8*3600))
	if !strings.Contains(line, "Quota: plenty") || !strings.Contains(line, "Codex tight (5h 5% left, resets 12-01 20:00 (UTC+8))") || !strings.Contains(line, "Claude plenty (") {
		t.Fatalf("line = %q", line)
	}
	week := int64(7 * 24 * 3600)
	live := &Usage{Providers: []UsageProvider{
		{Provider: "claude", Name: "Claude Code", Windows: []UsageWindow{{Name: "5 hours", Used: 3, ResetsAt: at(4 * time.Hour), WindowSecs: 18000}, {Name: "7 days", Used: 83, ResetsAt: at(43 * time.Hour), WindowSecs: week}}},
		{Provider: "cursor", Name: "Cursor", Windows: []UsageWindow{{Name: "Cursor Models", Used: 8}, {Name: "Other Models", Used: 100}}},
		{Provider: "codex", Name: "Codex", Windows: []UsageWindow{{Name: "7 days", Used: 0, ResetsAt: at(100 * time.Hour), WindowSecs: week}}},
		{Provider: "kimi", Name: "Kimi Code", Windows: []UsageWindow{{Name: "5 hours", Used: 0}, {Name: "7 days", Used: 0}}},
		{Provider: "zai", Name: "Z.ai", Windows: []UsageWindow{{Name: "5 hours", Used: 0}, {Name: "7 days", Used: 100, ResetsAt: at(60 * time.Hour), WindowSecs: week}}},
	}}
	if got := live.Level(now); got != QuotaPlenty {
		t.Fatalf("live level = %s", got)
	}
	live.Providers[0].Windows[1].Used = 95
	if got := live.Level(now); got != QuotaPlenty {
		t.Fatalf("claude out: %s", got)
	}
	// No Claude reading: the best provider's.
	if got := (&Usage{Providers: live.Providers[1:]}).Level(now); got != QuotaPlenty {
		t.Fatalf("without claude: %s", got)
	}
	if got := (*Usage)(nil).Level(now); got != QuotaUnknown {
		t.Fatalf("nil level = %s", got)
	}
}

func TestAgendaCandidatesChinese(t *testing.T) {
	if got := agendaCandidates("## 现在\n- [ ] 已派发 (NR-1)\n## 接下来\n- [ ] 新里程碑"); got != 1 {
		t.Fatalf("candidates = %d", got)
	}
}

// The pace follows the quota: hourly when plenty, every 3 h when normal,
// tick runs the work sessions at the test clock's time.
func tick(r Runner, p board.Project, now time.Time) { r.tickAgenda(now, []string{p.ID}) }

func drain(t *testing.T, s board.Store, p board.Project) {
	t.Helper()
	if _, err := s.TakeMainThrough(p.ID, mustMain(t, s, p).Next-1, false); err != nil {
		t.Fatal(err)
	}
}

// #686: right after a start, a project without a Focus gets its session
// at once; a restart while the alignment card waits doesn't ask again.
func TestWorkSessionStartsAtOnce(t *testing.T) {
	r, s, p, now, _ := agendaRunner(t, QuotaUnknown)
	// FEN-475: with the agenda alignment on, no Focus is its to ask; the
	// session at start is for when it is off.
	r.Agenda.AlignOff = true
	withAgenda(t, s, p, "# Agenda\n\n## OKR\n")
	// An empty project gets no session.
	tick(r, p, *now)
	if len(agendaWakes(t, s, p)) != 0 {
		t.Fatal("a session in a project with nothing in it")
	}
	drain(t, s, p)
	s.CreateRequest(p.ID, "shiqimei", "First thread", "b")
	r.review = newWatchReview()
	s.ChangeAgenda(p.ID, func(a *board.AgendaBook) error { a.Asked = ""; return nil })
	tick(r, p, *now)
	w := agendaWakes(t, s, p)
	if len(w) != 1 {
		t.Fatalf("no session at start: %d", len(w))
	}
	for _, want := range []string{"## Work session", "has no approved KRs", "Quota: unknown"} {
		if !strings.Contains(w[0].Body, want) {
			t.Errorf("body lacks %q:\n%s", want, w[0].Body)
		}
	}
	if b := book(t, s, p); b.Sessions[0].Why[0] != "start, no milestone" {
		t.Fatalf("why: %+v", b.Sessions)
	}
	drain(t, s, p)
	*now = now.Add(time.Minute)
	tick(r, p, *now)
	if len(agendaWakes(t, s, p)) != 0 {
		t.Fatal("a second session with nothing new")
	}
	// A restart with nothing new since that session: none.
	r.review = newWatchReview()
	*now = now.Add(time.Minute)
	tick(r, p, *now)
	if len(agendaWakes(t, s, p)) != 0 {
		t.Fatal("a restart with nothing new started another session")
	}
	// The agent answered with an alignment card; the service restarts.
	tools := Tools{Store: s, Author: "shiqimei", Project: p.ID}
	tools.Call("agenda", json.RawMessage(`{"action":"align","title":"t","plan":["p"]}`))
	drain(t, s, p)
	r.review = newWatchReview()
	*now = now.Add(time.Minute)
	tick(r, p, *now)
	if len(agendaWakes(t, s, p)) != 0 {
		t.Fatal("a restart asked again while the card waits")
	}
}

// Sessions follow changes: none while nothing changes, whatever the time;
// a change wakes one once it settles (5 min), at most 15 min after the
// first change, at least 10 min after the last session; the quota only
// shapes what the session does.
func TestWorkSessionFollowsChanges(t *testing.T) {
	r, s, p, now, level := agendaRunner(t, QuotaTight)
	withAgenda(t, s, p, testAgenda)
	s.ChangeAgenda(p.ID, func(a *board.AgendaBook) error { a.Week = board.ISOWeek(*now, r.zone(p.ID)); return nil })
	start := *now
	at := func(d time.Duration) { *now = start.Add(d); tick(r, p, *now) }
	at(0)
	at(time.Minute)
	if len(agendaWakes(t, s, p)) != 0 {
		t.Fatal("a session with nothing new")
	}
	req, _ := s.CreateRequest(p.ID, "shiqimei", "Lower idle CPU", "do it")
	*now = start.Add(2 * time.Minute)
	finishNum(t, s, p, req.Number)
	at(3 * time.Minute)
	at(7 * time.Minute)
	if len(agendaWakes(t, s, p)) != 0 {
		t.Fatal("a session before the change settled")
	}
	at(8 * time.Minute)
	w := agendaWakes(t, s, p)
	if len(w) != 1 {
		t.Fatalf("no session 5 min after the change: %d", len(w))
	}
	for _, want := range []string{"NR-" + itoa(req.Number) + " done: Lower idle CPU", "daemon 空闲 CPU: 5% → 1% — no trigger measures it yet", "Quota: tight"} {
		if !strings.Contains(w[0].Body, want) {
			t.Errorf("body lacks %q:\n%s", want, w[0].Body)
		}
	}
	if strings.Contains(w[0].Body, "子项不算") || strings.Contains(w[0].Body, "## Weekly") {
		t.Errorf("body:\n%s", w[0].Body)
	}
	drain(t, s, p)
	// Another change a minute later: the next session keeps 10 min from
	// the last one (18), though it settled at 14.
	*level = QuotaPlenty
	*now = start.Add(9 * time.Minute)
	s.PostMain(p.ID, "shiqimei", "顺便看看发送延迟", false)
	at(9 * time.Minute)
	at(14 * time.Minute)
	at(17 * time.Minute)
	if len(agendaWakes(t, s, p)) != 0 {
		t.Fatal("a session within 10 min of the last")
	}
	at(18 * time.Minute)
	if w := agendaWakes(t, s, p); len(w) != 1 || !strings.Contains(w[0].Body, "The person wrote 1 message") {
		t.Fatalf("second session: %+v", w)
	}
	drain(t, s, p)
	// Changes every 4 minutes never settle: the session comes 15 min
	// after the first.
	*level = QuotaTight
	for m := 30; m <= 45; m++ {
		if m%4 == 2 {
			*now = start.Add(time.Duration(m) * time.Minute)
			s.PostMain(p.ID, "shiqimei", "still here", false)
		}
		at(time.Duration(m) * time.Minute)
		if n := len(agendaWakes(t, s, p)); n > 0 {
			if m != 45 {
				t.Fatalf("session at +%d min, want +45 (15 min after the first change at +30)", m)
			}
			drain(t, s, p)
			break
		}
		if m == 45 {
			t.Fatal("no session 15 min after the first change")
		}
	}
	// Nothing for hours: no session.
	for h := 1; h <= 6; h++ {
		at(45*time.Minute + time.Duration(h)*time.Hour)
	}
	if len(agendaWakes(t, s, p)) != 0 {
		t.Fatal("a session with nothing new")
	}
}

// A Focus trigger measures a Focus; its fire wakes the next session with
// the new number.
func TestWorkSessionFocusTrigger(t *testing.T) {
	r, s, p, now, _ := agendaRunner(t, QuotaPlenty)
	withAgenda(t, s, p, testAgenda)
	s.ChangeAgenda(p.ID, func(a *board.AgendaBook) error { a.Week = board.ISOWeek(*now, r.zone(p.ID)); return nil })
	tick(r, p, *now)
	tools := Tools{Store: s, Author: "shiqimei", Project: p.ID}
	out, err := tools.Call("watcher", json.RawMessage(`{"action":"create","name":"idle-cpu","title":"空闲 CPU","what":"空闲 CPU 变化时","why":"量 Focus","run":"echo 4.2%","focus":"O1·KR1 daemon 空闲 CPU: 5% → 1%"}`))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	f, _ := s.Watchers(p.ID)
	if w := f.Find("idle-cpu"); w == nil || w.Focus == "" {
		t.Fatalf("focus not kept: %s", out)
	}
	drain(t, s, p)
	if _, err := s.AddIngestionEvent(p.ID, board.IngestionEvent{At: now.Add(30 * time.Second), Ingestion: "idle-cpu", Kind: "finding", Text: "idle CPU 4.2% → 3.1%"}); err != nil {
		t.Fatal(err)
	}
	start := *now
	for m := 1; m <= 6; m++ {
		*now = start.Add(time.Duration(m) * time.Minute)
		tick(r, p, *now)
	}
	w := agendaWakes(t, s, p)
	if len(w) != 1 {
		t.Fatalf("wakes: %d", len(w))
	}
	for _, want := range []string{"Milestone trigger idle-cpu fired", "daemon 空闲 CPU: 5% → 1% — trigger idle-cpu, last", "3.1%", "发送延迟 p50: 200 ms → 100 ms — no trigger"} {
		if !strings.Contains(w[0].Body, want) {
			t.Errorf("body lacks %q:\n%s", want, w[0].Body)
		}
	}
	if b := book(t, s, p); b.Sessions[len(b.Sessions)-1].Why[0] != "a milestone number moved" {
		t.Fatalf("why: %+v", b.Sessions)
	}
}

// Agenda cards: the week's card is rewritten while it waits; an alignment
// card can come any time; approving one wakes the agent to write it into
// AGENDA.md, turning one down with words wakes it to change it.
func TestAgendaCards(t *testing.T) {
	r, s, p, now, _ := agendaRunner(t, QuotaPlenty)
	_ = r
	tools := Tools{Store: s, Author: "shiqimei", Project: p.ID}
	out, err := tools.Call("agenda", json.RawMessage(`{"action":"week","title":"本周议程","done":["FEN-12 空闲 CPU 5% → 3%"],"plan":["空闲 CPU 降到 1%","发送延迟"]}`))
	if err != nil || !strings.Contains(out, "posted") {
		t.Fatalf("week: %q %v", out, err)
	}
	card := lastProposal(t, s, p)
	if card.Proposal.Action != board.ProposeAgenda || card.Proposal.Agenda.Kind != board.AgendaCardWeek ||
		card.Body != "**上周**\n- FEN-12 空闲 CPU 5% → 3%\n\n**本周**\n- 空闲 CPU 降到 1%\n- 发送延迟" {
		t.Fatalf("card: %+v %q", card.Proposal, card.Body)
	}
	out, _ = tools.Call("agenda", json.RawMessage(`{"action":"week","title":"本周议程","plan":["空闲 CPU 降到 1%"]}`))
	if again := lastProposal(t, s, p); again.ID != card.ID || !strings.Contains(out, "rewritten") || len(again.Proposal.Agenda.Plan) != 1 {
		t.Fatalf("rewrite: %q %+v", out, again)
	}
	if _, err := s.DecideWatcher(p.ID, card.ID, board.DecideApprove, "shiqimei", ""); err != nil {
		t.Fatal(err)
	}
	if len(agendaWakes(t, s, p)) != 0 {
		t.Fatal("approving the week's card woke the agent")
	}
	// Progress calls for alignment: an align card.
	out, err = tools.Call("agenda", json.RawMessage(`{"action":"align","title":"下一个里程碑","done":["空闲 CPU 到 0.8%"],"plan":["Focus 换成冷启动 < 1 s"]}`))
	if err != nil || !strings.Contains(out, "Alignment card") {
		t.Fatalf("align: %q %v", out, err)
	}
	align := lastProposal(t, s, p)
	if !strings.HasPrefix(align.Body, "**已完成**") || !strings.Contains(align.Body, "**接下来**") {
		t.Fatalf("align body %q", align.Body)
	}
	*now = now.Add(time.Minute)
	if _, err := s.DecideWatcher(p.ID, align.ID, board.DecideApprove, "shiqimei", ""); err != nil {
		t.Fatal(err)
	}
	w := agendaWakes(t, s, p)
	if len(w) != 1 || !strings.Contains(w[0].Body, "approved card") {
		t.Fatalf("approve wake: %+v", w)
	}
	if b := book(t, s, p); !b.Aligned.Equal(*now) {
		t.Fatalf("aligned at %v", b.Aligned)
	}
	s.TakeMainThrough(p.ID, mustMain(t, s, p).Next-1, false)
	// Another one, turned down with a few words.
	tools.Call("agenda", json.RawMessage(`{"action":"align","title":"调整","plan":["先做发送延迟"]}`))
	next := lastProposal(t, s, p)
	if next.ID == align.ID {
		t.Fatal("an answered card was rewritten")
	}
	if _, err := s.DecideWatcher(p.ID, next.ID, board.DecideReject, "shiqimei", "延迟先放一放"); err != nil {
		t.Fatal(err)
	}
	if w := agendaWakes(t, s, p); len(w) != 1 || !strings.Contains(w[0].Body, "延迟先放一放") {
		t.Fatalf("reject wake: %+v", w)
	}
}

func lastProposal(t *testing.T, s board.Store, p board.Project) board.MainMessage {
	t.Helper()
	c := mustMain(t, s, p)
	for i := len(c.Messages) - 1; i >= 0; i-- {
		if c.Messages[i].Proposal != nil {
			return c.Messages[i]
		}
	}
	t.Fatal("no card")
	return board.MainMessage{}
}

// Alignment follows progress: no Focus, or enough done since the person
// last aligned, and the session asks; not while an alignment card waits.
func TestAlignmentSection(t *testing.T) {
	r, s, p, now, _ := agendaRunner(t, QuotaPlenty)
	r.Agenda.AlignOff = true // FEN-475: else no Focus is the alignment's to ask
	a := board.AgendaBook{Aligned: now.Add(-time.Hour)}
	if got := r.alignSection(p.ID, a, nil, *now); !strings.Contains(got, "has no approved KRs") {
		t.Fatalf("no focus: %q", got)
	}
	focus := []string{"x"}
	if got := r.alignSection(p.ID, a, focus, *now); got != "" {
		t.Fatalf("nothing done: %q", got)
	}
	for i := 0; i < alignAfter; i++ {
		req, _ := s.CreateRequest(p.ID, "shiqimei", "t", "b")
		finishNum(t, s, p, req.Number)
	}
	if got := r.alignSection(p.ID, a, focus, *now); !strings.Contains(got, "threads were done since the person last aligned") {
		t.Fatalf("progress: %q", got)
	}
	tools := Tools{Store: s, Author: "shiqimei", Project: p.ID}
	tools.Call("agenda", json.RawMessage(`{"action":"align","title":"t","plan":["p"]}`))
	if got := r.alignSection(p.ID, book(t, s, p), focus, *now); got != "" {
		t.Fatalf("while a card waits: %q", got)
	}
}

// The system prompt tells the owner agent about its agenda, the quota and
// accepting threads itself; a trigger's wake carries the quota.
func TestAgendaPrompt(t *testing.T) {
	r, s, p, _, _ := agendaRunner(t, QuotaTight)
	sys := r.systemPrompt(p.ID)
	for _, want := range []string{"Your agenda: AGENDA.md", "agenda action=align", "Self-acceptance", "Quota:", "tight: necessary repairs", "Review, decisions and credentials", "Promote approved KR-linked Next initiatives"} {
		if !strings.Contains(sys, want) {
			t.Errorf("system prompt lacks %q", want)
		}
	}
	m, err := s.WakeOwner(p.ID, board.OwnerWake{Ingestion: "ci-main", Kind: "finding", Finding: "CI failed"}, "CI failed on main")
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	r.writeTurn(&b, p.ID, board.MainChannel{}, []board.MainMessage{m})
	if !strings.Contains(b.String(), "Quota: tight") {
		t.Fatalf("trigger wake lacks the quota:\n%s", b.String())
	}
	person, _ := s.PostMain(p.ID, "shiqimei", "hi", false)
	b.Reset()
	r.writeTurn(&b, p.ID, board.MainChannel{}, []board.MainMessage{person})
	if strings.Contains(b.String(), "Quota:") {
		t.Fatal("a person's message carries the quota")
	}
}

// finishNum takes a thread through its agent's report to done.
func finishNum(t *testing.T, s board.Store, p board.Project, n int) {
	t.Helper()
	s.Reply(p.ID, n, "claude", "claude", "Done: pushed.")
	if r, err := s.Change(p.ID, n, board.Resolved); err != nil || r.Status != board.Resolved {
		t.Fatalf("finish NR-%d: %s %v", n, r.Status, err)
	}
}
