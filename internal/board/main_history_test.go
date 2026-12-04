package board

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestMainHistoryRecordsAndProvisioning(t *testing.T) {
	now := time.Date(2026, 11, 30, 23, 58, 0, 0, time.UTC)
	s := Store{Home: t.TempDir(), Now: func() time.Time { now = now.Add(time.Minute); return now }}
	s.PostMain("p1", "jordanlee", "fix the login bug", false)
	s.PostMain("p1", "owner", "Filed FEN-3.", true)
	s.PostMain("p1", "jordanlee", "thanks", false)
	s.TakeMain("p1") // a change with no new message stores nothing
	s.SetMainWorking("p1", false)

	day, err := s.MainHistory("p1", "2026-12-01")
	if err != nil || len(day) != 2 || day[0].ID != 2 || day[1].ID != 3 {
		t.Fatalf("1st record = %+v, %v", day, err)
	}
	if _, err := s.MainHistory("p1", "../x"); err != ErrInvalid {
		t.Fatalf("bad day: %v", err)
	}

	dir := s.MainWorkDir("p1")
	os.MkdirAll(dir, 0700)
	os.WriteFile(filepath.Join(dir, "2026-01-01"), []byte("stale"), 0600)
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("stray"), 0600)
	p, err := s.ProvisionMainHistory("p1", dir)
	if err != nil || p.Days != 2 || p.Written != 2 || p.Removed != 2 {
		t.Fatalf("provision = %+v, %v", p, err)
	}
	if got := readText(t, filepath.Join(dir, "2026-11-30")); got != "[2026-11-30 23:59 (UTC)] jordanlee:\nfix the login bug\n\n" {
		t.Fatalf("30th = %q", got)
	}
	want := "[2026-12-01 00:00 (UTC)] owner agent:\nFiled FEN-3.\n\n[2026-12-01 00:01 (UTC)] jordanlee:\nthanks\n\n"
	if got := readText(t, filepath.Join(dir, "2026-12-01")); got != want {
		t.Fatalf("1st = %q", got)
	}
	// Nothing changed: nothing is written.
	if p, _ = s.ProvisionMainHistory("p1", dir); p.Written != 0 || p.Removed != 0 {
		t.Fatalf("again = %+v", p)
	}
	// A new message rewrites its day only.
	s.PostMain("p1", "jordanlee", "one more", false)
	if p, _ = s.ProvisionMainHistory("p1", dir); p.Written != 1 {
		t.Fatalf("after a post = %+v", p)
	}
	if got := readText(t, filepath.Join(dir, "2026-12-01")); got != want+"[2026-12-01 00:02 (UTC)] jordanlee:\none more\n\n" {
		t.Fatalf("1st after = %q", got)
	}
	// A file changed by anyone else is rendered again.
	os.WriteFile(filepath.Join(dir, "2026-11-30"), []byte("edited"), 0600)
	if p, _ = s.ProvisionMainHistory("p1", dir); p.Written != 1 || readText(t, filepath.Join(dir, "2026-11-30")) == "edited" {
		t.Fatalf("after an edit = %+v", p)
	}
}

func TestMainHistoryKeepsWhatTheChannelDrops(t *testing.T) {
	s := testStore(t)
	for i := 0; i < MainKeep+3; i++ {
		s.PostMain("p1", "p", "m", false)
	}
	c, _ := s.Main("p1")
	day, _ := s.MainHistory("p1", "2026-11-19")
	if len(c.Messages) != MainKeep || len(day) != MainKeep+3 || day[0].ID != 1 {
		t.Fatalf("channel %d, record %d", len(c.Messages), len(day))
	}
}

