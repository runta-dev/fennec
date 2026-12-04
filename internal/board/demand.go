package board

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf8"
)

// The demand review (FEN-451, #544): a second kind of review on FEN-442's
// machinery. Where the watcher review looks at the watchers, this one
// reads the project's threads (agents' reports, follow-ups, reasons for
// sending work back), the channel and the knowledge for demand the person
// hasn't written down: loose ends an agent left ("I can open a thread for
// that"), failures nobody fixed, what the person keeps asking, what
// blocks thread after thread, one-off fixes that will be needed again, and
// trouble nobody can see. A cheap pass in code finds and ranks candidates
// (owner/demand.go); only new ones wake the owner agent, which thinks them
// through and turns the few worth it into proposals: a card with one line
// of what to do and the evidence. Approving files the thread; rejecting
// keeps the reason (TASTE.md › Rejected proposals) so it isn't proposed
// again. Each source's acceptance moves its weight with the same formula
// as a watcher's (WatcherLedger.weigh), which ranks its candidates.
//
// Its state is the "demand" section of watcher-ledger.json, under the
// ledger's lock.

// DemandReviewName is the demand review's name among the watchers.
const DemandReviewName = "demand-review"

// ProposeRequest is a proposal card for a new thread (FEN-451).
const ProposeRequest = "request"

// Demand sources.
const (
	// DemandTail: an agent's report left something open (a known failure,
	// a follow-up it offered, something it didn't get to).
	DemandTail = "tail"
	// DemandRepeat: the person asked for the same thing more than once.
	DemandRepeat = "repeat"
	// DemandBlocked: several threads were held up by the same thing.
	DemandBlocked = "blocked"
	// DemandRecur: the same kind of thread came back, or a one-off fix that
	// will be needed again (#546): make it standing.
	DemandRecur = "recur"
	// DemandSensor: trouble nobody can see (intermittent, unexplained):
	// a watcher or a sensor would make it visible.
	DemandSensor = "sensor"
	// DemandGoal: an entry of AGENDA.md's Goal or Now that nothing recent works
	// on: the gap between goal and now (#565).
	DemandGoal = "goal"
)

// DemandSources are the sources, in the order they are shown.
var DemandSources = []string{DemandGoal, DemandRecur, DemandTail, DemandBlocked, DemandRepeat, DemandSensor}

// DemandEvidence is a thread or message a candidate rests on.
type DemandEvidence struct {
	// Ref is "FEN-443" or "#544" (a channel message).
	Ref  string    `json:"ref"`
	Text string    `json:"text"`
	At   time.Time `json:"at,omitzero"`
}

// DemandIdea is a proposal card's content (WatcherProposal.Demand).
type DemandIdea struct {
	Key      string           `json:"key"`
	Source   string           `json:"source"`
	Title    string           `json:"title"`
	Evidence []DemandEvidence `json:"evidence"`
	// Thread is the thread filed once approved.
	Thread int `json:"thread,omitempty"`
}

// Candidate states.
const (
	DemandNew      = ""
	DemandGiven    = "given" // the owner agent saw it and did nothing
	DemandProposed = "proposed"
	DemandDropped  = "dropped" // the owner agent decided it is not worth it
	DemandAccepted = "accepted"
	DemandRejected = "rejected"
	DemandCovered  = "covered"  // a thread already does it
	DemandStanding = "standing" // made a standing watcher
)

// DemandCandidate is something the cheap pass found.
type DemandCandidate struct {
	Key    string `json:"key"`
	Source string `json:"source"`
	// Title is a short label from the evidence (the owner agent writes the
	// card's own).
	Title    string           `json:"title"`
	Evidence []DemandEvidence `json:"evidence"`
	// Terms identify it in other threads (file names, test names, words).
	Terms []string  `json:"terms,omitempty"`
	Score float64   `json:"score"`
	First time.Time `json:"first"`
	Last  time.Time `json:"last"`
	State string    `json:"state,omitempty"`
	// Given is when the owner agent was last given it, with how much
	// evidence: new evidence gives it again.
	Given     time.Time `json:"given,omitzero"`
	GivenRefs int       `json:"given_refs,omitempty"`
	// Note: why it was dropped or covered, or the card / thread it led to.
	Note     string `json:"note,omitempty"`
	Proposal int    `json:"proposal,omitempty"`
}

// Refs counts the distinct threads and messages behind it.
func (c DemandCandidate) Refs() int {
	seen := map[string]bool{}
	for _, e := range c.Evidence {
		seen[e.Ref] = true
	}
	return len(seen)
}

