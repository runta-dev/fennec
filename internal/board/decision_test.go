package board

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// needsYouRequest is a request whose agent finished asking the person.
func needsYouRequest(t *testing.T, store Store, report string) (Project, Request) {
	t.Helper()
	project, err := store.CreateProject(Project{Name: "Decisions"})
	if err != nil {
		t.Fatal(err)
	}
	request, err := store.CreateRequest(project.ID, "person", "Tidy routines", "Tidy the built-in routines")
	if err != nil {
		t.Fatal(err)
	}
	request, err = store.Complete(project.ID, request.Number, request.Session, request.Agent, report, NeedsYou)
	if err != nil {
		t.Fatal(err)
	}
	return project, request
}

func decisionMessage(t *testing.T, store Store, project string, id int) MainMessage {
	t.Helper()
	c, err := store.Main(project)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range c.Messages {
		if m.ID == id {
			return m
		}
	}
	t.Fatalf("no message #%d", id)
	return MainMessage{}
}

func listed(t *testing.T, store Store, project string, n int) Summary {
	t.Helper()
	list, err := store.Requests(project)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range list {
		if s.Number == n {
			return s
		}
	}
	t.Fatalf("no request %d", n)
	return Summary{}
}

// FEN-545: Approve sends the prepared answer to the thread as the person's
// follow-up, and the message settles; the list showed the question meanwhile.
func TestDecisionApproveSendsTheAnswer(t *testing.T) {
	store := testStore(t)
	project, request := needsYouRequest(t, store, "Audit done.\n\nShould I merge the five routines into four? I recommend it.")
	if got := listed(t, store, project.ID, request.Number).Waiting; got != "Should I merge the five routines into four?" {
		t.Fatalf("waiting from the report = %q", got)
	}
	body := "Merge the five routines into four as proposed? I recommend approving."
	m, err := store.PostDecision(project.ID, request.Number, body, Decision{Reply: "Approved: go ahead with the four routines."}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if m.Proposal == nil || m.Proposal.Action != ProposeDecision || m.Proposal.State != ProposalPending || !m.Agent {
		t.Fatalf("message: %+v", m)
	}
	if ref := fmt.Sprintf("%s-%d", project.Key, request.Number); m.Proposal.Decision.Ref != ref {
		t.Fatalf("ref %q, want %q", m.Proposal.Decision.Ref, ref)
	}
	if got := listed(t, store, project.ID, request.Number).Waiting; got != body {
		t.Fatalf("waiting = %q, want the ask", got)
	}
	out, err := store.DecideWatcher(project.ID, m.ID, DecideApprove, "jordan", "")
	if err != nil {
		t.Fatal(err)
	}
	if out.Proposal.State != ProposalApproved || !out.Proposal.Decision.Sent || out.Proposal.By != "jordan" {
		t.Fatalf("decided: %+v", out.Proposal)
	}
	r, err := store.Request(project.ID, request.Number)
	if err != nil {
		t.Fatal(err)
	}
	last := r.Messages[len(r.Messages)-1]
	if r.Status == NeedsYou || last.Author != "jordan" || last.Body != "Approved: go ahead with the four routines." {
		t.Fatalf("thread: %s, last %+v", r.Status, last)
	}
	if got := listed(t, store, project.ID, request.Number).Waiting; got != "" {
		t.Fatalf("waiting after the answer = %q", got)
	}
	if _, err := store.DecideWatcher(project.ID, m.ID, DecideApprove, "jordan", ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("second click: %v", err)
	}
}

// Disagree sends nothing to the thread and wakes the owner agent.
func TestDecisionDisagreeWakesTheOwner(t *testing.T) {
	store := testStore(t)
	project, request := needsYouRequest(t, store, "Approve the plan?")
	m, err := store.PostDecision(project.ID, request.Number, "Approve the plan? I recommend yes.", Decision{Reply: "Approved."}, 0)
	if err != nil {
		t.Fatal(err)
	}
	out, err := store.DecideWatcher(project.ID, m.ID, DecideReject, "jordan", "")
	if err != nil {
		t.Fatal(err)
	}
	if out.Proposal.State != ProposalRejected || out.Proposal.Decision.Sent {
		t.Fatalf("decided: %+v", out.Proposal)
	}
	r, _ := store.Request(project.ID, request.Number)
	if r.Status != NeedsYou || len(r.Messages) != len(request.Messages) {
		t.Fatalf("thread changed: %s, %d messages", r.Status, len(r.Messages))
	}
	c, _ := store.Main(project.ID)
	pending := c.MainPending()
	if len(pending) == 0 || pending[len(pending)-1].Wake == nil || !strings.Contains(pending[len(pending)-1].Body, "disagreed") {
		t.Fatalf("no wake: %+v", pending)
	}
	if len(c.Visible().Messages) != 1 {
		t.Fatalf("the wake shows: %+v", c.Visible().Messages)
	}
}

// A new ask edits the unanswered one in place silently (FEN-688); a thread
// that moved on closes it.
func TestDecisionSupersededAndClosed(t *testing.T) {
	store := testStore(t)
	project, request := needsYouRequest(t, store, "Which one?")
	first, err := store.PostDecision(project.ID, request.Number, "Pick A? I recommend A.", Decision{Reply: "A"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.PostDecision(project.ID, request.Number, "Still waiting: pick A? I recommend A.", Decision{Reply: "A"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID || second.EditedAt == nil {
		t.Fatalf("expected in-place edit of #%d, got #%d edited=%v", first.ID, second.ID, second.EditedAt)
	}
	ch, err := store.Main(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ch.Messages) != 1 || ch.Messages[0].Body != "Still waiting: pick A? I recommend A." {
		t.Fatalf("expected 1 edited decision message, got %+v", ch.Messages)
	}
	// FollowUpNeedsYou must not wake while a pending ask is already unanswered.
	fired, err := store.FollowUpNeedsYou(project.ID, "board-patrol", time.Now().Add(2*time.Hour))
	if err != nil || fired {
		t.Fatalf("expected no follow-up wake for pending ask, fired=%v err=%v", fired, err)
	}
	// The person answered in the thread instead.
	if _, err := store.FollowUp(project.ID, request.Number, "jordan", "B, please", nil); err != nil {
		t.Fatal(err)
	}
	out, err := store.DecideWatcher(project.ID, second.ID, DecideApprove, "jordan", "")
	if err != nil {
		t.Fatal(err)
	}
	if out.Proposal.State != ProposalClosed || out.Proposal.Decision.Sent {
		t.Fatalf("decided: %+v", out.Proposal)
	}
	r, _ := store.Request(project.ID, request.Number)
	if last := r.Messages[len(r.Messages)-1]; last.Body != "B, please" {
		t.Fatalf("sent anyway: %+v", last)
	}
	if _, err := store.PostDecision(project.ID, request.Number, "Pick A?", Decision{Reply: "A"}, 0); !errors.Is(err, ErrConflict) {
		t.Fatalf("ask about a working thread: %v", err)
	}
}

func TestFormEditsPendingInPlace(t *testing.T) {
	store := testStore(t)
	project, request := needsYouRequest(t, store, "Please sign in")
	first, err := store.PostForm(project.ID, "Please sign in to service A: https://example.com/login", MessageForm{Kind: "task", Number: request.Number})
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.PostForm(project.ID, "Please sign in to service A: https://example.com/login/new", MessageForm{Kind: "task", Number: request.Number})
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID || second.EditedAt == nil {
		t.Fatalf("expected in-place form edit of #%d, got #%d edited=%v", first.ID, second.ID, second.EditedAt)
	}
	ch, _ := store.Main(project.ID)
	if len(ch.Messages) != 1 || ch.Messages[0].Body != "Please sign in to service A: https://example.com/login/new" {
		t.Fatalf("expected 1 edited form message, got %+v", ch.Messages)
	}
}

func TestDecisionIsShort(t *testing.T) {
	store := testStore(t)
	project, request := needsYouRequest(t, store, "Which one?")
	for _, body := range []string{"", strings.Repeat("x", DecisionMaxRunes+1), "Summary.\n\nAnd a question?"} {
		if _, err := store.PostDecision(project.ID, request.Number, body, Decision{Reply: "A"}, 0); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%q: %v", body, err)
		}
	}
	if _, err := store.PostDecision(project.ID, request.Number, "Pick A?", Decision{}, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no answer: %v", err)
	}
	if _, err := store.PostDecision(project.ID, request.Number, "Pick A?", Decision{Kind: "bogus", Reply: "A"}, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid kind: %v", err)
	}
}

// FEN-571: kind="action" asks the person to perform a manual step ("I did it" /
// "Not now"); default kind is "approve". Clicking "Not now" wakes the owner
// with an "action deferred" note instead of "disagreed".
func TestDecisionActionKindAndDeferral(t *testing.T) {
	store := testStore(t)
	project, request := needsYouRequest(t, store, "Please rename the device in Tailscale and disable key expiry.")
	m, err := store.PostDecision(project.ID, request.Number, "Rename the TV to prismplus-tv in Tailscale and turn off key expiry.", Decision{
		Kind:  DecisionAction,
		Reply: "Done: renamed the TV and disabled key expiry.",
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if m.Proposal.Decision.Kind != DecisionAction || !m.Proposal.Decision.IsAction() {
		t.Fatalf("kind = %q, want %q", m.Proposal.Decision.Kind, DecisionAction)
	}
	out, err := store.DecideWatcher(project.ID, m.ID, DecideReject, "jordan", "")
	if err != nil {
		t.Fatal(err)
	}
	if out.Proposal.State != ProposalRejected || out.Proposal.Decision.Sent {
		t.Fatalf("decided: %+v", out.Proposal)
	}
	c, _ := store.Main(project.ID)
	pending := c.MainPending()
	if len(pending) == 0 || pending[len(pending)-1].Wake == nil || !strings.Contains(pending[len(pending)-1].Body, "Not now") || pending[len(pending)-1].Wake.Finding != "action deferred" {
		t.Fatalf("expected action deferred wake: %+v", pending)
	}
	// Default kind when omitted is "approve".
	m2, err := store.PostDecision(project.ID, request.Number, "Switch DNS back to AdGuard? I recommend it.", Decision{Reply: "Yes, switch back."}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if m2.Proposal.Decision.Kind != DecisionApprove || m2.Proposal.Decision.IsAction() {
		t.Fatalf("default kind = %q, want %q", m2.Proposal.Decision.Kind, DecisionApprove)
	}
}

// Approving a question the agent waits on in its session answers it there.
func TestDecisionAnswersTheSessionQuestion(t *testing.T) {
	store := testStore(t)
	project, _ := store.CreateProject(Project{Name: "Nebula"})
	request, _ := store.CreateRequest(project.ID, "person", "Choose", "Choose")
	if _, err := store.Reconcile(project.ID, request.Number, request.Session, "live"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Ask(project.ID, request.Number, request.Session); err != nil {
		t.Fatal(err)
	}
	question := Question{ID: "q1", App: "claude-code", Kind: "question", Items: []QuestionItem{{Question: "Which color?", Options: []QuestionOption{{Label: "Blue"}, {Label: "Green"}}}}}
	request, err := store.SetQuestion(project.ID, request.Number, request.Session, question)
	if err != nil {
		t.Fatal(err)
	}
	if got := listed(t, store, project.ID, request.Number).Waiting; got != "Which color?" {
		t.Fatalf("waiting = %q", got)
	}
	m, err := store.PostDecision(project.ID, request.Number, "Blue or green? I recommend blue.", Decision{Answer: &Answer{Question: "q1", Picks: [][]int{{0}}}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	out, err := store.DecideWatcher(project.ID, m.ID, DecideApprove, "jordan", "")
	if err != nil {
		t.Fatal(err)
	}
	if out.Proposal.State != ProposalApproved {
		t.Fatalf("decided: %+v", out.Proposal)
	}
	r, _ := store.Request(project.ID, request.Number)
	if r.Answer == nil || r.Answer.Author != "jordan" || len(r.Answer.Picks) != 1 || r.Answer.Picks[0][0] != 0 {
		t.Fatalf("answer: %+v", r.Answer)
	}
}

// The ask counts as the channel mention the follow-up schedule waits from.
func TestDecisionCountsAsMention(t *testing.T) {
	store := testStore(t)
	project, request := needsYouRequest(t, store, "Which one?")
	since := needsSince(request)
	now := since.Add(5 * time.Minute)
	store.Now = func() time.Time { return now }
	if _, err := store.PostDecision(project.ID, request.Number, "Pick A? I recommend A.", Decision{Reply: "A"}, 0); err != nil {
		t.Fatal(err)
	}
	now = since.Add(NeedsFollowupBase + time.Minute)
	if fired, err := store.FollowUpNeedsYou(project.ID, "board-patrol", now); fired || err != nil {
		t.Fatalf("reminded right after the ask: %t %v", fired, err)
	}
	text, err := store.NeedsYouContext(project.ID, now)
	if err != nil || !strings.Contains(text, "Your last ask") || !strings.Contains(text, "thread action=ask") {
		t.Fatal(text, err)
	}
}

// An ask from before the agent's latest report is not what it waits on now.
func TestWaitingIgnoresAnOldAsk(t *testing.T) {
	at := time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)
	r := Request{Status: NeedsYou, Ask: &Ask{Text: "Old question?", At: at},
		Messages: []Message{{Agent: "codex", Body: "Done the first part. Which region should it deploy to?", At: at.Add(time.Minute)}}}
	if got := Waiting(r); got != "Which region should it deploy to?" {
		t.Fatalf("got %q", got)
	}
	r.Status = Working
	if got := Waiting(r); got != "" {
		t.Fatalf("working: %q", got)
	}
}

func TestLastQuestion(t *testing.T) {
	cases := map[string]string{
		"Plan below.\n\n| a | b? |\n\n**\u662f\u5426\u6279\u51c6\u8fd9\u4e2a\u56db\u9879\u65b9\u6848\uff1f**\u6279\u51c6\u540e\u5b9e\u65bd\u3002": "\u662f\u5426\u6279\u51c6\u8fd9\u4e2a\u56db\u9879\u65b9\u6848\uff1f",
		"See https://x.dev/a?b=1 for logs.":              "",
		"Done. Should I also ship it? Then I can close.": "Should I also ship it?",
		"- Option A?\n```\nwhat?\n```\nAll done.":        "Option A?",
		"No questions here.":                             "",
	}
	for in, want := range cases {
		if got := lastQuestion(in); got != want {
			t.Errorf("lastQuestion(%q) = %q, want %q", in, got, want)
		}
	}
}
