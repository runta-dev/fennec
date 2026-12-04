package chatlog

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// FEN-937: one answer to "is this agent still busy with something?", for
// the queue scheduler's stall check and the board patrol alike, for every
// agent whose log Fennec reads (Claude Code, Codex, Kimi Code, Antigravity).
//
// Before, there were three answers: the scheduler read native waits
// (LocalWait) for some agents only, the patrol read Claude Code's tool calls
// from a log tail (PendingTool) and background tasks (FEN-927) separately.
// The patrol therefore told the owner "no command is running" about Codex
// and Kimi agents that were in the middle of a command (FEN-446, FEN-777,
// FEN-828, FEN-927).
//
// Everything here comes from the agent's own records of what it started and
// what finished: a tool call and its result, matched by the call's ID; a
// background task's start and end events; a scheduled wakeup's time.

// Pending is what a session's agent still has under way in its current run.
type Pending struct {
	// Command is the newest tool call with no result yet (a foreground
	// command, a subagent, …) and Since when it was called; "" when none.
	Command string
	Since   time.Time
	// Tasks are its background commands still running, newest first.
	Tasks []BackgroundTask
	// Wait is its native wait (scheduled wakeup, Kimi task deadline) and the
	// final response it wrote without submitting it.
	Wait WaitState
	// Checked: an agent log was found and read. False when the agent keeps
	// none Fennec can find (nothing above is known then).
	Checked bool
}

// TaskLife is how long a background task keeps a run whose agent ended its
// turn alive after the task started or last wrote output. Agents leave
// finished processes unpolled (Codex), so a task alone cannot hold a run
// forever; an hour is Kimi Code's own default task deadline.
var TaskLife = time.Hour

// Until is when the agent's wait on what it left running ends: the later of
// its native wait and TaskLife after each background task's last sign of
// life. Until then an agent that ended its turn is waiting, not stalled.
// Reason says why the wait is over once it has passed.
func (p Pending) Until() (time.Time, string) {
	until, reason := p.Wait.Until, p.Wait.Reason
	for _, t := range p.Tasks {
		last := t.Started
		if t.Updated.After(last) {
			last = t.Updated
		}
		if end := last.Add(TaskLife); end.After(until) {
			until, reason = end, "A background task wrote nothing for an hour and the agent did not resume and report"
		}
	}
	return until, reason
}

// Running is the command still running in the session for people to read:
// the foreground call, else the newest background task (its call returned at
// once, so it has no open call), with when it started. task is that
// background task, nil for a foreground call or nothing.
func (p Pending) Running() (what string, since time.Time, task *BackgroundTask) {
	if p.Command != "" {
		return p.Command, p.Since, nil
	}
	if len(p.Tasks) == 0 {
		return "", time.Time{}, nil
	}
	t := p.Tasks[0]
	what = t.Command
	if what == "" {
		what = t.Description
	}
	label := "background task " + t.ID
	if what = strings.Join(strings.Fields(what), " "); what != "" {
		label += ": " + clipRunes(what, 200)
	}
	return label, t.Started, &t
}

type pendingCache struct {
	modified time.Time
	size     int64
	started  time.Time
	pending  Pending
}

