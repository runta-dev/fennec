package runtime

import (
	"fennec/internal/sessionid"
	"fennec/internal/setup"
	"fmt"
	"os"
	"path/filepath"
)

// AllocateSessionDirectory reserves a fresh cloud directory for a launch
// without a Mac-allocated ID. A retired launch still owns its name even if
// someone removed the directory. Only retry collisions before any launch.
func AllocateSessionDirectory(home string, request LocalLaunch) (string, error) {
	for attempt := 0; attempt < 64; attempt++ {
		id, err := sessionid.Random()
		if err != nil {
			return "", err
		}
		if _, err := os.Lstat(filepath.Join(home, ".local/fennec/launches", id+".json")); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return "", err
		}
		request.ID = id
		cloud, created, err := ensureSessionDirectory(home, request)
		if err != nil {
			return "", err
		}
		if created {
			return cloud, nil
		}
	}
	return "", fmt.Errorf("cloud session name allocation exhausted")
}

func prepareSessionDirectory(home string, request LocalLaunch) (string, error) {
	dir, _, err := ensureSessionDirectory(home, request)
	return dir, err
}

// Only a newly allocated directory gets the device note. Returning whether
// we created it lets ChatGPT retry name collisions without adopting a session.
func ensureSessionDirectory(home string, request LocalLaunch) (string, bool, error) {
	if err := request.Validate(); err != nil {
		return "", false, err
	}
	root := filepath.Join(home, ".fen")
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", false, err
	}
	if info, err := os.Lstat(root); err != nil || !info.IsDir() {
		return "", false, fmt.Errorf("session root must be a directory")
	}
	cwd := filepath.Join(root, request.ID)
	err := os.Mkdir(cwd, 0700)
	if err != nil && !os.IsExist(err) {
		return "", false, err
	}
	if info, err := os.Lstat(cwd); err != nil || !info.IsDir() {
		return "", false, fmt.Errorf("session directory must not be a symlink")
	}
	if os.IsExist(err) {
		return cwd, false, nil
	}
	if !request.NativeLogin && request.ResumeFrom == "" {
		if err := writeSessionDeviceNote(home, cwd, request); err != nil {
			return "", false, err
		}
	}
	return cwd, true, nil
}

func writeSessionDeviceNote(home, cwd string, request LocalLaunch) error {
	file, err := os.OpenFile(filepath.Join(cwd, "AGENTS.md"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = file.WriteString(sessionDeviceNote(home, cwd, request))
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
