package setup

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

var terminalBuildName = regexp.MustCompile(`^[0-9a-f]{64}$`)

func PruneTerminalBinaries(home string) error {
	return pruneTerminalBinaries(home, "/proc", time.Now())
}

func pruneTerminalBinaries(home, proc string, now time.Time) error {
	current, err := filepath.EvalSymlinks(filepath.Join(home, ".local/fennec/bin/fennec-server"))
	if err != nil {
		return err
	}
	keep := map[string]bool{filepath.Dir(current): true}
	// An older Mac may have activated a different build for its own clients.
	if legacy, err := filepath.EvalSymlinks(filepath.Join(home, ".local/fennec/bin/fennec-terminal")); err == nil {
		keep[filepath.Dir(legacy)] = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	processes, err := os.ReadDir(proc)
	if err != nil {
		return err
	}
	for _, process := range processes {
		if !process.IsDir() || process.Name()[0] < '0' || process.Name()[0] > '9' {
			continue
		}
		executable, err := os.Readlink(filepath.Join(proc, process.Name(), "exe"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		keep[filepath.Dir(executable)] = true
	}
	root := filepath.Join(home, ".local/fennec/terminal")
	builds, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, build := range builds {
		path := filepath.Join(root, build.Name())
		if !build.IsDir() || !terminalBuildName.MatchString(build.Name()) || keep[path] {
			continue
		}
		info, err := build.Info()
		if err != nil {
			return err
		}
		if now.Sub(info.ModTime()) < time.Hour {
			continue
		}
		if err := os.RemoveAll(path); err != nil {
			return err
		}
	}
	return nil
}
