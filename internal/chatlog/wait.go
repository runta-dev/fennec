package chatlog

import (
	"bufio"
	"encoding/json"
	"io"
	"time"
)

// WaitState is the native wait an agent's log shows: until when it may
// still resume by itself, why it did not when that has passed, and the
// final response it wrote without submitting it, if any.
type WaitState struct {
	Until  time.Time
	Reason string
	Report string
}

// waitScan collects the native waits of one run from a log, line by line:
// Kimi Code process tasks (task.started / task.terminated with their
// deadline), Claude Code ScheduleWakeup results, and Codex's final response
// (task_complete).
type waitScan struct {
	started   time.Time
	tasks     map[string]WaitState
	wakeCalls map[string]bool
	wake      WaitState
	report    string
}

func newWaitScan(started time.Time) *waitScan {
	return &waitScan{started: started, tasks: map[string]WaitState{}, wakeCalls: map[string]bool{}}
}

func readWait(input io.Reader, started time.Time) (WaitState, error) {
	scan := newWaitScan(started)
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 64<<10), MaxLine)
	for scanner.Scan() {
		scan.line(scanner.Bytes())
	}
	return scan.result(), scanner.Err()
}

func (w *waitScan) line(line []byte) {
	var event struct {
		Type      string    `json:"type"`
		Time      int64     `json:"time"`
		Timestamp time.Time `json:"timestamp"`
		Info      struct {
			TaskID    string `json:"taskId"`
			Kind      string `json:"kind"`
			Status    string `json:"status"`
			StartedAt int64  `json:"startedAt"`
			EndedAt   int64  `json:"endedAt"`
			TimeoutMS int64  `json:"timeoutMs"`
		} `json:"info"`
		ToolResult json.RawMessage `json:"toolUseResult"`
		Payload    struct {
			Type             string `json:"type"`
			LastAgentMessage string `json:"last_agent_message"`
		} `json:"payload"`
		Message struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &event) != nil {
		return
	}
	at := event.Timestamp
	if event.Time > 0 {
		at = time.UnixMilli(event.Time)
	}
	if at.Before(w.started) {
		return
	}
	if event.Type == "event_msg" {
		switch event.Payload.Type {
		case "task_started", "turn_aborted":
			w.report = ""
		case "task_complete":
			w.report = event.Payload.LastAgentMessage
		}
	}
	if (event.Type == "task.started" || event.Type == "task.terminated") && event.Info.Kind == "process" && event.Info.TaskID != "" {
		info := event.Info
		until := time.UnixMilli(info.StartedAt)
		if info.StartedAt <= 0 {
			until = at
		}
		timeout := time.Duration(info.TimeoutMS) * time.Millisecond
		if timeout <= 0 || timeout > 24*time.Hour {
			timeout = time.Hour
		}
		until = until.Add(timeout)
		reason := "The background task exceeded its recorded wait deadline without an agent report"
		if event.Type == "task.terminated" {
			until = at
			reason = "The background task ended but the agent did not resume and report"
			if info.Status == "failed" || info.Status == "timed_out" || info.Status == "lost" || info.Status == "killed" {
				reason = "The background task " + info.Status + " and the agent did not report"
			}
		}
		w.tasks[info.TaskID] = WaitState{Until: until.Add(2 * time.Minute), Reason: reason}
	}
	var blocks []struct {
		Type      string `json:"type"`
		Name      string `json:"name"`
		ID        string `json:"id"`
		ToolUseID string `json:"tool_use_id"`
		IsError   bool   `json:"is_error"`
	}
	_ = json.Unmarshal(event.Message.Content, &blocks)
	for _, block := range blocks {
		if event.Type == "assistant" && block.Type == "tool_use" && block.Name == "ScheduleWakeup" {
			w.wakeCalls[block.ID] = true
		}
		if event.Type != "user" || block.Type != "tool_result" || block.IsError || !w.wakeCalls[block.ToolUseID] {
			continue
		}
		var result struct {
			ScheduledFor int64 `json:"scheduledFor"`
		}
		if json.Unmarshal(event.ToolResult, &result) == nil && result.ScheduledFor > 0 {
			w.wake = WaitState{Until: time.UnixMilli(result.ScheduledFor).Add(2 * time.Minute), Reason: "The scheduled wakeup passed but the agent did not resume and report"}
		}
	}
}

func (w *waitScan) result() WaitState {
	wake := w.wake
	for _, task := range w.tasks {
		if task.Until.After(wake.Until) {
			wake = task
		}
	}
	wake.Report = w.report
	if w.report != "" && wake.Reason == "" {
		wake.Reason = "The agent wrote a final response in its session but did not submit it to the thread; no native background wait was recorded"
	}
	return wake
}
