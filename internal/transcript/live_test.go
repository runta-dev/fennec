package transcript

import "testing"

func TestLiveNativeFixtures(t *testing.T) {
	for _, fixture := range []struct {
		protocol, raw, text string
		complete            bool
	}{
		{"codex", `{"method":"item/agentMessage/delta","params":{"itemId":"a","delta":"hello"}}`, "hello", false},
		{"codex", `{"method":"turn/completed","params":{"turn":{"id":"turn","status":"interrupted"}}}`, "", true},
		{"claude", `{"type":"assistant","message":{"content":[{"type":"text","text":"hello"}]}}`, "hello", false},
		{"claude", `{"type":"result","is_error":false}`, "", true},
		{"pi", `{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"hello"}]}}`, "hello", false},
		{"pi", `{"type":"agent_end"}`, "", true},
		{"acp", `{"method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hello"}}}}`, "hello", false},
		{"acp", `{"method":"session/update","params":{"update":{"sessionUpdate":"tool_call","toolCallId":"tool","title":"remote command","content":[]}}}`, "remote command", false},
		{"zcode", `{"method":"session/event","params":{"type":"model_streaming","payload":{"kind":"text_delta","delta":"hello"}}}`, "hello", false},
		{"zcode", `{"method":"state.updated","params":{"reason":"prompt_completed"}}`, "", true},
	} {
		t.Run(fixture.protocol+fixture.raw, func(t *testing.T) {
			items := Live(fixture.protocol, []byte(fixture.raw))
			if len(items) != 1 || items[0].Item == nil || items[0].Item.Text != fixture.text || items[0].Complete != fixture.complete {
				t.Fatalf("projection: %#v", items)
			}
		})
	}
}
