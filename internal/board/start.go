package board

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// Starting work (FEN-332). Fennec has no Queued status and no dispatch
// loop: every write that asks an agent for work (a new request, a reply to a
// finished one, a retry) gives the request its run in that same write
// (status Working, run state "starting"), and the process that made the write
// starts the agent's session right after it, through Launcher.

// Launcher starts a run's agent session on this computer and records the
// result (Reconcile "live", or a failure). fennec-terminal sets it on the
// cloud computer, where sessions run; where it is nil (the Mac, tests), the
// run's own computer starts it (the Mac's scheduler starts runs routed to the
// Mac when they arrive by replication).
var Launcher func(s Store, p Project, r Request)

// launches counts sessions this process is starting, for WaitLaunches.
var launches sync.WaitGroup

// WaitLaunches waits for the sessions this process started to be up. A
// one-shot command (`thread new`, `board-call`) calls it before it exits, so
// leaving does not cut a start short.
func WaitLaunches() { launches.Wait() }

// NoAgentFailure is shown on a request that asked for no agent in a project
// with no agent turned on.
const NoAgentFailure = "No agent to work on it: pick one in the New Request box"

// begin gives r a new run at once: the agent it asked for (else the
// project's default agent, Project.DefaultAgent), routed to where
// that agent runs, in state "starting". With no agent to pick it fails at
// once instead of waiting.
func (s Store) begin(p Project, r *Request, now time.Time) {
	s.beginAt(p, r, now, "")
}

// beginAt is begin with an optional per-request location override (local or
// cloud). The override does not rewrite shared routing.
func (s Store) beginAt(p Project, r *Request, now time.Time, override string) {
	r.DoneAt = nil
	agent := r.Agent
	if !Agents[agent] {
		// FEN-491: the project's single agent, else the first of the
		// agents it picks among.
		agent = p.DefaultAgent()
	}
	r.Updated, r.Reclaim, r.Closed, r.Stop = now, false, nil, nil
	clearQuestion(r)
	if agent == "" {
		r.Status, r.Failure, r.Session, r.RunLocation = Failed, NoAgentFailure, "", ""
		return
	}
	location := override
	if location != "local" && location != "cloud" && s.Role == "cloud" {
		location = "cloud"
	}
	if location != "local" && location != "cloud" {
		location = s.Routing().Locations[agent]
	}
	if location != "local" && location != "cloud" {
		// No route (no Mac has said where agents run): the computer that
		// filed it runs it.
		location = s.Role
		if location != "local" {
			location = "cloud"
		}
	}
	id := randomID()
	if s.RunID != nil {
		id = s.RunID()
	}
	inputs := []string{}
	for _, m := range r.Messages {
		inputs = append(inputs, m.UID)
	}
	r.Status, r.Failure, r.Session, r.Agent, r.RunLocation = Working, "", id, agent, location
	r.Runs = append(r.Runs, Run{ID: id, Agent: agent, InputUIDs: inputs, InputAfter: r.Delivered, Session: id, Location: location, State: "starting", Started: now})
	if len(r.Messages) > 0 {
		r.Delivered = r.Messages[len(r.Messages)-1].ID
	}
}

// RunIDs names runs in order, for tests (Store.RunID); after the last
// name, runs get random ids.
func RunIDs(names ...string) func() string {
	var mu sync.Mutex
	return func() string {
		mu.Lock()
		defer mu.Unlock()
		if len(names) == 0 {
			return randomID()
		}
		id := names[0]
		names = names[1:]
		return id
	}
}

// Starting reports a run that has been given out but whose session is not up
// yet.
func (r Request) Starting() bool {
	return r.Status == Working && len(r.Runs) > 0 && r.Runs[len(r.Runs)-1].State == "starting"
}

// holdStart takes the start lock of r's new run when this process will start
// it (Launcher set, run routed here), before the run is committed: whoever
// holds it is starting the session, so the scheduler's recovery pass leaves
// the run alone. It returns nil when this process won't start it.
func (s Store) holdStart(r Request) func() {
	if Launcher == nil || !r.Starting() || r.RunLocation != s.runsHere() {
		return nil
	}
	release, err := s.TryStartLock(r.Session)
	if err != nil {
		return nil
	}
	return release
}

// runsHere is the run location this store's computer starts.
func (s Store) runsHere() string {
	if s.Role == "local" {
		return "local"
	}
	return "cloud"
}

// launch starts r's session in the background while holding its start lock.
// Callers may still hold the board lock: the launcher's own board writes wait
// for it, so the session starts as soon as the caller returns.
func (s Store) launch(p Project, r Request, release func()) {
	if release == nil {
		return
	}
	launches.Add(1)
	go func() {
		defer launches.Done()
		defer release()
		Launcher(s, p, r)
	}()
}

// ErrStarting: another process holds the run's start lock.
var ErrStarting = errors.New("run is starting elsewhere")

// TryStartLock takes the lock that whoever starts run id's session holds
// while it does, without waiting. The kernel drops it when that process ends,
// so a crashed start never leaves it held.
func (s Store) TryStartLock(id string) (func(), error) {
	if !sessionRef.MatchString(id) {
		return nil, ErrInvalid
	}
	dir := filepath.Join(s.root(), "starting")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, id)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrStarting
		}
		return nil, err
	}
	return func() {
		os.Remove(path)
		syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		file.Close()
	}, nil
}

func (s Store) ReassignStart(project string, n int, session, agent, location string) (Request, error) {
	if !Agents[agent] || (location != "local" && location != "cloud") {
		return Request{}, ErrInvalid
	}
	unlock, err := s.lock()
	if err != nil {
		return Request{}, err
	}
	defer unlock()
	request, err := s.Request(project, n)
	if err != nil {
		return request, err
	}
	if request.Session != session || !request.Starting() {
		return request, ErrConflict
	}
	if request.Agent != agent {
		request.Model, request.Effort = "", ""
	}
	request.Agent, request.RunLocation, request.Updated = agent, location, s.now()
	run := &request.Runs[len(request.Runs)-1]
	run.Agent, run.Location = agent, location
	return request, s.commit(s.requestPath(project, n), request)
}

// FailStart fails a run that is still starting, with the reason shown on the
// request (its images never arrived, say). The person retries it.
func (s Store) FailStart(project string, n int, session, failure string) (Request, error) {
	unlock, err := s.lock()
	if err != nil {
		return Request{}, err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return r, err
	}
	if r.Session != session || !r.Starting() {
		return r, ErrConflict
	}
	now := s.now()
	r.Status, r.Failure, r.Updated = Failed, failure, now
	recordRun(&r, Failed, now)
	r.Runs[len(r.Runs)-1].State = "not_started"
	return r, s.commit(s.requestPath(project, n), r)
}
