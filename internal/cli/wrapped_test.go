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
	"regexp"
	"strings"
	"testing"
	"time"

	"fennec/internal/wrapped"
	"fennec/internal/wrapped/render"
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
			return os.WriteFile(filepath.Join(dir, "index.html"), []byte(`<body class="story"><script>old()</script></body>`), 0600)
		},
		collect: func(string, wrapped.Options) wrapped.Report {
			f.collected++
			return wrapped.Report{Year: 2026, Agents: map[string]wrapped.Stats{
				"claude": {Tokens: &wrapped.Tokens{Total: 1}, Models: &wrapped.ModelStats{}},
				"cursor": {Unavailable: []string{"tokens", "models"}},
			}}
		},
		detect: func(string) []string { return found },
	}
	return f
}

func TestWrappedNoAgentsSkipsPrompt(t *testing.T) {
	f := newWrappedFake(t, nil, "y\n", true)
	err := runWrapped(nil, f.io)
	if err == nil || !strings.HasPrefix(err.Error(), "No agent history found on this device") || !strings.Contains(err.Error(), "Kimi Code and Antigravity") {
		t.Fatalf("err %v", err)
	}
	if f.stderr.Len() != 0 || f.collected != 0 {
		t.Fatalf("prompted or read: %q %d", f.stderr.String(), f.collected)
	}
}

// TestWrappedErrorsSayThisDevice pins the user-facing errors to "this device".
func TestWrappedErrorsSayThisDevice(t *testing.T) {
	f := newWrappedFake(t, []string{"claude"}, "", false)
	f.io.cacheDir = ""
	err := runWrapped([]string{"--yes"}, f.io)
	if err == nil || err.Error() != "fen year: no cache folder on this device; pass --html <dir>" {
		t.Fatalf("err %v", err)
	}
	none := newWrappedFake(t, nil, "y\n", true)
	err = runWrapped(nil, none.io)
	if err == nil || !strings.HasPrefix(err.Error(), "No agent history found on this device, so there is nothing to wrap yet.\n") {
		t.Fatalf("err %v", err)
	}
	for _, e := range []error{err} {
		if regexp.MustCompile(`(?i)this (computer|machine|mac)\b`).MatchString(e.Error()) {
			t.Fatalf("error still names the machine: %v", e)
		}
	}
}

func TestWrappedNonTTYNeedsYes(t *testing.T) {
	f := newWrappedFake(t, []string{"claude"}, "y\n", false)
	err := runWrapped(nil, f.io)
	if err == nil || err.Error() != "fen year: cannot ask for confirmation here; run it in a terminal or pass --yes" || f.collected != 0 {
		t.Fatalf("err %v collected %d", err, f.collected)
	}
	want := strings.Join(wrapped.IntroConsent(f.io.goos), "\n") + "\n"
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
		want := strings.Join(wrapped.IntroConsent(f.io.goos), "\n") + "\nContinue? [Y/n] Nothing was read.\n"
		if f.stderr.String() != want || f.collected != 0 || f.stdout.Len() != 0 || len(f.opened) != 0 {
			t.Fatalf("%q: stderr %q collected %d", answer, f.stderr.String(), f.collected)
		}
	}
}

// TestWrappedConsentPrompt pins the terminal's consent text to the approved
// desktop copy: the headline, the one-line promise, the Details paragraph and
// one "Name: paths" line per agent, then the Continue question.
func TestWrappedConsentPrompt(t *testing.T) {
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
			wantLines := []string{
				"Here's your year in numbers.",
				"Only counts from your local history. Nothing uploaded, no model calls.",
				"Only stats are used to build your Year with Agents: how many sessions, messages and active days, plus tokens and model names where available. Your words are never kept or uploaded.",
			}
			for _, source := range wrapped.SourceList(tc.goos) {
				wantLines = append(wantLines, source.Name+": "+source.Paths)
			}
			want := strings.Join(wantLines, "\n") + "\nContinue? [Y/n] Nothing was read.\n"
			if got != want {
				t.Fatalf("consent output = %q, want %q", got, want)
			}
			if len(wantLines) != 3+len(wrapped.Agents) {
				t.Fatalf("consent has %d lines, want 3 plus one per agent", len(wantLines))
			}
			for _, old := range []string{"Fen Wrapped will run", "Nothing leaves", "0 tokens", "\x1b", "\u25b8", "\u25be", "Details"} {
				if strings.Contains(got, old) {
					t.Fatalf("consent output unexpectedly contains %q:\n%s", old, got)
				}
			}
			lower := strings.ToLower(got)
			if strings.Contains(lower, "favorite") || strings.Contains(lower, "favourite") || strings.Contains(got, " AI") || strings.Contains(got, "AI ") || strings.Contains(got, "\u2014") {
				t.Fatalf("consent violates copy rules:\n%s", got)
			}
		})
	}
}

