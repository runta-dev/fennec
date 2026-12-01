package board

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readHistory(t *testing.T, s Store, project, day string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.MainHistoryDir(project), MainHistoryFile(day)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestMainHistoryOneFilePerDay(t *testing.T) {
	now := time.Date(2026, 11, 30, 23, 58, 0, 0, time.UTC)
	s := Store{Home: t.TempDir(), Now: func() time.Time { now = now.Add(time.Minute); return now }}
	s.PostMain("p1", "shiqimei", "fix the login bug", false)
	s.PostMain("p1", "owner", "Filed FEN-3.", true)
	s.PostMain("p1", "shiqimei", "thanks", false)
	s.TakeMain("p1") // a change with no new message writes nothing
	s.SetMainWorking("p1", false)

	want := "[2026-11-30 23:59 UTC] shiqimei:\nfix the login bug\n\n"
	if got := readHistory(t, s, "p1", "2026-11-30"); got != want {
		t.Fatalf("30th = %q", got)
	}
	want = "[2026-12-01 00:00 UTC] owner agent:\nFiled FEN-3.\n\n[2026-12-01 00:01 UTC] shiqimei:\nthanks\n\n"
	if got := readHistory(t, s, "p1", "2026-12-01"); got != want {
		t.Fatalf("1st = %q", got)
	}
	// Syncing again never writes a message twice.
	if err := s.SyncMainHistory("p1"); err != nil {
		t.Fatal(err)
	}
	if got := readHistory(t, s, "p1", "2026-12-01"); got != want {
		t.Fatalf("after resync = %q", got)
	}
}

func TestMainHistoryKeepsWhatTheChannelDrops(t *testing.T) {
	s := testStore(t)
	for i := 0; i < MainKeep+3; i++ {
		s.PostMain("p1", "p", "m", false)
	}
	s.PostMain("p1", "p", "the very first idea", false)
	got := readHistory(t, s, "p1", "2026-11-19")
	if n := strings.Count(got, "] p:\n"); n != MainKeep+4 {
		t.Fatalf("%d messages in the history", n)
	}
}

func TestMainHistoryBackfillsAnOldChannel(t *testing.T) {
	s := testStore(t)
	// A channel from before FEN-310: channel.json with no history files.
	c := MainChannel{Next: 3, Messages: []MainMessage{
		{ID: 1, Author: "shiqimei", Body: "an old idea", At: time.Date(2026, 11, 2, 8, 5, 0, 0, time.UTC),
			Attachments: []Attachment{{ID: "img1", Width: 676, Height: 850}}},
		{ID: 2, Author: "owner", Agent: true, Body: "noted", At: time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)},
	}}
	if err := writeJSON(s.mainPath("p1"), c); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncMainHistory("p1"); err != nil {
		t.Fatal(err)
	}
	if got := readHistory(t, s, "p1", "2026-11-02"); got != "[2026-11-02 08:05 UTC] shiqimei:\nan old idea\n[image img1, 676×850]\n\n" {
		t.Fatalf("2nd = %q", got)
	}
	if got := readHistory(t, s, "p1", "2026-11-03"); got != "[2026-11-03 09:00 UTC] owner agent:\nnoted\n\n" {
		t.Fatalf("3rd = %q", got)
	}
}

func TestMainHistoryRedoesACutBatch(t *testing.T) {
	s := testStore(t)
	s.PostMain("p1", "shiqimei", "one", false)
	day := "2026-11-19"
	before := readHistory(t, s, "p1", day)
	// A crash wrote half of message 2 and left the batch pending.
	dir := s.MainHistoryDir("p1")
	pending := historyState{Logged: 1}
	pending.Pending = &struct {
		Upto  int              `json:"upto"`
		Sizes map[string]int64 `json:"sizes"`
	}{Upto: 2, Sizes: map[string]int64{MainHistoryFile(day): int64(len(before))}}
	if err := writeJSON(filepath.Join(dir, ".state"), pending); err != nil {
		t.Fatal(err)
	}
	if err := appendFile(filepath.Join(dir, MainHistoryFile(day)), "[2026-11-19 10:00 UTC] shiq"); err != nil {
		t.Fatal(err)
	}
	s.PostMain("p1", "shiqimei", "two", false)
	got := readHistory(t, s, "p1", day)
	if got != before+"[2026-11-19 10:00 UTC] shiqimei:\ntwo\n\n" {
		t.Fatalf("after recovery = %q", got)
	}
}
