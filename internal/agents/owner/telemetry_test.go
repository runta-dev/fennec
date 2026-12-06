package owner

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"fennec/internal/board"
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

// FEN-1100: a trace that joins mid-run reports only the model rounds after it
// joined on owner_reply_persisted, instead of inheriting earlier run calls.
func TestRunTracesMidRunDeltaRounds(t *testing.T) {
	receiver := telemetrytest.Start(t)
	now := time.Now()
	t1 := telemetry.NewTrace("")
	t2 := telemetry.NewTrace(t1.ProjectID)
	traces := &runTraces{runID: telemetry.NewTrace("").StartRun().RunID}

	traces.add([]board.MainMessage{{Trace: t1}})
	for range 3 {
		traces.record("owner_model_started", now, nil)
		traces.record("owner_model_finished", now, nil)
	}
	traces.record("owner_reply_persisted", now, nil)

	// Mid-run wake joins after 3 completed model calls.
	traces.add([]board.MainMessage{{Trace: t2}})
	traces.record("owner_model_started", now, nil)
	traces.record("owner_model_finished", now, nil)
	traces.record("owner_reply_persisted", now, nil)
	traces.record("owner_run_finished", now, nil)

	var t1Replies, t2Replies []map[string]any
	var runFinished map[string]any
	for _, event := range receiver.Take() {
		switch event["event"] {
		case "owner_reply_persisted":
			switch event["message_id"] {
			case t1.MessageID:
				t1Replies = append(t1Replies, event)
			case t2.MessageID:
				t2Replies = append(t2Replies, event)
			}
		case "owner_run_finished":
			if event["message_id"] == t2.MessageID {
				runFinished = event
			}
		}
	}
	if len(t1Replies) != 2 {
		t.Fatalf("t1 replies=%d, want 2: %#v", len(t1Replies), t1Replies)
	}
	if t1Replies[0]["first"] != true || t1Replies[0]["calls_started"] != float64(3) || t1Replies[0]["calls_completed"] != float64(3) {
		t.Fatalf("t1 first reply=%#v", t1Replies[0])
	}
	if t1Replies[1]["first"] != false || t1Replies[1]["calls_started"] != float64(4) || t1Replies[1]["calls_completed"] != float64(4) {
		t.Fatalf("t1 second reply=%#v", t1Replies[1])
	}
	if len(t2Replies) != 1 {
		t.Fatalf("t2 replies=%d, want 1: %#v", len(t2Replies), t2Replies)
	}
	if t2Replies[0]["first"] != true || t2Replies[0]["calls_started"] != float64(1) || t2Replies[0]["calls_completed"] != float64(1) {
		t.Fatalf("t2 first reply=%#v, want delta 1 round", t2Replies[0])
	}
	if runFinished == nil || runFinished["calls_started"] != float64(4) || runFinished["calls_completed"] != float64(4) {
		t.Fatalf("run finished=%#v, want cumulative 4", runFinished)
	}
}
