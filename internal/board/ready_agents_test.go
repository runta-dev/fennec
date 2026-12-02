package board

import (
	"slices"
	"testing"
)

// FEN-603: a new project uses every agent ready on the cloud computer.
func TestStarterProjectUsesTheReadyAgents(t *testing.T) {
	s := testStore(t)
	if added, err := s.AddStarterProject("My tasks", "", "codex", "kimi"); err != nil || !added {
		t.Fatal("starter not added", added, err)
	}
	p, err := s.Project(StarterProjectID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.Pool(), []string{"codex", "kimi"}) || p.DefaultAgent() != "codex" {
		t.Fatalf("pool %v default %q, want codex and kimi", p.Pool(), p.DefaultAgent())
	}
	if len(p.Workers) != 2 || !p.Workers[0].On || p.Workers[0].Agent != "codex" {
		t.Fatalf("workers %+v", p.Workers)
	}
}

func TestStarterProjectWithoutReadyAgentsKeepsClaude(t *testing.T) {
	s := testStore(t)
	if _, err := s.AddStarterProject("My tasks", ""); err != nil {
		t.Fatal(err)
	}
	p, err := s.Project(StarterProjectID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.Pool(), []string{"claude"}) || len(p.Agents) != 0 {
		t.Fatalf("pool %v agents %v", p.Pool(), p.Agents)
	}
}

func TestWithReadyAgentsDropsUnknownAndRepeated(t *testing.T) {
	p := WithReadyAgents(Project{Name: "x"}, []string{"codex", "nope", "codex", "claude"})
	if !slices.Equal(p.Agents, []string{"codex", "claude"}) || len(p.Workers) != 2 {
		t.Fatalf("agents %v workers %+v", p.Agents, p.Workers)
	}
	if q := WithReadyAgents(Project{Name: "x"}, []string{"nope"}); q.Agents != nil || q.Workers != nil {
		t.Fatalf("unknown only should change nothing: %+v", q)
	}
	s := testStore(t)
	made, err := s.CreateProject(WithReadyAgents(Project{Name: "Made"}, []string{"grok", "codex"}))
	if err != nil || !slices.Equal(made.Pool(), []string{"grok", "codex"}) {
		t.Fatal(made.Pool(), err)
	}
}
