package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// State is what earlier passes did, so a failure is handled once and each
// failure has one thread.
type State struct {
	// Runs: nightly run id → how handling it went.
	Runs map[string]*RunState `json:"runs"`
	// Threads: per-test signature → the thread that owns the failure (the
	// commit's thread, or the one filed for it).
	Threads map[string]int `json:"threads"`
	// Sent: "<sig>@<first bad>" → when that thread was told, so the same
	// finding is not sent twice.
	Sent map[string]time.Time `json:"sent"`
	// Flaky: per-test signature → how often it was found flaky.
	Flaky map[string]*FlakyState `json:"flaky"`
	// RunThreads: nightly run id → the one thread that covers the run's
	// failures that were not sent to a commit's thread.
	RunThreads map[string]int `json:"run_threads,omitempty"`
	// FlakyThread: the one thread that collects flaky failures.
	FlakyThread int `json:"flaky_thread,omitempty"`
}

type RunState struct {
	Attempts int       `json:"attempts"`
	Done     bool      `json:"done"`
	At       time.Time `json:"at"`
}

type FlakyState struct {
	Count int       `json:"count"`
	First time.Time `json:"first"`
	Last  time.Time `json:"last"`
	Runs  []string  `json:"runs"`
	// Told: the flaky thread already lists it.
	Told bool `json:"told"`
}

func LoadState(path string) (*State, error) {
	s := &State{}
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if len(data) > 0 {
		if err := json.Unmarshal(data, s); err != nil {
			return nil, err
		}
	}
	if s.Runs == nil {
		s.Runs = map[string]*RunState{}
	}
	if s.Threads == nil {
		s.Threads = map[string]int{}
	}
	if s.Sent == nil {
		s.Sent = map[string]time.Time{}
	}
	if s.RunThreads == nil {
		s.RunThreads = map[string]int{}
	}
	if s.Flaky == nil {
		s.Flaky = map[string]*FlakyState{}
	}
	return s, nil
}

func (s *State) Save(path string) error {
	data, err := json.MarshalIndent(s, "", " ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
