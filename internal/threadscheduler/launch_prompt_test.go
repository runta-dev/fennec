package threadscheduler

import (
	"strings"
	"testing"

	"fennec/internal/board"
	r "fennec/internal/runtime"
)

// FEN-332: which first prompts go on the command line and which are typed.
func TestLaunchPromptRules(t *testing.T) {
	store := board.Store{Home: t.TempDir()}
	prompt := &board.Prompt{Full: "full prompt", FollowUp: "follow-up only"}
	plain := board.Request{Messages: []board.Message{{Body: "hi"}}}
	withImage := board.Request{Messages: []board.Message{{Body: "hi", Attachments: []board.Attachment{{ID: strings.Repeat("a", 64), Name: "x.png", Size: 1}}}}}
	cases := []struct {
		name      string
		request   board.Request
		agent     string
		prompt    *board.Prompt
		continued bool
		want      string
	}{
		{"claude, fresh", plain, "claude", prompt, false, "full prompt"},
		{"codex, resumed", plain, "codex", prompt, true, "follow-up only"},
		{"agent without a prompt option", plain, "pi", prompt, false, ""},
		{"images are pasted", withImage, "claude", prompt, false, ""},
		{"no prompt given", plain, "claude", nil, false, ""},
		{"too long for one argument", plain, "claude", &board.Prompt{Full: strings.Repeat("x", r.MaxLaunchPrompt+1)}, false, ""},
	}
	for _, c := range cases {
		if got := launchPrompt(store, c.request, c.agent, c.prompt, c.continued); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// A run's input is delivered once: a second delivery of the same run is
// refused whether the first is pending or done.
func TestDeliveryIsJournalledOnce(t *testing.T) {
	store := board.Store{Home: t.TempDir()}
	if err := beginDelivery(store, "calm-fox"); err != nil {
		t.Fatal(err)
	}
	if beginDelivery(store, "calm-fox") == nil {
		t.Fatal("a pending delivery was started twice")
	}
	if err := finishDelivery(store, "calm-fox"); err != nil {
		t.Fatal(err)
	}
	if beginDelivery(store, "calm-fox") == nil {
		t.Fatal("a done delivery was started again")
	}
}
