package owner

import (
	"encoding/json"
	"testing"
)

func TestNotionReplyUnavailable(t *testing.T) {
	for _, tool := range toolList {
		if tool["name"] == "notion_reply" {
			t.Fatal("notification-only Notion monitor must not expose a reply tool")
		}
	}
	if _, err := (Tools{}).Call("notion_reply", json.RawMessage(`{"page_id":"p1","text":"hi"}`)); err == nil {
		t.Fatal("stale Notion reply calls must be rejected")
	}
}
