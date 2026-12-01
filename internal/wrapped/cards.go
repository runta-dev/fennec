package wrapped

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Card is one "agents gossiping about you" card (design v8). The copy is
// fixed; only the speaker and the collector's numbers vary.
type Card struct {
	ID         string         `json:"id"`
	Speaker    string         `json:"speaker"`
	TemplateID string         `json:"template_id"`
	Lines      []string       `json:"lines"`
	Footnote   string         `json:"footnote,omitempty"`
	Vars       map[string]any `json:"vars"`
}

var displayNames = map[string]string{"claude": "Claude", "codex": "Codex", "cursor": "Cursor", "grok": "Grok Bot", "pi": "Pi", "kimi": "Kimi", "agy": "Antigravity", "fennec": "Fennec"}

// Regular is whether an agent has enough data for claims about its role:
// at least 3 sessions and 10 messages from the person. Agents below it
// still appear, as a guest with a neutral line and no stat, and do not
// count toward the persona's agent rules.
func Regular(s Stats) bool { return s.Sessions >= 3 && s.MessagesFromMe >= 10 }

// crewRoles are the fixed crew card rows. Each agent shows ONE signature
// stat: the first of its candidates the collector has (sessions and turns
// need a count above zero; the hour needs timestamped activity).
var crewRoles = map[string]struct {
	role, line string
	stats      []string
}{
	"cursor": {"The builders", "Launched on your call", []string{"sessions", "longest_back_and_forth", "busiest_hour_local"}},
	"codex":  {"The camera crew", "Rolls on every scene you call", []string{"busiest_hour_local", "longest_back_and_forth", "sessions"}},
	"claude": {"The strategist", "Gets your hardest product questions", []string{"longest_back_and_forth", "sessions", "busiest_hour_local"}},
	"grok":   {"The coordinator", "Keeps the whole studio on your beat", []string{"sessions", "longest_back_and_forth", "busiest_hour_local"}},
	"pi":     {"The scout", "Tries every idea first", []string{"sessions", "longest_back_and_forth", "busiest_hour_local"}},
	"kimi":   {"The researcher", "Digs up the details you ask for", []string{"longest_back_and_forth", "sessions", "busiest_hour_local"}},
	"agy":    {"The architect", "Plans the build with you", []string{"sessions", "longest_back_and_forth", "busiest_hour_local"}},
}

// pick returns the agent with the highest positive value, comparing the
// values in order; full ties go to the earlier agent in Agents. With no
// data the speaker is Fennec.
func pick(r Report, values ...func(Stats) int) string {
	best := "fennec"
	var bestStats Stats
	for _, agent := range Agents {
		s, ok := r.Agents[agent]
		if !ok {
			continue
		}
		for _, value := range values {
			if value(s) == value(bestStats) {
				continue
			}
			if value(s) > value(bestStats) {
				best, bestStats = agent, s
			}
			break
		}
	}
	return best
}

// Daypart maps a local hour: 5-11 morning, 12-16 afternoon, 17-20 evening,
// 21-4 night.
func Daypart(hour int) string {
	switch {
	case hour >= 5 && hour <= 11:
		return "morning"
	case hour >= 12 && hour <= 16:
		return "afternoon"
	case hour >= 17 && hour <= 20:
		return "evening"
	}
	return "night"
}

// HourLabel is a 12-hour clock label: 0 is "12 AM", 14 is "2 PM".
func HourLabel(hour int) string {
	suffix := "AM"
	if hour >= 12 {
		suffix = "PM"
	}
	if hour%12 == 0 {
		return "12 " + suffix
	}
	return strconv.Itoa(hour%12) + " " + suffix
}

// Tweets is round(words * 5.79 / 280), in integers so it never drifts.
func Tweets(words int) int { return (words*579*2 + 28000) / 56000 }

