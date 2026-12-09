package cli

import "fennec/internal/localssh"

// The bundled fen executable is the public client by default. Implementation
// entrypoints remain private modes used by launchd, shims and build tooling.
func PublicInvocation(arguments []string) bool {
	if len(arguments) == 0 {
		return true
	}
	switch arguments[0] {
	case "update-relaunch-worker", "uninstall-worker", "transport-worker", "app-restart", "app-restart-worker", "transfer-ssh", "hc", "prepare-session-update", localssh.GitCredentialRelayCommand:
		return false
	case "fen", "ssh-dial", "ssh-proxy", "control-daemon", "describe-control", "run-agent", "dispatch-agent", "dispatch-entry", "dispatch-stable", "cleanup-after-removal", "install-entry", "restore-entry", "install-shims", "shell-init", "cloud-agent", "launch-project", "sync-project", "project-manifest", "attach-session", "local-agent", "read-session", "send-session", "stop-session", "list-sessions", "launch-session", "link-runtime", "select-model", "agent-versions", "prepare-runtime", "connector", "serve", "sync", "reconnect":
		return false
	default:
		return true
	}
}
