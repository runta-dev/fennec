package wrapped

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

// Runner runs a command in dir and returns its standard output and error.
type Runner func(ctx context.Context, path string, args []string, dir string) (stdout, stderr []byte, err error)

// askArgs builds each CLI's one-shot, read-only invocation, with tools
// switched off as far as each CLI allows (see ToolsOff).
var askArgs = map[string]func(prompt, dir string) []string{
	"claude": func(p, _ string) []string {
		return []string{"-p", "--output-format", "json", "--max-turns", "1", "--tools", "", "--disallowedTools", "mcp__*", "--strict-mcp-config", p}
	},
	"codex": func(p, dir string) []string {
		return []string{"exec", "--sandbox", "read-only", "--skip-git-repo-check", "--ephemeral", "--json", "-C", dir, p}
	},
	"cursor": func(p, dir string) []string {
		return []string{"-p", "--output-format", "json", "--mode", "ask", "--sandbox", "enabled", "--trust", "--workspace", dir, p}
	},
}

// ToolsOff is what each CLI offers to keep the vote tool-free:
//
//	claude  --tools "" removes every built-in tool, --disallowedTools
//	        "mcp__*" every MCP tool, and --strict-mcp-config loads no MCP
//	        server (which also keeps the call small).
//	codex   no switch for tools: exec runs in the read-only sandbox,
//	        ephemeral, in an empty folder.
//	cursor  no switch for tools: --mode ask is read-only Q&A, with the
//	        sandbox on, in an empty folder.
var ToolsOff = map[string]string{"claude": "all tools off", "codex": "read-only sandbox, no tool switch", "cursor": "read-only ask mode and sandbox, no tool switch"}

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
		ids[i] = fmt.Sprintf("%s (%s %s %s)", p.ID, map[bool]string{false: "day", true: "night"}[p.Night],
			map[bool]string{false: "solo", true: "team"}[p.Team], map[bool]string{false: "brief", true: "chatty"}[p.Chatty])
	}
	a := axesOf(in)
	return fmt.Sprintf("Fennec Wrapped persona vote. One person's year with coding agents, as numbers only: messages=%d night_message_percent=%v (sent from 21:00 to 06:00 local) "+
		"overlap_percent=%v (active time with two or more sessions running) other_agents_session_percent=%v agents=%d sessions=%d median_message_length=%d (words, with each CJK or Thai character counted as one). "+
		"Pick ONE persona id from: %s. Reply with exactly one line and nothing else: <persona_id> | <praise of at most 100 characters, no digits, framed as a strength>. Do not use any tools.",
		in.Messages, a.Time.NightPercent, a.Crew.OverlapPercent, a.Crew.OtherPercent, in.Agents, in.Sessions, in.MedianUnits, strings.Join(ids, ", "))
}

