package wrapped

import (
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
)

// The persona is three yes-or-no axes, each from the collector's numbers
// against a named cutoff (to tune later):
//
//	Time  Night when NightShareCutoff percent or more of the person's
//	      timestamped messages were sent from NightFrom to NightTo local
//	      time (19:00 up to 06:00); else Day.
//	Crew  Squad when ANY of these holds: (a) cross-agent overlapping
//	      sessions are SquadCrossAgentPercent (15) percent or more of
//	      sessions_with_windows, (b) max_concurrent_sessions is
//	      SquadMinConcurrent (3) or more, or (c) at least SquadMinAgents
//	      (3) agents each hold SquadAgentSharePercent (20) percent or more
//	      of total user messages (MessagesFromMe) with total > 0; else Solo.
//	Talk  Chatty when the median message is ChattyMedianUnits (20) units or
//	      more (see Units); else Brief.
const (
	NightFrom              = 19
	NightTo                = 6
	NightShareCutoff       = 30
	SquadMinAgents         = 3
	SquadAgentSharePercent = 20
	SquadCrossAgentPercent = 15
	SquadMinConcurrent     = 3
	ChattyMedianUnits      = 20
)

// IsNightHour is whether a local hour falls in the night window, NightFrom up
// to NightTo. It is the one definition of night: the persona's time axis, the
// rhythm card's daypart, the token day/night split and the late-night tips
// all read it, so a night persona is never called an evening person on
// another card.
func IsNightHour(hour int) bool { return hour >= NightFrom || hour < NightTo }

// isCJKish is a character that counts as one unit on its own: Han,
// Hiragana, Katakana, Hangul or Thai.
func isCJKish(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Thai)
}

// Units is a message's length that needs no per-language cutoffs: every
// whitespace-separated word counts 1, except that each Han, Hiragana,
// Katakana, Hangul or Thai character counts 1 by itself. Inside a word,
// each such character is a unit, and so is each run of other characters
// holding a letter or digit: "Go" followed by one Han character is two
// units, and two Han characters, a full-width comma and two more Han
// characters are four, as punctuation alone adds nothing.
func Units(text string) int {
	n := 0
	for _, word := range strings.Fields(text) {
		inRun, runCounts := false, false
		flush := func() {
			if inRun && runCounts {
				n++
			}
			inRun, runCounts = false, false
		}
		hasScript := false
		for _, r := range word {
			if isCJKish(r) {
				flush()
				hasScript = true
				n++
				continue
			}
			inRun = true
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				runCounts = true
			}
		}
		if !hasScript {
			n++ // a plain word counts once, punctuation included
			continue
		}
		flush()
	}
	return n
}

// Persona is one of the eight fixed personas: one per combination of
// the axes. Title is its name and Praise its card line.
type Persona struct {
	ID, Title, Praise    string
	Night, Squad, Chatty bool
}

// DJTitle is the dj persona's display name (it replaced Raccoon King).
const DJTitle = "Afterhours DJ"

// Personas is the fixed enum. The art key is the ID.
var Personas = []Persona{
	{"sprinter", "Sprinter", "Quick asks, fast ships. You make it look easy.", false, false, false},
	{"storyteller", "Storyteller", "You give your agent the whole story, and it shows in every answer.", false, false, true},
	{"conductor", "Conductor", "A few words from you and the whole crew moves in time.", false, true, false},
	{"dungeon_master", "Game Master", "You build the world, set the quest, and your crew plays it out.", false, true, true},
	{"midnight_tinker", "Midnight Tinker", "While the world sleeps, you quietly fix everything.", true, false, false},
	{"night_philosopher", "Night Philosopher", "Big questions, late hours, and answers worth staying up for.", true, false, true},
	{"dj", DJTitle, "You drop commands. Your agents drop results.", true, true, false},
	{"vampire_lord", "Vampire Lord", "You run the whole company before the sun comes up.", true, true, true},
}

// PersonaAliases maps retired persona IDs to the ones that replaced them,
// so saved JSON and old pasted lines still resolve.
var PersonaAliases = map[string]string{"raccoon_king": "dj", "night_dj": "dj", "afterhours_dj": "dj"}

// CanonicalPersona is id with any retired alias replaced.
func CanonicalPersona(id string) string {
	if to, ok := PersonaAliases[id]; ok {
		return to
	}
	return id
}

// PersonaByID is the persona for id or its retired alias, or the zero
// Persona.
func PersonaByID(id string) Persona { return persona(id) }

func persona(id string) Persona {
	id = CanonicalPersona(id)
	for _, p := range Personas {
		if p.ID == id {
			return p
		}
	}
	return Persona{}
}

