package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestResumeLaunchUsesExistingConversationAndSharedLauncher(t *testing.T) {
	home := t.TempDir()
	oldID, newID := strings.Repeat("a", 32), strings.Repeat("b", 32)
	previous := LocalLaunch{ID: oldID, Agent: "claude", Device: "1234abcd", LocalDirectory: "/"}
	root := filepath.Join(home, ".local/fennec/launches")
	os.MkdirAll(root, 0700)
	data, _ := json.Marshal(previous)
	os.WriteFile(filepath.Join(root, oldID+".json"), data, 0600)
	cwd := filepath.Join(home, ".fen", oldID)
	agentHome := cloudAgentHome(home, "claude")
	transcript := `{"type":"user","uuid":"u1","cwd":"` + cwd + `","message":"original question"}` + "\n"
	writeFixture(t, filepath.Join(agentHome, "projects", ClaudeProjectDirectory(cwd), conversationA+".jsonl"), transcript, time.Now().Add(-time.Hour))
	writeFixture(t, filepath.Join(agentHome, "projects", ClaudeProjectDirectory("/unrelated"), conversationB+".jsonl"), `{"cwd":"/unrelated"}`+"\n", time.Now())
	var command []string
	backend := &LocalRuntime{Home: home, Lookup: func(string) (string, error) { return "/bin/echo", nil }, Run: func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "ls" {
			return []byte(`{"terminals":[]}`), nil
		}
		command = args
		return json.Marshal(LocalTerminal{Address: "t2", State: "live"})
	}}
	_, err := backend.Launch(context.Background(), LocalLaunch{ID: newID, ResumeFrom: oldID, Agent: "claude", Device: "1234abcd", LocalDirectory: "/"})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(command, " ")
	if !strings.Contains(joined, "--resume "+conversationA) || strings.Contains(joined, conversationB) {
		t.Fatal("resumed an unrelated conversation", command)
	}
	if !strings.Contains(joined, "--cwd "+cwd) {
		t.Fatal("lost original workspace", command)
	}
}
func TestResumeWithoutMatchingHistoryDoesNotLaunchBlankConversation(t *testing.T) {
	home := t.TempDir()
	oldID := strings.Repeat("a", 32)
	root := filepath.Join(home, ".local/fennec/launches")
	os.MkdirAll(root, 0700)
	data, _ := json.Marshal(LocalLaunch{ID: oldID, Agent: "claude", Device: "1234abcd"})
	os.WriteFile(filepath.Join(root, oldID+".json"), data, 0600)
	backend := &LocalRuntime{Home: home, Lookup: func(string) (string, error) { return "/bin/echo", nil }, Run: func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] != "ls" {
			t.Fatal("started blank agent")
		}
		return []byte(`{"terminals":[]}`), nil
	}}
	if _, err := backend.Launch(context.Background(), LocalLaunch{ID: strings.Repeat("b", 32), ResumeFrom: oldID, Agent: "claude", Device: "1234abcd"}); err == nil {
		t.Fatal("missing history accepted")
	}
}

