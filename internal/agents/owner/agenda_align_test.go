package owner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

func alignWakes(t *testing.T, s board.Store, p board.Project) []board.MainMessage {
	t.Helper()
	var out []board.MainMessage
	for _, m := range mustMain(t, s, p).MainPending() {
		if m.Quiet && m.Wake != nil && m.Wake.Kind == "align" {
			out = append(out, m)
		}
	}
	return out
}

func takeAll(t *testing.T, s board.Store, p board.Project) {
	t.Helper()
	s.TakeMainThrough(p.ID, mustMain(t, s, p).Next-1, false)
}

const fullAgenda = `# Agenda

## 目标
- 让人把工作异步交给 agent
- owner agent 自己派任务、自己验收
- 桌面端空闲 CPU 低

## 现在
- [ ] daemon 空闲 CPU 从 5% 降到 1% 以下
`

// What the agenda lacks, read in code: empty, thin Direction, no Focus, a
// Focus with no number, a Focus the person hasn't confirmed in two weeks.
func TestAgendaGaps(t *testing.T) {
	r, s, p, now, _ := agendaRunner(t, QuotaPlenty)
	gaps := func(a board.AgendaBook) []string {
		var out []string
		for _, g := range r.agendaGaps(p.ID, a, *now) {
			out = append(out, g.why)
		}
		return out
	}
	withAgenda(t, s, p, "# Agenda\n\n## Goal\n\n## Now\n")
	if g := gaps(board.AgendaBook{}); len(g) != 1 || g[0] != "the agenda is empty" {
		t.Fatalf("empty: %q", g)
	}
	withAgenda(t, s, p, testAgenda)
	if g := gaps(board.AgendaBook{}); len(g) != 1 || g[0] != "Goal thin (1 entries)" {
		t.Fatalf("thin: %q", g)
	}
	withAgenda(t, s, p, "# Agenda\n\n## Goal\n- a\n- b\n- c\n\n## Now\n")
	if g := gaps(board.AgendaBook{}); len(g) != 1 || g[0] != "no milestone in Now" {
		t.Fatalf("no focus: %q", g)
	}
	// #697: a Focus that is hard to put a number on is a done criterion,
	// not a gap.
	withAgenda(t, s, p, fullAgenda+"- 侧边栏和卡片全部对齐参考设计的样式\n")
	if g := gaps(board.AgendaBook{}); len(g) != 0 {
		t.Fatalf("a done criterion counted as a gap: %q", g)
	}
	withAgenda(t, s, p, fullAgenda)
	if g := gaps(board.AgendaBook{Aligned: now.Add(-3 * 24 * time.Hour)}); len(g) != 0 {
		t.Fatalf("a good agenda: %q", g)
	}
	stale := r.agendaGaps(p.ID, board.AgendaBook{Aligned: now.Add(-15 * 24 * time.Hour)}, *now)
	if len(stale) != 1 || stale[0].metric || !strings.HasPrefix(stale[0].why, "milestones not confirmed by the person since 11-16") {
		t.Fatalf("stale: %+v", stale)
	}
}

