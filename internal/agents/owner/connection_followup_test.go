package owner

import (
	"strings"
	"testing"

	"fennec/internal/board"
)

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
		for _, want := range []string{"one ordinary channel message", "current authorization link", "skip recovered/stopped", "first-time setup", "diagnose and repair", "only after verification"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("%s missing %q", name, want)
			}
		}
	}
	if text := runner.routineConnectionContext(project.ID, nil); text != "" {
		t.Fatal("unrelated wakes should not load connection context")
	}
}
