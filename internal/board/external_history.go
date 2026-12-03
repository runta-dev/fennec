package board

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// External message history (FEN-795): every message a Monitor receives from
// an outside channel (Discord server, bot and personal DMs, Linear, Notion,
// GitHub, email), and every reply sent there for the person, kept per day
// like the channel's history (FEN-310) so the owner agent can look up what
// came before the one message a wake hands it.
//
// Records are the source of truth: external/records/YYYY-MM-DD.jsonl, one
// ExternalMessage per line, by the day in the person's time zone. The text
// beside them, external/days/YYYY-MM-DD, is what the owner agent's
// history tools read (source=external). Everything in them is untrusted
// outside text: it is only ever read as data, and it never leaves the
// cloud computer (no client API serves it).

// ExternalMessage is one message in or out of an outside channel. It is
// also the Monitor protocol's "messages" item: a script line may carry
// them with or without a fire.
type ExternalMessage struct {
	// Source is the service: discord, discord_web, linear, notion, github,
	// email.
	Source string `json:"source"`
	// Kind is the source's own kind (dm, personal_dm, keyword, comment...).
	Kind string `json:"kind,omitempty"`
	// ConversationID identifies the conversation inside the source: a
	// Discord channel, thread or DM; a Linear issue; an email thread.
	ConversationID string `json:"conversation_id,omitempty"`
	// Conversation is its name for people ("Runta #feedback", "xieydd, Qiqi").
	Conversation string `json:"conversation,omitempty"`
	ID           string `json:"id,omitempty"`
	Author       string `json:"author,omitempty"`
	AuthorID     string `json:"author_id,omitempty"`
	Text         string `json:"text,omitempty"`
	Link         string `json:"link,omitempty"`
	// Files are the names of the message's attachments; Attachments the
	// board IDs of the ones stored with the wake.
	Files       []string `json:"files,omitempty"`
	Attachments []string `json:"attachments,omitempty"`
	// Outgoing: sent for the person (by the owner agent or by the person
	// themselves on that account), not received.
	Outgoing bool `json:"outgoing,omitempty"`
	// By says who wrote an outgoing message (FEN-818): ExternalByFennec
	// (Fennec sent it for the person) or ExternalByPerson (the person typed
	// it by hand on their own account); "" when the source can't tell.
	By string `json:"by,omitempty"`
	// At is when the message was sent; zero means when it was recorded.
	At time.Time `json:"at"`
	// Monitor is the Monitor that saw it ("" for a reply the owner agent
	// sent).
	Monitor string `json:"monitor,omitempty"`
}

// Who wrote an outgoing message (ExternalMessage.By).
const (
	ExternalByFennec = "fennec"
	ExternalByPerson = "person"
)

const (
	externalMaxText  = 16000
	externalMaxField = 300
	// ExternalPerCall caps the messages one script line may record.
	ExternalPerCall = 200
)

// ExternalDir is the project's external message history.
func (s Store) ExternalDir(project string) string {
	return filepath.Join(s.MainDir(project), "external")
}

// ExternalHistoryDir holds its day files, which the history tools read.
func (s Store) ExternalHistoryDir(project string) string {
	return filepath.Join(s.ExternalDir(project), "days")
}

func (s Store) externalRecords(project string) string {
	return filepath.Join(s.ExternalDir(project), "records")
}

// key identifies a message for de-duplication: its source, conversation
// and ID, or, without an ID, what it says and when.
func (m ExternalMessage) key() string {
	if m.ID != "" {
		return m.Source + "\x00" + m.ConversationID + "\x00" + m.ID
	}
	h := sha256.Sum256([]byte(m.Author + "\x00" + m.Text + "\x00" + m.At.UTC().Format(time.RFC3339)))
	return m.Source + "\x00" + m.ConversationID + "\x00#" + hex.EncodeToString(h[:8])
}

