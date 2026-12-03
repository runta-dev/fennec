package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fennec/internal/control"
	"fennec/internal/wrapped"
)

func TestWrappedOpenSurfacesFaultsAndLaunchLog(t *testing.T) {
	home := t.TempDir()
	logPath := filepath.Join(home, ".config", "fennec", "logs", "wrapped-launch.log")
	f := newAskFake(t, "", false)
	r := &wrappedRunner{io: f.io, logPath: logPath, now: time.Now}

	if _, err := r.open(context.Background(), json.RawMessage(`{}`)); errFaultCode(err) != "consent_required" {
		t.Fatalf("consent: %v", err)
	}

	r.io.detect = func(string) []string { return nil }
	if _, err := r.open(context.Background(), json.RawMessage(`{"read_consent":true}`)); err != nil {
		t.Fatal(err)
	}
	view := waitWrappedJob(r, 2*time.Second)
	if view.State != "error" || view.Code != "no_history" {
		t.Fatalf("no history: %+v", view)
	}
	if data, err := os.ReadFile(logPath); err != nil || !strings.Contains(string(data), `"code":"no_history"`) {
		t.Fatalf("launch log: %s err=%v", data, err)
	}

	r.io.detect = func(string) []string { return []string{"claude"} }
	r.io.collect = func(string, wrapped.Options) wrapped.Report {
		f.collected++
		return wrapped.Report{Year: 2026, Agents: map[string]wrapped.Stats{}}
	}
	if _, err := r.open(context.Background(), json.RawMessage(`{"read_consent":true}`)); err != nil {
		t.Fatal(err)
	}
	view = waitWrappedJob(r, 2*time.Second)
	if view.State != "error" || view.Code != "no_activity" {
		t.Fatalf("no activity: %+v", view)
	}
}

func TestWrappedOpenSurfacesBrowserError(t *testing.T) {
	f := newAskFake(t, "", false)
	r := &wrappedRunner{io: f.io, logPath: filepath.Join(t.TempDir(), "wrapped-launch.log"), now: time.Now}
	r.io.open = func(string) error { return errors.New("open blocked") }
	if _, err := r.open(context.Background(), json.RawMessage(`{"read_consent":true}`)); err != nil {
		t.Fatal(err)
	}
	view := waitWrappedJob(r, 2*time.Second)
	if view.State != "error" || view.Code != "open_failed" {
		t.Fatalf("open failed: %+v", view)
	}
	if data, _ := os.ReadFile(r.logPath); !strings.Contains(string(data), `"code":"open_failed"`) {
		t.Fatalf("launch log missing open_failed: %s", data)
	}
}

func TestWrappedOpenIdempotentWhileRunning(t *testing.T) {
	f := newAskFake(t, "", false)
	started := make(chan struct{})
	release := make(chan struct{})
	var collects atomic.Int32
	f.io.collect = func(string, wrapped.Options) wrapped.Report {
		collects.Add(1)
		close(started)
		<-release
		r := wrapped.Report{Year: 2026, Agents: map[string]wrapped.Stats{
			"claude": {Sessions: 1},
		}}
		_ = r.ApplyPasted(nil)
		return r
	}
	r := &wrappedRunner{io: f.io, logPath: filepath.Join(t.TempDir(), "wrapped-launch.log"), now: time.Now}
	if _, err := r.open(context.Background(), json.RawMessage(`{"read_consent":true}`)); err != nil {
		t.Fatal(err)
	}
	<-started
	second, err := r.open(context.Background(), json.RawMessage(`{"read_consent":true,"ask_agents":true}`))
	if err != nil {
		t.Fatal(err)
	}
	view := second.(wrappedStatusView)
	if view.State != "running" {
		t.Fatalf("second open: %+v", view)
	}
	close(release)
	done := waitWrappedJob(r, 2*time.Second)
	if done.State != "done" || collects.Load() != 1 {
		t.Fatalf("want one collect, got %d view=%+v", collects.Load(), done)
	}
}

func TestWrappedOpenAskOffSkipsModelCalls(t *testing.T) {
	f := newAskFake(t, "", false)
	r := &wrappedRunner{io: f.io, logPath: filepath.Join(t.TempDir(), "wrapped-launch.log"), now: time.Now}
	if _, err := r.open(context.Background(), json.RawMessage(`{"read_consent":true,"ask_agents":false}`)); err != nil {
		t.Fatal(err)
	}
	view := waitWrappedJob(r, 2*time.Second)
	if view.State != "done" || len(f.asked) != 0 {
		t.Fatalf("asked=%v view=%+v", f.asked, view)
	}
}

func TestWrappedOpenReportsAskStage(t *testing.T) {
	f := newAskFake(t, "", false)
	sawAsk := make(chan struct{}, 1)
	r := &wrappedRunner{io: f.io, logPath: filepath.Join(t.TempDir(), "wrapped-launch.log"), now: time.Now}
	f.io.askAgent = func(_ context.Context, agent, prompt string) (string, error) {
		f.asked = append(f.asked, agent)
		view := r.snapshot()
		if view.Stage == wrapped.StageAsk && view.AskIndex >= 1 {
			select {
			case sawAsk <- struct{}{}:
			default:
			}
		}
		return "Working with you feels easy and kind.\n", nil
	}
	r.io = f.io
	if _, err := r.open(context.Background(), json.RawMessage(`{"read_consent":true,"ask_agents":true}`)); err != nil {
		t.Fatal(err)
	}
	view := waitWrappedJob(r, 5*time.Second)
	if view.State != "done" || len(f.asked) == 0 {
		t.Fatalf("view=%+v asked=%v", view, f.asked)
	}
	select {
	case <-sawAsk:
	default:
		t.Fatal("never observed ask stage while agents ran")
	}
}

func TestWrappedStatusIdle(t *testing.T) {
	r := &wrappedRunner{logPath: "/tmp/wrapped-launch.log"}
	view, err := r.status(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if view.(wrappedStatusView).State != "idle" {
		t.Fatalf("%+v", view)
	}
}

func TestWrappedAskWriteSurfacesOpenError(t *testing.T) {
	f := newAskFake(t, "", false)
	r := &wrappedRunner{io: f.io, logPath: filepath.Join(t.TempDir(), "wrapped-launch.log"), now: time.Now}
	if _, err := r.open(context.Background(), json.RawMessage(`{"read_consent":true}`)); err != nil {
		t.Fatal(err)
	}
	if waitWrappedJob(r, 2*time.Second).State != "done" {
		t.Fatal("setup open")
	}
	r.io.open = func(string) error { return errors.New("no browser") }
	_, err := r.ask(context.Background(), nil)
	if errFaultCode(err) != "open_failed" {
		t.Fatalf("err=%v", err)
	}
	var fault *control.Fault
	if !errors.As(err, &fault) || fault.Message == "" {
		t.Fatalf("want fault message, got %v", err)
	}
}
