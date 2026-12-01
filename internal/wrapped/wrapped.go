// Package wrapped builds "fen wrapped": a local, numbers-only year in review
// of the person's own coding-agent use. It reads the agents' local logs and
// never the network. The output holds counts, dates, hour/weekday/month
// labels, model names, agent and persona enums, and fixed card copy; never
// message text, paths, repository names, session IDs or other identifiers.
//
// Agents without local data are omitted from "agents" and from the cards.
// Every result is deterministic: the same logs and year give the same bytes.
package wrapped

import (
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// Agents is the stable order used for output and for every tie-break.
var Agents = []string{"claude", "codex", "cursor", "grok", "pi", "kimi", "agy"}

// FocusGap is the longest pause that keeps a stretch of activity going.
const FocusGap = 30 * time.Minute

var weekdays = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}

// Options selects the year and the time zone that dates and hours use.
type Options struct {
	Year     int
	Location *time.Location
}

// Tokens is token use as the agent's own logs recorded it. Input is fresh
// input only: cache reads and cache writes are kept apart, so Total is
// Input + Output + CacheRead + CacheWrite, every token the models handled.
type Tokens struct {
	Input      int64 `json:"input_tokens"`
	Output     int64 `json:"output_tokens"`
	CacheRead  int64 `json:"cache_read_tokens"`
	CacheWrite int64 `json:"cache_write_tokens"`
	Total      int64 `json:"total_tokens"`
}

func (t *Tokens) add(o Tokens) {
	t.Input += o.Input
	t.Output += o.Output
	t.CacheRead += o.CacheRead
	t.CacheWrite += o.CacheWrite
	t.Total += o.Total
}

// sumTokens adds up every model's tokens; nil when none were recorded.
func sumTokens(byModel map[string]Tokens) *Tokens {
	if len(byModel) == 0 {
		return nil
	}
	var sum Tokens
	for _, t := range byModel {
		sum.add(t)
	}
	return &sum
}

// Stats is one agent's year, or every agent's combined.
type Stats struct {
	Sessions            int     `json:"sessions"`
	ActiveDays          int     `json:"active_days"`
	MessagesFromMe      int     `json:"messages_from_me"`
	WordsFromMe         int     `json:"words_from_me"`
	Events              int     `json:"timestamped_events"`
	BusiestHour         int     `json:"busiest_hour_local"`
	BusiestWeekday      string  `json:"busiest_weekday"`
	BusiestMonth        string  `json:"busiest_month"`
	HourHistogram       [24]int `json:"hour_histogram"`
	LongestFocusMinutes int     `json:"longest_focus_active_minutes"`
	TotalRunMinutes     int     `json:"total_run_minutes"`
	LongestBackAndForth int     `json:"longest_back_and_forth"`
	FirstDate           string  `json:"first_date"`
	LastDate            string  `json:"last_date"`
	// Tokens is the sum of TokensByModel. Agents whose local logs record no
	// token counts have none and list "tokens" in Unavailable; tokens are
	// never estimated from words.
	Tokens        *Tokens           `json:"tokens,omitempty"`
	TokensByModel map[string]Tokens `json:"tokens_by_model,omitempty"`
	// Unavailable names fields this agent's local data cannot supply.
	Unavailable []string `json:"unavailable,omitempty"`
	weekday     [7]int
}

// Report is the whole "fen wrapped" output.
type Report struct {
	Year    int              `json:"year"`
	Agents  map[string]Stats `json:"agents"`
	Total   Stats            `json:"total"`
	Persona PersonaResult    `json:"persona"`
	Cards   []Card           `json:"cards"`
	// AgentVotes is set only by --ask-agents; its latencies vary per run.
	AgentVotes []AgentVote `json:"agent_votes,omitempty"`
	// Pasted is set only by --agent-line.
	Pasted []PastedLine `json:"pasted_lines,omitempty"`
}

// session is one conversation's activity inside the year. Times are Unix
// milliseconds of every timestamped record; user, words and replies count the
// person's messages and the agent's text replies.
type session struct {
	times                []int64
	user, words, replies int
}

type agentData struct {
	sessions    []session
	tokens      map[string]Tokens
	unavailable []string
}

func (a *agentData) addTokens(model string, t Tokens) {
	if t == (Tokens{}) {
		return
	}
	if a.tokens == nil {
		a.tokens = map[string]Tokens{}
	}
	model = modelName(model)
	sum := a.tokens[model]
	sum.add(t)
	a.tokens[model] = sum
}

var modelPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// modelName keeps model IDs that look like model IDs; anything else, which
// could carry a path or a name, becomes "other".
func modelName(model string) string {
	model = strings.ToLower(strings.TrimSpace(model))
	if model == "" {
		return "unknown"
	}
	if !modelPattern.MatchString(model) {
		return "other"
	}
	return model
}

func words(text string) int { return len(strings.Fields(text)) }

// Collect reads every agent's local logs under home for the year.
func Collect(home string, opt Options) Report {
	if opt.Location == nil {
		opt.Location = time.Local
	}
	inYear := func(ms int64) bool { return ms > 0 && time.UnixMilli(ms).In(opt.Location).Year() == opt.Year }
	sources := map[string]func(string, func(int64) bool) agentData{
		"claude": collectClaude, "codex": collectCodex, "cursor": collectCursor, "grok": collectGrok,
		"pi": collectPi, "kimi": collectKimi, "agy": collectAgy,
	}
	report := Report{Year: opt.Year, Agents: map[string]Stats{}}
	var all agentData
	for _, agent := range Agents {
		data := sources[agent](home, inYear)
		stats := summarize(data.sessions, opt.Location)
		if stats.Events == 0 && stats.MessagesFromMe == 0 {
			continue
		}
		stats.TokensByModel = data.tokens
		stats.Tokens = sumTokens(data.tokens)
		stats.Unavailable = data.unavailable
		if stats.Tokens == nil && !slices.Contains(stats.Unavailable, "tokens") {
			stats.Unavailable = append(slices.Clone(stats.Unavailable), "tokens")
		}
		report.Agents[agent] = stats
		all.sessions = append(all.sessions, data.sessions...)
		for model, t := range data.tokens {
			all.addTokens(model, t)
		}
	}
	report.Total = summarize(all.sessions, opt.Location)
	report.Total.TokensByModel = all.tokens
	report.Total.Tokens = sumTokens(all.tokens)
	report.Persona = Choose(nil, PersonaInputFrom(report))
	report.Cards = buildCards(report)
	return report
}

// summarize turns sessions into Stats. Ties go to the earliest slot: hour 0
// before 23, Sunday before Saturday, January before December.
func summarize(sessions []session, loc *time.Location) Stats {
	var s Stats
	var months [12]int
	days := map[string]bool{}
	var times []int64
	for _, ses := range sessions {
		if len(ses.times) == 0 && ses.user == 0 {
			continue
		}
		s.Sessions++
		s.MessagesFromMe += ses.user
		s.WordsFromMe += ses.words
		s.LongestBackAndForth = max(s.LongestBackAndForth, ses.user+ses.replies)
		for _, ms := range ses.times {
			t := time.UnixMilli(ms).In(loc)
			s.HourHistogram[t.Hour()]++
			s.weekday[t.Weekday()]++
			months[t.Month()-1]++
			days[t.Format(time.DateOnly)] = true
			times = append(times, ms)
		}
	}
	s.Events = len(times)
	s.ActiveDays = len(days)
	if s.Events == 0 {
		return s
	}
	s.BusiestHour = argmax(s.HourHistogram[:])
	s.BusiestWeekday = weekdays[argmax(s.weekday[:])]
	s.BusiestMonth = time.Month(argmax(months[:]) + 1).String()
	sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
	s.FirstDate = time.UnixMilli(times[0]).In(loc).Format(time.DateOnly)
	s.LastDate = time.UnixMilli(times[len(times)-1]).In(loc).Format(time.DateOnly)
	start := times[0]
	var longest, total int64
	for i := 1; i <= len(times); i++ {
		if i == len(times) || times[i]-times[i-1] > FocusGap.Milliseconds() {
			stretch := times[i-1] - start
			longest = max(longest, stretch)
			total += stretch
			if i < len(times) {
				start = times[i]
			}
		}
	}
	s.LongestFocusMinutes = int(longest / time.Minute.Milliseconds())
	s.TotalRunMinutes = int(total / time.Minute.Milliseconds())
	return s
}

func argmax(counts []int) int {
	best := 0
	for i, c := range counts {
		if c > counts[best] {
			best = i
		}
	}
	return best
}

// hours is total_run_minutes in hours, rounded to two decimals.
func hours(minutes int) float64 { return math.Round(float64(minutes)/60*100) / 100 }

// Encode renders the report as indented JSON. encoding/json sorts map keys,
// so equal reports give equal bytes.
func Encode(r Report) ([]byte, error) {
	data, err := json.MarshalIndent(r, "", "  ")
	return append(data, '\n'), err
}
