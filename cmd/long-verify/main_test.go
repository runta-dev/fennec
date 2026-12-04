package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestPhaseDeadlines(t *testing.T) {
	started := time.Now()
	budget := limits{startup: time.Second, test: time.Second, total: time.Hour, idle: time.Hour, report: time.Second, diagnostics: time.Second}
	for _, example := range []struct{ line, phase, reason string }{
		{"CompileSwift file.swift", "startup", "startup-timeout"},
		{"Test Case '-[Example testHang]' started.", "testing", "test-timeout"},
		{"FENNEC_PHASE report", "failure-report", "report-timeout"},
		{"Test Suite 'Example' failed at 12:00:00.", "failure-report", "report-timeout"},
		{"Collecting diagnostics", "diagnostics", "diagnostics-timeout"},
	} {
		t.Run(example.phase, func(t *testing.T) {
			state := monitor{phase: "startup", phaseAt: started, progress: started, tests: map[string]time.Time{}, xcode: true}
			state.observe(example.line, started)
			if state.phase != example.phase {
				t.Fatalf("phase %s", state.phase)
			}
			if got := state.expired(started.Add(2*time.Second), started, budget); got != example.reason {
				t.Fatalf("reason %s", got)
			}
		})
	}
}

func TestNoiseDoesNotHideStallOrResetTest(t *testing.T) {
	started := time.Now()
	state := monitor{phase: "startup", phaseAt: started, progress: started, tests: map[string]time.Time{}, xcode: true}
	state.observe("Test Case '-[Example testHang]' started.", started)
	state.observe("unrelated runtime log", started.Add(time.Second))
	state.observe("Test Case '-[Example testHang]' started.", started.Add(2*time.Second))
	if !state.tests["-[Example testHang]"].Equal(started) {
		t.Fatal("duplicate start reset test deadline")
	}
	state.observe("file.swift:4: error: -[Example testHang] : failed", started.Add(3*time.Second))
	if state.phase != "failure-report" {
		t.Fatal(state.phase)
	}
	state.observe("Test Case '-[Example testHang]' failed (4 seconds).", started.Add(4*time.Second))
	if len(state.tests) != 0 {
		t.Fatal("finished test remains active")
	}
}

// FEN-864: Xcode timing a test out (its allowance) fails only that test; the
// watchdog's own per-test deadline must not then end the whole round.
func TestXcodeTestTimeoutEndsOnlyThatTest(t *testing.T) {
	started := time.Now()
	budget := limits{startup: time.Hour, test: 3 * time.Minute, total: time.Hour, idle: time.Hour, report: time.Hour, diagnostics: time.Hour}
	state := monitor{phase: "startup", phaseAt: started, progress: started, tests: map[string]time.Time{}, xcode: true}
	state.observe("Test Case '-[UITests.Chat testLong]' started.", started)
	at := started.Add(3*time.Minute - time.Second)
	state.observe("Test Case '-[UITests.Chat testLong]' exceeded execution time allowance of 3 minutes. The test may have hung; check Xcode's test report for additional diagnostics.", at)
	if len(state.tests) != 0 || state.phase != "failure-report" {
		t.Fatalf("timed-out test still active: %v, phase %s", state.tests, state.phase)
	}
	state.observe("Test Case '-[UITests.Chat testNext]' started.", at.Add(5*time.Second))
	if got := state.expired(at.Add(10*time.Second), started, budget); got != "" {
		t.Fatalf("round ended after Xcode timed out one test: %s", got)
	}
}

func TestHangingFixture(t *testing.T) {
	mode := os.Getenv("FENNEC_WATCHDOG_FIXTURE")
	if mode == "" {
		t.Skip("subprocess fixture")
	}
	fmt.Println("Test Case '-[Watchdog testNeverReturns]' started.")
	for {
		time.Sleep(50 * time.Millisecond)
		if mode == "noisy" {
			fmt.Printf("runtime noise %d\n", time.Now().UnixNano())
		}
	}
}

