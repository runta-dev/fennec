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
	for _, t := range tagged {
		s := t.s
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
	var in highlightInput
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

// anyAgentNilOrZeroTokens is true when some agent has nil or zero Tokens.
// Production already appends "tokens" to Unavailable in that case; this
// catches hand-built fixtures that omit the mark.
func anyAgentNilOrZeroTokens(r Report) bool {
	lacks := false
	eachAgent(r, func(_ string, s Stats) {
		if s.Tokens == nil || s.Tokens.Total <= 0 {
			lacks = true
		}
	})
	return lacks
}

// volumeCandidates returns qualifying volume candidates in preference order:
// total_tokens (tokens), messages (messages), sessions (sessions),
// longest_back_and_forth (turns).
// total_tokens only when every agent has token data:
// tokensAvailable(r) && len(Untracked(r, "tokens")) == 0 (plus nil/zero Tokens).
func volumeCandidates(r Report) []Highlight {
	var out []Highlight
	if tokensAvailable(r) && len(Untracked(r, "tokens")) == 0 && !anyAgentNilOrZeroTokens(r) {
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

// computeHighlights selects up to 3 qualifying highlights in strict priority:
//  1. volume (total_tokens > messages > sessions > longest_back_and_forth)
//  2. agents_used (agents with Sessions >= 3 or ActiveDays >= 2; qualifies at >= 4)
//  3. models_used (distinct user models in Total.Models.ByModel with >= 3 uses; qualifies at >= 5)
//  4. days (active_days / longest_streak >= 2) only when neither agents_used nor models_used qualifies
//  5. the biggest count (busiest_day_sessions, max_concurrent_sessions or
//     agents_used_min_5, whichever is largest; see biggestCountHighlight)
//  6. time (longest_focus, then busiest_day)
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
	if len(vol) > 0 {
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

	if len(picks) >= 2 {
		return picks
	}
	if len(picks) == 1 && len(vol) > 1 {
		for _, c := range vol[1:] {
			if !seen[c.ID] {
				return []Highlight{picks[0], c}
			}
		}
	}
	return nil
}
