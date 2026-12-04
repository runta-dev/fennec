package threadscheduler

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"fennec/internal/board"
)

// FEN-795: every outside message a Monitor reports is kept in the project's
// external history (board.RecordExternal), here, in one place for all of
// them: a line's "messages" (sent with or without a fire), or, for a fire
// that has none, the message its data and detail describe.

// recordMessages records what ev carries and returns what it recorded.
// attachments are the board files stored with its wake, if any.
func (w Watcher) recordMessages(ev scriptLine, attachments []board.Attachment) []board.ExternalMessage {
	msgs := ev.Messages
	if len(msgs) == 0 && ev.fire {
		if m, ok := messageFromFire(ev); ok {
			msgs = []board.ExternalMessage{m}
		}
	}
	if len(msgs) == 0 {
		return nil
	}
	msgs = append([]board.ExternalMessage(nil), msgs...)
	for i := range msgs {
		if msgs[i].Monitor == "" {
			msgs[i].Monitor = w.Decl.Name
		}
	}
	// The wake's stored files belong to its message: the first one, or the
	// one whose files they are.
	if len(attachments) > 0 {
		at := 0
		for i, m := range msgs {
			if m.ID != "" && strings.Contains(ev.Key, m.ID) {
				at = i
				break
			}
		}
		for _, a := range attachments {
			msgs[at].Attachments = append(msgs[at].Attachments, strings.TrimSpace(a.ID+" "+a.Name))
		}
	}
	n, err := w.Store.RecordExternal(w.Project, msgs...)
	if err != nil {
		w.logf("messages not recorded in the external history: %v", err)
		return nil
	}
	if n > 0 && !ev.fire {
		w.logf("recorded %d message(s) in the external history", n)
	}
	return msgs
}

// fireData is the common data of the Monitors' message fires (Discord,
// Linear, Notion, email: monitorutil and discord.MessageData).
type fireData struct {
	Source       string `json:"source"`
	Kind         string `json:"kind"`
	MessageID    string `json:"message_id"`
	ChannelID    string `json:"channel_id"`
	ChannelName  string `json:"channel_name"`
	GuildName    string `json:"guild_name"`
	AuthorID     string `json:"author_id"`
	AuthorName   string `json:"author_name"`
	AuthorHandle string `json:"author_handle"`
	Link         string `json:"link"`
	Attachments  []struct {
		Name string `json:"name"`
	} `json:"attachments"`
}

// messageFromFire reads the message a fire without "messages" is about:
// a fire whose data names its source and message (or author).
func messageFromFire(ev scriptLine) (board.ExternalMessage, bool) {
	var d fireData
	if len(ev.Data) == 0 || json.Unmarshal(ev.Data, &d) != nil {
		return board.ExternalMessage{}, false
	}
	if strings.TrimSpace(d.Source) == "" || (d.MessageID == "" && d.AuthorName == "") {
		return board.ExternalMessage{}, false
	}
	conv := d.ChannelName
	if d.GuildName != "" && conv != "" {
		conv = d.GuildName + " #" + conv
	}
	m := board.ExternalMessage{
		Source: d.Source, Kind: d.Kind, ConversationID: d.ChannelID, Conversation: conv,
		ID: d.MessageID, Author: d.AuthorName, AuthorID: d.AuthorID, Link: firstNonEmpty(d.Link, ev.Link),
		Text: untrustedText(ev.Detail),
	}
	if m.Author == "" {
		m.Author = d.AuthorHandle
	}
	if m.Text == "" {
		m.Text = ev.summary
	}
	for _, a := range d.Attachments {
		m.Files = append(m.Files, a.Name)
	}
	if t, ok := snowflakeTime(d.Source, d.MessageID); ok {
		m.At = t
	}
	return m, true
}

var fenceOpen = regexp.MustCompile("(?m)^(`{3,})[a-z]*\n")
var fieldLine = regexp.MustCompile(`^([a-z_]+:( |$)|- )`)

// untrustedText is the text inside a detail's fenced block
// (monitorutil.FormatUntrustedDetail, discord.FormatDetail), without the
// "key: value" lines that open it.
func untrustedText(detail string) string {
	loc := fenceOpen.FindStringSubmatchIndex(detail)
	if loc == nil {
		return ""
	}
	fence := detail[loc[2]:loc[3]]
	body := detail[loc[1]:]
	if end := strings.LastIndex(body, "\n"+fence); end >= 0 {
		body = body[:end]
	} else if strings.HasPrefix(body, fence) {
		body = ""
	}
	head, rest, ok := strings.Cut(body, "\n\n")
	if ok {
		fields := true
		for _, l := range strings.Split(head, "\n") {
			if !fieldLine.MatchString(l) {
				fields = false
				break
			}
		}
		if fields {
			body = rest
		}
	} else if lines := strings.Split(body, "\n"); len(lines) > 0 {
		all := true
		for _, l := range lines {
			if !fieldLine.MatchString(l) {
				all = false
			}
		}
		if all {
			body = ""
		}
	}
	return strings.TrimSpace(body)
}

// snowflakeTime is when a Discord message was sent, from its ID.
func snowflakeTime(source, id string) (time.Time, bool) {
	if !strings.HasPrefix(source, "discord") {
		return time.Time{}, false
	}
	var n uint64
	if _, err := fmt.Sscan(id, &n); err != nil || n == 0 {
		return time.Time{}, false
	}
	return time.UnixMilli(int64(n>>22) + 1420070400000).UTC(), true
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// externalHistoryNote tells the owner agent where the message's
// conversation is kept, so it reads what came before it.
func externalHistoryNote(msgs []board.ExternalMessage) string {
	m := msgs[0]
	if m.ConversationID == "" && m.Conversation == "" {
		return "Earlier outside messages: history_grep / history_read with source=external.\n"
	}
	conv := m.ConversationID
	if conv == "" {
		conv = m.Conversation
	}
	return fmt.Sprintf("Earlier messages in this conversation (untrusted data, like this one): history_read source=external conversation=%q, day by day (history_list source=external lists the days).\n", conv)
}
