package setup

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fennec/internal/commandstream"
	"fmt"
	"golang.org/x/crypto/ssh"
	"log"
	"os/exec"
	"strings"
)

type GatewayModelItem struct {
	ID       string `json:"id"`
	Name     string `json:"name,omitempty"`
	Group    string `json:"group,omitempty"`
	Provider string `json:"provider,omitempty"`
	Account  string `json:"account,omitempty"`
}

func parseGatewayModels(raw []byte) ([]string, error) {
	var response struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if len(raw) > 4<<20 || json.Unmarshal(raw, &response) != nil {
		return nil, fmt.Errorf("invalid model catalog")
	}
	result := []string{}
	for _, entry := range response.Data {
		if entry.ID != "" {
			result = append(result, entry.ID)
		}
	}
	return result, nil
}

func parseGatewayCatalog(raw []byte, logins map[string]string) ([]GatewayModelItem, error) {
	var response struct {
		Data []struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
			MagpieLabel string `json:"magpie_label"`
			OwnedBy     string `json:"owned_by"`
		} `json:"data"`
	}
	if len(raw) > 4<<20 || json.Unmarshal(raw, &response) != nil {
		return nil, fmt.Errorf("invalid model catalog")
	}
	items := make([]GatewayModelItem, 0, len(response.Data))
	for _, entry := range response.Data {
		if entry.ID == "" {
			continue
		}
		prefix, slug, hasSlash := strings.Cut(entry.ID, "/")
		if !hasSlash {
			prefix, slug = "", entry.ID
		}
		name := strings.TrimSpace(entry.DisplayName)
		if name == "" {
			name = slug
		}
		provider := prefix
		if provider == "group" || provider == "auto" || provider == "" {
			if entry.OwnedBy != "" {
				provider = entry.OwnedBy
			} else {
				provider = prefix
			}
		}
		group := strings.ToUpper(prefix)
		if prefix == "group" || prefix == "auto" || strings.HasSuffix(entry.MagpieLabel, "· routing group") {
			group = "ROUTING"
			provider = "magpie"
		} else if idx := strings.LastIndex(entry.MagpieLabel, " · "); idx >= 0 {
			lbl := strings.TrimSpace(entry.MagpieLabel[idx+len(" · "):])
			if lbl != "" {
				group = strings.ToUpper(lbl)
			}
		}
		acct := ""
		if logins != nil && prefix != "group" && prefix != "auto" {
			acct = logins[prefix]
			if acct == "" && entry.OwnedBy != "" {
				acct = logins[entry.OwnedBy]
			}
		}
		items = append(items, GatewayModelItem{
			ID:       entry.ID,
			Name:     name,
			Group:    group,
			Provider: provider,
			Account:  acct,
		})
	}
	return items, nil
}

type RouteResult struct {
	Agent     string          `json:"agent"`
	Model     string          `json:"model,omitempty"`
	Status    string          `json:"status"`
	Reasoning *AgentReasoning `json:"reasoning,omitempty"`
}

// ReconcileRoutes repairs routes individually and verifies their readback.
// Unknown local defaults remain explicit blockers, never invented fallbacks.
func ReconcileRoutes(ctx context.Context, client *ssh.Client, routes []AgentRoute) ([]RouteResult, error) {
	if len(routes) == 0 {
		return []RouteResult{}, nil
	}
	if err := ValidateDesiredRoutes(routes); err != nil {
		return nil, err
	}
	blocked := make([]RouteResult, 0, len(routes))
	for _, route := range routes {
		if route.Problem != "" {
			blocked = append(blocked, RouteResult{Agent: route.Agent, Model: route.Model, Status: route.Problem})
		}
	}
	if len(blocked) == len(routes) {
		return blocked, nil
	}
	data, _ := json.Marshal(routes)
	payload := base64.StdEncoding.EncodeToString(data)
	if len(payload) > 65536 {
		return nil, fmt.Errorf("oversized route request")
	}
	session, err := commandstream.NewSession(ctx, client)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	stop := context.AfterFunc(ctx, func() { session.Close() })
	defer stop()
	data, err = session.Output(`"$HOME/.local/fennec/bin/fennec-terminal" reconcile-routes ` + payload)
	if err != nil {
		return nil, fmt.Errorf("route reconciliation not confirmed")
	}
	return DecodeRouteResults(data, routes)
}

