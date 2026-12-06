package applog

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// An export carries the newest transport logs first, at most five of them
// and four MiB in total (multi-MiB logs only under FENNEC_PROPTEST_SCALE),
// each as a line-aligned tail of the file, and small logs arrive whole.
func TestPropertyExportCarriesNewestTransportLogTails(t *testing.T) {
	header := regexp.MustCompile(`^\[last \d+ KB of \d+ KB\]\n`)
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.Local)
	proptest.Run(t, 30, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		ipc := filepath.Join(home, ".config/fennec/ipc")
		if err := os.MkdirAll(ipc, 0o700); err != nil {
			t.Fatal(err)
		}
		type log struct {
			name     string
			text     string
			modified time.Time
		}
		var logs []log
		big := proptest.Scale() > 1 && r.Intn(5) == 0
		for i := range r.Intn(9) {
			var b strings.Builder
			for j := range 1 + r.Intn(20) {
				fmt.Fprintf(&b, "dial %d attempt %d status %d\n", i, j, r.Intn(1000))
			}
			if big && r.Intn(3) == 0 {
				big = false
				block := fmt.Sprintf("%04d %04d\n", i, r.Intn(10000))
				b.WriteString(strings.Repeat(block, (1<<20+r.Intn(4<<20))/len(block)))
			}
			l := log{name: fmt.Sprintf("transport-%d.log", i), text: b.String(), modified: now.Add(-time.Duration(r.Intn(4)) * time.Second)}
			path := filepath.Join(ipc, l.name)
			if err := os.WriteFile(path, []byte(l.text), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(path, l.modified, l.modified); err != nil {
				t.Fatal(err)
			}
			logs = append(logs, l)
		}
		sort.Slice(logs, func(i, j int) bool {
			if logs[i].modified.Equal(logs[j].modified) {
				return logs[i].name > logs[j].name
			}
			return logs[i].modified.After(logs[j].modified)
		})
		files := exportFiles(t, home, now)
		exported, total := 0, 0
		for _, l := range logs {
			data, ok := files["logs/"+l.name]
			if !ok {
				break
			}
			exported++
			total += len(data)
			body := header.ReplaceAllString(data, "")
			if !strings.HasSuffix(l.text, body) || (body != l.text && !strings.HasSuffix(l.text, "\n"+body)) {
				t.Fatalf("%s exported %d bytes that are not a line-aligned tail of its %d bytes", l.name, len(data), len(l.text))
			}
		}
		for name := range files {
			if strings.HasPrefix(name, "logs/transport-") {
				exported--
			}
		}
		if exported != 0 {
			t.Fatalf("exported transport logs %v are not the newest in order", keys(files))
		}
		if total > 4<<20 {
			t.Fatalf("exported %d bytes of transport logs", total)
		}
		small, want := 0, min(5, len(logs))
		for _, l := range logs[:want] {
			small += len(l.text)
		}
		if small <= 4<<20 {
			for _, l := range logs[:want] {
				if files["logs/"+l.name] != l.text {
					t.Fatalf("%s missing or cut although the newest %d logs total %d bytes: %v", l.name, want, small, keys(files))
				}
			}
		}
	})
}
