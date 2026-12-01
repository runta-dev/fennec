// Package diagnose turns the local agent-log metadata that fen wrapped
// reads into a short diagnosis: the biggest pain in how the person works
// with agents, the evidence in real counts, what it means, and what they
// can change themselves. It reads counts, record times and folder hashes
// only (never message text or paths) and calls no network service or agent
// CLI. A Fennec hand-off is shown only on request (--fennec).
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
	PainBabysitting = "watching_the_agent"
	PainReexplain   = "reexplaining"
)

// painOrder breaks score ties.
var painOrder = []string{PainStalled, PainBabysitting, PainOffline, PainReexplain, PainSerial}

// Scoring: each pain has a measured value and a threshold; score = value /
// threshold, capped at MaxScore, so 1.00 is "at the level we call a real
// pain". The thresholds are a starting point to calibrate across people.
//
//   - stalled_project: for the worst folder, interruptions per active day,
//     where interruptions are restarts (a session starting wrapped.LongGap
//     or more after the folder's previous session ended), long pauses
//     inside a session (wrapped.LongGap or more, then more activity) and
//     sessions left unfinished. Needs MinStallInterruptions and
//     MinStallDays.
//   - watching_the_agent: share of measured turns whose next message came
//     within wrapped.QuickReturn of the agent finishing. Needs
//     MinBabysitTurns.
//   - offline_stops: of the sessions whose last record was followed by
//     OfflineGap of no record from any agent (the newest session never
//     counts), the share that stopped mid-turn. Needs MinOfflineStops.
//   - reexplaining: share of sessions continuing a folder whose first
//     message is at least wrapped.LongOpeningFactor times the median message
//     and at least wrapped.LongOpeningWords words. Needs MinContinuations
//     and MinContinuationLong.
//   - serial_work: share of active time (windows split at wrapped.FocusGap)
//     with one session active. Needs MinSerialMinutes.
//
// Folders that are real working folders are preferred over bare Cursor
// workspace IDs when a pain points at a project.
const (
	StallPerDay    = 2.0
	BabysitShare   = 0.50
	OfflineShare   = 0.20
	ReexplainShare = 0.20
	SerialShare    = 0.80
	MaxScore       = 3.0

	MinStallInterruptions = 5
	MinStallDays          = 5
	MinBabysitTurns       = 20
	MinOfflineStops       = 3
	MinContinuations      = 5
	MinContinuationLong   = 3
	MinSerialMinutes      = 600

	OfflineGap = wrapped.OfflineGap
	MinAgents  = 2
	MaxAgents  = 4
	HashLength = 8
)

var thresholds = map[string]float64{
	PainStalled: StallPerDay, PainBabysitting: BabysitShare, PainOffline: OfflineShare,
	PainReexplain: ReexplainShare, PainSerial: SerialShare,
}

// Scoring is the scoring rules as text, written into the JSON output.
var Scoring = []string{
	fmt.Sprintf("score = value / threshold, capped at %.0f; 1.00 is at the threshold; ties go to the order %s", MaxScore, strings.Join(painOrder, ", ")),
	fmt.Sprintf("%s: value = interruptions per active day in the worst folder (restarts after %dh+, %dh+ pauses inside a session, unfinished sessions); needs %d+ interruptions on %d+ days", PainStalled, int(wrapped.LongGap/time.Hour), int(wrapped.LongGap/time.Hour), MinStallInterruptions, MinStallDays),
	fmt.Sprintf("%s: value = share of turns answered within %d minutes of the agent finishing; needs %d+ turns", PainBabysitting, int(wrapped.QuickReturn/time.Minute), MinBabysitTurns),
	fmt.Sprintf("%s: value = share of sessions ending before %dh of no agent activity that stopped mid-turn; needs %d+ mid-turn stops", PainOffline, int(OfflineGap/time.Hour), MinOfflineStops),
	fmt.Sprintf("%s: value = share of folder continuations opening with %dx the median message and %d+ words; needs %d+ continuations and %d+ long openings", PainReexplain, wrapped.LongOpeningFactor, wrapped.LongOpeningWords, MinContinuations, MinContinuationLong),
	fmt.Sprintf("%s: value = share of active time with one session active; needs %d+ active minutes", PainSerial, MinSerialMinutes),
}

// AccuracyCheck ends the human output and is listed in the JSON, so a trial
// can collect answers by hand; nothing is sent anywhere.
var AccuracyCheck = []string{
	"Did the top pain hit? yes / partly / no",
	"Your real biggest pain, in one line:",
}

