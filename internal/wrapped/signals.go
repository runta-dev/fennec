package wrapped

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"sort"
	"strings"
	"time"
)

// Signal names. Each counts only what an agent's own log records as
// metadata or status; no message text is read for them.
//
//   - interrupted_turns: turns the agent recorded as stopped by the person
//     (Claude Code's interruption notice, Codex turn_aborted, Pi stopReason
//     "aborted", Kimi turn.ended cancelled). For Cursor, conversations whose
//     status is "aborted".
//   - error_turns: turns the agent recorded as ending in an error (Claude
//     Code isApiErrorMessage, Codex task_complete with an error, Pi
//     stopReason "error", Kimi turn.ended failed).
//   - unfinished_sessions: sessions whose last record is the person's message
//     or a tool call, with no reply or end after it (the process was killed,
//     or the session is still open). For Cursor, the last bubble is the
//     person's, or a tool still "loading".
//   - long_gaps: pauses of LongGap or more between consecutive records inside
//     one session (sleep, disconnect, or coming back later).
//   - tool_calls: tool calls the agent recorded.
//   - tool_errors: tool calls whose status says they failed (Claude Code
//     tool_result is_error, Codex CommandExecution status "failed" or an MCP
//     result with isError, Cursor tool status "error", Pi toolResult
//     isError).
//   - tool_cancelled: tool calls with status "cancelled" (Cursor).
//   - tool_timeouts: tool calls with a timeout status. No supported agent's
//     local log has such a field, so it is unavailable everywhere; it is
//     never guessed from output text or exit codes.
const (
	SignalInterrupted = "interrupted_turns"
	SignalErrorTurns  = "error_turns"
	SignalUnfinished  = "unfinished_sessions"
	SignalLongGaps    = "long_gaps"
	SignalToolCalls   = "tool_calls"
	SignalToolErrors  = "tool_errors"
	SignalCancelled   = "tool_cancelled"
	SignalTimeouts    = "tool_timeouts"
)

// Signals lists every signal in output order.
var Signals = []string{SignalInterrupted, SignalErrorTurns, SignalUnfinished, SignalLongGaps, SignalToolCalls, SignalToolErrors, SignalCancelled, SignalTimeouts}

// LongGap is the shortest pause inside a session that counts as a long gap.
const LongGap = 2 * time.Hour

// signalSupport is which signals each agent's local log can supply.
var signalSupport = map[string][]string{
	"claude":  {SignalInterrupted, SignalErrorTurns, SignalUnfinished, SignalLongGaps, SignalToolCalls, SignalToolErrors},
	"codex":   {SignalInterrupted, SignalErrorTurns, SignalUnfinished, SignalLongGaps, SignalToolCalls, SignalToolErrors},
	"cursor":  {SignalInterrupted, SignalUnfinished, SignalLongGaps, SignalToolCalls, SignalToolErrors, SignalCancelled},
	"pi":      {SignalInterrupted, SignalErrorTurns, SignalUnfinished, SignalLongGaps, SignalToolCalls, SignalToolErrors},
	"kimi":    {SignalInterrupted, SignalErrorTurns, SignalUnfinished, SignalLongGaps, SignalToolCalls},
	"agy":     {SignalUnfinished, SignalLongGaps, SignalToolCalls},
	"grok":    {},
	"grokbot": {},
}

// modelsPer is what one model use counts for each agent: a reply for Claude
// Code and Pi (once per message ID), a turn for Codex (turn_context, once
// per turn ID) and Cursor (the person's bubble modelInfo), and a session for
// Grok CLI (summary.json current_model_id) and Grok Bot (session.sqlite
// systemPromptFingerprint). Agents not listed record no model locally.
var modelsPer = map[string]string{"claude": "reply", "codex": "turn", "cursor": "turn", "pi": "reply", "grok": "session", "grokbot": "session"}

type modelUse struct {
	ms    int64
	model string
}

// pain is one session's signal counts.
type pain struct {
	interrupted, errorTurns, toolCalls, toolErrors, cancelled int
	unfinished                                                bool
}

// ModelStats is model use from the agents' own records.
type ModelStats struct {
	Uses int `json:"uses"`
	// CountedPer says what one use is for this agent: reply, turn or session.
	CountedPer string         `json:"counted_per,omitempty"`
	ByModel    map[string]int `json:"by_model"`
	Top        string         `json:"top"`
	// TopByMonth maps YYYY-MM to that month's most used model.
	TopByMonth map[string]string `json:"top_by_month"`
	// ByMonth is YYYY-MM to each model's use count that month. Quarter
	// totals sum these counts; they are not a majority of month winners.
	ByMonth map[string]map[string]int `json:"by_month,omitempty"`
	// Days is how many distinct local calendar days have a model record.
	Days int `json:"days,omitempty"`
}

