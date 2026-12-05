package wrapped

import (
	"slices"
	"strings"
)

// SecretPersona is the hidden ninth title. It is not one of Personas: the
// three axes still pick one of the eight, and a year whose numbers are far
// out of the usual range wears this title, art and line over that pick.
var SecretPersona = Persona{ID: "offworlder", Title: "Offworlder", Praise: "Your numbers are out of this world."}

// The secret persona's bars. Any one of them is enough. They are set from
// public usage figures (roughly the top few percent of a general user base)
// and are meant to be retuned once real years come in.
const (
	// SecretMinTokens is the token total that unlocks it.
	SecretMinTokens = 10_000_000_000
	// SecretMinPrompts is the count of the person's own messages that
	// unlocks it; unlike tokens, every agent's local history records these.
	SecretMinPrompts = 15_000
	// SecretMinAgents is how many agents must each be in regular use.
	SecretMinAgents = 4
	// SecretAgentSharePct is the share of the person's messages an agent
	// needs to count as in regular use, in percent.
	SecretAgentSharePct = 10
	// SecretMinAgentPrompts is the fewest messages a year needs before the
	// agents bar applies, so a handful of trial messages cannot unlock it.
	SecretMinAgentPrompts = 1_000
)

// The bars a year can clear, in the order PersonaResult.SecretBy lists them.
const (
	SecretByTokens  = "tokens"
	SecretByPrompts = "prompts"
	SecretByAgents  = "agents"
)

// regularAgents counts the agents that each hold at least
// SecretAgentSharePct of the person's messages.
func regularAgents(r Report) int {
	total := r.Total.MessagesFromMe
	if total == 0 {
		return 0
	}
	n := 0
	for _, s := range r.Agents {
		if s.MessagesFromMe*100 >= total*SecretAgentSharePct {
			n++
		}
	}
	return n
}

// secretBars lists every bar the year cleared, in a fixed order: tokens,
// prompts, agents. An empty list is an ordinary year.
func secretBars(r Report) []string {
	var bars []string
	if r.Total.Tokens != nil && r.Total.Tokens.Total >= SecretMinTokens {
		bars = append(bars, SecretByTokens)
	}
	if r.Total.MessagesFromMe >= SecretMinPrompts {
		bars = append(bars, SecretByPrompts)
	}
	if r.Total.MessagesFromMe >= SecretMinAgentPrompts && regularAgents(r) >= SecretMinAgents {
		bars = append(bars, SecretByAgents)
	}
	return bars
}

// asSecret keeps the axes pick in Persona and Axes, so every card that
// reads the axes is unchanged, and swaps in the secret title, art and line.
// SecretBy joins the cleared bars with commas.
func (p PersonaResult) asSecret(bars []string) PersonaResult {
	p.Secret, p.SecretBy = SecretPersona.ID, strings.Join(bars, ",")
	p.Title, p.Art, p.Praise = SecretPersona.Title, SecretPersona.ID, SecretPersona.Praise
	return p
}

// secretLead is the highlight for one cleared bar.
func secretLead(r Report, bar string) (Highlight, bool) {
	want := map[string]string{SecretByTokens: "total_tokens", SecretByPrompts: "messages"}[bar]
	for _, c := range volumeCandidates(r) {
		if c.ID == want {
			return c, true
		}
	}
	if bar == SecretByAgents {
		v := int64(max(countedAgentsUsed(r), regularAgents(r)))
		return Highlight{ID: "agents_used", Category: CategoryConsistency, Unit: "agents",
			Value: v, Display: fmtCount(v, "agent", "agents"), Line: HighlightLines["agents_used"]}, true
	}
	return Highlight{}, false
}

// secretHighlights shows why the year unlocked the secret persona: one
// highlight for each cleared bar, tokens first, each marked Rare, and then
// the year's ordinary highlights to fill the three places.
func secretHighlights(r Report, bars []string) []Highlight {
	var picks []Highlight
	for _, bar := range bars {
		if h, ok := secretLead(r, bar); ok {
			h.Rare = true
			picks = append(picks, h)
		}
	}
	for _, h := range r.Highlights {
		if !slices.ContainsFunc(picks, func(p Highlight) bool { return p.ID == h.ID }) {
			picks = append(picks, h)
		}
	}
	if len(picks) > 3 {
		picks = picks[:3]
	}
	return picks
}
