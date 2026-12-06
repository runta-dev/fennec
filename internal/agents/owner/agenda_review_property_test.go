package owner

import (
	"math/rand"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/proptest"
)

// An agenda that needs a review (an unacknowledged revision or an older
// structure) is asked about at the next check when it was never asked under
// the current review version, otherwise once a day until acknowledged; a
// reviewed, well-formed agenda never is.
func TestPropertyAgendaReviewIsAskedPromptlyAndOnlyWhenNeeded(t *testing.T) {
	bodies := []struct {
		text       string
		wellFormed bool
	}{
		{testAgenda, true},
		{"## Goals\n- Watch TV at home\n\n## Priorities\n- [ ] TV tools and playback stay usable\n  - [ ] Connect the TV to the tailnet (TV-9)\n\n## Next\n\n## Backlog\n\n## Shipped\n", false},
		{"## Goals\n1. Watch TV at home\n## Working\n- [ ] The TV connects remotely through the tailnet\n  - [ ] Connect the TV to the tailnet (TV-9)\n## Next\n", true},
		{"## Direction\n- Fast playback\n\n## Focus\n- [ ] Cold start under a second\n\n## Parking lot\n- Subtitles\n", false},
	}
	proptest.Run(t, 120, func(t *testing.T, r *rand.Rand) {
		runner, store, project, now, _ := agendaRunner(t, QuotaTight)
		asked := func() bool {
			tick(runner, project, *now)
			for _, w := range agendaWakes(t, store, project) {
				if strings.Contains(w.Body, "## Agenda format") {
					return true
				}
			}
			return false
		}
		body := proptest.Pick(r, bodies...)
		withAgenda(t, store, project, body.text)
		rev := board.AgendaReviewRevision(body.text)
		acknowledged := r.Intn(3) == 0
		reviewed := rev
		if !acknowledged {
			reviewed = proptest.Pick(r, "", board.AgendaReviewVersion+"stale")
		}
		askedThisVersion := r.Intn(2) == 0
		requested := proptest.Pick(r, "", "outcomes-v1:previous-review")
		if askedThisVersion {
			requested = proptest.Pick(r, rev, board.AgendaReviewVersion+"other")
		}
		var lastAsked time.Time
		if r.Intn(4) > 0 {
			lastAsked = now.Add(-proptest.Pick(r, time.Duration(0), time.Hour, 23*time.Hour, 25*time.Hour, 48*time.Hour))
		}
		if _, err := store.ChangeAgenda(project.ID, func(a *board.AgendaBook) error {
			a.Reviewed, a.ReviewRequested, a.Reformat = reviewed, requested, lastAsked
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		needed := !acknowledged || !body.wellFormed
		want := needed && (!acknowledged && !askedThisVersion || now.Sub(lastAsked) >= 24*time.Hour)
		got := asked()
		if got != want {
			t.Fatalf("review asked=%v, want %v (acknowledged %v, well formed %v, asked under this version %v, last asked %s ago)",
				got, want, acknowledged, body.wellFormed, askedThisVersion, now.Sub(lastAsked))
		}
		if !got {
			return
		}
		drain(t, store, project)
		later := time.Duration(1+r.Intn(47)) * time.Hour
		*now = now.Add(later)
		if got := asked(); got != (later >= 24*time.Hour) {
			t.Fatalf("asked again %s after an unanswered review request: %v", later, got)
		}
	})
}
