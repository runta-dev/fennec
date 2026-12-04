package owner

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

// FEN-795: source=external reads the outside channels' days, a
// conversation's messages only when asked, with the untrusted-data note.
func TestHistoryToolsReadTheExternalHistory(t *testing.T) {
	s := board.Store{Home: t.TempDir(), Now: func() time.Time { return time.Date(2026, 12, 3, 13, 0, 0, 0, time.UTC) }}
	at := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	s.RecordExternal("p1",
		board.ExternalMessage{Source: "discord_web", ConversationID: "153", Conversation: "taylor", ID: "1", Author: "taylor", Text: "are you free?", At: at},
		board.ExternalMessage{Source: "discord", ConversationID: "999", Conversation: "Runta #feedback", ID: "2", Author: "riley", Text: "free trial?", At: at.Add(time.Minute)},
		board.ExternalMessage{Source: "discord_web", ConversationID: "153", Conversation: "taylor", ID: "3", Author: "taylor", Text: "ok later", At: at.Add(2 * time.Minute)},
	)
	call := func(name, args string) string {
		t.Helper()
		out, err := historyCall(context.Background(), t.TempDir(), s.ExternalHistoryDir("p1"), name, json.RawMessage(args))
		if err != nil {
			t.Fatalf("%s %s: %v", name, args, err)
		}
		return out
	}
	if out := call("history_list", `{"source":"external"}`); !strings.Contains(out, "2026-12-03\t") || !strings.HasPrefix(out, "(Outside messages") {
		t.Fatalf("list %q", out)
	}
	out := call("history_read", `{"source":"external","day":"2026-12-03","conversation":"153"}`)
	if !strings.Contains(out, "> are you free?") || !strings.Contains(out, "> ok later") || strings.Contains(out, "free trial") {
		t.Fatalf("read %q", out)
	}
	if out = call("history_grep", `{"source":"external","pattern":"free"}`); !strings.Contains(out, "are you free") || !strings.Contains(out, "free trial") {
		t.Fatalf("grep %q", out)
	}
	if out = call("history_grep", `{"source":"external","pattern":"free","conversation":"feedback"}`); strings.Contains(out, "are you free") || !strings.Contains(out, "free trial") {
		t.Fatalf("grep in a conversation %q", out)
	}
	// The channel stays the default, and conversation is refused there.
	if out = call("history_list", `{}`); out != "(no history yet)" {
		t.Fatalf("channel %q", out)
	}
	if _, err := historyCall(context.Background(), t.TempDir(), "", "history_list", json.RawMessage(`{"conversation":"x"}`)); err == nil {
		t.Fatal("conversation accepted for the channel")
	}
}
