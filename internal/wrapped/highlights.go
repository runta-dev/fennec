package wrapped

import (
	"fmt"
	"html"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Highlight categories, in fixed display order.
const (
	CategoryVolume      = "volume"
	CategoryTime        = "time"
	CategoryConsistency = "consistency"
)

// HighlightCategories is the fixed display order of highlight categories.
var HighlightCategories = []string{CategoryVolume, CategoryTime, CategoryConsistency}

// Highlight is one shown highlight on the persona card: a big formatted
// number plus one short, warm, flattering line.
type Highlight struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Unit     string `json:"unit"`
	Value    int64  `json:"value"`
	Display  string `json:"display"`
	Line     string `json:"line"`
	// Rare marks a number that cleared one of the secret persona's bars
	// (see secret.go); the card makes those sparkle.
	Rare bool `json:"rare,omitempty"`
}

// Caption is one highlight line split around its bold unit word, so the
// bold span is stored separately and never parsed from markdown.
type Caption struct {
	Prefix, Bold, Suffix string
}

// Text is the plain caption with no markup.
func (c Caption) Text() string { return c.Prefix + c.Bold + c.Suffix }

// HTML is the caption with the surrounding text escaped and the bold span
// wrapped in <b>.
func (c Caption) HTML() string {
	esc := html.EscapeString
	if c.Bold == "" {
		return esc(c.Prefix + c.Suffix)
	}
	return esc(c.Prefix) + "<b>" + esc(c.Bold) + "</b>" + esc(c.Suffix)
}

// highlightCaptions maps every candidate highlight ID to its fixed playful
// caption (short, 6-8 words, no digits, no forbidden terms) with the unit
// word or phrase split out as Bold.
var highlightCaptions = map[string]Caption{
	"total_tokens":            {"", "Tokens", " spun through your whole agent crew."},
	"messages":                {"", "Prompts", " fired off to your agent crew."},
	"sessions":                {"", "Sessions", " kicked off when inspiration struck."},
	"longest_back_and_forth":  {"", "Turns", " traded deep inside one rabbit hole."},
	"longest_focus":           {"", "Longest focus session", " without a break."},
	"busiest_day":             {"", "Prompts", " sent on your wildest shipping day."},
	"longest_streak":          {"", "Days", " straight with your agents on deck."},
	"active_days":             {"", "Days", " you showed up and built together."},
	"busiest_day_sessions":    {"", "Sessions", " opened on your wildest day."},
	"max_concurrent_sessions": {"", "Sessions", " stacked and running at once."},
	"agents_used_min_5":       {"Different ", "agents", " that earned a real roster spot."},
	"agents_used":             {"Different ", "agents", " drafted onto your squad."},
	"models_used":             {"Different ", "models", " put through their paces."},
	"leverage":                {"", "Tokens of work", " for every word you typed."},
	"latest_night":            {"", "Latest night", " you and your agents pulled."},
	"earliest_start":          {"", "Earliest start", " you and your agents made."},
	"days_together":           {"", "Days", " you and your agent have teamed up."},
}

// HighlightLines maps every candidate highlight ID to its plain-text caption.
var HighlightLines = captionTexts(highlightCaptions)

func captionTexts(m map[string]Caption) map[string]string {
	out := make(map[string]string, len(m))
	for id, c := range m {
		out[id] = c.Text()
	}
	return out
}

// CaptionFor splits h.Line around the bold unit word of its ID. A line that
// does not contain that word (for example one saved by an older build) comes
// back with no bold span.
func CaptionFor(h Highlight) Caption {
	bold := highlightCaptions[h.ID].Bold
	if i := strings.Index(h.Line, bold); bold != "" && i >= 0 {
		return Caption{Prefix: h.Line[:i], Bold: bold, Suffix: h.Line[i+len(bold):]}
	}
	return Caption{Suffix: h.Line}
}

const (
	minAgentSessionsForHighlight = 3
	minAgentDaysForHighlight     = 2
	minAgentsForHighlight        = 4
	minModelUsesForHighlight     = 3
	minModelsForHighlight        = 5
)

