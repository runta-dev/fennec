package board

import (
	"errors"
	"strings"
	"testing"
)

// FEN-477 (#716): Ignore closes an agenda card without approving it, and the
// owner agent is told it was not approved; other cards can't be ignored.
func TestIgnoringAnAgendaCard(t *testing.T) {
	s, p := watcherProject(t)
	card, _, err := s.ProposeAgendaWeek(p.ID, "Next: the first episode opens at once", "Switching episodes is seamless now.", AgendaWeek{Kind: AgendaCardAlign, Week: "2026-W49", Plan: []string{"Cold start under 2 s"}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.DecideWatcher(p.ID, card.ID, DecideIgnore, "shiqi", "")
	if err != nil || m.Proposal == nil || m.Proposal.State != ProposalIgnored || m.Proposal.By != "shiqi" {
		t.Fatalf("ignore: %+v %v", m.Proposal, err)
	}
	c, _ := s.Main(p.ID)
	last := c.Messages[len(c.Messages)-1]
	if last.Wake == nil || !last.Quiet || !strings.Contains(last.Body, "NOT approved") || !strings.Contains(last.Body, "#") {
		t.Fatalf("owner not told: %+v", last)
	}
	if _, err := s.DecideWatcher(p.ID, card.ID, DecideApprove, "shiqi", ""); !errors.Is(err, ErrDecided) {
		t.Fatalf("approve after ignore: %v", err)
	}
	if got := proposalOutcome(m.Proposal); !strings.Contains(got, "ignored") {
		t.Fatalf("history: %q", got)
	}
	trigger, err := s.ProposeWatcher(p.ID, ProposeCreate, ciFix(), "why", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DecideWatcher(p.ID, trigger.ID, DecideIgnore, "shiqi", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("ignoring a trigger card: %v", err)
	}
}
