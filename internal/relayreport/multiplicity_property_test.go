package relayreport

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// However a log is copied or split across the matched files, each legacy
// record counts as often as the file holding it most often repeats it:
// repeats inside a file are concurrent records, repeats across files are copies.
func TestPropertyLegacyRecordsCountTheirLargestMultiplicity(t *testing.T) {
	kinds := map[string]string{
		"bridge_failures":      "device relay retry: phase=bridge_wait error=EOF",
		"probe_failures":       "device relay probe failed: timeout",
		"handshake_retries":    "mac relay dial retry: attempt 2",
		"reconnect_recoveries": "mac relay reconnected after 3s",
		"link_ends":            "device relay link ended: reset",
	}
	var names []string
	for name := range kinds {
		names = append(names, name)
	}
	location, err := time.LoadLocation("Asia/Singapore")
	if err != nil {
		t.Skip(err)
	}
	start := time.Date(2026, 12, 3, 2, 0, 0, 0, location)
	proptest.Run(t, 60, func(t *testing.T, r *rand.Rand) {
		dir := t.TempDir()
		type record struct {
			line string
			name string
		}
		var records []record
		for range 1 + r.Intn(6) {
			name := proptest.Pick(r, names...)
			at := start.Add(time.Duration(r.Int63n(int64(22 * time.Hour)))).Truncate(time.Microsecond)
			records = append(records, record{line: at.Format("2006/01/02 15:04:05.000000") + " " + kinds[name], name: name})
		}
		files := 1 + r.Intn(3)
		largest := map[string]int{}
		for f := range files {
			var lines []string
			counts := map[string]int{}
			for _, rec := range records {
				n := r.Intn(4)
				for range n {
					lines = append(lines, rec.line)
				}
				counts[rec.line] += n
			}
			for line, n := range counts {
				largest[line] = max(largest[line], n)
			}
			r.Shuffle(len(lines), func(i, j int) { lines[i], lines[j] = lines[j], lines[i] })
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("mac-%d.log", f)), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		want := map[string]int{}
		counted := map[string]bool{}
		for _, rec := range records {
			if !counted[rec.line] {
				counted[rec.line] = true
				want[rec.name] += largest[rec.line]
			}
		}
		var output bytes.Buffer
		if err := Command([]string{"--mac-log", filepath.Join(dir, "mac-*.log"), "--device", "device", "--end", "2026-12-04T01:35:00+08:00"}, &output); err != nil {
			t.Fatal(err)
		}
		var result report
		if err := json.Unmarshal(output.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			if result.Legacy[name] != want[name] {
				t.Fatalf("%s counted %d, want %d (%d files): %+v", name, result.Legacy[name], want[name], files, result.Legacy)
			}
		}
	})
}
