package runtime

import (
	"context"
	"encoding/json"
	"fennec/internal/setup"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestGrokLaunchUsesSyncedAccountWithoutGateway(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GROK_HOME", "")
	if err := setup.ConfigureAgentMode(home, false); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, ".local/fennec/native/grok")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "auth.json"), []byte(`{"xai::api_key":{"key":"fixture","auth_mode":"api_key"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	var command []string
	backend := &LocalRuntime{Home: home, Lookup: func(string) (string, error) { return "/bin/grok", nil }, Run: func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "ls" {
			return []byte(`{"terminals":[]}`), nil
		}
		for index, arg := range args {
			if arg == "--" {
				command = args[index+1:]
				break
			}
		}
		return json.Marshal(LocalTerminal{Address: "t1", State: "live"})
	}}
	_, err := backend.Launch(context.Background(), LocalLaunch{ID: "vendor-launch", Agent: "grok", Device: "1234abcd", Arguments: []string{"--trust"}})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(command, " ")
	if !strings.Contains(joined, "native-agent grok") || strings.Contains(joined, "FENNEC_GATEWAY_DEPENDENCY") || strings.Count(joined, "--trust") != 1 {
		t.Fatal(command)
	}
}

func TestVendorLaunchRespectsMagpieSupport(t *testing.T) {
	for _, id := range []string{"cursor", "grok"} {
		t.Run(id, func(t *testing.T) {
			home := t.TempDir()
			if err := setup.ConfigureAgentMode(home, false); err != nil {
				t.Fatal(err)
			}
			var command []string
			backend := &LocalRuntime{Home: home, Lookup: func(name string) (string, error) {
				want := id
				if id == "cursor" {
					want = "cursor-agent"
				}
				if name != want {
					t.Fatalf("looked up %s instead of %s", name, want)
				}
				return "/bin/" + name, nil
			}, Run: func(_ context.Context, args ...string) ([]byte, error) {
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
			request := LocalLaunch{ID: "vendor-launch", Agent: id, LocalDirectory: "/project", Device: "1234abcd", Arguments: []string{"--model", "native-model"}}
			if _, err := backend.Launch(context.Background(), request); err != nil {
				t.Fatal(err)
			}
			if len(command) < 6 || command[0] != "env" || command[1] != "FENNEC_SESSION_DIR="+filepath.Join(home, ".fen", request.ID) || command[2] != "FENNEC_MAC_DEVICE="+request.Device {
				t.Fatalf("missing device for build dispatch: %v", command)
			}
			command = command[3:]
			if id == "cursor" && (command[0] != filepath.Join(home, ".local/fennec/bin/fennec-terminal") || command[1] != "native-agent" || command[2] != id) {
				t.Fatal(command)
			}
			if id == "grok" && (len(command) < 5 || strings.Join(command[:5], " ") != "env GROK_DISABLE_AUTOUPDATER=1 env FENNEC_GATEWAY_DEPENDENCY=1 /bin/grok") {
				t.Fatal("Grok did not use its Magpie configuration", command)
			}
			if !strings.HasSuffix(strings.Join(command, " "), "--model native-model") {
				t.Fatal("lost user model", command)
			}
			if id == "grok" && !slices.Contains(command, "--trust") {
				t.Fatal("Grok must trust the session directory", command)
			}
			if _, err := CloudLaunchScript(request.ID, id, request.LocalDirectory, request.Device, request.Arguments); err != nil {
				t.Fatal(err)
			}
		})
	}
}
