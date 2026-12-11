package wrapped

import (
	"bytes"
	"go/scanner"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"fennec/internal/localization"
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
		GeneratingTitle, SuccessTitle, ReopenButton, RegenerateButton, RetryButton, ShowLogButton, FallbackCommand, StepFormat, AgentToken, AgentFallback)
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
	// The desktop dialog never carries the terminal's question or cost line,
	// removed ready-dialog keys, or an em-dash in its strings.
	for _, s := range []string{AskQuestion, AskCost, "[y/N]", "[Y/n]", "askable", "ask_unavailable", `"open_again"`, `"done"`, "—"} {
		if strings.Contains(string(want), s) {
			t.Errorf("copy file carries disallowed text %q", s)
		}
	}
}

// TestLoadingCopyIsExact pins the approved loading copy and the step names.
func TestLoadingCopyIsExact(t *testing.T) {
	if GeneratingTitle != "Generating locally…" || ConsentCopy().Generating != "Generating locally…" {
		t.Fatalf("generating title = %q / %q", GeneratingTitle, ConsentCopy().Generating)
	}
	want := map[string][]string{
		StageDetect:  {"🔍 Sniffing around for your agent history…", "🔍 Counting every \"just one more fix\"…"},
		StageCollect: {"📖 Tallying tokens. This may take a while, you were busy.", "📖 Figuring out which agent you secretly like best…"},
		StageAsk:     {"💬 Asking your agents what they really think of you…", "💬 Cursor is choosing its words carefully…"},
		StageRender:  {"🎨 Wrapping it up with a bow…", "🎨 Almost there, polishing the cards…"},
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
	steps := map[string]string{StageDetect: "Finding history", StageCollect: "Collecting history", StageAsk: "Asking agents", StageRender: "Writing your Year with Agents"}
	for stage, name := range steps {
		if LoadingSteps[stage] != name {
			t.Errorf("step name %s = %q", stage, LoadingSteps[stage])
		}
	}
}

func validateGeneratingLocaleRow(row map[string]string) string {
	for _, loc := range []string{"en-US", "en-GB", "zh-CN", "zh-TW", "ja", "ko"} {
		v := strings.TrimSpace(row[loc])
		if v == "" {
			return "missing " + loc
		}
		if !strings.HasSuffix(v, "…") || strings.HasSuffix(v, "...") || strings.HasSuffix(v, ".") || strings.HasSuffix(v, "。") || strings.HasSuffix(v, "．") {
			return "bad ellipsis/period in " + loc
		}
	}
	return ""
}

// TestGeneratingLocallyTranslations pins ui.wrapped_generating across all 6 locales.
func TestGeneratingLocallyTranslations(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "native", "macos", "UI", "translations.json"))
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := localization.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	row := catalog.Messages["ui.wrapped_generating"]
	if msg := validateGeneratingLocaleRow(row); msg != "" {
		t.Fatalf("ui.wrapped_generating: %s (%v)", msg, row)
	}
	if row["en-US"] != GeneratingTitle || row["en-GB"] != GeneratingTitle || row["zh-CN"] != "正在本地生成…" {
		t.Fatalf("unexpected ui.wrapped_generating values: %v", row)
	}
	// Key failure cases: missing locale and non-Unicode ellipsis.
	if msg := validateGeneratingLocaleRow(map[string]string{"en-US": GeneratingTitle}); !strings.HasPrefix(msg, "missing ") {
		t.Fatalf("expected missing-locale failure, got %q", msg)
	}
	bad := map[string]string{"en-US": "Generating locally...", "en-GB": GeneratingTitle, "zh-CN": "正在本地生成…", "zh-TW": row["zh-TW"], "ja": row["ja"], "ko": row["ko"]}
	if msg := validateGeneratingLocaleRow(bad); msg == "" {
		t.Fatal("expected ASCII ellipsis failure")
	}
}

