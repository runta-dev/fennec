package chatlog

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// FEN-937: an open tool call is a running command for every agent, matched
// to its result by the call's ID, not by what its output says.
func TestPendingCommandOfEveryAgent(t *testing.T) {
	started := time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC)
	at := started.Add(3 * time.Minute)
	stamp := at.Format(time.RFC3339Nano)
	claudeCall := fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"content":[{"type":"tool_use","id":"t2","name":"Bash","input":{"command":"cargo build --release","description":"Build"}}]}}`, stamp)
	claudeDone := fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"content":[{"type":"tool_result","tool_use_id":"t2","content":"Finished"}]}}`, stamp)
	for _, test := range []struct {
		name, log, want string
	}{
		{"claude", claudeCall, "Bash: cargo build --release"},
		{"claude finished", claudeCall + "\n" + claudeDone, ""},
		{"claude question", fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"content":[{"type":"tool_use","id":"t3","name":"AskUserQuestion","input":{}}]}}`, stamp), ""},
		{"claude previous run", strings.ReplaceAll(claudeCall, stamp, started.Add(-time.Hour).Format(time.RFC3339Nano)), ""},
		{"cut first line", `"content":[{"type":"tool_use","id":"x"` + "\n" + claudeCall, "Bash: cargo build --release"},
		{"codex", fmt.Sprintf(`{"timestamp":%q,"type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"{\"cmd\":\"go test ./...\"}","call_id":"call_1"}}`, stamp), "exec_command: go test ./..."},
		{"codex finished", fmt.Sprintf(`{"timestamp":%q,"type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"{\"cmd\":\"go test ./...\"}","call_id":"call_1"}}`+"\n"+`{"timestamp":%q,"type":"response_item","payload":{"type":"function_call_output","call_id":"call_1","output":"ok"}}`, stamp, stamp), ""},
		{"codex patch", fmt.Sprintf(`{"timestamp":%q,"type":"response_item","payload":{"type":"custom_tool_call","name":"apply_patch","input":"*** Begin Patch","call_id":"call_2"}}`, stamp), "apply_patch"},
		{"kimi", fmt.Sprintf(`{"type":"context.append_loop_event","agentId":"main","event":{"type":"tool.call","toolCallId":"toolu_1","name":"Bash","args":{"command":"wc -l README.md"}},"time":%d}`, at.UnixMilli()), "Bash: wc -l README.md"},
		{"kimi finished", fmt.Sprintf(`{"type":"context.append_loop_event","agentId":"main","event":{"type":"tool.call","toolCallId":"toolu_1","name":"Bash","args":{"command":"wc -l README.md"}},"time":%d}`+"\n"+`{"type":"context.append_loop_event","agentId":"main","event":{"type":"tool.result","toolCallId":"toolu_1","result":{"output":"213"}},"time":%d}`, at.UnixMilli(), at.UnixMilli()), ""},
		{"kimi subagent", fmt.Sprintf(`{"type":"context.append_loop_event","agentId":"explore-1","event":{"type":"tool.call","toolCallId":"toolu_5","name":"Bash","args":{"command":"ls"}},"time":%d}`, at.UnixMilli()), ""},
		{"agy", fmt.Sprintf(`{"step_index":2,"type":"PLANNER_RESPONSE","status":"DONE","created_at":%q,"content":"","tool_calls":[{"name":"run_command","args":{"CommandLine":"npm run build"}}]}`, at.Format(time.RFC3339)), "run_command: npm run build"},
		{"agy finished", fmt.Sprintf(`{"step_index":2,"type":"PLANNER_RESPONSE","status":"DONE","created_at":%q,"content":"","tool_calls":[{"name":"run_command","args":{"CommandLine":"npm run build"}}]}`+"\n"+`{"step_index":3,"type":"GENERIC","status":"DONE","created_at":%q,"content":"ok"}`, at.Format(time.RFC3339), at.Format(time.RFC3339)), ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			p, err := ReadPending(strings.NewReader(test.log+"\n"), "", started)
			if err != nil || p.Command != test.want || !p.Checked {
				t.Fatalf("got %q (%+v, %v), want %q", p.Command, p, err, test.want)
			}
			if test.want != "" && !p.Since.Equal(at) {
				t.Fatalf("since %v, want %v", p.Since, at)
			}
			if what, _, _ := p.Running(); what != test.want {
				t.Fatalf("running %q, want %q", what, test.want)
			}
		})
	}
}

// A foreground call is named first; else the newest background task.
func TestPendingRunning(t *testing.T) {
	at := time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC)
	task := BackgroundTask{ID: "b1", Command: "gh run watch  42", Started: at}
	if what, since, got := (Pending{Tasks: []BackgroundTask{task}}).Running(); what != "background task b1: gh run watch 42" || !since.Equal(at) || got == nil || got.ID != "b1" {
		t.Fatalf("background: %q %v %+v", what, since, got)
	}
	if what, _, got := (Pending{Command: "Bash: ls", Since: at, Tasks: []BackgroundTask{task}}).Running(); what != "Bash: ls" || got != nil {
		t.Fatalf("foreground: %q %+v", what, got)
	}
}

// One deadline for a stopped agent: its native wait, or an hour after a
// background task last showed life (FEN-937).
func TestPendingUntil(t *testing.T) {
	at := time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC)
	if until, why := (Pending{}).Until(); !until.IsZero() || why != "" {
		t.Fatalf("nothing pending: %v %q", until, why)
	}
	wake := WaitState{Until: at.Add(30 * time.Minute), Reason: "wakeup"}
	if until, why := (Pending{Wait: wake}).Until(); !until.Equal(wake.Until) || why != "wakeup" {
		t.Fatalf("wakeup: %v %q", until, why)
	}
	task := BackgroundTask{ID: "codex-3", Started: at}
	if until, why := (Pending{Wait: wake, Tasks: []BackgroundTask{task}}).Until(); !until.Equal(at.Add(TaskLife)) || !strings.Contains(why, "background task") {
		t.Fatalf("task: %v %q", until, why)
	}
	task.Updated = at.Add(50 * time.Minute)
	if until, _ := (Pending{Tasks: []BackgroundTask{task}}).Until(); !until.Equal(task.Updated.Add(TaskLife)) {
		t.Fatalf("output keeps it alive: %v", until)
	}
}
