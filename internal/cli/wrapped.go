package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"fennec/internal/launcher"
	"fennec/internal/wrapped"
	"fennec/internal/wrapped/render"
)

const wrappedUsage = "usage: fen wrapped [--yes] [--year <yyyy>] [--ask-agent] [--json | [--no-open] [--html [dir]] [--chrome <path>]] [--agent-line <agent>=<line>]... [--grok-line <line>]"

const defaultAskAgentTimeout = 90 * time.Second

// wrappedIO is what "fen wrapped" talks to; tests replace it.
type wrappedIO struct {
	stdin            io.Reader
	stdout, stderr   io.Writer
	stdinTTY, outTTY bool
	home, cacheDir   string
	getenv           func(string) string
	goos, hostname   string
	open             func(path string) error
	now              func() time.Time
	chrome           func(home, override string) string
	writeDeck        func(r wrapped.Report, dir, chrome, name string, log io.Writer) error
	collect          func(home string, opt wrapped.Options) wrapped.Report
	detect           func(home string) []string
	displayName      func() string
	askTimeout       time.Duration
	resolveAgent     func(agent string) bool
	askAgent         func(ctx context.Context, agent, prompt string) (string, error)
}

// wrappedCommand builds the local year in review. It lists the agents
// found on this computer (existence checks only), asks before reading,
// then writes the page into the cache folder and opens it in the browser.
// --json prints the numbers instead; nothing is sent anywhere.
func wrappedCommand(arguments []string, output io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	cache, _ := os.UserCacheDir()
	host, _ := os.Hostname()
	return runWrapped(arguments, wrappedIO{
		stdin: os.Stdin, stdout: output, stderr: os.Stderr,
		stdinTTY: isTerminal(os.Stdin), outTTY: isTerminal(os.Stdout) || isTerminal(os.Stderr),
		home: home, cacheDir: cache, getenv: os.Getenv, goos: runtime.GOOS, hostname: host,
		open: openInBrowser, now: time.Now, chrome: render.FindChrome, writeDeck: render.Write,
		collect: wrapped.Collect, detect: wrapped.Detect, displayName: render.DisplayName,
		askTimeout:   defaultAskAgentTimeout,
		resolveAgent: func(agent string) bool { return localAgentAvailable(agent, home, os.Getenv) },
		askAgent:     runLocalAgentAsk,
	})
}

type wrappedFlags struct {
	year                        int
	yes, json, noOpen, askAgent bool
	htmlDir, chrome             string
	lines                       map[string]string
}

// shouldAskAgents decides whether this wrapped run asks local agents for a
// short line about the user's year. Kept in one place so gating or consent
// can be added later without changing callers.
func shouldAskAgents(f wrappedFlags) bool {
	return f.askAgent
}

func parseWrapped(arguments []string, year int) (wrappedFlags, error) {
	f := wrappedFlags{year: year}
	for i := 0; i < len(arguments); i++ {
		switch arguments[i] {
		case "--yes":
			f.yes = true
		case "--ask-agent":
			f.askAgent = true
		case "--json":
			f.json = true
		case "--no-open":
			f.noOpen = true
		case "--html":
			f.htmlDir = "wrapped-out"
			if i+1 < len(arguments) && !strings.HasPrefix(arguments[i+1], "--") {
				i++
				f.htmlDir = arguments[i]
			}
		case "--agent-line", "--grok-line":
			// --agent-line <agent>="<line>" (repeatable); --grok-line "<line>".
			if i+1 == len(arguments) {
				return f, errors.New(wrappedUsage)
			}
			i++
			agent, line, ok := "grok", arguments[i], true
			if arguments[i-1] == "--agent-line" {
				agent, line, ok = strings.Cut(arguments[i], "=")
				line = strings.Trim(line, `"'`)
			}
			if !ok || agent == "" {
				return f, errors.New(wrappedUsage)
			}
			if f.lines == nil {
				f.lines = map[string]string{}
			}
			f.lines[agent] = line
		case "--chrome":
			if i+1 == len(arguments) {
				return f, errors.New(wrappedUsage)
			}
			i++
			f.chrome = arguments[i]
		case "--year":
			if i+1 == len(arguments) {
				return f, errors.New(wrappedUsage)
			}
			i++
			y, err := strconv.Atoi(arguments[i])
			if err != nil || y < 2000 || y > 9999 {
				return f, errors.New(wrappedUsage)
			}
			f.year = y
		default:
			return f, errors.New(wrappedUsage)
		}
	}
	if f.json && (f.noOpen || f.htmlDir != "" || f.chrome != "") {
		return f, errors.New(wrappedUsage)
	}
	return f, nil
}

