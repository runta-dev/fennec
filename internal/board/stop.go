package board

import "time"

// Stopping a running thread (FEN-615). A person or the owner agent may stop
// a thread whose agent is still in its turn, the way Stop ends a session in
// the app: Stop records it on the request at once (so nothing later reads
// the ending session as a failure), and the scheduler on the computer that
// runs the session ends it, even mid-turn, then calls Stopped.

// Then values: what happens once the session has been ended.
const (
	// StopOnly leaves the thread needs-you, for the person to reply or retry.
	StopOnly = ""
	// StopDone marks it done at once (Stop does that before the session ends).
	StopDone = "done"
	// StopRetry starts a new run once the session has ended.
	StopRetry = "retry"
)

// StoppedNote is shown on a thread that was stopped before its agent
// reported back. It is needs-you, not failed: nothing went wrong.
const StoppedNote = "Stopped before the agent reported back"

// Stopping is a stop the scheduler has yet to carry out.
type Stopping struct {
	// Session is the run's session to end.
	Session string    `json:"session"`
	Then    string    `json:"then,omitempty"`
	By      string    `json:"by,omitempty"`
	At      time.Time `json:"at"`
}

// Running reports a request whose agent may still be in a turn: working,
// unconfirmed, or stalled or asking with its session kept.
func (r Request) Running() bool {
	return r.Status == Working || r.Status == Unknown || r.Stalled()
}

// Stop stops request n's run. With then StopDone the request is done at once
// (any open status may be closed this way); otherwise it must be running and
// becomes needs-you with StoppedNote, and with StopRetry a new run starts as
// soon as the old session has ended. A request that is not running is just
// marked done (StopDone; a done one stays as it is) or refused (ErrConflict).
func (s Store) Stop(project string, n int, by, then string) (Request, error) {
	if then != StopOnly && then != StopDone && then != StopRetry {
		return Request{}, ErrInvalid
	}
	unlock, err := s.lock()
	if err != nil {
		return Request{}, err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return r, err
	}
	return s.stop(project, n, r, by, then)
}

func (s Store) StopSession(project string, n int, session, by string) (bool, error) {
	if session == "" {
		return false, ErrInvalid
	}
	unlock, err := s.lock()
	if err != nil {
		return false, err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return false, err
	}
	if r.ExecutionSession() != session {
		return false, nil
	}
	if r.Stop != nil {
		return true, nil
	}
	if !r.Running() {
		return false, nil
	}
	_, err = s.stop(project, n, r, by, StopOnly)
	return err == nil, err
}

func (s Store) stop(project string, n int, r Request, by, then string) (Request, error) {
	if r.Status == Resolved && then == StopDone {
		// Already done: a repeated close changes nothing.
		return r, nil
	}
	running := r.Running()
	if !running && then != StopDone || r.Status == Resolved {
		return r, ErrConflict
	}
	now := s.now()
	if running {
		r.Stop = &Stopping{Session: r.ExecutionSession(), Then: then, By: by, At: now}
		if len(r.Runs) > 0 {
			run := &r.Runs[len(r.Runs)-1]
			run.State, run.Finished = "stopped", &now
		}
	}
	clearQuestion(&r)
	r.Updated = now
	if then == StopDone {
		if r.Stop != nil {
			r.Stop.Then = StopDone
		}
		r.Status, r.Failure, r.FailureCode, r.Reclaim = Resolved, "", "", true
		r.DoneAt = &now
	} else {
		r.Status, r.Failure, r.FailureCode = NeedsYou, StoppedNote, FailureCodeStopped
	}
	return r, s.commit(s.requestPath(project, n), r)
}

// Stopped records that the session of a stop has ended. A stop that asked
// for a retry starts the new run now, unless the request moved on meanwhile.
func (s Store) Stopped(project string, n int, session string) (Request, error) {
	unlock, err := s.lock()
	if err != nil {
		return Request{}, err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return r, err
	}
	if r.Stop == nil || r.Stop.Session != session {
		return r, nil
	}
	then := r.Stop.Then
	r.Stop = nil
	if then == StopRetry && r.Status == NeedsYou {
		p, err := s.Project(project)
		if err != nil {
			return r, err
		}
		noteRecovery(&r, "stop and retry: a new run of the same request", s.now())
		return s.commitBegun(p, r)
	}
	return r, s.commit(s.requestPath(project, n), r)
}
