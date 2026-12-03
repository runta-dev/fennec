package agentpath

import (
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// maxLogBytes: a log already this large is left alone.
const maxLogBytes = 256 * 1024

// Now is the clock of the log line; tests replace it.
var Now = time.Now

// Record is one line of agent-path.log. It is written only when a launch
// needed the augmented PATH, so normal launches write nothing. It holds
// absolute paths and the source tag, never environment values.
type Record struct {
	Time       string `json:"time"`
	Caller     string `json:"caller"`
	Agent      string `json:"agent"`
	Resolved   string `json:"resolved,omitempty"`
	PathSource string `json:"path_source"`
	NotFound   bool   `json:"not_found,omitempty"`
}

// LogPath is where AppendLog writes for the user at home.
func LogPath(home string) string {
	return filepath.Join(home, ".config", "fennec", "logs", "agent-path.log")
}

// AppendLog adds one JSON line to agent-path.log. It is best effort: any
// failure is dropped, and nothing is ever written to stdout or stderr, which
// belong to the agent's terminal.
func AppendLog(home string, rec Record) {
	if !filepath.IsAbs(home) {
		return
	}
	if rec.Time == "" {
		rec.Time = Now().UTC().Format(time.RFC3339)
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return
	}
	path := LogPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || info.Size() > maxLogBytes {
		return
	}
	file.Write(append(line, '\n'))
}
