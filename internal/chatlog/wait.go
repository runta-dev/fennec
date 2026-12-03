package chatlog

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"time"
)

type WaitState struct {
	Until  time.Time
	Reason string
	Report string
}

type waitCache struct {
	modified time.Time
	size     int64
	started  time.Time
	state    WaitState
}

func (r *Reader) LocalWait(address, session string, started time.Time) (WaitState, error) {
	path, err := r.path(address, session)
	if err != nil || path == "" {
		return WaitState{}, err
	}
	file, err := os.Open(path)
	if err != nil {
		return WaitState{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return WaitState{}, err
	}
	r.mu.Lock()
	cached, ok := r.waits[path]
	r.mu.Unlock()
	if ok && cached.modified.Equal(info.ModTime()) && cached.size == info.Size() && cached.started.Equal(started) {
		return cached.state, nil
	}
	state, err := readWait(file, started)
	if err != nil {
		return WaitState{}, err
	}
	r.mu.Lock()
	if r.waits == nil {
		r.waits = map[string]waitCache{}
	}
	r.waits[path] = waitCache{info.ModTime(), info.Size(), started, state}
	r.mu.Unlock()
	return state, nil
}

func readWait(input io.Reader, started time.Time) (WaitState, error) {
	tasks := map[string]WaitState{}
	wakeCalls := map[string]bool{}
	wake := WaitState{}
	report := ""
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 64<<10), MaxLine)
	for scanner.Scan() {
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
		if json.Unmarshal(scanner.Bytes(), &event) != nil {
			continue
		}
		at := event.Timestamp
		if event.Time > 0 {
			at = time.UnixMilli(event.Time)
		}
		if at.Before(started) {
			continue
		}
		if event.Type == "event_msg" {
			switch event.Payload.Type {
			case "task_started", "turn_aborted":
				report = ""
			case "task_complete":
				report = event.Payload.LastAgentMessage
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
			tasks[info.TaskID] = WaitState{Until: until.Add(2 * time.Minute), Reason: reason}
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
				wakeCalls[block.ID] = true
			}
			if event.Type != "user" || block.Type != "tool_result" || block.IsError || !wakeCalls[block.ToolUseID] {
				continue
			}
			var result struct {
				ScheduledFor int64 `json:"scheduledFor"`
			}
			if json.Unmarshal(event.ToolResult, &result) == nil && result.ScheduledFor > 0 {
				wake = WaitState{Until: time.UnixMilli(result.ScheduledFor).Add(2 * time.Minute), Reason: "The scheduled wakeup passed but the agent did not resume and report"}
			}
		}
	}
	for _, task := range tasks {
		if task.Until.After(wake.Until) {
			wake = task
		}
	}
	wake.Report = report
	if report != "" && wake.Reason == "" {
		wake.Reason = "The agent wrote a final response in its session but did not submit it to the thread; no native background wait was recorded"
	}
	return wake, scanner.Err()
}