// TestWrappedConsentSharesDesktopConstants proves the terminal text is built
// from the same constants the desktop dialog's generated copy carries, not a
// second hard-coded copy. The fake runs as darwin, the goos ConsentCopy lists.
func TestWrappedConsentSharesDesktopConstants(t *testing.T) {
	f := newWrappedFake(t, wrapped.Agents, "n\n", true)
	if f.io.goos != "darwin" {
		t.Fatalf("fake goos = %q", f.io.goos)
	}
	if err := runWrapped(nil, f.io); err != nil {
		t.Fatal(err)
	}
	c := wrapped.ConsentCopy()
	want := []string{wrapped.IntroLine1, wrapped.IntroLine2, wrapped.IntroDetails}
	if c.IntroLine1 != want[0] || c.IntroLine2 != want[1] || c.Details != want[2] {
		t.Fatalf("desktop copy diverged from the constants: %+v", c)
	}
	for _, source := range c.Sources {
		want = append(want, source.Name+": "+source.Paths)
	}
	lines := strings.Split(f.stderr.String(), "\n")
	if len(lines) < len(want) {
		t.Fatalf("too few lines: %q", lines)
	}
	for i, line := range want {
		if lines[i] != line {
			t.Fatalf("line %d = %q, want %q", i+1, lines[i], line)
		}
	}
	// The CLI source carries no second copy of the wording.
	data, err := os.ReadFile("wrapped.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{wrapped.IntroLine1, wrapped.IntroLine2, wrapped.IntroDetails, "Only counts from", "Only stats are used"} {
		if strings.Contains(string(data), text) {
			t.Errorf("wrapped.go hard-codes %q; use the wrapped constants", text)
		}
	}
}

