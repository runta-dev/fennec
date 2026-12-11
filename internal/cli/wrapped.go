package cli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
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
	"unicode/utf8"

	"fennec/internal/wrapped"
	"fennec/internal/wrapped/render"
)

const wrappedUsage = "usage: fen year [--yes] [--year <yyyy>] [--json | [--no-open] [--html [dir]] [--chrome <path>]] [--agent-line <agent>=<line>]... [--grok-line <line>]"

const defaultAskAgentTimeout = 90 * time.Second

// wrappedIO is what "fen year" talks to; tests replace it.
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
	askTimeout       time.Duration
	resolveAgent     func(agent string) bool
	askAgent         func(ctx context.Context, agent, prompt string) (string, error)
}

// wrappedCommand builds the local year in review. It asks before reading;
// --yes skips the question. It then writes the page into the cache folder
// and opens it in the browser. --json prints the numbers instead; nothing
// is sent anywhere.
func wrappedCommand(arguments []string, output io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	cache, _ := os.UserCacheDir()
	host, _ := os.Hostname()
	// One lookup for this whole run: the login shell is probed once, at most.
	run := newWrappedPathResolver(home, os.Getenv)
	return runWrapped(arguments, wrappedIO{
		stdin: os.Stdin, stdout: output, stderr: os.Stderr,
		stdinTTY: isTerminal(os.Stdin), outTTY: isTerminal(os.Stdout) || isTerminal(os.Stderr),
		home: home, cacheDir: cache, getenv: os.Getenv, goos: runtime.GOOS, hostname: host,
		open: openInBrowser, now: time.Now, chrome: render.FindChrome, writeDeck: render.Write,
		collect: wrapped.Collect, detect: wrapped.Detect,
		askTimeout:   defaultAskAgentTimeout,
		resolveAgent: run.available,
		askAgent:     run.ask,
	})
}

type wrappedFlags struct {
	year              int
	yes, json, noOpen bool
	htmlDir, chrome   string
	lines             map[string]string
}

