package board

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// The owner agent's work sessions (FEN-471, #648, #650, #652, #654).
// Besides being woken by events, each project's owner agent works its
// agenda (AGENDA.md: Focus, Routines, Dirty work, Parking lot) around the
// clock, at a pace set by how much of the subscriptions' allowance is
// left: it picks the next thing most worth moving, does it, and keeps the
// agenda up to date. Once a week it posts an agenda card: what moved last
// week and what it plans this week; the person approves it with one tap or
// answers it with a few words.
//
// The sessions' state is the "agenda" section of watcher-ledger.json,
// under the ledger's lock (like the demand review's).

// AgendaName is the work sessions' name among the triggers.
const AgendaName = "agenda"

// ProposeAgenda is an agenda card (WatcherProposal.Agenda): the person's
// one light way to align the owner agent's priorities (#659).
const ProposeAgenda = "agenda"

// Agenda card kinds.
const (
	// AgendaCardWeek: once a week, what moved and what is planned.
	AgendaCardWeek = "week"
	// AgendaCardAlign: whenever progress calls for it (a milestone reached,
	// a Focus done or stuck, the direction looking wrong): the next
	// milestone or a change of priorities, for the person's yes (#659).
	AgendaCardAlign = "align"
)

// AgendaWeek is an agenda card's content.
type AgendaWeek struct {
	// Kind is AgendaCardWeek (the default) or AgendaCardAlign.
	Kind string `json:"kind,omitempty"`
	// Week is the ISO week it was posted in, e.g. "2026-W49", in the
	// person's zone.
	Week string `json:"week"`
	// Done is what moved (last week, or since the last alignment), Plan
	// what is planned or proposed next: one short line each, in the
	// person's language.
	Done []string `json:"done,omitempty"`
	Plan []string `json:"plan,omitempty"`
}

// AgendaSession is one work session: when, why it started, and whether
// the owner agent was woken.
type AgendaSession struct {
	At time.Time `json:"at"`
	// Why: the changes since the last session it saw ("2 threads finished",
	// "the person edited the agenda"), or "week" for the weekly card.
	Why []string `json:"why,omitempty"`
	// Outcome: "quiet" (nothing changed, the model was not called),
	// "pending" (woken), "acted" or "nothing" (how the run ended).
	Outcome string `json:"outcome"`
	Actions int    `json:"actions,omitempty"`
	// Quota is how much allowance was left (owner/usage.go): it set the
	// pace.
	Quota string `json:"quota,omitempty"`
}

// AgendaBook is the work sessions' state.
type AgendaBook struct {
	// Last is the last session (quiet or not); Woke the last one that woke
	// the owner agent: what changed since then decides whether the next
	// one does.
	Last time.Time `json:"last,omitzero"`
	Woke time.Time `json:"woke,omitzero"`
	// Week is the ISO week of the last weekly card, Card its message id.
	Week string `json:"week,omitempty"`
	Card int    `json:"card,omitempty"`
	// Align is the latest alignment card, Aligned when the person last
	// answered an agenda card of either kind (progress since then may call
	// for the next one).
	Align   int       `json:"align,omitempty"`
	Aligned time.Time `json:"aligned,omitzero"`
	// Asked is the ISO week a session last asked for the card, so it is
	// asked for once a week, not at every session until it is posted.
	Asked    string          `json:"asked,omitempty"`
	Sessions []AgendaSession `json:"sessions,omitempty"`
}

const agendaSessionsKept = 60

// ChangeAgenda changes a project's work-session state under the ledger's
// lock and returns it as written.
func (s Store) ChangeAgenda(project string, change func(*AgendaBook) error) (AgendaBook, error) {
	var out AgendaBook
	_, err := s.ChangeLedger(project, func(b *WatcherBook) error {
		if b.Agenda == nil {
			b.Agenda = &AgendaBook{}
		}
		if err := change(b.Agenda); err != nil {
			return err
		}
		if n := len(b.Agenda.Sessions); n > agendaSessionsKept {
			b.Agenda.Sessions = append([]AgendaSession(nil), b.Agenda.Sessions[n-agendaSessionsKept:]...)
		}
		out = *b.Agenda
		return nil
	})
	return out, err
}

