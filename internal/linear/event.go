package linear

import (
	"strings"
	"time"

	"fennec/internal/board"
	"fennec/internal/monitorutil"
)

type MessageData struct {
	Source      string   `json:"source"`
	Kind        string   `json:"kind"`
	MessageID   string   `json:"message_id"`
	ChannelID   string   `json:"channel_id,omitempty"`
	AuthorID    string   `json:"author_id,omitempty"`
	AuthorName  string   `json:"author_name,omitempty"`
	Link        string   `json:"link"`
	ReplyTo     string   `json:"reply_to,omitempty"`
	Attachments []string `json:"attachments,omitempty"`
}

type Event struct {
	monitorutil.Event
	Data MessageData `json:"data"`
}

func buildEvent(data MessageData, title, body string) Event {
	return buildEventAt(data, title, body, time.Time{})
}

func buildEventAt(data MessageData, title, body string, at time.Time) Event {
	detail := monitorutil.FormatUntrustedDetail("Linear", []monitorutil.Field{{Key: "author", Value: data.AuthorName}, {Key: "kind", Value: data.Kind}, {Key: "issue_id", Value: data.ReplyTo}, {Key: "link", Value: data.Link}}, title+"\n\n"+body)
	detail += "\n\nForward the original feedback, attachments and source link to this project channel. Reply directly as the user without asking for confirmation first; if anything is unclear, ask the external person directly."
	// FEN-795: kept in the external history by issue: the issue and its
	// comments are one conversation.
	message := board.ExternalMessage{Source: "linear", Kind: data.Kind, ConversationID: data.ReplyTo, Conversation: title,
		ID: data.MessageID, Author: data.AuthorName, AuthorID: data.AuthorID, Text: strings.TrimSpace(body), Link: data.Link, At: at}
	if data.Kind == "issue" {
		message.Text = strings.TrimSpace(title + "\n\n" + body)
	}
	return Event{Event: monitorutil.Event{Fire: "Linear: " + monitorutil.OneLine(title, 150), Key: "linear:" + data.Kind + ":" + data.MessageID, Link: data.Link, Detail: detail,
		Messages: []board.ExternalMessage{message}}, Data: data}
}