// highlightInput holds session-derived metrics that are not stored on Stats,
// kept off the JSON output.
type highlightInput struct {
	busiestDayMessages int
	// busiestDaySessions is the most sessions whose first timestamped record
	// falls on one local calendar day (a session belongs to the day of its
	// first record, as it belongs to the month in the story).
	busiestDaySessions int
	longestStreak      int
	// lateNightMinute is how late the person stayed up at their latest, and
	// earlyStartMinute how early they started at their earliest, as local
	// clock times in minutes after midnight (see clockRecords). Each counts
	// only with its has flag set.
	hasLateNight     bool
	lateNightMinute  int
	hasEarlyStart    bool
	earlyStartMinute int
	// togetherAgent is the agent whose activity spans the most local days,
	// first day to last, and togetherDays that span.
	togetherAgent string
	togetherDays  int
}

func dayNumber(t time.Time) int {
	return int(time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).Unix() / 86400)
}

// highlightInputs derives busiest-day message count and longest consecutive
// active-day streak from the collected sessions.
func highlightInputs(tagged []taggedSession, loc *time.Location) highlightInput {
	if loc == nil {
		loc = time.Local
	}
	daySet := map[int]bool{}
	dayMsgs := map[string]int{}
	daySessions := map[string]int{}
	firstDay, lastDay := map[string]int{}, map[string]int{}
	var sent []int64 // when the person sent each message, any agent
	var in highlightInput
	for _, t := range tagged {
		s := t.s
		for _, ms := range s.times {
			if ms <= 0 {
				continue
			}
			day := dayNumber(time.UnixMilli(ms).In(loc))
			if first, seen := firstDay[t.agent]; !seen || day < first {
				firstDay[t.agent] = day
			}
			lastDay[t.agent] = max(lastDay[t.agent], day)
		}
		for _, ms := range s.userTimes {
			if ms > 0 {
				sent = append(sent, ms)
			}
		}
		first := int64(0)
		for _, ms := range s.times {
			if ms > 0 && (first == 0 || ms < first) {
				first = ms
			}
		}
		if first > 0 {
			daySessions[time.UnixMilli(first).In(loc).Format(time.DateOnly)]++
		}
		for _, ms := range s.times {
			if ms <= 0 {
				continue
			}
			daySet[dayNumber(time.UnixMilli(ms).In(loc))] = true
		}
		if len(s.userTimes) > 0 {
			for _, ms := range s.userTimes {
				if ms <= 0 {
					continue
				}
				day := time.UnixMilli(ms).In(loc).Format(time.DateOnly)
				dayMsgs[day]++
			}
		} else if s.user > 0 && len(s.times) > 0 {
			// Agents without per-message timestamps (such as Grok) attribute
			// messages to the session start day, matching story.go.
			if start := slices.Min(s.times); start > 0 {
				day := time.UnixMilli(start).In(loc).Format(time.DateOnly)
				dayMsgs[day] += s.user
			}
		}
	}
	clockRecords(&in, sent, loc)
	// The longest span wins; a tie goes to the earlier agent in Agents.
	for _, agent := range Agents {
		if first, seen := firstDay[agent]; seen {
			if span := lastDay[agent] - first + 1; span > in.togetherDays {
				in.togetherAgent, in.togetherDays = agent, span
			}
		}
	}
	for _, n := range dayMsgs {
		in.busiestDayMessages = max(in.busiestDayMessages, n)
	}
	for _, n := range daySessions {
		in.busiestDaySessions = max(in.busiestDaySessions, n)
	}
	if len(daySet) > 0 {
		days := make([]int, 0, len(daySet))
		for d := range daySet {
			days = append(days, d)
		}
		sort.Ints(days)
		run, best := 1, 1
		for i := 1; i < len(days); i++ {
			if days[i] == days[i-1]+1 {
				run++
				best = max(best, run)
			} else {
				run = 1
			}
		}
		in.longestStreak = best
	}
	return in
}

