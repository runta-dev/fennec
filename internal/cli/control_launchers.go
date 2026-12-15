package cli

import (
	"errors"
	"fennec/internal/agent"
	"fennec/internal/installation"
	"fennec/internal/launcher"
	"fmt"
	"path/filepath"
	"runtime"
)

// Refresh wrappers as soon as the installed daemon owns its socket. Upgrades
// must not depend on restoring credentials or reconnecting the cloud broker.
// Standalone development tools must never redirect the user's installed shims.
func refreshInstalledLaunchers(home, executable string) error {
	if runtime.GOOS != "darwin" || filepath.Base(filepath.Dir(executable)) != "MacOS" {
		return nil
	}
	location, err := installation.Inspect(executable, home)
	if err != nil {
		return err
	}
	if location.Required {
		return fmt.Errorf("launcher refresh requires an installed application")
	}
	current := filepath.Join(location.Application, "Contents/MacOS/fen")
	return refreshManagedLaunchers(home, launcherDispatcher(home, current), agent.ExecutableSearchPath(home))
}

func refreshManagedLaunchers(home, executable, searchPath string) error {
	failures := []error{}
	// Shims follow the shell integration consent record, not run location.
	record, decided, err := launcher.ReadShellIntegration(home)
	if err != nil {
		failures = append(failures, err)
	} else if decided && record.Enabled {
		if err := launcher.SyncShims(filepath.Join(home, ".local/share/fennec/shims"), executable, record.AgentMap(), searchPath); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
