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
)

const wrappedUsage = "usage: fen wrapped [--year <yyyy>] [--ask-agents [--yes]]"

// wrappedCommand prints the local year in review as JSON. By default it
// reads only this computer's agent logs and never the network; agents
// without local data are left out. --ask-agents (off by default) also asks
// each installed agent CLI to vote on the persona, after showing the cost
// and getting a yes.
func wrappedCommand(arguments []string, output io.Writer) error {
	year := time.Now().Year()
	ask, yes := false, false
	for i := 0; i < len(arguments); i++ {
		switch arguments[i] {
		case "--ask-agents":
			ask = true
		case "--yes":
			yes = true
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
	if yes && !ask {
		return errors.New(wrappedUsage)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	report := wrapped.Collect(home, wrapped.Options{Year: year, Location: time.Local})
	if ask {
		if err := askAgents(&report, yes); err != nil {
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

func askAgents(report *wrapped.Report, yes bool) error {
	targets := wrapped.FindAskTargets(os.Getenv("PATH"))
	if len(targets) == 0 {
		return errors.New("fen wrapped --ask-agents: no agent CLI found (claude, codex, cursor-agent)")
	}
	estimate := wrapped.EstimateTokens(wrapped.AskPrompt(wrapped.PersonaInputFrom(*report)))
	for _, t := range targets {
		fmt.Fprintf(os.Stderr, "will ask %s: about %d tokens (prompt and reply; the CLI's own system prompt adds more)\n", t.Agent, estimate)
	}
	fmt.Fprintf(os.Stderr, "total: about %d tokens. The question holds only the numbers above and the persona list.\n", estimate*len(targets))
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
	report.ApplyPicker(&wrapped.AgentAskPicker{Targets: targets, Run: wrapped.ExecRunner, Timeout: time.Minute, Dir: dir, Fallback: wrapped.DeterministicPicker{}})
	return nil
}
