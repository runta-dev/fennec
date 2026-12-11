package cli

import (
	"os"
	"strings"
	"testing"
)

// Keep the alternate inline grant path from bypassing the shared dialog again.
func TestGetStartedUsesOneExplicitCloudConfirmation(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile("../../native/macos/UI/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	panel, providers, checklist := read("panel.js"), read("providers.js"), read("get-started.js")
	if strings.Contains(panel, "appendCloudConsent") || strings.Contains(providers, "appendCloudConsent") || strings.Contains(providers, "cloud-consent-allow") {
		t.Fatal("inline provider grant returned")
	}
	if !strings.Contains(checklist, "toggleAgentRunInCloud?.(agent, {confirm: true})") {
		t.Fatal("checklist bypasses confirmation")
	}
	if strings.Contains(checklist, "toggle-takeover:") {
		t.Fatal("checklist has a direct enable bypass")
	}
	if strings.Contains(panel, "cloud_credentials_needs_permission") || strings.Contains(providers, "cloud-credentials:") || strings.Contains(providers, "appendCloudCredentialSection") {
		t.Fatal("a separate provider permission UI returned")
	}
	if strings.Contains(providers, "syncGatewayModelsFromProviders") {
		t.Fatal("provider view overwrites cloud catalogue")
	}
}
