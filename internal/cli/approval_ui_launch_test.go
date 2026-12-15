package cli

import (
	"context"
	"errors"
	"fennec/internal/localssh"
	"reflect"
	"sync"
	"testing"
)

func testApprovalServices(app func() (string, error), run func(context.Context, string, ...string) error) *daemonServices {
	return &daemonServices{epoch: 1, approvals: map[string]localssh.Event{}, approvalUIApp: app, approvalUIRun: run}
}

func recordingRunner(probeErr error) (*[][]string, func(context.Context, string, ...string) error) {
	var mu sync.Mutex
	var calls [][]string
	return &calls, func(_ context.Context, name string, args ...string) error {
		mu.Lock()
		calls = append(calls, append([]string{name}, args...))
		mu.Unlock()
		if len(args) > 0 && args[0] == "--platform-ui-running" {
			return probeErr
		}
		return nil
	}
}

func TestApprovalUILaunchWhenNotRunning(t *testing.T) {
	const app = "/Applications/Fennec.app"
	calls, run := recordingRunner(errors.New("not running"))
	s := testApprovalServices(func() (string, error) { return app, nil }, run)
	s.handleApprovalEvent(context.Background(), 1, localssh.Event{Type: "approval", ID: "a1"})
	s.workers.Wait()
	want := [][]string{
		{app + "/Contents/MacOS/Fennec", "--platform-ui-running", app},
		{"/usr/bin/open", "-g", app, "--args", "--installed-application", app},
	}
	if !reflect.DeepEqual(*calls, want) {
		t.Fatalf("calls = %q, want %q", *calls, want)
	}
}

func TestApprovalUILaunchSkippedWhenRunning(t *testing.T) {
	const app = "/Applications/Fennec.app"
	calls, run := recordingRunner(nil)
	s := testApprovalServices(func() (string, error) { return app, nil }, run)
	s.handleApprovalEvent(context.Background(), 1, localssh.Event{Type: "approval", ID: "a1"})
	s.workers.Wait()
	want := [][]string{{app + "/Contents/MacOS/Fennec", "--platform-ui-running", app}}
	if !reflect.DeepEqual(*calls, want) {
		t.Fatalf("calls = %q, want %q", *calls, want)
	}
}

func TestApprovalUILaunchDebouncesInFlightAndRepeatedID(t *testing.T) {
	const app = "/Applications/Fennec.app"
	openStarted, releaseOpen := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	probes, opens := 0, 0
	s := testApprovalServices(func() (string, error) { return app, nil }, func(_ context.Context, _ string, args ...string) error {
		mu.Lock()
		if len(args) > 0 && args[0] == "--platform-ui-running" {
			probes++
			mu.Unlock()
			return errors.New("not running")
		}
		opens++
		first := opens == 1
		mu.Unlock()
		if first {
			close(openStarted)
			<-releaseOpen
		}
		return nil
	})
	s.handleApprovalEvent(context.Background(), 1, localssh.Event{Type: "approval", ID: "a1"})
	<-openStarted
	s.handleApprovalEvent(context.Background(), 1, localssh.Event{Type: "approval", ID: "a2"})
	s.handleApprovalEvent(context.Background(), 1, localssh.Event{Type: "approval", ID: "a3"})
	close(releaseOpen)
	s.workers.Wait()
	if probes != 1 || opens != 1 {
		t.Fatalf("in-flight debounce: probes=%d opens=%d", probes, opens)
	}
	s.handleApprovalEvent(context.Background(), 1, localssh.Event{Type: "approval", ID: "a1"})
	s.workers.Wait()
	if probes != 1 || opens != 1 {
		t.Fatalf("repeated approval id: probes=%d opens=%d", probes, opens)
	}
}

func TestApprovalUILaunchSkippedWhenAppUnresolvable(t *testing.T) {
	calls, run := recordingRunner(nil)
	s := testApprovalServices(func() (string, error) { return "", errors.New("not packaged") }, run)
	s.handleApprovalEvent(context.Background(), 1, localssh.Event{Type: "approval", ID: "a1"})
	s.workers.Wait()
	if len(*calls) != 0 {
		t.Fatalf("unexpected commands: %q", *calls)
	}
}
