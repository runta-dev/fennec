// Package diagnose turns the local agent-log metadata that fen wrapped
// reads into one onboarding diagnosis: the biggest pain in how the person
// runs agents today, the evidence for it in real counts, and one concrete
// project to hand to Fennec. It reads counts, record times and folder
// hashes only (never message text or paths) and calls no network service
// or agent CLI; the hand-off is a proposal the person runs themselves.
package diagnose

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"fennec/internal/wrapped"
)

// Pain IDs.
const (
	PainStalled     = "stalled_project"
	PainOffline     = "offline_stops"
	PainSerial      = "serial_work"
	PainBabysitting = "babysitting"
	PainReexplain   = "reexplaining"
)

// painOrder breaks score ties, and is the order pains are listed when
// none has enough data.
var painOrder = []string{PainStalled, PainOffline, PainSerial, PainBabysitting, PainReexplain}

// Scoring. Each pain's score is its measured value divided by a pain
// threshold, so 1.00 means "at the level we call a real pain", capped at
// MaxScore. Thresholds are deliberately simple and documented here and in
// the JSON output; they are a starting point to tune, not a fit to data.
//
//   - stalled_project: for each folder with at least two sessions on at
//     least two days, the geometric mean of span/StalledSpanDays and
//     sessions/StalledSessions; the worst folder counts.
//   - offline_stops: of the sessions whose last record was followed by
//     OfflineGap of no record from any agent (and some later record, so the
//     newest session never counts), the share that stopped mid-turn (fen
//     wrapped's unfinished: the last record is the person's message or a
//     tool call with no reply after it), over OfflineShare. Ending before a
//     quiet night is normal; ending mid-turn before one is the pain.
//   - serial_work: the share of active time (session windows split at
//     wrapped.FocusGap) with exactly one session active, over SerialShare.
//   - babysitting: turns whose next message came within wrapped.QuickReturn
//     of the agent finishing, divided by measured turns, over BabysitShare.
//   - reexplaining: sessions continuing a folder that had an earlier
//     session whose first message is at least wrapped.LongOpeningFactor
//     times the median message and at least wrapped.LongOpeningWords words,
//     divided by such continuations, over ReexplainShare.
//
// A pain without its minimum data (Min* below) scores 0 and is marked not
// eligible; it is never the top pain.
const (
	StalledSpanDays = 30
	StalledSessions = 6
	OfflineShare    = 0.20
	SerialShare     = 0.80
	BabysitShare    = 0.50
	ReexplainShare  = 0.20
	MaxScore        = 3.0

	MinBabysitTurns     = 20
	MinSerialMinutes    = 600
	MinOfflineStops     = 3
	MinContinuations    = 5
	MinContinuationLong = 3

	// OfflineGap is the silence after a session's end that counts as the
	// person going offline.
	OfflineGap = wrapped.OfflineGap
	// MinAgents and MaxAgents bound the suggested number of agents: one more
	// than the most sessions ever active at once in that folder.
	MinAgents = 2
	MaxAgents = 4
	// HashLength is how many hex characters of a folder hash are shown.
	HashLength = 8
)

// Scoring is the scoring rules as text, written into the JSON output.
var Scoring = []string{
	fmt.Sprintf("score = measured value / pain threshold, capped at %.0f; 1.00 is at the threshold", MaxScore),
	fmt.Sprintf("%s: worst folder, geometric mean of span/%d days and sessions/%d; needs 2+ sessions on 2+ days", PainStalled, StalledSpanDays, StalledSessions),
	fmt.Sprintf("%s: share of sessions ending before %dh of no agent activity that stopped mid-turn / %.0f%%; needs %d+ mid-turn stops", PainOffline, int(OfflineGap/time.Hour), OfflineShare*100, MinOfflineStops),
	fmt.Sprintf("%s: share of active time with one session active / %.0f%%; needs %d+ active minutes", PainSerial, SerialShare*100, MinSerialMinutes),
	fmt.Sprintf("%s: share of turns answered within %d minutes of the agent finishing / %.0f%%; needs %d+ turns", PainBabysitting, int(wrapped.QuickReturn/time.Minute), BabysitShare*100, MinBabysitTurns),
	fmt.Sprintf("%s: share of folder continuations opening with %dx the median message and %d+ words / %.0f%%; needs %d+ continuations and %d+ long openings", PainReexplain, wrapped.LongOpeningFactor, wrapped.LongOpeningWords, ReexplainShare*100, MinContinuations, MinContinuationLong),
	fmt.Sprintf("ties go to the order %s", strings.Join(painOrder, ", ")),
}