// clockRecords fills in the latest night and the earliest start from the
// times the person sent their messages, never from an agent still running.
//
// The clock alone cannot tell 4:50 AM still up from 4:50 AM just up, so the
// pause before a message decides. A message from recordEarlyFrom up to
// recordEarlyBefore that follows a pause of recordSleepGap or more is the
// start of a day, and so are the messages that follow it before the night
// window ends. Any other message in the night window (see IsNightHour) is
// the person staying up, and the latest of those is the one furthest into
// the night, counted from NightFrom through midnight: 11:52 PM is later
// than 9 PM, and 3:47 AM later than both.
func clockRecords(in *highlightInput, sent []int64, loc *time.Location) {
	slices.Sort(sent)
	const day = 24 * 60
	latest := -1
	morning := false // inside a stretch that began with an early start
	for i, ms := range sent {
		at := time.UnixMilli(ms).In(loc)
		hour, minute := at.Hour(), at.Hour()*60+at.Minute()
		rested := i == 0 || ms-sent[i-1] >= recordSleepGap.Milliseconds()
		if rested || !IsNightHour(hour) {
			morning = false
		}
		switch {
		case rested && hour >= recordEarlyFrom && hour < recordEarlyBefore:
			morning = true
			if !in.hasEarlyStart || minute < in.earlyStartMinute {
				in.hasEarlyStart, in.earlyStartMinute = true, minute
			}
		case IsNightHour(hour) && !morning:
			if into := (minute - NightFrom*60 + day) % day; into > latest {
				latest, in.hasLateNight, in.lateNightMinute = into, true, minute
			}
		}
	}
}

