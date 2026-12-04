package threadrunner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"fennec/internal/board"
	"fennec/internal/chatlog"
	"fennec/internal/ingestion"
)

// The board patrol (FEN-334) is Fennec's first ingestion. Its source is the
// board itself: every 5 minutes it looks over a project's running threads
// with cheap checks only (no model call) and wakes the project's owner agent
// only for what is abnormal:
//
//   - stuck: the agent says it is working but nothing was written for long;
//   - gone: the thread is running but its session's process is not;
//   - permission: the agent waits on a prompt the scheduler did not hand on;
//   - ended: its turn is over (an API error, an interrupt) but it never
//     reported; the patrol nudges it itself (patrol_ended.go, FEN-446);
//   - looping: the same error keeps coming back in its session;
//   - conflict: another running thread works in the same directory.
//
// Stalled tasks repeat once per patrol-sized stage of the stall; other
// findings repeat when their status or last activity changes. When all is
// well it emits nothing. Threads going to review / needs you / failed keep
// their immediate thread events (main_events.go); this only watches the
// ones that are running.

// PatrolName is the board patrol's ingestion name.
const PatrolName = "board-patrol"

// Patrol thresholds.
var (
	PatrolCadence = 5 * time.Minute
	// PatrolStuckAfter: a working agent that wrote nothing for this long.
	PatrolStuckAfter = 20 * time.Minute
	// PatrolCommandStuckAfter: a working agent with a command still running
	// that wrote nothing for this long.
	PatrolCommandStuckAfter = time.Hour
	// PatrolGoneAfter: how old a run must be before a missing session counts
	// (a launch may still be on its way into the listing).
	PatrolGoneAfter = 5 * time.Minute
	// PatrolAskingAfter: an agent blocked on a prompt this long while the
	// thread still shows running.
	PatrolAskingAfter = 3 * time.Minute
	// PatrolRepeats: the same error this many times among the last
	// patrolRecentResults tool results is a loop.
	PatrolRepeats = 3
)

const (
	patrolRecentResults = 12
	patrolTailBytes     = 256 << 10
	patrolLoopWindow    = 30 * time.Minute
)

// SessionTail reads the end of a session's own log (chatlog.Reader.Tail).
type SessionTail interface {
	Tail(address, sessionID string, n int64) (time.Time, []byte, error)
}

// PendingLog reads what a session's agent still has under way
// (chatlog.Reader.Pending); a SessionTail that is one gives the patrol the
// same reading the scheduler stalls on, for every agent (FEN-937).
type PendingLog interface {
	Pending(address, sessionID string, started time.Time) (chatlog.Pending, error)
}

// runningCommand is the command still running in a session: a tool call
// with no result yet, else the newest background task (its call returned
// at once, so it has no open call). It comes from chatlog.Pending, which
// reads Claude Code, Codex, Kimi Code and Antigravity logs alike; before
// FEN-937 only Claude Code's tool calls were read here, so a Codex or Kimi
// agent in the middle of a command was reported as running nothing.
// checked: the whole log was read, background tasks included. A log that
// can only be tailed is read from its tail, which misses what started
// before it.
func (p Patrol) runningCommand(s Session, started time.Time, tail []byte) (tool string, since time.Time, task *chatlog.BackgroundTask, checked bool) {
	var pending chatlog.Pending
	if l, ok := p.Log.(PendingLog); ok && s.State == "live" {
		if read, err := l.Pending(s.Address, s.ID, started); err == nil && read.Checked {
			pending, checked = read, true
		}
	}
	if !checked && tail != nil {
		pending, _ = chatlog.ReadPending(bytes.NewReader(tail), "", started)
	}
	tool, since, task = pending.Running()
	return tool, since, task, checked
}

// Patrol is one project's board patrol.
type Patrol struct {
	Store   board.Store
	Project string
	// Sessions lists this computer's agent sessions (Executor.List).
	Sessions func(context.Context) ([]Session, error)
	// Log reads session logs; nil skips the log checks.
	Log SessionTail
	Now func() time.Time
}

func (p Patrol) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// Spec registers the patrol: every 5 minutes, at most 2 minutes a run; a run
// that reads no threads for an hour while the project usually has some is
// suspicious.
func (p Patrol) Spec() ingestion.Spec {
	return ingestion.Spec{Name: PatrolName, Project: p.Project, Title: "Task recovery", Cadence: PatrolCadence,
		MaxRun: 2 * time.Minute, ProbeTimeout: 10 * time.Second, IdleAfter: time.Hour}
}

