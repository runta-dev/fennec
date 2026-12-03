package owner

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestIntegrationToolCallsConnectedService(t *testing.T) {
	called := false
	tools := Tools{IntegrationCall: func(_ context.Context, service, action string, params map[string]any) (any, error) {
		called = true
		if service != "discord" || action != "read" || params["conversation"] != "Boss" || params["service"] != nil {
			t.Fatalf("call: %s %s %+v", service, action, params)
		}
		return map[string]any{"messages": []map[string]string{{"content": "Hello"}}}, nil
	}}
	result, err := tools.Call("integration", json.RawMessage(`{"service":"discord","action":"read","conversation":"Boss"}`))
	if err != nil || !called || !strings.Contains(result, "Hello") {
		t.Fatalf("result=%s err=%v called=%v", result, err, called)
	}
}

func TestIntegrationToolIsAdvertisedAndRequiresConfiguration(t *testing.T) {
	found := false
	for _, tool := range ownerTools {
		function := tool["function"].(map[string]any)
		if function["name"] == "integration" {
			found = true
		}
	}
	if !found {
		t.Fatal("integration tool is not advertised")
	}
	if _, err := (Tools{}).Call("integration", json.RawMessage(`{"service":"discord","action":"list"}`)); err == nil {
		t.Fatal("expected an unconfigured server error")
	}
}
