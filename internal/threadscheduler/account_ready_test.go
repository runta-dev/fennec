package threadscheduler

import (
	"context"
	"strings"
	"testing"

	"fennec/internal/board"
)

func TestMain(m *testing.M) {
	AgentReadyAt = func(home, agent, location string) agentReadiness {
		return agentReadiness{SignedIn: true, Installed: true, Ready: true}
	}
	m.Run()
}

func TestStartRunFailsWhenAgentSignedOut(t *testing.T) {
	AgentReadyAt = func(home, agent, location string) agentReadiness {
		return agentReadiness{SignedIn: false, Installed: true, Ready: false}
	}
	t.Cleanup(func() {
		AgentReadyAt = func(home, agent, location string) agentReadiness {
			return agentReadiness{SignedIn: true, Installed: true, Ready: true}
		}
	})
	store := board.Store{Home: t.TempDir(), Role: "cloud", RunID: board.RunIDs("signed-out")}
	p, r := startingRequest(t, store)
	e := &executorFixture{}
	if err := StartRun(context.Background(), store, e, "fen", p, r); err != nil {
		t.Fatal(err)
	}
	got, state := lastRunState(t, store, p, r.Number)
	if e.starts != 0 {
		t.Fatal("started agent despite signed-out account", e.starts)
	}
	if got.Status != board.Failed || state != "not_started" {
		t.Fatalf("status=%s state=%s failure=%q", got.Status, state, got.Failure)
	}
	if !strings.Contains(got.Failure, "not signed in on cloud") || !strings.Contains(got.Failure, "fen agent login claude") {
		t.Fatalf("unclear failure: %q", got.Failure)
	}
}

func TestStartRunHandsOffWhenAgentNotInstalledLocally(t *testing.T) {
	AgentReadyAt = func(home, agent, location string) agentReadiness {
		return agentReadiness{SignedIn: false, Installed: false, Ready: false}
	}
	t.Cleanup(func() {
		AgentReadyAt = func(home, agent, location string) agentReadiness {
			return agentReadiness{SignedIn: true, Installed: true, Ready: true}
		}
	})
	store := board.Store{Home: t.TempDir(), Role: "local", RunID: board.RunIDs("missing")}
	if err := store.SetRouting(board.Routing{Locations: map[string]string{"claude": "local"}}); err != nil {
		t.Fatal(err)
	}
	p, r := startingRequest(t, store)
	e := &executorFixture{}
	if err := StartRun(context.Background(), store, e, "fen", p, r); err != nil {
		t.Fatal(err)
	}
	got, state := lastRunState(t, store, p, r.Number)
	if e.starts != 0 || got.Status != board.Working || state != "starting" {
		t.Fatalf("starts=%d status=%s state=%s failure=%q", e.starts, got.Status, state, got.Failure)
	}
	if got.RunLocation != "cloud" || got.Runs[len(got.Runs)-1].Location != "cloud" || got.Session != r.Session || got.Agent != r.Agent {
		t.Fatalf("incorrect cloud handoff: %+v", got)
	}
}

func TestStartRunStillStartsWhenSignedIn(t *testing.T) {
	AgentReadyAt = func(home, agent, location string) agentReadiness {
		return agentReadiness{SignedIn: true, Installed: true, Ready: true}
	}
	t.Cleanup(func() {
		AgentReadyAt = func(home, agent, location string) agentReadiness {
			return agentReadiness{SignedIn: true, Installed: true, Ready: true}
		}
	})
	store := board.Store{Home: t.TempDir(), Role: "cloud", RunID: board.RunIDs("signed-in")}
	p, r := startingRequest(t, store)
	e := &executorFixture{}
	if err := StartRun(context.Background(), store, e, "fen", p, r); err != nil {
		t.Fatal(err)
	}
	got, state := lastRunState(t, store, p, r.Number)
	if e.starts != 1 || got.Status != board.Working || state != "running" {
		t.Fatalf("starts=%d status=%s state=%s", e.starts, got.Status, state)
	}
}

