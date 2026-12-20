package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

// steerFixture is a request whose run is live, served by a board call that
// stands in for the daemon. afterContinue plays the scheduler: it runs once
// the follow-up has been written.
type steerFixture struct {
	store     board.Store
	project   board.Project
	request   board.Request
	calls     int
	continue_ func(board.Request)
}

func newSteerFixture(t *testing.T) *steerFixture {
	t.Helper()
	old := steerPollEvery
	steerPollEvery = 5 * time.Millisecond
	t.Cleanup(func() { steerPollEvery = old })
	f := &steerFixture{store: board.Store{Home: t.TempDir()}}
	var err error
	if f.project, err = f.store.CreateProject(board.Project{Name: "Steer", Workers: []board.Worker{{Agent: "claude", On: true}}}); err != nil {
		t.Fatal(err)
	}
	if f.request, err = f.store.CreateRequest(f.project.ID, "me", "Steer test", "Start"); err != nil {
		t.Fatal(err)
	}
	if _, err = f.store.Reconcile(f.project.ID, 1, f.request.Session, "live"); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *steerFixture) call(ctx context.Context, method string, params map[string]any, into any) error {
	body, _ := json.Marshal(params["body"])
	path := params["path"].(string)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(params["method"].(string), path, bytes.NewReader(body))
	request.Host = "board.fennec"
	f.store.Handler().ServeHTTP(recorder, request)
	if recorder.Code != 200 {
		panic(recorder.Body.String())
	}
	if strings.HasSuffix(path, "/continue") && f.continue_ != nil {
		var posted board.Request
		json.Unmarshal(recorder.Body.Bytes(), &posted)
		f.continue_(posted)
	}
	f.calls++
	return json.Unmarshal(recorder.Body.Bytes(), into)
}

func (f *steerFixture) steer(args ...string) (string, error) {
	var output bytes.Buffer
	args = append([]string{"steer", "--project", f.project.ID, "--number", "1", "--body", "Please also check the logs", "--json"}, args...)
	err := runSessionCommand(args, strings.NewReader(""), &output, f.call)
	return output.String(), err
}

func pendingUIDs(r board.Request) []string {
	var uids []string
	for _, m := range r.PendingFollowUps() {
		uids = append(uids, m.UID)
	}
	return uids
}

// The scheduler typed the follow-up and Cursor took it: steer reports it
// delivered, and the board counts it as delivered only now.
func TestSessionSteerReportsDeliveredOnceTheAgentSubmittedIt(t *testing.T) {
	f := newSteerFixture(t)
	before := f.request.Delivered
	f.continue_ = func(posted board.Request) {
		if posted.Delivered != before {
			t.Errorf("delivered moved before confirmation: %d -> %d", before, posted.Delivered)
		}
		go func() {
			time.Sleep(30 * time.Millisecond)
			if _, err := f.store.Steer(f.project.ID, 1, f.request.Session, pendingUIDs(posted)); err != nil {
				t.Error(err)
			}
		}()
	}
	output, err := f.steer()
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Delivered int
		Delivery  struct{ State string }
		Messages  []board.Message
	}
	if json.Unmarshal([]byte(output), &result) != nil || result.Delivery.State != "delivered" || result.Delivered != before+1 {
		t.Fatalf("not reported as delivered: %s", output)
	}
	if f.calls < 3 {
		t.Fatalf("returned before waiting for the agent: %d board calls", f.calls)
	}
}

// Cursor never took the text (it sits in its follow-ups box): the scheduler
// fails the input with a reason and steer says so instead of success.
func TestSessionSteerFailsWhenTheAgentLeftItUnsubmitted(t *testing.T) {
	f := newSteerFixture(t)
	before := f.request.Delivered
	f.continue_ = func(board.Request) {
		if _, err := f.store.FailInputWith(f.project.ID, 1, f.request.Session, "still queued in the agent's follow-ups"); err != nil {
			t.Error(err)
		}
	}
	output, err := f.steer()
	want := "queued, not submitted: still queued in the agent's follow-ups"
	if err == nil || ExitCode(err) != 1 || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), `"code":"not_submitted"`) || output != "" {
		t.Fatalf("steer did not fail: %v / %q", err, output)
	}
	current, _ := f.store.Request(f.project.ID, 1)
	if current.Delivered != before || current.Status != board.Unknown || !current.HasPendingFollowUp() {
		t.Fatalf("a failed steer counted as delivered: %+v", current)
	}
	// Without --json the message is exactly the status line.
	f.continue_ = func(board.Request) {
		f.store.FailInputWith(f.project.ID, 1, f.request.Session, "still queued in the agent's follow-ups")
	}
	f.store.Retry(f.project.ID, 1)
	var plain bytes.Buffer
	current, _ = f.store.Request(f.project.ID, 1)
	f.request = current
	f.store.Reconcile(f.project.ID, 1, current.Session, "live")
	err = runSessionCommand([]string{"steer", "--project", f.project.ID, "--number", "1", "--body", "again"}, strings.NewReader(""), &plain, f.call)
	if err == nil || err.Error() != want {
		t.Fatalf("plain error: %v", err)
	}
}

