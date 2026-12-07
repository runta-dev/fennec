package threadrunner

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/board"
	"fennec/internal/runtime"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

type executorFixture struct {
	sessions    []Session
	starts      int
	lost        bool
	unavailable bool
	handle      board.RunHandle
}

func TestRunnerDoesNotAllocateRuns(t *testing.T) {
	for _, status := range []string{"queued", board.Review} {
		t.Run(status, func(t *testing.T) {
			store := board.Store{Home: t.TempDir(), Role: "cloud"}
			project, err := store.CreateProject(board.Project{Name: "Unassigned"})
			if err != nil {
				t.Fatal(err)
			}
			request := board.Request{Number: 1, Title: "Unassigned", Status: status,
				Messages: []board.Message{{UID: "pending-input", Body: "Continue", FollowUp: true}}}
			raw, err := json.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			directory := filepath.Join(store.Root(), "projects", project.ID, "requests")
			if err := os.MkdirAll(directory, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(directory, "1.json"), raw, 0600); err != nil {
				t.Fatal(err)
			}
			executor := &executorFixture{}
			runner := Runner{Store: store, Executor: executor}
			step(t, runner)
			step(t, runner)
			got, err := store.Request(project.ID, 1)
			if err != nil || executor.starts != 0 || len(got.Runs) != 0 || got.Status != status || !got.HasPendingFollowUp() {
				t.Fatalf("starts=%d request=%+v error=%v", executor.starts, got, err)
			}
		})
	}
}

func (e *executorFixture) List(context.Context) ([]Session, error) {
	if e.unavailable {
		return nil, errors.New("offline")
	}
	return e.sessions, nil
}
func (e *executorFixture) Start(_ context.Context, project board.Project, r board.Request, _ board.Prompt) error {
	e.handle = board.RunHandle{Project: project.ID, Number: r.Number, Agent: r.Agent, Session: r.ExecutionSession()}
	e.starts++
	e.sessions = append(e.sessions, Session{ID: r.Session, State: "live"})
	if e.lost {
		return errors.New("receipt lost")
	}
	return nil
}

func (e *executorFixture) terminals() (json.RawMessage, error) {
	terminals := []map[string]any{}
	for _, session := range e.sessions {
		terminals = append(terminals, map[string]any{"address": session.Address, "labels": map[string]string{
			"fennec.project": e.handle.Project, "fennec.request": fmt.Sprint(e.handle.Number),
			"fennec.agent": e.handle.Agent, "fennec.session": session.ID,
		}})
	}
	return json.Marshal(map[string]any{"terminals": terminals})
}
func syncStores(t *testing.T, a, b board.Store) {
	t.Helper()
	left, err := a.Sync(board.Exchange{})
	if err != nil {
		t.Fatal(err)
	}
	right, err := b.Sync(left)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.Sync(right); err != nil {
		t.Fatal(err)
	}
}
func step(t *testing.T, s Runner) {
	t.Helper()
	if err := s.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
}
func TestCloudPrimaryUsesHerdrExecutorAndTransfersCapacity(t *testing.T) {
	local := board.Store{Home: t.TempDir(), Role: "local"}
	cloud := board.Store{Home: t.TempDir(), Role: "cloud"}
	p, _ := local.CreateProject(board.Project{Name: "Work"})
	local.SetRouting(board.Routing{Locations: map[string]string{"claude": "cloud"}})
	local.SetPrimary(true)
	request, _ := local.CreateRequest(p.ID, "me", "Build", "")
	le, ce := &executorFixture{}, &executorFixture{}
	ls := Runner{Store: local, Executor: le}
	cs := Runner{Store: cloud, Executor: ce}
	syncStores(t, local, cloud)
	step(t, ls)
	syncStores(t, local, cloud)
	step(t, cs)
	syncStores(t, cloud, local)
	if ce.starts != 1 || le.starts != 0 {
		t.Fatal(ce.starts, le.starts)
	}
	r, _ := cloud.Request(p.ID, request.Number)
	if len(r.Runs) != 1 || r.Runs[0].ID != r.Session || r.RunLocation != "cloud" {
		t.Fatal(r)
	}
	if _, err := cloud.Complete(p.ID, r.Number, r.Session, r.Agent, "Ready for review", board.NeedsYou); err != nil {
		t.Fatal(err)
	}
	syncStores(t, cloud, local)
	local.SetRouting(board.Routing{Locations: map[string]string{"claude": "local"}})
	if _, err := local.Continue(p.ID, r.Number, "me", "Continue here"); err != nil {
		t.Fatal(err)
	}
	syncStores(t, local, cloud)
	step(t, cs)
	syncStores(t, cloud, local)
	step(t, ls)
	result, _ := local.Request(p.ID, r.Number)
	if le.starts != 1 || ce.starts != 1 || len(result.Runs) != 2 || result.Runs[0].ID == result.Runs[1].ID {
		t.Fatal(result, le.starts, ce.starts)
	}
}