// top is the most used model; a tie goes to the name first in sort order.
func top(counts map[string]int) string {
	best := ""
	for model, n := range counts {
		if best == "" || n > counts[best] || n == counts[best] && model < best {
			best = model
		}
	}
	return best
}

func summarizeModels(uses []modelUse, loc *time.Location) *ModelStats {
	if len(uses) == 0 {
		return nil
	}
	m := &ModelStats{ByModel: map[string]int{}, TopByMonth: map[string]string{}}
	months := map[string]map[string]int{}
	days := map[string]bool{}
	for _, u := range uses {
		model := modelName(u.model)
		if isNonUserModel(model) {
			continue
		}
		m.Uses++
		m.ByModel[model]++
		when := time.UnixMilli(u.ms).In(loc)
		days[when.Format(time.DateOnly)] = true
		month := when.Format("2006-01")
		if months[month] == nil {
			months[month] = map[string]int{}
		}
		months[month][model]++
	}
	if m.Uses == 0 {
		return nil
	}
	m.Top = top(m.ByModel)
	m.ByMonth = months
	m.Days = len(days)
	for month, counts := range months {
		m.TopByMonth[month] = top(counts)
	}
	return m
}

// summarizeSignals adds up the signals an agent supports.
func summarizeSignals(agent string, sessions []session) map[string]int {
	supported := signalSupport[agent]
	if len(supported) == 0 {
		return nil
	}
	out := map[string]int{}
	for _, name := range supported {
		out[name] = 0
	}
	for _, s := range sessions {
		add := func(name string, n int) {
			if _, ok := out[name]; ok {
				out[name] += n
			}
		}
		add(SignalInterrupted, s.pain.interrupted)
		add(SignalErrorTurns, s.pain.errorTurns)
		add(SignalToolCalls, s.pain.toolCalls)
		add(SignalToolErrors, s.pain.toolErrors)
		add(SignalCancelled, s.pain.cancelled)
		if s.pain.unfinished {
			add(SignalUnfinished, 1)
		}
		times := slices.Sorted(slices.Values(s.times))
		for i := 1; i < len(times); i++ {
			if times[i]-times[i-1] >= LongGap.Milliseconds() {
				add(SignalLongGaps, 1)
			}
		}
	}
	return out
}

// unavailableSignals names the signals an agent cannot supply.
func unavailableSignals(agent string) []string {
	var out []string
	for _, name := range Signals {
		if !slices.Contains(signalSupport[agent], name) {
			out = append(out, "signals."+name)
		}
	}
	return out
}

// Overlap compares sessions' active windows: the stretches of a session's
// records with no pause longer than FocusGap. Two sessions overlap when
// their windows share time; touching ends do not count.
type Overlap struct {
	ActiveMinutes int `json:"active_minutes"`
	SerialMinutes int `json:"serial_minutes"`
	// SerialPercent is the share of active time with exactly one session
	// active, rounded to a whole percent.
	SerialPercent  int `json:"serial_percent"`
	OverlapMinutes int `json:"overlap_minutes"`
	// ParallelMinutes is active minutes with TeamMinSessions (3+) sessions
	// running concurrently.
	ParallelMinutes   int `json:"parallel_minutes"`
	CrossAgentMinutes int `json:"cross_agent_minutes"`
	MaxSessions       int `json:"max_concurrent_sessions"`
	MaxAgents         int `json:"max_concurrent_agents"`
	Sessions          int `json:"sessions_with_windows"`
	Overlapping       int `json:"overlapping_sessions"`
	CrossAgent        int `json:"cross_agent_overlapping_sessions"`
	// ByAgent counts, per agent, its sessions with windows and how many of
	// them overlapped any other session or another agent's session.
	ByAgent map[string]OverlapCount `json:"by_agent"`
}

// OverlapCount is one agent's share of Overlap.
type OverlapCount struct {
	Sessions    int `json:"sessions_with_windows"`
	Overlapping int `json:"overlapping_sessions"`
	CrossAgent  int `json:"cross_agent_overlapping_sessions"`
}

type taggedSession struct {
	agent string
	s     session
}

