package threadscheduler

import (
	"context"
	"fmt"
	"os/exec"

	"fennec/internal/setup"
)

// AgentReadyAt reports whether agent can start at location for home.
// Tests may replace it.
var AgentReadyAt = defaultAgentReadyAt

type agentReadiness struct {
	SignedIn  bool
	Installed bool
	Ready     bool
}

func defaultAgentReadyAt(home, agentID, location string) agentReadiness {
	switch location {
	case "cloud":
		state := setup.CloudAgents(home)[agentID]
		return agentReadiness{
			SignedIn:  state.Account == "signed_in",
			Installed: true,
			Ready:     state.Ready,
		}
	case "local":
		_, lookErr := exec.LookPath(agentID)
		installed := lookErr == nil
		source, err := setup.GatherNativeAccounts(context.Background(), home, []string{agentID})
		view := setup.NativeAccountFromFiles(agentID, nil)
		if err == nil {
			view = setup.NativeAccountFromFiles(agentID, source.Files)
		} else if source.NativeProblems[agentID] == "credentials_unavailable" {
			view.Status = "unavailable"
		}
		signedIn := view.Status == "signed_in"
		return agentReadiness{
			SignedIn:  signedIn,
			Installed: installed,
			Ready:     installed && signedIn,
		}
	default:
		return agentReadiness{Ready: true}
	}
}

// AgentNotSignedInFailure is shown when the agent has no account at the run
// location. It points at fen agent login without naming credentials.
func AgentNotSignedInFailure(agentID, location string) string {
	return fmt.Sprintf("%s is not signed in on %s. Sign in from the Fennec app or `fen agent login %s`.", agentDisplayName(agentID), locationLabel(location), agentID)
}

// AgentNotInstalledFailure is shown when the agent CLI is missing at the run
// location.
func AgentNotInstalledFailure(agentID, location string) string {
	return fmt.Sprintf("%s is not installed on %s. Sign in from the Fennec app or `fen agent login %s`.", agentDisplayName(agentID), locationLabel(location), agentID)
}

func locationLabel(location string) string {
	switch location {
	case "local":
		return "this Mac"
	case "cloud":
		return "cloud"
	default:
		return location
	}
}

func agentDisplayName(agentID string) string {
	if name := map[string]string{
		"claude": "Claude Code", "codex": "Codex CLI", "pi": "Pi", "opencode": "OpenCode",
		"zcode": "ZCode", "kimi": "Kimi Code", "cursor": "Cursor CLI", "grok": "Grok Build", "agy": "Antigravity CLI", "inkwell": "inkwell",
	}[agentID]; name != "" {
		return name
	}
	return agentID
}

func readinessFailure(home, agentID, location string) string {
	if location != "local" && location != "cloud" {
		return ""
	}
	ready := AgentReadyAt(home, agentID, location)
	if ready.Ready {
		return ""
	}
	if !ready.Installed {
		return AgentNotInstalledFailure(agentID, location)
	}
	return AgentNotSignedInFailure(agentID, location)
}