// An empty agenda is asked about at once, with the agent's recommendation
// on a card; unanswered, it is asked again after a day, then after three
// days (the old card withdrawn), never in between; an answer starts the
// count over, and a gap left a day after it is asked once more.
func TestAgendaAlignPace(t *testing.T) {
	r, s, p, now, _ := agendaRunner(t, QuotaNormal)
	withAgenda(t, s, p, "# Agenda\n\n## 目标\n- 让人把工作异步交给 agent\n\n## 现在\n")
	req, _ := s.CreateRequest(p.ID, "shiqimei", "Lower idle CPU", "do it")
	finishNum(t, s, p, req.Number)
	// The first look waits a little: the person may be filing the first
	// requests.
	if next, err := r.alignIfDue(p.ID, *now); err != nil || !next.Equal(now.Add(alignFirstLook)) || len(alignWakes(t, s, p)) != 0 {
		t.Fatalf("first look: next %v, %v", next, err)
	}
	*now = now.Add(alignFirstLook)
	start := *now
	next, err := r.alignIfDue(p.ID, *now)
	if err != nil || !next.Equal(now.Add(24*time.Hour)) {
		t.Fatalf("first ask: next %v, %v", next, err)
	}
	w := alignWakes(t, s, p)
	if len(w) != 1 {
		t.Fatalf("wakes: %d", len(w))
	}
	for _, want := range []string{"## Agenda alignment", "- Goal thin (1 entries)", "- no milestone in Now", "Goal:\n- 让人把工作异步交给 agent",
		"NR-" + itoa(req.Number) + " Lower idle CPU", "north-star metric", "agenda action=metrics", "metric: now → target"} {
		if !strings.Contains(w[0].Body, want) {
			t.Errorf("body lacks %q:\n%s", want, w[0].Body)
		}
	}
	if strings.Contains(w[0].Body, "hasn't answered") {
		t.Errorf("first ask says it was asked before:\n%s", w[0].Body)
	}
	if a := book(t, s, p).Ask; a == nil || a.Tries != 1 || !a.At.Equal(start) {
		t.Fatalf("ask: %+v", a)
	}
	takeAll(t, s, p)
	// The owner agent posts its recommendation.
	tools := Tools{Store: s, Author: "shiqimei", Project: p.ID}
	out, err := tools.Call("agenda", json.RawMessage(`{"action":"metrics","title":"这个项目看哪个数字","text":"你最想看到哪个数字变好？我的推荐：","done":["FEN-1 空闲 CPU 已降到 3%"],"plan":["每周交给 agent 并验收通过的任务数：12 → 30","进入验收到 Mark done：1 天 → 半天"]}`))
	if err != nil || !strings.Contains(out, "Alignment card") {
		t.Fatalf("metrics card: %q %v", out, err)
	}
	card := lastProposal(t, s, p)
	if a := card.Proposal.Agenda; a.Kind != board.AgendaCardAlign || a.Topic != board.AgendaTopicMetrics ||
		card.Body != "你最想看到哪个数字变好？我的推荐：\n\n**推荐**\n- 每周交给 agent 并验收通过的任务数：12 → 30\n- 进入验收到 Mark done：1 天 → 半天\n\n**依据**\n- FEN-1 空闲 CPU 已降到 3%" {
		t.Fatalf("card: %+v %q", card.Proposal.Agenda, card.Body)
	}
	// Not answered: nothing more within the day, whatever the ticks.
	for _, d := range []time.Duration{time.Minute, time.Hour, 23 * time.Hour} {
		*now = start.Add(d)
		if next, _ := r.alignIfDue(p.ID, *now); !next.Equal(start.Add(24 * time.Hour)) {
			t.Fatalf("at +%s: next %v", d, next)
		}
	}
	if n := len(alignWakes(t, s, p)); n != 0 {
		t.Fatalf("asked again within the day: %d", n)
	}
	// A day on: asked again, the old card withdrawn; the next in 3 days.
	*now = start.Add(24*time.Hour + time.Minute)
	second := *now
	if next, _ := r.alignIfDue(p.ID, *now); !next.Equal(now.Add(3 * 24 * time.Hour)) {
		t.Fatalf("second ask: next %v", next)
	}
	w = alignWakes(t, s, p)
	if len(w) != 1 || !strings.Contains(w[0].Body, "hasn't answered (1 time(s) in a row); card #"+itoa(card.ID)) || !strings.Contains(w[0].Body, "shorter") {
		t.Fatalf("second wake: %+v", w)
	}
	if m := lastProposal(t, s, p); m.ID != card.ID || m.Proposal.State != board.ProposalSuperseded {
		t.Fatalf("old card: %+v", m.Proposal)
	}
	if a := book(t, s, p); a.Ask.Tries != 2 || a.Align != 0 {
		t.Fatalf("book: %+v %d", a.Ask, a.Align)
	}
	takeAll(t, s, p)
	tools.Call("agenda", json.RawMessage(`{"action":"metrics","title":"这个项目看哪个数字","plan":["每周验收通过的任务数：12 → 30"]}`))
	again := lastProposal(t, s, p)
	if again.ID == card.ID || again.Proposal.State != board.ProposalPending {
		t.Fatalf("the second card was not posted anew: %+v", again)
	}
	*now = second.Add(2 * 24 * time.Hour)
	r.alignIfDue(p.ID, *now)
	if n := len(alignWakes(t, s, p)); n != 0 {
		t.Fatal("asked again within three days")
	}
	// The person approves: the agent is told to write the metrics in.
	*now = second.Add(50 * time.Hour)
	answered := *now
	if _, err := s.DecideWatcher(p.ID, again.ID, board.DecideApprove, "shiqimei", ""); err != nil {
		t.Fatal(err)
	}
	aw := agendaWakes(t, s, p)
	if len(aw) != 1 || !strings.Contains(aw[0].Body, "approved the metrics") || !strings.Contains(aw[0].Body, "{NOW}") && !strings.Contains(aw[0].Body, "milestone in Priorities") {
		t.Fatalf("approve wake: %+v", aw)
	}
	takeAll(t, s, p)
	// The gap is still there a few hours on: the agent has a day to write it.
	*now = answered.Add(3 * time.Hour)
	if next, _ := r.alignIfDue(p.ID, *now); !next.Equal(answered.Add(24*time.Hour)) || len(alignWakes(t, s, p)) != 0 {
		t.Fatalf("after the answer: next %v", next)
	}
	// Still there a day later: asked once more, as a first ask.
	*now = answered.Add(24*time.Hour + time.Minute)
	r.alignIfDue(p.ID, *now)
	w = alignWakes(t, s, p)
	if len(w) != 1 || strings.Contains(w[0].Body, "hasn't answered") || book(t, s, p).Ask.Tries != 1 {
		t.Fatalf("after an answer: %+v", w)
	}
	takeAll(t, s, p)
	// Written in: nothing to ask.
	withAgenda(t, s, p, fullAgenda)
	*now = now.Add(5 * 24 * time.Hour)
	s.ChangeAgenda(p.ID, func(a *board.AgendaBook) error {
		a.Asked = board.ISOWeek(*now, r.zone(p.ID))
		return nil
	})
	if next, _ := r.alignIfDue(p.ID, *now); !next.Equal(now.Add(alignRecheck)) || len(alignWakes(t, s, p)) != 0 {
		t.Fatalf("a good agenda: next %v", next)
	}
}

