package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"fennec/internal/wrapped"
)

type wrappedFake struct {
	io        wrappedIO
	stdout    bytes.Buffer
	stderr    bytes.Buffer
	opened    []string
	collected int
}

func newWrappedFake(t *testing.T, found []string, input string, tty bool) *wrappedFake {
	t.Helper()
	f := &wrappedFake{}
	f.io = wrappedIO{
		stdin: strings.NewReader(input), stdout: &f.stdout, stderr: &f.stderr,
		stdinTTY: tty, outTTY: tty, home: t.TempDir(), cacheDir: t.TempDir(),
		getenv: func(string) string { return "" }, goos: "darwin", hostname: "devbox",
		open:   func(p string) error { f.opened = append(f.opened, p); return nil },
		now:    func() time.Time { return time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC) },
		chrome: func(string, string) string { return "" },
		writeDeck: func(r wrapped.Report, dir, chrome, name string, log io.Writer) error {
			io.WriteString(log, "wrote "+filepath.Join(dir, "index.html")+"\n")
			io.WriteString(log, "no music: put a looping track somewhere\n")
			if err := os.MkdirAll(dir, 0700); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dir, "index.html"), []byte("deck"), 0600)
		},
		collect: func(string, wrapped.Options) wrapped.Report {
			f.collected++
			return wrapped.Report{Year: 2026, Agents: map[string]wrapped.Stats{
				"claude": {Tokens: &wrapped.Tokens{Total: 1}, Models: &wrapped.ModelStats{}},
				"cursor": {Unavailable: []string{"tokens", "models"}},
			}}
		},
		detect:      func(string) []string { return found },
		displayName: func() string { return "" },
	}
	return f
}

func TestWrappedNoAgentsSkipsPrompt(t *testing.T) {
	f := newWrappedFake(t, nil, "y\n", true)
	err := runWrapped(nil, f.io)
	if err == nil || !strings.HasPrefix(err.Error(), "No agent history found on this machine") || !strings.Contains(err.Error(), "Kimi Code and Antigravity") {
		t.Fatalf("err %v", err)
	}
	if f.stderr.Len() != 0 || f.collected != 0 {
		t.Fatalf("prompted or read: %q %d", f.stderr.String(), f.collected)
	}
}

func TestWrappedNonTTYNeedsYes(t *testing.T) {
	f := newWrappedFake(t, []string{"claude"}, "y\n", false)
	err := runWrapped(nil, f.io)
	if err == nil || err.Error() != "fen wrapped: cannot ask for confirmation here; run it in a terminal or pass --yes" || f.collected != 0 {
		t.Fatalf("err %v collected %d", err, f.collected)
	}
	want := "Fen Wrapped will run on this computer to generate your Agents Wrapped. Nothing leaves this machine.\n" +
		"It makes no model calls and uses 0 tokens.\n" +
		"It computes counts only (sessions, messages, days, tokens where available).\n" +
		"No session or conversation content is shown, stored, or uploaded.\n"
	if f.stderr.String() != want {
		t.Fatalf("stderr %q, want %q", f.stderr.String(), want)
	}
}

func TestWrappedDecline(t *testing.T) {
	// End of input with no answer (a closed terminal, Ctrl-D) is not a yes.
	for _, answer := range []string{"n\n", "N\n", "no\n", "nope\n", "", "   "} {
		f := newWrappedFake(t, []string{"claude", "codex", "cursor"}, answer, true)
		if err := runWrapped(nil, f.io); err != nil {
			t.Fatal(err)
		}
		want := "Fen Wrapped will run on this computer to generate your Agents Wrapped. Nothing leaves this machine.\n" +
			"It makes no model calls and uses 0 tokens.\n" +
			"It computes counts only (sessions, messages, days, tokens where available).\n" +
			"No session or conversation content is shown, stored, or uploaded.\n" +
			"Continue? [Y/n] Nothing was read.\n"
		if f.stderr.String() != want || f.collected != 0 || f.stdout.Len() != 0 || len(f.opened) != 0 {
			t.Fatalf("%q: stderr %q collected %d", answer, f.stderr.String(), f.collected)
		}
	}
}

