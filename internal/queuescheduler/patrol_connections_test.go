package queuescheduler

import (
	"context"
	"testing"
	"time"

	"fennec/internal/board"
)

func TestPatrolFollowsUpConnectionsWithoutRunningSessions(t *testing.T) {
	patrol, request, _ := patrolOn(t, Session{State: "live"}, time.Minute)
	if _, err := patrol.Store.Complete(patrol.Project, request.Number, request.Session, request.Agent, "Finished", board.Resolved); err != nil {
		t.Fatal(err)
	}
	declare(t, patrol.Store, patrol.Project, board.Watcher{Name: "docs", Title: "Documents", What: "Create documents", Connection: "reauth", Watch: board.WatchSource{Kind: board.WatchScript, Run: "true"}, Every: board.Span(time.Hour), Wake: board.WakeRule{Note: "Check documents"}})
	if _, err := patrol.Store.TakeMain(patrol.Project); err != nil {
		t.Fatal(err)
	}
	if err := patrol.Store.SetMainWorking(patrol.Project, false); err != nil {
		t.Fatal(err)
	}
	patrol.Sessions = func(context.Context) ([]Session, error) {
		t.Fatal("connection recovery depended on a session listing")
		return nil, nil
	}
	result, err := patrol.Run(context.Background())
	if err != nil || result.Counts["connection_wakes"] != 1 {
		t.Fatalf("result = %+v, %v", result, err)
	}
	channel, err := patrol.Store.Main(patrol.Project)
	if err != nil || len(channel.MainPending()) != 1 || channel.MainPending()[0].Wake.Kind != "routine-connection" {
		t.Fatalf("pending = %+v, %v", channel.MainPending(), err)
	}
	patrolRun(t, patrol)
	channel, _ = patrol.Store.Main(patrol.Project)
	if len(channel.MainPending()) != 1 {
		t.Fatal("patrol stacked a duplicate connection wake")
	}
}
