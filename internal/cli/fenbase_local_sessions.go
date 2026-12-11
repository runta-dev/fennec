package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/agentcmd"
	"fennec/internal/board"
	"fennec/internal/control"
	"fennec/internal/fenbaselink"
	"fennec/internal/launcher"
	r "fennec/internal/runtime"
	"fennec/internal/sessionid"
	"fennec/internal/setup"
	"fennec/internal/threadrunner"
	"os"
	"path/filepath"
	"strings"
)

// Reuse the Mac's resident terminal core. Labels fence every lookup by the
// selected Fenbase context; a local choice never falls through to Runta.
func (h *fenbaseControl) localCore() *boardLocalCore {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.fenbaseLocalCore == nil {
		life := h.ctx
		if life == nil {
			life = context.Background()
		}
		h.fenbaseLocalCore = &boardLocalCore{lifetime: life}
	}
	return h.fenbaseLocalCore
}
func (h *fenbaseControl) localFenbaseTerminals(ctx context.Context, runtimeID string) ([]r.LocalTerminal, error) {
	core := h.localCore()
	if _, ok := core.available(); !ok {
		return nil, nil
	}
	raw, err := core.call(ctx, "terminal.list", map[string]any{"all": true})
	if err != nil {
		return nil, err
	}
	var list struct {
		Terminals []r.LocalTerminal `json:"terminals"`
	}
	if err = json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	result := []r.LocalTerminal{}
	for _, t := range list.Terminals {
		if t.Labels["fennec.fenbase"] == runtimeID {
			t.ID = t.Labels["fennec.session"]
			t.Agent = t.Labels["fennec.agent"]
			result = append(result, t)
		}
	}
	return result, nil
}
func (h *fenbaseControl) startLocalFenbase(ctx context.Context, link *fenbaselink.Link, runtimeID, agent, model, message string) (any, error) {
	if !launcher.Supported[agent] {
		return nil, &control.Fault{Code: "not_supported", Message: "This agent does not support local CLI sessions"}
	}

	var state setup.NativeModelState
	if err := link.Call(ctx, "model.get", "", map[string]string{"agent": agent}, &state); err != nil {
		return nil, err
	}
	if model == "" {
		model = state.Model
	}
	launch, _, err := threadrunner.LaunchArguments(board.Project{}, board.Request{Agent: agent, Model: model, Effort: state.Effort}, agent)
	if err != nil {
		return nil, err
	}
	id, err := sessionid.Allocate(h.home)
	if err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	directory := filepath.Join(h.home, ".fen", "fenbase-sessions", id)
	if err = os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	args := []string{exe, "local-agent", agent}
	args = append(args, agentcmd.NoUpdateArguments(agent)...)
	args = append(args, launch...)
	if message != "" {
		args = append(args, message)
	}
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/zsh"
	}
	argv := append([]string{shell, "-lc", `exec "$@"`, "fenbase-session"}, args...)
	labels := map[string]string{"fennec.session": id, "fennec.agent": agent, "fennec.fenbase": runtimeID, "fennec.source": "fenbase", "fennec.location": "local"}
	env := map[string]string{"TERM": "xterm-256color"}
	for _, entry := range agentcmd.NoUpdateEnvironment(agent) {
		key, value, _ := strings.Cut(entry, "=")
		env[key] = value
	}
	raw, err := h.localCore().call(ctx, "terminal.run", map[string]any{"argv": argv, "cwd": directory, "env": env, "labels": labels, "size": map[string]int{"cols": 120, "rows": 40}})
	if err != nil {
		return nil, err
	}
	var terminal r.LocalTerminal
	if json.Unmarshal(raw, &terminal) != nil || terminal.Address == "" {
		return nil, errors.New("local launch was not confirmed")
	}
	h.recordSessionOwner(id, runtimeID)
	h.notifyChanged()
	return map[string]string{"session_id": id, "runtime_id": runtimeID, "location": "local", "address": terminal.Address}, nil
}
func (h *fenbaseControl) localFenbaseOperation(ctx context.Context, runtimeID, operation string, raw json.RawMessage) (any, bool, error) {
	var params struct {
		SessionID string `json:"session_id"`
		Text      string `json:"text"`
	}
	if json.Unmarshal(raw, &params) != nil || params.SessionID == "" {
		return nil, false, nil
	}
	terminals, err := h.localFenbaseTerminals(ctx, runtimeID)
	if err != nil {
		return nil, true, err
	}
	for _, terminal := range terminals {
		if terminal.ID != params.SessionID {
			continue
		}
		input := map[string]any{"terminal": terminal.Address}
		var method string
		switch operation {
		case "stop":
			method = "terminal.kill"
		case "read":
			method = "terminal.read"
			input["lines"] = 200
		case "send":
			if params.Text == "" || len(params.Text) > 1<<20 {
				return nil, true, &control.Fault{Code: "invalid_params", Message: "Invalid session input"}
			}
			method = "terminal.send"
			input["text"] = params.Text
			input["force"] = false
		case "resume":
			return nil, true, &control.Fault{Code: "not_supported", Message: "Start a new local session to continue"}
		default:
			return nil, false, nil
		}
		result, err := h.localCore().call(ctx, method, input)
		if operation == "send" && err == nil {
			var receipt struct {
				Started *bool `json:"started"`
			}
			if json.Unmarshal(result, &receipt) != nil || receipt.Started != nil && !*receipt.Started {
				return nil, true, &control.Fault{Code: "send_unconfirmed", Message: "Input was not confirmed as started; inspect the session before sending again"}
			}
		}
		if operation == "read" && err == nil {
			var screen any
			if err = json.Unmarshal(result, &screen); err != nil {
				return nil, true, err
			}
			return map[string]any{"terminal": terminal, "screen": screen}, true, nil
		}
		h.notifyChanged()
		return result, true, err
	}
	return nil, false, nil
}
