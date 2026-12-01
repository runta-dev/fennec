// Package owneragent answers the main channel (FEN-291). The main channel is
// not an agent session: every message the person posts (or burst of them)
// starts a fresh owner agent, a headless Claude Code with no built-in tools.
// It only has the tools below, served over MCP: `reply`, its answer in the
// channel, and `thread`, which files a Fennec thread, changes a thread's
// status or sends a follow-up to the agent working on a thread. Messages the
// person posts while it works interrupt it and are handed to it.
package owneragent

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"fennec/internal/board"
)

// Tools is what the owner agent can do; Author is the person it acts for:
// threads it files and follow-ups it sends are theirs.
type Tools struct {
	Store  board.Store
	Author string
}

const serverName = "fennec"

var toolList = []map[string]any{
	{
		"name":        "reply",
		"description": "Post a message to the person in the main channel. This is the only way the person sees anything you say: your plain text output is never shown. Use Markdown; keep it short.",
		"inputSchema": map[string]any{
			"type":                 "object",
			"properties":           map[string]any{"text": map[string]any{"type": "string", "description": "The message, in the person's language."}},
			"required":             []string{"text"},
			"additionalProperties": false,
		},
	},
	{
		"name": "thread",
		"description": "Act on Fennec threads (requests) for the person. action=create files a new thread in a project, and an agent starts working on it (needs project, title, body; optional tags, agent). " +
			"action=status changes a thread's status (needs ref and status: done = mark it done, reopen = reopen a done thread, retry = queue a failed or needs-you thread again). " +
			"action=follow_up sends a message to the agent working on a thread, as the person's reply (needs ref and text); a thread awaiting review or done goes back to work.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":  map[string]any{"type": "string", "enum": []string{"create", "status", "follow_up"}},
				"project": map[string]any{"type": "string", "description": "create: the project's id, key (e.g. FEN) or name."},
				"title":   map[string]any{"type": "string", "description": "create: a short title."},
				"body":    map[string]any{"type": "string", "description": "create: the request for the working agent, complete enough to act on without the main channel."},
				"tags":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "create: optional tag ids of the project."},
				"agent":   map[string]any{"type": "string", "description": "create: optional agent to take it (claude, codex, ...); empty uses the project's."},
				"ref":     map[string]any{"type": "string", "description": "status, follow_up: the thread, e.g. FEN-12."},
				"status":  map[string]any{"type": "string", "enum": []string{"done", "reopen", "retry"}},
				"text":    map[string]any{"type": "string", "description": "follow_up: the message for the thread's agent."},
				"images":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "create, follow_up: ids of images the person posted in the main channel, to give the thread's agent."},
			},
			"required":             []string{"action"},
			"additionalProperties": false,
		},
	},
}

// Call runs one tool and returns its text result.
func (t Tools) Call(name string, raw json.RawMessage) (string, error) {
	switch name {
	case "reply":
		var in struct{ Text string }
		if json.Unmarshal(raw, &in) != nil || strings.TrimSpace(in.Text) == "" {
			return "", errors.New("reply needs text")
		}
		if _, err := t.Store.PostMain("owner", in.Text, true); err != nil {
			return "", err
		}
		return "Posted to the main channel.", nil
	case "thread":
		var in struct {
			Action, Project, Title, Body, Agent, Ref, Status, Text string
			Tags, Images                                           []string
		}
		if json.Unmarshal(raw, &in) != nil {
			return "", errors.New("invalid arguments")
		}
		var images []board.Attachment
		for _, id := range in.Images {
			a, err := t.Store.MainAttachment(strings.TrimSpace(id))
			if err != nil {
				return "", fmt.Errorf("no image %q in the main channel", id)
			}
			images = append(images, a)
		}
		if len(images) > board.MaxAttachments {
			return "", fmt.Errorf("at most %d images", board.MaxAttachments)
		}
		return t.thread(in.Action, in.Project, in.Title, in.Body, in.Agent, in.Ref, in.Status, in.Text, in.Tags, images)
	}
	return "", fmt.Errorf("unknown tool %q", name)
}

