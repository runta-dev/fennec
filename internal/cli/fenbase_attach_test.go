package cli

import (
	"bytes"
	"encoding/json"
	"fennec/internal/agentservice"
	"fennec/internal/fenbaselink"
	"fennec/internal/transcript"
	"flag"
	"io"
	"strings"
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

func TestFenbaseLoginIsToldApartFromRuntaLogin(t *testing.T) {
	for arguments, want := range map[string]bool{
		"":                                false,
		"--wait":                          false,
		"--reauth --timeout 5m":           false,
		"fennec://alice@host/demo":        true,
		"-":                               true,
		"--name work fennec://a@h/w":      true,
		"--password-stdin fennec://a@h/w": true,
	} {
		if got := isFenbaseLogin(strings.Fields(arguments)); got != want {
			t.Errorf("isFenbaseLogin(%q) = %v", arguments, got)
		}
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

func TestFenAttachRoutesToFenbaseAfterLogin(t *testing.T) {
	home := t.TempDir()
	t.Setenv(fenbaselink.EnvConfig, "")
	t.Setenv(fenbaselink.EnvURI, "")
	t.Setenv(fenbaselink.EnvContext, "")
	if fenbaseAttachWanted(home, []string{"abc123"}) {
		t.Fatal("plain attach went to Fenbase without a context")
	}
	if !fenbaseAttachWanted(home, []string{"--context", "work", "abc123"}) {
		t.Fatal("--context did not select Fenbase")
	}
	if _, err := fenbaselink.Login(home, "fennec://alice:pw@fenbase.example/demo", "", false, "manual"); err != nil {
		t.Fatal(err)
	}
	if !fenbaseAttachWanted(home, []string{"abc123"}) {
		t.Fatal("plain attach ignored the current context")
	}
	err := fenbaseAttach([]string{"--fenbase", "abc123"}, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "fen login") {
		t.Fatalf("--fenbase error = %v", err)
	}
	if err := fenbaseRemoved([]string{"connect"}); err == nil || !strings.Contains(err.Error(), "fen login") {
		t.Fatalf("fen fenbase connect error = %v", err)
	}
}