const supportedAgents = "fen wrapped reads Claude Code, Codex, Cursor, Grok CLI, Grok Bot, Pi, Kimi Code and Antigravity. Use one of them, then run fen wrapped again."

func cliAgentHistoryPath(agent, goos string) string {
	switch agent {
	case "claude":
		return "~/.claude/{projects,transcripts}"
	case "codex":
		return "~/.codex/{sessions,archived_sessions}"
	case "cursor":
		switch goos {
		case "darwin":
			return "~/Library/Application Support/Cursor/User/globalStorage/state.vscdb, ~/.cursor/chats"
		case "linux":
			return "~/.config/Cursor/User/globalStorage/state.vscdb, ~/.cursor/chats"
		default:
			return "~/Library/Application Support/Cursor/User/globalStorage/state.vscdb or ~/.config/Cursor/User/globalStorage/state.vscdb, ~/.cursor/chats"
		}
	case "grok":
		return "~/.grok/sessions"
	case "grokbot":
		return "~/.grok/agent-host-daemon/sessions"
	case "pi":
		return "~/.pi/agent/sessions"
	case "kimi":
		return "~/.kimi-code/sessions"
	case "agy":
		return "~/.gemini/antigravity-cli/brain"
	default:
		return ""
	}
}

func writeWrappedConsent(w io.Writer, found []string, goos string) {
	fmt.Fprintln(w, "fen wrapped runs locally on this computer. It makes no model calls and uses 0 tokens.")
	fmt.Fprintln(w, "It computes counts only (sessions, messages, days, tokens where available).")
	fmt.Fprintln(w, "No session or conversation content is shown, stored, or uploaded.")
	fmt.Fprintln(w, "Reading local agent history:")
	width := 0
	for _, agent := range found {
		if n := len(wrapped.AgentNames[agent]); n > width {
			width = n
		}
	}
	for _, agent := range found {
		name := wrapped.AgentNames[agent]
		if path := cliAgentHistoryPath(agent, goos); path != "" {
			fmt.Fprintf(w, "  %-*s  %s\n", width, name, path)
		} else {
			fmt.Fprintf(w, "  %s\n", name)
		}
	}
}

