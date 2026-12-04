package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type limits struct {
	startup, test, total, idle, report, diagnostics, grace time.Duration
}

type monitor struct {
	phase             string
	phaseAt, progress time.Time
	tests             map[string]time.Time
	lastLine          string
	xcode             bool
}

var testStart = regexp.MustCompile(`Test [Cc]ase ['"](.+?)['"] started`)
var testEnd = regexp.MustCompile(`Test [Cc]ase ['"](.+?)['"] (passed|failed|skipped)`)

// Xcode's own per-test timeout ends a test with this line and no
// passed/failed line, then relaunches the runner for the next test; the
// watchdog must let that test go, not end the round for it (FEN-864).
var testTimedOut = regexp.MustCompile(`Test [Cc]ase ['"](.+?)['"] exceeded execution time allowance`)

func (state *monitor) observe(line string, now time.Time) {
	line = strings.TrimSpace(line)
	if line == "" || line == state.lastLine {
		return
	}
	state.lastLine = line
	lower := strings.ToLower(line)
	phase := state.phase
	progress := !state.xcode
	if strings.Contains(lower, "collecting diagnostics") || strings.Contains(lower, "simctl diagnose") || strings.Contains(lower, "log collect") || line == "FENNEC_PHASE diagnostics" {
		phase, progress = "diagnostics", true
	} else if strings.Contains(lower, "recordissue") || strings.Contains(lower, "test failure") || (state.phase == "testing" && strings.Contains(lower, "error:")) || line == "FENNEC_PHASE report" {
		phase, progress = "failure-report", true
	} else if match := testStart.FindStringSubmatch(line); match != nil {
		if _, active := state.tests[match[1]]; active {
			return
		}
		state.tests[match[1]] = now
		phase, progress = "testing", true
	} else if match := testTimedOut.FindStringSubmatch(line); match != nil {
		delete(state.tests, match[1])
		phase, progress = "failure-report", true
	} else if match := testEnd.FindStringSubmatch(line); match != nil {
		delete(state.tests, match[1])
		phase, progress = "testing", true
		if match[2] == "failed" {
			phase = "failure-report"
		}
	} else if strings.HasPrefix(lower, "test suite ") && !strings.Contains(lower, " started") {
		phase, progress = "failure-report", true
	} else if strings.HasPrefix(lower, "test suite ") || line == "Testing started" || line == "FENNEC_PHASE testing" {
		phase, progress = "testing", true
	} else if strings.HasPrefix(line, "Executed ") || strings.Contains(line, "** TEST ") {
		phase, progress = "failure-report", true
	} else if state.phase == "startup" {
		for _, prefix := range []string{"Compile", "Swift", "Ld ", "CodeSign ", "Copy", "Process", "Touch ", "Create", "Write", "PhaseScriptExecution "} {
			if strings.HasPrefix(line, prefix) {
				progress = true
				break
			}
		}
	}
	if phase != state.phase {
		state.phase, state.phaseAt = phase, now
		fmt.Printf("\nLONG_VERIFY phase=%s\n", phase)
	}
	if progress {
		state.progress = now
	}
}

func (state *monitor) expired(now, started time.Time, budget limits) string {
	if now.Sub(started) >= budget.total {
		return "round-timeout"
	}
	if state.phase == "startup" && now.Sub(state.phaseAt) >= budget.startup {
		return "startup-timeout"
	}
	if state.phase == "diagnostics" && now.Sub(state.phaseAt) >= budget.diagnostics {
		return "diagnostics-timeout"
	}
	if state.phase == "failure-report" && now.Sub(state.phaseAt) >= budget.report {
		return "report-timeout"
	}
	for _, since := range state.tests {
		if now.Sub(since) >= budget.test {
			return "test-timeout"
		}
	}
	if now.Sub(state.progress) >= budget.idle {
		return "no-progress-timeout"
	}
	return ""
}

type process struct {
	pid, parent int
	command     string
}

