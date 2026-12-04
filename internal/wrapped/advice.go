package wrapped

import "strconv"

// A Tip is one advice-card entry: it shows only when Fires holds for the
// person's own numbers, with Because naming the stat that fired it. The
// tips are the takeaways moved off the data cards (tokens, words, crew,
// rhythm), which show data only; the neutral takeaways have no trigger and
// never show. Card is the card the tip came
// from; Rule is the trigger in words, for the report and tests.
type Tip struct {
	ID, Card, Rule string
	Fires          func(Report) bool
	Because        func(Report) string
	Text           string
}

func spread(r Report) (Spread, bool) {
	if r.TokenSpread == nil {
		return Spread{}, false
	}
	return r.TokenSpread.WithCache, true
}

// dominantAgent is the agent with DominantAgentPercent or more of the
// recorded tokens, or "". It needs a second agent with recorded tokens: for
// someone with a single agent, "it burned most of your tokens" says nothing.
func dominantAgent(r Report) string {
	w, ok := spread(r)
	if !ok || w.Total == 0 {
		return ""
	}
	counted := 0
	for _, a := range w.ByAgent {
		if a.Total > 0 {
			counted++
		}
	}
	if counted < 2 {
		return ""
	}
	for _, agent := range Agents {
		if a, has := w.ByAgent[agent]; has && a.Total*100 >= DominantAgentPercent*w.Total {
			return agent
		}
	}
	return ""
}

func reexplains(r Report) bool {
	if r.Habits == nil || r.Habits.Reexplain == nil {
		return false
	}
	x := r.Habits.Reexplain
	return x.Continuations >= ReexplainMinSessions && x.ContinuationLongOpening*100 >= ReexplainPercent*x.Continuations
}

// soloTips and squadTips replace a tip's line when the person's persona sits
// on that side of the crew axis, so the advice never contradicts the persona:
// a Solo persona gets no crew, commander or second-agent advice, and a Squad
// persona is never told to try another agent as if it had one. A tip with no
// entry reads the same for everyone.
var soloTips = map[string]string{
	"one_agent_tokens":  "Point your agent at the files that matter. Less to read, sharper answers.",
	"parallel_sessions": "Give each session its own task so they never step on each other.",
}

var squadTips = map[string]string{
	"one_agent_tokens": "Hand your next long job to another agent on your crew and compare the bill.",
}

// TextFor is the tip's line for persona p. A zero Persona (none chosen
// yet) keeps the tip's default line.
func (t Tip) TextFor(p Persona) string {
	if p.ID == "" {
		return t.Text
	}
	lines := soloTips
	if p.Squad {
		lines = squadTips
	}
	if s, ok := lines[t.ID]; ok {
		return s
	}
	return t.Text
}

func fixed(s string) func(Report) string { return func(Report) string { return s } }

