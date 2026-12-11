package fenbase

import (
	"encoding/json"
	"errors"
	"fennec/internal/agentservice"
	"fennec/internal/transcript"
	"os"
	"path/filepath"
	"time"
)

func (store *Store) scanSession(session Session, visit func(Event) error) (uint64, error) {
	file, err := os.OpenFile(filepath.Join(store.SessionPath(session.Workspace, session.ID), "trajectory.log"), os.O_RDWR, 0600)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer file.Close()
	return replay(file, func(data []byte) error {
		var event Event
		if err := json.Unmarshal(data, &event); err != nil {
			return err
		}
		return visit(event)
	})
}

func (store *Store) Attach(session Session, after uint64, generation string) (agentservice.AttachResult, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	result := agentservice.AttachResult{Session: store.state.Sessions[session.ID], After: after, Pending: []agentservice.PendingRequest{}}
	pending := map[string]agentservice.PendingRequest{}
	cursor, err := store.scanSession(session, func(event Event) error {
		switch event.Kind {
		case "request.pending", "request.resolved", "request.expired":
			var request agentservice.PendingRequest
			if err := json.Unmarshal(event.Data, &request); err != nil {
				return err
			}
			if request.State == "pending" {
				pending[request.ID] = request
			} else {
				delete(pending, request.ID)
			}
		case "turn.started", "turn.completed":
			var turn agentservice.TurnItem
			if err := json.Unmarshal(event.Data, &turn); err != nil {
				return err
			}
			if event.Kind == "turn.started" {
				result.Turn = turn.Turn
			} else if result.Turn == turn.Turn {
				result.Turn = ""
			}
		case "host.exit":
			result.Turn = ""
		}
		return nil
	})
	if err != nil {
		return result, err
	}
	if after > cursor {
		return result, errors.New("cursor is ahead of the durable session log")
	}
	for _, request := range pending {
		if request.Generation != generation || !time.Now().Before(request.Deadline) {
			request.State = "expired"
			event, err := store.appendEvent(session, "request.expired", request)
			if err != nil {
				return result, err
			}
			cursor = event.Sequence
		} else {
			result.Pending = append(result.Pending, request)
		}
	}
	if generation == "" {
		if result.Turn != "" {
			event, err := store.appendEvent(session, "turn.completed", agentservice.TurnItem{Turn: result.Turn, State: "uncertain", Item: &transcript.Item{Kind: "end", Reason: "runtime_lost"}})
			if err != nil {
				return result, err
			}
			cursor = event.Sequence
		}
		result.Turn = ""
	}
	result.Cursor = cursor
	return result, nil
}

// SessionPrompted reports whether a prompt was ever sent in the session,
// including turns a fork copied from its parent.
func (store *Store) SessionPrompted(session Session) (bool, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	prompted := false
	_, err := store.scanSession(session, func(event Event) error {
		if event.Kind == "turn.started" {
			prompted = true
		}
		return nil
	})
	return prompted, err
}

func (store *Store) operation(session Session, id string) (agentservice.Operation, error) {
	var operation agentservice.Operation
	_, err := store.scanSession(session, func(event Event) error {
		if event.Kind != "operation.updated" {
			return nil
		}
		var value agentservice.Operation
		if err := json.Unmarshal(event.Data, &value); err != nil {
			return err
		}
		if value.ID == id {
			operation = value
		}
		return nil
	})
	return operation, err
}

func (store *Store) Operation(session Session, id string) (agentservice.Operation, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.operation(session, id)
}

func (store *Store) ReserveInput(session Session, id, text string) (agentservice.Operation, bool, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	if id == "" || len(id) > 128 {
		return agentservice.Operation{}, false, errors.New("operation_id must contain 1-128 bytes")
	}
	fingerprint, err := agentservice.Fingerprint([]string{session.Owner, session.ID, "session.input", text})
	if err != nil {
		return agentservice.Operation{}, false, err
	}
	previous, err := store.operation(session, id)
	if err != nil {
		return previous, false, err
	}
	if previous.ID != "" {
		if previous.Fingerprint != fingerprint {
			return previous, false, errors.New("operation_id already used with different input")
		}
		return previous, false, nil
	}
	operation := agentservice.Operation{ID: id, Fingerprint: fingerprint, State: "uncertain"}
	_, err = store.appendEvent(session, "operation.updated", operation)
	return operation, err == nil, err
}
