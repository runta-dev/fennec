package owner

import (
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
