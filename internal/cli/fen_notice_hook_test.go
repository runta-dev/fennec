package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fennec/internal/launcher"
	"fennec/internal/noticehook"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNoticeHookCheck(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(launcher.DispatchedEnv, "")
	t.Setenv(launcher.RelayEnv, "")
	takeover := filepath.Join(home, ".config/fennec/takeover.json")
	if err := launcher.PublishEnabled(takeover, noticehook.SupportedAgents()); err != nil {
		t.Fatal(err)
	}
	for _, agent := range noticehook.SupportedAgents() {
		var out bytes.Buffer
		if err := fenCommand([]string{"notice-hook", "check", agent}, &out); err != nil {
			t.Fatalf("%s: %v", agent, err)
		}
		want := noticehook.NoticeText(agent)
		switch agent {
		case "claude", "codex":
			var got map[string]string
			if err := json.Unmarshal(out.Bytes(), &got); err != nil || got["systemMessage"] != want {
				t.Fatalf("%s: got %q (err=%v)", agent, out.String(), err)
			}
		case "agy":
			if !json.Valid(out.Bytes()) || !strings.Contains(out.String(), `"injectSteps"`) || !strings.Contains(out.String(), want) {
				t.Fatalf("agy: got %q", out.String())
			}
		case "pi":
			if strings.TrimSpace(out.String()) != want {
				t.Fatalf("pi: got %q, want %q", out.String(), want)
			}
		}
	}
	cases := []struct {
		name string
		prep func(*testing.T)
	}{
		{"dispatched", func(t *testing.T) { t.Setenv(launcher.DispatchedEnv, "1") }},
		{"relay", func(t *testing.T) { t.Setenv(launcher.RelayEnv, "1") }},
		{"this_mac", func(t *testing.T) { _ = launcher.PublishEnabled(takeover, []string{"codex"}) }},
		{"unreadable", func(t *testing.T) { _ = os.WriteFile(takeover, []byte("{bad"), 0600) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.prep(t)
			var out bytes.Buffer
			if err := fenCommand([]string{"notice-hook", "check", "claude"}, &out); err != nil || out.Len() != 0 {
				t.Fatalf("%s: err=%v out=%q", tc.name, err, out.String())
			}
		})
	}
}

func TestNoticeHookOnNonTerminalWithoutYes(t *testing.T) {
	home := t.TempDir()
	var out bytes.Buffer
	if err := runNoticeHook([]string{"on", "claude"}, home, "/Applications/Fennec.app/Contents/MacOS/fen", strings.NewReader(""), &out, false, os.Getenv); err == nil {
		t.Fatal("expected refusal without --yes on non-terminal")
	}
	for _, p := range []string{noticehook.TargetPath(home, "claude"), noticehook.RecordPath(home)} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s written despite refusal: %v", p, err)
		}
	}
}

func TestRemovalCleanupRemovesNoticeHooks(t *testing.T) {
	home := t.TempDir()
	claudePath, origClaude := noticehook.TargetPath(home, "claude"), "{\"theme\":\"dark\"}\n"
	if err := os.MkdirAll(filepath.Dir(claudePath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claudePath, []byte(origClaude), 0644); err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{"claude", "pi"} {
		if err := noticehook.Enable(home, agent, "/Applications/Fennec.app/Contents/MacOS/fen"); err != nil {
			t.Fatalf("Enable %s: %v", agent, err)
		}
	}
	performRemovalCleanup(context.Background(), home, filepath.Join(home, ".Trash/Fennec.app"), nil, false, nil)
	if got, err := os.ReadFile(claudePath); err != nil || string(got) != origClaude {
		t.Fatalf("claude=%q (err=%v), want %q", got, err, origClaude)
	}
	for _, gone := range []string{noticehook.TargetPath(home, "pi"), noticehook.RecordPath(home)} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("%s still present after cleanup: %v", gone, err)
		}
	}
}
