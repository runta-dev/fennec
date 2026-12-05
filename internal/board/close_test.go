package board

import (
	"bytes"
	"errors"
	"strconv"
	"strings"
	"testing"
)

func workingRun(t *testing.T) (Store, Project, Request) {
	t.Helper()
	store := Store{Home: t.TempDir(), RunID: RunIDs("calm-fox", "green-leaf")}
	p, err := store.CreateProject(Project{Name: "Close"})
	if err != nil {
		t.Fatal(err)
	}
	// Only requests from a channel may be closed by their agent (FEN-255).
	r, err := store.PostFeedback(p.ID, External{Name: "Casey", Channel: "discord"}, "Spins after login", "Stuck on the loading screen")
	if err != nil {
		t.Fatal(err)
	}
	if r.Session != "calm-fox" || !r.Starting() {
		t.Fatal(r)
	}
	return store, p, r
}

func ownerRun(t *testing.T) (Store, Project, Request) {
	t.Helper()
	store := Store{Home: t.TempDir(), RunID: RunIDs("calm-fox", "green-leaf")}
	p, err := store.CreateProject(Project{Name: "Close"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := store.CreateRequestWith(p.ID, "me", "Why is the sky blue?", "Just curious", nil, Choice{})
	if err != nil {
		t.Fatal(err)
	}
	// Feedback joins the owner's request: it is Feedback, but still the owner's.
	if r, err = store.AddFeedback(p.ID, r.Number, External{Name: "Casey", Channel: "discord"}, "Same question"); err != nil || !r.IsFeedback() || r.FromChannel() {
		t.Fatal("owner request with Feedback", err)
	}
	if r.Session != "calm-fox" || !r.Starting() {
		t.Fatal(r)
	}
	return store, p, r
}

// FEN-255: a request the owner posted (Desktop, iOS) is never closed by its
// agent, even when it needed no code change and even if Feedback joined
// it; the agent reports resolved and the owner marks it done.
func TestAgentCannotCloseOwnerRequest(t *testing.T) {
	store, p, r := ownerRun(t)
	if _, err := store.Close(p.ID, r.Number, "calm-fox", "claude", "Rayleigh scattering.", "Discussion, answered"); !errors.Is(err, ErrOwnerRequest) {
		t.Fatal("closed an owner request", err)
	}
	got, _ := store.Request(p.ID, r.Number)
	if got.Status != Working || got.Closed != nil || len(got.Messages) != len(r.Messages) {
		t.Fatalf("refused close changed the request: %s %+v", got.Status, got.Closed)
	}
	err := AgentCommand(store.Home, []string{"reply", p.ID, strconv.Itoa(r.Number), "claude", "calm-fox", "done", "Discussion, answered"}, strings.NewReader("Rayleigh scattering."), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "resolved") {
		t.Fatal("command closed an owner request", err)
	}
	prompt := RunPrompt(p, r, "fennec-terminal thread")
	if strings.Contains(prompt, "done \"<reason>\"") || !strings.Contains(prompt, "never close it yourself") {
		t.Fatal(prompt)
	}
	if got := SteerPrompt(p, r, []Message{{Body: "and sunsets?"}}, "fennec-terminal thread"); strings.Contains(got, "<reason>") || !strings.Contains(got, "do not close it") {
		t.Fatal(got)
	}
	if got, err := store.Complete(p.ID, r.Number, "calm-fox", "claude", "Rayleigh scattering.", NeedsYou); err != nil || got.Status != NeedsYou {
		t.Fatalf("handed back: %s %v", got.Status, err)
	}
}

// An owner request without Feedback that needed no code change goes to review.
func TestOwnerRequestWithoutCodeGoesToReview(t *testing.T) {
	store := Store{Home: t.TempDir(), RunID: RunIDs("calm-fox")}
	p, _ := store.CreateProject(Project{Name: "Close"})
	r, _ := store.CreateRequest(p.ID, "me", "Is X a good idea?", "Discuss")
	if _, err := store.Close(p.ID, r.Number, "calm-fox", "claude", "", "Answered"); !errors.Is(err, ErrOwnerRequest) {
		t.Fatal(err)
	}
	if got, err := store.Complete(p.ID, r.Number, "calm-fox", "claude", "Yes, because…", Resolved); err != nil || got.Status != Review {
		t.Fatalf("resolved: %s %v", got.Status, err)
	}
}

// FEN-220: an agent closes a request that needed no code change itself,
// with a reason the thread shows; it does not wait for review.
func TestAgentClosesWithReason(t *testing.T) {
	store, p, r := workingRun(t)
	if _, err := store.Close(p.ID, r.Number, "calm-fox", "claude", "", "  "); !errors.Is(err, ErrInvalid) {
		t.Fatal("closed without a reason", err)
	}
	if _, err := store.Complete(p.ID, r.Number, "calm-fox", "claude", "Closing", Done); !errors.Is(err, ErrInvalid) {
		t.Fatal("Complete closed without a reason", err)
	}
	if _, err := store.Close(p.ID, r.Number, "other-run", "claude", "", "Duplicate"); !errors.Is(err, ErrConflict) {
		t.Fatal("a stale run closed the request", err)
	}
	got, err := store.Close(p.ID, r.Number, "calm-fox", "claude", "Same as FEN-1; fixed in 1.4.2.", " Already fixed in 1.4.2. ")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != Resolved || !got.Reclaim || got.Closed == nil {
		t.Fatalf("not closed: %+v", got)
	}
	if c := got.Closed; c.By != "claude" || c.Run != "calm-fox" || c.Reason != "Already fixed in 1.4.2." || c.At.IsZero() {
		t.Fatalf("closure: %+v", c)
	}
	if last := got.Messages[len(got.Messages)-1]; last.Agent != "claude" || last.Body != "Same as FEN-1; fixed in 1.4.2." || got.Delivered != last.ID {
		t.Fatalf("last message: %+v (delivered %d)", last, got.Delivered)
	}
	if run := got.Runs[len(got.Runs)-1]; run.State != Resolved || run.Finished == nil {
		t.Fatalf("run: %+v", run)
	}
	// A retried command changes nothing.
	again, err := store.Close(p.ID, r.Number, "calm-fox", "claude", "Same as FEN-1; fixed in 1.4.2.", "Already fixed in 1.4.2.")
	if err != nil || len(again.Messages) != len(got.Messages) {
		t.Fatal("repeat close", err, len(again.Messages))
	}
	// Reopening clears it.
	reopened, err := store.Change(p.ID, r.Number, NeedsYou)
	if err != nil || reopened.Closed != nil || reopened.Status != NeedsYou {
		t.Fatalf("reopen: %+v %v", reopened.Closed, err)
	}
}

func TestAgentCloseWithoutMessage(t *testing.T) {
	store, p, r := workingRun(t)
	before := len(r.Messages)
	got, err := store.Close(p.ID, r.Number, "calm-fox", "claude", "", "Spam")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Messages) != before || got.Closed == nil || got.Closed.Reason != "Spam" {
		t.Fatalf("messages %d, closure %+v", len(got.Messages), got.Closed)
	}
	// The person writing again starts a new run at once, unclosed.
	got, err = store.FollowUp(p.ID, r.Number, "me", "It still happens on 1.4.2", nil)
	if err != nil || got.Status != Working || got.Session != "green-leaf" || !got.Starting() || got.Closed != nil || got.Reclaim {
		t.Fatalf("follow-up: %s %+v %v", got.Status, got.Closed, err)
	}
}

// A message that arrived while the agent was closing wins: the request goes
// back to the agent, and the reason stays in the thread.
func TestAgentCloseWithPendingFollowUp(t *testing.T) {
	store, p, r := workingRun(t)
	if _, err := store.FollowUp(p.ID, r.Number, "me", "Wait, it's on 1.4.2", nil); err != nil {
		t.Fatal(err)
	}
	got, err := store.Close(p.ID, r.Number, "calm-fox", "claude", "", "Already fixed")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != Working || got.Session != "green-leaf" || !got.Starting() || got.Closed != nil || got.Reclaim || got.Messages[len(got.Messages)-1].Body != "Already fixed" {
		t.Fatalf("closed over a pending message: %s %+v", got.Status, got.Closed)
	}
}

func TestThreadReplyDoneCommand(t *testing.T) {
	store, p, r := workingRun(t)
	n := strconv.Itoa(r.Number)
	var out bytes.Buffer
	err := AgentCommand(store.Home, []string{"reply", p.ID, n, "claude", "calm-fox", "done"}, strings.NewReader(""), &out)
	if err == nil || !strings.Contains(err.Error(), "reason") {
		t.Fatal("done without a reason", err)
	}
	if err = AgentCommand(store.Home, []string{"reply", p.ID, n, "claude", "calm-fox", "resolved", "extra"}, strings.NewReader("x"), &out); err == nil {
		t.Fatal("resolved took a reason")
	}
	if err = AgentCommand(store.Home, []string{"reply", p.ID, n, "claude", "calm-fox", "done", "Not a bug"}, strings.NewReader("Works as designed.\n"), &out); err != nil {
		t.Fatal(err)
	}
	got, _ := store.Request(p.ID, r.Number)
	if got.Status != Resolved || got.Closed == nil || got.Closed.Reason != "Not a bug" || got.Messages[len(got.Messages)-1].Body != "Works as designed." {
		t.Fatalf("%s %+v", got.Status, got.Closed)
	}
}

func TestRunPromptTellsWhenToClose(t *testing.T) {
	_, p, r := workingRun(t)
	got := RunPrompt(p, r, "fennec-terminal thread")
	if !strings.Contains(got, "`"+ShortCommand+" reply done \"<reason>\"`") || !strings.Contains(got, "fennec-terminal thread reply "+p.ID+" "+strconv.Itoa(r.Number)+" claude calm-fox resolved") || !strings.Contains(got, "If you changed code, never close it") {
		t.Fatal(got)
	}
}

// A Feedback request that needed no code change is closed with a reason
// without a release (FEN-230's gate is only for resolved), and the
// Feedback prompt names the command.
func TestFeedbackRequestClosesWithoutRelease(t *testing.T) {
	s, p := feedbackStore(t)
	r, _ := s.Request(p.ID, 1)
	if prompt := RunPrompt(p, r, "fen thread"); !strings.Contains(prompt, ShortCommand+" reply done \"<reason>\"") {
		t.Fatal(prompt)
	}
	got, err := s.Close(p.ID, 1, "calm-fox", "claude", "", "Not a bug: works as designed")
	if err != nil || got.Status != Resolved || got.Closed == nil {
		t.Fatalf("%s %+v %v", got.Status, got.Closed, err)
	}
}

func TestThreadReplyTooShortIsUsage(t *testing.T) {
	// Without a run handle: an agent's own FENNEC_THREAD_RUN would expand this
	// short reply instead of rejecting it (FEN-828).
	t.Setenv(RunHandleEnv, "")
	store, p, r := workingRun(t)
	err := AgentCommand(store.Home, []string{"reply", p.ID, strconv.Itoa(r.Number)}, strings.NewReader(""), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatal(err)
	}
}

// FEN-1028: an agent's reply on a traced request carries the request's trace
// with one run per session, so clients can report the reply they received.
func TestAgentReplyCarriesRequestTrace(t *testing.T) {
	store := Store{Home: t.TempDir(), RunID: RunIDs("calm-fox")}
	p, _ := store.CreateProject(Project{Name: "Trace"})
	r, _ := store.CreateRequest(p.ID, "me", "Is X a good idea?", "Discuss")
	if r.Trace.MessageID == "" {
		t.Fatal("request has no trace")
	}
	got, err := store.Complete(p.ID, r.Number, "calm-fox", "claude", "Yes, because…", NeedsYou)
	if err != nil {
		t.Fatal(err)
	}
	reply := got.Messages[len(got.Messages)-1]
	if reply.Trace == nil || reply.Trace.MessageID != r.Trace.MessageID || reply.Trace.ProjectID != r.Trace.ProjectID ||
		reply.Trace.RunID == "" || reply.Trace.RunID == "calm-fox" || *reply.Trace != r.Trace.RunFor("calm-fox") {
		t.Fatalf("reply trace %+v, request %+v", reply.Trace, r.Trace)
	}
	if got.Messages[0].Trace != nil {
		t.Fatalf("the person's message got a reply trace: %+v", got.Messages[0].Trace)
	}
}
