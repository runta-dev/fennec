package fenbase

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/agent"
	"fennec/internal/agentservice"
	"fennec/internal/servicescope"
	"fennec/internal/setup"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

func (server *Server) service(user, workspace string) (agentservice.Service, error) {
	scope, err := servicescope.Open(filepath.Join(server.Store.Directory, "services"), user, workspace)
	return agentservice.Service{Scope: scope}, err
}

func (server *Server) providerOperation(connection *peer, workspace Workspace, message Message) (any, error) {
	service, err := server.service(connection.user.ID, workspace.ID)
	if err != nil {
		return nil, err
	}
	var input struct {
		Agent      string                      `json:"agent"`
		Profile    agentservice.Profile        `json:"profile"`
		Accounts   setup.ModelAccountsRequest  `json:"accounts"`
		Credential setup.NativeCredentialPush  `json:"credential"`
		Watch      setup.NativeCredentialWatch `json:"watch"`
		Files      map[string]string           `json:"files"`
		Model      setup.NativeModelSelection  `json:"model"`
	}
	if err := json.Unmarshal(message.Data, &input); err != nil {
		return nil, errors.New("invalid provider request")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if message.Type == "provider.credential.watch" {
		result, err := service.WatchCredentials(ctx, input.Watch)
		if _, authErr := server.authorize(connection, workspace.ID); authErr != nil {
			return nil, authErr
		}
		return result, err
	}
	lock := server.workspaceLock("services/" + service.Scope.Key())
	lock.Lock()
	defer lock.Unlock()
	if _, err := server.authorize(connection, workspace.ID); err != nil {
		return nil, err
	}
	switch message.Type {
	case "provider.profile":
		profile, err := service.Profile(input.Agent)
		return profile.Public(), err
	case "provider.configure":
		profile := input.Profile
		current, err := service.Profile(profile.Agent)
		if err != nil {
			return nil, err
		}
		if profile.Revision != current.Revision {
			return nil, errors.New("agent configuration revision conflict")
		}
		if profile.Mode == "magpie" {
			address, err := url.Parse(profile.Gateway)
			if err != nil || address.User != nil || address.RawQuery != "" || address.Fragment != "" || !slices.Contains(server.Config.Gateways, profile.Gateway) {
				return nil, errors.New("gateway is not approved by server")
			}
			if address.Scheme != "https" && !(server.Config.InsecureLoopback && address.Scheme == "http" && (address.Hostname() == "127.0.0.1" || address.Hostname() == "localhost")) {
				return nil, errors.New("gateway requires HTTPS")
			}
			models, err := setup.GatewayModels(ctx, profile.Gateway, profile.Token)
			if err != nil {
				return nil, errors.New("gateway account unavailable")
			}
			if !slices.Contains(models, profile.Model) {
				return nil, errors.New("model unavailable for this gateway account")
			}
		}
		if profile.Mode == "native" && profile.Model != "" {
			if _, err := service.SetNativeModel(ctx, setup.NativeModelSelection{Agent: agent.ConfigID(profile.Agent), Model: profile.Model}); err != nil {
				return nil, err
			}
		}
		profile, err = service.Configure(profile)
		if err == nil {
			server.stopAccountHosts(connection.user.ID, workspace.ID, profile.Agent)
		}
		return profile.Public(), err
	case "provider.accounts":
		result, err := service.ApplyAccounts(ctx, input.Accounts)
		if err != nil {
			return nil, err
		}
		for _, id := range input.Accounts.Agents {
			previous, err := service.Profile(id)
			if err != nil {
				return nil, err
			}
			if _, err := service.Configure(agentservice.Profile{Agent: id, Mode: "native", Revision: previous.Revision}); err != nil {
				return nil, err
			}
			server.stopAccountHosts(connection.user.ID, workspace.ID, agent.ConfigID(id))
		}
		return result, nil
	case "provider.credential.set":
		result, err := service.ApplyCredential(ctx, input.Credential)
		if result.Written {
			server.stopAccountHosts(connection.user.ID, workspace.ID, setup.NativeCredentialAgent(input.Credential.Name))
		}
		return result, err
	case "provider.magpie.sync":
		return service.SyncMagpie(ctx, input.Files)
	case "provider.account":
		return service.Account(agent.ConfigID(input.Agent))
	case "provider.logout":
		previous, err := service.Profile(input.Agent)
		if err != nil {
			return nil, err
		}
		profile, err := service.Configure(agentservice.Profile{Agent: input.Agent, Mode: "disabled", Revision: previous.Revision})
		if err != nil {
			return nil, err
		}
		server.stopAccountHosts(connection.user.ID, workspace.ID, profile.Agent)
		return service.Logout(ctx, profile.Agent)
	case "provider.models":
		profile, err := service.Profile(input.Agent)
		if err != nil {
			return nil, err
		}
		if profile.Mode == "magpie" {
			return service.Models(ctx, input.Agent)
		}
		return service.NativeModels(ctx, agent.ConfigID(input.Agent), false)
	case "provider.model.set":
		input.Model.Agent = agent.ConfigID(input.Model.Agent)
		profile, err := service.Profile(input.Model.Agent)
		if err != nil {
			return nil, err
		}
		if profile.Mode != "native" {
			return nil, errors.New("native profile required")
		}
		if input.Profile.Revision != profile.Revision {
			return nil, errors.New("agent configuration revision conflict")
		}
		result, err := service.SetNativeModel(ctx, input.Model)
		if err != nil {
			return nil, err
		}
		profile.Model = input.Model.Model
		if _, err := service.Configure(profile); err != nil {
			return nil, err
		}
		server.stopAccountHosts(connection.user.ID, workspace.ID, profile.Agent)
		return result, nil
	default:
		return nil, errors.New("unknown provider operation")
	}
}

func (server *Server) stopAccountHosts(user, workspace, id string) {
	server.mu.Lock()
	defer server.mu.Unlock()
	for _, host := range server.hosts {
		if host.session.Owner == user && host.session.Workspace == workspace && agent.ConfigID(host.session.Harness) == id {
			host.Unload(host.session.ID)
		}
	}
}

func providerEnvironment(key string) bool {
	upper := strings.ToUpper(key)
	return strings.Contains(upper, "TOKEN") || strings.Contains(upper, "PASSWORD") || strings.Contains(upper, "API_KEY") || strings.Contains(upper, "SECRET")
}
