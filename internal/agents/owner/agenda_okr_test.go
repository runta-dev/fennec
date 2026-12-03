package owner

import (
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

func TestKRStallAndCycleAreIndependentOfWeeklyApproval(t *testing.T) {
	now := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	book := board.AgendaBook{Aligned: now, CycleStarted: now.Add(-agendaStale), KRs: map[string]board.AgendaKRObservation{
		"O1·KR1": {Value: "3", Changed: now.Add(-agendaStale)},
		"O1·KR2": {Value: "2", Changed: now.Add(-time.Hour)},
	}}
	gaps := okrGaps(book, now)
	if len(gaps) != 2 || !strings.Contains(gaps[0].why, "cycle ended") || !strings.Contains(gaps[1].why, "O1·KR1 unchanged") {
		t.Fatalf("gaps: %+v", gaps)
	}
	book.CycleEnded = now.Add(time.Hour)
	if gaps = okrGaps(book, now); len(gaps) != 1 {
		t.Fatalf("explicit cycle end: %+v", gaps)
	}
}

func TestKRFocusStableAcrossReadings(t *testing.T) {
	file := board.WatcherFile{Watchers: []board.Watcher{{Name: "latency", State: board.WatcherActive, Focus: "O1·KR1 Latency: 600 ms → 200 ms"}}}
	if watcher := focusWatcher(file, "O1·KR1 Latency: 400 ms → 200 ms"); watcher == nil {
		t.Fatal("reading change lost monitor")
	}
	if watcher := focusWatcher(file, "O2·KR1 Latency: 600 ms → 200 ms"); watcher != nil {
		t.Fatal("cross-objective monitor match")
	}
	if measurable("O1·KR1 KR1 Recovery works offline") {
		t.Fatal("identifier treated as measurement")
	}
	if !measurable("O1·KR1 KR1 Latency: 400 ms → 200 ms") {
		t.Fatal("numeric KR not measurable")
	}
	if !measurable("O1·KR1 KR1 Recovery p95 ≤ 15 seconds, first reading pending") {
		t.Fatal("numeric target without a reading still needs monitoring")
	}
}

func TestKRObservationsPersistAndRespectExplicitCycle(t *testing.T) {
	runner, store, project, now, _ := agendaRunner(t, QuotaNormal)
	*now = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	body := "## OKR (2026-12-04 → 2026-12-17)\n- [ ] O1 Reliable work\n  - [ ] KR1 Rescues: 3 → 1 (baseline: 5)\n  - [ ] KR2 Recovery verified\n"
	withAgenda(t, store, project, body)
	book, err := runner.observeKRs(project.ID, *now)
	if err != nil || book.CycleStarted.Day() != 4 || book.CycleEnded.Day() != 18 || len(book.KRs) != 2 {
		t.Fatalf("initial: %+v %v", book, err)
	}
	initial := book.KRs["O1·KR1"].Changed
	*now = now.Add(24 * time.Hour)
	book, err = runner.observeKRs(project.ID, *now)
	if err != nil || !book.KRs["O1·KR1"].Changed.Equal(initial) {
		t.Fatalf("unchanged: %+v %v", book, err)
	}
	withAgenda(t, store, project, strings.Replace(body, "Rescues: 3", "Rescues: 2", 1))
	book, err = runner.observeKRs(project.ID, *now)
	if err != nil || !book.KRs["O1·KR1"].Changed.Equal(*now) || !book.KRs["O1·KR2"].Changed.Equal(initial) {
		t.Fatalf("changed: %+v %v", book, err)
	}
}

func TestObjectivesAreNotDispatchCandidates(t *testing.T) {
	body := "## OKR\n- [ ] O1 Reliable work\n  - [ ] KR1 Rescues: 3 → 1\n  - [ ] KR2 Recovery verified\n## Working\n- [ ] [O1·KR1] Retry interrupted work\n  - [ ] Implement retry\n"
	if got := agendaCandidates(body); got != 1 {
		t.Fatalf("objectives counted as work: %d", got)
	}
}

func TestObjectiveDraftsAreNotApprovedFocus(t *testing.T) {
	runner, store, project, _, _ := agendaRunner(t, QuotaNormal)
	withAgenda(t, store, project, "## OKR\n- [ ] Draft O1: a proposed goal, awaiting confirmation\n## Working\n- [ ] Legacy work awaiting KR assignment\n")
	if focus, _ := runner.agendaFocus(project.ID); len(focus) != 0 {
		t.Fatalf("drafts treated as approved: %v", focus)
	}
}
