//go:build linux

package chatlog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"fennec/internal/agylog"
)

func init() { localSubagentsFunc = localSubagents }

func localSubagents(ctx context.Context, home, agent, cwd string, pid int, selected string) (SubagentList, error) {
	list, err := listLocalSubagents(ctx, home, agent, cwd, pid)
	if err != nil {
		return SubagentList{}, err
	}
	// Resolve only after the tree has rejected cycles and unrelated threads.
	if child := list.Find(selected); child != nil {
		list.Conversation = readSubagent(ctx, home, agent, *child)
	}
	for i := range list.Agents {
		list.Agents[i].source = ""
	}
	return list, ctx.Err()
}

func listLocalSubagents(ctx context.Context, home, agent, cwd string, pid int) (SubagentList, error) {
	switch agent {
	case "agy":
		requested := sessionArgument(procDescendants(localProcRoot, pid), agent, "--conversation")
		root, err := agylog.Selected(home, cwd, requested)
		if errors.Is(err, agylog.ErrAmbiguous) {
			return SubagentList{}, nil
		}
		if err != nil || root == "" {
			return SubagentList{Supported: requested == ""}, err
		}
		return indexedSubagents(ctx, filepath.Join(agylog.Dir(home), "conversation_summaries.db"), root, agyChildren, nil)
	case "codex":
		return codexSubagents(ctx, home, cwd, procDescendants(localProcRoot, pid))
	case "claude":
		path := claudeTranscript(localProcRoot, home, procDescendants(localProcRoot, pid))
		if path == "" {
			return SubagentList{Supported: true}, nil
		}
		return fileSubagents(ctx, filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents"), true)
	case "cursor", "kimi", "opencode", "zcode", "grok":
		if !filepath.IsAbs(cwd) {
			return SubagentList{}, nil
		}
	default:
		return SubagentList{}, nil
	}
	pids := procDescendants(localProcRoot, pid)
	switch agent {
	case "opencode", "zcode":
		return sessionDBSubagents(ctx, home, agent, cwd, pids)
	case "kimi":
		base := processDir(pids, "KIMI_CODE_HOME", filepath.Join(home, ".kimi-code"))
		requested := sessionArgument(pids, agent, "--session", "-S")
		var root string
		var ambiguous bool
		visitKimiSessionDirs(filepath.Join(base, "session_index.jsonl"), cwd, func(dir string) bool {
			if !filepath.IsAbs(dir) || strings.Contains(dir, "..") || !strings.HasPrefix(filepath.Base(dir), "session_") {
				return true
			}
			if requested != "" && filepath.Base(dir) != requested && filepath.Base(dir) != "session_"+requested {
				return true
			}
			ambiguous = root != "" && root != dir
			root = dir
			return !ambiguous && ctx.Err() == nil
		})
		if ambiguous || ctx.Err() != nil {
			return SubagentList{}, ctx.Err()
		}
		if root == "" {
			return SubagentList{Supported: requested == ""}, nil
		}
		return kimiSubagents(root)
	case "cursor":
		base := processDir(pids, "CURSOR_DATA_DIR", filepath.Join(home, ".cursor"))
		dir := filepath.Join(base, "projects", CursorProject(cwd), "agent-transcripts")
		requested := sessionArgument(pids, agent, "--resume")
		root, err := sessionFolder(ctx, dir, requested, func(id string) bool {
			info, err := os.Lstat(filepath.Join(dir, id, id+".jsonl"))
			return err == nil && info.Mode().IsRegular()
		})
		if errors.Is(err, errAmbiguous) {
			return SubagentList{}, nil
		}
		if err != nil || root == "" {
			return SubagentList{Supported: requested == ""}, err
		}
		return fileSubagents(ctx, filepath.Join(dir, root, "subagents"), false)
	case "grok":
		base := processDir(pids, "GROK_HOME", filepath.Join(home, ".grok"))
		return grokSubagents(ctx, base, cwd, sessionArgument(pids, agent, "--resume", "-r", "--session-id"))
	}
	return SubagentList{}, nil
}

func processDir(pids []int, key, fallback string) string {
	for _, pid := range pids {
		if path := procEnv(localProcRoot, pid, key); filepath.IsAbs(path) {
			return filepath.Clean(path)
		}
	}
	return fallback
}

// Only use explicit session IDs from the agent's own invocation. Never
// interpret a shell command, prompt or a tool's arguments as a session ID.
func sessionArgument(pids []int, agent string, flags ...string) string {
	for _, pid := range pids {
		raw, _ := os.ReadFile(filepath.Join(localProcRoot, strconv.Itoa(pid), "cmdline"))
		args := strings.Split(string(raw), "\x00")
		exe := filepath.Base(args[0])
		if !strings.Contains(exe, agent) && !(agent == "cursor" && exe == "agent") {
			continue
		}
		for i, arg := range args {
			if arg == "--" {
				break
			}
			flag, value, inline := strings.Cut(arg, "=")
			if !slices.Contains(flags, flag) {
				continue
			}
			if !inline && i+1 < len(args) {
				value = args[i+1]
			}
			if agentID.MatchString(value) && !strings.HasPrefix(value, "-") {
				return value
			}
		}
		break
	}
	return ""
}

// A directory is a useful fallback only if one conversation matches it.
// Most recent is unsafe when two coding agents work in the same checkout.
func sessionFolder(ctx context.Context, dir, requested string, matches func(string) bool) (string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var root string
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		id := e.Name()
		if !e.IsDir() || !agentID.MatchString(id) || (requested != "" && id != requested) || !matches(id) {
			continue
		}
		if root != "" {
			return "", errAmbiguous
		}
		root = id
	}
	return root, nil
}

