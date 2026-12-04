// Command ci-guard runs one self-hosted CI step so that cancelling the step
// stops everything the step started (FEN-923).
//
// The GitHub runner cancels a step by sending SIGINT, then SIGTERM, to the
// step's shell only, then killing that one process. Nothing reaches the
// step's children, and the runner's own orphan sweep matches processes by an
// environment variable that `ps e` no longer shows on macOS. Children were
// reparented to launchd and kept running: xcodebuild held the only macOS
// build slot on Jarvis until its own watchdog gave up.
//
// ci-guard starts the step in a new session. Every descendant keeps that
// session ID even after its parent dies or it moves to its own process group
// (cmd/long-verify does), so the session identifies what the step owns. On
// SIGINT/SIGTERM/SIGHUP, or when its parent dies, ci-guard terminates the
// session, kills what is left, and shuts down simulators the step booted
// (scripts/with-ios-simulator.sh lists them in $FENNEC_CI_GUARD_SIMULATORS).
//
// Two fallbacks cover a guard that is itself killed before it finishes: a
// detached reaper repeats the cleanup as soon as the guard is gone, and every
// guard start sweeps sessions recorded by guards that are no longer running.
// Only sessions recorded by a guard are touched, only for the same user, and a
// record is ignored once its session leader's PID belongs to another process.
//
// Usage in a workflow step (exec makes the guard the process the runner
// signals):
//
//	run: exec sh scripts/ci-guard.sh --label ios -- bash scripts/check-ios.sh
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type record struct {
	SID           int    `json:"sid"`
	LeaderStarted string `json:"leader_started"`
	GuardPID      int    `json:"guard_pid"`
	GuardStarted  string `json:"guard_started"`
	UID           int    `json:"uid"`
	Label         string `json:"label"`
	Run           string `json:"run"`
	Simulators    string `json:"simulators"`
	Created       string `json:"created"`
}

type proc struct {
	pid, ppid, uid int
	started        string
	command        string
}

var logf = func(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "[ci-guard %s] %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
}

func stateDir() string {
	if dir := os.Getenv("FENNEC_CI_GUARD_DIR"); dir != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cache", "fennec-ci-guard")
}

// processes lists every process with its start time, as one ps call.
func processes() []proc {
	output, err := exec.Command("ps", "-axo", "pid=,ppid=,uid=,stat=,lstart=,command=").Output()
	if err != nil {
		return nil
	}
	var result []proc
	for _, line := range strings.Split(string(output), "\n") {
		fields := strings.Fields(line)
		// lstart is five fields: "Fri Dec  4 09:45:50 2026".
		if len(fields) < 10 || strings.HasPrefix(fields[3], "Z") {
			continue
		}
		pid, err1 := strconv.Atoi(fields[0])
		ppid, err2 := strconv.Atoi(fields[1])
		uid, err3 := strconv.Atoi(fields[2])
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		result = append(result, proc{pid, ppid, uid, strings.Join(fields[4:9], " "), strings.Join(fields[9:], " ")})
	}
	return result
}

func startedAt(pid int) string {
	for _, p := range processes() {
		if p.pid == pid {
			return p.started
		}
	}
	return ""
}

// alive reports whether pid is still the process that started at started.
func alive(pid int, started string) bool {
	return pid > 0 && started != "" && startedAt(pid) == started
}

// owned lists this user's processes in session sid, plus live descendants of
// root (a descendant that started its own session is still the step's while
// its parent chain is intact). It never includes this process.
func owned(sid, root int) []proc {
	all := processes()
	uid, self := os.Getuid(), os.Getpid()
	mine := map[int]bool{}
	children := map[int][]proc{}
	for _, p := range all {
		children[p.ppid] = append(children[p.ppid], p)
		if p.uid != uid || p.pid <= 1 || p.pid == self {
			continue
		}
		if got, err := unix.Getsid(p.pid); err == nil && got == sid {
			mine[p.pid] = true
		}
	}
	if root > 1 {
		queue := []int{root}
		for len(queue) > 0 {
			pid := queue[0]
			queue = queue[1:]
			for _, child := range children[pid] {
				if child.uid == uid && child.pid != self && !mine[child.pid] {
					mine[child.pid] = true
					queue = append(queue, child.pid)
				}
			}
		}
	}
	var result []proc
	for _, p := range all {
		if mine[p.pid] {
			result = append(result, p)
		}
	}
	return result
}

func signalAll(list []proc, sig syscall.Signal) {
	for _, p := range list {
		_ = syscall.Kill(p.pid, sig)
	}
}