func runWrapped(arguments []string, w wrappedIO) error {
	f, err := parseWrapped(arguments, w.now().Year())
	if err != nil {
		return err
	}
	found := w.detect(w.home)
	if len(found) == 0 {
		return errors.New("No agent history found on this machine, so there is nothing to wrap yet.\n" + supportedAgents)
	}
	writeWrappedConsent(w.stderr, found, w.goos)
	if !f.yes {
		if !w.stdinTTY {
			return errors.New("fen wrapped: cannot ask for confirmation here; run it in a terminal or pass --yes")
		}
		fmt.Fprint(w.stderr, "Continue? [Y/n] ")
		// Enter or y means yes. End of input with no answer is not a yes.
		answer, err := bufio.NewReader(w.stdin).ReadString('\n')
		a := strings.ToLower(strings.TrimSpace(answer))
		if err != nil && a == "" || a != "" && a != "y" && a != "yes" {
			fmt.Fprintln(w.stderr, "Nothing was read.")
			return nil
		}
	}
	report := w.collect(w.home, wrapped.Options{Year: f.year, Location: time.Local})
	if f.lines != nil {
		if err := report.ApplyPasted(f.lines); err != nil {
			return fmt.Errorf("fen wrapped --agent-line: %w", err)
		}
	}
	if len(report.Agents) == 0 && len(report.Unreadable) == 0 {
		return fmt.Errorf("No agent activity found for %d, so there is nothing to wrap yet.\n%s", f.year, supportedAgents)
	}
	for _, note := range wrappedNotes(report, found) {
		fmt.Fprintln(w.stderr, note)
	}
	if len(report.Agents) == 0 {
		return fmt.Errorf("No agent history could be read for %d, so there is nothing to wrap yet. Check that this account can read the agents' folders.", f.year)
	}
	if shouldAskAgents(f) {
		askLocalAgents(&report, w)
	}
	if f.json {
		data, err := wrapped.Encode(report)
		if err != nil {
			return err
		}
		_, err = w.stdout.Write(data)
		return err
	}
	dir, err := writeWrapped(report, f, w)
	if err != nil {
		return err
	}
	page := filepath.Join(dir, "index.html")
	reason := browserBlock(f.noOpen, w.getenv, w.goos, w.stdinTTY, w.outTTY)
	if reason == "" {
		if err := w.open(page); err == nil {
			fmt.Fprintf(w.stderr, "Opened your %d Wrapped in your browser.\n", f.year)
			fmt.Fprintln(w.stdout, page)
			return nil
		}
		reason = "failed"
	}
	switch reason {
	case "ssh":
		fmt.Fprintln(w.stderr, "No browser in this SSH session, so nothing was opened. Your Wrapped is here:")
	case "display":
		fmt.Fprintln(w.stderr, "No display found, so nothing was opened. Your Wrapped is here:")
	case "failed":
		fmt.Fprintln(w.stderr, "Could not open a browser, so nothing was opened. Your Wrapped is here:")
	}
	fmt.Fprintln(w.stdout, page)
	if reason == "ssh" {
		remote := dir
		if rel, err := filepath.Rel(w.home, dir); err == nil && !strings.HasPrefix(rel, "..") {
			remote = filepath.ToSlash(rel)
		}
		host := w.hostname
		if host == "" {
			host = "this-computer"
		}
		fmt.Fprintln(w.stderr, "To view it, copy the folder to a computer with a browser:")
		fmt.Fprintf(w.stderr, "  scp -r %s:%s ./wrapped-%d\n", host, remote, f.year)
	}
	return nil
}

