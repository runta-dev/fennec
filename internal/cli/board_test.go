package cli

import (
	"strings"
	"testing"

	"fennec/internal/board"
)

func TestLaunchArguments(t *testing.T) {
	if args := launchArguments(board.Worker{Agent: "claude", Model: "opus"}, "go"); strings.Join(args, " ") != "--model opus go" {
		t.Fatal(args)
	}
	if args := launchArguments(board.Worker{Agent: "kimi", Model: "K2"}, "go"); len(args) != 1 {
		t.Fatal(args)
	}
}

// FEN-271: the desktop's skill list path must pass the daemon's filter
// (desktop/src/board.rs skills); `/v1/skills?agent=…` never did.
func TestBoardPathAllowsSkillList(t *testing.T) {
	if !boardPath.MatchString("/v1/projects/fennec-c98514/skills/codex") {
		t.Fatal("skill list path rejected")
	}
	if boardPath.MatchString("/v1/skills?agent=codex&project=p") {
		t.Fatal("query strings are not forwarded; the test above relies on that")
	}
}
