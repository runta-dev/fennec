//go:build linux

package diskguard

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func defaultActivePaths() []string {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		p = filepath.Clean(p)
		if p == "" || p == "." || p == "/" || seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		pidDir := filepath.Join("/proc", e.Name())
		if cwd, err := os.Readlink(filepath.Join(pidDir, "cwd")); err == nil {
			add(cwd)
		}
		if exe, err := os.Readlink(filepath.Join(pidDir, "exe")); err == nil {
			add(strings.TrimSuffix(exe, " (deleted)"))
		}
		fds, err := os.ReadDir(filepath.Join(pidDir, "fd"))
		if err != nil {
			continue
		}
		for _, fd := range fds {
			if target, err := os.Readlink(filepath.Join(pidDir, "fd", fd.Name())); err == nil && strings.HasPrefix(target, "/") {
				add(strings.TrimSuffix(target, " (deleted)"))
			}
		}
	}
	return out
}

func defaultProcRunning(names ...string) bool {
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join("/proc", e.Name(), "comm"))
		if err != nil {
			continue
		}
		comm := strings.TrimSpace(string(data))
		if want[comm] {
			return true
		}
	}
	return false
}
