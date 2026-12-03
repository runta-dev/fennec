package owner

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

// FEN-484: every owner agent's prompt carries the agenda's format, the
// same for every project and person, with no section from before it.
func TestAgendaFormatInPrompt(t *testing.T) {
	r, _, p, _, _ := agendaRunner(t, QuotaNormal)
	sys := r.systemPrompt(p.ID)
	if !strings.Contains(sys, board.AgendaFormat()) {
		t.Fatal("the system prompt lacks the agenda's format")
	}
	for _, want := range []string{"Six sections, each a nested task tree", `"## Agenda format"`, "rewrite AGENDA.md into the format first",
		"Direction → Goals", "Not now and Parking lot → Backlog", "merge it into Shipped",
		"Before opening a thread or adding an agenda item", "human requests and any work beyond small repairs",
		"Review Routines, Dirty work and existing upkeep children individually", "move completed upkeep children",
		"Bad grouping:", "agenda action=reviewed", "Their verification, blockers and follow-up measurements stay with that outcome",
		"open items in Priorities first, then Working", "never self-accept or close outcomes in Priorities"} {
		if !strings.Contains(sys, want) {
			t.Errorf("system prompt lacks %q", want)
		}
	}
	for _, gone := range []string{"Dirty work:", "Parking lot (not now)", "Upcoming milestones", "{NOW}", "{WORKING}", "{AGENDA_FORMAT}", "a Focus first", "](thread:"} {
		if strings.Contains(sys, gone) {
			t.Errorf("system prompt still has %q", gone)
		}
	}
	if strings.Contains(sys, "Fennec") && strings.Contains(board.AgendaFormat(), "Fennec") {
		t.Fatal("the format names one project") // #565
	}
}

