package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"strconv"
	"strings"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// The sweeper reclaims exactly the leases held by a thread whose sessions
// have all ended, each once and by its own acquisition time, and never one
// whose thread is running, asking, unreadable or not a thread at all.
func TestPropertySweepReclaimsOnlyEndedThreads(t *testing.T) {
	proptest.Run(t, 200, func(t *testing.T, r *rand.Rand) {
		threads := map[int]string{}
		var holders []string
		want := map[string]bool{}
		for i := range r.Intn(6) {
			slot := fmt.Sprintf("vm%d", i+1)
			n := 1 + r.Intn(900)
			shape := r.Intn(4)
			holder := []string{fmt.Sprintf("FEN-%d", n), fmt.Sprintf("FEN-%d-ui", n), "nightly", fmt.Sprintf("RUN-%d", n)}[shape]
			acquired := 1_700_000_000 + r.Int63n(1_000_000)
			holders = append(holders, fmt.Sprintf("%s\t%s\t%d\t%d\t2026-12-03 10:00", slot, holder, acquired, acquired+60))
			kind, seen := threads[n]
			if !seen {
				kind = proptest.Pick(r, "running", "asking", "done", "failed", "none", "unreadable", "wrong")
				threads[n] = kind
			}
			if shape < 2 && (kind == "done" || kind == "failed" || kind == "none") {
				want[fmt.Sprintf("reclaim '%s' --holder '%s' --acquired %d", slot, holder, acquired)] = true
			}
		}
		var reclaims []string
		s := sweeper{ssh: []string{"ssh", "worker"}, tool: "slot", terminal: "fennec-terminal", project: "p", prefix: "FEN", run: func(name string, args ...string) (string, error) {
			if name == "ssh" {
				cmd := args[len(args)-1]
				switch {
				case strings.HasPrefix(cmd, "slot holders"):
					return strings.Join(holders, "\n") + "\n", nil
				case strings.HasPrefix(cmd, "slot reclaim "):
					reclaims = append(reclaims, cmd)
				}
				return "", nil
			}
			n, _ := strconv.Atoi(args[len(args)-1])
			finished := time.Date(2026, 12, 3, 2, 0, 0, 0, time.UTC)
			thread := Thread{Number: n}
			switch threads[n] {
			case "unreadable":
				return "", errors.New("board unavailable")
			case "wrong":
				thread.Number = n + 1
			case "none":
			default:
				thread.Runs = []Run{{State: "done", Finished: &finished}, {State: threads[n]}}
			}
			data, _ := json.Marshal(thread)
			return string(data), nil
		}}
		if err := s.sweep(); err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, cmd := range reclaims {
			key, _, _ := strings.Cut(strings.TrimPrefix(cmd, "slot "), " --reason")
			if got[key] || !want[key] {
				t.Fatalf("unexpected or repeated %q; want %v", cmd, want)
			}
			got[key] = true
		}
		if len(got) != len(want) {
			t.Fatalf("reclaimed %v, want %v (threads %v)", got, want, threads)
		}
	})
}
