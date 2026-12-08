package launcher

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/term"
)

// PassthroughEnv disables Fennec interception unconditionally when set to any
// truthy value (non-empty and not "0" or "false").
const PassthroughEnv = "FENNEC_PASSTHROUGH"

// PassthroughEnabled reports whether FENNEC_PASSTHROUGH is active.
func PassthroughEnabled() bool {
	return passthroughEnvValue(os.Getenv(PassthroughEnv))
}

func passthroughEnvValue(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "0", "false":
		return false
	default:
		return true
	}
}

// ShouldPassthrough reports whether this agent invocation must bypass Fennec
// and exec the real executable directly with untouched stdio, argv, env, and
// exit status. Fennec only takes over interactive terminal sessions started by
// the user from an interactive shell; non-interactive callers (IDEs, ADEs,
// scripts, SDKs) and non-interactive CLI subcommands/flags always pass through.
func ShouldPassthrough(agent string, args []string) bool {
	return shouldPassthrough(agent, args, passthroughContext{
		passthroughEnv: PassthroughEnabled(),
		stdinTTY:       term.IsTerminal(int(os.Stdin.Fd())),
		stdoutTTY:      term.IsTerminal(int(os.Stdout.Fd())),
		parentShell:    callerIsInteractiveShell(),
	})
}

type passthroughContext struct {
	passthroughEnv bool
	stdinTTY       bool
	stdoutTTY      bool
	parentShell    bool
}

func shouldPassthrough(agent string, args []string, ctx passthroughContext) bool {
	if ctx.passthroughEnv {
		return true
	}
	if !ctx.stdinTTY || !ctx.stdoutTTY {
		return true
	}
	if NonInteractiveArgs(agent, args) {
		return true
	}
	if !ctx.parentShell {
		return true
	}
	return false
}

// ExecPassthrough replaces this process with the real agent executable,
// preserving argv, stdin, stdout, stderr, environment, and exit status.
func ExecPassthrough(agent string, args []string, shimDir string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	resolved, err := ResolveOriginalFallback(CallerExecLocal, agent, userHome(), shimDir, self)
	if err != nil {
		if Supported[agent] {
			return notInstalled(agent)
		}
		return err
	}
	return syscall.Exec(resolved.Original, append([]string{resolved.Original}, args...), resolved.Env(os.Environ()))
}

// NonInteractiveArgs reports whether args invoke agent in a non-interactive
// mode (headless/print mode, stdio server, MCP/ACP, login/auth, completion,
// doctor, update, management subcommands, etc.). Parsing stops at "--" so
// literal prompts are never mistaken for flags or subcommands.
func NonInteractiveArgs(agent string, args []string) bool {
	if len(args) == 0 {
		return false
	}
	firstPositional := ""
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if nonInteractiveFlag(agent, args, i) {
			return true
		}
		if strings.HasPrefix(arg, "-") {
			// Skip option values so a value is not mistaken for a subcommand
			// (e.g. `codex -c model=o3 app-server` still finds `app-server`).
			if !strings.Contains(arg, "=") && agentValueFlag(agent, arg) && i+1 < len(args) {
				i++
			}
			continue
		}
		if firstPositional == "" {
			firstPositional = arg
			break
		}
	}
	if firstPositional == "" {
		return false
	}
	return nonInteractiveSubcommand(agent, firstPositional)
}

func nonInteractiveFlag(agent string, args []string, i int) bool {
	arg := args[i]
	switch agent {
	case "claude":
		switch arg {
		case "-p", "--print", "--bg", "--background":
			return true
		case "--output-format", "--input-format", "--sdk-url":
			return true
		}
		if strings.HasPrefix(arg, "--output-format=") || strings.HasPrefix(arg, "--input-format=") || strings.HasPrefix(arg, "--sdk-url=") {
			return true
		}
	case "pi":
		if arg == "-p" || arg == "--print" {
			return true
		}
		if arg == "--mode" && i+1 < len(args) {
			mode := args[i+1]
			return mode == "json" || mode == "rpc"
		}
		if strings.HasPrefix(arg, "--mode=") {
			mode := strings.TrimPrefix(arg, "--mode=")
			return mode == "json" || mode == "rpc"
		}
	case "kimi":
		switch arg {
		case "-p", "--prompt", "--output-format":
			return true
		}
		if strings.HasPrefix(arg, "--prompt=") || strings.HasPrefix(arg, "--output-format=") {
			return true
		}
	case "zcode":
		switch arg {
		case "-p", "--prompt", "--json", "--target":
			return true
		}
		if strings.HasPrefix(arg, "--prompt=") || strings.HasPrefix(arg, "--target=") {
			return true
		}
	case "cursor":
		switch arg {
		case "-p", "--print", "--output-format", "--stream-partial-output", "--list-models":
			return true
		}
		if strings.HasPrefix(arg, "--output-format=") {
			return true
		}
	case "grok":
		switch arg {
		case "-p", "--print", "--output-format", "--json-schema", "--include-partial-messages":
			return true
		}
		if strings.HasPrefix(arg, "--output-format=") || strings.HasPrefix(arg, "--json-schema=") {
			return true
		}
	case "opencode":
		if arg == "--completions" || strings.HasPrefix(arg, "--completions=") {
			return true
		}
	case "agy":
		switch arg {
		case "-p", "--print", "--prompt", "--output-format", "--input-format", "--json-schema", "--print-timeout":
			return true
		}
		if strings.HasPrefix(arg, "--prompt=") || strings.HasPrefix(arg, "--output-format=") || strings.HasPrefix(arg, "--input-format=") || strings.HasPrefix(arg, "--json-schema=") || strings.HasPrefix(arg, "--print-timeout=") {
			return true
		}
	}
	return false
}