func TestAgendaOutcomeReviewMigration(t *testing.T) {
	runner, store, project, now, _ := agendaRunner(t, QuotaTight)
	body := "## Goals\n- Watch TV at home\n\n## Priorities\n- [ ] TV tools and playback stay usable\n  - [ ] Connect the TV to the tailnet (TV-9)\n  - [x] Fast-forward the repository (TV-8)\n\n## Next\n\n## Backlog\n\n## Shipped\n"
	withAgenda(t, store, project, body)
	if _, err := store.ChangeAgenda(project.ID, func(agenda *board.AgendaBook) error {
		agenda.Reviewed = ""
		agenda.Reformat = *now
		agenda.ReviewRequested = "outcomes-v1:previous-review"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if why := board.AgendaOldFormat(body); why != "" {
		t.Fatalf("fixture must pass the old structural check: %s", why)
	}
	tick(runner, project, *now)
	wakes := agendaWakes(t, store, project)
	if len(wakes) != 1 || !strings.Contains(wakes[0].Body, "review outcome grouping and completed upkeep") {
		t.Fatalf("existing project did not get a semantic review: %+v", wakes)
	}
	if book(t, store, project).Reviewed != "" {
		t.Fatal("scheduling a review must not acknowledge it")
	}
	drain(t, store, project)
	*now = now.Add(time.Hour)
	tick(runner, project, *now)
	if len(agendaWakes(t, store, project)) != 0 {
		t.Fatal("review repeated within the daily retry gap")
	}
	*now = now.Add(24 * time.Hour)
	tick(runner, project, *now)
	if len(agendaWakes(t, store, project)) != 1 {
		t.Fatal("unacknowledged review was not retried")
	}
	drain(t, store, project)
	tools := Tools{Store: store, Project: project.ID}
	read, err := tools.knowledge(json.RawMessage(`{"action":"read","id":"AGENDA"}`))
	if err != nil || !strings.Contains(read, "review_revision: "+board.AgendaReviewRevision(body)) {
		t.Fatalf("missing review revision: %s, %v", read, err)
	}
	if _, err := tools.agenda(json.RawMessage(`{"action":"reviewed","revision":"stale"}`)); err == nil {
		t.Fatal("stale content acknowledged")
	}
	repaired := strings.Replace(body, "- [ ] TV tools and playback stay usable\n  - [ ] Connect the TV to the tailnet (TV-9)\n  - [x] Fast-forward the repository (TV-8)", "- [ ] The TV connects remotely through the tailnet\n  - [ ] Connect the TV to the tailnet (TV-9)", 1)
	repaired += "- [x] The repository matches upstream\n  - [x] Fast-forward the repository (TV-8)\n"
	withAgenda(t, store, project, repaired)
	acknowledge, _ := json.Marshal(map[string]string{"action": "reviewed", "revision": board.AgendaReviewRevision(repaired)})
	if _, err := tools.agenda(acknowledge); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(25 * time.Hour)
	tick(runner, project, *now)
	for _, wake := range agendaWakes(t, store, project) {
		if strings.Contains(wake.Body, "## Agenda format") {
			t.Fatal("unchanged reviewed content got another review")
		}
	}
	drain(t, store, project)
	withAgenda(t, store, project, body)
	if _, err := store.ChangeAgenda(project.ID, func(agenda *board.AgendaBook) error {
		agenda.Reviewed = board.AgendaReviewRevision(repaired)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(25 * time.Hour)
	tick(runner, project, *now)
	if wakes := agendaWakes(t, store, project); len(wakes) != 1 || !strings.Contains(wakes[0].Body, "## Agenda format") {
		t.Fatal("changed content did not trigger another semantic review")
	}
}

// An agenda from before FEN-484 gets a session that asks the owner agent
// to rewrite it, at once and then at most daily while it stays old; one in
// the format gets none.
func TestAgendaFormatSession(t *testing.T) {
	r, s, p, now, _ := agendaRunner(t, QuotaTight)
	s.ChangeAgenda(p.ID, func(a *board.AgendaBook) error { a.Week = board.ISOWeek(*now, r.zone(p.ID)); return nil })
	withAgenda(t, s, p, "# Agenda\n\n## Direction\n- Tiles for the delivery app (#12)\n- Keep the bill low\n\n## Focus\n- p95 tile latency under 50 ms\n\n## Dirty work\n- [ ] Cache headers on 404s (TIL-9)\n")
	tick(r, p, *now)
	w := agendaWakes(t, s, p)
	if len(w) != 1 || !strings.Contains(w[0].Body, "## Agenda format") || !strings.Contains(w[0].Body, "older section titles (Direction, Focus, Dirty work)") {
		t.Fatalf("no format session: %+v", w)
	}
	if b := book(t, s, p); b.Reformat.IsZero() || b.Sessions[0].Why[0] != "agenda format" {
		t.Fatalf("%+v", b)
	}
	drain(t, s, p)
	*now = now.Add(time.Hour)
	tick(r, p, *now)
	if len(agendaWakes(t, s, p)) != 0 {
		t.Fatal("asked again within the day")
	}
	*now = now.Add(24 * time.Hour)
	tick(r, p, *now)
	if w := agendaWakes(t, s, p); len(w) != 1 || !strings.Contains(w[0].Body, "## Agenda format") {
		t.Fatal("not asked again a day later")
	}
	drain(t, s, p)
	// Rewritten: no more.
	withAgenda(t, s, p, "# Agenda\n\n## Goal\n- Tiles for the delivery app, fast and cheap\n- Our own servers, not the vendor's API\n\n## Recently done\n\n## Now\n- [ ] p95 tile latency under 50 ms\n  - [ ] Cache headers on 404s (TIL-9)\n\n## Next\n\n## Later\n")
	*now = now.Add(48 * time.Hour)
	tick(r, p, *now)
	for _, m := range agendaWakes(t, s, p) {
		if strings.Contains(m.Body, "## Agenda format") {
			t.Fatal("an agenda in the format asked to be rewritten")
		}
	}
}

// Now's milestones are its open top-level items: not their items, not a
// ticked one, not a bare "Maintenance" left from before; the Goal counts
// its directions.
func TestAgendaMilestones(t *testing.T) {
	r, s, p, _, _ := agendaRunner(t, QuotaNormal)
	withAgenda(t, s, p, "# Agenda\n\n## 目标\n- 方向一\n- 方向二\n\n## 最近完成\n- [x] 做完的成果\n  - [x] 一件 (FEN-1)\n\n## 当前优先级\n- [ ] 用户指定的优先项\n  - [ ] 验收 (FEN-4)\n\n## 进行中\n- [ ] 空闲 CPU 从 5% 降到 1% 以下\n  - [ ] 找来源 (FEN-2)\n- [x] 已达成的里程碑\n- [ ] 维护\n  - [ ] flaky (FEN-3)\n\n## 后续里程碑\n- [ ] 下一个里程碑\n")
	focus, text := r.agendaFocus(p.ID)
	if strings.Join(focus, "|") != "用户指定的优先项|空闲 CPU 从 5% 降到 1% 以下" {
		t.Fatalf("%q", focus)
	}
	if goal := agendaSection(text, board.AgendaGoal); len(goal) != 2 {
		t.Fatalf("%q", goal)
	}
}