func TestCommandOutcomes(t *testing.T) {
	for _, example := range []struct {
		name    string
		command []string
		code    int
		reason  string
	}{
		{"success", []string{"sh", "-c", "printf 'normal output\\n'"}, 0, "success"},
		{"failure", []string{"sh", "-c", "exit 7"}, 7, "command-failed"},
		{"launch", []string{"/nonexistent/fennec-command"}, 127, "start-error"},
	} {
		t.Run(example.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "artifacts")
			code := run(append([]string{"--output", dir, "--"}, example.command...))
			if code != example.code {
				t.Fatalf("exit %d", code)
			}
			assertCompletion(t, dir, example.code, example.reason)
			if example.name == "success" {
				data, _ := os.ReadFile(filepath.Join(dir, "command.log"))
				if string(data) != "normal output\n" {
					t.Fatalf("output %q", data)
				}
			}
		})
	}
}

func TestNeverReturningTest(t *testing.T) {
	for _, example := range []struct{ name, flag, reason, mode string }{
		{"idle", "--idle", "no-progress-timeout", "silent"},
		{"test", "--test", "test-timeout", "noisy"},
		{"round", "--total", "round-timeout", "noisy"},
	} {
		t.Run(example.name, func(t *testing.T) {
			t.Setenv("FENNEC_WATCHDOG_FIXTURE", example.mode)
			dir := filepath.Join(t.TempDir(), "artifacts")
			started := time.Now()
			code := run([]string{"--xcode", "--output", dir, example.flag, "300ms", "--diagnostics", "2s", "--grace", "200ms", "--", os.Args[0], "-test.run=^TestHangingFixture$"})
			if code != 124 {
				t.Fatalf("exit %d", code)
			}
			if elapsed := time.Since(started); elapsed > 4*time.Second {
				t.Fatalf("unbounded shutdown: %s", elapsed)
			}
			assertCompletion(t, dir, 124, example.reason)
			stacks, _ := filepath.Glob(filepath.Join(dir, "stack-*.txt"))
			if len(stacks) == 0 {
				t.Fatal("no stack artifact")
			}
			data, _ := os.ReadFile(filepath.Join(dir, "command.log"))
			if !strings.Contains(string(data), "testNeverReturns") {
				t.Fatal("missing test log")
			}
		})
	}
}

func assertCompletion(t *testing.T, dir string, code int, reason string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "completion.json"))
	if err != nil {
		t.Fatal(err)
	}
	var event struct {
		ExitCode int    `json:"exit_code"`
		Reason   string `json:"reason"`
	}
	if err = json.Unmarshal(data, &event); err != nil {
		t.Fatal(err)
	}
	if event.ExitCode != code || event.Reason != reason {
		t.Fatalf("completion %s", data)
	}
}

func TestSignalRunnerFixture(t *testing.T) {
	dir := os.Getenv("FENNEC_WATCHDOG_SIGNAL_FIXTURE")
	if dir == "" {
		t.Skip("subprocess fixture")
	}
	os.Exit(run([]string{"--output", dir, "--diagnostics", "100ms", "--grace", "100ms", "--", os.Args[0], "-test.run=^TestHangingFixture$"}))
}

func TestInterruptionCompletesAndReapsChild(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "artifacts")
	command := exec.Command(os.Args[0], "-test.run=^TestSignalRunnerFixture$")
	command.Env = append(os.Environ(), "FENNEC_WATCHDOG_SIGNAL_FIXTURE="+dir, "FENNEC_WATCHDOG_FIXTURE=silent")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill() })
	deadline := time.Now().Add(5 * time.Second)
	for {
		data, _ := os.ReadFile(filepath.Join(dir, "command.log"))
		if strings.Contains(string(data), "testNeverReturns") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("fixture did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { finished <- command.Wait() }()
	select {
	case err := <-finished:
		if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 143 {
			t.Fatalf("exit %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("interrupted watchdog did not complete")
	}
	assertCompletion(t, dir, 143, "interrupted")
	data, err := os.ReadFile(filepath.Join(dir, "processes.txt"))
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		t.Fatal("no child inventory")
	}
	pid, err := strconv.Atoi(fields[0])
	if err != nil {
		t.Fatal(err)
	}
	if err = syscall.Kill(pid, 0); err != syscall.ESRCH {
		t.Fatalf("child %d remains: %v", pid, err)
	}
}
