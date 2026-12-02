package wrapped

import (
	"fmt"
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

// HighlightLines maps every candidate highlight ID to its fixed flattering line.
var HighlightLines = map[string]string{
	"total_tokens":           "Tokens moved with your agents. You kept the whole crew busy.",
	"messages":               "Messages sent to your agents. You always know what to ask.",
	"sessions":               "Sessions launched this year. Ideas do not stay on the shelf for long.",
	"longest_back_and_forth": "Your deepest back-and-forth with an agent. You stick with a problem until it shines.",
	"longest_focus":          "Your longest focused stretch. Deep work looks good on you.",
	"busiest_day":            "On your busiest day. When you hit your stride, nothing slows you down.",
	"longest_streak":         "Your longest streak. Consistency looks good on you.",
	"active_days":            "Active days this year. Showing up steadily pays off.",
	"peak_concurrent_agents": "Running side by side at once. You conduct a sharp crew.",
	"agents_used":            "Different agents in your crew. You know how to put each one to work.",
}

// highlightInput holds session-derived metrics that are not stored on Stats,
// kept off the JSON output.
type highlightInput struct {
	busiestDayMessages int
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
	for _, t := range tagged {
		s := t.s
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

// volumeCandidates returns qualifying volume candidates in preference order:
// total_tokens (tokens), messages (messages), sessions (sessions),
// longest_back_and_forth (turns).
func volumeCandidates(r Report) []Highlight {
	var out []Highlight
	if tokensAvailable(r) {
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

// consistencyCandidates returns qualifying consistency candidates in preference
// order: longest_streak (days), active_days (days), peak_concurrent_agents
// (agents), agents_used (agents).
func consistencyCandidates(r Report) []Highlight {
	var out []Highlight
	if v := int64(r.highlightIn.longestStreak); v >= 2 {
		out = append(out, Highlight{
			ID: "longest_streak", Category: CategoryConsistency, Unit: "days",
			Value: v, Display: fmtCount(v, "day", "days"), Line: HighlightLines["longest_streak"],
		})
	}
	if v := int64(r.Total.ActiveDays); v >= 2 {
		out = append(out, Highlight{
			ID: "active_days", Category: CategoryConsistency, Unit: "days",
			Value: v, Display: fmtCount(v, "day", "days"), Line: HighlightLines["active_days"],
		})
	}
	if r.Overlap != nil && r.Overlap.MaxAgents >= 2 {
		v := int64(r.Overlap.MaxAgents)
		out = append(out, Highlight{
			ID: "peak_concurrent_agents", Category: CategoryConsistency, Unit: "agents",
			Value: v, Display: fmtCount(v, "agent", "agents"), Line: HighlightLines["peak_concurrent_agents"],
		})
	}
	if v := int64(len(r.Agents)); v >= 2 {
		out = append(out, Highlight{
			ID: "agents_used", Category: CategoryConsistency, Unit: "agents",
			Value: v, Display: fmtCount(v, "agent", "agents"), Line: HighlightLines["agents_used"],
		})
	}
	return out
}

// pickCategory picks the winning highlight from a category's qualifying
// candidates (already in preference order). The first candidate's unit wins by
// preference order; among all qualifying candidates sharing that unit, the
// largest raw value wins, with ties broken by preference order.
func pickCategory(candidates []Highlight) (Highlight, bool) {
	if len(candidates) == 0 {
		return Highlight{}, false
	}
	unit := candidates[0].Unit
	best := candidates[0]
	for _, c := range candidates[1:] {
		if c.Unit == unit && c.Value > best.Value {
			best = c
		}
	}
	return best, true
}

// computeHighlights selects 2 or 3 highlights across volume, time, and
// consistency (in that fixed order).
//
//   - All 3 categories have data: show 3 (one each).
//   - 2 categories have data: show 2 (one each, no fallback third).
//   - Only 1 category has data: show 2 (top pick plus the next stat in that
//     same category, never the same stat twice).
//   - Fewer than 2 qualifying stats in total: return nil so the section stays
//     hidden instead of showing a single-item row.
func computeHighlights(r Report) []Highlight {
	byCat := map[string][]Highlight{
		CategoryVolume:      volumeCandidates(r),
		CategoryTime:        timeCandidates(r),
		CategoryConsistency: consistencyCandidates(r),
	}
	var picks []Highlight
	var activeCats []string
	for _, cat := range HighlightCategories {
		if h, ok := pickCategory(byCat[cat]); ok {
			picks = append(picks, h)
			activeCats = append(activeCats, cat)
		}
	}
	if len(picks) >= 2 {
		return picks
	}
	if len(picks) == 0 {
		return nil
	}
	cat := activeCats[0]
	var rest []Highlight
	for _, c := range byCat[cat] {
		if c.ID != picks[0].ID {
			rest = append(rest, c)
		}
	}
	if second, ok := pickCategory(rest); ok {
		return []Highlight{picks[0], second}
	}
	return nil
}