func groupedInt64(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func fmtCount(n int64, singular, plural string) string {
	unit := plural
	if n == 1 {
		unit = singular
	}
	return groupedInt64(n) + " " + unit
}

func formatTokensHighlight(n int64) string {
	for _, u := range []struct {
		size   int64
		suffix string
	}{{1e12, "T"}, {1e9, "B"}, {1e6, "M"}} {
		if n >= u.size {
			tenths := (n*10 + u.size/2) / u.size
			if tenths >= 100 {
				return fmt.Sprintf("%d%s tokens", (tenths+5)/10, u.suffix)
			}
			return strings.TrimSuffix(fmt.Sprintf("%d.%d", tenths/10, tenths%10), ".0") + u.suffix + " tokens"
		}
	}
	return fmtCount(n, "token", "tokens")
}

func formatFocusDuration(minutes int) string {
	if minutes < 60 {
		return fmt.Sprintf("%d min", minutes)
	}
	h, m := minutes/60, minutes%60
	if m == 0 {
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dh %dm", h, m)
}

func tokensAvailable(r Report) bool {
	if r.Total.Tokens == nil || r.Total.Tokens.Total <= 0 {
		return false
	}
	if slices.Contains(r.Total.Unavailable, "tokens") {
		return false
	}
	if len(r.Agents) > 0 && len(Untracked(r, "tokens")) == len(r.Agents) {
		return false
	}
	return true
}

const wrappedTokenHighlightThreshold = 1_000_000_000

// volumeCandidates returns qualifying volume candidates in preference order:
// total_tokens (tokens), messages (messages), sessions (sessions),
// longest_back_and_forth (turns).
// The report total sums the observed counts, including partial histories.
func volumeCandidates(r Report) []Highlight {
	var out []Highlight
	if r.Total.Tokens != nil && r.Total.Tokens.Total >= wrappedTokenHighlightThreshold {
		v := r.Total.Tokens.Total
		out = append(out, Highlight{
			ID: "total_tokens", Category: CategoryVolume, Unit: "tokens",
			Value: v, Display: formatTokensHighlight(v), Line: HighlightLines["total_tokens"],
		})
	}
	if v := int64(r.Total.MessagesFromMe); v > 0 {
		out = append(out, Highlight{
			ID: "messages", Category: CategoryVolume, Unit: "messages",
			Value: v, Display: fmtCount(v, "message", "messages"), Line: HighlightLines["messages"],
		})
	}
	if v := int64(r.Total.Sessions); v > 0 {
		out = append(out, Highlight{
			ID: "sessions", Category: CategoryVolume, Unit: "sessions",
			Value: v, Display: fmtCount(v, "session", "sessions"), Line: HighlightLines["sessions"],
		})
	}
	if v := int64(r.Total.LongestBackAndForth); v > 0 {
		out = append(out, Highlight{
			ID: "longest_back_and_forth", Category: CategoryVolume, Unit: "turns",
			Value: v, Display: fmtCount(v, "turn", "turns"), Line: HighlightLines["longest_back_and_forth"],
		})
	}
	return out
}

// timeCandidates returns qualifying time candidates in preference order:
// longest_focus (minutes), busiest_day (day_messages).
func timeCandidates(r Report) []Highlight {
	var out []Highlight
	if m := r.Total.LongestFocusMinutes; m > 0 {
		out = append(out, Highlight{
			ID: "longest_focus", Category: CategoryTime, Unit: "minutes",
			Value: int64(m), Display: formatFocusDuration(m), Line: HighlightLines["longest_focus"],
		})
	}
	if r.Total.ActiveDays >= 2 && r.highlightIn.busiestDayMessages > 0 {
		v := int64(r.highlightIn.busiestDayMessages)
		out = append(out, Highlight{
			ID: "busiest_day", Category: CategoryTime, Unit: "day_messages",
			Value: v, Display: fmtCount(v, "message", "messages"), Line: HighlightLines["busiest_day"],
		})
	}
	return out
}

func countedAgentsUsed(r Report) int {
	n := 0
	for _, s := range r.Agents {
		if s.Sessions >= minAgentSessionsForHighlight || s.ActiveDays >= minAgentDaysForHighlight {
			n++
		}
	}
	return n
}

func countedModelsUsed(r Report) int {
	if r.Total.Models == nil {
		return 0
	}
	counts := map[string]int{}
	for raw, n := range r.Total.Models.ByModel {
		if n <= 0 {
			continue
		}
		m := strings.ToLower(strings.TrimSpace(raw))
		if m == "" || m == "unknown" || isAuto(m) || isNonUserModel(m) {
			continue
		}
		counts[m] += n
	}
	distinct := 0
	for _, n := range counts {
		if n >= minModelUsesForHighlight {
			distinct++
		}
	}
	return distinct
}

func daysHighlight(r Report) (Highlight, bool) {
	var cands []Highlight
	if v := int64(r.highlightIn.longestStreak); v >= 2 {
		cands = append(cands, Highlight{
			ID: "longest_streak", Category: CategoryConsistency, Unit: "days",
			Value: v, Display: fmtCount(v, "day", "days"), Line: HighlightLines["longest_streak"],
		})
	}
	if v := int64(r.Total.ActiveDays); v >= 2 {
		cands = append(cands, Highlight{
			ID: "active_days", Category: CategoryConsistency, Unit: "days",
			Value: v, Display: fmtCount(v, "day", "days"), Line: HighlightLines["active_days"],
		})
	}
	if len(cands) == 0 {
		return Highlight{}, false
	}
	best := cands[0]
	for _, c := range cands[1:] {
		if c.Value > best.Value {
			best = c
		}
	}
	return best, true
}

// minBigCountForHighlight is the least a concurrency or roster count must
// reach to be shown.
const minBigCountForHighlight = 2

// biggestCountHighlight is the one fun highlight that takes whichever of
// its candidates is largest, so a person sees their most impressive count:
//  1. busiest_day_sessions: most sessions opened on one local day
//  2. max_concurrent_sessions: most sessions running at once (FocusGap)
//  3. agents_used_min_5: distinct agents with at least 5 sessions
//
// Only values of minBigCountForHighlight or more qualify; the higher value
// wins and a tie goes to the earlier item. Messages are never mixed in, and
// max_concurrent_agents is not a candidate.
func biggestCountHighlight(r Report) (Highlight, bool) {
	rosterSpots := 0
	for _, s := range r.Agents {
		if s.Sessions >= 5 {
			rosterSpots++
		}
	}
	maxSessions := 0
	if r.Overlap != nil {
		maxSessions = r.Overlap.MaxSessions
	}
	var best Highlight
	for _, c := range []Highlight{
		{ID: "busiest_day_sessions", Unit: "sessions", Value: int64(r.highlightIn.busiestDaySessions)},
		{ID: "max_concurrent_sessions", Unit: "sessions", Value: int64(maxSessions)},
		{ID: "agents_used_min_5", Unit: "agents", Value: int64(rosterSpots)},
	} {
		if c.Value >= minBigCountForHighlight && c.Value > best.Value {
			best = c
		}
	}
	if best.ID == "" {
		return Highlight{}, false
	}
	best.Category = CategoryConsistency
	best.Line = HighlightLines[best.ID]
	best.Display = fmtCount(best.Value, strings.TrimSuffix(best.Unit, "s"), best.Unit)
	return best, true
}

// Personal-record highlights do not grow with how much someone used their
// agents, so a light year has something to show off too. Each one shows only
// past a bar where it looks good.
const (
	// leverageMinWords and leverageMinRatio: enough words to judge, and at
	// least this many tokens of agent work for each of them.
	leverageMinWords = 200
	leverageMinRatio = 1000
	// An early start is a message from recordEarlyFrom up to
	// recordEarlyBefore (local hours) after a pause of recordSleepGap or more
	// (see clockRecords).
	recordEarlyFrom   = 4
	recordEarlyBefore = 8
	recordSleepGap    = 4 * time.Hour
	// minDaysTogether is the shortest first-to-last span worth showing.
	minDaysTogether = 30
)

// clockLabel is minutes after midnight as a 12-hour clock time, "3:47 AM".
func clockLabel(minute int) string {
	h, m := minute/60, minute%60
	suffix := "AM"
	if h >= 12 {
		suffix = "PM"
	}
	if h %= 12; h == 0 {
		h = 12
	}
	return fmt.Sprintf("%d:%02d %s", h, m, suffix)
}

// leverageHighlight is the tokens of agent work per word the person typed.
// It reads only agents whose tokens are counted locally, words and tokens
// alike, so an agent without token logs cannot drag the ratio down.
func leverageHighlight(r Report) (Highlight, bool) {
	if !tokensAvailable(r) {
		return Highlight{}, false
	}
	untracked := Untracked(r, "tokens")
	var tokens, words int64
	for agent, s := range r.Agents {
		if s.Tokens == nil || slices.Contains(untracked, agent) {
			continue
		}
		tokens += s.Tokens.Total
		words += int64(s.WordsFromMe)
	}
	if words < leverageMinWords || tokens/words < leverageMinRatio {
		return Highlight{}, false
	}
	v := tokens / words
	display := fmtCount(v, "token", "tokens")
	if v >= 1_000_000 {
		display = formatTokensHighlight(v)
	}
	return Highlight{ID: "leverage", Category: CategoryVolume, Unit: "tokens_per_word", Value: v, Display: display, Line: HighlightLines["leverage"]}, true
}

// clockHighlight is the person's latest night or earliest start, whichever
// suits them: the late night first for someone on the night side of the
// persona's time axis, the early start first otherwise.
func clockHighlight(r Report) (Highlight, bool) {
	in := r.highlightIn
	late := Highlight{ID: "latest_night", Category: CategoryTime, Unit: "clock", Value: int64(in.lateNightMinute),
		Display: clockLabel(in.lateNightMinute), Line: HighlightLines["latest_night"]}
	early := Highlight{ID: "earliest_start", Category: CategoryTime, Unit: "clock", Value: int64(in.earlyStartMinute),
		Display: clockLabel(in.earlyStartMinute), Line: HighlightLines["earliest_start"]}
	night := r.personaIn.TimedMessages == 0 || r.personaIn.isNightAxis()
	switch {
	case in.hasLateNight && (night || !in.hasEarlyStart):
		return late, true
	case in.hasEarlyStart:
		return early, true
	}
	return Highlight{}, false
}

// togetherHighlight is how many days lie between the first and the latest
// day with the agent the person has kept the longest, named in the line.
func togetherHighlight(r Report) (Highlight, bool) {
	in := r.highlightIn
	if in.togetherDays < minDaysTogether {
		return Highlight{}, false
	}
	line := HighlightLines["days_together"]
	if name := displayNames[in.togetherAgent]; name != "" {
		line = "Days you and " + name + " have teamed up."
	}
	v := int64(in.togetherDays)
	return Highlight{ID: "days_together", Category: CategoryConsistency, Unit: "days", Value: v, Display: fmtCount(v, "day", "days"), Line: line}, true
}

// recordHighlights are the personal records in preference order: leverage,
// then the latest night or earliest start, then days together.
var recordHighlights = []func(Report) (Highlight, bool){leverageHighlight, clockHighlight, togetherHighlight}

// computeHighlights selects up to 3 qualifying highlights in strict priority:
//  1. volume (total_tokens > messages > sessions > longest_back_and_forth)
//  2. agents_used (agents with Sessions >= 3 or ActiveDays >= 2; qualifies at >= 4)
//  3. models_used (distinct user models in Total.Models.ByModel with >= 3 uses; qualifies at >= 5)
//  4. days (active_days / longest_streak >= 2) only when neither agents_used nor models_used qualifies
//  5. the biggest count (busiest_day_sessions, max_concurrent_sessions or
//     agents_used_min_5, whichever is largest; see biggestCountHighlight)
//  6. time (longest_focus, then busiest_day)
//
// Two rules sit on top of that order:
//
//   - total_tokens past its threshold always leads. Below the threshold the
//     token total stays hidden, and leverage leads instead of a raw message or
//     session count when it qualifies, as a ratio flatters a light year too.
//   - The third place goes to the first personal record (see recordHighlights)
//     that qualifies and is not shown yet: it takes the place of the third pick
//     above, or joins when fewer than three were picked. The first two places
//     are never touched. A night persona with a late night on record gets that
//     ahead of leverage, as it is the record that sounds like them. Days
//     together is skipped when active_days or longest_streak is already picked.
//
// Fewer than 2 qualifying highlights hides the section (returns nil).
func computeHighlights(r Report) []Highlight {
	var picks []Highlight
	seen := map[string]bool{}
	add := func(h Highlight) {
		if len(picks) >= 3 || seen[h.ID] {
			return
		}
		seen[h.ID] = true
		picks = append(picks, h)
	}

	vol := volumeCandidates(r)
	if lev, ok := leverageHighlight(r); ok && (len(vol) == 0 || vol[0].ID != "total_tokens") {
		add(lev)
	} else if len(vol) > 0 {
		add(vol[0])
	}

	agentsOK := false
	if v := int64(countedAgentsUsed(r)); v >= minAgentsForHighlight {
		agentsOK = true
		add(Highlight{
			ID: "agents_used", Category: CategoryConsistency, Unit: "agents",
			Value: v, Display: fmtCount(v, "agent", "agents"), Line: HighlightLines["agents_used"],
		})
	}

	modelsOK := false
	if v := int64(countedModelsUsed(r)); v >= minModelsForHighlight {
		modelsOK = true
		add(Highlight{
			ID: "models_used", Category: CategoryConsistency, Unit: "models",
			Value: v, Display: fmtCount(v, "model", "models"), Line: HighlightLines["models_used"],
		})
	}

	if !agentsOK && !modelsOK {
		if h, ok := daysHighlight(r); ok {
			add(h)
		}
	}

	if h, ok := biggestCountHighlight(r); ok {
		add(h)
	}

	for _, h := range timeCandidates(r) {
		add(h)
	}

	records := recordHighlights
	if r.personaIn.TimedMessages > 0 && r.personaIn.isNightAxis() && r.highlightIn.hasLateNight {
		records = []func(Report) (Highlight, bool){clockHighlight, leverageHighlight, togetherHighlight}
	}
	// Days together next to another count of days reads as the same number
	// twice, so it yields when the picks already hold one.
	daysShown := seen["active_days"] || seen["longest_streak"]
	for _, record := range records {
		rec, ok := record(r)
		if !ok || seen[rec.ID] || rec.ID == "days_together" && daysShown {
			continue
		}
		seen[rec.ID] = true
		if len(picks) >= 3 {
			picks[2] = rec
		} else {
			picks = append(picks, rec)
		}
		break
	}

	if len(picks) >= 2 {
		return picks
	}
	if len(picks) == 1 {
		for _, c := range vol {
			if !seen[c.ID] {
				return []Highlight{picks[0], c}
			}
		}
	}
	return nil
}
