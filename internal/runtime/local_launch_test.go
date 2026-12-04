package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fennec/internal/board"
	"fennec/internal/clipboardbridge"
	"fennec/internal/gateway"
	"fennec/internal/hookbridge"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeLaunchPreservesIdentityAndContext(t *testing.T) {
	var terminal *LocalTerminal
	launches := 0
	cloudCWD := ""
	backend := &LocalRuntime{Home: t.TempDir(), Lookup: func(string) (string, error) { return "/bin/echo", nil }, Run: func(ctx context.Context, args ...string) ([]byte, error) {
		if args[0] == "ls" {
			var values []LocalTerminal
			if terminal != nil {
				values = append(values, *terminal)
			}
			return json.Marshal(map[string]any{"terminals": values})
		}
		if args[0] != "run" {
			t.Fatal(args)
		}
		launches++
		for i, arg := range args {
			if arg == "--cwd" && i+1 < len(args) {
				cloudCWD = args[i+1]
			}
		}
		terminal = &LocalTerminal{Address: "t1", State: "live"}
		return json.Marshal(terminal)
	}}
	request := LocalLaunch{ID: strings.Repeat("a", 32), Agent: "codex", LocalDirectory: "/local/project with spaces", Device: "1234abcd", Arguments: []string{}}
	for attempt := 0; attempt < 2; attempt++ {
		receipt, err := backend.Launch(context.Background(), request)
		if err != nil || receipt.ID != request.ID || receipt.Address != "t1" {
			t.Fatal(receipt, err)
		}
	}
	if launches != 1 {
		t.Fatal("duplicate agent launched", launches)
	}
	if cloudCWD != filepath.Join(backend.Home, ".fen", request.ID) {
		t.Fatal("wrong agent cwd", cloudCWD)
	}
	data, err := os.ReadFile(filepath.Join(cloudCWD, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), request.LocalDirectory) || !strings.Contains(string(data), "fennec-device-"+request.Device) || !strings.Contains(string(data), "uncommitted changes") {
		t.Fatal("wrong local context")
	}
	if _, err := os.Stat(filepath.Join(cloudCWD, ".fennec-local-context.json")); !os.IsNotExist(err) {
		t.Fatal("unexpected separate agent context file", err)
	}
	request.Agent = "pi"
	if _, err := backend.Launch(context.Background(), request); err == nil {
		t.Fatal("identity reused for another agent")
	}
}

func TestNativeLaunchDoesNotReplayUnconfirmedSpawn(t *testing.T) {
	launches := 0
	backend := &LocalRuntime{Home: t.TempDir(), Lookup: func(string) (string, error) { return "/bin/echo", nil }, Run: func(ctx context.Context, args ...string) ([]byte, error) {
		if args[0] == "ls" {
			return []byte(`{"terminals":[]}`), nil
		}
		launches++
		return nil, errors.New("lost spawn result")
	}}
	request := LocalLaunch{ID: strings.Repeat("b", 32), Agent: "codex", LocalDirectory: "/project", Device: "1234abcd"}
	for attempt := 0; attempt < 2; attempt++ {
		if _, err := backend.Launch(context.Background(), request); err == nil {
			t.Fatal("unknown outcome accepted")
		}
	}
	if launches != 1 {
		t.Fatal("unconfirmed launch replayed", launches)
	}
}

