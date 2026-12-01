package wrapped

import (
	"slices"
	"sort"
	"time"
)

// Badges are loot-style achievements from data the persona axes do not
// use. Each badge belongs to one family (clock, rhythm, style, breadth);
// at most one badge per family and MaxBadges in all are shown, Legendary
// before Epic before Common, ties in BadgeOrder. A ladder badge shows its
// highest rung only. When nothing is earned the floor badge shows, so
// everyone gets one. Thresholds are never lowered to fill the slots.
const MaxBadges = 3

// Tiers, loot style.
const (
	Legendary = "legendary"
	Epic      = "epic"
	Common    = "common"
)

// Families. Clock is when you work, rhythm how steadily and how long,
// style how you write, breadth how many agents and models.
const (
	FamilyClock   = "clock"
	FamilyRhythm  = "rhythm"
	FamilyStyle   = "style"
	FamilyBreadth = "breadth"
	FamilyFloor   = "floor"
)

// Badge thresholds.
const (
	// Clock family: one window holds ClockSharePercent of the person's
	// timestamped messages, over ClockMinActiveDays active days. Windows
	// are local hours: Early Bird 5-9, Prime Timer 9-17, Golden Hour 17-21,
	// Night Owl 21-24, Witching Hour Club 0-5.
	ClockSharePercent  = 30
	ClockMinActiveDays = 20

	// Attendance ladder: active days over the span from first to last day.
	AttendCommonPercent, AttendCommonSpan       = 50, 30
	AttendEpicPercent, AttendEpicSpan           = 65, 60
	AttendLegendaryPercent, AttendLegendarySpan = 80, 90

	// Year-Rounder: active in every calendar month of a span this long.
	YearRounderMonths = 10

	// Sprint Artist: few active days, dense ones.
	SprintMinSpanDays      = 14
	SprintMaxActivePercent = 40
	SprintMessagesPerDay   = 50

	// Focus ladder: stretches of activity with no pause over FocusGap.
	FocusCommonMinutes    = 120
	FocusEpicMinutes      = 240
	FocusLegendaryDays    = 30 // days with a FocusCommonMinutes stretch
	FocusLegendaryMinutes = 120

	// Concurrency ladder: sessions live at once, where two sessions are live
	// together when both get a message from the person within
	// ConcurrencyWindow of each other; counted as days reaching that many.
	ConcurrencyWindow                              = 10 * time.Minute
	ConcurrencyCommon, ConcurrencyCommonDays       = 3, 3
	ConcurrencyEpic, ConcurrencyEpicDays           = 5, 10
	ConcurrencyLegendary, ConcurrencyLegendaryDays = 8, 20

	// Style.
	NovelistMedianWords, NovelistMinPrompts   = 60, 100
	EconomistMedianWords, EconomistMinPrompts = 6, 300
	WordsCommon, WordsEpic, WordsLegendary    = 10000, 40000, 100000
	// Heavy Lifter: fresh tokens (input, output and cache writes; cache
	// reads left out) per word typed, over the agents that record tokens.
	LeverageTokensPerWord = 300

	// Breadth.
	AgentMinActiveDays                        = 5 // an agent counts with this many active days
	AgentsCommon, AgentsEpic, AgentsLegendary = 2, 4, 7
	ModelMinSharePercent                      = 5 // a model counts with this share of uses
	ModelsCommon, ModelsEpic                  = 3, 5
	LoyalPercent, LoyalSpanDays               = 90, 90
)

// BadgeOrder is every badge ID by family; it breaks ties within a tier.
var BadgeOrder = []string{
	"attendance", "year_rounder", "sprint_artist", "focus", "concurrency",
	"early_bird", "prime_timer", "golden_hour", "night_owl", "witching_hour",
	"novelist", "word_economist", "words", "heavy_lifter",
	"agents", "models", "loyal_maestro",
	"fresh_recruit",
}

