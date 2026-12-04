package board

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// FEN-937: a session's own deliveries are matched by what was sent, in any
// wording; nothing else is.
func TestSentByFennec(t *testing.T) {
	home := t.TempDir()
	prompt := "Carry on with the request in whatever words a later prompt uses; report back with the result when done."
	for key, text := range map[string]string{
		"t1":                          "/home/me/a.png /home/me/b.png \n\n" + prompt,
		"calm-fox":                    "Started on its command line, before the terminal existed, with no reply command at all.",
		"t2":                          "yes",
		"../escape":                   "never journalled under a bad key",
		strings.Repeat("x", 65) + "t": "never journalled under a key that long",
	} {
		if err := RecordSent(home, key, text); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	for _, test := range []struct {
		name string
		keys []string
		text string
		at   time.Time
		want bool
	}{
		{"as sent", []string{"t1"}, "/home/me/a.png /home/me/b.png \n\n" + prompt, now, true},
		{"image markers instead of paths", []string{"t1"}, "[Image #1] [Image #2]\n" + prompt, now, true},
		{"images dropped, whitespace rewrapped", []string{"t1"}, strings.ReplaceAll(prompt, " ", "\n "), now, true},
		{"other terminal", []string{"t9"}, prompt, now, false},
		{"under the session", []string{"t9", "calm-fox"}, "Started on its command line, before the terminal existed, with no reply command at all.", now, true},
		{"the person's own words", []string{"t1", "calm-fox"}, "please also handle the empty case", now, false},
		{"old wording, never sent", []string{"t1"}, "run thread reply abc 3 claude calm-fox resolved when done", now, false},
		{"short answer soon after", []string{"t2"}, "yes", now, true},
		{"short answer much later", []string{"t2"}, "yes", now.Add(time.Hour), false},
		{"short part of a long delivery", []string{"t1"}, "report back", now, false},
		{"bad key", []string{"../escape"}, "never journalled under a bad key", now, false},
	} {
		if got := SentByFennec(home, test.keys, test.text, test.at); got != test.want {
			t.Errorf("%s: got %v, want %v", test.name, got, test.want)
		}
	}
}

// A journal keeps its newest deliveries once it grows large.
func TestSentJournalIsCompacted(t *testing.T) {
	home := t.TempDir()
	body := strings.Repeat("a long delivery ", 2000)
	n := sentCompact/len(body) + 10
	for i := 0; i < n; i++ {
		if err := RecordSent(home, "t1", fmt.Sprintf("%d %s", i, body)); err != nil {
			t.Fatal(err)
		}
	}
	all := readSent(sentPath(home, "t1"))
	if len(all) == 0 || len(all) > sentKeep+n || !strings.HasPrefix(all[len(all)-1].Text, fmt.Sprintf("%d ", n-1)) {
		t.Fatalf("%d deliveries kept", len(all))
	}
	if info, err := os.Stat(sentPath(home, "t1")); err != nil || info.Size() > sentCompact+int64(len(body))*2 {
		t.Fatalf("journal not compacted: %v %v", info, err)
	}
}
