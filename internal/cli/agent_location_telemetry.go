package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"fennec/internal/account"
	"fennec/internal/cloudtarget"
	"fennec/internal/launcher"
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

func (s *daemonServices) runDailySnapshots(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		snap := s.account.Snapshot()
		if snap.Status == account.StatusAuthorized {
			telemetry.RecordDailySnapshot("signed_in_snapshot", nil)
			s.mu.Lock()
			user := ""
			if s.epoch == snap.Epoch {
				user = s.user
			}
			s.mu.Unlock()
			if location, known := agentLocationSnapshot(s.home, user); known {
				telemetry.RecordDailySnapshot("agent_location_snapshot", telemetry.Fields{"step": location})
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func agentLocationSnapshot(home, user string) (string, bool) {
	chatgptPath := chatgptStatePath(home, user)
	if chatgptPath == "" {
		return "", false
	}
	var takeover cloudtarget.TakeoverPreferences
	var desktop struct {
		Enabled bool `json:"enabled"`
	}
	for path, target := range map[string]any{
		cloudtarget.TakeoverPreferencesPath(home): &takeover,
		chatgptPath: &desktop,
	} {
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || len(data) > 64<<10 || json.Unmarshal(data, target) != nil {
			return "", false
		}
	}
	if desktop.Enabled {
		return "cloud", true
	}
	for _, agent := range takeover.Agents {
		if launcher.Supported[agent] {
			return "cloud", true
		}
	}
	return "local", true
}
