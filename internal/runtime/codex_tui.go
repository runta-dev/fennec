package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"fennec/internal/agentcmd"
	"fennec/internal/chatlog"
	"fennec/internal/setup"
)

// The TUI needs the default control socket of its own CODEX_HOME to offer
// local tools (including create_thread). The separate ChatGPT gateway home
// has different credentials, extensions and model routing.
func codexTUIHome(home string) string {
	if setup.NativeAgent(home, "codex") {
		return cloudAgentHome(home, "codex")
	}
	if current, _ := os.UserHomeDir(); current == home && filepath.IsAbs(os.Getenv("CODEX_HOME")) {
		return os.Getenv("CODEX_HOME")
	}
	return gatewayAgentHome(home, "codex")
}

func connectCodexTUI(ctx context.Context, home, base string) error {
	env := os.Environ()
	if setup.NativeAgent(home, "codex") {
		var err error
		env, err = setup.NativeAgentEnvironment(home, "codex")
		if err != nil {
			return err
		}
		if !slices.Contains(env, "CODEX_HOME="+base) {
			return errors.New("Codex account changed")
		}
	} else if base != codexTUIHome(home) {
		return errors.New("Codex account changed")
	}
	// Never let session-specific variables from the attaching terminal leak
	// into every task served by the shared process.
	env = slices.DeleteFunc(env, func(entry string) bool {
		return strings.HasPrefix(entry, "CODEX_HOME=") || strings.HasPrefix(entry, "FENNEC_SESSION_DIR=") || strings.HasPrefix(entry, "FENNEC_MAC_DEVICE=")
	})
	env = append(env, "CODEX_HOME="+base)
	conn, err := dialCodexAppServer(ctx, home, CodexAppServerSocket(base), env, nil, "", false)
	if err != nil {
		return err
	}
	return conn.Close()
}

// Keep explicit execution modes and commands on their original path.
// Only the interactive cloud TUI needs a shared writer for sibling views.
func (r *LocalRuntime) codexTUIArgs(ctx context.Context, request LocalLaunch, args []string) []string {
	interactive := !request.NativeLogin && !request.Background && request.ResumeFrom == ""
	for i := 0; i < len(args) && args[i] != "--"; i++ {
		arg, _, _ := strings.Cut(args[i], "=")
		switch arg {
		case "--no-daemon", "--remote":
			return nil
		case "--worktree", "--cloud", "--add-dir", "--oss", "-C", "--cd", "-p", "--profile",
			"-h", "--help", "-V", "--version", "resume", "fork", "agents":
			interactive = false
		}
		if agentcmd.CodexNonInteractiveCommand(args[i]) {
			interactive = false
		}
		if codexValueOptions[args[i]] {
			i++
		}
	}
	if interactive && r.connectCodex != nil {
		if base := codexTUIHome(r.Home); base != "" && r.connectCodex(ctx, r.Home, base) == nil {
			return []string{"--remote", "unix://"}
		}
	}
	return []string{"--no-daemon"}
}

// Recover a saved task after a daemon restart or an embedded TUI launch.
// Only a verified task in the selected account can start a missing server.
func (r *LocalRuntime) openCodexTUITask(ctx context.Context, address, sessionID, uuid string) (codexAppServerEndpoint, error) {
	base := codexTUIHome(r.Home)
	socket := CodexAppServerSocket(base)
	if base == "" || r.connectCodex == nil || codexAppServerAddress(socket, sessionID) != address {
		return codexAppServerEndpoint{}, nil
	}
	if r.codexTUITasks(ctx, base)[sessionID].ID != uuid {
		return codexAppServerEndpoint{}, nil
	}
	if err := r.connectCodex(ctx, r.Home, base); err != nil {
		return codexAppServerEndpoint{}, err
	}
	return codexAppServerEndpoint{Socket: socket, CodexHome: base}, nil
}

func (r *LocalRuntime) codexWorkspace(cwd string) bool {
	if filepath.Dir(cwd) != filepath.Join(r.Home, ".fen") {
		return false
	}
	name := filepath.Base(cwd)
	launch, err := ReadLaunch(r.Home, name)
	return err == nil && launch.ID == name && launch.Agent == "codex" && !launch.Background && !launch.NativeLogin
}

func (r *LocalRuntime) resumedCodexSession(id string) string {
	launch, err := ReadLaunch(r.Home, id)
	if err != nil || launch.ID != id || launch.Agent != "codex" {
		return ""
	}
	resume, ok := parseCodexResume(launch.Arguments)
	if !ok || resume.fork {
		return ""
	}
	sid, _ := codexThreadSessionID(resume.id)
	return sid
}

// A stored task keeps the same address when its server is unloaded or
// restarted. Listing never starts a server or resumes a conversation.
func (r *LocalRuntime) codexTUITasks(ctx context.Context, base string) map[string]codexAppServerThread {
	tasks := map[string]codexAppServerThread{}
	if base == "" {
		return tasks
	}
	for _, dir := range chatlog.CodexTaskDirs(ctx, base, filepath.Join(r.Home, ".fen")) {
		if !r.codexWorkspace(dir) {
			continue
		}
		threads, err := chatlog.CodexThreads(ctx, base, dir)
		if err != nil {
			continue
		}
		for _, t := range threads {
			if !t.Delegated {
				continue
			}
			sid, ok := codexThreadSessionID(t.ID)
			if !ok {
				continue
			}
			status := "idle"
			switch t.State {
			case "inProgress":
				status = "active"
			case "failed":
				status = "systemError"
			}
			tasks[sid] = codexAppServerThread{ID: t.ID, Name: t.Name, Preview: t.Preview, Cwd: dir, CreatedAt: t.Created, UpdatedAt: t.Updated, Status: codexThreadStatus{Type: status}}
		}
	}
	return tasks
}