func TestMainHistoryImportsAndCatchesUp(t *testing.T) {
	s := testStore(t)
	// A channel from before the records, with the text files 19e46ec wrote.
	c := MainChannel{Next: 3, Messages: []MainMessage{
		{ID: 1, Author: "jordanlee", Body: "an old idea", At: time.Date(2026, 11, 2, 8, 5, 0, 0, time.UTC),
			Attachments: []Attachment{{ID: "img1", Width: 676, Height: 850}}},
		{ID: 2, Author: "system", System: true, Body: "FEN-3 → review", At: time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)},
	}}
	if err := writeJSON(s.mainPath("p1"), c); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(s.MainDir("p1"), "channel")
	os.MkdirAll(legacy, 0700)
	os.WriteFile(filepath.Join(legacy, "2026-11-02.txt"), []byte("x"), 0600)
	if err := s.ImportMainArchive("p1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy text files kept: %v", err)
	}
	dir := s.MainWorkDir("p1")
	s.ProvisionMainHistory("p1", dir)
	if got := readText(t, filepath.Join(dir, "2026-11-02")); got != "[2026-11-02 08:05 (UTC)] jordanlee:\nan old idea\n[image img1, 676×850]\n\n" {
		t.Fatalf("2nd = %q", got)
	}
	if got := readText(t, filepath.Join(dir, "2026-11-03")); got != "[2026-11-03 09:00 (UTC)] system:\nFEN-3 → review\n\n" {
		t.Fatalf("3rd = %q", got)
	}
	// A message in channel.json that its record missed (a crash between
	// the two writes) is stored by the next change, once.
	c.Messages = append(c.Messages, MainMessage{ID: 3, Author: "jordanlee", Body: "missed", At: time.Date(2026, 11, 3, 9, 5, 0, 0, time.UTC)})
	c.Next = 4
	writeJSON(s.mainPath("p1"), c)
	s.PostMain("p1", "jordanlee", "next", false)
	s.ImportMainArchive("p1")
	day, _ := s.MainHistory("p1", "2026-11-03")
	if len(day) != 2 || day[1].Body != "missed" {
		t.Fatalf("3rd record = %+v", day)
	}
	if day, _ = s.MainHistory("p1", "2026-11-19"); len(day) != 1 || day[0].ID != 4 {
		t.Fatalf("19th record = %+v", day)
	}
}

// TestMainHistoryProvisionCost measures provisioning a year of history:
// 365 days × 150 messages (~55k), the first time (every day rendered) and
// again with one new message (one day rendered).
func TestMainHistoryProvisionCost(t *testing.T) {
	if testing.Short() {
		t.Skip("measurement")
	}
	s := testStore(t)
	start := time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC)
	body := strings.Repeat("A message of about two hundred characters, like the person's usual ones. ", 3)
	id := 0
	for d := 0; d < 365; d++ {
		var day mainDay
		for i := 0; i < 150; i++ {
			id++
			day.Messages = append(day.Messages, MainMessage{ID: id, Author: "jordanlee", Agent: i%2 == 1, Body: body, At: start.AddDate(0, 0, d).Add(time.Duration(i) * time.Minute)})
		}
		if err := writeJSON(filepath.Join(s.MainArchiveDir("p1"), start.AddDate(0, 0, d).Format("2006-01-02")+".json"), day); err != nil {
			t.Fatal(err)
		}
	}
	dir := s.MainWorkDir("p1")
	cold, err := s.ProvisionMainHistory("p1", dir)
	if err != nil || cold.Written != 365 {
		t.Fatalf("cold = %+v, %v", cold, err)
	}
	unchanged, _ := s.ProvisionMainHistory("p1", dir)
	if err := s.archiveMessages("p1", []MainMessage{{ID: id + 1, Author: "jordanlee", Body: "new", At: start.AddDate(0, 0, 364).Add(23 * time.Hour)}}); err != nil {
		t.Fatal(err)
	}
	warm, _ := s.ProvisionMainHistory("p1", dir)
	if unchanged.Written != 0 || warm.Written != 1 {
		t.Fatalf("unchanged %+v, warm %+v", unchanged, warm)
	}
	t.Logf("%d messages over %d days: cold %s, nothing new %s, one new message %s", id, cold.Days, cold.Took, unchanged.Took, warm.Took)
	fmt.Fprintf(os.Stderr, "provision cost: cold %s, unchanged %s, warm %s\n", cold.Took, unchanged.Took, warm.Took)
}
