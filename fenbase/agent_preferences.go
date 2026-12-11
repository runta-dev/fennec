package fenbase

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/agent"
	"fennec/internal/agentservice"
	"fennec/internal/setup"
)

func (server *Server) agentPreferences(workspace string) map[string]AgentPreference {
	return server.Store.Snapshot().AgentPreferences[workspace]
}

// Preferences belong to the selected service, not to the operator or the Mac's
// Fennec account. Changing a default never unloads an existing session.
func (server *Server) agentPanelOperation(ctx context.Context, workspace Workspace, service agentservice.Service, message Message) (any, error) {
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
		return service.NativeModels(ctx, id, false)
	case "model.set":
		choice := setup.NativeModelSelection{Agent: id, Model: input.Model, Effort: input.Effort}
		result, err := service.SetNativeModel(ctx, choice)
		if err != nil {
			return nil, err
		}
		profile, err := service.Profile(id)
		if err != nil {
			return nil, err
		}
		profile.Model = input.Model
		_, err = service.Configure(profile)
		return result, err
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
