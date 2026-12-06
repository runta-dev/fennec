package cli

import (
	"context"
	"encoding/json"
	"math/rand"
	"testing"

	"fennec/internal/account"
	"fennec/internal/byoc/byoctest"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/proptest"
)

// A paired self-hosted computer that is not connected always settles on a
// status: whatever preparation reports, runtime.metrics never says unknown,
// which the Computers tab shows as an endless check.
func TestPropertySelfHostedMetricsNeverStayUnknown(t *testing.T) {
	ctx := context.Background()
	manager := account.New(ctx, &tokenCredentials{}, "http://127.0.0.1:1")
	if _, err := manager.Pair(byoctest.Machine); err != nil {
		t.Fatal(err)
	}
	services := newDaemonServices(t.TempDir(), manager)
	settled := map[any]bool{"unavailable": true, "connecting": true, "setup_failed": true, "offline": true}
	proptest.Run(t, 200, func(t *testing.T, r *rand.Rand) {
		configured := proptest.Pick(r, "", "", "rt-"+proptest.Word(r, 6))
		services.mu.Lock()
		services.config.RuntimeID = configured
		services.mu.Unlock()
		var controller *controlplane.Controller
		reported := controlplane.RuntimeState{
			Stage:       proptest.Pick(r, "", "ready", "preparing", "retrying", "failed", "offline"),
			RuntimeID:   proptest.Pick(r, "", "rt-"+proptest.Word(r, 6)),
			Retrying:    r.Intn(2) == 0,
			Preparation: map[string]string{"status": proptest.Pick(r, "", "billing_restricted", "runtime_preparation_failed")},
		}
		if r.Intn(3) > 0 {
			controller = &controlplane.Controller{Account: manager, Additional: map[string]control.Handler{
				"runtime.status": func(context.Context, json.RawMessage) (any, error) { return reported, nil },
			}}
		}
		runtimeID := configured
		if runtimeID == "" && controller != nil {
			runtimeID = reported.RuntimeID
		}
		value, err := services.runtimeMetrics(ctx, nil, controller)
		if err != nil {
			t.Fatal(err)
		}
		payload := value.(map[string]any)
		if payload["ready"] != false || !settled[payload["status"]] || payload["runtime_id"] != runtimeID {
			t.Fatalf("configured %q, controller %t reporting %+v: got %v, want a settled status for runtime %q", configured, controller != nil, reported, payload, runtimeID)
		}
	})
}
