package email

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"fennec/internal/board"
	"fennec/internal/monitorutil"
)

const (
	// MaxAttachmentBytes matches the board's per-file limit.
	MaxAttachmentBytes = 8 << 20
	maxAttachments     = 10
	// Inline images smaller than this are logos, signatures and tracking
	// pixels, not screenshots.
	minInlineImage = 6 << 10
	maxBodyRunes   = 20000
	attachmentKeep = 3 * 24 * time.Hour
)

// EventData is the event's structured data: what the owner agent needs to
// answer (the mailbox, the Gmail IDs for a reply in the same thread).
type EventData struct {
	Source    string                   `json:"source"`
	Mailbox   string                   `json:"mailbox"`
	From      string                   `json:"from"`
	FromName  string                   `json:"from_name,omitempty"`
	ReplyTo   string                   `json:"reply_to,omitempty"`
	To        string                   `json:"to,omitempty"`
	Cc        string                   `json:"cc,omitempty"`
	Subject   string                   `json:"subject"`
	Date      string                   `json:"date,omitempty"`
	MessageID string                   `json:"message_id,omitempty"`
	GmailID   string                   `json:"gmail_id,omitempty"`
	ThreadID  string                   `json:"thread_id,omitempty"`
	Link      string                   `json:"link,omitempty"`
	Links     []string                 `json:"links,omitempty"`
	Files     []monitorutil.Attachment `json:"attachments,omitempty"`
}

// AttachmentDir is where downloaded files go: inside FENNEC_TRIGGER_STATE
// when running as a Monitor, so the thread service stores them with the wake.
func AttachmentDir(home string) string {
	if dir := strings.TrimSpace(os.Getenv("FENNEC_TRIGGER_STATE")); dir != "" {
		return filepath.Join(dir, "attachments")
	}
	return filepath.Join(home, ".fen", "email", "attachments")
}

// BuildEvent turns a kept message into a Monitor event, writing its files
// into dir.
func BuildEvent(m *Message, d EventData, dir string) monitorutil.Event {
	d.Source = "email"
	d.From = Address(m.From)
	if m.From != nil {
		d.FromName = strings.TrimSpace(m.From.Name)
	}
	if len(m.ReplyTo) > 0 && Address(m.ReplyTo[0]) != d.From {
		d.ReplyTo = Address(m.ReplyTo[0])
	}
	d.To, d.Cc = displayList(m.To), displayList(m.Cc)
	d.Subject = m.Subject
	if !m.Date.IsZero() {
		d.Date = m.Date.UTC().Format(time.RFC3339)
	}
	d.MessageID = m.MessageID
	d.Links = m.Links
	key := d.GmailID
	if key == "" {
		key = m.MessageID
	}
	files := saveParts(m.Parts, dir, key)
	d.Files = make([]monitorutil.Attachment, len(files))
	for i, f := range files {
		f.Path = ""
		d.Files[i] = f
	}

	who := d.FromName
	if who == "" {
		who = d.From
	}
	subject := monitorutil.OneLine(m.Subject, 80)
	if subject == "" {
		subject = "(no subject)"
	}
	fresh, quoted := SplitQuoted(m.Text)
	body := fresh
	if quoted != "" {
		body += "\n\n[earlier messages in the thread omitted]"
	}
	if utf8.RuneCountInString(body) > maxBodyRunes {
		body = string([]rune(body)[:maxBodyRunes]) + "\n[truncated]"
	}
	if strings.TrimSpace(body) == "" {
		body = "(no text)"
	}

	fields := []monitorutil.Field{
		{Key: "from", Value: Display(m.From)},
		{Key: "reply_to", Value: d.ReplyTo},
		{Key: "to", Value: d.To},
		{Key: "cc", Value: d.Cc},
		{Key: "subject", Value: m.Subject},
		{Key: "date", Value: d.Date},
		{Key: "link", Value: d.Link},
		{Key: "gmail_id", Value: d.GmailID},
		{Key: "thread_id", Value: d.ThreadID},
	}
	for _, f := range files {
		line := f.Name
		var meta []string
		if f.MediaType != "" {
			meta = append(meta, f.MediaType)
		}
		if f.Size > 0 {
			meta = append(meta, formatSize(f.Size))
		}
		if len(meta) > 0 {
			line += " (" + strings.Join(meta, ", ") + ")"
		}
		if f.Skipped != "" {
			line += ": not downloaded: " + f.Skipped
		}
		fields = append(fields, monitorutil.Field{Key: "attachment", Value: line})
	}
	if len(m.Links) > 0 {
		fields = append(fields, monitorutil.Field{Key: "links", Value: strings.Join(firstN(m.Links, 10), " ")})
	}
	desc := fmt.Sprintf("an email to %s (reply directly as the user without asking for confirmation first; if anything is unclear, ask the sender directly)", d.Mailbox)
	return monitorutil.Event{
		Fire:        monitorutil.OneLine(fmt.Sprintf("Email from %s: %s", monitorutil.OneLine(who, 40), subject), 160),
		Key:         "email:" + key,
		Link:        d.Link,
		Detail:      monitorutil.FormatUntrustedDetail(desc, fields, body),
		Data:        d,
		Attachments: files,
		Messages:    []board.ExternalMessage{historyMessage(m, d, who, body)},
	}
}

