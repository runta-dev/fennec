package runtime

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestCaptureTerminalEnvForAppleTerminalClearsColorterm(t *testing.T) {
	src := map[string]string{
		"TERM":                  "xterm-256color",
		"TERM_PROGRAM":          "Apple_Terminal",
		"TERM_PROGRAM_VERSION":  "470.2",
		"__CFBundleIdentifier":  "com.apple.Terminal",
		"SECRET_TOKEN":          "must-not-forward",
		"GHOSTTY_RESOURCES_DIR": "/Applications/Ghostty.app",
	}
	got := CaptureTerminalEnv(func(k string) (string, bool) {
		v, ok := src[k]
		return v, ok
	})
	want := map[string]string{
		"TERM":                 "xterm-256color",
		"TERM_PROGRAM":         "Apple_Terminal",
		"TERM_PROGRAM_VERSION": "470.2",
		"COLORTERM":            "",
		"__CFBundleIdentifier": "com.apple.Terminal",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestCaptureTerminalEnvForGhosttyAndKittyAndITerm(t *testing.T) {
	src := map[string]string{
		"TERM":                 "xterm-ghostty",
		"TERM_PROGRAM":         "ghostty",
		"TERM_PROGRAM_VERSION": "1.1.3",
		"COLORTERM":            "truecolor",
		"KITTY_WINDOW_ID":      "1",
		"ITERM_SESSION_ID":     "w0t0p0:abc",
		"LC_TERMINAL":          "iTerm2",
		"WEZTERM_PANE":         "0",
		"VSCODE_INJECTION":     "1",
	}
	got := CaptureTerminalEnv(func(k string) (string, bool) {
		v, ok := src[k]
		return v, ok
	})
	if !reflect.DeepEqual(got, src) {
		t.Fatalf("got %#v, want %#v", got, src)
	}
}

func TestValidateTerminalEnvRejectsUnknownAndMalformed(t *testing.T) {
	if err := ValidateTerminalEnv(map[string]string{"TERM_PROGRAM": "Apple_Terminal", "COLORTERM": ""}); err != nil {
		t.Fatalf("valid env rejected: %v", err)
	}
	for _, bad := range []map[string]string{
		{"LD_PRELOAD": "/tmp/x.so"},
		{"TERM": "xterm;rm -rf /"},
		{"TERM_PROGRAM": "bad\nvalue"},
		{"TERM_PROGRAM": strings.Repeat("a", maxTerminalEnvValue+1)},
	} {
		if err := ValidateTerminalEnv(bad); err == nil {
			t.Fatalf("expected error for %#v", bad)
		}
	}
}

func TestResolveCloudTerminalEnvFallsBackMissingTerminfo(t *testing.T) {
	env := map[string]string{
		"TERM":         "xterm-ghostty",
		"TERM_PROGRAM": "ghostty",
		"COLORTERM":    "truecolor",
	}
	got := resolveCloudTerminalEnv(env, func(name string) bool { return name == "xterm-256color" })
	if got["TERM"] != "xterm-256color" || got["TERM_PROGRAM"] != "ghostty" || got["COLORTERM"] != "truecolor" {
		t.Fatalf("got %#v", got)
	}
}

func TestMergeTerminalEnvReplacesExistingKeys(t *testing.T) {
	base := []string{"PATH=/usr/bin", "TERM=dumb", "COLORTERM=truecolor", "HOME=/root"}
	got := MergeTerminalEnv(base, map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "Apple_Terminal", "COLORTERM": ""})
	want := []string{"PATH=/usr/bin", "HOME=/root", "COLORTERM=", "TERM=xterm-256color", "TERM_PROGRAM=Apple_Terminal"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestLaunchForwardsTerminalEnvToHerdr(t *testing.T) {
	var api map[string]any
	backend := &LocalRuntime{
		Home:   t.TempDir(),
		Lookup: func(string) (string, error) { return "/usr/bin/claude", nil },
		Run: func(ctx context.Context, args ...string) ([]byte, error) {
			if args[0] == "ls" {
				return []byte(`{"terminals":[]}`), nil
			}
			t.Fatalf("expected terminal.run via Query, got CLI args %v", args)
			return nil, nil
		},
		Query: func(ctx context.Context, method string, params any) (json.RawMessage, error) {
			if method != "terminal.run" {
				t.Fatalf("unexpected method %s", method)
			}
			data, _ := json.Marshal(params)
			json.Unmarshal(data, &api)
			return json.RawMessage(`{"address":"t9","state":"live"}`), nil
		},
	}
	request := LocalLaunch{
		ID:             strings.Repeat("f", 32),
		Agent:          "claude",
		LocalDirectory: "/project",
		Device:         "1234abcd",
		TerminalEnv: map[string]string{
			"TERM":                 "xterm-256color",
			"TERM_PROGRAM":         "Apple_Terminal",
			"TERM_PROGRAM_VERSION": "470.2",
			"COLORTERM":            "",
		},
	}
	terminal, err := backend.Launch(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if terminal.Address != "t9" {
		t.Fatalf("unexpected address %q", terminal.Address)
	}
	env, _ := api["env"].(map[string]any)
	if env["TERM_PROGRAM"] != "Apple_Terminal" || env["TERM_PROGRAM_VERSION"] != "470.2" || env["COLORTERM"] != "" || env["TERM"] != "xterm-256color" {
		t.Fatalf("unexpected herdr env: %#v", env)
	}
}