// TestDesktopOptInCopy pins the short desktop opt-in strings.
func TestDesktopOptInCopy(t *testing.T) {
	if AskLabel != "Ask up to 3 of your agents for a short note about you" || AskSub != "Uses their own quota (a few thousand tokens)." ||
		PromptClosed != "▸ See the prompt" || PromptOpen != "▾ See the prompt" {
		t.Fatalf("opt-in copy: %q %q %q %q", AskLabel, AskSub, PromptClosed, PromptOpen)
	}
	if SuccessTitle != "🎁 Your Year with Agents is ready. Opened in your browser." || strings.Contains(SuccessTitle, "—") || ReopenButton != "Open" || RegenerateButton != "Regenerate" {
		t.Fatalf("success copy: %q %q %q", SuccessTitle, ReopenButton, RegenerateButton)
	}
}

// TestIntroConsentCopy pins the terminal's consent text: the same headline,
// promise and Details paragraph as the dialog, then one line per agent.
func TestIntroConsentCopy(t *testing.T) {
	want := []string{
		"Here's your year in numbers.",
		"Only counts from your local history. Nothing uploaded, no model calls.",
		"Only stats are used to build your Year with Agents: how many sessions, messages and active days, plus tokens and model names where available. Your words are never kept or uploaded.",
	}
	for _, goos := range []string{"darwin", "linux", ""} {
		got := IntroConsent(goos)
		if len(got) != 3+len(Agents) {
			t.Fatalf("%q: %d lines, want %d", goos, len(got), 3+len(Agents))
		}
		for i, line := range want {
			if got[i] != line {
				t.Errorf("%q: line %d = %q, want %q", goos, i+1, got[i], line)
			}
		}
		if got[0] != IntroLine1 || got[1] != IntroLine2 || got[2] != IntroDetails {
			t.Errorf("%q: the lines are not the shared constants", goos)
		}
		for i, source := range SourceList(goos) {
			if got[3+i] != source.Name+": "+source.Paths || source.Paths == "" {
				t.Errorf("%q: source line %d = %q", goos, i, got[3+i])
			}
		}
		text := strings.Join(got, "\n")
		for _, old := range []string{"this computer", "this machine", "Nothing leaves", "0 tokens", IntroDetailsClosed, IntroDetailsOpen} {
			if strings.Contains(text, old) {
				t.Errorf("%q: terminal consent still says %q", goos, old)
			}
		}
	}
	got := IntroConsent("darwin")
	got[0] = "changed"
	if IntroConsent("darwin")[0] != want[0] {
		t.Fatal("IntroConsent is shared, not rebuilt")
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

// TestIntroCopyIsExact pins the final dialog intro, the Details paragraph and
// the disclosure labels, and keeps "coding agents" out of the dialog copy.
func TestIntroCopyIsExact(t *testing.T) {
	if IntroLine1 != "Here's your year in numbers." ||
		IntroLine2 != "Only counts from your local history. Nothing uploaded, no model calls." ||
		IntroDetailsLabel != "Details" || IntroDetailsClosed != "\u25b8 Details" || IntroDetailsOpen != "\u25be Details" ||
		IntroDetails != "Only stats are used to build your Year with Agents: how many sessions, messages and active days, plus tokens and model names where available. Your words are never kept or uploaded." {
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

// TestNoThisMacInWrappedCopy keeps "this Mac", "this computer" and "this
// machine" out of every Wrapped surface; the copy says "this device". Go
// files are checked by their string literals only, so comments stay free.
func TestNoThisMacInWrappedCopy(t *testing.T) {
	root := filepath.Join("..", "..")
	bad := regexp.MustCompile(`(?i)this (?:` + `mac|computer|machine)\b`)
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
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		if filepath.Ext(f) == ".go" {
			data = goStringLiterals(data)
		}
		if bad.Match(data) {
			t.Errorf("%s says %q; use \"this device\"", f, bad.Find(data))
		}
	}
}

// goStringLiterals is every string and rune literal of a Go file, one per
// line, with the comments left out.
func goStringLiterals(src []byte) []byte {
	var out []byte
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(file, src, nil, 0)
	for {
		_, tok, lit := s.Scan()
		if tok == token.EOF {
			return out
		}
		if tok == token.STRING || tok == token.CHAR {
			out = append(append(out, lit...), '\n')
		}
	}
}
