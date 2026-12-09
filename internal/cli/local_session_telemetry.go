package cli

import (
	"context"
	"os"
	"time"

	"fennec/internal/control"
	"fennec/internal/launcher"
	"fennec/internal/telemetry"
)

func init() { launcher.BeforeLocalExec = recordLocalSession }

// The launcher is replaced by exec, so hand the event to the existing daemon.
// Never start a daemon or let analytics block local execution on a network call.
func recordLocalSession(agent string, args []string) {
	home, err := os.UserHomeDir()
	if err != nil || !telemetry.SettingEnabled(home) || !launcher.Supported[agent] || launcher.ShouldPassthrough(agent, args) || launcher.NonInteractiveArgs(agent, args) || launcher.LocalQuery(args) || launcher.LocalCommand(agent, args) || launcher.RunLocally() {
		return
	}
	socket, err := controlSocket()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	client := control.Client{Socket: socket}
	_ = client.Call(ctx, "telemetry.record", map[string]any{"client": "menubar", "event": "agent_session_created", "fields": telemetry.Fields{"agent": agent, "location": "local", "step": "interactive"}}, nil)
}
