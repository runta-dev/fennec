package monitorutil

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"fennec/internal/board"
)

// Outbound drafts (FEN-715). Whatever Fennec sends to an outside person on
// the user's behalf (an email reply, a Linear or Notion comment) is first
// posted to the project channel as the exact text, with Approve / Disagree.
// Only an approved draft can be sent, once, unchanged: the sender reads the
// stored draft, never text from the agent at send time.

// OutboundField is one header line of a draft (To, Subject, Issue…), in the
// order shown.
type OutboundField struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// OutboundDraft is a message waiting for the person's approval.
type OutboundDraft struct {
	ID      string `json:"id"`
	Project string `json:"project"`
	// Service names the sender: "email", "linear", "notion".
	Service string `json:"service"`
	// Fields are shown above the text; Target carries what the sender needs
	// and is not shown (message IDs, thread IDs).
	Fields []OutboundField   `json:"fields,omitempty"`
	Target map[string]string `json:"target,omitempty"`
	Text   string            `json:"text"`
	// Message is the channel message that shows it with the buttons.
	Message int       `json:"message"`
	Digest  string    `json:"digest"`
	Created time.Time `json:"created"`
	// Sending is set while a send runs, Sent once it went out.
	Sending *time.Time `json:"sending,omitempty"`
	Sent    *time.Time `json:"sent,omitempty"`
	Result  string     `json:"result,omitempty"`
	Error   string     `json:"error,omitempty"`
}

var (
	// ErrOutboundPending: the person has not answered yet.
	ErrOutboundPending = errors.New("the person has not approved this draft yet")
	// ErrOutboundDeclined: the person turned it down; it can never be sent.
	ErrOutboundDeclined = errors.New("the person turned this draft down; it was not sent")
	// ErrOutboundSent: it already went out (or a send is running).
	ErrOutboundSent = errors.New("this draft was already sent")
)

// OutboundTextMax caps a draft's text, so the whole of it fits in the
// channel message the person approves.
const OutboundTextMax = 12000

// OutboundDir keeps a project's drafts on the cloud computer only (the
// board replicates to Macs; drafts carry addresses and message IDs).
func OutboundDir(home, project string) string {
	return filepath.Join(home, ".fen", "outbound", project)
}

func outboundPath(home, project, id string) string {
	return filepath.Join(OutboundDir(home, project), id+".json")
}

func (d OutboundDraft) digest() string {
	h := sha256.New()
	enc := json.NewEncoder(h)
	_ = enc.Encode([]any{d.Project, d.Service, d.Fields, d.Target, d.Text})
	return hex.EncodeToString(h.Sum(nil))
}

