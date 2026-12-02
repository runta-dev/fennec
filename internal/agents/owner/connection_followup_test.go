package owner

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

func TestSetupPostRecordsVisibleReminder(t *testing.T) {
	store, project := setup(t)
	tools := Tools{Store: store, Project: project.ID, Author: "test"}
	if _, err := tools.Call("watcher", json.RawMessage(recheckArgs)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpdateWatcher(project.ID, "nr-1-recheck", func(watcher *board.Watcher) { watcher.Connection = "reauth" }); err != nil {
		t.Fatal(err)
	}
	if _, err := tools.Call("post", json.RawMessage(`{"text":"Please sign in using the login screen.","setup":["nr-1-recheck"],"notify":true}`)); err != nil {
		t.Fatal(err)
	}
	channel, err := store.Main(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	state := channel.ConnectionFollowups["nr-1-recheck"]
	if state.Reminders != 1 || state.LastReminder.IsZero() {
		t.Fatalf("post did not record delivery: %+v", state)
	}
	message := channel.Messages[len(channel.Messages)-1]
	if len(message.Setup) != 1 || !message.Notify {
		t.Fatal("visible reminder receipt missing", message)
	}
	if _, err := store.TakeMain(project.ID); err != nil {
		t.Fatal(err)
	}
	if fired, err := store.FollowUpRoutineConnections(project.ID, "board-patrol", state.LastReminder.Add(time.Hour)); err != nil || fired {
		t.Fatal("delivery did not suppress extra wake", fired, err)
	}
}

func TestRoutineConnectionInstructionsOnEveryTurnPath(t *testing.T) {
	store, project := setup(t)
	runner := Runner{Store: store}
	taken := []board.MainMessage{{ID: 1, System: true, Quiet: true, Wake: &board.OwnerWake{Kind: "routine-connection"}, Body: "Service setup follow-up is due for: docs"}}
	channel, err := store.Main(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	session := &ownerSession{board: runner.boardContext(project.ID)}
	for name, prompt := range map[string]string{
		"fresh":       runner.firstPrompt(project.ID, taken),
		"reused":      runner.nextPrompt(project.ID, session, channel, taken, session.board),
		"interrupted": runner.followPrompt(project.ID, taken, true),
	} {
		for _, want := range []string{"one ordinary channel message", "current authorization link", "skip recovered/stopped", "first-time setup", "diagnose and repair", "only after verification", "do not finish silently", "personal-account login", "recheck the available login flow now"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("%s missing %q", name, want)
			}
		}
	}
	if text := runner.routineConnectionContext(project.ID, nil); text != "" {
		t.Fatal("unrelated wakes should not load connection context")
	}
}
