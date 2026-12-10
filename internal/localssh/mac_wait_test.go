package localssh

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func shortMacWait(t *testing.T, grace time.Duration) {
	t.Helper()
	shortRelayRetry(t)
	previousGrace, previousProbe := macWaitGrace, macWaitProbe
	macWaitGrace, macWaitProbe = grace, time.Millisecond
	t.Cleanup(func() { macWaitGrace, macWaitProbe = previousGrace, previousProbe })
}

type waitLog struct {
	mu    sync.Mutex
	calls []bool
}

func (w *waitLog) wait(waiting bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.calls = append(w.calls, waiting)
}

func (w *waitLog) got() []bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]bool(nil), w.calls...)
}

func TestMacRelayReportsAMacThatStaysAway(t *testing.T) {
	shortMacWait(t, 50*time.Millisecond)
	h := newMacServer(t, 0)
	options := h.options()
	options.Dial = func(context.Context) (net.Conn, error) { return closedRelayConnection(t), nil }
	var log waitLog
	options.Wait = log.wait
	client := h.client(t, options)
	_, stderr, err := run(t, client, "must not run", "")
	if err == nil || !strings.Contains(stderr, "asleep or offline") || !strings.Contains(stderr, "retry this command") {
		t.Fatal(err, stderr)
	}
	if got := log.got(); len(got) != 1 || !got[0] {
		t.Fatalf("wait reports %v, want one wait", got)
	}
	select {
	case <-h.opened:
		t.Fatal("command ran without the Mac")
	default:
	}
}

func TestMacRelayBlipWithinGraceRunsTheCommandWithoutAWait(t *testing.T) {
	shortMacWait(t, 5*time.Second)
	h := newMacServer(t, 0)
	options := h.options()
	dial := options.Dial
	var failed atomic.Int32
	options.Report = func(phase string, _ error) {
		if strings.HasPrefix(phase, "dial retry ") || phase == "dial failed" {
			failed.Add(1)
		}
	}
	options.Dial = func(ctx context.Context) (net.Conn, error) {
		if failed.Load() < 5 {
			return closedRelayConnection(t), nil
		}
		return dial(ctx)
	}
	var log waitLog
	options.Wait = log.wait
	client := h.client(t, options)
	out, stderr, err := run(t, client, "after the blip", "")
	if err != nil || out != "ran after the blip\n" {
		t.Fatal(out, stderr, err)
	}
	if got := log.got(); len(got) != 1 || got[0] {
		t.Fatalf("wait reports %v, want only the reached report", got)
	}
}

func TestMacRelayWithoutWaitKeepsFailingFast(t *testing.T) {
	shortMacWait(t, time.Hour)
	h := newMacServer(t, 0)
	options := h.options()
	options.Dial = func(context.Context) (net.Conn, error) { return closedRelayConnection(t), nil }
	client := h.client(t, options)
	done := make(chan error, 1)
	go func() { _, _, err := run(t, client, "must not run", ""); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("ran without the Mac")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a relay without Wait waited for the Mac")
	}
}

func TestMacWaitReporterClearsOnlyAReportedWait(t *testing.T) {
	home := t.TempDir()
	const device = "5d4282fd9e41e0dc1f42f5ee126e6eb7"
	session := "4d9517ca2e225343ea4c97e7d5fb7c7a"
	os.MkdirAll(filepath.Join(home, ".local/fennec/relay-"+device), 0o700)
	var calls []bool
	var fail error
	previous := MacWaitHook
	MacWaitHook = func(_, gotSession, gotDevice, name string, waiting bool) error {
		if gotSession != session || gotDevice != device || name != "Mac" {
			t.Fatalf("hook got %s %s %s", gotSession, gotDevice, name)
		}
		calls = append(calls, waiting)
		return fail
	}
	t.Cleanup(func() { MacWaitHook = previous })
	marker := filepath.Join(home, ".local/fennec/relay-"+device, "waiting-"+session)
	report := func(waiting bool) { macWaitReport(home, session, device, "Mac", marker, waiting) }

	report(false)
	if len(calls) != 0 {
		t.Fatal("a session that never waited touched the board")
	}
	fail = errors.New("no working request")
	report(true)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a wait the board did not take left a marker")
	}
	fail = nil
	report(true)
	report(false)
	if _, err := os.Stat(marker); err == nil || len(calls) != 3 || !calls[1] || calls[2] {
		t.Fatalf("calls %v, marker err %v", calls, err)
	}
}