// DemandRun is one demand review as remembered.
type DemandRun struct {
	At       time.Time `json:"at"`
	Triggers []string  `json:"triggers"`
	// Found: candidates the cheap pass holds; Given: those handed to the
	// owner agent (0: the model was not called).
	Found   int       `json:"found"`
	Given   int       `json:"given"`
	Outcome string    `json:"outcome"` // quiet, pending, silent, proposed
	Done    time.Time `json:"done,omitzero"`
	Actions []string  `json:"actions,omitempty"`
}

// DemandRejection is a proposal the person turned down.
type DemandRejection struct {
	Proposal int       `json:"proposal"`
	Key      string    `json:"key"`
	Source   string    `json:"source"`
	Title    string    `json:"title"`
	Reason   string    `json:"reason,omitempty"`
	At       time.Time `json:"at"`
}

// DemandBook is the demand review's state.
type DemandBook struct {
	Work    string           `json:"work,omitempty"`
	LastRun time.Time        `json:"last_run,omitzero"`
	Pending []WatcherTrigger `json:"pending,omitempty"`
	// Candidates by key.
	Candidates map[string]*DemandCandidate `json:"candidates,omitempty"`
	// Sources: per source, its proposals (Fired), accepted and rejected,
	// and its weight from them (FEN-442's formula).
	Sources  map[string]*WatcherLedger `json:"sources,omitempty"`
	Runs     []DemandRun               `json:"runs,omitempty"`
	Rejected []DemandRejection         `json:"rejected,omitempty"`
	// Posted: when each card went out (for the day's share).
	Posted []time.Time `json:"posted,omitempty"`
	// LastDigest is when the owner agent was last given the triggers'
	// activity to sum up in the channel (#572: at most once a day).
	LastDigest time.Time `json:"last_digest,omitzero"`
}

// Source is a source's ledger, created on first use.
func (d *DemandBook) Source(name string, now time.Time) *WatcherLedger {
	if d.Sources == nil {
		d.Sources = map[string]*WatcherLedger{}
	}
	l := d.Sources[name]
	if l == nil {
		l = &WatcherLedger{Since: now, Weight: 1}
		d.Sources[name] = l
	}
	return l
}

// SourceWeight is a source's weight (1 when it has no feedback yet).
func (d DemandBook) SourceWeight(name string) float64 {
	if l := d.Sources[name]; l != nil && l.Weight > 0 {
		return l.Weight
	}
	return 1
}

const (
	demandRunsKept       = 50
	demandCandidatesKept = 300
	// DemandPerDay is how many cards may go out per UTC day; the rest wait.
	DemandPerDay = 3
)

// PostedToday counts the cards posted on now's UTC day.
func (d DemandBook) PostedToday(now time.Time) int {
	day := now.UTC().Format("2006-01-02")
	n := 0
	for _, t := range d.Posted {
		if t.UTC().Format("2006-01-02") == day {
			n++
		}
	}
	return n
}

// ChangeDemand changes the demand review's state under the ledger's lock.
func (s Store) ChangeDemand(project string, change func(*DemandBook) error) (DemandBook, error) {
	var out DemandBook
	_, err := s.ChangeLedger(project, func(b *WatcherBook) error {
		if b.Demand == nil {
			b.Demand = &DemandBook{}
		}
		d := b.Demand
		if d.Candidates == nil {
			d.Candidates = map[string]*DemandCandidate{}
		}
		if err := change(d); err != nil {
			return err
		}
		if n := len(d.Runs); n > demandRunsKept {
			d.Runs = append([]DemandRun(nil), d.Runs[n-demandRunsKept:]...)
		}
		if n := len(d.Pending); n > watcherPendingKept {
			d.Pending = append([]WatcherTrigger(nil), d.Pending[n-watcherPendingKept:]...)
		}
		if n := len(d.Posted); n > 30 {
			d.Posted = append([]time.Time(nil), d.Posted[n-30:]...)
		}
		if n := len(d.Rejected); n > 100 {
			d.Rejected = append([]DemandRejection(nil), d.Rejected[n-100:]...)
		}
		pruneCandidates(d)
		out = *d
		return nil
	})
	return out, err
}

