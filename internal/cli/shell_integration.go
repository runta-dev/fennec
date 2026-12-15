package cli

import (
	"bufio"
	"context"
	"fennec/internal/launcher"
	"fennec/internal/setup"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const shellIntegrationDeclinedLine = "OK, your shell config is unchanged. To use Fennec, type fen claude."

type shellIntegrationResponse struct {
	Decided    bool              `json:"decided"`
	Enabled    bool              `json:"enabled"`
	Shell      string            `json:"shell"`
	Supported  bool              `json:"supported"`
	Files      []string          `json:"files"`
	Skipped    map[string]string `json:"skipped"`
	Snippet    string            `json:"snippet"`
	ReopenHint string            `json:"reopen_hint"`
	Notice     string            `json:"notice"`
}

func shellIntegrationSnippet(home, shell string) string {
	shims := filepath.Join(home, ".local/share/fennec/shims")
	switch filepath.Base(shell) {
	case "zsh", "bash":
		return launcher.ShellSourceBlock(filepath.Join(home, ".local/share/fennec/shell-init.sh"))
	case "fish":
		return "fish_add_path --prepend '" + strings.ReplaceAll(strings.ReplaceAll(shims, `\`, `\\`), "'", `\'`) + "'"
	default:
		return `export PATH='` + strings.ReplaceAll(shims, "'", `'"'"'`) + `':"$PATH"` + "\n# or use fen <agent>"
	}
}

func shellReopenHint(home, target string) string {
	if rel, err := filepath.Rel(filepath.Clean(home), filepath.Clean(target)); err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		target = "~/" + filepath.ToSlash(rel)
	}
	return fmt.Sprintf("Terminals that are already open need to be reopened (or run: source %s) to pick this up.", target)
}

func validShellIntegrationSource(s string) bool { return s == "app" || s == "cli" || s == "install" }

func getShellIntegration(ctx context.Context, home string) (shellIntegrationResponse, error) {
	rec, decided, err := launcher.ReadShellIntegration(home)
	if err != nil {
		return shellIntegrationResponse{}, err
	}
	shell := loginShell(ctx)
	zdot, xdg := setup.LocalShellDirectories(ctx)
	name := filepath.Base(shell)
	resp := shellIntegrationResponse{
		Decided: decided, Enabled: decided && rec.Enabled, Shell: name,
		Supported: launcher.SupportedShell(shell), Files: []string{}, Skipped: map[string]string{},
	}
	if decided && rec.NoticePending {
		resp.Notice = "migrated"
	}
	if !resp.Supported {
		resp.Snippet = shellIntegrationSnippet(home, shell)
		return resp, nil
	}
	for _, f := range launcher.PlannedShellFiles(launcher.ShellTargets{Home: home, Shell: shell, ZDotDir: zdot, XDGConfig: xdg}) {
		if reason := launcher.ShellFileUnwritableIn(home, f); reason != "" {
			resp.Skipped[f] = reason
		} else {
			resp.Files = append(resp.Files, f)
		}
	}
	if name == "zsh" || name == "bash" {
		resp.Files = append(resp.Files, filepath.Join(home, ".local/share/fennec/shell-init.sh"))
	}
	resp.Files = append(resp.Files, filepath.Join(home, ".local/share/fennec/shims"))
	if len(resp.Skipped) > 0 {
		resp.Snippet = shellIntegrationSnippet(home, shell)
	}
	return resp, nil
}

func writeShellConsent(home string, enabled bool, source string) error {
	agents := []string{}
	if enabled {
		agents = launcher.AllSupportedAgents()
	}
	return launcher.WriteShellIntegration(home, launcher.ShellIntegrationRecord{
		Version: launcher.ShellIntegrationVersion, Enabled: enabled, Agents: agents,
		Source: source, DecidedAt: time.Now().UTC().Format(time.RFC3339),
	})
}

func setShellIntegration(ctx context.Context, home, executable string, enabled bool, source string) (shellIntegrationResponse, error) {
	if !validShellIntegrationSource(source) {
		return shellIntegrationResponse{}, fmt.Errorf("invalid shell integration source %q", source)
	}
	shell := loginShell(ctx)
	name := filepath.Base(shell)
	if enabled && !launcher.SupportedShell(shell) {
		resp, err := getShellIntegration(ctx, home)
		resp.Enabled = false
		return resp, err
	}
	if err := writeShellConsent(home, enabled, source); err != nil {
		return shellIntegrationResponse{}, err
	}
	report := reconcileTerminalIntegration(ctx, home, executable)
	if !enabled {
		resp, err := getShellIntegration(ctx, home)
		if err != nil {
			return shellIntegrationResponse{}, err
		}
		for path, reason := range report.Shell.Skipped {
			resp.Skipped[path] = reason
		}
		return resp, nil
	}
	files := append([]string{}, report.Shell.Written...)
	if p := filepath.Join(home, ".local/share/fennec/shell-init.sh"); (name == "zsh" || name == "bash") && report.Shell.Error == "" {
		if _, err := os.Stat(p); err == nil {
			files = append(files, p)
		}
	}
	if p := filepath.Join(home, ".local/share/fennec/shims"); report.Shims == "" {
		if _, err := os.Stat(p); err == nil {
			files = append(files, p)
		}
	}
	skipped := report.Shell.Skipped
	if skipped == nil {
		skipped = map[string]string{}
	}
	resp := shellIntegrationResponse{
		Decided: true, Enabled: true, Shell: name, Supported: true, Files: files, Skipped: skipped,
	}
	if len(skipped) > 0 {
		resp.Snippet = shellIntegrationSnippet(home, shell)
	}
	if len(report.Shell.Written) > 0 {
		resp.ReopenHint = shellReopenHint(home, report.Shell.Written[0])
	}
	return resp, nil
}

func ackShellIntegrationNotice(home string) error {
	rec, decided, err := launcher.ReadShellIntegration(home)
	if err != nil || !decided || !rec.NoticePending {
		return err
	}
	rec.NoticePending = false
	return launcher.WriteShellIntegration(home, rec)
}

func writeShellList(output io.Writer, files []string, skipPrefix string, skipped map[string]string) {
	for _, f := range files {
		fmt.Fprintf(output, "  %s\n", f)
	}
	keys := make([]string, 0, len(skipped))
	for k := range skipped {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(output, "%s%s (%s)\n", skipPrefix, k, skipped[k])
	}
}

func enableShellIntegrationCLI(ctx context.Context, home, executable, source string, stdin io.Reader, output io.Writer, tty, yes bool) error {
	plan, err := getShellIntegration(ctx, home)
	if err != nil {
		return err
	}
	if !plan.Supported {
		fmt.Fprintf(output, "Unsupported login shell (%s). No files were changed.\nAdd Fennec's shims directory to your PATH:\n%s\n", plan.Shell, plan.Snippet)
		return nil
	}
	if !yes {
		if !tty {
			return fmt.Errorf("fen shell-integration on: cannot ask for confirmation without a terminal; pass --yes")
		}
		fmt.Fprintln(output, "Fennec shell integration lets you run supported agents directly from your terminal.\nFiles to update or create:")
		writeShellList(output, plan.Files, "  skipped: ", plan.Skipped)
		fmt.Fprint(output, "To undo later, run: fen shell-integration off\nEnable shell integration? [Y/n] ")
		answer, err := bufio.NewReader(stdin).ReadString('\n')
		a := strings.ToLower(strings.TrimSpace(answer))
		if err != nil && a == "" || a != "" && a != "y" && a != "yes" {
			if err := writeShellConsent(home, false, source); err != nil {
				return err
			}
			fmt.Fprintln(output, shellIntegrationDeclinedLine)
			return nil
		}
	}
	res, err := setShellIntegration(ctx, home, executable, true, source)
	if err != nil {
		return err
	}
	fmt.Fprintln(output, "Shell integration enabled.\nWritten:")
	writeShellList(output, res.Files, "Skipped: ", res.Skipped)
	if res.Snippet != "" {
		fmt.Fprintf(output, "Add this snippet to your shell configuration:\n%s\n", res.Snippet)
	}
	if res.ReopenHint != "" {
		fmt.Fprintln(output, res.ReopenHint)
	}
	return nil
}

func fenShellIntegrationCommand(args []string, output io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return runShellIntegrationCommand(ctx, home, exe, args, os.Stdin, output, isTerminal(os.Stdin))
}

func runShellIntegrationCommand(ctx context.Context, home, executable string, args []string, stdin io.Reader, output io.Writer, stdinTTY bool) error {
	action, rest := "status", []string{}
	if len(args) > 0 {
		action, rest = args[0], args[1:]
	}
	switch action {
	case "status":
		if len(rest) != 0 {
			return fmt.Errorf("usage: fen shell-integration [status | on [--yes] | off]")
		}
		res, err := getShellIntegration(ctx, home)
		if err != nil {
			return err
		}
		state := "not decided"
		if res.Decided && res.Enabled {
			state = "enabled"
		} else if res.Decided {
			state = "disabled"
		}
		fmt.Fprintf(output, "Shell integration: %s\nShell: %s (supported: %t)\n", state, res.Shell, res.Supported)
		writeShellList(output, res.Files, "Skipped: ", res.Skipped)
		if res.Snippet != "" {
			fmt.Fprintf(output, "Snippet:\n%s\n", res.Snippet)
		}
		return nil
	case "on":
		flags := flag.NewFlagSet("shell-integration on", flag.ContinueOnError)
		flags.SetOutput(output)
		yes := flags.Bool("yes", false, "Enable shell integration without asking")
		if err := flags.Parse(rest); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return fmt.Errorf("usage: fen shell-integration on [--yes]")
		}
		return enableShellIntegrationCLI(ctx, home, executable, "cli", stdin, output, stdinTTY, *yes)
	case "off":
		if len(rest) != 0 {
			return fmt.Errorf("usage: fen shell-integration off")
		}
		if _, err := setShellIntegration(ctx, home, executable, false, "cli"); err != nil {
			return err
		}
		fmt.Fprintln(output, "Shell integration disabled.")
		return nil
	default:
		return fmt.Errorf("usage: fen shell-integration [status | on [--yes] | off]")
	}
}

func installShellIntegrationConsent(ctx context.Context, home, executable string, stdin io.Reader, output io.Writer, tty, yes, noTakeover bool) error {
	if yes && noTakeover {
		return fmt.Errorf("cannot combine --yes and --no-takeover")
	}
	if noTakeover {
		if err := writeShellConsent(home, false, "install"); err != nil {
			return err
		}
		fmt.Fprintln(output, shellIntegrationDeclinedLine)
		return nil
	}
	if !yes {
		if _, decided, err := launcher.ReadShellIntegration(home); err != nil || decided || !tty {
			return err
		}
	}
	return enableShellIntegrationCLI(ctx, home, executable, "install", stdin, output, tty, yes)
}
