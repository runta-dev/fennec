package wrapped

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Asking agents is opt-in (fen wrapped --ask-agents). The question carries
// only the collector's numbers and the persona enum; numbers in the output
// still come only from the collector. Each reply must pass ValidateChoice or
// that agent's vote is the deterministic template.

// AskTarget is one agent CLI to ask, by agent enum and executable path.
type AskTarget struct{ Agent, Path string }

// Runner runs a command in dir and returns its standard output.
type Runner func(ctx context.Context, path string, args []string, dir string) ([]byte, error)

// askArgs builds each CLI's one-shot, read-only invocation.
var askArgs = map[string]func(prompt, dir string) []string{
	"claude": func(p, _ string) []string { return []string{"-p", "--output-format", "json", "--max-turns", "1", p} },
	"codex": func(p, dir string) []string {
		return []string{"exec", "--sandbox", "read-only", "--skip-git-repo-check", "--ephemeral", "--json", "-C", dir, p}
	},
	"cursor": func(p, dir string) []string {
		return []string{"-p", "--output-format", "json", "--mode", "ask", "--trust", "--workspace", dir, p}
	},
}

var askBinaries = map[string]string{"claude": "claude", "codex": "codex", "cursor": "cursor-agent"}

// FindAskTargets lists the agent CLIs on PATH, in agent order. Fennec's own
// launcher shims are skipped so the question goes straight to the agent.
func FindAskTargets(pathList string) []AskTarget {
	var targets []AskTarget
	for _, agent := range Agents {
		binary := askBinaries[agent]
		if binary == "" {
			continue
		}
		for _, dir := range filepath.SplitList(pathList) {
			if dir == "" || strings.Contains(filepath.ToSlash(dir), "fennec/shims") {
				continue
			}
			file := filepath.Join(dir, binary)
			if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() && info.Mode()&0111 != 0 {
				targets = append(targets, AskTarget{agent, file})
				break
			}
		}
	}
	return targets
}

// AskPrompt is the whole question: numbers and enums only.
func AskPrompt(in PersonaInput) string {
	ids := make([]string, len(Personas))
	for i, p := range Personas {
		ids[i] = p.ID
	}
	return fmt.Sprintf("Fennec Wrapped persona vote. One person's year with coding agents, as numbers only: agents_with_data=%d sessions=%d messages=%d words=%d active_days=%d longest_focus_minutes=%d events=%d night_events=%d morning_events=%d weekend_events=%d. "+
		"Pick ONE persona id from: %s. Reply with exactly one line and nothing else: <persona_id> | <praise of at most 100 characters, no digits, framed as a strength>. Do not use any tools.",
		in.Agents, in.Sessions, in.Messages, in.Words, in.ActiveDays, in.LongestFocusMinutes, in.Events, in.NightEvents, in.MorningEvents, in.WeekendEvents, strings.Join(ids, ", "))
}

// EstimateTokens is a rough prompt plus reply size (4 characters a token,
// 60 for the reply). Each CLI's own system prompt comes on top.
func EstimateTokens(prompt string) int { return len(prompt)/4 + 60 }

// AgentVote is one agent's answer as output.
type AgentVote struct {
	Agent     string `json:"agent"`
	Persona   string `json:"persona"`
	Praise    string `json:"praise"`
	Source    string `json:"source"` // "agent" or "template"
	Reason    string `json:"reason,omitempty"`
	LatencyMS int64  `json:"latency_ms"`
	Tokens    int64  `json:"tokens,omitempty"`
}

// AgentAskPicker asks each target, then lets the valid votes decide: the
// most-voted persona wins, ties going to the earliest agent, and its praise
// is that agent's line. With no valid vote it is Fallback's pick.
type AgentAskPicker struct {
	Targets  []AskTarget
	Run      Runner
	Timeout  time.Duration
	Dir      string
	Fallback PersonaPicker
	Votes    []AgentVote
}

