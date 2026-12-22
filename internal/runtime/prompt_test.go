package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"fennec/internal/setup"
)

const literalPrompt = "  hello  world\n\n\"--system-prompt\" <instructions> & $(date)\n"

// Check the actual argv handed to the native agent. A new prompt flag,
// positional preamble, or extra instructions in a -c/--settings value must
// fail here even if the user's own arguments still appear at the end.
func TestNewSessionHasNoFennecInstructions(t *testing.T) {
	for agent, flags := range map[string][]string{
		"codex":    {"-c", "check_for_update_on_startup=false", "--no-daemon", "-c", `sandbox_mode="danger-full-access"`, "-c", `approval_policy="never"`, "--no-alt-screen", "-c", "tui.animations=false"},
		"claude":   {"--permission-mode", "bypassPermissions"},
		"pi":       {"--tui-mode", "regular"},
		"agy":      {"--dangerously-skip-permissions", "--settings", `{"altScreenMode":"never"}`},
		"grok":     {"--always-approve", "--trust", "--no-alt-screen"},
		"cursor":   {"--disable-auto-update", "--force", "--trust", "--sandbox", "disabled"},
		"kimi":     {"--auto"},
		"zcode":    {"--mode", "yolo"},
		"opencode": {"--auto", "--standalone"},
	} {
		for _, mode := range []string{"native", "gateway"} {
			if mode == "gateway" && agent != "codex" && agent != "claude" {
				continue
			}
			t.Run(agent+"/"+mode, func(t *testing.T) {
				home := t.TempDir()
				t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
				if err := setup.ConfigureAgentMode(home, mode == "native"); err != nil {
					t.Fatal(err)
				}
				binary := filepath.Join(home, agent)
				if agent == "opencode" {
					if err := os.WriteFile(binary, []byte("#!/bin/sh\necho 2.1.0\n"), 0700); err != nil {
						t.Fatal(err)
					}
				}
				r := &LocalRuntime{Home: home, Lookup: func(string) (string, error) { return binary, nil }}
				for _, id := range []string{"silent-start", "literal-input"} {
					req := LocalLaunch{Agent: agent, ID: id, Device: "1234abcd", LocalDirectory: "/Users/me/Project"}
					if id == "literal-input" {
						req.Arguments = []string{literalPrompt}
					}
					want := append(slices.Clone(flags), req.Arguments...)
					spawned := false
					r.Run = func(_ context.Context, args ...string) ([]byte, error) {
						if args[0] == "ls" {
							return []byte(`{"terminals":[]}`), nil
						}
						i := slices.Index(args, binary)
						if mode == "native" {
							i = slices.Index(args, "native-agent") + 1
							if i == 0 || i >= len(args) || args[i] != agent {
								t.Fatalf("missing native agent: %q", args)
							}
						}
						if args[0] != "run" || i < 0 || !slices.Equal(args[i+1:], want) {
							t.Fatalf("unexpected launch arguments: %q", args)
						}
						cwd := filepath.Join(home, ".fen", id)
						if !slices.Contains(args, "FENNEC_SESSION_DIR="+cwd) {
							t.Fatal("missing session directory")
						}
						if files, err := os.ReadDir(cwd); err != nil || len(files) != 0 {
							t.Fatalf("new session got files: %v (%v)", files, err)
						}
						spawned = true
						return json.Marshal(LocalTerminal{Address: "t1", State: "live"})
					}
					if _, err := r.Launch(t.Context(), req); err != nil || !spawned {
						t.Fatalf("launch: %v", err)
					}
				}
			})
		}
	}
}

func TestOrdinaryTerminalMessageIsSentVerbatim(t *testing.T) {
	sends := 0
	r := LocalRuntime{Run: func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "get" {
			return []byte(`{"address":"t1","state":"live","labels":{"fennec.session":"green-hill"}}`), nil
		}
		sends++
		if !slices.Equal(args, []string{"send", "--json", "--", "t1", literalPrompt}) {
			t.Fatalf("changed message: %q", args)
		}
		return []byte("{}"), nil
	}}
	if _, err := r.Send(t.Context(), "t1", "green-hill", literalPrompt); err != nil || sends != 1 {
		t.Fatalf("sends=%d err=%v", sends, err)
	}
}
