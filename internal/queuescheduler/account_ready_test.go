package queuescheduler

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

func TestStartRunFailsWhenAgentNotInstalledLocally(t *testing.T) {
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
	if e.starts != 0 || got.Status != board.Failed || state != "not_started" {
		t.Fatalf("starts=%d status=%s state=%s failure=%q", e.starts, got.Status, state, got.Failure)
	}
	if !strings.Contains(got.Failure, "not installed on this Mac") {
		t.Fatalf("unclear failure: %q", got.Failure)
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