// wrappedNotes are the short lines about partial sources: agents found
// with no activity that year, agents whose logs keep no token counts or
// model names, and files that could not be read. Never paths.
func wrappedNotes(r wrapped.Report, found []string) []string {
	var notes []string
	withTokens, withModels := 0, 0
	for _, s := range r.Agents {
		if s.Tokens != nil {
			withTokens++
		}
		if s.Models != nil {
			withModels++
		}
	}
	for _, agent := range wrapped.Agents {
		name := wrapped.AgentNames[agent]
		_, active := r.Agents[agent]
		if n := r.Unreadable[agent]; n > 0 {
			files := "files"
			if n == 1 {
				files = "file"
			}
			notes = append(notes, fmt.Sprintf("Skipped %d %s %s that could not be read (permission denied or similar).", n, name, files))
		}
		if !active {
			if containsString(found, agent) && r.Unreadable[agent] == 0 {
				notes = append(notes, fmt.Sprintf("%s: no activity in %d.", name, r.Year))
			}
			continue
		}
	}
	// One line per metric, naming every agent whose local data lacks it.
	for _, m := range []struct{ metric, what, some, none string }{
		{"tokens", "token counts", "so token totals are a lower bound", ""},
		{"models", "model names", "so the models card uses your other agents", ""},
	} {
		var names []string
		for _, agent := range wrapped.Untracked(r, m.metric) {
			names = append(names, wrapped.AgentNames[agent])
		}
		if len(names) == 0 {
			continue
		}
		keep := "keeps"
		if len(names) > 1 {
			keep = "keep"
		}
		line := wrapped.JoinAnd(names) + " " + keep + " no " + m.what + " locally"
		if (m.metric == "tokens" && withTokens > 0) || (m.metric == "models" && withModels > 0) {
			line += ", " + m.some
		}
		notes = append(notes, line+".")
	}
	return notes
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// browserBlock is why the page must not be opened, or "" to open it:
// "flag" (--no-open), "ssh" (SSH_CONNECTION, SSH_CLIENT or SSH_TTY set),
// "display" (Linux with neither DISPLAY nor WAYLAND_DISPLAY), or
// "noninteractive" (stdin is not a terminal, or neither stdout nor stderr is).
func browserBlock(noOpen bool, getenv func(string) string, goos string, stdinTTY, outTTY bool) string {
	switch {
	case noOpen:
		return "flag"
	case getenv("SSH_CONNECTION") != "" || getenv("SSH_CLIENT") != "" || getenv("SSH_TTY") != "":
		return "ssh"
	case goos == "linux" && getenv("DISPLAY") == "" && getenv("WAYLAND_DISPLAY") == "":
		return "display"
	case !stdinTTY || !outTTY:
		return "noninteractive"
	}
	return ""
}

// openCommand is the default-browser opener for goos.
func openCommand(goos, path string) (string, []string) {
	switch goos {
	case "darwin":
		return "open", []string{path}
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", path}
	}
	return "xdg-open", []string{path}
}

// openInBrowser starts the opener with no terminal attached and waits up
// to three seconds: a missing opener or a quick failure is an error, an
// opener still running then is taken as opened.
func openInBrowser(path string) error {
	name, args := openCommand(runtime.GOOS, path)
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(3 * time.Second):
		return nil
	}
}

// writeWrapped writes the deck and returns its folder. The default is the
// year's cache folder, rebuilt beside it and swapped in so a failed run
// never leaves half a page; --html writes the chosen folder in place.
func writeWrapped(r wrapped.Report, f wrappedFlags, w wrappedIO) (string, error) {
	chrome := w.chrome(w.home, f.chrome)
	if f.htmlDir != "" {
		if err := w.writeDeck(r, f.htmlDir, chrome, w.displayName(), w.stderr); err != nil {
			return "", err
		}
		removeStaleCards(f.htmlDir, r, chrome != "")
		abs, err := filepath.Abs(f.htmlDir)
		if err != nil {
			return f.htmlDir, nil
		}
		return abs, nil
	}
	if w.cacheDir == "" {
		return "", errors.New("fen wrapped: no cache folder on this computer; pass --html <dir>")
	}
	dir := filepath.Join(w.cacheDir, "fennec", "wrapped", strconv.Itoa(f.year))
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return "", err
	}
	next, err := os.MkdirTemp(parent, strconv.Itoa(f.year)+".new-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(next)
	if track, err := os.ReadFile(filepath.Join(dir, "music.mp3")); err == nil {
		if err := os.WriteFile(filepath.Join(next, "music.mp3"), track, 0600); err != nil {
			return "", err
		}
	}
	if chrome == "" {
		fmt.Fprintln(w.stderr, "No local Chrome found, so the page has no PNG share cards. Pass --chrome <path> to add them.")
	}
	if err := w.writeDeck(r, next, chrome, w.displayName(), quietLog{w.stderr}); err != nil {
		return "", err
	}
	old := dir + ".old"
	_ = os.RemoveAll(old)
	if _, err := os.Stat(dir); err == nil {
		if err := os.Rename(dir, old); err != nil {
			return "", err
		}
	}
	if err := os.Rename(next, dir); err != nil {
		_ = os.Rename(old, dir)
		return "", err
	}
	_ = os.RemoveAll(old)
	return dir, nil
}

var cardPNG = regexp.MustCompile(`^card-([0-9]+)\.png$`)