// A Mac run whose start receipt was lost stays unknown and is never started
// a second time, by the Mac or by the cloud.
func TestLostStartReceiptOnTheMacDoesNotDuplicateUnknownRun(t *testing.T) {
	local := board.Store{Home: t.TempDir(), Role: "local"}
	cloud := board.Store{Home: t.TempDir(), Role: "cloud"}
	p, _ := local.CreateProject(board.Project{Name: "Backup"})
	local.SetPrimary(true)
	local.SetRouting(board.Routing{Locations: map[string]string{"claude": "local"}})
	r, _ := local.CreateRequest(p.ID, "me", "Work", "")
	syncStores(t, local, cloud)
	ce, le := &executorFixture{}, &executorFixture{lost: true}
	cs := Runner{Store: cloud, Executor: ce}
	ls := Runner{Store: local, Executor: le}
	step(t, cs) // The run is the Mac's: the cloud leaves it.
	if ce.starts != 0 {
		t.Fatal("cloud started a run routed to the Mac", ce.starts)
	}
	step(t, ls)
	r, _ = local.Request(p.ID, r.Number)
	if r.Status != board.Unknown || le.starts != 1 {
		t.Fatal(r, le.starts)
	}
	syncStores(t, cloud, local)
	step(t, ls)
	step(t, cs)
	r, _ = local.Request(p.ID, r.Number)
	if r.Status != board.Working || le.starts != 1 || ce.starts != 0 {
		t.Fatal(r, le.starts, ce.starts)
	}
	// A restart with no authoritative observation must not retry the launch.
	le.unavailable = true
	if err := ls.Step(context.Background()); err == nil {
		t.Fatal("offline listing accepted")
	}
	if le.starts != 1 {
		t.Fatal(le.starts)
	}
}

func TestEveryRequestStartsAtOnce(t *testing.T) {
	local := board.Store{Home: t.TempDir(), Role: "local"}
	cloud := board.Store{Home: t.TempDir(), Role: "cloud"}
	p, _ := local.CreateProject(board.Project{Name: "Capacity"})
	local.SetPrimary(true)
	local.SetRouting(board.Routing{Locations: map[string]string{"claude": "local"}})
	syncStores(t, local, cloud)
	// Routing replicates too; set the cloud's own view after the sync.
	cloud.SetRouting(board.Routing{Locations: map[string]string{"claude": "cloud"}})
	// Only the cloud gives out numbers now (FEN-438: they count on by one),
	// so the local requests reach it before it files its own.
	for i := 0; i < 12; i++ {
		if _, err := local.CreateRequest(p.ID, "me", "Local work", ""); err != nil {
			t.Fatal(err)
		}
	}
	syncStores(t, local, cloud)
	cloud.SetRouting(board.Routing{Locations: map[string]string{"claude": "cloud"}})
	for i := 0; i < 12; i++ {
		if _, err := cloud.CreateRequest(p.ID, "me", "Cloud work", ""); err != nil {
			t.Fatal(err)
		}
	}
	le, ce := &executorFixture{}, &executorFixture{}
	step(t, Runner{Store: local, Executor: le})
	step(t, Runner{Store: cloud, Executor: ce})
	if le.starts != 12 || ce.starts != 12 {
		t.Fatal("not every request started", le.starts, ce.starts)
	}
	syncStores(t, local, cloud)
	q, _ := local.Running()
	if q[0].Working != 24 {
		t.Fatal(q[0].Working)
	}
	for _, r := range q[0].Active {
		if r.Starting() {
			t.Fatal("a run is still starting", r.Number, r.RunLocation)
		}
	}
}

func TestRestartFinishesClaimedButNeverSentRun(t *testing.T) {
	run := "1234567890abcdef1234567890abcdef"
	store := board.Store{Home: t.TempDir(), Role: "local", RunID: board.RunIDs(run)}
	p, _ := store.CreateProject(board.Project{Name: "Restart"})
	store.SetPrimary(true)
	store.SetRouting(board.Routing{Locations: map[string]string{"claude": "local"}})
	r, _ := store.CreateRequest(p.ID, "me", "Work", "")
	if r.Session != run || !r.Starting() || r.RunLocation != "local" {
		t.Fatal(r)
	}
	executor := &executorFixture{}
	step(t, Runner{Store: store, Executor: executor})
	got, _ := store.Request(p.ID, r.Number)
	if executor.starts != 1 || got.Session != run || got.Status != board.Working {
		t.Fatal(got, executor.starts)
	}
	step(t, Runner{Store: store, Executor: executor})
	if executor.starts != 1 {
		t.Fatal("duplicate recovery", executor.starts)
	}
}

