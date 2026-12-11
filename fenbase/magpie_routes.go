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

// gatewayAgents are the provider-managed agents whose gateway configuration
// the server writes itself. Cursor and agy keep their own native accounts.
var gatewayAgents = map[string]bool{
	"codex":    true,
	"claude":   true,
	"pi":       true,
	"kimi":     true,
	"zcode":    true,
	"opencode": true,
	"grok":     true,
}

// gatewayOwnProvider is the gateway prefix of an agent's own account. Those
// models are already in its native list.
var gatewayOwnProvider = map[string]string{
	"codex":  "codex",
	"claude": "claude",
	"kimi":   "kimi-code",
	"zcode":  "zai",
	"grok":   "grok",
}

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
	files := map[string]string{}
	add := func(name string, data []byte, err error) error {
		if err != nil {
			return err
		}
		files[name] = base64.StdEncoding.EncodeToString(data)
		return nil
	}
	var err error
	switch id {
	case "codex":
		data, marshalErr := toml.Marshal(map[string]any{
			"model":          model,
			"model_provider": "magpie",
			"model_providers": map[string]any{"magpie": map[string]any{
				"name": "magpie", "base_url": gateway + "/v1", "wire_api": "responses", "requires_openai_auth": false,
				"experimental_bearer_token": scopedGatewayToken,
				"http_headers":              map[string]any{"x-openai-actor-authorization": scopedGatewayToken},
			}},
		})
		err = add("codex/config.toml", data, marshalErr)
	case "claude":
		data, marshalErr := json.Marshal(map[string]any{"model": model, "env": map[string]any{
			"ANTHROPIC_BASE_URL": gateway, "ANTHROPIC_AUTH_TOKEN": scopedGatewayToken, "ANTHROPIC_MODEL": model,
			"ANTHROPIC_DEFAULT_OPUS_MODEL": model, "ANTHROPIC_DEFAULT_SONNET_MODEL": model, "ANTHROPIC_DEFAULT_HAIKU_MODEL": model,
		}})
		err = add("claude/settings.json", data, marshalErr)
	case "pi":
		settings, marshalErr := json.Marshal(map[string]any{
			"defaultProvider": "magpie",
			"defaultModel":    model,
		})
		err = add("pi/settings.json", settings, marshalErr)
		if err == nil {
			models, modelsErr := json.Marshal(map[string]any{
				"providers": map[string]any{
					"magpie": map[string]any{
						"baseUrl": gateway + "/v1",
						"apiKey":  scopedGatewayToken,
						"api":     "openai-completions",
						"models": []any{
							map[string]any{"id": model, "name": model},
						},
					},
				},
			})
			err = add("pi/models.json", models, modelsErr)
		}
	case "kimi":
		data, marshalErr := toml.Marshal(map[string]any{
			"default_model": "magpie/" + model,
			"providers": map[string]any{
				"magpie": map[string]any{
					"type":     "openai_legacy",
					"base_url": gateway + "/v1",
					"api_key":  scopedGatewayToken,
				},
			},
			"models": map[string]any{
				"magpie/" + model: map[string]any{
					"provider":         "magpie",
					"model":            model,
					"max_context_size": 200000,
				},
			},
		})
		err = add("kimi/config.toml", data, marshalErr)
	case "grok":
		data, marshalErr := toml.Marshal(map[string]any{
			"models": map[string]any{
				"default": "magpie/" + model,
			},
			"model": map[string]any{
				"magpie/" + model: map[string]any{
					"model":    model,
					"base_url": gateway + "/v1",
					"api_key":  scopedGatewayToken,
				},
			},
			"features": map[string]any{
				"campaigns": false,
			},
		})
		err = add("grok/config.toml", data, marshalErr)
	case "opencode":
		data, marshalErr := json.Marshal(map[string]any{
			"model": "magpie/" + model,
			"provider": map[string]any{
				"magpie": map[string]any{
					"npm":  "@ai-sdk/openai-compatible",
					"name": "magpie",
					"options": map[string]any{
						"baseURL": gateway + "/v1",
						"apiKey":  scopedGatewayToken,
					},
					"models": map[string]any{
						model: map[string]any{"name": model},
					},
				},
			},
		})
		err = add("opencode/config/opencode/opencode.json", data, marshalErr)
	case "zcode":
		data, marshalErr := json.Marshal(map[string]any{
			"schemaVersion": 1,
			"config": map[string]any{
				"defaultModelSelection": map[string]any{
					"providerId": "magpie",
					"modelId":    model,
				},
				"providerConfigRules": map[string]any{
					"providerRules": []any{
						map[string]any{
							"providerId": "magpie",
							"enabled":    true,
							"config": map[string]any{
								"api": map[string]any{
									"baseUrl": gateway,
									"apiKey":  scopedGatewayToken,
								},
								"personalModelIds": []any{model},
							},
						},
					},
				},
			},
		})
		err = add("zcode/.zcode/v2/provider_config.json", data, marshalErr)
	default:
		return nil, errors.New("not_supported: this agent uses its own native account")
	}
	if err != nil {
		return nil, err
	}
	return files, nil
}

