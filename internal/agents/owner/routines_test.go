package owner

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

func TestWorkProgressKeepsDemandAcrossRestartAndSharesWake(t *testing.T) {
	r, store, project, now, _ := agendaRunner(t, QuotaPlenty)
	r.Demand = DemandConfig{}
	r.Watch.Off = true
	withAgenda(t, store, project, fullAgenda)
	store.PostMain(project.ID, "person", "Release depends on completing account verification", false)
	store.ChangeAgenda(project.ID, func(agenda *board.AgendaBook) error {
		agenda.Woke = *now
		return nil
	})
	r.tickReviews(*now, []string{project.ID})
	*now = now.Add(11 * time.Minute)
	r.tickReviews(*now, []string{project.ID})
	ledger, _ := store.WatcherBook(project.ID)
	if ledger.Demand == nil || !strings.Contains(ledger.Demand.Work, "account verification") {
		t.Fatalf("evidence not persisted: %+v", ledger.Demand)
	}
	if len(agendaWakes(t, store, project)) != 0 {
		t.Fatal("discovery created an independent work wake")
	}
	r.review = newWatchReview()
	r.tickAgenda(*now, []string{project.ID})
	wakes := agendaWakes(t, store, project)
	if len(wakes) != 1 || !wakes[0].Wake.Demand || !strings.Contains(wakes[0].Body, "## Work session") || !strings.Contains(wakes[0].Body, "account verification") {
		t.Fatalf("unified wake: %+v", wakes)
	}
	ledger, _ = store.WatcherBook(project.ID)
	if ledger.Demand.Work != "" {
		t.Fatal("delivered evidence remained pending")
	}
	*now = now.Add(20 * time.Minute)
	r.review = newWatchReview()
	r.tickReviews(*now, []string{project.ID})
	r.tickAgenda(*now, []string{project.ID})
	if len(agendaWakes(t, store, project)) != 1 {
		t.Fatal("restart duplicated a pending wake")
	}
	r.settleLedger(project.ID, &run{actions: []string{"knowledge:replace"}}, []board.OwnerWake{*wakes[0].Wake}, true)
	ledger, _ = store.WatcherBook(project.ID)
	if ledger.Ledger[board.AgendaName].Acted != 1 || ledger.Demand.Runs[0].Outcome != "proposed" || ledger.Agenda.Sessions[0].Outcome != "acted" {
		t.Fatalf("unified outcomes not recorded: %+v", ledger)
	}
}

func TestProjectPrerequisiteNeedsAgendaBeforeHandled(t *testing.T) {
	for _, text := range projectNeedFixtures {
		t.Run(text, func(t *testing.T) {
			r, store, project, now := reviewRunner(t)
			store.PostMain(project.ID, "person", text, false)
			found, err := r.scanDemand(project.ID, board.DemandBook{}, nil, *now)
			if err != nil {
				t.Fatal(err)
			}
			var candidate *board.DemandCandidate
			for key, value := range found {
				if strings.HasPrefix(key, "intent:") {
					candidate = value
				}
			}
			if candidate == nil || candidate.Score < demandMinGive || candidate.Refs() != 1 {
				t.Fatalf("single casual prerequisite missed: %+v", found)
			}
			store.ChangeDemand(project.ID, func(demand *board.DemandBook) error {
				demand.Candidates = found
				return nil
			})
			tools := Tools{Store: store, Project: project.ID, Author: "person"}
			args, _ := json.Marshal(map[string]string{"action": "handled", "key": candidate.Key, "why": "Recorded dependency and next action"})
			if _, err := tools.demand(args); err == nil {
				t.Fatal("prerequisite marked handled without an agenda entry")
			}
			withAgenda(t, store, project, "# Agenda\n\n## Now\n- [ ] Launch readiness\n  - [ ] "+text+"; confirm the requirement and arrange the next task\n")
			if _, err := tools.demand(args); err != nil {
				t.Fatal(err)
			}
			book, _ := store.WatcherBook(project.ID)
			found, _ = r.scanDemand(project.ID, *book.Demand, nil, now.Add(time.Hour))
			if found[candidate.Key].State != board.DemandStanding {
				t.Fatal("handled prerequisite was reintroduced")
			}
		})
	}
}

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
