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
	"name":        "outbound",
	"description": "Send outbound message (email/linear) with approval: action=draft posts Approve/Disagree card; after approval call action=send with draft ID (sent unchanged). Text in recipient's language, summary in person's language; no private project/host info.",
	"inputSchema": map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action":  map[string]any{"type": "string", "enum": []string{"draft", "send"}},
			"service": map[string]any{"type": "string", "description": "draft: email or linear."},
			"summary": map[string]any{"type": "string", "description": "draft: one-line summary (person's language)."},
			"text":    map[string]any{"type": "string", "description": "draft: exact outbound text."},
			"fields": map[string]any{
				"type":                 "object",
				"additionalProperties": map[string]any{"type": "string"},
				"description":          "draft: email={to,cc?,subject,in_reply_to?,thread?,mailbox?}; linear={action:comment|issue,issue_id|team_id+title,project_id?,label_ids?}.",
			},
			"draft": map[string]any{"type": "string", "description": "send: approved draft ID (ob-...)."},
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