// Tips is the advice card's list, in the order shown.
var Tips = []Tip{
	{"marathon_sessions", "tokens", "token sessions >= 20 and the ten biggest hold >= 50 percent of tokens",
		func(r Report) bool {
			w, ok := spread(r)
			return ok && w.Sessions >= MarathonMinSessions && w.Top10Percent >= MarathonTopTenPercent
		},
		fixed("Because your ten biggest sessions used over half of your tokens."),
		"Start a fresh session when one runs long. Your agent re-reads everything each turn."},
	{"night_tokens", "tokens", "tokens spent 19:00 to 06:00 >= 40 percent",
		func(r Report) bool { w, ok := spread(r); return ok && w.NightPercent >= NightTokenPercent },
		fixed("Because a big share of your tokens were spent after dark."),
		"Hand long jobs to your agents before bed and review them in the morning."},
	{"one_agent_tokens", "tokens", "one agent holds >= 80 percent of the recorded tokens",
		func(r Report) bool { return dominantAgent(r) != "" },
		func(r Report) string {
			return "Because " + displayNames[dominantAgent(r)] + " handled most of the tokens your logs recorded."
		},
		"Try another agent on your next long job and compare the bill."},
	{"reexplaining", "words", "continued sessions >= 5 and >= 25 percent of them open with a long first message",
		reexplains,
		fixed("Because you take the time to catch your agent up when you pick a session back up."),
		"Keep a short notes file in the project and point your agent at it."},
	{"rich_context", "words", "median message >= 20 units",
		func(r Report) bool { in := r.personaIn; return in.Messages > 0 && in.MedianUnits >= ChattyMedianUnits },
		fixed("Because your typical message runs past " + strconv.Itoa(ChattyMedianUnits) + " words or characters."),
		"You give great context. Save it in a notes file once and let your agent reread it anytime."},
	{"short_asks", "words", "median message < 8 units",
		func(r Report) bool { in := r.personaIn; return in.Messages > 0 && in.MedianUnits < BriefMedianUnits },
		fixed("Because your typical message is under " + strconv.Itoa(BriefMedianUnits) + " words or characters."),
		"Short and punchy. If your agent starts guessing, one line of why goes a long way."},
	{"parallel_sessions", "crew", "2+ concurrent sessions >= 50 percent of active time",
		parallelSessions,
		fixed("Because you often kept several sessions running at once."),
		"You're already running a crew. Try a commander agent to hand out the jobs and juggle all those sessions for you."},
	{"late_nights", "rhythm", "activity 19:00 to 06:00 >= 30 percent",
		lateNights,
		fixed("Because a big share of your agent work happened late at night."),
		"Queue long jobs before you sleep and review them fresh."},
	{"weekend_builds", "rhythm", "activity on Saturday and Sunday >= 35 percent",
		weekendBuilds,
		fixed("Because weekends are when you built the most."),
		"Line up the week's tasks on Sunday so your agents start strong."},
	{"long_focus", "rhythm", "longest focused stretch >= 180 minutes",
		longFocus,
		fixed("Because your longest focused stretch ran past three hours."),
		"That's real focus. A short break between stretches keeps your next prompt sharp."},
}

// AdviceFallback is the advice card's line when no tip fires.
const AdviceFallback = "No tips this year. Your agent habits are already in great shape."

// AdviceMaxTips is how many playbook tips fit on one card without
// overlapping the footer.
const AdviceMaxTips = 4

// tipAdvice names the advice of tips that tell the person the same thing
// from different triggers. The playbook shows one tip per advice, so it never
// says "queue long jobs overnight" or "keep a notes file" twice.
var tipAdvice = map[string]string{
	"night_tokens": "overnight", "late_nights": "overnight",
	"reexplaining": "notes_file", "rich_context": "notes_file",
}

// pickTips chooses the playbook's tips from those that fire for r, at most
// AdviceMaxTips, shown in Tips order. Every topic (Tip.Card) first gets its
// highest-priority tip, as the data cards pick their one insight, so tokens
// and words never crowd out crew and rhythm; spare room then goes to the
// remaining tips in order. A tip whose advice is already on the card is
// skipped both times.
func pickTips(r Report) []Tip {
	chosen := map[string]bool{}
	advice := map[string]bool{}
	topics := map[string]bool{}
	take := func(perTopic bool) {
		for _, t := range Tips {
			if len(chosen) == AdviceMaxTips {
				return
			}
			if chosen[t.ID] || perTopic && topics[t.Card] || !t.Fires(r) {
				continue
			}
			if a := tipAdvice[t.ID]; a != "" {
				if advice[a] {
					continue
				}
				advice[a] = true
			}
			chosen[t.ID], topics[t.Card] = true, true
		}
	}
	take(true)
	take(false)
	var out []Tip
	for _, t := range Tips {
		if chosen[t.ID] {
			out = append(out, t)
		}
	}
	return out
}

// adviceCard shows the tips pickTips chose, or the fallback line when none
// fire.
func adviceCard(r Report) Card {
	tips := []map[string]any{}
	lines := []string{"Your playbook for next year"}
	who := persona(r.Persona.Persona)
	for _, t := range pickTips(r) {
		because := t.Because(r)
		text := t.TextFor(who)
		tips = append(tips, map[string]any{"id": t.ID, "card": t.Card, "because": because, "takeaway": text})
		lines = append(lines, text)
	}
	if len(tips) == 0 {
		lines = append(lines, AdviceFallback)
	}
	return Card{ID: "advice", Speaker: "fennec", TemplateID: "advice_v2", Lines: lines, Footnote: "Based on your own year with agents.",
		Vars: map[string]any{"tips": tips}}
}