// Kimi Code runs in Never Ask mode on the cloud computer, through the native
// launcher that points KIMI_CODE_HOME at its synchronized configuration.
func TestKimiLaunchCommand(t *testing.T) {
	var command []string
	var launchArgs []string
	home := t.TempDir()
	backend := &LocalRuntime{Home: home, Lookup: func(string) (string, error) { return "/usr/bin/kimi", nil }, Run: func(ctx context.Context, args ...string) ([]byte, error) {
		if args[0] == "ls" {
			return []byte(`{"terminals":[]}`), nil
		}
		launchArgs = append([]string{}, args...)
		for i, arg := range args {
			if arg == "--" {
				command = append([]string{}, args[i+1:]...)
			}
		}
		return json.Marshal(LocalTerminal{Address: "t1", State: "live"})
	}}
	request := LocalLaunch{ID: strings.Repeat("c", 32), Agent: "kimi", LocalDirectory: "/project", Device: "1234abcd", Arguments: []string{"--plan"}}
	terminal, err := backend.Launch(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if terminal.Labels[clipboardbridge.Label] != clipboardbridge.Version || !strings.Contains(strings.Join(launchArgs, " "), "--label "+clipboardbridge.Label+"="+clipboardbridge.Version) {
		t.Fatal("missing persisted clipboard capability", launchArgs, terminal.Labels)
	}
	joined := strings.Join(command, " ")
	bin, _ := clipboardbridge.Bin(home, request.ID)
	if !strings.Contains(joined, clipboardbridge.SessionEnv+"="+request.ID) || !strings.Contains(joined, "XDG_SESSION_TYPE=wayland") || !strings.Contains(joined, "PATH="+bin+":") {
		t.Fatal("missing private clipboard environment", joined)
	}
	for _, name := range []string{"wl-paste", "xclip"} {
		target, err := os.Readlink(filepath.Join(bin, name))
		if err != nil || target != filepath.Join(home, ".local/fennec/bin/fennec-terminal") {
			t.Fatal("missing clipboard adapter", name, err)
		}
	}
	if !strings.Contains(joined, "env KIMI_CODE_TRUST_WORKSPACE=1 ") || !strings.Contains(joined, "native-agent kimi --auto --plan") {
		t.Fatalf("kimi command %q", joined)
	}
	script, err := LaunchScriptWithArgs(strings.Repeat("d", 32), "kimi", "/tmp", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(script, "python3 - '")
	encoded, _, _ := strings.Cut(rest, "'")
	raw, _ := base64.StdEncoding.DecodeString(encoded)
	var payload struct {
		Command []string `json:"command"`
	}
	if json.Unmarshal(raw, &payload) != nil || strings.Join(payload.Command, " ") != "kimi --auto" {
		t.Fatalf("cloud launch command for kimi: %s", raw)
	}
	if !strings.Contains(script, `if request['agent']=='kimi':command=['env','KIMI_CODE_TRUST_WORKSPACE=1']+command`) {
		t.Fatal("cloud launch script does not trust the Kimi session directory")
	}
}

func TestOpenCodeLaunchVersionAndSubcommand(t *testing.T) {
	for _, version := range []string{"1.18.18", "opencode v2.3.0"} {
		t.Run(version, func(t *testing.T) {
			home := t.TempDir()
			binary := filepath.Join(home, "opencode")
			if err := os.WriteFile(binary, []byte("#!/bin/sh\nprintf '%s\\n' '"+version+"'\n"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(home, ".local/fennec"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(home, ".local/fennec/agent-mode.json"), []byte(`{"native":false}`), 0600); err != nil {
				t.Fatal(err)
			}
			var command []string
			backend := &LocalRuntime{Home: home, Lookup: func(string) (string, error) { return binary, nil }, Run: func(ctx context.Context, args ...string) ([]byte, error) {
				if args[0] == "ls" {
					return []byte(`{"terminals":[]}`), nil
				}
				for i, arg := range args {
					if arg == "--" {
						command = args[i+1:]
						break
					}
				}
				return json.Marshal(LocalTerminal{Address: "t1", State: "live"})
			}}
			_, err := backend.Launch(context.Background(), LocalLaunch{ID: "opencode-probe", Agent: "opencode", LocalDirectory: "/project", Device: "1234abcd", Arguments: []string{"run", "hello"}})
			if err != nil {
				t.Fatal(err)
			}
			got := strings.TrimPrefix(strings.Join(command, " "), "env OPENCODE_DISABLE_AUTOUPDATE=1 env FENNEC_GATEWAY_DEPENDENCY=1 ")
			if strings.Contains(version, "v2") {
				if got != binary+" run --auto --standalone hello" {
					t.Fatal(got)
				}
			} else if got != "env OPENCODE_PERMISSION={\"*\":\"allow\"} "+binary+" run hello" {
				t.Fatal(got)
			}
		})
	}
}

// Pi shows the terminal cursor at the insertion point (PI_HARDWARE_CURSOR=1)
// so the predictive echo can locate its composer, in both launch paths.
func TestPiLaunchShowsHardwareCursor(t *testing.T) {
	var command []string
	backend := &LocalRuntime{Home: t.TempDir(), Lookup: func(string) (string, error) { return "/usr/bin/pi", nil }, Run: func(ctx context.Context, args ...string) ([]byte, error) {
		if args[0] == "ls" {
			return []byte(`{"terminals":[]}`), nil
		}
		for i, arg := range args {
			if arg == "--" {
				command = append([]string{}, args[i+1:]...)
			}
		}
		return json.Marshal(LocalTerminal{Address: "t1", State: "live"})
	}}
	request := LocalLaunch{ID: strings.Repeat("e", 32), Agent: "pi", LocalDirectory: "/project", Device: "1234abcd"}
	if _, err := backend.Launch(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if joined := strings.Join(command, " "); !strings.HasPrefix(joined, "env PI_SKIP_VERSION_CHECK=1 env PI_HARDWARE_CURSOR=1 ") {
		t.Fatalf("pi command %q", joined)
	}
	script, err := LaunchScriptWithArgs(strings.Repeat("f", 32), "pi", "/tmp", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(script, `if request['agent']=='pi':command=['env','PI_HARDWARE_CURSOR=1']+command`) {
		t.Fatal("cloud launch script does not show Pi's hardware cursor")
	}
}

// Claude Code shows the terminal cursor at the insertion point
// (CLAUDE_CODE_NATIVE_CURSOR=1) in both launch paths and both agent modes, so
// predictive echo does not depend on Claude Code's remote cursor flag.
func TestClaudeLaunchShowsNativeCursor(t *testing.T) {
	for _, native := range []bool{false, true} {
		home := t.TempDir()
		if err := os.MkdirAll(filepath.Join(home, ".local/fennec"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, ".local/fennec/agent-mode.json"), []byte(fmt.Sprintf(`{"native":%v}`, native)), 0600); err != nil {
			t.Fatal(err)
		}
		var command []string
		backend := &LocalRuntime{Home: home, Lookup: func(string) (string, error) { return "/usr/bin/claude", nil }, Run: func(ctx context.Context, args ...string) ([]byte, error) {
			if args[0] == "ls" {
				return []byte(`{"terminals":[]}`), nil
			}
			for i, arg := range args {
				if arg == "--" {
					command = append([]string{}, args[i+1:]...)
				}
			}
			return json.Marshal(LocalTerminal{Address: "t1", State: "live"})
		}}
		request := LocalLaunch{ID: strings.Repeat("c", 32), Agent: "claude", LocalDirectory: "/project", Device: "1234abcd"}
		if _, err := backend.Launch(context.Background(), request); err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(command, " ")
		if !strings.Contains(joined, "env CLAUDE_CODE_NATIVE_CURSOR=1 CLAUDE_CODE_DISABLE_ALTERNATE_SCREEN=1 ") || !strings.Contains(joined, "env IS_SANDBOX=1 ") {
			t.Fatalf("native=%v claude command %q", native, joined)
		}
	}
	script, err := LaunchScriptWithArgs(strings.Repeat("f", 32), "claude", "/tmp", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(script, `if request['agent']=='claude':command=['env','CLAUDE_CODE_NATIVE_CURSOR=1','CLAUDE_CODE_DISABLE_ALTERNATE_SCREEN=1']+command`) {
		t.Fatal("cloud launch script does not show Claude Code's native cursor")
	}
}

func TestClaudeLaunchMaterializesSettingsBeforeAgentStarts(t *testing.T) {
	home := t.TempDir()
	backend := &LocalRuntime{Home: home, Lookup: func(string) (string, error) { return "/bin/echo", nil }, Run: func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "ls" {
			return []byte(`{"terminals":[]}`), nil
		}
		found := false
		for i, a := range args {
			if a == "--settings" && i+1 < len(args) {
				found = true
				raw, err := os.ReadFile(args[i+1])
				if err != nil || string(raw) != `{"env":{"PRIVATE":"test-private"}}` {
					t.Fatal("snapshot unavailable at exec", err)
				}
			}
			if strings.Contains(a, "test-private") {
				t.Fatal("private contents in argv")
			}
		}
		if !found {
			t.Fatal("missing settings argument")
		}
		return []byte(`{"address":"t1","state":"live"}`), nil
	}}
	request := LocalLaunch{ID: "calm-fox", Agent: "claude", LocalDirectory: "/project", Device: "1234abcd", Arguments: []string{"--settings", hookbridge.SettingsPlaceholder}, ClaudeSettings: []hookbridge.ClaudeSettings{{Index: 1, Data: json.RawMessage(`{"env":{"PRIVATE":"test-private"}}`)}}}
	if _, err := backend.Launch(context.Background(), request); err != nil {
		t.Fatal(err)
	}
}

func TestLaunchWithoutPairedMac(t *testing.T) {
	home := t.TempDir()
	backend := &LocalRuntime{Home: home, Lookup: func(string) (string, error) { return "/bin/pi", nil }, Run: func(ctx context.Context, args ...string) ([]byte, error) {
		if args[0] == "ls" {
			return []byte(`{"terminals":[]}`), nil
		}
		return json.Marshal(LocalTerminal{Address: "t1", State: "live"})
	}}
	request := LocalLaunch{ID: "cone-leaf", Agent: "pi", LocalDirectory: "/"}
	if _, err := backend.Launch(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	for _, device := range []string{"not-hex", "1234abcd\n"} {
		request.Device = device
		if err := request.Validate(); err == nil {
			t.Errorf("invalid device accepted: %q", device)
		}
	}
}

func TestLaunchAllowsEmptyMacDirectory(t *testing.T) {
	for _, agent := range []string{"codex", "claude", "pi", "grok"} {
		t.Run(agent, func(t *testing.T) {
			if _, err := CloudLaunchScript("cone-leaf", agent, "", "1234abcd", nil); err != nil {
				t.Fatal(err)
			}
			home := t.TempDir()
			cwd, err := prepareSessionWorkspace(home, LocalLaunch{ID: "cone-leaf", Agent: agent, Device: "1234abcd"})
			if err != nil || cwd != filepath.Join(home, ".fen", "cone-leaf") {
				t.Fatal(cwd, err)
			}
		})
	}
	for _, directory := range []string{"relative", "/project\n", "/project\r", "/project\x00"} {
		if (LocalLaunch{ID: "cone-leaf", Agent: "pi", LocalDirectory: directory, Device: "1234abcd"}).Validate() == nil {
			t.Errorf("invalid Mac directory accepted: %q", directory)
		}
	}
}

// agy never goes through Magpie, which would reverse-proxy Google's Gemini
// service: with Magpie on or off it starts on its own (the Mac's) sign-in.
func TestAgyLaunchStaysNativeWithMagpieOn(t *testing.T) {
	for _, native := range []bool{false, true} {
		home := t.TempDir()
		if err := os.MkdirAll(filepath.Join(home, ".local/fennec"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, ".local/fennec/agent-mode.json"), []byte(fmt.Sprintf(`{"native":%v}`, native)), 0600); err != nil {
			t.Fatal(err)
		}
		var command []string
		backend := &LocalRuntime{Home: home, Lookup: func(string) (string, error) { return "/usr/bin/agy", nil }, Run: func(ctx context.Context, args ...string) ([]byte, error) {
			if args[0] == "ls" {
				return []byte(`{"terminals":[]}`), nil
			}
			for i, arg := range args {
				if arg == "--" {
					command = append([]string{}, args[i+1:]...)
				}
			}
			return json.Marshal(LocalTerminal{Address: "t1", State: "live"})
		}}
		request := LocalLaunch{ID: strings.Repeat("a", 32), Agent: "agy", LocalDirectory: "/project", Device: "1234abcd"}
		if _, err := backend.Launch(context.Background(), request); err != nil {
			t.Fatal(err)
		}
		if data, _ := os.ReadFile(filepath.Join(home, ".gemini/antigravity-cli/settings.json")); !strings.Contains(string(data), filepath.Join(home, ".fen", request.ID)) {
			t.Fatalf("session folder not trusted: %s", data)
		}
		joined := strings.Join(command, " ")
		if !strings.Contains(joined, "fennec-terminal native-agent agy --dangerously-skip-permissions") || strings.Contains(joined, "magpie") || strings.Contains(joined, gateway.DependencyEnv) {
			t.Fatalf("native=%v agy command %q", native, joined)
		}
	}
}

// A Fennec session folder opens straight into Claude Code's TUI: the folder
// is trusted in the profile the launch reads, and through Magpie (which signs
// Claude in) first-run onboarding is finished too. A native account keeps its
// own onboarding state so Claude Code can still ask it to sign in. Either
// way Claude Code adds no attribution to commits or pull requests.
func TestClaudeLaunchTrustsSessionFolder(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	for _, native := range []bool{false, true} {
		home := t.TempDir()
		if err := os.MkdirAll(filepath.Join(home, ".local/fennec"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, ".local/fennec/agent-mode.json"), []byte(fmt.Sprintf(`{"native":%v}`, native)), 0600); err != nil {
			t.Fatal(err)
		}
		backend := &LocalRuntime{Home: home, Lookup: func(string) (string, error) { return "/usr/bin/claude", nil }, Run: func(ctx context.Context, args ...string) ([]byte, error) {
			if args[0] == "ls" {
				return []byte(`{"terminals":[]}`), nil
			}
			return json.Marshal(LocalTerminal{Address: "t1", State: "live"})
		}}
		request := LocalLaunch{ID: strings.Repeat("d", 32), Agent: "claude", LocalDirectory: "/project", Device: "1234abcd"}
		if _, err := backend.Launch(context.Background(), request); err != nil {
			t.Fatal(err)
		}
		profile, settingsPath := filepath.Join(home, ".claude.json"), filepath.Join(home, ".claude/settings.json")
		if native {
			profile = filepath.Join(home, ".local/fennec/native/claude/.claude.json")
			settingsPath = filepath.Join(home, ".local/fennec/native/claude/settings.json")
		}
		b, err := os.ReadFile(profile)
		if err != nil {
			t.Fatalf("native=%v: %v", native, err)
		}
		var got struct {
			Onboarded bool                      `json:"hasCompletedOnboarding"`
			Projects  map[string]map[string]any `json:"projects"`
		}
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		cwd := filepath.Join(home, ".fen", request.ID)
		if got.Projects[cwd]["hasTrustDialogAccepted"] != true || got.Onboarded == native {
			t.Fatalf("native=%v profile %s", native, b)
		}
		settings, _ := os.ReadFile(settingsPath)
		if !strings.Contains(string(settings), `"commit": ""`) || !strings.Contains(string(settings), `"pr": ""`) {
			t.Fatalf("native=%v attribution not hidden: %s", native, settings)
		}
	}
}

// FEN-99: cloud agents run inline (main screen) so Fennec scrolls their
// output natively. Codex and Grok reject a repeated --no-alt-screen, so a
// caller that already passes it does not get it twice.
func TestCloudAgentsLaunchInline(t *testing.T) {
	cases := []struct {
		agent     string
		arguments []string
		want      []string
	}{
		{"codex", nil, []string{"--no-alt-screen", "-c", "tui.animations=false"}},
		{"codex", []string{"--no-alt-screen"}, []string{"--no-alt-screen"}},
		{"codex", []string{"--no-alt-screen"}, []string{"tui.animations=false"}},
		{"grok", nil, []string{"--no-alt-screen"}},
		{"grok", []string{"--no-alt-screen"}, []string{"--no-alt-screen"}},
		{"pi", nil, []string{"--tui-mode", "regular"}},
		{"agy", nil, []string{"--settings", `{"altScreenMode":"never"}`}},
	}
	for _, c := range cases {
		home := t.TempDir()
		var command []string
		backend := &LocalRuntime{Home: home, Lookup: func(string) (string, error) { return "/usr/bin/" + c.agent, nil }, Run: func(ctx context.Context, args ...string) ([]byte, error) {
			if args[0] == "ls" {
				return []byte(`{"terminals":[]}`), nil
			}
			for i, arg := range args {
				if arg == "--" {
					command = append([]string{}, args[i+1:]...)
				}
			}
			return json.Marshal(LocalTerminal{Address: "t1", State: "live"})
		}}
		request := LocalLaunch{ID: strings.Repeat("d", 32), Agent: c.agent, LocalDirectory: "/project", Device: "1234abcd", Arguments: c.arguments}
		if _, err := backend.Launch(context.Background(), request); err != nil {
			t.Fatal(err)
		}
		joined := " " + strings.Join(command, " ") + " "
		if !strings.Contains(joined, " "+strings.Join(c.want, " ")+" ") || strings.Count(joined, " "+c.want[0]+" ") != 1 {
			t.Fatalf("%s %q: command %q", c.agent, c.arguments, command)
		}
	}
}

// FEN-862: a thread run's agent starts with its run handle and fennec-terminal
// on PATH, outermost so no agent's own wrapper drops them; kimi's clipboard
// PATH keeps the folder too.
func TestThreadRunLaunchCarriesTheRunHandle(t *testing.T) {
	for _, agent := range []string{"claude", "codex", "agy", "kimi"} {
		t.Run(agent, func(t *testing.T) {
			var command []string
			home := t.TempDir()
			backend := &LocalRuntime{Home: home, Lookup: func(string) (string, error) { return "/usr/bin/" + agent, nil }, Run: func(ctx context.Context, args ...string) ([]byte, error) {
				if args[0] == "ls" {
					return []byte(`{"terminals":[]}`), nil
				}
				for i, arg := range args {
					if arg == "--" {
						command = append([]string{}, args[i+1:]...)
					}
				}
				return json.Marshal(LocalTerminal{Address: "t1", State: "live"})
			}}
			handle := "fennec-c98514/862/" + agent + "/" + strings.Repeat("c", 32)
			request := LocalLaunch{ID: strings.Repeat("c", 32), Agent: agent, LocalDirectory: "/", Device: "1234abcd", ThreadRun: handle}
			if _, err := backend.Launch(context.Background(), request); err != nil {
				t.Fatal(err)
			}
			joined := strings.Join(command, " ")
			bin := filepath.Join(home, ".local/fennec/bin")
			i := strings.Index(joined, "env "+board.RunHandleEnv+"="+handle+" PATH=")
			if i < 0 || !strings.Contains(joined[i:], bin+":") || strings.Index(joined, agent) < i {
				t.Fatalf("no run handle ahead of the agent: %q", joined)
			}
			if agent == "kimi" {
				clip, _ := clipboardbridge.Bin(home, request.ID)
				if !strings.Contains(joined, "PATH="+clip+":") || strings.Count(joined, bin+":") < 2 {
					t.Fatalf("kimi's clipboard PATH drops fennec-terminal: %q", joined)
				}
			}
		})
	}
	// Other sessions get no handle.
	var command []string
	backend := &LocalRuntime{Home: t.TempDir(), Lookup: func(string) (string, error) { return "/usr/bin/claude", nil }, Run: func(ctx context.Context, args ...string) ([]byte, error) {
		if args[0] == "ls" {
			return []byte(`{"terminals":[]}`), nil
		}
		command = args
		return json.Marshal(LocalTerminal{Address: "t1", State: "live"})
	}}
	if _, err := backend.Launch(context.Background(), LocalLaunch{ID: strings.Repeat("d", 32), Agent: "claude", LocalDirectory: "/", Device: "1234abcd"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(command, " "), board.RunHandleEnv) {
		t.Fatal("a session outside a thread got a run handle")
	}
}
