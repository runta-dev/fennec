package wrapped

// Solo personas (Sprinter, Storyteller, Midnight Tinker, Night Philosopher)
// work closely with their agent, so the cards they see never talk about a
// crew or a squad. Squad personas keep the crew wording.

const (
	crewHeadline   = "You run a whole crew."
	soloHeadline   = "Just you and me, working close."
	crewAgrees     = "Your crew agrees."
	soloAgrees     = "Your agent agrees."
	crewTokensLead = "Your crew went through"
	soloTokensLead = "You and your agent went through"
	crewGuestLine  = "Joined the crew this year"
	soloGuestLine  = "Stopped by this year"
)

// soloHighlightLines replace the highlight lines that mention a crew or a
// squad.
var soloHighlightLines = captionTexts(soloHighlightCaptions)

// soloHighlightCaptions are the same lines split around their bold unit word.
var soloHighlightCaptions = map[string]Caption{
	"total_tokens": {"", "Tokens", " spun up between you and your agent."},
	"messages":     {"", "Prompts", " you traded with your agent, side by side."},
	"agents_used":  {"Different ", "agents", " you worked with up close."},
}

// soloRoles replace crew role titles that say crew.
var soloRoles = map[string]string{"The camera crew": "The camera operator"}

// IsSolo reports whether r's persona sits on the Solo side of the crew axis.
func IsSolo(r Report) bool {
	p := persona(r.Persona.Persona)
	return p.ID != "" && !p.Squad
}

func soloPick(solo bool, crew, alone string) string {
	if solo {
		return alone
	}
	return crew
}

// highlightsFor is r's highlights with the solo lines swapped in.
func highlightsFor(r Report) []Highlight {
	if !IsSolo(r) || len(r.Highlights) == 0 {
		return r.Highlights
	}
	out := append([]Highlight(nil), r.Highlights...)
	for i, h := range out {
		if line, ok := soloHighlightLines[h.ID]; ok {
			out[i].Line = line
		}
	}
	return out
}
