package cli

import (
	"bytes"
	"encoding/json"
	"fennec/internal/agentservice"
	"fennec/internal/transcript"
	"testing"
)

func TestFenbaseAttachCommandsHaveDurableInputIdentity(t *testing.T) {
	method, params, err := fenbaseInput("hello")
	if err != nil || method != "session.send" || params["operation_id"] == "" || params["text"] != "hello" {
		t.Fatal(method, params, err)
	}
	_, next, _ := fenbaseInput("hello")
	if params["operation_id"] == next["operation_id"] {
		t.Fatal("new input reused an operation")
	}
	method, params, err = fenbaseInput("/approve request allow_once")
	if err != nil || method != "session.respond" || params["request_id"] != "request" || params["decision"] != "allow_once" {
		t.Fatal(method, params, err)
	}
	if _, _, err := fenbaseInput("/approve"); err == nil {
		t.Fatal("malformed approval accepted")
	}
}

func TestFenbaseAttachDoesNotPrintCompletedTextTwice(t *testing.T) {
	var output bytes.Buffer
	displayed := map[string]string{}
	for _, value := range []agentservice.TurnItem{
		{Turn: "turn", ItemID: "item", Delta: true, Item: &transcript.Item{Kind: "agent", Text: "hello"}},
		{Turn: "turn", ItemID: "item", Delta: true, Item: &transcript.Item{Kind: "agent", Text: " world"}},
		{Turn: "turn", ItemID: "item", State: "completed", Item: &transcript.Item{Kind: "agent", Text: "hello world"}},
	} {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := printFenbaseEvent(&output, agentservice.SessionEvent{Kind: "item.updated", Data: data}, false, displayed); err != nil {
			t.Fatal(err)
		}
	}
	if output.String() != "hello world" {
		t.Fatalf("duplicate output: %q", output.String())
	}
}
