package wrapped

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// copyScript is the panel's copy file, generated from this package.
var copyScript = filepath.Join("..", "..", "native", "macos", "UI", "wrapped-copy.js")

// TestCopyScriptMatches keeps the panel's copy identical to the CLI's:
// WRAPPED_UPDATE_COPY=1 go test -run TestCopyScriptMatches ./internal/wrapped
// rewrites the file.
func TestCopyScriptMatches(t *testing.T) {
	want := CopyScript()
	if os.Getenv("WRAPPED_UPDATE_COPY") == "1" {
		if err := os.WriteFile(copyScript, want, 0644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(copyScript)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is stale; regenerate it with WRAPPED_UPDATE_COPY=1 go test -run TestCopyScriptMatches ./internal/wrapped", copyScript)
	}
	checks := strings.Split(AskPrompt, "\n")
	checks = append(checks, Title, Subtitle, IntroLine1, IntroLine2, IntroDetailsClosed, IntroDetailsOpen, IntroDetails, AskLabel, AskSub, PromptClosed, PromptOpen, OpenButton, LaterButton, AskButton,
		GeneratingTitle, SuccessTitle, OpenAgainButton, DoneButton, RegenerateButton, RetryButton, ShowLogButton, FallbackCommand, StepFormat, AgentToken, AgentFallback)
	for _, lines := range LoadingLines {
		checks = append(checks, lines...)
	}
	for _, name := range LoadingSteps {
		checks = append(checks, name)
	}
	for _, s := range checks {
		if !strings.Contains(string(want), strings.ReplaceAll(s, `"`, `\"`)) {
			t.Errorf("copy file lacks %q", s)
		}
	}
	// The desktop dialog never carries the terminal's question or cost line.
	for _, s := range []string{AskQuestion, AskCost, "[y/N]", "askable", "ask_unavailable"} {
		if strings.Contains(string(want), s) {
			t.Errorf("copy file carries terminal-only text %q", s)
		}
	}
}

// TestLoadingCopyIsExact pins Ke's approved loading copy and the step names.
func TestLoadingCopyIsExact(t *testing.T) {
	want := map[string][]string{
		StageDetect:  {"Sniffing around for your agent history…", "Counting every \"just one more fix\"…"},
		StageCollect: {"Tallying tokens. This may take a while, you were busy.", "Figuring out which agent you secretly like best…"},
		StageAsk:     {"Asking your agents what they really think of you…", "Cursor is choosing its words carefully…"},
		StageRender:  {"Wrapping it up with a bow…", "Almost there, polishing the cards…"},
	}
	for stage, lines := range want {
		got := append([]string(nil), LoadingLines[stage]...)
		for i := range got {
			got[i] = strings.ReplaceAll(got[i], AgentToken, "Cursor")
		}
		if strings.Join(got, "\n") != strings.Join(lines, "\n") {
			t.Errorf("%s lines = %q, want %q", stage, got, lines)
		}
	}
	if len(LoadingLines) != len(want) {
		t.Errorf("unexpected stages in LoadingLines: %v", LoadingLines)
	}
	if AgentFallback != "Your agent" || StepFormat != "Step {n}/{total} · {name}" {
		t.Errorf("fallback %q, step format %q", AgentFallback, StepFormat)
	}
	steps := map[string]string{StageDetect: "Finding history", StageCollect: "Collecting history", StageAsk: "Asking agents", StageRender: "Writing your Wrapped"}
	for stage, name := range steps {
		if LoadingSteps[stage] != name {
			t.Errorf("step name %s = %q", stage, LoadingSteps[stage])
		}
	}
}

// TestDesktopOptInCopy pins the short desktop opt-in strings.
func TestDesktopOptInCopy(t *testing.T) {
	if AskLabel != "Ask up to 3 of your agents for a short note about you" || AskSub != "Uses their own quota (a few thousand tokens)." ||
		PromptClosed != "▸ See the prompt" || PromptOpen != "▾ See the prompt" {
		t.Fatalf("opt-in copy: %q %q %q %q", AskLabel, AskSub, PromptClosed, PromptOpen)
	}
	if SuccessTitle != "Your Wrapped is ready — opened in your browser" || OpenAgainButton != "Open again" || RegenerateButton != "Regenerate" || DoneButton != "Done" {
		t.Fatalf("success copy: %q %q %q", SuccessTitle, OpenAgainButton, DoneButton)
	}
}

func TestReadConsentCopy(t *testing.T) {
	want := []string{
		"Fen Wrapped will run on this computer to generate your Agents Wrapped. Nothing leaves this machine.",
		"It makes no model calls and uses 0 tokens.",
		"It computes counts only (sessions, messages, days, tokens where available).",
		"No session or conversation content is shown, stored, or uploaded.",
	}
	if strings.Join(ReadConsent(), "\n") != strings.Join(want, "\n") {
		t.Fatalf("ReadConsent = %q", ReadConsent())
	}
	ReadConsent()[0] = "changed"
	if ReadConsent()[0] != want[0] {
		t.Fatal("ReadConsent is shared, not copied")
	}
}

func TestNoPreviewLabelOrAskFlagLeft(t *testing.T) {
	root := filepath.Join("..", "..")
	bad := regexp.MustCompile(`Wrapped \(preview\)|--ask-` + `agent`)
	for _, dir := range []string{"internal", "native/macos/UI", "docs", "scripts/tests", "cmd"} {
		_ = filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			switch filepath.Ext(path) {
			case ".go", ".js", ".cjs", ".mjs", ".html", ".css", ".md", ".tmpl", ".json":
			default:
				return nil
			}
			data, err := os.ReadFile(path)
			if err == nil && bad.Match(data) {
				t.Errorf("%s still says %q", path, bad.Find(data))
			}
			return nil
		})
	}
	for _, f := range []string{"README.md", "AGENTS.md"} {
		if data, err := os.ReadFile(filepath.Join(root, f)); err == nil && bad.Match(data) {
			t.Errorf("%s still says %q", f, bad.Find(data))
		}
	}
}