func TestWrappedConsentPrompt(t *testing.T) {
	wantLines := []string{
		"Fen Wrapped will run on this computer to generate your Agents Wrapped. Nothing leaves this machine.",
		"It makes no model calls and uses 0 tokens.",
		"It computes counts only (sessions, messages, days, tokens where available).",
		"No session or conversation content is shown, stored, or uploaded.",
		"Continue? [Y/n] ",
	}
	wantPrompt := strings.Join(wantLines, "\n")

	for _, tc := range []struct {
		name  string
		goos  string
		found []string
	}{
		{name: "linux-all", goos: "linux", found: wrapped.Agents},
		{name: "darwin-all", goos: "darwin", found: wrapped.Agents},
		{name: "single-agent", goos: "darwin", found: []string{"codex"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newWrappedFake(t, tc.found, "n\n", true)
			f.io.goos = tc.goos
			if err := runWrapped(nil, f.io); err != nil {
				t.Fatal(err)
			}
			got := f.stderr.String()
			want := wantPrompt + "Nothing was read.\n"
			if got != want {
				t.Fatalf("consent output = %q, want %q", got, want)
			}
			promptPart := strings.TrimSuffix(got, "Nothing was read.\n")
			lines := strings.Split(promptPart, "\n")
			if len(lines) != 5 {
				t.Fatalf("prompt line count = %d, want 5: %q", len(lines), lines)
			}
			for i, wantLine := range wantLines {
				if lines[i] != wantLine {
					t.Fatalf("line %d = %q, want %q", i+1, lines[i], wantLine)
				}
			}
			for _, forbidden := range []string{
				"Reading local agent history:",
				"~/.claude",
				"~/.codex",
				"~/.cursor",
				"state.vscdb",
				"~/.grok",
				"~/.pi",
				"~/.kimi-code",
				"~/.gemini",
				"Claude Code",
				"Codex",
				"Cursor",
				"Grok CLI",
				"Grok Bot",
				"Kimi Code",
				"Antigravity",
			} {
				if strings.Contains(got, forbidden) {
					t.Fatalf("consent output unexpectedly contains %q:\n%s", forbidden, got)
				}
			}
			lower := strings.ToLower(got)
			if strings.Contains(lower, "favorite") || strings.Contains(lower, "favourite") || strings.Contains(got, " AI") || strings.Contains(got, "AI ") || strings.Contains(got, "\u2014") {
				t.Fatalf("consent violates copy rules:\n%s", got)
			}
		})
	}
}

func TestWrappedYesOpensCachePageAndRebuilds(t *testing.T) {
	f := newWrappedFake(t, []string{"claude", "codex", "cursor"}, "\n", true)
	if err := runWrapped(nil, f.io); err != nil {
		t.Fatal(err)
	}
	page := filepath.Join(f.io.cacheDir, "fennec", "wrapped", "2026", "index.html")
	if len(f.opened) != 1 || f.opened[0] != page || f.stdout.String() != page+"\n" {
		t.Fatalf("opened %v stdout %q", f.opened, f.stdout.String())
	}
	got := f.stderr.String()
	for _, want := range []string{"Continue? [Y/n] ", "Codex: no activity in 2026.\n", "Cursor keeps no token counts locally, so token totals are a lower bound.\n",
		"Cursor keeps no model names locally, so the models card uses your other agents.\n", "No local Chrome found", "Opened your 2026 Wrapped in your browser.\n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("stderr %q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "wrote ") || strings.Contains(got, "no music:") {
		t.Fatalf("not quiet: %q", got)
	}
	// A rerun rebuilds the year's folder: music stays, anything else goes.
	dir := filepath.Dir(page)
	os.WriteFile(filepath.Join(dir, "music.mp3"), []byte("track"), 0600)
	os.WriteFile(filepath.Join(dir, "card-9.png"), []byte("old"), 0600)
	f.io.stdin = strings.NewReader("y\n")
	if err := runWrapped(nil, f.io); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "music.mp3")); string(b) != "track" {
		t.Fatal("music not carried over")
	}
	if _, err := os.Stat(filepath.Join(dir, "card-9.png")); !os.IsNotExist(err) {
		t.Fatal("stale card kept")
	}
	entries, _ := os.ReadDir(filepath.Dir(dir))
	if len(entries) != 1 || entries[0].Name() != "2026" {
		t.Fatalf("leftovers %v", entries)
	}
}