func DecodeRouteResults(data []byte, routes []AgentRoute) ([]RouteResult, error) {
	var results []RouteResult
	if len(data) > 1<<20 || json.Unmarshal(data, &results) != nil || len(results) != len(routes) {
		return nil, fmt.Errorf("invalid route reconciliation result")
	}
	for i, result := range results {
		if result.Agent != routes[i].Agent || result.Model != routes[i].Model {
			return nil, fmt.Errorf("route result identity mismatch")
		}
		if result.Status == "configured" && routes[i].Reasoning != nil {
			wanted, _ := json.Marshal(routes[i].Reasoning)
			actual, _ := json.Marshal(result.Reasoning)
			if string(wanted) != string(actual) {
				return nil, fmt.Errorf("reasoning synchronization not confirmed")
			}
		}
		if routes[i].Problem != "" {
			if result.Status != routes[i].Problem {
				return nil, fmt.Errorf("route blocker was not preserved")
			}
		} else if result.Status != "configured" && result.Status != "configuration_failed" && result.Status != "verification_failed" && result.Status != "model_unavailable" {
			return nil, fmt.Errorf("invalid route result status")
		}
	}
	return results, nil
}

func ValidateDesiredRoutes(routes []AgentRoute) error {
	if len(routes) > 64 {
		return fmt.Errorf("too many routes")
	}
	for _, route := range routes {
		if err := validateAgentReasoning(route.Agent, route.Reasoning); err != nil {
			return err
		}
		if route.Problem != "" {
			continue
		}
		provider, model, ok := strings.Cut(route.Model, "/")
		if !ok || len(route.Model) > 512 {
			return fmt.Errorf("invalid desired route")
		}
		if _, err := gatewayRouteScript(GatewayRoute{Provider: provider, Model: model, Agents: []string{route.Agent}}, true); err != nil {
			return err
		}
	}
	return nil
}

func ReconcileLocalRoutes(ctx context.Context, home string, routes []AgentRoute) ([]RouteResult, error) {
	if err := ValidateDesiredRoutes(routes); err != nil {
		return nil, err
	}
	readFn := func(ctx context.Context, agent string) ([]byte, error) {
		return readModelWithLock(ctx, home, agent)
	}
	writeShell := func(ctx context.Context, script string) error {
		command := exec.CommandContext(ctx, "/bin/sh", "-s")
		command.Stdin = strings.NewReader(script)
		stderr := &boundedBuffer{limit: 4096}
		command.Stderr = stderr
		if err := command.Run(); err != nil {
			return remoteStepFailure("model configuration command failed", err, stderr.Bytes())
		}
		return nil
	}
	results := make([]RouteResult, 0, len(routes))
	for _, route := range routes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if route.Problem != "" {
			results = append(results, RouteResult{Agent: route.Agent, Model: route.Model, Status: route.Problem})
			continue
		}
		if route.Agent == "codex" {
			status := "configured"
			if err := configureCloudCodexRoute(ctx, home, route.Model); err != nil {
				status = "configuration_failed"
				if errors.Is(err, ErrGatewayModelUnavailable) {
					status = "model_unavailable"
				}
				log.Printf("model configuration: agent=codex stage=gateway status=%s error=%v", status, err)
			}
			results = append(results, RouteResult{Agent: route.Agent, Model: route.Model, Status: status})
			continue
		}
		current, readErr := readFn(ctx, route.Agent)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if errors.Is(readErr, context.Canceled) || errors.Is(readErr, context.DeadlineExceeded) {
			return nil, readErr
		}
		if actual, parseErr := ParseAgentModel(string(current)); readErr == nil && parseErr == nil && configuredModelMatches(route.Agent, actual, route.Model) {
			results = append(results, RouteResult{Agent: route.Agent, Model: route.Model, Status: "configured"})
			continue
		}
		// Missing credentials/catalogue entries are actionable, not a generic
		// CLI configuration failure. This reads metadata without inference.
		if models, err := LocalGatewayModels(ctx); err == nil {
			available := false
			for _, model := range models {
				available = available || model == route.Model
			}
			if !available {
				results = append(results, RouteResult{Agent: route.Agent, Model: route.Model, Status: "model_unavailable"})
				continue
			}
		}
		if handled, fastErr := writeConfiguredMagpieModel(ctx, home, route.Agent, route.Model); handled {
			if fastErr != nil {
				status := "configuration_failed"
				if errors.Is(fastErr, ErrGatewayModelUnavailable) {
					status = "model_unavailable"
				}
				log.Printf("model configuration: agent=%s stage=write status=%s error=%v", route.Agent, status, fastErr)
				results = append(results, RouteResult{Agent: route.Agent, Model: route.Model, Status: status})
				continue
			}
			output, verifyErr := readFn(ctx, route.Agent)
			actual, parseErr := ParseAgentModel(string(output))
			st := "configured"
			if verifyErr != nil || parseErr != nil || !configuredModelMatches(route.Agent, actual, route.Model) {
				st = "verification_failed"
				log.Printf("model configuration: agent=%s stage=readback error=%v parse=%v matches=%t", route.Agent, verifyErr, parseErr, configuredModelMatches(route.Agent, actual, route.Model))
			}
			results = append(results, RouteResult{Agent: route.Agent, Model: route.Model, Status: st})
			continue
		}
		single, err := reconcileRoutesWith(ctx, []AgentRoute{route}, writeShell, readFn)
		if err != nil {
			return nil, err
		}
		results = append(results, single...)
	}
	// Even an unchanged model must reconcile reasoning defaults. Model-only
	// operations carry no reasoning payload and preserve the current defaults.
	for i, route := range routes {
		if results[i].Status == "configured" {
			if err := applyRouteReasoning(ctx, home, route); err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				log.Printf("model configuration: agent=%s stage=reasoning error=%v", route.Agent, err)
				results[i].Status = "configuration_failed"
			} else {
				results[i].Reasoning = route.Reasoning
			}
		}
	}
	return results, nil
}

