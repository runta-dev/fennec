package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"fennec/internal/ingestion"
)

// FEN-689: a login reminder counts only when the person can act on it at
// once, a reminder that could not be sent waits for its blocker instead of
// backing off, and tapping the status asks for the login entry right away.

func loginFixture(t *testing.T) (Store, Project, *time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)
	store := Store{Home: t.TempDir(), RunID: RunIDs("calm-fox"), Now: func() time.Time { return now }}
	project, err := store.CreateProject(Project{Name: "Login entry"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.changeWatchers(project.ID, func(file *WatcherFile) error {
		file.Watchers = []Watcher{
			{Name: "discord", Title: "Discord", What: "Support messages", State: WatcherActive, Connection: "reauth", Watch: WatchSource{Kind: WatchScript, Run: "true"}},
			{Name: "docs", Title: "Docs", State: WatcherActive, Connection: "connected", Watch: WatchSource{Kind: WatchScript, Run: "true"}},
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return store, project, &now
}

func followupOf(t *testing.T, store Store, project, name string) ConnectionFollowup {
	t.Helper()
	channel, err := store.Main(project)
	if err != nil {
		t.Fatal(err)
	}
	return channel.ConnectionFollowups[name]
}

func takeWake(t *testing.T, store Store, project string) {
	t.Helper()
	if _, err := store.TakeMain(project); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMainWorking(project, false); err != nil {
		t.Fatal(err)
	}
}

func TestLoginReminderWithoutEntryIsNotDelivered(t *testing.T) {
	store, project, now := loginFixture(t)
	if fired, err := store.FollowUpRoutineConnections(project.ID, "board-patrol", *now); err != nil || !fired {
		t.Fatal("first problem did not wake", fired, err)
	}
	takeWake(t, store, project.ID)
	// The 12-02 reply: explains the wait, offers nothing to do.
	if _, err := store.PostMainReply(project.ID, MainReply{Text: "Personal DMs need a login; the login screen waits for FEN-559.", Setup: []string{"discord"}}); err != nil {
		t.Fatal(err)
	}
	state := followupOf(t, store, project.ID, "discord")
	if state.Reminders != 0 || !state.LastReminder.IsZero() || state.Blocker == "" {
		t.Fatalf("a reminder without a login entry started the backoff: %+v", state)
	}
	// Not a day later: an hour later it is looked at again.
	if fired, _ := store.FollowUpRoutineConnections(project.ID, "board-patrol", now.Add(BlockedRecheck-time.Minute)); fired {
		t.Fatal("blocked reminder repeated before the recheck")
	}
	if fired, err := store.FollowUpRoutineConnections(project.ID, "board-patrol", now.Add(BlockedRecheck)); err != nil || !fired {
		t.Fatal("blocked reminder was not retried", fired, err)
	}
	takeWake(t, store, project.ID)
	*now = now.Add(BlockedRecheck + time.Minute)
	// Local previews are not a login entry either.
	if _, err := store.PostMainReply(project.ID, MainReply{Text: "Screenshot: http://localhost:47823/p/x/pv_1", Setup: []string{"discord"}}); err != nil {
		t.Fatal(err)
	}
	if state := followupOf(t, store, project.ID, "discord"); state.Reminders != 0 {
		t.Fatalf("a local preview link counted as a login entry: %+v", state)
	}
	if _, err := store.PostMainReply(project.ID, MainReply{Text: "Sign in here: https://discord.com/login", Setup: []string{"discord"}}); err != nil {
		t.Fatal(err)
	}
	state = followupOf(t, store, project.ID, "discord")
	if state.Reminders != 1 || state.Blocker != "" || state.BlockedAt.IsZero() == false {
		t.Fatalf("a reminder with its link was not delivered: %+v", state)
	}
	if fired, _ := store.FollowUpRoutineConnections(project.ID, "board-patrol", now.Add(BlockedRecheck)); fired {
		t.Fatal("delivered reminder repeated before its backoff")
	}
}

func TestLoginScreenInChannelDeliversReminder(t *testing.T) {
	store, project, now := loginFixture(t)
	if _, err := store.FollowUpRoutineConnections(project.ID, "board-patrol", *now); err != nil {
		t.Fatal(err)
	}
	takeWake(t, store, project.ID)
	*now = now.Add(time.Minute)
	if _, err := store.PostComputer(project.ID, "Discord sign-in", strings.Repeat("a", 32)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PostMainReply(project.ID, MainReply{Text: "Sign in to Discord in the screen above.", Setup: []string{"discord"}}); err != nil {
		t.Fatal(err)
	}
	if state := followupOf(t, store, project.ID, "discord"); state.Reminders != 1 || state.Blocker != "" {
		t.Fatalf("open login screen did not count: %+v", state)
	}
}

func TestClosedLoginScreenIsNotAnEntry(t *testing.T) {
	store, project, now := loginFixture(t)
	if _, err := store.FollowUpRoutineConnections(project.ID, "board-patrol", *now); err != nil {
		t.Fatal(err)
	}
	takeWake(t, store, project.ID)
	id := strings.Repeat("b", 32)
	if _, err := store.PostComputer(project.ID, "Discord sign-in", id); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishComputer(project.ID, id, "failed"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PostMainReply(project.ID, MainReply{Text: "Sign in to Discord in the screen above.", Setup: []string{"discord"}}); err != nil {
		t.Fatal(err)
	}
	if state := followupOf(t, store, project.ID, "discord"); state.Reminders != 0 || state.Blocker == "" {
		t.Fatalf("closed login screen counted: %+v", state)
	}
}

func TestBlockedLoginRemindsWhenBlockingThreadFinishes(t *testing.T) {
	store, project, now := loginFixture(t)
	request, err := store.CreateRequest(project.ID, "person", "Embedded login screen", "Build it")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.FollowUpRoutineConnections(project.ID, "board-patrol", *now); err != nil {
		t.Fatal(err)
	}
	takeWake(t, store, project.ID)
	if err := store.BlockRoutineLogin(project.ID, "discord", "embedded login screen not delivered", []int{request.Number}); err != nil {
		t.Fatal(err)
	}
	stamp := store.RoutineConnectionsStamp(project.ID)
	*now = now.Add(2 * BlockedRecheck)
	if fired, _ := store.FollowUpRoutineConnections(project.ID, "board-patrol", *now); fired {
		t.Fatal("reminded while the blocking thread is still working")
	}
	*now = now.Add(time.Minute)
	if _, err := store.Complete(project.ID, request.Number, request.Session, request.Agent, "Login screen shipped", Resolved); err != nil {
		t.Fatal(err)
	}
	if store.RoutineConnectionsStamp(project.ID) == stamp {
		t.Fatal("finishing the blocking thread does not reach the three-second check")
	}
	if fired, err := store.FollowUpRoutineConnections(project.ID, "board-patrol", *now); err != nil || !fired {
		t.Fatal("blocking thread finished but no reminder", fired, err)
	}
	if state := followupOf(t, store, project.ID, "discord"); state.Blocker != "" || state.Reminders != 0 {
		t.Fatalf("unblocked reminder state: %+v", state)
	}
	if err := store.BlockRoutineLogin(project.ID, "docs", "x", nil); !errors.Is(err, ErrInvalid) {
		t.Fatal("blocked a connected service", err)
	}
}

func TestTappingStatusAsksForLoginDespiteBackoff(t *testing.T) {
	store, project, now := loginFixture(t)
	if _, err := store.FollowUpRoutineConnections(project.ID, "board-patrol", *now); err != nil {
		t.Fatal(err)
	}
	takeWake(t, store, project.ID)
	if _, err := store.PostMainReply(project.ID, MainReply{Text: "Sign in: https://discord.com/login", Setup: []string{"discord"}}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Hour)
	if fired, _ := store.FollowUpRoutineConnections(project.ID, "board-patrol", *now); fired {
		t.Fatal("backoff broken")
	}
	tap := func() *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		store.Handler().ServeHTTP(response, httptest.NewRequest("POST", fmt.Sprintf("http://board.fennec/v1/projects/%s/ingestions/discord/login", project.ID), strings.NewReader(`{}`)))
		return response
	}
	if response := tap(); response.Code != 200 {
		t.Fatalf("%d: %s", response.Code, response.Body.String())
	}
	channel, err := store.Main(project.ID)
	if err != nil || len(channel.MainPending()) != 1 {
		t.Fatalf("tap did not wake Fennec: %+v, %v", channel.MainPending(), err)
	}
	wake := channel.MainPending()[0]
	if !strings.Contains(wake.Body, "tapped the status of discord") || !wake.Quiet {
		t.Fatalf("wake: %+v", wake)
	}
	context, err := store.RoutineConnectionContext(project.ID)
	if err != nil || !strings.Contains(context, "- discord") || !strings.Contains(context, "requested:") {
		t.Fatal("tapped service missing from the turn's context", context, err)
	}
	// A second tap while the wake waits does not pile up wakes.
	if response := tap(); response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	if channel, _ := store.Main(project.ID); len(channel.MainPending()) != 1 {
		t.Fatal("second tap duplicated the wake")
	}
	takeWake(t, store, project.ID)
	*now = now.Add(time.Minute)
	if fired, _ := store.FollowUpRoutineConnections(project.ID, "board-patrol", *now); fired {
		t.Fatal("a taken request woke again before the owner could answer")
	}
	if _, err := store.PostMainReply(project.ID, MainReply{Text: "Sign in: https://discord.com/login", Setup: []string{"discord"}}); err != nil {
		t.Fatal(err)
	}
	if state := followupOf(t, store, project.ID, "discord"); state.Requested {
		t.Fatalf("answered request still pending: %+v", state)
	}
	response := httptest.NewRecorder()
	store.Handler().ServeHTTP(response, httptest.NewRequest("POST", fmt.Sprintf("http://board.fennec/v1/projects/%s/ingestions/docs/login", project.ID), strings.NewReader(`{}`)))
	if response.Code == 200 {
		t.Fatal("a connected service accepted a login request")
	}
}

func TestConnectionPartsSplitTheStatus(t *testing.T) {
	w := Watcher{Name: "discord", Title: "Discord", Watch: WatchSource{Kind: WatchScript, Run: "true"}, Every: Span(time.Minute),
		ConnectionParts: []ConnectionPart{{Name: " Bot ", State: "Connected"}, {Name: "Personal DMs", State: "reauth"}}}
	if err := w.Normalize(); err != nil {
		t.Fatal(err)
	}
	if w.Connection != "reauth" || w.ConnectionParts[0] != (ConnectionPart{Name: "Bot", State: "connected"}) {
		t.Fatalf("parts not normalized: %+v", w)
	}
	w.ConnectionParts[1].State = "connected"
	if err := w.Normalize(); err != nil || w.Connection != "connected" {
		t.Fatal("all parts connected but service is", w.Connection, err)
	}
	w.ConnectionParts[1].State = "half"
	if err := w.Normalize(); err == nil {
		t.Fatal("accepted an unknown part state")
	}
	w.ConnectionParts = []ConnectionPart{{Name: "", State: "connected"}}
	if err := w.Normalize(); err == nil {
		t.Fatal("accepted an unnamed part")
	}

	store, project, _ := loginFixture(t)
	if _, err := store.UpdateWatcher(project.ID, "discord", func(watcher *Watcher) {
		watcher.ConnectionParts = []ConnectionPart{{Name: "Bot", State: "connected"}, {Name: "Personal DMs", State: "reauth"}}
	}); err != nil {
		t.Fatal(err)
	}
	watchers, err := store.Watchers(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	list := IngestionList{Ingestions: []ingestion.Status{{Name: "discord"}}}.WithFaces(watchers)
	raw, _ := json.Marshal(list.Faces["discord"])
	if !strings.Contains(string(raw), `"connection_parts":[{"name":"Bot","state":"connected"},{"name":"Personal DMs","state":"reauth"}]`) || !strings.Contains(string(raw), `"connection":"reauth"`) {
		t.Fatalf("clients do not get the split: %s", raw)
	}
	context, err := store.RoutineConnectionContext(project.ID)
	if err != nil || !strings.Contains(context, `part "Personal DMs"=reauth`) {
		t.Fatal(context, err)
	}
}

// FEN-689: a writer that only knows the whole service's state (the Discord
// web poller) still wins over the parts it does not mention.
func TestWholeConnectionChangeKeepsPartsConsistent(t *testing.T) {
	store, project, _ := loginFixture(t)
	split := []ConnectionPart{{Name: "Bot", State: "connected"}, {Name: "Personal DMs", State: "reauth"}}
	if _, err := store.UpdateWatcher(project.ID, "discord", func(w *Watcher) { w.ConnectionParts = split }); err != nil {
		t.Fatal(err)
	}
	w, err := store.UpdateWatcher(project.ID, "discord", func(w *Watcher) { w.Connection = "connected" })
	if err != nil || w.Connection != "connected" || w.ConnectionParts[1].State != "connected" {
		t.Fatalf("personal login verified but status stayed: %+v, %v", w, err)
	}
	if _, err := store.UpdateWatcher(project.ID, "discord", func(w *Watcher) { w.ConnectionParts = split }); err != nil {
		t.Fatal(err)
	}
	w, err = store.UpdateWatcher(project.ID, "discord", func(w *Watcher) { w.Connection = "error" })
	if err != nil || w.Connection != "error" || len(w.ConnectionParts) != 0 {
		t.Fatalf("whole-service error kept a stale split: %+v, %v", w, err)
	}
	w, err = store.UpdateWatcher(project.ID, "discord", func(w *Watcher) { w.ConnectionParts = split; w.Connection = "connected" })
	if err != nil || w.Connection != "reauth" {
		t.Fatalf("parts given with the change must decide: %+v, %v", w, err)
	}
}
