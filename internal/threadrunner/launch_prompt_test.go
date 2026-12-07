package threadrunner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	}
	for _, c := range cases {
		if got := launchPrompt(store, c.request, c.agent, c.prompt, c.continued, "s1"); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// FEN-1162: a long launch prompt, even one too long for one argument, goes
// into ~/.fen/board/prompts and the agent gets a one-line reference to it.
func TestLongLaunchPromptIsAFileReference(t *testing.T) {
	store := board.Store{Home: t.TempDir()}
	plain := board.Request{Messages: []board.Message{{Body: "hi"}}}
	for _, size := range []int{InlinePromptLimit + 1, r.MaxLaunchPrompt + 1} {
		full := strings.Repeat("x", size)
		got := launchPrompt(store, plain, "claude", &board.Prompt{Full: full}, false, "s1")
		path := filepath.Join(store.Home, ".fen/board/prompts/s1.md")
		if !strings.Contains(got, path) || len(got) > 300 {
			t.Fatalf("size %d: got %q, want a short reference to %s", size, got, path)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != full {
			t.Fatalf("size %d: prompt file holds %d bytes, err %v", size, len(data), err)
		}
	}
	old := filepath.Join(store.Home, ".fen/board/prompts/old.md")
	os.WriteFile(old, []byte("x"), 0600)
	stale := time.Now().Add(-promptFileTTL - time.Hour)
	os.Chtimes(old, stale, stale)
	launchPrompt(store, plain, "claude", &board.Prompt{Full: strings.Repeat("y", 2*InlinePromptLimit)}, false, "s2")
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("a stale prompt file was kept: %v", err)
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
