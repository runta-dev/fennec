package fenbase

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/preview"
	"fennec/internal/sessiondownload"
	"io"
)

var previewMethods = []string{"preview.register", "preview.read", "preview.metadata", "files.download"}

func (server *Server) downloadOperation(workspace Workspace, message Message) (any, error) {
	var input struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(message.Data, &input); err != nil {
		return nil, err
	}
	var stream bytes.Buffer
	lock := server.workspaceLock(workspace.ID)
	lock.Lock()
	defer lock.Unlock()
	if err := sessiondownload.ServeWorkspace(context.Background(), server.Store.WorkPath(workspace.ID), input.Path, MaxFileBytes, &stream); err != nil {
		return nil, err
	}
	return map[string]any{"protocol": sessiondownload.Protocol, "stream": stream.Bytes()}, nil
}

func (server *Server) previewStore(connection *peer, workspace Workspace) (preview.Store, error) {
	service, err := server.service(workspace.Owner, workspace.ID)
	if err != nil {
		return preview.Store{}, err
	}
	return preview.Store{Home: service.Scope.Storage, WorkspacePath: func(id string) (string, error) {
		if _, err := server.authorize(connection, workspace.ID); err != nil {
			return "", err
		}
		session, ok := server.Store.Snapshot().Sessions[id]
		if !ok || session.Workspace != workspace.ID {
			return "", errors.New("preview session outside workspace")
		}
		return server.Store.WorkPath(workspace.ID), nil
	}}, nil
}

func (server *Server) validatePreviews(connection *peer, workspace Workspace, refs []preview.Reference) error {
	if len(refs) > 16 {
		return preview.ErrInvalid
	}
	if len(refs) == 0 {
		return nil
	}
	store, err := server.previewStore(connection, workspace)
	if err != nil {
		return err
	}
	for _, ref := range refs {
		if !ref.Valid() {
			return preview.ErrInvalid
		}
		if _, err := store.WorkspacePath(ref.Session); err != nil {
			return err
		}
		if _, err := store.Metadata(ref.Session, ref.Ref); err != nil {
			return err
		}
	}
	return nil
}

func (server *Server) previewOperation(connection *peer, workspace Workspace, message Message) (any, error) {
	store, err := server.previewStore(connection, workspace)
	if err != nil {
		return nil, err
	}
	if _, err := store.WorkspacePath(message.Session); err != nil {
		return nil, err
	}
	var input struct {
		Path   string `json:"path"`
		Title  string `json:"title"`
		Ref    string `json:"ref"`
		Offset int64  `json:"offset"`
		Limit  int    `json:"limit"`
	}
	if err := json.Unmarshal(message.Data, &input); err != nil {
		return nil, err
	}
	switch message.Type {
	case "preview.register":
		metadata, err := store.Register(message.Session, input.Path, input.Title)
		if err != nil {
			return nil, err
		}
		return preview.Reference{Session: message.Session, Ref: metadata.Ref, Title: metadata.Title, Name: metadata.Name, MIME: metadata.MIME, Size: metadata.Size}, nil
	case "preview.metadata":
		return store.Metadata(message.Session, input.Ref)
	case "preview.read":
		file, metadata, err := store.Open(message.Session, input.Ref)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		if input.Offset < 0 || input.Offset > metadata.Size {
			return nil, errors.New("invalid preview offset")
		}
		if input.Limit <= 0 || input.Limit > 1<<20 {
			input.Limit = 1 << 20
		}
		if _, err := file.Seek(input.Offset, io.SeekStart); err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(file, int64(input.Limit)))
		return map[string]any{"data": data, "metadata": metadata, "offset": input.Offset, "next": input.Offset + int64(len(data))}, err
	}
	return nil, errors.New("unknown preview operation")
}
