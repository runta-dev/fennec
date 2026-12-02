package board

import (
	"strings"
	"testing"
	"time"
)

func TestCompletionTimeTracksDoneTransition(t *testing.T) {
	for _, method := range []string{"change", "stop", "close"} {
		t.Run(method, func(t *testing.T) {
			store, project, request := workingRun(t)
			now := time.Date(2026, 12, 2, 15, 47, 0, 0, time.UTC)
			store.Now = func() time.Time { return now }
			if method != "close" {
				var err error
				request, err = store.CreateRequest(project.ID, "me", "Hello", "Run hello")
				if err != nil {
					t.Fatal(err)
				}
				request, err = store.Complete(project.ID, request.Number, request.Session, request.Agent, "Ready", Resolved)
				if err != nil || !request.CompletionTime().IsZero() || request.DoneAt != nil {
					t.Fatalf("review must not be done: %+v, %v", request, err)
				}
			}
			now = time.Date(2026, 12, 2, 15, 48, 36, 0, time.UTC)
			done := now
			var err error
			switch method {
			case "change":
				request, err = store.Change(project.ID, request.Number, Resolved)
			case "stop":
				request, err = store.Stop(project.ID, request.Number, "me", StopDone)
			case "close":
				request, err = store.Close(project.ID, request.Number, request.Session, request.Agent, "Answered", "Discussion answered")
			}
			if err != nil || !request.CompletionTime().Equal(done) || !request.Updated.Equal(done) {
				t.Fatalf("completion: %+v, %v", request, err)
			}
			now = now.Add(6 * time.Minute)
			request, err = store.Reply(project.ID, request.Number, "me", "", "Later note")
			if err != nil || !request.Updated.Equal(now) || !request.CompletionTime().Equal(done) {
				t.Fatalf("comment changed completion: %+v, %v", request, err)
			}
			request, err = store.Change(project.ID, request.Number, Resolved)
			if err != nil || !request.CompletionTime().Equal(done) {
				t.Fatalf("repeated done changed completion: %+v, %v", request, err)
			}
			other := Store{Home: t.TempDir()}
			exchange(t, store, other)
			replicated, err := other.Request(project.ID, request.Number)
			if err != nil || !replicated.CompletionTime().Equal(done) {
				t.Fatalf("replicated completion: %+v, %v", replicated, err)
			}
			project.TimeZone = "Asia/Singapore"
			if text := Thread(project, replicated); !strings.Contains(text, "Done at: 2026-12-02 23:48:36 (UTC+8)") {
				t.Fatal(text)
			}
			if text := threadMarkdown(project, replicated, nil); !strings.Contains(text, "done_at: 2026-12-02T23:48:36+08:00") {
				t.Fatal(text)
			}
			if event := eventOf(project.Key, replicated); event.DoneAt == nil || !event.DoneAt.Equal(done) {
				t.Fatalf("event lost completion: %+v", event)
			}
			request, err = store.Change(project.ID, request.Number, NeedsYou)
			if err != nil || request.DoneAt != nil || !request.CompletionTime().IsZero() {
				t.Fatalf("reopen kept completion: %+v, %v", request, err)
			}
			now = now.Add(time.Minute)
			request, err = store.Change(project.ID, request.Number, Resolved)
			if err != nil || !request.CompletionTime().Equal(now) {
				t.Fatalf("second completion: %+v, %v", request, err)
			}
		})
	}
}

func TestRunningStopAndFollowUpCompletion(t *testing.T) {
	store, project, request := workingRun(t)
	done, err := store.Stop(project.ID, request.Number, "me", StopDone)
	if err != nil || done.DoneAt == nil || done.CompletionTime().IsZero() {
		t.Fatalf("stop running: %+v, %v", done, err)
	}
	if _, err := store.Stopped(project.ID, request.Number, request.Session); err != nil {
		t.Fatal(err)
	}
	page, err := store.RequestIndex(project.ID, 0, "", 0)
	if err != nil || len(page.Items) != 1 || !page.Items[0].CompletionTime().Equal(done.CompletionTime()) {
		t.Fatalf("request index: %+v, %v", page, err)
	}
	request, err = store.FollowUp(project.ID, request.Number, "me", "Try again", nil)
	if err != nil || request.DoneAt != nil || !request.CompletionTime().IsZero() {
		t.Fatalf("follow-up kept completion: %+v, %v", request, err)
	}
}

func TestCompletionUsesOneClockReading(t *testing.T) {
	store := testStore(t)
	project, err := store.CreateProject(Project{Name: "Completion clock"})
	if err != nil {
		t.Fatal(err)
	}
	request, err := store.CreateRequest(project.ID, "me", "Hello", "Run hello")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Stop(project.ID, request.Number, "me", StopOnly); err != nil {
		t.Fatal(err)
	}
	done, err := store.Change(project.ID, request.Number, Resolved)
	if err != nil || !done.CompletionTime().Equal(done.Updated) {
		t.Fatalf("completion and board update differ: %+v, %v", done, err)
	}
}

func TestLegacyCompletionDoesNotInventAcceptanceTime(t *testing.T) {
	at := time.Date(2026, 12, 2, 15, 48, 36, 0, time.UTC)
	request := Request{Status: Resolved, Updated: at.Add(time.Hour), Runs: []Run{{Finished: &at}}}
	if !request.CompletionTime().IsZero() {
		t.Fatal("inferred acceptance from update or worker report")
	}
	request.Closed = &Closure{At: at}
	if !request.CompletionTime().Equal(at) {
		t.Fatal("lost recorded legacy closure")
	}
	request.Status = Working
	if !request.CompletionTime().IsZero() {
		t.Fatal("active request has completion")
	}
}
