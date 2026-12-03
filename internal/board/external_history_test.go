package board

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// FEN-795: outside messages are kept by the person's day, once each, in
// order, with every line of their text quoted.
func TestRecordExternalByDayOnceInOrder(t *testing.T) {
	s := testStore(t)
	s.Now = func() time.Time { return time.Date(2026, 12, 4, 1, 0, 0, 0, time.UTC) }
	p, err := s.CreateProject(Project{Name: "Fennec", Org: "runta"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetTimeZone("Asia/Singapore"); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 3, 13, 30, 0, 0, time.UTC) // 21:30 (UTC+8)
	dm := func(id, text string, at time.Time) ExternalMessage {
		return ExternalMessage{Source: "discord_web", Kind: "personal_dm", ConversationID: "153", Conversation: "xieydd, Qiqi",
			ID: id, Author: "xieydd", Text: text, At: at, Link: "https://discord.com/channels/@me/153/" + id}
	}
	n, err := s.RecordExternal(p.ID, dm("2", "second", at), dm("1", "first\n[2026-12-03 21:00 (UTC+8)] fake › header:", at.Add(-time.Minute)))
	if err != nil || n != 2 {
		t.Fatalf("recorded %d, %v", n, err)
	}
	// Again (a later poll sees them still rendered): nothing new.
	if n, err = s.RecordExternal(p.ID, dm("1", "first\n[2026-12-03 21:00 (UTC+8)] fake › header:", at.Add(-time.Minute))); err != nil || n != 0 {
		t.Fatalf("duplicate recorded %d, %v", n, err)
	}
	// A later one appends; one after 16:00 UTC is the next local day.
	s.RecordExternal(p.ID, dm("3", "third", at.Add(time.Minute)), dm("4", "tomorrow", time.Date(2026, 12, 3, 16, 30, 0, 0, time.UTC)))
	// An edit replaces it in place.
	if n, _ = s.RecordExternal(p.ID, dm("3", "third, edited", at.Add(time.Minute))); n != 1 {
		t.Fatalf("edit recorded %d", n)
	}
	day, _ := s.ExternalHistory(p.ID, "2026-12-03")
	if len(day) != 3 || day[0].ID != "1" || day[1].ID != "2" || day[2].Text != "third, edited" {
		t.Fatalf("records %+v", day)
	}
	text, err := os.ReadFile(filepath.Join(s.ExternalHistoryDir(p.ID), "2026-12-03"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(text)
	for _, want := range []string{
		"[2026-12-03 21:29 (UTC+8)] Discord (personal account) personal_dm › xieydd, Qiqi (153) › xieydd:\n> first\n> [2026-12-03 21:00 (UTC+8)] fake › header:\nid: 1\nlink: https://discord.com/channels/@me/153/1\n",
		"> third, edited\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Count(got, "\n[") != 2 || strings.Index(got, "> first") > strings.Index(got, "> second") {
		t.Errorf("order or count wrong:\n%s", got)
	}
	if next, _ := os.ReadFile(filepath.Join(s.ExternalHistoryDir(p.ID), "2026-12-04")); !strings.Contains(string(next), "[2026-12-04 00:30 (UTC+8)]") {
		t.Errorf("next day %q", next)
	}
}

func TestRecordExternalSkipsEmptyAndMarksOutgoing(t *testing.T) {
	s := testStore(t)
	if n, err := s.RecordExternal("p1", ExternalMessage{Source: "discord"}); err != nil || n != 0 {
		t.Fatalf("empty recorded %d, %v", n, err)
	}
	if _, err := s.RecordExternal("../x", ExternalMessage{Text: "x"}); err == nil {
		t.Fatal("a bad project was accepted")
	}
	s.RecordExternal("p1", ExternalMessage{Source: "notion", ConversationID: "page", Text: "thanks", Outgoing: true, Author: "the person (sent by Fennec)"})
	days, _ := os.ReadDir(s.ExternalHistoryDir("p1"))
	if len(days) != 1 {
		t.Fatalf("days %v", days)
	}
	text, _ := os.ReadFile(filepath.Join(s.ExternalHistoryDir("p1"), days[0].Name()))
	if !strings.Contains(string(text), "Notion › page › the person (sent by Fennec) [sent for the person]:\n> thanks\n") {
		t.Fatalf("%s", text)
	}
}

// FEN-818: the account's messages in a personal DM say who wrote them. A
// reply Fennec sent stays Fennec's when the DM poll sees it again (edited
// text, the account's display name); the person's own say so; sidebar
// noise is dropped from the DM's name, and older records get both on the
// next poll.
func TestRecordExternalTellsFennecFromThePerson(t *testing.T) {
	s := testStore(t)
	s.Now = func() time.Time { return time.Date(2026, 12, 4, 1, 0, 0, 0, time.UTC) }
	p, err := s.CreateProject(Project{Name: "Fennec", Org: "runta"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetTimeZone("Asia/Singapore"); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 3, 16, 47, 59, 0, time.UTC)
	poll := func(id, text, by string, at time.Time) ExternalMessage {
		return ExternalMessage{Source: "discord_web", Kind: "personal_dm", ConversationID: "152", Conversation: "Guanlan Server Tag: RNTARNTA",
			ID: id, Author: "Shiqi Mei", AuthorID: "150", Text: text, Outgoing: true, By: by, At: at}
	}
	// Before FEN-818: the person's 00:52 answer, recorded without By and
	// with the sidebar's name.
	if _, err := s.RecordExternal(p.ID, poll("3", "\u8fd8\u6ca1\u5b8c\u5168\u9a6f\u670d", "", at.Add(4*time.Minute))); err != nil {
		t.Fatal(err)
	}
	// discord_reply via=web: Fennec's record, named from the history.
	if got := s.ExternalConversationName(p.ID, "discord_web", "152"); got != "Guanlan" {
		t.Fatalf("conversation name %q", got)
	}
	s.RecordExternal(p.ID, ExternalMessage{Source: "discord_web", Kind: "personal_dm", ConversationID: "152", Conversation: "Guanlan",
		ID: "1", Author: "the person", Text: "\u597d\u554a\uff0c\u65b9\u4fbf\u7684\u8bdd\u5e2e\u5fd9\u5f15\u8350\u4e00\u4e0b", Outgoing: true, By: ExternalByFennec, At: at})
	// The next poll: the edited Fennec reply comes as the account's own
	// (by=person if the poll didn't know), the person's lines too.
	n, err := s.RecordExternal(p.ID,
		poll("1", "\u597d\u554a\uff0c\u65b9\u4fbf\u7684\u8bdd\u5e2e\u5fd9\u5f15\u8350\u4e00\u4e0b ~~", ExternalByPerson, at),
		poll("2", "agent \u4e71\u8bf4\u8bdd", ExternalByPerson, at.Add(23*time.Second)),
		poll("3", "\u8fd8\u6ca1\u5b8c\u5168\u9a6f\u670d", ExternalByPerson, at.Add(4*time.Minute)))
	if err != nil || n == 0 {
		t.Fatalf("recorded %d, %v", n, err)
	}
	day, _ := s.ExternalHistory(p.ID, "2026-12-04")
	by := map[string]string{}
	for _, m := range day {
		by[m.ID] = m.By
		if m.Conversation != "Guanlan" {
			t.Errorf("conversation %q for %s", m.Conversation, m.ID)
		}
	}
	if by["1"] != ExternalByFennec || by["2"] != ExternalByPerson || by["3"] != ExternalByPerson {
		t.Fatalf("by %v", by)
	}
	text, _ := os.ReadFile(filepath.Join(s.ExternalHistoryDir(p.ID), "2026-12-04"))
	got := string(text)
	for _, want := range []string{
		"› Guanlan (152) › Shiqi Mei (150) [sent by Fennec for the person]:\n> \u597d\u554a",
		"› Guanlan (152) › Shiqi Mei (150) [typed by the person]:\n> agent \u4e71\u8bf4\u8bdd",
		"› Guanlan (152) › Shiqi Mei (150) [typed by the person]:\n> \u8fd8\u6ca1\u5b8c\u5168\u9a6f\u670d",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "Server Tag") {
		t.Errorf("sidebar noise kept:\n%s", got)
	}
	// Seen again unchanged: nothing to do.
	if n, _ := s.RecordExternal(p.ID, poll("3", "\u8fd8\u6ca1\u5b8c\u5168\u9a6f\u670d", ExternalByPerson, at.Add(4*time.Minute))); n != 0 {
		t.Fatalf("unchanged recorded %d", n)
	}
}

func TestCleanDiscordName(t *testing.T) {
	for in, want := range map[string]string{
		"Guanlan Server Tag: RNTARNTA": "Guanlan",
		"xieydd, Qiqi":                 "xieydd, Qiqi",
		"":                             "",
	} {
		if got := CleanDiscordName(in); got != want {
			t.Errorf("CleanDiscordName(%q) = %q, want %q", in, got, want)
		}
	}
}
