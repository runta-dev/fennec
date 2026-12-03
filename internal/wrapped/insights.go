package wrapped

// Every stat card has three beats: the number (the only line that may
// hold digits), an insight from the person's own data, and a takeaway.
// Data cards show only the number and the insight; a takeaway with a
// trigger is a tip on the playbook card (see advice.go), and the neutral
// takeaways never show. Each card checks its insights in a fixed priority
// order against the thresholds below and falls back to a neutral pair.
// Insight and takeaway lines never hold digits (see TestBeatsHaveNoDigits).

// Beat is one card's insight and the takeaway that goes with it.
type Beat struct {
	ID       string `json:"id"`
	Insight  string `json:"insight"`
	Takeaway string `json:"takeaway"`
}

// Thresholds, in percent unless named otherwise.
const (
	MarathonTopTenPercent  = 50  // the ten biggest sessions hold this share of tokens
	MarathonMinSessions    = 20  // and there are enough sessions for that to mean something
	NightTokenPercent      = 40  // tokens spent 18:00 to 06:00 (see TokenSpread)
	DominantAgentPercent   = 80  // one agent's share of tokens or sessions
	ReexplainPercent       = 25  // continuations that open with a long first message
	ReexplainMinSessions   = 5   // continuations needed before judging
	BriefMedianUnits       = 8   // a median message below this is short and sharp
	ParallelOverlapPercent = 50  // 2+ concurrent sessions hold this share of active time
	NightActivityPercent   = 30  // timestamped activity from 21:00 to 05:00
	WeekendActivityPercent = 35  // timestamped activity on Saturday and Sunday
	LongFocusMinutes       = 180 // the longest focused stretch
)

// tokensBeat, in priority order: marathon sessions, night burn, one
// dominant agent, else neutral.
func tokensBeat(r Report) Beat {
	if sp := r.TokenSpread; sp != nil {
		w := sp.WithCache
		if w.Sessions >= MarathonMinSessions && w.Top10Percent >= MarathonTopTenPercent {
			return Beat{"marathon_sessions", "A handful of marathon sessions ate most of it.",
				"Start fresh when a session drags on. Your agent re-reads everything each turn."}
		}
		if w.NightPercent >= NightTokenPercent {
			return Beat{"night_tokens", "A big share of it burned after dark.",
				"Hand long jobs to your agents before bed and review them in the morning."}
		}
		for _, agent := range Agents {
			if a, ok := w.ByAgent[agent]; ok && w.Total > 0 && a.Total*100 >= DominantAgentPercent*w.Total {
				return Beat{"one_agent_tokens", displayNames[agent] + " did most of the heavy lifting.",
					"Try another agent on your next long job and compare the bill."}
			}
		}
	}
	return Beat{"tokens_neutral", "Your agents re-read your context to keep up with you.",
		"Point your agent at the files that matter. Less to read, sharper answers."}
}

// wordsBeat, in priority order: re-explaining on continuations, chatty,
// brief, else neutral.
func wordsBeat(r Report) Beat {
	if h := r.Habits; h != nil && h.Reexplain != nil {
		x := h.Reexplain
		if x.Continuations >= ReexplainMinSessions && x.ContinuationLongOpening*100 >= ReexplainPercent*x.Continuations {
			return Beat{"reexplaining", "You often re-explain the project when you pick it back up.",
				"Keep a short notes file in the project and point your agent at it."}
		}
	}
	in := r.personaIn
	switch {
	case in.Messages > 0 && in.MedianUnits >= ChattyMedianUnits:
		return Beat{"rich_context", "You give your agents rich context.", "Lead with the goal in one sentence, then the details."}
	case in.Messages > 0 && in.MedianUnits < BriefMedianUnits:
		return Beat{"short_asks", "You keep your asks short and sharp.", "Add one line on why. Your agent will guess less."}
	}
	return Beat{"words_neutral", "You write to your agents like a teammate.", "Say what done looks like at the start of each task."}
}

// crewBeat, in priority order: parallel sessions, one dominant agent,
// else neutral.
// parallelSessions: 2+ concurrent sessions hold ParallelOverlapPercent
// percent or more of active time.
func parallelSessions(r Report) bool {
	return r.Overlap != nil && r.Overlap.ActiveMinutes > 0 && r.Overlap.OverlapMinutes*100 >= ParallelOverlapPercent*r.Overlap.ActiveMinutes
}

// lateNights, weekendBuilds and longFocus read every agent's activity
// combined, in the rhythm card's priority order.
func lateNights(r Report) bool {
	t, night := r.Total, 0
	for hour, n := range t.HourHistogram {
		if Daypart(hour) == "night" {
			night += n
		}
	}
	return t.Events > 0 && night*100 >= NightActivityPercent*t.Events
}

func weekendBuilds(r Report) bool {
	t := r.Total
	return t.Events > 0 && (t.weekday[0]+t.weekday[6])*100 >= WeekendActivityPercent*t.Events
}

func longFocus(r Report) bool { return r.Total.LongestFocusMinutes >= LongFocusMinutes }

func crewBeat(r Report) Beat {
	if parallelSessions(r) {
		return Beat{"parallel_sessions", "You keep several sessions running at once.",
			"Give each session its own task so they never step on each other."}
	}
	sessions, topSessions := 0, 0
	for _, s := range r.Agents {
		sessions += s.Sessions
		topSessions = max(topSessions, s.Sessions)
	}
	who := persona(r.Persona.Persona)
	if sessions > 0 && topSessions*100 >= DominantAgentPercent*sessions {
		switch {
		case who.ID != "" && !who.Squad:
			return Beat{"one_agent_crew", "One agent carries most of your work.", "Keep each task small and name what done looks like."}
		case who.ID != "":
			return Beat{"one_agent_crew", "One agent carries most of your work.", "Hand a side task to another agent on your crew to compare."}
		}
		return Beat{"one_agent_crew", "One agent carries most of your work.", "Try a second agent on a side task to compare."}
	}
	if who.ID != "" && !who.Squad {
		return Beat{"crew_neutral", "You keep your agent work focused.", "Give each task one clear goal and name what done looks like."}
	}
	return Beat{"crew_neutral", "You spread the work across your crew.", "Match each task to the agent that handles it best."}
}

// rhythmBeat, in priority order: late nights, weekends, long focus, else
// neutral. It reads every agent's activity combined.
func rhythmBeat(r Report) Beat {
	switch {
	case lateNights(r):
		return Beat{"late_nights", "Your best runs happen late at night.", "Queue long jobs before you sleep and review them fresh."}
	case weekendBuilds(r):
		return Beat{"weekend_builds", "Weekends are when you build the most.", "Line up the week's tasks on Sunday so your agents start strong."}
	case longFocus(r):
		return Beat{"long_focus", "You settle into long, focused stretches.", "Take a break between stretches. Your next prompt will be sharper."}
	}
	return Beat{"rhythm_neutral", "You work with your agents at a steady rhythm.", "Block a regular time for agent work and keep it."}
}