func clipField(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > externalMaxField {
		cut := externalMaxField
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut] + "…"
	}
	return s
}

// normalize cleans m and says whether it is worth keeping.
func (m *ExternalMessage) normalize(now time.Time) bool {
	m.Source = strings.ToLower(clipField(m.Source))
	m.Kind = clipField(m.Kind)
	m.ConversationID = clipField(m.ConversationID)
	m.Conversation = clipField(m.Conversation)
	if strings.HasPrefix(strings.ToLower(m.Source), "discord") {
		m.Conversation = CleanDiscordName(m.Conversation)
	}
	m.ID = clipField(m.ID)
	m.Author = clipField(m.Author)
	m.AuthorID = clipField(m.AuthorID)
	m.Link = clipField(m.Link)
	m.Monitor = clipField(m.Monitor)
	if m.By != ExternalByFennec && m.By != ExternalByPerson {
		m.By = ""
	}
	m.Text = strings.TrimSpace(strings.ToValidUTF8(m.Text, "�"))
	if len(m.Text) > externalMaxText {
		cut := externalMaxText
		for cut > 0 && !utf8.RuneStart(m.Text[cut]) {
			cut--
		}
		m.Text = m.Text[:cut] + "…"
	}
	files := m.Files[:0:0]
	for _, f := range m.Files {
		if f = clipField(f); f != "" {
			files = append(files, f)
		}
	}
	m.Files = files
	ids := m.Attachments[:0:0]
	for _, a := range m.Attachments {
		if a = clipField(a); a != "" {
			ids = append(ids, a)
		}
	}
	m.Attachments = ids
	if m.At.IsZero() || m.At.After(now.Add(time.Hour)) {
		m.At = now
	}
	m.At = m.At.UTC()
	if m.Source == "" {
		m.Source = "external"
	}
	return m.Text != "" || len(m.Files) > 0 || len(m.Attachments) > 0
}

// RecordExternal adds messages to the project's external history and
// returns how many were new or changed. A message already recorded (same
// source, conversation and ID) is kept once; one that comes again with a
// different text (edited) or more attachment IDs replaces it.
func (s Store) RecordExternal(project string, msgs ...ExternalMessage) (int, error) {
	if err := checkMainProject(project); err != nil {
		return 0, err
	}
	if len(msgs) > ExternalPerCall {
		msgs = msgs[:ExternalPerCall]
	}
	loc := time.UTC
	if p, err := s.Project(project); err == nil {
		loc = p.Location()
	}
	now := s.now()
	byDay := map[string][]ExternalMessage{}
	var days []string
	for _, m := range msgs {
		if !m.normalize(now) {
			continue
		}
		day := m.At.In(loc).Format("2006-01-02")
		if byDay[day] == nil {
			days = append(days, day)
		}
		byDay[day] = append(byDay[day], m)
	}
	if len(days) == 0 {
		return 0, nil
	}
	unlock, err := s.externalLock(project)
	if err != nil {
		return 0, err
	}
	defer unlock()
	for _, dir := range []string{s.externalRecords(project), s.ExternalHistoryDir(project)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return 0, err
		}
	}
	changed := 0
	for _, day := range days {
		n, err := s.recordExternalDay(project, day, byDay[day], loc)
		changed += n
		if err != nil {
			return changed, err
		}
	}
	return changed, nil
}