// Probe checks the patrol's dependencies: the board and the session listing.
func (p Patrol) Probe(ctx context.Context) error {
	if _, err := p.Store.Project(p.Project); err != nil {
		return fmt.Errorf("board: %w", err)
	}
	if _, err := p.Sessions(ctx); err != nil {
		return fmt.Errorf("session listing: %w", err)
	}
	return nil
}

// Finding is something abnormal about one running thread.
type Finding struct {
	Ref    string
	Number int
	Kind   string // stuck, gone, permission, ended, looping, conflict
	// Short is the Ingestions feed's form, e.g. "stuck 12 min".
	Short string
	// Detail is the full sentence for the owner agent.
	Detail string
	// Activity is the thread's last activity; with the kind and status it
	// is the dedup key.
	Activity time.Time
	// Error is the repeated error, for a loop.
	Error string
	// Other is the other thread of a conflict.
	Other string
	// Minutes (stuck, waiting, running) and Count (repeats), for people.
	Minutes int
	Count   int
	// Running is the command still running in its session (a tool call
	// with no result yet), "" when none.
	Running string
	// Why an ended turn ended (EndedAPIError, …).
	Why string
	// SameError counts consecutive ended turns in the streak that failed with
	// the same normalized error without doing any work (FEN-612).
	SameError int
}

func (f Finding) key(status string, now time.Time) string {
	k := f.Kind + "|" + status + "|" + strconv.FormatInt(f.Activity.Unix(), 10)
	if f.Kind == "stuck" {
		k += "|" + strconv.FormatInt(int64(now.Sub(f.Activity)/PatrolCadence), 10)
	}
	if f.Other != "" {
		k += "|" + f.Other
	}
	return k
}

// Run is one patrol pass. Items is how many of the project's threads it read.
func (p Patrol) Run(ctx context.Context) (ingestion.Result, error) {
	proj, err := p.Store.Project(p.Project)
	if err != nil {
		return ingestion.Result{}, err
	}
	list, err := p.Store.Requests(p.Project)
	if err != nil {
		return ingestion.Result{}, err
	}
	var running []board.Summary
	for _, r := range list {
		if r.Status == board.Working && len(r.Runs) > 0 && r.Runs[len(r.Runs)-1].State == "running" {
			running = append(running, r)
		}
	}
	res := ingestion.Result{Items: len(list)}
	followedUp, err := p.Store.FollowUpNeedsYou(p.Project, PatrolName, p.now())
	if err != nil {
		return res, err
	}
	if len(running) == 0 {
		res.Output = fmt.Sprintf("%d threads, none running", len(list))
		res.Counts = map[string]int{"threads": len(list)}
		if followedUp {
			res.Output += "; following up on unanswered requests"
			res.Counts["needs_you_wakes"] = 1
		}
		// Forget earlier findings: those threads are no longer running.
		_, err := p.Store.DedupFindings(p.Project, map[string]string{})
		return res, err
	}
	sessions, err := p.Sessions(ctx)
	if err != nil {
		return res, fmt.Errorf("session listing: %w", err)
	}
	findings := p.Check(ctx, proj, running, sessions)
	current := map[string]string{}
	byRef := map[string]Finding{}
	status := map[string]string{}
	for _, r := range running {
		status[fmt.Sprintf("%s-%d", proj.Key, r.Number)] = r.Status
	}
	for _, f := range findings {
		current[f.Ref] = f.key(status[f.Ref], p.now())
		byRef[f.Ref] = f
	}
	fresh, err := p.Store.DedupFindings(p.Project, current)
	if err != nil {
		return res, err
	}
	var told []string
	for _, ref := range fresh {
		f := byRef[ref]
		if f.Kind == "ended" {
			did, err := p.handleEnded(proj, f)
			if err != nil {
				return res, err
			}
			told = append(told, ref+" "+f.Short+" ("+did+")")
			continue
		}
		if err := p.report(proj, f); err != nil {
			return res, err
		}
		told = append(told, ref+" "+f.Short)
	}
	res.Output = fmt.Sprintf("%d threads, %d running, %d abnormal", len(list), len(running), len(findings))
	res.Counts = map[string]int{"threads": len(list), "running": len(running), "abnormal": len(findings), "reported": len(fresh)}
	if followedUp {
		res.Output += "; following up on unanswered requests"
		res.Counts["needs_you_wakes"] = 1
	}
	if len(told) > 0 {
		res.Output += "; reported: " + strings.Join(told, ", ")
	}
	return res, nil
}

