package discord

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

func snowflakeAt(at time.Time) string {
	return strconv.FormatInt((at.UnixMilli()-1420070400000)<<22, 10)
}

// writeSentReceipt stands for a discord_reply via=web that Fennec sent.
func writeSentReceipt(t *testing.T, home, name, channelID, messageID string) {
	t.Helper()
	dir := filepath.Join(home, ".fen", "discord", "web-send-receipts")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(webSendReceipt{Result: WebSendResult{Status: "sent", ChannelID: channelID, MessageID: messageID}})
	if err := os.WriteFile(filepath.Join(dir, name+".json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

// FEN-818, the 2026-12-04 (UTC+8) DM: Fennec answered at 00:47 (the
// person struck it through), the person typed "agent \u4e71\u8bf4\u8bdd" at 00:48,
// Guanlan asked at 00:51 and the person answered by hand at 00:52. The
// event for Guanlan's question must say the person already answered, so
// the owner agent doesn't send a second answer (it did, at 00:53).
func TestPersonalDMPersonAlreadyReplied(t *testing.T) {
	home := t.TempDir()
	self, guanlan, dmID := "150", "811", "152"
	at := func(hhmm string) time.Time {
		tm, err := time.Parse("2006-01-02 15:04 -0700", "2026-12-04 "+hhmm+" +0800")
		if err != nil {
			t.Fatal(err)
		}
		return tm
	}
	fennecReply := snowflakeAt(at("00:47"))
	writeSentReceipt(t, home, "a", dmID, fennecReply)
	writeSentReceipt(t, home, "b", dmID, "not a snowflake")
	fennec := fennecSentIDs(home)
	if !fennec[fennecReply] || len(fennec) != 1 {
		t.Fatalf("fennec sent %v", fennec)
	}
	msgs := []webDOMMessage{
		{ID: snowflakeAt(at("00:46")), Author: "Guanlan", AuthorID: guanlan, Content: "\u6628\u5929\u521a\u8ddf zcode \u7684\u8001\u54e5\u804a\u5b8c\uff0c\u53ef\u4ee5\u8ddf\u4ed6\u8c08\u4e00\u8c08\u5408\u4f5c\u554a"},
		{ID: fennecReply, Author: "Shiqi Mei", AuthorID: self, Content: cleanWebContent("\u597d\u554a\uff0c\u65b9\u4fbf\u7684\u8bdd\u5e2e\u5fd9\u5f15\u8350\u4e00\u4e0b\uff0c\u62c9\u4e2a\u7fa4\u6216\u8005\u63a8\u4e2a\u8054\u7cfb\u65b9\u5f0f\u90fd\u884c (edited)\nThursday, December 3, 2026 at 4:48 PM")},
		{ID: snowflakeAt(at("00:48")), Author: "Shiqi Mei", AuthorID: self, Content: "agent \u4e71\u8bf4\u8bdd"},
		{ID: snowflakeAt(at("00:51")), Author: "Guanlan", AuthorID: guanlan, Content: "\u4f60\u8fd9\u4e2a discord \u5df2\u7ecf\u5168\u8ddf Agent \u6253\u901a\u4e86\u5417"},
		{ID: snowflakeAt(at("00:52")), Author: "Shiqi Mei", AuthorID: self, Content: "\u8fd8\u6ca1\u5b8c\u5168\u9a6f\u670d"},
	}
	if msgs[1].Content != "\u597d\u554a\uff0c\u65b9\u4fbf\u7684\u8bdd\u5e2e\u5fd9\u5f15\u8350\u4e00\u4e0b\uff0c\u62c9\u4e2a\u7fa4\u6216\u8005\u63a8\u4e2a\u8054\u7cfb\u65b9\u5f0f\u90fd\u884c" {
		t.Fatalf("edited label kept: %q", msgs[1].Content)
	}
	if webAuthorship(msgs[1], self, fennec) != board.ExternalByFennec || webAuthorship(msgs[2], self, fennec) != board.ExternalByPerson || webAuthorship(msgs[3], self, fennec) != "" {
		t.Fatal("authorship wrong")
	}
	if h := webHistoryMessage(webDMChannel{ID: dmID, Name: "Guanlan"}, msgs[4], self, fennec); !h.Outgoing || h.By != board.ExternalByPerson {
		t.Fatalf("history %+v", h)
	}

	// Polled at 00:55: answered by hand after the question.
	replied, present := personPresence(msgs, 3, self, fennec, at("00:55"))
	if !replied || !present {
		t.Fatalf("replied=%v present=%v, want both", replied, present)
	}
	archive := []board.ExternalMessage{
		{Source: "discord_web", ConversationID: "999", ID: "1", Author: "Shiqi Mei", AuthorID: self, Outgoing: true, Text: "\u652f\u6301\u7684"},
		{Source: "discord_web", ConversationID: "999", ID: "2", Author: "the person (sent by Fennec)", Outgoing: true, Text: "\u652f\u6301\u7684\uff0cZCode CLI \u521a\u63a5\u8fdb\u53bb\uff0c\u5df2\u7ecf\u5728 main \u4e0a\u4e86"},
		{Source: "discord_web", ConversationID: "999", ID: "3", Author: "Alex", AuthorID: "7", Text: "not the person"},
	}
	ev := buildEvent(MessageData{
		Source: "discord_web", Kind: "personal_dm", MessageID: msgs[3].ID, ChannelID: dmID, ChannelName: "Guanlan", AuthorName: "Guanlan",
		PersonReplied: replied, PersonPresent: present,
		Recent:       recentAround(msgs, "Guanlan", self, fennec),
		StyleSamples: styleSamples(msgs, dmID, self, fennec, archive),
	}, msgs[3].Content)
	if !strings.Contains(ev.Fire, "already answered") {
		t.Errorf("fire %q", ev.Fire)
	}
	if want := []string{"\u8fd8\u6ca1\u5b8c\u5168\u9a6f\u670d", "agent \u4e71\u8bf4\u8bdd", "\u652f\u6301\u7684"}; strings.Join(ev.Data.StyleSamples, "|") != strings.Join(want, "|") {
		t.Errorf("style samples %q, want %q", ev.Data.StyleSamples, want)
	}
	raw, _ := json.Marshal(ev)
	for _, want := range []string{`"person_replied":true`, `"person_present":true`, `"by":"fennec"`, `"by":"person"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("event data lacks %s: %s", want, raw)
		}
	}
	for _, want := range []string{
		"The person already answered this by hand",
		"Fennec for the person: \u597d\u554a\uff0c\u65b9\u4fbf\u7684\u8bdd\u5e2e\u5fd9\u5f15\u8350\u4e00\u4e0b",
		"the person (typed by hand): agent \u4e71\u8bf4\u8bdd",
		"Guanlan: \u4f60\u8fd9\u4e2a discord \u5df2\u7ecf\u5168\u8ddf Agent \u6253\u901a\u4e86\u5417 <- this message",
		"the person (typed by hand): \u8fd8\u6ca1\u5b8c\u5168\u9a6f\u670d",
		"how the person writes",
		"Partnerships, commitments",
	} {
		if !strings.Contains(ev.Detail, want) {
			t.Errorf("detail lacks %q:\n%s", want, ev.Detail)
		}
	}
	// The untrusted text stays inside the fence; the guidance stays out.
	if fence := strings.Index(ev.Detail, "```"); fence < 0 || strings.Index(ev.Detail, "The person already answered") > fence || strings.Index(ev.Detail, "\u8fd8\u6ca1\u5b8c\u5168\u9a6f\u670d") < fence {
		t.Errorf("fence placement:\n%s", ev.Detail)
	}

	// Fennec's own answer after the question is not the person's.
	onlyFennec := []webDOMMessage{msgs[0], msgs[3], {ID: snowflakeAt(at("00:53")), AuthorID: self, Content: "\u5bf9\uff0c\u79c1\u4fe1\u8fd9\u8fb9\u5df2\u7ecf\u63a5\u4e0a Fennec \u7684 agent \u4e86"}}
	writeSentReceipt(t, home, "c", dmID, onlyFennec[2].ID)
	if replied, present := personPresence(onlyFennec, 1, self, fennecSentIDs(home), at("00:55")); replied || present {
		t.Fatalf("Fennec's reply counted as the person's: replied=%v present=%v", replied, present)
	}
}

// The person typed in the DM a few minutes before a new message: they are
// there, though they haven't answered it yet. Hours ago: not present.
func TestPersonalDMPersonPresentRecently(t *testing.T) {
	self := "150"
	now := time.Date(2026, 12, 3, 17, 0, 0, 0, time.UTC)
	msgs := []webDOMMessage{
		{ID: snowflakeAt(now.Add(-4 * time.Minute)), AuthorID: self, Content: "\u5728\u7684"},
		{ID: snowflakeAt(now.Add(-time.Minute)), AuthorID: "811", Content: "\u90a3\u4e2a bug \u4fee\u4e86\u5417"},
	}
	if replied, present := personPresence(msgs, 1, self, nil, now); replied || !present {
		t.Fatalf("replied=%v present=%v, want present only", replied, present)
	}
	ev := buildEvent(MessageData{Source: "discord_web", Kind: "personal_dm", MessageID: msgs[1].ID, AuthorName: "Guanlan", PersonPresent: true}, msgs[1].Content)
	if !strings.Contains(ev.Detail, "is handling it: don't reply") || !strings.Contains(ev.Fire, "is in this DM") {
		t.Fatalf("presence not stated:\n%s\n%s", ev.Fire, ev.Detail)
	}
	msgs[0].ID = snowflakeAt(now.Add(-2 * time.Hour))
	if replied, present := personPresence(msgs, 1, self, nil, now); replied || present {
		t.Fatalf("replied=%v present=%v, want neither", replied, present)
	}
	ev = buildEvent(MessageData{Source: "discord_web", Kind: "personal_dm", MessageID: msgs[1].ID, AuthorName: "Guanlan"}, msgs[1].Content)
	if strings.Contains(ev.Detail, "don't reply for them") || strings.Contains(ev.Fire, "(the person") {
		t.Fatalf("presence stated without it:\n%s", ev.Detail)
	}
}
