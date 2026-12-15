package cli

import (
	"fennec/internal/launcher"
	"os"
	"path/filepath"
)

func legacyEntriesDiagnosticPath(home string) string {
	return filepath.Join(home, ".config/fennec/diagnostics/legacy-entries.json")
}

// migrateLegacyEntries restores any 0.5.x managed entry wrappers on startup.
// Entries whose restoration fails stay untouched and are recorded so doctor
// can report them; the diagnostic file is removed once no failures remain.
func migrateLegacyEntries(home string, entries []string) error {
	failed := map[string]string{}
	for _, entry := range entries {
		if err := launcher.UninstallEntry(entry); err != nil {
			failed[entry] = err.Error()
		}
	}
	path := legacyEntriesDiagnosticPath(home)
	if len(failed) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return writePublicJSON(path, map[string]any{"failed": failed})
}
