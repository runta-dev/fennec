package wrapped

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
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
	checks := append(append(ReadConsent(), AskConsent()...), Title, Subtitle, AskQuestion, AskUnavailable, OpenButton, LaterButton, AskButton, GeneratingTitle, RetryButton, ShowLogButton, FallbackCommand)
	checks = append(checks, LoadingLines...)
	for _, s := range checks {
		if !strings.Contains(string(want), strings.ReplaceAll(s, `"`, `\"`)) {
			t.Errorf("copy file lacks %q", s)
		}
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
