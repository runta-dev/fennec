package runta

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

func TestRequestRoutesAreSchemaValues(t *testing.T) {
	raw, err := os.ReadFile("../../website/deploy/telemetry-schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Enums map[string][]string `json:"enums"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	for stage, route := range requestRoutes {
		if !slices.Contains(schema.Enums["route"], route) {
			t.Errorf("%s: route %q is not in telemetry-schema.json", stage, route)
		}
	}
}
