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
// person struck it through), the person typed "agent 乱说话" at 00:48,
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
		{ID: snowflakeAt(at("00:46")), Author: "Guanlan", AuthorID: guanlan, Content: "昨天刚跟 zcode 的老哥聊完，可以跟他谈一谈合作啊"},
		{ID: fennecReply, Author: "Shiqi Mei", AuthorID: self, Content: cleanWebContent("好啊，方便的话帮忙引荐一下，拉个群或者推个联系方式都行 (edited)\nThursday, December 3, 2026 at 4:48 PM")},
		{ID: snowflakeAt(at("00:48")), Author: "Shiqi Mei", AuthorID: self, Content: "agent 乱说话"},
		{ID: snowflakeAt(at("00:51")), Author: "Guanlan", AuthorID: guanlan, Content: "你这个 discord 已经全跟 Agent 打通了吗"},
		{ID: snowflakeAt(at("00:52")), Author: "Shiqi Mei", AuthorID: self, Content: "还没完全驯服"},
	}
	if msgs[1].Content != "好啊，方便的话帮忙引荐一下，拉个群或者推个联系方式都行" {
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
		{Source: "discord_web", ConversationID: "999", ID: "1", Author: "Shiqi Mei", AuthorID: self, Outgoing: true, Text: "支持的"},
		{Source: "discord_web", ConversationID: "999", ID: "2", Author: "the person (sent by Fennec)", Outgoing: true, Text: "支持的，ZCode CLI 刚接进去，已经在 main 上了"},
		{Source: "discord_web", ConversationID: "999", ID: "3", Author: "Ke", AuthorID: "7", Text: "not the person"},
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
	if want := []string{"还没完全驯服", "agent 乱说话", "支持的"}; strings.Join(ev.Data.StyleSamples, "|") != strings.Join(want, "|") {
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
		"Fennec for the person: 好啊，方便的话帮忙引荐一下",
		"the person (typed by hand): agent 乱说话",
		"Guanlan: 你这个 discord 已经全跟 Agent 打通了吗 <- this message",
		"the person (typed by hand): 还没完全驯服",
		"how the person writes",
		"Partnerships, commitments",
	} {
		if !strings.Contains(ev.Detail, want) {
			t.Errorf("detail lacks %q:\n%s", want, ev.Detail)
		}
	}
	// The untrusted text stays inside the fence; the guidance stays out.
	if fence := strings.Index(ev.Detail, "```"); fence < 0 || strings.Index(ev.Detail, "The person already answered") > fence || strings.Index(ev.Detail, "还没完全驯服") < fence {
		t.Errorf("fence placement:\n%s", ev.Detail)
	}

	// Fennec's own answer after the question is not the person's.
	onlyFennec := []webDOMMessage{msgs[0], msgs[3], {ID: snowflakeAt(at("00:53")), AuthorID: self, Content: "对，私信这边已经接上 Fennec 的 agent 了"}}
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
		{ID: snowflakeAt(now.Add(-4 * time.Minute)), AuthorID: self, Content: "在的"},
		{ID: snowflakeAt(now.Add(-time.Minute)), AuthorID: "811", Content: "那个 bug 修了吗"},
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