func nonInteractiveSubcommand(agent, sub string) bool {
	if sub == "help" {
		return true
	}
	switch agent {
	case "codex":
		switch sub {
		case "app-server", "exec", "e", "exec-server", "mcp", "mcp-server", "proto",
			"login", "logout", "completion", "review", "update", "doctor", "sandbox",
			"debug", "apply", "a", "plugin", "remote-control", "queue", "archive",
			"unarchive", "delete", "migrate-rollouts", "migrate-nfs-db", "cloud", "features":
			return true
		}
	case "claude":
		switch sub {
		case "mcp", "auth", "doctor", "gateway", "import", "install", "logs",
			"plugin", "plugins", "purge", "respawn", "rm", "setup-token",
			"stop", "kill", "ultrareview", "update", "upgrade", "auto-mode", "agents":
			return true
		}
	case "opencode":
		switch sub {
		case "acp", "api", "auth", "debug", "machine", "mcp", "models", "pair",
			"plugin", "reload", "run", "serve", "service", "session", "stats",
			"uninstall", "update", "upgrade":
			return true
		}
	case "pi":
		switch sub {
		case "install", "remove", "uninstall", "update", "list", "auth", "mcp":
			return true
		}
	case "kimi":
		switch sub {
		case "acp", "app", "doctor", "export", "import-sessions", "install-desktop",
			"login", "migrate", "provider", "rc", "remote", "session", "update",
			"upgrade", "vis", "web":
			return true
		}
	case "zcode":
		switch sub {
		case "app-server", "commands", "doctor", "login", "logout", "plugin",
			"plugins", "skills", "version":
			return true
		}
	case "cursor":
		switch sub {
		case "about", "bedrock", "create-chat", "install-shell-integration",
			"login", "logout", "mcp", "models", "persist", "plugin", "status",
			"team", "uninstall-shell-integration", "update", "whoami", "worker":
			return true
		}
	case "grok":
		switch sub {
		case "agent", "clone", "completions", "doctor", "du", "disk-usage",
			"export", "inspect", "leader", "login", "logout", "mcp", "memory",
			"models", "plugin", "sessions", "setup", "trace", "update", "usage",
			"version", "v", "worker", "worktree", "wrap":
			return true
		}
	case "agy":
		switch sub {
		case "acp", "agent", "agents", "changelog", "conversations", "install",
			"mcp", "mic-serve", "models", "plugin", "plugins", "remote-control",
			"update", "usage":
			return true
		}
	}
	return false
}

func agentValueFlag(agent, flag string) bool {
	switch agent {
	case "codex":
		if codexValueOption(flag) {
			return true
		}
		switch flag {
		case "-C", "--cd", "-i", "--image":
			return true
		}
	case "claude":
		switch flag {
		case "--model", "--agent", "--agents", "--add-dir", "--allowedTools", "--allowed-tools",
			"--disallowedTools", "--disallowed-tools", "--append-system-prompt", "--system-prompt",
			"--autocompact", "--permission-mode", "--resume", "-r", "--session-id", "--settings",
			"--setting-sources", "--mcp-config", "--max-turns", "--max-budget-usd", "--fallback-model",
			"--json-schema", "--effort", "--tools", "--file", "--worktree", "-w", "--name", "-n",
			"--from-pr", "--betas", "--debug", "-d", "--debug-file", "--plugin-dir":
			return true
		}
	case "opencode":
		switch flag {
		case "--server", "--session", "-s", "--prompt", "--log-level":
			return true
		}
	case "pi":
		switch flag {
		case "--provider", "--model", "--api-key", "--system-prompt", "--append-system-prompt",
			"--mode", "--session", "--session-id", "--fork", "--session-dir", "--name", "-n", "--models":
			return true
		}
	case "kimi":
		switch flag {
		case "-m", "--model", "-S", "--session", "--skills-dir", "--agent", "--agent-file", "--add-dir":
			return true
		}
	case "zcode":
		switch flag {
		case "--cwd", "--mode", "--resume", "--locale", "--surface", "--attach",
			"--browser-use", "--browser-executable", "--browser-state",
			"--disallowed-tools", "--disallowedTools", "--toolsearch-mode",
			"--total-tokens-reminder", "--agent-always-background", "--workflow-mode":
			return true
		}
	case "cursor":
		if vendorValueOption(agent, flag) {
			return true
		}
		switch flag {
		case "--workspace", "--add-dir", "-w", "--worktree", "--resume":
			return true
		}
	case "grok":
		if vendorValueOption(agent, flag) {
			return true
		}
		switch flag {
		case "--cwd", "--system-prompt", "--system-prompt-file", "--disallowedTools",
			"--leader-socket", "--max-turns", "-w", "--worktree", "--worktree-ref":
			return true
		}
	case "agy":
		switch flag {
		case "--add-dir", "--agent", "--conversation", "-r", "--resume", "--effort",
			"--log-file", "--mode", "--model", "--project", "--settings", "-i", "--prompt-interactive":
			return true
		}
	}
	return false
}

