package threadrunner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/chatlog"
	"fennec/internal/ingestion"
)

type tailFixture struct {
	at   time.Time
	data []byte
}

func (f *tailFixture) Tail(address, session string, n int64) (time.Time, []byte, error) {
	return f.at, f.data, nil
}

// patrolOn returns a patrol over a project with one running thread, whose
// session the test describes, and a clock d after the run started.
func patrolOn(t *testing.T, session Session, d time.Duration) (Patrol, board.Request, *[]Session) {
	t.Helper()
	s, _, p, r := runningOnCloud(t)
	session.ID = r.Session
	list := []Session{session}
	now := r.Runs[len(r.Runs)-1].Started.Add(d)
	pt := Patrol{Store: s.Store, Project: p.ID, Now: func() time.Time { return now },
		Sessions: func(context.Context) ([]Session, error) { return list, nil }}
	return pt, r, &list
}

func wakes(t *testing.T, pt Patrol) []board.MainMessage {
	t.Helper()
	c, err := pt.Store.Main(pt.Project)
	if err != nil {
		t.Fatal(err)
	}
	var out []board.MainMessage
	for _, m := range c.Messages {
		if m.Quiet {
			out = append(out, m)
		}
	}
	if len(c.Visible().Messages) != 0 {
		t.Fatalf("patrol wrote visible messages: %+v", c.Visible().Messages)
	}
	return out
}

