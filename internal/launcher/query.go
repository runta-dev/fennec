package launcher

// LocalQuery is deliberately exact: a prompt or option value containing --help
// is not a query. These invocations cannot start an agent loop.
func LocalQuery(args []string) bool {
	if len(args) != 1 {
		return false
	}
	switch args[0] {
	case "--version", "--help", "-h":
		return true
	}
	return false
}

// LocalCommand reports an agent command that serves this Mac and only makes
// sense here. `codex app-server …` is the backend of Codex's desktop apps:
// its managed daemon runs `codex app-server daemon restart` every few
// minutes while the Mac's server is down. Sent to the cloud computer, each
// call restarted the cloud's app-server and showed up as a sub-second
// session, and the Mac's server never came back, so it repeated (FEN-773).
func LocalCommand(agent string, args []string) bool {
	return agent == "codex" && len(args) > 0 && args[0] == "app-server"
}
