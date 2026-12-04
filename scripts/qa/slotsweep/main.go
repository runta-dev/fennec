// Command slotsweep takes back Jarvis test slots (fennec-test-slot) whose
// holder's thread no longer has a running session (FEN-681). Jarvis cannot read
// the board, so this runs on the cloud computer (fennec-test-slot-sweep.timer):
// it lists the slot leases over SSH, reads each FEN-<n> holder's thread with
// fennec-terminal, and asks fennec-test-slot to reclaim that exact lease.
// It also runs `reclaim-stale`, which takes back leases with no heartbeat for
// 2 h even when nobody is waiting for a slot. See scripts/qa/README.md.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Lease is one held slot, as printed by `fennec-test-slot holders`.
type Lease struct {
	Slot       string
	Holder     string
	Acquired   int64
	Heartbeat  int64
	AcquiredAt string
}

// Run is the part of a board run the sweeper needs.
type Run struct {
	State    string     `json:"state"`
	Started  time.Time  `json:"started"`
	Finished *time.Time `json:"finished"`
}

// Thread is the part of `fennec-terminal thread read` the sweeper needs.
type Thread struct {
	Number int   `json:"number"`
	Runs   []Run `json:"runs"`
}

var utc8 = time.FixedZone("UTC+8", 8*3600)

func parseHolders(out string) []Lease {
	var leases []Lease
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(f) != 5 {
			continue
		}
		acq, err1 := strconv.ParseInt(f[2], 10, 64)
		beat, err2 := strconv.ParseInt(f[3], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		leases = append(leases, Lease{f[0], f[1], acq, beat, f[4]})
	}
	return leases
}

// threadNumber returns n for a holder named <prefix>-<n> (optionally followed
// by a non-digit suffix, e.g. FEN-672-ui), or 0 when it is not a thread.
func threadNumber(prefix, holder string) int {
	m := regexp.MustCompile(`^` + regexp.QuoteMeta(prefix) + `-([0-9]+)(?:[^0-9]|$)`).FindStringSubmatch(holder)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// sessionEnded reports whether no run of the thread is still alive, and why.
// "running" is a working agent; "asking" is one waiting for an answer in its
// session, which is still alive. Every other state has ended its session.
func sessionEnded(t Thread) (bool, string) {
	if len(t.Runs) == 0 {
		return true, "its thread has never run a session"
	}
	for _, r := range t.Runs {
		if r.State == "running" || r.State == "asking" {
			return false, ""
		}
	}
	last := t.Runs[len(t.Runs)-1]
	reason := fmt.Sprintf("its thread has no running session (last run %s", last.State)
	if last.Finished != nil {
		reason += " at " + last.Finished.In(utc8).Format("2006-01-02 15:04 (UTC+8)")
	}
	return true, reason + ")"
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

type sweeper struct {
	ssh      []string // command prefix that runs a shell command on the worker
	tool     string
	terminal string
	project  string
	prefix   string
	dryRun   bool
	run      func(name string, args ...string) (string, error)
}

func (s sweeper) remote(cmd string) (string, error) {
	args := append(append([]string{}, s.ssh[1:]...), cmd)
	return s.run(s.ssh[0], args...)
}

func (s sweeper) sweep() error {
	if !s.dryRun {
		out, err := s.remote(s.tool + " reclaim-stale 2>&1")
		if strings.TrimSpace(out) != "" {
			fmt.Print(out)
		}
		if err != nil {
			return fmt.Errorf("reclaim-stale: %v", err)
		}
	}
	out, err := s.remote(s.tool + " holders")
	if err != nil {
		return fmt.Errorf("holders: %v: %s", err, out)
	}
	for _, lease := range parseHolders(out) {
		n := threadNumber(s.prefix, lease.Holder)
		if n == 0 {
			continue
		}
		raw, err := s.run(s.terminal, "thread", "read", s.project, strconv.Itoa(n))
		if err != nil {
			// Unknown is not ended: never reclaim on a failed lookup.
			fmt.Fprintf(os.Stderr, "slotsweep: %s held by %s: cannot read thread: %v\n", lease.Slot, lease.Holder, err)
			continue
		}
		var thread Thread
		if err := json.Unmarshal([]byte(raw), &thread); err != nil || thread.Number != n {
			fmt.Fprintf(os.Stderr, "slotsweep: %s held by %s: unreadable thread\n", lease.Slot, lease.Holder)
			continue
		}
		ended, reason := sessionEnded(thread)
		if !ended {
			continue
		}
		if s.dryRun {
			fmt.Printf("would reclaim %s from %s: %s\n", lease.Slot, lease.Holder, reason)
			continue
		}
		cmd := fmt.Sprintf("%s reclaim %s --holder %s --acquired %d --reason %s 2>&1", s.tool,
			shellQuote(lease.Slot), shellQuote(lease.Holder), lease.Acquired, shellQuote(reason))
		out, err := s.remote(cmd)
		fmt.Print(out)
		if err != nil {
			fmt.Fprintf(os.Stderr, "slotsweep: reclaim %s: %v\n", lease.Slot, err)
		}
	}
	return nil
}

func run(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).Output()
	return string(out), err
}

func main() {
	worker := flag.String("worker", "shiqis-jarvis", "SSH alias of the computer with the test slots")
	tool := flag.String("tool", "~/.local/bin/fennec-test-slot", "fennec-test-slot path on the worker")
	terminal := flag.String("terminal", os.ExpandEnv("$HOME/.local/fennec/bin/fennec-terminal"), "fennec-terminal on this computer")
	project := flag.String("project", "fennec-c98514", "board project whose threads hold slots")
	prefix := flag.String("prefix", "FEN", "thread key prefix of that project")
	dryRun := flag.Bool("dry-run", false, "print what would be reclaimed")
	sweepArtifacts := flag.Bool("sweep-artifacts", true, "remove ended-thread worktrees, caches, and shutdown simulators on the worker")
	artifactGrace := flag.Duration("artifact-grace", 30*time.Minute, "wait this long after a thread's last run finishes before removing its worker artifacts")
	flag.Parse()
	s := sweeper{
		ssh:      []string{"ssh", "-o", "ControlMaster=no", "-o", "ControlPath=none", "-o", "BatchMode=yes", "-o", "ConnectTimeout=20", *worker},
		tool:     *tool,
		terminal: *terminal,
		project:  *project,
		prefix:   *prefix,
		dryRun:   *dryRun,
		run:      run,
	}
	failed := false
	if err := s.sweep(); err != nil {
		fmt.Fprintln(os.Stderr, "slotsweep:", err)
		failed = true
	}
	if *sweepArtifacts {
		if err := s.sweepArtifacts(time.Now(), *artifactGrace); err != nil {
			fmt.Fprintln(os.Stderr, "slotsweep artifacts:", err)
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
}
