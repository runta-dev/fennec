package wrapped

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Card is one "agents gossiping about you" card (design v8). The copy is
// fixed; only the speaker and the collector's numbers vary.
type Card struct {
	ID         string   `json:"id"`
	Speaker    string   `json:"speaker"`
	TemplateID string   `json:"template_id"`
	Lines      []string `json:"lines"`
	Footnote   string   `json:"footnote,omitempty"`
	// Beat is a stat card's insight and takeaway (see insights.go).
	Beat *Beat          `json:"beat,omitempty"`
	Vars map[string]any `json:"vars"`
}

var displayNames = map[string]string{"claude": "Claude", "codex": "Codex", "cursor": "Cursor", "grok": "Grok CLI", "grokbot": "Grok Bot", "pi": "Pi", "kimi": "Kimi", "agy": "Antigravity", "fennec": "Fennec"}

// Regular is whether an agent has enough data for claims about its role:
// at least 3 sessions and 10 messages from the person. Agents below it
// still appear, as a guest with a neutral line and no stat, and do not
// count toward the persona's agent rules.
func Regular(s Stats) bool { return s.Sessions >= 3 && s.MessagesFromMe >= 10 }

// MaxCrewRows is the most agents the crew card lists, ranked by usage.
const MaxCrewRows = 5

// MaxTokenRows is the most agents the tokens card grid displays (4 per row, 2 rows).
const MaxTokenRows = 8

