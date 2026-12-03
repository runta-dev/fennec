package owner

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

func TestAgendaCandidates(t *testing.T) {
	for _, test := range []struct {
		name, body string
		want       int
	}{
		{"next milestone", "## Next\n- [ ] Deliver next milestone", 1},
		{"linked children", "## Now\n- [ ] Milestone\n  - [ ] Review (NR-1)\n  - [ ] Decision (NR-2)", 0},
		{"unlinked child", "## Now\n- [ ] Milestone\n  - [x] Done\n  - [ ] New task\n## Next\n- [ ] Next milestone", 2},
		{"working section", "## Priorities\n- [ ] Priority\n  - [ ] Tracked (NR-1)\n## Working\n- [ ] Agent outcome\n  - [ ] Unlinked task\n## Next\n- [ ] Queued", 2},
		{"completed parent", "## Now\n- [x] Done\n  - [ ] Obsolete child", 0},
		{"later only", "## Goal\n- [ ] Goal\n## Later\n- [ ] Future", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := agendaCandidates(test.body); got != test.want {
				t.Fatalf("candidates = %d, want %d", got, test.want)
			}
		})
	}
}

func TestDispatchSkipsDeletedProject(t *testing.T) {
	r, store, project, now, _ := agendaRunner(t, QuotaPlenty)
	if _, err := store.CreateProject(board.Project{Name: "Remaining project", Key: "RP", Color: "#6b7cff"}); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteProject(project.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.agendaIfDue(project.ID, &agendaMem{}, *now); err != nil {
		t.Fatalf("deleted project's remaining channel: %v", err)
	}
	ledger, err := store.WatcherBook(project.ID)
	if err != nil || ledger.Agenda != nil {
		t.Fatalf("deleted project was scheduled: %+v, %v", ledger.Agenda, err)
	}
}

func TestDispatchQuotaUsesProjectPool(t *testing.T) {
	r, store, project, now, _ := agendaRunner(t, QuotaPlenty)
	r.Usage = func() *Usage { return quotaOf(*now, map[string]float64{"claude": 95, "codex": 5}) }
	for _, test := range []struct {
		settings, want string
	}{
		{`{"dispatch":"multiple","agents":["claude","codex"]}`, QuotaPlenty},
		{`{"dispatch":"single","agent":"claude"}`, QuotaTight},
		{`{"dispatch":"multiple","agents":["claude"]}`, QuotaTight},
		{`{"dispatch":"multiple","agents":["grok"]}`, QuotaTight},
	} {
		if _, err := store.UpdateProject(project.ID, json.RawMessage(test.settings)); err != nil {
			t.Fatal(err)
		}
		if got := r.dispatchQuota(project.ID, *now).Level(*now); got != test.want {
			t.Fatalf("%s: %s, want %s", test.settings, got, test.want)
		}
	}
}

func TestDispatchQuotaUsesNonblockingReading(t *testing.T) {
	r, _, project, now, _ := agendaRunner(t, QuotaPlenty)
	r.Usage = func() *Usage {
		t.Fatal("dispatch check waited for a quota refresh")
		return nil
	}
	r.ModelUsage = func() *Usage { return quotaOf(*now, map[string]float64{"claude": 5, "codex": 5}) }
	if got := r.dispatchQuota(project.ID, *now).Level(*now); got != QuotaPlenty {
		t.Fatalf("cached level = %s", got)
	}
}

func TestWorkSessionDispatchesWithoutChanges(t *testing.T) {
	r, store, project, now, _ := agendaRunner(t, QuotaPlenty)
	if _, err := store.UpdateProject(project.ID, json.RawMessage(`{"agents":["claude","codex"]}`)); err != nil {
		t.Fatal(err)
	}
	r.Usage = func() *Usage { return quotaOf(*now, map[string]float64{"claude": 95, "codex": 5}) }
	withAgenda(t, store, project, "## OKR\n- [ ] O1 Ship useful work\n  - [ ] KR1 Acceptance verified\n  - [ ] KR2 Independent delivery verified\n## Working\n- [ ] [O1·KR1] Await acceptance\n  - [ ] Review (NR-1)\n## Next\n- [ ] [O1·KR2] Deliver an independent milestone\n## Backlog\n## Shipped\n")
	reviewEvents(t, store, project, "Await acceptance")
	drain(t, store, project)
	store.ChangeAgenda(project.ID, func(book *board.AgendaBook) error {
		book.Woke = *now
		book.Week = board.ISOWeek(*now, r.zone(project.ID))
		return nil
	})
	r.tickAgenda(*now, []string{project.ID})
	if len(agendaWakes(t, store, project)) != 0 {
		t.Fatal("woke before spare capacity persisted")
	}
	*now = now.Add(dispatchGap - time.Minute)
	r.tickAgenda(*now, []string{project.ID})
	if len(agendaWakes(t, store, project)) != 0 {
		t.Fatal("woke early")
	}
	r.review = newWatchReview()
	*now = now.Add(time.Minute)
	r.tickAgenda(*now, []string{project.ID})
	wakes := agendaWakes(t, store, project)
	if len(wakes) != 1 || !strings.Contains(wakes[0].Body, "Quota: plenty") || !strings.Contains(wakes[0].Body, "Dispatch capacity") {
		t.Fatalf("capacity wake: %+v", wakes)
	}
	state := book(t, store, project)
	if state.Dispatch.IdleSeconds != 600 || state.Dispatch.Running != 0 || state.Dispatch.Candidates != 1 || state.Dispatch.Capacity != 3 || state.Sessions[0].Why[0] != "unused dispatch capacity" {
		t.Fatalf("dispatch state: %+v, sessions: %+v", state.Dispatch, state.Sessions)
	}
	*now = now.Add(dispatchGap)
	r.tickAgenda(*now, []string{project.ID})
	if len(agendaWakes(t, store, project)) != 1 {
		t.Fatal("duplicated pending capacity wake")
	}
	drain(t, store, project)
	*now = now.Add(time.Minute)
	r.tickAgenda(*now, []string{project.ID})
	if len(agendaWakes(t, store, project)) != 1 {
		t.Fatal("did not retry after a session left capacity unused")
	}
	withAgenda(t, store, project, "## Goal\n- Ship useful work\n## Recently done\n## Now\n- [ ] Milestone\n  - [ ] Dispatched (NR-2)\n## Next\n## Later\n")
	*now = now.Add(time.Minute)
	r.tickAgenda(*now, []string{project.ID})
	if state := book(t, store, project).Dispatch; !state.IdleSince.IsZero() || state.IdleSeconds != 0 {
		t.Fatalf("idle metric did not reset: %+v", state)
	}
}

func TestDispatchProgressCapacityAndQuota(t *testing.T) {
	r, store, project, now, _ := agendaRunner(t, QuotaPlenty)
	state, err := r.dispatchProgress(project.ID, "## Next\n- [ ] More work", QuotaTight, nil, *now)
	if err != nil || !state.IdleSince.IsZero() || state.Capacity != 0 {
		t.Fatalf("tight at zero running: %+v, %v", state, err)
	}
	for count := 0; count < 3; count++ {
		if _, err := store.CreateRequest(project.ID, "person", "Independent work", "Work"); err != nil {
			t.Fatal(err)
		}
		state, err := r.dispatchProgress(project.ID, "## Next\n- [ ] More work", QuotaPlenty, nil, *now)
		if err != nil || state.IdleSince.IsZero() != (count == 2) {
			t.Fatalf("capacity with %d working: %+v, %v", count+1, state, err)
		}
	}
	for _, level := range []string{QuotaPlenty, QuotaNormal, QuotaTight} {
		state, err := r.dispatchProgress(project.ID, "## Next\n- [ ] More work", level, nil, *now)
		if err != nil || !state.IdleSince.IsZero() {
			t.Fatalf("full or tight must not be idle: %+v, %v", state, err)
		}
	}
}
