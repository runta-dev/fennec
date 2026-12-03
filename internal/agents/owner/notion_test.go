package owner

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestNotionReplyTool(t *testing.T) {
	var gotPage, gotDiscussion, gotText string
	tools := Tools{
		NotionReply: func(_ context.Context, pageID, discussionID, text string) (string, string, error) {
			gotPage = pageID
			gotDiscussion = discussionID
			gotText = text
			return "cmt-123", "https://www.notion.so/22222222222222222222222222222222", nil
		},
	}
	out, err := tools.Call("notion_reply", json.RawMessage(`{"page_id":"22222222-2222-2222-2222-222222222222","discussion_id":"disc-9","text":"Approved reply"}`))
	if err != nil {
		t.Fatalf("notion_reply: %v", err)
	}
	if !strings.Contains(out, "cmt-123") || gotPage != "22222222-2222-2222-2222-222222222222" || gotDiscussion != "disc-9" || gotText != "Approved reply" {
		t.Fatalf("unexpected call result: out=%q page=%q disc=%q text=%q", out, gotPage, gotDiscussion, gotText)
	}

	if _, err := (Tools{}).Call("notion_reply", json.RawMessage(`{"page_id":"p1","text":"hi"}`)); err == nil {
		t.Fatal("expected error when NotionReply is nil")
	}
	if _, err := tools.Call("notion_reply", json.RawMessage(`{"text":"hi"}`)); err == nil {
		t.Fatal("expected error when both page_id and discussion_id are empty")
	}
}
