package cli

import (
	"context"
	"fmt"

	"fennec/internal/board"
	"fennec/internal/setup"
)

// pickSessionRunLocation chooses where one session create should run.
// override (--cloud/--local) always wins. When local is not ready but cloud
// is, the session goes to cloud without rewriting shared routing. When neither
// side can run the agent, it fails fast with a clear message.
func pickSessionRunLocation(override string, localReady, cloudReady bool) (string, error) {
	switch override {
	case "local", "cloud":
		return override, nil
	case "":
	default:
		return "", fmt.Errorf("run location must be local or cloud")
	}
	if localReady {
		return "", nil
	}
	if cloudReady {
		return "cloud", nil
	}
	return "", fmt.Errorf("the agent is not available here. Sign in from the Fennec app or run fen agent login, or create the session on a machine where it is installed")
}

type sessionAgentReadiness struct {
	SignedIn  bool
	Installed bool
}

func resolveSessionCreateLocation(ctx context.Context, call sessionCaller, agent string) (string, error) {
	if agent == "" || !board.Agents[agent] {
		return "", nil
	}
	local, localOK := probeSessionAgent(ctx, call, agent, "local")
	cloud, cloudOK := probeSessionAgent(ctx, call, agent, "cloud")
	if !localOK && !cloudOK {
		// Keep shared board routing when readiness cannot be probed.
		return "", nil
	}
	localReady := localOK && local.Installed && local.SignedIn
	cloudReady := cloudOK && cloud.SignedIn
	return pickSessionRunLocation("", localReady, cloudReady)
}

func probeSessionAgent(ctx context.Context, call sessionCaller, agent, location string) (sessionAgentReadiness, bool) {
	var view setup.NativeAccountView
	if err := call(ctx, "agent.account.get", map[string]any{"agent": agent, "location": location}, &view); err != nil {
		return sessionAgentReadiness{}, false
	}
	ready := sessionAgentReadiness{SignedIn: view.Status == "signed_in"}
	if location == "local" {
		var listing []struct {
			ID        string `json:"id"`
			Installed bool   `json:"installed"`
		}
		if err := call(ctx, "agents.list", nil, &listing); err != nil {
			// Account is known; treat missing install evidence as not installed.
			return ready, true
		}
		for _, item := range listing {
			if item.ID == agent {
				ready.Installed = item.Installed
				break
			}
		}
	} else {
		ready.Installed = true
	}
	return ready, true
}
