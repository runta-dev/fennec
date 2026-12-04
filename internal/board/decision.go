package board

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// FEN-545 (#1229): a question only the person can settle (a thread that
// needs them, an agent asking for approval) is its own short channel
// message: one or two sentences with the question and the recommendation,
// and Approve / Disagree under it, like Mark done. Approving sends the
// prepared answer to the thread (a thread answer for a question its agent
// waits on in the session, else a follow-up), so the person types nothing.
// It is a proposal (action "decision") on the existing proposals endpoint,
// not a new card.

// ProposeDecision is the proposal action of a decision message.
const ProposeDecision = "decision"

// ProposalClosed is a decision whose thread no longer waits on it (answered
// elsewhere, moved on): nothing is sent.
const ProposalClosed = "closed"

// DecisionMaxRunes caps a decision message: a question, not a report.
const DecisionMaxRunes = 300

// Decision button semantics (FEN-571):
//   - DecisionApprove ("approve", default): Approve / Disagree for plans, choices, or permissions.
//   - DecisionAction ("action"): I did it / Not now when asking the person to perform a manual step.
const (
	DecisionApprove = "approve"
	DecisionAction  = "action"
)

// Decision is a decision message's content; the message Body is the
// question with the recommendation, in the person's language.
type Decision struct {
	Previews []PreviewReference `json:"previews,omitempty"`
	Entry    *ActionEntry       `json:"entry,omitempty"`
	// Number and Ref name the thread the answer goes to.
	Number int    `json:"number"`
	Ref    string `json:"ref,omitempty"`
	// Kind selects the button semantics: "approve" (default/empty) or "action".
	Kind string `json:"kind,omitempty"`
	// Reply is the follow-up Approve / I did it sends to the thread.
	Reply string `json:"reply,omitempty"`
	// Answer is the answer Approve / I did it gives the question the thread's agent
	// waits on in its session (its Question names the question); Author,
	// UID and time are filled in when the person confirms.
	Answer *Answer `json:"answer,omitempty"`
	// Sent: the primary action gave the thread its answer.
	Sent bool `json:"sent,omitempty"`
}

// IsAction reports whether the decision asks the person to perform an action
// themselves (I did it / Not now) rather than approve a proposal.
func (d Decision) IsAction() bool { return d.Kind == DecisionAction }

// Ask is the one line a needs-you thread is waiting on, as the owner agent
// put it to the person (FEN-545): the Sessions list shows it.
type Ask struct {
	Text    string    `json:"text"`
	Message int       `json:"message,omitempty"`
	At      time.Time `json:"at"`
}

