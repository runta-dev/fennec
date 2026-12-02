package board

import (
	"testing"
	"time"
)

func TestAgentLoadsCountsOnlyCurrentActiveRuns(t *testing.T) {
	store := testStore(t)
	project, err := store.CreateProject(Project{Name: "Load check"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	finished := now.Add(-time.Minute)
	requests := []Request{
		{Number: 1, Agent: "agy", Status: Working, Runs: []Run{{Agent: "codex", State: "running", Started: now.Add(-time.Hour)}, {Agent: "agy", State: "starting", Started: now}}},
		{Number: 2, Agent: "claude", Status: Working, Runs: []Run{{Agent: "claude", State: "running", Started: now}}},
		{Number: 3, Agent: "codex", Status: Review, Runs: []Run{{Agent: "codex", State: Resolved, Started: now, Finished: &finished}}},
		{Number: 4, Agent: "codex", Status: NeedsYou, Runs: []Run{{Agent: "codex", State: "asking", Started: now}}},
		{Number: 5, Agent: "codex", Status: Failed, Runs: []Run{{Agent: "codex", State: "not_started", Started: now}}},
		{Number: 6, Agent: "codex", Status: Working, Runs: []Run{{Agent: "codex", State: "running", Started: now, Finished: &finished}}},
		{Number: 7, Agent: "codex", Status: Working, Deleted: true, Runs: []Run{{Agent: "codex", State: "running", Started: now}}},
		{Number: 8, Agent: "kimi", Status: Working},
	}
	for _, request := range requests {
		if err := store.commit(store.requestPath(project.ID, request.Number), request); err != nil {
			t.Fatal(err)
		}
	}
	loads, err := store.agentLoads()
	if err != nil {
		t.Fatal(err)
	}
	for agent, want := range map[string]int{"agy": 1, "claude": 1, "codex": 0, "kimi": 1} {
		if loads[agent].Running != want {
			t.Fatalf("%s: %+v, want running %d", agent, loads[agent], want)
		}
	}
	if !loads["codex"].LastStarted.Equal(now) {
		t.Fatalf("finished assignments must remain available for rotation: %+v", loads)
	}
	if _, err := store.CreateProject(Project{Name: "Keep project"}); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteProject(project.ID); err != nil {
		t.Fatal(err)
	}
	loads, err = store.agentLoads()
	if err != nil || len(loads) != 0 {
		t.Fatalf("deleted project counted: %v, %v", loads, err)
	}
}
