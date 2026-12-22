package threadrunner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fennec/internal/board"
	r "fennec/internal/runtime"
	"fennec/internal/setup"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// ThreadSession finds or starts the cloud session of a thread. The board
// owns the mapping from threads to sessions; runtime only runs them (FEN-81).
// It is shared by the scheduler and explicit navigation. Opening a
// thread's terminal never submits work; only the scheduler delivers its input.
func ThreadSession(ctx context.Context, runtime *r.LocalRuntime, store board.Store, project string, number int) (r.LocalTerminal, error) {
	terminal, _, err := ContinueThread(ctx, runtime, store, project, number)
	return terminal, err
}

// ContinueThread is ThreadSession that also reports whether the terminal
// carries the agent's earlier conversation for this thread: a live terminal of
// an earlier run, or a launch that resumed one. A fresh launch does not.
func ContinueThread(ctx context.Context, runtime *r.LocalRuntime, store board.Store, project string, number int) (terminal r.LocalTerminal, continued bool, err error) {
	terminal, continued, _, err = continueThread(ctx, runtime, store, project, number, nil)
	return terminal, continued, err
}

// launchInput belongs to one CloudExecutor.Start call. Only that call can
// carry its unused delivery reservation from a failed resume into a paste.
type launchInput struct {
	prompt      board.Prompt
	reservedRun string
}

