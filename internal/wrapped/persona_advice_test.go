package wrapped

import (
	"regexp"
	"testing"
)

// Crew-axis wording a persona must never be given: a Solo persona gets no
// crew, commander or multi-agent advice, and a Squad persona is never told
// to go and find another agent as if it had only one.
var (
	soloForbidden  = regexp.MustCompile(`(?i)\b(crew|commander|squad|multi-agent|orchestrat\w*|another agent|second agent|more agents|several agents|other agents)\b`)
	squadForbidden = regexp.MustCompile(`(?i)\b(try another agent|try a second agent|second agent|only one agent|a single agent)\b`)
	houseStyle     = regexp.MustCompile(`(?i)\bAI\b|\x{2014}|\x{2013}`)
)

// adviceReport fires every trigger the advice and beats read: marathon
// sessions, night tokens, one dominant agent, parallel sessions and a long
// first message on continuations, with the given persona and median message.
func adviceReport(id string, median int) Report {
	r := Report{
		TokenSpread: &TokenSpread{WithCache: Spread{Sessions: MarathonMinSessions, Top10Percent: MarathonTopTenPercent,
			DayNight: DayNight{NightPercent: NightTokenPercent, Total: 100},
			ByAgent:  map[string]DayNight{"codex": {Total: 90}, "claude": {Total: 10}}}},
		Habits:  &Habits{Reexplain: &Reexplain{Continuations: ReexplainMinSessions, ContinuationLongOpening: ReexplainMinSessions}},
		Overlap: &Overlap{ActiveMinutes: 100, OverlapMinutes: 100},
		Agents:  map[string]Stats{"codex": {Sessions: 100}},
		Persona: PersonaResult{Persona: id},
	}
	r.personaIn.Messages, r.personaIn.MedianUnits = 10, median
	return r
}

// TestPersonaAdviceMatchesPersona: for every persona, no tip line and no
// crew beat contradicts it. Solo gets no crew, commander or multi-agent
// advice; Squad gets no "try another agent"; Brief never gets the chatty tip
// and Chatty never gets the short-asks tip.
func TestPersonaAdviceMatchesPersona(t *testing.T) {
	for _, p := range Personas {
		t.Run(p.ID, func(t *testing.T) {
			median := 5
			if p.Chatty {
				median = ChattyMedianUnits
			}
			r := adviceReport(p.ID, median)
			shown := map[string]string{}
			for _, tip := range Tips {
				text := tip.TextFor(p)
				if houseStyle.MatchString(text) {
					t.Errorf("%s: tip text %q has AI, an em-dash or an en-dash", tip.ID, text)
				}
				if p.Squad {
					if squadForbidden.MatchString(text) {
						t.Errorf("%s contradicts %s: %q", tip.ID, p.ID, text)
					}
				} else if soloForbidden.MatchString(text) {
					t.Errorf("%s contradicts %s: %q", tip.ID, p.ID, text)
				}
				if tip.Fires(r) {
					shown[tip.ID] = text
				}
				if tip.ID == "rich_context" && tip.Fires(r) != p.Chatty || tip.ID == "short_asks" && tip.Fires(r) && p.Chatty {
					t.Errorf("%s: talk tip %s fires wrongly (chatty=%v)", p.ID, tip.ID, p.Chatty)
				}
			}
			for _, id := range []string{"parallel_sessions", "one_agent_tokens"} {
				if shown[id] == "" {
					t.Fatalf("fixture does not fire %s", id)
				}
			}
			// What the advice card ships is the persona's line, in order.
			for _, m := range adviceCard(r).Vars["tips"].([]map[string]any) {
				text := m["takeaway"].(string)
				if text != shown[m["id"].(string)] {
					t.Errorf("card shows %q for %s, want %q", text, m["id"], shown[m["id"].(string)])
				}
				if !p.Squad && soloForbidden.MatchString(text) || p.Squad && squadForbidden.MatchString(text) {
					t.Errorf("card line contradicts %s: %q", p.ID, text)
				}
			}
			// The crew beat (insight and takeaway) in its three states.
			neutral := adviceReport(p.ID, median)
			neutral.Overlap.OverlapMinutes = 0
			neutral.Agents = map[string]Stats{"codex": {Sessions: 50}, "cursor": {Sessions: 50}}
			one := adviceReport(p.ID, median)
			one.Overlap.OverlapMinutes = 0
			for name, rep := range map[string]Report{"parallel": r, "neutral": neutral, "one_agent": one} {
				b := crewBeat(rep)
				text := b.Insight + " " + b.Takeaway
				if p.Squad && squadForbidden.MatchString(text) || !p.Squad && soloForbidden.MatchString(text) {
					t.Errorf("%s crew beat for %s contradicts it: %q", name, p.ID, text)
				}
			}
		})
	}
}

// A Solo persona never gets the old "you're running a crew, try a commander
// agent" line, and a Squad persona still does.
func TestParallelSessionsTipByPersona(t *testing.T) {
	var tip Tip
	for _, x := range Tips {
		if x.ID == "parallel_sessions" {
			tip = x
		}
	}
	if got := tip.TextFor(persona("sprinter")); soloForbidden.MatchString(got) {
		t.Errorf("solo parallel tip %q", got)
	}
	if got := tip.TextFor(persona("conductor")); got != tip.Text {
		t.Errorf("squad parallel tip %q", got)
	}
	if got := tip.TextFor(Persona{}); got != tip.Text {
		t.Errorf("no persona parallel tip %q", got)
	}
}