func parseWrapped(arguments []string, year int) (wrappedFlags, error) {
	f := wrappedFlags{year: year}
	for i := 0; i < len(arguments); i++ {
		switch arguments[i] {
		case "--yes":
			f.yes = true
		case "--json":
			f.json = true
		case "--no-open":
			f.noOpen = true
		case "--html":
			f.htmlDir = "year-out"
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

const supportedAgents = "fen year reads Claude Code, Codex, Cursor, Grok CLI, Grok Bot, Pi, Kimi Code and Antigravity. Use one of them, then run fen year again."

// writeWrappedConsent prints the same intro the desktop dialog shows, plainly.
func writeWrappedConsent(w io.Writer, goos string) {
	for _, line := range wrapped.IntroConsent(goos) {
		fmt.Fprintln(w, line)
	}
}

// writeAskConsent prints the optional consent explanation, then the
// [Y/n] question last so it sits immediately above the input. The
// AskPrompt block is wrapped in double quotes for display only; the
// prompt sent to agents stays unquoted.
func writeAskConsent(w io.Writer) {
	fmt.Fprintln(w)
	for _, line := range wrapped.AskIntro() {
		fmt.Fprintln(w, line)
	}
	promptLines := strings.Split(wrapped.AskPrompt, "\n")
	for i, line := range promptLines {
		switch {
		case i == 0 && i == len(promptLines)-1:
			fmt.Fprintf(w, "\"%s\"\n", line)
		case i == 0:
			fmt.Fprintf(w, "\"%s\n", line)
		case i == len(promptLines)-1:
			fmt.Fprintf(w, "%s\"\n", line)
		default:
			fmt.Fprintln(w, line)
		}
	}
	fmt.Fprintln(w, wrapped.AskCost)
	fmt.Fprintln(w, wrapped.AskQuestion)
}

// confirmAskAgents asks the optional question. Enter, y or yes agrees;
// n, no, anything else or end of input with no answer is no.
func confirmAskAgents(in *bufio.Reader, w io.Writer) bool {
	writeAskConsent(w)
	answer, err := in.ReadString('\n')
	a := strings.ToLower(strings.TrimSpace(answer))
	if err != nil && a == "" {
		return false
	}
	return a == "" || a == "y" || a == "yes"
}

func runWrapped(arguments []string, w wrappedIO) error {
	f, err := parseWrapped(arguments, w.now().Year())
	if err != nil {
		return err
	}
	w = withWrappedRunLookup(w)
	found := w.detect(w.home)
	if len(found) == 0 {
		return errors.New("No agent history found on this device, so there is nothing to wrap yet.\n" + supportedAgents)
	}
	writeWrappedConsent(w.stderr, w.goos)
	in := bufio.NewReader(w.stdin)
	if !f.yes {
		if !w.stdinTTY {
			return errors.New("fen year: cannot ask for confirmation here; run it in a terminal or pass --yes")
		}
		fmt.Fprint(w.stderr, "Continue? [Y/n] ")
		// Enter or y means yes. End of input with no answer is not a yes.
		answer, err := in.ReadString('\n')
		a := strings.ToLower(strings.TrimSpace(answer))
		if err != nil && a == "" || a != "" && a != "y" && a != "yes" {
			fmt.Fprintln(w.stderr, "Nothing was read.")
			return nil
		}
	}
	// Asking agents costs their quota, so it needs its own yes every time:
	// --yes and --json never ask and never start an agent. With no askable
	// CLI on this device the question is skipped and the greeting card is
	// omitted from the deck.
	resolve := w.resolveAgent
	askAgents := !f.yes && !f.json && w.stdinTTY && anyAskableCLI(resolve) && confirmAskAgents(in, w.stderr)
	report := w.collect(w.home, wrapped.Options{Year: f.year, Location: time.Local})
	if f.lines != nil {
		if err := report.ApplyPasted(f.lines); err != nil {
			return fmt.Errorf("fen year --agent-line: %w", err)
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
	reason := browserBlock(f.noOpen, w.getenv, w.goos, w.stdinTTY, w.outTTY)
	if askAgents {
		askLocalAgents(&report, w, nil)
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
	if reason == "" {
		if err := w.openPage(page); err == nil {
			fmt.Fprintf(w.stderr, "Opened Your Year with Agents %d in your browser.\n", f.year)
			fmt.Fprintln(w.stdout, page)
			return nil
		}
		reason = "failed"
	}
	switch reason {
	case "ssh":
		fmt.Fprintln(w.stderr, "No browser in this SSH session, so nothing was opened. Your Year with Agents is here:")
	case "display":
		fmt.Fprintln(w.stderr, "No display found, so nothing was opened. Your Year with Agents is here:")
	case "failed":
		fmt.Fprintln(w.stderr, "Could not open a browser, so nothing was opened. Your Year with Agents is here:")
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
		fmt.Fprintf(w.stderr, "  scp -r %s:%s ./year-%d\n", host, remote, f.year)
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

// Keep index.html as the recorded page. A fresh sibling on each launch gives
// Chrome a distinct file URL and preserves relative links to the deck assets.
func (w wrappedIO) openPage(page string) error {
	dir := filepath.Dir(page)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	src, err := os.Open(page)
	if err != nil {
		return err
	}
	defer src.Close()
	path := filepath.Join(dir, "fennec-wrapped-open-"+rand.Text()+".html")
	dst, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	err = errors.Join(err, dst.Close())
	if err == nil {
		err = w.open(path)
	}
	if err != nil {
		os.Remove(path)
		return err
	}
	for _, entry := range entries {
		if entry.Type().IsRegular() && wrappedOpenFile.MatchString(entry.Name()) {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
	return nil
}

var wrappedOpenFile = regexp.MustCompile(`^fennec-wrapped-open-[A-Z2-7]{26,}\.html$`)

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
		if err := w.writeDeck(r, f.htmlDir, chrome, "", w.stderr); err != nil {
			return "", err
		}
		removeStaleCards(f.htmlDir, r, chrome != "")
		abs, err := filepath.Abs(f.htmlDir)
		if err != nil {
			return f.htmlDir, nil
		}
		return abs, nil
	}
	if w.cacheDir == "" || wrapped.InDownloads(w.home, w.cacheDir) {
		return "", errors.New("fen year: no cache folder on this device; pass --html <dir>")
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
	if err := w.writeDeck(r, next, chrome, "", quietLog{w.stderr}); err != nil {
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

// localAgentAvailable is a standalone check: it builds a fresh resolver, so
// each call probes the login shell again and sees what is installed now.
func localAgentAvailable(agent, home string, getenv func(string) string) bool {
	return newWrappedPathResolver(home, getenv).available(agent)
}

// anyAskableCLI reports whether at least one agent with an ask mode has its
// CLI on this device. Desktop-only installs do not count.
func anyAskableCLI(resolve func(agent string) bool) bool {
	if resolve == nil {
		return false
	}
	for _, agent := range []string{"claude", "codex", "cursor", "pi"} {
		if wrapped.Askable(agent) && resolve(agent) {
			return true
		}
	}
	return false
}

func agentDisplayName(agent string) string {
	if name := wrapped.AgentName(agent); name != "" {
		return name
	}
	return agent
}

func agentCLIName(agent string) string {
	if agent == "cursor" {
		return "cursor-agent"
	}
	return agent
}

// askProgress is called just before each agent model call (1-based index).
type askProgress func(index, total int, agent string)

// askLocalAgents walks the ranked agents and asks up to wrapped.MaxAskAgents
// of them, each once, with wrapped.AskPrompt and nothing else: never the
// name typed on the cover, which the page puts in front of each note
// locally. Every agent that gives no note prints its reason on stderr; the
// notes and the skips then refresh only the greeting card.
func askLocalAgents(report *wrapped.Report, w wrappedIO, progress askProgress) {
	w = withWrappedRunLookup(w)
	resolve, ask := w.resolveAgent, w.askAgent
	timeout := w.askTimeout
	if timeout <= 0 {
		timeout = defaultAskAgentTimeout
	}
	var candidates []string
	for _, agent := range wrapped.RankAskCandidates(report.Agents, w.now()) {
		if !wrapped.Askable(agent) {
			continue
		}
		if !resolve(agent) {
			fmt.Fprintf(w.stderr, "%s skipped: %s CLI not found\n", agentDisplayName(agent), agentCLIName(agent))
			continue
		}
		candidates = append(candidates, agent)
		if len(candidates) >= wrapped.MaxAskAgents {
			break
		}
	}
	var quotes []wrapped.AgentQuote
	var skips []wrapped.AskSkip
	skip := func(agent, reason, detail string) {
		fmt.Fprintf(w.stderr, "%s skipped: %s\n", agentDisplayName(agent), detail)
		skips = append(skips, wrapped.AskSkip{Agent: agent, Reason: reason})
	}
	total := len(candidates)
	for i, agent := range candidates {
		if progress != nil {
			progress(i+1, total, agent)
		}
		fmt.Fprintf(w.stderr, "Asking %s...\n", agentDisplayName(agent))
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		raw, err := ask(ctx, agent, wrapped.AskPrompt)
		cancel()
		line, rejected := wrapped.QuoteFromReply(raw, wrapped.ProjectNamesForAsk(*report))
		if err == nil && line != "" && !looksSignedOut(raw) {
			fmt.Fprintf(w.stderr, "%s signed your card.\n", agentDisplayName(agent))
			quotes = append(quotes, wrapped.AgentQuote{Agent: agent, Line: line})
			continue
		}
		reason, detail := askSkipReason(agent, err, raw, rejected, timeout)
		skip(agent, reason, detail)
	}
	report.ApplyAskResults(quotes, skips)
}

// askRunError is a finished ask process that failed, with what it printed.
type askRunError struct {
	err            error
	stdout, stderr string
	exitCode       int
}

func (e *askRunError) Error() string { return e.err.Error() }
func (e *askRunError) Unwrap() error { return e.err }

// withWrappedRunLookup fills in the agent lookup and the ask runner when the
// caller gave none, with one resolver, so the run probes the login shell once.
func withWrappedRunLookup(w wrappedIO) wrappedIO {
	if w.resolveAgent != nil && w.askAgent != nil {
		return w
	}
	run := newWrappedPathResolver(w.home, w.getenv)
	if w.resolveAgent == nil {
		w.resolveAgent = run.available
	}
	if w.askAgent == nil {
		w.askAgent = run.ask
	}
	return w
}

// runLocalAgentAskWithExe runs "exe local-agent <agent> <args>" in a fresh
// empty directory that is removed afterwards. Stdin is closed and the quote
// comes from stdout only. The child gets its own session, so it has no
// controlling terminal: an agent CLI that touches /dev/tty from a
// background process group would otherwise be stopped by SIGTTOU or
// SIGTTIN and sit there until the timeout. The whole group is killed on
// timeout.
func runLocalAgentAskWithExe(ctx context.Context, exe, agent, prompt string) (string, error) {
	home, _ := os.UserHomeDir()
	return runLocalAgentAskEnv(ctx, exe, agent, prompt, newWrappedPathResolver(home, os.Getenv).askEnv())
}

// runLocalAgentAskEnv is runLocalAgentAskWithExe with the child environment
// given: a run passes the one built from its own resolver.
func runLocalAgentAskEnv(ctx context.Context, exe, agent, prompt string, env []string) (string, error) {
	tmpDir, err := os.MkdirTemp("", wrapped.AskTempDirPrefix)
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)
	args, ok := wrapped.AskAgentArgs(agent, prompt, tmpDir)
	if !ok {
		return "", fmt.Errorf("agent %q has no read-only ask mode", agent)
	}
	cmd := exec.CommandContext(ctx, exe, append([]string{"local-agent", agent}, args...)...)
	cmd.Dir = tmpDir
	// The service may run with launchd's minimal PATH; local-agent resolves the
	// CLI from its own PATH, so it gets the same augmented one as detection.
	cmd.Env = env
	cmd.Stdin = nil
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 2 * time.Second
	err = cmd.Run()
	out := stdout.String()
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if err != nil {
		code := -1
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		}
		return out, &askRunError{err: err, stdout: out, stderr: stderr.String(), exitCode: code}
	}
	return out, nil
}

// askSkipReason is the skip code for the card and the detailed reason for
// the terminal. A failed process shows its exit code and first stderr line,
// redacted.
func askSkipReason(agent string, err error, raw string, rejected bool, timeout time.Duration) (string, string) {
	var ar *askRunError
	errors.As(err, &ar)
	all := raw
	if ar != nil {
		all = ar.stdout + "\n" + ar.stderr
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled):
		return wrapped.SkipTimeout, "timed out after " + timeout.Round(time.Second).String()
	case looksSignedOut(all):
		return wrapped.SkipNotSignedIn, "not signed in"
	case ar != nil && strings.Contains(ar.stderr, "is not installed"):
		return wrapped.SkipNotFound, agentCLIName(agent) + " CLI not found"
	case ar != nil:
		detail := fmt.Sprintf("exit %d", ar.exitCode)
		if first := firstNonEmptyLine(ar.stderr); first != "" {
			detail += ": " + redactAskLine(first)
		}
		return wrapped.SkipFailed, detail
	case err != nil:
		return wrapped.SkipFailed, redactAskLine(err.Error())
	case rejected:
		return wrapped.SkipRejected, "the note had numbers, dates or names, so it was left off the card"
	}
	return wrapped.SkipEmpty, "returned empty output"
}

// looksSignedOut reports an agent CLI's sign-in message. Claude prints its
// own on stdout, so stdout and stderr are both checked.
func looksSignedOut(text string) bool {
	lower := strings.ToLower(text)
	for _, s := range []string{"not logged in", "please run /login", "please log in", "please login", "not signed in", "authentication required", "unauthorized", "invalid api key", "login required"} {
		if strings.Contains(lower, s) {
			return true
		}
	}
	return false
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

var (
	askSecretRe = regexp.MustCompile(`(?i)(bearer\s+\S+|(api[_-]?key|token|secret|password|cookie|authorization|session)["']?\s*[=:]\s*(bearer\s+|basic\s+)?\S+|sk-[a-z0-9_-]{8,}|gh[pousr]_[a-z0-9]{8,}|eyJ[a-z0-9_-]{10,}(\.[a-z0-9_-]+)*|[a-z0-9_-]{32,})`)
	askHomeRe   = regexp.MustCompile(`(/Users/|/home/|/root\b|~/)\S*`)
)

// redactAskLine keeps a stderr line safe for the terminal: no tokens,
// cookies, bearer values, API keys, long secret-like strings or home paths.
func redactAskLine(s string) string {
	s = strings.TrimSpace(s)
	s = askSecretRe.ReplaceAllString(s, "[redacted]")
	s = askHomeRe.ReplaceAllString(s, "[path]")
	if utf8.RuneCountInString(s) > 160 {
		s = string([]rune(s)[:157]) + "..."
	}
	return s
}
