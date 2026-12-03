package placement

import (
	"bufio"
	"encoding/json"
	"fennec/internal/tailnet"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"syscall"
	"time"
)

// Record is one placement decision in the ledger. It never holds the
// command's arguments or output, only where it ran and why, with the load
// each computer had then, so per-computer counts and load can be read back
// (Stats).
type Record struct {
	At time.Time `json:"at"`
	// Kind: "thread" (a run was dispatched) or "command" (build-exec).
	Kind        string           `json:"kind"`
	Session     string           `json:"session,omitempty"`
	Ref         string           `json:"ref,omitempty"`
	Destination string           `json:"destination"`
	Name        string           `json:"name,omitempty"`
	Reason      string           `json:"reason"`
	Platform    string           `json:"platform,omitempty"`
	Cloud       *tailnet.Metrics `json:"cloud,omitempty"`
	Workers     []Worker         `json:"workers,omitempty"`
	// Tried lists workers that failed before the command started there.
	Tried    []string `json:"tried,omitempty"`
	WaitedMS int64    `json:"waited_ms,omitempty"`
	// Started: the command began on Destination. A command that started is
	// never run again elsewhere, whatever its outcome.
	Started    bool  `json:"started,omitempty"`
	ExitCode   int   `json:"exit_code"`
	Failed     bool  `json:"failed,omitempty"`
	DurationMS int64 `json:"duration_ms,omitempty"`
}

// maxLedger is the size at which the ledger starts a new file.
const maxLedger = 16 << 20

// Append adds r to the ledger under an exclusive lock, so lines from
// concurrent builds never interleave.
func Append(home string, r Record) error {
	if err := os.MkdirAll(Root(home), 0700); err != nil {
		return err
	}
	if info, err := os.Stat(LedgerPath(home)); err == nil && info.Size() > maxLedger {
		// Keep one older file; about a month of decisions at 400 a day.
		os.Rename(LedgerPath(home), strings.TrimSuffix(LedgerPath(home), ".jsonl")+".1.jsonl")
	}
	file, err := os.OpenFile(LedgerPath(home), os.O_CREATE|os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = file.Write(append(data, '\n'))
	return err
}

// Read returns the ledger's records at or after since.
func Read(home string, since time.Time) ([]Record, error) {
	file, err := os.Open(LedgerPath(home))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var out []Record
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	for scanner.Scan() {
		var r Record
		if json.Unmarshal(scanner.Bytes(), &r) == nil && !r.At.Before(since) {
			out = append(out, r)
		}
	}
	return out, scanner.Err()
}

// Tally is one computer's share of the decisions.
type Tally struct {
	Destination string `json:"destination"`
	Name        string `json:"name,omitempty"`
	Threads     int    `json:"threads"`
	Commands    int    `json:"commands"`
	Failed      int    `json:"failed"`
	// Load seen on that computer when it was picked, averaged.
	CPUPercent float64 `json:"avg_cpu_percent"`
	MemPercent float64 `json:"avg_memory_percent"`
	Load1      float64 `json:"avg_load_1"`
	samples    int
}

// Stats counts decisions per destination ("cloud", a worker's alias,
// "deferred", "unavailable"), with the average load of the picked computer.
func Stats(records []Record) []Tally {
	byDest := map[string]*Tally{}
	for _, r := range records {
		dest := r.Destination
		if r.Kind == "thread" {
			// A thread's agent runs on the cloud computer; Destination is
			// the worker its heavy steps prefer.
			if dest == "" {
				dest = Cloud
			}
		}
		t := byDest[dest]
		if t == nil {
			t = &Tally{Destination: dest}
			byDest[dest] = t
		}
		if r.Name != "" {
			t.Name = r.Name
		}
		if r.Kind == "thread" {
			t.Threads++
		} else {
			t.Commands++
		}
		if r.Failed {
			t.Failed++
		}
		m := r.Cloud
		if dest != Cloud {
			m = nil
			for _, w := range r.Workers {
				if w.Alias == dest {
					m = w.Metrics
				}
			}
		}
		if valid(m) {
			t.CPUPercent += m.CPUPercent
			t.MemPercent += 100 * float64(m.MemUsed) / float64(m.MemTotal)
			t.Load1 += m.Load1
			t.samples++
		}
	}
	var out []Tally
	for _, t := range byDest {
		if t.samples > 0 {
			n := float64(t.samples)
			t.CPUPercent, t.MemPercent, t.Load1 = t.CPUPercent/n, t.MemPercent/n, t.Load1/n
		}
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool {
		if a, b := out[i].Threads+out[i].Commands, out[j].Threads+out[j].Commands; a != b {
			return a > b
		}
		return out[i].Destination < out[j].Destination
	})
	return out
}

// WriteStats prints Stats as a table, or JSON with asJSON.
func WriteStats(w io.Writer, records []Record, asJSON bool) error {
	tallies := Stats(records)
	if asJSON {
		encoder := json.NewEncoder(w)
		encoder.SetIndent("", "  ")
		return encoder.Encode(tallies)
	}
	fmt.Fprintf(w, "%-28s %8s %9s %7s %8s %8s %7s\n", "destination", "threads", "commands", "failed", "cpu%", "mem%", "load1")
	for _, t := range tallies {
		name := t.Destination
		if t.Name != "" && t.Name != name {
			name += " (" + t.Name + ")"
		}
		fmt.Fprintf(w, "%-28s %8d %9d %7d %8.1f %8.1f %7.2f\n", name, t.Threads, t.Commands, t.Failed, t.CPUPercent, t.MemPercent, t.Load1)
	}
	return nil
}

// StatsCommand is `fennec-terminal placement-stats [--since 24h] [--json]`:
// each computer's share of dispatched threads and build-exec commands, with
// the average load it had when picked.
func StatsCommand(home string, args []string, w io.Writer) error {
	flags := flag.NewFlagSet("placement-stats", flag.ContinueOnError)
	flags.SetOutput(w)
	since := flags.Duration("since", 24*time.Hour, "how far back to count")
	asJSON := flags.Bool("json", false, "print JSON")
	if err := flags.Parse(args); err != nil {
		return err
	}
	records, err := Read(home, time.Now().Add(-*since))
	if err != nil {
		return err
	}
	return WriteStats(w, records, *asJSON)
}
