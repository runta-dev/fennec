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

	var webCh, webGuild, webReply, webText string
	webTools := Tools{
		DiscordWebSend: func(_ context.Context, ch, guild, replyTo, text string) (string, string, error) {
			webCh, webGuild, webReply, webText = ch, guild, replyTo, text
			return "555555555555555555", "https://discord.com/channels/@me/222222222222222222/555555555555555555", nil
		},
	}
	wout, err := webTools.Call("discord_reply", json.RawMessage(`{"channel_id":"222222222222222222","via":"web","reply_to":"333333333333333333","text":"Got it, thanks!"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(wout, "555555555555555555") || webCh != "222222222222222222" || webGuild != "" || webReply != "333333333333333333" || webText != "Got it, thanks!" {
		t.Fatalf("unexpected web send result: out=%q args=%q/%q/%q/%q", wout, webCh, webGuild, webReply, webText)
	}
}
