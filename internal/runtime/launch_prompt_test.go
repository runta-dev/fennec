package runtime

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// FEN-332: the first prompt goes on the agent's command line, last, after
// "--", so the agent's first turn starts as soon as it is up.
func TestLaunchPutsThePromptLastAfterDashes(t *testing.T) {
	var command []string
	backend := &LocalRuntime{Home: t.TempDir(), Lookup: func(string) (string, error) { return "/bin/echo", nil }, Run: func(ctx context.Context, args ...string) ([]byte, error) {
		if args[0] == "ls" {
			return json.Marshal(map[string]any{"terminals": []LocalTerminal{}})
		}
		command = args
		return json.Marshal(LocalTerminal{Address: "t1", State: "live"})
	}}
	for i, agent := range []string{"claude", "codex"} {
		prompt := "-starts with a dash\nand has two lines"
		request := LocalLaunch{ID: strings.Repeat(string(rune('a'+i)), 32), Agent: agent, Device: "1234abcd", Arguments: []string{"--model", "m"}, Prompt: prompt}
		if _, err := backend.Launch(context.Background(), request); err != nil {
			t.Fatal(agent, err)
		}
		n := len(command)
		if n < 2 || command[n-2] != "--" || command[n-1] != prompt {
			t.Fatalf("%s: prompt is not last after --: %q", agent, command)
		}
		if strings.Count(strings.Join(command, "\x00"), prompt) != 1 {
			t.Fatalf("%s: prompt appears more than once", agent)
		}
	}
}

func TestLaunchPromptIsOnlyForAgentsThatTakeIt(t *testing.T) {
	base := LocalLaunch{ID: strings.Repeat("b", 32), Device: "1234abcd", Prompt: "hello"}
	for agent, ok := range map[string]bool{"claude": true, "codex": true, "zcode": true, "pi": false, "kimi": false, "opencode": false} {
		request := base
		request.Agent = agent
		if err := request.Validate(); (err == nil) != ok {
			t.Errorf("%s: Validate() = %v", agent, err)
		}
	}
	request := base
	request.Agent = "claude"
	request.Prompt = strings.Repeat("x", MaxLaunchPrompt+1)
	if request.Validate() == nil {
		t.Error("an oversized prompt was accepted")
	}
	request.Prompt = "a\x00b"
	if request.Validate() == nil {
		t.Error("a prompt with NUL was accepted")
	}
}

func TestZCodeLaunchUsesPromptOption(t *testing.T) {
	var command []string
	backend := &LocalRuntime{Home: t.TempDir(), Lookup: func(string) (string, error) { return "/bin/echo", nil }, Run: func(ctx context.Context, args ...string) ([]byte, error) {
		if args[0] == "ls" {
			return []byte(`{"terminals":[]}`), nil
		}
		command = args
		return json.Marshal(LocalTerminal{Address: "t1", State: "live"})
	}}
	prompt := "-not an option\nreply once"
	_, err := backend.Launch(context.Background(), LocalLaunch{ID: strings.Repeat("e", 32), Agent: "zcode", Device: "1234abcd", Prompt: prompt})
	if err != nil {
		t.Fatal(err)
	}
	count := len(command)
	if count < 2 || command[count-2] != "--prompt" || command[count-1] != prompt || strings.Contains(strings.Join(command, " "), "--model") {
		t.Fatal(command)
	}
}
