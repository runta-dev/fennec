package fenbase

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fennec/internal/agent"
	"fennec/internal/agentconfig"
	"fennec/internal/agentservice"
	"fennec/internal/magpieweb"
	"fennec/internal/setup"
	"net/url"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// The gateway accepts loopback callers without a key. This marks a profile
// as routed through the workspace's own gateway rather than an operator one.
const scopedGatewayToken = "magpie"

// gatewayAgents are the agents whose gateway configuration the server writes
// itself, each proven by a real session. The others keep their own account.
var gatewayAgents = map[string]bool{"codex": true, "claude": true}

// gatewayOwnProvider is the gateway prefix of an agent's own account. Those
// models are already in its native list.
var gatewayOwnProvider = map[string]string{"codex": "codex", "claude": "claude"}

func (server *Server) scopedMagpie(service agentservice.Service) (*magpieweb.Cloud, error) {
	if server.Config.MagpieBinary == "" {
		return nil, errors.New("server Magpie binary is not configured")
	}
	if err := privateConfig(service.Scope.Home, ".config/fennec/gateway-enabled", []byte("true\n")); err != nil {
		return nil, err
	}
	candidate := &magpieweb.Cloud{Isolated: true, Binary: server.Config.MagpieBinary}
	value, _ := server.panels.LoadOrStore(service.Scope.Key(), candidate)
	return value.(*magpieweb.Cloud), nil
}

// scopedGateway returns the origin of the workspace's own model gateway,
// starting it when needed. It serves the providers of that workspace only.
func (server *Server) scopedGateway(ctx context.Context, service agentservice.Service) (string, error) {
	panel, err := server.scopedMagpie(service)
	if err != nil {
		return "", err
	}
	return panel.Gateway(ctx, service.Scope.Home)
}

func scopedGatewayProfile(profile agentservice.Profile) bool {
	if profile.Mode != "magpie" || profile.Token != scopedGatewayToken {
		return false
	}
	address, err := url.Parse(profile.Gateway)
	return err == nil && address.Scheme == "http" && address.Hostname() == "127.0.0.1"
}

// gatewayConfiguration is what Magpie writes when it connects an agent: the
// agent's own settings file pointing at the gateway with one model selected.
func gatewayConfiguration(id, gateway, model string) (map[string]string, error) {
	var name string
	var data []byte
	var err error
	switch id {
	case "codex":
		name = "codex/config.toml"
		data, err = toml.Marshal(map[string]any{
			"model":          model,
			"model_provider": "magpie",
			"model_providers": map[string]any{"magpie": map[string]any{
				"name": "magpie", "base_url": gateway + "/v1", "wire_api": "responses", "requires_openai_auth": false,
				"experimental_bearer_token": scopedGatewayToken,
				"http_headers":              map[string]any{"x-openai-actor-authorization": scopedGatewayToken},
			}},
		})
	case "claude":
		name = "claude/settings.json"
		data, err = json.Marshal(map[string]any{"model": model, "env": map[string]any{
			"ANTHROPIC_BASE_URL": gateway, "ANTHROPIC_AUTH_TOKEN": scopedGatewayToken, "ANTHROPIC_MODEL": model,
			"ANTHROPIC_DEFAULT_OPUS_MODEL": model, "ANTHROPIC_DEFAULT_SONNET_MODEL": model, "ANTHROPIC_DEFAULT_HAIKU_MODEL": model,
		}})
	default:
		return nil, errors.New("not_supported: this agent uses its own account; cross-provider routing is available for Codex and Claude Code")
	}
	if err != nil {
		return nil, err
	}
	return map[string]string{name: base64.StdEncoding.EncodeToString(data)}, nil
}

// gatewayRoute builds the profile that sends one agent's requests through the
// workspace gateway to model, after the gateway confirms it offers it.
func (server *Server) gatewayRoute(ctx context.Context, service agentservice.Service, id, model string) (agentservice.Profile, error) {
	id = agent.ConfigID(id)
	if !gatewayAgents[id] {
		return agentservice.Profile{}, errors.New("not_supported: this agent uses its own account; cross-provider routing is available for Codex and Claude Code")
	}
	gateway, err := server.scopedGateway(ctx, service)
	if err != nil {
		return agentservice.Profile{}, err
	}
	models, err := setup.GatewayModels(ctx, gateway, "")
	if err != nil {
		return agentservice.Profile{}, errors.New("this workspace's model gateway is unavailable")
	}
	if !slices.Contains(models, model) {
		return agentservice.Profile{}, errors.New("model_unavailable: no provider of this workspace offers " + model)
	}
	files, err := gatewayConfiguration(id, gateway, model)
	if err != nil {
		return agentservice.Profile{}, err
	}
	return agentservice.Profile{Agent: id, Mode: "magpie", Model: model, Gateway: gateway, Token: scopedGatewayToken, GatewayFiles: files}, nil
}

