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
