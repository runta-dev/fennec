package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fennec/internal/cloudops"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/setup"
	"log"
	"path/filepath"
	"time"

	"github.com/pelletier/go-toml/v2"
)

// A cloud choice must belong to the provider just confirmed. A native Codex
// choice is preferable to an unrelated cached local gateway route. Never pick
// an arbitrary catalogue entry or import a provider to satisfy an old model.
func confirmedAgentRoute(home, user, agent string, providers []string, source setup.ModelAccountsRequest) (setup.AgentRoute, error) {
	route := setup.AgentRoute{Agent: agent, Problem: "model_selection_required"}
	if agent == "codex" {
		raw, _ := base64.StdEncoding.DecodeString(source.Files["codex/config.toml"])
		var config struct {
			Model string `toml:"model"`
		}
		if toml.Unmarshal(raw, &config) == nil && config.Model != "" && setup.NativeModelFamily(agent, config.Model) {
			route.Model, route.Problem = "codex/"+config.Model, ""
		}
	} else {
		route = setup.ConfiguredAgentRoutes(home, []setup.Agent{{ID: agent, Version: "latest"}})[0]
	}
	routes, err := setup.ApplyModelPreferences(credentialConsentDir(home), user, []setup.AgentRoute{route})
	if err != nil {
		return route, err
	}
	route = routes[0]
	allowed := false
	for _, provider := range providers {
		allowed = allowed || setup.CanonicalCredentialProvider(providerOfModel(route.Model)) == provider
	}
	if !allowed {
		route.Model, route.Problem = "", "model_selection_required"
	}
	return route, nil
}

func (s *daemonServices) configureConfirmedAgent(ctx context.Context, epoch uint64, route setup.AgentRoute, c *controlplane.Controller) error {
	s.mu.Lock()
	channel, user, runtimeID, current := s.channel, s.user, s.config.RuntimeID, s.epoch
	s.mu.Unlock()
	if epoch != current || channel == nil || runtimeID == "" {
		return &control.Fault{Code: "not_ready", Message: "Cloud computer is not ready"}
	}
	if route.Problem != "" {
		s.mergeAndPublishRouteResult(epoch, runtimeID, c, setup.RouteResult{Agent: route.Agent, Status: route.Problem})
		return &control.Fault{Code: route.Problem, Message: "Choose a model"}
	}
	transport := channel.peekAlive()
	if transport == nil || !transport.Supports("enable_agent") {
		return &control.Fault{Code: "not_ready", Message: "Cloud computer is updating"}
	}
	if err := setup.SaveModelPreference(filepath.Join(s.home, ".config/fennec"), user, route.Agent, route.Model); err != nil {
		return err
	}
	started := time.Now()
	raw, metrics, err := transport.OperateMeasured(ctx, cloudops.Operation{Kind: "enable_agent", Routes: []setup.AgentRoute{route}})
	log.Printf("agent enable: agent=%s stage=resident_configure elapsed_ms=%d timings_ms=%v error=%v", route.Agent, time.Since(started).Milliseconds(), metrics, err)
	if err != nil {
		return err
	} // Never replay an uncertain mutation.
	results, err := setup.DecodeRouteResults(raw, []setup.AgentRoute{route})
	if err != nil || len(results) != 1 {
		return &control.Fault{Code: "verification_failed", Message: "Model change was not confirmed"}
	}
	s.mergeAndPublishRouteResult(epoch, runtimeID, c, results[0])
	if results[0].Status != "configured" {
		return &control.Fault{Code: results[0].Status, Message: "Selected model is unavailable"}
	}
	return nil
}

// Preparation begun before a direct model change must not revoke that result
// when an unrelated agent finishes. Both consumers receive the same event.
type directRouteUpdate struct {
	Epoch   uint64
	Runtime string
	At      time.Time
	Result  setup.RouteResult
}

func (s *daemonServices) preserveDirectRoutes(epoch uint64, started time.Time, event map[string]json.RawMessage) {
	if decodeText(event, "type") != "route_results" {
		return
	}
	runtimeID := decodeText(event, "runtime_id")
	var routes []setup.RouteResult
	if json.Unmarshal([]byte(decodeText(event, "results")), &routes) != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, update := range s.directRoutes {
		if update.Epoch == epoch && update.Runtime == runtimeID && update.At.After(started) {
			routes = updatePreparedRoutes(routes, []setup.RouteResult{update.Result})
		}
	}
	raw, _ := json.Marshal(routes)
	event["results"], _ = json.Marshal(string(raw))
}
