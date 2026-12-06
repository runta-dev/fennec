package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// A cloud agent's launch command keeps the agent inline, still, trusting its
// session folder and free of its own update checks, and never repeats a flag
// the agent rejects twice, whatever arguments the caller adds.
func TestPropertyCloudLaunchCommandCarriesAgentSettingsOnce(t *testing.T) {
	type expectation struct {
		once     []string
		sequence [][]string
		env      []string
	}
	expected := map[string]expectation{
		"codex":  {once: []string{"--no-alt-screen"}, sequence: [][]string{{"-c", "tui.animations=false"}, {"-c", "check_for_update_on_startup=false"}}},
		"grok":   {once: []string{"--no-alt-screen", "--trust"}, env: []string{"GROK_DISABLE_AUTOUPDATER=1"}},
		"pi":     {sequence: [][]string{{"--tui-mode", "regular"}}, env: []string{"PI_SKIP_VERSION_CHECK=1"}},
		"agy":    {sequence: [][]string{{"--settings", `{"altScreenMode":"never"}`}}},
		"claude": {env: []string{"CLAUDE_CODE_DISABLE_ALTERNATE_SCREEN=1", "DISABLE_AUTOUPDATER=1"}},
		"kimi":   {env: []string{"KIMI_CODE_NO_AUTO_UPDATE=1"}},
		"cursor": {sequence: [][]string{{"--disable-auto-update"}}},
	}
	agentNames := []string{"codex", "grok", "pi", "agy", "claude", "kimi", "cursor"}
	iteration := 0
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		iteration++
		agent := agentNames[iteration%len(agentNames)]
		home := t.TempDir()
		t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "claude-config"))
		if r.Intn(2) == 0 {
			if err := os.MkdirAll(filepath.Join(home, ".local/fennec"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(home, ".local/fennec/agent-mode.json"), []byte(`{"native":false}`), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		var arguments []string
		for range r.Intn(3) {
			switch proptest.Pick(r, "inline", "trust", "model") {
			case "inline":
				if (agent == "codex" || agent == "grok") && !slices.Contains(arguments, "--no-alt-screen") {
					arguments = append(arguments, "--no-alt-screen")
				}
			case "trust":
				if agent == "grok" && !slices.Contains(arguments, "--trust") {
					arguments = append(arguments, "--trust")
				}
			default:
				arguments = append(arguments, "--model", proptest.Word(r, 8))
			}
		}
		var command []string
		cwd := ""
		backend := &LocalRuntime{Home: home, Lookup: func(name string) (string, error) { return "/usr/bin/" + name, nil }, Run: func(_ context.Context, args ...string) ([]byte, error) {
			if args[0] == "ls" {
				return []byte(`{"terminals":[]}`), nil
			}
			for i, arg := range args {
				if arg == "--cwd" && i+1 < len(args) {
					cwd = args[i+1]
				}
				if arg == "--" {
					command = append([]string{}, args[i+1:]...)
					break
				}
			}
			return json.Marshal(LocalTerminal{Address: "t1", State: "live"})
		}}
		request := LocalLaunch{ID: fmt.Sprintf("%016x%016x", r.Uint64(), r.Uint64()), Agent: agent, LocalDirectory: "/project", Device: "1234abcd", Arguments: arguments}
		if _, err := backend.Launch(context.Background(), request); err != nil {
			t.Fatal(err)
		}
		want := expected[agent]
		for _, flag := range want.once {
			if n := slices.Index(command, flag); n < 0 || slices.Index(command[n+1:], flag) >= 0 {
				t.Fatalf("%s %q: %s must appear once in %q", agent, arguments, flag, command)
			}
		}
		joined := "\x00" + strings.Join(command, "\x00") + "\x00"
		for _, sequence := range want.sequence {
			if !strings.Contains(joined, "\x00"+strings.Join(sequence, "\x00")+"\x00") {
				t.Fatalf("%s %q: %q missing from %q", agent, arguments, sequence, command)
			}
		}
		for _, variable := range want.env {
			if n := slices.Index(command, variable); n < 0 || !slices.Contains(command[:n], "env") {
				t.Fatalf("%s %q: environment %s missing from %q", agent, arguments, variable, command)
			}
		}
		if agent == "agy" {
			data, err := os.ReadFile(filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"))
			var settings struct {
				TrustedWorkspaces []string `json:"trustedWorkspaces"`
			}
			if err != nil || json.Unmarshal(data, &settings) != nil || !slices.Contains(settings.TrustedWorkspaces, cwd) {
				t.Fatalf("agy session folder %q not trusted: %s %v", cwd, data, err)
			}
		}
	})
}
