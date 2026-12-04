package chatlog

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// FEN-927: the shape of FEN-828's log (2026-12-04, UTC+8): a Bash call with
// run_in_background whose result returned the task ID at once, then the
// completion notification 24 minutes later.
func claudeBackground(start time.Time, output string) string {
	stamp := start.UTC().Format(time.RFC3339Nano)
	call := `{"type":"assistant","timestamp":"` + stamp + `","message":{"content":[{"type":"tool_use","id":"toolu_ci","name":"Bash","input":{"command":"for i in $(seq 1 12); do gh run view 47333631815; sleep 120; done","description":"Watch run 47333631815 every 2 min","timeout":600000,"run_in_background":true}}]}}`
	result := `{"type":"user","timestamp":"` + stamp + `","message":{"role":"user","content":[{"tool_use_id":"toolu_ci","type":"tool_result","content":"Command running in background with ID: b2oyty1gs. Output is being written to: ` + output + `. You will be notified when it completes.","is_error":false}]},"toolUseResult":{"stdout":"","stderr":"","interrupted":false,"backgroundTaskId":"b2oyty1gs"}}`
	return call + "\n" + result + "\n"
}

func claudeDone(at time.Time) string {
	return `{"type":"queue-operation","operation":"enqueue","timestamp":"` + at.UTC().Format(time.RFC3339Nano) + `","content":"<task-notification>\n<task-id>b2oyty1gs</task-id>\n<tool-use-id>toolu_ci</tool-use-id>\n<status>completed</status>\n</task-notification>"}` + "\n"
}

func codexCallLine(at time.Time, id, name, args string) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"response_item","payload":{"type":"function_call","name":%q,"arguments":%q,"call_id":%q}}`+"\n", at.UTC().Format(time.RFC3339Nano), name, args, id)
}

func codexOutput(at time.Time, id, output string) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"response_item","payload":{"type":"function_call_output","call_id":%q,"output":%q}}`+"\n", at.UTC().Format(time.RFC3339Nano), id, output)
}

