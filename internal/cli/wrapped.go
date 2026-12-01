package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"fennec/internal/wrapped"
	"fennec/internal/wrapped/render"
)

const wrappedUsage = "usage: fen wrapped [--year <yyyy>] [--ask-agents [--yes]] [--html [dir] [--chrome <path>] [--music <mp3>]] [--agent-line <agent>=<line>]... [--grok-line <line>]"

// wrappedCommand prints the local year in review as JSON. By default it
// reads only this computer's agent logs and never the network; agents
// without local data are left out. --ask-agents (off by default) also asks
// each installed agent CLI to vote on the persona, after showing the cost
// and getting a yes. --html also writes the card deck (index.html, and
// card-N.png when a local Chrome is present) into a git-ignored folder.
func wrappedCommand(arguments []string, output io.Writer) error {
	year := time.Now().Year()
	ask, yes := false, false
	htmlDir, chrome, music := "", "", ""
	var lines map[string]string
	for i := 0; i < len(arguments); i++ {
		switch arguments[i] {
		case "--ask-agents":
			ask = true
		case "--yes":
			yes = true
		case "--html":
			htmlDir = "wrapped-out"
			if i+1 < len(arguments) && !strings.HasPrefix(arguments[i+1], "--") {
				i++
				htmlDir = arguments[i]
			}
		case "--agent-line", "--grok-line":
			// --agent-line <agent>="<line>" (repeatable); --grok-line "<line>".
			if i+1 == len(arguments) {
				return errors.New(wrappedUsage)
			}
			i++
			agent, line, ok := "grok", arguments[i], true
			if arguments[i-1] == "--agent-line" {
				agent, line, ok = strings.Cut(arguments[i], "=")
				line = strings.Trim(line, `"'`)
			}
			if !ok || agent == "" {
				return errors.New(wrappedUsage)
			}
			if lines == nil {
				lines = map[string]string{}
			}
			lines[agent] = line
		case "--chrome", "--music":
			if i+1 == len(arguments) {
				return errors.New(wrappedUsage)
			}
			i++
			if arguments[i-1] == "--chrome" {
				chrome = arguments[i]
			} else {
				music = arguments[i]
			}
		case "--year":
			if i+1 == len(arguments) {
				return errors.New(wrappedUsage)
			}
			i++
			y, err := strconv.Atoi(arguments[i])
			if err != nil || y < 2000 || y > 9999 {
				return errors.New(wrappedUsage)
			}
			year = y
		default:
			return errors.New(wrappedUsage)
		}
	}
	if yes && !ask || (chrome != "" || music != "") && htmlDir == "" {
		return errors.New(wrappedUsage)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	report := wrapped.Collect(home, wrapped.Options{Year: year, Location: time.Local})
	if lines != nil {
		if err := report.ApplyPasted(lines); err != nil {
			return fmt.Errorf("fen wrapped --agent-line: %w", err)
		}
	}
	if ask {
		if err := askAgents(&report, home, yes); err != nil {
			return err
		}
	}
	if htmlDir != "" {
		// The cards render from the same report; PNGs need a local Chrome.
		if err := render.Write(report, htmlDir, render.FindChrome(home, chrome), music, render.DisplayName(), os.Stderr); err != nil {
			return err
		}
	}
	data, err := wrapped.Encode(report)
	if err != nil {
		return err
	}
	_, err = output.Write(data)
	return err
}

func askAgents(report *wrapped.Report, home string, yes bool) error {
	targets := wrapped.FindAskTargets(os.Getenv("PATH"))
	if len(targets) == 0 {
		return errors.New("fen wrapped --ask-agents: no agent CLI found (claude, codex, cursor-agent)")
	}
	prompt := wrapped.AskPrompt(wrapped.PersonaInputFrom(*report))
	var total int64
	var unknown []string
	for _, t := range targets {
		c := wrapped.EstimateAskCost(home, t.Agent, prompt)
		if !c.Known {
			unknown = append(unknown, t.Agent)
			fmt.Fprintf(os.Stderr, "will ask %s (%s): cost unknown, no measured run on record\n", t.Agent, wrapped.ToolsOff[t.Agent])
			continue
		}
		total += c.Total
		fmt.Fprintf(os.Stderr, "will ask %s (%s): about %d tokens, %d of them cached input (%s)\n", t.Agent, wrapped.ToolsOff[t.Agent], c.Total, c.Cached, c.Source)
	}
	fmt.Fprintf(os.Stderr, "total: about %d tokens", total)
	if len(unknown) > 0 {
		fmt.Fprintf(os.Stderr, ", plus %s unknown", strings.Join(unknown, " and "))
	}
	fmt.Fprintln(os.Stderr, ". The question holds only the numbers above and the persona list.")
	if !yes {
		if !isTerminal(os.Stdin) {
			return errors.New("fen wrapped --ask-agents: confirm interactively or pass --yes")
		}
		fmt.Fprint(os.Stderr, "Ask these agents? [y/N] ")
		answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			return errors.New("fen wrapped --ask-agents: not confirmed")
		}
	}
	dir, err := os.MkdirTemp("", "fen-wrapped-ask-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	picker := &wrapped.AgentAskPicker{Targets: targets, Run: wrapped.ExecRunner, Timeout: time.Minute, Dir: dir, Fallback: wrapped.DeterministicPicker{}}
	report.ApplyPicker(picker)
	for _, v := range picker.Votes {
		if v.Reason != "" {
			fmt.Fprintf(os.Stderr, "%s: %s %s\n", v.Agent, v.Reason, v.Detail)
		}
	}
	return nil
}
