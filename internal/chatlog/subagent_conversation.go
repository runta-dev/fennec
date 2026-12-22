package chatlog

import (
	"strings"
	"unicode/utf8"
)

// Only a selected child's visible messages travel with a sidebar refresh.
// Do not return raw records, images, tool arguments, or filesystem paths.
type SubagentConversation struct {
	ID        string            `json:"id"`
	Messages  []SubagentMessage `json:"messages,omitempty"`
	Truncated bool              `json:"truncated,omitempty"`
	bytes     int
}

type SubagentMessage struct {
	Kind   string `json:"kind"`
	Author string `json:"author,omitempty"`
	Text   string `json:"text"`
}

// Keep recent messages within a single resident-channel response.
func (v *SubagentConversation) Add(kind, author, text string) {
	const maxBytes = 128 << 10
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if len(text) > maxBytes {
		text = text[len(text)-maxBytes:]
		for len(text) > 0 && !utf8.RuneStart(text[0]) {
			text = text[1:]
		}
		v.Truncated = true
	}
	v.Messages = append(v.Messages, SubagentMessage{kind, label(author), text})
	v.bytes += len(text)
	for v.bytes > maxBytes || len(v.Messages) > 256 {
		v.Truncated = true
		v.bytes -= len(v.Messages[0].Text)
		v.Messages = v.Messages[1:]
	}
}
