package threadrunner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"fennec/internal/board"
)

// The board patrol's "ended" finding (FEN-446): a working thread whose
// agent's turn is over although it never reported, so it sits at its prompt
// and nothing will move it on. FEN-384 was the case: its Claude Code turn
// ended with "API Error: Connection lost mid-response" and herdr-core then
// reported the session as "error". The scheduler only stalls done / idle
// agents and the patrol only looked at working (stuck), blocked (permission)
// and missing (gone) ones, so an errored session was invisible to both.
//
// The patrol sees it from either side:
//   - herdr-core says "error" (its message is the error), for any agent;
//   - Claude Code's log ends with an API error or an interrupted turn.
//
// A turn that simply finished is not one: an agent waiting on background
// work ends its turn on purpose (FEN-445 was nudged that way on the first
// day), and a done / idle agent is the scheduler's stall.
//
// Its action is the patrol's own: it types a follow-up into the session
// (Store.FollowUp, the same as a person's reply while the agent works) and
// records the finding and the action in the Ingestions feed. When the agent
// keeps ending its turns that way without getting any work done, or after
// PatrolNudgesPerRun nudges in one run, it stops nudging and wakes the owner
// agent with the thread as failed to resume.

var (
	// PatrolEndedAfter: how long a turn must have been over. Claude Code
	// retries a dropped connection by itself before it gives up, and a
	// person who is about to type should not be raced.
	PatrolEndedAfter = time.Minute
	// PatrolInterruptedAfter: a person who pressed Esc is usually about to
	// type; give them time first.
	PatrolInterruptedAfter = 10 * time.Minute
	// PatrolNudges: turns in a row that end that way with no work in them
	// before the owner agent is told instead (the first ended turn plus
	// this many failed nudges).
	PatrolNudges = 3
	// PatrolNudgesPerRun caps the patrol's nudges in one run, even when
	// the agent gets some work done between them.
	PatrolNudgesPerRun = 6
)

// Why a turn ended (Finding.Why).
const (
	EndedAPIError    = "api_error"   // Claude Code's synthetic "API Error: …" reply
	EndedInterrupted = "interrupted" // "[Request interrupted by user]"
	EndedAgentError  = "agent_error" // herdr-core status "error" (any agent)
)

// TurnEnd is how an agent's last turn ended.
type TurnEnd struct {
	Why  string
	Text string // the error, or the last words of the turn
	At   time.Time
	// Streak counts the turns in a row that ended this way, each started by
	// a prompt (a nudge) and none doing any work, plus the newest one.
	Streak int
	// SameError counts consecutive turns at the end of the streak that failed
	// with the same normalized error without doing any work (FEN-612).
	SameError int
}

var volatileErrorRe = regexp.MustCompile(`\b(?:pid\s+\d+|after\s+\d+(?:\.\d+)?(?:ms|s|m))\b`)

// sameErrorKey normalizes an error message for repeated-failure matching so
// identical failures match even when whitespace, PIDs, durations, or trailing
// truncation differ (FEN-612).
func sameErrorKey(s string) string {
	s = strings.ToLower(strings.Join(strings.Fields(s), " "))
	if s == "" {
		return ""
	}
	s = volatileErrorRe.ReplaceAllString(s, "")
	s = strings.Join(strings.Fields(s), " ")
	s = strings.TrimRight(s, "….")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200])
	}
	return s
}

// deterministicTurnError reports errors that will deterministically fail again
// if the same session is simply nudged to carry on (FEN-612).
func deterministicTurnError(s string) bool {
	low := strings.ToLower(strings.Join(strings.Fields(s), " "))
	if low == "" {
		return false
	}
	for _, needle := range []string{
		"api error: 400",
		"interactive mode didn't start",
		"never runs it as claude -p",
		"bypass permissions mode and asks to accept",
		"asks to sign in",
		"not signed in",
		"prompt is too long",
	} {
		if strings.Contains(low, needle) {
			return true
		}
	}
	return false
}

type logEntry struct {
	typ      string
	at       time.Time
	apiError bool
	text     string // visible text
	prompt   bool   // a user prompt (not a tool result)
	tool     bool   // a tool call or tool result
	stop     string
}

