package fenbase

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/magpieweb"
	"fennec/internal/setup"
	"path/filepath"
)

func (server *Server) magpieProviders(ctx context.Context, connection *peer, workspace Workspace, raw json.RawMessage) (any, error) {
	var request struct {
		Method string          `json:"method"`
		Path   string          `json:"path"`
		Body   json.RawMessage `json:"body"`
	}
	if json.Unmarshal(raw, &request) != nil || !magpieweb.ProviderRequestAllowed(request.Method, request.Path, request.Body) {
		return nil, errors.New("unsupported provider operation")
	}
	if server.Config.MagpieBinary == "" || !filepath.IsAbs(server.Config.MagpieBinary) {
		return nil, errors.New("server Magpie binary is not configured")
	}
	service, err := server.service(connection.user.ID, workspace.ID)
	if err != nil {
		return nil, err
	}
	lock := server.workspaceLock("provider-panel/" + service.Scope.Key())
	lock.Lock()
	defer lock.Unlock()
	if _, err := server.authorize(connection, workspace.ID); err != nil {
		return nil, err
	}
	if err := privateConfig(service.Scope.Home, ".config/fennec/gateway-enabled", []byte("true\n")); err != nil {
		return nil, err
	}
	candidate := &magpieweb.Cloud{Isolated: true, Binary: server.Config.MagpieBinary}
	value, _ := server.panels.LoadOrStore(service.Scope.Key(), candidate)
	panel := value.(*magpieweb.Cloud)
	call := func(ctx context.Context, method, path string, body json.RawMessage) (json.RawMessage, error) {
		return panel.ProviderCall(ctx, service.Scope.Home, method, path, body)
	}
	if request.Method == "POST" && request.Path == "/api/provider/delete" {
		var input struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(request.Body, &input) != nil {
			return nil, errors.New("invalid provider removal")
		}
		removal := setup.CloudProviderRemoval{Providers: []string{input.ID}}
		if err := setup.ValidateCloudProviderRemoval(removal); err != nil {
			return nil, err
		}
		id, forgotten, err := magpieweb.RemoveProvider(ctx, call, input.ID, request.Body)
		if err != nil {
			return nil, err
		}
		if id != "" {
			removal.Agents = []string{id}
			server.stopAccountHosts(connection.user.ID, workspace.ID, id)
		}
		if _, err := setup.RemoveCloudProviderCredentials(ctx, service.Scope.Home, removal); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "forgotten": forgotten}, nil
	}
	return call(ctx, request.Method, request.Path, request.Body)
}

func (server *Server) importProviders(ctx context.Context, connection *peer, workspace Workspace, raw json.RawMessage) (any, error) {
	var input struct {
		Files         map[string]string `json:"files"`
		ShowProviders []string          `json:"show_providers"`
	}
	if json.Unmarshal(raw, &input) != nil {
		return nil, errors.New("invalid credential import")
	}
	if err := setup.ValidateMagpieCredentials(input.Files); err != nil {
		return nil, err
	}
	service, err := server.service(connection.user.ID, workspace.ID)
	if err != nil {
		return nil, err
	}
	lock := server.workspaceLock("provider-panel/" + service.Scope.Key())
	lock.Lock()
	defer lock.Unlock()
	if _, err := server.authorize(connection, workspace.ID); err != nil {
		return nil, err
	}
	report, err := service.SyncMagpie(ctx, input.Files)
	if err != nil {
		return nil, errors.New("could not import provider credentials")
	}
	if err := setup.ShowMagpieProviders(service.Scope.Home, input.ShowProviders); err != nil {
		return nil, errors.New("could not show imported provider")
	}
	if err := setup.RestoreScopedCodexIdentity(ctx, service.Scope.Home, server.Config.MagpieBinary); err != nil {
		return nil, errors.New("provider imported but its active identity could not be restored")
	}
	return report, nil
}
