package runtime

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"fennec/internal/telemetry/telemetrytest"
)

// TestSessionExitTelemetry: each agent session Herdr finished after the mark
// is one cloud_session_exited with its kind, agent, reason, exit code or
// signal and lifetime; shells, live and older terminals are not reported,
// and no title, folder or command line is sent (FEN-1254).
func TestSessionExitTelemetry(t *testing.T) {
	r := telemetrytest.Start(t)
	mark := time.Now().Add(-time.Minute)
	at := func(d time.Duration) int64 { return mark.Add(d).UnixMilli() }
	row := func(agent, request, reason string, code, signal any, created, finished int64) map[string]any {
		labels := map[string]string{"fennec.session": "s-" + agent, "fennec.agent": agent}
		if request != "" {
			labels["fennec.request"] = request
		}
		out := map[string]any{"reason": reason, "created_ms": created, "labels": labels, "title": "secret title", "cwd": "/secret/dir", "argv": []string{"agy", "secret prompt"}}
		if finished > 0 {
			out["finished_ms"], out["state"] = finished, "finished"
		}
		if code != nil {
			out["exit_code"] = code
		}
		if signal != nil {
			out["signal"] = signal
		}
		return out
	}
	raw, _ := json.Marshal(map[string]any{"terminals": []any{
		row("agy", "", "exited", nil, 9, at(-time.Hour), at(time.Second)),
		row("codex", "FEN-1", "exited", 0, nil, at(0), at(2*time.Second)),
		row("mystery", "", "brand_new_reason", 1, nil, at(0), at(3*time.Second)),
		row("claude", "", "exited", 0, nil, at(-time.Hour), at(-time.Second)),
		row(ShellAgent, "", "exited", 0, nil, at(0), at(4*time.Second)),
		row("claude", "", "", nil, nil, at(0), 0),
	}})
	next := reportSessionExits(raw, mark)
	if next.UnixMilli() != at(4*time.Second) {
		t.Fatalf("mark = %v", next)
	}
	got := map[string]map[string]any{}
	for _, e := range r.Take() {
		if e["event"] != "cloud_session_exited" {
			t.Fatalf("unexpected event %v", e)
		}
		for key := range e {
			switch key {
			case "event", "schema", "client", "env", "version", "channel", "os", "arch", "install_id", "session_id", "occurred_at_ms", "instrumentation", "step", "method", "op", "exit_code", "status", "duration_ms":
			default:
				t.Fatalf("cloud_session_exited carries %s", key)
			}
		}
		got[e["method"].(string)] = e
	}
	if len(got) != 3 {
		t.Fatalf("events = %v", got)
	}
	agy, codex, other := got["agy"], got["codex"], got["other"]
	if agy["step"] != "interactive" || agy["op"] != "exited" || agy["status"] != float64(9) || agy["exit_code"] != nil || agy["duration_ms"] != float64(time.Hour.Milliseconds()+1000) {
		t.Fatalf("agy = %v", agy)
	}
	if codex["step"] != "interactive" || codex["exit_code"] != float64(0) || codex["status"] != nil {
		t.Fatalf("codex = %v", codex)
	}
	if other["op"] != "other" || fmt.Sprint(other["exit_code"]) != "1" {
		t.Fatalf("other = %v", other)
	}
	if again := reportSessionExits(raw, next); !again.Equal(next) || len(r.Take()) != 0 {
		t.Fatal("reported a finished session twice")
	}
}