func patrolRun(t *testing.T, pt Patrol) {
	t.Helper()
	if _, err := pt.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestPatrolQuietWhenAllIsWell(t *testing.T) {
	pt, _, _ := patrolOn(t, Session{State: "live", Status: "working", StatusAt: time.Now()}, 5*time.Minute)
	patrolRun(t, pt)
	if w := wakes(t, pt); len(w) != 0 {
		t.Fatalf("woke the owner: %+v", w)
	}
	f, _ := pt.Store.Ingestions(pt.Project)
	if len(f.Events) != 0 {
		t.Fatalf("events %+v", f.Events)
	}
}

func TestPatrolStuckWakesOnceUntilActivity(t *testing.T) {
	start := time.Now()
	pt, r, list := patrolOn(t, Session{State: "live", Status: "working", StatusAt: start}, 40*time.Minute)
	patrolRun(t, pt)
	w := wakes(t, pt)
	if len(w) != 1 || w[0].Wake.Kind != "stuck" || w[0].Wake.Number != r.Number || !strings.Contains(w[0].Body, "Tag threads") {
		t.Fatalf("wakes %+v", w)
	}
	f, _ := pt.Store.Ingestions(pt.Project)
	if len(f.Events) != 1 || !strings.Contains(f.Events[0].Text, "stuck") {
		t.Fatalf("feed %+v", f.Events)
	}
	// Dedup: nothing changed, nothing new.
	patrolRun(t, pt)
	if w := wakes(t, pt); len(w) != 1 {
		t.Fatalf("reported again: %d", len(w))
	}
	// New activity, then stuck again: a new key, reported again.
	(*list)[0].StatusAt = start.Add(time.Minute)
	later := pt.now().Add(30 * time.Minute)
	pt.Now = func() time.Time { return later }
	patrolRun(t, pt)
	if w := wakes(t, pt); len(w) != 2 {
		t.Fatalf("a new stall was not reported: %d", len(w))
	}
}

func TestPatrolRepeatsStuckStagesAfterIgnoredWakes(t *testing.T) {
	pt, _, _ := patrolOn(t, Session{State: "live", Status: "working"}, 25*time.Minute)
	now := pt.now()
	pt.Now = func() time.Time { return now }
	for stage := 0; stage < 20; stage++ {
		patrolRun(t, pt)
		if got := len(wakes(t, pt)); got != stage+1 {
			t.Fatalf("stage %d: got %d wakes", stage, got)
		}
		patrolRun(t, pt)
		if got := len(wakes(t, pt)); got != stage+1 {
			t.Fatalf("duplicate in stage %d: got %d wakes", stage, got)
		}
		if _, err := pt.Store.LedgerActed(pt.Project, PatrolName, false, 3); err != nil {
			t.Fatal(err)
		}
		now = now.Add(PatrolCadence)
	}
}

func TestPatrolLongCommandDespiteRecentOutput(t *testing.T) {
	pt, request, sessions := patrolOn(t, Session{State: "live", Status: "working"}, 59*time.Minute)
	started := request.Runs[len(request.Runs)-1].Started
	now := pt.now()
	pt.Now = func() time.Time { return now }
	tail := &tailFixture{at: now, data: []byte(logLine("assistant", started,
		`[{"type":"tool_use","id":"build","name":"Bash","input":{"command":"xcodebuild test"}}]`) + "\n")}
	pt.Log = tail
	(*sessions)[0].StatusAt = now
	patrolRun(t, pt)
	if got := len(wakes(t, pt)); got != 0 {
		t.Fatalf("command under an hour: %d wakes", got)
	}
	now = now.Add(2 * time.Minute)
	tail.at, (*sessions)[0].StatusAt = now, now
	patrolRun(t, pt)
	messages := wakes(t, pt)
	if len(messages) != 1 || messages[0].Wake.Kind != "stuck" || messages[0].Wake.Running != "Bash: xcodebuild test" || messages[0].Wake.Minutes != 61 {
		t.Fatalf("long command wakes: %+v", messages)
	}
	patrolRun(t, pt)
	if got := len(wakes(t, pt)); got != 1 {
		t.Fatalf("duplicate command wake: %d", got)
	}
	now = now.Add(PatrolCadence)
	tail.at, (*sessions)[0].StatusAt = now, now
	patrolRun(t, pt)
	if got := len(wakes(t, pt)); got != 2 {
		t.Fatalf("command not reported in next stage: %d", got)
	}
	tail.data = append(tail.data, []byte(logLine("user", now,
		`[{"type":"tool_result","tool_use_id":"build","content":"finished"}]`)+"\n")...)
	patrolRun(t, pt)
	if got := len(wakes(t, pt)); got != 2 {
		t.Fatalf("finished command reported: %d", got)
	}
}

func TestPatrolProcessGone(t *testing.T) {
	pt, _, list := patrolOn(t, Session{State: "live"}, 10*time.Minute)
	*list = nil
	patrolRun(t, pt)
	if w := wakes(t, pt); len(w) != 1 || w[0].Wake.Kind != "gone" {
		t.Fatalf("wakes %+v", w)
	}
}

func TestPatrolWaitingOnPermission(t *testing.T) {
	start := time.Now()
	pt, _, _ := patrolOn(t, Session{State: "live", Status: "blocked", Kind: "permission", Msg: "Bash: rm -rf build", StatusAt: start}, 10*time.Minute)
	patrolRun(t, pt)
	if w := wakes(t, pt); len(w) != 1 || w[0].Wake.Kind != "permission" || !strings.Contains(w[0].Body, "rm -rf build") {
		t.Fatalf("wakes %+v", w)
	}
}

func claudeResult(at time.Time, text string, isErr bool) string {
	return fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"role":"user","content":[{"type":"tool_result","is_error":%t,"content":%q}]}}`,
		at.UTC().Format(time.RFC3339Nano), isErr, text)
}

func TestPatrolLoopingOnTheSameError(t *testing.T) {
	now := time.Now()
	var lines []string
	lines = append(lines, `{"cut line`)
	for i := 0; i < 4; i++ {
		lines = append(lines, claudeResult(now.Add(time.Duration(i)*time.Minute), "ok", false))
		lines = append(lines, claudeResult(now.Add(time.Duration(i)*time.Minute), fmt.Sprintf("error: build failed at line %d", 40+i), true))
	}
	pt, _, _ := patrolOn(t, Session{State: "live", Status: "working", StatusAt: now, Address: "t1"}, 6*time.Minute)
	pt.Log = &tailFixture{at: now.Add(4 * time.Minute), data: []byte(strings.Join(lines, "\n"))}
	pt.Now = func() time.Time { return now.Add(6 * time.Minute) }
	patrolRun(t, pt)
	w := wakes(t, pt)
	if len(w) != 1 || w[0].Wake.Kind != "looping" || !strings.Contains(w[0].Body, "build failed") {
		t.Fatalf("wakes %+v", w)
	}
}