// Options configures a diagnosis.
type Options struct {
	Location *time.Location
	// ShowNames shows a folder's base name instead of its hash. Off by
	// default; the full path is never shown.
	ShowNames bool
	// Fennec adds the full Fennec hand-off.
	Fennec bool
}

// Pain is one ranked pain.
type Pain struct {
	ID        string  `json:"id"`
	Title     string  `json:"title"`
	Rank      int     `json:"rank"`
	Value     float64 `json:"value"`
	Threshold float64 `json:"threshold"`
	Score     float64 `json:"score"`
	Eligible  bool    `json:"eligible"`
	// Project is the short folder hash the pain points at, if any.
	Project     string         `json:"project,omitempty"`
	ProjectName string         `json:"project_name,omitempty"`
	Evidence    string         `json:"evidence"`
	Meaning     string         `json:"meaning"`
	Change      string         `json:"change"`
	RulesLine   string         `json:"rules_line"`
	Counts      map[string]int `json:"counts"`
}

// Handoff is the opt-in Fennec proposal (--fennec).
type Handoff struct {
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
	Sessions int            `json:"sessions_read"`
	Agents   map[string]int `json:"sessions_by_agent"`
	Top      *Pain          `json:"top,omitempty"`
	Pains    []Pain         `json:"pains"`
	// FennecLine is the one closing line shown when the top pain is one
	// Fennec helps with.
	FennecLine    string         `json:"fennec_line,omitempty"`
	Fennec        *Handoff       `json:"fennec,omitempty"`
	FlaggedTurns  map[string]int `json:"flagged_turns_by_pain"`
	Scoring       []string       `json:"scoring"`
	AccuracyCheck []string       `json:"accuracy_check"`
	flags         []Flag
	agent         string
}

var titles = map[string]string{
	PainStalled:     "A project that keeps getting interrupted",
	PainBabysitting: "Watching the agent work",
	PainOffline:     "Work stops when your Mac does",
	PainReexplain:   "Re-explaining context",
	PainSerial:      "One session at a time",
}

// advice is what each pain means and what the person can change
// themselves, with one line for the rules file their agent reads (AGENTS.md,
// CLAUDE.md or .cursor/rules).
var advice = map[string][3]string{
	PainStalled: {
		"Work on this project keeps getting cut off and picked up again, so each session spends time finding its place.",
		"End each session with a short status note, and start the next one from it instead of from scratch.",
		"Before you stop, write a short status (done, next, open questions) to NOTES.md; read NOTES.md first when you start.",
	},
	PainBabysitting: {
		"You usually come back within two minutes of a reply, so you are waiting on the agent rather than working alongside it.",
		"Give bigger tasks with a clear definition of done, then step away and come back to review.",
		"Keep going until the task is done and verified (build and tests pass); stop only to ask when you are truly blocked.",
	},
	PainOffline: {
		"Sessions stop mid-turn right before you go offline, so the work is left half done.",
		"Before closing the laptop, let the turn finish or ask for a checkpoint first.",
		"After each completed step, commit or note progress so an interrupted run can pick up where it stopped.",
	},
	PainReexplain: {
		"Coming back to a project often starts with a long message to rebuild context.",
		"Move the context you keep retyping into the project's rules file once.",
		"Read the project overview, conventions and current status in this file before starting any task.",
	},
	PainSerial: {
		"Most of your agent time runs one session at a time, so independent work waits in line.",
		"Split independent work (tests, docs, review) into a second session while the first one runs.",
		"When a task splits into independent parts, list them first so each can run as its own session.",
	},
}

// fennecLines are the single closing line for pains Fennec helps with.
var fennecLines = map[string]string{
	PainStalled:     "Fennec keeps agent sessions live in the cloud, so you can reattach instead of restarting.",
	PainBabysitting: "Fennec runs agent sessions in the cloud, so you can detach and come back when it is done.",
	PainOffline:     "Fennec keeps agent sessions running in the cloud while your Mac sleeps.",
	PainSerial:      "Fennec can run several agent sessions on one project at once.",
}

var agentNames = map[string]string{
	"claude": "Claude Code", "codex": "Codex", "cursor": "Cursor CLI", "grok": "Grok Build",
	"pi": "Pi", "kimi": "Kimi Code", "agy": "Antigravity CLI",
}