// gatewayModel reports whether model names a gateway route for this agent
// rather than one of the agent's own models.
func gatewayModel(id, model string) bool {
	provider, name, found := strings.Cut(model, "/")
	return gatewayAgents[agent.ConfigID(id)] && found && provider != "" && name != ""
}

// setGatewayRoute makes a gateway model the agent's default for new sessions.
func (server *Server) setGatewayRoute(ctx context.Context, service agentservice.Service, id, model string) (agentservice.Profile, error) {
	route, err := server.gatewayRoute(ctx, service, id, model)
	if err != nil {
		return agentservice.Profile{}, err
	}
	previous, err := service.Profile(id)
	if err != nil {
		return agentservice.Profile{}, err
	}
	route.Revision = previous.Revision
	return service.Configure(route)
}

// currentGatewayProfile keeps a stored route pointing at the gateway that is
// running now: its port can change when the server restarts.
func (server *Server) currentGatewayProfile(ctx context.Context, service agentservice.Service, profile agentservice.Profile) (agentservice.Profile, error) {
	if !scopedGatewayProfile(profile) {
		return profile, nil
	}
	gateway, err := server.scopedGateway(ctx, service)
	if err != nil {
		return profile, err
	}
	if gateway == profile.Gateway {
		return profile, nil
	}
	return server.setGatewayRoute(ctx, service, profile.Agent, profile.Model)
}

// gatewayPanel answers magpie.gateway: the models the workspace's providers
// offer, and how each agent is routed.
func (server *Server) gatewayPanel(ctx context.Context, service agentservice.Service) (any, error) {
	type route struct {
		Agent  string `json:"agent"`
		Mode   string `json:"mode"`
		Model  string `json:"model,omitempty"`
		Status string `json:"status"`
	}
	result := struct {
		Models  []string                 `json:"models"`
		Catalog []setup.GatewayModelItem `json:"catalog"`
		Agents  []string                 `json:"agents"`
		Routes  []route                  `json:"routes"`
	}{Models: []string{}, Catalog: []setup.GatewayModelItem{}, Agents: []string{}, Routes: []route{}}
	gateway, err := server.scopedGateway(ctx, service)
	if err != nil {
		return nil, err
	}
	if result.Models, err = setup.GatewayModels(ctx, gateway, ""); err != nil {
		return nil, errors.New("this workspace's model gateway is unavailable")
	}
	if catalog, err := setup.GatewayCatalog(ctx, gateway, service.Scope.Home); err == nil {
		result.Catalog = catalog
	}
	for id := range gatewayAgents {
		result.Agents = append(result.Agents, id)
		profile, err := service.Profile(id)
		if err != nil {
			continue
		}
		entry := route{Agent: id, Mode: profile.Mode, Status: "configured"}
		if profile.Mode == "magpie" {
			entry.Model = profile.Model
			if !slices.Contains(result.Models, profile.Model) {
				entry.Status = "model_unavailable"
			}
		}
		result.Routes = append(result.Routes, entry)
	}
	slices.Sort(result.Agents)
	slices.SortFunc(result.Routes, func(a, b route) int { return strings.Compare(a.Agent, b.Agent) })
	return result, nil
}

// gatewayChoices lists, for one agent's model picker, the gateway models of
// other providers and the route in effect.
func (server *Server) gatewayChoices(ctx context.Context, service agentservice.Service, id string) ([]setup.GatewayModelItem, agentservice.Profile) {
	profile, _ := service.Profile(id)
	choices := []setup.GatewayModelItem{}
	if !gatewayAgents[id] || server.Config.MagpieBinary == "" {
		return choices, profile
	}
	gateway, err := server.scopedGateway(ctx, service)
	if err != nil {
		return choices, profile
	}
	catalog, err := setup.GatewayCatalog(ctx, gateway, service.Scope.Home)
	if err != nil {
		return choices, profile
	}
	for _, item := range catalog {
		if provider, _, _ := strings.Cut(item.ID, "/"); provider != gatewayOwnProvider[id] && len(choices) < 512 {
			choices = append(choices, item)
		}
	}
	return choices, profile
}

// sessionGateway prepares one session to use a gateway model.
func (server *Server) sessionGateway(ctx context.Context, service agentservice.Service, harness, model string, inherited []string) (agentservice.Profile, agentconfig.Configuration, []string, error) {
	route, err := server.gatewayRoute(ctx, service, harness, model)
	if err != nil {
		return route, agentconfig.Configuration{}, nil, err
	}
	configuration, err := agentconfig.Gateway(route.Agent, route.Gateway, route.Token, route.Model, route.GatewayFiles)
	if err != nil {
		return route, configuration, nil, err
	}
	environment := append([]string{}, inherited...)
	for key, value := range configuration.Environment {
		environment = append(environment, key+"="+value)
	}
	return route, configuration, environment, nil
}
