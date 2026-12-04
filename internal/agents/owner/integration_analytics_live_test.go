// The owner agent's integration tool against live Fennec Analytics. It
// lives with the owner agent: only cmd/fennec-terminal may import owner
// from another package (FEN-828).
package owner

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"fennec/internal/integration"
)

func TestIntegrationAnalyticsLive(t *testing.T) {
	if os.Getenv("FENNEC_LIVE_ANALYTICS") != "1" {
		t.Skip("set FENNEC_LIVE_ANALYTICS=1 to run live Fennec Analytics owner tool checks")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("UserHomeDir: %v", err)
	}
	project := os.Getenv("FENNEC_LIVE_ANALYTICS_PROJECT")
	if project == "" {
		project = "fennec-c98514"
	}
	tools := Tools{
		Project: project,
		IntegrationCall: func(ctx context.Context, project, service, action string, params map[string]any) (any, error) {
			return integration.CallForProject(ctx, home, project, service, action, params)
		},
	}
	for _, call := range []string{
		`{"service":"fennec-analytics","action":"status"}`,
		`{"service":"fennec-analytics","action":"users","days":7,"limit":5}`,
		`{"service":"fennec-analytics","action":"events","days":7,"limit":3}`,
		`{"service":"fennec-analytics","action":"sql","sql":"SELECT blob4 AS channel, COUNT(DISTINCT blob7) AS installs, SUM(_sample_interval) AS events FROM fennec_telemetry GROUP BY channel ORDER BY events DESC"}`,
	} {
		out, err := tools.Call("integration", json.RawMessage(call))
		if err != nil {
			t.Fatalf("CALL %s failed: %v", call, err)
		}
		t.Logf("CALL %s\nOUT: %s", call, out)
	}
}