// windows splits a session's records at pauses longer than FocusGap.
func windows(times []int64) [][2]int64 {
	times = slices.Sorted(slices.Values(times))
	var out [][2]int64
	for i := 0; i < len(times); {
		j := i
		for j+1 < len(times) && times[j+1]-times[j] <= FocusGap.Milliseconds() {
			j++
		}
		if times[j] > times[i] {
			out = append(out, [2]int64{times[i], times[j]})
		}
		i = j + 1
	}
	return out
}

func computeOverlap(all []taggedSession) *Overlap {
	type edge struct {
		at    int64
		delta int
		id    int
	}
	var edges []edge
	o := &Overlap{ByAgent: map[string]OverlapCount{}}
	for id, t := range all {
		w := windows(t.s.times)
		if len(w) == 0 {
			continue
		}
		o.Sessions++
		c := o.ByAgent[t.agent]
		c.Sessions++
		o.ByAgent[t.agent] = c
		for _, x := range w {
			edges = append(edges, edge{x[0], 1, id}, edge{x[1], -1, id})
		}
	}
	if len(edges) == 0 {
		return nil
	}
	// Ends sort before starts at the same instant, so touching windows do
	// not overlap; then by session for a stable order.
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].at != edges[j].at {
			return edges[i].at < edges[j].at
		}
		if edges[i].delta != edges[j].delta {
			return edges[i].delta < edges[j].delta
		}
		return edges[i].id < edges[j].id
	})
	active := map[int]int{}
	overlapping, cross := map[int]bool{}, map[int]bool{}
	var activeMS, overlapMS, parallelMS, crossMS int64
	for i, e := range edges {
		if e.delta > 0 {
			active[e.id]++
		} else if active[e.id]--; active[e.id] == 0 {
			delete(active, e.id)
		}
		if i+1 == len(edges) || edges[i+1].at == e.at {
			continue
		}
		span := edges[i+1].at - e.at
		agents := map[string]int{}
		for id := range active {
			agents[all[id].agent]++
		}
		o.MaxSessions, o.MaxAgents = max(o.MaxSessions, len(active)), max(o.MaxAgents, len(agents))
		if len(active) > 0 {
			activeMS += span
		}
		if len(active) > 1 {
			overlapMS += span
			for id := range active {
				overlapping[id] = true
				if len(agents) > 1 {
					cross[id] = true
				}
			}
		}
		if len(active) >= TeamMinSessions {
			parallelMS += span
		}
		if len(agents) > 1 {
			crossMS += span
		}
	}
	minute := time.Minute.Milliseconds()
	o.ActiveMinutes, o.OverlapMinutes, o.ParallelMinutes, o.CrossAgentMinutes = int(activeMS/minute), int(overlapMS/minute), int(parallelMS/minute), int(crossMS/minute)
	o.SerialMinutes = int((activeMS - overlapMS) / minute)
	if activeMS > 0 {
		o.SerialPercent = int(((activeMS-overlapMS)*100 + activeMS/2) / activeMS)
	}
	o.Overlapping, o.CrossAgent = len(overlapping), len(cross)
	for id := range overlapping {
		c := o.ByAgent[all[id].agent]
		c.Overlapping++
		if cross[id] {
			c.CrossAgent++
		}
		o.ByAgent[all[id].agent] = c
	}
	return o
}

// event is one timed record in a session, kept for timing signals only:
// 'u' the person's message, 'a' agent text, 't' a tool call, 'e' the
// agent's end-of-turn record. steer marks a message the log says was sent
// while the agent worked.
type event struct {
	ms    int64
	kind  byte
	steer bool
}

// Attention timing. A turn runs from the person's message to the agent's
// last text, tool call or end record before the person's next (non-steer)
// message; the wait is from that turn end to that next message. Turns with
// no agent record, and a session's last turn, are not measured.
//
//   - steered_messages: messages sent while the agent was still working.
//     Claude Code marks them itself (queued commands, mid-turn messages)
//     and Cursor sets isSteer; for Codex, Pi and Kimi, a message counts when
//     it arrives after a turn started and before the agent's end record.
//   - quick_returns: waits of QuickReturn or less (the person was at the
//     window when the agent finished).
//   - long_waits: waits of LongWait or more that also outlast the turn.
const (
	QuickReturn = 2 * time.Minute
	LongWait    = 10 * time.Minute
)

// steerSupport is how each agent's log shows steering: "marked" (the log
// flags it), "ends" (inferred from end-of-turn records), or absent.
var steerSupport = map[string]string{"claude": "marked", "cursor": "marked", "codex": "ends", "pi": "ends", "kimi": "ends"}