func TestCallerSessionIsTheNearestAgentSessionDirectory(t *testing.T) {
	home := "/root"
	cwd := map[int]string{40: "/root/repos/runta-dev/fennec", 30: "/root/repos", 20: "/root/.fen/4d9517ca2e225343ea4c97e7d5fb7c7a", 10: "/"}
	parent := map[int]string{40: "40 (ssh) S 30 1", 30: "30 (bash -c x) S 20 1", 20: "20 (claude) S 10 1", 10: "10 (herdr) S 1 1"}
	link := func(path string) (string, error) {
		var pid int
		for p := range cwd {
			if strings.HasPrefix(path, filepath.Join("/proc", strconv.Itoa(p))+"/") {
				pid = p
			}
		}
		if dir, ok := cwd[pid]; ok {
			return dir, nil
		}
		return "", os.ErrNotExist
	}
	read := func(path string) ([]byte, error) {
		for p, stat := range parent {
			if path == filepath.Join("/proc", strconv.Itoa(p), "stat") {
				return []byte(stat), nil
			}
		}
		return nil, os.ErrNotExist
	}
	if got := callerSession(home, 40, link, read); got != "4d9517ca2e225343ea4c97e7d5fb7c7a" {
		t.Fatalf("session %q", got)
	}
	cwd[20] = "/root/.fen/board"
	if got := callerSession(home, 40, link, read); got != "" {
		t.Fatalf("a non-session directory became session %q", got)
	}
}

func TestMacDisplayName(t *testing.T) {
	for alias, want := range map[string]string{
		"Jordans-MacBook-Pro.local": "Jordans-MacBook-Pro",
		"JordansMac-mini.local.3bd": "JordansMac-mini",
		"studio":                    "studio",
		"fennec-device-5d4282fd9e41e0dc1f42f5ee126e6eb7": "Mac",
	} {
		if got := macDisplayName(alias); got != want {
			t.Errorf("%s: %q, want %q", alias, got, want)
		}
	}
}

func TestMacOnlineInterestMarkersAndCallerDetection(t *testing.T) {
	home := t.TempDir()
	const device = "5d4282fd9e41e0dc1f42f5ee126e6eb7"
	for _, session := range []string{"4d9517ca2e225343ea4c97e7d5fb7c7a", "fresh-grade"} {
		if HasMacOnlineInterest(home, device, session) {
			t.Fatalf("unexpected initial interest for %s", session)
		}
		if err := MarkMacOnlineInterest(home, device, session); err != nil {
			t.Fatal(err)
		}
		if !HasMacOnlineInterest(home, device, session) {
			t.Fatalf("missing marked interest for %s", session)
		}
		ClearMacOnlineInterest(home, device, session)
		if HasMacOnlineInterest(home, device, session) {
			t.Fatalf("interest not cleared for %s", session)
		}
	}
	if got := threadRunSession("fennec-c98514/872/agy/4d9517ca2e225343ea4c97e7d5fb7c7a"); got != "4d9517ca2e225343ea4c97e7d5fb7c7a" {
		t.Fatalf("threadRunSession=%q", got)
	}
	if got := threadRunSession("fennec-c98514/872/agy/board"); got != "" {
		t.Fatalf("invalid threadRunSession accepted: %q", got)
	}
}

func TestMacRelayOnMacReachabilityTracksFailureAndRecovery(t *testing.T) {
	shortMacWait(t, 50*time.Millisecond)
	h := newMacServer(t, 0)
	options := h.options()
	dial := options.Dial
	var fail atomic.Bool
	fail.Store(true)
	options.Dial = func(ctx context.Context) (net.Conn, error) {
		if fail.Load() {
			return closedRelayConnection(t), nil
		}
		return dial(ctx)
	}
	var reach waitLog
	options.OnMacReachability = reach.wait
	client := h.client(t, options)
	if _, _, err := run(t, client, "offline", ""); err == nil {
		t.Fatal("expected failure while Mac is offline")
	}
	if got := reach.got(); len(got) != 1 || got[0] {
		t.Fatalf("reachability=%v, want [false]", got)
	}
	fail.Store(false)
	out, stderr, err := run(t, client, "online", "")
	if err != nil || out != "ran online\n" {
		t.Fatal(out, stderr, err)
	}
	if got := reach.got(); len(got) != 2 || got[0] || !got[1] {
		t.Fatalf("reachability=%v, want [false true]", got)
	}
}
