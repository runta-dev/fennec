package cli

import (
	"encoding/json"
	"time"

	"fennec/internal/telemetry"
)

// recordAgentLocation records operation_finished op=agent_location for one
// takeover.set (FEN-1115): an agent's run location switched to the cloud
// computer (step cloud) or back to this Mac (step local), from the menu bar
// panel or `fen takeover`. It is the funnel step between signing in and
// cloud agent sessions. The agent's name is not sent; a request without an
// explicit location is not a switch and records nothing.
func recordAgentLocation(raw json.RawMessage, started time.Time, err error) {
	var request struct {
		Enabled *bool `json:"enabled"`
	}
	if json.Unmarshal(raw, &request) != nil || request.Enabled == nil {
		return
	}
	step := "local"
	if *request.Enabled {
		step = "cloud"
	}
	telemetry.Operation("agent_location", started, err, telemetry.Fields{"step": step})
}