func TestWrappedYesWithoutNewline(t *testing.T) {
	for _, answer := range []string{"y", "Y", "y\n", "Y\n"} {
		f := newWrappedFake(t, []string{"claude"}, answer, true)
		if err := runWrapped(nil, f.io); err != nil || f.collected != 1 {
			t.Fatalf("%q: err %v collected %d", answer, err, f.collected)
		}
	}
}

func TestWrappedYesNonInteractivePrintsPath(t *testing.T) {
	f := newWrappedFake(t, []string{"claude"}, "", false)
	if err := runWrapped([]string{"--yes"}, f.io); err != nil {
		t.Fatal(err)
	}
	if len(f.opened) != 0 || !strings.HasSuffix(f.stdout.String(), filepath.Join("fennec", "wrapped", "2026", "index.html")+"\n") {
		t.Fatalf("opened %v stdout %q", f.opened, f.stdout.String())
	}
	if strings.Contains(f.stderr.String(), "Continue?") || strings.Contains(f.stderr.String(), "nothing was opened") {
		t.Fatalf("stderr %q", f.stderr.String())
	}
}

func TestWrappedSSHPrintsPathAndCopyHint(t *testing.T) {
	f := newWrappedFake(t, []string{"claude"}, "y\n", true)
	f.io.cacheDir = filepath.Join(f.io.home, ".cache")
	f.io.goos = "linux"
	f.io.getenv = func(k string) string {
		if k == "SSH_CONNECTION" {
			return "10.0.0.1 5000 10.0.0.2 22"
		}
		return ""
	}
	if err := runWrapped(nil, f.io); err != nil {
		t.Fatal(err)
	}
	if len(f.opened) != 0 {
		t.Fatal("opened in SSH")
	}
	got := f.stderr.String()
	if !strings.Contains(got, "No browser in this SSH session, so nothing was opened. Your Wrapped is here:\n") ||
		!strings.Contains(got, "  scp -r devbox:.cache/fennec/wrapped/2026 ./wrapped-2026\n") {
		t.Fatalf("stderr %q", got)
	}
}

func TestWrappedOpenFailureFallsBack(t *testing.T) {
	f := newWrappedFake(t, []string{"claude"}, "y\n", true)
	f.io.open = func(string) error { return errors.New("no opener") }
	if err := runWrapped(nil, f.io); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.stderr.String(), "Could not open a browser, so nothing was opened.") || !strings.HasSuffix(f.stdout.String(), "index.html\n") {
		t.Fatalf("stderr %q stdout %q", f.stderr.String(), f.stdout.String())
	}
}

