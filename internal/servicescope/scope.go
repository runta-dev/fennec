package servicescope

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
)

type Scope struct {
	User      string
	Workspace string
	Home      string
	Storage   string
}

var identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,127}$`)

func Default(home string) Scope {
	return Scope{User: "default", Workspace: "default", Home: home, Storage: filepath.Join(home, ".fen")}
}

func Open(root, user, workspace string) (Scope, error) {
	if !filepath.IsAbs(root) || !identifier.MatchString(user) || !identifier.MatchString(workspace) {
		return Scope{}, errors.New("invalid service scope")
	}
	home := filepath.Join(root, "users", user, "workspaces", workspace)
	storage := filepath.Join(root, "workspaces", workspace)
	for _, target := range []string{home, storage} {
		for directory := target; ; directory = filepath.Dir(directory) {
			info, err := os.Lstat(directory)
			if err == nil && (!info.IsDir() || info.Mode()&os.ModeSymlink != 0) {
				return Scope{}, errors.New("service scope must contain only directories")
			}
			if err != nil && !os.IsNotExist(err) {
				return Scope{}, err
			}
			if directory == filepath.Dir(directory) {
				break
			}
		}
		if err := os.MkdirAll(target, 0700); err != nil {
			return Scope{}, err
		}
		info, err := os.Stat(target)
		if err != nil {
			return Scope{}, err
		}
		if info.Mode().Perm()&0077 != 0 {
			return Scope{}, errors.New("service scope must be private")
		}
	}
	return Scope{User: user, Workspace: workspace, Home: home, Storage: storage}, nil
}

func (scope Scope) Key() string { return scope.User + "/" + scope.Workspace }
