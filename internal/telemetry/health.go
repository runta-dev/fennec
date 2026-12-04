package telemetry

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

type Health struct {
	AtMS             int64  `json:"at_ms"`
	Version          string `json:"version"`
	SessionID        string `json:"session_id"`
	Step             string `json:"step"`
	Outcome          string `json:"outcome"`
	Error            string `json:"error,omitempty"`
	InFlight         int    `json:"in_flight"`
	LastCompletionMS int64  `json:"last_completion_ms,omitempty"`
}

func saveHealth(event string, fields Fields) {
	if event != "queue_service" && event != "owner_consumer" {
		return
	}
	global.mu.Lock()
	opts, session := global.opts, global.session
	global.mu.Unlock()
	if !opts.Cloud || opts.Home == "" {
		return
	}
	state := Health{AtMS: time.Now().UnixMilli(), Version: opts.Version, SessionID: session}
	state.Step, _ = fields["step"].(string)
	state.Outcome, _ = fields["outcome"].(string)
	state.Error, _ = fields["error"].(string)
	state.InFlight, _ = fields["in_flight"].(int)
	state.LastCompletionMS, _ = fields["last_completion_ms"].(int64)
	path := filepath.Join(opts.Home, ".local/fennec/telemetry", event+".json")
	if os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return
	}
	raw, _ := json.Marshal(state)
	file, err := os.CreateTemp(filepath.Dir(path), ".health-*")
	if err != nil {
		return
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(raw)
	closeErr := file.Close()
	if writeErr == nil && closeErr == nil {
		_ = os.Rename(file.Name(), path)
	}
}

func CloudStatus(home string) map[string]any {
	prefs := cloudPreferences(home)
	status := map[string]any{"instrumentation": 1, "preferences_received": prefs.Generation != "", "enabled": prefs.Enabled && SettingEnabled(home)}
	for _, event := range []string{"queue_service", "owner_consumer"} {
		var state Health
		raw, err := os.ReadFile(filepath.Join(home, ".local/fennec/telemetry", event+".json"))
		if err == nil && json.Unmarshal(raw, &state) == nil {
			status[event] = state
			status[event+"_stale"] = time.Now().UnixMilli()-state.AtMS > 120000
		}
	}
	return status
}
