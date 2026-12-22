package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"fennec/internal/agylog"
)

// ErrResumeUnavailable means the earlier session left no conversation to
// resume, e.g. its agent never started a turn (FEN-11).
var ErrResumeUnavailable = errors.New("the previous conversation is not available to resume")

// ResumeArguments resolves a conversation within its original session directory.
// Never use an agent's global latest conversation as a fallback.
func ResumeArguments(agentHome, agent, directory, launchID, executable string) (*SessionImport, []string, error) {
	args := []string{"--continue"}
	if agent == "codex" {
		args = []string{"resume", "--last"}
	}
	bundle, args, err := CollectLocalSession(agentHome, agent, directory, launchID, args, executable)
	if err != nil {
		return nil, nil, err
	}
	if bundle == nil {
		return nil, nil, ErrResumeUnavailable
	}
	return bundle, args, nil
}

func (runtime *LocalRuntime) resumeArguments(request *LocalLaunch, executable string) ([]string, string, error) {
	id := request.ResumeFrom
	seen := map[string]bool{}
	for {
		if seen[id] || !sessionIDPattern.MatchString(id) {
			return nil, "", fmt.Errorf("invalid resume history")
		}
		seen[id] = true
		data, err := os.ReadFile(filepath.Join(runtime.Home, ".local/fennec/launches", id+".json"))
		if os.IsNotExist(err) {
			// That session never launched, so it has no conversation.
			return nil, "", ErrResumeUnavailable
		}
		if err != nil {
			return nil, "", err
		}
		var previous LocalLaunch
		if err := json.Unmarshal(data, &previous); err != nil {
			return nil, "", fmt.Errorf("previous session launch record is invalid: %w", err)
		}
		if previous.Agent != request.Agent || previous.ID != id {
			return nil, "", fmt.Errorf("previous session does not match this agent")
		}
		if request.Agent == "agy" {
			cwd := filepath.Join(runtime.Home, ".fen", id)
			binding, err := agylog.Resolve(runtime.Home, cwd, id, "")
			if err != nil {
				if errors.Is(err, agylog.ErrUnavailable) {
					return nil, "", fmt.Errorf("%w: %v", ErrResumeUnavailable, err)
				}
				return nil, "", err
			}
			if err := agylog.Save(runtime.Home, request.ID, binding); err != nil {
				return nil, "", err
			}
			if previous.Device != "" {
				request.Device = previous.Device
			}
			return append([]string{"--conversation", binding.Conversation}, request.Arguments...), cwd, nil
		}
		if previous.Device != "" {
			request.Device = previous.Device
		}
		if previous.ResumeFrom == "" {
			cwd := filepath.Join(runtime.Home, ".fen", id)
			_, args, err := ResumeArguments(cloudAgentHome(runtime.Home, request.Agent), request.Agent, cwd, request.ID, executable)
			if err != nil {
				return nil, "", err
			}
			return append(args, request.Arguments...), cwd, nil
		}
		id = previous.ResumeFrom
	}
}
