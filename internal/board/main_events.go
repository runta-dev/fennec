package board

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Thread events (FEN-312). When a thread's run ends (the agent hands it over
// for review, asks the person, fails, closes it, or its session cannot
// start), the project's channel gets a system line such as
// "FEN-302 → review · Title". It is the trigger of an owner agent run, like
// a person's message, and it stays in the channel's history (and so in the
// daily history files), so later owner agents see what happened. It replaced
// the desktop's "thread finished" toast.

// MainEvent says which thread changed and how; it rides on a system message.
type MainEvent struct {
	Ref    string `json:"ref"`
	Number int    `json:"number"`
	// Status is the request's status when the event was noticed: review,
	// resolved, you or failed.
	Status string `json:"status"`
	Title  string `json:"title"`
	Agent  string `json:"agent,omitempty"`
	// Summary is the agent's last message of the run that ended.
	Summary string `json:"summary,omitempty"`
	// Previews are that message's preview attachments (FEN-873).
	Previews []PreviewReference `json:"previews,omitempty"`
	// Failure is why the run failed, when it did.
	Failure string `json:"failure,omitempty"`
	// FailureCode is the structured failure category (FEN-938).
	FailureCode string `json:"failure_code,omitempty"`
	// Reason is the agent's reason when it closed the thread itself.
	Reason string `json:"reason,omitempty"`
	// State is how the run ended when that says more than Status: "asking"
	// (the agent waits on a question in its session) or "stalled" (it went
	// idle without reporting).
	State string `json:"state,omitempty"`
	// Question is what an asking agent asks, with its options.
	Question *Question `json:"question,omitempty"`
	// Recovery is the thread's failure on record (FEN-962): how often the
	// same failure repeated and what was tried, so the owner agent does not
	// send the same nudge again. Repeated marks a repeated failure.
	Recovery *Recovery `json:"recovery,omitempty"`
	Repeated bool      `json:"repeated,omitempty"`
	// Trigger names the routine that opened the thread, when any (#570, FEN-548).
	Trigger string     `json:"trigger,omitempty"`
	DoneAt  *time.Time `json:"done_at,omitempty"`
}

// MainEventAuthor is the author of thread events in a channel.
const MainEventAuthor = "system"

// maxEventSummary caps the agent's message kept on an event.
const maxEventSummary = 6000

// EventStatusWord is how an event names a status, in the channel and to the
// owner agent.
func EventStatusWord(status string) string {
	switch status {
	case Resolved:
		return "done"
	case NeedsYou:
		return "needs you"
	case Unknown:
		return "unconfirmed"
	}
	return status
}

// questionWait is how long an asking run's event waits for the question it
// asks to be read out of its session (SetQuestion comes after Ask).
const questionWait = 20 * time.Second

// runEnd names the end of a request's latest run, or "" while none ended.
// A new end (another run, a later reply of the same run, a new question)
// names itself differently. A person's own status change (Mark done,
// Reopen) records no run end, so it is never an event. Since FEN-312's
// second part every status the person may need to act on counts: review,
// done, needs you (a reply, a question in the session, or a stall), failed,
// and an execution that could not be confirmed.
func runEnd(r Request, now time.Time) string {
	if len(r.Runs) == 0 {
		if r.Status == Failed {
			return "start:failed:" + r.Failure
		}
		return ""
	}
	run := r.Runs[len(r.Runs)-1]
	if run.Finished != nil && (run.State == Resolved || run.State == NeedsYou || run.State == Failed) {
		return run.ID + ":" + run.State + ":" + strconv.FormatInt(run.Finished.UnixNano(), 10)
	}
	if run.Finished != nil && r.Status == NeedsYou && (run.State == "asking" || run.State == "stalled") {
		end := run.ID + ":" + run.State + ":" + strconv.FormatInt(run.Finished.UnixNano(), 10)
		if run.State == "asking" {
			if r.Question == nil {
				if now.Sub(*run.Finished) < questionWait {
					return ""
				}
				return end
			}
			return end + ":" + r.Question.ID
		}
		return end
	}
	if r.Status == Unknown {
		return run.ID + ":unknown"
	}
	if r.Status == Failed {
		// The session could not start: no run end is recorded for that.
		return run.ID + ":failed:" + r.Failure
	}
	return ""
}

// eventStatus is whether a request's current status is worth an event.
// A run that ended while the person had already written again went straight
// on to the next run (Working): an intermediate step, so no event.
func eventStatus(status string) bool {
	switch status {
	case Review, Resolved, NeedsYou, Failed, Unknown:
		return true
	}
	return false
}

