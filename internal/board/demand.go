package board

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf8"
)

// Demand proposals (FEN-451): the owner agent posts a proposal card for a new
// thread when it spots work that needs the person's approval (direction,
// design, removal, money, publishing). Approving files the thread; rejecting
// keeps the reason (TASTE.md › Rejected proposals) so it isn't proposed again.
//
// Its state is the "demand" section of watcher-ledger.json, under the
// ledger's lock.

// DemandReviewName is the demand proposal flow's identifier.
const DemandReviewName = "demand-review"

// ProposeRequest is a proposal card for a new thread (FEN-451).
const ProposeRequest = "request"

// DemandEvidence is a thread or message a proposal rests on.
type DemandEvidence struct {
	// Ref is "FEN-443" or "#544" (a channel message).
	Ref  string    `json:"ref"`
	Text string    `json:"text"`
	At   time.Time `json:"at,omitzero"`
}

// DemandIdea is a proposal card's content (WatcherProposal.Demand).
type DemandIdea struct {
	Key      string           `json:"key"`
	Source   string           `json:"source,omitempty"`
	Title    string           `json:"title"`
	Evidence []DemandEvidence `json:"evidence"`
	// Thread is the thread filed once approved.
	Thread int `json:"thread,omitempty"`
}

// DemandRejection is a proposal the person turned down.
type DemandRejection struct {
	Proposal int       `json:"proposal"`
	Key      string    `json:"key"`
	Source   string    `json:"source,omitempty"`
	Title    string    `json:"title"`
	Reason   string    `json:"reason,omitempty"`
	At       time.Time `json:"at"`
}

// DemandBook is the persisted state for demand proposals and daily summaries.
type DemandBook struct {
	Rejected []DemandRejection `json:"rejected,omitempty"`
	// Posted: when each card went out (for the day's share).
	Posted []time.Time `json:"posted,omitempty"`
	// LastDigest is when the owner agent was last given the triggers'
	// activity to sum up in the channel (#572: at most once a day).
	LastDigest time.Time `json:"last_digest,omitzero"`
}

// DemandPerDay is how many proposal cards may go out per UTC day; the rest wait.
const DemandPerDay = 3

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

// ChangeDemand changes the demand state under the ledger's lock.
func (s Store) ChangeDemand(project string, change func(*DemandBook) error) (DemandBook, error) {
	var out DemandBook
	_, err := s.ChangeLedger(project, func(b *WatcherBook) error {
		if b.Demand == nil {
			b.Demand = &DemandBook{}
		}
		d := b.Demand
		if err := change(d); err != nil {
			return err
		}
		if n := len(d.Posted); n > 30 {
			d.Posted = append([]time.Time(nil), d.Posted[n-30:]...)
		}
		if n := len(d.Rejected); n > 100 {
			d.Rejected = append([]DemandRejection(nil), d.Rejected[n-100:]...)
		}
		out = *d
		return nil
	})
	return out, err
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
		for _, r := range d.Rejected {
			if r.Key == idea.Key || similarTitle(r.Title, idea.Title) {
				return fmt.Errorf("%w: the person rejected a proposal like this on %s (%q): %s", ErrInvalid, r.At.UTC().Format("2006-01-02"), r.Title, orNoReason(r.Reason))
			}
		}
		if c, err := s.Main(project); err == nil {
			for _, msg := range c.Messages {
				if p := msg.Proposal; p != nil && p.Demand != nil && p.State == ProposalPending {
					if p.Demand.Key == idea.Key || similarTitle(p.Demand.Title, idea.Title) {
						return fmt.Errorf("%w: a similar proposal is already pending (card #%d)", ErrInvalid, msg.ID)
					}
				}
			}
		}
		if d.PostedToday(now) >= DemandPerDay {
			return ErrDemandDay
		}
		p := &WatcherProposal{Action: ProposeRequest, Watcher: Watcher{Name: DemandReviewName, Title: idea.Title}, State: ProposalPending, Demand: &idea}
		var err error
		if m, err = s.postProposal(project, body, p, seen); err != nil {
			return err
		}
		d.Posted = append(d.Posted, now)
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