// PostDecision posts a decision message about thread n, which must be
// waiting on the person. An earlier undecided one about the same thread is
// replaced. The thread keeps the question as what it is waiting on.
func (s Store) PostDecision(project string, n int, body string, d Decision, seen int) (MainMessage, error) {
	body, legacy := extractLegacyPreviews(body)
	d.Previews = append(d.Previews, legacy...)
	if _, err := previewAttachments(d.Previews); err != nil {
		return MainMessage{}, err
	}
	d.Previews = s.enrichPreviews(d.Previews)
	body = strings.TrimSpace(body)
	d.Reply = strings.TrimSpace(d.Reply)
	d.Kind = strings.TrimSpace(d.Kind)
	if d.Kind == "" {
		d.Kind = DecisionApprove
	}
	switch {
	case d.Kind != DecisionApprove && d.Kind != DecisionAction:
		return MainMessage{}, fmt.Errorf("%w: kind must be %q or %q", ErrInvalid, DecisionApprove, DecisionAction)
	case body == "":
		return MainMessage{}, fmt.Errorf("%w: question: the question and your recommendation, one or two sentences", ErrInvalid)
	case utf8.RuneCountInString(body) > DecisionMaxRunes || strings.Contains(body, "\n\n"):
		return MainMessage{}, fmt.Errorf("%w: question: one or two sentences, at most %d characters, no paragraphs; the details stay in the thread", ErrInvalid, DecisionMaxRunes)
	case d.Answer == nil && d.Reply == "":
		return MainMessage{}, fmt.Errorf("%w: approve: what Approve sends to the thread", ErrInvalid)
	case d.Reply != "" && !validText(d.Reply, maxBody):
		return MainMessage{}, fmt.Errorf("%w: approve is too long", ErrInvalid)
	}
	proj, err := s.Project(project)
	if err != nil {
		return MainMessage{}, err
	}
	r, err := s.Request(project, n)
	if err != nil {
		return MainMessage{}, err
	}
	if r.Status != NeedsYou {
		return MainMessage{}, fmt.Errorf("%w: %s-%d is %s, not waiting on the person", ErrConflict, proj.Key, n, r.Status)
	}
	if d.IsAction() || d.Entry != nil {
		body, err = prepareActionEntry(body, d.Entry)
		if err != nil {
			return MainMessage{}, err
		}
	}
	d.Number, d.Ref, d.Sent = n, fmt.Sprintf("%s-%d", proj.Key, n), false
	now := s.now()
	var m MainMessage
	edited := false
	changed, err := s.changeMain(project, func(c *MainChannel) error {
		dc := d
		target, err := attachActionComputer(c, d.Entry, n, now)
		if err != nil {
			return err
		}
		if target != nil {
			retireOtherActionRequests(c, target.ID, n, now)
			target.Body, target.Notify = body, true
			target.Form = nil
			target.Proposal = &WatcherProposal{Action: ProposeDecision, State: ProposalPending, Decision: &dc}
			m, edited = *target, true
		}
		// FEN-688: edit an existing unanswered decision for the same thread in
		// place (silently) instead of posting a duplicate message.
		for i := len(c.Messages) - 1; i >= 0; i-- {
			if target != nil {
				break
			}
			if p := c.Messages[i].Proposal; p != nil && p.Decision != nil && p.Decision.Number == n && p.State == ProposalPending {
				existing := &c.Messages[i]
				if d.Entry != nil && (d.Entry.URL != "" && existing.Computer != nil || existing.Body != body && i < len(c.Messages)-1) {
					break
				}
				pCopy := *p
				pCopy.Decision = &dc
				existing.Body = body
				existing.Proposal = &pCopy
				existing.EditedAt = &now
				c.Revision++
				m = *existing
				edited = true
				break
			}
		}
		if !edited {
			retireOtherActionRequests(c, 0, n, now)
			m = MainMessage{ID: c.Next, Author: "owner", Agent: true, Notify: true, Body: body, At: now,
				Proposal: &WatcherProposal{Action: ProposeDecision, State: ProposalPending, Decision: &dc}}
			c.Next++
			c.Messages = append(c.Messages, m)
		}
		if seen > 0 && seen >= c.Handled {
			c.Working = false
		}
		return nil
	})
	if err != nil {
		return m, err
	}
	if edited || d.Entry != nil {
		logArchive(project, s.upsertArchive(project, actionEntryChanges(changed, m, n)))
	}
	if err := s.setAsk(project, n, &Ask{Text: oneLine(body, DecisionMaxRunes), Message: m.ID, At: now}); err != nil {
		return m, err
	}
	return m, nil
}

// setAsk records what thread n is waiting on.
func (s Store) setAsk(project string, n int, a *Ask) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return err
	}
	r.Ask = a
	return s.commit(s.requestPath(project, n), r)
}

// decideDecision is DecideWatcher for a decision message: Approve sends its
// answer to the thread; Disagree sends nothing and tells the owner agent.
func (s Store) decideDecision(project string, id int, decision, by, reason string) (MainMessage, error) {
	if decision != DecideApprove && decision != DecideReject {
		return MainMessage{}, fmt.Errorf("%w: a decision is approved or turned down", ErrInvalid)
	}
	c, err := s.Main(project)
	if err != nil {
		return MainMessage{}, err
	}
	var d Decision
	found := false
	for _, m := range c.Messages {
		if m.ID == id && m.Proposal != nil && m.Proposal.Decision != nil {
			if m.Proposal.State != ProposalPending {
				return m, ErrDecided
			}
			d, found = *m.Proposal.Decision, true
		}
	}
	if !found {
		return MainMessage{}, ErrNotFound
	}
	state := ProposalRejected
	if decision == DecideApprove {
		state = ProposalApproved
		sent, err := s.sendDecision(project, d, by)
		if err != nil {
			return MainMessage{}, err
		}
		if !sent {
			state = ProposalClosed
		}
		d.Sent = sent
	}
	now := s.now()
	var out MainMessage
	_, err = s.changeMain(project, func(c *MainChannel) error {
		for i := range c.Messages {
			m := &c.Messages[i]
			if m.ID != id || m.Proposal == nil || m.Proposal.Decision == nil {
				continue
			}
			if m.Proposal.State != ProposalPending {
				return ErrDecided
			}
			p := *m.Proposal
			dc := d
			p.Decision, p.State, p.By, p.At, p.Reason = &dc, state, by, &now, strings.TrimSpace(reason)
			m.Proposal = &p
			out = *m
			return nil
		}
		return ErrNotFound
	})
	if err != nil {
		return out, err
	}
	if state == ProposalRejected {
		var body string
		finding := "decision turned down"
		if d.IsAction() {
			finding = "action deferred"
			body = fmt.Sprintf("## Action deferred\n\nThe person clicked \"Not now\" on your action request #%d for %s (%q). Nothing was sent to the thread. Do not repeat the request immediately; wait for them to act or follow up on the normal backoff schedule, unless they posted new instructions.", id, d.Ref, oneLine(out.Body, 300))
		} else {
			body = fmt.Sprintf("## Decision turned down\n\nThe person disagreed with your decision message #%d on %s (%q). Nothing was sent to the thread. Don't send your recommendation. If their other messages say what they want, route that to %s with thread answer or follow_up; otherwise ask them in one short line what they want instead.", id, d.Ref, oneLine(out.Body, 300), d.Ref)
		}
		if out.Proposal.Reason != "" {
			body += " They said: " + oneLine(out.Proposal.Reason, 600)
		}
		if _, err := s.WakeOwner(project, OwnerWake{Ingestion: "board-patrol", Kind: "needs-you", Ref: d.Ref, Number: d.Number, Finding: finding}, body); err != nil {
			return out, err
		}
	}
	return out, nil
}