// TestIntroCopyIsExact pins Ke's final dialog intro, the Details paragraph and
// the disclosure labels, and keeps "coding agents" out of the dialog copy.
func TestIntroCopyIsExact(t *testing.T) {
	if IntroLine1 != "See your year with your agents." ||
		IntroLine2 != "Only counts from your local history. Nothing uploaded, no model calls." ||
		IntroDetailsLabel != "Details" || IntroDetailsClosed != "\u25b8 Details" || IntroDetailsOpen != "\u25be Details" ||
		IntroDetails != "Only stats are used to build your Wrapped: how many sessions, messages and active days, plus tokens and model names where available. Your words are never kept or uploaded." {
		t.Fatalf("intro copy changed: %q %q %q %q %q", IntroLine1, IntroLine2, IntroDetailsClosed, IntroDetailsOpen, IntroDetails)
	}
	c := ConsentCopy()
	if c.IntroLine1 != IntroLine1 || c.IntroLine2 != IntroLine2 || c.Details != IntroDetails || c.DetailsClosed != IntroDetailsClosed || c.DetailsOpen != IntroDetailsOpen {
		t.Fatalf("copy does not carry the intro: %+v", c)
	}
	// The per-agent paths list follows the paragraph: one row per agent, in order.
	if len(c.Sources) != len(Agents) {
		t.Fatalf("sources = %+v", c.Sources)
	}
	for i, agent := range Agents {
		if c.Sources[i].Name != AgentNames[agent] || c.Sources[i].Paths != AgentHistoryPath(agent, "darwin") || c.Sources[i].Paths == "" {
			t.Errorf("source %d = %+v", i, c.Sources[i])
		}
	}
	script := string(CopyScript())
	for _, s := range []string{IntroLine1, IntroLine2, IntroDetailsClosed, IntroDetailsOpen, IntroDetails} {
		if !strings.Contains(script, s) {
			t.Errorf("copy file lacks %q", s)
		}
	}
	if strings.Contains(script, `"read"`) || strings.Contains(script, "Fen Wrapped will run on this") {
		t.Error("the old disclaimer-first lines are still in the dialog copy")
	}
	if strings.Contains(strings.ToLower(script), "coding agents") {
		t.Error("the dialog never says coding agents")
	}
}

func TestSourcesSummary(t *testing.T) {
	cases := []struct {
		names []string
		want  string
	}{
		{nil, ""},
		{[]string{"Claude Code"}, "Reads local history from Claude Code"},
		{[]string{"Claude Code", "Codex"}, "Reads local history from Claude Code and Codex"},
		{[]string{"Claude Code", "Codex", "Cursor"}, "Reads local history from Claude Code, Codex and Cursor"},
		{[]string{"Claude Code", "Codex", "Cursor", "Pi"}, "Reads local history from Claude Code, Codex, Cursor and 1 more"},
		{SourceNames(), "Reads local history from Claude Code, Codex, Cursor and 5 more"},
	}
	for _, c := range cases {
		if got := OpeningSources(c.names); got != c.want {
			t.Errorf("OpeningSources(%q) = %q, want %q", c.names, got, c.want)
		}
		if strings.Contains(OpeningSources(c.names), "and 0 more") {
			t.Errorf("%q says and 0 more", c.names)
		}
	}
	// N comes from the real agent list, not a hard-coded 8.
	if want := len(Agents) - 3; !strings.Contains(OpeningSources(SourceNames()), " and "+strconv.Itoa(want)+" more") {
		t.Errorf("N is not len(Agents)-3: %q", OpeningSources(SourceNames()))
	}
	if len(SourceNames()) != len(Agents) || len(SourceList("")) != len(Agents) {
		t.Errorf("source lists do not match Agents")
	}
}

// TestNoThisMacInWrappedCopy keeps the machine's old name out of every Wrapped
// surface; the copy says "this device".
func TestNoThisMacInWrappedCopy(t *testing.T) {
	root := filepath.Join("..", "..")
	bad := regexp.MustCompile(`(?i)this ` + `mac\b`)
	var files []string
	_ = filepath.WalkDir(filepath.Join(root, "internal", "wrapped"), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, path)
		}
		return nil
	})
	for _, glob := range []string{"internal/cli/wrapped*.go", "native/macos/UI/wrapped*", "docs/wrapped*", "scripts/tests/agents-wrapped.cjs"} {
		m, _ := filepath.Glob(filepath.Join(root, filepath.FromSlash(glob)))
		files = append(files, m...)
	}
	// Tests may quote a third-party CLI's own stderr, and wrapped_path.go's
	// comments describe where agent CLIs are looked for; neither is Fennec copy.
	kept := files[:0]
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || filepath.Base(f) == "wrapped_path.go" {
			continue
		}
		kept = append(kept, f)
	}
	files = kept
	if len(files) < 20 {
		t.Fatalf("only %d Wrapped files found", len(files))
	}
	for _, f := range files {
		switch filepath.Ext(f) {
		case ".png", ".webp", ".svg", ".woff", ".woff2", ".ttf", ".mp3":
			continue
		}
		if data, err := os.ReadFile(f); err == nil && bad.Match(data) {
			t.Errorf("%s says %q; use \"this device\"", f, bad.Find(data))
		}
	}
}