// FinishAgendaSession records how the latest woken session ended.
func (s Store) FinishAgendaSession(project string, actions []string) error {
	_, err := s.ChangeAgenda(project, func(a *AgendaBook) error {
		for i := len(a.Sessions) - 1; i >= 0; i-- {
			if a.Sessions[i].Outcome == "pending" {
				a.Sessions[i].Outcome, a.Sessions[i].Actions = "nothing", len(actions)
				if len(actions) > 0 {
					a.Sessions[i].Outcome = "acted"
				}
				break
			}
		}
		return nil
	})
	return err
}

// ISOWeek names t's ISO week in loc, e.g. "2026-W49".
func ISOWeek(t time.Time, loc *time.Location) string {
	y, w := t.In(loc).ISOWeek()
	return fmt.Sprintf("%d-W%02d", y, w)
}

// ProposeAgendaWeek posts an agenda card, or rewrites the waiting one of
// its kind (the person asked for a few words changed): the week's card
// while it waits, the latest alignment card while it waits. A waiting card
// of an earlier week is superseded. It returns the card and whether it was
// rewritten.
func (s Store) ProposeAgendaWeek(project, title, body string, week AgendaWeek, seen int) (MainMessage, bool, error) {
	title, body = strings.TrimSpace(title), strings.TrimSpace(body)
	week.Done, week.Plan = agendaLines(week.Done), agendaLines(week.Plan)
	if week.Kind == "" {
		week.Kind = AgendaCardWeek
	}
	switch {
	case week.Kind != AgendaCardWeek && week.Kind != AgendaCardAlign:
		return MainMessage{}, false, fmt.Errorf("%w: kind is week or align", ErrInvalid)
	case title == "" || utf8.RuneCountInString(title) > 80 || strings.ContainsAny(title, "\r\n"):
		return MainMessage{}, false, fmt.Errorf("%w: title: one short line, at most 80 characters", ErrInvalid)
	case utf8.RuneCountInString(body) > 1500:
		return MainMessage{}, false, fmt.Errorf("%w: text: at most a few sentences", ErrInvalid)
	case len(week.Plan) == 0 || len(week.Plan) > 7 || len(week.Done) > 7:
		return MainMessage{}, false, fmt.Errorf("%w: plan: 1 to 7 lines; done: at most 7", ErrInvalid)
	case week.Week == "":
		return MainMessage{}, false, fmt.Errorf("%w: week", ErrInvalid)
	}
	var out MainMessage
	rewritten := false
	_, err := s.ChangeAgenda(project, func(a *AgendaBook) error {
		waiting := a.Align
		if week.Kind == AgendaCardWeek {
			waiting = 0
			if a.Week == week.Week {
				waiting = a.Card
			}
		}
		if waiting > 0 {
			answered := false
			_, err := s.changeMain(project, func(c *MainChannel) error {
				for i := range c.Messages {
					m := &c.Messages[i]
					if m.ID != waiting || m.Proposal == nil {
						continue
					}
					if m.Proposal.State == ProposalApproved {
						answered = true
					}
					if m.Proposal.State != ProposalPending {
						continue
					}
					w := week
					m.Body, m.Proposal.Watcher.Title, m.Proposal.Agenda = body, title, &w
					out, rewritten = *m, true
				}
				return nil
			})
			if err != nil || rewritten {
				return err
			}
			if answered && week.Kind == AgendaCardWeek {
				return fmt.Errorf("%w: this week's card #%d was already approved; change AGENDA.md instead", ErrInvalid, waiting)
			}
		}
		if prev := map[string]int{AgendaCardWeek: a.Card, AgendaCardAlign: a.Align}[week.Kind]; prev > 0 {
			s.supersede(project, prev)
		}
		w := week
		p := &WatcherProposal{Action: ProposeAgenda, Watcher: Watcher{Name: AgendaName, Title: title}, State: ProposalPending, Agenda: &w}
		m, err := s.postProposal(project, body, p, seen)
		if err != nil {
			return err
		}
		if week.Kind == AgendaCardWeek {
			a.Week, a.Card = week.Week, m.ID
		} else {
			a.Align = m.ID
		}
		out = m
		return nil
	})
	return out, rewritten, err
}

