package board

import (
	"log"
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

// Fennec's own input into a session is recognised by the deliveries it
// journals (SentByFennec, sent.go), not here (FEN-937).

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
	if r.Session == "" || r.ExecutionSession() != session || len(r.Runs) == 0 {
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
		if generatedThreadPrompt.MatchString(body) {
			log.Printf("thread mirror %s/%d session=%s: refused generated thread prompt", project, n, session)
			continue
		}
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
		r.Status, r.Failure, r.FailureCode = Working, "", ""
		run.State, run.Finished = "running", nil
		clearQuestion(&r)
	default:
		r.Runs = append(r.Runs, Run{ID: r.Session, Agent: r.Agent, InputUIDs: uids, InputAfter: r.Delivered - len(uids), Session: session, Location: r.RunLocation, State: "running", Started: now})
		r.Status, r.Failure, r.FailureCode = Working, "", ""
		r.Closed, r.Reclaim = nil, false
		r.DoneAt = nil
		clearQuestion(&r)
	}
	r.Updated = now
	return r, true, s.commit(s.requestPath(project, n), r)
}
