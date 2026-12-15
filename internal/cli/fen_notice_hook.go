package cli

import (
	"bufio"
	"errors"
	"fennec/internal/noticehook"
	"fmt"
	"io"
	"os"
	"strings"
)

const noticeHookUsage = "usage: fen notice-hook on|off <agent> [--yes]"

func noticeHookCommand(args []string, output io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		if len(args) > 0 && args[0] == "check" {
			return nil
		}
		return err
	}
	exe, _ := os.Executable()
	return runNoticeHook(args, home, exe, os.Stdin, output, isTerminal(os.Stdin), os.Getenv)
}

func runNoticeHook(args []string, home, exe string, stdin io.Reader, out io.Writer, stdinTTY bool, getenv func(string) string) error {
	if len(args) > 0 && args[0] == "check" {
		if len(args) == 2 {
			noticehook.Check(home, args[1], getenv, out)
		}
		return nil
	}
	yes, pos := false, []string(nil)
	for _, arg := range args {
		switch {
		case arg == "--yes":
			yes = true
		case strings.HasPrefix(arg, "-"):
			return errors.New(noticeHookUsage)
		default:
			pos = append(pos, arg)
		}
	}
	if len(pos) != 2 || (pos[0] != "on" && pos[0] != "off") {
		return errors.New(noticeHookUsage)
	}
	action, agent := pos[0], pos[1]
	if !noticehook.Supported(agent) {
		return fmt.Errorf("unsupported notice-hook agent %q (supported: %s)", agent, strings.Join(noticehook.SupportedAgents(), ", "))
	}
	if action == "off" {
		if err := noticehook.Disable(home, agent); err != nil {
			return err
		}
		_, err := fmt.Fprintf(out, "Disabled notice hook for %s.\n", agent)
		return err
	}
	target := noticehook.TargetPath(home, agent)
	fmt.Fprintf(out, "Fennec will write:\n  %s\n  %s\nRemove anytime with: fen notice-hook off %s\n", target, noticehook.RecordPath(home), agent)
	if !yes {
		if !stdinTTY {
			return errors.New("cannot ask for confirmation without a terminal; run in a terminal or pass --yes")
		}
		fmt.Fprint(out, "Proceed? [Y/n] ")
		answer, err := bufio.NewReader(stdin).ReadString('\n')
		a := strings.ToLower(strings.TrimSpace(answer))
		if (err != nil && a == "") || (a != "" && a != "y" && a != "yes") {
			fmt.Fprintln(out, "Canceled; no files were modified.")
			return nil
		}
	}
	if err := noticehook.Enable(home, agent, noticehook.ResolveDispatcher(home, exe)); err != nil {
		return err
	}
	fmt.Fprintf(out, "Enabled notice hook for %s (%s).\n", agent, target)
	if agent == "codex" {
		fmt.Fprintln(out, "Note: Codex requires [features] hooks = true in ~/.codex/config.toml and a one-time trust in /hooks.")
	}
	return nil
}