type project struct {
	key, name                  string
	folder                     bool
	sessions                   int
	days                       map[int]bool
	agents                     map[string]int
	restarts, gaps, unfinished int
	lastEnd                    int64
	quick, offline, contLong   int
	solo                       int64
	peak                       int
}

func (p *project) interruptions() int { return p.restarts + p.gaps + p.unfinished }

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

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// num writes n with thousands separators.
func num(n int) string {
	if n < 0 {
		return "-" + num(-n)
	}
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// state is everything the pains and detectors share.
type state struct {
	opt      Options
	loc      *time.Location
	order    []timed
	projects map[string]*project
	allTimes []int64
	median   int
	// continuation and cutOffline mark sessions (by order index).
	continuation, cutOffline map[int]bool
}

func (st *state) dayNum(ms int64) int {
	t := time.UnixMilli(ms).In(st.loc)
	return int(time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).Unix() / 86400)
}

func (st *state) label(p *project) string {
	if p == nil {
		return ""
	}
	if st.opt.ShowNames && p.name != "" {
		return p.name
	}
	return short(p.key)
}

// pick returns the folder with the highest value, preferring real folders
// over bare workspace IDs, ties to the lower hash; nil when every value is 0.
func (st *state) pick(value func(*project) float64) *project {
	var best *project
	for _, folderOnly := range []bool{true, false} {
		for _, p := range st.projects {
			if folderOnly && !p.folder || value(p) <= 0 {
				continue
			}
			if best == nil || value(p) > value(best) || value(p) == value(best) && p.key < best.key {
				best = p
			}
		}
		if best != nil {
			return best
		}
	}
	return nil
}

func newState(sessions []wrapped.SessionMeta, opt Options) *state {
	st := &state{opt: opt, loc: opt.Location, projects: map[string]*project{}, continuation: map[int]bool{}, cutOffline: map[int]bool{}}
	if st.loc == nil {
		st.loc = time.Local
	}
	for _, m := range sessions {
		if len(m.Times) == 0 {
			continue
		}
		st.order = append(st.order, timed{m, slices.Min(m.Times), slices.Max(m.Times)})
		st.allTimes = append(st.allTimes, m.Times...)
	}
	slices.Sort(st.allTimes)
	sort.SliceStable(st.order, func(i, j int) bool {
		a, b := st.order[i], st.order[j]
		return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(a.m.Agent, b.m.Agent), cmp.Compare(a.m.ID, b.m.ID), cmp.Compare(a.m.Project, b.m.Project)) < 0
	})
	var words []int
	seen := map[string]bool{}
	for i, t := range st.order {
		words = append(words, t.m.UserWords...)
		if t.m.Project == "" {
			continue
		}
		p := st.projects[t.m.Project]
		if p == nil {
			p = &project{key: t.m.Project, days: map[int]bool{}, agents: map[string]int{}}
			st.projects[t.m.Project] = p
		}
		p.folder = p.folder || t.m.FolderBacked
		if p.name == "" {
			p.name = t.m.FolderName
		}
		if p.sessions > 0 && t.start-p.lastEnd >= wrapped.LongGap.Milliseconds() {
			p.restarts++
		}
		p.sessions++
		p.agents[t.m.Agent]++
		p.quick += t.m.QuickReturns
		p.lastEnd = max(p.lastEnd, t.end)
		times := slices.Sorted(slices.Values(t.m.Times))
		for k, ms := range times {
			p.days[st.dayNum(ms)] = true
			if k > 0 && ms-times[k-1] >= wrapped.LongGap.Milliseconds() {
				p.gaps++
			}
		}
		if t.m.Unfinished {
			p.unfinished++
		}
		if seen[t.m.Project] && len(t.m.UserWords) > 0 {
			st.continuation[i] = true
		}
		seen[t.m.Project] = true
	}
	if len(words) > 0 {
		sorted := slices.Sorted(slices.Values(words))
		st.median = sorted[(len(sorted)-1)/2]
	}
	return st
}

func (st *state) longOpening(m wrapped.SessionMeta) bool {
	if len(m.UserWords) == 0 {
		return false
	}
	first := m.UserWords[0]
	return first >= wrapped.LongOpeningWords && first >= wrapped.LongOpeningFactor*st.median
}