// Pending reads what a session's agent still has under way in the run that
// began at started. The log is parsed again only when it changed; background
// task output is looked at every time, since it moves without the log.
func (r *Reader) Pending(address, session string, started time.Time) (Pending, error) {
	// The scheduler asks every step (2 s) for each stalled run, of any
	// agent: one whose log cannot be found (Cursor keeps none) is looked
	// for again only after pathTTL, not with a shell command every step.
	key := address + "/" + session
	r.mu.Lock()
	missed, ok := r.misses[key]
	r.mu.Unlock()
	if ok && time.Since(missed) < pathTTL {
		return Pending{}, nil
	}
	path, err := r.path(address, session)
	if err == nil && path == "" {
		r.mu.Lock()
		if r.misses == nil {
			r.misses = map[string]time.Time{}
		}
		r.misses[key] = time.Now()
		r.mu.Unlock()
	}
	if err != nil || path == "" {
		return Pending{}, err
	}
	file, err := os.Open(path)
	if err != nil {
		return Pending{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return Pending{}, err
	}
	r.mu.Lock()
	cached, ok := r.pending[path]
	r.mu.Unlock()
	p := cached.pending
	if !ok || !cached.modified.Equal(info.ModTime()) || cached.size != info.Size() || !cached.started.Equal(started) {
		if p, err = ReadPending(file, filepath.Dir(path), started); err != nil {
			return Pending{}, err
		}
		r.mu.Lock()
		if r.pending == nil {
			r.pending = map[string]pendingCache{}
		}
		r.pending[path] = pendingCache{info.ModTime(), info.Size(), started, p}
		r.mu.Unlock()
	}
	p.Tasks = append([]BackgroundTask(nil), p.Tasks...)
	for i := range p.Tasks {
		if p.Tasks[i].Output == "" {
			continue
		}
		if st, err := os.Stat(p.Tasks[i].Output); err == nil {
			p.Tasks[i].Updated = st.ModTime()
		}
	}
	return p, nil
}

// ReadPending reads an agent's log (dir: its folder, where Kimi keeps task
// output) in one pass for what the run that began at started still has
// under way.
func ReadPending(input io.Reader, dir string, started time.Time) (Pending, error) {
	waits, tasks, calls := newWaitScan(started), newBackgroundScan(dir, started), newCommandScan(started)
	reader := bufio.NewReaderSize(input, 64<<10)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 && len(line) <= MaxLine {
			waits.line(line)
			tasks.line(line)
			calls.line(line)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Pending{}, err
		}
	}
	p := Pending{Tasks: tasks.result(), Wait: waits.result(), Checked: true}
	p.Command, p.Since = calls.result()
	return p, nil
}

// commandScan finds the newest tool call of a run that has no result yet.
// Each agent pairs a call and its result by ID:
//
//   - Claude Code: tool_use id / tool_result tool_use_id;
//   - Codex: function_call (custom_tool_call) / *_output, by call_id;
//   - Kimi Code: tool.call / tool.result, by toolCallId (main agent only);
//   - Antigravity: steps carry no call ID; a PLANNER_RESPONSE with tool
//     calls is running until its next step is written.
type commandScan struct {
	started time.Time
	open    map[string]openCall
	order   []string
	agy     openCall
}

type openCall struct {
	text string
	at   time.Time
}

var commandMarks = [][]byte{[]byte(`"tool_use"`), []byte(`"tool_result"`), []byte(`"function_call`), []byte(`"custom_tool_call`),
	[]byte(`"tool.call"`), []byte(`"tool.result"`), []byte(`"step_index"`)}

func newCommandScan(started time.Time) *commandScan {
	return &commandScan{started: started, open: map[string]openCall{}}
}

func (c *commandScan) add(id, text string, at time.Time) {
	if id == "" || at.Before(c.started) {
		return
	}
	c.open[id] = openCall{text, at}
	c.order = append(c.order, id)
}