// AgentVote is one agent's answer as output.
type AgentVote struct {
	Agent   string `json:"agent"`
	Persona string `json:"persona"`
	Praise  string `json:"praise"`
	Source  string `json:"source"` // "agent" or "template"
	Reason  string `json:"reason,omitempty"`
	// Detail is a short, redacted summary of a failed CLI's error output.
	Detail    string `json:"detail,omitempty"`
	LatencyMS int64  `json:"latency_ms"`
	// Tokens is Usage.Total: every token the CLI reported, cache included.
	Tokens int64   `json:"tokens,omitempty"`
	Usage  *Tokens `json:"usage,omitempty"`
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
		out, errOut, err := a.Run(ctx, target.Path, askArgs[target.Agent](prompt, a.Dir), a.Dir)
		vote.LatencyMS = time.Since(start).Milliseconds()
		timedOut := ctx.Err() != nil
		cancel()
		text, usage := parseReply(out)
		if usage != nil {
			vote.Usage, vote.Tokens = usage, usage.Total
		}
		choice, perr := parseChoice(text)
		switch {
		case timedOut || err != nil:
			vote.Reason, vote.Detail = failure(out, errOut, timedOut)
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
// output that is not JSON is the reply itself. Usage keeps cache reads
// and writes: Codex counts cached input inside input_tokens, the others
// report it apart.
func parseReply(out []byte) (string, *Tokens) {
	var text string
	var usage *Tokens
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
		if t, ok := usageOf(r.Usage); ok {
			if usage == nil {
				usage = &Tokens{}
			}
			usage.add(t)
		}
	}
	if !parsed {
		text = string(bytes.TrimSpace(out)) // plain text output
	}
	return text, usage
}

// usageOf reads one usage object in any of the CLIs' key styles.
func usageOf(u map[string]any) (Tokens, bool) {
	num := func(keys ...string) (int64, bool) {
		for _, k := range keys {
			if n, ok := u[k].(float64); ok {
				return int64(n), true
			}
		}
		return 0, false
	}
	in, hasIn := num("input_tokens", "inputTokens")
	out, hasOut := num("output_tokens", "outputTokens")
	if !hasIn && !hasOut {
		return Tokens{}, false
	}
	if cached, inside := num("cached_input_tokens"); inside { // Codex
		write, _ := num("cache_write_input_tokens")
		return Tokens{Input: max(in-cached-write, 0), CacheRead: cached, CacheWrite: write, Output: out, Total: in + out}, true
	}
	read, _ := num("cache_read_input_tokens", "cacheReadTokens", "cache_read_tokens")
	write, _ := num("cache_creation_input_tokens", "cacheWriteTokens", "cache_write_tokens")
	return Tokens{Input: in, CacheRead: read, CacheWrite: write, Output: out, Total: in + read + write + out}, true
}

// ExecRunner runs the CLI with no input and the person's environment, so it
// uses its own sign-in; it never reads or passes credentials itself.
func ExecRunner(ctx context.Context, path string, args []string, dir string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = dir
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	out, err := cmd.Output()
	return out, errOut.Bytes(), err
}

var (
	notSignedIn = regexp.MustCompile(`(?i)not (signed|logged) in|please (log|sign) ?in|(log|sign) ?in (first|required|to continue)|unauthori[sz]ed|unauthenticated|authenticat(e|ion) (failed|required|error)|\b401\b|no (api )?key|missing (api )?key|invalid (api )?key`)
	redactions  = []struct {
		re   *regexp.Regexp
		with string
	}{
		{regexp.MustCompile(`[\w.+-]+@[\w-]+(\.[\w-]+)+`), "<email>"},
		{regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://\S+`), "<url>"},
		{regexp.MustCompile(`(?i)\bbearer\s+\S+`), "bearer <redacted>"},
		{regexp.MustCompile(`(?i)\b((?:api[_-]?)?(?:token|key|secret|password|passwd|cookie|session|auth)[\w-]*)\s*[:=]\s*\S+`), "$1=<redacted>"},
		{regexp.MustCompile(`\b(?:sk|pk|rk|ghp|gho|ghs|github_pat|xox[abpr]|glpat|AKIA)[-_]?[A-Za-z0-9_-]{6,}`), "<redacted>"},
		{regexp.MustCompile(`(^|[\s'"(=,])(?:~|\.{1,2})?/[^\s'"(),]*`), "$1<path>"},
		{regexp.MustCompile(`(?i)\b[a-z]:\\[^\s'"]*`), "<path>"},
		{regexp.MustCompile(`[A-Za-z0-9+/_=.-]{24,}`), "<redacted>"},
	}
)

// MaxDetail caps a failure summary, in characters.
const MaxDetail = 100

// Redact removes emails, URLs, secrets, long token-like strings and paths
// from a CLI's error text, keeps its first non-empty line, and caps it at
// MaxDetail characters.
func Redact(text string) string {
	line := ""
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			line = l
			break
		}
	}
	for _, r := range redactions {
		line = r.re.ReplaceAllString(line, r.with)
	}
	line = strings.Join(strings.Fields(line), " ")
	if runes := []rune(line); len(runes) > MaxDetail {
		line = string(runes[:MaxDetail-1]) + "\u2026"
	}
	return line
}

// failure maps a failed run to a reason, timeout, not_signed_in or
// command_failed, and a redacted summary of its error output.
func failure(out, errOut []byte, timedOut bool) (string, string) {
	text := string(errOut)
	if strings.TrimSpace(text) == "" {
		text = string(out)
	}
	detail := Redact(text)
	switch {
	case timedOut:
		return "timeout", detail
	case notSignedIn.MatchString(text):
		return "not_signed_in", detail
	}
	return "command_failed", detail
}

// ApplyPicker re-chooses the persona with picker and rebuilds the cards.
func (r *Report) ApplyPicker(picker PersonaPicker) {
	r.Persona = Choose(picker, PersonaInputFrom(*r))
	if a, ok := picker.(*AgentAskPicker); ok {
		r.AgentVotes = a.Votes
	}
	r.Cards = buildCards(*r)
}
