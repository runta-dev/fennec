package wrapped

import (
	"strings"
	"testing"
)

func secretReport(tokens int64, prompts ...int) Report {
	r := Report{Agents: map[string]Stats{}}
	for i, n := range prompts {
		r.Agents[Agents[i]] = Stats{MessagesFromMe: n, Sessions: 1}
		r.Total.MessagesFromMe += n
	}
	if tokens > 0 {
		r.Total.Tokens = &Tokens{Total: tokens}
	}
	return r
}

// Any one bar unlocks the secret persona, and every cleared bar is listed;
// a year under all three is ordinary, and so are a few trial messages
// spread over many agents.
func TestSecretBars(t *testing.T) {
	for name, c := range map[string]struct {
		r    Report
		want string
	}{
		"ordinary":         {secretReport(2_000_000_000, 3000, 800), ""},
		"tokens":           {secretReport(SecretMinTokens, 500), "tokens"},
		"just under":       {secretReport(SecretMinTokens-1, SecretMinPrompts-1), ""},
		"prompts":          {secretReport(0, SecretMinPrompts), "prompts"},
		"tokens, prompts":  {secretReport(SecretMinTokens, SecretMinPrompts), "tokens,prompts"},
		"four agents":      {secretReport(0, 400, 300, 200, 100), "agents"},
		"all three":        {secretReport(SecretMinTokens, 6000, 5000, 4000, 3000), "tokens,prompts,agents"},
		"three agents":     {secretReport(0, 1746, 1311, 796, 1), ""},
		"fourth too small": {secretReport(0, 500, 400, 300, 90, 10), ""},
		"trial messages":   {secretReport(0, 10, 10, 10, 10), ""},
		"no messages":      {secretReport(0), ""},
	} {
		if got := strings.Join(secretBars(c.r), ","); got != c.want {
			t.Errorf("%s: secretBars = %q, want %q", name, got, c.want)
		}
	}
}

// The secret persona keeps the axes pick and wears its own title, art and line.
func TestAsSecret(t *testing.T) {
	base := PersonaResult{Persona: "sprinter", Title: "Sprinter", Art: "sprinter", Praise: "x"}
	got := base.asSecret([]string{SecretByTokens, SecretByAgents})
	want := PersonaResult{Persona: "sprinter", Title: SecretPersona.Title, Art: SecretPersona.ID, Praise: SecretPersona.Praise,
		Secret: SecretPersona.ID, SecretBy: "tokens,agents"}
	if got != want {
		t.Fatalf("asSecret = %+v, want %+v", got, want)
	}
	if persona(SecretPersona.ID).ID != "" {
		t.Fatal("the secret persona must stay out of Personas")
	}
}

// Every cleared bar gets a highlight marked Rare, tokens first, and the
// year's ordinary highlights fill what is left of the three places.
func TestSecretHighlights(t *testing.T) {
	show := func(hs []Highlight) string {
		out := ""
		for _, h := range hs {
			out += h.ID
			if h.Rare {
				out += "*"
			}
			out += " "
		}
		return out
	}
	r := secretReport(0, SecretMinPrompts)
	r.Highlights = []Highlight{{ID: "leverage"}, {ID: "active_days"}, {ID: "biggest_day"}}
	if got := show(secretHighlights(r, secretBars(r))); got != "messages* leverage active_days " {
		t.Errorf("prompts: %q", got)
	}
	r = secretReport(SecretMinTokens, 500)
	r.Highlights = []Highlight{{ID: "total_tokens"}, {ID: "agents_used"}, {ID: "active_days"}}
	if got := show(secretHighlights(r, secretBars(r))); got != "total_tokens* agents_used active_days " {
		t.Errorf("tokens: %q", got)
	}
	r = secretReport(SecretMinTokens, SecretMinPrompts)
	r.Highlights = []Highlight{{ID: "total_tokens"}, {ID: "agents_used"}, {ID: "active_days"}}
	if got := show(secretHighlights(r, secretBars(r))); got != "total_tokens* messages* agents_used " {
		t.Errorf("tokens and prompts: %q", got)
	}
	r = secretReport(0, 400, 300, 200, 100)
	r.Highlights = []Highlight{{ID: "leverage"}, {ID: "agents_used"}, {ID: "active_days"}}
	got := secretHighlights(r, secretBars(r))
	if show(got) != "agents_used* leverage active_days " || got[0].Display != "4 agents" {
		t.Errorf("agents: %q %q", show(got), got[0].Display)
	}
	r = secretReport(SecretMinTokens, 6000, 5000, 4000, 3000)
	r.Highlights = []Highlight{{ID: "total_tokens"}, {ID: "agents_used"}, {ID: "active_days"}}
	if got := show(secretHighlights(r, secretBars(r))); got != "total_tokens* messages* agents_used* " {
		t.Errorf("all three: %q", got)
	}
}