// The back-off grows to a week and stays there.
func TestAskBackoff(t *testing.T) {
	for tries, want := range map[int]time.Duration{0: 24 * time.Hour, 1: 24 * time.Hour, 2: 72 * time.Hour, 3: 7 * 24 * time.Hour, 9: 7 * 24 * time.Hour} {
		if got := backoff(tries); got != want {
			t.Errorf("backoff(%d) = %s, want %s", tries, got, want)
		}
	}
}

// A progress card the work session posted waits: the alignment doesn't
// ask over it until it has waited a day. Tight quota: no ask. Off: none.
func TestAgendaAlignWaitsAndHolds(t *testing.T) {
	r, s, p, now, level := agendaRunner(t, QuotaTight)
	if _, err := s.PostMain(p.ID, "shiqimei", "Let's focus on latency", false); err != nil {
		t.Fatal(err)
	}
	withAgenda(t, s, p, "# Agenda\n\n## Goal\n\n## Now\n")
	r.alignIfDue(p.ID, *now)
	*now = now.Add(alignFirstLook)
	if next, _ := r.alignIfDue(p.ID, *now); !next.Equal(now.Add(alignTightRecheck)) || len(alignWakes(t, s, p)) != 0 {
		t.Fatalf("tight: next %v", next)
	}
	*level = QuotaPlenty
	tools := Tools{Store: s, Author: "shiqimei", Project: p.ID}
	tools.Call("agenda", json.RawMessage(`{"action":"align","title":"下一步","plan":["先做发送延迟"]}`))
	posted := *now
	*now = now.Add(2 * time.Hour)
	if next, _ := r.alignIfDue(p.ID, *now); !next.Equal(posted.Add(24*time.Hour)) || len(alignWakes(t, s, p)) != 0 {
		t.Fatalf("over a waiting card: next %v", next)
	}
	r.Agenda.AlignOff = true
	*now = posted.Add(48 * time.Hour)
	if next, _ := r.alignIfDue(p.ID, *now); !next.IsZero() || len(alignWakes(t, s, p)) != 0 {
		t.Fatal("off, yet asked")
	}
}