// Options configures a diagnosis.
type Options struct {
	Location *time.Location
	// ShowNames shows the folder's base name next to its hash. Off by
	// default; the full path is never shown.
	ShowNames bool
}

// Pain is one ranked pain.
type Pain struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Score    float64 `json:"score"`
	Eligible bool    `json:"eligible"`
	// Project is the short folder hash the pain points at, if any.
	Project     string         `json:"project,omitempty"`
	ProjectName string         `json:"project_name,omitempty"`
	Evidence    string         `json:"evidence"`
	Counts      map[string]int `json:"counts"`
}

// Recommendation is the one proposed hand-off.
type Recommendation struct {
	Pain        string   `json:"pain"`
	Project     string   `json:"project"`
	ProjectName string   `json:"project_name,omitempty"`
	Agent       string   `json:"agent"`
	Agents      int      `json:"agents"`
	Why         string   `json:"why"`
	Steps       []string `json:"steps"`
}

// Result is the whole diagnosis.
type Result struct {
	Sessions       int             `json:"sessions_read"`
	Agents         map[string]int  `json:"sessions_by_agent"`
	Top            *Pain           `json:"top,omitempty"`
	Pains          []Pain          `json:"pains"`
	Recommendation *Recommendation `json:"recommendation,omitempty"`
	Scoring        []string        `json:"scoring"`
}

var titles = map[string]string{
	PainStalled:     "A project that keeps stalling",
	PainOffline:     "Work stops when your Mac does",
	PainSerial:      "One session at a time",
	PainBabysitting: "Watching the agent work",
	PainReexplain:   "Re-explaining context",
}

var agentNames = map[string]string{
	"claude": "Claude Code", "codex": "Codex", "cursor": "Cursor CLI", "grok": "Grok Build",
	"pi": "Pi", "kimi": "Kimi Code", "agy": "Antigravity CLI",
}

type project struct {
	key, name   string
	sessions    int
	days        map[int]bool
	first, last int64
	agents      map[string]int
	quick       int
	offline     int
	contLong    int
	solo        int64
	peak        int
}

type timed struct {
	m          wrapped.SessionMeta
	start, end int64
}

func short(key string) string {
	if len(key) > HashLength {
		return key[:HashLength]
	}
	return key
}

func score(v float64) float64 {
	return math.Round(min(MaxScore, max(0, v))*100) / 100
}

func ratio(n, d int) float64 {
	if d == 0 {
		return 0
	}
	return float64(n) / float64(d)
}

func pct(n, d int) int {
	if d == 0 {
		return 0
	}
	return (n*100 + d/2) / d
}

