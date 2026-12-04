package threadscheduler

import (
	"context"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

func TestPatrolFollowsUpNeedsYouWithoutRunningSessions(t *testing.T) {
	patrol, request, _ := patrolOn(t, Session{State: "live"}, time.Minute)
	request, err := patrol.Store.Complete(patrol.Project, request.Number, request.Session, request.Agent, "Choose blue or green; I recommend blue.", board.NeedsYou)
	if err != nil {
		t.Fatal(err)
	}
	now := request.Updated.Add(board.NeedsFollowupBase)
	patrol.Now = func() time.Time { return now }
	patrol.Sessions = func(context.Context) ([]Session, error) {
		t.Fatal("needs-you follow-up depended on a session listing")
		return nil, nil
	}
	patrolRun(t, patrol)
	wake := wakes(t, patrol)
	if len(wake) != 1 || wake[0].Wake.Kind != "needs-you" || wake[0].Wake.Ingestion != PatrolName {
		t.Fatalf("wakes: %+v", wake)
	}
	context, err := patrol.Store.NeedsYouContext(patrol.Project, now)
	if err != nil || !strings.Contains(context, "recommend blue") {
		t.Fatal(context, err)
	}
	now = now.Add(48 * time.Hour)
	patrolRun(t, patrol)
	if len(wakes(t, patrol)) != 1 {
		t.Fatal("stacked an unhandled wake")
	}
	patrol.Store.TakeMain(patrol.Project)
	patrol.Store.SetMainWorking(patrol.Project, false)
	patrolRun(t, patrol)
	if len(wakes(t, patrol)) != 2 {
		t.Fatal("never followed up after the owner handled the wake")
	}
}