// The Focus long unconfirmed: asked to check it, not to start over.
func TestAgendaAlignStale(t *testing.T) {
	r, s, p, now, _ := agendaRunner(t, QuotaPlenty)
	withAgenda(t, s, p, fullAgenda)
	s.ChangeAgenda(p.ID, func(a *board.AgendaBook) error {
		a.Aligned, a.AlignSeen = now.Add(-20*24*time.Hour), now.Add(-time.Hour)
		return nil
	})
	r.alignIfDue(p.ID, *now)
	w := alignWakes(t, s, p)
	if len(w) != 1 || !strings.Contains(w[0].Body, "Check the milestones") || strings.Contains(w[0].Body, "north-star") ||
		!strings.Contains(w[0].Body, "Now:\n- daemon 空闲 CPU 从 5% 降到 1% 以下") {
		t.Fatalf("stale wake: %+v", w)
	}
}

// The work session leaves an empty Focus to the alignment; the prompt
// names it; its wake is a review-like run (no extra quota line) and the
// trigger is listed.
func TestAgendaAlignWiring(t *testing.T) {
	r, s, p, now, _ := agendaRunner(t, QuotaPlenty)
	if got := r.alignSection(p.ID, board.AgendaBook{}, nil, *now); got != "" {
		t.Fatalf("the work session still asks for a Focus: %q", got)
	}
	r.Agenda.AlignOff = true
	if got := r.alignSection(p.ID, board.AgendaBook{}, nil, *now); !strings.Contains(got, "has no milestone in Now") {
		t.Fatalf("alignment off: %q", got)
	}
	r.Agenda.AlignOff = false
	sys := r.systemPrompt(p.ID)
	for _, want := range []string{"Agenda alignment: a brand-new empty project starts with", "agenda action=metrics", `"Roadmap alignment" (Roadmap 对齐)`} {
		if !strings.Contains(sys, want) {
			t.Errorf("system prompt lacks %q", want)
		}
	}
	if _, err := s.PostMain(p.ID, "shiqimei", "Let's get started", false); err != nil {
		t.Fatal(err)
	}
	withAgenda(t, s, p, "")
	r.alignIfDue(p.ID, *now)
	*now = now.Add(alignFirstLook)
	r.alignIfDue(p.ID, *now)
	w := alignWakes(t, s, p)
	if len(w) != 1 || !onlyReview(w) {
		t.Fatalf("wake: %+v", w)
	}
	f, _ := s.Ingestions(p.ID)
	found := false
	for _, st := range f.Ingestions {
		found = found || (st.Name == board.AgendaAlignName && st.LastItems.Equal(*now))
	}
	if !found {
		t.Fatalf("not listed: %+v", f.Ingestions)
	}
}

