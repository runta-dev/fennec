package chatlog

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// FEN-927: a command an agent runs in the background is still a command
// running. Its tool call returns at once (a task ID), so a log tail shows
// no call without a result; the board patrol then took a working agent
// waiting on its own background task for one with nothing running, and
// nudged it into a foreground polling loop.
//
// Each agent records its background commands differently:
//
//   - Claude Code: a Bash call with run_in_background gets a result whose
//     toolUseResult carries backgroundTaskId and names the output file; the
//     end is a <task-notification> naming the task (queued or delivered),
//     or a successful TaskStop/KillShell of it.
//   - Kimi Code: task.started / task.terminated events of kind process; the
//     output is tasks/<id>/output.log beside the wire log.
//   - Codex: an exec_command or write_stdin result saying "Process running
//     with session ID N"; the end is a write_stdin to N whose result says
//     the process exited. Codex keeps no output file, and agents often
//     leave a finished process unpolled, so only the process its newest
//     command result reports running counts.

// BackgroundTask is a background command whose end the agent's log has not
// recorded yet.
type BackgroundTask struct {
	ID          string
	Command     string
	Description string
	Started     time.Time
	// Output is the file the command writes to ("" when the agent keeps
	// none) and Updated when it last changed (zero when unknown).
	Output  string
	Updated time.Time
}

type backgroundCache struct {
	modified time.Time
	size     int64
	started  time.Time
	tasks    []BackgroundTask
}

