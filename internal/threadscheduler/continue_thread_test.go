package threadscheduler

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
	cloudruntime "fennec/internal/runtime"
)

// A reclaimed thread has no live terminal; resuming its conversation still
// continues it (THI-212). Launch itself never starts a blank agent for a
// missing conversation (see TestResumeWithoutMatchingHistoryDoesNotLaunchBlankConversation);
// ContinueThread then starts fresh and the run sends the full thread.
func TestContinueThreadReportsAResumedConversation(t *testing.T) {
	home := t.TempDir()
	store := board.Store{Home: home}
	store.SetRouting(board.Routing{Device: "1234abcd"})
	oldID, newID := strings.Repeat("a", 32), strings.Repeat("b", 32)
	store.RunID = board.RunIDs(oldID, newID)
	p, _ := store.CreateProject(board.Project{Name: "Thread"})
	request, _ := store.CreateRequest(p.ID, "me", "Question", "Ask")
	store.Complete(p.ID, request.Number, oldID, "claude", "Reply", board.NeedsYou)
	if r, err := store.FollowUp(p.ID, request.Number, "me", "More", nil); err != nil || r.Session != newID {
		t.Fatal(r, err)
	}
	root := filepath.Join(home, ".local/fennec/launches")
	os.MkdirAll(root, 0700)
	data, _ := json.Marshal(cloudruntime.LocalLaunch{ID: oldID, Agent: "claude", Device: "1234abcd", LocalDirectory: "/"})
	os.WriteFile(filepath.Join(root, oldID+".json"), data, 0600)
	cwd := filepath.Join(home, ".fen", oldID)
	writeFixture(t, filepath.Join(cloudruntime.CloudAgentHome(home, "claude"), "projects", cloudruntime.ClaudeProjectDirectory(cwd), conversationA+".jsonl"), `{"type":"user","uuid":"u1","cwd":"`+cwd+`","message":"Ask"}`+"\n", time.Now().Add(-time.Hour))
	launched := false
	backend := &cloudruntime.LocalRuntime{Home: home, Lookup: func(string) (string, error) { return "/bin/echo", nil }, Run: func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "ls" {
			return []byte(`{"terminals":[]}`), nil
		}
		launched = true
		return json.Marshal(cloudruntime.LocalTerminal{Address: "t2", State: "live"})
	}}
	backend.Query = func(_ context.Context, method string, _ any) (json.RawMessage, error) {
		if method == "terminal.list" {
			return json.RawMessage(`{"terminals":[]}`), nil
		}
		return json.RawMessage(`{}`), nil
	}
	terminal, continued, err := ContinueThread(context.Background(), backend, store, p.ID, request.Number)
	if err != nil {
		t.Fatal(err)
	}
	if !launched || !continued || terminal.Address != "t2" {
		t.Fatal(launched, continued, terminal)
	}
}

// FEN-11: the earlier cloud run never got a conversation (its input was
// refused), so there is nothing to resume. The follow-up starts a fresh agent
// that is given the whole thread, instead of failing for good.
func TestContinueThreadStartsFreshWhenNothingToResume(t *testing.T) {
	home := t.TempDir()
	store := board.Store{Home: home}
	store.SetRouting(board.Routing{Device: "1234abcd"})
	oldID, newID := strings.Repeat("a", 32), strings.Repeat("b", 32)
	store.RunID = board.RunIDs(oldID, newID)
	p, _ := store.CreateProject(board.Project{Name: "Thread"})
	request, _ := store.CreateRequest(p.ID, "me", "Question", "Ask")
	store.Complete(p.ID, request.Number, oldID, "claude", "Reply", board.NeedsYou)
	if r, err := store.FollowUp(p.ID, request.Number, "me", "More", nil); err != nil || r.Session != newID {
		t.Fatal(r, err)
	}
	root := filepath.Join(home, ".local/fennec/launches")
	os.MkdirAll(root, 0700)
	data, _ := json.Marshal(cloudruntime.LocalLaunch{ID: oldID, Agent: "claude", Device: "1234abcd", LocalDirectory: "/"})
	os.WriteFile(filepath.Join(root, oldID+".json"), data, 0600)
	launches := 0
	backend := &cloudruntime.LocalRuntime{Home: home, Lookup: func(string) (string, error) { return "/bin/echo", nil }, Run: func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "ls" {
			return []byte(`{"terminals":[]}`), nil
		}
		launches++
		return json.Marshal(cloudruntime.LocalTerminal{Address: "t2", State: "live"})
	}}
	backend.Query = func(_ context.Context, method string, _ any) (json.RawMessage, error) {
		if method == "terminal.list" {
			return json.RawMessage(`{"terminals":[]}`), nil
		}
		return json.RawMessage(`{}`), nil
	}
	terminal, continued, err := ContinueThread(context.Background(), backend, store, p.ID, request.Number)
	if err != nil {
		t.Fatal(err)
	}
	if launches != 1 || continued || terminal.Address != "t2" {
		t.Fatal(launches, continued, terminal)
	}
}