func TestMissingLocalAgentStartsOnCloud(t *testing.T) {
	previous := AgentReadyAt
	t.Cleanup(func() { AgentReadyAt = previous })
	AgentReadyAt = func(home, agent, location string) agentReadiness {
		return agentReadiness{Installed: location == "cloud", SignedIn: location == "cloud", Ready: location == "cloud"}
	}
	store := board.Store{Home: t.TempDir(), Role: "local"}
	project, request := startingRequest(t, store)
	local := &executorFixture{}
	if err := StartRun(context.Background(), store, local, "fen", project, request); err != nil {
		t.Fatal(err)
	}
	store.Role = "cloud"
	cloud := &executorFixture{}
	step(t, Scheduler{Store: store, Executor: cloud})
	got, state := lastRunState(t, store, project, request.Number)
	if local.starts != 0 || cloud.starts != 1 || state != "running" || got.Agent != request.Agent || got.RunLocation != "cloud" {
		t.Fatalf("local=%d cloud=%d state=%s agent=%s location=%s", local.starts, cloud.starts, state, got.Agent, got.RunLocation)
	}
}

func TestUnavailableCloudAgentFallsBackWithinProject(t *testing.T) {
	previous := AgentReadyAt
	t.Cleanup(func() { AgentReadyAt = previous })
	AgentReadyAt = func(home, agent, location string) agentReadiness {
		return agentReadiness{Installed: agent == "codex", SignedIn: agent == "codex", Ready: agent == "codex"}
	}
	store := board.Store{Home: t.TempDir(), Role: "cloud"}
	project, err := store.CreateProject(board.Project{Name: "Fallback", Agents: []string{"agy", "codex"}})
	if err != nil {
		t.Fatal(err)
	}
	request, err := store.CreateRequestWith(project.ID, "me", "Work", "Do it", nil, board.Choice{Agent: "agy", Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	executor := &executorFixture{}
	if err := StartRun(context.Background(), store, executor, "fen", project, request); err != nil {
		t.Fatal(err)
	}
	got, state := lastRunState(t, store, project, request.Number)
	if executor.starts != 1 || state != "running" || got.Agent != "codex" || got.Runs[0].Agent != "codex" || got.Model != "" || got.Effort != "" {
		t.Fatalf("starts=%d request=%+v", executor.starts, got)
	}
	if _, err := store.ReassignStart(project.ID, request.Number, request.Session, "agy", "local"); err != board.ErrConflict {
		t.Fatalf("reassigned a running session: %v", err)
	}
}

// FEN-743: a thread that names a model is never moved to another agent (and
// so another model) when its own can't start; it fails and says why.
func TestUnavailableAgentWithAModelFailsInsteadOfSwitching(t *testing.T) {
	previous, check := AgentReadyAt, board.ModelCheck
	t.Cleanup(func() { AgentReadyAt, board.ModelCheck = previous, check })
	board.ModelCheck = nil
	AgentReadyAt = func(home, agent, location string) agentReadiness {
		return agentReadiness{Installed: agent == "codex", SignedIn: agent == "codex", Ready: agent == "codex"}
	}
	store := board.Store{Home: t.TempDir(), Role: "cloud"}
	project, err := store.CreateProject(board.Project{Name: "Fallback", Agents: []string{"kimi", "codex"}})
	if err != nil {
		t.Fatal(err)
	}
	request, err := store.CreateRequestWith(project.ID, "me", "Work", "Do it", nil, board.Choice{Agent: "kimi", Model: "kimi-code/k3"})
	if err != nil {
		t.Fatal(err)
	}
	executor := &executorFixture{}
	if err := StartRun(context.Background(), store, executor, "fen", project, request); err != nil {
		t.Fatal(err)
	}
	got, err := store.Request(project.ID, request.Number)
	if err != nil {
		t.Fatal(err)
	}
	if executor.starts != 0 || got.Status != board.Failed || got.Agent != "kimi" || got.Model != "kimi-code/k3" || !strings.Contains(got.Failure, "kimi-code/k3") {
		t.Fatalf("starts=%d request=%+v", executor.starts, got)
	}
}
