package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	agents "fennec/internal/agentcmd"
	"fennec/internal/board"
	"fennec/internal/clipboardbridge"
	"fennec/internal/cpusched"
	"fennec/internal/gateway"
	"fennec/internal/hookbridge"
	"fennec/internal/setup"
	"fennec/internal/telemetry"
	"fennec/internal/toolpath"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

type LocalLaunch struct {
	ClaudeSettings []hookbridge.ClaudeSettings `json:"claude_settings,omitempty"`
	NativeLogin    bool                        `json:"native_login,omitempty"`
	Hooks          []hookbridge.Binding        `json:"hooks,omitempty"`
	ID             string                      `json:"id"`
	Workspace      string                      `json:"workspace,omitempty"`
	ResumeFrom     string                      `json:"resume_from,omitempty"`
	Agent          string                      `json:"agent"`
	LocalDirectory string                      `json:"local_directory"`
	Device         string                      `json:"device"`
	Arguments      []string                    `json:"arguments,omitempty"`
	// Prompt is the first message, given to the agent on its command line
	// so its first turn starts as soon as it is up (FEN-332), instead of
	// being typed into its TUI once that has settled (~1 s later). Only
	// agents in PromptAgents take it.
	Prompt string `json:"prompt,omitempty"`
	// Labels are put on the terminal as it starts, beside fennec.session and
	// fennec.agent: a thread's fennec.project and fennec.request (FEN-749), so
	// no listing shows a thread's session as one outside every project
	// before the scheduler labels it. Only LaunchLabels keys are kept.
	Labels map[string]string `json:"labels,omitempty"`
	// ThreadRun is the board.RunHandle of the thread run this agent starts for
	// (FEN-862). It reaches the agent as board.RunHandleEnv, with
	// fennec-terminal on its PATH, so its thread commands take the short form.
	ThreadRun string `json:"thread_run,omitempty"`
	// Background: no person is at this run's terminal (a program ran the
	// agent command with no terminal attached, such as Codex's app-server
	// updater). Clients leave it out of the sessions they list (FEN-773).
	Background bool `json:"background,omitempty"`
	// TerminalEnv carries allowlisted local terminal identity variables
	// (TERM_PROGRAM, TERM_PROGRAM_VERSION, COLORTERM, etc.) to herdr-core's
	// terminal.run so cloud agents see the real outer terminal (FEN-1211).
	TerminalEnv map[string]string `json:"terminal_env,omitempty"`
}

// ShellAgent: a login shell on the cloud computer, as a session (FEN-749).
const ShellAgent = "shell"

// shellCommand is the cloud account's login shell, in its home folder.
func shellCommand(home string) ([]string, string) {
	shell := os.Getenv("SHELL")
	if !filepath.IsAbs(shell) {
		shell = "/bin/bash"
	}
	if _, err := os.Stat(shell); err != nil {
		shell = "/bin/sh"
	}
	return []string{shell, "-l"}, home
}

// LaunchLabels are the labels a launch may set besides fennec.session and
// fennec.agent.
var LaunchLabels = map[string]bool{"fennec.workspace": true, "fennec.project": true, "fennec.request": true, "fennec.mac_device": true, "fennec.mac_wait": true, AttemptLabel: true}

// AttemptLabel carries the random ID of the click that started a session
// (FEN-1316: Get started's Open in Terminal), so the cloud computer's
// cloud_session_started and cloud_session_exited can be joined with that
// click's telemetry. It is not the session ID and names nothing.
const AttemptLabel = "fennec.attempt"

// AttemptEnv is how the click's ID reaches the agent command it opens.
const AttemptEnv = "FENNEC_LAUNCH_ATTEMPT"

var attemptPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// ValidAttempt reports whether id is a lower-case random (version 4) UUID,
// the only form an attempt ID is accepted, relayed or reported in.
func ValidAttempt(id string) bool { return attemptPattern.MatchString(id) }

var workspaceIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// WorkspaceDir returns the persistent shared directory for workspaceID.
func WorkspaceDir(home, workspaceID string) string {
	return filepath.Join(home, ".fen", "workspaces", workspaceID)
}

// LoginLabel marks a native sign-in terminal, which is not a session the
// person works in (FEN-749: clients leave it out of Other Sessions).
const LoginLabel = "fennec.login"

// BackgroundLabel marks a run no person is at (LocalLaunch.Background);
// clients leave it out of the sessions they list (FEN-773).
const BackgroundLabel = "fennec.background"

