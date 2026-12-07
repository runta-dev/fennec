package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Workspace is a persistent, isolated working directory aligned with Fenbase
// (FEN-1130, FEN-1133). Every existing project migrates losslessly to a
// workspace with its immutable ID, channel history, threads and settings.
type Workspace = Project

// WorkspaceLabel is the terminal label naming the workspace a session or
// thread belongs to. ProjectLabel is still emitted alongside it for iOS and
// older clients.
const WorkspaceLabel = "fennec.workspace"

// StarterWorkspaceID is the starter workspace created for an empty board.
const StarterWorkspaceID = StarterProjectID

// NameTaken is the error code when another live workspace already uses the
// requested name (globally unique workspace names, aligned with Fenbase).
const NameTaken = "name_taken"

// ErrNameTaken refuses a workspace name already used by another live workspace.
var ErrNameTaken = fmt.Errorf("%w: another workspace already uses this name", ErrConflict)

// WorkspaceDir returns the persistent shared directory for workspace id
// (~/.fen/workspaces/<id>). Disk paths always use the immutable ID, never the
// mutable display name.
func (s Store) WorkspaceDir(id string) string {
	if s.WorkspacePath != "" && projectID.MatchString(id) {
		return s.WorkspacePath
	}
	if s.Home == "" || !projectID.MatchString(id) {
		return ""
	}
	return filepath.Join(s.Home, ".fen", "workspaces", id)
}

// EnsureWorkspaceDir creates the persistent, isolated working directory for
// workspace id if it does not exist yet and verifies it is not a symlink.
func (s Store) EnsureWorkspaceDir(id string) (string, error) {
	if !projectID.MatchString(id) {
		return "", ErrInvalid
	}
	if s.Home == "" {
		return "", nil
	}
	root := filepath.Join(s.Home, ".fen", "workspaces")
	if s.WorkspacePath != "" {
		root = filepath.Dir(s.WorkspacePath)
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	if info, err := os.Lstat(root); err != nil || !info.IsDir() {
		return "", fmt.Errorf("workspaces root must be a directory")
	}
	dir := s.WorkspaceDir(id)
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return "", fmt.Errorf("workspace directory must not be a symlink")
	}
	return dir, nil
}

// NormalizeWorkspacePath maps /v1/workspaces... paths (and workspace= query on
// /v1/skills) onto the underlying /v1/projects... routes so new workspace API
// callers work seamlessly with existing replicas and older cloud builds.
func NormalizeWorkspacePath(path string) string {
	base, query, hasQuery := strings.Cut(path, "?")
	switch {
	case base == "/v1/workspaces":
		base = "/v1/projects"
	case strings.HasPrefix(base, "/v1/workspaces/"):
		base = "/v1/projects/" + strings.TrimPrefix(base, "/v1/workspaces/")
	case base == "/v1/skills" && hasQuery && !strings.Contains(query, "project="):
		query = strings.Replace(query, "workspace=", "project=", 1)
	}
	if hasQuery {
		return base + "?" + query
	}
	return base
}

func (s Store) nameTaken(name, exceptID string) (bool, error) {
	want := strings.ToLower(strings.TrimSpace(name))
	if want == "" {
		return false, nil
	}
	entries, err := os.ReadDir(filepath.Join(s.root(), "projects"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !projectID.MatchString(entry.Name()) || entry.Name() == exceptID {
			continue
		}
		p, err := s.Project(entry.Name())
		if err != nil {
			continue
		}
		if strings.ToLower(strings.TrimSpace(p.Name)) == want {
			return true, nil
		}
	}
	return false, nil
}

// Workspaces returns all live workspaces in display order.
func (s Store) Workspaces() ([]Workspace, error) { return s.Projects() }

// Workspace returns one workspace by its immutable ID.
func (s Store) Workspace(id string) (Workspace, error) { return s.Project(id) }

// CreateWorkspace creates a workspace and provisions its persistent directory.
func (s Store) CreateWorkspace(w Workspace) (Workspace, error) { return s.CreateProject(w) }

// UpdateWorkspace applies a partial settings change to a workspace.
func (s Store) UpdateWorkspace(id string, change json.RawMessage) (Workspace, error) {
	return s.UpdateProject(id, change)
}

// ArchiveWorkspace archives or unarchives a workspace without deleting data.
func (s Store) ArchiveWorkspace(id string, archived bool) (Workspace, error) {
	return s.ArchiveProject(id, archived)
}

// ReorderWorkspaces saves the sidebar display order for workspaces.
func (s Store) ReorderWorkspaces(order []string) ([]Workspace, error) {
	return s.ReorderProjects(order)
}