// num writes n with thousands separators.
func num(n int) string {
	s := fmt.Sprint(n)
	if n < 0 {
		return "-" + num(-n)
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// Diagnose ranks the pains in sessions and proposes one hand-off.
func Diagnose(sessions []wrapped.SessionMeta, opt Options) Result {
	loc := opt.Location
	if loc == nil {
		loc = time.Local
	}
	dayNum := func(ms int64) int {
		t := time.UnixMilli(ms).In(loc)
		return int(time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).Unix() / 86400)
	}
	res := Result{Sessions: len(sessions), Agents: map[string]int{}, Scoring: Scoring}

	var order []timed
	projects := map[string]*project{}
	get := func(m wrapped.SessionMeta) *project {
		if m.Project == "" {
			return nil
		}
		p := projects[m.Project]
		if p == nil {
			p = &project{key: m.Project, days: map[int]bool{}, agents: map[string]int{}, first: math.MaxInt64}
			projects[m.Project] = p
		}
		if p.name == "" {
			p.name = m.FolderName
		}
		return p
	}
	var allTimes []int64
	turns, quick := 0, 0
	for _, m := range sessions {
		res.Agents[m.Agent]++
		turns += m.Turns
		quick += m.QuickReturns
		p := get(m)
		if p != nil {
			p.sessions++
			p.agents[m.Agent]++
			p.quick += m.QuickReturns
		}
		if len(m.Times) == 0 {
			continue
		}
		start, end := slices.Min(m.Times), slices.Max(m.Times)
		order = append(order, timed{m, start, end})
		allTimes = append(allTimes, m.Times...)
		if p != nil {
			p.first, p.last = min(p.first, start), max(p.last, end)
			for _, ms := range m.Times {
				p.days[dayNum(ms)] = true
			}
		}
	}
	slices.Sort(allTimes)
	sort.SliceStable(order, func(i, j int) bool {
		a, b := order[i], order[j]
		return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(a.m.Agent, b.m.Agent), cmp.Compare(a.m.Project, b.m.Project), cmp.Compare(a.end, b.end)) < 0
	})
	// worst picks the folder with the highest value, ties to the lower hash.
	worst := func(value func(*project) int64) *project {
		var best *project
		for _, p := range projects {
			if value(p) <= 0 {
				continue
			}
			if best == nil || value(p) > value(best) || value(p) == value(best) && p.key < best.key {
				best = p
			}
		}
		return best
	}
	label := func(p *project) string {
		if p == nil {
			return ""
		}
		if opt.ShowNames && p.name != "" {
			return fmt.Sprintf("%s (%s)", p.name, short(p.key))
		}
		return short(p.key)
	}
	pains := map[string]*Pain{}
	newPain := func(id string) *Pain {
		p := &Pain{ID: id, Title: titles[id], Counts: map[string]int{}}
		pains[id] = p
		return p
	}
	point := func(pain *Pain, p *project) {
		if p == nil {
			return
		}
		pain.Project = short(p.key)
		if opt.ShowNames {
			pain.ProjectName = p.name
		}
	}

	// Stalled project.
	{
		pain := newPain(PainStalled)
		stalledScore := func(p *project) float64 {
			if p.sessions < 2 || len(p.days) < 2 {
				return 0
			}
			span := dayNum(p.last) - dayNum(p.first) + 1
			return math.Sqrt(float64(span) / StalledSpanDays * float64(p.sessions) / StalledSessions)
		}
		var best *project
		multi := 0
		for _, p := range projects {
			s := stalledScore(p)
			if s == 0 {
				continue
			}
			multi++
			if best == nil || s > stalledScore(best) || s == stalledScore(best) && p.key < best.key {
				best = p
			}
		}
		pain.Counts["multi_day_projects"] = multi
		pain.Evidence = "No folder had sessions on two or more days."
		if best != nil {
			span := dayNum(best.last) - dayNum(best.first) + 1
			pain.Eligible, pain.Score = true, score(stalledScore(best))
			point(pain, best)
			pain.Counts["span_days"], pain.Counts["sessions"], pain.Counts["active_days"], pain.Counts["restarts"] = span, best.sessions, len(best.days), best.sessions-1
			pain.Evidence = fmt.Sprintf("Project %s spanned %s days across %s sessions on %s active days, restarted %s times.",
				label(best), num(span), num(best.sessions), num(len(best.days)), num(best.sessions-1))
		}
	}

	// Offline stops.
	{
		pain := newPain(PainOffline)
		stops, cut, resumed := 0, 0, 0
		for i, t := range order {
			k, _ := slices.BinarySearch(allTimes, t.end+1)
			if k == len(allTimes) || allTimes[k]-t.end < OfflineGap.Milliseconds() {
				continue // the newest activity, or something happened soon after
			}
			stops++
			if !t.m.Unfinished {
				continue
			}
			cut++
			if t.m.Project == "" {
				continue
			}
			projects[t.m.Project].offline++
			for _, u := range order[i+1:] {
				if u.m.Project == t.m.Project && u.start > t.end {
					resumed++
					break
				}
			}
		}
		pain.Counts["stops_before_offline"], pain.Counts["cut_mid_turn"], pain.Counts["resumed_later"] = stops, cut, resumed
		gap := int(OfflineGap / time.Hour)
		pain.Evidence = fmt.Sprintf("%s of %s sessions that ended before %d+ hours with no agent activity stopped mid-turn.", num(cut), num(stops), gap)
		if cut >= MinOfflineStops {
			pain.Eligible, pain.Score = true, score(ratio(cut, stops)/OfflineShare)
			pain.Evidence = fmt.Sprintf("%s of %s sessions that ended before %d+ hours with no agent activity stopped mid-turn (%d%%, the last record a message or tool call with no reply); %s of them had their project come back later.",
				num(cut), num(stops), gap, pct(cut, stops), num(resumed))
			if p := worst(func(p *project) int64 { return int64(p.offline) }); p != nil {
				point(pain, p)
				pain.Counts["project_cut_mid_turn"] = p.offline
				pain.Evidence = strings.TrimSuffix(pain.Evidence, ".") + fmt.Sprintf("; project %s, %s times.", label(p), num(p.offline))
			}
		}
	}

	// Serial work: sweep session windows.
	{
		pain := newPain(PainSerial)
		type edge struct {
			at    int64
			delta int
			id    int
		}
		var edges []edge
		for id, t := range order {
			for _, w := range windows(t.m.Times) {
				edges = append(edges, edge{w[0], 1, id}, edge{w[1], -1, id})
			}
		}
		sort.Slice(edges, func(i, j int) bool {
			a, b := edges[i], edges[j]
			return cmp.Or(cmp.Compare(a.at, b.at), cmp.Compare(a.delta, b.delta), cmp.Compare(a.id, b.id)) < 0
		})
		active := map[int]int{}
		var activeMS, soloMS int64
		for i, e := range edges {
			if e.delta > 0 {
				active[e.id]++
			} else if active[e.id]--; active[e.id] == 0 {
				delete(active, e.id)
			}
			per := map[string]int{}
			for id := range active {
				if k := order[id].m.Project; k != "" {
					per[k]++
				}
			}
			for k, n := range per {
				projects[k].peak = max(projects[k].peak, n)
			}
			if i+1 == len(edges) || edges[i+1].at == e.at || len(active) == 0 {
				continue
			}
			span := edges[i+1].at - e.at
			activeMS += span
			if len(active) == 1 {
				soloMS += span
				for id := range active {
					if k := order[id].m.Project; k != "" {
						projects[k].solo += span
					}
				}
			}
		}
		minute := time.Minute.Milliseconds()
		activeMin, soloMin := int(activeMS/minute), int(soloMS/minute)
		pain.Counts["active_minutes"], pain.Counts["solo_minutes"] = activeMin, soloMin
		pain.Evidence = fmt.Sprintf("%d%% of %s active hours had only one session running.", pct(soloMin, activeMin), num(activeMin/60))
		if activeMin >= MinSerialMinutes {
			pain.Eligible, pain.Score = true, score(ratio(soloMin, activeMin)/SerialShare)
			if p := worst(func(p *project) int64 { return p.solo / minute }); p != nil {
				point(pain, p)
				pain.Counts["project_solo_minutes"] = int(p.solo / minute)
				pain.Evidence = fmt.Sprintf("%d%% of your %s active hours had only one session running; project %s had %s of those solo hours.",
					pct(soloMin, activeMin), num(activeMin/60), label(p), num(int(p.solo/minute/60)))
			}
		}
	}

	// Babysitting.
	{
		pain := newPain(PainBabysitting)
		pain.Counts["turns_measured"], pain.Counts["quick_returns"] = turns, quick
		pain.Evidence = fmt.Sprintf("You came back within %d minutes of the agent finishing on %s of %s measured turns.", int(wrapped.QuickReturn/time.Minute), num(quick), num(turns))
		if turns >= MinBabysitTurns {
			pain.Eligible, pain.Score = true, score(ratio(quick, turns)/BabysitShare)
			if p := worst(func(p *project) int64 { return int64(p.quick) }); p != nil {
				point(pain, p)
				pain.Counts["project_quick_returns"] = p.quick
				pain.Evidence = fmt.Sprintf("You came back within %d minutes of the agent finishing on %s of %s measured turns (%d%%); project %s had the most, %s.",
					int(wrapped.QuickReturn/time.Minute), num(quick), num(turns), pct(quick, turns), label(p), num(p.quick))
			}
		}
	}

	// Re-explaining.
	{
		pain := newPain(PainReexplain)
		var words []int
		for _, t := range order {
			words = append(words, t.m.UserWords...)
		}
		med := 0
		if len(words) > 0 {
			sorted := slices.Sorted(slices.Values(words))
			med = sorted[(len(sorted)-1)/2]
		}
		seen := map[string]bool{}
		cont, contLong := 0, 0
		for _, t := range order {
			if t.m.Project == "" || len(t.m.UserWords) == 0 {
				continue
			}
			if seen[t.m.Project] {
				cont++
				first := t.m.UserWords[0]
				if first >= wrapped.LongOpeningWords && first >= wrapped.LongOpeningFactor*med {
					contLong++
					projects[t.m.Project].contLong++
				}
			}
			seen[t.m.Project] = true
		}
		pain.Counts["median_words"], pain.Counts["continuations"], pain.Counts["continuation_long_openings"] = med, cont, contLong
		pain.Evidence = fmt.Sprintf("%s of %s sessions that picked up an earlier project opened with a long first message.", num(contLong), num(cont))
		if cont >= MinContinuations && contLong >= MinContinuationLong {
			pain.Eligible, pain.Score = true, score(ratio(contLong, cont)/ReexplainShare)
			p := worst(func(p *project) int64 { return int64(p.contLong) })
			point(pain, p)
			pain.Counts["project_long_openings"] = p.contLong
			pain.Evidence = fmt.Sprintf("%s of %s sessions that picked up an earlier project opened with a long first message (%d%%; at least %d words and %dx your median of %s); project %s had %s.",
				num(contLong), num(cont), pct(contLong, cont), wrapped.LongOpeningWords, wrapped.LongOpeningFactor, num(med), label(p), num(p.contLong))
		}
	}

	// Rank.
	for _, id := range painOrder {
		res.Pains = append(res.Pains, *pains[id])
	}
	rank := func(id string) int { return slices.Index(painOrder, id) }
	sort.SliceStable(res.Pains, func(i, j int) bool {
		a, b := res.Pains[i], res.Pains[j]
		if a.Eligible != b.Eligible {
			return a.Eligible
		}
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		return rank(a.ID) < rank(b.ID)
	})
	if len(res.Pains) > 0 && res.Pains[0].Eligible && res.Pains[0].Score > 0 {
		top := res.Pains[0]
		res.Top = &top
		res.Recommendation = recommend(top, projects, opt)
	}
	return res
}