// Diagnose ranks the pains in sessions.
func Diagnose(sessions []wrapped.SessionMeta, opt Options) Result {
	st := newState(sessions, opt)
	res := Result{Sessions: len(sessions), Agents: map[string]int{}, Scoring: Scoring, AccuracyCheck: AccuracyCheck, FlaggedTurns: map[string]int{}}
	for _, m := range sessions {
		res.Agents[m.Agent]++
	}
	pains := map[string]*Pain{}
	for _, id := range painOrder {
		a := advice[id]
		pains[id] = &Pain{ID: id, Title: titles[id], Threshold: thresholds[id], Meaning: a[0], Change: a[1], RulesLine: a[2], Counts: map[string]int{}}
	}
	point := func(pain *Pain, p *project) {
		if p != nil {
			pain.Project = short(p.key)
			if opt.ShowNames {
				pain.ProjectName = p.name
			}
		}
	}
	set := func(pain *Pain, value float64, eligible bool) {
		pain.Value, pain.Eligible = round2(value), eligible
		if eligible {
			pain.Score = round2(min(MaxScore, value/pain.Threshold))
		}
	}
	gapH := int(wrapped.LongGap / time.Hour)

	// Stalled project.
	{
		pain := pains[PainStalled]
		perDay := func(p *project) float64 {
			if p.interruptions() < MinStallInterruptions || len(p.days) < MinStallDays {
				return 0
			}
			return float64(p.interruptions()) / float64(len(p.days))
		}
		pain.Evidence = "No folder was interrupted often enough to judge."
		if p := st.pick(perDay); p != nil {
			set(pain, perDay(p), true)
			point(pain, p)
			pain.Counts["interruptions"], pain.Counts["restarts"], pain.Counts["long_pauses"], pain.Counts["unfinished"], pain.Counts["active_days"], pain.Counts["sessions"] = p.interruptions(), p.restarts, p.gaps, p.unfinished, len(p.days), p.sessions
			pain.Evidence = fmt.Sprintf("Project %s was interrupted %s times over %s active days (%.1f a day): %s restarts after a %dh+ break, %s pauses of %dh+ inside a session, %s sessions left unfinished.",
				st.label(p), num(p.interruptions()), num(len(p.days)), perDay(p), num(p.restarts), gapH, num(p.gaps), gapH, num(p.unfinished))
		}
	}

	// Watching the agent.
	{
		pain := pains[PainBabysitting]
		turns, quick := 0, 0
		for _, t := range st.order {
			turns += t.m.Turns
			quick += t.m.QuickReturns
		}
		pain.Counts["turns_measured"], pain.Counts["quick_returns"] = turns, quick
		set(pain, ratio(quick, turns), turns >= MinBabysitTurns)
		pain.Evidence = fmt.Sprintf("You came back within %d minutes of the agent finishing on %s of %s measured turns (%d%%).", int(wrapped.QuickReturn/time.Minute), num(quick), num(turns), pct(quick, turns))
		if p := st.pick(func(p *project) float64 { return float64(p.quick) }); p != nil && pain.Eligible {
			point(pain, p)
			pain.Counts["project_quick_returns"] = p.quick
			pain.Evidence = strings.TrimSuffix(pain.Evidence, ".") + fmt.Sprintf("; most in project %s (%s).", st.label(p), num(p.quick))
		}
	}

	// Offline stops.
	{
		pain := pains[PainOffline]
		stops, cut := 0, 0
		for i, t := range st.order {
			k, _ := slices.BinarySearch(st.allTimes, t.end+1)
			if k == len(st.allTimes) || st.allTimes[k]-t.end < OfflineGap.Milliseconds() {
				continue
			}
			stops++
			if t.m.Unfinished {
				cut++
				st.cutOffline[i] = true
				if p := st.projects[t.m.Project]; p != nil {
					p.offline++
				}
			}
		}
		pain.Counts["stops_before_offline"], pain.Counts["cut_mid_turn"] = stops, cut
		set(pain, ratio(cut, stops), cut >= MinOfflineStops)
		pain.Evidence = fmt.Sprintf("%s of %s sessions that ended before %d+ hours with no agent activity stopped mid-turn (%d%%).", num(cut), num(stops), int(OfflineGap/time.Hour), pct(cut, stops))
		if p := st.pick(func(p *project) float64 { return float64(p.offline) }); p != nil && pain.Eligible {
			point(pain, p)
			pain.Evidence = strings.TrimSuffix(pain.Evidence, ".") + fmt.Sprintf("; most in project %s (%s).", st.label(p), num(p.offline))
		}
	}

	// Re-explaining.
	{
		pain := pains[PainReexplain]
		cont, long := 0, 0
		for i, t := range st.order {
			if !st.continuation[i] {
				continue
			}
			cont++
			if st.longOpening(t.m) {
				long++
				st.projects[t.m.Project].contLong++
			}
		}
		pain.Counts["median_words"], pain.Counts["continuations"], pain.Counts["continuation_long_openings"] = st.median, cont, long
		set(pain, ratio(long, cont), cont >= MinContinuations && long >= MinContinuationLong)
		pain.Evidence = fmt.Sprintf("%s of %s sessions that picked up an earlier project opened with a long first message (%d%%; %d+ words and %dx your median of %s).", num(long), num(cont), pct(long, cont), wrapped.LongOpeningWords, wrapped.LongOpeningFactor, num(st.median))
		if p := st.pick(func(p *project) float64 { return float64(p.contLong) }); p != nil && pain.Eligible {
			point(pain, p)
			pain.Evidence = strings.TrimSuffix(pain.Evidence, ".") + fmt.Sprintf("; most in project %s (%s).", st.label(p), num(p.contLong))
		}
	}

	// Serial work.
	{
		pain := pains[PainSerial]
		activeMin, soloMin := st.sweep()
		pain.Counts["active_minutes"], pain.Counts["solo_minutes"] = activeMin, soloMin
		set(pain, ratio(soloMin, activeMin), activeMin >= MinSerialMinutes)
		pain.Evidence = fmt.Sprintf("%d%% of your %s active hours had only one session running.", pct(soloMin, activeMin), num(activeMin/60))
		if p := st.pick(func(p *project) float64 { return float64(p.solo) }); p != nil && pain.Eligible {
			point(pain, p)
			pain.Evidence = strings.TrimSuffix(pain.Evidence, ".") + fmt.Sprintf("; most in project %s.", st.label(p))
		}
	}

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
	for i := range res.Pains {
		res.Pains[i].Rank = i + 1
	}
	res.flags = st.detect()
	for _, f := range res.flags {
		res.FlaggedTurns[f.Pain]++
	}
	if top := res.Pains[0]; top.Eligible && top.Score > 0 {
		res.Top = &top
		res.FennecLine = fennecLines[top.ID]
		p := st.handoffProject(top)
		res.agent = mainAgent(p)
		if opt.Fennec && p != nil {
			res.Fennec = st.handoff(top, p)
		}
	}
	return res
}

