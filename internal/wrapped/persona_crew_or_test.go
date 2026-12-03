package wrapped

import (
	"testing"
)

func TestCrewAxisORConditions(t *testing.T) {
	// Real concurrent multi-agent year: 1509 sessions with windows, 341 cross-agent
	// overlapping (22.6%), max 7 concurrent, Cursor at 19.8% of messages. Message
	// share alone is not enough (one agent under 20%); (a) and (b) must fire.
	concurrent := Report{
		Agents: map[string]Stats{
			"cursor": {MessagesFromMe: 198},
			"codex":  {MessagesFromMe: 402},
			"claude": {MessagesFromMe: 400},
		},
		Overlap: &Overlap{Sessions: 1509, CrossAgent: 341, MaxSessions: 7},
	}
	got := Choose(PersonaInputFrom(concurrent))
	c := got.Axes.Crew
	if c.Value != "squad" || !c.CrossAgentOverlap || !c.ConcurrentSessions || c.MessageShare {
		t.Fatalf("1509/341/7 must be Squad via (a)+(b) only: %+v", c)
	}
	if c.CrossAgentPercent != 22.6 || c.MaxConcurrentSessions != 7 || c.SessionsWithWindows != 1509 || c.CrossAgentSessions != 341 {
		t.Fatalf("1509/341/7 numbers %+v", c)
	}
	if !PersonaByID(got.Persona).Squad {
		t.Fatalf("persona %s must be Squad", got.Persona)
	}

	// Single-user laptop: no concurrency, two agents by messages -> Solo.
	laptop := Report{
		Agents: map[string]Stats{
			"claude": {MessagesFromMe: 75},
			"cursor": {MessagesFromMe: 25},
		},
		Overlap: &Overlap{Sessions: 40, CrossAgent: 0, MaxSessions: 1},
	}
	if got := Choose(PersonaInputFrom(laptop)); got.Axes.Crew.Value != "solo" ||
		got.Axes.Crew.CrossAgentOverlap || got.Axes.Crew.ConcurrentSessions || got.Axes.Crew.MessageShare {
		t.Fatalf("laptop = %+v, want solo", got.Axes.Crew)
	}

	cases := []struct {
		name                          string
		in                            PersonaInput
		squad, byMsg, byCross, byConc bool
	}{
		{"cross at 15 percent", PersonaInput{SessionsWithWindows: 100, CrossAgentSessions: 15}, true, false, true, false},
		{"cross at 14 percent", PersonaInput{SessionsWithWindows: 100, CrossAgentSessions: 14}, false, false, false, false},
		{"concurrent at 3", PersonaInput{MaxConcurrentSessions: 3}, true, false, false, true},
		{"concurrent at 2", PersonaInput{MaxConcurrentSessions: 2}, false, false, false, false},
		{"message share alone", PersonaInput{AgentMessages: map[string]int{"cursor": 40, "grokbot": 40, "codex": 20}}, true, true, false, false},
		{"exact integer cross below (15 of 101)", PersonaInput{SessionsWithWindows: 101, CrossAgentSessions: 15}, false, false, false, false},
		{"exact integer cross at (16 of 100? 15 of 100)", PersonaInput{SessionsWithWindows: 100, CrossAgentSessions: 15}, true, false, true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := c.in.crewSummary()
			if c.in.isSquad() != c.squad || f.byMessage != c.byMsg || f.byCross != c.byCross || f.byConcurrent != c.byConc {
				t.Fatalf("isSquad=%v flags=%+v, want squad=%v msg=%v cross=%v conc=%v",
					c.in.isSquad(), f, c.squad, c.byMsg, c.byCross, c.byConc)
			}
			a := axesOf(c.in)
			if (a.Crew.Value == "squad") != c.squad || a.Crew.MessageShare != c.byMsg ||
				a.Crew.CrossAgentOverlap != c.byCross || a.Crew.ConcurrentSessions != c.byConc {
				t.Fatalf("axes crew %+v", a.Crew)
			}
		})
	}
}

func TestCrewAxisORTipsFollowPersona(t *testing.T) {
	// A report that is Squad only via concurrency must get Squad tip lines.
	r := adviceReport("conductor", 5)
	r.Persona = PersonaResult{} // force recompute path through TextFor of chosen persona
	r.Overlap = &Overlap{Sessions: 100, CrossAgent: 20, MaxSessions: 5}
	r.Agents = map[string]Stats{"cursor": {MessagesFromMe: 100, Sessions: 100}}
	chosen := Choose(PersonaInputFrom(r))
	if !PersonaByID(chosen.Persona).Squad {
		t.Fatalf("expected Squad persona, got %s", chosen.Persona)
	}
	r.Persona = chosen
	for _, tip := range Tips {
		if tip.ID != "parallel_sessions" {
			continue
		}
		if tip.TextFor(PersonaByID(chosen.Persona)) != tip.Text {
			t.Fatalf("Squad tip should keep crew line, got %q", tip.TextFor(PersonaByID(chosen.Persona)))
		}
	}
	solo := Choose(PersonaInputFrom(Report{
		Agents:  map[string]Stats{"cursor": {MessagesFromMe: 100}},
		Overlap: &Overlap{Sessions: 10, CrossAgent: 0, MaxSessions: 1},
	}))
	if PersonaByID(solo.Persona).Squad {
		t.Fatalf("expected Solo, got %s", solo.Persona)
	}
	for _, tip := range Tips {
		if tip.ID != "parallel_sessions" {
			continue
		}
		if soloForbidden.MatchString(tip.TextFor(PersonaByID(solo.Persona))) {
			t.Fatalf("Solo tip contradicts: %q", tip.TextFor(PersonaByID(solo.Persona)))
		}
	}
}
