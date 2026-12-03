package runtime

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Launched reports whether a cloud session was ever launched: Launch records it
// before starting the terminal.
func (runtime *LocalRuntime) Launched(session string) bool {
	if !sessionIDPattern.MatchString(session) {
		return false
	}
	_, err := os.Stat(filepath.Join(runtime.Home, ".local/fennec/launches", session+".json"))
	return err == nil
}

// ReadLaunch loads the durable launch record for a cloud session.
func ReadLaunch(home, session string) (LocalLaunch, error) {
	if !sessionIDPattern.MatchString(session) {
		return LocalLaunch{}, fmt.Errorf("invalid session identity")
	}
	data, err := os.ReadFile(filepath.Join(home, ".local/fennec/launches", session+".json"))
	if err != nil {
		return LocalLaunch{}, err
	}
	var launch LocalLaunch
	if err := json.Unmarshal(data, &launch); err != nil {
		return LocalLaunch{}, fmt.Errorf("previous session launch record is invalid: %w", err)
	}
	return launch, nil
}