// RenderOutboundPreview is the channel message: the one-line question, the
// fields, and the full text quoted.
func RenderOutboundPreview(summary string, d OutboundDraft) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(summary))
	b.WriteString("\n\n")
	for _, f := range d.Fields {
		if strings.TrimSpace(f.Value) == "" {
			continue
		}
		fmt.Fprintf(&b, "**%s:** %s  \n", OneLine(f.Key, 40), escapeMarkdownLine(OneLine(f.Value, 300)))
	}
	b.WriteString("\n")
	for _, line := range strings.Split(strings.TrimRight(d.Text, "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			b.WriteString(">\n")
			continue
		}
		b.WriteString("> ")
		b.WriteString(line)
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func escapeMarkdownLine(s string) string {
	return strings.NewReplacer("<", "&lt;", ">", "&gt;", "*", "\\*", "_", "\\_", "`", "\\`").Replace(s)
}

// OutboundBoard is the part of the board drafts use (board.Store has it).
type OutboundBoard interface {
	PostForm(project, question string, form board.MessageForm) (board.MainMessage, error)
	Main(project string) (board.MainChannel, error)
}

// PrepareOutbound saves d under home and posts it to the project channel
// for approval. summary is one line in the person's language, e.g.
// "Reply to Alice?".
func PrepareOutbound(store OutboundBoard, home string, d OutboundDraft, summary string) (OutboundDraft, error) {
	d.Project = strings.TrimSpace(d.Project)
	d.Service = strings.TrimSpace(d.Service)
	d.Text = strings.TrimSpace(d.Text)
	summary = strings.TrimSpace(summary)
	switch {
	case d.Project == "" || d.Service == "":
		return d, errors.New("outbound: project and service are required")
	case d.Text == "":
		return d, errors.New("outbound: the text to send is empty")
	case utf8.RuneCountInString(d.Text) > OutboundTextMax || len(d.Text) > board.OutboundPreviewMax-2000:
		return d, fmt.Errorf("outbound: the text is too long to show in full (at most %d characters); shorten it", OutboundTextMax)
	case summary == "" || strings.Contains(summary, "\n") || utf8.RuneCountInString(summary) > 200:
		return d, errors.New("outbound: summary must be one short line in the person's language, e.g. what is sent to whom")
	}
	id := make([]byte, 6)
	if _, err := rand.Read(id); err != nil {
		return d, err
	}
	d.ID = "ob-" + hex.EncodeToString(id)
	d.Created = time.Now().UTC()
	d.Sending, d.Sent, d.Result, d.Error = nil, nil, "", ""
	d.Digest = d.digest()
	if err := saveOutbound(home, d); err != nil {
		return d, err
	}
	msg, err := store.PostForm(d.Project, RenderOutboundPreview(summary, d), board.MessageForm{Kind: "decision", Outbound: d.ID})
	if err != nil {
		_ = os.Remove(outboundPath(home, d.Project, d.ID))
		return d, err
	}
	d.Message = msg.ID
	return d, saveOutbound(home, d)
}

// LoadOutbound reads a draft.
func LoadOutbound(home, project, id string) (OutboundDraft, error) {
	var d OutboundDraft
	if !validDraftID(id) {
		return d, errors.New("outbound: unknown draft")
	}
	data, err := os.ReadFile(outboundPath(home, project, id))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return d, errors.New("outbound: unknown draft")
		}
		return d, err
	}
	if err := json.Unmarshal(data, &d); err != nil {
		return d, err
	}
	return d, nil
}

func validDraftID(id string) bool {
	if !strings.HasPrefix(id, "ob-") || len(id) != 15 {
		return false
	}
	_, err := hex.DecodeString(id[3:])
	return err == nil
}

func saveOutbound(home string, d OutboundDraft) error {
	dir := OutboundDir(home, d.Project)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".draft-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), outboundPath(home, d.Project, d.ID))
}

// ClaimOutbound returns the draft for sending once the person approved its
// message, and marks it as sending so a second call cannot send it again.
// Call FinishOutbound afterwards.
func ClaimOutbound(store OutboundBoard, home, project, id string) (OutboundDraft, error) {
	unlock, err := lockOutbound(home, project, id)
	if err != nil {
		return OutboundDraft{}, err
	}
	defer unlock()
	d, err := LoadOutbound(home, project, id)
	if err != nil {
		return d, err
	}
	if d.Project != project || d.Digest == "" || d.Digest != d.digest() {
		return d, errors.New("outbound: the draft changed after it was shown; make a new draft")
	}
	if d.Sent != nil {
		return d, ErrOutboundSent
	}
	if d.Sending != nil {
		return d, fmt.Errorf("outbound: a send of this draft started at %s and did not finish; check whether it went out before drafting it again", d.Sending.Format(time.RFC3339))
	}
	channel, err := store.Main(project)
	if err != nil {
		return d, err
	}
	var form *board.MessageForm
	for i := range channel.Messages {
		m := channel.Messages[i]
		if m.ID == d.Message && m.Form != nil && m.Form.Outbound == d.ID && m.Agent {
			summary := strings.SplitN(m.Body, "\n\n", 2)[0]
			if m.Body != RenderOutboundPreview(summary, d) {
				return d, errors.New("outbound: the preview changed after it was shown; make a new draft")
			}
			form = m.Form
		}
	}
	if form == nil {
		return d, errors.New("outbound: the approval message for this draft is gone; make a new draft")
	}
	switch {
	case form.State == "submitted" && form.Response != nil && form.Response.Action == "approve":
	case form.State == "submitted" || form.State == "closed":
		return d, ErrOutboundDeclined
	default:
		return d, ErrOutboundPending
	}
	now := time.Now().UTC()
	d.Sending = &now
	return d, saveOutbound(home, d)
}

