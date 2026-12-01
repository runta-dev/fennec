package board

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Origin is what the person asked for, in their own words, when the owner
// agent filed a thread from the project's channel (FEN-330). The thread's
// first message is the body the owner agent wrote for the working agent;
// Origin keeps the person's messages next to it, so a client can show what
// was actually asked. Threads filed any other way have none: their first
// message is already the person's own text.
type Origin struct {
	Author string `json:"author,omitempty"`
	// Body is the person's messages, verbatim, joined by blank lines.
	Body        string       `json:"body"`
	Attachments []Attachment `json:"attachments,omitempty"`
	// Channel is where it was said ("main", the project's channel), and
	// Messages the IDs of those messages in it.
	Channel  string    `json:"channel,omitempty"`
	Messages []int     `json:"messages,omitempty"`
	At       time.Time `json:"at"`
}

// OriginChannel names the project's channel in Origin.Channel.
const OriginChannel = "main"

// snippetRunes caps Summary.Snippet.
const snippetRunes = 200

// MainOrigin builds a thread's Origin from the person's messages ids in the
// project's channel. Only the person's own messages count; an empty ids
// list is ErrInvalid.
func (s Store) MainOrigin(project string, ids []int) (*Origin, error) {
	if len(ids) == 0 {
		return nil, ErrInvalid
	}
	c, err := s.Main(project)
	if err != nil {
		return nil, err
	}
	byID := map[int]MainMessage{}
	for _, m := range c.Messages {
		byID[m.ID] = m
	}
	o := &Origin{Channel: OriginChannel}
	var parts []string
	seen := map[int]bool{}
	for _, id := range ids {
		m, ok := byID[id]
		if !ok || m.Agent || m.System {
			return nil, fmt.Errorf("message %d is not the person's in the channel: %w", id, ErrNotFound)
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		if o.Author == "" {
			o.Author = m.Author
		}
		if o.At.IsZero() || m.At.Before(o.At) {
			o.At = m.At
		}
		o.Messages = append(o.Messages, id)
		if body := strings.TrimSpace(m.Body); body != "" {
			parts = append(parts, body)
		}
		for _, a := range m.Attachments {
			if len(o.Attachments) < MaxAttachments && s.HasAttachment(a) {
				o.Attachments = append(o.Attachments, a)
			}
		}
	}
	o.Body = strings.Join(parts, "\n\n")
	if len(o.Body) > maxBody {
		cut := maxBody
		for cut > 0 && !utf8.RuneStart(o.Body[cut]) {
			cut--
		}
		o.Body = o.Body[:cut]
	}
	return o, nil
}

// requestSnippet is the one line a list shows for what a request is about:
// the person's own words when the owner agent kept them, else the request's
// first message.
func requestSnippet(r Request) string {
	text := ""
	if r.Origin != nil {
		text = r.Origin.Body
	}
	if strings.TrimSpace(text) == "" && len(r.Messages) > 0 {
		text = r.Messages[0].Body
	}
	// A typed request's first line was its title: the snippet is the rest.
	title := strings.Join(strings.Fields(r.Title), " ")
	if first, rest, ok := strings.Cut(strings.TrimSpace(text), "\n"); ok && strings.Join(strings.Fields(first), " ") == title {
		text = rest
	}
	text = strings.Join(strings.Fields(text), " ")
	if text == title {
		return "" // a request whose body is only its title says nothing more
	}
	if rs := []rune(text); len(rs) > snippetRunes {
		text = string(rs[:snippetRunes]) + "…"
	}
	return text
}