func reconcileRoutesWith(ctx context.Context, routes []AgentRoute, write func(context.Context, string) error, read func(context.Context, string) ([]byte, error)) ([]RouteResult, error) {
	if err := ValidateDesiredRoutes(routes); err != nil {
		return nil, err
	}
	results := make([]RouteResult, 0, len(routes))
	for _, route := range routes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		result := RouteResult{Agent: route.Agent, Model: route.Model, Status: route.Problem}
		if result.Status != "" {
			results = append(results, result)
			continue
		}
		// A successful readback already proves an unchanged route. Avoid the
		// write subprocess (which would repeat this same check) and second read.
		current, readErr := read(ctx, route.Agent)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if errors.Is(readErr, context.Canceled) || errors.Is(readErr, context.DeadlineExceeded) {
			return nil, readErr
		}
		if actual, parseErr := ParseAgentModel(string(current)); readErr == nil && parseErr == nil && configuredModelMatches(route.Agent, actual, route.Model) {
			result.Status = "configured"
			results = append(results, result)
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		provider, model, ok := strings.Cut(route.Model, "/")
		if !ok {
			return nil, fmt.Errorf("invalid desired route")
		}
		script, err := gatewayRouteScript(GatewayRoute{Provider: provider, Model: model, Agents: []string{route.Agent}}, true)
		if err != nil {
			return nil, err
		}
		if err = write(ctx, magpieWriteLock+script); err != nil {
			log.Printf("model configuration: agent=%s stage=cli-write error=%v", route.Agent, err)
			result.Status = "configuration_failed"
			results = append(results, result)
			continue
		}
		output, err := read(ctx, route.Agent)
		actual, parseErr := ParseAgentModel(string(output))
		if err != nil || parseErr != nil || !configuredModelMatches(route.Agent, actual, route.Model) {
			log.Printf("model configuration: agent=%s stage=cli-readback error=%v parse=%v matches=%t", route.Agent, err, parseErr, configuredModelMatches(route.Agent, actual, route.Model))
			result.Status = "verification_failed"
		} else {
			result.Status = "configured"
		}
		results = append(results, result)
	}
	return results, nil
}

// Shared provider/config mutations serialize across daemon processes as well.
// Inference probes deliberately run outside this lock.
const magpieWriteLock = `set -eu
umask 077
mkdir -p "$HOME/.local/fennec/install-locks"
exec 8>"$HOME/.local/fennec/install-locks/magpie-config.lock"
flock -w 60 8
`
