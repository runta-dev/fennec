package wrapped

import (
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Time grains for the models-over-time list. The choice is made only from
// the months that have counts: a new agent does not change this logic.
const (
	TimeGrainYear    = "year"
	TimeGrainMonth   = "month"
	TimeGrainQuarter = "quarter"
)

// NotInLocalHistory is the label for a period inside the span that has no
// surviving counts. It is never worded as "no usage".
const NotInLocalHistory = "not in local history"

// ClaudeCleanupNote is added when Claude Code's local history looks no
// longer than its default thirty-day transcript cleanup.
const ClaudeCleanupNote = "Claude Code keeps local transcripts for thirty days by default, so earlier months may be missing from its records."

// ModelPeriod is one row in the models-over-time list.
type ModelPeriod struct {
	Key     string       `json:"key"`
	Label   string       `json:"label"`
	Model   string       `json:"model,omitempty"`
	Name    string       `json:"name,omitempty"`
	Missing bool         `json:"missing,omitempty"`
	Parts   []ModelShare `json:"parts,omitempty"`
}

// shiftHeadline is one plain sentence of how the top model moved: first
// recorded period to last, or a loyal line when the top never changed.
// Missing periods are skipped, not treated as a change.
func shiftHeadline(periods []ModelPeriod) string {
	var seen []ModelPeriod
	for _, p := range periods {
		if !p.Missing && p.Model != "" {
			seen = append(seen, p)
		}
	}
	if len(seen) == 0 {
		return ""
	}
	changed := false
	for i := 1; i < len(seen); i++ {
		if seen[i].Model != seen[i-1].Model {
			changed = true
			break
		}
	}
	if !changed {
		return "You stayed loyal: " + seen[0].Name
	}
	a := strings.TrimSuffix(seen[0].Label, " so far")
	b := strings.TrimSuffix(seen[len(seen)-1].Label, " so far")
	return a + " you mostly used " + seen[0].Name + "; by " + b + " it was " + seen[len(seen)-1].Name
}

// modelTimeGrain picks the list's granularity from the months that have
// counts (YYYY-MM), independently of which agent produced them.
//
//   - four or more quarters with data: one row per quarter from the first
//     to the last, including empty quarters in between
//   - two or more months, covering at least half the first-to-last span:
//     one row per month in that span
//   - otherwise (one month, or a sparse scatter): no list, the year total
func modelTimeGrain(months []string) (grain string, keys []string) {
	months = uniqueSorted(months)
	if len(months) == 0 {
		return TimeGrainYear, nil
	}
	quarters := uniqueSorted(quarterKeys(months))
	if len(quarters) >= 4 {
		return TimeGrainQuarter, spanKeys(quarters[0], quarters[len(quarters)-1], nextQuarter)
	}
	if len(months) >= 2 {
		span := spanKeys(months[0], months[len(months)-1], nextMonth)
		if len(months)*2 >= len(span) {
			return TimeGrainMonth, span
		}
	}
	return TimeGrainYear, nil
}

// eachAgent calls fn for every agent in r, in Agents order, then any extra
// keys in sort order, so a newly collected agent is included without edits
// here.
func eachAgent(r Report, fn func(id string, s Stats)) {
	seen := map[string]bool{}
	for _, id := range Agents {
		if s, ok := r.Agents[id]; ok {
			seen[id] = true
			fn(id, s)
		}
	}
	var extra []string
	for id := range r.Agents {
		if !seen[id] {
			extra = append(extra, id)
		}
	}
	sort.Strings(extra)
	for _, id := range extra {
		fn(id, r.Agents[id])
	}
}

// combineMonthScores is YYYY-MM to model to a message-weighted share, from
// every agent that recorded models. Agents with no model field (Kimi,
// Antigravity, and any future agent that lists "models" as unavailable)
// are skipped.
func combineMonthScores(r Report) map[string]map[string]float64 {
	scores := map[string]map[string]float64{}
	eachAgent(r, func(_ string, s Stats) {
		if s.Models == nil || slices.Contains(s.Unavailable, "models") || len(s.Models.ByMonth) == 0 {
			return
		}
		weight := float64(max(s.MessagesFromMe, 1))
		for month, counts := range s.Models.ByMonth {
			var total float64
			for _, n := range counts {
				total += float64(n)
			}
			if total == 0 {
				continue
			}
			if scores[month] == nil {
				scores[month] = map[string]float64{}
			}
			for model, n := range counts {
				scores[month][model] += weight * float64(n) / total
			}
		}
	})
	return scores
}

func modelTime(r Report) (grain string, periods []ModelPeriod, claudeNote bool) {
	scores := combineMonthScores(r)
	var months []string
	for month := range scores {
		months = append(months, month)
	}
	grain, keys := modelTimeGrain(months)
	note := claudeTranscriptsLookShort(r)
	if grain == TimeGrainYear || len(keys) == 0 {
		return TimeGrainYear, nil, note
	}
	last := latestModelDate(r)
	for _, key := range keys {
		p := ModelPeriod{Key: key, Label: periodLabel(grain, key, last)}
		counts := periodScores(r, grain, key)
		if len(counts) == 0 {
			p.Missing = true
			p.Name = NotInLocalHistory
		} else {
			p.Model = topScore(counts)
			p.Name = ModelLabel(p.Model)
			p.Parts = periodShares(counts)
		}
		periods = append(periods, p)
	}
	return grain, periods, note
}

// periodScores weights each agent's model shares in the period by the
// messages they sent. A quarter sums that agent's month counts first, so a
// late burst can beat two earlier month winners.
func periodScores(r Report, grain, key string) map[string]float64 {
	scores := map[string]float64{}
	eachAgent(r, func(_ string, s Stats) {
		if s.Models == nil || slices.Contains(s.Unavailable, "models") || len(s.Models.ByMonth) == 0 {
			return
		}
		counts := map[string]int{}
		var total float64
		for month, byModel := range s.Models.ByMonth {
			if !inPeriod(grain, key, month) {
				continue
			}
			for model, n := range byModel {
				counts[model] += n
				total += float64(n)
			}
		}
		if total == 0 {
			return
		}
		weight := float64(max(s.MessagesFromMe, 1))
		for model, n := range counts {
			scores[model] += weight * float64(n) / total
		}
	})
	if len(scores) == 0 {
		return nil
	}
	return scores
}

func inPeriod(grain, key, month string) bool {
	if grain == TimeGrainMonth {
		return month == key
	}
	y, m, ok := parseMonth(month)
	return ok && quarterKey(y, m) == key
}

// topScore is the highest-scoring model; a tie goes to the name first in
// sort order. Auto is never chosen when a named model has any score.
func topScore(counts map[string]float64) string {
	named := map[string]float64{}
	for model, n := range counts {
		if n > 0 && !isAuto(model) {
			named[model] = n
		}
	}
	if len(named) == 0 {
		named = counts
	}
	best := ""
	for model, n := range named {
		if best == "" || n > named[best] || n == named[best] && model < best {
			best = model
		}
	}
	return best
}

// periodShares is each model's percent of the period's weighted total,
// largest first. Percents are numbers, never a percent sign.
func periodShares(counts map[string]float64) []ModelShare {
	var total float64
	ids := make([]string, 0, len(counts))
	for model, n := range counts {
		if n > 0 {
			total += n
			ids = append(ids, model)
		}
	}
	if total == 0 {
		return nil
	}
	sort.Slice(ids, func(i, j int) bool {
		if counts[ids[i]] != counts[ids[j]] {
			return counts[ids[i]] > counts[ids[j]]
		}
		return ids[i] < ids[j]
	})
	out := make([]ModelShare, len(ids))
	for i, model := range ids {
		out[i] = ModelShare{model, ModelLabel(model), round1(counts[model] / total * 100)}
	}
	return out
}

func claudeTranscriptsLookShort(r Report) bool {
	s, ok := r.Agents["claude"]
	if !ok || s.Models == nil || slices.Contains(s.Unavailable, "models") {
		return false
	}
	first, last := s.FirstDate, s.LastDate
	if first == "" || last == "" {
		if months := uniqueSorted(monthKeys(s.Models.ByMonth)); len(months) > 0 {
			if first == "" {
				first = months[0] + "-01"
			}
			if last == "" {
				last = monthEnd(months[len(months)-1])
			}
		}
	}
	if first == "" || last == "" {
		return false
	}
	a, err1 := time.Parse(time.DateOnly, first)
	b, err2 := time.Parse(time.DateOnly, last)
	if err1 != nil || err2 != nil {
		return false
	}
	// A short Claude window only looks truncated when another agent still
	// has earlier model records (the default thirty-day cleanup).
	if b.Sub(a) > 31*24*time.Hour {
		return false
	}
	claudeMonth := first
	if len(claudeMonth) >= 7 {
		claudeMonth = claudeMonth[:7]
	}
	earliest := earliestModelMonth(r)
	return earliest != "" && earliest < claudeMonth
}

func earliestModelMonth(r Report) string {
	first := ""
	eachAgent(r, func(id string, s Stats) {
		if id == "claude" || s.Models == nil || len(s.Models.ByMonth) == 0 {
			return
		}
		for month := range s.Models.ByMonth {
			if first == "" || month < first {
				first = month
			}
		}
	})
	return first
}

func latestModelDate(r Report) string {
	last := ""
	eachAgent(r, func(_ string, s Stats) {
		if s.Models == nil || slices.Contains(s.Unavailable, "models") {
			return
		}
		if s.LastDate != "" && s.LastDate > last {
			last = s.LastDate
		}
	})
	if last == "" {
		last = r.Total.LastDate
	}
	return last
}

func periodLabel(grain, key, lastDate string) string {
	label, begin, end := "", "", ""
	switch grain {
	case TimeGrainMonth:
		t, err := time.Parse("2006-01", key)
		if err != nil {
			return key
		}
		label = t.Format("Jan")
		begin = t.Format(time.DateOnly)
		end = t.AddDate(0, 1, 0).Format(time.DateOnly)
	case TimeGrainQuarter:
		year, q, ok := parseQuarter(key)
		if !ok {
			return key
		}
		start := time.Date(year, time.Month((q-1)*3+1), 1, 0, 0, 0, 0, time.UTC)
		label = start.Format("Jan") + "–" + start.AddDate(0, 2, 0).Format("Jan")
		begin = start.Format(time.DateOnly)
		end = start.AddDate(0, 3, 0).Format(time.DateOnly)
	default:
		return key
	}
	// Only the period that still has room after the last recorded day is
	// "so far"; earlier complete periods stay plain.
	if lastDate != "" && lastDate >= begin && lastDate < end {
		label += " so far"
	}
	return label
}

func uniqueSorted(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := append([]string{}, in...)
	sort.Strings(out)
	w := 1
	for i := 1; i < len(out); i++ {
		if out[i] != out[w-1] {
			out[w] = out[i]
			w++
		}
	}
	return out[:w]
}

func monthKeys(by map[string]map[string]int) []string {
	var keys []string
	for k := range by {
		keys = append(keys, k)
	}
	return keys
}

func quarterKeys(months []string) []string {
	var keys []string
	for _, m := range months {
		y, mo, ok := parseMonth(m)
		if ok {
			keys = append(keys, quarterKey(y, mo))
		}
	}
	return keys
}

func spanKeys(first, last string, next func(string) (string, bool)) []string {
	var keys []string
	for k := first; ; {
		keys = append(keys, k)
		if k == last {
			return keys
		}
		n, ok := next(k)
		if !ok || n > last {
			return keys
		}
		k = n
	}
}

func parseMonth(s string) (year, month int, ok bool) {
	t, err := time.Parse("2006-01", s)
	if err != nil {
		return 0, 0, false
	}
	return t.Year(), int(t.Month()), true
}

func monthKey(year, month int) string {
	return strconv.Itoa(year) + "-" + pad2(month)
}

func nextMonth(s string) (string, bool) {
	y, m, ok := parseMonth(s)
	if !ok {
		return "", false
	}
	m++
	if m == 13 {
		y, m = y+1, 1
	}
	return monthKey(y, m), true
}

func quarterKey(year, month int) string {
	return strconv.Itoa(year) + "-Q" + strconv.Itoa((month-1)/3+1)
}

func parseQuarter(s string) (year, q int, ok bool) {
	y, rest, found := strings.Cut(s, "-Q")
	if !found {
		return 0, 0, false
	}
	year, err1 := strconv.Atoi(y)
	q, err2 := strconv.Atoi(rest)
	return year, q, err1 == nil && err2 == nil && q >= 1 && q <= 4
}

func nextQuarter(s string) (string, bool) {
	y, q, ok := parseQuarter(s)
	if !ok {
		return "", false
	}
	q++
	if q == 5 {
		y, q = y+1, 1
	}
	return strconv.Itoa(y) + "-Q" + strconv.Itoa(q), true
}

func monthEnd(yyyyMm string) string {
	t, err := time.Parse("2006-01", yyyyMm)
	if err != nil {
		return ""
	}
	return t.AddDate(0, 1, -1).Format(time.DateOnly)
}

func pad2(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}