// windows splits record times at pauses longer than wrapped.FocusGap, as
// fen wrapped's overlap does.
func windows(times []int64) [][2]int64 {
	times = slices.Sorted(slices.Values(times))
	var out [][2]int64
	for i := 0; i < len(times); {
		j := i
		for j+1 < len(times) && times[j+1]-times[j] <= wrapped.FocusGap.Milliseconds() {
			j++
		}
		if times[j] > times[i] {
			out = append(out, [2]int64{times[i], times[j]})
		}
		i = j + 1
	}
	return out
}

var whys = map[string]string{
	PainStalled:     "This project kept coming back over weeks, in many separate sessions. On Fennec its sessions live on the cloud computer: you reattach to the same live session instead of starting over, and several agents can split what is left.",
	PainOffline:     "Your agent work stopped when your Mac went quiet and only picked up later. Fennec cloud sessions keep running with the laptop closed (work that needs your Mac waits until it is reachable again).",
	PainSerial:      "Most of your agent time ran one session at a time. Several cloud sessions in the same folder can work in parallel while you review.",
	PainBabysitting: "You mostly stayed at the window until each reply landed. Ctrl+C detaches a Fennec session and the agent keeps working in the cloud; come back when it is done.",
	PainReexplain:   "Coming back to a project usually meant a long opening message to rebuild context. Keeping the session live on Fennec and reattaching keeps that context in place.",
}

