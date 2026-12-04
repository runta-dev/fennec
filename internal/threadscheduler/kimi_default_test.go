package threadscheduler

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"fennec/internal/board"
	cloudruntime "fennec/internal/runtime"
	"fennec/internal/setup"
)

func TestKimiThreadPinsSelectedDefaultAndRecordsLaunchModel(t *testing.T) {
	for _, native := range []bool{false, true} {
		name := "magpie"
		if native {
			name = "native"
		}
		t.Run(name, func(t *testing.T) {
			home := magpieKimiHome(t)
			model := "magpie/kimi-code/k3.1-pro"
			if native {
				if err := os.WriteFile(filepath.Join(home, ".local/fennec/agent-mode.json"), []byte(`{"native":true}`), 0600); err != nil {
					t.Fatal(err)
				}
				model = "kimi-code/k3.1-pro"
				config := "default_model = 'kimi-code/old'\n[models.'kimi-code/k3.1-pro']\nmodel = 'k3.1-pro'\nprovider = 'managed:kimi-code'\n"
				if err := os.WriteFile(filepath.Join(home, ".local/fennec/native/kimi/config.toml"), []byte(config), 0600); err != nil {
					t.Fatal(err)
				}
				_, err := setup.SetNativeModel(t.Context(), home, setup.NativeModelSelection{Agent: "kimi", Model: model})
				if err != nil {
					t.Fatal(err)
				}
			} else {
				path := filepath.Join(home, ".kimi-code/config.toml")
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(strings.Replace(string(data), "default_model = 'magpie/group/never-stuck'", "default_model = '"+model+"'", 1)), 0600); err != nil {
					t.Fatal(err)
				}
			}
			store := board.Store{Home: home, Role: "cloud"}
			if err := store.SetRouting(board.Routing{Device: "1234abcd"}); err != nil {
				t.Fatal(err)
			}
			project, err := store.CreateProject(board.Project{Name: "Kimi selection", Agents: []string{"kimi"}})
			if err != nil {
				t.Fatal(err)
			}
			request, err := store.CreateRequestWith(project.ID, "me", "Default model", "Reply", nil, board.Choice{Agent: "kimi"})
			if err != nil {
				t.Fatal(err)
			}
			var command []string
			backend := &cloudruntime.LocalRuntime{Home: home, Lookup: func(string) (string, error) { return "/bin/echo", nil }, Run: func(_ context.Context, args ...string) ([]byte, error) {
				if args[0] == "ls" {
					return []byte(`{"terminals":[]}`), nil
				}
				command = slices.Clone(args)
				return json.Marshal(cloudruntime.LocalTerminal{Address: "t765", State: "live"})
			}, Query: func(_ context.Context, method string, _ any) (json.RawMessage, error) {
				if method == "terminal.list" {
					return json.RawMessage(`{"terminals":[]}`), nil
				}
				return json.RawMessage(`{}`), nil
			}}
			if _, err := ThreadSession(t.Context(), backend, store, project.ID, request.Number); err != nil {
				t.Fatal(err)
			}
			index := slices.Index(command, "--model")
			if index < 0 || index+1 >= len(command) || command[index+1] != model {
				t.Fatalf("launch does not pin %q: %q", model, command)
			}
			updated, err := store.Request(project.ID, request.Number)
			if err != nil || updated.Runs[len(updated.Runs)-1].Model != model {
				t.Fatalf("thread model differs from launch: %+v, %v", updated.Runs, err)
			}
		})
	}
}
