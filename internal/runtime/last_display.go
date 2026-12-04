package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
)

// A thread agent starts with nobody attached, so herdr-core would answer its
// OSC 10/11 color queries with Ghostty's dark defaults and Codex would draw a
// dark composer under a light theme (FEN-33). The terminal stream server keeps
// the colors the user's terminal last reported here, and launches pass them as
// herdr-core's "display".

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