// sendDecision gives the thread the decision's answer, as the person's;
// false when the thread no longer waits on it.
func (s Store) sendDecision(project string, d Decision, by string) (bool, error) {
	r, err := s.Request(project, d.Number)
	if err != nil {
		return false, err
	}
	if r.Status != NeedsYou {
		return false, nil
	}
	if d.Answer != nil && r.Asking() && r.Question.Answerable() && r.Question.ID == d.Answer.Question && r.Answer == nil {
		a := *d.Answer
		a.Author = by
		if _, err := s.Answer(project, d.Number, a); err != nil {
			if errors.Is(err, ErrConflict) {
				return false, nil
			}
			return false, err
		}
		return true, nil
	}
	if d.Reply == "" {
		// Its question is gone, and there is nothing to say instead.
		return false, nil
	}
	if _, err := s.FollowUp(project, d.Number, by, d.Reply, nil); err != nil {
		if errors.Is(err, ErrConflict) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// Waiting is the one line a needs-you request is waiting on (FEN-545), for
// lists: the question the owner agent put to the person, else the question
// its agent asks in the session, else the last question in its agent's
// latest message. Empty when there is none (the list shows the request).
func Waiting(r Request) string {
	if r.Status != NeedsYou {
		return ""
	}
	last, hasLast := LastAgentMessage(r)
	if r.Ask != nil && r.Ask.Text != "" && (!hasLast || !r.Ask.At.Before(last.At)) {
		return oneLine(r.Ask.Text, snippetRunes)
	}
	if r.Asking() && r.Question != nil {
		for _, item := range r.Question.Items {
			if q := strings.TrimSpace(item.Question); q != "" {
				return oneLine(q, snippetRunes)
			}
		}
		if t := strings.TrimSpace(strings.TrimPrefix(r.Question.Text, "answer:")); t != "" {
			return oneLine(t, snippetRunes)
		}
	}
	if hasLast {
		return lastQuestion(last.Body)
	}
	return ""
}

// lastQuestion finds the last sentence of text that asks something.
func lastQuestion(text string) string {
	lines := strings.Split(text, "\n")
	fence := false
	var found string
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") {
			fence = !fence
			continue
		}
		if fence || strings.HasPrefix(t, "|") {
			continue
		}
		if q := questionIn(t); q != "" {
			found = q
		}
	}
	return found
}

// questionIn is the last sentence of one line that ends in a question
// mark ("?" outside a link, or "？").
func questionIn(line string) string {
	rs := []rune(line)
	end := -1
	for i := len(rs) - 1; i >= 0; i-- {
		if rs[i] == '？' || (rs[i] == '?' && (i == len(rs)-1 || rs[i+1] == ' ' || rs[i+1] == '*' || rs[i+1] == ')' || rs[i+1] == '）')) {
			end = i
			break
		}
	}
	if end < 0 {
		return ""
	}
	start := 0
	for i := end - 1; i >= 0; i-- {
		if strings.ContainsRune("。！？!；;", rs[i]) || (rs[i] == '.' && i+1 < len(rs) && rs[i+1] == ' ') || (rs[i] == '?' && i+1 < len(rs) && rs[i+1] == ' ') {
			start = i + 1
			break
		}
	}
	q := strings.TrimSpace(string(rs[start : end+1]))
	q = strings.TrimLeft(q, "-*>#0123456789. ")
	q = strings.NewReplacer("**", "", "`", "", "__", "").Replace(q)
	q = strings.TrimSpace(q)
	if utf8.RuneCountInString(q) < 4 {
		return ""
	}
	return oneLine(q, snippetRunes)
}

// decisionReply is what Approve sends, in words.
func decisionReply(d Decision) string {
	if d.Answer != nil {
		if d.Answer.Allow != nil {
			if *d.Answer.Allow {
				return "allow"
			}
			return "deny: " + d.Answer.Text
		}
		if d.Reply == "" {
			return fmt.Sprintf("answer picks %v %s", d.Answer.Picks, d.Answer.Text)
		}
	}
	return d.Reply
}