// Attention is the timing of turns and the person's returns.
type Attention struct {
	Turns         int  `json:"turns_measured"`
	Steered       *int `json:"steered_messages,omitempty"`
	QuickReturns  int  `json:"quick_returns"`
	LongWaits     int  `json:"long_waits"`
	MedianTurnSec int  `json:"median_turn_seconds"`
	MedianWaitSec int  `json:"median_wait_seconds"`
}

func median(values []int64) int64 {
	if len(values) == 0 {
		return 0
	}
	sorted := slices.Sorted(slices.Values(values))
	return sorted[(len(sorted)-1)/2]
}

// turnTimes walks one session's events into steered count, turn lengths
// and waits.
func turnTimes(events []event, steer string) (steered int, turns, waits []int64) {
	var start, end int64
	open, working := false, false
	for _, e := range events {
		switch e.kind {
		case 'u':
			isSteer := steer == "marked" && e.steer || steer == "ends" && working
			if isSteer {
				steered++
				continue
			}
			if open && end > 0 {
				turns, waits = append(turns, end-start), append(waits, e.ms-end)
			}
			start, end, open, working = e.ms, 0, true, true
		case 'a', 't':
			if open {
				end = e.ms
			}
		case 'e':
			if open {
				end = e.ms
			}
			working = false
		}
	}
	return
}

func summarizeAttention(agent string, sessions []session) *Attention {
	var turns, waits []int64
	steered, any := 0, false
	for _, s := range sessions {
		if len(s.events) == 0 {
			continue
		}
		any = true
		n, t, w := turnTimes(s.events, steerSupport[agent])
		steered += n
		turns, waits = append(turns, t...), append(waits, w...)
	}
	if !any {
		return nil
	}
	a := &Attention{Turns: len(turns), MedianTurnSec: int(median(turns) / 1000), MedianWaitSec: int(median(waits) / 1000)}
	if steerSupport[agent] != "" {
		a.Steered = &steered
	}
	for i, w := range waits {
		if w <= QuickReturn.Milliseconds() {
			a.QuickReturns++
		}
		if w >= LongWait.Milliseconds() && w > turns[i] {
			a.LongWaits++
		}
	}
	return a
}

// Projects groups sessions by working folder, across agents, to find work
// that kept coming back. The folder is reduced to a SHA-256 hash in memory
// as it is read and never written out; only counts and day spans are.
// Claude Code, Codex and Pi record the folder; Cursor records a workspace
// ID, which groups only Cursor conversations.
//
//   - restarted: a folder with two or more sessions.
//   - multi_day: a folder with sessions on two or more different days;
//     day_spans lists, longest first, how many calendar days each spans.
type Projects struct {
	Sessions         int   `json:"sessions_with_folder"`
	Folders          int   `json:"folders"`
	Restarted        int   `json:"restarted_folders"`
	MultiDay         int   `json:"multi_day_folders"`
	MultiDaySessions int   `json:"sessions_in_multi_day_folders"`
	DaySpans         []int `json:"day_spans"`
}

// OfflineGap is the silence across every agent after a session's last
// record that counts as the person going offline.
const OfflineGap = 6 * time.Hour

// Offline is sessions whose last activity was followed by OfflineGap of no
// activity from any agent, and how many of those had their folder pick up
// again the next calendar day. It is inferred from agent activity alone:
// the Mac's sleep log is not read.
type Offline struct {
	GapHours        int `json:"offline_gap_hours"`
	EndsBefore      int `json:"session_ends_before_offline"`
	ResumedNextDay  int `json:"resumed_next_day_same_folder"`
	WithFolder      int `json:"ends_with_folder"`
	ResumedLaterDay int `json:"resumed_later_same_folder"`
}

// Reexplain compares each session's first message with the person's
// median message length, by word count only. A long opening is at least
// LongOpeningFactor times the median and at least LongOpeningWords words.
// A continuation is a session whose folder had an earlier session.
type Reexplain struct {
	MedianWords             int `json:"median_message_words"`
	FirstMessages           int `json:"first_messages"`
	LongOpenings            int `json:"long_openings"`
	Continuations           int `json:"continuation_sessions"`
	ContinuationLongOpening int `json:"continuation_long_openings"`
	Fresh                   int `json:"fresh_sessions"`
	FreshLongOpening        int `json:"fresh_long_openings"`
}

const (
	LongOpeningFactor = 3
	LongOpeningWords  = 50
)

// Habits holds the cross-agent timing signals.
type Habits struct {
	Projects  *Projects  `json:"projects,omitempty"`
	Offline   *Offline   `json:"offline,omitempty"`
	Reexplain *Reexplain `json:"reexplain,omitempty"`
}