// BadgeFamily maps every badge to its family.
var BadgeFamily = map[string]string{
	"attendance": FamilyRhythm, "year_rounder": FamilyRhythm, "sprint_artist": FamilyRhythm, "focus": FamilyRhythm, "concurrency": FamilyRhythm,
	"early_bird": FamilyClock, "prime_timer": FamilyClock, "golden_hour": FamilyClock, "night_owl": FamilyClock, "witching_hour": FamilyClock,
	"novelist": FamilyStyle, "word_economist": FamilyStyle, "words": FamilyStyle, "heavy_lifter": FamilyStyle,
	"agents": FamilyBreadth, "models": FamilyBreadth, "loyal_maestro": FamilyBreadth,
	"fresh_recruit": FamilyFloor,
}

type rung struct{ name, perk string }

// badgeRungs names each badge per tier; a single-tier badge has one.
var badgeRungs = map[string]map[string]rung{
	"attendance": {Common: {"Regular", "Shows up most days."}, Epic: {"Devoted", "Rarely misses a day."},
		Legendary: {"Perfect Attendance", "Showed up nearly every single day."}},
	"year_rounder":  {Legendary: {"Year-Rounder", "Every month of the year, on the job."}},
	"sprint_artist": {Epic: {"Sprint Artist", "When you build, you go all in."}},
	"focus": {Common: {"Marathoner", "Hours of unbroken focus."}, Epic: {"Ultramarathoner", "Four hours deep without blinking."},
		Legendary: {"Iron Focus", "Long focus, day after day."}},
	"concurrency": {Common: {"Crew Captain", "Commands several sessions at once."}, Epic: {"Fleet Commander", "A whole fleet of sessions in flight."},
		Legendary: {"Hive Mind", "Thinks in many sessions at once."}},
	"early_bird":     {Epic: {"Early Bird", "Shipping before the world wakes up."}},
	"prime_timer":    {Epic: {"Prime Timer", "Peak power in broad daylight."}},
	"golden_hour":    {Epic: {"Golden Hour", "Your best work comes at sunset."}},
	"night_owl":      {Epic: {"Night Owl", "The late show is your show."}},
	"witching_hour":  {Epic: {"Witching Hour Club", "Your power peaks after midnight."}},
	"novelist":       {Epic: {"The Novelist", "Every prompt is a chapter."}},
	"word_economist": {Epic: {"Word Economist", "Says more with less."}},
	"words": {Common: {"Scribe", "Keeps the agents well briefed."}, Epic: {"Wordsmith", "A novel's worth of prompts."},
		Legendary: {"Living Library", "Wrote whole shelves to your agents."}},
	"heavy_lifter": {Epic: {"Heavy Lifter", "Each word you type sets mountains of agent work in motion."}},
	"agents": {Common: {"Agent Wrangler", "Rounds up a crew of agents."}, Epic: {"Agent Tamer", "Keeps a whole menagerie of agents."},
		Legendary: {"Agent Whisperer", "Speaks fluent agent, every dialect."}},
	"models":        {Common: {"Model Collector", "Has a whole roster of models."}, Epic: {"Model Connoisseur", "Picks the right model for every job."}},
	"loyal_maestro": {Epic: {"Loyal Maestro", "One agent, one masterpiece."}},
	"fresh_recruit": {Common: {"Fresh Recruit", "Every legend starts somewhere."}},
}

// BadgeCheck is one badge's raw value against its rule; Tier and Name are
// the rung earned, empty when not earned.
type BadgeCheck struct {
	Earned    bool    `json:"earned"`
	Tier      string  `json:"tier,omitempty"`
	Name      string  `json:"title,omitempty"`
	Value     float64 `json:"value"`
	Rule      string  `json:"rule"`
	Available bool    `json:"available"`
}

// Badge is a shown badge.
type Badge struct {
	ID     string `json:"id"`
	Name   string `json:"title"`
	Perk   string `json:"perk"`
	Tier   string `json:"tier"`
	Family string `json:"family"`
}

// Badges is the shown list and every badge's check.
type Badges struct {
	Earned []Badge               `json:"earned"`
	Checks map[string]BadgeCheck `json:"checks"`
}