// Nothing was reported before the wait ended: not delivered either.
func TestSessionSteerFailsWhenTheAgentNeverConfirms(t *testing.T) {
	f := newSteerFixture(t)
	output, err := f.steer("--timeout", "150ms")
	if err == nil || ExitCode(err) != 1 || !strings.Contains(err.Error(), "queued, not submitted: not confirmed") || output != "" {
		t.Fatalf("steer reported success without confirmation: %v / %q", err, output)
	}
	current, _ := f.store.Request(f.project.ID, 1)
	if current.Delivered != f.request.Delivered || !current.HasPendingFollowUp() {
		t.Fatalf("unconfirmed steer counted as delivered: %+v", current)
	}
}

// A reply to a finished thread starts a run whose first prompt must be
// confirmed too: starting is not delivered, running is.
func TestSessionSteerToAFinishedThreadWaitsForTheNewRunToStart(t *testing.T) {
	f := newSteerFixture(t)
	if _, err := f.store.Complete(f.project.ID, 1, f.request.Session, f.request.Agent, "Done", board.Resolved); err != nil {
		t.Fatal(err)
	}
	f.continue_ = func(posted board.Request) {
		if !posted.Starting() {
			t.Errorf("no run started: %s", posted.Status)
		}
		go func() {
			time.Sleep(30 * time.Millisecond)
			if _, err := f.store.Reconcile(f.project.ID, 1, posted.Session, "live"); err != nil {
				t.Error(err)
			}
		}()
	}
	output, err := f.steer()
	if err != nil || !strings.Contains(output, `"delivery":{"state":"delivered"}`) {
		t.Fatalf("%v / %s", err, output)
	}
}

func TestSessionSteerToAFinishedThreadFailsWhenTheRunInputIsUnconfirmed(t *testing.T) {
	f := newSteerFixture(t)
	if _, err := f.store.Complete(f.project.ID, 1, f.request.Session, f.request.Agent, "Done", board.Resolved); err != nil {
		t.Fatal(err)
	}
	f.continue_ = func(posted board.Request) {
		if _, err := f.store.FailInputWith(f.project.ID, 1, posted.Session, "[Pasted text #1 +36 lines] is still in the input box"); err != nil {
			t.Error(err)
		}
	}
	_, err := f.steer()
	if err == nil || !strings.Contains(err.Error(), "queued, not submitted: [Pasted text #1 +36 lines] is still in the input box") {
		t.Fatal(err)
	}
}

func TestSessionSteerAlreadyIdleOnConfirmation(test *testing.T) {
	fixture := newSteerFixture(test)
	fixture.continue_ = func(posted board.Request) {
		if _, err := fixture.store.Steer(fixture.project.ID, 1, posted.Session, pendingUIDs(posted)); err != nil {
			test.Fatal(err)
		}
		if _, err := fixture.store.Complete(fixture.project.ID, 1, posted.Session, posted.Agent, "Finished", board.Resolved); err != nil {
			test.Fatal(err)
		}
	}
	output, err := fixture.steer()
	if err != nil || !strings.Contains(output, `"status":"idle"`) || !strings.Contains(output, `"summary":"Finished"`) || !strings.Contains(output, `"delivery":{"state":"delivered"}`) {
		test.Fatalf("%v / %s", err, output)
	}
}

func TestSessionSteerToAFinishedSessionSaysToCreateANewOne(t *testing.T) {
	f := newSteerFixture(t)
	f.continue_ = func(board.Request) {
		if _, err := f.store.FailInputWith(f.project.ID, 1, f.request.Session, board.SessionFinishedFailure); err != nil {
			t.Error(err)
		}
	}
	_, err := f.steer()
	if err == nil || ExitCode(err) != 6 || !strings.Contains(err.Error(), `"code":"session_finished"`) || !strings.Contains(err.Error(), board.SessionFinishedFailure) || strings.Contains(err.Error(), "not submitted") {
		t.Fatal(err)
	}
}
