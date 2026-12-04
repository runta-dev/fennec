package threadrunner

import (
	"errors"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/chatlog"
)

type waitFixture struct {
	state chatlog.WaitState
	tasks []chatlog.BackgroundTask
	err   error
}

func (fixture waitFixture) Pending(string, string, time.Time) (chatlog.Pending, error) {
	if fixture.err != nil {
		return chatlog.Pending{}, fixture.err
	}
	return chatlog.Pending{Wait: fixture.state, Tasks: fixture.tasks, Checked: true}, nil
}

func TestNativeWaitSurvivesIdleThenReportsMissedWakeup(t *testing.T) {
	for _, app := range []string{"kimi-code", "claude-code"} {
		t.Run(app, func(t *testing.T) {
			scheduler, executor, project, request := runningOnCloud(t)
			stoppedAt := time.Now()
			executor.sessions = []Session{{ID: request.Session, State: "live", Status: "done", App: app, StatusAt: stoppedAt}}
			deadline := stoppedAt.Add(time.Hour)
			scheduler.Waits = waitFixture{state: chatlog.WaitState{Until: deadline, Reason: "The scheduled wakeup passed but the agent did not resume and report"}}
			scheduler.Now = func() time.Time { return stoppedAt.Add(20 * time.Minute) }
			step(t, scheduler)
			if got, _ := scheduler.Store.Request(project.ID, request.Number); got.Status != board.Working {
				t.Fatalf("real pending work stalled: %+v", got)
			}
			scheduler.Now = func() time.Time { return deadline.Add(time.Minute) }
			step(t, scheduler)
			got, _ := scheduler.Store.Request(project.ID, request.Number)
			if !got.Stalled() || !strings.Contains(got.Failure, "scheduled wakeup") {
				t.Fatalf("missing explicit failure: %+v", got)
			}
			executor.sessions[0].Status = "working"
			step(t, scheduler)
			if got, _ = scheduler.Store.Request(project.ID, request.Number); got.Status != board.Working {
				t.Fatalf("late wakeup did not recover: %+v", got)
			}
		})
	}
}

func TestUnreadableWaitEvidenceIsRetriedThenExplained(t *testing.T) {
	scheduler, executor, project, request := runningOnCloud(t)
	stoppedAt := time.Now()
	executor.sessions = []Session{{ID: request.Session, State: "live", Status: "done", App: "kimi-code", StatusAt: stoppedAt}}
	scheduler.Waits = waitFixture{err: errors.New("log unavailable")}
	scheduler.Now = func() time.Time { return stoppedAt.Add(StallAfter + time.Minute) }
	step(t, scheduler)
	if got, _ := scheduler.Store.Request(project.ID, request.Number); got.Status != board.Working {
		t.Fatalf("transient read error stalled: %+v", got)
	}
	scheduler.Now = func() time.Time { return stoppedAt.Add(2*StallAfter + time.Minute) }
	step(t, scheduler)
	if got, _ := scheduler.Store.Request(project.ID, request.Number); !got.Stalled() || !strings.Contains(got.Failure, "could not be verified") {
		t.Fatalf("read failure left unexplained: %+v", got)
	}
}

func TestPreviouslyStalledNativeWaitRecoversWithoutAnotherTurn(t *testing.T) {
	scheduler, executor, project, request := runningOnCloud(t)
	stoppedAt := time.Now()
	executor.sessions = []Session{{ID: request.Session, State: "live", Status: "done", App: "kimi-code", StatusAt: stoppedAt}}
	scheduler.Now = func() time.Time { return stoppedAt.Add(20 * time.Minute) }
	step(t, scheduler)
	if got, _ := scheduler.Store.Request(project.ID, request.Number); !got.Stalled() {
		t.Fatalf("setup did not stall: %+v", got)
	}
	scheduler.Waits = waitFixture{state: chatlog.WaitState{Until: stoppedAt.Add(time.Hour)}}
	step(t, scheduler)
	if got, _ := scheduler.Store.Request(project.ID, request.Number); got.Status != board.Working || got.Failure != "" {
		t.Fatalf("valid wait did not recover: %+v", got)
	}
}

func TestCodexFinalResponseSurvivesMissingThreadReply(t *testing.T) {
	scheduler, executor, project, request := runningOnCloud(t)
	stoppedAt := time.Now()
	executor.sessions = []Session{{ID: request.Session, State: "live", Status: "done", App: "codex", StatusAt: stoppedAt}}
	scheduler.Now = func() time.Time { return stoppedAt.Add(20 * time.Minute) }
	scheduler.Waits = waitFixture{state: chatlog.WaitState{Report: "Implementation passed; CI is pending.", Reason: "The agent did not submit its response"}}
	step(t, scheduler)
	got, _ := scheduler.Store.Request(project.ID, request.Number)
	if !got.Stalled() || !strings.Contains(got.Failure, "did not submit") || len(got.Messages) != len(request.Messages)+1 {
		t.Fatalf("missing recovered response: %+v", got)
	}
	message := got.Messages[len(got.Messages)-1]
	if message.RunID != request.Session || !strings.Contains(message.Body, "CI is pending") || !strings.Contains(message.Body, "completion has not been confirmed") {
		t.Fatalf("incorrect recovered response: %+v", message)
	}
	step(t, scheduler)
	got, _ = scheduler.Store.Request(project.ID, request.Number)
	if len(got.Messages) != len(request.Messages)+1 {
		t.Fatal("recovered response duplicated")
	}
	if _, err := scheduler.Store.ConfirmStarted(project.ID, request.Number, request.Session); err != nil {
		t.Fatal(err)
	}
	step(t, scheduler)
	got, _ = scheduler.Store.Request(project.ID, request.Number)
	if len(got.Messages) != len(request.Messages)+1 {
		t.Fatal("recovered response duplicated after a resumed turn")
	}
}

// FEN-937: one reading for every agent. A Codex (or any) agent that ended
// its turn while a background process it started is still running is
// waiting, not stalled; once the process has shown no sign of life for
// chatlog.TaskLife, the run stalls and says why.
func TestBackgroundTaskKeepsAnyAgentWaiting(t *testing.T) {
	for _, app := range []string{"codex", "kimi-code", "antigravity"} {
		t.Run(app, func(t *testing.T) {
			scheduler, executor, project, request := runningOnCloud(t)
			stoppedAt := time.Now()
			executor.sessions = []Session{{ID: request.Session, State: "live", Status: "done", App: app, StatusAt: stoppedAt}}
			scheduler.Waits = waitFixture{tasks: []chatlog.BackgroundTask{{ID: "codex-41", Command: "cargo test --workspace", Started: stoppedAt.Add(-time.Minute)}}}
			scheduler.Now = func() time.Time { return stoppedAt.Add(StallAfter + time.Minute) }
			step(t, scheduler)
			if got, _ := scheduler.Store.Request(project.ID, request.Number); got.Status != board.Working {
				t.Fatalf("a live background task stalled: %+v", got)
			}
			scheduler.Now = func() time.Time { return stoppedAt.Add(chatlog.TaskLife + time.Minute) }
			step(t, scheduler)
			got, _ := scheduler.Store.Request(project.ID, request.Number)
			if !got.Stalled() || !strings.Contains(got.Failure, "background task wrote nothing") {
				t.Fatalf("expired background task did not stall: %+v", got)
			}
		})
	}
}