func TestWrappedYesOpensCachePageAndRebuilds(t *testing.T) {
	f := newWrappedFake(t, []string{"claude", "codex", "cursor"}, "\n", true)
	if err := runWrapped(nil, f.io); err != nil {
		t.Fatal(err)
	}
	page := filepath.Join(f.io.cacheDir, "fennec", "wrapped", "2026", "index.html")
	if len(f.opened) != 1 || filepath.Dir(f.opened[0]) != filepath.Dir(page) || f.stdout.String() != page+"\n" {
		t.Fatalf("opened %v stdout %q", f.opened, f.stdout.String())
	}
	got := f.stderr.String()
	for _, want := range []string{"Continue? [Y/n] ", "Codex: no activity in 2026.\n", "Cursor keeps no token counts locally, so token totals are a lower bound.\n",
		"Cursor keeps no model names locally, so the models card uses your other agents.\n", "No local Chrome found", "Opened Your Year with Agents 2026 in your browser.\n"} {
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
	if !strings.Contains(got, "No browser in this SSH session, so nothing was opened. Your Year with Agents is here:\n") ||
		!strings.Contains(got, "  scp -r devbox:.cache/fennec/wrapped/2026 ./year-2026\n") {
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
	for _, line := range strings.Split(fenControlHelp, "\n") {
		if !strings.Contains(line, "fen year [") {
			continue
		}
		if !strings.Contains(line, "read from this device only") || regexp.MustCompile(`(?i)this (computer|machine|mac)\b`).MatchString(line) {
			t.Fatalf("wrapped help must say this device: %s", line)
		}
	}
	for _, args := range [][]string{{"--json", "--html"}, {"--json", "--no-open"}, {"--json", "--chrome", "x"}, {"--music", "track.mp3"}, {"--music"}, {"--year", "1999"}} {
		f := newWrappedFake(t, []string{"claude"}, "y\n", true)
		if err := runWrapped(args, f.io); err == nil || err.Error() != wrappedUsage {
			t.Fatalf("%v: %v", args, err)
		}
	}
	f := newWrappedFake(t, []string{"claude"}, "y\n", true)
	if err := runWrapped([]string{"--json"}, f.io); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(f.stdout.String(), "{") || strings.Contains(f.stdout.String(), wrapped.IntroLine1) || len(f.opened) != 0 {
		t.Fatalf("stdout %q opened %v", f.stdout.String(), f.opened)
	}
	if !strings.Contains(f.stderr.String(), wrapped.IntroLine1+"\n"+wrapped.IntroLine2+"\n"+wrapped.IntroDetails+"\n") {
		t.Fatalf("stderr missing notice: %q", f.stderr.String())
	}
	fj := newWrappedFake(t, []string{"claude"}, "", false)
	if err := runWrapped([]string{"--yes", "--json"}, fj.io); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(fj.stdout.String(), "{") || strings.Contains(fj.stdout.String(), wrapped.IntroLine1) {
		t.Fatalf("--yes --json stdout %q", fj.stdout.String())
	}
	if strings.Contains(fj.stderr.String(), "Continue?") || !strings.Contains(fj.stderr.String(), wrapped.IntroLine1+"\n"+wrapped.IntroLine2+"\n"+wrapped.IntroDetails+"\n") {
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

// askFake is a wrapped run whose collect builds real cards and whose asks
// are recorded instead of started.
type askFake struct {
	*wrappedFake
	asked   []string
	prompts []string
	decks   []wrapped.Report
}

func newAskFake(t *testing.T, input string, tty bool) *askFake {
	t.Helper()
	f := &askFake{wrappedFake: newWrappedFake(t, []string{"claude", "codex", "cursor"}, input, tty)}
	f.io.collect = func(string, wrapped.Options) wrapped.Report {
		f.collected++
		r := wrapped.Report{Year: 2026, Agents: map[string]wrapped.Stats{
			"claude": {Sessions: 9, Tokens: &wrapped.Tokens{Total: 9}},
			"codex":  {Sessions: 5, Tokens: &wrapped.Tokens{Total: 5}},
			"cursor": {Sessions: 3},
		}}
		_ = r.ApplyPasted(nil)
		return r
	}
	f.io.resolveAgent = func(string) bool { return true }
	f.io.askAgent = func(_ context.Context, agent, prompt string) (string, error) {
		f.asked = append(f.asked, agent)
		f.prompts = append(f.prompts, prompt)
		return "Working with you feels easy and kind.\n", nil
	}
	write := f.io.writeDeck
	f.io.writeDeck = func(r wrapped.Report, dir, chrome, name string, log io.Writer) error {
		f.decks = append(f.decks, r)
		return write(r, dir, chrome, name, log)
	}
	return f
}

func cardState(t *testing.T, r wrapped.Report) string {
	t.Helper()
	return notesState(r)
}

// The optional consent: Enter, y or yes asks; n, no, anything else, end
// of input, no terminal, --yes alone and --json never ask, never start an
// agent and omit the greeting card from the deck.
func TestWrappedAskConsentPaths(t *testing.T) {
	for _, tc := range []struct {
		name     string
		args     []string
		input    string
		tty      bool
		ask      bool
		question bool
	}{
		{"y", nil, "y\ny\n", true, true, true},
		{"yes after Enter", nil, "\nYES\n", true, true, true},
		{"Enter", nil, "y\n\n", true, true, true},
		{"n", nil, "y\nn\n", true, false, true},
		{"no", nil, "y\nno\n", true, false, true},
		{"end of input", nil, "y\n", true, false, true},
		{"anything else", nil, "y\nsure\n", true, false, true},
		{"--yes alone in a terminal", []string{"--yes"}, "y\n", true, false, false},
		{"--yes without a terminal", []string{"--yes"}, "y\n", false, false, false},
		{"--json", []string{"--json"}, "y\ny\n", true, false, false},
		{"--yes --json", []string{"--yes", "--json"}, "", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAskFake(t, tc.input, tc.tty)
			args := tc.args
			if !containsString(args, "--json") {
				args = append(append([]string(nil), args...), "--no-open")
			}
			if err := runWrapped(args, f.io); err != nil {
				t.Fatal(err)
			}
			if got := len(f.asked) > 0; got != tc.ask {
				t.Fatalf("asked %v, want ask=%v", f.asked, tc.ask)
			}
			if got := strings.Contains(f.stderr.String(), wrapped.AskQuestion); got != tc.question {
				t.Fatalf("question shown %v, want %v:\n%s", got, tc.question, f.stderr.String())
			}
			var r wrapped.Report
			if containsString(tc.args, "--json") {
				if err := json.Unmarshal(f.stdout.Bytes(), &r); err != nil {
					t.Fatal(err)
				}
			} else if len(f.decks) == 1 {
				r = f.decks[0]
			} else {
				t.Fatalf("%d decks written", len(f.decks))
			}
			want := ""
			if tc.ask {
				want = "notes"
			}
			if got := cardState(t, r); got != want {
				t.Fatalf("greeting card %q, want %q", got, want)
			}
			if !tc.ask {
				for _, c := range r.Cards {
					if c.ID == "notes" {
						t.Fatal("declined/unavailable ask left a greeting card")
					}
				}
			}
		})
	}
}

// The optional question prints the panel's exact lines from the one copy
// source, after the required item's. The AskPrompt is display-quoted and
// the [Y/n] question is last.
func TestWrappedAskConsentCopy(t *testing.T) {
	f := newAskFake(t, "y\nn\n", true)
	if err := runWrapped([]string{"--no-open"}, f.io); err != nil {
		t.Fatal(err)
	}
	promptLines := strings.Split(wrapped.AskPrompt, "\n")
	quoted := "\"" + strings.Join(promptLines, "\n") + "\""
	wantAsk := strings.Join(wrapped.AskIntro(), "\n") + "\n" + quoted + "\n" + wrapped.AskCost + "\n" + wrapped.AskQuestion + "\n"
	// Continue? is printed without a trailing newline; writeAskConsent's
	// leading blank Fprintln supplies it before the ask block.
	want := strings.Join(wrapped.IntroConsent(f.io.goos), "\n") + "\nContinue? [Y/n] \n" + wantAsk
	if !strings.HasPrefix(f.stderr.String(), want) {
		t.Fatalf("consent =\n%s\nwant prefix\n%s", f.stderr.String(), want)
	}
	if got := strings.Count(f.stderr.String(), "[Y/n]"); got != 2 {
		t.Fatalf("[Y/n] shown %d times, want twice:\n%s", got, f.stderr.String())
	}
	if strings.Contains(f.stderr.String(), "[y/N]") {
		t.Fatalf("stale [y/N] shown:\n%s", f.stderr.String())
	}
	for _, line := range []string{wrapped.AskCost} {
		if !strings.Contains(f.stderr.String(), line+"\n") {
			t.Fatalf("missing %q", line)
		}
	}
}

// TestWrappedAskConsentOrderAndQuotedPrompt asserts the CLI prints the
// explanation before the [Y/n] question, wraps AskPrompt in display-only
// double quotes, and leaves the prompt sent to agents unquoted.
func TestWrappedAskConsentOrderAndQuotedPrompt(t *testing.T) {
	var buf bytes.Buffer
	writeAskConsent(&buf)
	out := buf.String()

	intro := wrapped.AskIntro()
	promptLines := strings.Split(wrapped.AskPrompt, "\n")
	costIdx := strings.Index(out, wrapped.AskCost+"\n")
	questionIdx := strings.Index(out, wrapped.AskQuestion+"\n")
	if costIdx < 0 || questionIdx < 0 {
		t.Fatalf("missing cost or question:\n%s", out)
	}
	if questionIdx < costIdx {
		t.Fatalf("question printed before quota line:\n%s", out)
	}
	if !strings.HasSuffix(strings.TrimRight(out, "\n"), wrapped.AskQuestion) {
		t.Fatalf("question is not last:\n%s", out)
	}
	for i, line := range intro {
		idx := strings.Index(out, line+"\n")
		if idx < 0 {
			t.Fatalf("missing intro line %q:\n%s", line, out)
		}
		if idx > costIdx || idx > questionIdx {
			t.Fatalf("intro line %d after cost/question:\n%s", i, out)
		}
	}
	quotedBlock := "\"" + strings.Join(promptLines, "\n") + "\""
	if !strings.Contains(out, quotedBlock) {
		t.Fatalf("displayed AskPrompt is not wrapped in double quotes:\n%s", out)
	}
	if strings.HasPrefix(wrapped.AskPrompt, "\"") || strings.HasSuffix(wrapped.AskPrompt, "\"") {
		t.Fatal("AskPrompt itself must stay unquoted for agents")
	}
	if strings.Contains(wrapped.AskPrompt, quotedBlock) {
		t.Fatal("raw AskPrompt must not include the display quotes")
	}
}

func TestWrappedAskFlagIsGone(t *testing.T) {
	flag := "--ask-" + "agent"
	f := newAskFake(t, "y\ny\n", true)
	err := runWrapped([]string{flag}, f.io)
	if err == nil || err.Error() != wrappedUsage || len(f.asked) != 0 || f.collected != 0 {
		t.Fatalf("err %v asked %v collected %d", err, f.asked, f.collected)
	}
	if strings.Contains(wrappedUsage, "ask-") {
		t.Fatalf("usage mentions the flag: %s", wrappedUsage)
	}
	if strings.Contains(fenControlHelp, flag) || !strings.Contains(fenControlHelp, "fen year [--yes]") {
		t.Fatal("fen help mentions the flag")
	}
}

// The ask walks the ranked agents: unaskable ones are passed over, a
// missing CLI is skipped with no card hint and does not spend an ask, at
// most three are asked, and every one of them gets exactly wrapped.AskPrompt.
func TestWrappedAskWalksRankedAgentsWithTheOnePrompt(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	f := newAskFake(t, "y\ny\n", true)
	f.io.now = func() time.Time { return now }
	f.io.collect = func(string, wrapped.Options) wrapped.Report {
		r := wrapped.Report{Year: 2026, Persona: wrapped.PersonaResult{Persona: "conductor", Title: "Conductor"},
			Total: wrapped.Stats{Sessions: 200, ActiveDays: 40, MessagesFromMe: 900, WordsFromMe: 12000},
			Agents: map[string]wrapped.Stats{
				"grokbot": {Sessions: 90, LastUsed: now.Add(-1 * day)},
				"grok":    {Sessions: 80, LastUsed: now.Add(-1 * day)},
				"kimi":    {Sessions: 70, LastUsed: now.Add(-1 * day)},
				"claude":  {Sessions: 40, Tokens: &wrapped.Tokens{Total: 5000}, LastUsed: now.Add(-2 * day)},
				"pi":      {Sessions: 35, LastUsed: now.Add(-2 * day)},
				"codex":   {Sessions: 20, Tokens: &wrapped.Tokens{Total: 3000}, LastUsed: now.Add(-3 * day)},
				"cursor":  {Sessions: 50, Tokens: &wrapped.Tokens{Total: 9000}, LastUsed: now.Add(-45 * day)},
				"agy":     {Sessions: 0, LastUsed: now},
			}}
		_ = r.ApplyPasted(nil)
		return r
	}
	f.io.resolveAgent = func(agent string) bool { return agent != "pi" }
	if err := runWrapped([]string{"--no-open"}, f.io); err != nil {
		t.Fatal(err)
	}
	if want := []string{"claude", "codex", "cursor"}; !reflect.DeepEqual(f.asked, want) {
		t.Fatalf("asked %v, want %v", f.asked, want)
	}
	for _, p := range f.prompts {
		if p != wrapped.AskPrompt {
			t.Fatalf("prompt %q is not wrapped.AskPrompt", p)
		}
	}
	for _, leak := range []string{"Conductor", "200", "900", "12000", "12,000", "2026"} {
		if strings.Contains(f.prompts[0], leak) {
			t.Fatalf("prompt carries %q", leak)
		}
	}
	r := f.decks[0]
	if len(r.AgentQuotes) != 3 || len(r.AskSkipped) != 0 {
		t.Fatalf("quotes %+v skips %+v (missing CLI must leave no card hint)", r.AgentQuotes, r.AskSkipped)
	}
	stderr := f.stderr.String()
	for _, want := range []string{"Pi skipped: pi CLI not found\n", "Asking Claude...\n", "Claude signed your card.\n", "Asking Cursor...\n"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, stderr)
		}
	}
	if regexp.MustCompile(`(?m)skipped\s*$`).MatchString(stderr) {
		t.Fatalf("bare skipped:\n%s", stderr)
	}
}

// The name typed on the cover never reaches an agent: every opted-in ask
// sends AskPrompt alone, and generation renders an anonymous deck.
func TestWrappedAskPromptNeverCarriesCoverName(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	f := newAskFake(t, "y\ny\n", true)
	f.io.now = func() time.Time { return now }
	f.io.collect = func(string, wrapped.Options) wrapped.Report {
		r := wrapped.Report{Year: 2026, Persona: wrapped.PersonaResult{Persona: "conductor", Title: "Conductor"},
			Total: wrapped.Stats{Sessions: 200, ActiveDays: 40, MessagesFromMe: 900, WordsFromMe: 12000},
			Agents: map[string]wrapped.Stats{
				"claude": {Sessions: 40, Tokens: &wrapped.Tokens{Total: 5000}, LastUsed: now},
				"codex":  {Sessions: 20, Tokens: &wrapped.Tokens{Total: 3000}, LastUsed: now},
				"cursor": {Sessions: 50, Tokens: &wrapped.Tokens{Total: 9000}, LastUsed: now},
			}}
		_ = r.ApplyPasted(nil)
		return r
	}
	var names []string
	write := f.io.writeDeck
	f.io.writeDeck = func(r wrapped.Report, dir, chrome, name string, log io.Writer) error {
		names = append(names, name)
		return write(r, dir, chrome, name, log)
	}
	if err := runWrapped(nil, f.io); err != nil {
		t.Fatal(err)
	}
	if len(f.prompts) == 0 {
		t.Fatal("no agent was asked")
	}
	for _, p := range f.prompts {
		if p != wrapped.AskPrompt || strings.Contains(p, "Fixture") || strings.Contains(p, "Address them") {
			t.Fatalf("prompt %q, want AskPrompt alone", p)
		}
	}
	if !reflect.DeepEqual(names, []string{""}) {
		t.Fatalf("deck names %q", names)
	}
}

// Every skip prints its own reason; the card only gets friendly reasons.
func TestWrappedAskSkipReasons(t *testing.T) {
	f := newAskFake(t, "y\ny\n", true)
	f.io.askTimeout = 90 * time.Second
	f.io.collect = func(string, wrapped.Options) wrapped.Report {
		r := wrapped.Report{Year: 2026, Agents: map[string]wrapped.Stats{
			"cursor": {Sessions: 9}, "claude": {Sessions: 8}, "codex": {Sessions: 7}, "pi": {Sessions: 6},
		}}
		_ = r.ApplyPasted(nil)
		return r
	}
	f.io.resolveAgent = func(agent string) bool { return agent != "cursor" }
	f.io.askAgent = func(ctx context.Context, agent, _ string) (string, error) {
		f.asked = append(f.asked, agent)
		switch agent {
		case "claude":
			return "Not logged in · Please run /login\n", &askRunError{err: errors.New("exit status 1"), stdout: "Not logged in · Please run /login\n", exitCode: 1}
		case "codex":
			return "", context.DeadlineExceeded
		}
		return "", nil
	}
	if err := runWrapped([]string{"--no-open"}, f.io); err != nil {
		t.Fatal(err)
	}
	stderr := f.stderr.String()
	for _, want := range []string{
		"Cursor skipped: cursor-agent CLI not found\n",
		"Claude skipped: not signed in\n",
		"Codex skipped: timed out after 1m30s\n",
		"Pi skipped: returned empty output\n",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, stderr)
		}
	}
	r := f.decks[0]
	if cardState(t, r) != "skipped" {
		t.Fatalf("card %q", cardState(t, r))
	}
	wantFoot := wrapped.SkipFootnote([]wrapped.AskSkip{
		{Agent: "claude", Reason: wrapped.SkipNotSignedIn},
		{Agent: "codex", Reason: wrapped.SkipTimeout},
		{Agent: "pi", Reason: wrapped.SkipEmpty},
	})
	for _, c := range r.Cards {
		if c.ID == "notes" && (c.Lines[0] != wrapped.AllSkippedHeadline || c.Footnote != wantFoot) {
			t.Fatalf("card %q / %q\nwant %q", c.Lines, c.Footnote, wantFoot)
		}
	}
	if strings.Contains(wantFoot, "Cursor") || strings.Contains(wantFoot, "isn't installed") {
		t.Fatal("missing CLI must not appear on the card footnote")
	}
}

