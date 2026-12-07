package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"fennec/internal/telemetry/telemetrytest"
)

// TestSessionTelemetryReportsNewAgentLaunches: each launch record written
// after the mark is one cloud_session_started with its kind and nothing
// else; shells and older records are not reported (FEN-1115).
func TestSessionTelemetryReportsNewAgentLaunches(t *testing.T) {
	r := telemetrytest.Start(t)
	home := t.TempDir()
	root := filepath.Join(home, ".local/fennec/launches")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(id string, launch LocalLaunch, at time.Time) {
		launch.ID = id
		raw, _ := json.Marshal(launch)
		path := filepath.Join(root, id+".json")
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	mark := time.Now().Add(-time.Minute)
	write("old-launch", LocalLaunch{Agent: "claude", LocalDirectory: "/secret/old"}, mark.Add(-time.Minute))
	write("person-launch", LocalLaunch{Agent: "claude", LocalDirectory: "/secret/project", Prompt: "secret prompt"}, mark.Add(time.Second))
	write("codex-launch", LocalLaunch{Agent: "codex", Background: true}, mark.Add(2*time.Second))
	write("thread-launch", LocalLaunch{Agent: "codex", ThreadRun: "run"}, mark.Add(3*time.Second))
	write("shell-launch", LocalLaunch{Agent: ShellAgent}, mark.Add(4*time.Second))
	next := reportSessionLaunches(home, mark)
	if !next.After(mark.Add(3 * time.Second)) {
		t.Fatalf("mark = %v", next)
	}
	steps := map[string]int{}
	for _, e := range r.Take() {
		if e["event"] != "cloud_session_started" {
			t.Fatalf("unexpected event %v", e)
		}
		for key := range e {
			switch key {
			case "event", "schema", "client", "env", "version", "channel", "os", "arch", "install_id", "session_id", "occurred_at_ms", "instrumentation", "step":
			default:
				t.Fatalf("cloud_session_started carries %s", key)
			}
		}
		steps[e["step"].(string)]++
	}
	if len(steps) != 3 || steps["interactive"] != 1 || steps["background"] != 1 || steps["thread"] != 1 {
		t.Fatalf("steps = %v", steps)
	}
	if again := reportSessionLaunches(home, next); !again.Equal(next) {
		t.Fatalf("mark moved without new launches")
	}
	if events := r.Take(); len(events) != 0 {
		t.Fatalf("reported twice: %v", events)
	}
}

// TestSessionTelemetryRestartDoesNotReportAgain: the resident saves the mark,
// restarts and reads it back; the newest launch, whose mtime has a
// sub-millisecond part, is not reported a second time. An old millisecond
// mark left by an earlier version covers its launch too (FEN-1159).
func TestSessionTelemetryRestartDoesNotReportAgain(t *testing.T) {
	r := telemetrytest.Start(t)
	home := t.TempDir()
	root := filepath.Join(home, ".local/fennec/launches")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	seen := filepath.Join(home, ".local/fennec/telemetry-sessions-seen")
	mark := time.Unix(0, time.Now().Add(-time.Minute).UnixMilli()*int64(time.Millisecond))
	writeSessionMark(seen, mark)
	// The launch's mtime has nanoseconds the old millisecond mark dropped.
	at := mark.Add(time.Second + 494790*time.Nanosecond)
	path := filepath.Join(root, "latest-launch.json")
	raw, _ := json.Marshal(LocalLaunch{ID: "latest-launch", Agent: "claude"})
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.ModTime().Nanosecond()%int(time.Millisecond) == 0 {
		t.Skip("file system keeps no sub-millisecond mtimes")
	}

	// First run: reported once, mark saved.
	next := reportSessionLaunches(home, readSessionMark(seen))
	writeSessionMark(seen, next)
	if events := r.Take(); len(events) != 1 {
		t.Fatalf("first run reported %d events", len(events))
	}

	// Restarts: the mark read back from disk covers the launch.
	for i := 0; i < 3; i++ {
		since := readSessionMark(seen)
		if !since.Equal(info.ModTime()) {
			t.Fatalf("restart %d: mark %v, launch %v", i, since, info.ModTime())
		}
		reportSessionLaunches(home, since)
		if events := r.Take(); len(events) != 0 {
			t.Fatalf("restart %d reported again: %v", i, events)
		}
	}

	// Upgrade from a version that saved the same mark in milliseconds.
	if err := os.WriteFile(seen, []byte(strconv.FormatInt(info.ModTime().UnixMilli(), 10)), 0o600); err != nil {
		t.Fatal(err)
	}
	reportSessionLaunches(home, readSessionMark(seen))
	if events := r.Take(); len(events) != 0 {
		t.Fatalf("legacy millisecond mark reported again: %v", events)
	}
}

func TestRunningSessionKinds(t *testing.T) {
	raw := json.RawMessage(`{"terminals":[
		{"state":"live","labels":{"fennec.session":"a","fennec.agent":"claude"}},
		{"state":"live","labels":{"fennec.session":"b","fennec.agent":"codex","fennec.request":"3"}},
		{"state":"finished","finished_ms":5,"labels":{"fennec.session":"c","fennec.agent":"claude"}},
		{"state":"live","labels":{"fennec.session":"d","fennec.agent":"shell"}},
		{"state":"live","labels":{}}]}`)
	got := runningSessionKinds(raw)
	if len(got) != 2 || got["interactive"] != 1 || got["thread"] != 1 {
		t.Fatalf("counts = %v", got)
	}
}