// Check finds what is abnormal about the running threads, at most one
// finding per thread (the most serious).
func (p Patrol) Check(ctx context.Context, proj board.Project, running []board.Summary, sessions []Session) []Finding {
	now := p.now()
	byID := map[string]Session{}
	for _, s := range sessions {
		// A reused thread session can have a finished terminal beside its
		// live one; live wins.
		if old, ok := byID[s.ID]; ok && old.State == "live" && s.State != "live" {
			continue
		}
		byID[s.ID] = s
	}
	var out []Finding
	dirs := map[string][]string{} // cwd → refs of running threads in it
	for _, r := range running {
		if ctx.Err() != nil {
			break
		}
		ref := fmt.Sprintf("%s-%d", proj.Key, r.Number)
		run := r.Runs[len(r.Runs)-1]
		// Sessions of runs elsewhere (a Mac) are not in this listing.
		if r.RunLocation != "" && r.RunLocation != p.Store.Role {
			continue
		}
		s, listed := byID[r.ExecutionSession()]
		activity := run.Started
		if m, ok := board.LastAgentMessage(r.Request); ok && m.At.After(activity) {
			activity = m.At
		}
		if listed && s.StatusAt.After(activity) {
			activity = s.StatusAt
		}
		var tail []byte
		if listed && s.State == "live" && p.Log != nil {
			if at, data, err := p.Log.Tail(s.Address, s.ID, patrolTailBytes); err == nil {
				if at.After(activity) {
					activity = at
				}
				tail = data
			}
		}
		var tool string
		var since time.Time
		var task *chatlog.BackgroundTask
		checked := false
		if listed {
			tool, since, task, checked = p.runningCommand(s, run.Started, tail)
		}
		// A background task writing output is making progress.
		progress := ""
		if task != nil && !task.Updated.IsZero() {
			if task.Updated.After(activity) && !task.Updated.After(now) {
				activity = task.Updated
			}
			progress = fmt.Sprintf(" Its output last changed %s ago.", minutes(now.Sub(task.Updated)))
		}
		f := Finding{Ref: ref, Number: r.Number, Activity: activity}
		var ended TurnEnd
		isEnded := false
		if listed {
			ended, isEnded = turnEnded(s, tail)
		}
		switch {
		case (!listed || s.State != "live") && now.Sub(run.Started) >= PatrolGoneAfter:
			f.Kind, f.Short, f.Minutes = "gone", "process gone", mins(now.Sub(run.Started))
			what := "is not in the session listing"
			if listed {
				what = "has " + s.State
			}
			f.Detail = fmt.Sprintf("%s shows running, but its session %s %s %s after the run started; nothing will move it on.", ref, r.ExecutionSession(), what, minutes(now.Sub(run.Started)))
		case listed && asking(s.Status) && now.Sub(s.StatusAt) >= PatrolAskingAfter:
			f.Kind, f.Short, f.Minutes = "permission", "waiting on "+orWord(s.Kind, "a prompt")+" "+minutes(now.Sub(s.StatusAt)), mins(now.Sub(s.StatusAt))
			f.Detail = fmt.Sprintf("%s's agent has been waiting on %s in its session for %s, but the thread still shows running", ref, orWord(s.Kind, "a prompt"), minutes(now.Sub(s.StatusAt)))
			if s.Msg != "" {
				f.Detail += ": " + s.Msg
			}
			f.Detail += "."
		case isEnded && now.Sub(ended.At) >= ended.wait():
			endedFinding(&f, ended, now)
		case tool != "" && !since.IsZero() && now.Sub(since) >= PatrolCommandStuckAfter:
			f.Kind, f.Activity, f.Running = "stuck", since, tool
			f.Minutes = mins(now.Sub(since))
			f.Short = "command running " + minutes(now.Sub(since))
			f.Detail = fmt.Sprintf("%s has a command still running after %s: %s.%s Check whether it is making progress before intervening.", ref, minutes(now.Sub(since)), tool, progress)
		default:
			if e, n, at := RepeatedError(tail); n >= PatrolRepeats && now.Sub(at) <= patrolLoopWindow {
				f.Kind, f.Short, f.Error, f.Count = "looping", fmt.Sprintf("same error %d×", n), e, n
				f.Detail = fmt.Sprintf("%s's agent hit the same error %d times in its last %d tool results (latest %s ago).", ref, n, patrolRecentResults, minutes(now.Sub(at)))
			} else if after := patrolStuckAfter(tool != ""); listed && s.Status == "working" && now.Sub(activity) >= after {
				f.Kind, f.Short, f.Minutes, f.Running = "stuck", "stuck "+minutes(now.Sub(activity)), mins(now.Sub(activity)), tool
				f.Detail = fmt.Sprintf("%s's agent reports working but has written nothing for %s (last activity %s).", ref, minutes(now.Sub(activity)), board.LocalTime(activity, proj.Location(), "15:04"))
				switch {
				case tool != "":
					f.Detail += fmt.Sprintf(" A command is still running in its session, started %s ago: %s.%s", minutes(now.Sub(since)), tool, progress)
				case tail != nil && checked:
					f.Detail += " No command or background task is running in its session."
				case tail != nil:
					f.Detail += " No foreground command is running in its session; its background tasks were not checked."
				}
			}
		}
		if listed && s.State == "live" && s.Cwd != "" {
			dirs[s.Cwd] = append(dirs[s.Cwd], ref)
		}
		if f.Kind != "" {
			out = append(out, f)
		}
	}
	// Two running threads in one working directory edit the same files.
	has := map[string]bool{}
	for _, f := range out {
		has[f.Ref] = true
	}
	var cwds []string
	for d := range dirs {
		cwds = append(cwds, d)
	}
	sort.Strings(cwds)
	for _, d := range cwds {
		refs := dirs[d]
		if len(refs) < 2 {
			continue
		}
		for i, ref := range refs {
			if has[ref] {
				continue
			}
			others := append(append([]string{}, refs[:i]...), refs[i+1:]...)
			n, _ := strconv.Atoi(ref[strings.LastIndex(ref, "-")+1:])
			out = append(out, Finding{Ref: ref, Number: n, Kind: "conflict", Short: "same checkout as " + strings.Join(others, ", "),
				Detail: fmt.Sprintf("%s and %s are running in the same directory %s, so they change the same files.", ref, strings.Join(others, ", "), d),
				Other:  strings.Join(others, ","), Activity: time.Unix(0, 0)})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Number < out[j].Number })
	return out
}