func (t Tools) thread(action, project, title, body, agent, ref, status, text string, tags []string, images []board.Attachment) (string, error) {
	switch action {
	case "create":
		p, err := t.findProject(project)
		if err != nil {
			return "", err
		}
		title, body = strings.TrimSpace(title), strings.TrimSpace(body)
		if title == "" || body == "" {
			return "", errors.New("create needs a title and a body")
		}
		if agent != "" && !board.Agents[agent] {
			return "", fmt.Errorf("unknown agent %q", agent)
		}
		r, err := t.Store.CreateRequestWith(p.ID, t.Author, title, tags, body, images, board.Choice{Agent: agent})
		if err != nil {
			return "", fmt.Errorf("could not file the thread: %w", err)
		}
		return fmt.Sprintf("Filed %s-%d %q in %s; it is %s.", p.Key, r.Number, r.Title, p.Name, r.Status), nil
	case "status":
		p, n, err := t.Store.Find(strings.TrimSpace(ref))
		if err != nil {
			return "", fmt.Errorf("no thread %q", ref)
		}
		var r board.Request
		switch status {
		case "done":
			r, err = t.Store.Change(p.ID, n, nil, board.Resolved)
		case "reopen":
			r, err = t.Store.Change(p.ID, n, nil, board.NeedsYou)
		case "retry":
			r, err = t.Store.Retry(p.ID, n)
		default:
			return "", errors.New("status is done, reopen or retry")
		}
		if errors.Is(err, board.ErrConflict) {
			return "", fmt.Errorf("%s-%d is %s; %s does not apply to it", p.Key, n, r.Status, status)
		}
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s-%d is now %s.", p.Key, n, r.Status), nil
	case "follow_up":
		p, n, err := t.Store.Find(strings.TrimSpace(ref))
		if err != nil {
			return "", fmt.Errorf("no thread %q", ref)
		}
		if strings.TrimSpace(text) == "" {
			return "", errors.New("follow_up needs text")
		}
		r, err := t.Store.FollowUp(p.ID, n, t.Author, strings.TrimSpace(text), images)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Sent to %s-%d (%s).", p.Key, n, r.Status), nil
	}
	return "", errors.New("action is create, status or follow_up")
}

func (t Tools) findProject(name string) (board.Project, error) {
	name = strings.TrimSpace(name)
	projects, err := t.Store.Projects()
	if err != nil {
		return board.Project{}, err
	}
	for _, p := range projects {
		if p.ID == name || strings.EqualFold(p.Key, name) || strings.EqualFold(p.Name, name) {
			return p, nil
		}
	}
	return board.Project{}, fmt.Errorf("no project %q", name)
}

// ServeMCP serves the tools over MCP on stdio (newline-delimited JSON-RPC),
// for the owner agent's Claude Code.
func (t Tools) ServeMCP(in io.Reader, out io.Writer) error {
	enc := json.NewEncoder(out)
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	for sc.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil {
			continue
		}
		if len(req.ID) == 0 {
			continue // a notification
		}
		answer := func(result any) error {
			return enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		}
		var err error
		switch req.Method {
		case "initialize":
			var p struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			json.Unmarshal(req.Params, &p)
			if p.ProtocolVersion == "" {
				p.ProtocolVersion = "2025-06-18"
			}
			err = answer(map[string]any{
				"protocolVersion": p.ProtocolVersion,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": serverName, "version": "1"},
			})
		case "ping":
			err = answer(map[string]any{})
		case "tools/list":
			err = answer(map[string]any{"tools": toolList})
		case "tools/call":
			var p struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			json.Unmarshal(req.Params, &p)
			text, callErr := t.Call(p.Name, p.Arguments)
			if callErr != nil {
				text = callErr.Error()
			}
			err = answer(map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": callErr != nil})
		default:
			err = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "method not found"}})
		}
		if err != nil {
			return err
		}
	}
	return sc.Err()
}
