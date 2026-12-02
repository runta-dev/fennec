package board

import "testing"

// FEN-145: a request carries the composer's model and effort.
func TestCreateRequestWithModelAndEffort(t *testing.T) {
	s := Store{Home: t.TempDir()}
	p, err := s.CreateProject(Project{Name: "Q"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.CreateRequestWith(p.ID, "me", "Hi", "", nil, Choice{Agent: "codex", Model: "gpt-6.2-sol", Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Request(p.ID, r.Number); got.Agent != "codex" || got.Model != "gpt-6.2-sol" || got.Effort != "high" {
		t.Fatalf("stored %q %q %q", got.Agent, got.Model, got.Effort)
	}
	for _, bad := range []Choice{{Model: "opus"}, {Agent: "claude", Effort: "HIGH"}, {Agent: "claude", Model: "a b"}, {Agent: "claude", Model: "-x"}, {Agent: "nope"}, {Agent: "claude", Location: "edge"}} {
		if _, err := s.CreateRequestWith(p.ID, "me", "Hi", "", nil, bad); err != ErrInvalid {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}

func TestCreateRequestHonorsCloudLocationOverride(t *testing.T) {
	s := Store{Home: t.TempDir(), Role: "cloud"}
	if err := s.SetRouting(Routing{Locations: map[string]string{"claude": "local"}}); err != nil {
		t.Fatal(err)
	}
	p, err := s.CreateProject(Project{Name: "CloudOverride"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.CreateRequestWith(p.ID, "me", "Forced cloud", "", nil, Choice{Agent: "claude", Location: "cloud"})
	if err != nil || r.RunLocation != "cloud" {
		t.Fatalf("got %+v err=%v", r, err)
	}
}

func TestCreateRequestLocationOverridesRouting(t *testing.T) {
	s := Store{Home: t.TempDir(), Role: "local"}
	if err := s.SetRouting(Routing{Locations: map[string]string{"codex": "local"}}); err != nil {
		t.Fatal(err)
	}
	p, err := s.CreateProject(Project{Name: "Override"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.CreateRequestWith(p.ID, "me", "Cloud please", "", nil, Choice{Agent: "codex", Location: "cloud"})
	if err != nil {
		t.Fatal(err)
	}
	if r.RunLocation != "cloud" || r.Runs[0].Location != "cloud" {
		t.Fatalf("override ignored: %+v", r)
	}
	if got := s.Routing(); got.Locations["codex"] != "local" {
		t.Fatalf("override rewrote shared routing: %+v", got)
	}
	local, err := s.CreateRequestWith(p.ID, "me", "Local please", "", nil, Choice{Agent: "codex", Location: "local"})
	if err != nil || local.RunLocation != "local" {
		t.Fatalf("local override: %+v %v", local, err)
	}
}
