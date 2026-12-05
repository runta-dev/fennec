package transcript

import (
	"testing"
	"time"
)

// Lines in Cursor CLI's agent-transcripts format; synthetic.
func TestCursorTurn(t *testing.T) {
	expect(t, parseAll(
		`{"role":"user","message":{"content":[{"type":"text","text":"<timestamp>Saturday, Dec 5, 2026, 11:46 AM (UTC-8)</timestamp>\n<user_query>\nls\n</user_query>"}]}}`,
		`{"role":"assistant","message":{"content":[{"type":"text","text":"Listing the workspace."},{"type":"tool_use","name":"Shell","input":{"command":"ls -la\npwd","description":"List files"}},{"type":"tool_use","name":"Read","input":{"path":"/root/.fen/oxford-forge/AGENTS.md"}}]}}`,
		`{"role":"assistant","message":{"content":[{"type":"tool_use","name":"StrReplace","input":{"path":"/a/main.go","old_string":"x","new_string":"y"}},{"type":"tool_use","name":"Glob","input":{"glob_pattern":"**/*.go"}},{"type":"tool_use","name":"CallDynamicTool","input":{"namespace":"github","toolName":"create_pull_request"}},{"type":"tool_use","name":"TodoWrite","input":{}}]}}`,
		`{"role":"assistant","message":{"content":[{"type":"text","text":"The workspace only contains AGENTS.md."}]}}`,
		`{"type":"turn_ended","status":"success"}`,
		`{"role":"user","message":{"content":[{"type":"text","text":"<image_files>\n/tmp/a.png\n</image_files>\n<user_query>what is this</user_query>"}]}}`,
		`{"type":"turn_ended","status":"aborted"}`,
		`{"role":"user","message":{"content":"plain words"}}`,
		`{"type":"turn_ended","status":"error"}`,
	),
		Item{Kind: "user", Text: "ls"},
		Item{Kind: "agent", Text: "Listing the workspace."},
		Item{Kind: "tool", Tool: "ran", Text: "ls -la …"},
		Item{Kind: "tool", Tool: "read", Text: "AGENTS.md"},
		Item{Kind: "tool", Tool: "edited", Text: "main.go"},
		Item{Kind: "tool", Tool: "searched", Text: "**/*.go"},
		Item{Kind: "tool", Tool: "called", Text: "create_pull_request"},
		Item{Kind: "agent", Text: "The workspace only contains AGENTS.md."},
		Item{Kind: "end"},
		Item{Kind: "user", Text: "what is this"},
		Item{Kind: "end", Reason: "interrupted"},
		Item{Kind: "user", Text: "plain words"},
		Item{Kind: "end", Reason: "error"},
	)
}

// The person's message carries when it was sent, in Cursor's words.
func TestCursorMessageTime(t *testing.T) {
	items := Parse([]byte(`{"role":"user","message":{"content":[{"type":"text","text":"<timestamp>Saturday, Dec 5, 2026, 11:46 AM (UTC-8)</timestamp>\n<user_query>ls</user_query>"}]}}`), 0)
	want := time.Date(2026, 12, 5, 19, 46, 0, 0, time.UTC).UnixMilli()
	if len(items) != 1 || items[0].Time != want {
		t.Fatalf("got %+v, want time %d", items, want)
	}
	items = Parse([]byte(`{"role":"user","message":{"content":[{"type":"text","text":"<timestamp>Saturday, Dec 5, 2026, 9:16 AM (UTC+5:30)</timestamp>\n<user_query>hi</user_query>"}]}}`), 0)
	if want = time.Date(2026, 12, 5, 3, 46, 0, 0, time.UTC).UnixMilli(); len(items) != 1 || items[0].Time != want {
		t.Fatalf("got %+v, want time %d", items, want)
	}
}
