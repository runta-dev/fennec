package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fennec/internal/cloudops"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/setup"
	"fennec/internal/terminalstream"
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
		if route.Model == "" {
			if model := nativeConfiguredGatewayModel(agent, source); model != "" {
				route.Model, route.Problem = model, ""
			}
		}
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

// Magpie lists a just-imported sign-in's models within a few seconds; a
// fresh cloud computer can take longer while it installs its agents and
// fetches the account's first model list.
var confirmedModelWait, confirmedModelPoll = 30 * time.Second, 500 * time.Millisecond

// waitForConfirmedModels lists the cloud gateway's models until one belongs
// to a confirmed provider, or wait runs out. It returns the last list seen.
func waitForConfirmedModels(ctx context.Context, list func(context.Context) ([]string, error), providers []string, wait, poll time.Duration, unavailable ...func(context.Context) bool) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	var models []string
	var err error
	var exhausted <-chan struct{}
	checking, terminal := false, false
	for {
		step, stop := context.WithTimeout(ctx, 5*time.Second)
		var listed []string
		if listed, err = list(step); err == nil {
			models = listed
		}
		stop()
		for _, model := range models {
			if modelOfProviders(model, providers) {
				return models, nil
			}
		}
		// A terminal provider response is advisory until a fresh catalog read
		// confirms it. Models arriving during that response always win.
		if terminal {
			if err == nil {
				return models, errConfirmedModelsUnavailable
			}
			terminal, checking = false, false
		}
		if !checking && err == nil && len(unavailable) > 0 {
			checking = true
			done := make(chan struct{})
			exhausted = done
			go func() {
				for {
					if unavailable[0](ctx) {
						close(done)
						return
					}
					select {
					case <-ctx.Done():
						return
					case <-time.After(poll):
					}
				}
			}()
		}
		select {
		case <-exhausted:
			terminal = true
			exhausted = nil
		case <-ctx.Done():
			if err == nil {
				err = ctx.Err()
			}
			return models, err
		case <-time.After(poll):
		}
	}
}

func modelOfProviders(model string, providers []string) bool {
	provider := setup.CanonicalCredentialProvider(providerOfModel(model))
	for _, allowed := range providers {
		if provider != "" && provider == allowed {
			return true
		}
	}
	return false
}

// pickConfirmedModel keeps the wanted model when the gateway offers it, and
// otherwise picks the first offered model of a confirmed provider, the agent's
// own family first (codex/... for Codex). Never another provider's model.
func pickConfirmedModel(route setup.AgentRoute, models, providers []string) string {
	fallback := ""
	for _, model := range models {
		if !modelOfProviders(model, providers) {
			continue
		}
		if route.Problem == "" && model == route.Model {
			return model
		}
		if fallback == "" || (providerOfModel(fallback) != route.Agent && providerOfModel(model) == route.Agent) {
			fallback = model
		}
	}
	return fallback
}

func (s *daemonServices) configureConfirmedAgent(ctx context.Context, epoch uint64, route setup.AgentRoute, providers []string, c *controlplane.Controller) error {
	s.mu.Lock()
	channel, user, runtimeID, current := s.channel, s.user, s.config.RuntimeID, s.epoch
	s.mu.Unlock()
	if epoch != current || channel == nil || runtimeID == "" {
		return &control.Fault{Code: "not_ready", Message: "Cloud computer is not ready"}
	}
	transport := channel.peekAlive()
	if transport == nil || !transport.Supports("enable_agent") {
		return &control.Fault{Code: "not_ready", Message: "Cloud computer is updating"}
	}
	// A model the cloud gateway does not list can only fail. Right after an
	// import, Magpie takes a moment to offer the new sign-in's models; wait
	// for them, then keep the saved model when offered, else take the
	// confirmed provider's first model, so Confirm ends configured (FEN-1265).
	// The resident connection can drop and come back within the wait (a
	// relay reconnect, seen on Jarvis 17:08:32): always use the live one.
	live := func(ctx context.Context) (*terminalstream.Transport, error) {
		if current := channel.peekAlive(); current != nil {
			return current, nil
		}
		return channel.get(ctx)
	}
	if transport.Supports("model_catalog") {
		list := func(ctx context.Context) ([]string, error) {
			current, err := live(ctx)
			if err != nil {
				return nil, err
			}
			raw, err := current.Operate(ctx, cloudops.Operation{Kind: "model_catalog"})
			if err != nil {
				return nil, err
			}
			var models []string
			return models, json.Unmarshal(raw, &models)
		}
		started := time.Now()
		stages := newModelWait(started, providers)
		unavailable := func(ctx context.Context) bool {
			read := c.Additional["magpie.providers"]
			if read == nil {
				return false
			}
			probe, stop := context.WithTimeout(ctx, 2*time.Second)
			defer stop()
			result, err := read(probe, json.RawMessage(`{"method":"GET","path":"/api/providers"}`))
			if err != nil {
				stages.probed(nil)
				return false
			}
			raw, ok := result.(json.RawMessage)
			stages.probed(raw)
			return ok && confirmedProvidersUnavailable(raw, providers, started)
		}
		models, err := waitForConfirmedModels(ctx, stages.reading(list), providers, confirmedModelWait, confirmedModelPoll, unavailable)
		picked := pickConfirmedModel(route, models, providers)
		log.Printf("agent enable: agent=%s stage=model_wait elapsed_ms=%d offered=%d wanted=%q picked=%q error=%v", route.Agent, time.Since(started).Milliseconds(), len(models), route.Model, picked, err)
		if picked == "" {
			status := "model_unavailable"
			if route.Problem != "" && len(models) > 0 {
				status = route.Problem
			}
			s.mergeAndPublishRouteResult(epoch, runtimeID, c, setup.RouteResult{Agent: route.Agent, Status: status})
			// The import itself was confirmed before this wait: say so, and
			// what to do, instead of asking for the same import again.
			fault := &control.Fault{Code: status, Message: "Sign-in imported, but the cloud computer has not listed its models yet. Try again in a minute"}
			stages.record(route.Agent, fault, err, s.nativeSignInSync(route.Agent))
			return fault
		}
		stages.record(route.Agent, nil, nil, s.nativeSignInSync(route.Agent))
		route.Model, route.Problem = picked, ""
	}
	if route.Problem != "" {
		s.mergeAndPublishRouteResult(epoch, runtimeID, c, setup.RouteResult{Agent: route.Agent, Status: route.Problem})
		return &control.Fault{Code: route.Problem, Message: "Choose a model"}
	}
	if err := setup.SaveModelPreference(filepath.Join(s.home, ".config/fennec"), user, route.Agent, route.Model); err != nil {
		return err
	}
	if current, err := live(ctx); err == nil && current.Supports("enable_agent") {
		transport = current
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