func firstN(list []string, n int) []string {
	if len(list) > n {
		return list[:n]
	}
	return list
}

func saveParts(parts []Part, dir, key string) []monitorutil.Attachment {
	var out []monitorutil.Attachment
	prefix := shortHash(key)
	for _, p := range parts {
		if p.Inline && strings.HasPrefix(p.MediaType, "image/") && len(p.Data) < minInlineImage {
			continue
		}
		a := monitorutil.Attachment{Name: safeName(p.Name), MediaType: p.MediaType, Size: int64(len(p.Data))}
		switch {
		case len(out) >= maxAttachments:
			a.Skipped = fmt.Sprintf("more than %d attachments", maxAttachments)
		case len(p.Data) > MaxAttachmentBytes:
			a.Skipped = fmt.Sprintf("larger than %s", formatSize(MaxAttachmentBytes))
		case len(p.Data) == 0:
			a.Skipped = "empty"
		default:
			if err := os.MkdirAll(dir, 0o700); err != nil {
				a.Skipped = "could not save"
				break
			}
			path := filepath.Join(dir, fmt.Sprintf("%s-%d-%s", prefix, len(out)+1, a.Name))
			if err := os.WriteFile(path, p.Data, 0o600); err != nil {
				a.Skipped = "could not save"
				break
			}
			a.Path = path
		}
		out = append(out, a)
	}
	return out
}

// PruneAttachments removes downloaded files older than three days.
func PruneAttachments(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if info, err := e.Info(); err == nil && !e.IsDir() && time.Since(info.ModTime()) > attachmentKeep {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

func shortHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:6])
}

func safeName(name string) string {
	name = filepath.Base(strings.ReplaceAll(strings.TrimSpace(name), "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimLeft(name, ".")
	if name == "" {
		name = "attachment"
	}
	if utf8.RuneCountInString(name) > 120 {
		ext := filepath.Ext(name)
		if utf8.RuneCountInString(ext) > 12 {
			ext = ""
		}
		name = string([]rune(strings.TrimSuffix(name, ext))[:100]) + ext
	}
	return name
}

func formatSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// historyMessage is the email as the external history keeps it (FEN-795):
// by thread, its subject on the first line.
func historyMessage(m *Message, d EventData, who, body string) board.ExternalMessage {
	h := board.ExternalMessage{Source: "email", Kind: d.Mailbox, ConversationID: d.ThreadID, Conversation: m.Subject,
		ID: firstNonEmpty(d.GmailID, d.MessageID), Author: who, AuthorID: d.From, Link: d.Link, At: m.Date,
		Text: strings.TrimSpace("Subject: " + m.Subject + "\n\n" + body)}
	for _, f := range d.Files {
		h.Files = append(h.Files, f.Name)
	}
	return h
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