// sweep measures active and solo minutes over session windows, and each
// folder's solo time and peak concurrent sessions.
func (st *state) sweep() (activeMin, soloMin int) {
	type edge struct {
		at    int64
		delta int
		id    int
	}
	var edges []edge
	for id, t := range st.order {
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
			if k := st.order[id].m.Project; k != "" {
				per[k]++
			}
		}
		for k, n := range per {
			st.projects[k].peak = max(st.projects[k].peak, n)
		}
		if i+1 == len(edges) || edges[i+1].at == e.at || len(active) == 0 {
			continue
		}
		span := edges[i+1].at - e.at
		activeMS += span
		if len(active) == 1 {
			soloMS += span
			for id := range active {
				if k := st.order[id].m.Project; k != "" {
					st.projects[k].solo += span
				}
			}
		}
	}
	minute := time.Minute.Milliseconds()
	return int(activeMS / minute), int(soloMS / minute)
}

// windows splits record times at pauses longer than wrapped.FocusGap.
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

func mainAgent(p *project) string {
	if p == nil {
		return ""
	}
	agent := ""
	for a, n := range p.agents {
		if agent == "" || n > p.agents[agent] || n == p.agents[agent] && a < agent {
			agent = a
		}
	}
	return agent
}

// handoffProject is the top pain's folder, or the real folder with the most
// sessions when the pain points at none.
func (st *state) handoffProject(top Pain) *project {
	for _, q := range st.projects {
		if short(q.key) == top.Project {
			return q
		}
	}
	return st.pick(func(p *project) float64 { return float64(p.sessions) })
}

var whys = map[string]string{
	PainStalled:     "This project keeps getting interrupted. On Fennec its session lives on the cloud computer: reattach to the same live session instead of starting over.",
	PainBabysitting: "You mostly wait at the window for each reply. On Fennec, Ctrl+C detaches and the agent keeps working in the cloud. Fennec does not send a notification when a turn finishes yet; fen sessions lists your live sessions, and fen attach takes you back.",
	PainOffline:     "Sessions stop mid-turn when your Mac goes quiet. Fennec cloud sessions keep running with the laptop closed (work that needs your Mac waits until it is reachable again).",
	PainReexplain:   "You rebuild context when you come back. Keeping one live Fennec session per project and reattaching keeps that context in place.",
	PainSerial:      "Most of your agent time ran one session at a time. Several cloud sessions in the same folder can work in parallel.",
}