func (s Store) recordExternalDay(project, day string, add []ExternalMessage, loc *time.Location) (int, error) {
	records := filepath.Join(s.externalRecords(project), day+".jsonl")
	have, err := readExternalRecords(records)
	if err != nil {
		return 0, err
	}
	index := make(map[string]int, len(have))
	for i, m := range have {
		index[m.key()] = i
	}
	var appended []ExternalMessage
	replaced := false
	for _, m := range add {
		k := m.key()
		if i, ok := index[k]; ok {
			old := have[i]
			m = mergeExternal(old, m)
			if old.Text == m.Text && len(m.Attachments) <= len(old.Attachments) && old.By == m.By && old.Conversation == m.Conversation {
				continue
			}
			have[i] = m
			replaced = true
			continue
		}
		index[k] = len(have)
		have = append(have, m)
		appended = append(appended, m)
	}
	if !replaced && len(appended) == 0 {
		return 0, nil
	}
	text := filepath.Join(s.ExternalHistoryDir(project), day)
	inOrder := !replaced && slices.IsSortedFunc(have, func(a, b ExternalMessage) int { return a.At.Compare(b.At) })
	if _, err := os.Stat(text); err != nil {
		inOrder = false
	}
	if inOrder {
		// The common case: newer messages at the end: append to both.
		var lines, blocks bytes.Buffer
		for _, m := range appended {
			line, err := json.Marshal(m)
			if err != nil {
				return 0, err
			}
			lines.Write(append(line, '\n'))
			var b strings.Builder
			FormatExternalMessage(&b, m, loc)
			blocks.WriteString(b.String())
		}
		if err := appendFile(records, lines.Bytes()); err != nil {
			return 0, err
		}
		if err := appendFile(text, blocks.Bytes()); err != nil {
			return 0, err
		}
		return len(appended), nil
	}
	slices.SortStableFunc(have, func(a, b ExternalMessage) int { return a.At.Compare(b.At) })
	var lines bytes.Buffer
	var b strings.Builder
	for _, m := range have {
		line, err := json.Marshal(m)
		if err != nil {
			return 0, err
		}
		lines.Write(append(line, '\n'))
		FormatExternalMessage(&b, m, loc)
	}
	if err := writeText(records, lines.String()); err != nil {
		return 0, err
	}
	if err := writeText(text, b.String()); err != nil {
		return 0, err
	}
	n := len(appended)
	if replaced {
		n++
	}
	return n, nil
}

// mergeExternal is the record kept when m comes again for old: m's text
// and attachments, with what m can't know taken from old. Once Fennec is
// known to have sent a message it stays marked so (FEN-818): the personal
// DM poll that sees it later only knows it came from the person's account.
func mergeExternal(old, m ExternalMessage) ExternalMessage {
	if m.Monitor == "" {
		m.Monitor = old.Monitor
	}
	if m.Conversation == "" {
		m.Conversation = old.Conversation
	}
	if m.Author == "" {
		m.Author = old.Author
	}
	if m.Link == "" {
		m.Link = old.Link
	}
	if old.By == ExternalByFennec || m.By == "" {
		m.By = old.By
	}
	m.Outgoing = m.Outgoing || old.Outgoing
	m.At = old.At
	return m
}

// CleanDiscordName drops what Discord's sidebar adds after a DM's name
// (FEN-818): "Guanlan Server Tag: RNTARNTA" is "Guanlan".
func CleanDiscordName(name string) string {
	if i := strings.Index(name, "Server Tag:"); i >= 0 {
		name = name[:i]
	}
	return strings.TrimSpace(name)
}

// ExternalConversationName is the latest name the external history has
// for a conversation (FEN-818: replies sent by ID get the name too), or "".
func (s Store) ExternalConversationName(project, source, conversationID string) string {
	msgs, err := s.RecentExternal(project, 7)
	if err != nil {
		return ""
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		if m := msgs[i]; m.Source == source && m.ConversationID == conversationID && m.Conversation != "" && m.Conversation != conversationID {
			return CleanDiscordName(m.Conversation)
		}
	}
	return ""
}

