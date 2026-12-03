package board

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestAgendaKeyResultMeasurements(t *testing.T) {
	for _, test := range []struct {
		name, line, current, target string
		progress                    float64
		measured                    bool
	}{
		{"decreasing", "Latency: 600 ms → 200 ms (baseline: 1000 ms)", "600 ms", "200 ms", .5, true},
		{"increasing", "Coverage: 70% → 90% (baseline: 50%)", "70%", "90%", .5, true},
		{"no baseline", "Latency: 600 ms → 200 ms", "600 ms", "200 ms", 0, false},
		{"unknown", "Latency: not measured → 200 ms", "not measured", "200 ms", 0, false},
		{"qualitative", "Recovery works offline", "", "", 0, false},
		{"units differ", "Latency: 1 s → 200 ms (baseline: 1000 ms)", "1 s", "200 ms", 0, false},
		{"regression", "Rescues: 6 → 1 (baseline: 5)", "6", "1", 0, true},
		{"exceeds target", "Coverage: 100% → 90% (baseline: 50%)", "100%", "90%", 1, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			objectives, remainder := AgendaObjectives("- [ ] O1 Reliability\n  - [ ] KR1 " + test.line)
			if len(objectives) != 1 || len(objectives[0].Results) != 1 || remainder != "" {
				t.Fatalf("parse: %+v %q", objectives, remainder)
			}
			result := objectives[0].Results[0]
			if result.ID != "O1·KR1" || result.Current != test.current || result.Target != test.target {
				t.Fatalf("fields: %+v", result)
			}
			if (result.Progress != nil) != test.measured || result.Progress != nil && *result.Progress != test.progress {
				t.Fatalf("progress: %+v", result)
			}
		})
	}
}

func TestAgendaOKRPreservesUnparsedContent(t *testing.T) {
	body := "Draft awaiting confirmation\n- Old goal\n- [ ] O1 Reliability\n  - [x] KR1 Recovery works\n  - [ ] KR2 Latency: 10 → 1\nUnmatched context"
	objectives, remainder := AgendaObjectives(body)
	if len(objectives) != 1 || *objectives[0].Results[0].Progress != 1 {
		t.Fatalf("results: %+v", objectives)
	}
	for _, text := range []string{"Draft awaiting confirmation", "Old goal", "Unmatched context"} {
		if !strings.Contains(remainder, text) {
			t.Fatalf("lost %s: %s", text, remainder)
		}
	}
	sections := agendaSections("## OKR (2026-12-04 → 2026-12-17)\n" + body)
	if len(sections) != 1 || len(sections[0].Objectives) != 1 || sections[0].Remainder != remainder {
		t.Fatalf("API: %+v", sections)
	}
}

func TestAgendaOKRDoesNotParseCodeExamples(t *testing.T) {
	body := "```markdown\n- [ ] O1 Example only\n  - [ ] KR1 Example: 3 → 1\n```"
	objectives, remainder := AgendaObjectives(body)
	if len(objectives) != 0 || remainder != body {
		t.Fatalf("code became approved OKR: %+v %s", objectives, remainder)
	}
}

func TestCycleCardScoresAllKRsAndOnlyCycleApprovalResetsPeriod(t *testing.T) {
	store := testStore(t)
	project, err := store.CreateProject(Project{Name: "Cycle check"})
	if err != nil {
		t.Fatal(err)
	}
	started := store.now().Add(-14 * 24 * time.Hour)
	store.ChangeAgenda(project.ID, func(book *AgendaBook) error { book.CycleStarted = started; return nil })
	week := AgendaWeek{Kind: AgendaCardWeek, Week: ISOWeek(store.now(), time.UTC), Done: []string{"O1·KR1: 5 → 3"}, Plan: []string{"[O1·KR1] Retry stalled work"}}
	card, _, err := store.ProposeAgendaWeek(project.ID, "Weekly update", "KR changes and initiatives", week, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.DecideWatcher(project.ID, card.ID, DecideApprove, "person", ""); err != nil {
		t.Fatal(err)
	}
	book, err := store.WatcherBook(project.ID)
	if err != nil || !book.Agenda.CycleStarted.Equal(started) {
		t.Fatalf("weekly approval reset cycle: %+v %v", book.Agenda, err)
	}
	week.Kind, week.Topic = AgendaCardAlign, "cycle"
	week.Done = nil
	for index := 1; index <= 12; index++ {
		week.Done = append(week.Done, fmt.Sprintf("KR%d: 0.5, measured evidence", index))
	}
	week.Plan = []string{"O1 Reliable work", "KR1 Rescues: 3 → 1", "KR2 Recovery verified"}
	card, _, err = store.ProposeAgendaWeek(project.ID, "Cycle review", "Scores and next cycle draft", week, 0)
	if err != nil || len(card.Proposal.Agenda.Done) != 12 {
		t.Fatalf("scores lost: %+v %v", card.Proposal, err)
	}
	if _, err = store.DecideWatcher(project.ID, card.ID, DecideApprove, "person", ""); err != nil {
		t.Fatal(err)
	}
	book, err = store.WatcherBook(project.ID)
	if err != nil || !book.Agenda.CycleStarted.After(started) {
		t.Fatalf("approved cycle did not restart: %+v %v", book.Agenda, err)
	}
}