func recommend(top Pain, projects map[string]*project, opt Options) *Recommendation {
	var p *project
	for _, q := range projects {
		if short(q.key) == top.Project && (p == nil || q.key < p.key) {
			p = q
		}
	}
	if p == nil {
		// The top pain points at no folder: fall back to the folder with the
		// most sessions, ties to the lower hash.
		for _, q := range projects {
			if p == nil || q.sessions > p.sessions || q.sessions == p.sessions && q.key < p.key {
				p = q
			}
		}
	}
	if p == nil {
		return nil
	}
	agent := ""
	for a, n := range p.agents {
		if agent == "" || n > p.agents[agent] || n == p.agents[agent] && a < agent {
			agent = a
		}
	}
	n := min(MaxAgents, max(MinAgents, p.peak+1))
	r := &Recommendation{Pain: top.ID, Project: short(p.key), Agent: agent, Agents: n, Why: whys[top.ID]}
	cd := "cd <folder of project " + short(p.key) + ">    # fen diagnose --show-names shows its name"
	if opt.ShowNames && p.name != "" {
		r.ProjectName = p.name
		cd = "cd <your " + p.name + " folder>"
	}
	name := agentNames[agent]
	if name == "" {
		name = agent
	}
	r.Steps = []string{
		"fen status    # Fennec is open and signed in, with a cloud computer",
		cd,
		fmt.Sprintf("fen launch %s    # run it in %d terminals, one %s session per slice of the work", agent, n, name),
		"Ctrl+C    # detach; the cloud session keeps running",
		"fen sessions, then fen attach <session-id>    # come back to any of them, or run fen to pick",
	}
	if top.ID == PainReexplain && agent == "codex" {
		r.Steps = append(r.Steps, "fen resume <session-id>    # for a finished Codex session, restore its saved conversation")
	}
	return r
}

