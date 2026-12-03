package owner

import (
	"strings"
	"testing"

	"fennec/internal/board"
)

func TestEveryOwnerWakeIncludesAllNeedsYouRequests(t *testing.T) {
	store, project := setup(t)
	first := finish(t, store, project, "Choose color", "calm-fox", "Blue or green? I recommend blue.", board.NeedsYou)
	second := finish(t, store, project, "Release", "bold-owl", "Publish now or tomorrow? I recommend tomorrow.", board.NeedsYou)
	runner := Runner{Store: store}
	if prompt := runner.systemPrompt(project.ID); !strings.Contains(prompt, "Do not resend unanswered questions") || !strings.Contains(prompt, "edits the existing pending message in place") {
		t.Fatal("system prompt does not enforce in-place silent updates for unanswered needs-you questions")
	}
	message, err := store.PostMain(project.ID, "person", "Use blue and publish tomorrow", false)
	if err != nil {
		t.Fatal(err)
	}
	channel, _ := store.Main(project.ID)
	taken := []board.MainMessage{message}
	session := &ownerSession{board: runner.boardContext(project.ID)}
	for name, prompt := range map[string]string{
		"fresh":       runner.firstPrompt(project.ID, taken),
		"reused":      runner.nextPrompt(project.ID, session, channel, taken, session.board),
		"interrupted": runner.followPrompt(project.ID, taken, true),
	} {
		for _, want := range []string{first, second, "recommend blue", "recommend tomorrow", "Waiting:", "last channel mention:", "TASTE", "route the answer to the corresponding thread", "thread action=ask"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("%s prompt missing %q: %s", name, want, prompt)
			}
		}
	}
}