// NoteMainEvents posts an event for every thread of the project whose run
// ended since the last call, and reports how many it posted. The first call
// for a project only records where its threads are, so a new install does
// not flood the channel with old news.
func (s Store) NoteMainEvents(project string) (int, error) {
	if err := s.retryFormResponses(project); err != nil {
		return 0, err
	}
	return s.noteMainThreadEvents(project)
}

func (s Store) noteMainThreadEvents(project string) (int, error) {
	p, err := s.Project(project)
	if err != nil {
		return 0, err
	}
	shared, err := s.sharedRequests(project)
	if err != nil {
		return 0, err
	}
	now := s.now()
	ends := map[string]string{}
	for _, r := range shared {
		if e := runEnd(r.Request, now); e != "" {
			ends[strconv.Itoa(r.Number)] = e
		}
	}
	entry, err := s.resolveMainEntry(project)
	if err != nil {
		return 0, err
	}
	if entry.channel.Ends != nil && sameEnds(entry.channel.Ends, ends) {
		return 0, nil
	}
	// Events go in the order the threads changed.
	list := slices.Clone(shared)
	sort.SliceStable(list, func(i, j int) bool { return list[i].Updated.Before(list[j].Updated) })
	posted := 0
	_, err = s.changeMain(project, func(c *MainChannel) error {
		first := c.Ends == nil
		seen := c.Ends
		c.Ends = ends
		if first {
			return nil
		}
		for _, r := range list {
			key := strconv.Itoa(r.Number)
			end := ends[key]
			if end == "" || seen[key] == end || !eventStatus(r.Status) {
				continue
			}
			full, err := s.Request(project, r.Number)
			if err != nil {
				continue
			}
			e := eventOf(p.Key, full)
			m := MainMessage{ID: c.Next, Author: MainEventAuthor, System: true, Quiet: full.Trigger != "", Event: &e, At: s.now(), Trace: full.Trace,
				Body: fmt.Sprintf("%s → %s · %s", e.Ref, EventStatusWord(e.Status), oneLineText(e.Title, 120))}
			c.Next++
			c.Messages = append(c.Messages, m)
			posted++
		}
		return nil
	})
	return posted, err
}

func sameEnds(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func eventOf(key string, r Request) MainEvent {
	e := MainEvent{Ref: fmt.Sprintf("%s-%d", key, r.Number), Number: r.Number, Status: r.Status, Title: r.Title, Agent: r.Agent, Failure: r.Failure, FailureCode: r.FailureCode, Trigger: r.Trigger}
	if at := r.CompletionTime(); !at.IsZero() {
		e.DoneAt = &at
	}
	if r.Closed != nil {
		e.Reason = r.Closed.Reason
	}
	if r.Recovery != nil && r.Status != Review && r.Status != Resolved {
		e.Recovery, e.Repeated = r.Recovery, r.Recovery.Repeated()
	}
	run := ""
	if len(r.Runs) > 0 {
		last := r.Runs[len(r.Runs)-1]
		run = last.ID
		if r.Status == NeedsYou && (last.State == "asking" || last.State == "stalled") {
			e.State = last.State
			e.Question = r.Question
		}
	}
	for i := len(r.Messages) - 1; i >= 0; i-- {
		m := r.Messages[i]
		if m.Agent != "" && (run == "" || m.RunID == run) {
			e.Summary, e.Previews = m.Body, m.Previews
			break
		}
	}
	if len(e.Summary) > maxEventSummary {
		cut := maxEventSummary
		for cut > 0 && !utf8RuneStart(e.Summary[cut]) {
			cut--
		}
		e.Summary = e.Summary[:cut] + "…"
	}
	return e
}

func utf8RuneStart(b byte) bool { return b&0xC0 != 0x80 }

func oneLineText(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// collapseConsecutiveThreadEvents keeps only each thread's newest event within
// any contiguous run of thread-event rows (FEN-548).
func collapseConsecutiveThreadEvents(messages []MainMessage) []MainMessage {
	if len(messages) == 0 {
		return messages
	}
	keep := make([]bool, len(messages))
	seenInRun := map[int]bool{}
	kept := 0
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m.System && m.Event != nil && m.Event.Number > 0 {
			if seenInRun[m.Event.Number] {
				continue
			}
			seenInRun[m.Event.Number] = true
		} else {
			clear(seenInRun)
		}
		keep[i] = true
		kept++
	}
	out := make([]MainMessage, 0, kept)
	for i, m := range messages {
		if keep[i] {
			out = append(out, m)
		}
	}
	return out
}