func describe(list []proc) string {
	var lines []string
	for _, p := range list {
		command := p.command
		if len(command) > 160 {
			command = command[:160] + "…"
		}
		lines = append(lines, fmt.Sprintf("  %d (parent %d) %s", p.pid, p.ppid, command))
	}
	return strings.Join(lines, "\n")
}

// terminate stops session sid: SIGTERM, up to grace for a clean exit, then
// SIGKILL until nothing is left (bounded), then shuts down the simulators
// the step booted. It returns how many processes it found.
func terminate(sid, root int, simulators string, grace time.Duration) int {
	list := owned(sid, root)
	found := len(list)
	if found > 0 {
		logf("stopping %d process(es) of session %d:\n%s", found, sid, describe(list))
		signalAll(list, syscall.SIGTERM)
		deadline := time.Now().Add(grace)
		for time.Now().Before(deadline) {
			time.Sleep(200 * time.Millisecond)
			if list = owned(sid, 0); len(list) == 0 {
				break
			}
		}
		for round := 0; round < 10 && len(list) > 0; round++ {
			if round == 0 {
				logf("killing %d process(es) still running after %s:\n%s", len(list), grace, describe(list))
			}
			signalAll(list, syscall.SIGKILL)
			time.Sleep(200 * time.Millisecond)
			list = owned(sid, 0)
		}
		if len(list) > 0 {
			logf("%d process(es) of session %d survived SIGKILL:\n%s", len(list), sid, describe(list))
		}
	}
	shutdownSimulators(simulators)
	return found
}

func shutdownSimulators(path string) {
	data, err := os.ReadFile(path)
	if path == "" || err != nil {
		return
	}
	seen := map[string]bool{}
	for _, device := range strings.Fields(string(data)) {
		if seen[device] {
			continue
		}
		seen[device] = true
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		output, err := exec.CommandContext(ctx, "xcrun", "simctl", "shutdown", device).CombinedOutput()
		cancel()
		if err != nil && !strings.Contains(string(output), "current state: Shutdown") {
			logf("simulator %s shutdown: %v %s", device, err, strings.TrimSpace(string(output)))
		} else {
			logf("simulator %s shut down", device)
		}
	}
}

func forget(path string, r record) {
	if r.Simulators != "" {
		_ = os.Remove(r.Simulators)
	}
	_ = os.Remove(path)
}

func save(path string, r record) {
	data, _ := json.Marshal(r)
	if err := os.WriteFile(path+".tmp", data, 0600); err == nil {
		_ = os.Rename(path+".tmp", path)
	}
}

func readRecord(path string) (record, error) {
	var r record
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &r)
	}
	return r, err
}

// sweep cleans sessions whose guard is gone (killed before it finished).
func sweep(dir string, grace time.Duration) {
	paths, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	sort.Strings(paths)
	for _, path := range paths {
		r, err := readRecord(path)
		if err != nil || r.SID <= 1 {
			if info, statErr := os.Stat(path); statErr == nil && time.Since(info.ModTime()) > time.Minute {
				_ = os.Remove(path)
			}
			continue
		}
		if r.UID != os.Getuid() || alive(r.GuardPID, r.GuardStarted) {
			continue
		}
		// While any member lives, the kernel does not hand the session's ID
		// out again; a live leader with another start time means the session
		// ended and its PID was reused, so the record is stale.
		// No start time: the guard died right after starting the step, and
		// its reaper (which does not need one) cleans up.
		if started := startedAt(r.SID); r.LeaderStarted == "" || started != "" && started != r.LeaderStarted {
			logf("forgetting stale record %s (PID %d now belongs to another process)", filepath.Base(path), r.SID)
			forget(path, r)
			continue
		}
		if found := terminate(r.SID, 0, r.Simulators, grace); found > 0 {
			logf("cleaned up %d leftover process(es) of %s (%s)", found, r.Label, r.Run)
		}
		forget(path, r)
	}
}

func runIdentity() string {
	parts := []string{}
	for _, name := range []string{"GITHUB_WORKFLOW", "GITHUB_RUN_ID", "GITHUB_RUN_ATTEMPT", "GITHUB_JOB"} {
		if value := os.Getenv(name); value != "" {
			parts = append(parts, name+"="+value)
		}
	}
	return strings.Join(parts, " ")
}

