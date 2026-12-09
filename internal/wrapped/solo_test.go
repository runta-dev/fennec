package wrapped

import (
	"regexp"
	"strings"
	"testing"
)

var crewWords = regexp.MustCompile(`(?i)\bcrew\b|squad|commander`)

// renderedCopy is every line of copy the cards show: card lines and
// footnotes, insights, crew rows, highlights and tips. Axis names on the
// persona's stat bars are labels, not copy, and are left out.
func renderedCopy(r Report) []string {
	var out []string
	for _, c := range r.Cards {
		out = append(out, c.Lines...)
		out = append(out, c.Footnote)
		if c.Beat != nil {
			out = append(out, c.Beat.Insight, c.Beat.Takeaway)
		}
		if rows, ok := c.Vars["rows"].([]map[string]any); ok {
			for _, row := range rows {
				for _, k := range []string{"role", "tagline", "line"} {
					if s, ok := row[k].(string); ok {
						out = append(out, s)
					}
				}
			}
		}
		if hs, ok := c.Vars["highlights"].([]Highlight); ok {
			for _, h := range hs {
				out = append(out, h.Line)
			}
		}
		if tips, ok := c.Vars["tips"].([]map[string]any); ok {
			for _, tp := range tips {
				for _, k := range []string{"takeaway", "because"} {
					if s, ok := tp[k].(string); ok {
						out = append(out, s)
					}
				}
			}
		}
	}
	return out
}

func personaReport(id string) Report {
	r := Report{Year: 2026, Agents: map[string]Stats{
		"claude": {Sessions: 40, ActiveDays: 20, MessagesFromMe: 300, WordsFromMe: 9000, Events: 500, BusiestHour: 23, BusiestWeekday: "Tuesday", LongestBackAndForth: 30,
			Tokens: &Tokens{Total: 5_000_000, Input: 4_000_000, Output: 1_000_000}},
		"codex":  {Sessions: 10, ActiveDays: 5, MessagesFromMe: 50, WordsFromMe: 900, Events: 60, BusiestHour: 14, BusiestWeekday: "Friday", Tokens: &Tokens{Total: 400_000, Input: 300_000, Output: 100_000}},
		"cursor": {Sessions: 1, ActiveDays: 1, MessagesFromMe: 2, WordsFromMe: 20, Events: 3},
	}}
	r.Total = r.Agents["claude"]
	p := PersonaByID(id)
	r.Persona = PersonaResult{Persona: p.ID, Title: p.Title, Praise: p.Praise}
	r.Highlights = []Highlight{
		{ID: "total_tokens", Line: HighlightLines["total_tokens"]},
		{ID: "messages", Line: HighlightLines["messages"]},
		{ID: "agents_used", Line: HighlightLines["agents_used"]},
	}
	r.Cards = buildCards(r)
	return r
}

func TestSoloCopyHasNoCrew(t *testing.T) {
	for _, id := range []string{"sprinter", "storyteller", "midnight_tinker", "night_philosopher"} {
		r := personaReport(id)
		if !IsSolo(r) {
			t.Fatalf("%s is not solo", id)
		}
		all := renderedCopy(r)
		for _, s := range all {
			if crewWords.MatchString(s) {
				t.Errorf("%s shows %q", id, s)
			}
		}
		joined := strings.Join(all, "\n")
		for _, want := range []string{soloHeadline, soloAgrees, soloHighlightLines["total_tokens"]} {
			if !strings.Contains(joined, want) {
				t.Errorf("%s lacks %q", id, want)
			}
		}
	}
}

func TestSquadKeepsCrew(t *testing.T) {
	for _, id := range []string{"conductor", "dungeon_master", "dj", "vampire_lord"} {
		r := personaReport(id)
		if IsSolo(r) {
			t.Fatalf("%s is solo", id)
		}
		joined := strings.Join(renderedCopy(r), "\n")
		for _, want := range []string{crewHeadline, crewAgrees, crewTokensLead, HighlightLines["total_tokens"], HighlightLines["agents_used"]} {
			if !strings.Contains(joined, want) {
				t.Errorf("%s lacks %q", id, want)
			}
		}
	}
}

func TestHighlightCaptionsKeepBoldSeparate(t *testing.T) {
	for id, c := range highlightCaptions {
		if c.Bold == "" || strings.Contains(c.Text(), "*") || strings.Contains(c.Text(), "<") {
			t.Errorf("%s caption %+v needs a plain bold span and no markup", id, c)
		}
		if HighlightLines[id] != c.Text() {
			t.Errorf("%s line %q != caption text %q", id, HighlightLines[id], c.Text())
		}
	}
	for id, c := range soloHighlightCaptions {
		if c.Bold == "" || soloHighlightLines[id] != c.Text() {
			t.Errorf("solo %s caption %+v is not bold or does not match its line", id, c)
		}
		if got := CaptionFor(Highlight{ID: id, Line: soloHighlightLines[id]}); got != c {
			t.Errorf("solo %s CaptionFor = %+v, want %+v", id, got, c)
		}
	}
}
