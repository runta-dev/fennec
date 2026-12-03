package linear

import "fennec/internal/monitorutil"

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
	detail := monitorutil.FormatUntrustedDetail("Linear", []monitorutil.Field{{Key: "author", Value: data.AuthorName}, {Key: "kind", Value: data.Kind}, {Key: "issue_id", Value: data.ReplyTo}, {Key: "link", Value: data.Link}}, title+"\n\n"+body)
	detail += "\n\nForward the original feedback, attachments and source link to this project channel. Before replying or creating an external issue, use outbound action=draft service=linear to show the exact destination and content. Use action=send only after the person approves the channel decision. The CLI equivalents are linear draft and linear send."
	return Event{Event: monitorutil.Event{Fire: "Linear: " + monitorutil.OneLine(title, 150), Key: "linear:" + data.Kind + ":" + data.MessageID, Link: data.Link, Detail: detail}, Data: data}
}
