package builddispatch

import (
	"bytes"
	"fennec/internal/placement"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// TestSimulatedMultiWorkerUser walks one simulated user with a Mac mini, a
// Linux build box and a laptop through the cases FEN-771 asks for and
// prints each decision and the per-computer tally. Every command really
// runs (on the cloud checkout or in a worker's own checkout through the fake
// SSH); the count file proves none ran twice.
func TestSimulatedMultiWorkerUser(t *testing.T) {
	s := newSimulation(t)
	steps := []struct {
		name  string
		setup func()
		args  []string
		want  string
	}{
		{"cloud has room", func() { s.set("", roomy); s.set("mini", idle["mini"]); s.set("box", idle["box"]) }, []string{"--platform", "any"}, placement.Cloud},
		{"cloud tight: offload", func() { s.set("", tight) }, []string{"--platform", "any"}, "box"},
		{"cloud tight, Linux-only", func() {}, nil, "box"},
		{"macOS step", func() {}, []string{"--platform", "macos"}, "mini"},
		{"box busy: next worker", func() { s.set("box", busyBox) }, []string{"--platform", "any"}, "mini"},
		{"all busy: wait, then run", func() {
			s.set("mini", busyMac)
			s.onSleep = func(s *simulation) {
				if s.sleeps%2 == 0 {
					s.set("mini", idle["mini"])
				}
			}
		}, []string{"--platform", "any"}, "mini"},
		{"all busy: defer, nothing runs", func() { s.onSleep = nil; s.set("mini", busyMac) }, []string{"--platform", "any", "--wait", "1m"}, placement.Deferred},
		{"workers offline: cloud", func() { s.set("mini", nil); s.set("box", nil); s.offline("mini"); s.offline("box") }, []string{"--platform", "any"}, placement.Cloud},
		{"worker fails at start: cloud once", func() { s.set("mini", idle["mini"]); s.set("box", idle["box"]) }, []string{"--platform", "any"}, placement.Cloud},
	}
	var table bytes.Buffer
	fmt.Fprintf(&table, "%-34s %-11s %-24s %-9s %-6s %-5s %s\n", "case", "destination", "reason", "tried", "waited", "exit", "cloud avail")
	for _, step := range steps {
		step.setup()
		before := len(s.ran())
		code, _, out, record := s.run(step.args...)
		if record.Destination != step.want {
			t.Fatalf("%s: went to %s (%s), want %s\n%s", step.name, record.Destination, record.Reason, step.want, out)
		}
		ran := len(s.ran()) - before
		if (step.want == placement.Deferred) != (ran == 0) || ran > 1 {
			t.Fatalf("%s: ran %d times", step.name, ran)
		}
		avail := "-"
		if record.Cloud != nil {
			avail = fmt.Sprintf("%.1f GiB", float64(record.Cloud.MemTotal-record.Cloud.MemUsed)/float64(gib))
		}
		fmt.Fprintf(&table, "%-34s %-11s %-24s %-9s %-6s %-5d %s\n", step.name, record.Destination, record.Reason, strings.Join(record.Tried, ","), (time.Duration(record.WaitedMS) * time.Millisecond).String(), code, avail)
	}
	// Six new threads while both workers are up and the laptop is offline:
	// dispatch spreads their preferred worker by room and threads held.
	s.set("mini", idle["mini"])
	s.set("box", idle["box"])
	sample := s.runner().sample
	threads := map[string]int{}
	for i := 0; i < 6; i++ {
		record := placement.DispatchThread(t.Context(), s.home, "", fmt.Sprintf("thread%d", i), fmt.Sprintf("SIM-%d", i), sample)
		threads[record.Destination]++
	}
	if threads["mini"] == 0 || threads["box"] == 0 || threads["laptop"] != 0 {
		t.Fatalf("threads %v", threads)
	}
	records, err := placement.Read(s.home, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	table.WriteString("\n")
	placement.WriteStats(&table, records, false)
	t.Log("\n" + table.String())
	if path := os.Getenv("FEN771_SIMULATION_OUT"); path != "" {
		os.WriteFile(path, table.Bytes(), 0600)
	}
}