func TestWrappedJSONAndFlags(t *testing.T) {
	if strings.Contains(wrappedUsage, "--music") || strings.Contains(fenControlHelp, "--music") {
		t.Fatalf("wrapped help/usage still mentions --music")
	}
	if strings.Contains(fenControlHelp, "lists the agents it found") || !strings.Contains(fenControlHelp, "asks before reading; --yes skips the question") {
		t.Fatalf("wrapped help has outdated consent wording")
	}
	for _, args := range [][]string{{"--json", "--html"}, {"--json", "--no-open"}, {"--json", "--chrome", "x"}, {"--ask-agents"}, {"--music", "track.mp3"}, {"--music"}, {"--year", "1999"}} {
		f := newWrappedFake(t, []string{"claude"}, "y\n", true)
		if err := runWrapped(args, f.io); err == nil || err.Error() != wrappedUsage {
			t.Fatalf("%v: %v", args, err)
		}
	}
	f := newWrappedFake(t, []string{"claude"}, "y\n", true)
	if err := runWrapped([]string{"--json"}, f.io); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(f.stdout.String(), "{") || strings.Contains(f.stdout.String(), "Fen Wrapped will run on this computer") || len(f.opened) != 0 {
		t.Fatalf("stdout %q opened %v", f.stdout.String(), f.opened)
	}
	if !strings.Contains(f.stderr.String(), "Fen Wrapped will run on this computer to generate your Agents Wrapped. Nothing leaves this machine.") {
		t.Fatalf("stderr missing notice: %q", f.stderr.String())
	}
	fj := newWrappedFake(t, []string{"claude"}, "", false)
	if err := runWrapped([]string{"--yes", "--json"}, fj.io); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(fj.stdout.String(), "{") || strings.Contains(fj.stdout.String(), "Fen Wrapped will run on this computer") {
		t.Fatalf("--yes --json stdout %q", fj.stdout.String())
	}
	if strings.Contains(fj.stderr.String(), "Continue?") || !strings.Contains(fj.stderr.String(), "Fen Wrapped will run on this computer to generate your Agents Wrapped. Nothing leaves this machine.") {
		t.Fatalf("--yes --json stderr %q", fj.stderr.String())
	}
}

func TestWrappedNoActivityThatYear(t *testing.T) {
	f := newWrappedFake(t, []string{"codex"}, "y\n", true)
	f.io.collect = func(string, wrapped.Options) wrapped.Report {
		return wrapped.Report{Year: 2026, Agents: map[string]wrapped.Stats{}}
	}
	if err := runWrapped(nil, f.io); err == nil || !strings.HasPrefix(err.Error(), "No agent activity found for 2026") {
		t.Fatalf("err %v", err)
	}
}

func TestWrappedHTMLDirKeepsOtherFilesAndDropsStaleCards(t *testing.T) {
	f := newWrappedFake(t, []string{"claude"}, "y\n", true)
	dir := filepath.Join(t.TempDir(), "out")
	os.MkdirAll(dir, 0700)
	os.WriteFile(filepath.Join(dir, "card-1.png"), []byte("old"), 0600)
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("mine"), 0600)
	if err := runWrapped([]string{"--no-open", "--html", dir}, f.io); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "card-1.png")); !os.IsNotExist(err) {
		t.Fatal("stale card kept without PNGs")
	}
	if _, err := os.Stat(filepath.Join(dir, "notes.txt")); err != nil {
		t.Fatal("other file removed")
	}
	if len(f.opened) != 0 || f.stdout.String() != filepath.Join(dir, "index.html")+"\n" || !strings.Contains(f.stderr.String(), "wrote ") {
		t.Fatalf("opened %v stdout %q stderr %q", f.opened, f.stdout.String(), f.stderr.String())
	}
}

func TestWrappedUnreadableNote(t *testing.T) {
	r := wrapped.Report{Year: 2026, Agents: map[string]wrapped.Stats{"claude": {Tokens: &wrapped.Tokens{}, Models: &wrapped.ModelStats{}}}, Unreadable: map[string]int{"claude": 3, "codex": 1}}
	got := strings.Join(wrappedNotes(r, []string{"claude", "codex"}), "\n")
	want := "Skipped 3 Claude Code files that could not be read (permission denied or similar).\nSkipped 1 Codex file that could not be read (permission denied or similar)."
	if got != want {
		t.Fatalf("notes %q", got)
	}
}

