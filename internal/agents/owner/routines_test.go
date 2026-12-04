package owner

import (
	"strings"
	"testing"

	"fennec/internal/board"
)

func TestOrdinaryCompletionDoesNotReviewRoutines(t *testing.T) {
	r, store, project, now := reviewRunner(t)
	r.trigger(project.ID, board.WatcherTrigger{Kind: "thread_done", Ref: "NR-1", At: *now})
	book, _ := store.WatcherBook(project.ID)
	if len(book.Pending) != 0 {
		t.Fatal("ordinary completion queued routine upkeep")
	}
	r.trigger(project.ID, board.WatcherTrigger{Kind: "release", Ref: "NR-2", At: *now})
	book, _ = store.WatcherBook(project.ID)
	if len(book.Pending) != 1 || book.Pending[0].Kind != "release" {
		t.Fatal("release verification evidence was lost")
	}
}

func TestWeeklyConfirmationBelongsToGoalAlignment(t *testing.T) {
	r, store, project, now, _ := agendaRunner(t, QuotaPlenty)
	withAgenda(t, store, project, fullAgenda)
	store.PostMain(project.ID, "person", "Continue the plan", false)
	r.alignIfDue(project.ID, *now)
	*now = now.Add(alignFirstLook)
	r.alignIfDue(project.ID, *now)
	wakes := alignWakes(t, store, project)
	if len(wakes) != 1 || !strings.Contains(wakes[0].Body, "Weekly agenda card") {
		t.Fatalf("weekly confirmation not owned by alignment: %+v", wakes)
	}
	r.tickAgenda(*now, []string{project.ID})
	*now = now.Add(6 * time.Minute)
	r.tickAgenda(*now, []string{project.ID})
	for _, wake := range agendaWakes(t, store, project) {
		if strings.Contains(wake.Body, "Weekly agenda card") || strings.Contains(wake.Body, "## Alignment") {
			t.Fatal("work progress duplicated goal confirmation")
		}
	}
}
