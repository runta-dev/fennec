package fenbase

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fennec/internal/board"
	"net/url"
	"strings"
	"time"
)

var computerMethods = []string{"computer.start", "computer.status", "computer.done", "computer.action"}

type ComputerSurface struct {
	ID        string    `json:"id"`
	Workspace string    `json:"workspace"`
	Session   string    `json:"session,omitempty"`
	Owner     string    `json:"owner"`
	Epoch     uint64    `json:"epoch"`
	URL       string    `json:"url"`
	Title     string    `json:"title"`
	Number    int       `json:"number,omitempty"`
	MessageID int       `json:"message_id,omitempty"`
	State     string    `json:"state"`
	Created   time.Time `json:"created"`
	Updated   time.Time `json:"updated"`
}

var allowedComputerActions = map[string]bool{
	"tabs":       true,
	"open":       true,
	"nav":        true,
	"wait":       true,
	"snapshot":   true,
	"click":      true,
	"fill":       true,
	"select":     true,
	"press":      true,
	"eval":       true,
	"screenshot": true,
	"upload":     true,
	"download":   true,
	"close-tab":  true,
	"desktop":    true,
}

func validComputerURL(raw string) error {
	if raw == "" || len(raw) > 2048 {
		return errors.New("invalid computer URL")
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil {
		return errors.New("computer URL must be http(s) without embedded credentials")
	}
	return nil
}

func randomComputerID() string {
	var raw [16]byte
	_, _ = rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}

func (server *Server) computerOperation(connection *peer, workspace Workspace, message Message) (any, error) {
	if _, err := server.authorize(connection, workspace.ID); err != nil {
		return nil, err
	}
	var input struct {
		ID        string   `json:"id"`
		URL       string   `json:"url"`
		Title     string   `json:"title"`
		Message   string   `json:"message"`
		Number    int      `json:"number"`
		State     string   `json:"state"`
		Action    string   `json:"action"`
		Args      []string `json:"args"`
		Operation string   `json:"operation_id"`
		Dispatch  bool     `json:"dispatch"`
	}
	if len(message.Data) > 0 {
		if err := json.Unmarshal(message.Data, &input); err != nil {
			return nil, err
		}
	}
	switch message.Type {
	case "computer.start":
		if connection.user.ID != workspace.Owner {
			return nil, errors.New("workspace owner required to start a computer surface")
		}
		if err := validComputerURL(input.URL); err != nil {
			return nil, err
		}
		title := strings.TrimSpace(input.Title)
		if title == "" {
			title = strings.TrimSpace(input.Message)
		}
		if title == "" || len(title) > 512 {
			return nil, errors.New("computer surface title required")
		}
		id := randomComputerID()
		now := time.Now().UTC()
		surface := ComputerSurface{
			ID:        id,
			Workspace: workspace.ID,
			Session:   message.Session,
			Owner:     connection.user.ID,
			Epoch:     connection.epoch,
			URL:       input.URL,
			Title:     title,
			Number:    input.Number,
			State:     "active",
			Created:   now,
			Updated:   now,
		}
		config := server.Store.Snapshot().Boards[workspace.ID]
		if config.Project != "" {
			store, err := server.scopedBoard(connection.user, workspace)
			if err != nil {
				return nil, err
			}
			var posted board.MainMessage
			if input.Number > 0 {
				posted, err = store.PostComputerForThread(config.Project, title, id, input.Number)
			} else {
				posted, err = store.PostComputer(config.Project, title, id)
			}
			if err != nil {
				return nil, err
			}
			surface.MessageID = posted.ID
		}
		if err := server.Store.Update(func(state *State) error {
			if state.Computers == nil {
				state.Computers = map[string]ComputerSurface{}
			}
			for existingID, existing := range state.Computers {
				if existing.Workspace == workspace.ID && existing.State == "active" {
					existing.State = "done"
					existing.Updated = now
					state.Computers[existingID] = existing
				}
			}
			state.Computers[surface.ID] = surface
			return nil
		}); err != nil {
			return nil, err
		}
		var remote *ToolResult
		if input.Dispatch && message.Session != "" {
			session, exists := server.Store.Snapshot().Sessions[message.Session]
			if !exists || session.Workspace != workspace.ID || session.Owner != connection.user.ID {
				return nil, errors.New("session not found")
			}
			res, err := server.executeOperation(context.Background(), connection, session, []string{"fennec-terminal", "computer", "start", workspace.ID, input.URL, title}, input.Operation)
			if err != nil {
				return surface, err
			}
			remote = &res
		}
		return map[string]any{"surface": surface, "remote": remote}, nil

	case "computer.status":
		if input.ID == "" {
			surfaces := []ComputerSurface{}
			for _, surface := range server.Store.Snapshot().Computers {
				if surface.Workspace == workspace.ID {
					surfaces = append(surfaces, surface)
				}
			}
			return surfaces, nil
		}
		surface, ok := server.Store.Snapshot().Computers[input.ID]
		if !ok || surface.Workspace != workspace.ID {
			return nil, errors.New("computer surface not found")
		}
		config := server.Store.Snapshot().Boards[workspace.ID]
		if config.Project != "" {
			if store, err := server.scopedBoard(connection.user, workspace); err == nil {
				if boardState, err := store.ComputerState(config.Project, surface.ID); err == nil && boardState != "" {
					surface.State = boardState
				}
			}
		}
		return surface, nil

	case "computer.done":
		surface, ok := server.Store.Snapshot().Computers[input.ID]
		if !ok || surface.Workspace != workspace.ID {
			return nil, errors.New("computer surface not found")
		}
		if connection.user.ID != workspace.Owner && connection.user.ID != surface.Owner {
			return nil, errors.New("surface owner required")
		}
		targetState := input.State
		if targetState == "" {
			targetState = "done"
		}
		if targetState != "done" && targetState != "failed" {
			return nil, errors.New("computer state must be done or failed")
		}
		config := server.Store.Snapshot().Boards[workspace.ID]
		if config.Project != "" {
			store, err := server.scopedBoard(connection.user, workspace)
			if err != nil {
				return nil, err
			}
			_ = store.FinishComputer(config.Project, surface.ID, targetState)
		}
		surface.State = targetState
		surface.Updated = time.Now().UTC()
		if err := server.Store.Update(func(state *State) error {
			if state.Computers == nil {
				state.Computers = map[string]ComputerSurface{}
			}
			state.Computers[surface.ID] = surface
			return nil
		}); err != nil {
			return nil, err
		}
		return surface, nil

	case "computer.action":
		if !allowedComputerActions[input.Action] {
			return nil, errors.New("unsupported computer action")
		}
		if len(input.Args) > 64 {
			return nil, errors.New("too many computer action arguments")
		}
		session, exists := server.Store.Snapshot().Sessions[message.Session]
		if !exists || session.Workspace != workspace.ID || session.Owner != connection.user.ID {
			return nil, errors.New("session owner required for remote computer action")
		}
		command := append([]string{"fennec-terminal", "computer", input.Action}, input.Args...)
		return server.executeOperation(context.Background(), connection, session, command, input.Operation)

	default:
		return nil, errors.New("unknown computer operation")
	}
}