// continueThread is ContinueThread that, given the run's prompt, hands it to
// a freshly launched agent on its command line when it can (launchPrompt).
// delivered reports that it did: the prompt must not be typed again.
func continueThread(ctx context.Context, runtime *r.LocalRuntime, store board.Store, project string, number int, input *launchInput) (terminal r.LocalTerminal, continued, delivered bool, err error) {
	root := filepath.Join(runtime.Home, ".fen/board/session-locks")
	if err := os.MkdirAll(root, 0700); err != nil {
		return r.LocalTerminal{}, false, false, err
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s/%d", project, number))))
	lock, err := os.OpenFile(filepath.Join(root, key), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return r.LocalTerminal{}, false, false, err
	}
	defer lock.Close()
	for {
		err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if err != syscall.EWOULDBLOCK {
			return r.LocalTerminal{}, false, false, err
		}
		select {
		case <-ctx.Done():
			return r.LocalTerminal{}, false, false, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	mark(ctx, "thread_lock")
	request, err := store.Request(project, number)
	if err != nil {
		return r.LocalTerminal{}, false, false, err
	}
	mark(ctx, "board_read")
	if len(request.Runs) == 0 {
		return r.LocalTerminal{}, false, false, fmt.Errorf("this thread has not started yet")
	}
	latest := request.Runs[len(request.Runs)-1]
	if latest.Location != "cloud" {
		return r.LocalTerminal{}, false, false, fmt.Errorf("this thread runs on the Mac")
	}
	agent := latest.Agent
	if agent == "" {
		agent = request.Agent
	}
	if agent == "" {
		for i := len(request.Messages) - 1; i >= 0; i-- {
			if request.Messages[i].Agent != "" {
				agent = request.Messages[i].Agent
				break
			}
		}
	}
	raw, err := runtime.Query(ctx, "terminal.list", map[string]any{})
	if err != nil {
		return r.LocalTerminal{}, false, false, err
	}
	var list struct {
		Terminals []r.LocalTerminal `json:"terminals"`
	}
	if json.Unmarshal(raw, &list) != nil {
		return r.LocalTerminal{}, false, false, fmt.Errorf("invalid session listing")
	}
	mark(ctx, "terminal_list")
	previous := ""
	for i := len(request.Runs) - 1; i >= 0; i-- {
		run := request.Runs[i]
		if run.State == "not_started" || run.Location != "cloud" || run.Agent != "" && run.Agent != agent {
			continue
		}
		// Only a run that launched can be resumed: one whose launch failed
		// (FEN-11: a follow-up whose resume failed) left no session behind.
		if previous == "" && (run.ID != request.Session || run.State != "starting" || run.Session != run.ID) && runtime.Launched(run.Session) {
			previous = run.Session
		}
		for _, t := range list.Terminals {
			if t.Labels["fennec.session"] == run.Session && t.State == "live" && t.Labels["fennec.agent"] == agent {
				if board.LabelProject(t.Labels) != project || t.Labels["fennec.request"] != fmt.Sprint(number) {
					return r.LocalTerminal{}, false, false, rejectDelivery(project, request, t.Address)
				}
				terminal = t
				break
			}
		}
		if terminal.Address != "" {
			continued = run.Session != request.Session
			break
		}
	}
	launchedModel := ""
	if terminal.Address == "" {
		p, err := store.Project(project)
		if err != nil {
			return r.LocalTerminal{}, false, false, err
		}
		args, model, err := LaunchArguments(p, request, agent)
		if err != nil {
			return r.LocalTerminal{}, false, false, err
		}
		if model == "" && agent == "cursor" {
			// What `fen model cursor` set, read from its file: no CLI run.
			if model = setup.CursorLaunchModel(store.Home); model != "" {
				args = append(args, "--model", model)
			}
		} else if model == "" && (modelAgents[agent] || agent == "zcode") {
			// The agent's own default, to show what the thread runs.
			if state, err := setup.LaunchModels(ctx, store.Home, agent); err == nil {
				model = state.Model
				if agent == "kimi" && model != "" {
					args = append(args, "--model", model)
				}
			}
		}
		launchedModel = model
		id := request.Session
		if latest.State != "starting" || id == "" || latest.Session != latest.ID {
			seed := previous + "/resume"
			if previous == "" {
				seed = fmt.Sprintf("%s/%d/%s/fresh", project, number, request.Session)
			}
			id = fmt.Sprintf("%x", sha256.Sum256([]byte(seed)))[:32]
		}
		continued = previous != ""
		device := store.Routing().Device
		if previous != "" {
			// Keep the original launch's Mac alias; routing.Device flips when
			// peer clients overwrite the shared board route.
			if prior, err := r.ReadLaunch(runtime.Home, previous); err == nil && prior.Device != "" {
				device = prior.Device
			}
		}
		// FEN-749 / FEN-1133: bind the thread to its shared persistent workspace
		// directory and emit both fennec.workspace and fennec.project labels.
		launch := r.LocalLaunch{ID: id, Workspace: project, ResumeFrom: previous, Agent: agent, Device: device, LocalDirectory: "/", Arguments: args, Labels: map[string]string{"fennec.workspace": project, "fennec.project": project, "fennec.request": fmt.Sprint(number)}}
		// FEN-862: the run handle names this terminal's session, which every
		// run continued in it is bound to.
		launch.ThreadRun = board.RunHandle{Project: project, Number: number, Agent: agent, Session: id}.String()
		if input != nil {
			launch.Prompt = launchPrompt(store, request, agent, &input.prompt, continued)
		}
		if launch.Prompt != "" {
			// Journalled like a typed delivery, so nothing types it again.
			if err = beginDelivery(store, request.Session); err != nil {
				launch.Prompt = ""
			}
		}
		// FEN-937: the terminal does not exist yet, so a prompt given on the
		// command line is journalled under the session it starts.
		_ = board.RecordSent(store.Home, id, launch.Prompt)
		terminal, err = runtime.Launch(ctx, launch)
		if errors.Is(err, r.ErrResumeUnavailable) {
			log.Printf("thread resume %s/%d agent=%s session=%s: starting fresh: %v", project, number, agent, previous, err)
			// No conversation could be safely resumed. Nothing launched yet,
			// so start fresh with the full thread.
			launch.ResumeFrom, continued = "", false
			launch.Device = store.Routing().Device
			if launch.Prompt != "" {
				launch.Prompt = launchPrompt(store, request, agent, &input.prompt, false)
				if launch.Prompt == "" {
					// The short follow-up claimed this run, but resume failed
					// before spawn and the full prompt needs terminal.send.
					input.reservedRun = request.Session
				}
				_ = board.RecordSent(store.Home, id, launch.Prompt)
			}
			terminal, err = runtime.Launch(ctx, launch)
		}
		if err != nil {
			return r.LocalTerminal{}, false, false, err
		}
		if launch.Prompt != "" {
			if err = finishDelivery(store, request.Session); err != nil {
				return r.LocalTerminal{}, false, false, err
			}
			delivered = true
		}
		mark(ctx, "launch")
		noteTimings(ctx, "launch_steps", terminal.Timings)
		if terminal.State == "finished" {
			return r.LocalTerminal{}, false, false, fmt.Errorf("the resumed session has ended")
		}
		if terminal.Labels == nil {
			terminal.Labels = map[string]string{}
		}
		terminal.Labels["fennec.session"] = id
	}
	id := terminal.Labels["fennec.session"]
	_, err = runtime.Query(ctx, "terminal.label", map[string]any{"terminal": terminal.Address, "labels": map[string]string{"fennec.workspace": project, "fennec.project": project, "fennec.request": fmt.Sprint(number)}})
	if err != nil {
		return r.LocalTerminal{}, false, false, err
	}
	mark(ctx, "label")
	if err = store.BindRun(project, number, request.Session, id, launchedModel); err != nil {
		return r.LocalTerminal{}, false, false, err
	}
	mark(ctx, "bind")
	terminal.Labels[board.ProjectLabel] = project
	terminal.Labels["fennec.request"] = fmt.Sprint(number)
	return terminal, continued, delivered, nil
}

// LaunchArguments are the model and reasoning-effort flags for the agent of a
// thread, and the model they name: what the thread asked for (FEN-145 in the
// composer, FEN-743 when filed with a model), else the model of the project's
// worker entry. Claude Code and Codex take a model and effort, Kimi Code and
// Cursor a model. A thread whose model is for another agent is an error, never
// started on some other model.
func LaunchArguments(p board.Project, request board.Request, agent string) ([]string, string, error) {
	if request.Model != "" && request.Agent != agent {
		return nil, "", fmt.Errorf("this thread asks for %s's model %q but would start on %s", request.Agent, request.Model, agent)
	}
	if !modelAgents[agent] {
		if request.Model != "" {
			return nil, "", fmt.Errorf("%s doesn't take a model, so it can't run %q", agent, request.Model)
		}
		return nil, "", nil
	}
	model, effort := "", ""
	if request.Agent == agent {
		if !(board.Choice{Agent: agent, Model: request.Model, Effort: request.Effort}).Valid() {
			if request.Model != "" {
				return nil, "", fmt.Errorf("invalid model %q", request.Model)
			}
		} else {
			model, effort = request.Model, request.Effort
		}
	}
	if model == "" {
		for _, worker := range p.Workers {
			if worker.Agent == agent && worker.Model != "" {
				model = worker.Model
				break
			}
		}
	}
	args := []string{}
	if model != "" {
		args = append(args, "--model", model)
	}
	if effort != "" {
		switch agent {
		case "claude":
			args = append(args, "--effort", effort)
		case "codex":
			args = append(args, "-c", "model_reasoning_effort="+effort)
		}
	}
	return args, model, nil
}

// launchPrompt is the prompt to give a fresh agent on its command line, or
// "" to type it once the agent is up: only agents that take one, without
// images (their paths are pasted, which attaches them), and short enough
// for one argument.
func launchPrompt(store board.Store, request board.Request, agent string, prompt *board.Prompt, continued bool) string {
	if continued {
		request = board.ResumeRequestInput(request)
	}
	if prompt == nil || !r.PromptAgents[agent] || len(board.RequestAttachments(request)) > 0 {
		return ""
	}
	text := prompt.For(continued)
	if text == "" || len(text) > r.MaxLaunchPrompt || strings.ContainsRune(text, 0) {
		return ""
	}
	return text
}