// logEntries parses the user / assistant entries of a Claude Code log tail,
// skipping its metadata lines (api-request, last-prompt, …), side chains
// and meta prompts.
func logEntries(tail []byte) []logEntry {
	var out []logEntry
	for _, line := range bytes.Split(tail, []byte("\n")) {
		if !bytes.Contains(line, []byte(`"type":"user"`)) && !bytes.Contains(line, []byte(`"type":"assistant"`)) {
			continue
		}
		var e struct {
			Type      string    `json:"type"`
			Timestamp time.Time `json:"timestamp"`
			Sidechain bool      `json:"isSidechain"`
			Meta      bool      `json:"isMeta"`
			APIError  bool      `json:"isApiErrorMessage"`
			Message   struct {
				Content    json.RawMessage `json:"content"`
				StopReason string          `json:"stop_reason"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &e) != nil || e.Sidechain || e.Meta || (e.Type != "user" && e.Type != "assistant") {
			continue // the first line of a tail is usually cut
		}
		le := logEntry{typ: e.Type, at: e.Timestamp, apiError: e.APIError, stop: e.Message.StopReason}
		var s string
		if json.Unmarshal(e.Message.Content, &s) == nil {
			le.text, le.prompt = s, e.Type == "user"
		} else {
			var parts []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			}
			json.Unmarshal(e.Message.Content, &parts)
			for _, p := range parts {
				switch p.Type {
				case "tool_use", "tool_result":
					le.tool = true
				case "text":
					le.text += p.Text
					le.prompt = le.prompt || e.Type == "user"
				}
			}
		}
		out = append(out, le)
	}
	return out
}

func interrupted(e logEntry) bool {
	return e.typ == "user" && strings.HasPrefix(strings.TrimSpace(e.text), "[Request interrupted by user")
}

// endOf classifies a turn's last entry; "" when the turn is not over (a
// tool is running, or a reply is on its way).
func endOf(e logEntry) string {
	switch {
	case e.typ == "assistant" && e.apiError:
		return EndedAPIError
	case interrupted(e):
		return EndedInterrupted
	}
	return ""
}

// LogTurnEnded reads a Claude Code log's tail: whether its last turn is over,
// how, and how many turns in a row ended that way without doing any work.
func LogTurnEnded(tail []byte) (TurnEnd, bool) {
	entries := logEntries(tail)
	if len(entries) == 0 {
		return TurnEnd{}, false
	}
	last := entries[len(entries)-1]
	why := endOf(last)
	if why == "" {
		return TurnEnd{}, false
	}
	end := TurnEnd{Why: why, Text: clip(strings.TrimSpace(last.text), 500), At: last.at}
	wantKey := sameErrorKey(end.Text)
	sameOpen := wantKey != ""
	// Walk back turn by turn: each ended the same way, started by a prompt
	// and called no tools. A turn that did work ends the streak (it counts).
	i := len(entries) - 1
	for i >= 0 && endOf(entries[i]) == why {
		end.Streak++
		if sameOpen {
			if sameErrorKey(entries[i].text) == wantKey {
				end.SameError++
			} else {
				sameOpen = false
			}
		}
		worked := false
		j := i - 1
		for ; j >= 0 && !entries[j].prompt; j-- {
			worked = worked || entries[j].tool
		}
		if worked || j < 0 {
			break
		}
		// entries[j] is the prompt that started this turn; the turn before it
		// must have ended the same way too.
		i = j - 1
	}
	return end, true
}

// turnEnded reports a live session whose agent's turn is over while its
// thread still runs (FEN-446). An agent waiting on background work (Claude
// Code's "1 shell still running") is not over.
func turnEnded(s Session, tail []byte) (TurnEnd, bool) {
	if s.State != "live" || s.Background || asking(s.Status) {
		return TurnEnd{}, false
	}
	if s.Status == "error" {
		e := TurnEnd{Why: EndedAgentError, Text: clip(strings.TrimSpace(s.Msg), 500), At: s.StatusAt, Streak: 1}
		if sameErrorKey(e.Text) != "" {
			e.SameError = 1
		}
		// Claude Code's log knows how many came in a row.
		if l, ok := LogTurnEnded(tail); ok && l.Why == EndedAPIError {
			e.Why, e.Streak, e.SameError = EndedAPIError, l.Streak, l.SameError
			if e.Text == "" {
				e.Text = l.Text
			}
			if e.At.IsZero() {
				e.At = l.At
			}
		}
		return e, true
	}
	// done / idle are the scheduler's: it stalls them (QuietStallAfter).
	if stopped(s.Status) {
		return TurnEnd{}, false
	}
	return LogTurnEnded(tail)
}

func (e TurnEnd) short() string {
	switch e.Why {
	case EndedAPIError, EndedAgentError:
		return "stopped on an error"
	case EndedInterrupted:
		return "turn interrupted"
	}
	return "stopped"
}

func (e TurnEnd) sentence() string {
	switch e.Why {
	case EndedAPIError, EndedAgentError:
		if e.Text != "" {
			return fmt.Sprintf("Your last turn ended with %q", e.Text)
		}
		return "Your last turn ended on an error"
	case EndedInterrupted:
		return "Your last turn was interrupted"
	}
	return "Your last turn stopped"
}

// wait is how long the turn must have been over before the patrol acts.
func (e TurnEnd) wait() time.Duration {
	if e.Why == EndedInterrupted {
		return PatrolInterruptedAfter
	}
	return PatrolEndedAfter
}

// endedFinding fills an "ended" finding.
func endedFinding(f *Finding, e TurnEnd, now time.Time) {
	f.Kind, f.Short, f.Activity, f.Count, f.Minutes = "ended", e.short(), e.At, e.Streak, mins(now.Sub(e.At))
	f.Error, f.Why, f.SameError = e.Text, e.Why, e.SameError
	what := map[string]string{EndedAPIError: "stopped on an error", EndedAgentError: "stopped on an error",
		EndedInterrupted: "had its turn interrupted"}[e.Why]
	f.Detail = fmt.Sprintf("%s's agent %s %s ago without reporting and is sitting at its prompt, but the thread still shows running", f.Ref, what, minutes(now.Sub(e.At)))
	if e.Text != "" && (e.Why == EndedAPIError || e.Why == EndedAgentError) {
		f.Detail += fmt.Sprintf(" (%q)", e.Text)
	}
	if e.Streak > 1 {
		f.Detail += fmt.Sprintf("; its last %d turns ended like this without getting any work done", e.Streak)
	}
	f.Detail += "."
}

// nudgeText is the follow-up typed into the session.
func nudgeText(e TurnEnd) string {
	return e.sentence() + " and nothing has happened since " + board.PatrolNudgeMarker + ". " +
		"Check where you stopped (for example `git status` / `git log` in your checkout), then carry on with the request and report back when it is done. " +
		"If you cannot go on, report that with what blocks you."
}

// patrolNudges counts the patrol's own nudges of a thread in its current run.
func patrolNudges(feed board.IngestionFeed, ref string, since time.Time) int {
	n := 0
	for _, e := range feed.Events {
		if e.Ingestion == PatrolName && e.Kind == board.IngestionAction && e.Ref == ref && e.Code == "ended" && e.Verb == "follow_up" && !e.At.Before(since) {
			n++
		}
	}
	return n
}

// sameErrorNudges counts prior patrol nudges of ref since the thread's last
// progress (across runs and follow-ups) that were triggered by the same
// normalized error (FEN-612).
func sameErrorNudges(feed board.IngestionFeed, ref string, since time.Time, errText string) int {
	want := sameErrorKey(errText)
	if want == "" {
		return 0
	}
	wantPrefix := want
	if r := []rune(wantPrefix); len(r) > 80 {
		wantPrefix = string(r[:80])
	}
	n := 0
	lastFindingKey := ""
	for _, e := range feed.Events {
		if e.Ingestion != PatrolName || e.Ref != ref || e.Code != "ended" || e.At.Before(since) {
			continue
		}
		switch e.Kind {
		case board.IngestionFinding:
			lastFindingKey = sameErrorKey(e.Detail)
		case board.IngestionAction:
			if e.Verb != "follow_up" {
				continue
			}
			actionKey := sameErrorKey(e.Detail)
			if lastFindingKey == want || (actionKey != "" && strings.Contains(actionKey, wantPrefix)) {
				n++
			}
			lastFindingKey = ""
		}
	}
	return n
}

// handleEnded acts on a fresh "ended" finding: a nudge, or the owner agent
// once nudging has not helped (or when the error is deterministic or repeats
// without progress).
func (p Patrol) handleEnded(proj board.Project, f Finding) (string, error) {
	// FEN-962: remember the failure across runs, whatever is done about it.
	r, err := p.Store.NoteFailure(p.Project, f.Number, f.Why, f.Error, f.Activity)
	if err != nil {
		return "", err
	}
	if r.HasPendingFollowUp() {
		// A follow-up (the person's or an earlier nudge) is already on its
		// way into the session; another would only pile up.
		return "follow-up already waiting", p.record(f, "", "")
	}
	feed, err := p.Store.Ingestions(p.Project)
	if err != nil {
		return "", err
	}
	var since time.Time
	if n := len(r.Runs); n > 0 {
		since = r.Runs[n-1].Started
	}
	nudged := patrolNudges(feed, f.Ref, since)
	var progressSince time.Time
	if m, ok := board.LastAgentMessage(r); ok {
		progressSince = m.At
	}
	sameNudged := sameErrorNudges(feed, f.Ref, progressSince, f.Error)
	switch {
	case deterministicTurnError(f.Error):
		f.Kind, f.Short = "ended", "failed to resume"
		f.Detail += " This looks like a deterministic startup or request error rather than a transient failure; stopped nudging and escalated to investigate the root cause or continue in a fresh thread."
		return "owner woken", p.report(proj, f)
	case r.Recovery.Repeated():
		f.Kind, f.Short = "ended", "repeated failure"
		f.Detail += fmt.Sprintf(" Repeated failure: the same failure happened %d times in a row across runs without progress; stopped nudging and escalated to investigate the root cause or change the approach.", r.Recovery.Count)
		return "owner woken", p.report(proj, f)
	case f.SameError >= 2 || sameNudged >= 1:
		f.Kind, f.Short = "ended", "failed to resume"
		f.Detail += fmt.Sprintf(" The same error repeated without progress (nudged %d times for this error since last progress); stopped sending identical nudges and escalated to investigate the root cause or hand off in a fresh thread.", sameNudged)
		return "owner woken", p.report(proj, f)
	case f.Count > PatrolNudges || nudged >= PatrolNudgesPerRun:
		f.Kind, f.Short = "ended", "failed to resume"
		f.Detail += fmt.Sprintf(" The board patrol has nudged it %d times in this run and it did not get going again, so it is failed to resume.", nudged)
		return "owner woken", p.report(proj, f)
	}
	text := nudgeText(TurnEnd{Why: f.Why, Text: f.Error})
	if rec := r.Recovery; rec != nil && (rec.Count > 1 || len(rec.Tried) > 0) {
		text += strings.TrimRight(board.RecoveryNote(proj, r), "\n")
	}
	author := r.Author
	if author == "" {
		author = "you"
	}
	if _, err := p.Store.FollowUp(p.Project, f.Number, author, text, nil); err != nil {
		return "", err
	}
	return "nudged", p.record(f, "follow_up", text)
}

// record writes an ended finding and the patrol's action to the feed.
func (p Patrol) record(f Finding, verb, detail string) error {
	if _, err := p.Store.AddIngestionEvent(p.Project, board.IngestionEvent{Ingestion: PatrolName, Kind: board.IngestionFinding,
		Ref: f.Ref, Number: f.Number, Text: f.Ref + " " + f.Short, Code: f.Kind, Minutes: f.Minutes, Count: f.Count, Detail: f.Error}); err != nil {
		return err
	}
	if verb == "" {
		return nil
	}
	_, err := p.Store.AddIngestionEvent(p.Project, board.IngestionEvent{Ingestion: PatrolName, Kind: board.IngestionAction,
		Ref: f.Ref, Number: f.Number, Text: f.Ref + " " + f.Short + " → follow-up sent: " + oneLineClip(detail, 120), Code: f.Kind,
		Minutes: f.Minutes, Count: f.Count, Verb: verb, Detail: oneLineClip(detail, 300)})
	return err
}

func oneLineClip(s string, n int) string {
	return clip(strings.Join(strings.Fields(s), " "), n)
}
