package cli

import (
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