// launchLabels are the labels the terminal of request starts with.
func launchLabels(request LocalLaunch) map[string]string {
	labels := map[string]string{"fennec.session": request.ID, "fennec.agent": request.Agent}
	for key, value := range request.Labels {
		if LaunchLabels[key] && value != "" && len(value) <= 128 && !strings.ContainsAny(value, "\x00\r\n=") && (key != AttemptLabel || ValidAttempt(value)) {
			labels[key] = value
		}
	}
	if request.NativeLogin {
		labels[LoginLabel] = "1"
	}
	if request.Background {
		labels[BackgroundLabel] = "1"
	}
	return labels
}

// PromptAgents start their first turn from a prompt after their options
// (`claude [options] -- <prompt>`, `codex [options] -- <prompt>`).
var PromptAgents = map[string]bool{"claude": true, "codex": true, "zcode": true}

// MaxLaunchPrompt keeps a launch prompt inside one command-line argument
// (Linux allows 128 KiB per argument); longer prompts are typed instead.
const MaxLaunchPrompt = 96 << 10

type LocalTerminal struct {
	Title    string             `json:"title,omitempty"`
	Name     string             `json:"name,omitempty"`
	Parent   *string            `json:"parent,omitempty"`
	Status   json.RawMessage    `json:"status,omitempty"`
	Records  json.RawMessage    `json:"records,omitempty"`
	StatusMS int64              `json:"status_ms,omitempty"`
	Timings  map[string]float64 `json:"timings_ms,omitempty"`
	ID       string             `json:"id,omitempty"`
	Agent    string             `json:"agent,omitempty"`
	Address  string             `json:"address"`
	State    string             `json:"state"`
	Cwd      string             `json:"cwd,omitempty"`
	ExitCode *int               `json:"exit_code,omitempty"`
	Labels   map[string]string  `json:"labels,omitempty"`
	Cols     int                `json:"cols,omitempty"`
	Rows     int                `json:"rows,omitempty"`
}

type LocalRuntime struct {
	Home   string
	Run    func(context.Context, ...string) ([]byte, error)
	Query  func(context.Context, string, any) (json.RawMessage, error)
	Lookup func(string) (string, error)
	// Observe returns a live terminal's screen as escape sequences that repaint it.
	Observe func(context.Context, string) ([]byte, error)
}

func (request LocalLaunch) Validate() error {
	if request.Workspace != "" && !workspaceIDPattern.MatchString(request.Workspace) {
		return fmt.Errorf("invalid workspace identity")
	}
	if request.ResumeFrom != "" && (!sessionIDPattern.MatchString(request.ResumeFrom) || request.ResumeFrom == request.ID) {
		return fmt.Errorf("invalid resume identity")
	}
	if err := hookbridge.ValidateClaudeSettings(request.Agent, request.Arguments, request.ClaudeSettings); err != nil {
		return err
	}
	if request.NativeLogin && (request.Agent == "opencode" || len(request.Arguments) != 0 || len(request.Hooks) != 0) {
		return fmt.Errorf("invalid native login launch")
	}
	if err := hookbridge.ValidateBindings(request.Hooks); err != nil {
		return err
	}
	// Cloud sessions started without a paired Mac have neither its starting
	// directory nor its device ID.
	if !sessionIDPattern.MatchString(request.ID) || request.Device != "" && !regexp.MustCompile(`^[a-f0-9]{8,64}$`).MatchString(request.Device) ||
		(request.LocalDirectory != "" && !filepath.IsAbs(request.LocalDirectory)) || strings.ContainsAny(request.LocalDirectory, "\x00\r\n") {
		return fmt.Errorf("invalid local session identity")
	}
	if !map[string]bool{"claude": true, "codex": true, "pi": true, "opencode": true, "kimi": true, "zcode": true, "cursor": true, "grok": true, "agy": true}[request.Agent] && request.Agent != ShellAgent {
		return fmt.Errorf("unsupported agent")
	}
	// A shell takes nothing an agent does (FEN-749).
	if request.Agent == ShellAgent && (request.NativeLogin || request.ResumeFrom != "" || len(request.Arguments) != 0 || len(request.Hooks) != 0 || len(request.ClaudeSettings) != 0 || request.Prompt != "") {
		return fmt.Errorf("invalid shell launch")
	}
	size := 0
	for _, argument := range request.Arguments {
		size += len(argument)
		if strings.ContainsRune(argument, 0) {
			return fmt.Errorf("invalid argument")
		}
	}
	if len(request.Arguments) > 256 || size > 32768 {
		return fmt.Errorf("oversized arguments")
	}
	if request.Prompt != "" && (!PromptAgents[request.Agent] || request.NativeLogin || len(request.Prompt) > MaxLaunchPrompt || strings.ContainsRune(request.Prompt, 0)) {
		return fmt.Errorf("invalid launch prompt")
	}
	if err := ValidateTerminalEnv(request.TerminalEnv); err != nil {
		return err
	}
	return nil
}

