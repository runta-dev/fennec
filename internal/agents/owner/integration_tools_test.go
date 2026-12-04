package owner

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"fennec/internal/integrationcatalog"
)

func TestIntegrationToolCallsConnectedService(t *testing.T) {
	called := false
	tools := Tools{Project: "demo-123", IntegrationCall: func(_ context.Context, project, service, action string, params map[string]any) (any, error) {
		called = true
		if project != "demo-123" || service != "discord" || action != "read" || params["conversation"] != "Boss" || params["service"] != nil {
			t.Fatalf("call: %s %s %s %+v", project, service, action, params)
		}
		return map[string]any{"messages": []map[string]string{{"content": "Hello"}}}, nil
	}}
	result, err := tools.Call("integration", json.RawMessage(`{"service":"discord","action":"read","conversation":"Boss"}`))
	if err != nil || !called || !strings.Contains(result, "Hello") {
		t.Fatalf("result=%s err=%v called=%v", result, err, called)
	}
}

func TestIntegrationToolIsAdvertisedAndExcludesAdminLocalServices(t *testing.T) {
	var fn map[string]any
	for _, tool := range ownerTools {
		f := tool["function"].(map[string]any)
		if f["name"] == "integration" {
			fn = f
		}
	}
	if fn == nil {
		t.Fatal("integration tool is not advertised")
	}
	params := fn["parameters"].(map[string]any)
	props := params["properties"].(map[string]any)
	services := props["service"].(map[string]any)["enum"].([]string)
	if slices.Contains(services, "fennec-analytics") {
		t.Fatalf("default ownerTools must not expose fennec-analytics: %v", services)
	}
	if _, hasSQL := props["sql"]; hasSQL {
		t.Fatal("default ownerTools must not expose analytics sql property")
	}
	if _, err := (Tools{}).Call("integration", json.RawMessage(`{"service":"discord","action":"list"}`)); err == nil {
		t.Fatal("expected an unconfigured server error")
	}
}

func TestOwnerToolsForAddsProjectLocalIntegrationsOnlyForThatProject(t *testing.T) {
	scoped := ownerToolsFor([]integrationcatalog.LocalIntegration{{
		Service:     "project-metrics",
		Command:     "/usr/local/bin/project-metrics",
		Actions:     []string{"status", "query"},
		Description: "Project Metrics: action=query runs scoped metrics.",
		Properties:  map[string]map[string]any{"metric": {"type": "string"}},
	}})
	var scopedFn map[string]any
	for _, tool := range scoped {
		f := tool["function"].(map[string]any)
		if f["name"] == "integration" {
			scopedFn = f
		}
	}
	if scopedFn == nil {
		t.Fatal("integration tool missing in scoped tools")
	}
	props := scopedFn["parameters"].(map[string]any)["properties"].(map[string]any)
	services := props["service"].(map[string]any)["enum"].([]string)
	if !slices.Contains(services, "project-metrics") {
		t.Fatalf("expected project-metrics in scoped services: %v", services)
	}
	if _, ok := props["metric"]; !ok {
		t.Fatal("expected metric property in scoped tools")
	}
	// Global ownerTools must remain untouched for other projects.
	globalProps := integrationTool["inputSchema"].(map[string]any)["properties"].(map[string]any)
	if _, ok := globalProps["metric"]; ok {
		t.Fatal("ownerToolsFor mutated global integrationTool")
	}
}
