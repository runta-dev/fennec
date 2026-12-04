package owner

import (
	"testing"

	"fennec/internal/board"
)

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
