// Package owneragent answers the projects' main channels (FEN-291; one per
// project since FEN-298). A channel is not an agent session: every message the person posts (or burst of them)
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
// threads it files and follow-ups it sends are theirs. Project is the one
// the agent owns (FEN-298): it replies in that project's channel and acts
// on that project's threads only.
type Tools struct {
	Store   board.Store
	Author  string
	Project string
}

const serverName = "fennec"

var toolList = []map[string]any{
	{
		"name":        "reply",
		"description": "Post a message to the person in the project's channel. This is the only way the person sees anything you say: your plain text output is never shown. Use Markdown; keep it short.",
		"inputSchema": map[string]any{
			"type":                 "object",
			"properties":           map[string]any{"text": map[string]any{"type": "string", "description": "The message, in the person's language."}},
			"required":             []string{"text"},
			"additionalProperties": false,
		},
	},
	{
		"name": "thread",
		"description": "Act on this project's Fennec threads (requests) for the person. action=create files a new thread in the project, and an agent starts working on it (needs title, body; optional tags, agent). " +
			"action=status changes a thread's status (needs ref and status: done = mark it done, reopen = reopen a done thread, retry = queue a failed or needs-you thread again). " +
			"action=follow_up sends a message to the agent working on a thread, as the person's reply (needs ref and text); a thread awaiting review or done goes back to work. " +
			"action=answer answers the question or permission prompt a thread's agent is waiting on in its session, for the person (needs ref; answers: one entry per question, an option label or free text; for a permission prompt allow, plus text when denying).",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":  map[string]any{"type": "string", "enum": []string{"create", "status", "follow_up", "answer"}},
				"answers": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "answer: per question of the agent's question, in order: the chosen option's label (several labels joined with \" + \" for a multi-select), or the person's own words."},
				"allow":   map[string]any{"type": "boolean", "description": "answer, permission prompt: true allows it, false denies it."},
				"title":   map[string]any{"type": "string", "description": "create: a short title."},
				"body":    map[string]any{"type": "string", "description": "create: the request for the working agent, complete enough to act on without the main channel."},
				"tags":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "create: optional tag ids of the project."},
				"agent":   map[string]any{"type": "string", "description": "create: optional agent to take it (claude, codex, ...); empty uses the project's."},
				"ref":     map[string]any{"type": "string", "description": "status, follow_up, answer: the thread, e.g. FEN-12."},
				"status":  map[string]any{"type": "string", "enum": []string{"done", "reopen", "retry"}},
				"text":    map[string]any{"type": "string", "description": "follow_up: the message for the thread's agent. answer: what to do instead of a denied permission."},
				"images":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "create, follow_up: ids of images the person posted in the channel, to give the thread's agent."},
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
		if _, err := t.Store.PostMain(t.Project, "owner", in.Text, true); err != nil {
			return "", err
		}
		return "Posted to the channel.", nil
	case "thread":
		var in struct {
			Action, Title, Body, Agent, Ref, Status, Text string
			// Project is not in the schema; an agent that still names
			// another project is told it can't file there.
			Project               string
			Tags, Images, Answers []string
			Allow                 *bool
		}
		if json.Unmarshal(raw, &in) != nil {
			return "", errors.New("invalid arguments")
		}
		if in.Action == "answer" {
			return t.answer(in.Ref, in.Answers, in.Allow, in.Text)
		}
		if name := strings.TrimSpace(in.Project); name != "" {
			if p, err := t.Store.Project(t.Project); err != nil || (name != p.ID && !strings.EqualFold(name, p.Key) && !strings.EqualFold(name, p.Name)) {
				return "", fmt.Errorf("you can only act on this project's threads; %q has its own owner agent", name)
			}
		}
		var images []board.Attachment
		for _, id := range in.Images {
			a, err := t.Store.MainAttachment(t.Project, strings.TrimSpace(id))
			if err != nil {
				return "", fmt.Errorf("no image %q in the channel", id)
			}
			images = append(images, a)
		}
		if len(images) > board.MaxAttachments {
			return "", fmt.Errorf("at most %d images", board.MaxAttachments)
		}
		return t.thread(in.Action, in.Title, in.Body, in.Agent, in.Ref, in.Status, in.Text, in.Tags, images)
	}
	return "", fmt.Errorf("unknown tool %q", name)
}

