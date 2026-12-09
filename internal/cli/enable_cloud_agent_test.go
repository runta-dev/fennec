package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fennec/internal/setup"
	"testing"
	"time"
)

func TestConfirmedCodexUsesNativeChoiceNotUnrelatedGateway(t *testing.T) {
	home := t.TempDir()
	source := setup.ModelAccountsRequest{Files: map[string]string{"codex/config.toml": base64.StdEncoding.EncodeToString([]byte("model='gpt-6-astra'"))}}
	route, err := confirmedAgentRoute(home, "owner", "codex", []string{"openai"}, source)
	if err != nil || route.Model != "codex/gpt-6-astra" || route.Problem != "" {
		t.Fatal(route, err)
	}
	if err := setup.SaveModelPreference(credentialConsentDir(home), "owner", "codex", "codex/gpt-6.2-astra"); err != nil {
		t.Fatal(err)
	}
	route, err = confirmedAgentRoute(home, "owner", "codex", []string{"openai"}, source)
	if err != nil || route.Model != "codex/gpt-6.2-astra" {
		t.Fatal(route, err)
	}
	if err := setup.SaveModelPreference(credentialConsentDir(home), "owner", "codex", "kimi-code/k3"); err != nil {
		t.Fatal(err)
	}
	route, err = confirmedAgentRoute(home, "owner", "codex", []string{"openai"}, source)
	if err != nil || route.Problem != "model_selection_required" || route.Model != "" {
		t.Fatal("foreign provider was silently selected", route, err)
	}
}

func TestPreparationDoesNotRevokeDirectAgentConfiguration(t *testing.T) {
	start := time.Now()
	s := &daemonServices{directRoutes: map[string]directRouteUpdate{"codex": {Epoch: 2, Runtime: "owned", At: start.Add(time.Millisecond), Result: setup.RouteResult{Agent: "codex", Model: "codex/gpt-test", Status: "configured"}}}}
	event := map[string]json.RawMessage{"type": json.RawMessage(`"route_results"`), "runtime_id": json.RawMessage(`"owned"`), "results": json.RawMessage(`"[{\"agent\":\"claude\",\"status\":\"installation_failed\"},{\"agent\":\"codex\",\"status\":\"consent_required\"}]"`)}
	s.preserveDirectRoutes(2, start, event)
	var routes []setup.RouteResult
	if err := json.Unmarshal([]byte(decodeText(event, "results")), &routes); err != nil {
		t.Fatal(err)
	}
	if len(routes) != 2 || routes[0].Status != "installation_failed" || routes[1].Status != "configured" {
		t.Fatal(routes)
	}
	event["runtime_id"] = json.RawMessage(`"different"`)
	before := string(event["results"])
	s.preserveDirectRoutes(3, start, event)
	if string(event["results"]) != before {
		t.Fatal("old account changed new result")
	}
}

// FEN-1265: right after an import the cloud gateway lists nothing for a
// moment; Confirm waits for the sign-in's models instead of failing.
func TestConfirmWaitsForImportedModelsAndPicksProviderDefault(t *testing.T) {
	calls := 0
	list := func(context.Context) ([]string, error) {
		calls++
		if calls < 3 {
			return []string{}, nil
		}
		return []string{"kimi-code/k3", "codex/gpt-6.2-sol", "codex/gpt-6.2-astra"}, nil
	}
	models, err := waitForConfirmedModels(context.Background(), list, []string{"openai"}, time.Second, time.Millisecond)
	if err != nil || calls != 3 || len(models) != 3 {
		t.Fatal(models, calls, err)
	}
	wanted := setup.AgentRoute{Agent: "codex", Model: "codex/gpt-6.2-astra"}
	if got := pickConfirmedModel(wanted, models, []string{"openai"}); got != "codex/gpt-6.2-astra" {
		t.Fatal("saved model not kept", got)
	}
	gone := setup.AgentRoute{Agent: "codex", Model: "codex/gpt-5-retired"}
	if got := pickConfirmedModel(gone, models, []string{"openai"}); got != "codex/gpt-6.2-sol" {
		t.Fatal("provider default not picked", got)
	}
	none := setup.AgentRoute{Agent: "codex", Problem: "model_selection_required"}
	if got := pickConfirmedModel(none, models, []string{"openai"}); got != "codex/gpt-6.2-sol" {
		t.Fatal("provider default not picked for an unset model", got)
	}
	if got := pickConfirmedModel(none, []string{"kimi-code/k3"}, []string{"openai"}); got != "" {
		t.Fatal("another provider's model was picked", got)
	}
}

func TestConfirmModelWaitIsBounded(t *testing.T) {
	started := time.Now()
	models, err := waitForConfirmedModels(context.Background(), func(context.Context) ([]string, error) { return []string{"kimi-code/k3"}, nil }, []string{"openai"}, 50*time.Millisecond, 5*time.Millisecond)
	if err == nil || len(models) != 1 || time.Since(started) > time.Second {
		t.Fatal(models, err, time.Since(started))
	}
}