var errAmbiguous = errors.New("multiple sessions match this terminal")

// Claude puts a metadata sidecar next to each agent log. Either can arrive
// first. Cursor uses the transcript ID as the filename. In both cases the
// directory belongs to exactly one parent conversation.
func fileSubagents(ctx context.Context, dir string, claude bool) (SubagentList, error) {
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return SubagentList{Supported: true}, nil
	}
	if err != nil || !info.IsDir() {
		return SubagentList{}, errors.New("invalid sub-agent directory")
	}
	var all []Subagent
	seen := map[string]bool{}
	err = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		stem, ok := strings.CutSuffix(entry.Name(), ".jsonl")
		if !ok && claude {
			stem, ok = strings.CutSuffix(entry.Name(), ".meta.json")
		}
		if !ok {
			return nil
		}
		id := stem
		if claude {
			id, ok = strings.CutPrefix(stem, "agent-")
		}
		if !ok || !agentID.MatchString(id) || seen[id] {
			return nil
		}
		seen[id] = true
		a := Subagent{ID: id, source: filepath.Join(filepath.Dir(path), stem+".jsonl")}
		if claude {
			base := filepath.Join(filepath.Dir(path), stem)
			var meta struct{ AgentType, Description, ParentAgentID string }
			if readMetadata(base+".meta.json", &meta) == nil {
				a.Name, a.Role, a.Parent = meta.Description, meta.AgentType, meta.ParentAgentID
			}
			a.State = lastAgentState(a.source)
		}
		all = append(all, a)
		return nil
	})
	// A parent with no retained log does not make a known child disappear.
	for i := range all {
		if !seen[all[i].Parent] {
			all[i].Parent = ""
		}
	}
	return SubagentTree("", all), err
}

func readMetadata(path string, v any) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return errors.New("invalid agent metadata")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(v)
}

func kimiSubagents(dir string) (SubagentList, error) {
	var session struct {
		Agents map[string]struct {
			ParentAgentID, Type, Name, LastTurnReason string
		}
	}
	if err := readMetadata(filepath.Join(dir, "state.json"), &session); err != nil {
		return SubagentList{}, err
	}
	var all []Subagent
	for id, entry := range session.Agents {
		if id == "main" {
			continue
		}
		a := Subagent{ID: id, source: filepath.Join(dir, "agents", id, "wire.jsonl"), Parent: entry.ParentAgentID, Name: entry.Name, Role: entry.Type, State: lifecycleState(entry.LastTurnReason)}
		all = append(all, a)
	}
	return SubagentTree("main", all), nil
}

func lifecycleState(status string) string {
	switch status {
	case "running":
		return "working"
	case "completed":
		return "done"
	case "cancelled", "canceled", "interrupted", "aborted":
		return "closed"
	case "error", "failed":
		return "error"
	}
	return ""
}

// A journal can end in a partially written record. Only explicit lifecycle
// events supply a state. An open Codex thread can also be idle.
func lastAgentState(path string) string {
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	_, tail, err := localTail(path, 16<<10)
	if err != nil {
		return ""
	}
	lines := bytes.Split(tail, []byte{'\n'})
	for i := len(lines) - 1; i >= 0; i-- {
		var record struct {
			Type    string
			Payload struct{ Type string }
			Message struct {
				Stop string `json:"stop_reason"`
			}
		}
		if json.Unmarshal(lines[i], &record) != nil {
			continue
		}
		switch record.Type {
		case "event_msg":
			switch record.Payload.Type {
			case "task_complete":
				return "done"
			case "turn_aborted":
				return "closed"
			case "task_started":
				return "working"
			}
		case "assistant":
			switch record.Message.Stop {
			case "end_turn", "stop_sequence":
				return "done"
			case "tool_use":
				return "working"
			}
			return ""
		case "user", "response_item":
			return ""
		}
	}
	return ""
}
