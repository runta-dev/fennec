package owner

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestDiscordReplyTool(t *testing.T) {
	var gotCh, gotMention, gotReplyTo, gotText string
	tools := Tools{
		DiscordReply: func(_ context.Context, ch, mention, replyTo, text string) error {
			gotCh, gotMention, gotReplyTo, gotText = ch, mention, replyTo, text
			return nil
		},
	}
	out, err := tools.Call("discord_reply", json.RawMessage(`{"channel_id":"222222222222222222","mention":"111111111111111111","reply_to":"333333333333333333","text":"Fixed in main"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "222222222222222222") {
		t.Fatalf("unexpected output: %s", out)
	}
	if gotCh != "222222222222222222" || gotMention != "111111111111111111" || gotReplyTo != "333333333333333333" || gotText != "Fixed in main" {
		t.Fatalf("unexpected args: %q %q %q %q", gotCh, gotMention, gotReplyTo, gotText)
	}

	if _, err := (Tools{}).Call("discord_reply", json.RawMessage(`{"channel_id":"222","text":"hi"}`)); err == nil {
		t.Fatal("expected error when DiscordReply is nil")
	}
}