func agendaLines(in []string) []string {
	var out []string
	for _, l := range in {
		l = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "-*•"))
		if l == "" {
			continue
		}
		if r := []rune(l); len(r) > 160 {
			l = string(r[:160]) + "…"
		}
		out = append(out, l)
	}
	return out
}

// decideAgenda records the person's answer to an agenda card: approve,
// turn it down with what to change, or ignore it (FEN-477: closed, not
// approved; the owner agent is told so). The owner agent is woken when there
// is something to do: an approved alignment card goes into AGENDA.md; a
// card turned down is changed as the person said.
func (s Store) decideAgenda(project string, id int, decision, by, reason string) (MainMessage, error) {
	if decision == DecideStop {
		return MainMessage{}, fmt.Errorf("%w: an agenda card is approved or answered", ErrInvalid)
	}
	now := s.now()
	var out MainMessage
	wake := ""
	_, err := s.changeMain(project, func(c *MainChannel) error {
		for i := range c.Messages {
			m := &c.Messages[i]
			if m.ID != id || m.Proposal == nil {
				continue
			}
			p := m.Proposal
			align := p.Agenda != nil && p.Agenda.Kind == AgendaCardAlign
			switch {
			case p.State == ProposalRejected && decision == DecideReject:
				if reason != "" {
					p.Reason, wake = reason, "rejected"
				}
			case p.State != ProposalPending:
				return ErrDecided
			case decision == DecideApprove:
				p.State = ProposalApproved
				if align {
					wake = "approved"
				}
			case decision == DecideIgnore:
				p.State, wake = ProposalIgnored, "ignored"
			default:
				p.State, p.Reason, wake = ProposalRejected, reason, "rejected"
			}
			if p.By == "" {
				p.By, p.At = by, &now
			}
			out = *m
			return nil
		}
		return ErrNotFound
	})
	if err != nil {
		return out, err
	}
	if _, err := s.ChangeAgenda(project, func(a *AgendaBook) error {
		a.Aligned = now
		return nil
	}); err != nil {
		return out, err
	}
	var body string
	switch wake {
	case "approved":
		body = fmt.Sprintf("## Agenda card answered\n\nThe person approved your alignment card #%d. Make AGENDA.md say what it proposed (targeted edits, why: card #%d approved), then move on it. Post nothing about it.", id, id)
	case "ignored":
		body = fmt.Sprintf("## Agenda card answered\n\nThe person ignored agenda card #%d: it is NOT approved. Don't put what it proposed into AGENDA.md and don't post it again unchanged; keep working from AGENDA.md as it is. Post nothing about it.", id)
	case "rejected":
		body = fmt.Sprintf("## Agenda card answered\n\nThe person turned down agenda card #%d", id)
		if out.Proposal != nil && out.Proposal.Reason != "" {
			body += " and said: " + oneLine(out.Proposal.Reason, 600)
		} else {
			body += " without saying why"
		}
		body += ".\nChange AGENDA.md as they said (with why), then post the card again with agenda (same kind: it is posted anew). With no reason, ask them in one short line what to change."
	}
	if body != "" {
		if _, err := s.WakeOwner(project, OwnerWake{Ingestion: AgendaName, Kind: "agenda", Finding: "agenda card answered"}, body); err != nil {
			return out, err
		}
	}
	return out, nil
}