func (t Tools) thread(action, title, body, agent, ref, status, text string, tags []string, images []board.Attachment) (string, error) {
	switch action {
	case "create":
		p, err := t.Store.Project(t.Project)
		if err != nil {
			return "", fmt.Errorf("no project %q", t.Project)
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
		p, n, err := t.find(ref)
		if err != nil {
			return "", err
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
		p, n, err := t.find(ref)
		if err != nil {
			return "", err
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
	return "", errors.New("action is create, status, follow_up or answer")
}

// answer answers the question a thread's agent waits on in its session
// (FEN-312): option labels become picks, anything else is the typed answer.
// The scheduler types it into the session, as a person's answer would be.
func (t Tools) answer(ref string, answers []string, allow *bool, text string) (string, error) {
	p, n, err := t.find(ref)
	if err != nil {
		return "", err
	}
	r, err := t.Store.Request(p.ID, n)
	if err != nil {
		return "", err
	}
	q := r.Question
	if !r.Asking() || !q.Answerable() {
		return "", fmt.Errorf("%s-%d is not waiting on a question in its session (it is %s); use follow_up", p.Key, n, r.Status)
	}
	a := board.Answer{Question: q.ID, Author: t.Author}
	if q.Kind == "permission" {
		if allow == nil {
			return "", errors.New("answer to a permission prompt needs allow")
		}
		a.Allow, a.Text = allow, strings.TrimSpace(text)
	} else {
		if len(answers) == 0 {
			return "", errors.New("answer needs answers, one per question")
		}
		var typed []string
		for i, item := range q.Items {
			if i >= len(answers) {
				break
			}
			picks, free := pickOptions(item, answers[i])
			a.Picks = append(a.Picks, picks)
			if free != "" {
				typed = append(typed, free)
			}
		}
		if len(q.Items) == 0 {
			typed = answers
		}
		a.Text = strings.Join(typed, "\n")
	}
	if _, err := t.Store.Answer(p.ID, n, a); err != nil {
		if errors.Is(err, board.ErrInvalid) {
			return "", errors.New("that answer doesn't fit the question: give an option label or words for every question")
		}
		if errors.Is(err, board.ErrConflict) {
			return "", fmt.Errorf("%s-%d's question changed or was already answered", p.Key, n)
		}
		return "", err
	}
	return fmt.Sprintf("Answered %s-%d; it goes into the agent's session.", p.Key, n), nil
}

// pickOptions maps an answer to option indexes when it names options (one,
// or several joined with " + " for a multi-select); otherwise it is free text.
func pickOptions(item board.QuestionItem, answer string) ([]int, string) {
	answer = strings.TrimSpace(answer)
	parts := []string{answer}
	if item.MultiSelect {
		parts = strings.Split(answer, " + ")
	}
	var picks []int
	for _, part := range parts {
		found := -1
		for k, o := range item.Options {
			if sameLabel(part, o.Label) {
				found = k
				break
			}
		}
		if found < 0 {
			return nil, answer
		}
		picks = append(picks, found)
	}
	return picks, ""
}

// find resolves a reference to one of the project's threads; another
// project's threads belong to its own owner agent.
func (t Tools) find(ref string) (board.Project, int, error) {
	p, n, err := t.Store.Find(strings.TrimSpace(ref))
	if err != nil {
		return p, n, fmt.Errorf("no thread %q", ref)
	}
	if p.ID != t.Project {
		return p, n, fmt.Errorf("%s is in project %s, which has its own owner agent; ask there", strings.TrimSpace(ref), p.Name)
	}
	return p, n, nil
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

// sameLabel compares an answer with an option label, ignoring case and a
// trailing note in parentheses ("1 (Recommended)" matches "1").
func sameLabel(answer, label string) bool {
	answer, label = strings.TrimSpace(answer), strings.TrimSpace(label)
	if strings.EqualFold(answer, label) {
		return true
	}
	if i := strings.LastIndex(label, " ("); i > 0 && strings.HasSuffix(label, ")") {
		return strings.EqualFold(answer, strings.TrimSpace(label[:i]))
	}
	return false
}
