package board

import (
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strconv"
)

type AgendaUpdate struct {
	Available bool   `json:"available"`
	Before    string `json:"before,omitempty"`
	After     string `json:"after,omitempty"`
}

type agendaUpdateVersions struct {
	Before string `json:"before"`
	After  string `json:"after"`
}

func (s Store) agendaSnapshotPath(project, version string) string {
	return filepath.Join(s.MainDir(project), "agenda", "versions", version+".md")
}

func (s Store) agendaUpdatePath(project string, id int) string {
	return filepath.Join(s.MainDir(project), "agenda", "updates", strconv.Itoa(id)+".json")
}

func (s Store) saveAgendaSnapshot(project, version, body string) error {
	path := s.agendaSnapshotPath(project, version)
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return writeAtomic(path, []byte(body))
}

func (s Store) MainAgendaUpdate(project string, id int) (AgendaUpdate, error) {
	if _, err := s.Project(project); err != nil {
		return AgendaUpdate{}, err
	}
	if id < 1 {
		return AgendaUpdate{}, ErrInvalid
	}
	var versions agendaUpdateVersions
	if err := readJSON(s.agendaUpdatePath(project, id), &versions); err != nil {
		if errors.Is(err, ErrNotFound) {
			return AgendaUpdate{}, nil
		}
		return AgendaUpdate{}, err
	}
	read := func(version string) (string, error) {
		if _, err := hex.DecodeString(version); err != nil || len(version) != 64 {
			return "", ErrInvalid
		}
		data, err := os.ReadFile(s.agendaSnapshotPath(project, version))
		return string(data), err
	}
	before, beforeErr := read(versions.Before)
	after, afterErr := read(versions.After)
	for _, err := range []error{beforeErr, afterErr} {
		if errors.Is(err, os.ErrNotExist) {
			return AgendaUpdate{}, nil
		}
		if err != nil {
			return AgendaUpdate{}, err
		}
	}
	return AgendaUpdate{Available: true, Before: before, After: after}, nil
}
