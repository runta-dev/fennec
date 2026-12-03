package discord

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"fennec/internal/board"
)

// FEN-818: the logged-in account's messages in a personal DM are either
// typed by the person or sent for them by Fennec (discord_reply via=web).
// The web-send receipts hold every message ID Fennec sent; everything else
// from the account is the person's own. A new DM message the person has
// already answered by hand, or that arrives while they are typing in that
// DM, is marked so the owner agent leaves it to them.

var (
	// webPresenceWindow: the person typed in the DM by hand this recently,
	// so they are there and answer themselves.
	webPresenceWindow = 10 * time.Minute
	webRecentMessages = 8
	webStyleSamples   = 6
)

// RecentMessage is one message of the DM around a forwarded one.
type RecentMessage struct {
	ID     string    `json:"id"`
	Author string    `json:"author"`
	By     string    `json:"by,omitempty"` // fennec, person (the account's own messages)
	Text   string    `json:"text"`
	At     time.Time `json:"at"`
}

// fennecSentIDs are the message IDs Fennec sent as the person: the
// successful web-send receipts.
func fennecSentIDs(home string) map[string]bool {
	ids := map[string]bool{}
	if home == "" {
		return ids
	}
	dir := filepath.Join(home, ".fen", "discord", "web-send-receipts")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ids
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var receipt struct {
			Result WebSendResult `json:"result"`
		}
		if json.Unmarshal(raw, &receipt) == nil && receipt.Result.Status == "sent" && isSnowflake(receipt.Result.MessageID) {
			ids[receipt.Result.MessageID] = true
		}
	}
	return ids
}

// webAuthorship says who wrote a message from the DM: "fennec", "person"
// (the account's own, typed by hand) or "" (someone else).
func webAuthorship(m webDOMMessage, self string, fennec map[string]bool) string {
	switch {
	case self == "" || m.AuthorID != self:
		return ""
	case fennec[m.ID]:
		return board.ExternalByFennec
	default:
		return board.ExternalByPerson
	}
}

// editedSuffix is what innerText adds after an edited message: the
// "(edited)" label and, on the next line, its tooltip's date.
var editedSuffix = regexp.MustCompile(`\s*\(edited\)(\n[^\n]*)?\s*$`)

func cleanWebContent(s string) string {
	return strings.TrimSpace(editedSuffix.ReplaceAllString(s, ""))
}

// personPresence reports, for msgs[i] (a message from someone else in a
// DM's rendered messages), whether the person typed an answer by hand
// after it, and whether they are present: answered, or typed by hand in
// this DM within webPresenceWindow of now.
func personPresence(msgs []webDOMMessage, i int, self string, fennec map[string]bool, now time.Time) (replied, present bool) {
	at := SnowflakeTime(msgs[i].ID)
	for _, m := range msgs {
		if webAuthorship(m, self, fennec) != board.ExternalByPerson {
			continue
		}
		t := SnowflakeTime(m.ID)
		if t.After(at) {
			replied = true
		}
		if !t.Before(now.Add(-webPresenceWindow)) {
			present = true
		}
	}
	return replied, replied || present
}

// recentAround is the DM's last messages (up to webRecentMessages), with
// the account's own marked by who wrote them.
func recentAround(msgs []webDOMMessage, dmName, self string, fennec map[string]bool) []RecentMessage {
	start := max(0, len(msgs)-webRecentMessages)
	var out []RecentMessage
	for _, m := range msgs[start:] {
		author := m.Author
		if author == "" {
			author = dmName
		}
		out = append(out, RecentMessage{ID: m.ID, Author: author, By: webAuthorship(m, self, fennec),
			Text: oneLine(m.Content, 300), At: SnowflakeTime(m.ID)})
	}
	return out
}

// styleSamples are messages the person typed by hand, newest first: this
// DM's, then other DMs' from the external history, so the owner agent can
// write like them.
func styleSamples(msgs []webDOMMessage, dmID, self string, fennec map[string]bool, archive []board.ExternalMessage) []string {
	var out []string
	add := func(text string) bool {
		text = oneLine(text, 160)
		if text != "" && !slices.Contains(out, text) {
			out = append(out, text)
		}
		return len(out) >= webStyleSamples
	}
	same := 0
	for i := len(msgs) - 1; i >= 0 && same < webStyleSamples/2; i-- {
		if webAuthorship(msgs[i], self, fennec) == board.ExternalByPerson && utf8.RuneCountInString(msgs[i].Content) > 0 {
			if add(msgs[i].Content) {
				return out
			}
			same++
		}
	}
	for i := len(archive) - 1; i >= 0; i-- {
		m := archive[i]
		if m.Source != "discord_web" || !m.Outgoing || m.ConversationID == dmID || fennec[m.ID] ||
			m.By == board.ExternalByFennec || strings.Contains(m.Author, "sent by Fennec") || m.Author == "the person" {
			continue
		}
		if self != "" && m.AuthorID != "" && m.AuthorID != self {
			continue
		}
		if add(cleanWebContent(m.Text)) {
			break
		}
	}
	return out
}
