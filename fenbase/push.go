package fenbase

import (
	"encoding/json"
	"errors"
	"fennec/internal/board"
	"path/filepath"
)

var pushMethods = []string{"push.register", "push.remove", "push.list", "push.notify"}

func (server *Server) scopedPushStore(userID, workspaceID string) (board.Store, error) {
	service, err := server.service(userID, workspaceID)
	if err != nil {
		return board.Store{}, err
	}
	return board.Store{
		Home:        service.Scope.Home,
		StorageRoot: filepath.Join(service.Scope.Home, "board"),
	}, nil
}

func (server *Server) pushOperation(connection *peer, workspace Workspace, message Message) (any, error) {
	if _, err := server.authorize(connection, workspace.ID); err != nil {
		return nil, err
	}
	store, err := server.scopedPushStore(connection.user.ID, workspace.ID)
	if err != nil {
		return nil, err
	}
	var input struct {
		Device  string `json:"device"`
		Handle  string `json:"handle"`
		Name    string `json:"name"`
		Title   string `json:"title"`
		Body    string `json:"body"`
		Project string `json:"project"`
		Number  int    `json:"number"`
		Key     string `json:"key"`
	}
	if len(message.Data) > 0 {
		if err := json.Unmarshal(message.Data, &input); err != nil {
			return nil, err
		}
	}
	switch message.Type {
	case "push.register":
		if err := store.RegisterPushDevice(input.Device, input.Handle, input.Name); err != nil {
			return nil, err
		}
		return map[string]bool{"registered": true}, nil
	case "push.remove":
		if input.Device == "" {
			return nil, board.ErrInvalid
		}
		if err := store.RemovePushDevice(input.Device); err != nil {
			return nil, err
		}
		return map[string]bool{"removed": true}, nil
	case "push.list":
		return store.PushDeviceNames(), nil
	case "push.notify":
		if input.Title == "" || input.Body == "" {
			return nil, errors.New("notification title and body required")
		}
		delivered, err := server.notifyCanonicalEvent(connection.user.ID, workspace.ID, input.Key, board.Notification{
			Title:   input.Title,
			Body:    input.Body,
			Project: input.Project,
			Number:  input.Number,
		})
		return map[string]bool{"delivered": delivered}, err
	default:
		return nil, errors.New("unknown push operation")
	}
}

func (server *Server) notifyCanonicalEvent(userID, workspaceID, key string, notification board.Notification) (bool, error) {
	state := server.Store.Snapshot()
	user, userOK := state.Users[userID]
	workspace, wsOK := state.Workspaces[workspaceID]
	if !userOK || !wsOK || !canAccess(user, workspace) {
		return false, errors.New("notification principal unauthorized")
	}
	if key != "" {
		dedupKey := userID + "\x00" + workspaceID + "\x00" + key
		if _, exists := server.notified.LoadOrStore(dedupKey, true); exists {
			return false, nil
		}
	}
	store, err := server.scopedPushStore(userID, workspaceID)
	if err != nil {
		return false, err
	}
	if len(store.PushDeviceNames()) == 0 {
		return false, nil
	}
	return true, store.Notify(notification)
}

func (server *Server) notifyCanonicalAsync(userID, workspaceID, key string, notification board.Notification) {
	if userID == "" || workspaceID == "" {
		return
	}
	state := server.Store.Snapshot()
	user, userOK := state.Users[userID]
	workspace, wsOK := state.Workspaces[workspaceID]
	if !userOK || !wsOK || !canAccess(user, workspace) {
		return
	}
	store, err := server.scopedPushStore(userID, workspaceID)
	if err != nil || len(store.PushDeviceNames()) == 0 {
		return
	}
	if key != "" {
		dedupKey := userID + "\x00" + workspaceID + "\x00" + key
		if _, exists := server.notified.LoadOrStore(dedupKey, true); exists {
			return
		}
	}
	server.notifyMu.Lock()
	defer server.notifyMu.Unlock()
	if server.notifyClosed {
		return
	}
	server.notifyWG.Add(1)
	go func() {
		defer server.notifyWG.Done()
		_ = store.Notify(notification)
	}()
}
