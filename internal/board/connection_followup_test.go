package board

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestConnectionChangesWakeBusyOwnerAndGroupServices(t *testing.T) {
	store := testStore(t)
	project, err := store.CreateProject(Project{Name: "Connection transitions"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	store.Now = func() time.Time { return now }
	_, err = store.changeWatchers(project.ID, func(file *WatcherFile) error {
		for _, name := range []string{"discord", "docs", "healthy"} {
			file.Watchers = append(file.Watchers, Watcher{Name: name, Title: name, State: WatcherActive, Connection: "connected", Watch: WatchSource{Kind: WatchScript, Run: "true"}})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetMainWorking(project.ID, true); err != nil {
		t.Fatal(err)
	}
	change := func(name, connection string) {
		t.Helper()
		if _, err := store.UpdateWatcher(project.ID, name, func(watcher *Watcher) { watcher.Connection = connection }); err != nil {
			t.Fatal(err)
		}
	}
	change("discord", "reauth")
	change("docs", "reauth")
	channel, err := store.Main(project.ID)
	if err != nil || len(channel.MainPending()) != 1 || channel.MainPending()[0].Wake.Count != 2 {
		t.Fatalf("busy owner lost or duplicated wake: %+v, %v", channel.MainPending(), err)
	}
	if !strings.Contains(channel.MainPending()[0].Body, "docs") {
		t.Fatal("second service missing")
	}
	if _, err := store.TakeMain(project.ID); err != nil {
		t.Fatal(err)
	}
	change("discord", "connected")
	change("discord", "reauth")
	channel, err = store.Main(project.ID)
	if err != nil || len(channel.MainPending()) != 1 || channel.MainPending()[0].Wake.Count != 1 {
		t.Fatalf("fresh login episode did not wake immediately: %+v, %v", channel.MainPending(), err)
	}
	if _, err := store.TakeMain(project.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RecordWatcherCheck(project.ID, "discord", 0, "gateway ready", false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RecordWatcherCheck(project.ID, "healthy", 0, "expected launch or attach", false, true); err != nil {
		t.Fatal(err)
	}
	watchers, err := store.Watchers(project.ID)
	if err != nil || watchers.Find("discord").Connection != "reauth" || watchers.Find("healthy").Connection != "connected" {
		t.Fatal("process health changed login state", err)
	}
	if fired, err := store.FollowUpRoutineConnections(project.ID, "board-patrol", now.Add(time.Minute)); err != nil || fired {
		t.Fatal("ordinary health changes reset reminder", fired, err)
	}
}

func TestLegacyLoginStateAndRoutineRecoveryStayIndependent(t *testing.T) {
	store := testStore(t)
	project, err := store.CreateProject(Project{Name: "Legacy connection"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.changeWatchers(project.ID, func(file *WatcherFile) error {
		file.Watchers = []Watcher{{Name: "discord", Title: "Discord", State: WatcherActive, Connection: "connected"}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	legacy := map[string]any{"integrations": []any{map[string]any{"id": "discord", "status": "reauth", "status_text": "Personal messages need login", "routines": []any{map[string]any{"project": project.ID, "name": "discord"}}}}}
	if err := writeJSON(filepath.Join(store.Root(), "integrations.json"), legacy); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if fired, err := store.FollowUpRoutineConnections(project.ID, "board-patrol", now); err != nil || !fired {
		t.Fatal("legacy login did not wake", fired, err)
	}
	context, err := store.RoutineConnectionContext(project.ID)
	if err != nil || !strings.Contains(context, "Personal messages need login") {
		t.Fatal(context, err)
	}
	if _, err := store.TakeMain(project.ID); err != nil {
		t.Fatal(err)
	}
	if fired, err := store.FollowUpRoutineConnections(project.ID, "board-patrol", now.Add(24*time.Hour)); err != nil || !fired {
		t.Fatal("legacy login did not repeat", fired, err)
	}
	if _, err := store.TakeMain(project.ID); err != nil {
		t.Fatal(err)
	}
	legacy["integrations"] = []any{}
	if err := writeJSON(filepath.Join(store.Root(), "integrations.json"), legacy); err != nil {
		t.Fatal(err)
	}
	if fired, err := store.FollowUpRoutineConnections(project.ID, "board-patrol", now.Add(72*time.Hour)); err != nil || fired {
		t.Fatal("recovered legacy login reminded", fired, err)
	}
	channel, _ := store.Main(project.ID)
	if len(channel.ConnectionFollowups) != 0 {
		t.Fatal("legacy episode retained")
	}
}

func TestReauthEscalationBypassesErrorBackoff(t *testing.T) {
	store := testStore(t)
	project, err := store.CreateProject(Project{Name: "Auth escalation"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.changeWatchers(project.ID, func(file *WatcherFile) error {
		file.Watchers = []Watcher{{Name: "docs", Title: "Docs", State: WatcherActive, Connection: "error"}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := store.FollowUpRoutineConnections(project.ID, "board-patrol", now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.TakeMain(project.ID); err != nil {
		t.Fatal(err)
	}
	_, err = store.changeWatchers(project.ID, func(file *WatcherFile) error { file.Find("docs").Connection = "reauth"; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if fired, err := store.FollowUpRoutineConnections(project.ID, "board-patrol", now.Add(time.Second)); err != nil || !fired {
		t.Fatal("auth escalation suppressed", fired, err)
	}
}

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
		if _, err := store.PostMainReply(project.ID, MainReply{Text: "Sign in to Discord at https://discord.com/login and Documents at https://accounts.google.com/o/oauth2/auth?client_id=x.", Setup: []string{"discord", "docs"}}); err != nil {
			t.Fatal(err)
		}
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

func TestUnansweredConnectionWakeRetriesUntilReminderDelivered(t *testing.T) {
	store := testStore(t)
	project, err := store.CreateProject(Project{Name: "Missing login reminder"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	store.Now = func() time.Time { return now }
	_, err = store.changeWatchers(project.ID, func(file *WatcherFile) error {
		file.Watchers = []Watcher{{Name: "discord", State: WatcherActive, Connection: "reauth"}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.FollowUpRoutineConnections(project.ID, "board-patrol", now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.TakeMain(project.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PostMainReply(project.ID, MainReply{Text: "An unrelated release shipped."}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(NeedsFollowupBase - time.Second)
	if fired, err := store.FollowUpRoutineConnections(project.ID, "board-patrol", now); err != nil || fired {
		t.Fatal("retried too early", fired, err)
	}
	now = now.Add(time.Second)
	if fired, err := store.FollowUpRoutineConnections(project.ID, "board-patrol", now); err != nil || !fired {
		t.Fatal("silent consumption entered daily backoff", fired, err)
	}
	if _, err := store.TakeMain(project.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PostMainReply(project.ID, MainReply{Text: "Sign in to your personal account: https://discord.com/login", Setup: []string{"discord", "discord"}}); err != nil {
		t.Fatal(err)
	}
	channel, _ := store.Main(project.ID)
	if state := channel.ConnectionFollowups["discord"]; state.Reminders != 1 {
		t.Fatalf("delivery recorded incorrectly: %+v", state)
	}
	var oldChannel map[string]any
	if err := readJSON(store.mainPath(project.ID), &oldChannel); err != nil {
		t.Fatal(err)
	}
	legacyState := map[string]any{"discord": map[string]any{"last_wake": now, "attempts": 2}}
	oldChannel["connection_followups"] = legacyState
	if err := writeJSON(store.mainPath(project.ID), oldChannel); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(store.MainDir(project.ID), "connection-followups.json"), legacyState); err != nil {
		t.Fatal(err)
	}
	channel, err = store.Main(project.ID)
	if err != nil || channel.ConnectionFollowups["discord"].Reminders != 1 {
		t.Fatal("older writer erased delivery receipt", channel.ConnectionFollowups, err)
	}
	now = now.Add(24*time.Hour - time.Second)
	if fired, err := store.FollowUpRoutineConnections(project.ID, "board-patrol", now); err != nil || fired {
		t.Fatal("delivered reminder ignored backoff", fired, err)
	}
	now = now.Add(time.Second)
	if fired, err := store.FollowUpRoutineConnections(project.ID, "board-patrol", now); err != nil || !fired {
		t.Fatal("did not remind again", fired, err)
	}
}