func TestRepeatedErrorNeedsTheSameError(t *testing.T) {
	now := time.Now()
	tail := strings.Join([]string{
		claudeResult(now, "no such file", true),
		claudeResult(now, "permission denied", true),
		claudeResult(now, "timeout", true),
	}, "\n")
	if _, n, _ := RepeatedError([]byte(tail)); n != 1 {
		t.Fatalf("n %d", n)
	}
}

func TestPatrolConflictInOneCheckout(t *testing.T) {
	s, ex, p, r := runningOnCloud(t)
	r2, _ := s.Store.CreateRequest(p.ID, "me", "Other work", "")
	step(t, s)
	r2, _ = s.Store.Request(p.ID, r2.Number)
	now := time.Now()
	ex.sessions = []Session{
		{ID: r.Session, State: "live", Status: "working", StatusAt: now, Cwd: "/repo"},
		{ID: r2.Session, State: "live", Status: "working", StatusAt: now, Cwd: "/repo"},
	}
	pt := Patrol{Store: s.Store, Project: p.ID, Now: func() time.Time { return now.Add(time.Minute) },
		Sessions: func(context.Context) ([]Session, error) { return ex.sessions, nil }}
	patrolRun(t, pt)
	w := wakes(t, pt)
	if len(w) != 2 || w[0].Wake.Kind != "conflict" || w[1].Wake.Kind != "conflict" {
		t.Fatalf("wakes %+v", w)
	}
	patrolRun(t, pt)
	if len(wakes(t, pt)) != 2 {
		t.Fatal("conflict reported again")
	}
}

type controlFixture struct{ restarted, probed []string }

func (c *controlFixture) Restart(ctx context.Context, key string) error {
	c.restarted = append(c.restarted, key)
	return nil
}
func (c *controlFixture) ProbeNow(ctx context.Context, key string) (ingestion.Probe, error) {
	c.probed = append(c.probed, key)
	return ingestion.Probe{OK: false, Error: "ssh: connect refused"}, nil
}

func TestPersonRequestsRestartAndProbe(t *testing.T) {
	s, _, p, _ := runningOnCloud(t)
	if err := s.Store.RequestIngestion(p.ID, PatrolName, "restart"); err == nil {
		t.Fatal("a request for an ingestion that never reported was taken")
	}
	s.Store.SetIngestionStatus(p.ID, ingestion.Status{Name: PatrolName, Project: p.ID, Health: ingestion.OK})
	for _, a := range []string{"restart", "probe"} {
		if err := s.Store.RequestIngestion(p.ID, PatrolName, a); err != nil {
			t.Fatal(err)
		}
	}
	c := &controlFixture{}
	HandleRequests(context.Background(), c, s.Store)
	HandleRequests(context.Background(), c, s.Store) // taken once
	if len(c.restarted) != 1 || len(c.probed) != 1 || c.restarted[0] != p.ID+"/"+PatrolName {
		t.Fatalf("%+v", c)
	}
	f, _ := s.Store.Ingestions(p.ID)
	if len(f.Events) != 2 || f.Events[1].Verb != "probe" || f.Events[1].Detail != "ssh: connect refused" || len(f.Requests) != 0 {
		t.Fatalf("%+v", f)
	}
}

// backgroundFixture is a session log whose agent runs background tasks.
type backgroundFixture struct {
	tailFixture
	tasks []chatlog.BackgroundTask
}

func (f *backgroundFixture) Pending(address, session string, started time.Time) (chatlog.Pending, error) {
	p, err := chatlog.ReadPending(bytes.NewReader(f.data), "", started)
	p.Tasks = append([]chatlog.BackgroundTask(nil), f.tasks...)
	return p, err
}

