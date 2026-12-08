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

// LocalCommand reports an agent command that must stay local rather than
// opening a cloud session (headless/print modes, stdio servers such as
// `codex app-server`, MCP/ACP servers, login/auth, completion, and management
// subcommands; FEN-773, FEN-1222).
func LocalCommand(agent string, args []string) bool {
	return NonInteractiveArgs(agent, args)
}
