package cli

import (
	"bytes"
	"encoding/json"
	"fennec/internal/agentservice"
	"fennec/internal/fenbaselink"
	"fennec/internal/transcript"
	"flag"
	"io"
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
	method, params, err = fenbaseInput("/start")
	if err != nil || method != "session.start" || params != nil {
		t.Fatal(method, params, err)
	}
}

func TestFenbaseAttachReplaysUserPromptOnlyDuringHistoryReplay(t *testing.T) {
	data, err := json.Marshal(agentservice.TurnItem{
		Turn:   "turn-1",
		ItemID: "user-1",
		Item:   &transcript.Item{Kind: "user", Text: "hello fenbase"},
	})
	if err != nil {
		t.Fatal(err)
	}
	event := agentservice.SessionEvent{Sequence: 1, Kind: "item.updated", Data: data}

	var live bytes.Buffer
	if err := printFenbaseEventAt(&live, event, false, map[string]string{}, false); err != nil {
		t.Fatal(err)
	}
	if live.String() != "" {
		t.Fatalf("live user echo should be suppressed, got %q", live.String())
	}

	var replay bytes.Buffer
	displayed := map[string]string{}
	if err := printFenbaseEventAt(&replay, event, false, displayed, true); err != nil {
		t.Fatal(err)
	}
	if err := printFenbaseEventAt(&replay, event, false, displayed, true); err != nil {
		t.Fatal(err)
	}
	if replay.String() != "> hello fenbase\n" {
		t.Fatalf("replay output = %q", replay.String())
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

func TestFenbaseFlagsMayFollowArguments(t *testing.T) {
	flags := flag.NewFlagSet("test", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	name := flags.String("name", "", "")
	positional, err := parseInterspersed(flags, []string{"fennec://a@h/w", "--name", "work"})
	if err != nil || *name != "work" || len(positional) != 1 || positional[0] != "fennec://a@h/w" {
		t.Fatal(positional, *name, err)
	}
}

func TestFenAttachRequiresExplicitContext(t *testing.T) {
	home := t.TempDir()
	t.Setenv(fenbaselink.EnvConfig, "")
	t.Setenv(fenbaselink.EnvURI, "")
	t.Setenv(fenbaselink.EnvContext, "")
	if _, err := fenbaselink.Login(home, "fennec://alice:pw@fenbase.example/demo", "", false, "manual"); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"abc123"}, {"--json", "abc123"}, {"--after", "1", "abc123"}, {"--fenbase", "abc123"}, {"--", "--context", "work"}} {
		if fenbaseAttachWanted(home, args) {
			t.Fatalf("implicit selection: %v", args)
		}
	}
	for _, args := range [][]string{{"--context", "work", "abc123"}, {"abc123", "--context=work"}} {
		if !fenbaseAttachWanted(home, args) {
			t.Fatalf("explicit selection lost: %v", args)
		}
	}
}