// TestWrappedAskSkipsQuestionWithoutAskableCLI: with no askable CLI the
// [Y/n] question is omitted and the greeting card is dropped (no install hint).
func TestWrappedAskSkipsQuestionWithoutAskableCLI(t *testing.T) {
	f := newAskFake(t, "y\ny\n", true)
	f.io.resolveAgent = func(string) bool { return false }
	if err := runWrapped([]string{"--no-open"}, f.io); err != nil {
		t.Fatal(err)
	}
	if len(f.asked) != 0 {
		t.Fatalf("asked %v", f.asked)
	}
	if strings.Contains(f.stderr.String(), wrapped.AskQuestion) {
		t.Fatalf("question shown with no CLI:\n%s", f.stderr.String())
	}
	r := f.decks[0]
	if cardState(t, r) != "" {
		t.Fatalf("card %q, want omitted", cardState(t, r))
	}
	for _, c := range r.Cards {
		if c.ID == "notes" {
			t.Fatal("no-CLI run must omit the greeting card")
		}
		if strings.Contains(c.Footnote, "Install") || strings.Contains(strings.Join(c.Lines, " "), "Install") {
			t.Fatal("no-CLI deck must not show an install hint")
		}
	}
}

// TestWrappedAskQuestionsWhenOneAskableCLIPresent keeps the [Y/n] question
// when at least one askable CLI resolves.
func TestWrappedAskQuestionsWhenOneAskableCLIPresent(t *testing.T) {
	f := newAskFake(t, "y\nn\n", true)
	f.io.resolveAgent = func(agent string) bool { return agent == "claude" }
	if err := runWrapped([]string{"--no-open"}, f.io); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.stderr.String(), wrapped.AskQuestion) {
		t.Fatalf("question missing with one CLI:\n%s", f.stderr.String())
	}
	if len(f.asked) != 0 {
		t.Fatalf("answered n but asked %v", f.asked)
	}
}

