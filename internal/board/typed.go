package board

import (
	"fmt"
	"strings"
	"time"
)

// Typed is a message the person typed straight into the agent's session
// (its TUI, or the phone's session composer) instead of the thread's reply
// box: its text, the images pasted with it (already stored, see
// ImportImage), and when the agent's log recorded it.
type Typed struct {
	Body   string
	Images []Attachment
	At     time.Time
}

// SessionInput reports whether text in the agent's log is something Fennec
// typed into the session itself rather than the person: a run, follow-up or
// steer prompt (each names this request's reply command), a Fennec event, or
// a thread message or answer typed in on the person's behalf.
func SessionInput(p Project, r Request, text string, at time.Time) bool {
	text = strings.TrimSpace(text)
	if strings.Contains(text, fmt.Sprintf(" reply %s %d ", p.ID, r.Number)) || strings.HasPrefix(text, "<fennec-event") {
		return true
	}
	// FEN-862: follow-up and steer prompts end with the short reply command.
	if strings.Contains(text, fmt.Sprintf("[%s-%d · ", p.Key, r.Number)) && strings.Contains(text, " reply resolved|you|failed") {
		return true
	}
	if r.Answer != nil && strings.TrimSpace(r.Answer.Text) == text {
		return true
	}
	for _, m := range r.Messages {
		if !m.InSession && m.Agent == "" && strings.TrimSpace(m.Body) == text && !m.At.After(at.Add(time.Minute)) && at.Sub(m.At) < 10*time.Minute {
			return true
		}
	}
	return false
}

// TypedInSession puts messages the person typed straight into a request's
// session into its thread (FEN-279), so the thread stays the whole
// conversation. They already reached the agent, so they count as input of
// the session's run and are never typed in again. A request the agent had
// handed back (in review, needs you, failed, done) is running again: the
// agent is working on what was typed, and its next `thread reply` (same run
// token) reports back as usual. Messages already recorded are skipped, so a
// repeated read changes nothing.
func (s Store) TypedInSession(project string, n int, session string, typed []Typed) (Request, bool, error) {
	unlock, err := s.lock()
	if err != nil {
		return Request{}, false, err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return r, false, err
	}
	if r.Session == "" || r.ExecutionSession() != session || len(r.Runs) == 0 || r.Status == LegacyQueued {
		return r, false, ErrConflict
	}
	author := r.Author
	for _, m := range r.Messages {
		if m.Agent == "" && m.External == nil && m.Author != "" {
			author = m.Author
		}
	}
	if !validText(author, 80) {
		author = "you"
	}
	now := s.now()
	uids := []string{}
	for _, t := range typed {
		body := strings.TrimSpace(t.Body)
		if body == "" && len(t.Images) == 0 || body != "" && !validText(body, maxBody) || len(r.Messages) >= 2000 {
			continue
		}
		images, err := s.validateAttachments(t.Images)
		if err != nil {
			// An image that cannot be stored is dropped; the text still counts.
			if images = nil; body == "" {
				continue
			}
		}
		seen := false
		for _, m := range r.Messages {
			if m.InSession && m.Body == body && m.At.Equal(t.At) && len(m.Attachments) == len(images) {
				seen = true
				break
			}
		}
		if seen {
			continue
		}
		at := t.At
		if at.IsZero() {
			at = now
		}
		id := len(r.Messages) + 1
		m := Message{UID: randomID(), FollowUp: true, InSession: true, ID: id, Author: author, Body: body, Attachments: images, At: at}
		r.Messages = append(r.Messages, m)
		uids = append(uids, m.UID)
		r.Delivered = id
	}
	if len(uids) == 0 {
		return r, false, nil
	}
	run := &r.Runs[len(r.Runs)-1]
	switch {
	case r.Status == Working || r.Status == Unknown:
		// Part of the turn in progress (or of one not yet confirmed).
		run.InputUIDs = append(run.InputUIDs, uids...)
	case r.Stalled():
		// The agent works again on what was typed (see ConfirmStarted).
		run.InputUIDs = append(run.InputUIDs, uids...)
		r.Status, r.Failure = Working, ""
		run.State, run.Finished = "running", nil
		clearQuestion(&r)
	default:
		r.Runs = append(r.Runs, Run{ID: r.Session, Agent: r.Agent, InputUIDs: uids, InputAfter: r.Delivered - len(uids), Session: session, Location: r.RunLocation, State: "running", Started: now})
		r.Status, r.Failure = Working, ""
		r.Closed, r.Reclaim = nil, false
		r.DoneAt = nil
		clearQuestion(&r)
	}
	r.Updated = now
	return r, true, s.commit(s.requestPath(project, n), r)
}