func TestBrowserBlockAndOpenCommand(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	cases := []struct {
		noOpen           bool
		vars             map[string]string
		goos             string
		stdinTTY, outTTY bool
		want             string
	}{
		{false, nil, "darwin", true, true, ""},
		{true, nil, "darwin", true, true, "flag"},
		{false, map[string]string{"SSH_TTY": "/dev/pts/1"}, "darwin", true, true, "ssh"},
		{false, map[string]string{"SSH_CLIENT": "x"}, "linux", true, true, "ssh"},
		{false, nil, "linux", true, true, "display"},
		{false, map[string]string{"WAYLAND_DISPLAY": "wayland-0"}, "linux", true, true, ""},
		{false, map[string]string{"DISPLAY": ":0"}, "linux", false, true, "noninteractive"},
		{false, nil, "darwin", true, false, "noninteractive"},
		{false, nil, "windows", true, true, ""},
	}
	for _, c := range cases {
		if got := browserBlock(c.noOpen, env(c.vars), c.goos, c.stdinTTY, c.outTTY); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
	for goos, want := range map[string]string{"darwin": "open /p/index.html", "linux": "xdg-open /p/index.html", "windows": "rundll32 url.dll,FileProtocolHandler /p/index.html"} {
		name, args := openCommand(goos, "/p/index.html")
		if got := strings.Join(append([]string{name}, args...), " "); got != want {
			t.Errorf("%s: %q", goos, got)
		}
	}
}

func TestQuietLog(t *testing.T) {
	var b bytes.Buffer
	io.WriteString(quietLog{&b}, "wrote /x/card-1.png\nPNG cards skipped: boom\nno music: hint\n")
	if b.String() != "PNG cards skipped: boom\n" {
		t.Fatalf("%q", b.String())
	}
}

// The notes come from each agent's recorded coverage, one line per metric.
func TestWrappedNotesGeneric(t *testing.T) {
	r := wrapped.Report{Year: 2026, Agents: map[string]wrapped.Stats{
		"claude": {Tokens: &wrapped.Tokens{Total: 1}, Models: &wrapped.ModelStats{}},
		"codex":  {Models: &wrapped.ModelStats{}, Unavailable: []string{"tokens"}},
		"cursor": {Models: &wrapped.ModelStats{}, Unavailable: []string{"tokens"}},
	}}
	got := strings.Join(wrappedNotes(r, nil), "\n")
	if got != "Codex and Cursor keep no token counts locally, so token totals are a lower bound." {
		t.Fatalf("notes %q", got)
	}
	r.Agents = map[string]wrapped.Stats{"claude": {Tokens: &wrapped.Tokens{Total: 1}, Models: &wrapped.ModelStats{}}, "codex": {Tokens: &wrapped.Tokens{Total: 2}, Models: &wrapped.ModelStats{}}}
	if notes := wrappedNotes(r, nil); len(notes) != 0 {
		t.Fatalf("notes without gaps %q", notes)
	}
}

func TestWrappedDefaultDoesNotAskAgents(t *testing.T) {
	f := newWrappedFake(t, []string{"claude"}, "y\n", true)
	asked := 0
	f.io.resolveAgent = func(string) bool { return true }
	f.io.askAgent = func(context.Context, string, string) (string, error) {
		asked++
		return "should not run", nil
	}
	if err := runWrapped([]string{"--yes", "--no-open"}, f.io); err != nil {
		t.Fatal(err)
	}
	if asked != 0 {
		t.Fatalf("expected 0 asks without --ask-agent, got %d", asked)
	}
}

func TestWrappedAskAgentPicksThreeSkipsUnaskableAndZeroUsage(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour

	f := newWrappedFake(t, []string{"grokbot", "grok", "claude", "codex", "cursor", "pi", "kimi"}, "", false)
	f.io.now = func() time.Time { return now }
	f.io.collect = func(string, wrapped.Options) wrapped.Report {
		return wrapped.Report{
			Year:    2026,
			Persona: wrapped.PersonaResult{Persona: "conductor", Title: "Conductor"},
			Total:   wrapped.Stats{Sessions: 200, ActiveDays: 40, MessagesFromMe: 900, WordsFromMe: 12000},
			Agents: map[string]wrapped.Stats{
				// Higher sessions/recency but unaskable (no safe read-only mode) -> skipped without spending an ask.
				"grokbot": {Sessions: 90, LastUsed: now.Add(-1 * day)},
				"grok":    {Sessions: 80, LastUsed: now.Add(-1 * day)},
				"kimi":    {Sessions: 70, LastUsed: now.Add(-1 * day)},
				// Askable, recent, installed -> picked #1.
				"claude": {Sessions: 40, Tokens: &wrapped.Tokens{Total: 5000}, LastUsed: now.Add(-2 * day)},
				// Askable, recent, NOT installed -> skipped without spending an ask.
				"pi": {Sessions: 35, LastUsed: now.Add(-2 * day)},
				// Askable, recent, installed -> picked #2.
				"codex": {Sessions: 20, Tokens: &wrapped.Tokens{Total: 3000}, LastUsed: now.Add(-3 * day)},
				// Askable, older (>30d), installed -> picked #3 (since only 2 recent askable installed).
				"cursor": {Sessions: 50, Tokens: &wrapped.Tokens{Total: 9000}, LastUsed: now.Add(-45 * day)},
				// Zero usage -> never asked even if askable & installed.
				"agy": {Sessions: 0, LastUsed: now},
			},
		}
	}
	f.io.resolveAgent = func(agent string) bool {
		return agent != "pi"
	}
	var asked []string
	f.io.askAgent = func(_ context.Context, agent, prompt string) (string, error) {
		asked = append(asked, agent)
		if !strings.HasPrefix(prompt, wrapped.AskPromptMarker+"\n") {
			t.Errorf("prompt for %s missing marker", agent)
		}
		return "Quote from " + agent + ".", nil
	}

	if err := runWrapped([]string{"--yes", "--ask-agent", "--json"}, f.io); err != nil {
		t.Fatal(err)
	}
	wantAsked := []string{"claude", "codex", "cursor"}
	if !reflect.DeepEqual(asked, wantAsked) {
		t.Fatalf("asked = %v, want %v", asked, wantAsked)
	}
	var decoded wrapped.Report
	if err := json.Unmarshal(f.stdout.Bytes(), &decoded); err != nil {
		t.Fatalf("decode json: %v", err)
	}
	if len(decoded.AgentQuotes) != 3 || decoded.AgentQuotes[0].Agent != "claude" || decoded.AgentQuotes[2].Agent != "cursor" {
		t.Fatalf("unexpected quotes in JSON: %+v", decoded.AgentQuotes)
	}
	stderr := f.stderr.String()
	for _, want := range []string{"Asking Claude Code... done\n", "Asking Codex... done\n", "Asking Cursor... done\n"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr missing %q:\n%s", want, stderr)
		}
	}
}

