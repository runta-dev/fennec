package wrapped

import (
	"math"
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
//	Crew  Team when both conditions hold: TeamOverlapCutoff percent or more
//	      of the active minutes had TeamMinSessions (2+) sessions running
//	      concurrently (see Overlap.OverlapMinutes), and agents other than
//	      the one with the most sessions hold TeamMixCutoff percent or more
//	      of the sessions; else Solo.
//	Talk  Chatty when the median message is ChattyMedianUnits (20) units or
//	      more (see Units); else Brief.
const (
	NightFrom         = 19
	NightTo           = 6
	NightShareCutoff  = 30
	TeamMinSessions   = 2
	TeamOverlapCutoff = 50
	TeamMixCutoff     = 35
	ChattyMedianUnits = 20
)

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
	ID, Title, Praise   string
	Night, Team, Chatty bool
}

// DJTitle is the dj persona's display name (it replaced Raccoon King).
const DJTitle = "Afterhours DJ"

// Personas is the fixed enum. The art key is the ID.
var Personas = []Persona{
	{"speedrunner", "Speedrunner", "Quick asks, fast ships. You make it look easy.", false, false, false},
	{"storyteller", "Storyteller", "You give your agent the whole story, and it shows in every answer.", false, false, true},
	{"conductor", "Conductor", "A few words from you and the whole crew moves in time.", false, true, false},
	{"dungeon_master", "Dungeon Master", "You build the world, set the quest, and your crew plays it out.", false, true, true},
	{"midnight_tinker", "Midnight Tinker", "While the world sleeps, you quietly fix everything.", true, false, false},
	{"night_philosopher", "Night Philosopher", "Big questions, late hours, and answers worth staying up for.", true, false, true},
	{"dj", DJTitle, "You drop commands. Your agents drop results.", true, true, false},
	{"vampire_ceo", "Vampire CEO", "You run the whole company before the sun comes up.", true, true, true},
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
func personaFor(night, team, chatty bool) Persona {
	for _, p := range Personas {
		if p.Night == night && p.Team == team && p.Chatty == chatty {
			return p
		}
	}
	return Persona{}
}

// PersonaInput is what the persona rule looks at: the collector's numbers only.
type PersonaInput struct {
	Messages, TimedMessages, NightMessages int
	ActiveMinutes, OverlapMinutes          int
	Sessions, TopAgentSessions, Agents     int
	MedianUnits                            int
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
		Value          string  `json:"value"`
		OverlapPercent float64 `json:"overlap_percent"`
		OverlapCutoff  int     `json:"overlap_cutoff_percent"`
		OtherPercent   float64 `json:"other_agents_session_percent"`
		MixCutoff      int     `json:"mix_cutoff_percent"`
	} `json:"crew"`
	Talk struct {
		Value       string `json:"value"`
		MedianUnits int    `json:"median_units"`
		Cutoff      int    `json:"cutoff_units"`
		Messages    int    `json:"messages"`
	} `json:"talk"`
}

// isNightAxis, isTeam and isChatty apply the cutoffs in integers.
func (in PersonaInput) isNightAxis() bool {
	return in.TimedMessages > 0 && in.NightMessages*100 >= NightShareCutoff*in.TimedMessages
}

func (in PersonaInput) isTeam() bool {
	return in.ActiveMinutes > 0 && in.OverlapMinutes*100 >= TeamOverlapCutoff*in.ActiveMinutes &&
		in.Sessions > 0 && (in.Sessions-in.TopAgentSessions)*100 >= TeamMixCutoff*in.Sessions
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
	a.Time.Value = pick(in.isNightAxis(), "night", "day")
	a.Time.NightPercent, a.Time.Cutoff, a.Time.TimedMessages = pct(in.NightMessages, in.TimedMessages), NightShareCutoff, in.TimedMessages
	a.Crew.Value = pick(in.isTeam(), "team", "solo")
	a.Crew.OverlapPercent, a.Crew.OverlapCutoff = pct(in.OverlapMinutes, in.ActiveMinutes), TeamOverlapCutoff
	a.Crew.OtherPercent, a.Crew.MixCutoff = pct(in.Sessions-in.TopAgentSessions, in.Sessions), TeamMixCutoff
	a.Talk.Value = pick(in.isChatty(), "chatty", "brief")
	a.Talk.MedianUnits, a.Talk.Cutoff, a.Talk.Messages = in.MedianUnits, ChattyMedianUnits, in.Messages
	return a
}

// rule is the deterministic pick: the persona of the three axes.
func rule(in PersonaInput) string {
	return personaFor(in.isNightAxis(), in.isTeam(), in.isChatty()).ID
}

// PersonaInputFrom reads a report: message times and units come from the
// collected sessions (kept on the report, never output), overlap from
// Overlap, and the agent mix from each agent's sessions.
func PersonaInputFrom(r Report) PersonaInput {
	in := r.personaIn
	in.Sessions, in.TopAgentSessions, in.Agents = 0, 0, len(r.Agents)
	for _, s := range r.Agents {
		in.Sessions += s.Sessions
		in.TopAgentSessions = max(in.TopAgentSessions, s.Sessions)
	}
	if r.Overlap != nil {
		in.ActiveMinutes, in.OverlapMinutes = r.Overlap.ActiveMinutes, r.Overlap.OverlapMinutes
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
			if h := time.UnixMilli(ms).In(loc).Hour(); h >= NightFrom || h < NightTo {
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
	// end (Night, Solo, Brief) to 100 at the right (Day, Team, Chatty),
	// with the persona cutoff at 50 and clamped to the ends.
	Marker int `json:"marker"`
}

// SpectrumEnds are each axis's left and right end labels.
var SpectrumEnds = map[string][2]string{"time": {"Night", "Day"}, "crew": {"Solo", "Team"}, "talk": {"Brief", "Chatty"}}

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
// Day by how far below it; Team by the smaller of the overlap and mix
// ratios above their cutoffs (since both are required), Solo by the larger
// margin below either cutoff; Chatty by the median above its cutoff up to
// ChattyFullUnits, Brief by how far below.
func StatBars(a *Axes, night, team, chatty bool) []StatBar {
	strength := [3]float64{.5, .5, .5}
	if a != nil {
		c := float64(a.Time.Cutoff)
		if night {
			strength[0] = (a.Time.NightPercent - c) / (100 - c)
		} else if c > 0 {
			strength[0] = (c - a.Time.NightPercent) / c
		}
		oc, mc := float64(a.Crew.OverlapCutoff), float64(a.Crew.MixCutoff)
		if team {
			strength[1] = math.Min((a.Crew.OverlapPercent-oc)/(100-oc), (a.Crew.OtherPercent-mc)/(100-mc))
		} else if oc > 0 && mc > 0 {
			strength[1] = math.Max((oc-a.Crew.OverlapPercent)/oc, (mc-a.Crew.OtherPercent)/mc)
		}
		u, tc := float64(a.Talk.MedianUnits), float64(a.Talk.Cutoff)
		if chatty {
			strength[2] = (u - tc) / (ChattyFullUnits - tc)
		} else if tc > 0 {
			strength[2] = (tc - u) / tc
		}
	}
	traits := [3]string{map[bool]string{false: "Day", true: "Night"}[night], map[bool]string{false: "Solo", true: "Team"}[team],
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
