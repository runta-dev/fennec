package cli

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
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
	f.io.collect = func(_ string, opt wrapped.Options) wrapped.Report {
		return wrapped.Report{Year: opt.Year, Agents: map[string]wrapped.Stats{}}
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

type reportFake struct {
	*wrappedFake
	decks []wrapped.Report
}

func newReportFake(t *testing.T, input string, tty bool) *reportFake {
	t.Helper()
	f := &reportFake{wrappedFake: newWrappedFake(t, []string{"claude", "codex", "cursor"}, input, tty)}
	f.io.collect = func(_ string, opt wrapped.Options) wrapped.Report {
		f.collected++
		r := wrapped.Report{Year: opt.Year, Agents: map[string]wrapped.Stats{
			"claude": {Sessions: 9, Tokens: &wrapped.Tokens{Total: 9}},
			"codex":  {Sessions: 5, Tokens: &wrapped.Tokens{Total: 5}},
			"cursor": {Sessions: 3},
		}}
		_ = r.ApplyPasted(nil)
		return r
	}
	write := f.io.writeDeck
	f.io.writeDeck = func(r wrapped.Report, dir, chrome, name string, log io.Writer) error {
		f.decks = append(f.decks, r)
		return write(r, dir, chrome, name, log)
	}
	return f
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
