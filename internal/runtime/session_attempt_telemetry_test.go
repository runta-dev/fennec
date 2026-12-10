package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fennec/internal/telemetry/telemetrytest"
)

// TestSessionAttemptTelemetry: a session opened by Get started's Open in
// Terminal carries the click's attempt ID as a label, and its started,
// created and exited events send it as run_id, with the exit's reason,
// exit code and lifetime beside it (FEN-1316). Anything that is not a
// lower-case random UUID is dropped before it becomes a label.
func TestSessionAttemptTelemetry(t *testing.T) {
	const attempt = "3f2b8c1e-5a7d-4e9f-8b1c-2d3e4f5a6b7c"
	if got := launchLabels(LocalLaunch{ID: "calm-river", Agent: "claude", Labels: map[string]string{AttemptLabel: attempt}})[AttemptLabel]; got != attempt {
		t.Fatalf("attempt label = %q", got)
	}
	for _, bad := range []string{"not-an-id", "3F2B8C1E-5A7D-4E9F-8B1C-2D3E4F5A6B7C", "3f2b8c1e-5a7d-1e9f-8b1c-2d3e4f5a6b7c", attempt + " "} {
		if got, ok := launchLabels(LocalLaunch{ID: "calm-river", Agent: "claude", Labels: map[string]string{AttemptLabel: bad}})[AttemptLabel]; ok {
			t.Fatalf("kept attempt label %q", got)
		}
	}

	r := telemetrytest.Start(t)
	home := t.TempDir()
	root := filepath.Join(home, ".local/fennec/launches")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	mark := time.Now().Add(-time.Minute)
	raw, _ := json.Marshal(LocalLaunch{ID: "calm-river", Agent: "claude", Labels: map[string]string{AttemptLabel: attempt}})
	path := filepath.Join(root, "calm-river.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mark.Add(time.Second), mark.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	reportSessionLaunches(home, mark)

	created, finished := mark.Add(time.Second).UnixMilli(), mark.Add(22*time.Second).UnixMilli()
	listing, _ := json.Marshal(map[string]any{"terminals": []any{map[string]any{
		"reason": "exited", "exit_code": 0, "created_ms": created, "finished_ms": finished, "state": "finished",
		"labels": map[string]string{"fennec.session": "calm-river", "fennec.agent": "claude", AttemptLabel: attempt},
	}}})
	reportCreatedSessions(listing, mark)
	reportSessionExits(listing, mark)

	seen := map[string]map[string]any{}
	for _, e := range r.Take() {
		if e["run_id"] != attempt {
			t.Fatalf("%v run_id = %v", e["event"], e["run_id"])
		}
		seen[e["event"].(string)] = e
	}
	if len(seen) != 3 || seen["cloud_session_started"]["step"] != "interactive" || seen["agent_session_created"]["agent"] != "claude" {
		t.Fatalf("events = %v", seen)
	}
	exit := seen["cloud_session_exited"]
	if exit["op"] != "exited" || exit["exit_code"] != float64(0) || exit["duration_ms"] != float64(21000) || exit["method"] != "claude" {
		t.Fatalf("exit = %v", exit)
	}
}