func processes(ctx context.Context) []process {
	output, _ := exec.CommandContext(ctx, "ps", "-axo", "pid=,ppid=,command=").Output()
	var result []process
	for _, line := range strings.Split(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		pid, _ := strconv.Atoi(fields[0])
		parent, _ := strconv.Atoi(fields[1])
		result = append(result, process{pid, parent, strings.Join(fields[2:], " ")})
	}
	return result
}

func descendants(all []process, root int) []process {
	owned := map[int]bool{root: true}
	for changed := true; changed; {
		changed = false
		for _, proc := range all {
			if owned[proc.parent] && !owned[proc.pid] {
				owned[proc.pid] = true
				changed = true
			}
		}
	}
	var result []process
	for _, proc := range all {
		if owned[proc.pid] {
			result = append(result, proc)
		}
	}
	return result
}

func capture(root int, dir, device string, budget time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	owned := descendants(processes(ctx), root)
	if runtime.GOOS == "darwin" && device != "" {
		output, _ := exec.CommandContext(ctx, "xcrun", "simctl", "spawn", device, "launchctl", "list").Output()
		for _, line := range strings.Split(string(output), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 3 && strings.Contains(strings.ToLower(fields[2]), "fennec") {
				if pid, err := strconv.Atoi(fields[0]); err == nil && pid > 0 {
					owned = append(owned, process{pid: pid, command: fields[2]})
				}
			}
		}
	}
	var inventory strings.Builder
	for _, proc := range owned {
		fmt.Fprintf(&inventory, "%d %d %s\n", proc.pid, proc.parent, proc.command)
	}
	_ = os.WriteFile(filepath.Join(dir, "processes.txt"), []byte(inventory.String()), 0600)
	for index := len(owned) - 1; index >= 0 && ctx.Err() == nil; index-- {
		proc := owned[index]
		path := filepath.Join(dir, fmt.Sprintf("stack-%d.txt", proc.pid))
		if runtime.GOOS == "darwin" {
			output, err := exec.CommandContext(ctx, "sample", strconv.Itoa(proc.pid), "1", "-file", path).CombinedOutput()
			if err != nil {
				_ = os.WriteFile(path+".error", append(output, []byte(err.Error())...), 0600)
			}
		} else {
			var content strings.Builder
			for _, name := range []string{"stack", "wchan", "status"} {
				data, err := os.ReadFile(fmt.Sprintf("/proc/%d/%s", proc.pid, name))
				fmt.Fprintf(&content, "%s: %s (%v)\n", name, data, err)
			}
			_ = os.WriteFile(path, []byte(content.String()), 0600)
		}
	}
}

