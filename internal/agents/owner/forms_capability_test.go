package owner

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestFormToolsDoNotAdvertiseUnavailableSecrets(t *testing.T) {
	for _, tool := range toolList {
		if tool["name"] == "secret_use" {
			t.Fatal("unavailable secret use advertised")
		}
		if tool["name"] != "form" {
			continue
		}
		schema, err := json.Marshal(tool["inputSchema"])
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(schema), `"password"`) || strings.Contains(string(schema), `"use"`) {
			t.Fatal("unavailable password input advertised")
		}
	}
}