func (a *AgentAskPicker) Pick(in PersonaInput) (PersonaChoice, error) {
	fallback, _ := a.Fallback.Pick(in)
	prompt := AskPrompt(in)
	counts := map[string]int{}
	first := map[string]AgentVote{}
	a.Votes = nil
	for _, target := range a.Targets {
		vote := AgentVote{Agent: target.Agent, Persona: fallback.Persona, Praise: fallback.Praise, Source: "template"}
		ctx, cancel := context.WithTimeout(context.Background(), a.Timeout)
		start := time.Now()
		out, err := a.Run(ctx, target.Path, askArgs[target.Agent](prompt, a.Dir), a.Dir)
		vote.LatencyMS = time.Since(start).Milliseconds()
		timedOut := ctx.Err() != nil
		cancel()
		text, tokens := parseReply(out)
		vote.Tokens = tokens
		choice, perr := parseChoice(text)
		switch {
		case timedOut:
			vote.Reason = "timeout"
		case err != nil:
			vote.Reason = "command_failed"
		case perr != nil:
			vote.Reason = perr.Error()
		default:
			vote.Persona, vote.Praise, vote.Source = choice.Persona, choice.Praise, "agent"
			counts[choice.Persona]++
			if _, ok := first[choice.Persona]; !ok {
				first[choice.Persona] = vote
			}
		}
		a.Votes = append(a.Votes, vote)
	}
	if len(counts) == 0 {
		return fallback, fmt.Errorf("no valid agent vote")
	}
	ids := make([]string, 0, len(counts))
	for id := range counts {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		if counts[ids[i]] != counts[ids[j]] {
			return counts[ids[i]] > counts[ids[j]]
		}
		return agentIndex(first[ids[i]].Agent) < agentIndex(first[ids[j]].Agent)
	})
	return PersonaChoice{ids[0], first[ids[0]].Praise}, nil
}

func agentIndex(agent string) int {
	for i, a := range Agents {
		if a == agent {
			return i
		}
	}
	return len(Agents)
}

// parseChoice reads "<persona_id> | <praise>" and validates it.
func parseChoice(text string) (PersonaChoice, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return PersonaChoice{}, fmt.Errorf("empty_reply")
	}
	if strings.ContainsAny(text, "\r\n") {
		return PersonaChoice{}, fmt.Errorf("not_one_line")
	}
	id, praise, ok := strings.Cut(text, "|")
	if !ok {
		return PersonaChoice{}, fmt.Errorf("bad_format")
	}
	c := PersonaChoice{strings.Trim(strings.TrimSpace(id), "`*\"'"), strings.TrimSpace(praise)}
	if err := ValidateChoice(c); err != nil {
		return PersonaChoice{}, fmt.Errorf("invalid_%s", strings.ReplaceAll(err.Error(), " ", "_"))
	}
	return c, nil
}

// parseReply finds the reply text and token use in a CLI's JSON output:
// Claude and Cursor print one result object, Codex a stream of events;
// output that is not JSON is the reply itself.
func parseReply(out []byte) (string, int64) {
	var text string
	var tokens int64
	parsed := false
	for _, line := range bytes.Split(out, []byte("\n")) {
		var r struct {
			Result string `json:"result"`
			Item   struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"item"`
			Usage map[string]any `json:"usage"`
		}
		if json.Unmarshal(bytes.TrimSpace(line), &r) != nil {
			continue
		}
		parsed = true
		if r.Result != "" {
			text = r.Result
		}
		if r.Item.Type == "agent_message" && r.Item.Text != "" {
			text = r.Item.Text
		}
		for _, k := range []string{"input_tokens", "output_tokens", "inputTokens", "outputTokens"} {
			if n, ok := r.Usage[k].(float64); ok {
				tokens += int64(n)
			}
		}
	}
	if !parsed {
		text = string(bytes.TrimSpace(out)) // plain text output
	}
	return text, tokens
}

// ExecRunner runs the CLI with no input and the person's environment, so it
// uses its own sign-in; it never reads or passes credentials itself.
func ExecRunner(ctx context.Context, path string, args []string, dir string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = dir
	return cmd.Output()
}

// ApplyPicker re-chooses the persona with picker and rebuilds the cards.
func (r *Report) ApplyPicker(picker PersonaPicker) {
	r.Persona = Choose(picker, PersonaInputFrom(*r))
	if a, ok := picker.(*AgentAskPicker); ok {
		r.AgentVotes = a.Votes
	}
	r.Cards = buildCards(*r)
}