// Routing.Device is not a stable resume identity: a follow-up must keep the
// original launch Device even when the board route has flipped to another peer.
func TestResumeKeepsOriginalDeviceWhenRoutingDeviceChanged(t *testing.T) {
	for _, agent := range []string{"codex", "claude"} {
		t.Run(agent, func(t *testing.T) {
			home := t.TempDir()
			oldID, newID := strings.Repeat("a", 32), strings.Repeat("b", 32)
			storedDevice, routingDevice := "aaaaaaaa", "bbbbbbbb"
			previous := LocalLaunch{ID: oldID, Agent: agent, Device: storedDevice, LocalDirectory: "/"}
			root := filepath.Join(home, ".local/fennec/launches")
			os.MkdirAll(root, 0700)
			data, _ := json.Marshal(previous)
			os.WriteFile(filepath.Join(root, oldID+".json"), data, 0600)
			cwd := filepath.Join(home, ".fen", oldID)
			agentHome := cloudAgentHome(home, agent)
			switch agent {
			case "claude":
				transcript := `{"type":"user","uuid":"u1","cwd":"` + cwd + `","message":"original question"}` + "\n"
				writeFixture(t, filepath.Join(agentHome, "projects", ClaudeProjectDirectory(cwd), conversationA+".jsonl"), transcript, time.Now().Add(-time.Hour))
			case "codex":
				rollout := `{"type":"session_meta","payload":{"id":"` + conversationA + `","cwd":"` + cwd + `"}}` + "\n" +
					`{"timestamp":"2026-11-14T10:00:05.123Z","type":"turn_context","payload":{"cwd":"` + cwd + `"}}` + "\n"
				writeFixture(t, filepath.Join(agentHome, "sessions/2026/11/14/rollout-2026-11-14T10-00-00-"+conversationA+".jsonl"), rollout, time.Now().Add(-time.Hour))
			}
			var command []string
			backend := &LocalRuntime{Home: home, Lookup: func(string) (string, error) { return "/bin/echo", nil }, Run: func(_ context.Context, args ...string) ([]byte, error) {
				if args[0] == "ls" {
					return []byte(`{"terminals":[]}`), nil
				}
				command = args
				return json.Marshal(LocalTerminal{Address: "t2", State: "live"})
			}}
			if _, err := backend.Launch(context.Background(), LocalLaunch{ID: newID, ResumeFrom: oldID, Agent: agent, Device: routingDevice, LocalDirectory: "/"}); err != nil {
				t.Fatal(err)
			}
			joined := strings.Join(command, " ")
			if !strings.Contains(joined, "--cwd "+cwd) {
				t.Fatal("lost original workspace", command)
			}
			switch agent {
			case "claude":
				if !strings.Contains(joined, "--resume "+conversationA) {
					t.Fatal("did not resume conversation", command)
				}
			case "codex":
				if !strings.Contains(joined, "resume "+conversationA) {
					t.Fatal("did not resume conversation", command)
				}
			}
			data, err := os.ReadFile(filepath.Join(root, newID+".json"))
			if err != nil {
				t.Fatal(err)
			}
			var stored LocalLaunch
			if err := json.Unmarshal(data, &stored); err != nil {
				t.Fatal(err)
			}
			if stored.Device != storedDevice {
				t.Fatalf("device=%q, want original %q", stored.Device, storedDevice)
			}
			if stored.ResumeFrom != oldID || stored.Agent != agent {
				t.Fatalf("launch record %+v", stored)
			}
		})
	}
}

func TestResumeRejectsDifferentAgent(t *testing.T) {
	home := t.TempDir()
	oldID, newID := strings.Repeat("a", 32), strings.Repeat("b", 32)
	root := filepath.Join(home, ".local/fennec/launches")
	os.MkdirAll(root, 0700)
	data, _ := json.Marshal(LocalLaunch{ID: oldID, Agent: "claude", Device: "aaaaaaaa", LocalDirectory: "/"})
	os.WriteFile(filepath.Join(root, oldID+".json"), data, 0600)
	backend := &LocalRuntime{Home: home, Lookup: func(string) (string, error) { return "/bin/echo", nil }, Run: func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] != "ls" {
			t.Fatal("launched despite agent mismatch")
		}
		return []byte(`{"terminals":[]}`), nil
	}}
	_, err := backend.Launch(context.Background(), LocalLaunch{ID: newID, ResumeFrom: oldID, Agent: "codex", Device: "bbbbbbbb", LocalDirectory: "/"})
	if err == nil {
		t.Fatal("accepted a different agent")
	}
	if !strings.Contains(err.Error(), "does not match this agent") {
		t.Fatalf("error=%v", err)
	}
	if strings.Contains(err.Error(), "and device") {
		t.Fatalf("device should not be part of the mismatch: %v", err)
	}
}

func TestResumeRejectsInvalidLaunchRecordDistinctly(t *testing.T) {
	home := t.TempDir()
	oldID, newID := strings.Repeat("a", 32), strings.Repeat("b", 32)
	root := filepath.Join(home, ".local/fennec/launches")
	os.MkdirAll(root, 0700)
	os.WriteFile(filepath.Join(root, oldID+".json"), []byte(`{"id":`), 0600)
	backend := &LocalRuntime{Home: home, Lookup: func(string) (string, error) { return "/bin/echo", nil }, Run: func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] != "ls" {
			t.Fatal("launched despite invalid launch record")
		}
		return []byte(`{"terminals":[]}`), nil
	}}
	_, err := backend.Launch(context.Background(), LocalLaunch{ID: newID, ResumeFrom: oldID, Agent: "claude", Device: "aaaaaaaa", LocalDirectory: "/"})
	if err == nil {
		t.Fatal("accepted invalid launch JSON")
	}
	if !strings.Contains(err.Error(), "launch record is invalid") {
		t.Fatalf("error=%v", err)
	}
	if strings.Contains(err.Error(), "does not match this agent") {
		t.Fatalf("decode failure reported as agent mismatch: %v", err)
	}
}
