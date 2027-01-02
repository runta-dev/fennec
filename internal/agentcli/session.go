package agentcli

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"

	"fennec/internal/agent"
	"fennec/internal/runtime"
	"fennec/internal/sessionid"
)

// Do not print Herdr records, launch arguments or unrelated labels.
type session struct {
	ID       string `json:"session_id"`
	Address  string `json:"address"`
	Agent    string `json:"agent"`
	State    string `json:"state"`
	Status   string `json:"status,omitempty"`
	Title    string `json:"title,omitempty"`
	Cwd      string `json:"cwd,omitempty"`
	ExitCode *int   `json:"exit_code,omitempty"`
}

func summary(t runtime.LocalTerminal) session {
	s := session{ID: t.ID, Address: t.Address, Agent: t.Agent, State: t.State, Title: t.Title, Cwd: t.Cwd, ExitCode: t.ExitCode}
	if json.Unmarshal(t.Status, &s.Status) != nil {
		var report struct{ State string }
		_ = json.Unmarshal(t.Status, &report)
		s.Status = report.State
	}
	return s
}

var localAddress = regexp.MustCompile(`^t[0-9a-z]+$`)

func interactive(t runtime.LocalTerminal) bool {
	return sessionid.Valid(t.Labels["fennec.session"]) && slices.Contains(agent.CloudAgentIDs(), t.Labels["fennec.agent"]) &&
		t.Labels[runtime.LoginLabel] == "" && t.Labels[runtime.BackgroundLabel] == "" &&
		localAddress.MatchString(t.Address) && !runtime.IsCodexAppServerAddress(t.Address)
}

// Single-session lookups include finished terminals, so stopping twice is
// safe and a watcher can see the exit. Never forward an address from argv.
func list(ctx context.Context, r *runtime.LocalRuntime, id string) ([]session, error) {
	params := map[string]any{}
	if id != "" {
		params["all"] = true
		params["labels"] = map[string]string{"fennec.session": id}
	}
	raw, err := r.Query(ctx, "terminal.list", params)
	if err != nil {
		return nil, err
	}
	var listing struct {
		Terminals []runtime.LocalTerminal `json:"terminals"`
	}
	if len(raw) > 4<<20 || json.Unmarshal(raw, &listing) != nil || listing.Terminals == nil {
		return nil, errors.New("invalid terminal listing")
	}
	result := []session{}
	for _, t := range listing.Terminals {
		t.ID, t.Agent = t.Labels["fennec.session"], t.Labels["fennec.agent"]
		if !interactive(t) || id != "" && t.ID != id || id == "" && t.State != "live" {
			continue
		}
		result = append(result, summary(t))
	}
	return result, nil
}

func (s session) refresh(ctx context.Context, r *runtime.LocalRuntime) (session, error) {
	t, err := r.Terminal(ctx, s.Address, s.ID)
	if err != nil {
		return session{}, err
	}
	if !interactive(t) || t.Address != s.Address || t.Agent != s.Agent {
		return session{}, errors.New("agent session changed")
	}
	return summary(t), nil
}

type submission struct {
	session
	Input struct {
		Command string  `json:"command"`
		Status  string  `json:"status,omitempty"`
		Turn    *uint64 `json:"turn"`
		Started *bool   `json:"started"`
	} `json:"input"`
}

func send(ctx context.Context, r *runtime.LocalRuntime, s session, command, text string) (submission, error) {
	var result submission
	s, err := s.refresh(ctx, r)
	if err != nil {
		return result, err
	}
	if s.State != "live" {
		return result, errors.New("agent session is not live")
	}
	// Herdr checks "if" inside its input queue, after any human draft.
	// Only idle and working are legal conditions. A completed turn may
	// report done, and some agents never report an activity state.
	params := map[string]any{"terminal": s.Address, "text": text}
	switch {
	case s.Status == "blocked":
		return result, errors.New("agent needs input, inspect the screen with agent read")
	case command == "steer":
		params["if"] = "working"
	case s.Status == "working":
		return result, errors.New("agent is working, use agent steer to guide the current turn")
	case s.Status == "idle":
		params["if"] = "idle"
	}
	raw, err := r.Query(ctx, "terminal.send", params)
	if kind := runtime.HerdrRefusalKind(err); kind != "" {
		if kind == "status_mismatch" {
			return result, errors.New("no input sent, follow-up needs an idle agent and steer needs a working agent")
		}
		return result, err
	}
	if err != nil || json.Unmarshal(raw, &result.Input) != nil || result.Input.Turn == nil {
		return result, errors.New("input outcome unknown, inspect the session before retrying")
	}
	if result.Input.Started != nil && !*result.Input.Started {
		return result, errors.New("input was typed but the turn did not start, inspect the screen before retrying")
	}
	// Herdr reports status at submission. It may already have changed
	// by the time we get the receipt, so keep it with the input.
	s.Status = ""
	result.session = s
	result.Input.Command = command
	return result, nil
}
