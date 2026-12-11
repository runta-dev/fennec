package fenbase

import (
	"encoding/json"
	"errors"
	"fennec/internal/agentservice"
	"strings"
	"time"
)

// RecordedEvent is one trajectory entry the host of a local session read from
// the agent's own log.
type RecordedEvent struct {
	Kind string          `json:"kind"`
	Data json.RawMessage `json:"data"`
}

const (
	maxRecordedEvents = 256
	maxRecordedBytes  = 1 << 20
)

// newSession validates what one session asks for beyond the agent's defaults.
// A model is checked again when the session starts, against the account and
// gateway it runs with then.
func (server *Server) newSession(owner User, workspace Workspace, harness, model, project, location, host string) (Session, error) {
	if !knownHarness(harness) {
		if harness == "shell" {
			return Session{}, errors.New("not_supported: shell harness is not supported on Fenbase yet")
		}
		return Session{}, errors.New("unknown harness")
	}
	model, project, host = strings.TrimSpace(model), strings.TrimSpace(project), strings.TrimSpace(host)
	if len(model) > 200 || strings.ContainsAny(model, "\x00\r\n") {
		return Session{}, errors.New("invalid model")
	}
	session := Session{Workspace: workspace.ID, Harness: harness, Owner: owner.ID, State: "created", Created: time.Now().UTC(), Model: model}
	switch location {
	case "", "cloud":
		if server.agentPreferences(workspace.ID)[harness].Location == "local" {
			return Session{}, errors.New("local agent sessions must be started through the Mac daemon's sessions.start with backend fenbase")
		}
	case "local":
		// The agent's process and credentials stay on the owner's computer.
		if host == "" || len(host) > 128 || strings.ContainsAny(host, "\x00\r\n") {
			return Session{}, errors.New("local session needs the name of the computer that runs it")
		}
		session.Location, session.Host = "local", host
	default:
		return Session{}, errors.New("agent hosting on worker machines is not available; choose this Mac or the cloud computer")
	}
	if project != "" {
		id, err := server.boardProject(owner, workspace, project)
		if err != nil {
			return Session{}, err
		}
		session.Project = id
	}
	return session, nil
}

// boardProject resolves a project by ID or name on the workspace's own board.
func (server *Server) boardProject(user User, workspace Workspace, reference string) (string, error) {
	config := server.Store.Snapshot().Boards[workspace.ID]
	if config.Project == "" {
		return "", errors.New("project not found: initialize this workspace's board first")
	}
	store, err := server.scopedBoard(user, workspace)
	if err != nil {
		return "", err
	}
	project, err := store.Project(config.Project)
	if err != nil {
		return "", err
	}
	if reference != project.ID && !strings.EqualFold(reference, project.Name) {
		return "", errors.New("project not found on this workspace's board")
	}
	return project.ID, nil
}

// localSessionOperation keeps the record of a session that runs on its
// owner's computer. Only that computer can start, stop or type into the
// agent, so those operations name it instead of pretending to succeed.
func (server *Server) localSessionOperation(current User, session Session, operation, state, native string, cursor, cursorAfter int64, events []RecordedEvent) (any, bool, error) {
	switch operation {
	case "session.start", "session.input", "session.respond", "session.interrupt", "session.stop", "session.unload", "session.fork", "compute.execute":
		return nil, true, errors.New("local_session: this session runs on " + session.Host + "; use it from that computer")
	case "session.record":
	default:
		return nil, false, nil
	}
	if session.Owner != current.ID {
		return nil, true, errors.New("session owner required")
	}
	if session.State == "archived" {
		return nil, true, errors.New("unarchive session before recording")
	}
	if state != "" && state != "running" && state != "stopped" && state != "failed" {
		return nil, true, errors.New("invalid session state")
	}
	if len(events) > maxRecordedEvents || len(native) > 200 || cursorAfter < cursor {
		return nil, true, errors.New("invalid session record")
	}
	size := 0
	for _, event := range events {
		switch event.Kind {
		case "turn.started", "item.updated", "turn.completed":
		default:
			return nil, true, errors.New("unsupported recorded event")
		}
		var item agentservice.TurnItem
		if json.Unmarshal(event.Data, &item) != nil || item.Turn == "" {
			return nil, true, errors.New("invalid recorded event")
		}
		size += len(event.Data)
	}
	if size > maxRecordedBytes {
		return nil, true, errors.New("session record too large")
	}
	lock := server.workspaceLock("record/" + session.ID)
	lock.Lock()
	defer lock.Unlock()
	session, exists := server.Store.Snapshot().Sessions[session.ID]
	if !exists {
		return nil, true, errors.New("session not found")
	}
	// The cursor makes a repeated or overlapping upload harmless.
	if len(events) > 0 && cursor != session.RecordCursor {
		return map[string]any{"cursor": session.RecordCursor, "state": session.State, "conflict": true}, true, nil
	}
	for _, event := range events {
		if _, err := server.Store.AppendEvent(session, event.Kind, event.Data); err != nil {
			return nil, true, err
		}
	}
	err := server.Store.Update(func(next *State) error {
		stored, exists := next.Sessions[session.ID]
		if !exists {
			return errors.New("session not found")
		}
		if len(events) > 0 {
			stored.RecordCursor = cursorAfter
			stored.LastActivity = time.Now().UTC()
		}
		if native != "" {
			stored.NativeID = native
		}
		if state != "" {
			stored.State = state
			stored.Error = ""
		}
		next.Sessions[session.ID] = stored
		return nil
	})
	if err != nil {
		return nil, true, err
	}
	session = server.Store.Snapshot().Sessions[session.ID]
	return map[string]any{"cursor": session.RecordCursor, "state": session.State}, true, nil
}
