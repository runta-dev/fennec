package owner

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"fennec/internal/telemetry"
	"fennec/internal/telemetry/telemetrytest"
)

func TestOwnerReplyTelemetryChain(t *testing.T) {
	receiver := telemetrytest.Start(t)
	store, project := setup(t)
	message, err := store.PostMain(project.ID, "tester", "Reply with a short acknowledgement", false)
	if err != nil {
		t.Fatal(err)
	}
	channel, err := store.Main(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	fake := newFakeMagpie(t)
	fake.answer = func(_ *http.Request, _ fakeRequest) map[string]any {
		return toolAnswer([2]string{"post", `{"text":"Acknowledged"}`}, [2]string{"finish", `{}`})
	}
	runner := Runner{Store: store, Magpie: fake.magpie(), Agenda: AgendaConfig{Off: true}, FinishFlushAfter: -1, sessions: newSessionStore()}
	done := runner.start(context.Background(), project.ID, channel, time.Now())
	if done.unavailable != nil {
		t.Fatal(done.unavailable)
	}
	channel, err = store.Main(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	var runID string
	for _, reply := range channel.Messages {
		if reply.Agent && len(reply.Traces) > 0 {
			if reply.Traces[0].MessageID != message.Trace.MessageID {
				t.Fatal("reply lost original message")
			}
			runID = reply.Traces[0].RunID
		}
	}
	if runID == "" {
		t.Fatal("no persisted correlated reply")
	}
	found := map[string]bool{}
	for _, event := range receiver.Take() {
		name, _ := event["event"].(string)
		if event["channel"] != "stable" {
			t.Fatalf("owner lifecycle must be covered with a release version: %#v", event)
		}
		if event["message_id"] != message.Trace.MessageID || event["run_id"] != runID || event["project_id"] != message.Trace.ProjectID {
			t.Fatalf("broken correlation: %#v", event)
		}
		found[name] = true
		// FEN-1040: the first reply says so, with the model calls before it.
		if name == "owner_reply_persisted" && (event["first"] != true || event["calls_started"] != float64(1) || event["calls_completed"] != float64(1)) {
			t.Fatalf("first reply without its rounds: %#v", event)
		}
	}
	for _, event := range []string{"owner_wake", "owner_run_started", "owner_model_started", "owner_model_finished", "owner_reply_persisted", "owner_run_finished", "owner_usage_finished"} {
		if !found[event] {
			t.Errorf("missing %s", event)
		}
	}
}

func TestOwnerTelemetryCanceledCall(t *testing.T) {
	receiver := telemetrytest.Start(t)
	store, project := setup(t)
	if _, err := store.PostMain(project.ID, "tester", "Wait for cancellation", false); err != nil {
		t.Fatal(err)
	}
	channel, err := store.Main(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	fake := newFakeMagpie(t)
	fake.delay = time.Minute
	runner := Runner{Store: store, Magpie: fake.magpie(), Agenda: AgendaConfig{Off: true}, sessions: newSessionStore()}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	runner.start(ctx, project.ID, channel, time.Now())
	finished := false
	for _, event := range receiver.Take() {
		if event["event"] == "owner_run_finished" {
			finished = true
			if event["outcome"] != "timeout" || event["calls_started"] != float64(1) || event["calls_completed"] != float64(1) {
				t.Fatalf("lost completion metadata: %#v", event)
			}
		}
		if event["event"] == "owner_reply_persisted" {
			t.Fatal("canceled call reported a reply")
		}
	}
	if !finished {
		t.Fatal("missing terminal event")
	}
}

func TestModelTelemetryErrorCategories(t *testing.T) {
	// FEN-938: the category comes from Magpie's structured error code and
	// the HTTP status, never from the message's English.
	for _, test := range []struct {
		status           int
		code, text, kind string
	}{
		{401, "", "private provider failure", "auth"}, {429, "", "private provider failure", "rate_limited"},
		{429, "insufficient_quota", "private provider failure", "quota"}, {429, "", "quota for private account", "rate_limited"},
		{0, "", "private provider failure", "provider"},
	} {
		if got := telemetry.ErrorKind(&modelError{status: test.status, code: test.code, err: errors.New(test.text)}); got != test.kind {
			t.Fatalf("category = %q", got)
		}
	}
}
