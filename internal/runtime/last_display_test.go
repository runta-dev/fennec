package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// With a recorded viewer theme, a launch goes through terminal.run with it as
// "display", so the agent's startup color queries get the user's colors
// instead of herdr's dark defaults; the command and terminal are the same as
// the CLI launch (FEN-33).
func TestLaunchPassesTheLastViewerColors(t *testing.T) {
	launch := func(home string) (cli []string, api map[string]any) {
		backend := &LocalRuntime{Home: home, Lookup: func(string) (string, error) { return "/usr/bin/pi", nil },
			Run: func(ctx context.Context, args ...string) ([]byte, error) {
				if args[0] == "ls" {
					return []byte(`{"terminals":[]}`), nil
				}
				for i, arg := range args {
					if arg == "--" {
						cli = append([]string{}, args[i+1:]...)
					}
				}
				return json.Marshal(LocalTerminal{Address: "t1", State: "live"})
			},
			Query: func(ctx context.Context, method string, params any) (json.RawMessage, error) {
				if method != "terminal.run" {
					t.Fatalf("unexpected %s", method)
				}
				data, _ := json.Marshal(params)
				json.Unmarshal(data, &api)
				return json.RawMessage(`{"address":"t2","state":"live"}`), nil
			}}
		request := LocalLaunch{ID: strings.Repeat("e", 32), Agent: "pi", LocalDirectory: "/project", Device: "1234abcd"}
		terminal, err := backend.Launch(context.Background(), request)
		if err != nil {
			t.Fatal(err)
		}
		if (api != nil) != (terminal.Address == "t2") {
			t.Fatalf("terminal %v does not come from the launch that ran", terminal)
		}
		return cli, api
	}
	plain := t.TempDir()
	cli, api := launch(plain)
	if api != nil || len(cli) == 0 {
		t.Fatalf("no recorded colors: the CLI launch stays (api %v)", api)
	}
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".local/fennec"), 0700)
	os.WriteFile(LastDisplayFile(home), []byte(`{"foreground":"#25272c","background":"#ffffff","cursor":"#25272c","cell_width":17}`), 0600)
	cli2, api := launch(home)
	if cli2 != nil {
		t.Fatal("the CLI launch must not run as well")
	}
	if !reflect.DeepEqual(api["display"], map[string]any{"fg": "#25272c", "bg": "#ffffff", "cursor": "#25272c"}) {
		t.Fatalf("display %v", api["display"])
	}
	if api["no_parent"] != true || api["outlive_parent"] != true || api["wait"] != nil {
		t.Fatalf("terminal options %v", api)
	}
	labels, _ := api["labels"].(map[string]any)
	if labels["fennec.session"] != strings.Repeat("e", 32) || labels["fennec.agent"] != "pi" {
		t.Fatalf("labels %v", labels)
	}
	argv, _ := json.Marshal(api["argv"])
	want, _ := json.Marshal(cli)
	if strings.ReplaceAll(string(argv), home, "~") != strings.ReplaceAll(string(want), plain, "~") {
		t.Fatalf("argv %s, CLI launch ran %s", argv, want)
	}
}