// personaFor maps the three axes to their persona.
func personaFor(night, squad, chatty bool) Persona {
	for _, p := range Personas {
		if p.Night == night && p.Squad == squad && p.Chatty == chatty {
			return p
		}
	}
	return Persona{}
}

// PersonaInput is what the persona rule looks at: the collector's numbers only.
type PersonaInput struct {
	Messages, TimedMessages, NightMessages int
	AgentMessages                          map[string]int
	MedianUnits                            int
	// SessionsWithWindows, CrossAgentSessions and MaxConcurrentSessions
	// come from Overlap (sessions_with_windows, cross_agent_overlapping_sessions,
	// max_concurrent_sessions) and drive the crew OR rule.
	SessionsWithWindows, CrossAgentSessions, MaxConcurrentSessions int
}

func pct(part, whole int) float64 {
	if whole == 0 {
		return 0
	}
	return math.Round(float64(part)*1000/float64(whole)) / 10
}

// Axes are the raw values behind the persona and the cutoffs they met.
type Axes struct {
	Time struct {
		Value         string  `json:"value"`
		NightPercent  float64 `json:"night_message_percent"`
		Cutoff        int     `json:"cutoff_percent"`
		TimedMessages int     `json:"timed_messages"`
	} `json:"time"`
	Crew struct {
		Value               string             `json:"value"`
		QualifyingAgents    int                `json:"qualifying_agents"`
		MinAgents           int                `json:"min_agents"`
		CutoffPercent       int                `json:"cutoff_percent"`
		AgentMessagePercent map[string]float64 `json:"agent_message_percent,omitempty"`
		// MessageShare, CrossAgentOverlap and ConcurrentSessions name which
		// OR conditions put the person on Squad (any true means Squad).
		MessageShare          bool    `json:"message_share"`
		CrossAgentOverlap     bool    `json:"cross_agent_overlap"`
		ConcurrentSessions    bool    `json:"concurrent_sessions"`
		CrossAgentPercent     float64 `json:"cross_agent_percent"`
		CrossAgentCutoff      int     `json:"cross_agent_cutoff_percent"`
		MaxConcurrentSessions int     `json:"max_concurrent_sessions"`
		ConcurrentCutoff      int     `json:"concurrent_cutoff"`
		SessionsWithWindows   int     `json:"sessions_with_windows"`
		CrossAgentSessions    int     `json:"cross_agent_sessions"`
	} `json:"crew"`
	Talk struct {
		Value       string `json:"value"`
		MedianUnits int    `json:"median_units"`
		Cutoff      int    `json:"cutoff_units"`
		Messages    int    `json:"messages"`
	} `json:"talk"`
}

// crewFlags is the crew OR breakdown: message-share count, cross-agent
// overlap ratio, and which of the three conditions fire.
type crewFlags struct {
	total, qualifying                int
	shares                           map[string]float64
	crossPct                         float64
	byMessage, byCross, byConcurrent bool
}

// crewSummary counts total user messages, agents meeting SquadAgentSharePercent
// in exact integer math, each agent's rounded share percent, the cross-agent
// overlap percent of sessions_with_windows, and which OR conditions fire.
func (in PersonaInput) crewSummary() crewFlags {
	var f crewFlags
	for _, m := range in.AgentMessages {
		if m > 0 {
			f.total += m
		}
	}
	if len(in.AgentMessages) > 0 {
		f.shares = make(map[string]float64, len(in.AgentMessages))
		for id, m := range in.AgentMessages {
			if m < 0 {
				m = 0
			}
			if f.total > 0 && m*100 >= SquadAgentSharePercent*f.total {
				f.qualifying++
			}
			f.shares[id] = pct(m, f.total)
		}
	}
	f.byMessage = f.total > 0 && f.qualifying >= SquadMinAgents
	if in.SessionsWithWindows > 0 {
		f.crossPct = pct(in.CrossAgentSessions, in.SessionsWithWindows)
		f.byCross = in.CrossAgentSessions*100 >= SquadCrossAgentPercent*in.SessionsWithWindows
	}
	f.byConcurrent = in.MaxConcurrentSessions >= SquadMinConcurrent
	return f
}

// isNightAxis, isSquad and isChatty apply the cutoffs in integers.
func (in PersonaInput) isNightAxis() bool {
	return in.TimedMessages > 0 && in.NightMessages*100 >= NightShareCutoff*in.TimedMessages
}

func (in PersonaInput) isSquad() bool {
	f := in.crewSummary()
	return f.byMessage || f.byCross || f.byConcurrent
}

func (in PersonaInput) isChatty() bool { return in.Messages > 0 && in.MedianUnits >= ChattyMedianUnits }

