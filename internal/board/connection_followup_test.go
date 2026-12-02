package board

import (
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRoutineConnectionFollowupLifecycle(t *testing.T) {
	store := testStore(t)
	project, err := store.CreateProject(Project{Name: "Service setup"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 2, 6, 0, 0, 0, time.UTC)
	store.Now = func() time.Time { return now }
	_, err = store.changeWatchers(project.ID, func(file *WatcherFile) error {
		file.Watchers = []Watcher{
			{Name: "discord", Title: "Discord", What: "Receive support messages", State: WatcherActive, Connection: "reauth"},
			{Name: "docs", Title: "Google Docs", What: "Create documents", State: WatcherActive, Connection: "disconnected"},
			{Name: "healthy", State: WatcherActive, Connection: "connected"},
			{Name: "ordinary", State: WatcherActive},
			{Name: "stopped", State: "retired", Connection: "reauth"},
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	wake := func(want bool) {
		t.Helper()
		got, err := store.FollowUpRoutineConnections(project.ID, "board-patrol", now)
		if err != nil || got != want {
			t.Fatalf("wake = %v, %v; want %v", got, err, want)
		}
	}
	consume := func() {
		t.Helper()
		if _, err := store.TakeMain(project.ID); err != nil {
			t.Fatal(err)
		}
		if err := store.SetMainWorking(project.ID, false); err != nil {
			t.Fatal(err)
		}
	}
	wake(true)
	channel, err := store.Main(project.ID)
	if err != nil || len(channel.MainPending()) != 1 || channel.MainPending()[0].Wake.Count != 2 {
		t.Fatalf("expected one grouped wake: %+v, %v", channel, err)
	}
	if len(channel.Visible().Messages) != 0 {
		t.Fatal("internal wake leaked into the channel")
	}
	context, err := store.RoutineConnectionContext(project.ID)
	if err != nil || !strings.Contains(context, "Receive support messages") || !strings.Contains(context, "Create documents") || strings.Contains(context, "- stopped") {
		t.Fatal(context, err)
	}
	var group sync.WaitGroup
	for range 8 {
		group.Add(1)
		go func() {
			defer group.Done()
			wake(false)
		}()
	}
	group.Wait()
	consume()
	var oldChannel map[string]any
	if err := readJSON(store.mainPath(project.ID), &oldChannel); err != nil {
		t.Fatal(err)
	}
	delete(oldChannel, "connection_followups")
	if err := writeJSON(store.mainPath(project.ID), oldChannel); err != nil {
		t.Fatal(err)
	}
	wake(false)
	for _, interval := range []time.Duration{24 * time.Hour, 48 * time.Hour, 7 * 24 * time.Hour, 7 * 24 * time.Hour} {
		now = now.Add(interval - time.Second)
		wake(false)
		now = now.Add(time.Second)
		wake(true)
		consume()
	}
	_, err = store.changeWatchers(project.ID, func(file *WatcherFile) error {
		file.Find("discord").Connection = "connected"
		file.Find("docs").Connection = "connected"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(30 * 24 * time.Hour)
	wake(false)
	channel, _ = store.Main(project.ID)
	if len(channel.ConnectionFollowups) != 0 {
		t.Fatal("recovered services retained reminders")
	}
	_, err = store.changeWatchers(project.ID, func(file *WatcherFile) error {
		file.Find("discord").Connection = "error"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	wake(true)
	_, err = store.changeWatchers(project.ID, func(file *WatcherFile) error {
		file.Find("discord").Connection = "connected"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	context, err = store.RoutineConnectionContext(project.ID)
	if err != nil || strings.Contains(context, "- discord") {
		t.Fatal("queued wake retained stale connection", context, err)
	}
}