func TestBackgroundTasks(t *testing.T) {
	started := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	ci := started.Add(22 * time.Minute)
	claude := claudeBackground(ci, "/tmp/claude-0/x/tasks/b2oyty1gs.output")
	kimi := fmt.Sprintf(`{"type":"task.started","time":%d,"info":{"taskId":"bash-ci","kind":"process","status":"running","startedAt":%d,"timeoutMs":3600000,"command":"gh run watch 1","description":"Watch CI"}}`+"\n", ci.UnixMilli(), ci.UnixMilli())
	kimiDone := fmt.Sprintf(`{"type":"task.terminated","time":%d,"info":{"taskId":"bash-ci","kind":"process","status":"completed"}}`+"\n", ci.Add(5*time.Minute).UnixMilli())
	codexStart := codexCallLine(ci, "c1", "exec_command", `{"cmd":"scripts/wait-ci.sh","yield_time_ms":1000}`) +
		codexOutput(ci.Add(time.Second), "c1", "Chunk ID: a\nWall time: 1.0 seconds\nProcess running with session ID 90861\nOutput:\nWAITING")
	codexPoll := codexCallLine(ci.Add(time.Minute), "c2", "write_stdin", `{"session_id":90861,"chars":""}`)
	for _, test := range []struct {
		name, log string
		want      []string // task IDs
	}{
		{"claude still running", claude, []string{"b2oyty1gs"}},
		{"claude notified", claude + claudeDone(ci.Add(24*time.Minute)), nil},
		{"claude notification escaped", claude + strings.NewReplacer("<", `<`, ">", `>`).Replace(claudeDone(ci.Add(24*time.Minute))), nil},
		{"claude stopped", claude + `{"type":"assistant","timestamp":"` + ci.Add(time.Minute).Format(time.RFC3339) + `","message":{"content":[{"type":"tool_use","id":"stop","name":"TaskStop","input":{"task_id":"b2oyty1gs"}}]}}` + "\n", nil},
		{"claude failed to start", strings.Replace(claude, `"is_error":false`, `"is_error":true`, 1), nil},
		{"claude previous run", claudeBackground(started.Add(-time.Minute), "/tmp/o.output"), nil},
		{"kimi running", kimi, []string{"bash-ci"}},
		{"kimi terminated", kimi + kimiDone, nil},
		{"codex running", codexStart, []string{"codex-90861"}},
		{"codex still running when polled", codexStart + codexPoll + codexOutput(ci.Add(61*time.Second), "c2", "Process running with session ID 90861\nOutput:\nWAITING"), []string{"codex-90861"}},
		{"codex exited", codexStart + codexPoll + codexOutput(ci.Add(61*time.Second), "c2", "Process exited with code 0\nOutput:\nDONE"), nil},
		// An unpolled process the agent moved on from is not its wait.
		{"codex moved on", codexStart + codexCallLine(ci.Add(time.Minute), "c3", "exec_command", `{"cmd":"ls"}`) + codexOutput(ci.Add(61*time.Second), "c3", "Process exited with code 0\nOutput:\nx"), nil},
		{"newest first", kimi + claudeBackground(ci.Add(time.Minute), "/tmp/o.output"), []string{"b2oyty1gs", "bash-ci"}},
		{"partial line", claude + `{"type":"user"`, []string{"b2oyty1gs"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := ReadBackground(strings.NewReader(test.log), "/k", started)
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, task := range got {
				ids = append(ids, task.ID)
			}
			if fmt.Sprint(ids) != fmt.Sprint(test.want) {
				t.Fatalf("got %v, want %v (%+v)", ids, test.want, got)
			}
		})
	}
	got, _ := ReadBackground(strings.NewReader(claude), "", started)
	if task := got[0]; !task.Started.Equal(ci) || task.Output != "/tmp/claude-0/x/tasks/b2oyty1gs.output" || !strings.Contains(task.Command, "gh run view") || task.Description == "" {
		t.Fatalf("claude task %+v", task)
	}
	got, _ = ReadBackground(strings.NewReader(kimi), "/k/agents/main", started)
	if got[0].Output != "/k/agents/main/tasks/bash-ci/output.log" || got[0].Command != "gh run watch 1" {
		t.Fatalf("kimi task %+v", got[0])
	}
}

// The output file's last write is read on every call, while the log is
// unchanged and cached.
func TestBackgroundReadsOutputProgress(t *testing.T) {
	dir := t.TempDir()
	logPath, output := filepath.Join(dir, "session.jsonl"), filepath.Join(dir, "b2oyty1gs.output")
	started := time.Now().Add(-30 * time.Minute)
	if err := os.WriteFile(logPath, []byte(claudeBackground(started.Add(time.Minute), output)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output, []byte("12:41 in_progress\n"), 0600); err != nil {
		t.Fatal(err)
	}
	first := time.Now().Add(-10 * time.Minute)
	os.Chtimes(output, first, first)
	reader := &Reader{paths: map[string]string{"t1/calm-fox": logPath}, pathsAt: map[string]time.Time{"t1/calm-fox": time.Now()}}
	p, err := reader.Pending("t1", "calm-fox", started)
	got := p.Tasks
	if err != nil || len(got) != 1 || !got[0].Updated.Equal(first) {
		t.Fatalf("first: %+v %v", got, err)
	}
	second := time.Now().Add(-time.Minute)
	os.Chtimes(output, second, second)
	p, err = reader.Pending("t1", "calm-fox", started)
	got = p.Tasks
	if err != nil || len(got) != 1 || !got[0].Updated.Equal(second) {
		t.Fatalf("second: %+v %v", got, err)
	}
	f, _ := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(claudeDone(time.Now()))
	f.Close()
	if p, err = reader.Pending("t1", "calm-fox", started); err != nil || len(p.Tasks) != 0 {
		t.Fatalf("after notification: %+v %v", p.Tasks, err)
	}
}

// The scheduler and the board patrol are handed chatlog.Local(); both read
// what is under way through it (FEN-937).
var _ interface {
	Pending(address, sessionID string, started time.Time) (Pending, error)
} = Local()
