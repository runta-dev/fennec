package owner

import (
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
	for _, want := range []string{"Five sections, each a nested task tree", `"## Agenda format"`, "rewrite AGENDA.md into the format first",
		"Direction → Goal", "Not now and Parking lot → Later", "merge it into Recently done"} {
		if !strings.Contains(sys, want) {
			t.Errorf("system prompt lacks %q", want)
		}
	}
	for _, gone := range []string{"Dirty work:", "Parking lot (not now)", "{NOW}", "{AGENDA_FORMAT}", "a Focus first", "](thread:"} {
		if strings.Contains(sys, gone) {
			t.Errorf("system prompt still has %q", gone)
		}
	}
	if strings.Contains(sys, "Fennec") && strings.Contains(board.AgendaFormat(), "Fennec") {
		t.Fatal("the format names one project") // #565
	}
}

// An agenda from before FEN-484 gets a session that asks the owner agent
// to rewrite it, at once and then at most daily while it stays old; one in
// the format gets none.
func TestAgendaFormatSession(t *testing.T) {
	r, s, p, now, _ := agendaRunner(t, QuotaNormal)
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
	withAgenda(t, s, p, "# Agenda\n\n## 目标\n- 方向一\n- 方向二\n\n## 最近完成\n- [x] 做完的成果\n  - [x] 一件 (FEN-1)\n\n## 现在\n- [ ] 空闲 CPU 从 5% 降到 1% 以下\n  - [ ] 找来源 (FEN-2)\n- [x] 已达成的里程碑\n- [ ] 维护\n  - [ ] flaky (FEN-3)\n\n## 接下来\n- [ ] 下一个里程碑\n")
	focus, text := r.agendaFocus(p.ID)
	if strings.Join(focus, "|") != "空闲 CPU 从 5% 降到 1% 以下" {
		t.Fatalf("%q", focus)
	}
	if goal := agendaSection(text, board.AgendaGoal); len(goal) != 2 {
		t.Fatalf("%q", goal)
	}
}
