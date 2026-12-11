package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fennec/internal/audit"
	"fennec/internal/control"
	"fennec/internal/wrapped"
	"fennec/internal/wrapped/render"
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
	// The run writes its launch-log line just after it publishes the error.
	var data []byte
	var err error
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if data, err = os.ReadFile(logPath); err == nil && strings.Contains(string(data), `"code":"no_history"`) {
			break
		}
	}
	if err != nil || !strings.Contains(string(data), `"code":"no_history"`) {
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
	var data []byte
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if data, _ = os.ReadFile(r.logPath); strings.Contains(string(data), `"code":"open_failed"`) {
			break
		}
	}
	if !strings.Contains(string(data), `"code":"open_failed"`) {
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

func TestWrappedRunnerReopenReusesLastPageWithoutRerun(t *testing.T) {
	f := newAskFake(t, "", false)
	r := &wrappedRunner{io: f.io, logPath: filepath.Join(t.TempDir(), "wrapped-launch.log"), now: time.Now}

	if _, err := r.reopen(context.Background(), nil); errFaultCode(err) != "not_open" {
		t.Fatalf("reopen before any run: %v", err)
	}

	if _, err := r.open(context.Background(), json.RawMessage(`{"read_consent":true,"ask_agents":true}`)); err != nil {
		t.Fatal(err)
	}
	view := waitWrappedJob(r, 5*time.Second)
	if view.State != "done" || view.Result == nil {
		t.Fatalf("setup open: %+v", view)
	}
	collected, asked, decks, opened := f.collected, len(f.asked), len(f.decks), len(f.opened)

	res, err := r.reopen(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.opened) != opened+1 || f.opened[len(f.opened)-1] == f.opened[opened-1] {
		t.Fatalf("opened %v", f.opened)
	}
	if _, err := os.Stat(f.opened[opened-1]); !os.IsNotExist(err) {
		t.Fatalf("previous open path survived Open again: %v", err)
	}
	page, err := os.ReadFile(f.opened[opened])
	if err != nil || !strings.Contains(string(page), "pngBlob(sv,name())") {
		t.Fatalf("reopened page lacks current export handler: %v", err)
	}
	if got := res.(wrappedResult).Path; got != view.Result.Path || filepath.Base(got) != "index.html" {
		t.Fatalf("reopen path %q, want %q", got, view.Result.Path)
	}
	if f.collected != collected || len(f.asked) != asked || len(f.decks) != decks {
		t.Fatalf("reopen re-ran: collect %d->%d ask %d->%d decks %d->%d", collected, f.collected, asked, len(f.asked), decks, len(f.decks))
	}
	if after := r.snapshot(); after.State != "done" || after.Result == nil || after.Result.Path != view.Result.Path {
		t.Fatalf("reopen changed the job: %+v", after)
	}
}

func TestWrappedRunnerReopenSurfacesOpenErrors(t *testing.T) {
	f := newAskFake(t, "", false)
	r := &wrappedRunner{io: f.io, logPath: filepath.Join(t.TempDir(), "wrapped-launch.log"), now: time.Now}
	if _, err := r.open(context.Background(), json.RawMessage(`{"read_consent":true}`)); err != nil {
		t.Fatal(err)
	}
	view := waitWrappedJob(r, 5*time.Second)
	if view.State != "done" {
		t.Fatalf("setup open: %+v", view)
	}

	r.io.open = func(string) error { return errors.New("no browser") }
	_, err := r.reopen(context.Background(), nil)
	var fault *control.Fault
	if !errors.As(err, &fault) || fault.Code != "open_failed" || fault.Message == "" {
		t.Fatalf("want open_failed fault, got %v", err)
	}

	// The page is kept: once the opener works again, reopen works.
	r.io.open = func(string) error { return nil }
	if _, err := r.reopen(context.Background(), nil); err != nil {
		t.Fatalf("reopen after a failed open: %v", err)
	}

	if err := os.Remove(view.Result.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := r.reopen(context.Background(), nil); errFaultCode(err) != "page_missing" {
		t.Fatalf("want page_missing, got %v", err)
	}
}

func TestWrappedRunnerReopenIsIdempotentInFlight(t *testing.T) {
	f := newAskFake(t, "", false)
	r := &wrappedRunner{io: f.io, logPath: filepath.Join(t.TempDir(), "wrapped-launch.log"), now: time.Now}
	if _, err := r.open(context.Background(), json.RawMessage(`{"read_consent":true}`)); err != nil {
		t.Fatal(err)
	}
	if waitWrappedJob(r, 5*time.Second).State != "done" {
		t.Fatal("setup open")
	}
	var opens atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	r.io.open = func(string) error {
		opens.Add(1)
		close(entered)
		<-release
		return nil
	}
	results := make(chan error, 2)
	go func() { _, err := r.reopen(context.Background(), nil); results <- err }()
	<-entered
	go func() { _, err := r.reopen(context.Background(), nil); results <- err }()
	time.Sleep(50 * time.Millisecond)
	close(release)
	for i := 0; i < 2; i++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if opens.Load() != 1 {
		t.Fatalf("want one open for two overlapping reopens, got %d", opens.Load())
	}
}

func TestWrappedRunnerAskStageReportsAgentName(t *testing.T) {
	f := newAskFake(t, "", false)
	r := &wrappedRunner{io: f.io, logPath: filepath.Join(t.TempDir(), "wrapped-launch.log"), now: time.Now}
	names := make(chan string, 8)
	f.io.askAgent = func(_ context.Context, agent, prompt string) (string, error) {
		names <- r.snapshot().AgentName
		return "Working with you feels easy and kind.\n", nil
	}
	r.io = f.io
	if _, err := r.open(context.Background(), json.RawMessage(`{"read_consent":true,"ask_agents":true}`)); err != nil {
		t.Fatal(err)
	}
	if view := waitWrappedJob(r, 5*time.Second); view.State != "done" {
		t.Fatalf("view=%+v", view)
	}
	close(names)
	var got []string
	for n := range names {
		got = append(got, n)
	}
	if len(got) == 0 {
		t.Fatal("no agent was asked")
	}
	for _, n := range got {
		if n == "" {
			t.Fatalf("agent_name empty while asking: %v", got)
		}
	}
	if after := r.snapshot(); after.AgentName != "" {
		t.Fatalf("agent_name should clear after the ask stage, got %q", after.AgentName)
	}
}

func TestWrappedRunnerRefreshLooksUpAskableAnewAndReportsReady(t *testing.T) {
	f := newAskFake(t, "", false)
	var lookups atomic.Int32
	askable := true
	f.io.resolveAgent = func(string) bool { lookups.Add(1); return askable }
	// The run goroutine still reads the clock for its launch-log record after
	// the job reports done, so the fake clock must be safe to move concurrently.
	var now atomic.Int64
	now.Store(time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC).UnixNano())
	r := &wrappedRunner{io: f.io, logPath: filepath.Join(t.TempDir(), "wrapped-launch.log"), now: func() time.Time { return time.Unix(0, now.Load()).UTC() }}

	refresh := func() wrappedRefreshView {
		t.Helper()
		v, err := r.refresh(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		return v.(wrappedRefreshView)
	}
	first := refresh()
	if !first.AskableAgents || first.Ready != nil {
		t.Fatalf("before any run: %+v", first)
	}
	askable = false
	before := lookups.Load()
	if got := refresh(); got.AskableAgents || lookups.Load() == before {
		t.Fatalf("askable must be looked up on every refresh, not cached: %+v lookups %d->%d", got, before, lookups.Load())
	}

	if _, err := r.open(context.Background(), json.RawMessage(`{"read_consent":true}`)); err != nil {
		t.Fatal(err)
	}
	view := waitWrappedJob(r, 5*time.Second)
	if view.State != "done" {
		t.Fatalf("setup: %+v", view)
	}
	got := refresh()
	if got.Ready == nil || got.Ready.Path != view.Result.Path || got.Ready.GeneratedAt != "2026-12-03T09:00:00Z" {
		t.Fatalf("ready after a run: %+v", got.Ready)
	}

	// A second run (Regenerate) replaces the record.
	now.Add(int64(time.Hour))
	if _, err := r.open(context.Background(), json.RawMessage(`{"read_consent":true}`)); err != nil {
		t.Fatal(err)
	}
	if waitWrappedJob(r, 5*time.Second).State != "done" {
		t.Fatal("second run")
	}
	if got := refresh(); got.Ready == nil || got.Ready.GeneratedAt != "2026-12-03T10:00:00Z" {
		t.Fatalf("second run should replace the record: %+v", got.Ready)
	}
	if f.collected != 2 {
		t.Fatalf("regenerate must collect again, collected %d", f.collected)
	}

	// The file is gone: initial screen data, and the stale record is cleared.
	if err := os.Remove(view.Result.Path); err != nil {
		t.Fatal(err)
	}
	if got := refresh(); got.Ready != nil {
		t.Fatalf("ready for a missing file: %+v", got.Ready)
	}
	if path, at := r.output(); path != "" || at != "" {
		t.Fatalf("stale record not cleared: %q %q", path, at)
	}
	if _, err := r.reopen(context.Background(), nil); errFaultCode(err) != "not_open" {
		t.Fatalf("reopen after clearing: %v", err)
	}
}

func TestWrappedRunnerReadyRecordPersistsInDesktopSettings(t *testing.T) {
	f := newAskFake(t, "", false)
	home := t.TempDir()
	settings := newDesktopSettingsWithMagpie(home, func() bool { return false })
	handlers := map[string]control.Handler{}
	registerWrappedControl(handlers, home, settings)
	// Swap in the fake IO of this test on the runner behind the handlers.
	r := &wrappedRunner{io: f.io, logPath: filepath.Join(home, "wrapped-launch.log"), now: time.Now}
	r.loadRecord = settings.wrappedOutput
	r.saveRecord = func(path, at string) { _ = settings.setWrappedOutput(path, at) }

	if _, err := r.open(context.Background(), json.RawMessage(`{"read_consent":true}`)); err != nil {
		t.Fatal(err)
	}
	view := waitWrappedJob(r, 5*time.Second)
	if view.State != "done" {
		t.Fatalf("setup: %+v", view)
	}

	// An app restart: a fresh settings object reads the record from disk and
	// the panel's settings view reports the page as ready.
	restarted := newDesktopSettingsWithMagpie(home, func() bool { return false })
	path, at := restarted.wrappedOutput()
	if path != view.Result.Path || at == "" {
		t.Fatalf("record after restart: %q %q", path, at)
	}
	ready, _ := desktopSettingsResponse(home, restarted.value, audit.Summary{})["wrapped_ready"].(map[string]string)
	if ready["path"] != view.Result.Path || ready["generated_at"] != at {
		t.Fatalf("settings view ready: %v", ready)
	}
	r2 := &wrappedRunner{io: f.io, logPath: filepath.Join(home, "wrapped-launch.log"), now: time.Now}
	r2.loadRecord = restarted.wrappedOutput
	opens := len(f.opened)
	if _, err := r2.reopen(context.Background(), nil); err != nil || len(f.opened) != opens+1 || filepath.Dir(f.opened[opens]) != filepath.Dir(view.Result.Path) {
		t.Fatalf("reopen after restart: %v opened=%v", err, f.opened)
	}

	// A missing file hides the ready state in the view too.
	if err := os.Remove(view.Result.Path); err != nil {
		t.Fatal(err)
	}
	if got := desktopSettingsResponse(home, restarted.value, audit.Summary{})["wrapped_ready"]; got != nil {
		t.Fatalf("settings view ready for a missing file: %v", got)
	}
	if _, ok := handlers["wrapped.refresh"]; !ok {
		t.Fatal("wrapped.refresh is not registered")
	}
	if _, ok := handlers["wrapped.reopen"]; !ok {
		t.Fatal("wrapped.reopen is not registered")
	}
}

func TestWrappedClearForgetsReadyRecordWhilePageFileStays(t *testing.T) {
	f := newAskFake(t, "", false)
	home := t.TempDir()
	settings := newDesktopSettingsWithMagpie(home, func() bool { return false })
	handlers := map[string]control.Handler{}
	registerWrappedControl(handlers, home, settings)
	clear, ok := handlers["wrapped.clear"]
	if !ok {
		t.Fatal("wrapped.clear is not registered")
	}
	r := &wrappedRunner{io: f.io, logPath: filepath.Join(home, "wrapped-launch.log"), now: time.Now}
	r.loadRecord = settings.wrappedOutput
	r.saveRecord = func(path, at string) { _ = settings.setWrappedOutput(path, at) }

	if _, err := r.open(context.Background(), json.RawMessage(`{"read_consent":true}`)); err != nil {
		t.Fatal(err)
	}
	view := waitWrappedJob(r, 5*time.Second)
	if view.State != "done" {
		t.Fatalf("setup: %+v", view)
	}
	refresh := func() wrappedRefreshView {
		t.Helper()
		v, err := r.refresh(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		return v.(wrappedRefreshView)
	}
	if refresh().Ready == nil {
		t.Fatal("setup: no ready record after a run")
	}

	// Both the fake-IO runner and the registered handler write the same
	// settings file; clearing through either forgets the record.
	if _, err := r.clear(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := clear(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(view.Result.Path); err != nil {
		t.Fatalf("clearing the record must keep the page file: %v", err)
	}
	if got := refresh(); got.Ready != nil {
		t.Fatalf("wrapped.refresh still reports a ready record: %+v", got.Ready)
	}
	if got := desktopSettingsResponse(home, settings.value, audit.Summary{})["wrapped_ready"]; got != nil {
		t.Fatalf("settings wrapped_ready after clear: %v", got)
	}
	restarted := newDesktopSettingsWithMagpie(home, func() bool { return false })
	if path, at := restarted.wrappedOutput(); path != "" || at != "" {
		t.Fatalf("record after restart: %q %q", path, at)
	}
	if got := desktopSettingsResponse(home, restarted.value, audit.Summary{})["wrapped_ready"]; got != nil {
		t.Fatalf("settings wrapped_ready after restart: %v", got)
	}
	if _, err := r.reopen(context.Background(), nil); errFaultCode(err) != "not_open" {
		t.Fatalf("reopen after clear: %v", err)
	}

	// A later generate writes a new record as before.
	if _, err := r.open(context.Background(), json.RawMessage(`{"read_consent":true}`)); err != nil {
		t.Fatal(err)
	}
	if waitWrappedJob(r, 5*time.Second).State != "done" {
		t.Fatal("run after clear")
	}
	if got := refresh(); got.Ready == nil || got.Ready.Path == "" {
		t.Fatalf("a new run must write a record again: %+v", got.Ready)
	}
}

func TestDesktopRegenerateOpensNewDocument(t *testing.T) {
	f := newAskFake(t, "", false)
	f.io.writeDeck = render.WriteDesktop
	r := &wrappedRunner{io: f.io, logPath: filepath.Join(t.TempDir(), "wrapped.log"), now: time.Now}
	var lastPath string
	var lastDeck []byte
	for i, request := range []string{`{"read_consent":true}`, `{"read_consent":true,"ask_agents":true}`} {
		if _, err := r.open(context.Background(), json.RawMessage(request)); err != nil {
			t.Fatal(err)
		}
		view := waitWrappedJob(r, 5*time.Second)
		if view.State != "done" || view.Result == nil || len(f.opened) != i+1 {
			t.Fatalf("run %d: %+v, opened %v", i, view, f.opened)
		}
		path := f.opened[i]
		deck, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		current, err := os.ReadFile(view.Result.Path)
		if err != nil || !bytes.Equal(deck, current) || bytes.Equal(deck, lastDeck) || path == lastPath {
			t.Fatalf("run %d did not open the new document at a fresh path: %s (%v)", i, path, err)
		}
		if i > 0 {
			if _, err := os.Stat(lastPath); !os.IsNotExist(err) {
				t.Fatalf("previous open path still present: %v", err)
			}
		}
		lastPath, lastDeck = path, deck
	}
}

func TestDesktopAppPathNeverShowsCLIRerunHint(t *testing.T) {
	home := t.TempDir()
	cache := t.TempDir()
	r := newWrappedRunner(home)
	r.newRun = nil
	r.io.cacheDir = cache
	r.io.chrome = func(string, string) string { return "" }
	r.io.detect = func(string) []string { return []string{"claude"} }
	r.io.collect = func(string, wrapped.Options) wrapped.Report {
		rep := wrapped.Report{
			Year: 2026,
			Agents: map[string]wrapped.Stats{
				"claude": {Sessions: 4, LastDate: "2026-12-01"},
			},
			Cards: []wrapped.Card{{ID: "cover", Lines: []string{"2026"}}},
		}
		return rep
	}
	r.io.resolveAgent = func(string) bool { return true }
	r.io.askAgent = func(context.Context, string, string) (string, error) {
		return "", &askRunError{err: errors.New("exit 1"), stderr: "Not logged in", exitCode: 1}
	}
	var opened []string
	r.io.open = func(path string) error {
		opened = append(opened, path)
		return nil
	}

	if _, err := r.open(context.Background(), json.RawMessage(`{"read_consent":true,"ask_agents":true}`)); err != nil {
		t.Fatal(err)
	}
	view := waitWrappedJob(r, 5*time.Second)
	if view.State != "done" || view.Result == nil {
		t.Fatalf("open: %+v", view)
	}
	assertNoFenYearInNotes := func(t *testing.T, pagePath string) {
		t.Helper()
		raw, err := os.ReadFile(pagePath)
		if err != nil {
			t.Fatal(err)
		}
		page := string(raw)
		start := strings.Index(page, `<section class="card cn"`)
		if start < 0 {
			t.Fatalf("missing notes card in %s", pagePath)
		}
		end := strings.Index(page[start:], `</section>`)
		if end < 0 {
			t.Fatalf("unterminated notes card in %s", pagePath)
		}
		notesCard := page[start : start+end]
		if !strings.Contains(notesCard, wrapped.SkipDesktopHint) {
			t.Fatalf("notes card missing %q:\n%s", wrapped.SkipDesktopHint, notesCard)
		}
		if strings.Contains(strings.ToLower(notesCard), "fen year") {
			t.Fatalf("notes card leaks CLI command:\n%s", notesCard)
		}
	}
	assertNoFenYearInNotes(t, view.Result.Path)

	// Reopening a CLI-written cached page must also drop "fen year".
	cliReport := r.io.collect(home, wrapped.Options{Year: 2026})
	cliReport.ApplyAskResults(nil, []wrapped.AskSkip{{Agent: "claude", Reason: wrapped.SkipNotSignedIn}})
	pageDir := filepath.Dir(view.Result.Path)
	if err := render.Write(cliReport, pageDir, "", "", &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.reopen(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if len(opened) < 2 {
		t.Fatalf("expected reopen to open page, got %v", opened)
	}
	assertNoFenYearInNotes(t, opened[len(opened)-1])
}

func TestDesktopAppLogsRedactedSkipLines(t *testing.T) {
	home := t.TempDir()
	cache := t.TempDir()
	r := newWrappedRunner(home)
	r.newRun = nil
	r.io.cacheDir = cache
	r.io.chrome = func(string, string) string { return "" }
	r.io.open = func(string) error { return nil }
	r.io.detect = func(string) []string { return []string{"claude", "codex"} }
	r.io.collect = func(string, wrapped.Options) wrapped.Report {
		return wrapped.Report{
			Year: 2026,
			Agents: map[string]wrapped.Stats{
				"claude": {Sessions: 5, LastDate: "2026-12-01"},
				"codex":  {Sessions: 4, LastDate: "2026-12-01"},
			},
			Cards: []wrapped.Card{{ID: "cover", Lines: []string{"2026"}}},
		}
	}
	r.io.resolveAgent = func(string) bool { return true }
	r.io.askAgent = func(_ context.Context, agent, _ string) (string, error) {
		if agent == "codex" {
			return "", &askRunError{
				err:      errors.New("exit 1"),
				stderr:   "Error: spawn /usr/local/lib/node_modules/@openai/codex/vendor/aarch64-apple-darwin/codex/codex ENOENT",
				exitCode: 1,
			}
		}
		return "", &askRunError{
			err:      errors.New("exit 2"),
			stderr:   "Error: request failed Bearer sk-live-secret1234567890 at /Users/alice/.claude/creds.json " + wrapped.AskPrompt,
			exitCode: 2,
		}
	}

	if _, err := r.open(context.Background(), json.RawMessage(`{"read_consent":true,"ask_agents":true}`)); err != nil {
		t.Fatal(err)
	}
	if view := waitWrappedJob(r, 5*time.Second); view.State != "done" {
		t.Fatalf("open: %+v", view)
	}
	data, err := os.ReadFile(r.logPath)
	if err != nil {
		t.Fatal(err)
	}
	var skips []wrappedSkipRecord
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var rec wrappedSkipRecord
		if err := json.Unmarshal([]byte(line), &rec); err == nil && rec.Event == "ask_skip" {
			skips = append(skips, rec)
		}
	}
	if len(skips) != 2 {
		t.Fatalf("want 2 skip log lines, got %d:\n%s", len(skips), data)
	}
	rawLog := string(data)
	for _, leak := range []string{"sk-live-secret1234567890", "/Users/alice", "creds.json", "greeting card", "/usr/local/lib", "node_modules"} {
		if strings.Contains(rawLog, leak) {
			t.Errorf("wrapped-launch.log leaks %q:\n%s", leak, rawLog)
		}
	}
	byAgent := map[string]wrappedSkipRecord{}
	for _, s := range skips {
		byAgent[s.Agent] = s
	}
	if got := byAgent["claude"]; got.Reason != wrapped.SkipFailed || !strings.Contains(got.Detail, "[redacted]") || !strings.Contains(got.Detail, "[path]") {
		t.Errorf("claude skip log = %+v", got)
	}
	if got := byAgent["codex"]; got.Reason != wrapped.SkipBrokenInstall || !strings.Contains(got.Detail, "Codex install is broken, reinstall it") {
		t.Errorf("codex skip log = %+v", got)
	}
}
