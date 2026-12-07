package agylog

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

var bindingSession = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

var ErrUnavailable = errors.New("agy conversation identity unavailable")

type Binding struct {
	Conversation string `json:"conversation"`
	Directory    string `json:"directory"`
	Origin       string `json:"origin"`
	Terminal     string `json:"terminal,omitempty"`
}

func Resolve(home, cwd, session, terminal string) (Binding, error) {
	if !bindingSession.MatchString(session) || !filepath.IsAbs(cwd) {
		return Binding{}, fmt.Errorf("invalid agy session identity")
	}
	cwd = filepath.Clean(cwd)
	path := bindingPath(home, session)
	data, err := os.ReadFile(path)
	if err == nil {
		var binding Binding
		if json.Unmarshal(data, &binding) != nil || !conversationID.MatchString(binding.Conversation) || binding.Directory != cwd || binding.Origin == "" || !ownsTranscript(home, binding.Conversation, []string{binding.Origin, binding.Terminal}) {
			return Binding{}, fmt.Errorf("refusing mismatched agy binding for session %s", session)
		}
		return binding, nil
	}
	if !os.IsNotExist(err) {
		return Binding{}, err
	}
	id, _, err := newest(home, cwd, session, terminal)
	if err != nil {
		return Binding{}, err
	}
	if id == "" {
		return Binding{}, fmt.Errorf("%w for session %s", ErrUnavailable, session)
	}
	binding := Binding{Conversation: id, Directory: cwd, Origin: session, Terminal: terminal}
	return binding, Save(home, session, binding)
}

func bindingPath(home, session string) string {
	return filepath.Join(home, ".local/fennec/agy-sessions", session+".json")
}

func Save(home, session string, binding Binding) error {
	if !bindingSession.MatchString(session) || !conversationID.MatchString(binding.Conversation) || !filepath.IsAbs(binding.Directory) || binding.Origin == "" || !ownsTranscript(home, binding.Conversation, []string{binding.Origin, binding.Terminal}) {
		return fmt.Errorf("refusing unverified agy binding for session %s", session)
	}
	path := bindingPath(home, session)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(binding)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".binding-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Link(file.Name(), path); err != nil {
		if !os.IsExist(err) {
			return err
		}
		existing, readErr := os.ReadFile(path)
		var previous Binding
		if readErr != nil || json.Unmarshal(existing, &previous) != nil || previous != binding {
			return fmt.Errorf("refusing to replace agy binding for session %s", session)
		}
	}
	return nil
}
