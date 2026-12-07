package runtime

import (
	_ "embed"
	"encoding/json"
	"fennec/internal/localssh"
	"fennec/internal/setup"
	"fennec/internal/tailnet"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

//go:embed fennec_prompt.md
var fennecPromptTemplate string

// primaryWorkerSection is added to the prompt only when the user picked a
// primary worker computer. The user wants it able to finish work end to end
// while This Mac is offline, so agents ask to move missing access there
// (FEN-179).
//
//go:embed fennec_primary_worker.md
var primaryWorkerSection string

// buildsSection tells agents to run heavy builds and tests through
// build-exec, which places them by load; it is added only when the user has
// worker computers (FEN-771).
//
//go:embed fennec_builds.md
var buildsSection string

// FennecPrompt contains the complete startup context in the harness-readable
// instructions. No separate metadata file needs to be discovered by the agent.
func FennecPrompt(home string, request LocalLaunch) (string, error) {
	if err := request.Validate(); err != nil {
		return "", err
	}
	quote := func(value string) string { raw, _ := json.Marshal(value); return string(raw) }
	// The user can pick one worker computer for builds, compiles and tests
	// (FEN-147); without one, nothing changes for the agent.
	primary, section := "", ""
	if alias := tailnet.PrimaryAlias(home); alias != "" {
		primary = "- Primary worker computer for platform steps: SSH alias " + quote(alias) + "\n"
		section = strings.ReplaceAll(primaryWorkerSection, "{{PRIMARY_ALIAS}}", quote(alias))
	}
	var workers []string
	for _, c := range tailnet.Workers(home) {
		if c.Alias != "" {
			workers = append(workers, quote(c.Alias))
		}
	}
	if tailnet.ThisMacWork(home) {
		workers = append(workers, "This Mac (turned on by the user)")
	}
	builds := ""
	if len(workers) > 0 {
		builds = strings.ReplaceAll(buildsSection, "{{WORKERS}}", strings.Join(workers, ", "))
	}
	cloudDir := filepath.Join(home, ".fen", request.ID)
	workspaceLine := ""
	if request.Workspace != "" {
		cloudDir = WorkspaceDir(home, request.Workspace)
		workspaceLine = "- Workspace: " + quote(request.Workspace) + "\n"
	}
	return strings.NewReplacer("{{WORKSPACE_LINE}}", workspaceLine, "{{PRIMARY_WORKER}}", primary, "{{PRIMARY_WORKER_SECTION}}", section, "{{BUILDS_SECTION}}", builds, "{{SESSION_ID}}", request.ID, "{{SESSION}}", quote(request.ID), "{{CLOUD_DIRECTORY}}", quote(cloudDir), "{{SSH_HOST}}", quote(localssh.RegisteredAlias(home, request.Device)), "{{LOCAL_DIRECTORY}}", quote(request.LocalDirectory)).Replace(fennecPromptTemplate), nil
}
func prepareSessionWorkspace(home string, request LocalLaunch) (string, error) {
	prompt, err := FennecPrompt(home, request)
	if err != nil {
		return "", err
	}
	root := filepath.Join(home, ".fen")
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	if info, err := os.Lstat(root); err != nil || !info.IsDir() {
		return "", fmt.Errorf("session root must be a directory")
	}
	if request.Workspace != "" {
		workspacesRoot := filepath.Join(root, "workspaces")
		if err := os.MkdirAll(workspacesRoot, 0700); err != nil {
			return "", err
		}
		if info, err := os.Lstat(workspacesRoot); err != nil || !info.IsDir() {
			return "", fmt.Errorf("workspaces root must be a directory")
		}
		cwd := filepath.Join(workspacesRoot, request.Workspace)
		if err := os.Mkdir(cwd, 0700); err != nil && !os.IsExist(err) {
			return "", err
		}
		if info, err := os.Lstat(cwd); err != nil || !info.IsDir() {
			return "", fmt.Errorf("workspace directory must not be a symlink")
		}
		if err := writeWorkspaceInstructions(filepath.Join(cwd, "AGENTS.md"), []byte(prompt), "# Fennec\n"); err != nil {
			return "", err
		}
		if request.Agent == "claude" {
			if err := writeWorkspaceInstructions(filepath.Join(cwd, "CLAUDE.md"), []byte("@AGENTS.md\n"), "@AGENTS.md"); err != nil {
				return "", err
			}
		}
		return cwd, nil
	}
	cwd := filepath.Join(root, request.ID)
	if err := os.Mkdir(cwd, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	if info, err := os.Lstat(cwd); err != nil || !info.IsDir() {
		return "", fmt.Errorf("session directory must not be a symlink")
	}
	if err := writeSessionInstructions(filepath.Join(cwd, "AGENTS.md"), []byte(prompt)); err != nil {
		return "", err
	}
	// Claude's native instruction entrypoint imports the same canonical prompt.
	if request.Agent == "claude" {
		if err := writeSessionInstructions(filepath.Join(cwd, "CLAUDE.md"), []byte("@AGENTS.md\n")); err != nil {
			return "", err
		}
	}
	return cwd, nil
}
func writeWorkspaceInstructions(path string, data []byte, managedPrefix string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if os.IsExist(err) {
		info, e := os.Lstat(path)
		if e != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("existing workspace instructions are not a regular file")
		}
		existing, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		if string(existing) == string(data) {
			return nil
		}
		// Only refresh Fennec-managed instruction files; preserve any custom user file.
		if !strings.HasPrefix(string(existing), managedPrefix) {
			return nil
		}
		tmp, e := os.CreateTemp(filepath.Dir(path), ".fennec-instructions-*")
		if e != nil {
			return e
		}
		tmpPath := tmp.Name()
		if _, e := tmp.Write(data); e != nil {
			tmp.Close()
			os.Remove(tmpPath)
			return e
		}
		if e := tmp.Chmod(0600); e != nil {
			tmp.Close()
			os.Remove(tmpPath)
			return e
		}
		if e := tmp.Close(); e != nil {
			os.Remove(tmpPath)
			return e
		}
		if e := os.Rename(tmpPath, path); e != nil {
			os.Remove(tmpPath)
			return e
		}
		return nil
	}
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	return closeErr
}
func writeSessionInstructions(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if os.IsExist(err) {
		info, e := os.Lstat(path)
		if e != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("existing session instructions are not a regular file")
		}
		existing, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		if string(existing) != string(data) {
			return fmt.Errorf("existing session instructions differ; preserved")
		}
		return nil
	}
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	return closeErr
}

// prepareClaudeProfile readies the Claude Code configuration the launch will
// read. It trusts the Fennec session folder and hides Claude Code's own
// commit and pull request attribution. Through Magpie the gateway token
// already signs Claude in, so first-run onboarding is marked done as well; a
// native account keeps its own onboarding state, which credential sync
// manages.
func prepareClaudeProfile(home, cwd string) error {
	native := setup.NativeAgent(home, "claude")
	configDir := os.Getenv("CLAUDE_CONFIG_DIR")
	if native {
		root, _, err := setup.NativeAccountRoot(home, "claude")
		if err != nil {
			return err
		}
		configDir = filepath.Join(root, "claude")
	} else if configDir == "" {
		configDir = filepath.Join(home, ".claude")
	}
	if err := setup.HideClaudeAttribution(configDir); err != nil {
		return err
	}
	// Every cloud launch passes --permission-mode bypassPermissions (launch.go).
	if err := setup.AcceptClaudeBypassMode(configDir); err != nil {
		return err
	}
	profile := setup.ClaudeProfile(home, configDir)
	if native {
		return setup.TrustClaudeFolders(profile, cwd)
	}
	return setup.PrepareClaudeLaunch(profile, cwd)
}
