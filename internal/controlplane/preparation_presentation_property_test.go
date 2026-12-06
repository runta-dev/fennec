package controlplane

import (
	"math/rand"
	"testing"

	"fennec/internal/proptest"
	"fennec/internal/setup"
)

// A failed setup is never presented as an unreachable cloud computer unless
// the connection itself is unreachable, and an unreachable connection is
// always presented as one.
func TestPropertyPreparationFailureIsNotPresentedAsOutage(t *testing.T) {
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		state := RuntimeState{
			Stage:      proptest.Pick(r, "disabled", "offline", "failed", "ready", "preparing", "retrying"),
			Connection: proptest.Pick(r, "", "reachable", "unreachable", "session_unavailable"),
			Retrying:   r.Intn(2) == 0,
			RuntimeID:  proptest.Word(r, 10),
			Error:      proptest.Pick(r, "", "terminal service upload verification failed: EOF", setup.HerdrUpdateRequiredStatus),
		}
		if r.Intn(2) == 0 {
			state.Events = map[string]map[string]string{"runtime_progress": {
				"stage":  proptest.Pick(r, "", "connecting", "installing_agents", "failed"),
				"status": proptest.Pick(r, "", "billing_restricted", "agent_install_failed", setup.HerdrUpdateRequiredStatus),
			}}
		}
		got := runtimePreparation(state)
		outage := got["stage"] == "unreachable" || got["status"] == "cloud_unreachable"
		herdr := state.Stage == "failed" && state.Error == setup.HerdrUpdateRequiredStatus
		if state.Stage == "failed" && outage && state.Connection != "unreachable" {
			t.Fatalf("failed setup %+v presented as outage %v", state, got)
		}
		if state.Connection == "unreachable" && state.Stage != "disabled" && state.Stage != "offline" && !herdr && !outage {
			t.Fatalf("unreachable connection %+v presented as %v", state, got)
		}
	})
}