func (c *commandScan) line(line []byte) {
	if !hasAny(line, commandMarks) {
		return
	}
	var e struct {
		Type      string    `json:"type"`
		Timestamp time.Time `json:"timestamp"`
		Time      int64     `json:"time"`
		CreatedAt string    `json:"created_at"`
		StepIndex *int      `json:"step_index"`
		AgentID   string    `json:"agentId"`
		Message   struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		Payload struct {
			Type      string          `json:"type"`
			Name      string          `json:"name"`
			Arguments string          `json:"arguments"`
			Input     json.RawMessage `json:"input"`
			CallID    string          `json:"call_id"`
		} `json:"payload"`
		Event struct {
			Type       string          `json:"type"`
			ToolCallID string          `json:"toolCallId"`
			Name       string          `json:"name"`
			Args       json.RawMessage `json:"args"`
		} `json:"event"`
		ToolCalls []struct {
			Name string          `json:"name"`
			Args json.RawMessage `json:"args"`
		} `json:"tool_calls"`
	}
	if json.Unmarshal(line, &e) != nil {
		return // a cut or partial line
	}
	at := e.Timestamp
	if e.Time > 0 {
		at = time.UnixMilli(e.Time)
	}
	if at.IsZero() && e.CreatedAt != "" {
		at, _ = time.Parse(time.RFC3339Nano, e.CreatedAt)
	}

	// Claude Code.
	if (e.Type == "assistant" || e.Type == "user") && len(e.Message.Content) > 0 && e.Message.Content[0] == '[' {
		var parts []struct {
			Type      string          `json:"type"`
			ID        string          `json:"id"`
			Name      string          `json:"name"`
			Input     json.RawMessage `json:"input"`
			ToolUseID string          `json:"tool_use_id"`
		}
		_ = json.Unmarshal(e.Message.Content, &parts)
		for _, p := range parts {
			switch {
			case p.Type == "tool_use" && p.Name != "AskUserQuestion":
				// A question to the person is not a command.
				c.add(p.ID, callText(p.Name, p.Input), at)
			case p.Type == "tool_result":
				delete(c.open, p.ToolUseID)
			}
		}
		return
	}

	// Codex.
	if e.Type == "response_item" {
		switch e.Payload.Type {
		case "function_call":
			c.add(e.Payload.CallID, callText(e.Payload.Name, json.RawMessage(e.Payload.Arguments)), at)
		case "custom_tool_call":
			c.add(e.Payload.CallID, callText(e.Payload.Name, e.Payload.Input), at)
		case "function_call_output", "custom_tool_call_output":
			delete(c.open, e.Payload.CallID)
		}
		return
	}

	// Kimi Code.
	if e.Type == "context.append_loop_event" && (e.AgentID == "" || e.AgentID == "main") {
		switch e.Event.Type {
		case "tool.call":
			c.add(e.Event.ToolCallID, callText(e.Event.Name, e.Event.Args), at)
		case "tool.result":
			delete(c.open, e.Event.ToolCallID)
		}
		return
	}

	// Antigravity.
	if e.StepIndex != nil {
		c.agy = openCall{}
		if e.Type == "PLANNER_RESPONSE" && len(e.ToolCalls) > 0 && !at.Before(c.started) {
			c.agy = openCall{callText(e.ToolCalls[0].Name, e.ToolCalls[0].Args), at}
		}
	}
}

// result is the newest call still open and when it was made.
func (c *commandScan) result() (string, time.Time) {
	if c.agy.text != "" {
		return c.agy.text, c.agy.at
	}
	for i := len(c.order) - 1; i >= 0; i-- {
		if call, ok := c.open[c.order[i]]; ok {
			return call.text, call.at
		}
	}
	return "", time.Time{}
}

// callText is a tool call as a person reads it: its name and what it runs
// or acts on (a command, a file), e.g. "Bash: cargo build --release".
// Arguments may be an object or a JSON string holding one (Codex).
func callText(name string, raw json.RawMessage) string {
	var in map[string]any
	var s string
	if json.Unmarshal(raw, &s) == nil {
		_ = json.Unmarshal([]byte(s), &in)
	} else {
		_ = json.Unmarshal(raw, &in)
	}
	for _, key := range []string{"command", "cmd", "CommandLine", "Command", "file_path", "path", "AbsolutePath", "TargetFile", "description", "prompt"} {
		var what string
		switch v := in[key].(type) {
		case string:
			what = v
		case []any:
			var words []string
			for _, w := range v {
				if w, ok := w.(string); ok {
					words = append(words, w)
				}
			}
			what = strings.Join(words, " ")
		}
		if what = strings.Join(strings.Fields(what), " "); what != "" {
			return name + ": " + clipRunes(what, 200)
		}
	}
	if name == "" {
		return "tool call"
	}
	return name
}

func clipRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
