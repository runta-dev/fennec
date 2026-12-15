package launcher

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

const ShellIntegrationVersion = 1

// ShellIntegrationRecord is ~/.config/fennec/shell-integration.json. Absent = undecided.
type ShellIntegrationRecord struct {
	Version       int      `json:"version"`
	Enabled       bool     `json:"enabled"`
	Agents        []string `json:"agents"`
	Source        string   `json:"source"`
	DecidedAt     string   `json:"decided_at"`
	NoticePending bool     `json:"notice_pending"`
}

func ShellIntegrationPath(home string) string {
	return filepath.Join(home, ".config/fennec/shell-integration.json")
}

func AllSupportedAgents() []string {
	ids := make([]string, 0, len(Supported))
	for id := range Supported {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (r ShellIntegrationRecord) AgentMap() map[string]bool {
	out := map[string]bool{}
	if !r.Enabled {
		return out
	}
	agents := r.Agents
	if len(agents) == 0 {
		agents = AllSupportedAgents()
	}
	for _, id := range agents {
		if Supported[id] {
			out[id] = true
		}
	}
	return out
}

func ReadShellIntegration(home string) (ShellIntegrationRecord, bool, error) {
	if !filepath.IsAbs(home) {
		return ShellIntegrationRecord{}, false, fmt.Errorf("absolute home required")
	}
	data, err := os.ReadFile(ShellIntegrationPath(home))
	if os.IsNotExist(err) {
		return ShellIntegrationRecord{}, false, nil
	}
	if err != nil {
		return ShellIntegrationRecord{}, false, err
	}
	var rec ShellIntegrationRecord
	if len(data) > 65536 || json.Unmarshal(data, &rec) != nil {
		return ShellIntegrationRecord{}, false, fmt.Errorf("invalid shell integration configuration")
	}
	if rec.Agents == nil {
		rec.Agents = []string{}
	}
	return rec, true, nil
}

func WriteShellIntegration(home string, rec ShellIntegrationRecord) error {
	if !filepath.IsAbs(home) {
		return fmt.Errorf("absolute home required")
	}
	path := ShellIntegrationPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	rec.Version = ShellIntegrationVersion
	if rec.Agents == nil {
		rec.Agents = []string{}
	}
	if rec.DecidedAt == "" {
		rec.DecidedAt = time.Now().UTC().Format(time.RFC3339)
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(data, '\n'), 0600)
}

// MigrateShellIntegration records legacy rc/shim installs once as enabled with
// source "migrated" and notice_pending=true. Never modifies takeover.json.
func MigrateShellIntegration(home string) (bool, error) {
	if _, decided, err := ReadShellIntegration(home); err != nil || decided {
		return false, err
	}
	entries, _ := os.ReadDir(filepath.Join(home, ".local/share/fennec/shims"))
	if len(RecordedShellFiles(home)) == 0 && len(entries) == 0 {
		return false, nil
	}
	err := WriteShellIntegration(home, ShellIntegrationRecord{
		Version: ShellIntegrationVersion, Enabled: true, Agents: AllSupportedAgents(),
		Source: "migrated", DecidedAt: time.Now().UTC().Format(time.RFC3339), NoticePending: true,
	})
	return err == nil, err
}