// pruneCandidates keeps the newest candidates; decided ones are kept
// longest (they answer "was this proposed before?").
func pruneCandidates(d *DemandBook) {
	if len(d.Candidates) <= demandCandidatesKept {
		return
	}
	type kv struct {
		k    string
		last time.Time
	}
	var open []kv
	for k, c := range d.Candidates {
		switch c.State {
		case DemandNew, DemandGiven, DemandCovered:
			open = append(open, kv{k, c.Last})
		}
	}
	for len(d.Candidates) > demandCandidatesKept && len(open) > 0 {
		oldest := 0
		for i := range open {
			if open[i].last.Before(open[oldest].last) {
				oldest = i
			}
		}
		delete(d.Candidates, open[oldest].k)
		open = append(open[:oldest], open[oldest+1:]...)
	}
}

// AddDemandTriggers queues triggers for the next demand review.
func (s Store) AddDemandTriggers(project string, ts ...WatcherTrigger) error {
	if len(ts) == 0 {
		return nil
	}
	now := s.now()
	_, err := s.ChangeDemand(project, func(d *DemandBook) error {
		for _, t := range ts {
			if t.At.IsZero() {
				t.At = now
			}
			d.Pending = append(d.Pending, t)
		}
		return nil
	})
	return err
}

// FinishDemandRun records how the owner agent ended the latest pending
// demand review: the actions it took, or silent.
func (s Store) FinishDemandRun(project string, actions []string) error {
	now := s.now()
	_, err := s.ChangeDemand(project, func(d *DemandBook) error {
		for i := len(d.Runs) - 1; i >= 0; i-- {
			if d.Runs[i].Outcome == "pending" {
				d.Runs[i].Done, d.Runs[i].Actions = now, actions
				d.Runs[i].Outcome = "silent"
				if len(actions) > 0 {
					d.Runs[i].Outcome = "proposed"
				}
				break
			}
		}
		return nil
	})
	return err
}

// GlobalTaste, when set, also gets each proposal the person rejected with
// a reason, for the taste shared by all of their projects (FEN-454). The
// project's own TASTE.md › Rejected proposals is written either way.
var GlobalTaste func(project string, r DemandRejection)

// ErrDemandDay: today's share of cards is out; the idea waits for another
// day (the owner agent is told, never the person).
var ErrDemandDay = fmt.Errorf("%w: enough proposals went out today; keep this one for another day", ErrInvalid)

// ProposeDemand posts a proposal card for a new thread: title, the one line
// of what to do (body) and the evidence. A key already proposed, decided or
// rejected (or a title like a rejected one) is refused.
func (s Store) ProposeDemand(project string, idea DemandIdea, body string, seen int) (MainMessage, error) {
	idea.Title = strings.TrimSpace(idea.Title)
	if stripped := StripOKRPrefix(idea.Title); stripped != "" {
		idea.Title = stripped
	}
	idea.Key = strings.TrimSpace(idea.Key)
	body = strings.TrimSpace(body)
	switch {
	case idea.Title == "" || utf8.RuneCountInString(idea.Title) > 80 || strings.ContainsAny(idea.Title, "\r\n"):
		return MainMessage{}, fmt.Errorf("%w: title: one short line, at most 80 characters", ErrInvalid)
	case body == "" || utf8.RuneCountInString(body) > 400:
		return MainMessage{}, fmt.Errorf("%w: what: one sentence of what to do, at most 400 characters", ErrInvalid)
	case len(idea.Evidence) == 0 || len(idea.Evidence) > 5:
		return MainMessage{}, fmt.Errorf("%w: evidence: 1 to 5 threads or messages it comes from", ErrInvalid)
	}
	for i := range idea.Evidence {
		e := &idea.Evidence[i]
		e.Ref, e.Text = strings.TrimSpace(e.Ref), oneLine(e.Text, 200)
		if e.Ref == "" {
			return MainMessage{}, fmt.Errorf("%w: evidence: each needs ref (FEN-12 or #12)", ErrInvalid)
		}
	}
	if idea.Key == "" {
		idea.Key = "idea:" + FixSignature(idea.Title)
	}
	now := s.now()
	var m MainMessage
	_, err := s.ChangeDemand(project, func(d *DemandBook) error {
		if c := d.Candidates[idea.Key]; c != nil {
			switch c.State {
			case DemandProposed, DemandAccepted, DemandRejected:
				return fmt.Errorf("%w: %s was already %s (%s)", ErrInvalid, idea.Key, c.State, c.Note)
			}
		}
		for _, r := range d.Rejected {
			if r.Key == idea.Key || similarTitle(r.Title, idea.Title) {
				return fmt.Errorf("%w: the person rejected a proposal like this on %s (%q): %s", ErrInvalid, r.At.UTC().Format("2006-01-02"), r.Title, orNoReason(r.Reason))
			}
		}
		if d.PostedToday(now) >= DemandPerDay {
			return ErrDemandDay
		}
		if idea.Source == "" {
			if c := d.Candidates[idea.Key]; c != nil {
				idea.Source = c.Source
			}
		}
		p := &WatcherProposal{Action: ProposeRequest, Watcher: Watcher{Name: DemandReviewName, Title: idea.Title}, State: ProposalPending, Demand: &idea}
		var err error
		if m, err = s.postProposal(project, body, p, seen); err != nil {
			return err
		}
		d.Posted = append(d.Posted, now)
		c := d.Candidates[idea.Key]
		if c == nil {
			c = &DemandCandidate{Key: idea.Key, Source: idea.Source, Title: idea.Title, Evidence: idea.Evidence, First: now, Last: now}
			d.Candidates[idea.Key] = c
		}
		c.State, c.Proposal, c.Note = DemandProposed, m.ID, fmt.Sprintf("card #%d", m.ID)
		if idea.Source != "" {
			l := d.Source(idea.Source, now)
			l.Fired++
			l.LastFired = now
		}
		return nil
	})
	return m, err
}