// FEN-927, from FEN-828 (2026-12-04, UTC+8): at 20:22 the agent started a
// native background task polling CI every 2 minutes, whose tool call
// returned at once; its log stayed silent while the task's output moved,
// and at 20:47 the patrol reported that no command was running. A live
// background task is a running command: under command_running "longer" it
// is stuck only after command_after, and never "with no command running".
func TestPatrolBackgroundTaskIsARunningCommand(t *testing.T) {
	pt, request, sessions := patrolOn(t, Session{State: "live", Status: "working"}, 25*time.Minute)
	if _, err := pt.Store.ApplyWatcherLogic(pt.Project, PatrolName, json.RawMessage(`{"stuck":{"after":"20m","command_running":"longer","command_after":"1h"}}`), 0, "shiqimei", "test"); err != nil {
		t.Fatal(err)
	}
	started := request.Runs[len(request.Runs)-1].Started
	ci := started.Add(time.Minute)
	now := pt.now()
	pt.Now = func() time.Time { return now }
	// The call and its immediate result are all the log shows.
	log := &backgroundFixture{tailFixture: tailFixture{at: ci, data: []byte(logLine("assistant", ci,
		`[{"type":"tool_use","id":"ci","name":"Bash","input":{"command":"gh run view 47333631815","run_in_background":true}}]`) + "\n" + logLine("user", ci,
		`[{"type":"tool_result","tool_use_id":"ci","content":"Command running in background with ID: b2oyty1gs."}]`) + "\n")},
		tasks: []chatlog.BackgroundTask{{ID: "b2oyty1gs", Command: "gh run view 47333631815", Started: ci, Output: "/tmp/b2oyty1gs.output", Updated: now.Add(-2 * time.Minute)}}}
	pt.Log = log
	(*sessions)[0].StatusAt = ci
	patrolRun(t, pt)
	if w := wakes(t, pt); len(w) != 0 {
		t.Fatalf("nudged a live background task after 24 min: %+v", w)
	}
	// Silent output for over an hour: stuck, as a running command.
	log.tasks[0].Updated = ci.Add(2 * time.Minute)
	now = ci.Add(70 * time.Minute)
	patrolRun(t, pt)
	w := wakes(t, pt)
	if len(w) != 1 || w[0].Wake.Kind != "stuck" || !strings.Contains(w[0].Wake.Running, "background task b2oyty1gs") {
		t.Fatalf("long background task: %+v", w)
	}
	for _, want := range []string{"command still running", "Its output last changed 68 min ago", "Never tell the agent to replace a native background wait"} {
		if !strings.Contains(w[0].Body, want) {
			t.Fatalf("wake lacks %q:\n%s", want, w[0].Body)
		}
	}
	if strings.Contains(w[0].Body, "No command") {
		t.Fatalf("wake says nothing runs:\n%s", w[0].Body)
	}
}

// Once the task has ended, silence is judged as before.
func TestPatrolEndedBackgroundTaskIsNotRunning(t *testing.T) {
	pt, request, sessions := patrolOn(t, Session{State: "live", Status: "working"}, 25*time.Minute)
	started := request.Runs[len(request.Runs)-1].Started
	pt.Log = &backgroundFixture{tailFixture: tailFixture{at: started, data: []byte(logLine("assistant", started, `[{"type":"text","text":"waiting"}]`) + "\n")}}
	(*sessions)[0].StatusAt = started
	patrolRun(t, pt)
	w := wakes(t, pt)
	if len(w) != 1 || w[0].Wake.Running != "" || !strings.Contains(w[0].Body, "No command or background task is running") {
		t.Fatalf("wakes %+v", w)
	}
}