func TestAskSkipReasonMessages(t *testing.T) {
	secret := &askRunError{err: errors.New("exit status 2"), exitCode: 2,
		stderr: "\n  Error: request failed: Authorization: Bearer abc.def.ghi token=sk-live-123456789abcdef cookie=sid=xyz at /Users/alex/.claude/creds.json\nsecond line\n"}
	for _, tc := range []struct {
		name         string
		err          error
		raw          string
		rejected     bool
		code, detail string
	}{
		{"timeout", context.DeadlineExceeded, "", false, wrapped.SkipTimeout, "timed out after 1m30s"},
		{"signed out on stdout", &askRunError{err: errors.New("x"), stdout: "Not logged in · Please run /login", exitCode: 1}, "", false, wrapped.SkipNotSignedIn, "not signed in"},
		{"signed out with exit 0", nil, "Please log in to continue.", false, wrapped.SkipNotSignedIn, "not signed in"},
		{"missing at exec", &askRunError{err: errors.New("x"), stderr: "Cursor is not installed on this Mac.", exitCode: 1}, "", false, wrapped.SkipNotFound, "cursor-agent CLI not found"},
		{"empty", nil, "", false, wrapped.SkipEmpty, "returned empty output"},
		{"rejected", nil, "We did 12 things.", true, wrapped.SkipRejected, "the note had numbers, dates or names, so it was left off the card"},
		{"failed", secret, "", false, wrapped.SkipFailed, ""},
	} {
		code, detail := askSkipReason("cursor", tc.err, tc.raw, tc.rejected, 90*time.Second)
		if code != tc.code || tc.detail != "" && detail != tc.detail {
			t.Errorf("%s: %q %q, want %q %q", tc.name, code, detail, tc.code, tc.detail)
		}
		if tc.name == "failed" {
			if !strings.HasPrefix(detail, "exit 2: Error: request failed: ") {
				t.Errorf("failed detail %q", detail)
			}
			for _, leak := range []string{"abc.def", "sk-live", "sid=xyz", "alex", "creds.json", "second line"} {
				if strings.Contains(detail, leak) {
					t.Errorf("detail leaks %q: %q", leak, detail)
				}
			}
			card := wrapped.FriendlySkip(wrapped.AskSkip{Agent: "cursor", Reason: code})
			if card != "Cursor couldn't answer, rerun" {
				t.Errorf("card reason %q", card)
			}
		}
	}
}

