package transcript

import "testing"

// Lines as package cursorlog exports them from a Cursor CLI chat; synthetic.
func TestCursorTurn(t *testing.T) {
	expect(t, parseAll(
		`{"blob":"aa","message":{"id":"m1","role":"user","content":"<user_info>OS: linux</user_info>\n<user_query>\nwho are you\n</user_query>"},"type":"cursor.message"}`,
		`{"blob":"bb","message":{"id":"m2","role":"assistant","content":[{"type":"reasoning","text":"hm"},{"type":"text","text":"Checking."},{"type":"tool-call","toolCallId":"t1","toolName":"Shell","args":{"command":"git pull\ngit log"}},{"type":"tool-call","toolCallId":"t2","toolName":"read_file","args":{"target_file":"/root/a/main.go"}}]},"type":"cursor.message"}`,
		`{"blob":"cc","message":{"id":"m3","role":"assistant","content":"I'm an AI coding assistant."},"type":"cursor.message"}`,
		`{"blob":"dd","message":{"id":"m4","role":"user","content":[{"type":"text","text":"<user_query>look</user_query>"},{"type":"image","image":"iVBO","mediaType":"image/png"}]},"type":"cursor.message"}`,
		`{"blob":"ee","message":{"id":"m5","role":"user","content":"plain words"},"type":"cursor.message"}`,
		`{"blob":"ff","message":{"id":"m6","role":"user","content":"<user_info>context only</user_info>"},"type":"cursor.message"}`,
		`{"blob":"gg","message":{"id":"m7","role":"assistant","content":[{"type":"tool-call","toolName":"mcp__github__create_pr","input":{}}]},"type":"cursor.message"}`,
	),
		Item{Kind: "user", Text: "who are you"},
		Item{Kind: "agent", Text: "Checking."},
		Item{Kind: "tool", Tool: "ran", Text: "git pull …"},
		Item{Kind: "tool", Tool: "read", Text: "main.go"},
		Item{Kind: "agent", Text: "I'm an AI coding assistant."},
		Item{Kind: "end"},
		Item{Kind: "user", Text: "look", Images: []string{"data:image/png;base64,iVBO"}},
		Item{Kind: "user", Text: "plain words"},
		Item{Kind: "tool", Tool: "called", Text: "create_pr"},
	)
}