// FEN-937: the patrol read only Claude Code's tool calls, so a Codex, Kimi
// or Antigravity agent in the middle of a long command was reported to the
// owner as "No command is running in its session" (FEN-446, FEN-777,
// FEN-828, FEN-927). Each agent's open call is now a running command,
// whether the patrol reads the whole log or only its tail.
func TestPatrolSeesRunningCommandsOfEveryAgent(t *testing.T) {
	for _, test := range []struct {
		agent, app string
		call       func(at time.Time) string
		result     func(at time.Time) string
		running    string
	}{
		{"claude", "claude-code",
			func(at time.Time) string {
				return logLine("assistant", at, `[{"type":"tool_use","id":"c1","name":"Bash","input":{"command":"cargo test --workspace"}}]`)
			},
			func(at time.Time) string {
				return logLine("user", at, `[{"type":"tool_result","tool_use_id":"c1","content":"ok"}]`)
			},
			"Bash: cargo test --workspace"},
		{"codex", "codex",
			func(at time.Time) string {
				return fmt.Sprintf(`{"timestamp":%q,"type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"{\"cmd\":\"cargo test --workspace\",\"yield_time_ms\":600000}","call_id":"call_7"}}`, at.UTC().Format(time.RFC3339Nano))
			},
			func(at time.Time) string {
				return fmt.Sprintf(`{"timestamp":%q,"type":"response_item","payload":{"type":"function_call_output","call_id":"call_7","output":"Process exited with code 0"}}`, at.UTC().Format(time.RFC3339Nano))
			},
			"exec_command: cargo test --workspace"},
		{"kimi", "kimi-code",
			func(at time.Time) string {
				return fmt.Sprintf(`{"type":"context.append_loop_event","agentId":"main","event":{"type":"tool.call","toolCallId":"toolu_9","name":"Bash","args":{"command":"go test ./..."}},"time":%d}`, at.UnixMilli())
			},
			func(at time.Time) string {
				return fmt.Sprintf(`{"type":"context.append_loop_event","agentId":"main","event":{"type":"tool.result","toolCallId":"toolu_9","result":{"output":"ok","isError":false}},"time":%d}`, at.UnixMilli())
			},
			"Bash: go test ./..."},
		{"agy", "antigravity",
			func(at time.Time) string {
				return fmt.Sprintf(`{"step_index":4,"type":"PLANNER_RESPONSE","status":"DONE","created_at":%q,"content":"","tool_calls":[{"name":"run_command","args":{"CommandLine":"npm run build"}}]}`, at.UTC().Format(time.RFC3339))
			},
			func(at time.Time) string {
				return fmt.Sprintf(`{"step_index":5,"type":"GENERIC","status":"DONE","created_at":%q,"content":"built"}`, at.UTC().Format(time.RFC3339))
			},
			"run_command: npm run build"},
	} {
		for _, whole := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/whole-log=%v", test.agent, whole), func(t *testing.T) {
				pt, request, sessions := patrolOn(t, Session{State: "live", Status: "working", App: test.app, Address: "t1"}, 25*time.Minute)
				started := request.Runs[len(request.Runs)-1].Started
				at := started.Add(time.Minute)
				(*sessions)[0].StatusAt = at
				tail := tailFixture{data: []byte(test.call(at) + "\n")}
				if whole {
					pt.Log = &backgroundFixture{tailFixture: tail}
				} else {
					pt.Log = &tail
				}
				patrolRun(t, pt)
				w := wakes(t, pt)
				if len(w) != 1 || w[0].Wake.Running != test.running || !strings.Contains(w[0].Body, "A command is still running in its session") || strings.Contains(w[0].Body, "No command") {
					t.Fatalf("wakes %+v", w)
				}

				// Once the call has its result, nothing is running.
				pt.Store.DedupFindings(pt.Project, map[string]string{})
				done := tailFixture{data: []byte(test.call(at) + "\n" + test.result(at.Add(time.Minute)) + "\n")}
				if whole {
					pt.Log = &backgroundFixture{tailFixture: done}
				} else {
					pt.Log = &done
				}
				patrolRun(t, pt)
				w = wakes(t, pt)
				if len(w) != 2 || w[1].Wake.Running != "" {
					t.Fatalf("finished call still running: %+v", w)
				}
				want := "No foreground command is running in its session; its background tasks were not checked."
				if whole {
					want = "No command or background task is running in its session."
				}
				if !strings.Contains(w[1].Body, want) {
					t.Fatalf("wake lacks %q:\n%s", want, w[1].Body)
				}
			})
		}
	}
}