// removeStaleCards deletes card-N.png files the new deck does not have:
// beyond the card count, or every one when no PNGs were made. Other files
// are left alone.
func removeStaleCards(dir string, r wrapped.Report, pngs bool) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		m := cardPNG.FindStringSubmatch(e.Name())
		if m == nil || !e.Type().IsRegular() {
			continue
		}
		if n, _ := strconv.Atoi(m[1]); !pngs || n > render.Cards(r) || n < 1 {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// quietLog drops the per-file "wrote" lines and the music hint that
// render.Write prints, and passes the rest (a PNG failure) through.
type quietLog struct{ w io.Writer }

func (q quietLog) Write(p []byte) (int, error) {
	for _, line := range bytes.SplitAfter(p, []byte("\n")) {
		s := string(line)
		if s == "" || strings.HasPrefix(s, "wrote ") || strings.HasPrefix(s, "no music:") || strings.HasPrefix(s, "no local Chrome found") {
			continue
		}
		if _, err := q.w.Write(line); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func localAgentAvailable(agent, home string, getenv func(string) string) bool {
	if !launcher.Supported[agent] {
		return false
	}
	self, err := os.Executable()
	if err != nil {
		return false
	}
	path := ""
	if getenv != nil {
		path = getenv("PATH")
	}
	shimDir := filepath.Join(home, ".local", "share", "fennec", "shims")
	_, err = launcher.ResolveOriginal(agent, path, shimDir, self)
	return err == nil
}

// askLocalAgents picks up to wrapped.MaxAskAgents ranked askable local agents
// (skipping unsupported or missing agents without spending an ask) and runs
// each picked agent once. A runtime failure or empty reply is skipped quietly
// without starting an extra ask.
func askLocalAgents(report *wrapped.Report, w wrappedIO) {
	resolve := w.resolveAgent
	if resolve == nil {
		resolve = func(agent string) bool { return localAgentAvailable(agent, w.home, w.getenv) }
	}
	ask := w.askAgent
	if ask == nil {
		ask = runLocalAgentAsk
	}
	timeout := w.askTimeout
	if timeout <= 0 {
		timeout = defaultAskAgentTimeout
	}
	var picked []string
	for _, agent := range wrapped.RankAskCandidates(report.Agents, w.now()) {
		if _, ok := wrapped.AskAgentArgs(agent, ""); !ok {
			continue
		}
		if !resolve(agent) {
			continue
		}
		picked = append(picked, agent)
		if len(picked) >= wrapped.MaxAskAgents {
			break
		}
	}
	var quotes []wrapped.AgentQuote
	for _, agent := range picked {
		name := wrapped.AgentNames[agent]
		if name == "" {
			name = agent
		}
		fmt.Fprintf(w.stderr, "Asking %s... ", name)
		prompt := wrapped.BuildAskPrompt(*report, agent)
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		raw, err := ask(ctx, agent, prompt)
		cancel()
		quote := wrapped.CleanAgentQuote(raw)
		if err != nil || quote == "" {
			fmt.Fprintln(w.stderr, "skipped")
			continue
		}
		fmt.Fprintln(w.stderr, "done")
		quotes = append(quotes, wrapped.AgentQuote{Agent: agent, Line: quote})
	}
	if len(quotes) > 0 {
		report.ApplyAgentQuotes(quotes)
	}
}

func runLocalAgentAsk(ctx context.Context, agent, prompt string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return runLocalAgentAskWithExe(ctx, exe, agent, prompt)
}

func runLocalAgentAskWithExe(ctx context.Context, exe, agent, prompt string) (string, error) {
	args, ok := wrapped.AskAgentArgs(agent, prompt)
	if !ok {
		return "", fmt.Errorf("agent %q does not support read-only ask mode", agent)
	}
	tmpDir, err := os.MkdirTemp("", wrapped.AskTempDirPrefix)
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)

	argv := append([]string{"local-agent", agent}, args...)
	cmd := exec.CommandContext(ctx, exe, argv...)
	cmd.Dir = tmpDir
	cmd.Stdin = nil
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return stdout.String(), nil
}
