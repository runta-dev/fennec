package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
)

// A session can start before a terminal attaches. Pass its last reported
// colors to herdr-core so OSC 10/11 queries match the terminal theme.

// LastDisplayFile is where those colors are kept.
func LastDisplayFile(home string) string {
	return filepath.Join(home, ".local/fennec/last-display.json")
}

var displayColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// LastDisplay returns the recorded colors in terminal.run's "display" shape,
// or nil when no viewer has reported any.
func LastDisplay(home string) map[string]any {
	data, err := os.ReadFile(LastDisplayFile(home))
	if err != nil {
		return nil
	}
	var facts struct {
		Foreground string `json:"foreground"`
		Background string `json:"background"`
		Cursor     string `json:"cursor"`
	}
	if json.Unmarshal(data, &facts) != nil || !displayColor.MatchString(facts.Background) || !displayColor.MatchString(facts.Foreground) {
		return nil
	}
	display := map[string]any{"fg": facts.Foreground, "bg": facts.Background}
	if displayColor.MatchString(facts.Cursor) {
		display["cursor"] = facts.Cursor
	}
	return display
}
