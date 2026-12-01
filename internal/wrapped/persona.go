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
//	      time (21:00 up to 06:00); else Day.
//	Crew  Team when TeamOverlapCutoff percent or more of the active
//	      minutes had 2+ sessions running (see Overlap), or when agents
//	      other than the one with the most sessions hold TeamMixCutoff
//	      percent or more of the sessions; else Solo.
//	Talk  Chatty when the median message is ChattyMedianUnits units or
//	      more (see Units); else Brief.
const (
	NightFrom         = 21
	NightTo           = 6
	NightShareCutoff  = 30
	TeamOverlapCutoff = 25
	TeamMixCutoff     = 25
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

// Personas is the fixed enum. The art key is the ID.
var Personas = []Persona{
	{"speedrunner", "Speedrunner", "Quick asks, fast ships. You make it look easy.", false, false, false},
	{"storyteller", "Storyteller", "You give your agent the whole story, and it shows in every answer.", false, false, true},
	{"conductor", "Conductor", "A few words from you and the whole crew moves in time.", false, true, false},
	{"dungeon_master", "Dungeon Master", "You build the world, set the quest, and your crew plays it out.", false, true, true},
	{"midnight_tinkerer", "Midnight Tinkerer", "While the world sleeps, you quietly fix everything.", true, false, false},
	{"night_philosopher", "Night Philosopher", "Big questions, late hours, and answers worth staying up for.", true, false, true},
	{"raccoon_king", "Raccoon King", "Lights out, crew out. You rule the night shift.", true, true, false},
	{"vampire_ceo", "Vampire CEO", "You run the whole company before the sun comes up.", true, true, true},
}

func persona(id string) Persona {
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

// PersonaInput is what a picker may look at: the collector's numbers only.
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
	return in.ActiveMinutes > 0 && in.OverlapMinutes*100 >= TeamOverlapCutoff*in.ActiveMinutes ||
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

// Badges are at most MaxBadges achievements, from data the axes do not
// use, earned only on their own thresholds (never lowered to fill the
// slots) and ranked by BadgeRarity, rarest first. The rarity order is a
// fixed guess to tune later. The first six are rare by design; Crew
// Captain, Marathoner and Model Collector mark ordinary regular use, so a
// typical year earns two or three in all.
const MaxBadges = 3

// Badge thresholds. Busiest hours are local hours of all timestamped
// activity: Witching Hour Club is 00:00 up to 05:00, Early Bird 05:00 up
// to 09:00, so no hour earns both.
const (
	WitchingFrom, WitchingTo = 0, 5
	EarlyFrom, EarlyTo       = 5, 9
	LongSpanDays             = 60 // Perfect Attendance needs this many days from first to last
	AttendancePercent        = 80 // active on this share of those days
	BadgeMinSpanDays         = 14 // Weekend Warrior and Binge Builder need this span
	BingeMaxActivePercent    = 40 // active on at most this share of the span
	BingeMessagesPerDay      = 50 // and this many messages a day when active
	HeavyLifterTokensPerWord = 20000
	CaptainSessions          = 3   // Crew Captain: this many sessions running at once, at least once
	MarathonerMinutes        = 120 // Marathoner: one focused stretch this long
	CollectorModels          = 3   // Model Collector: this many distinct models answered
)

// BadgeRarity is the ranking, rarest first.
var BadgeRarity = []string{"perfect_attendance", "witching_hour", "heavy_lifter", "weekend_warrior", "binge_builder", "early_bird",
	"crew_captain", "marathoner", "model_collector"}

var badgeNames = map[string]string{"perfect_attendance": "Perfect Attendance", "witching_hour": "Witching Hour Club", "heavy_lifter": "Heavy Lifter",
	"weekend_warrior": "Weekend Warrior", "binge_builder": "Binge Builder", "early_bird": "Early Bird",
	"crew_captain": "Crew Captain", "marathoner": "Marathoner", "model_collector": "Model Collector"}

// badgePerks are the achievement lines, like an RPG starting perk.
var badgePerks = map[string]string{
	"perfect_attendance": "Showed up nearly every single day.",
	"witching_hour":      "Your power peaks after midnight.",
	"heavy_lifter":       "Every word you type moves mountains.",
	"weekend_warrior":    "Weekends are your power-up.",
	"binge_builder":      "When you build, you go all in.",
	"early_bird":         "Shipping before the world wakes up.",
	"crew_captain":       "Commands several sessions at once.",
	"marathoner":         "Hours of unbroken focus.",
	"model_collector":    "Has a whole roster of models.",
}

// BadgeCheck is one candidate's raw value against its rule.
type BadgeCheck struct {
	Earned    bool    `json:"earned"`
	Value     float64 `json:"value"`
	Rule      string  `json:"rule"`
	Available bool    `json:"available"`
}

// Badge is an earned badge.
type Badge struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Perk string `json:"perk"`
}

// Badges is the earned list and every candidate's check.
type Badges struct {
	Earned []Badge               `json:"earned"`
	Checks map[string]BadgeCheck `json:"checks"`
}

func round1(x float64) float64 { return math.Round(x*10) / 10 }

// computeBadges reads the combined stats; the span counts calendar days
// from the first to the last active date, both included.
func computeBadges(r Report) *Badges {
	t := r.Total
	b := &Badges{Earned: []Badge{}, Checks: map[string]BadgeCheck{}}
	check := func(id string, available, earned bool, value float64, rule string) {
		b.Checks[id] = BadgeCheck{available && earned, round1(value), rule, available}
	}
	timed := t.Events > 0
	hour := float64(t.BusiestHour)
	check("witching_hour", timed, t.BusiestHour >= WitchingFrom && t.BusiestHour < WitchingTo, hour, "busiest hour 00:00-04:59")
	check("early_bird", timed, t.BusiestHour >= EarlyFrom && t.BusiestHour < EarlyTo, hour, "busiest hour 05:00-08:59")
	var span, weekendDays int
	first, err1 := time.Parse(time.DateOnly, t.FirstDate)
	last, err2 := time.Parse(time.DateOnly, t.LastDate)
	if err1 == nil && err2 == nil {
		for d := first; !d.After(last); d = d.AddDate(0, 0, 1) {
			span++
			if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
				weekendDays++
			}
		}
	}
	weekdayDays := span - weekendDays
	weekend := t.weekday[0] + t.weekday[6]
	weekdayEvents := t.Events - weekend
	// Weekend events per weekend day against weekday events per weekday,
	// compared in integers; the value is the weekend average over the weekday one.
	ratio := 0.0
	if weekdayDays > 0 && weekendDays > 0 && weekdayEvents > 0 {
		ratio = float64(weekend*weekdayDays) / float64(weekdayEvents*weekendDays)
	}
	check("weekend_warrior", span >= BadgeMinSpanDays && weekendDays > 0 && weekdayDays > 0,
		weekend*weekdayDays > weekdayEvents*weekendDays, ratio, "weekend daily average > weekday daily average, span >= 14 days")
	attendance := pct(t.ActiveDays, span)
	check("perfect_attendance", span >= LongSpanDays, t.ActiveDays*100 >= AttendancePercent*span, attendance, "active days >= 80 percent of span, span >= 60 days")
	perDay := 0.0
	if t.ActiveDays > 0 {
		perDay = float64(t.MessagesFromMe) / float64(t.ActiveDays)
	}
	check("binge_builder", span >= BadgeMinSpanDays && t.ActiveDays > 0,
		t.ActiveDays*100 <= BingeMaxActivePercent*span && t.MessagesFromMe >= BingeMessagesPerDay*t.ActiveDays, perDay,
		"active days <= 40 percent of span, >= 50 messages per active day, span >= 14 days")
	// Tokens per word typed to the agents that record tokens.
	var tokens int64
	words := 0
	for _, s := range r.Agents {
		if s.Tokens != nil {
			tokens += s.Tokens.Total
			words += s.WordsFromMe
		}
	}
	perWord := 0.0
	if words > 0 {
		perWord = float64(tokens) / float64(words)
	}
	check("heavy_lifter", tokens > 0 && words > 0, tokens >= HeavyLifterTokensPerWord*int64(words), perWord, "tokens per word typed to agents with token records >= 20000")
	maxSessions := 0
	if r.Overlap != nil {
		maxSessions = r.Overlap.MaxSessions
	}
	check("crew_captain", r.Overlap != nil, maxSessions >= CaptainSessions, float64(maxSessions), "sessions running at once >= 3")
	check("marathoner", timed, t.LongestFocusMinutes >= MarathonerMinutes, float64(t.LongestFocusMinutes), "longest focused stretch >= 120 minutes")
	models := 0
	if t.Models != nil {
		for model := range t.Models.ByModel {
			if !isAuto(model) {
				models++
			}
		}
	}
	check("model_collector", t.Models != nil, models >= CollectorModels, float64(models), "distinct models >= 3")
	for _, id := range BadgeRarity {
		if b.Checks[id].Earned && len(b.Earned) < MaxBadges {
			b.Earned = append(b.Earned, Badge{id, badgeNames[id], badgePerks[id]})
		}
	}
	return b
}

// StatBar is one axis as an RPG stat: the trait that won and how strongly,
// Fill from 50 (right at the cutoff) to 100, with a level word.
type StatBar struct {
	Axis  string `json:"axis"`
	Trait string `json:"trait"`
	Fill  int    `json:"fill"`
	Level string `json:"level"`
}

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
// Day by how far below it; Team by the larger of overlap and mix above
// their cutoffs, Solo by the smaller margin below; Chatty by the median
// above its cutoff up to ChattyFullUnits, Brief by how far below.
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
			strength[1] = math.Max((a.Crew.OverlapPercent-oc)/(100-oc), (a.Crew.OtherPercent-mc)/(100-mc))
		} else if oc > 0 && mc > 0 {
			strength[1] = math.Min((oc-a.Crew.OverlapPercent)/oc, (mc-a.Crew.OtherPercent)/mc)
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
		bars = append(bars, StatBar{axis, traits[i], fill, level(fill)})
	}
	return bars
}
