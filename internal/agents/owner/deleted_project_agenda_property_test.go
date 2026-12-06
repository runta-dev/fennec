package owner

import (
	"math/rand"
	"testing"

	"fennec/internal/board"
	"fennec/internal/proptest"
)

// Agenda checks over a board where any subset of projects was deleted never
// fail and never schedule work for a deleted project.
func TestPropertyAgendaChecksSkipDeletedProjects(t *testing.T) {
	proptest.Run(t, 15, func(t *testing.T, r *rand.Rand) {
		runner, store, first, now, _ := agendaRunner(t, proptest.Pick(r, QuotaPlenty, QuotaNormal, QuotaTight))
		ids := []string{first.ID}
		for i := 1 + r.Intn(3); i > 0; i-- {
			p, err := store.CreateProject(board.Project{Name: "Project " + proptest.Word(r, 8), Color: "#6b7cff"})
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, p.ID)
		}
		deleted := map[string]bool{}
		for _, id := range ids {
			if r.Intn(2) == 0 && len(deleted) < len(ids)-1 {
				if err := store.DeleteProject(id); err != nil {
					t.Fatal(err)
				}
				deleted[id] = true
			}
		}
		for _, id := range ids {
			if _, err := runner.agendaIfDue(id, &agendaMem{}, *now); err != nil {
				t.Fatalf("agenda check of project %s (deleted %v): %v", id, deleted[id], err)
			}
			if !deleted[id] {
				continue
			}
			if b, err := store.WatcherBook(id); err != nil || b.Agenda != nil {
				t.Fatalf("deleted project %s was scheduled: %+v, %v", id, b.Agenda, err)
			}
		}
	})
}
