package runtime

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"fennec/internal/localssh"
	"fennec/internal/tailnet"
)

// WriteSessionContext reports configured locations on demand. Never forward
// launch arguments, hook settings, SSH configuration or worker credentials.
func WriteSessionContext(home string, out io.Writer) error {
	var result struct {
		Session        string   `json:"session,omitempty"`
		CloudDirectory string   `json:"cloud_directory"`
		MacDirectory   string   `json:"mac_directory,omitempty"`
		MacAlias       string   `json:"mac_ssh_alias,omitempty"`
		MacAsWorker    bool     `json:"mac_as_worker"`
		Workers        []string `json:"workers"`
		PrimaryWorker  string   `json:"primary_worker,omitempty"`
	}
	dir := os.Getenv("FENNEC_SESSION_DIR")
	if dir == "" {
		// A shared ChatGPT app-server has a separate cwd for each thread.
		var err error
		dir, err = os.Getwd()
		if err != nil {
			return err
		}
	}
	result.CloudDirectory = dir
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
	return json.NewEncoder(out).Encode(result)
}
