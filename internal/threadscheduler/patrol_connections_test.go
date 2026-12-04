package threadscheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fennec/internal/board"
)

func TestConnectionSyncReadsExternalEditsWithoutPatrol(t *testing.T) {
	patrol, _, _ := patrolOn(t, Session{State: "live"}, time.Minute)
	declare(t, patrol.Store, patrol.Project, board.Watcher{Name: "docs", Title: "Documents", Connection: "connected", Watch: board.WatchSource{Kind: board.WatchScript, Run: "true"}, Every: board.Span(time.Hour), Wake: board.WakeRule{Note: "Check documents"}})
	if _, err := patrol.Store.TakeMain(patrol.Project); err != nil {
		t.Fatal(err)
	}
	sync := connectionSync{stamps: make(map[string]string)}
	now := time.Now()
	sync.sync(patrol.Store, []string{patrol.Project}, now)
	path := filepath.Join(patrol.Store.Root(), "integrations.json")
	raw := fmt.Sprintf(`{"integrations":[{"id":"docs","status":"reauth","routines":[{"project":%q,"name":"docs"}]}]}`, patrol.Project)
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	sync.sync(patrol.Store, []string{patrol.Project}, now.Add(requestPoll))
	channel, err := patrol.Store.Main(patrol.Project)
	if err != nil || len(channel.MainPending()) != 1 || channel.MainPending()[0].Wake.Kind != "routine-connection" {
		t.Fatalf("file edit was missed: %+v, %v", channel.MainPending(), err)
	}
	sync.sync(patrol.Store, []string{patrol.Project}, now.Add(2*requestPoll))
	channel, _ = patrol.Store.Main(patrol.Project)
	if len(channel.MainPending()) != 1 {
		t.Fatal("unchanged file duplicated wake")
	}
	if _, err := patrol.Store.TakeMain(patrol.Project); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	sync.sync(patrol.Store, []string{patrol.Project}, now.Add(3*requestPoll))
	watchers, err := patrol.Store.Watchers(patrol.Project)
	if err != nil {
		t.Fatal(err)
	}
	watchers.Find("docs").Connection = "reauth"
	data, err := json.Marshal(watchers)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(patrol.Store.MainDir(patrol.Project), "watchers.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	sync.sync(patrol.Store, []string{patrol.Project}, now.Add(4*requestPoll))
	channel, err = patrol.Store.Main(patrol.Project)
	if err != nil || len(channel.MainPending()) != 1 {
		t.Fatal("raw routine edit was missed", channel.MainPending(), err)
	}
}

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
