package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fennec/internal/cloudtarget"
	"fennec/internal/control"
	"fennec/internal/telemetry/telemetrytest"
)

// TestAgentLocationTelemetry: a run-location switch is agent_location with
// its direction, never the agent's name (FEN-1115).
func TestAgentLocationTelemetry(t *testing.T) {
	r := telemetrytest.Start(t)
	recordAgentLocation(json.RawMessage(`{"agent":"claude","enabled":true}`), time.Now(), nil)
	recordAgentLocation(json.RawMessage(`{"agent":"codex","enabled":false}`), time.Now(), &control.Fault{Code: "not_ready", Message: "Prepare the shared runtime first"})
	recordAgentLocation(json.RawMessage(`{"agent":"claude"}`), time.Now(), errors.New("invalid"))
	events := r.Take()
	if len(events) != 2 {
		t.Fatalf("events = %v", events)
	}
	if e := events[0]; e["op"] != "agent_location" || e["step"] != "cloud" || e["outcome"] != "ok" {
		t.Fatalf("to cloud = %v", e)
	}
	if e := events[1]; e["step"] != "local" || e["outcome"] == "ok" {
		t.Fatalf("failed switch = %v", e)
	}
	// FEN-1319: the fault's code decides the kind and is sent as a fixed word.
	if e := events[1]; e["error"] != "unavailable" || e["rpc_code"] != "not_ready" {
		t.Fatalf("failed switch code = %v", e)
	}
	recordAgentLocation(json.RawMessage(`{"agent":"pi","enabled":true}`), time.Now(), &control.Fault{Code: "credentials_required", Message: "Sign in to the agent first"})
	recordAgentLocation(json.RawMessage(`{"agent":"codex","enabled":true}`), time.Now(), &control.Fault{Code: "model_unavailable", Message: "Sign-in imported, but the cloud computer has not listed its models yet. Try again in a minute"})
	coded := r.Take()
	if len(coded) != 2 || coded[0]["error"] != "auth" || coded[0]["rpc_code"] != "credentials_required" || coded[1]["error"] != "model" || coded[1]["rpc_code"] != "model_unavailable" {
		t.Fatalf("coded failures = %v", coded)
	}
	if raw, _ := json.Marshal(coded); strings.Contains(string(raw), "Sign") || strings.Contains(string(raw), `"pi"`) {
		t.Fatalf("message or agent sent: %s", raw)
	}
	for _, e := range events {
		if raw, _ := json.Marshal(e); strings.Contains(string(raw), "claude") || strings.Contains(string(raw), "codex") {
			t.Fatalf("agent name sent: %s", raw)
		}
	}
}

func TestAgentLocationSnapshotUsesSavedSelection(t *testing.T) {
	t.Setenv("FENNEC_RUNTA_ENV", "prod")
	for _, scenario := range []struct {
		name, user, takeover, desktop, otherDesktop, legacyDesktop, want string
		known                                                            bool
	}{
		{name: "new installation", user: "user-a", want: "local", known: true},
		{name: "restored cloud", user: "user-a", takeover: `{"runtime_id":"saved","agents":["claude"]}`, want: "cloud", known: true},
		{name: "local", user: "user-a", takeover: `{"agents":[]}`, want: "local", known: true},
		{name: "unknown agent", user: "user-a", takeover: `{"agents":["unknown"]}`, want: "local", known: true},
		{name: "desktop cloud", user: "user-a", desktop: `{"enabled":true,"token":"never sent"}`, want: "cloud", known: true},
		{name: "desktop local", user: "user-a", desktop: `{"enabled":false}`, want: "local", known: true},
		{name: "ignores other account and legacy", user: "user-a", otherDesktop: `{"enabled":true}`, legacyDesktop: `{"enabled":true}`, want: "local", known: true},
		{name: "unbound account", user: "", otherDesktop: `{"enabled":true}`, legacyDesktop: `{"enabled":true}`},
		{name: "damaged preferences", user: "user-a", takeover: `broken`},
		{name: "damaged desktop", user: "user-a", desktop: `broken`},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			home := t.TempDir()
			files := map[string]string{
				cloudtarget.TakeoverPreferencesPath(home):          scenario.takeover,
				chatgptStatePath(home, "user-a"):                   scenario.desktop,
				chatgptStatePath(home, "user-b"):                   scenario.otherDesktop,
				filepath.Join(home, ".config/fennec/chatgpt.json"): scenario.legacyDesktop,
			}
			for path, data := range files {
				if data == "" {
					continue
				}
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			location, known := agentLocationSnapshot(home, scenario.user)
			if location != scenario.want || known != scenario.known {
				t.Fatalf("snapshot = %q, %v; want %q, %v", location, known, scenario.want, scenario.known)
			}
		})
	}
}