func grouped(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func says(agent, quote string) string { return displayNames[agent] + " says... \"" + quote + "\"" }

// CardOrder is the deck order by card ID. Card 1 stays the number-free
// opener; move "tokens" first to lead with the headline total. A card with
// nothing to show (no recorded tokens) is left out.
var CardOrder = []string{"opening", "tokens", "words", "crew", "rhythm", "persona"}

// Compact writes a large count the way a headline says it: 2.4 billion,
// 316 million, or the grouped number below a million.
func Compact(n int64) string {
	for _, u := range []struct {
		size int64
		name string
	}{{1e12, "trillion"}, {1e9, "billion"}, {1e6, "million"}} {
		if n >= u.size {
			tenths := (n*10 + u.size/2) / u.size
			if tenths >= 100 {
				return fmt.Sprintf("%d %s", (tenths+5)/10, u.name)
			}
			return strings.TrimSuffix(fmt.Sprintf("%d.%d", tenths/10, tenths%10), ".0") + " " + u.name
		}
	}
	return grouped(int(n))
}

// tokensCard is the headline total of every token the agents' own logs
// recorded, cache reads and writes included; agents without recorded
// tokens are named, not estimated.
func tokensCard(r Report) (Card, bool) {
	if r.Total.Tokens == nil || r.Total.Tokens.Total == 0 {
		return Card{}, false
	}
	var rows []map[string]any
	var counted, missing []string
	for _, agent := range Agents {
		s, ok := r.Agents[agent]
		if !ok {
			continue
		}
		if s.Tokens == nil {
			missing = append(missing, displayNames[agent])
			continue
		}
		counted = append(counted, displayNames[agent])
		t := *s.Tokens
		rows = append(rows, map[string]any{"agent": agent, "total": t.Total, "input": t.Input, "output": t.Output,
			"cache_read": t.CacheRead, "cache_write": t.CacheWrite, "line": grouped(int(t.Total)) + " tokens"})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i]["total"].(int64) > rows[j]["total"].(int64) })
	total := r.Total.Tokens.Total
	foot := "Input, output and cached tokens from the " + joinAnd(counted) + " logs on this computer."
	if len(missing) > 0 {
		foot += " Not counted: " + joinAnd(missing) + ", which keeps no token counts locally."
		if len(missing) > 1 {
			foot = strings.TrimSuffix(foot, "which keeps no token counts locally.") + "which keep no token counts locally."
		}
	}
	t := *r.Total.Tokens
	return Card{ID: "tokens", Speaker: "crew", TemplateID: "tokens_v1",
		Lines:    []string{"Your crew went through", Compact(total) + " tokens.", grouped(int(total)) + " tokens, as their own logs counted them."},
		Footnote: foot,
		Vars: map[string]any{"total": total, "input": t.Input, "output": t.Output, "cache_read": t.CacheRead, "cache_write": t.CacheWrite,
			"rows": rows, "unavailable": missing}}, true
}

