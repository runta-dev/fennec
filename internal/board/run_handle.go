package board

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// RunHandleEnv names the thread run an agent was started for (FEN-862). The
// scheduler sets it when it launches a thread's agent, so the agent's thread
// commands can leave out the project, number, agent and run:
// `fennec-terminal thread reply resolved` instead of the full form.
const RunHandleEnv = "FENNEC_THREAD_RUN"

// legacyRunHandleEnv is RunHandleEnv before FEN-879, still set in agents
// started by older schedulers. Remove once no such session runs.
const legacyRunHandleEnv = "FENNEC_QUEUE_RUN"

// ShortCommand is the thread command a run prompt gives agents started with a
// run handle; fennec-terminal is on their PATH on the cloud computer and on
// the Mac (a wrapper for the app's executable).
const ShortCommand = "fennec-terminal thread"

// RunHandle is the value of RunHandleEnv: the thread and the agent, plus the
// terminal session the agent runs in. The run token the board fences replies
// with changes with every run, while a live terminal carries on across runs
// (follow-ups), so the token is looked up when a command runs: it is the
// request's current run when that run is bound to this terminal.
type RunHandle struct {
	Project string
	Number  int
	Agent   string
	Session string
	// Scope is the Mac board namespace (`thread --scope`); empty on the cloud.
	Scope string
}

func (h RunHandle) String() string {
	s := fmt.Sprintf("%s/%d/%s/%s", h.Project, h.Number, h.Agent, h.Session)
	if h.Scope != "" {
		s += "/" + h.Scope
	}
	return s
}

// ParseRunHandle reads a RunHandleEnv value.
func ParseRunHandle(v string) (RunHandle, error) {
	parts := strings.Split(strings.TrimSpace(v), "/")
	if len(parts) != 4 && len(parts) != 5 {
		return RunHandle{}, fmt.Errorf("%s=%q is not <project>/<number>/<agent>/<session>", RunHandleEnv, v)
	}
	n, err := strconv.Atoi(parts[1])
	if err != nil || n < 1 || parts[0] == "" || parts[2] == "" || parts[3] == "" {
		return RunHandle{}, fmt.Errorf("%s=%q is not <project>/<number>/<agent>/<session>", RunHandleEnv, v)
	}
	h := RunHandle{Project: parts[0], Number: n, Agent: parts[2], Session: parts[3]}
	if len(parts) == 5 {
		h.Scope = parts[4]
	}
	return h, nil
}

// EnvRunHandle is the handle this process was started with, if any.
func EnvRunHandle() (RunHandle, bool, error) {
	v := os.Getenv(RunHandleEnv)
	if v == "" {
		v = os.Getenv(legacyRunHandleEnv)
	}
	if v == "" {
		return RunHandle{}, false, nil
	}
	h, err := ParseRunHandle(v)
	return h, err == nil, err
}

// runVerbs take <project> <number> <agent> <run> after the verb; numberVerbs
// take <project> <number>, projectVerbs only <project>.
var (
	runVerbs     = map[string]bool{"reply": true, "progress": true, "form": true, "secret-use": true, "new": true, "link": true, "merge": true, "released": true, "describe": true, "icon": true}
	numberVerbs  = map[string]bool{"read": true, "retry": true}
	projectVerbs = map[string]bool{"project": true, "threads": true, "list": true}
)

// ShortRunArgs reports what a short-form command leaves out: 0 when args are
// already in full form (or are not a run command), 1 for the project, 2 for the
// project and number, 4 for the whole run. A full run command has at least five
// arguments with the number third; every short one has at most three
// (`reply done "<reason>"`, `link KEY-n related`, `icon f.svg colour`).
func ShortRunArgs(args []string) int {
	if len(args) == 0 {
		return 0
	}
	switch verb := args[0]; {
	case runVerbs[verb]:
		if len(args) >= 5 {
			if _, err := strconv.Atoi(args[2]); err == nil {
				return 0
			}
		}
		if len(args) <= 3 {
			return 4
		}
	case numberVerbs[verb] && len(args) == 1:
		return 2
	case projectVerbs[verb] && len(args) == 1:
		return 1
	}
	return 0
}

// ExpandRunArgs fills in what a short-form command leaves out from the run
// handle. current reads the request; it is called only for run commands,
// whose run token must be the request's current one, and only while that run
// still belongs to this agent in this terminal: a stale agent cannot report
// on a run that moved on.
func ExpandRunArgs(args []string, h RunHandle, current func() (Request, error)) ([]string, error) {
	missing := ShortRunArgs(args)
	if missing == 0 {
		return args, nil
	}
	fill := []string{h.Project}
	if missing >= 2 {
		fill = append(fill, strconv.Itoa(h.Number))
	}
	if missing == 4 {
		r, err := current()
		if err != nil {
			return nil, err
		}
		if r.Agent != h.Agent || r.ExecutionSession() != h.Session || r.Session == "" {
			return nil, fmt.Errorf("%w: %s says %s %d for %s in session %s, but its current run is %s's in session %s; this session no longer owns it", ErrConflict, RunHandleEnv, h.Project, h.Number, h.Agent, h.Session, r.Agent, r.ExecutionSession())
		}
		fill = append(fill, h.Agent, r.Session)
	}
	out := append([]string{args[0]}, fill...)
	return append(out, args[1:]...), nil
}