func patrolStuckAfter(commandRunning bool) time.Duration {
	if commandRunning {
		return PatrolCommandStuckAfter
	}
	return PatrolStuckAfter
}

func orWord(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return "a " + s + " prompt"
}

func mins(d time.Duration) int { return int(d.Round(time.Minute) / time.Minute) }

func minutes(d time.Duration) string {
	m := int(d.Round(time.Minute) / time.Minute)
	if m >= 120 {
		return fmt.Sprintf("%d h", m/60)
	}
	return fmt.Sprintf("%d min", m)
}

// report records a finding in the Ingestions feed and wakes the owner agent
// with what it needs to act: the finding, the thread's original request and
// its agent's last message.
func (p Patrol) report(proj board.Project, f Finding) error {
	if _, err := p.Store.AddIngestionEvent(p.Project, board.IngestionEvent{Ingestion: PatrolName, Kind: board.IngestionFinding,
		Ref: f.Ref, Number: f.Number, Text: f.Ref + " " + f.Short, Code: f.Kind, Minutes: f.Minutes, Count: f.Count, Other: f.Other}); err != nil {
		return err
	}
	r, err := p.Store.Request(p.Project, f.Number)
	if err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Board patrol: %s %s\n\n", f.Ref, f.Short)
	fmt.Fprintf(&b, "%s\n\n", f.Detail)
	fmt.Fprintf(&b, "Thread: %s · %s · status %s", f.Ref, r.Title, r.Status)
	if r.Agent != "" {
		fmt.Fprintf(&b, " · agent %s", r.Agent)
	}
	if n := len(r.Runs); n > 0 {
		fmt.Fprintf(&b, " · run started %s", board.LocalTime(r.Runs[n-1].Started, proj.Location(), "2006-01-02 15:04"))
	}
	b.WriteString("\n")
	if f.Error != "" {
		label := "The repeated error"
		if f.Kind == "ended" {
			label = "What its last turn ended with"
		}
		fmt.Fprintf(&b, "\n%s:\n```\n%s\n```\n", label, f.Error)
	}
	if f.Kind == "ended" && r.Recovery != nil {
		fmt.Fprintf(&b, "\n%s", board.RecoveryLines(r.Recovery, proj.Location()))
	}
	if f.Kind == "stuck" {
		b.WriteString("\nBefore a nudge, check what it is waiting on: a native background task, its output, or a scheduled wakeup that will resume it is a valid wait; leave it while that wait is alive or its output still advances. Never tell the agent to replace a native background wait with a foreground or more frequent polling loop; if a nudge is needed, ask for its status and let it keep the existing wait.\n")
	}
	if f.Kind == "ended" {
		b.WriteString("\nDo not send another identical follow-up to this session. First investigate the root cause of the error (for example gateway/magpie logs or the session state). If the session itself is broken or keeps failing with the same error, close this thread and open a fresh thread to continue with the original request, context, and progress instead of retrying the broken session in place. Only ask the person when the error requires something only they can provide (credits, a login, a decision).\n")
	}
	if bg, images := board.Background(r); bg != "" {
		fmt.Fprintf(&b, "\nWhat was asked (the thread's original request):\n%s\n", clip(bg, 3000))
		for _, a := range images {
			fmt.Fprintf(&b, "[image %s]\n", a.ID)
		}
	}
	if m, ok := board.LastAgentMessage(r); ok {
		fmt.Fprintf(&b, "\nIts agent's last message (%s):\n%s\n", board.LocalTime(m.At, proj.Location(), "15:04"), clip(m.Body, 3000))
		if refs := board.PreviewsJSON(m.Previews); refs != "" {
			fmt.Fprintf(&b, "Its previews (pass as is to post or thread ask): %s\n", refs)
		}
	} else {
		b.WriteString("\nIts agent has not written to the thread yet.\n")
	}
	_, err = p.Store.WakeOwner(p.Project, board.OwnerWake{Ingestion: PatrolName, Kind: f.Kind, Ref: f.Ref, Number: f.Number, Finding: f.Short,
		Minutes: f.Minutes, Count: f.Count, Other: f.Other, Running: f.Running}, b.String())
	return err
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

var (
	volatileHex    = regexp.MustCompile(`\b(0x)?[0-9a-f]{7,}\b`)
	volatileNumber = regexp.MustCompile(`\d+`)
)

// normalizeError makes errors that differ only in numbers, hashes or
// spacing compare equal.
func normalizeError(s string) string {
	s = strings.ToLower(strings.Join(strings.Fields(s), " "))
	s = volatileHex.ReplaceAllString(s, "#")
	s = volatileNumber.ReplaceAllString(s, "#")
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300])
	}
	return s
}