// Background lists the background commands of a session's current run
// (started: when the run began) that are still running, newest first.
func (r *Reader) Background(address, session string, started time.Time) ([]BackgroundTask, error) {
	path, err := r.path(address, session)
	if err != nil || path == "" {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	cached, ok := r.backgrounds[path]
	r.mu.Unlock()
	tasks := cached.tasks
	if !ok || !cached.modified.Equal(info.ModTime()) || cached.size != info.Size() || !cached.started.Equal(started) {
		if tasks, err = ReadBackground(file, filepath.Dir(path), started); err != nil {
			return nil, err
		}
		r.mu.Lock()
		if r.backgrounds == nil {
			r.backgrounds = map[string]backgroundCache{}
		}
		r.backgrounds[path] = backgroundCache{info.ModTime(), info.Size(), started, tasks}
		r.mu.Unlock()
	}
	// Output moves without the log changing: look at it every time.
	out := make([]BackgroundTask, len(tasks))
	copy(out, tasks)
	for i := range out {
		if out[i].Output == "" {
			continue
		}
		if st, err := os.Stat(out[i].Output); err == nil {
			out[i].Updated = st.ModTime()
		}
	}
	return out, nil
}

var (
	taskNotification = regexp.MustCompile(`<task-id>([A-Za-z0-9_.-]+)</task-id>`)
	claudeOutputFile = regexp.MustCompile(`Output is being written to: (/\S+?\.output)\b`)
	codexRunning     = regexp.MustCompile(`Process running with session ID (\d+)`)
	codexExited      = regexp.MustCompile(`Process exited with code`)
	safeTaskID       = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	backgroundMarks  = [][]byte{[]byte(`run_in_background`), []byte(`backgroundTaskId`), []byte(`task-id`), []byte(`task-notification`),
		[]byte(`"task.started"`), []byte(`"task.terminated"`), []byte(`TaskStop`), []byte(`KillShell`), []byte(`KillBash`),
		[]byte(`exec_command`), []byte(`write_stdin`), []byte(`Process running with session ID`), []byte(`Process exited`), []byte(`"function_call_output"`)}
)

// ReadBackground reads an agent's log (dir: its folder, where Kimi keeps
// task output) for the background commands started at or after started
// that have not ended.
func ReadBackground(input io.Reader, dir string, started time.Time) ([]BackgroundTask, error) {
	running := map[string]BackgroundTask{}
	ended := map[string]bool{}
	claudeCalls := map[string]BackgroundTask{} // Bash tool_use id → what it runs
	type codexCall struct {
		name    string
		command string
		session string
		at      time.Time
	}
	codexCalls := map[string]codexCall{}
	codexLatest := "" // the process the newest Codex result reports running
	reader := bufio.NewReaderSize(input, 64<<10)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 && len(line) <= MaxLine && hasAny(line, backgroundMarks) {
			readBackgroundLine(line, dir, started, running, ended, claudeCalls,
				func(id, name, command, session string, at time.Time) {
					codexCalls[id] = codexCall{name, command, session, at}
				},
				func(id string) (string, string, string, time.Time, bool) {
					c, ok := codexCalls[id]
					return c.name, c.command, c.session, c.at, ok
				},
				func(key string) { codexLatest = key })
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	var out []BackgroundTask
	for id, task := range running {
		if strings.HasPrefix(id, "codex-") && id != codexLatest {
			continue
		}
		if !ended[id] {
			out = append(out, task)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Started.Equal(out[j].Started) {
			return out[i].Started.After(out[j].Started)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func hasAny(line []byte, marks [][]byte) bool {
	for _, m := range marks {
		if bytes.Contains(line, m) {
			return true
		}
	}
	return false
}

func readBackgroundLine(line []byte, dir string, started time.Time, running map[string]BackgroundTask, ended map[string]bool,
	claudeCalls map[string]BackgroundTask,
	codexCall func(id, name, command, session string, at time.Time),
	codexCallOf func(id string) (name, command, session string, at time.Time, ok bool),
	codexLatest func(key string)) {
	var event struct {
		Type      string    `json:"type"`
		Time      int64     `json:"time"`
		Timestamp time.Time `json:"timestamp"`
		Content   string    `json:"content"`
		Info      struct {
			TaskID      string `json:"taskId"`
			Kind        string `json:"kind"`
			Command     string `json:"command"`
			Description string `json:"description"`
			StartedAt   int64  `json:"startedAt"`
		} `json:"info"`
		ToolResult json.RawMessage `json:"toolUseResult"`
		Message    struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		Payload struct {
			Type      string          `json:"type"`
			Name      string          `json:"name"`
			Arguments string          `json:"arguments"`
			CallID    string          `json:"call_id"`
			Output    json.RawMessage `json:"output"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &event) != nil {
		return
	}
	at := event.Timestamp
	if event.Time > 0 {
		at = time.UnixMilli(event.Time)
	}
	// Ends count whenever they come; only starts of this run do.
	fresh := !at.Before(started)

	// Claude Code: a notification names the task that ended.
	if bytes.Contains(line, []byte("task-notification")) || bytes.Contains(line, []byte(`<task-notification`)) {
		text := strings.NewReplacer(`<`, "<", `>`, ">").Replace(string(line))
		if strings.Contains(text, "<task-notification>") {
			for _, m := range taskNotification.FindAllStringSubmatch(text, -1) {
				ended[m[1]] = true
			}
		}
	}

	// Kimi Code.
	if (event.Type == "task.started" || event.Type == "task.terminated") && event.Info.Kind == "process" && event.Info.TaskID != "" {
		id := event.Info.TaskID
		if event.Type == "task.terminated" {
			ended[id] = true
			return
		}
		start := at
		if event.Info.StartedAt > 0 {
			start = time.UnixMilli(event.Info.StartedAt)
		}
		if start.Before(started) {
			return
		}
		task := BackgroundTask{ID: id, Command: event.Info.Command, Description: event.Info.Description, Started: start}
		if dir != "" && safeTaskID.MatchString(id) {
			task.Output = filepath.Join(dir, "tasks", id, "output.log")
		}
		running[id] = task
		return
	}

	// Claude Code tool calls and results.
	var blocks []struct {
		Type      string          `json:"type"`
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		Input     json.RawMessage `json:"input"`
		ToolUseID string          `json:"tool_use_id"`
		IsError   bool            `json:"is_error"`
		Content   json.RawMessage `json:"content"`
	}
	if len(event.Message.Content) > 0 && event.Message.Content[0] == '[' {
		_ = json.Unmarshal(event.Message.Content, &blocks)
	}
	for _, b := range blocks {
		switch {
		case event.Type == "assistant" && b.Type == "tool_use":
			var in struct {
				Command     string `json:"command"`
				Description string `json:"description"`
				Background  bool   `json:"run_in_background"`
				TaskID      string `json:"task_id"`
				ShellID     string `json:"shell_id"`
			}
			_ = json.Unmarshal(b.Input, &in)
			switch {
			case in.Background:
				claudeCalls[b.ID] = BackgroundTask{Command: in.Command, Description: in.Description, Started: at}
			case b.Name == "TaskStop" || b.Name == "KillShell" || b.Name == "KillBash":
				// Stopping it ends it; the result is not looked for (it
				// names neither the call nor the task in a findable way).
				if id := in.TaskID + in.ShellID; id != "" {
					ended[id] = true
				}
			}
		case event.Type == "user" && b.Type == "tool_result" && !b.IsError:
			call, ok := claudeCalls[b.ToolUseID]
			if !ok || !fresh {
				continue
			}
			var result struct {
				BackgroundTaskID string `json:"backgroundTaskId"`
			}
			_ = json.Unmarshal(event.ToolResult, &result)
			if result.BackgroundTaskID == "" {
				continue
			}
			call.ID = result.BackgroundTaskID
			if m := claudeOutputFile.FindStringSubmatch(resultText(b.Content)); m != nil && !strings.Contains(m[1], "..") {
				call.Output = m[1]
			}
			running[call.ID] = call
		}
	}

	// Codex.
	if event.Type != "response_item" {
		return
	}
	switch event.Payload.Type {
	case "function_call":
		var args struct {
			Cmd       string          `json:"cmd"`
			SessionID json.RawMessage `json:"session_id"`
		}
		_ = json.Unmarshal([]byte(event.Payload.Arguments), &args)
		session := strings.Trim(string(args.SessionID), `"`)
		if event.Payload.Name == "exec_command" || event.Payload.Name == "write_stdin" {
			codexCall(event.Payload.CallID, event.Payload.Name, args.Cmd, session, at)
		}
	case "function_call_output":
		name, command, session, callAt, ok := codexCallOf(event.Payload.CallID)
		if !ok {
			return
		}
		var output string
		if json.Unmarshal(event.Payload.Output, &output) != nil {
			var object struct {
				Content string `json:"content"`
			}
			_ = json.Unmarshal(event.Payload.Output, &object)
			output = object.Content
		}
		key := func(n string) string { return "codex-" + n }
		codexLatest("")
		if m := codexRunning.FindStringSubmatch(output); m != nil {
			// A new command (session IDs are reused once a process exits);
			// a write_stdin to a running one changes nothing.
			if name == "exec_command" && fresh {
				running[key(m[1])] = BackgroundTask{ID: key(m[1]), Command: command, Started: callAt}
				delete(ended, key(m[1]))
			}
			codexLatest(key(m[1]))
			return
		}
		if name == "write_stdin" && session != "" && codexExited.MatchString(output) {
			if _, err := strconv.Atoi(session); err == nil {
				ended[key(session)] = true
			}
		}
	}
}

// resultText is a tool result's text, whether a string or text blocks.
func resultText(content json.RawMessage) string {
	var s string
	if json.Unmarshal(content, &s) == nil {
		return s
	}
	var parts []struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(content, &parts)
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.Text)
		b.WriteString("\n")
	}
	return b.String()
}