// FEN-11: a retry after a run whose launch failed resumes the last run that
// did launch, instead of failing on the failed run's missing launch record.
func TestContinueThreadSkipsARunThatNeverLaunched(t *testing.T) {
	home := t.TempDir()
	store := board.Store{Home: home}
	store.SetRouting(board.Routing{Device: "1234abcd"})
	oldID, failedID, newID := strings.Repeat("a", 32), strings.Repeat("c", 32), strings.Repeat("b", 32)
	store.RunID = board.RunIDs(oldID, failedID, newID)
	p, _ := store.CreateProject(board.Project{Name: "Thread"})
	request, _ := store.CreateRequest(p.ID, "me", "Question", "Ask")
	store.Complete(p.ID, request.Number, oldID, "claude", "Reply", board.NeedsYou)
	store.FollowUp(p.ID, request.Number, "me", "More", nil)
	if _, err := store.Fail(p.ID, request.Number, failedID); err != nil {
		t.Fatal(err)
	}
	if r, err := store.Retry(p.ID, request.Number); err != nil || r.Session != newID {
		t.Fatal(r, err)
	}
	root := filepath.Join(home, ".local/fennec/launches")
	os.MkdirAll(root, 0700)
	data, _ := json.Marshal(cloudruntime.LocalLaunch{ID: oldID, Agent: "claude", Device: "1234abcd", LocalDirectory: "/"})
	os.WriteFile(filepath.Join(root, oldID+".json"), data, 0600)
	cwd := filepath.Join(home, ".fen", oldID)
	writeFixture(t, filepath.Join(cloudruntime.CloudAgentHome(home, "claude"), "projects", cloudruntime.ClaudeProjectDirectory(cwd), conversationA+".jsonl"), `{"type":"user","uuid":"u1","cwd":"`+cwd+`","message":"Ask"}`+"\n", time.Now().Add(-time.Hour))
	backend := &cloudruntime.LocalRuntime{Home: home, Lookup: func(string) (string, error) { return "/bin/echo", nil }, Run: func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "ls" {
			return []byte(`{"terminals":[]}`), nil
		}
		return json.Marshal(cloudruntime.LocalTerminal{Address: "t2", State: "live"})
	}}
	backend.Query = func(_ context.Context, method string, _ any) (json.RawMessage, error) {
		if method == "terminal.list" {
			return json.RawMessage(`{"terminals":[]}`), nil
		}
		return json.RawMessage(`{}`), nil
	}
	_, continued, err := ContinueThread(context.Background(), backend, store, p.ID, request.Number)
	if err != nil {
		t.Fatal(err)
	}
	var launch cloudruntime.LocalLaunch
	data, _ = os.ReadFile(filepath.Join(root, newID+".json"))
	json.Unmarshal(data, &launch)
	if !continued || launch.ResumeFrom != oldID {
		t.Fatalf("continued=%v resumed from %q, want %q", continued, launch.ResumeFrom, oldID)
	}
}