// similarTitle: two titles that share most of their words.
func similarTitle(a, b string) bool {
	ta, tb := titleWords(a), titleWords(b)
	if len(ta) < 2 || len(tb) < 2 {
		return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
	}
	both := 0
	for w := range ta {
		if tb[w] {
			both++
		}
	}
	return float64(both)/float64(len(ta)+len(tb)-both) >= 0.6
}

// titleWords are a title's lower-cased words, and CJK characters as pairs.
func titleWords(s string) map[string]bool {
	out := map[string]bool{}
	var han []rune
	flush := func() {
		for i := 0; i+1 < len(han); i++ {
			out[string(han[i:i+2])] = true
		}
		han = han[:0]
	}
	for _, f := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r > 0x2e80)
	}) {
		var word []rune
		for _, r := range f {
			if r > 0x2e80 {
				han = append(han, r)
				continue
			}
			flush()
			word = append(word, r)
		}
		flush()
		if len(word) > 1 {
			out[string(word)] = true
		}
	}
	return out
}

func orNoReason(r string) string {
	if r == "" {
		return "no reason given"
	}
	return r
}

// decideDemand is DecideWatcher for a demand card: approving files the
// thread; rejecting keeps the reason. A reason given after the click
// updates the rejection.
func (s Store) decideDemand(project string, id int, decision, by, reason string) (MainMessage, error) {
	if decision == DecideStop {
		return MainMessage{}, fmt.Errorf("%w: decision is approve or reject", ErrInvalid)
	}
	now := s.now()
	var out MainMessage
	var idea DemandIdea
	first, later := false, false
	_, err := s.changeMain(project, func(c *MainChannel) error {
		for i := range c.Messages {
			m := &c.Messages[i]
			if m.ID != id || m.Proposal == nil || m.Proposal.Demand == nil {
				continue
			}
			p := *m.Proposal
			switch {
			case p.State == ProposalRejected && decision == DecideReject:
				if reason == "" {
					reason = p.Reason
				}
				p.Reason, later = reason, true
			case p.State != ProposalPending:
				return ErrDecided
			case decision == DecideApprove:
				p.State, first = ProposalApproved, true
			default:
				p.State, p.Reason, first = ProposalRejected, reason, true
			}
			if p.By == "" {
				p.By, p.At = by, &now
			}
			d := *p.Demand
			p.Demand = &d
			idea = d
			m.Proposal = &p
			out = *m
			return nil
		}
		return ErrNotFound
	})
	if err != nil {
		return out, err
	}
	approved := decision == DecideApprove
	if first && approved {
		n, err := s.fileDemand(project, id, idea, by, out.Body)
		if err != nil {
			// Put the card back, so the person can try again.
			s.changeMain(project, func(c *MainChannel) error {
				for i := range c.Messages {
					if p := c.Messages[i].Proposal; c.Messages[i].ID == id && p != nil {
						p.State, p.By, p.At = ProposalPending, "", nil
					}
				}
				return nil
			})
			return out, fmt.Errorf("file the thread: %w", err)
		}
		idea.Thread = n
		out.Proposal.Demand.Thread = n
		s.changeMain(project, func(c *MainChannel) error {
			for i := range c.Messages {
				if p := c.Messages[i].Proposal; c.Messages[i].ID == id && p != nil && p.Demand != nil {
					p.Demand.Thread = n
				}
			}
			return nil
		})
	}
	if !first && !later {
		return out, nil
	}
	_, err = s.ChangeDemand(project, func(d *DemandBook) error {
		c := d.Candidates[idea.Key]
		if first {
			if c != nil {
				c.State = DemandRejected
				c.Note = "rejected: " + orNoReason(reason)
				if approved {
					c.State, c.Note = DemandAccepted, fmt.Sprintf("thread #%d", idea.Thread)
				}
			}
			if idea.Source != "" {
				l := d.Source(idea.Source, now)
				l.LastAnswer = now
				kind, value := "proposal_rejected", -1.0
				if approved {
					l.Accepted++
					kind, value = "proposal_accepted", 1
				} else {
					l.Rejected++
				}
				l.addFeedback(kind, value, idea.Title, now)
			}
		}
		if !approved {
			found := false
			for i := range d.Rejected {
				if d.Rejected[i].Proposal == id {
					d.Rejected[i].Reason, found = reason, true
				}
			}
			if !found {
				d.Rejected = append(d.Rejected, DemandRejection{Proposal: id, Key: idea.Key, Source: idea.Source, Title: idea.Title, Reason: reason, At: now})
			}
			if c != nil && reason != "" {
				c.Note = "rejected: " + reason
			}
		}
		return nil
	})
	if err != nil {
		log.Printf("demand review %s: %v", project, err)
	}
	if first {
		// The demand review's own ledger and weight, as for any watcher.
		if err := s.LedgerProposal(project, DemandReviewName, approved, reason); err != nil {
			log.Printf("watcher ledger %s: %v", project, err)
		}
	}
	if !approved && reason != "" && GlobalTaste != nil {
		GlobalTaste(project, DemandRejection{Proposal: id, Key: idea.Key, Source: idea.Source, Title: idea.Title, Reason: reason, At: now})
	}
	if !approved && reason != "" {
		line := fmt.Sprintf("- Rejected the proposal \"%s\": %s (%s)", oneLine(idea.Title, 120), oneLine(reason, 400), now.UTC().Format("2006-01-02"))
		_, _, err := s.EditKnowledge(project, KnowledgeEdit{ID: TasteDoc, Action: KnowledgeAppend, Section: "Rejected proposals",
			Text: line, Why: fmt.Sprintf("%s rejected proposal #%d with this reason", by, id), By: "fennec"})
		if err != nil && !errors.Is(err, ErrConflict) {
			log.Printf("knowledge %s: taste from rejection #%d: %v", project, id, err)
		}
	}
	return out, nil
}

