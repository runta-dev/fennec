package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func readRepoFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", path))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// FEN-602: Settings › Fennec Desktop carries a quiet "Alpha" label that
// follows the app's language: small, muted text, no coloured badge.
func TestFennecDesktopSwitchHasAlphaLabel(t *testing.T) {
	html := readRepoFile(t, "native/macos/UI/index.html")
	row := regexp.MustCompile(`<div class="preference-row" id="fennec-desktop-row" hidden>.*?</button></div>`).FindString(html)
	if row == "" {
		t.Fatal("Settings has no Fennec Desktop row (hidden until the bundle carries the window)")
	}
	label := strings.Index(row, `id="fennec-desktop-label"`)
	alpha := strings.Index(row, `<span id="fennec-desktop-alpha" class="preference-tag" data-i18n="ui.alpha">Alpha</span>`)
	toggle := strings.Index(row, `id="fennec-desktop" class="switch"`)
	if label < 0 || alpha < label || toggle < alpha {
		t.Fatalf("the Alpha label must sit between the name and the switch: %s", row)
	}
	if !strings.Contains(row, `aria-checked="false"`) || !strings.Contains(row, `aria-labelledby="fennec-desktop-label fennec-desktop-alpha"`) {
		t.Fatalf("the switch must start off and be announced with its Alpha label: %s", row)
	}

	css := readRepoFile(t, "native/macos/UI/panel.css")
	rule := regexp.MustCompile(`\.preference-tag\{[^}]*\}`).FindString(css)
	for _, want := range []string{"color:var(--muted)", "font-size:10.5px"} {
		if !strings.Contains(rule, want) {
			t.Errorf(".preference-tag lacks %s: %s", want, rule)
		}
	}
	if strings.Contains(rule, "background") || strings.Contains(rule, "--orange") || strings.Contains(rule, "font-weight") {
		t.Errorf(".preference-tag must not be a filled or coloured badge: %s", rule)
	}

	var catalog struct {
		Messages map[string]map[string]string `json:"messages"`
	}
	if err := json.Unmarshal([]byte(readRepoFile(t, "native/macos/UI/translations.json")), &catalog); err != nil {
		t.Fatal(err)
	}
	for _, language := range []string{"en-US", "en-GB", "zh-CN", "zh-TW", "ja", "ko"} {
		if catalog.Messages["ui.alpha"][language] == "" {
			t.Errorf("ui.alpha has no %s copy", language)
		}
	}
	if catalog.Messages["ui.alpha"]["en-US"] != "Alpha" {
		t.Errorf("ui.alpha en-US = %q", catalog.Messages["ui.alpha"]["en-US"])
	}
}

// FEN-602: while Fennec Desktop is off, nothing the user sees points at it.
// Onboarding and Get started never mention it, and the panel's and the menu
// bar's ways into the window exist only while the switch is on.
func TestFennecDesktopEntriesOnlyWhileOn(t *testing.T) {
	for _, path := range []string{"native/macos/UI/onboarding.js", "native/macos/UI/get-started.js"} {
		code := strings.ReplaceAll(readRepoFile(t, path), "codex-desktop", "")
		if regexp.MustCompile(`(?i)fennec.?desktop|desktop window|open fennec window`).MatchString(code) {
			t.Errorf("%s mentions Fennec Desktop", path)
		}
	}
	var catalog struct {
		Messages map[string]map[string]string `json:"messages"`
	}
	if err := json.Unmarshal([]byte(readRepoFile(t, "native/macos/UI/translations.json")), &catalog); err != nil {
		t.Fatal(err)
	}
	for key, copy := range catalog.Messages {
		if !strings.HasPrefix(key, "ui.gs_") && !strings.HasPrefix(key, "ui.onboarding") {
			continue
		}
		for language, text := range copy {
			if strings.Contains(text, "Desktop") {
				t.Errorf("%s (%s) mentions Desktop: %q", key, language, text)
			}
		}
	}

	panel := readRepoFile(t, "native/macos/UI/panel.js")
	if !strings.Contains(panel, "const fennecDesktopOn = () => fennecDesktopAvailable && fennecDesktopEnabled;") || !strings.Contains(panel, "if (!fennecDesktopOn()) return;") {
		t.Error("the panel's Add my own agent row (opens the window) must be gated on Fennec Desktop being on")
	}
	swift := readRepoFile(t, "native/macos/Fennec.swift")
	menu := strings.Index(swift, `L10n.text("ui.open_fennec_window"`)
	if menu < 0 || !strings.Contains(swift[max(0, menu-200):menu], "if fennecDesktopOn {") {
		t.Error("the right-click menu's Open Fennec window must appear only while Fennec Desktop is on")
	}
	if !strings.Contains(swift, "if fennecDesktopOn && authorized { openDesktop() } else { showPopupInForeground() }") {
		t.Error("reopening Fennec must show the menu bar panel while Fennec Desktop is off")
	}
}
