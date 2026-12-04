package wrapped

import (
	"math"
	"slices"
	"sort"
	"time"
)

// tokenEvent is one deduplicated usage record: a Claude or Pi reply, or the
// increase between two Codex token_count events. The same records make up
// the token total, so a spread built from them adds up to it.
type tokenEvent struct {
	ms int64
	t  Tokens
}

// TopSessions is how many of the biggest sessions TokenSpread sums.
const TopSessions = 10

// Night for tokens is the persona's night window (see IsNightHour): 19:00 up
// to but not including 06:00 local time; 06:00 is day and 19:00 is night.
const (
	NightStarts = NightFrom
	NightEnds   = NightTo
)

func isNight(ms int64, loc *time.Location) bool {
	return IsNightHour(time.UnixMilli(ms).In(loc).Hour())
}

// DayNight splits tokens by the local hour of each token event.
type DayNight struct {
	Total        int64   `json:"total_tokens"`
	Day          int64   `json:"day_tokens"`
	Night        int64   `json:"night_tokens"`
	NightPercent float64 `json:"night_percent"`
}

func (d *DayNight) add(n int64, night bool) {
	d.Total += n
	if night {
		d.Night += n
	} else {
		d.Day += n
	}
}

func (d *DayNight) finish() { d.NightPercent = percent(d.Night, d.Total) }

// Spread is where one way of counting tokens went: how much the biggest
// sessions took, and day against night overall, per agent and per month.
type Spread struct {
	DayNight
	Sessions        int                 `json:"sessions_with_tokens"`
	Top1Tokens      int64               `json:"top1_session_tokens"`
	Top1Percent     float64             `json:"top1_session_percent"`
	Top10Tokens     int64               `json:"top10_sessions_tokens"`
	Top10Percent    float64             `json:"top10_sessions_percent"`
	ByAgent         map[string]DayNight `json:"by_agent"`
	ByMonth         map[string]DayNight `json:"by_month"`
	TopSessionAgent string              `json:"top1_session_agent"`
}

// TokenSpread holds the spread counted with cache (the headline's way:
// every token the models handled) and without cache (fresh input plus
// output only), so either can be shown. Sessions are never identified.
type TokenSpread struct {
	Agents       []string `json:"agents"`
	WithCache    Spread   `json:"with_cache"`
	WithoutCache Spread   `json:"without_cache"`
}

// percent is part of whole in percent, rounded to one decimal.
func percent(part, whole int64) float64 {
	if whole == 0 {
		return 0
	}
	return math.Round(float64(part)*1000/float64(whole)) / 10
}

func spreadOf(all []taggedSession, loc *time.Location, count func(Tokens) int64) Spread {
	sp := Spread{ByAgent: map[string]DayNight{}, ByMonth: map[string]DayNight{}}
	type sized struct {
		agent string
		n     int64
	}
	var sizes []sized
	for _, t := range all {
		var n int64
		for _, e := range t.s.tokens {
			c := count(e.t)
			if c == 0 {
				continue
			}
			night := isNight(e.ms, loc)
			n += c
			sp.add(c, night)
			a := sp.ByAgent[t.agent]
			a.add(c, night)
			sp.ByAgent[t.agent] = a
			month := time.UnixMilli(e.ms).In(loc).Format("2006-01")
			m := sp.ByMonth[month]
			m.add(c, night)
			sp.ByMonth[month] = m
		}
		if n > 0 {
			sizes = append(sizes, sized{t.agent, n})
		}
	}
	// Biggest first; equal sizes keep collection order, which is stable.
	sort.SliceStable(sizes, func(i, j int) bool { return sizes[i].n > sizes[j].n })
	sp.Sessions = len(sizes)
	for i, s := range sizes {
		if i == 0 {
			sp.Top1Tokens, sp.TopSessionAgent = s.n, s.agent
		}
		if i < TopSessions {
			sp.Top10Tokens += s.n
		}
	}
	sp.finish()
	sp.Top1Percent = percent(sp.Top1Tokens, sp.Total)
	sp.Top10Percent = percent(sp.Top10Tokens, sp.Total)
	for k, v := range sp.ByAgent {
		v.finish()
		sp.ByAgent[k] = v
	}
	for k, v := range sp.ByMonth {
		v.finish()
		sp.ByMonth[k] = v
	}
	return sp
}