func axesOf(in PersonaInput) *Axes {
	a := &Axes{}
	pick := func(yes bool, y, n string) string {
		if yes {
			return y
		}
		return n
	}
	f := in.crewSummary()
	squad := f.byMessage || f.byCross || f.byConcurrent
	a.Time.Value = pick(in.isNightAxis(), "night", "day")
	a.Time.NightPercent, a.Time.Cutoff, a.Time.TimedMessages = pct(in.NightMessages, in.TimedMessages), NightShareCutoff, in.TimedMessages
	a.Crew.Value = pick(squad, "squad", "solo")
	a.Crew.QualifyingAgents = f.qualifying
	a.Crew.MinAgents = SquadMinAgents
	a.Crew.CutoffPercent = SquadAgentSharePercent
	a.Crew.AgentMessagePercent = f.shares
	a.Crew.MessageShare = f.byMessage
	a.Crew.CrossAgentOverlap = f.byCross
	a.Crew.ConcurrentSessions = f.byConcurrent
	a.Crew.CrossAgentPercent = f.crossPct
	a.Crew.CrossAgentCutoff = SquadCrossAgentPercent
	a.Crew.MaxConcurrentSessions = in.MaxConcurrentSessions
	a.Crew.ConcurrentCutoff = SquadMinConcurrent
	a.Crew.SessionsWithWindows = in.SessionsWithWindows
	a.Crew.CrossAgentSessions = in.CrossAgentSessions
	a.Talk.Value = pick(in.isChatty(), "chatty", "brief")
	a.Talk.MedianUnits, a.Talk.Cutoff, a.Talk.Messages = in.MedianUnits, ChattyMedianUnits, in.Messages
	return a
}

// rule is the deterministic pick: the persona of the three axes.
func rule(in PersonaInput) string {
	return personaFor(in.isNightAxis(), in.isSquad(), in.isChatty()).ID
}

// PersonaInputFrom reads a report: message times and units come from the
// collected sessions (kept on the report, never output), and per-agent user
// message counts come from each agent's MessagesFromMe.
func PersonaInputFrom(r Report) PersonaInput {
	in := r.personaIn
	if len(r.Agents) > 0 {
		in.AgentMessages = make(map[string]int, len(r.Agents))
		for id, s := range r.Agents {
			in.AgentMessages[id] = max(s.MessagesFromMe, 0)
		}
	} else {
		in.AgentMessages = nil
	}
	if o := r.Overlap; o != nil {
		in.SessionsWithWindows = o.Sessions
		in.CrossAgentSessions = o.CrossAgent
		in.MaxConcurrentSessions = o.MaxSessions
	}
	return in
}

// messageAxes counts the time and talk inputs over every session.
func messageAxes(sessions []session, loc *time.Location) PersonaInput {
	var in PersonaInput
	var units []int64
	for _, s := range sessions {
		for _, u := range s.userUnits {
			units = append(units, int64(u))
		}
		for _, ms := range s.userTimes {
			if ms <= 0 {
				continue
			}
			in.TimedMessages++
			if IsNightHour(time.UnixMilli(ms).In(loc).Hour()) {
				in.NightMessages++
			}
		}
	}
	in.Messages = len(units)
	in.MedianUnits = int(median(units))
	return in
}

func round1(x float64) float64 { return math.Round(x*10) / 10 }

// StatBar is one axis as an RPG stat: the trait that won and how strongly,
// Fill from 50 (right at the cutoff) to 100, with a level word.
type StatBar struct {
	Axis  string `json:"axis"`
	Trait string `json:"trait"`
	Fill  int    `json:"fill"`
	Level string `json:"level"`
	// Marker is where the value sits on the axis spectrum, 0 at the left
	// end (Night, Solo, Brief) to 100 at the right (Day, Squad, Chatty),
	// with the persona cutoff at 50 and clamped to the ends.
	Marker int `json:"marker"`
}

// SpectrumEnds are each axis's left and right end labels.
var SpectrumEnds = map[string][2]string{"time": {"Night", "Day"}, "crew": {"Solo", "Squad"}, "talk": {"Brief", "Chatty"}}

// Strength cutoffs for the level words.
const (
	LegendaryFill = 90
	EpicFill      = 75
	StrongFill    = 60
	// ChattyFullUnits is the median message that fills the Chatty bar.
	ChattyFullUnits = 60
)

func level(fill int) string {
	switch {
	case fill >= LegendaryFill:
		return "Legendary"
	case fill >= EpicFill:
		return "Epic"
	case fill >= StrongFill:
		return "Strong"
	}
	return "Rising"
}

func clamp01(x float64) float64 { return math.Max(0, math.Min(1, x)) }