// A follow-up must keep the original launch Device when board routing.Device
// has flipped to another fen client (TASK-44 / TASK-56).
func TestContinueThreadKeepsStoredDeviceWhenRoutingChanged(t *testing.T) {
	home := t.TempDir()
	store := board.Store{Home: home}
	storedDevice, routingDevice := "aaaaaaaa", "bbbbbbbb"
	store.SetRouting(board.Routing{Device: routingDevice})
	oldID, newID := strings.Repeat("a", 32), strings.Repeat("b", 32)
	store.RunID = board.RunIDs(oldID, newID)
	p, _ := store.CreateProject(board.Project{Name: "Thread"})
	request, _ := store.CreateRequest(p.ID, "me", "Question", "Ask")
	store.Complete(p.ID, request.Number, oldID, "claude", "Reply", board.NeedsYou)
	if r, err := store.FollowUp(p.ID, request.Number, "me", "More", nil); err != nil || r.Session != newID {
		t.Fatal(r, err)
	}
	root := filepath.Join(home, ".local/fennec/launches")
	os.MkdirAll(root, 0700)
	data, _ := json.Marshal(cloudruntime.LocalLaunch{ID: oldID, Agent: "claude", Device: storedDevice, LocalDirectory: "/"})
	os.WriteFile(filepath.Join(root, oldID+".json"), data, 0600)
	cwd := filepath.Join(home, ".fen", oldID)
	writeFixture(t, filepath.Join(cloudruntime.CloudAgentHome(home, "claude"), "projects", cloudruntime.ClaudeProjectDirectory(cwd), conversationA+".jsonl"), `{"type":"user","uuid":"u1","cwd":"`+cwd+`","message":"Ask"}`+"\n", time.Now().Add(-time.Hour))
	backend := &cloudruntime.LocalRuntime{Home: home, Lookup: func(string) (string, error) { return "/bin/echo", nil }, Run: func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "ls" {
			return []byte(`{"terminals":[]}`), nil
		}
		return json.Marshal(cloudruntime.LocalTerminal{Address: "t2", State: "live"})
	}}
	backend.Query = func(_ context.Context, method string, _ any) (json.RawMessage, error) {
		if method == "terminal.list" {
			return json.RawMessage(`{"terminals":[]}`), nil
		}
		return json.RawMessage(`{}`), nil
	}
	_, continued, err := ContinueThread(context.Background(), backend, store, p.ID, request.Number)
	if err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(filepath.Join(root, newID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var launch cloudruntime.LocalLaunch
	if err := json.Unmarshal(data, &launch); err != nil {
		t.Fatal(err)
	}
	if !continued || launch.ResumeFrom != oldID {
		t.Fatalf("continued=%v resume_from=%q", continued, launch.ResumeFrom)
	}
	if launch.Device != storedDevice {
		t.Fatalf("device=%q, want stored %q (routing was %q)", launch.Device, storedDevice, routingDevice)
	}
	if launch.Agent != "claude" {
		t.Fatalf("agent=%q", launch.Agent)
	}
}

const conversationA = "af4ac027-381a-48d8-9cbc-32ba6f82c5fb"

func writeFixture(t *testing.T, file, content string, modified time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if !modified.IsZero() {
		os.Chtimes(file, modified, modified)
	}
}

// FEN-862: the agent of a thread starts with a run handle naming the terminal
// session its run is bound to, so `fennec-terminal thread reply resolved`
// reaches this run.
func TestContinueThreadGivesTheAgentItsRunHandle(t *testing.T) {
	home := t.TempDir()
	store := board.Store{Home: home}
	store.SetRouting(board.Routing{Device: "1234abcd"})
	store.RunID = board.RunIDs(strings.Repeat("a", 32))
	p, _ := store.CreateProject(board.Project{Name: "Thread"})
	request, _ := store.CreateRequest(p.ID, "me", "Question", "Ask")
	var command string
	backend := &cloudruntime.LocalRuntime{Home: home, Lookup: func(string) (string, error) { return "/bin/echo", nil }, Run: func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "ls" {
			return []byte(`{"terminals":[]}`), nil
		}
		command = strings.Join(args, " ")
		return json.Marshal(cloudruntime.LocalTerminal{Address: "t1", State: "live"})
	}}
	backend.Query = func(_ context.Context, method string, _ any) (json.RawMessage, error) {
		if method == "terminal.list" {
			return json.RawMessage(`{"terminals":[]}`), nil
		}
		return json.RawMessage(`{}`), nil
	}
	if _, _, err := ContinueThread(context.Background(), backend, store, p.ID, request.Number); err != nil {
		t.Fatal(err)
	}
	bound, _ := store.Request(p.ID, request.Number)
	handle := board.RunHandle{Project: p.ID, Number: request.Number, Agent: bound.Agent, Session: bound.ExecutionSession()}
	if bound.Agent == "" || !strings.Contains(command, board.RunHandleEnv+"="+handle.String()+" ") {
		t.Fatalf("launch lacks %s: %s", handle, command)
	}
	args, err := board.ExpandRunArgs([]string{"reply", "resolved"}, handle, func() (board.Request, error) { return store.Request(p.ID, request.Number) })
	if err != nil || strings.Join(args, " ") != "reply "+p.ID+" 1 "+bound.Agent+" "+bound.Session+" resolved" {
		t.Fatal(args, err)
	}
}

// FEN-862: an agent started before launches carried the run handle gets it
// from its herdr terminal's labels.
func TestRunHandleFromTerminalLabels(t *testing.T) {
	query := func(_ context.Context, method string, _ any) (json.RawMessage, error) {
		return json.RawMessage(`{"terminals":[{"address":"t1","labels":{"fennec.session":"s0"}},{"address":"t875","labels":{"fennec.project":"fennec-c98514","fennec.request":"862","fennec.agent":"claude","fennec.session":"c6c9"}}]}`), nil
	}
	h, err := RunHandleFromTerminal(context.Background(), query, "t875")
	if err != nil || h != (board.RunHandle{Project: "fennec-c98514", Number: 862, Agent: "claude", Session: "c6c9"}) {
		t.Fatal(h, err)
	}
	if _, err := RunHandleFromTerminal(context.Background(), query, "t1"); err == nil {
		t.Fatal("a terminal outside any project got a handle")
	}
	t.Setenv(board.RunHandleEnv, "")
	t.Setenv(TerminalIDEnv, "t875")
	SetRunHandleFromTerminal(query, []string{"reply", "p", "1", "claude", "s", "resolved"})
	if os.Getenv(board.RunHandleEnv) != "" {
		t.Fatal("set a handle for a full command")
	}
	SetRunHandleFromTerminal(query, []string{"reply", "resolved"})
	if os.Getenv(board.RunHandleEnv) != "fennec-c98514/862/claude/c6c9" {
		t.Fatal(os.Getenv(board.RunHandleEnv))
	}
	t.Setenv(board.RunHandleEnv, "p/1/kimi/s")
	SetRunHandleFromTerminal(query, []string{"reply", "resolved"})
	if os.Getenv(board.RunHandleEnv) != "p/1/kimi/s" {
		t.Fatal("replaced the launch's own handle")
	}
}