// computeTokenSpread is nil when no session carries timestamped tokens.
func computeTokenSpread(all []taggedSession, loc *time.Location) *TokenSpread {
	var agents []string
	for _, t := range all {
		if len(t.s.tokens) > 0 && !slices.Contains(agents, t.agent) {
			agents = append(agents, t.agent)
		}
	}
	if len(agents) == 0 {
		return nil
	}
	return &TokenSpread{
		Agents:       agents,
		WithCache:    spreadOf(all, loc, func(t Tokens) int64 { return t.Total }),
		WithoutCache: spreadOf(all, loc, func(t Tokens) int64 { return t.Input + t.Output }),
	}
}

// TrendThreshold is the change in median words per message, in percent of
// the first active month's median, beyond which the trend is "longer" or
// "shorter"; within it the trend is "flat".
const TrendThreshold = 20

// Month is one calendar month of the year in local time. A session belongs
// to the month of its first timestamped record; a message to the month it
// was sent (Grok records no message times, so its messages take the
// session's start); tokens to the month of each token event.
type Month struct {
	Sessions      int            `json:"sessions"`
	Messages      int            `json:"messages_from_me"`
	Tokens        int64          `json:"tokens"`
	MedianWords   int            `json:"median_words_per_message"`
	MeanWords     float64        `json:"mean_words_per_message"`
	AgentSessions map[string]int `json:"agent_sessions"`
	TopAgent      string         `json:"top_agent"`
	TopModel      string         `json:"top_model,omitempty"`
}

// Peak is the biggest month by one metric and its share of the year.
type Peak struct {
	Month   string  `json:"month"`
	Value   int64   `json:"value"`
	Percent float64 `json:"percent_of_year"`
}

// Biggest names each metric's peak month. Lead is the metric whose peak
// takes the largest share of its year (ties: sessions, messages, tokens),
// and Month is that peak's month.
type Biggest struct {
	Sessions Peak   `json:"by_sessions"`
	Messages Peak   `json:"by_messages"`
	Tokens   *Peak  `json:"by_tokens,omitempty"`
	Lead     string `json:"lead_metric"`
	Month    string `json:"month"`
}

// Switch is a change in the month's top agent from one active month to
// the next.
type Switch struct {
	Month string `json:"month"`
	From  string `json:"from"`
	To    string `json:"to"`
}

// Trend compares median words per message between the first and the last
// month with messages; see TrendThreshold.
type Trend struct {
	FirstMonth    string  `json:"first_month"`
	LastMonth     string  `json:"last_month"`
	FirstMedian   int     `json:"first_median_words"`
	LastMedian    int     `json:"last_median_words"`
	ChangePercent float64 `json:"change_percent"`
	Threshold     int     `json:"threshold_percent"`
	Direction     string  `json:"direction"`
}

// Story is the year month by month.
type Story struct {
	FirstMonth   string            `json:"first_active_month"`
	Months       map[string]Month  `json:"months"`
	Biggest      Biggest           `json:"biggest_month"`
	Switches     []Switch          `json:"agent_switches"`
	FirstSeen    map[string]string `json:"agent_first_month"`
	MessageTrend Trend             `json:"message_length_trend"`
}

// trendOf labels the change from first to last median.
func trendOf(first, last int) (float64, string) {
	var change float64
	if first == 0 {
		if last > 0 {
			change = 100
		}
	} else {
		change = math.Round(float64(last-first)*1000/float64(first)) / 10
	}
	switch {
	case change > TrendThreshold:
		return change, "longer"
	case change < -TrendThreshold:
		return change, "shorter"
	}
	return change, "flat"
}

// peak picks the month with the largest value; ties go to the earlier month.
func peak(months []string, value func(string) int64) Peak {
	var p Peak
	var sum int64
	for _, m := range months {
		v := value(m)
		sum += v
		if p.Month == "" || v > p.Value {
			p = Peak{Month: m, Value: v}
		}
	}
	p.Percent = percent(p.Value, sum)
	return p
}