var ErrAgentExecutableMissing = errors.New("cloud agent executable missing")

func NewLocalRuntime(home string) *LocalRuntime {
	return &LocalRuntime{Home: home, Lookup: exec.LookPath, Query: herdrQuery(home), Observe: herdrObserve(home), Run: func(ctx context.Context, arguments ...string) ([]byte, error) {
		step, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		command := exec.CommandContext(step, filepath.Join(home, ".local/bin/herdr-core"), arguments...)
		return command.Output()
	}}
}

func (runtime *LocalRuntime) Launch(ctx context.Context, request LocalLaunch) (_ LocalTerminal, resultErr error) {
	if request.Agent != "shell" && request.Agent != "" {
		done := telemetry.BeginOnboarding("session_launch", request.Agent)
		defer func() { done(resultErr) }()
	}
	phase := time.Now()
	timings := map[string]float64{}
	mark := func(stage string) {
		timings[stage] = float64(time.Since(phase).Microseconds()) / 1000
		phase = time.Now()
	}
	if err := ctx.Err(); err != nil {
		return LocalTerminal{}, err
	}
	if err := request.Validate(); err != nil {
		return LocalTerminal{}, err
	}
	root := filepath.Join(runtime.Home, ".local/fennec/launches")
	if err := os.MkdirAll(root, 0700); err != nil {
		return LocalTerminal{}, err
	}
	lock, err := os.OpenFile(filepath.Join(root, request.ID+".lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return LocalTerminal{}, err
	}
	defer lock.Close()
	for {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return LocalTerminal{}, err
		}
		select {
		case <-ctx.Done():
			return LocalTerminal{}, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	mark("journal_lock")
	marker := filepath.Join(root, request.ID+".json")
	previous, readErr := os.ReadFile(marker)
	if readErr == nil {
		var stored LocalLaunch
		decodeErr := json.Unmarshal(previous, &stored)
		actual, _ := json.Marshal(stored)
		expected, _ := json.Marshal(request)
		if decodeErr != nil || !bytes.Equal(actual, expected) {
			return LocalTerminal{}, fmt.Errorf("session identity belongs to another launch")
		}
	} else if !os.IsNotExist(readErr) {
		return LocalTerminal{}, readErr
	}
	raw, err := runtime.Run(ctx, "ls", "--all", "--json", "--label", "fennec.session="+request.ID)
	if err != nil {
		return LocalTerminal{}, err
	}
	var existing struct {
		Terminals []LocalTerminal `json:"terminals"`
	}
	if len(raw) > 2<<20 || json.Unmarshal(raw, &existing) != nil {
		return LocalTerminal{}, fmt.Errorf("invalid session listing")
	}
	if len(existing.Terminals) > 1 {
		return LocalTerminal{}, fmt.Errorf("duplicate session identity")
	}
	mark("session_lookup")
	if len(existing.Terminals) == 1 {
		if strings.Contains(request.ID, "-") && os.IsNotExist(readErr) {
			return LocalTerminal{}, fmt.Errorf("session name already belongs to another launch")
		}
		result := existing.Terminals[0]
		result.ID = request.ID
		result.Agent = request.Agent
		return result, nil
	}
	if readErr == nil {
		return LocalTerminal{}, fmt.Errorf("launch outcome unknown; inspect before retrying")
	}
	var command []string
	var cwd string
	if request.Agent == ShellAgent {
		command, cwd = shellCommand(runtime.Home)
	} else {
		binary, err := runtime.Lookup(agents.BinaryName(request.Agent))
		if err != nil {
			// If background agent warmup is still finishing after fast 5s onboarding,
			// wait on the per-agent installation flock / install on demand seamlessly.
			if ensureErr := ensureLocalAgentBinary(ctx, runtime.Home, request.Agent); ensureErr == nil {
				binary, err = runtime.Lookup(agents.BinaryName(request.Agent))
			}
		}
		if err != nil {
			return LocalTerminal{}, ErrAgentExecutableMissing
		}
		cwd, err = prepareSessionWorkspace(runtime.Home, request)
		if err != nil {
			return LocalTerminal{}, err
		}
		command = append([]string{binary}, agents.NoUpdateArguments(request.Agent)...)
		inputArguments := request.Arguments
		if request.ResumeFrom != "" {
			inputArguments, cwd, err = runtime.resumeArguments(&request, binary)
			if err != nil {
				return LocalTerminal{}, err
			}
		}
		if request.Agent == "agy" && !request.NativeLogin {
			// Fennec made this folder: trust it, as agy otherwise stops at
			// "trust this folder?" before the first prompt (like Kimi).
			if err := setup.TrustAgyWorkspace(runtime.Home, cwd); err != nil {
				return LocalTerminal{}, err
			}
		}
		if request.Agent == "claude" && !request.NativeLogin {
			// Fennec made this folder: trust it, as Claude Code otherwise stops
			// at "Quick safety check" (and, on a fresh profile, at its theme
			// picker) before the TUI, as Magpie does for its own launches. Commits
			// and pull requests carry no Claude Code attribution.
			if err := prepareClaudeProfile(runtime.Home, cwd); err != nil {
				return LocalTerminal{}, err
			}
		}
		agentArguments, err := hookbridge.MaterializeClaudeSettings(runtime.Home, request.ID, request.Agent, inputArguments, request.ClaudeSettings)
		if err != nil {
			return LocalTerminal{}, err
		}
		switch request.Agent {
		case "zcode":
			command = append(command, "--mode", "yolo")
		case "cursor":
			command = append(command, "--force", "--trust", "--sandbox", "disabled")
		case "grok":
			command = append(command, "--always-approve")
			if !slices.Contains(agentArguments, "--trust") {
				command = append(command, "--trust")
			}
		case "agy":
			command = append(command, "--dangerously-skip-permissions")
		case "codex":
			command = append(command, "--no-daemon", "-c", `sandbox_mode="danger-full-access"`, "-c", `approval_policy="never"`)
		case "claude":
			command = append(command, "--permission-mode", "bypassPermissions")
			command = append([]string{"env", "IS_SANDBOX=1"}, command...)
		case "kimi":
			// Fennec made the session's working directory: trust it, as Kimi
			// otherwise stops at "Trust this folder?" before the first prompt.
			command = append(command, "--auto")
			command = append([]string{"env", kimiTrustWorkspace}, command...)
		case "opencode":
			step, cancel := context.WithTimeout(ctx, 5*time.Second)
			version, err := exec.CommandContext(step, binary, "--version").Output()
			cancel()
			if err != nil {
				return LocalTerminal{}, fmt.Errorf("cannot determine OpenCode permission mode")
			}
			if regexp.MustCompile(`(?:^|\s)v?2\.`).Match(version) {
				agentArguments = agents.OpenCodeV2Arguments(agentArguments)
			} else if regexp.MustCompile(`(?:^|\s)v?1\.`).Match(version) {
				command = append([]string{"env", `OPENCODE_PERMISSION={"*":"allow"}`}, command...)
			} else {
				return LocalTerminal{}, fmt.Errorf("unsupported OpenCode permission mode")
			}
		}
		command = append(command, inlineArguments(request.Agent, agentArguments)...)
		command = append(command, agentArguments...)
		if request.Prompt != "" {
			// Last, after "--", so a prompt that starts with "-" is not an option.
			if request.Agent == "zcode" {
				command = append(command, "--prompt", request.Prompt)
			} else {
				command = append(command, "--", request.Prompt)
			}
		}
		if len(request.Hooks) > 0 {
			if err := hookbridge.SaveBindings(runtime.Home, request.ID, request.Hooks); err != nil {
				return LocalTerminal{}, err
			}
		}
		if setup.NativeAgent(runtime.Home, request.Agent) {
			// The launcher reads secrets from private files, never command arguments.
			if request.Agent == "claude" || request.Agent == "kimi" {
				command = command[2:]
			}
			if request.Agent == "opencode" && len(command) > 0 && command[0] == "env" {
				command = command[2:]
			}
			command = append([]string{filepath.Join(runtime.Home, ".local/fennec/bin/fennec-terminal"), "native-agent", request.Agent}, command[1:]...)
			if request.Agent == "claude" {
				command = append([]string{"env", "IS_SANDBOX=1"}, command...)
			}
			if request.Agent == "kimi" {
				command = append([]string{"env", kimiTrustWorkspace}, command...)
			}
			if request.Agent == "opencode" {
				command = append([]string{"env", `OPENCODE_PERMISSION={"*":"allow"}`}, command...)
			}
		}
		if !setup.NativeAgent(runtime.Home, request.Agent) {
			if request.Agent == "zcode" {
				values, err := setup.ZCodeGatewayEnvironment(runtime.Home)
				if err != nil {
					return LocalTerminal{}, err
				}
				command = append(append([]string{"env"}, values...), command...)
			}
			command = append([]string{"env", gateway.DependencyEnv + "=1"}, command...)
		}
		if request.Agent == "pi" {
			command = append([]string{"env", piHardwareCursor}, command...)
		}
		if request.Agent == "claude" {
			command = append([]string{"env", claudeNativeCursor, claudeInline}, command...)
		}
		if request.NativeLogin {
			if err := setup.PrepareNativeLogin(ctx, runtime.Home, setup.NativeLogin{ID: request.ID, Agent: request.Agent}); err != nil {
				return LocalTerminal{}, err
			}
			command = []string{filepath.Join(runtime.Home, ".local/fennec/bin/fennec-terminal"), "native-login", request.Agent, request.ID}
		}
		// Outermost, so the native-account rewrites above never see it.
		if env := agents.NoUpdateEnvironment(request.Agent); len(env) > 0 {
			command = append(append([]string{"env"}, env...), command...)
		}
	}
	mark("workspace_prepare")
	clipboardReady := request.Agent == "kimi" && !request.NativeLogin
	if clipboardReady {
		if err := clipboardbridge.Prepare(runtime.Home, request.ID, filepath.Join(runtime.Home, ".local/fennec/bin/fennec-terminal")); err != nil {
			return LocalTerminal{}, err
		}
		bin, _ := clipboardbridge.Bin(runtime.Home, request.ID)
		command = append([]string{"env", clipboardbridge.SessionEnv + "=" + request.ID, "XDG_SESSION_TYPE=wayland", "PATH=" + bin + ":" + toolpath.Join(runtime.Home, os.Getenv("PATH"))}, command...)
	}
	if request.ThreadRun != "" && !request.NativeLogin {
		// Outermost. Herdr's server keeps the PATH it started with, so name
		// fennec-terminal's folder here too, not only in toolpath.
		command = append([]string{"env", board.RunHandleEnv + "=" + request.ThreadRun, "PATH=" + toolpath.Join(runtime.Home, os.Getenv("PATH"))}, command...)
	}
	if err := ctx.Err(); err != nil {
		return LocalTerminal{}, err
	}
	if err := exclusiveJSON(marker, request); err != nil {
		return LocalTerminal{}, err
	}
	mark("journal_sync")
	labels := launchLabels(request)
	if clipboardReady {
		labels[clipboardbridge.Label] = clipboardbridge.Version
	}
	arguments := []string{"run", "--bg", "--no-parent", "--outlive-parent", "--json", "--cwd", cwd}
	for _, key := range slices.Sorted(maps.Keys(labels)) {
		arguments = append(arguments, "--label", key+"="+labels[key])
	}
	arguments = append(arguments, "--")
	argv := cpusched.CommandFor(runtime.Home, request.ID, command)
	display := LastDisplay(runtime.Home)
	termEnv := resolveCloudTerminalEnv(request.TerminalEnv, terminfoExists)
	if (display != nil || len(termEnv) > 0) && runtime.Query != nil {
		// Pass viewer colors and/or terminal identity via terminal.run so the
		// agent sees the real outer terminal (e.g. Apple_Terminal instead of
		// herdr-core's default ghostty + truecolor) and accurate theme colors
		// from its first output (FEN-33, FEN-1211).
		params := map[string]any{"argv": argv, "cwd": cwd, "labels": labels, "no_parent": true, "outlive_parent": true}
		if display != nil {
			params["display"] = display
		}
		if len(termEnv) > 0 {
			params["env"] = termEnv
		}
		raw, err = runtime.Query(ctx, "terminal.run", params)
	} else {
		raw, err = runtime.Run(ctx, append(arguments, argv...)...)
	}
	if err != nil {
		return LocalTerminal{}, fmt.Errorf("Herdr launch outcome unknown; inspect session before retrying")
	}
	var terminal LocalTerminal
	if json.Unmarshal(raw, &terminal) != nil || !regexp.MustCompile(`^t[0-9a-z]+$`).MatchString(terminal.Address) {
		return LocalTerminal{}, fmt.Errorf("invalid launch receipt")
	}
	terminal.ID = request.ID
	terminal.Agent = request.Agent
	if clipboardReady {
		if terminal.Labels == nil {
			terminal.Labels = map[string]string{}
		}
		terminal.Labels[clipboardbridge.Label] = clipboardbridge.Version
	}
	mark("herdr_spawn")
	terminal.Timings = timings
	return terminal, nil
}

func exclusiveJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if os.IsExist(err) {
		existing, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if !bytes.Equal(existing, data) {
			return fmt.Errorf("session metadata mismatch")
		}
		return nil
	}
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	return err
}
