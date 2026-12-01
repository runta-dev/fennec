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
}

const testAgenda = `# Agenda

## Direction
- 让人把工作异步交给 agent

## Focus
- daemon 空闲 CPU 从 5% 降到 1% 以下
- 发送延迟 p50 低于 100 ms
  - 子项不算

## Dirty work
- FEN-12 留下的 flaky test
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
	// The best provider's level, capped by Claude's (the owner agent runs
	// on it): one plan out of allowance doesn't stop the work.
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
	// The live reading of 2026-12-01 23:00 (UTC+8) (FEN-472): Z.ai's 7 days
	// and Cursor's Other Models at 0% made it tight; Claude's 7 days with
	// 17% left renewing in 43 h is on pace (normal), so it is normal.
	week := int64(7 * 24 * 3600)
	live := &Usage{Providers: []UsageProvider{
		{Provider: "claude", Name: "Claude Code", Windows: []UsageWindow{{Name: "5 hours", Used: 3, ResetsAt: at(4 * time.Hour), WindowSecs: 18000}, {Name: "7 days", Used: 83, ResetsAt: at(43 * time.Hour), WindowSecs: week}}},
		{Provider: "cursor", Name: "Cursor", Windows: []UsageWindow{{Name: "Cursor Models", Used: 8}, {Name: "Other Models", Used: 100}}},
		{Provider: "codex", Name: "Codex", Windows: []UsageWindow{{Name: "7 days", Used: 0, ResetsAt: at(100 * time.Hour), WindowSecs: week}}},
		{Provider: "kimi", Name: "Kimi Code", Windows: []UsageWindow{{Name: "5 hours", Used: 0}, {Name: "7 days", Used: 0}}},
		{Provider: "zai", Name: "Z.ai", Windows: []UsageWindow{{Name: "5 hours", Used: 0}, {Name: "7 days", Used: 100, ResetsAt: at(60 * time.Hour), WindowSecs: week}}},
	}}
	if got := live.Level(now); got != QuotaNormal {
		t.Fatalf("live level = %s", got)
	}
	// Claude itself out: tight, whatever the others have.
	live.Providers[0].Windows[1].Used = 95
	if got := live.Level(now); got != QuotaTight {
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

// The pace follows the quota: hourly when plenty, every 3 h when normal,
// none when tight; a session with nothing new calls no model.
func TestWorkSessionPace(t *testing.T) {
	r, s, p, now, level := agendaRunner(t, QuotaPlenty)
	withAgenda(t, s, p, testAgenda)
	// The first look only starts the clock.
	if next, err := r.agendaIfDue(p.ID, *now); err != nil || !next.Equal(now.Add(time.Hour)) {
		t.Fatalf("first look: next %v, %v", next, err)
	}
	// The first week's card is due: the first session wakes the agent for
	// it even with nothing new.
	*now = now.Add(time.Hour)
	r.agendaIfDue(p.ID, *now)
	if w := agendaWakes(t, s, p); len(w) != 1 || !strings.Contains(w[0].Body, "## Weekly agenda card") {
		t.Fatalf("weekly wake: %+v", w)
	}
	s.TakeMainThrough(p.ID, mustMain(t, s, p).Next-1, false)
	// An hour later, nothing changed: quiet, no wake.
	*now = now.Add(time.Hour)
	r.agendaIfDue(p.ID, *now)
	if w := agendaWakes(t, s, p); len(w) != 0 {
		t.Fatalf("a wake with nothing new: %+v", w)
	}
	if b := book(t, s, p); b.Sessions[len(b.Sessions)-1].Outcome != "quiet" || b.Sessions[len(b.Sessions)-1].Quota != QuotaPlenty {
		t.Fatalf("sessions: %+v", b.Sessions)
	}
	// A thread finishes; the quota is now normal: the next session waits 3 h.
	req, _ := s.CreateRequest(p.ID, "shiqimei", "Lower idle CPU", "do it")
	finishNum(t, s, p, req.Number)
	*level = QuotaNormal
	*now = now.Add(time.Hour)
	if next, _ := r.agendaIfDue(p.ID, *now); !next.Equal(now.Add(2 * time.Hour)) {
		t.Fatalf("normal pace: next %v, want %v", next, now.Add(2*time.Hour))
	}
	*now = now.Add(2 * time.Hour)
	next, _ := r.agendaIfDue(p.ID, *now)
	w := agendaWakes(t, s, p)
	if len(w) != 1 || !next.Equal(now.Add(3*time.Hour)) {
		t.Fatalf("wakes %d, next %v", len(w), next)
	}
	body := w[0].Body
	for _, want := range []string{"## Work session", "NR-" + itoa(req.Number) + " done: Lower idle CPU",
		"daemon 空闲 CPU 从 5% 降到 1% 以下 — no trigger measures it yet", "发送延迟 p50 低于 100 ms — no trigger",
		"Quota: normal — Claude normal (5h 70% left"} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "子项不算") || strings.Contains(body, "## Weekly") {
		t.Errorf("body:\n%s", body)
	}
	s.TakeMainThrough(p.ID, mustMain(t, s, p).Next-1, false)
	// Tight: no sessions at all, whatever changed; read again in 30 min.
	*level = QuotaTight
	s.PostMain(p.ID, "shiqimei", "hi", false)
	*now = now.Add(5 * time.Hour)
	if next, _ := r.agendaIfDue(p.ID, *now); !next.Equal(now.Add(tightRecheck)) || len(agendaWakes(t, s, p)) != 0 {
		t.Fatalf("tight: next %v, wakes %d", next, len(agendaWakes(t, s, p)))
	}
}

// A Focus trigger measures a Focus; its fire moves the number and wakes
// the next session; the person's edit to the agenda does too.
func TestWorkSessionFocusTrigger(t *testing.T) {
	r, s, p, now, _ := agendaRunner(t, QuotaPlenty)
	withAgenda(t, s, p, testAgenda)
	r.agendaIfDue(p.ID, *now)
	s.ChangeAgenda(p.ID, func(a *board.AgendaBook) error { a.Week = board.ISOWeek(*now, r.zone(p.ID)); return nil })
	tools := Tools{Store: s, Author: "shiqimei", Project: p.ID}
	out, err := tools.Call("watcher", json.RawMessage(`{"action":"create","name":"idle-cpu","title":"空闲 CPU","what":"空闲 CPU 变化时","why":"量 Focus","run":"echo 4.2%","focus":"daemon 空闲 CPU 从 5% 降到 1% 以下"}`))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	f, _ := s.Watchers(p.ID)
	if w := f.Find("idle-cpu"); w == nil || w.Focus == "" {
		t.Fatalf("focus not kept: %s", out)
	}
	if _, err := s.AddIngestionEvent(p.ID, board.IngestionEvent{At: now.Add(10 * time.Minute), Ingestion: "idle-cpu", Kind: "finding", Text: "idle CPU 4.2% → 3.1%"}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Hour)
	r.agendaIfDue(p.ID, *now)
	w := agendaWakes(t, s, p)
	if len(w) != 1 {
		t.Fatalf("wakes: %d", len(w))
	}
	for _, want := range []string{"Focus trigger idle-cpu fired", "daemon 空闲 CPU 从 5% 降到 1% 以下 — trigger idle-cpu, last", "3.1%", "发送延迟 p50 低于 100 ms — no trigger"} {
		if !strings.Contains(w[0].Body, want) {
			t.Errorf("body lacks %q:\n%s", want, w[0].Body)
		}
	}
	if b := book(t, s, p); b.Sessions[len(b.Sessions)-1].Why[0] != "a Focus number moved" {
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
	if len(w) != 1 || !strings.Contains(w[0].Body, "approved your alignment card") {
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
	a := board.AgendaBook{Aligned: now.Add(-time.Hour)}
	if got := r.alignSection(p.ID, a, nil, *now); !strings.Contains(got, "has no Focus") {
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
	for _, want := range []string{"Your agenda: AGENDA.md", "agenda action=align", "Self-acceptance", "Quota:", "tight: start nothing from the agenda"} {
		if !strings.Contains(sys, want) {
			t.Errorf("system prompt lacks %q", want)
		}
	}
	m, err := s.WakeOwner(p.ID, board.OwnerWake{Ingestion: "ci-main", Kind: "finding", Finding: "CI failed"}, "CI failed on main")
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	r.writeTurn(&b, p.ID, []board.MainMessage{m})
	if !strings.Contains(b.String(), "Quota: tight") {
		t.Fatalf("trigger wake lacks the quota:\n%s", b.String())
	}
	person, _ := s.PostMain(p.ID, "shiqimei", "hi", false)
	b.Reset()
	r.writeTurn(&b, p.ID, []board.MainMessage{person})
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