// RepeatedError looks at the last tool results in a Claude Code log's tail:
// it returns the newest error, how often it (or one differing only in
// numbers) appears among the last results, and when it last did.
func RepeatedError(tail []byte) (string, int, time.Time) {
	type result struct {
		err  bool
		text string
		at   time.Time
	}
	var results []result
	for _, line := range bytes.Split(tail, []byte("\n")) {
		if !bytes.Contains(line, []byte(`"tool_result"`)) {
			continue
		}
		var entry struct {
			Timestamp time.Time `json:"timestamp"`
			Message   struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &entry) != nil {
			continue // the first line of a tail is usually cut
		}
		var parts []struct {
			Type    string          `json:"type"`
			IsError bool            `json:"is_error"`
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(entry.Message.Content, &parts) != nil {
			continue
		}
		for _, part := range parts {
			if part.Type == "tool_result" {
				results = append(results, result{err: part.IsError, text: resultText(part.Content), at: entry.Timestamp})
			}
		}
	}
	if len(results) > patrolRecentResults {
		results = results[len(results)-patrolRecentResults:]
	}
	newest := -1
	for i := len(results) - 1; i >= 0; i-- {
		if results[i].err {
			newest = i
			break
		}
	}
	if newest < 0 {
		return "", 0, time.Time{}
	}
	want := normalizeError(results[newest].text)
	n := 0
	for _, r := range results {
		if r.err && normalizeError(r.text) == want {
			n++
		}
	}
	return clip(strings.TrimSpace(results[newest].text), 1500), n, results[newest].at
}

func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var out []string
		for _, p := range parts {
			if p.Text != "" {
				out = append(out, p.Text)
			}
		}
		return strings.Join(out, "\n")
	}
	return ""
}
