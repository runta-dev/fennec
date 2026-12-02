package runta

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

type selectedRuntimeFile struct {
	Owner     string `json:"owner"`
	RuntimeID string `json:"runtime_id"`
}

func selectedRuntimePath(home string) string {
	name := "selected-cloud.json"
	if key := ActiveEnvironment(home).Key(); key != "" {
		name = "selected-cloud-" + key + ".json"
	}
	return filepath.Join(home, ".config", "fennec", name)
}

// LoadSelectedRuntime returns the locally chosen cloud computer ID for owner
// in the active environment, or "" when the default shared computer is active.
func LoadSelectedRuntime(home, owner string) string {
	if home == "" || owner == "" {
		return ""
	}
	data, err := os.ReadFile(selectedRuntimePath(home))
	if err != nil || len(data) > 4096 {
		return ""
	}
	var saved selectedRuntimeFile
	if json.Unmarshal(data, &saved) != nil || saved.Owner != owner {
		return ""
	}
	return strings.TrimSpace(saved.RuntimeID)
}

// SaveSelectedRuntime persists the chosen cloud computer ID for owner in the
// active environment. An empty runtimeID clears the selection back to default.
func SaveSelectedRuntime(home, owner, runtimeID string) error {
	if home == "" || owner == "" {
		return nil
	}
	path := selectedRuntimePath(home)
	runtimeID = strings.TrimSpace(runtimeID)
	if runtimeID == "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	raw, err := json.Marshal(selectedRuntimeFile{Owner: owner, RuntimeID: runtimeID})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "selected-cloud-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}