// gatewayRoute builds the profile that sends one agent's requests through the
// workspace gateway to model, after the gateway confirms it offers it.
func (server *Server) gatewayRoute(ctx context.Context, service agentservice.Service, id, model string) (agentservice.Profile, error) {
	id = agent.ConfigID(id)
	if !gatewayAgents[id] {
		return agentservice.Profile{}, errors.New("not_supported: this agent uses its own native account")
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

type gatewayRouteEntry struct {
	Agent  string `json:"agent"`
	Mode   string `json:"mode"`
	Model  string `json:"model,omitempty"`
	Status string `json:"status"`
}

func (server *Server) gatewayRoutes(ctx context.Context, service agentservice.Service, models []string) []gatewayRouteEntry {
	routes := []gatewayRouteEntry{}
	for id := range gatewayAgents {
		profile, err := service.Profile(id)
		if err != nil {
			continue
		}
		entry := gatewayRouteEntry{Agent: id, Mode: profile.Mode, Status: "configured"}
		if profile.Mode == "magpie" {
			entry.Model = profile.Model
			if models != nil && !slices.Contains(models, profile.Model) {
				entry.Status = "model_unavailable"
			}
		} else if profile.Model != "" {
			if models == nil || slices.Contains(models, profile.Model) {
				entry.Model = profile.Model
			} else if own := gatewayOwnProvider[id]; own != "" && slices.Contains(models, own+"/"+profile.Model) {
				entry.Model = own + "/" + profile.Model
			}
		} else if own := gatewayOwnProvider[id]; own != "" && models != nil {
			if state, err := service.NativeModels(ctx, id, false); err == nil && state.Model != "" && slices.Contains(models, own+"/"+state.Model) {
				entry.Model = own + "/" + state.Model
			}
		}
		routes = append(routes, entry)
	}
	slices.SortFunc(routes, func(a, b gatewayRouteEntry) int { return strings.Compare(a.Agent, b.Agent) })
	return routes
}

// gatewayPanel answers magpie.gateway: the models the workspace's providers
// offer, and how each agent is routed.
func (server *Server) gatewayPanel(ctx context.Context, service agentservice.Service) (any, error) {
	result := struct {
		Models  []string                 `json:"models"`
		Catalog []setup.GatewayModelItem `json:"catalog"`
		Agents  []string                 `json:"agents"`
		Routes  []gatewayRouteEntry      `json:"routes"`
	}{Models: []string{}, Catalog: []setup.GatewayModelItem{}, Agents: []string{}, Routes: []gatewayRouteEntry{}}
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
	}
	slices.Sort(result.Agents)
	result.Routes = server.gatewayRoutes(ctx, service, result.Models)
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
		if len(choices) < 512 {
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