func run(args []string) (code int) {
	options := flag.NewFlagSet("long-verify", flag.ContinueOnError)
	var budget limits
	options.DurationVar(&budget.startup, "startup", 20*time.Minute, "deadline until tests start (or generic command exits)")
	options.DurationVar(&budget.test, "test", 3*time.Minute, "per-test deadline")
	options.DurationVar(&budget.total, "total", 60*time.Minute, "whole command deadline")
	options.DurationVar(&budget.idle, "idle", 5*time.Minute, "deadline without progress")
	options.DurationVar(&budget.report, "report", 2*time.Minute, "failure report deadline")
	options.DurationVar(&budget.diagnostics, "diagnostics", 30*time.Second, "diagnostic phase and watchdog capture budget")
	options.DurationVar(&budget.grace, "grace", 5*time.Second, "termination grace before SIGKILL")
	xcode := options.Bool("xcode", false, "parse Xcode test/build progress")
	device := options.String("device", os.Getenv("FENNEC_SIMULATOR_UDID"), "owned simulator for app/runner stack capture")
	output := options.String("output", "", "new artifact directory (must not exist)")
	started := time.Now()
	reason := "invalid-arguments"
	var dir string
	defer func() {
		event := map[string]any{"event": "completed", "exit_code": code, "reason": reason, "elapsed_seconds": time.Since(started).Seconds(), "artifacts": dir}
		data, _ := json.Marshal(event)
		if dir != "" {
			_ = os.WriteFile(filepath.Join(dir, "completion.json"), append(data, '\n'), 0600)
		}
		fmt.Printf("\nLONG_VERIFY_COMPLETE %s\n", data)
	}()
	if err := options.Parse(args); err != nil {
		return 2
	}
	if options.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: long-verify [limits] -- command args...")
		return 2
	}
	for _, duration := range []time.Duration{budget.startup, budget.test, budget.total, budget.idle, budget.report, budget.diagnostics, budget.grace} {
		if duration <= 0 {
			fmt.Fprintln(os.Stderr, "all limits must be positive")
			return 2
		}
	}
	var err error
	if *output == "" {
		dir, err = os.MkdirTemp("", "fennec-verify-")
	} else {
		err = os.Mkdir(*output, 0700)
		if err == nil {
			dir = *output
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		reason = "artifact-error"
		return 125
	}
	log, err := os.OpenFile(filepath.Join(dir, "command.log"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		reason = "artifact-error"
		return 125
	}
	defer log.Close()
	reader, err := os.Open(log.Name())
	if err != nil {
		reason = "artifact-error"
		return 125
	}
	defer reader.Close()
	command := exec.Command(options.Arg(0), options.Args()[1:]...)
	command.Stdout, command.Stderr = log, log
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(signals)
	if err = command.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		reason = "start-error"
		return 127
	}
	finished := make(chan error, 1)
	go func() { finished <- command.Wait() }()
	state := monitor{phase: "startup", phaseAt: started, progress: started, tests: map[string]time.Time{}, xcode: *xcode}
	fmt.Printf("LONG_VERIFY phase=startup artifacts=%s pid=%d\n", dir, command.Process.Pid)
	pending := ""
	drain := func() {
		buffer := make([]byte, 64*1024)
		for count := 0; count < 16; count++ {
			n, readErr := reader.Read(buffer)
			if n > 0 {
				_, _ = os.Stdout.Write(buffer[:n])
				pending += string(buffer[:n])
				for {
					index := strings.IndexAny(pending, "\n\r")
					if index < 0 {
						break
					}
					state.observe(pending[:index], time.Now())
					pending = pending[index+1:]
				}
				if len(pending) > 64*1024 {
					state.observe(pending, time.Now())
					pending = ""
				}
			}
			if readErr != nil {
				break
			}
		}
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	nextProcessCheck := started
	for {
		select {
		case err = <-finished:
			drain()
			reason = "success"
			if err != nil {
				reason = "command-failed"
				if exit, ok := err.(*exec.ExitError); ok {
					if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
						return 128 + int(status.Signal())
					}
					return exit.ExitCode()
				}
				return 1
			}
			return 0
		case received := <-signals:
			reason = "interrupted"
			code = 128 + int(received.(syscall.Signal))
		case now := <-ticker.C:
			drain()
			if *xcode && now.After(nextProcessCheck) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				for _, proc := range descendants(processes(ctx), command.Process.Pid) {
					if strings.Contains(proc.command, "simctl diagnose") || strings.Contains(proc.command, "log collect") {
						state.observe("FENNEC_PHASE diagnostics", now)
					}
				}
				cancel()
				nextProcessCheck = now.Add(time.Second)
			}
			reason = state.expired(now, started, budget)
			if reason == "" {
				continue
			}
			code = 124
		}
		fmt.Printf("\nLONG_VERIFY stopping reason=%s phase=%s; capturing stacks before termination\n", reason, state.phase)
		capture(command.Process.Pid, dir, *device, budget.diagnostics)
		_ = syscall.Kill(-command.Process.Pid, syscall.SIGTERM)
		select {
		case <-finished:
		case <-time.After(budget.grace):
		}
		_ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		drain()
		return code
	}
}

func main() { os.Exit(run(os.Args[1:])) }