// badgeInput is what the badges need from the sessions, kept off the JSON.
type badgeInput struct {
	clock        [5]int // messages per window, in clock order
	timed        int
	dayMax       map[string]int // most sessions live at once, per local day
	focusLongest int            // minutes
	focusDays    int            // days with a FocusLegendaryMinutes stretch
	months       [12]bool
	prompts      []int // words per message
}

var clockIDs = []string{"early_bird", "prime_timer", "golden_hour", "night_owl", "witching_hour"}

// ClockWindow buckets a local hour: 0 Early Bird (5-8), 1 Prime Timer
// (9-16), 2 Golden Hour (17-20), 3 Night Owl (21-23), 4 Witching Hour (0-4).
func ClockWindow(hour int) int {
	switch {
	case hour >= 5 && hour < 9:
		return 0
	case hour >= 9 && hour < 17:
		return 1
	case hour >= 17 && hour < 21:
		return 2
	case hour >= 21:
		return 3
	}
	return 4
}

// maxConcurrent is, per local day, the most sessions live at once: for
// each message, the distinct sessions with a message within window of it.
func maxConcurrent(msgs []sessionMsg, window time.Duration, loc *time.Location) map[string]int {
	sort.Slice(msgs, func(i, j int) bool { return msgs[i].ms < msgs[j].ms })
	w := window.Milliseconds()
	out := map[string]int{}
	count := map[int]int{}
	lo, hi := 0, 0
	for _, m := range msgs {
		for hi < len(msgs) && msgs[hi].ms <= m.ms+w {
			count[msgs[hi].session]++
			hi++
		}
		for lo < hi && msgs[lo].ms < m.ms-w {
			if count[msgs[lo].session]--; count[msgs[lo].session] == 0 {
				delete(count, msgs[lo].session)
			}
			lo++
		}
		day := time.UnixMilli(m.ms).In(loc).Format(time.DateOnly)
		out[day] = max(out[day], len(count))
	}
	return out
}

type sessionMsg struct {
	ms      int64
	session int
}

// badgeInputs reads every session's messages and activity.
func badgeInputs(tagged []taggedSession, loc *time.Location) badgeInput {
	in := badgeInput{}
	var msgs []sessionMsg
	var times []int64
	for i, t := range tagged {
		s := t.s
		in.prompts = append(in.prompts, s.userWords...)
		for _, ms := range s.userTimes {
			if ms <= 0 {
				continue
			}
			in.timed++
			in.clock[ClockWindow(time.UnixMilli(ms).In(loc).Hour())]++
			msgs = append(msgs, sessionMsg{ms, i})
		}
		for _, ms := range s.times {
			times = append(times, ms)
			in.months[time.UnixMilli(ms).In(loc).Month()-1] = true
		}
	}
	in.dayMax = maxConcurrent(msgs, ConcurrencyWindow, loc)
	slices.Sort(times)
	days := map[string]bool{}
	start := int64(0)
	for i := range times {
		if i == 0 || times[i]-times[i-1] > FocusGap.Milliseconds() {
			start = times[i]
		}
		if i == len(times)-1 || times[i+1]-times[i] > FocusGap.Milliseconds() {
			minutes := int((times[i] - start) / time.Minute.Milliseconds())
			in.focusLongest = max(in.focusLongest, minutes)
			if minutes >= FocusLegendaryMinutes {
				days[time.UnixMilli(start).In(loc).Format(time.DateOnly)] = true
			}
		}
	}
	in.focusDays = len(days)
	return in
}

func medianInts(xs []int) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := slices.Clone(xs)
	slices.Sort(s)
	if n := len(s); n%2 == 1 {
		return float64(s[n/2])
	} else {
		return float64(s[n/2-1]+s[n/2]) / 2
	}
}

// ladder picks the highest rung met, given in Legendary, Epic, Common order.
func ladder(legendary, epic, common bool) string {
	switch {
	case legendary:
		return Legendary
	case epic:
		return Epic
	case common:
		return Common
	}
	return ""
}

func one(earned bool, tier string) string {
	if earned {
		return tier
	}
	return ""
}

// spanDays counts calendar days from first to last, both included.
func spanDays(t Stats) int {
	first, err1 := time.Parse(time.DateOnly, t.FirstDate)
	last, err2 := time.Parse(time.DateOnly, t.LastDate)
	if err1 != nil || err2 != nil {
		return 0
	}
	return int(last.Sub(first).Hours()/24) + 1
}