// The real runner: exact argv through local-agent, an empty temp dir that
// is removed afterwards, stdout only, its own session, and a timeout that
// kills the process group.
func TestRunLocalAgentAskSubprocess(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "log.txt")
	fakeExe := filepath.Join(dir, "fake-fen")
	script := "#!/bin/sh\n" +
		"{ pwd; ls -A; if [ -r /proc/self/stat ]; then read -r pid _ _ _ _ sid _ < /proc/$$/stat; echo \"pid=$$ sid=$sid\"; else echo nostat; fi; printf '%s\\n' \"$@\"; } > " + log + "\n" +
		"echo 'MCP server returned 404 Not Found' >&2\n" +
		"if [ \"$FENNEC_TEST_SLEEP\" = \"1\" ]; then sleep 30 & wait; fi\n" +
		"echo 'Sharp prompts and calm shipping.'\n"
	if err := os.WriteFile(fakeExe, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{"claude", "cursor", "codex", "pi"} {
		out, err := runLocalAgentAskWithExe(context.Background(), fakeExe, agent, wrapped.AskPrompt)
		if err != nil {
			t.Fatalf("%s: %v", agent, err)
		}
		if line, _ := wrapped.QuoteFromReply(out, nil); line != "Sharp prompts and calm shipping." || strings.Contains(out, "404") {
			t.Fatalf("%s: stdout %q", agent, out)
		}
		data, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(data), "\n")
		cwd := lines[0]
		if !strings.HasPrefix(filepath.Base(cwd), wrapped.AskTempDirPrefix) {
			t.Fatalf("%s: cwd %q", agent, cwd)
		}
		if _, err := os.Stat(cwd); !os.IsNotExist(err) {
			t.Fatalf("%s: temp dir %q left behind", agent, cwd)
		}
		rest := lines[1:]
		if rest[0] != "" && !strings.HasPrefix(rest[0], "pid=") && rest[0] != "nostat" {
			t.Fatalf("%s: temp dir not empty: %q", agent, rest[0])
		}
		for len(rest) > 0 && !strings.HasPrefix(rest[0], "pid=") && rest[0] != "nostat" {
			rest = rest[1:]
		}
		if m := regexp.MustCompile(`^pid=(\d+) sid=(\d+)$`).FindStringSubmatch(rest[0]); m != nil && m[1] != m[2] {
			t.Fatalf("%s: child is not a session leader: %s", agent, rest[0])
		}
		args, _ := wrapped.AskAgentArgs(agent, wrapped.AskPrompt, cwd)
		want := strings.Join(append([]string{"local-agent", agent}, args...), "\n")
		got := strings.TrimSuffix(strings.Join(rest[1:], "\n"), "\n")
		if got != want {
			t.Fatalf("%s: argv\n%s\nwant\n%s", agent, got, want)
		}
	}

	t.Setenv("FENNEC_TEST_SLEEP", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := runLocalAgentAskWithExe(ctx, fakeExe, "claude", wrapped.AskPrompt); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v, want a timeout", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("timeout took %v", time.Since(start))
	}
}

