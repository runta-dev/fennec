package chatlog

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNativeWaitEvidence(t *testing.T) {
	started := time.Date(2026, 12, 3, 11, 0, 0, 0, time.UTC)
	stamp := started.Add(time.Minute)
	task := fmt.Sprintf(`{"type":"task.started","time":%d,"info":{"taskId":"shell-1","kind":"process","status":"running","startedAt":%d,"timeoutMs":3600000}}`, stamp.UnixMilli(), stamp.UnixMilli())
	wakeup := fmt.Sprintf("%s\n%s", fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"content":[{"type":"tool_use","id":"wake-1","name":"ScheduleWakeup"}]}}`, stamp.Format(time.RFC3339)), fmt.Sprintf(`{"type":"user","timestamp":%q,"toolUseResult":{"scheduledFor":%d},"message":{"content":[{"type":"tool_result","tool_use_id":"wake-1"}]}}`, stamp.Format(time.RFC3339), stamp.Add(25*time.Minute).UnixMilli()))
	for _, test := range []struct {
		name, log string
		until     time.Time
		reason    string
	}{
		{"kimi shell", task, stamp.Add(time.Hour + 2*time.Minute), "deadline"},
		{"kimi finished", task + "\n" + fmt.Sprintf(`{"type":"task.terminated","time":%d,"info":{"taskId":"shell-1","kind":"process","status":"completed"}}`, stamp.Add(5*time.Minute).UnixMilli()), stamp.Add(7 * time.Minute), "ended"},
		{"kimi failed", task + "\n" + fmt.Sprintf(`{"type":"task.terminated","time":%d,"info":{"taskId":"shell-1","kind":"process","status":"failed"}}`, stamp.Add(5*time.Minute).UnixMilli()), stamp.Add(7 * time.Minute), "failed"},
		{"claude scheduled", wakeup, stamp.Add(27 * time.Minute), "wakeup"},
		{"unrelated output", strings.Split(wakeup, "\n")[1], time.Time{}, ""},
		{"failed scheduling", strings.ReplaceAll(wakeup, `"tool_use_id":"wake-1"`, `"tool_use_id":"wake-1","is_error":true`), time.Time{}, ""},
		{"previous run", strings.ReplaceAll(task, fmt.Sprint(stamp.UnixMilli()), fmt.Sprint(started.Add(-time.Minute).UnixMilli())), time.Time{}, ""},
		{"multiple waits", task + "\n" + wakeup, stamp.Add(time.Hour + 2*time.Minute), "deadline"},
		{"partial final line", task + "\n{", stamp.Add(time.Hour + 2*time.Minute), "deadline"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := readWait(strings.NewReader(test.log), started)
			if err != nil || !got.Until.Equal(test.until) || !strings.Contains(got.Reason, test.reason) {
				t.Fatalf("got %+v, %v; want %s / %s", got, err, test.until, test.reason)
			}
		})
	}
}

func TestPendingWaitRefreshesAfterTaskCompletion(t *testing.T) {
	started := time.Now().Add(-time.Minute)
	path := filepath.Join(t.TempDir(), "wire.jsonl")
	write := func(kind, status string) {
		t.Helper()
		data := fmt.Sprintf(`{"type":%q,"time":%d,"info":{"taskId":"shell","kind":"process","status":%q,"startedAt":%d,"timeoutMs":3600000}}`, kind, time.Now().UnixMilli(), status, started.UnixMilli())
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	reader := &Reader{paths: map[string]string{"t1/calm-fox": path}, pathsAt: map[string]time.Time{"t1/calm-fox": time.Now()}}
	write("task.started", "running")
	p, err := reader.Pending("t1", "calm-fox", started)
	first := p.Wait
	if err != nil || time.Until(first.Until) < 50*time.Minute {
		t.Fatalf("first: %+v %v", first, err)
	}
	write("task.terminated", "completed")
	p, err = reader.Pending("t1", "calm-fox", started)
	second := p.Wait
	if err != nil || time.Until(second.Until) > 3*time.Minute {
		t.Fatalf("second: %+v %v", second, err)
	}
}

func TestCodexUnsubmittedFinalResponse(t *testing.T) {
	started := time.Date(2026, 12, 3, 11, 0, 0, 0, time.UTC)
	final := `{"timestamp":"2026-12-03T12:02:48Z","type":"event_msg","payload":{"type":"task_complete","last_agent_message":"Implementation passed; CI is pending."}}`
	state, err := readWait(strings.NewReader(final), started)
	if err != nil || state.Report != "Implementation passed; CI is pending." || !strings.Contains(state.Reason, "did not submit") || !state.Until.IsZero() {
		t.Fatalf("unsubmitted final: %+v %v", state, err)
	}
	for _, suffix := range []string{
		`{"timestamp":"2026-12-03T12:03:00Z","type":"event_msg","payload":{"type":"task_started"}}`,
		`{"timestamp":"2026-12-03T12:03:00Z","type":"event_msg","payload":{"type":"turn_aborted"}}`,
	} {
		state, err = readWait(strings.NewReader(final+"\n"+suffix), started)
		if err != nil || state.Report != "" {
			t.Fatalf("stale final reused: %+v %v", state, err)
		}
	}
	state, err = readWait(strings.NewReader(final), started.Add(2*time.Hour))
	if err != nil || state.Report != "" {
		t.Fatalf("previous run reused: %+v %v", state, err)
	}
}