var tierRank = map[string]int{Legendary: 0, Epic: 1, Common: 2}

// computeBadges checks every badge and picks the shown ones.
func computeBadges(r Report) *Badges {
	t, in := r.Total, r.badgeIn
	b := &Badges{Earned: []Badge{}, Checks: map[string]BadgeCheck{}}
	check := func(id string, available bool, tier string, value float64, rule string) {
		c := BadgeCheck{Value: round1(value), Rule: rule, Available: available}
		if available && tier != "" {
			c.Earned, c.Tier, c.Name = true, tier, badgeRungs[id][tier].name
		}
		b.Checks[id] = c
	}
	span := spanDays(t)
	attend := pct(t.ActiveDays, span)
	check("attendance", span > 0, ladder(span >= AttendLegendarySpan && t.ActiveDays*100 >= AttendLegendaryPercent*span,
		span >= AttendEpicSpan && t.ActiveDays*100 >= AttendEpicPercent*span, span >= AttendCommonSpan && t.ActiveDays*100 >= AttendCommonPercent*span),
		attend, "active days >= 50, 65 or 80 percent of a 30, 60 or 90+ day span")

	// Year-Rounder: every month from the first active month to the last.
	firstM, lastM, gap := -1, -1, false
	for m, on := range in.months {
		if on {
			if firstM < 0 {
				firstM = m
			}
			lastM = m
		}
	}
	for m := firstM; firstM >= 0 && m <= lastM; m++ {
		gap = gap || !in.months[m]
	}
	monthSpan := 0
	if firstM >= 0 {
		monthSpan = lastM - firstM + 1
	}
	check("year_rounder", firstM >= 0, one(!gap && monthSpan >= YearRounderMonths, Legendary), float64(monthSpan),
		"active in every month of a 10+ month span")

	perDay := 0.0
	if t.ActiveDays > 0 {
		perDay = float64(t.MessagesFromMe) / float64(t.ActiveDays)
	}
	check("sprint_artist", span >= SprintMinSpanDays && t.ActiveDays > 0,
		one(t.ActiveDays*100 <= SprintMaxActivePercent*span && t.MessagesFromMe >= SprintMessagesPerDay*t.ActiveDays, Epic), perDay,
		"active days <= 40 percent of a 14+ day span, >= 50 messages per active day")

	check("focus", t.Events > 0, ladder(in.focusDays >= FocusLegendaryDays, in.focusLongest >= FocusEpicMinutes, in.focusLongest >= FocusCommonMinutes),
		float64(in.focusLongest), "one 2h+ stretch, one 4h+ stretch, or 2h+ stretches on 30+ days")

	daysAt := func(n int) int {
		c := 0
		for _, m := range in.dayMax {
			if m >= n {
				c++
			}
		}
		return c
	}
	most := 0
	for _, m := range in.dayMax {
		most = max(most, m)
	}
	check("concurrency", in.timed > 0, ladder(daysAt(ConcurrencyLegendary) >= ConcurrencyLegendaryDays, daysAt(ConcurrencyEpic) >= ConcurrencyEpicDays,
		daysAt(ConcurrencyCommon) >= ConcurrencyCommonDays), float64(most),
		"3+, 5+ or 8+ sessions live at once on 3+, 10+ or 20+ days; live together means messages within 10 minutes")

	// Clock: only the window with the biggest share can earn (ties go to
	// the earlier window).
	best := 0
	for w := range in.clock {
		if in.clock[w] > in.clock[best] {
			best = w
		}
	}
	for w, id := range clockIDs {
		share := pct(in.clock[w], in.timed)
		check(id, in.timed > 0, one(w == best && t.ActiveDays >= ClockMinActiveDays && in.clock[w]*100 >= ClockSharePercent*in.timed, Epic), share,
			"30+ percent of messages in this window, 20+ active days")
	}

	med := medianInts(in.prompts)
	check("novelist", len(in.prompts) > 0, one(len(in.prompts) >= NovelistMinPrompts && med >= NovelistMedianWords, Epic), med,
		"median prompt >= 60 words over 100+ prompts")
	check("word_economist", len(in.prompts) > 0, one(len(in.prompts) >= EconomistMinPrompts && med <= EconomistMedianWords, Epic), med,
		"median prompt <= 6 words over 300+ prompts")
	check("words", true, ladder(t.WordsFromMe >= WordsLegendary, t.WordsFromMe >= WordsEpic, t.WordsFromMe >= WordsCommon), float64(t.WordsFromMe),
		"words typed >= 10k, 40k or 100k")
	var fresh int64
	words := 0
	for _, s := range r.Agents {
		if s.Tokens != nil {
			fresh += s.Tokens.Input + s.Tokens.Output + s.Tokens.CacheWrite
			words += s.WordsFromMe
		}
	}
	perWord := 0.0
	if words > 0 {
		perWord = float64(fresh) / float64(words)
	}
	check("heavy_lifter", fresh > 0 && words > 0, one(fresh >= LeverageTokensPerWord*int64(words), Epic), perWord,
		"fresh tokens (cache reads left out) per word typed >= 300")

	agents, topMsgs := 0, 0
	for _, s := range r.Agents {
		if s.ActiveDays >= AgentMinActiveDays {
			agents++
		}
		topMsgs = max(topMsgs, s.MessagesFromMe)
	}
	check("agents", true, ladder(agents >= AgentsLegendary, agents >= AgentsEpic, agents >= AgentsCommon), float64(agents),
		"agents with 5+ active days: 2-3, 4-6 or 7+")
	models := 0
	if t.Models != nil {
		uses := 0
		for model, n := range t.Models.ByModel {
			if !isAuto(model) {
				uses += n
			}
		}
		for model, n := range t.Models.ByModel {
			if !isAuto(model) && n*100 >= ModelMinSharePercent*uses {
				models++
			}
		}
	}
	check("models", t.Models != nil, ladder(false, models >= ModelsEpic, models >= ModelsCommon), float64(models),
		"models with 5+ percent of uses: 3 or 5")
	check("loyal_maestro", t.MessagesFromMe > 0, one(span >= LoyalSpanDays && topMsgs*100 >= LoyalPercent*t.MessagesFromMe, Epic),
		pct(topMsgs, t.MessagesFromMe), "one agent holds 90+ percent of messages over a 90+ day span")

	// Shown: the best per family, then Legendary > Epic > Common, ties in BadgeOrder.
	order := map[string]int{}
	for i, id := range BadgeOrder {
		order[id] = i
	}
	bestOf := map[string]string{}
	for _, id := range BadgeOrder {
		c := b.Checks[id]
		if !c.Earned {
			continue
		}
		f := BadgeFamily[id]
		if cur, ok := bestOf[f]; !ok || tierRank[c.Tier] < tierRank[b.Checks[cur].Tier] {
			bestOf[f] = id
		}
	}
	var shown []string
	for _, id := range bestOf {
		shown = append(shown, id)
	}
	sort.Slice(shown, func(i, j int) bool {
		a, c := b.Checks[shown[i]], b.Checks[shown[j]]
		if tierRank[a.Tier] != tierRank[c.Tier] {
			return tierRank[a.Tier] < tierRank[c.Tier]
		}
		return order[shown[i]] < order[shown[j]]
	})
	if len(shown) == 0 {
		b.Checks["fresh_recruit"] = BadgeCheck{Earned: true, Tier: Common, Name: badgeRungs["fresh_recruit"][Common].name, Rule: "shown when no other badge is earned", Available: true}
		shown = []string{"fresh_recruit"}
	} else {
		b.Checks["fresh_recruit"] = BadgeCheck{Rule: "shown when no other badge is earned", Available: true}
	}
	for _, id := range shown {
		if len(b.Earned) == MaxBadges {
			break
		}
		c := b.Checks[id]
		r := badgeRungs[id][c.Tier]
		b.Earned = append(b.Earned, Badge{id, r.name, r.perk, c.Tier, BadgeFamily[id]})
	}
	return b
}
