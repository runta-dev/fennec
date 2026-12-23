package agentcmd

// CodexNonInteractiveCommand keeps the local launcher and cloud runtime in
// agreement about commands that should never start an interactive TUI.
func CodexNonInteractiveCommand(sub string) bool {
	switch sub {
	case "help", "app-server", "exec", "e", "exec-server", "mcp", "mcp-server", "proto",
		"login", "logout", "completion", "review", "update", "doctor", "sandbox",
		"debug", "apply", "a", "plugin", "remote-control", "queue", "archive",
		"unarchive", "delete", "migrate-rollouts", "migrate-nfs-db", "cloud", "features":
		return true
	}
	return false
}
