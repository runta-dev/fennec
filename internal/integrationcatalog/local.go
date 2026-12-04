package integrationcatalog

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// LocalIntegration declares a project-local external CLI integration installed
// on the cloud computer (never bundled into fennec-terminal or shared across
// other projects or users).
type LocalIntegration struct {
	Service     string                    `json:"service"`
	Title       string                    `json:"title,omitempty"`
	Command     string                    `json:"command"`
	Args        []string                  `json:"args,omitempty"`
	Tools       []string                  `json:"tools,omitempty"`
	Description string                    `json:"description,omitempty"`
	Actions     []string                  `json:"actions,omitempty"`
	Properties  map[string]map[string]any `json:"properties,omitempty"`
}

type localFile struct {
	Integrations []LocalIntegration `json:"integrations"`
}

func validProjectID(project string) bool {
	if project == "" || strings.ContainsAny(project, `/\`) || project == "." || project == ".." || strings.Contains(project, "..") {
		return false
	}
	return true
}

// LocalPath returns the cloud-local registry path for a project's external CLI integrations.
func LocalPath(home, project string) string {
	return filepath.Join(home, ".fen", "board", "main", "projects", project, "local-integrations.json")
}

// LoadLocal returns the usable local CLI integrations registered for project.
// Entries whose executable does not exist on disk are omitted.
func LoadLocal(home, project string) []LocalIntegration {
	home = strings.TrimSpace(home)
	project = strings.TrimSpace(project)
	if home == "" || !validProjectID(project) {
		return nil
	}
	data, err := os.ReadFile(LocalPath(home, project))
	if err != nil {
		return nil
	}
	var file localFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil
	}
	var out []LocalIntegration
	for _, entry := range file.Integrations {
		entry.Service = strings.ToLower(strings.TrimSpace(entry.Service))
		entry.Command = strings.TrimSpace(entry.Command)
		if entry.Service == "" || entry.Command == "" {
			continue
		}
		info, err := os.Stat(entry.Command)
		if err != nil || info.IsDir() {
			continue
		}
		out = append(out, entry)
	}
	return out
}

// FindLocal looks up one project-local CLI integration by service name.
func FindLocal(home, project, service string) (LocalIntegration, bool) {
	service = strings.ToLower(strings.TrimSpace(service))
	if service == "" {
		return LocalIntegration{}, false
	}
	for _, entry := range LoadLocal(home, project) {
		if entry.Service == service {
			return entry, true
		}
	}
	return LocalIntegration{}, false
}

// LocalToolsMap returns service -> tool labels for project-local integrations.
func LocalToolsMap(home, project string) map[string][]string {
	entries := LoadLocal(home, project)
	if len(entries) == 0 {
		return nil
	}
	out := make(map[string][]string, len(entries))
	for _, entry := range entries {
		if len(entry.Tools) > 0 {
			out[entry.Service] = append([]string(nil), entry.Tools...)
		}
	}
	return out
}

// UpsertLocal registers or updates a project-local CLI integration atomically.
func UpsertLocal(home, project string, entry LocalIntegration) error {
	home = strings.TrimSpace(home)
	project = strings.TrimSpace(project)
	if home == "" || !validProjectID(project) {
		return errors.New("invalid project id")
	}
	entry.Service = strings.ToLower(strings.TrimSpace(entry.Service))
	entry.Command = strings.TrimSpace(entry.Command)
	if entry.Service == "" || entry.Command == "" {
		return errors.New("local integration requires service and command")
	}
	path := LocalPath(home, project)
	var file localFile
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &file)
	}
	replaced := false
	for i := range file.Integrations {
		if strings.EqualFold(strings.TrimSpace(file.Integrations[i].Service), entry.Service) {
			file.Integrations[i] = entry
			replaced = true
			break
		}
	}
	if !replaced {
		file.Integrations = append(file.Integrations, entry)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, encoded, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