// Text writes the diagnosis for a person to read.
func Text(r Result) string {
	var b strings.Builder
	fmt.Fprintf(&b, "fen diagnose: local agent logs, metadata only (counts, times, folder hashes)\n")
	var agents []string
	for a, n := range r.Agents {
		agents = append(agents, fmt.Sprintf("%s %s", a, num(n)))
	}
	sort.Strings(agents)
	fmt.Fprintf(&b, "Read %s sessions (%s)\n\n", num(r.Sessions), strings.Join(agents, ", "))
	if r.Top == nil {
		b.WriteString("Not enough local history to name a pain yet.\n")
	} else {
		fmt.Fprintf(&b, "Top pain: %s (score %.2f)\n  %s\n\n", r.Top.Title, r.Top.Score, r.Top.Evidence)
	}
	if rec := r.Recommendation; rec != nil {
		proj := rec.Project
		if rec.ProjectName != "" {
			proj = rec.ProjectName + " (" + rec.Project + ")"
		}
		name := agentNames[rec.Agent]
		if name == "" {
			name = rec.Agent
		}
		fmt.Fprintf(&b, "Hand to Fennec: project %s with %d %s agents\n  Why: %s\n", proj, rec.Agents, name, rec.Why)
		for i, s := range rec.Steps {
			fmt.Fprintf(&b, "  %d. %s\n", i+1, s)
		}
		b.WriteString("  (A proposal only: nothing was launched.)\n\n")
	}
	b.WriteString("All pains, ranked:\n")
	for i, p := range r.Pains {
		s := fmt.Sprintf("%.2f", p.Score)
		if !p.Eligible {
			s = "n/a "
		}
		fmt.Fprintf(&b, "  %d. %-30s %s  %s\n", i+1, p.Title, s, p.Evidence)
	}
	return b.String()
}