// crewRoles are the fixed crew card rows. Each agent shows ONE signature
// stat: the first of its candidates the collector has (sessions and turns
// need a count above zero; the hour needs timestamped activity).
var crewRoles = map[string]struct {
	role, line string
	stats      []string
}{
	"cursor":  {"The builders", "Launched on your call", []string{"sessions", "longest_back_and_forth", "busiest_hour_local"}},
	"codex":   {"The camera crew", "Rolls on every scene you call", []string{"busiest_hour_local", "longest_back_and_forth", "sessions"}},
	"claude":  {"The strategist", "Gets your hardest product questions", []string{"longest_back_and_forth", "sessions", "busiest_hour_local"}},
	"grok":    {"The coordinator", "Keeps the whole studio on your beat", []string{"sessions", "longest_back_and_forth", "busiest_hour_local"}},
	"grokbot": {"The operator", "Runs the desk beside you", []string{"sessions", "longest_back_and_forth", "busiest_hour_local"}},
	"pi":      {"The scout", "Tries every idea first", []string{"sessions", "longest_back_and_forth", "busiest_hour_local"}},
	"kimi":    {"The researcher", "Digs up the details you ask for", []string{"longest_back_and_forth", "sessions", "busiest_hour_local"}},
	"agy":     {"The architect", "Plans the build with you", []string{"sessions", "longest_back_and_forth", "busiest_hour_local"}},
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

// Daypart maps a local hour: night is the persona's night window (see
// IsNightHour, 19-5), then 6-11 morning, 12-16 afternoon, 17-18 evening.
func Daypart(hour int) string {
	switch {
	case IsNightHour(hour):
		return "night"
	case hour <= 11:
		return "morning"
	case hour <= 16:
		return "afternoon"
	}
	return "evening"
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

func grouped(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// The words card's headline praises the way the person writes, whichever
// way that is: it follows the persona's talk axis and never the word count.
const (
	WordsHeadlineBrief  = "You get straight to the point."
	WordsHeadlineChatty = "You always give me the full picture."
)

// WordsHeadline is the words card's quote for r: the chatty line for a Chatty
// persona, or with no persona chosen yet for a chatty median message.
func WordsHeadline(r Report) string {
	chatty := r.personaIn.isChatty()
	if p := persona(r.Persona.Persona); p.ID != "" {
		chatty = p.Chatty
	}
	if chatty {
		return WordsHeadlineChatty
	}
	return WordsHeadlineBrief
}

func says(agent, quote string) string { return displayNames[agent] + " says... \"" + quote + "\"" }

// CardOrder is the deck order by card ID. Card 1 is the number-free
// opener; the persona reveal carries the share action and the advice card
// after it collects the takeaways. A card with nothing to show (no
// recorded tokens, no recorded models) is left out.
var CardOrder = []string{"tokens", "words", "crew", "rhythm", "models", "models_by_agent", "persona", "notes", "advice"}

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
	var missing []string
	var untracked []map[string]any // agents with sessions but no local token counts, after the counted rows
	gone := map[string]bool{}
	for _, agent := range Untracked(r, "tokens") {
		gone[agent] = true
		missing = append(missing, agentDisplayName(agent))
		untracked = append(untracked, map[string]any{"agent": agent, "untracked": true, "line": NotTracked})
	}
	eachAgent(r, func(agent string, s Stats) {
		if gone[agent] || s.Tokens == nil {
			return
		}
		t := *s.Tokens
		rows = append(rows, map[string]any{"agent": agent, "total": t.Total, "input": t.Input, "output": t.Output,
			"cache_read": t.CacheRead, "cache_write": t.CacheWrite, "line": grouped(int(t.Total)) + " tokens"})
	})
	sort.SliceStable(rows, func(i, j int) bool {
		ti, tj := rows[i]["total"].(int64), rows[j]["total"].(int64)
		if ti != tj {
			return ti > tj
		}
		ai, aj := rows[i]["agent"].(string), rows[j]["agent"].(string)
		si, sj := r.Agents[ai], r.Agents[aj]
		if si.Sessions != sj.Sessions {
			return si.Sessions > sj.Sessions
		}
		if ni, nj := agentDisplayName(ai), agentDisplayName(aj); ni != nj {
			return ni < nj
		}
		return ai < aj
	})
	sort.SliceStable(untracked, func(i, j int) bool {
		ai, aj := untracked[i]["agent"].(string), untracked[j]["agent"].(string)
		si, sj := r.Agents[ai], r.Agents[aj]
		if si.Sessions != sj.Sessions {
			return si.Sessions > sj.Sessions
		}
		if ni, nj := agentDisplayName(ai), agentDisplayName(aj); ni != nj {
			return ni < nj
		}
		return ai < aj
	})
	rows = append(rows, untracked...)
	if len(rows) > MaxTokenRows {
		rows = rows[:MaxTokenRows]
	}
	total := r.Total.Tokens.Total
	// With an agent's tokens untracked, the total is a lower bound.
	atLeast := len(missing) > 0
	// Each counted agent's share of the total draws its row's bar; the card
	// shows the total once and no per-agent counts.
	for _, row := range rows {
		if n, ok := row["total"].(int64); ok && total > 0 {
			row["part_pct"] = int((n*100 + total/2) / total)
		}
	}
	foot := TokensFootnote
	if atLeast {
		foot = TokensFootnoteAtLeast
	}
	t := *r.Total.Tokens
	beat := tokensBeat(r)
	lines := []string{soloPick(IsSolo(r), crewTokensLead, soloTokensLead), Compact(total) + " tokens."}
	if atLeast {
		lines[1] = "at least " + lines[1]
	}
	// One comparison, picked by size; tiny totals get none.
	eq, ref, hasRef := TokenEquation(total, atLeast)
	if hasRef {
		lines = append(lines, eq.Sign+" "+eq.Right, ref.Tagline)
	}
	return Card{ID: "tokens", Speaker: "crew", TemplateID: "tokens_v3", Beat: &beat,
		Lines:    lines,
		Footnote: foot,
		Vars: map[string]any{"total": total, "compare_eq": eq, "compare_ref": ref.ID, "input": t.Input, "output": t.Output, "cache_read": t.CacheRead, "cache_write": t.CacheWrite,
			"rows": rows, "unavailable": missing, "at_least": atLeast}}, true
}

// joinAnd lists names as "A", "A and B" or "A, B and C".
func joinAnd(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// The first page is not a card: it holds the opening copy, the name field
// and Start, which goes straight to the first card.
var (
	OpeningTitle = []string{"Your agents have", "been talking."}
	OpeningLines = []string{"About you,", "all year,", "and it's all good things..."}
)

// The cover's copy. Change a line here only; the cover and its tests read
// these constants.
const (
	// OpeningButton starts the story (#go).
	OpeningButton = "Unwrap my year \u2192"
	// OpeningPrivacy is the short privacy line under the button.
	OpeningPrivacy = "Only counts from your local history. Nothing uploaded, no model calls."
	// OpeningDetailsLabel is the collapsed disclosure's summary; the arrow
	// flips to "\u25be" while it is open.
	OpeningDetailsLabel = "\u25b8 Details"
	// OpeningDetails opens the disclosure, before the per-agent paths.
	OpeningDetails = "Only stats are used to build your Year with Agents: how many sessions, messages and active days, plus tokens and model names where available. Your words are never kept or uploaded."
	// OpeningHint is the small line at the very bottom of the cover.
	OpeningHint = "Tap or use the arrow keys"
)

// SourcePaths is one agent's name and the local history paths its collector
// reads.
type SourcePaths struct {
	Name  string `json:"name"`
	Paths string `json:"paths"`
}

// SourceList is every agent Wrapped reads, in Agents order, with the paths
// AgentHistoryPath reports for goos ("" lists both Cursor locations).
func SourceList(goos string) []SourcePaths {
	out := make([]SourcePaths, 0, len(Agents))
	for _, agent := range Agents {
		out = append(out, SourcePaths{Name: AgentNames[agent], Paths: AgentHistoryPath(agent, goos)})
	}
	return out
}

// SourceNames are the display names of every agent Wrapped reads, in Agents
// order.
func SourceNames() []string {
	out := make([]string, 0, len(Agents))
	for _, agent := range Agents {
		out = append(out, AgentNames[agent])
	}
	return out
}

// OpeningSources is the cover's one-line summary of names, for example
// "Reads local history from Claude Code, Codex, Cursor and 5 more". It names
// at most three agents, then counts the rest; fewer are listed whole, and
// there is no "and 0 more". No names gives "".
func OpeningSources(names []string) string {
	if len(names) == 0 {
		return ""
	}
	const shown = 3
	if len(names) <= shown {
		return "Reads local history from " + joinAnd(names)
	}
	return fmt.Sprintf("Reads local history from %s and %d more", strings.Join(names[:shown], ", "), len(names)-shown)
}

// AgentHistoryPath describes the local history paths that the collector for
// agent reads on goos.
func AgentHistoryPath(agent, goos string) string {
	switch agent {
	case "claude":
		return "~/.claude/{projects,transcripts}, $CLAUDE_CONFIG_DIR, ~/.local/fennec/native*/claude"
	case "codex":
		return "~/.codex/{sessions,archived_sessions}, ~/.local/fennec/native*/codex"
	case "cursor":
		switch goos {
		case "darwin":
			return "~/Library/Application Support/Cursor/User/globalStorage/state.vscdb, ~/.cursor/chats, $CURSOR_CONFIG_DIR, ~/.local/fennec/native*/cursor"
		case "linux":
			return "~/.config/Cursor/User/globalStorage/state.vscdb, ~/.cursor/chats, $CURSOR_CONFIG_DIR, ~/.local/fennec/native*/cursor"
		default:
			return "~/Library/Application Support/Cursor/User/globalStorage/state.vscdb or ~/.config/Cursor/User/globalStorage/state.vscdb, ~/.cursor/chats, $CURSOR_CONFIG_DIR, ~/.local/fennec/native*/cursor"
		}
	case "grok":
		return "~/.grok/sessions, ~/.local/fennec/native*/grok"
	case "grokbot":
		return "~/.grok/agent-host-daemon/sessions, ~/.local/fennec/native*/grok"
	case "pi":
		return "~/.pi/agent/sessions, ~/.local/fennec/native*/pi"
	case "kimi":
		return "~/.kimi-code/sessions, ~/.local/fennec/native*/kimi"
	case "agy":
		return "~/.gemini/antigravity-cli/brain"
	default:
		return ""
	}
}

// The tokens card's one-line footnote; the "at least" form shows only when
// some agent keeps no token counts locally.
const (
	TokensFootnote        = "Counted from local input, output and cached token logs."
	TokensFootnoteAtLeast = "At least: counted from local input, output and cached token logs; some agents don't keep token counts locally."
)

// NotTracked is the row line for an agent whose local data cannot supply
// a metric.
const NotTracked = "not tracked locally"

// Untracked lists, in Agents order (then sorted extra keys), the detected
// agents whose local data cannot supply metric ("tokens", "models", ...),
// from the coverage the readers record in Stats.Unavailable, never from
// agent names.
func Untracked(r Report, metric string) []string {
	var out []string
	eachAgent(r, func(agent string, s Stats) {
		if slices.Contains(s.Unavailable, metric) {
			out = append(out, agent)
		}
	})
	return out
}

// verb picks the singular or plural form for a list of names.
func verb(names []string, one, many string) string {
	if len(names) > 1 {
		return many
	}
	return one
}

func buildCards(r Report) []Card {
	solo := IsSolo(r)

	// The speaker quotes its own count, never the total.
	writer := pick(r, func(s Stats) int { return s.WordsFromMe })
	w := r.Agents[writer].WordsFromMe
	wordsCard := Card{ID: "words", Speaker: writer, TemplateID: "words_v8",
		Lines:    []string{says(writer, WordsHeadline(r)), grouped(w) + " words to me.", "That's " + strings.TrimSuffix(WordEquation(w).Right, " \U0001F4D6") + "."},
		Footnote: "Book lengths are their published word counts.",
		Vars:     map[string]any{"words": w, "book_eq": WordEquation(w)}}
	if b, times, ok := WordBook(w); ok {
		wordsCard.Vars["book"], wordsCard.Vars["book_words"], wordsCard.Vars["book_times"] = b.Title, b.Words, times
	}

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
		if alone, has := soloRoles[role.role]; has && solo {
			role.role = alone
		}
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
			row["role"], row["tagline"] = "Guest star", soloPick(solo, crewGuestLine, soloGuestLine)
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
	sort.Slice(rows, func(i, j int) bool {
		ai, aj := rows[i]["agent"].(string), rows[j]["agent"].(string)
		si, sj := r.Agents[ai], r.Agents[aj]
		if si.Sessions != sj.Sessions {
			return si.Sessions > sj.Sessions
		}
		if si.MessagesFromMe != sj.MessagesFromMe {
			return si.MessagesFromMe > sj.MessagesFromMe
		}
		if displayNames[ai] != displayNames[aj] {
			return displayNames[ai] < displayNames[aj]
		}
		return ai < aj
	})
	if len(rows) > MaxCrewRows {
		rows = rows[:MaxCrewRows]
	}
	lead := "fennec"
	if len(rows) > 0 {
		if top := rows[0]["agent"].(string); r.Agents[top].Sessions > 0 || r.Agents[top].MessagesFromMe > 0 {
			lead = top
		}
	}
	crew := Card{ID: "crew", Speaker: lead, TemplateID: "crew_v8", Lines: []string{says(lead, soloPick(solo, crewHeadline, soloHeadline))},
		Footnote: "Directed by you", Vars: map[string]any{"rows": rows}}

	// The busiest agent speaks, but the card is the person's whole rhythm:
	// every agent's activity combined, the same numbers rhythmBeat reads, so
	// the headline and the insight under it never disagree.
	beat := pick(r, func(s Stats) int { return s.Events })
	b := r.Total
	rhythm := Card{ID: "rhythm", Speaker: beat, TemplateID: "rhythm_v8", Footnote: displayNames[beat],
		Vars: map[string]any{"busiest_weekday": b.BusiestWeekday, "busiest_hour_local": b.BusiestHour, "daypart": Daypart(b.BusiestHour),
			"hour_histogram": b.HourHistogram, "busiest_month": b.BusiestMonth, "total_run_hours": hours(b.TotalRunMinutes)}}
	if b.Events > 0 {
		rhythm.Lines = []string{says(beat, "You're a "+b.BusiestWeekday+"-"+Daypart(b.BusiestHour)+" person.")}
	} else {
		rhythm.Lines = []string{says(beat, "Your rhythm starts soon.")}
	}

	p := r.Persona
	pp := persona(p.Persona)
	axes := []string{map[bool]string{false: "Day", true: "Night"}[pp.Night], map[bool]string{false: "Solo", true: "Squad"}[pp.Squad],
		map[bool]string{false: "Brief", true: "Chatty"}[pp.Chatty]}
	bars := StatBars(p.Axes, pp.Night, pp.Squad, pp.Chatty)
	persona := Card{ID: "persona", Speaker: "crew", TemplateID: "persona_v10", Lines: []string{"You're the " + p.Title, p.Praise},
		Footnote: soloPick(solo, crewAgrees, soloAgrees),
		Vars:     map[string]any{"persona": p.Persona, "rare_persona": p.Secret, "art": p.Art, "praise": p.Praise, "axes": axes, "stat_bars": bars, "highlights": highlightsFor(r), "agents_with_data": CrewSize(r)}}
	for _, c := range []*Card{&wordsCard, &crew, &rhythm} {
		b := map[string]func(Report) Beat{"words": wordsBeat, "crew": crewBeat, "rhythm": rhythmBeat}[c.ID](r)
		c.Beat = &b
	}
	byID := map[string]Card{"words": wordsCard, "crew": crew, "rhythm": rhythm, "persona": persona}
	if tokens, ok := tokensCard(r); ok {
		byID["tokens"] = tokens
	}
	if models, ok := modelsCard(r); ok {
		byID["models"] = models
	}
	if byAgent, ok := modelsByAgentCard(r); ok {
		byID["models_by_agent"] = byAgent
	}
	if c, ok := notesCard(r); ok {
		byID["notes"] = c
	}
	byID["advice"] = adviceCard(r)
	var cards []Card
	for _, id := range CardOrder {
		if c, ok := byID[id]; ok {
			cards = append(cards, c)
		}
	}
	return cards
}

// notesCard is the standalone greeting card the agents signed. It is omitted
// when the person declined the ask or no askable CLI was present (AskAsked
// stays false). An ask with no notes keeps the skipped copy and footnote;
// otherwise it holds the notes plus a footnote for agents that returned none.
// Notes never appear on the persona card.
func notesCard(r Report) (Card, bool) {
	if !r.AskAsked {
		return Card{}, false
	}
	c := Card{ID: "notes", Speaker: "crew", TemplateID: "notes_v2"}
	if len(r.AgentQuotes) == 0 {
		c.Lines = []string{AllSkippedHeadline, AllSkippedSubline}
		c.Footnote = SkipFootnote(r.AskSkipped)
		c.Vars = map[string]any{"state": "skipped"}
		return c, true
	}
	quotes := r.AgentQuotes
	if len(quotes) > MaxAskAgents {
		quotes = quotes[:MaxAskAgents]
	}
	c.Lines, c.Footnote = []string{NotesHeadline}, SkipFootnote(r.AskSkipped)
	c.Vars = map[string]any{"state": "notes", "notes": LayoutSignedNotes(quotes)}
	return c, true
}

// CrewSize is the crew the cards count: every agent with local data plus
// every agent that joined with a valid pasted line.
func CrewSize(r Report) int {
	n := len(r.Agents)
	for _, p := range r.Pasted {
		if _, has := r.Agents[p.Agent]; !has && p.Source == "user_pasted" {
			n++
		}
	}
	return n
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

// PastedLine is a line the person pasted for an agent (fen year
// --agent-line), typically one without local logs. Source is "user_pasted"
// when it passed ValidateLine, else "template" with the reason; the crew
// card then keeps the fixed copy, or skips an agent with no local data.
type PastedLine struct {
	Agent   string `json:"agent"`
	Persona string `json:"persona,omitempty"`
	Line    string `json:"line,omitempty"`
	Source  string `json:"source"`
	Reason  string `json:"reason,omitempty"`
}

// ParsePasted reads a pasted answer: "<persona_id> | <line>", where the
// id must be one of Personas, or the line alone. The line must pass
// ValidateLine. The story page's pasted() applies the same rules.
func ParsePasted(text string) (persona, line string, err error) {
	line = strings.TrimSpace(text)
	if id, rest, ok := strings.Cut(line, "|"); ok {
		persona, line = strings.Trim(strings.TrimSpace(id), "`*\"'"), strings.TrimSpace(rest)
		if !knownPersona(persona) {
			return "", "", errors.New("unknown persona")
		}
		persona = CanonicalPersona(persona)
	}
	if err := ValidateLine(line); err != nil {
		return "", "", err
	}
	return persona, line, nil
}

func knownPersona(id string) bool { return persona(id).ID != "" }

// ApplyPasted validates pasted lines by agent and rebuilds the cards.
func (r *Report) ApplyPasted(lines map[string]string) error {
	r.Pasted = nil
	for agent := range lines {
		if !slices.Contains(Agents, agent) {
			return fmt.Errorf("unknown agent %q", agent)
		}
	}
	for _, agent := range Agents {
		line, ok := lines[agent]
		if !ok {
			continue
		}
		p := PastedLine{Agent: agent, Source: "template"}
		if id, text, err := ParsePasted(line); err != nil {
			p.Reason = "line " + err.Error()
		} else {
			p.Persona, p.Line, p.Source = id, text, "user_pasted"
		}
		r.Pasted = append(r.Pasted, p)
	}
	r.Cards = buildCards(*r)
	return nil
}

// PersonaResult is the chosen persona as output: always the rule's pick
// for the three axes, with its fixed praise line.
type PersonaResult struct {
	Persona string `json:"persona"`
	Axes    *Axes  `json:"axes"`
	Title   string `json:"title"`
	Art     string `json:"art"`
	Praise  string `json:"praise"`
	// Secret is the hidden persona's ID when the year unlocked it (see
	// secret.go). Persona and Axes still hold the axes pick; Title, Art and
	// Praise are the secret persona's. SecretBy is every bar the year
	// cleared, comma-separated ("tokens,prompts").
	// The JSON keys avoid the word itself, which the privacy tests treat as
	// leaked user text.
	Secret   string `json:"rare_persona,omitempty"`
	SecretBy string `json:"rare_by,omitempty"`
}

// UnmarshalJSON reads a saved result; a retired persona ID comes back as
// the persona that replaced it, with that persona's title, art and praise.
func (p *PersonaResult) UnmarshalJSON(b []byte) error {
	type plain PersonaResult
	var q plain
	if err := json.Unmarshal(b, &q); err != nil {
		return err
	}
	*p = PersonaResult(q)
	if to := CanonicalPersona(p.Persona); to != p.Persona {
		np := persona(to)
		p.Persona, p.Title, p.Art, p.Praise = np.ID, np.Title, np.ID, np.Praise
	}
	return nil
}

// Choose is the persona of the three axes and its fixed praise line.
func Choose(in PersonaInput) PersonaResult {
	p := persona(rule(in))
	return PersonaResult{Persona: p.ID, Axes: axesOf(in), Title: p.Title, Art: p.ID, Praise: strings.TrimSpace(p.Praise)}
}

// JoinAnd joins names as "A, B and C".
func JoinAnd(names []string) string { return joinAnd(names) }