// topAgent is the agent with the most sessions in the month; ties go to
// more messages, then to the order of Agents.
func topAgent(sessions, messages map[string]int) string {
	best := ""
	for _, a := range Agents {
		if sessions[a] == 0 {
			continue
		}
		if best == "" || sessions[a] > sessions[best] || sessions[a] == sessions[best] && messages[a] > messages[best] {
			best = a
		}
	}
	return best
}

func computeStory(all []taggedSession, models *ModelStats, loc *time.Location) *Story {
	monthOf := func(ms int64) string { return time.UnixMilli(ms).In(loc).Format("2006-01") }
	months := map[string]*Month{}
	agentMsgs := map[string]map[string]int{}
	words := map[string][]int64{}
	get := func(m string) *Month {
		if months[m] == nil {
			months[m] = &Month{AgentSessions: map[string]int{}}
			agentMsgs[m] = map[string]int{}
		}
		return months[m]
	}
	firstSeen := map[string]string{}
	for _, t := range all {
		if len(t.s.times) == 0 {
			continue
		}
		start := slices.Min(t.s.times)
		m := monthOf(start)
		get(m).Sessions++
		months[m].AgentSessions[t.agent]++
		if f, ok := firstSeen[t.agent]; !ok || m < f {
			firstSeen[t.agent] = m
		}
		for i, w := range t.s.userWords {
			at := start
			if i < len(t.s.userTimes) {
				at = t.s.userTimes[i]
			}
			um := monthOf(at)
			get(um).Messages++
			agentMsgs[um][t.agent]++
			words[um] = append(words[um], int64(w))
		}
		for _, e := range t.s.tokens {
			get(monthOf(e.ms)).Tokens += e.t.Total
		}
	}
	if len(months) == 0 {
		return nil
	}
	keys := make([]string, 0, len(months))
	for m := range months {
		keys = append(keys, m)
	}
	sort.Strings(keys)
	st := &Story{Months: map[string]Month{}, FirstSeen: firstSeen}
	var active []string
	for _, m := range keys {
		mo := months[m]
		if mo.Sessions > 0 || mo.Messages > 0 {
			active = append(active, m)
		}
		if w := words[m]; len(w) > 0 {
			mo.MedianWords = int(median(w))
			var sum int64
			for _, n := range w {
				sum += n
			}
			mo.MeanWords = math.Round(float64(sum)*10/float64(len(w))) / 10
		}
		mo.TopAgent = topAgent(mo.AgentSessions, agentMsgs[m])
		if models != nil {
			mo.TopModel = models.TopByMonth[m]
		}
		st.Months[m] = *mo
	}
	if len(active) == 0 {
		return nil
	}
	st.FirstMonth = active[0]
	prev := ""
	for _, m := range active {
		a := months[m].TopAgent
		if a == "" {
			continue
		}
		if prev != "" && a != prev {
			st.Switches = append(st.Switches, Switch{m, prev, a})
		}
		prev = a
	}
	b := Biggest{
		Sessions: peak(active, func(m string) int64 { return int64(months[m].Sessions) }),
		Messages: peak(active, func(m string) int64 { return int64(months[m].Messages) }),
		Lead:     "sessions",
	}
	b.Month = b.Sessions.Month
	if b.Messages.Percent > b.Sessions.Percent {
		b.Lead, b.Month = "messages", b.Messages.Month
	}
	if tp := peak(active, func(m string) int64 { return months[m].Tokens }); tp.Value > 0 {
		b.Tokens = &tp
		if tp.Percent > max(b.Sessions.Percent, b.Messages.Percent) {
			b.Lead, b.Month = "tokens", tp.Month
		}
	}
	st.Biggest = b
	var withMsgs []string
	for _, m := range active {
		if months[m].Messages > 0 {
			withMsgs = append(withMsgs, m)
		}
	}
	tr := Trend{Threshold: TrendThreshold, Direction: "flat"}
	if len(withMsgs) > 0 {
		f, l := withMsgs[0], withMsgs[len(withMsgs)-1]
		tr.FirstMonth, tr.LastMonth = f, l
		tr.FirstMedian, tr.LastMedian = months[f].MedianWords, months[l].MedianWords
		if f != l {
			tr.ChangePercent, tr.Direction = trendOf(tr.FirstMedian, tr.LastMedian)
		}
	}
	st.MessageTrend = tr
	return st
}