// joinAnd lists names as "A", "A and B" or "A, B and C".
func joinAnd(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func buildCards(r Report) []Card {
	opening := Card{ID: "opening", Speaker: "fennec", TemplateID: "opening_v8", Vars: map[string]any{},
		Lines: []string{"Hi, I'm Fennec.", "Your agents had a lot to say about you."}}

	// The speaker quotes its own count, never the total.
	writer := pick(r, func(s Stats) int { return s.WordsFromMe })
	w := r.Agents[writer].WordsFromMe
	wordsCard := Card{ID: "words", Speaker: writer, TemplateID: "words_v8",
		Lines:    []string{says(writer, "You never stop typing."), fmt.Sprintf("%s words to me. That's about %s tweets.", grouped(w), grouped(Tweets(w)))},
		Footnote: "280 characters per tweet, 4.79 letters per English word plus a space",
		Vars:     map[string]any{"words": w, "tweets": Tweets(w)}}

	pasted := map[string]string{}
	for _, p := range r.Pasted {
		if p.Source == "user_pasted" {
			pasted[p.Agent] = p.Line
		}
	}
	var rows []map[string]any
	for _, agent := range Agents {
		s, ok := r.Agents[agent]
		role := crewRoles[agent]
		if !ok {
			// An agent without local data joins only with a line the person pasted.
			if line, has := pasted[agent]; has {
				rows = append(rows, map[string]any{"agent": agent, "role": role.role, "tagline": role.line, "pasted_line": line, "source": "user_pasted"})
			}
			continue
		}
		row := map[string]any{"agent": agent, "role": role.role, "tagline": role.line, "guest": !Regular(s)}
		if line, has := pasted[agent]; has {
			row["pasted_line"], row["source"] = line, "user_pasted"
		}
		if !Regular(s) {
			row["role"], row["tagline"] = "Guest star", "Joined the crew this year"
			rows = append(rows, row)
			continue
		}
		for _, stat := range role.stats {
			value, has := map[string]int{"sessions": s.Sessions, "longest_back_and_forth": s.LongestBackAndForth, "busiest_hour_local": s.BusiestHour}[stat],
				map[string]bool{"sessions": s.Sessions > 0, "longest_back_and_forth": s.LongestBackAndForth > 0, "busiest_hour_local": s.Events > 0}[stat]
			if has {
				row["stat"], row["value"] = stat, value
				row["line"] = map[string]string{"sessions": grouped(value) + " sessions", "longest_back_and_forth": grouped(value) + " turns in one scene",
					"busiest_hour_local": "Your " + HourLabel(value) + " partner"}[stat]
				break
			}
		}
		rows = append(rows, row)
	}
	lead := pick(r, func(s Stats) int { return s.MessagesFromMe }, func(s Stats) int { return s.Sessions })
	crew := Card{ID: "crew", Speaker: lead, TemplateID: "crew_v8", Lines: []string{says(lead, "You run a whole crew.")},
		Footnote: "Directed by you", Vars: map[string]any{"rows": rows}}

	beat := pick(r, func(s Stats) int { return s.Events })
	b := r.Agents[beat]
	rhythm := Card{ID: "rhythm", Speaker: beat, TemplateID: "rhythm_v8", Footnote: displayNames[beat],
		Vars: map[string]any{"busiest_weekday": b.BusiestWeekday, "busiest_hour_local": b.BusiestHour, "daypart": Daypart(b.BusiestHour),
			"hour_histogram": b.HourHistogram, "busiest_month": b.BusiestMonth, "total_run_hours": hours(b.TotalRunMinutes)}}
	if b.Events > 0 {
		rhythm.Lines = []string{says(beat, "You're a "+b.BusiestWeekday+"-"+Daypart(b.BusiestHour)+" person.")}
	} else {
		rhythm.Lines = []string{says(beat, "Your rhythm starts soon.")}
	}

	p := r.Persona
	// "The crew voted" only when agents really voted (--ask-agents).
	verdict := "Your crew agrees."
	if p.Source == "agents" {
		verdict = "The crew voted."
	}
	persona := Card{ID: "persona", Speaker: "crew", TemplateID: "persona_v8", Lines: []string{verdict, "You're " + p.Title + "."},
		Vars: map[string]any{"persona": p.Persona, "art": p.Art, "praise": p.Praise, "agents_with_data": len(r.Agents),
			"sessions": r.Total.Sessions, "active_days": r.Total.ActiveDays, "first_date": r.Total.FirstDate}}
	byID := map[string]Card{"opening": opening, "words": wordsCard, "crew": crew, "rhythm": rhythm, "persona": persona}
	if tokens, ok := tokensCard(r); ok {
		byID["tokens"] = tokens
	}
	var cards []Card
	for _, id := range CardOrder {
		if c, ok := byID[id]; ok {
			cards = append(cards, c)
		}
	}
	return cards
}

// Persona is one of the ten fixed personas. Each frames a pattern as a
// strength, never as less than someone else.
type Persona struct{ ID, Title, Praise string }

// Personas is the fixed enum, in rule order: the first rule that matches
// wins (see rule). The art key is the ID.
var Personas = []Persona{
	{"studio_head", "The Studio Head", "You cast a whole crew of agents and keep every one of them on your beat."},
	{"night_owl", "The Night Owl", "Your best ideas show up after dark, and your agents stay up to catch them."},
	{"early_bird", "The Early Bird", "You ship before the coffee cools, and your agents love the head start."},
	{"weekend_warrior", "The Weekend Warrior", "Weekends are your workshop, where the boldest builds take shape."},
	{"deep_diver", "The Deep Diver", "You stay with one hard problem until it gives up its secrets."},
	{"rapid_iterator", "The Rapid Iterator", "Quick loops, sharp asks, and a steady stream of fresh starts."},
	{"storyteller", "The Storyteller", "You give your agents rich context, and it shows in every answer."},
	{"marathoner", "The Marathoner", "You show up day after day, and the work keeps compounding."},
	{"loyal_maestro", "The Loyal Maestro", "One trusted partner, played like an instrument you know by heart."},
	{"steady_builder", "The Steady Builder", "Calm, consistent progress, one well-placed brick at a time."},
}

// PersonaInput is what a picker may look at: the collector's numbers only.
type PersonaInput struct {
	Agents, Sessions, Messages, Words, ActiveDays, LongestFocusMinutes int
	Events, NightEvents, MorningEvents, WeekendEvents                  int
}

// PersonaInputFrom reads a report's combined stats; Agents counts only
// Regular agents.
func PersonaInputFrom(r Report) PersonaInput {
	t := r.Total
	regular := 0
	for _, s := range r.Agents {
		if Regular(s) {
			regular++
		}
	}
	in := PersonaInput{Agents: regular, Sessions: t.Sessions, Messages: t.MessagesFromMe, Words: t.WordsFromMe,
		ActiveDays: t.ActiveDays, LongestFocusMinutes: t.LongestFocusMinutes, Events: t.Events, WeekendEvents: t.weekday[0] + t.weekday[6]}
	for hour, n := range t.HourHistogram {
		switch Daypart(hour) {
		case "night":
			in.NightEvents += n
		case "morning":
			in.MorningEvents += n
		}
	}
	return in
}

// rule is the deterministic pick, in integer arithmetic:
//
//	studio_head      3 or more Regular agents
//	night_owl        at least 40% of activity at night (21-4)
//	early_bird       at least 40% of activity in the morning (5-11)
//	weekend_warrior  at least 35% of activity on Saturday or Sunday
//	deep_diver       a focus stretch of 4 hours or more and 20+ messages per session
//	rapid_iterator   50+ sessions averaging under 8 messages each
//	storyteller      60+ words per message
//	marathoner       100+ active days
//	loyal_maestro    exactly 1 Regular agent
//	steady_builder   everything else
func rule(in PersonaInput) string {
	share := func(n, pct int) bool { return in.Events > 0 && n*100 >= in.Events*pct }
	switch {
	case in.Agents >= 3:
		return "studio_head"
	case share(in.NightEvents, 40):
		return "night_owl"
	case share(in.MorningEvents, 40):
		return "early_bird"
	case share(in.WeekendEvents, 35):
		return "weekend_warrior"
	case in.LongestFocusMinutes >= 240 && in.Sessions > 0 && in.Messages >= 20*in.Sessions:
		return "deep_diver"
	case in.Sessions >= 50 && in.Messages < 8*in.Sessions:
		return "rapid_iterator"
	case in.Messages > 0 && in.Words >= 60*in.Messages:
		return "storyteller"
	case in.ActiveDays >= 100:
		return "marathoner"
	case in.Agents == 1:
		return "loyal_maestro"
	}
	return "steady_builder"
}

// PersonaChoice is a picker's answer: one enum value and one praise line.
type PersonaChoice struct{ Persona, Praise string }

// PersonaPicker chooses a persona. v1 ships only the deterministic picker;
// a later model-backed picker must pass ValidateChoice or it is ignored.
type PersonaPicker interface {
	Pick(PersonaInput) (PersonaChoice, error)
}

// DeterministicPicker applies rule and the persona's fixed praise line.
type DeterministicPicker struct{}

func (DeterministicPicker) Pick(in PersonaInput) (PersonaChoice, error) {
	p := persona(rule(in))
	return PersonaChoice{p.ID, p.Praise}, nil
}

func persona(id string) Persona {
	for _, p := range Personas {
		if p.ID == id {
			return p
		}
	}
	return Persona{}
}

// ValidateChoice accepts a known persona and a single praise line of at
// most 120 characters with no digits.
func ValidateChoice(c PersonaChoice) error {
	if persona(c.Persona).ID == "" {
		return errors.New("unknown persona")
	}
	if err := ValidateLine(c.Praise); err != nil {
		return errors.New("praise " + err.Error())
	}
	return nil
}

// ValidateLine accepts one line of at most 120 characters with no digits:
// the rule for agent praise and for lines the person pastes.
func ValidateLine(line string) error {
	line = strings.TrimSpace(line)
	switch {
	case line == "":
		return errors.New("empty")
	case utf8.RuneCountInString(line) > 120:
		return errors.New("too long")
	case strings.ContainsAny(line, "\r\n"):
		return errors.New("must be one line")
	case strings.IndexFunc(line, unicode.IsDigit) >= 0:
		return errors.New("must not contain numbers")
	}
	return nil
}

// PastedLine is a line the person pasted for an agent (fen wrapped
// --agent-line), typically one without local logs. Source is "user_pasted"
// when it passed ValidateLine, else "template" with the reason; the crew
// card then keeps the fixed copy, or skips an agent with no local data.
type PastedLine struct {
	Agent  string `json:"agent"`
	Line   string `json:"line,omitempty"`
	Source string `json:"source"`
	Reason string `json:"reason,omitempty"`
}

// ApplyPasted validates pasted lines by agent and rebuilds the cards.
func (r *Report) ApplyPasted(lines map[string]string) error {
	r.Pasted = nil
	for agent := range lines {
		if agentIndex(agent) == len(Agents) {
			return fmt.Errorf("unknown agent %q", agent)
		}
	}
	for _, agent := range Agents {
		line, ok := lines[agent]
		if !ok {
			continue
		}
		p := PastedLine{Agent: agent, Source: "template"}
		if err := ValidateLine(line); err != nil {
			p.Reason = "line " + err.Error()
		} else {
			p.Line, p.Source = strings.TrimSpace(line), "user_pasted"
		}
		r.Pasted = append(r.Pasted, p)
	}
	r.Cards = buildCards(*r)
	return nil
}

// PersonaResult is the chosen persona as output. Source is
// "deterministic" (no picker), "agents" (a valid picker answer) or
// "fallback" (the picker failed). Deterministic is always the rule's pick;
// Overridden is set when the final persona differs from it.
type PersonaResult struct {
	Persona       string `json:"persona"`
	Title         string `json:"title"`
	Art           string `json:"art"`
	Praise        string `json:"praise"`
	Source        string `json:"source"`
	Deterministic string `json:"deterministic"`
	Overridden    bool   `json:"overridden"`
	Fallback      bool   `json:"fallback"`
}

// Choose asks picker (nil means deterministic) and falls back to the
// deterministic pick and its fixed praise on any error or invalid answer.
func Choose(picker PersonaPicker, in PersonaInput) PersonaResult {
	det, _ := DeterministicPicker{}.Pick(in)
	c, source := det, "deterministic"
	if picker != nil {
		answer, err := picker.Pick(in)
		if err == nil {
			err = ValidateChoice(answer)
		}
		if err == nil {
			c, source = answer, "agents"
		} else {
			source = "fallback"
		}
	}
	p := persona(c.Persona)
	return PersonaResult{p.ID, p.Title, p.ID, strings.TrimSpace(c.Praise), source, det.Persona, p.ID != det.Persona, source == "fallback"}
}
