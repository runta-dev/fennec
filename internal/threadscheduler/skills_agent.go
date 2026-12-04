package threadscheduler

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	agents "fennec/internal/agentcmd"
	"fennec/internal/gateway"
	"fennec/internal/setup"
)

// FEN-271: `$` must list what the agent itself offers, as Codex CLI/desktop
// and Claude Code do: built-in skills (compiled into Claude Code, unpacked by
// Codex), global ones and the project's. Only the agent knows all of them, so
// Claude Code and Codex are asked directly, without a model call; the folder
// scan in skills.go stays the fallback and serves the other agents.

// How long one agent may take to answer.
const skillProbeTimeout = 20 * time.Second

// An agent's answer is reused this long per (agent, mode, folder).
const skillProbeTTL = 60 * time.Second

var skillProbeCache = struct {
	sync.Mutex
	lists map[string]skillProbeEntry
}{lists: map[string]skillProbeEntry{}}

type skillProbeEntry struct {
	at   time.Time
	list []skill
}

// listedSkills is the agent's own list for a session started in dir; false
// when the agent can't tell (another agent, missing binary, no answer).
func listedSkills(ctx context.Context, home, agent, dir string) ([]skill, bool) {
	var probe func(context.Context, *exec.Cmd) ([]skill, error)
	switch agent {
	case "claude":
		probe = claudeSkills
	case "codex":
		probe = codexSkills
	default:
		return nil, false
	}
	native := setup.NativeAgent(home, agent)
	key := fmt.Sprintf("%s\x00%t\x00%s", agent, native, dir)
	skillProbeCache.Lock()
	if e, ok := skillProbeCache.lists[key]; ok && time.Since(e.at) < skillProbeTTL {
		skillProbeCache.Unlock()
		return e.list, true
	}
	skillProbeCache.Unlock()

	ctx, cancel := context.WithTimeout(ctx, skillProbeTimeout)
	defer cancel()
	args := map[string][]string{
		"claude": {"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--no-session-persistence"},
		"codex":  {"app-server"},
	}[agent]
	cmd, err := agentCommand(ctx, home, agent, native, args)
	if err != nil {
		return nil, false
	}
	cmd.Dir = dir
	list, err := probe(ctx, cmd)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fennec: %s skill list: %v\n", agent, err)
		return nil, false
	}
	skillProbeCache.Lock()
	skillProbeCache.lists[key] = skillProbeEntry{time.Now(), list}
	skillProbeCache.Unlock()
	return list, true
}

// agentCommand starts agent the way the scheduler launches it: native mode
// through `fennec-terminal native-agent` (its account and config dir), the
// gateway mode as the plain binary.
func agentCommand(ctx context.Context, home, agent string, native bool, args []string) (*exec.Cmd, error) {
	env := append(os.Environ(), agents.NoUpdateEnvironment(agent)...)
	if agent == "claude" {
		env = append(env, "IS_SANDBOX=1")
	}
	var cmd *exec.Cmd
	if native {
		terminal := filepath.Join(home, ".local/fennec/bin/fennec-terminal")
		if _, err := os.Stat(terminal); err != nil {
			return nil, err
		}
		cmd = exec.CommandContext(ctx, terminal, append([]string{"native-agent", agent}, args...)...)
	} else {
		binary, err := exec.LookPath(agents.BinaryName(agent))
		if err != nil {
			return nil, err
		}
		cmd = exec.CommandContext(ctx, binary, args...)
		env = append(env, gateway.DependencyEnv+"=1")
	}
	cmd.Env = env
	cmd.WaitDelay = 2 * time.Second
	return cmd, nil
}

// runProbe writes the requests, then hands each stdout line to read until it
// reports done.
func runProbe(cmd *exec.Cmd, requests []any, read func(line []byte) (done bool)) error {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() {
		stdin.Close()
		cmd.Process.Kill()
		cmd.Wait()
	}()
	go func() {
		for _, r := range requests {
			b, _ := json.Marshal(r)
			if _, err := stdin.Write(append(b, '\n')); err != nil {
				return
			}
		}
	}()
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		if read(sc.Bytes()) {
			return nil
		}
	}
	if err := sc.Err(); err != nil && err != io.EOF {
		return err
	}
	return fmt.Errorf("no answer")
}

type claudeCommand struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Aliases     []string `json:"aliases"`
	Builtin     bool     `json:"builtin"`
}

