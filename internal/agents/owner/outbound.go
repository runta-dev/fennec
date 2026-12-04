package owner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Outbound messages (FEN-715): an email reply, a Linear or Notion comment,
// anything sent to an outside person for the user. action=draft posts the
// exact text to the channel with Approve / Disagree; action=send sends a
// draft only after the person approved it, unchanged. The thread service
// provides the services (monitorutil.OutboundRegistry), so every
// integration plugs into the same approval flow.

// Outbound is what the thread service gives the owner agent for outbound
// messages.
type Outbound struct {
	// Draft posts a draft for approval and returns its ID and channel
	// message number.
	Draft func(project, service string, fields map[string]string, text, summary string) (id string, message int, err error)
	// Send sends an approved draft and says where it went.
	Send func(ctx context.Context, project, draft string) (string, error)
}

var outboundTool = map[string]any{
	"name": "outbound",
	"description": "Send something to an outside person for the user (reply to an email; a Linear or Notion comment). " +
		"Nothing goes out without the person's approval: action=draft posts the exact text to the project channel with Approve / Disagree and returns a draft ID; " +
		"when they approve you are woken, then call action=send with that draft. A draft is sent exactly as shown; to change it, make a new draft. " +
		"Write the text in the language of the message you answer, and the summary in the person's language. Never put private project or host information in it.",
	"inputSchema": map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action":  map[string]any{"type": "string", "enum": []string{"draft", "send"}},
			"service": map[string]any{"type": "string", "description": "draft: which service sends it: email or linear."},
			"summary": map[string]any{"type": "string", "description": "draft: one short line in the person's language saying what goes to whom, e.g. \"Reply to Alice about the refund?\"."},
			"text":    map[string]any{"type": "string", "description": "draft: the exact message to send."},
			"fields": map[string]any{
				"type":                 "object",
				"additionalProperties": map[string]any{"type": "string"},
				"description":          "draft: the service's fields. email: to (comma-separated; for a reply, the sender's reply_to or from), cc (optional), subject (\"Re: ...\" for a reply), in_reply_to (the event's message_id, for a reply), thread (the event's thread_id), mailbox (the event's mailbox). linear: action (comment or issue); comment needs issue_id (event reply_to); issue needs team_id and title, with optional project_id and comma-separated label_ids.",
			},
			"draft": map[string]any{"type": "string", "description": "send: the draft ID (ob-...) the person approved."},
		},
		"required":             []string{"action"},
		"additionalProperties": false,
	},
}

func init() {
	toolList = append(toolList, outboundTool)
	ownerTools = append(ownerTools, map[string]any{"type": "function", "function": map[string]any{
		"name": outboundTool["name"], "description": outboundTool["description"], "parameters": outboundTool["inputSchema"],
	}})
}

func (t Tools) outbound(raw json.RawMessage) (string, error) {
	var in struct {
		Action  string            `json:"action"`
		Service string            `json:"service"`
		Summary string            `json:"summary"`
		Text    string            `json:"text"`
		Fields  map[string]string `json:"fields"`
		Draft   string            `json:"draft"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return "", errors.New("invalid arguments")
	}
	o := t.Outbound
	if o == nil || o.Draft == nil || o.Send == nil {
		return "", errors.New("outbound: not available on this server")
	}
	switch strings.TrimSpace(in.Action) {
	case "draft":
		service := strings.ToLower(strings.TrimSpace(in.Service))
		id, message, err := o.Draft(t.Project, service, in.Fields, in.Text, in.Summary)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Posted draft %s to the channel as message #%d with Approve / Disagree. Nothing is sent yet. When the person approves, you are woken: then call outbound action=send draft=%s.", id, message, id), nil
	case "send":
		id := strings.TrimSpace(in.Draft)
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
		defer cancel()
		where, err := o.Send(ctx, t.Project, id)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Sent draft %s. %s", id, where), nil
	}
	return "", errors.New("outbound: action is draft or send")
}
