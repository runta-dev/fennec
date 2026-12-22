package runtime

import (
	"fennec/internal/setup"
	"fmt"
	"os"
	"path/filepath"
)

// prepareSessionDirectory creates only the private working directory. Instruction
// files, including ones already in this folder, are owned by the user.
func prepareSessionDirectory(home string, request LocalLaunch) (string, error) {
	if err := request.Validate(); err != nil {
		return "", err
	}
	root := filepath.Join(home, ".fen")
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	if info, err := os.Lstat(root); err != nil || !info.IsDir() {
		return "", fmt.Errorf("session root must be a directory")
	}
	cwd := filepath.Join(root, request.ID)
	if err := os.Mkdir(cwd, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	if info, err := os.Lstat(cwd); err != nil || !info.IsDir() {
		return "", fmt.Errorf("session directory must not be a symlink")
	}
	return cwd, nil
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