// claudeSkills asks Claude Code like its SDK does: `initialize` lists every
// command with its description, and a local `/context` turn (no model call)
// brings the init message naming which of them are skills.
func claudeSkills(ctx context.Context, cmd *exec.Cmd) ([]skill, error) {
	commands := map[string]claudeCommand{}
	add := func(list []claudeCommand) {
		for _, c := range list {
			commands[c.Name] = c
			for _, a := range c.Aliases {
				if _, ok := commands[a]; !ok {
					commands[a] = c
				}
			}
		}
	}
	var names []string
	init := false
	err := runProbe(cmd, []any{
		map[string]any{"type": "control_request", "request_id": "fennec-skills", "request": map[string]any{"subtype": "initialize"}},
		map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "/context"}},
	}, func(line []byte) bool {
		var m struct {
			Type     string          `json:"type"`
			Subtype  string          `json:"subtype"`
			Skills   []string        `json:"skills"`
			Commands []claudeCommand `json:"commands"`
			Response struct {
				Response struct {
					Commands []claudeCommand `json:"commands"`
				} `json:"response"`
			} `json:"response"`
		}
		if json.Unmarshal(line, &m) != nil {
			return false
		}
		switch {
		case m.Type == "control_response":
			add(m.Response.Response.Commands)
		case m.Type == "system" && m.Subtype == "init":
			names, init = m.Skills, true
		case m.Type == "system" && m.Subtype == "commands_changed":
			add(m.Commands)
		case m.Type == "result":
			return true
		}
		return false
	})
	if err != nil && !init {
		return nil, err
	}
	if !init {
		return nil, fmt.Errorf("no init message")
	}
	out := []skill{}
	for _, name := range names {
		c := commands[name]
		description, source := claudeSource(c)
		if strings.Contains(name, ":") && source == "user" {
			source = "plugin"
		}
		out = append(out, skill{Name: name, Description: shortDescription(description), Source: source})
	}
	return out, nil
}

// claudeSource reads where a Claude command comes from: built in, or the
// "(user)", "(project)" or "(claude.ai sync)" its description ends with.
func claudeSource(c claudeCommand) (description, source string) {
	if c.Builtin {
		return c.Description, "built-in"
	}
	for suffix, source := range map[string]string{" (project)": "project", " (user)": "user", " (claude.ai sync)": "plugin"} {
		if d, ok := strings.CutSuffix(c.Description, suffix); ok {
			return d, source
		}
	}
	return c.Description, "user"
}

// codexSkills asks `codex app-server` for `skills/list`, the list Codex CLI
// and Codex desktop show behind `$`.
func codexSkills(ctx context.Context, cmd *exec.Cmd) ([]skill, error) {
	var out []skill
	var failure error
	err := runProbe(cmd, []any{
		map[string]any{"id": 1, "method": "initialize", "params": map[string]any{"clientInfo": map[string]any{"name": "fennec", "version": "1"}}},
		map[string]any{"method": "initialized"},
		map[string]any{"id": 2, "method": "skills/list", "params": map[string]any{"cwds": []string{cmd.Dir}}},
	}, func(line []byte) bool {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Error  *struct{ Message string }
			Result struct {
				Data []struct {
					Skills []struct {
						Name        string `json:"name"`
						Description string `json:"description"`
						Scope       string `json:"scope"`
						Enabled     *bool  `json:"enabled"`
						Interface   struct {
							ShortDescription string `json:"shortDescription"`
						} `json:"interface"`
					} `json:"skills"`
				} `json:"data"`
			} `json:"result"`
		}
		if json.Unmarshal(line, &m) != nil || string(m.ID) != "2" {
			return false
		}
		if m.Error != nil {
			failure = fmt.Errorf("skills/list: %s", m.Error.Message)
			return true
		}
		out = []skill{}
		for _, d := range m.Result.Data {
			for _, s := range d.Skills {
				if s.Enabled != nil && !*s.Enabled {
					continue
				}
				description := s.Interface.ShortDescription
				if description == "" {
					description = s.Description
				}
				source := map[string]string{"system": "built-in", "repo": "project"}[s.Scope]
				if source == "" {
					source = "user"
				}
				if strings.Contains(s.Name, ":") && source == "user" {
					source = "plugin"
				}
				out = append(out, skill{Name: s.Name, Description: shortDescription(description), Source: source})
			}
		}
		return true
	})
	if failure != nil {
		return nil, failure
	}
	if out == nil {
		if err == nil {
			err = fmt.Errorf("no answer")
		}
		return nil, err
	}
	return out, nil
}

// shortDescription keeps the first line, at most 200 characters.
func shortDescription(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return s
}

// AgentCommand starts agent with args the way the scheduler launches it on
// this computer (native or through the gateway); the owner agent of the main
// channel uses it (FEN-291).
func AgentCommand(ctx context.Context, home, agent string, args []string) (*exec.Cmd, error) {
	return agentCommand(ctx, home, agent, setup.NativeAgent(home, agent), args)
}