func TestWrappedAskAgentRuntimeFailureCapsAtThreeAndSkipsQuietly(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour

	f := newWrappedFake(t, []string{"claude", "codex", "cursor", "pi"}, "", false)
	f.io.now = func() time.Time { return now }
	f.io.askTimeout = 50 * time.Millisecond
	f.io.collect = func(string, wrapped.Options) wrapped.Report {
		return wrapped.Report{
			Year:  2026,
			Total: wrapped.Stats{Sessions: 100, ActiveDays: 20},
			Agents: map[string]wrapped.Stats{
				"claude": {Sessions: 40, LastUsed: now.Add(-1 * day)},
				"codex":  {Sessions: 30, LastUsed: now.Add(-1 * day)},
				"cursor": {Sessions: 20, LastUsed: now.Add(-1 * day)},
				"pi":     {Sessions: 10, LastUsed: now.Add(-1 * day)},
			},
		}
	}
	f.io.resolveAgent = func(string) bool { return true }
	var asked []string
	f.io.askAgent = func(ctx context.Context, agent, _ string) (string, error) {
		asked = append(asked, agent)
		switch agent {
		case "claude":
			return "", errors.New("exit status 1")
		case "codex":
			<-ctx.Done()
			return "", ctx.Err()
		case "cursor":
			return "Fast hands, clean diffs.", nil
		default:
			return "unexpected 4th ask", nil
		}
	}

	if err := runWrapped([]string{"--yes", "--ask-agent", "--json"}, f.io); err != nil {
		t.Fatal(err)
	}
	// Never runs a 4th ask (pi) when one of the first 3 picked fails or times out.
	wantAsked := []string{"claude", "codex", "cursor"}
	if !reflect.DeepEqual(asked, wantAsked) {
		t.Fatalf("asked = %v, want %v", asked, wantAsked)
	}
	var decoded wrapped.Report
	if err := json.Unmarshal(f.stdout.Bytes(), &decoded); err != nil {
		t.Fatalf("decode json: %v", err)
	}
	if len(decoded.AgentQuotes) != 1 || decoded.AgentQuotes[0].Agent != "cursor" || decoded.AgentQuotes[0].Line != "Fast hands, clean diffs." {
		t.Fatalf("quotes = %+v", decoded.AgentQuotes)
	}
	stderr := f.stderr.String()
	for _, want := range []string{"Asking Claude Code... skipped\n", "Asking Codex... skipped\n", "Asking Cursor... done\n"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr missing %q:\n%s", want, stderr)
		}
	}
}