// FinishOutbound records the result of a send. A failed send releases the
// claim so the same approved draft can be retried.
func FinishOutbound(home string, d OutboundDraft, result string, sendErr error) error {
	unlock, err := lockOutbound(home, d.Project, d.ID)
	if err != nil {
		return err
	}
	defer unlock()
	cur, err := LoadOutbound(home, d.Project, d.ID)
	if err != nil {
		return err
	}
	if sendErr != nil {
		cur.Sending = nil
		cur.Error = OneLine(sendErr.Error(), 500)
		return saveOutbound(home, cur)
	}
	now := time.Now().UTC()
	cur.Sent, cur.Sending, cur.Result, cur.Error = &now, nil, OneLine(result, 500), ""
	return saveOutbound(home, cur)
}

func lockOutbound(home, project, id string) (func(), error) {
	if !validDraftID(id) {
		return nil, errors.New("outbound: unknown draft")
	}
	dir := OutboundDir(home, project)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, id+".lock")
	deadline := time.Now().Add(10 * time.Second)
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			f.Close()
			return func() { os.Remove(path) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		if info, serr := os.Stat(path); serr == nil && time.Since(info.ModTime()) > 2*time.Minute {
			os.Remove(path)
			continue
		}
		if time.Now().After(deadline) {
			return nil, errors.New("outbound: draft is busy")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// OutboundSender is one service that sends approved drafts.
type OutboundSender struct {
	// Draft validates the owner agent's fields and builds the draft.
	Draft func(project string, fields map[string]string, text string) (OutboundDraft, error)
	// Send sends an approved draft (claiming it with ClaimOutbound) and
	// says where it went.
	Send func(ctx context.Context, home, project, draft string) (string, error)
}

// OutboundRegistry is every service that can send for the user, the
// owner agent's outbound tool behind one approval flow (FEN-715): email
// now, Linear and Notion by adding their sender.
type OutboundRegistry struct {
	Home    string
	Board   OutboundBoard
	Senders map[string]OutboundSender
}

// Services lists the registered service names.
func (r OutboundRegistry) Services() []string {
	names := make([]string, 0, len(r.Senders))
	for name := range r.Senders {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Draft builds a draft with the service's sender and posts it for approval.
func (r OutboundRegistry) Draft(project, service string, fields map[string]string, text, summary string) (string, int, error) {
	s, ok := r.Senders[service]
	if !ok || s.Draft == nil {
		return "", 0, fmt.Errorf("outbound: unknown service %q (available: %s)", service, strings.Join(r.Services(), ", "))
	}
	d, err := s.Draft(project, fields, text)
	if err != nil {
		return "", 0, err
	}
	d.Project, d.Service = project, service
	d, err = PrepareOutbound(r.Board, r.Home, d, summary)
	if err != nil {
		return "", 0, err
	}
	return d.ID, d.Message, nil
}

// Send sends an approved draft with the sender of its service.
func (r OutboundRegistry) Send(ctx context.Context, project, id string) (string, error) {
	d, err := LoadOutbound(r.Home, project, id)
	if err != nil {
		return "", err
	}
	s, ok := r.Senders[d.Service]
	if !ok || s.Send == nil {
		return "", fmt.Errorf("outbound: %s cannot be sent from this server", d.Service)
	}
	where, err := s.Send(ctx, r.Home, project, id)
	if err == nil {
		recordSent(r.Board, d, where)
	}
	return where, err
}

// externalRecorder is the board's external history (board.Store has it).
type externalRecorder interface {
	RecordExternal(project string, msgs ...board.ExternalMessage) (int, error)
}

// recordSent keeps a sent draft in the project's external history
// (FEN-795), in the conversation it answers: the email thread, the Linear
// issue.
func recordSent(b OutboundBoard, d OutboundDraft, where string) {
	rec, ok := b.(externalRecorder)
	if !ok {
		return
	}
	conv := ""
	for _, k := range []string{"thread", "thread_id", "issue_id", "page_id", "discussion_id"} {
		if v := strings.TrimSpace(d.Target[k]); v != "" {
			conv = v
			break
		}
	}
	m := board.ExternalMessage{Source: d.Service, Kind: "reply", ConversationID: conv, ID: "outbound:" + d.ID,
		Author: "the person", Text: d.Text, Outgoing: true, By: board.ExternalByFennec}
	if d.Service == "email" {
		m.Conversation = d.Target["subject"]
	}
	if strings.HasPrefix(strings.TrimSpace(where), "http") {
		m.Link = strings.Fields(where)[0]
	}
	if _, err := rec.RecordExternal(d.Project, m); err != nil {
		log.Printf("outbound %s: external history: %v", d.ID, err)
	}
}
