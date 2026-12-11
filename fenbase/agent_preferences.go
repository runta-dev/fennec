package fenbase

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/agent"
	"fennec/internal/agentservice"
	"fennec/internal/setup"
	"path/filepath"
	"strings"
)

func (server *Server) agentPreferences(workspace string) map[string]AgentPreference {
	return server.Store.Snapshot().AgentPreferences[workspace]
}

// Preferences belong to the selected service, not to the operator or the Mac's
// Fennec account. Changing a default never unloads an existing session.
func (server *Server) agentPanelOperation(ctx context.Context, connection *peer, workspace Workspace, service agentservice.Service, message Message) (any, error) {
	var input struct {
		Agent    string `json:"agent"`
		Location string `json:"location"`
		Model    string `json:"model"`
		Effort   string `json:"effort"`
	}
	if len(message.Data) > 0 && json.Unmarshal(message.Data, &input) != nil {
		return nil, errors.New("invalid agent settings")
	}
	if message.Type == "agents.settings" {
		return server.agentPreferences(workspace.ID), nil
	}
	if !knownHarness(input.Agent) {
		return nil, errors.New("unknown agent")
	}
	if message.Type == "model.get" || message.Type == "model.set" {
		server.refreshAgentCatalog(ctx, connection, workspace, service, agent.ConfigID(input.Agent))
	}
	lock := server.workspaceLock("services/" + service.Scope.Key())
	lock.Lock()
	defer lock.Unlock()
	if message.Type == "agents.settings.set" {
		if input.Location != "cloud" && input.Location != "local" {
			return nil, errors.New("agent hosting on worker machines is not available; choose this Mac or the cloud computer")
		}
		err := server.Store.Update(func(next *State) error {
			if next.AgentPreferences == nil {
				next.AgentPreferences = map[string]map[string]AgentPreference{}
			}
			if next.AgentPreferences[workspace.ID] == nil {
				next.AgentPreferences[workspace.ID] = map[string]AgentPreference{}
			}
			next.AgentPreferences[workspace.ID][input.Agent] = AgentPreference{Location: input.Location}
			return nil
		})
		return server.agentPreferences(workspace.ID), err
	}
	id := agent.ConfigID(input.Agent)
	switch message.Type {
	case "model.get":
		state, err := service.NativeModels(ctx, id, false)
		if err != nil {
			if !gatewayAgents[id] {
				return nil, err
			}
			state = setup.NativeModelState{Agent: id, Models: []setup.NativeModelChoice{}}
		}
		return server.modelState(ctx, service, id, state), nil
	case "model.set":
		// A provider/model of the workspace gateway routes the agent through
		// it; one of the agent's own models returns it to its own account.
		if gatewayModel(id, input.Model) {
			if _, err := server.setGatewayRoute(ctx, service, id, input.Model); err != nil {
				return nil, err
			}
			state, err := service.NativeModels(ctx, id, false)
			if err != nil {
				state = setup.NativeModelState{Agent: id, Models: []setup.NativeModelChoice{}}
			}
			return server.modelState(ctx, service, id, state), nil
		}
		choice := setup.NativeModelSelection{Agent: id, Model: input.Model, Effort: input.Effort}
		result, err := service.SetNativeModel(ctx, choice)
		if err != nil {
			if !gatewayAgents[id] || input.Model != "" {
				return nil, err
			}
			result = setup.NativeModelState{Agent: id, Models: []setup.NativeModelChoice{}}
		}
		profile, err := service.Profile(id)
		if err != nil {
			return nil, err
		}
		profile.Mode, profile.Model = "native", input.Model
		if _, err = service.Configure(profile); err != nil {
			return nil, err
		}
		return server.modelState(ctx, service, id, result), nil
	case "agent.account.get":
		return service.Account(id)
	case "agent.account.logout":
		profile, err := service.Profile(id)
		if err != nil {
			return nil, err
		}
		profile.Mode = "disabled"
		if _, err = service.Configure(profile); err != nil {
			return nil, err
		}
		server.stopAccountHosts(service.Scope.User, workspace.ID, id)
		return service.Logout(ctx, id)
	}
	return nil, errors.New("unknown agent settings operation")
}

// modelState adds the workspace gateway's cross-provider choices and the
// route in effect to the agent's own model list.
func (server *Server) modelState(ctx context.Context, service agentservice.Service, id string, state setup.NativeModelState) any {
	result := map[string]any{}
	_ = json.Unmarshal(payload(state), &result)
	choices, profile := server.gatewayChoices(ctx, service, id)
	// Preserve the provider catalog's display metadata for native choices too.
	// The client uses the same grouped model menu for either backend.
	routed := []setup.GatewayModelItem{}
	models, _ := result["models"].([]any)
	for _, choice := range choices {
		provider, model, _ := strings.Cut(choice.ID, "/")
		if provider != gatewayOwnProvider[id] {
			routed = append(routed, choice)
			continue
		}
		for _, value := range models {
			entry, ok := value.(map[string]any)
			if ok && entry["id"] == model {
				entry["name"], entry["provider"] = choice.Name, choice.Provider
				entry["group"], entry["account"] = choice.Group, choice.Account
			}
		}
	}
	result["gateway_models"] = routed
	result["route_mode"] = profile.Mode
	if scopedGatewayProfile(profile) {
		result["route_model"] = profile.Model
	}
	if gatewayAgents[id] {
		models := make([]string, 0, len(choices))
		for _, choice := range choices {
			models = append(models, choice.ID)
		}
		result["routes"] = server.gatewayRoutes(ctx, service, models)
	}
	return result
}

// The provider panel already obtains account-specific models. Retain only
// public model metadata for the matching native account, never its auth fields.
func (server *Server) refreshAgentCatalog(ctx context.Context, connection *peer, workspace Workspace, service agentservice.Service, id string) {
	value, err := server.magpieProviders(ctx, connection, workspace, payload(map[string]string{"method": "GET", "path": "/api/providers"}))
	if err != nil {
		return
	}
	raw, ok := value.(json.RawMessage)
	if !ok {
		return
	}
	var response struct {
		Providers []struct {
			ID     string `json:"id"`
			Off    bool   `json:"off"`
			Models []struct {
				setup.NativeModelChoice
				On *bool `json:"on"`
			} `json:"models"`
		} `json:"providers"`
	}
	if json.Unmarshal(raw, &response) != nil {
		return
	}
	for _, provider := range response.Providers {
		if provider.ID != id || provider.Off {
			continue
		}
		models := []setup.NativeModelChoice{}
		for _, model := range provider.Models {
			if len(models) >= 512 {
				break
			}
			if model.On != nil && !*model.On || !setup.NativeModelFamily(id, model.ID) || len(model.Name) > 256 {
				continue
			}
			choice := model.NativeModelChoice
			choice.Provider = id
			models = append(models, choice)
		}
		if len(models) > 0 {
			_ = privateConfig(service.Scope.Home, filepath.Join(".local/fennec/native", id, "fennec-models.json"), payload(models))
		}
		return
	}
}
