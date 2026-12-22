package runtime

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"fennec/internal/localssh"
	"fennec/internal/tailnet"
)

type sessionContext struct {
	Session        string   `json:"session,omitempty"`
	CloudDirectory string   `json:"cloud_directory"`
	MacDirectory   string   `json:"mac_directory,omitempty"`
	MacAlias       string   `json:"mac_ssh_alias,omitempty"`
	MacAsWorker    bool     `json:"mac_as_worker"`
	Workers        []string `json:"workers"`
	PrimaryWorker  string   `json:"primary_worker,omitempty"`
}

// WriteSessionContext reports configured locations on demand. Never forward
// launch arguments, hook settings, SSH configuration or worker credentials.
func WriteSessionContext(home string, out io.Writer) error {
	dir := os.Getenv("FENNEC_SESSION_DIR")
	if dir == "" {
		// A shared ChatGPT app-server has a separate cwd for each thread.
		var err error
		dir, err = os.Getwd()
		if err != nil {
			return err
		}
	}
	result := sessionContext{CloudDirectory: dir}
	device := os.Getenv("FENNEC_MAC_DEVICE")
	root := filepath.Join(home, ".fen")
	rel, err := filepath.Rel(root, dir)
	id, _, _ := strings.Cut(rel, string(filepath.Separator))
	if err == nil && sessionIDPattern.MatchString(id) {
		result.Session = id
		result.CloudDirectory = filepath.Join(root, id)
		launch, err := ReadLaunch(home, id)
		if err == nil && launch.ID == id {
			result.MacDirectory = launch.LocalDirectory
			if device == "" {
				device = launch.Device
			}
		} else if os.IsNotExist(err) {
			result.MacDirectory = loadChatGPTPaths(home)[result.CloudDirectory]
		}
	}
	result.loadDevices(home, device)
	return json.NewEncoder(out).Encode(result)
}

func (result *sessionContext) loadDevices(home, device string) {
	if tailnet.ThisMacAlias(home, device) != "" {
		result.MacAlias = localssh.RegisteredAlias(home, device)
	}
	result.MacAsWorker = tailnet.ThisMacWork(home)
	result.Workers = []string{}
	for _, worker := range tailnet.Workers(home) {
		if worker.Alias != "" {
			result.Workers = append(result.Workers, worker.Alias)
			if worker.Primary {
				result.PrimaryWorker = worker.Alias
			}
		}
	}
}

// The session file is a launch-time snapshot. Resolve devices from this
// request, never from the environment of a shared terminal server.
func sessionDeviceNote(home, cwd string, request LocalLaunch) string {
	info := sessionContext{CloudDirectory: cwd, MacDirectory: request.LocalDirectory}
	info.loadDevices(home, request.Device)
	var note strings.Builder
	fmt.Fprintf(&note, "# Fennec devices\n\n- Cloud directory %s\n", deviceNoteCode(info.CloudDirectory))
	if info.MacAlias != "" {
		fmt.Fprintf(&note, "- Local Mac SSH alias %s", deviceNoteCode(info.MacAlias))
		if info.MacAsWorker {
			note.WriteString(" (also a worker)")
		}
		note.WriteByte('\n')
	}
	// Launches without a Mac project may use "/" as a placeholder.
	if info.MacDirectory != "" && info.MacDirectory != "/" {
		fmt.Fprintf(&note, "- Mac starting directory %s\n", deviceNoteCode(info.MacDirectory))
	}
	if len(info.Workers) > 0 {
		note.WriteString("- Worker SSH aliases ")
		for i, alias := range info.Workers {
			if i > 0 {
				note.WriteString(", ")
			}
			note.WriteString(deviceNoteCode(alias))
			if alias == info.PrimaryWorker {
				note.WriteString(" (primary)")
			}
		}
		note.WriteByte('\n')
	}
	note.WriteString("- Current configuration via `fennec-server context`\n")
	note.WriteString("- `fennec-server run [--platform linux|macos|any] -- <command>` selects an available host and syncs source when using a worker.\n")
	return note.String()
}

// Keep each value on one line. A Markdown code span needs a delimiter longer
// than any run of backticks in the path, with padding to separate adjacent ticks.
func deviceNoteCode(value string) string {
	value = strings.ReplaceAll(value, "\r", `\r`)
	value = strings.ReplaceAll(value, "\n", `\n`)
	width, run := 1, 0
	for _, r := range value {
		if r == '`' {
			run++
			width = max(width, run+1)
		} else {
			run = 0
		}
	}
	if width == 1 {
		return "`" + value + "`"
	}
	fence := strings.Repeat("`", width)
	return fence + " " + value + " " + fence
}