// StatBars turns the axes into three bars. Each bar is how far past its
// cutoff the winning side is: Night by the night share above the cutoff,
// Day by how far below it; Squad by the strongest of the OR conditions that
// fired (message share, cross-agent overlap, or concurrent sessions); Solo
// by how far all three stay below their cutoffs; Chatty by the median above
// its cutoff up to ChattyFullUnits, Brief by how far below.
func StatBars(a *Axes, night, squad, chatty bool) []StatBar {
	strength := [3]float64{.5, .5, .5}
	if a != nil {
		c := float64(a.Time.Cutoff)
		if night {
			strength[0] = (a.Time.NightPercent - c) / (100 - c)
		} else if c > 0 {
			strength[0] = (c - a.Time.NightPercent) / c
		}
		minA, sc := a.Crew.MinAgents, float64(a.Crew.CutoffPercent)
		if minA <= 0 {
			minA = SquadMinAgents
		}
		if sc <= 0 {
			sc = SquadAgentSharePercent
		}
		crossCut := float64(a.Crew.CrossAgentCutoff)
		if crossCut <= 0 {
			crossCut = SquadCrossAgentPercent
		}
		concCut := float64(a.Crew.ConcurrentCutoff)
		if concCut <= 0 {
			concCut = SquadMinConcurrent
		}
		sorted := make([]float64, 0, len(a.Crew.AgentMessagePercent))
		for _, sh := range a.Crew.AgentMessagePercent {
			if sh > 0 {
				sorted = append(sorted, sh)
			}
		}
		slices.SortFunc(sorted, func(x, y float64) int {
			switch {
			case x > y:
				return -1
			case x < y:
				return 1
			default:
				return 0
			}
		})
		shareAt := func(rank int) float64 {
			if rank < len(sorted) {
				return sorted[rank]
			}
			return 0
		}
		var msgStr, crossStr, concStr float64
		if maxAgents := 100.0 / sc; maxAgents > float64(minA) {
			msgStr = (float64(a.Crew.QualifyingAgents) - float64(minA)) / (maxAgents - float64(minA))
		}
		if evenSplit := 100.0 / float64(minA); evenSplit > sc {
			msgStr = math.Max(msgStr, (shareAt(minA-1)-sc)/(evenSplit-sc))
		}
		if a.Crew.SessionsWithWindows > 0 && crossCut < 100 {
			crossStr = (a.Crew.CrossAgentPercent - crossCut) / (100 - crossCut)
		}
		// Concurrent strength fills from the cutoff up to ten stacked sessions.
		if concFull := 10.0; concFull > concCut {
			concStr = (float64(a.Crew.MaxConcurrentSessions) - concCut) / (concFull - concCut)
		}
		if squad {
			best := 0.0
			any := a.Crew.MessageShare || a.Crew.CrossAgentOverlap || a.Crew.ConcurrentSessions
			// Hand-built Axes in tests may set Squad without the OR flags;
			// fall back to the message-share strength in that case.
			if a.Crew.MessageShare || !any {
				best = math.Max(best, msgStr)
			}
			if a.Crew.CrossAgentOverlap {
				best = math.Max(best, crossStr)
			}
			if a.Crew.ConcurrentSessions {
				best = math.Max(best, concStr)
			}
			strength[1] = best
		} else if minA > 1 {
			var progress float64
			for i := 1; i < minA; i++ {
				progress += math.Min(shareAt(i), sc)
			}
			msgSolo := 1 - progress/(float64(minA-1)*sc)
			crossSolo, concSolo := 1.0, 1.0
			if a.Crew.SessionsWithWindows > 0 && crossCut > 0 {
				crossSolo = 1 - a.Crew.CrossAgentPercent/crossCut
			}
			if concCut > 0 {
				concSolo = 1 - float64(a.Crew.MaxConcurrentSessions)/concCut
			}
			strength[1] = math.Min(msgSolo, math.Min(crossSolo, concSolo))
		}
		u, tc := float64(a.Talk.MedianUnits), float64(a.Talk.Cutoff)
		if chatty {
			strength[2] = (u - tc) / (ChattyFullUnits - tc)
		} else if tc > 0 {
			strength[2] = (tc - u) / tc
		}
	}
	traits := [3]string{map[bool]string{false: "Day", true: "Night"}[night], map[bool]string{false: "Solo", true: "Squad"}[squad],
		map[bool]string{false: "Brief", true: "Chatty"}[chatty]}
	var bars []StatBar
	for i, axis := range []string{"time", "crew", "talk"} {
		fill := 50 + int(math.Round(50*clamp01(strength[i])))
		marker := fill
		if traits[i] == SpectrumEnds[axis][0] {
			marker = 100 - fill
		}
		bars = append(bars, StatBar{axis, traits[i], fill, level(fill), marker})
	}
	return bars
}