// callerIsInteractiveShell reports whether this process's parent is an
// interactive user shell. When inspection fails or is ambiguous, it returns
// false so Fennec defaults to passthrough rather than hijacking another app.
func callerIsInteractiveShell() bool {
	ppid := os.Getppid()
	if ppid <= 1 {
		return false
	}
	comm, cmdline, ok := parentProcessInfo(ppid)
	if !ok {
		return false
	}
	return isInteractiveShellProcess(comm, cmdline)
}

var interactiveShellNames = map[string]bool{
	"zsh":     true,
	"bash":    true,
	"fish":    true,
	"sh":      true,
	"dash":    true,
	"ksh":     true,
	"ksh93":   true,
	"mksh":    true,
	"ash":     true,
	"tcsh":    true,
	"csh":     true,
	"nu":      true,
	"nushell": true,
	"elvish":  true,
	"pwsh":    true,
	"xonsh":   true,
}

func normalizeProcessName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	name = filepath.Base(name)
	name = strings.TrimPrefix(name, "-")
	return strings.ToLower(name)
}

func isInteractiveShellProcess(comm string, cmdline []string) bool {
	name := normalizeProcessName(comm)
	if name == "" && len(cmdline) > 0 {
		name = normalizeProcessName(cmdline[0])
	}
	if !interactiveShellNames[name] {
		return false
	}
	if len(cmdline) <= 1 {
		// No extra arguments (e.g. "-zsh", "/bin/bash", "fish") or cmdline
		// unavailable while comm is a known shell.
		return true
	}
	hasInteractive := false
	hasCommand := false
	hasScript := false
	for i := 1; i < len(cmdline); i++ {
		arg := cmdline[i]
		if arg == "--" {
			if i+1 < len(cmdline) {
				hasScript = true
			}
			break
		}
		if arg == "-i" || arg == "--interactive" {
			hasInteractive = true
			continue
		}
		if arg == "-c" || arg == "--command" {
			hasCommand = true
			break
		}
		// Skip value-taking shell options (e.g. `zsh -o foo`, `bash --rcfile x`).
		if arg == "-o" || arg == "+o" || arg == "--rcfile" || arg == "--init-file" || arg == "-C" || arg == "--init-command" {
			i++
			continue
		}
		if strings.HasPrefix(arg, "--") {
			continue
		}
		if strings.HasPrefix(arg, "-") && len(arg) > 1 {
			flags := arg[1:]
			if strings.ContainsRune(flags, 'i') {
				hasInteractive = true
			}
			if strings.ContainsRune(flags, 'c') {
				hasCommand = true
				break
			}
			continue
		}
		if strings.HasPrefix(arg, "+") {
			continue
		}
		// A non-option argument to a shell is a script file (e.g. `bash run.sh`).
		hasScript = true
		break
	}
	if hasInteractive {
		return true
	}
	return !hasCommand && !hasScript
}

// parseProcArgs2 parses macOS KERN_PROCARGS2 sysctl output into argv.
func parseProcArgs2(buf []byte) ([]string, bool) {
	if len(buf) < 4 {
		return nil, false
	}
	argc := int(binary.LittleEndian.Uint32(buf[:4]))
	if argc <= 0 || argc > 65536 {
		return nil, false
	}
	rest := buf[4:]
	// Skip exec_path (NUL-terminated) and any trailing NUL padding.
	nul := bytes.IndexByte(rest, 0)
	if nul < 0 {
		return nil, false
	}
	rest = rest[nul+1:]
	for len(rest) > 0 && rest[0] == 0 {
		rest = rest[1:]
	}
	args := make([]string, 0, argc)
	for len(args) < argc && len(rest) > 0 {
		end := bytes.IndexByte(rest, 0)
		if end < 0 {
			args = append(args, string(rest))
			break
		}
		args = append(args, string(rest[:end]))
		rest = rest[end+1:]
	}
	if len(args) == 0 {
		return nil, false
	}
	return args, true
}

// passthroughFallback emits a zero-overhead POSIX sh fast-path for
// FENNEC_PASSTHROUGH when the real executable path is already known.
func passthroughFallback(target string) string {
	if target == "" {
		return ""
	}
	quote := func(value string) string {
		return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
	}
	return "case \"${" + PassthroughEnv + "-}\" in ''|0|false|FALSE) ;; *) if [ -x " + quote(target) + " ]; then exec " + quote(target) + " \"$@\"; fi ;; esac\n"
}