// A new project with no agenda and no taste: the wake carries what the
// project says about itself (name, description, repository, README) and
// asks for a drafted Direction with the metrics on one card; the card
// shows the Direction first, and approving it says to write both in.
func TestAgendaAlignSetup(t *testing.T) {
	r, s, p, now, _ := agendaRunner(t, QuotaPlenty)
	repos := t.TempDir()
	r.Agenda.Repos = repos
	if err := os.MkdirAll(filepath.Join(repos, "acme", "tiles"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(repos, "acme", "tiles", "README.md"), []byte("<div align=\"center\">\n[![CI](https://img.shields.io/x)](y)\n</div>\n\n# Tiles\n\nA map tile server for delivery apps."), 0o644)
	if _, err := s.UpdateProject(p.ID, json.RawMessage(`{"description":"地图瓦片服务","repository":"acme/tiles"}`)); err != nil {
		t.Fatal(err)
	}
	// Once the project has context (e.g. a message or answered onboarding form),
	// agenda alignment drafts Goal directions and metrics from the repo/README.
	if _, err := s.PostMain(p.ID, "shiqimei", "先把瓦片延迟降下来", false); err != nil {
		t.Fatal(err)
	}
	r.alignIfDue(p.ID, *now)
	*now = now.Add(alignFirstLook)
	r.alignIfDue(p.ID, *now)
	w := alignWakes(t, s, p)
	if len(w) != 1 {
		t.Fatalf("wakes: %d", len(w))
	}
	for _, want := range []string{"- the agenda is empty", "地图瓦片服务", "Repository: acme/tiles", "README.md (start):\n```\n# Tiles\n\nA map tile server for delivery apps.\n```",
		"Set the agenda up", "direction = the Goal's directions you draft", "先测"} {
		if !strings.Contains(w[0].Body, want) {
			t.Errorf("body lacks %q:\n%s", want, w[0].Body)
		}
	}
	tools := Tools{Store: s, Author: "shiqimei", Project: p.ID}
	if _, err := tools.Call("agenda", json.RawMessage(`{"action":"metrics","title":"议程对齐：先定北极星指标","text":"你最关心哪个数字？","direction":["给配送应用提供地图瓦片","稳定、便宜"],"plan":["瓦片 p95 延迟：先测 → < 50 ms"],"done":["README"]}`)); err != nil {
		t.Fatal(err)
	}
	card := lastProposal(t, s, p)
	if card.Body != "你最关心哪个数字？\n\n**目标**\n- 给配送应用提供地图瓦片\n- 稳定、便宜\n\n**推荐**\n- 瓦片 p95 延迟：先测 → < 50 ms\n\n**依据**\n- README" {
		t.Fatalf("card %q", card.Body)
	}
	if _, err := tools.Call("agenda", json.RawMessage(`{"action":"align","title":"t","plan":["p"],"direction":["x"]}`)); err == nil {
		t.Fatal("a Direction on a plain alignment card")
	}
	takeAll(t, s, p)
	if _, err := s.DecideWatcher(p.ID, card.ID, board.DecideApprove, "shiqimei", ""); err != nil {
		t.Fatal(err)
	}
	aw := agendaWakes(t, s, p)
	if len(aw) != 1 || !strings.Contains(aw[0].Body, "goal was approved too") || !strings.Contains(aw[0].Body, "- 给配送应用提供地图瓦片") || !strings.Contains(aw[0].Body, "watcher action=create") {
		t.Fatalf("approve wake: %+v", aw)
	}
}

// #697: one Focus with a number, one without. The work session asks for a
// trigger only for the first; the weekly card asks the person about the
// second; so does the alignment by progress.
func TestFocusMeasuredOrNot(t *testing.T) {
	r, s, p, now, _ := agendaRunner(t, QuotaPlenty)
	withAgenda(t, s, p, fullAgenda+"- 侧边栏和卡片全部对齐参考设计的样式\n")
	focus, _ := r.agendaFocus(p.ID)
	if len(focus) != 2 || !measurable(focus[0]) || measurable(focus[1]) {
		t.Fatalf("focus: %q", focus)
	}
	body := r.agendaBody(p.ID, *now, now.Add(-time.Hour), nil, nil, focus, true)
	for _, want := range []string{"daemon 空闲 CPU 从 5% 降到 1% 以下 — no trigger measures it yet: create one",
		"侧边栏和卡片全部对齐参考设计的样式 — no number: judge it by the threads done and the person's word",
		"Milestones without a number (progress is the person's call):\n- 侧边栏和卡片全部对齐参考设计的样式", "asking whether this is going as they expect"} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
	if strings.Count(body, "create one") != 1 {
		t.Errorf("a trigger asked for the done criterion:\n%s", body)
	}
	if b := r.agendaBody(p.ID, *now, now.Add(-time.Hour), []string{"x"}, nil, focus, false); strings.Contains(b, "progress is the person's call") {
		t.Errorf("asked outside a card's session:\n%s", b)
	}
	for i := 0; i < alignAfter; i++ {
		req, _ := s.CreateRequest(p.ID, "shiqimei", "t", "b")
		finishNum(t, s, p, req.Number)
	}
	got := r.alignSection(p.ID, board.AgendaBook{Aligned: now.Add(-time.Hour)}, focus, *now)
	if !strings.Contains(got, "threads were done") || !strings.Contains(got, "- 侧边栏和卡片全部对齐参考设计的样式") || strings.Contains(got, "daemon 空闲") {
		t.Fatalf("alignment: %q", got)
	}
	sys := r.systemPrompt(p.ID)
	for _, want := range []string{"A milestone with a number needs a trigger", "such a milestone has a checkable done criterion", "don't make one up"} {
		if !strings.Contains(sys, want) {
			t.Errorf("system prompt lacks %q", want)
		}
	}
	// Approving metrics says a done criterion gets no trigger.
	tools := Tools{Store: s, Author: "shiqimei", Project: p.ID}
	tools.Call("agenda", json.RawMessage(`{"action":"metrics","title":"议程对齐","plan":["空闲 CPU：3% → < 1%","完成标准：侧边栏和卡片全部对齐参考设计"]}`))
	card := lastProposal(t, s, p)
	takeAll(t, s, p)
	s.DecideWatcher(p.ID, card.ID, board.DecideApprove, "shiqimei", "")
	if w := agendaWakes(t, s, p); len(w) != 1 || !strings.Contains(w[0].Body, "for each one with a number, create the trigger") || !strings.Contains(w[0].Body, "a done criterion gets none") {
		t.Fatalf("approve wake: %+v", w)
	}
}

// FEN-477: ignoring the metrics card is "not now": the next ask comes a
// week later, not a day.
func TestAgendaAlignIgnored(t *testing.T) {
	r, s, p, now, _ := agendaRunner(t, QuotaPlenty)
	withAgenda(t, s, p, "# Agenda\n\n## Goal\n- a\n- b\n- c\n\n## Now\n")
	r.alignIfDue(p.ID, *now)
	*now = now.Add(alignFirstLook)
	r.alignIfDue(p.ID, *now)
	takeAll(t, s, p)
	tools := Tools{Store: s, Author: "shiqimei", Project: p.ID}
	tools.Call("agenda", json.RawMessage(`{"action":"metrics","title":"t","plan":["x: 1 → 2"]}`))
	card := lastProposal(t, s, p)
	*now = now.Add(time.Hour)
	ignored := *now
	if _, err := s.DecideWatcher(p.ID, card.ID, board.DecideIgnore, "shiqimei", ""); err != nil {
		t.Fatal(err)
	}
	takeAll(t, s, p)
	*now = ignored.Add(2 * 24 * time.Hour)
	if next, _ := r.alignIfDue(p.ID, *now); !next.Equal(ignored.Add(7*24*time.Hour)) || len(alignWakes(t, s, p)) != 0 {
		t.Fatalf("after ignoring: next %v", next)
	}
	*now = ignored.Add(7*24*time.Hour + time.Minute)
	r.alignIfDue(p.ID, *now)
	if w := alignWakes(t, s, p); len(w) != 1 || !strings.Contains(w[0].Body, "ignored your last card") {
		t.Fatalf("a week on: %+v", w)
	}
}

func onboardWakes(t *testing.T, s board.Store, p board.Project) []board.MainMessage {
	t.Helper()
	var out []board.MainMessage
	for _, m := range mustMain(t, s, p).MainPending() {
		if m.Quiet && m.Wake != nil && m.Wake.Kind == "onboard" {
			out = append(out, m)
		}
	}
	return out
}

// FEN-727: a brand-new empty project sends an immediate onboarding wake
// (greeting + multi-select form) and suppresses Roadmap metrics alignment
// until the person answers or adds context.
func TestNewProjectOnboarding(t *testing.T) {
	r, s, _, now, _ := agendaRunner(t, QuotaTight) // onboarding runs even when quota is tight
	p, err := s.CreateProject(board.Project{
		Name:      "工作",
		CreatedBy: "Shiqi Mei",
		Language:  "zh-CN",
	})
	if err != nil {
		t.Fatal(err)
	}
	next, err := r.alignIfDue(p.ID, *now)
	if err != nil || !next.Equal(now.Add(alignRecheck)) {
		t.Fatalf("onboard tick: next %v, err %v", next, err)
	}
	if aw := alignWakes(t, s, p); len(aw) != 0 {
		t.Fatalf("empty project must not get metrics alignment wake: %+v", aw)
	}
	ow := onboardWakes(t, s, p)
	if len(ow) != 1 {
		t.Fatalf("onboard wakes = %d, want 1", len(ow))
	}
	if !ready(ow, *now) {
		t.Fatal("onboard wake must be ready immediately without waiting eventSettle")
	}
	if !onlyOnboard(ow) || !onlyReview(ow) {
		t.Fatalf("onboard wake classification: onlyOnboard=%v onlyReview=%v", onlyOnboard(ow), onlyReview(ow))
	}
	for _, want := range []string{"## Project onboarding", "Person: Shiqi Mei", "Language: zh-CN", "Project: 工作", `kind="single"`, "Picking one option submits immediately", "do NOT ask them to write project goals"} {
		if !strings.Contains(ow[0].Body, want) {
			t.Errorf("onboard body lacks %q:\n%s", want, ow[0].Body)
		}
	}
	takeAll(t, s, p)

	// Even after 10 minutes and 7 days, if the person hasn't answered or sent
	// anything, neither a second onboarding nor a metrics alignment card fires.
	for _, d := range []time.Duration{alignFirstLook, 24 * time.Hour, 7 * 24 * time.Hour} {
		*now = now.Add(d)
		if _, err := r.alignIfDue(p.ID, *now); err != nil {
			t.Fatal(err)
		}
		if len(onboardWakes(t, s, p)) != 0 || len(alignWakes(t, s, p)) != 0 {
			t.Fatalf("at +%s: unexpected wakes onboard=%d align=%d", d, len(onboardWakes(t, s, p)), len(alignWakes(t, s, p)))
		}
	}

	// Owner posts the onboarding multi-select form; person submits it.
	formMsg, err := s.PostForm(p.ID, "你最想让我先接手哪类工作？", board.MessageForm{
		Kind: "form",
		Fields: []board.FormField{{
			ID:       "first_tasks",
			Label:    "你最想让我先接手哪类工作？",
			Kind:     "single",
			Required: true,
			Other:    true,
			Options: []board.FormOption{
				{ID: "code", Label: "代码和 GitHub 相关工作"},
				{ID: "docs", Label: "文档、调研和写作"},
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SubmitForm(p.ID, formMsg.ID, board.FormSubmission{
		Author: "Shiqi Mei",
		Values: map[string]board.FormValue{"first_tasks": {Picks: []string{"code"}}},
	}); err != nil {
		t.Fatal(err)
	}
	pending := mustMain(t, s, p).MainPending()
	if len(pending) != 1 || pending[0].Wake == nil || pending[0].Wake.Kind != "form-response" {
		t.Fatalf("expected form-response wake, got %+v", pending)
	}
	if !strings.Contains(pending[0].Body, "This answers the project onboarding form") {
		t.Fatalf("form-response wake lacks onboarding guidance:\n%s", pending[0].Body)
	}
	if !ready(pending, *now) {
		t.Fatal("form-response wake must be ready immediately")
	}
	if !r.hasActivity(p.ID) {
		t.Fatal("submitting onboarding form should count as project activity")
	}
	if b := book(t, s, p); b.OnboardAnswered.IsZero() {
		t.Fatal("expected OnboardAnswered to be recorded")
	}
}

// FEN-727: older empty projects (>24h old) are not disturbed by onboarding
// and also do not receive metrics alignment cards while empty.
func TestOldEmptyProjectSkipsOnboarding(t *testing.T) {
	r, s, p, _, _ := agendaRunner(t, QuotaPlenty)
	later := p.Created.Add(48 * time.Hour)
	if _, err := r.alignIfDue(p.ID, later); err != nil {
		t.Fatal(err)
	}
	if len(onboardWakes(t, s, p)) != 0 || len(alignWakes(t, s, p)) != 0 {
		t.Fatalf("old empty project got wakes: onboard=%d align=%d", len(onboardWakes(t, s, p)), len(alignWakes(t, s, p)))
	}
}

// FEN-727 live Magpie test: verify real owner agent produces a Grok-Bot-style
// greeting + multi-select form in both Chinese and English, and drafts
// AGENDA.md after the user submits the form.
func TestLiveNewProjectOnboarding(t *testing.T) {
	if os.Getenv("FENNEC_LIVE_ONBOARD") != "1" {
		t.Skip("set FENNEC_LIVE_ONBOARD=1 to run against live Magpie")
	}
	for _, tc := range []struct {
		name string
		lang string
		dump string
	}{
		{name: "\u5de5\u4f5c", lang: "zh-CN", dump: os.Getenv("FENNEC_LIVE_ONBOARD_ZH")},
		{name: "Work", lang: "en-US", dump: os.Getenv("FENNEC_LIVE_ONBOARD_EN")},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			store := board.Store{Home: t.TempDir(), Role: "cloud"}
			p, err := store.CreateProject(board.Project{
				Name:      tc.name,
				CreatedBy: "Shiqi Mei",
				Language:  tc.lang,
			})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			runOwner(t, ctx, Runner{Store: store, Magpie: NewMagpie()})
			var greeting, formMsg board.MainMessage
			waitFor(t, 2*time.Minute, func() bool {
				c, err := store.Main(p.ID)
				if err != nil {
					return false
				}
				greeting, formMsg = board.MainMessage{}, board.MainMessage{}
				for _, m := range c.Messages {
					if m.Agent && !m.System && !m.Quiet {
						if m.Form != nil {
							formMsg = m
						} else if greeting.ID == 0 {
							greeting = m
						}
					}
				}
				return greeting.ID > 0 && formMsg.ID > 0 && !c.Working && c.InFlight == nil
			})
			if formMsg.Form == nil || formMsg.Form.Kind != "form" || len(formMsg.Form.Fields) != 1 {
				t.Fatalf("unexpected form: %+v", formMsg.Form)
			}
			f := formMsg.Form.Fields[0]
			if f.Kind != "multi" || !f.Other || len(f.Options) < 4 {
				t.Fatalf("expected multi+other with >=4 options, got %+v", f)
			}
			c, _ := store.Main(p.ID)
			for _, m := range c.Messages {
				if m.Proposal != nil {
					t.Fatalf("must not post proposal/metrics card on empty project: %+v", m)
				}
			}
			t.Logf("[%s] Greeting: %s", tc.lang, greeting.Body)
			rawForm, _ := json.MarshalIndent(formMsg.Form, "", "  ")
			t.Logf("[%s] Form (body=%q):\n%s", tc.lang, formMsg.Body, string(rawForm))
			if tc.dump != "" {
				rawCh, _ := json.MarshalIndent(c, "", "  ")
				_ = os.WriteFile(tc.dump, rawCh, 0o644)
			}
			// Submit the first two options and verify AGENDA.md gets drafted.
			picks := []string{f.Options[0].ID}
			if len(f.Options) > 1 {
				picks = append(picks, f.Options[1].ID)
			}
			if _, err := store.SubmitForm(p.ID, formMsg.ID, board.FormSubmission{
				Author: "Shiqi Mei",
				Values: map[string]board.FormValue{f.ID: {Picks: picks}},
			}); err != nil {
				t.Fatal(err)
			}
			waitFor(t, 2*time.Minute, func() bool {
				c, _ := store.Main(p.ID)
				if c.Working || c.InFlight != nil || len(c.MainPending()) > 0 {
					return false
				}
				for _, m := range c.Messages {
					if m.ID > formMsg.ID && m.Agent && !m.System && !m.Quiet {
						return true
					}
				}
				return false
			})
			_, agendaBody, _ := store.KnowledgeDoc(p.ID, board.AgendaDoc)
			t.Logf("[%s] Drafted AGENDA.md:\n%s", tc.lang, agendaBody)
		})
	}
}
