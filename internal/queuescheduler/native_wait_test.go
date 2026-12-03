package queuescheduler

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
	err   error
}

func (fixture waitFixture) LocalWait(string, string, time.Time) (chatlog.WaitState, error) {
	return fixture.state, fixture.err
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