// RecentExternal reads the records of the last days that have any (up to
// days of them), oldest first.
func (s Store) RecentExternal(project string, days int) ([]ExternalMessage, error) {
	if err := checkMainProject(project); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(s.externalRecords(project))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		day, ok := strings.CutSuffix(e.Name(), ".jsonl")
		if _, err := time.Parse("2006-01-02", day); ok && err == nil && e.Type().IsRegular() {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	if len(names) > days {
		names = names[len(names)-days:]
	}
	var out []ExternalMessage
	for _, name := range names {
		msgs, err := readExternalRecords(filepath.Join(s.externalRecords(project), name))
		if err != nil {
			return out, err
		}
		out = append(out, msgs...)
	}
	return out, nil
}

// ExternalHistory reads one day's records (the person's day, YYYY-MM-DD).
func (s Store) ExternalHistory(project, day string) ([]ExternalMessage, error) {
	if err := checkMainProject(project); err != nil {
		return nil, err
	}
	if _, err := time.Parse("2006-01-02", day); err != nil {
		return nil, ErrInvalid
	}
	return readExternalRecords(filepath.Join(s.externalRecords(project), day+".jsonl"))
}

func readExternalRecords(path string) ([]ExternalMessage, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []ExternalMessage
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		var m ExternalMessage
		if json.Unmarshal(sc.Bytes(), &m) == nil {
			out = append(out, m)
		}
	}
	return out, sc.Err()
}

func appendFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func (s Store) externalLock(project string) (func(), error) {
	dir := s.ExternalDir(project)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		file.Close()
		return nil, err
	}
	return func() { syscall.Flock(int(file.Fd()), syscall.LOCK_UN); file.Close() }, nil
}

// externalSources names the services in the history files.
var externalSources = map[string]string{
	"discord":     "Discord",
	"discord_web": "Discord (personal account)",
	"linear":      "Linear",
	"notion":      "Notion",
	"github":      "GitHub",
	"email":       "Email",
}

// FormatExternalMessage writes one message the way the history files show
// it: a header with the time in the person's zone, the channel, the
// conversation and the author; the text with every line quoted ("> "), so
// nothing in it can pass for a header; then its link and files.
//
//	[2026-12-03 21:30 (UTC+8)] Discord (personal account) › xieydd, Qiqi (1539825112717729893) › xieydd:
//	> text
//	link: https://discord.com/channels/@me/…
//	attachment: att_… fennec-logs.zip
func FormatExternalMessage(b *strings.Builder, m ExternalMessage, loc *time.Location) {
	source := externalSources[m.Source]
	if source == "" {
		source = m.Source
	}
	if m.Kind != "" {
		source += " " + m.Kind
	}
	conv := m.Conversation
	switch {
	case conv != "" && m.ConversationID != "" && conv != m.ConversationID:
		conv += " (" + m.ConversationID + ")"
	case conv == "":
		conv = m.ConversationID
	}
	who := m.Author
	if who == "" {
		who = "unknown"
	}
	if m.AuthorID != "" && m.AuthorID != m.Author {
		who += " (" + m.AuthorID + ")"
	}
	switch {
	case m.By == ExternalByFennec:
		who += " [sent by Fennec for the person]"
	case m.By == ExternalByPerson:
		who += " [typed by the person]"
	case m.Outgoing:
		who += " [sent for the person]"
	}
	parts := []string{source}
	if conv != "" {
		parts = append(parts, conv)
	}
	parts = append(parts, who)
	fmt.Fprintf(b, "[%s] %s:\n", LocalTime(m.At, loc, "2006-01-02 15:04"), strings.Join(parts, " › "))
	for _, line := range strings.Split(m.Text, "\n") {
		if m.Text == "" {
			break
		}
		b.WriteString(strings.TrimRight("> "+line, " ") + "\n")
	}
	if m.ID != "" {
		fmt.Fprintf(b, "id: %s\n", m.ID)
	}
	if m.Link != "" {
		fmt.Fprintf(b, "link: %s\n", m.Link)
	}
	for _, a := range m.Attachments {
		fmt.Fprintf(b, "attachment: %s\n", a)
	}
	for _, f := range m.Files {
		fmt.Fprintf(b, "file: %s\n", f)
	}
	b.WriteString("\n")
}