func bounds(times []int64) (int64, int64) {
	if len(times) == 0 {
		return 0, 0
	}
	return slices.Min(times), slices.Max(times)
}

func computeHabits(all []taggedSession, loc *time.Location) *Habits {
	h := &Habits{}
	day := func(ms int64) string { return time.UnixMilli(ms).In(loc).Format(time.DateOnly) }
	dayNum := func(ms int64) int {
		t := time.UnixMilli(ms).In(loc)
		return int(time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).Unix() / 86400)
	}

	// Sessions in start order, then agent, for a stable walk.
	order := make([]int, 0, len(all))
	for i, t := range all {
		if len(t.s.times) > 0 {
			order = append(order, i)
		}
	}
	sort.SliceStable(order, func(i, j int) bool {
		a, _ := bounds(all[order[i]].s.times)
		b, _ := bounds(all[order[j]].s.times)
		if a != b {
			return a < b
		}
		return all[order[i]].agent < all[order[j]].agent
	})

	// Projects.
	type folder struct {
		sessions int
		days     map[string]bool
		first    int64
		last     int64
	}
	folders := map[string]*folder{}
	for _, i := range order {
		s := all[i].s
		if s.project == "" {
			continue
		}
		f := folders[s.project]
		if f == nil {
			f = &folder{days: map[string]bool{}}
			f.first, f.last = bounds(s.times)
			folders[s.project] = f
		}
		f.sessions++
		lo, hi := bounds(s.times)
		f.first, f.last = min(f.first, lo), max(f.last, hi)
		for _, ms := range s.times {
			f.days[day(ms)] = true
		}
	}
	if len(folders) > 0 {
		p := &Projects{Folders: len(folders), DaySpans: []int{}}
		for _, f := range folders {
			p.Sessions += f.sessions
			if f.sessions > 1 {
				p.Restarted++
			}
			if len(f.days) > 1 {
				p.MultiDay++
				p.MultiDaySessions += f.sessions
				p.DaySpans = append(p.DaySpans, dayNum(f.last)-dayNum(f.first)+1)
			}
		}
		sort.Sort(sort.Reverse(sort.IntSlice(p.DaySpans)))
		h.Projects = p
	}

	// Offline: every record time across agents, sorted.
	var everything []int64
	for _, t := range all {
		everything = append(everything, t.s.times...)
	}
	slices.Sort(everything)
	if len(everything) > 0 {
		o := &Offline{GapHours: int(OfflineGap / time.Hour)}
		for _, i := range order {
			s := all[i].s
			_, end := bounds(s.times)
			k, _ := slices.BinarySearch(everything, end+1)
			if k < len(everything) && everything[k]-end < OfflineGap.Milliseconds() {
				continue // something else happened soon after
			}
			o.EndsBefore++
			if s.project == "" {
				continue
			}
			o.WithFolder++
			next, later := false, false
			for _, j := range order {
				t := all[j].s
				start, _ := bounds(t.times)
				if t.project != s.project || start <= end {
					continue
				}
				if dayNum(start) == dayNum(end)+1 {
					next = true
				} else if dayNum(start) > dayNum(end)+1 {
					later = true
				}
			}
			if next {
				o.ResumedNextDay++
			} else if later {
				o.ResumedLaterDay++
			}
		}
		h.Offline = o
	}

	// Reexplaining.
	var words []int64
	for _, t := range all {
		for _, w := range t.s.userWords {
			words = append(words, int64(w))
		}
	}
	if len(words) > 0 {
		m := median(words)
		r := &Reexplain{MedianWords: int(m)}
		seen := map[string]bool{}
		for _, i := range order {
			s := all[i].s
			if len(s.userWords) == 0 {
				continue
			}
			r.FirstMessages++
			long := s.userWords[0] >= LongOpeningWords && int64(s.userWords[0]) >= LongOpeningFactor*m
			if long {
				r.LongOpenings++
			}
			switch {
			case s.project != "" && seen[s.project]:
				r.Continuations++
				if long {
					r.ContinuationLongOpening++
				}
			case s.project != "":
				r.Fresh++
				if long {
					r.FreshLongOpening++
				}
			}
			if s.project != "" {
				seen[s.project] = true
			}
		}
		h.Reexplain = r
	}
	if h.Projects == nil && h.Offline == nil && h.Reexplain == nil {
		return nil
	}
	return h
}

// projectKey hashes a working folder (or workspace ID) as it is read; the
// raw value is never stored or written out.
func projectKey(kind, value string) string {
	if strings.TrimSpace(value) == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(kind + "\x00" + value))
	return hex.EncodeToString(sum[:])
}