func TestRejectedStartIsRetryableButLostReceiptStaysUnknown(t *testing.T) {
	for _, missing := range []bool{true, false} {
		store := board.Store{Home: t.TempDir(), Role: "cloud", RunID: board.RunIDs("test-run")}
		p, err := store.CreateProject(board.Project{Name: "Work"})
		if err != nil {
			t.Fatal(err)
		}
		claimed, err := store.CreateRequest(p.ID, "me", "Build", "")
		if err != nil || claimed.Session != "test-run" {
			t.Fatal(claimed, err)
		}
		request := claimed
		failure := errors.New("lost spawn receipt")
		if missing {
			failure = runtime.ErrAgentExecutableMissing
		}
		if err := startFailed(store, p.ID, request.Number, claimed.Session, failure); err != nil {
			t.Fatal(err)
		}
		got, _ := store.Request(p.ID, request.Number)
		want := board.Unknown
		if missing {
			want = board.Failed
		}
		if got.Status != want {
			t.Fatal(got.Status, want)
		}
		_, err = store.Continue(p.ID, request.Number, "me", "")
		if missing && err != nil || !missing && !errors.Is(err, board.ErrConflict) {
			t.Fatal(err)
		}
	}
}
func TestThreadTakesTheSessionTitleOnceTheAgentNamesIt(t *testing.T) {
	local := board.Store{Home: t.TempDir(), Role: "local"}
	cloud := board.Store{Home: t.TempDir(), Role: "cloud"}
	p, _ := local.CreateProject(board.Project{Name: "Titles"})
	local.SetRouting(board.Routing{Locations: map[string]string{"claude": "cloud"}})
	local.SetPrimary(true)
	text := "我们 project thread 的标题要同步成 session 标题\n用户输入的 request 是需求正文"
	request, _ := local.CreateRequest(p.ID, "me", "我们 project thread 的标题要同步成 session 标题", text)
	ce := &executorFixture{}
	cs := Runner{Store: cloud, Executor: ce}
	ls := Runner{Store: local, Executor: &executorFixture{}}
	syncStores(t, local, cloud)
	step(t, ls)
	syncStores(t, local, cloud)
	step(t, cs)
	r, _ := cloud.Request(p.ID, request.Number)
	if ce.starts != 1 || r.Title != request.Title {
		t.Fatal(ce.starts, r.Title)
	}
	// Before the agent names its session the placeholder title stays.
	ce.sessions[0].Title = "✳ Claude Code"
	step(t, cs)
	if r, _ = cloud.Request(p.ID, request.Number); r.Title != request.Title {
		t.Fatal(r.Title)
	}
	ce.sessions[0].Title = "✳ " + p.Key + "-1 队列线程标题同步"
	step(t, cs)
	syncStores(t, cloud, local)
	r, _ = local.Request(p.ID, request.Number)
	if r.Title != "队列线程标题同步" || r.Messages[0].Body != text {
		t.Fatal(r.Title, r.Messages[0].Body)
	}
}

// FEN-110: a request posted for an agent goes to that agent, even when the
// project's only worker is another one.
func TestRequestPostedForAnAgentRunsThatAgent(t *testing.T) {
	store := board.Store{Home: t.TempDir(), Role: "local"}
	p, _ := store.CreateProject(board.Project{Name: "Pick"})
	store.SetPrimary(true)
	store.SetRouting(board.Routing{Locations: map[string]string{"claude": "local", "codex": "local"}})
	picked, err := store.CreateRequestForAgent(p.ID, "me", "With Codex", "", nil, "codex")
	if err != nil {
		t.Fatal(err)
	}
	plain, _ := store.CreateRequest(p.ID, "me", "Default", "")
	if _, err := store.CreateRequestForAgent(p.ID, "me", "Unknown", "", nil, "nope"); !errors.Is(err, board.ErrInvalid) {
		t.Fatal("unknown agent accepted", err)
	}
	executor := &executorFixture{}
	step(t, Runner{Store: store, Executor: executor})
	if executor.starts != 2 {
		t.Fatal(executor.starts)
	}
	got, _ := store.Request(p.ID, picked.Number)
	if got.Status != board.Working || got.Agent != "codex" {
		t.Fatal(got)
	}
	got, _ = store.Request(p.ID, plain.Number)
	if got.Status != board.Working || got.Agent != "claude" {
		t.Fatal(got)
	}
}