func agentName(agent string) string {
	if n := agentNames[agent]; n != "" {
		return n
	}
	return agent
}

func (st *state) handoff(top Pain, p *project) *Handoff {
	agent := mainAgent(p)
	n := 1
	if top.ID == PainSerial || top.ID == PainStalled {
		n = min(MaxAgents, max(MinAgents, p.peak+1))
	}
	h := &Handoff{Pain: top.ID, Project: short(p.key), Agent: agent, Agents: n, Why: whys[top.ID]}
	cd := "cd <folder of project " + short(p.key) + ">    # fen diagnose --show-names shows its name"
	if st.opt.ShowNames && p.name != "" {
		h.ProjectName = p.name
		cd = "cd <your " + p.name + " folder>"
	}
	launch := fmt.Sprintf("fen launch %s    # starts a cloud %s session in this folder", agent, agentName(agent))
	if n > 1 {
		launch = fmt.Sprintf("fen launch %s    # run it in %d terminals, one %s session per slice of the work", agent, n, agentName(agent))
	}
	h.Steps = []string{
		"fen status    # Fennec is open and signed in, with a cloud computer",
		cd,
		launch,
		"Ctrl+C    # detach; the cloud session keeps running",
		"fen sessions, then fen attach <session-id>    # come back, or run fen to pick",
	}
	if top.ID == PainReexplain && agent == "codex" {
		h.Steps = append(h.Steps, "fen resume <session-id>    # for a finished Codex session, restore its saved conversation")
	}
	return h
}

// Text writes the diagnosis for a person to read.
func Text(r Result) string {
	var b strings.Builder
	b.WriteString("fen diagnose: local agent logs, metadata only (counts, times, folder hashes)\n")
	var agents []string
	for a, n := range r.Agents {
		agents = append(agents, fmt.Sprintf("%s %s", a, num(n)))
	}
	sort.Strings(agents)
	fmt.Fprintf(&b, "Read %s sessions (%s)\n\n", num(r.Sessions), strings.Join(agents, ", "))
	if r.Top == nil {
		b.WriteString("Not enough local history to name a pain yet.\n")
	} else {
		t := r.Top
		fmt.Fprintf(&b, "Biggest pain: %s (score %.2f)\n  Evidence: %s\n  What it means: %s\n  What you can change: %s\n  Rules-file line (AGENTS.md, CLAUDE.md or .cursor/rules):\n    %s\n",
			t.Title, t.Score, t.Evidence, t.Meaning, t.Change, t.RulesLine)
	}
	b.WriteString("\nAll pains, ranked (score = value / threshold):\n")
	for _, p := range r.Pains {
		s := fmt.Sprintf("%.2f", p.Score)
		if !p.Eligible {
			s = "n/a "
		}
		fmt.Fprintf(&b, "  %d. %-42s %s  %s\n", p.Rank, p.Title, s, p.Evidence)
	}
	if h := r.Fennec; h != nil {
		proj := h.Project
		if h.ProjectName != "" {
			proj = h.ProjectName
		}
		fmt.Fprintf(&b, "\nFennec hand-off (proposal only, nothing was launched): project %s, %d %s session(s)\n  Why: %s\n", proj, h.Agents, agentName(h.Agent), h.Why)
		for i, s := range h.Steps {
			fmt.Fprintf(&b, "  %d. %s\n", i+1, s)
		}
	} else if r.FennecLine != "" {
		fmt.Fprintf(&b, "\n%s (fen diagnose --fennec)\n", r.FennecLine)
	}
	n := 0
	for _, c := range r.FlaggedTurns {
		n += c
	}
	if n > 0 {
		fmt.Fprintf(&b, "\nGo deeper, on this Mac only: %s turns were flagged. fen diagnose --agent-prompt prints a prompt for your own agent; paste its answer into fen diagnose --paste.\n", num(n))
	}
	b.WriteString("\nQuick accuracy check (copy your answers back by hand; nothing is sent):\n")
	for i, q := range r.AccuracyCheck {
		fmt.Fprintf(&b, "  %d. %s\n", i+1, q)
	}
	return b.String()
}

// MainAgent is the agent most used in the top pain's project, for hand-offs.
func MainAgent(r Result) string { return r.agent }