// The panel's way in: wrapped.open needs the required consent and reads
// the logs once; wrapped.ask asks with the kept report, never reads the
// logs again, and rewrites the deck with only the greeting card changed.
func TestWrappedRunnerAskReusesReport(t *testing.T) {
	f := newAskFake(t, "", false)
	r := &wrappedRunner{io: f.io, logPath: filepath.Join(t.TempDir(), "wrapped-launch.log"), now: time.Now}
	ctx := context.Background()
	if _, err := r.ask(ctx, nil); err == nil {
		t.Fatal("ask before open")
	}
	if _, err := r.open(ctx, json.RawMessage(`{"ask_agents":true}`)); err == nil || f.collected != 0 {
		t.Fatalf("open without the required consent: %v", err)
	}
	if _, err := r.open(ctx, json.RawMessage(`{"read_consent":true}`)); err != nil {
		t.Fatal(err)
	}
	view := waitWrappedJob(r, 5*time.Second)
	if view.State != "done" || view.Result == nil || view.Result.Notes != "" || len(f.asked) != 0 || f.collected != 1 || len(f.opened) != 1 {
		t.Fatalf("open: %+v asked %v collected %d", view, f.asked, f.collected)
	}
	first := f.decks[0]
	res, err := r.ask(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.(wrappedResult).Notes != "notes" || f.collected != 1 || len(f.asked) != 3 || len(f.decks) != 2 {
		t.Fatalf("ask: %+v collected %d asked %v decks %d", res, f.collected, f.asked, len(f.decks))
	}
	second := f.decks[1]
	if len(first.Cards)+1 != len(second.Cards) {
		t.Fatalf("card count %d -> %d, want greeting card inserted", len(first.Cards), len(second.Cards))
	}
	byID := map[string]wrapped.Card{}
	for _, c := range second.Cards {
		byID[c.ID] = c
	}
	for _, c := range first.Cards {
		if !reflect.DeepEqual(byID[c.ID], c) {
			t.Errorf("card %s changed", c.ID)
		}
	}
	if _, err := r.open(ctx, json.RawMessage(`{"read_consent":true,"ask_agents":true}`)); err != nil {
		t.Fatal(err)
	}
	view = waitWrappedJob(r, 5*time.Second)
	if view.State != "done" || view.Result == nil || view.Result.Notes != "notes" {
		t.Fatalf("open with ask: %+v", view)
	}
}

func TestWrappedNoNameHandoff(t *testing.T) {
	files, err := filepath.Glob("wrapped*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{"net.Listen(", "coverNameHandoff", "serveCoverName", ".coverName"} {
			if bytes.Contains(data, []byte(forbidden)) {
				t.Fatalf("%s contains %s", file, forbidden)
			}
		}
	}
}

func TestWrappedDefaultRenderAvoidsDownloads(t *testing.T) {
	f := newWrappedFake(t, []string{"claude"}, "", true)
	t.Setenv("HOME", f.io.home)
	downloads := filepath.Join(f.io.home, "Downloads")
	// A discoverable browser in Downloads must never be selected or launched.
	if err := os.Mkdir(downloads, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(downloads, "chrome-headless-shell"), []byte("fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", downloads)
	if p := render.FindChrome(f.io.home, ""); wrapped.InDownloads(f.io.home, p) {
		t.Fatal(p)
	}
	t.Setenv("XDG_CACHE_HOME", filepath.Join(f.io.home, ".cache"))
	var err error
	f.io.cacheDir, err = os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	f.io.writeDeck = render.Write
	if err := runWrapped([]string{"--yes"}, f.io); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(f.io.cacheDir, "fennec", "wrapped", "2026", "index.html")
	if len(f.opened) != 1 || filepath.Dir(f.opened[0]) != filepath.Dir(want) {
		t.Fatalf("opened %v", f.opened)
	}
	f.io.cacheDir = downloads
	if err := runWrapped([]string{"--yes"}, f.io); err == nil {
		t.Fatal("accepted Downloads as an implicit output directory")
	}
}

func TestClassifyAskSkipTable(t *testing.T) {
	runErr := func(stderr string) error {
		return &askRunError{err: errors.New("exit 1"), stderr: stderr, exitCode: 1}
	}
	cases := []struct {
		name       string
		agent      string
		err        error
		raw        string
		wantReason string
		wantLabel  string
		forbid     []string
	}{
		{
			name:       "codex broken install usr local",
			agent:      "codex",
			err:        runErr("Error: spawn /usr/local/lib/node_modules/@openai/codex/vendor/aarch64-apple-darwin/codex/codex ENOENT"),
			wantReason: wrapped.SkipBrokenInstall,
			wantLabel:  "Codex install is broken, reinstall it",
			forbid:     []string{"/usr/local", "node_modules", "aarch64"},
		},
		{
			name:       "codex broken install users path",
			agent:      "codex",
			err:        runErr("Error: spawn /Users/alex/.nvm/versions/node/v22/lib/node_modules/@openai/codex/vendor/aarch64-apple-darwin/codex/codex ENOENT"),
			wantReason: wrapped.SkipBrokenInstall,
			wantLabel:  "Codex install is broken, reinstall it",
			forbid:     []string{"/Users", "alex", ".nvm", "node_modules"},
		},
		{
			name:       "other agent broken install uses agent name",
			agent:      "claude",
			err:        runErr("Error: spawn /opt/homebrew/lib/node_modules/claude/vendor/claude ENOENT"),
			wantReason: wrapped.SkipBrokenInstall,
			wantLabel:  "Claude install is broken, reinstall it",
			forbid:     []string{"/opt/homebrew", "node_modules"},
		},
		{
			name:       "not signed in 401",
			agent:      "codex",
			err:        runErr("HTTP 401 Unauthorized: please log in"),
			wantReason: wrapped.SkipNotSignedIn,
			wantLabel:  "Not signed in",
		},
		{
			name:       "rate limited",
			agent:      "claude",
			err:        runErr("Error: HTTP 429 Too Many Requests: rate limit exceeded"),
			wantReason: wrapped.SkipRateLimited,
			wantLabel:  "Rate limited or out of quota",
		},
		{
			name:       "model unavailable",
			agent:      "codex",
			err:        runErr("Error: model_not_found: gpt-5-pro"),
			wantReason: wrapped.SkipModelUnavailable,
			wantLabel:  "Model unavailable",
		},
		{
			name:       "network error",
			agent:      "cursor",
			err:        runErr("Error: getaddrinfo ENOTFOUND api.cursor.sh"),
			wantReason: wrapped.SkipNetwork,
			wantLabel:  "Network error",
		},
		{
			name:       "timeout stderr",
			agent:      "claude",
			err:        runErr("Error: request timed out waiting for response"),
			wantReason: wrapped.SkipTimeout,
			wantLabel:  "Timed out",
		},
		{
			name:       "cli too old",
			agent:      "claude",
			err:        runErr("error: unknown option '--no-session-persistence'"),
			wantReason: wrapped.SkipCLITooOld,
			wantLabel:  "CLI too old, update it",
		},
		{
			name:       "not signed in false positive on model unauthorized",
			agent:      "codex",
			err:        runErr("Error: model gpt-5-pro is unauthorized for this plan"),
			wantReason: wrapped.SkipModelUnavailable,
			wantLabel:  "Model unavailable",
		},
		{
			name:       "not signed in false positive on generic unauthorized",
			agent:      "cursor",
			err:        runErr("Error: permission denied: unauthorized workspace path"),
			wantReason: wrapped.SkipFailed,
			wantLabel:  "Error: permission denied: unauthorized workspace path",
		},
		{
			name:       "redacts tokens",
			agent:      "claude",
			err:        runErr("Error: bad header Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig sk-proj-1234567890abcdef"),
			wantReason: wrapped.SkipFailed,
			wantLabel:  "Error: bad header [redacted] [redacted]",
			forbid:     []string{"eyJhbGci", "payload", "sk-proj-1234567890abcdef"},
		},
		{
			name:       "redacts macOS user path",
			agent:      "codex",
			err:        runErr("Error: cannot read /Users/alex/.codex/config.toml"),
			wantReason: wrapped.SkipFailed,
			wantLabel:  "Error: cannot read [path]",
			forbid:     []string{"/Users", "alex", "config.toml"},
		},
		{
			name:       "redacts linux home path",
			agent:      "codex",
			err:        runErr("Error: cannot read /home/sam/.config/codex/state.db"),
			wantReason: wrapped.SkipFailed,
			wantLabel:  "Error: cannot read [path]",
			forbid:     []string{"/home", "sam", "state.db"},
		},
		{
			name:       "drops raw JSON blob",
			agent:      "claude",
			err:        runErr(`{"error":{"type":"server_error","message":"internal"}}`),
			wantReason: wrapped.SkipFailed,
			wantLabel:  "Couldn't answer",
			forbid:     []string{"server_error", `{"error"`},
		},
		{
			name:       "strips prompt text",
			agent:      "claude",
			err:        runErr("Error: rejected input: " + wrapped.AskPrompt),
			wantReason: wrapped.SkipFailed,
			wantLabel:  "Error: rejected input",
			forbid:     []string{"greeting card", "Year with Agents"},
		},
		{
			name:       "caps over-long line at 80 chars",
			agent:      "cursor",
			err:        runErr("Error: the local agent process exited unexpectedly while initializing the sandbox workspace environment on this machine"),
			wantReason: wrapped.SkipFailed,
		},
		{
			name:       "non-English falls back to generic English label",
			agent:      "claude",
			err:        runErr("\u9519\u8bef: \u670d\u52a1\u4e0d\u53ef\u7528"),
			wantReason: wrapped.SkipFailed,
			wantLabel:  "Couldn't answer",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			skip, logDetail := classifyAskSkip(tc.agent, tc.err, tc.raw, false, 90*time.Second)
			if skip.Reason != tc.wantReason {
				t.Fatalf("reason = %q, want %q (logDetail=%q)", skip.Reason, tc.wantReason, logDetail)
			}
			rows := wrapped.SkipHintRows([]wrapped.AskSkip{skip})
			if len(rows) != 1 {
				t.Fatalf("rows = %+v", rows)
			}
			label := rows[0].Error
			if tc.wantLabel != "" && label != tc.wantLabel {
				t.Fatalf("label = %q, want %q", label, tc.wantLabel)
			}
			if len(label) > 80 {
				t.Fatalf("label exceeds 80 chars (%d): %q", len(label), label)
			}
			if tc.name == "caps over-long line at 80 chars" && !strings.HasSuffix(label, "...") {
				t.Fatalf("expected truncated label ending with ..., got %q", label)
			}
			for _, bad := range tc.forbid {
				if strings.Contains(label, bad) {
					t.Errorf("card label leaks %q: %q", bad, label)
				}
				if strings.Contains(logDetail, bad) && tc.name != "drops raw JSON blob" {
					t.Errorf("log detail leaks %q: %q", bad, logDetail)
				}
			}
		})
	}
	if looksSignedOut("You chased down every unauthorized bug with calm focus.") {
		t.Fatal("looksSignedOut misfired on normal quote containing unauthorized")
	}
}