// fileDemand files the thread an approved card proposes.
func (s Store) fileDemand(project string, id int, idea DemandIdea, by, what string) (int, error) {
	p, err := s.Project(project)
	if err != nil {
		return 0, err
	}
	var b strings.Builder
	b.WriteString(what)
	b.WriteString("\n\nWhere this comes from:\n")
	for _, e := range idea.Evidence {
		fmt.Fprintf(&b, "- %s: %s\n", e.Ref, e.Text)
	}
	fmt.Fprintf(&b, "\nProposed by the demand review and approved by %s (#%d in %s's channel). Read the threads above before starting.", by, id, p.Name)
	author := by
	if strings.TrimSpace(author) == "" {
		author = s.fixAuthor(project, "", p.Key)
	}
	r, err := s.CreateRequest(project, author, idea.Title, b.String())
	if err != nil {
		return 0, err
	}
	// #570: opened by the demand review (the person approved the idea,
	// not the work): the owner agent closes it when it is done.
	if err := s.SetRequestTrigger(project, r.Number, DemandReviewName); err != nil {
		log.Printf("demand review %s: trigger: %v", project, err)
	}
	return r.Number, nil
}

// addFeedback records one piece of feedback and moves the weight, as
// LedgerFeedback does for a watcher (without levels: a source isn't
// paused, it only ranks lower).
func (l *WatcherLedger) addFeedback(kind string, value float64, detail string, now time.Time) {
	l.Feedback = append(l.Feedback, WatcherFeedback{At: now, Kind: kind, Value: value, Detail: oneLineText(detail, 200)})
	if n := len(l.Feedback); n > feedbackKept {
		l.Feedback = append([]WatcherFeedback(nil), l.Feedback[n-feedbackKept:]...)
	}
	if value > 0 {
		l.Positive += value
	} else {
		l.Negative -= value
	}
	l.Weight, _ = l.weigh()
}