func TestRunLocalAgentAskSubprocessIsolationAndStdoutOnly(t *testing.T) {
	// Fake "fen" executable script that records cwd and argv, writes noisy stderr,
	// and prints the reply on stdout only.
	dir := t.TempDir()
	cwdLog := filepath.Join(dir, "cwd.txt")
	argvLog := filepath.Join(dir, "argv.txt")
	fakeExe := filepath.Join(dir, "fake-fen")
	script := "#!/bin/sh\n" +
		"pwd > " + cwdLog + "\n" +
		"printf '%s\\n' \"$@\" > " + argvLog + "\n" +
		"echo 'MCP server returned 404 Not Found' >&2\n" +
		"if [ \"$FENNEC_TEST_SLEEP\" = \"1\" ]; then sleep 5; fi\n" +
		"echo 'Sharp prompts and calm shipping.'\n"
	if err := os.WriteFile(fakeExe, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}

	out, err := runLocalAgentAskWithExe(context.Background(), fakeExe, "claude", wrapped.AskPromptMarker+"\nstats")
	if err != nil {
		t.Fatalf("runLocalAgentAskWithExe: %v", err)
	}
	if got := wrapped.CleanAgentQuote(out); got != "Sharp prompts and calm shipping." {
		t.Fatalf("quote = %q (stderr leaked or stdout lost)", got)
	}
	if strings.Contains(out, "404") {
		t.Fatalf("stderr noise leaked into stdout: %q", out)
	}

	recordedCwdBytes, err := os.ReadFile(cwdLog)
	if err != nil {
		t.Fatal(err)
	}
	recordedCwd := strings.TrimSpace(string(recordedCwdBytes))
	if !strings.HasPrefix(filepath.Base(recordedCwd), wrapped.AskTempDirPrefix) {
		t.Fatalf("cwd %q does not have prefix %q", recordedCwd, wrapped.AskTempDirPrefix)
	}
	if _, err := os.Stat(recordedCwd); !os.IsNotExist(err) {
		t.Fatalf("temp cwd %q was not cleaned up", recordedCwd)
	}

	argvBytes, err := os.ReadFile(argvLog)
	if err != nil {
		t.Fatal(err)
	}
	argv := strings.Split(strings.TrimSuffix(string(argvBytes), "\n"), "\n")
	wantPrefix := []string{"local-agent", "claude", "-p", "--tools", "", "--no-session-persistence", "--"}
	if len(argv) < len(wantPrefix) || !reflect.DeepEqual(argv[:len(wantPrefix)], wantPrefix) {
		t.Fatalf("argv = %v, want prefix %v", argv, wantPrefix)
	}

	// Timeout cancels and kills the subprocess promptly.
	t.Setenv("FENNEC_TEST_SLEEP", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := runLocalAgentAskWithExe(ctx, fakeExe, "claude", wrapped.AskPromptMarker+"\nstats"); err == nil {
		t.Fatal("expected timeout error")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("timeout took too long: %v", time.Since(start))
	}
}