// reap waits for the guard to exit and cleans up if it left its record
// behind (it was killed before it finished). It runs in its own session, so
// the cleanup cannot stop it, and starts before the step, so there is no
// moment when the step runs unwatched.
func reap(path string, guard int, grace time.Duration) int {
	for syscall.Kill(guard, 0) == nil {
		time.Sleep(500 * time.Millisecond)
	}
	// Leave the guard's own cleanup a moment to remove the record.
	time.Sleep(500 * time.Millisecond)
	r, err := readRecord(path)
	if err != nil {
		return 0
	}
	logf("guard %d of session %d (%s) exited without cleaning up; cleaning up", guard, r.SID, r.Label)
	terminate(r.SID, 0, r.Simulators, grace)
	forget(path, r)
	return 0
}

func run(args []string) int {
	if len(args) > 0 && args[0] == "reap" {
		options := flag.NewFlagSet("ci-guard reap", flag.ContinueOnError)
		guard := options.Int("guard", 0, "")
		path := options.String("record", "", "")
		grace := options.Duration("grace", 3*time.Second, "")
		if options.Parse(args[1:]) != nil || *guard <= 1 || *path == "" {
			return 2
		}
		return reap(*path, *guard, *grace)
	}
	if len(args) > 0 && args[0] == "sweep" {
		dir := stateDir()
		_ = os.MkdirAll(dir, 0700)
		sweep(dir, 3*time.Second)
		return 0
	}
	options := flag.NewFlagSet("ci-guard", flag.ContinueOnError)
	label := options.String("label", "step", "name for logs")
	grace := options.Duration("grace", 3*time.Second, "time for a clean exit after SIGTERM before SIGKILL")
	if err := options.Parse(args); err != nil || options.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: ci-guard [--label name] [--grace 3s] -- command args...")
		fmt.Fprintln(os.Stderr, "       ci-guard sweep")
		return 2
	}
	dir := stateDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 125
	}
	sweep(dir, *grace)

	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	parent := os.Getppid()
	path := filepath.Join(dir, fmt.Sprintf("guard-%d.json", os.Getpid()))
	r := record{
		GuardPID: os.Getpid(), GuardStarted: startedAt(os.Getpid()), UID: os.Getuid(),
		Label: *label, Run: runIdentity(), Created: time.Now().Format(time.RFC3339),
	}
	simulators, err := os.CreateTemp(dir, "simulators.*")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 125
	}
	_ = simulators.Close()
	r.Simulators = simulators.Name()
	if executable, err := os.Executable(); err == nil {
		reaper := exec.Command(executable, "reap", "--guard", strconv.Itoa(os.Getpid()), "--record", path, "--grace", grace.String())
		// Not the step's output pipe: the runner would wait for it to close.
		if log, err := os.OpenFile(filepath.Join(dir, "reaper.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600); err == nil {
			reaper.Stdout, reaper.Stderr = log, log
			defer log.Close()
		}
		reaper.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if reaper.Start() == nil {
			go func() { _ = reaper.Wait() }()
		}
	}
	command := exec.Command(options.Arg(0), options.Args()[1:]...)
	command.Stdin, command.Stdout, command.Stderr = os.Stdin, os.Stdout, os.Stderr
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	// scripts/with-ios-simulator.sh appends each simulator it boots.
	command.Env = append(os.Environ(), "FENNEC_CI_GUARD_DIR="+dir, "FENNEC_CI_GUARD_SIMULATORS="+r.Simulators)
	if err := command.Start(); err != nil {
		_ = os.Remove(r.Simulators)
		fmt.Fprintln(os.Stderr, err)
		return 127
	}
	sid := command.Process.Pid
	finished := make(chan error, 1)
	go func() { finished <- command.Wait() }()
	// Record the session at once for the reaper, then add the leader's start
	// time (a slow ps call on macOS) that the sweep needs.
	r.SID = sid
	save(path, r)
	r.LeaderStarted = startedAt(sid)
	save(path, r)

	stop := func(reason string, code int) int {
		signal.Ignore(syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
		logf("%s: stopping %s (session %d)", reason, *label, sid)
		terminate(sid, sid, r.Simulators, *grace)
		forget(path, r)
		return code
	}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-finished:
			code := 0
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
					code = 128 + int(status.Signal())
				} else {
					code = exit.ExitCode()
				}
			} else if err != nil {
				code = 1
			}
			// Anything the step left running in its session goes with it.
			if leftover := owned(sid, 0); len(leftover) > 0 {
				terminate(sid, 0, r.Simulators, *grace)
			} else {
				shutdownSimulators(r.Simulators)
			}
			forget(path, r)
			return code
		case received := <-signals:
			return stop("received "+received.String(), 128+int(received.(syscall.Signal)))
		case <-ticker.C:
			if os.Getppid() != parent {
				return stop("parent exited", 143)
			}
		}
	}
}

func main() { os.Exit(run(os.Args[1:])) }
