package cli

import (
	"io"
	"os"
	"strings"
	"testing"
)

func consentTestCopy(body string, unicode bool, color consentColor) cloudConsentCopy {
	return cloudConsentCopy{
		badge:      "Runta Cloud",
		title:      "Codex CLI will run on your cloud computer",
		body:       body,
		proceed:    "Continue",
		switchBack: "Switch back to This Mac",
		pathLabel:  "Switch back anytime: ",
		path:       []string{"Menu bar", "Agents", "Codex CLI", "turn off Run in cloud"},
		keys:       "Up/Down Select | Enter Confirm | Esc Quit",
		unicode:    unicode,
		color:      color,
	}
}

// Every panel row fits the terminal, and the box rows are exactly the panel
// width, in every color depth, with and without Unicode, wide and narrow.
func TestCloudConsentPanelFitsTerminal(t *testing.T) {
	for _, columns := range []int{34, 44, 79, 80, 120} {
		for _, color := range []consentColor{colorNone, color16, color256, colorTrue} {
			for _, unicode := range []bool{true, false} {
				for _, body := range []string{"Keeps running while your Mac sleeps or is offline", "Mac \u7761\u7720\u6216\u65ad\u7f51\u65f6\uff0c\u5b83\u4e5f\u4f1a\u7ee7\u7eed\u8fd0\u884c"} {
					rows := renderCloudConsent(consentTestCopy(body, unicode, color), columns, 1, true)
					panel, _ := consentPanelWidth(consentTestCopy(body, unicode, color), map[bool]string{true: " \u203a ", false: " > "}[unicode], columns)
					if rows[0] != "" {
						t.Fatalf("panel does not start with an empty row: %q", rows[0])
					}
					for i, row := range rows[1:] {
						cells := textWidth(stripSGR(row))
						if cells >= columns {
							t.Fatalf("columns %d color %d unicode %v row %d is %d wide: %q", columns, color, unicode, i, cells, stripSGR(row))
						}
						if trimmed := strings.TrimLeft(stripSGR(row), " "); strings.ContainsAny(trimmed[:1], "+|") || strings.HasPrefix(trimmed, "\u256d") || strings.HasPrefix(trimmed, "\u2502") || strings.HasPrefix(trimmed, "\u2570") {
							if got := textWidth(strings.TrimLeft(stripSGR(row), " ")); got != panel {
								t.Fatalf("columns %d row %d box width %d, want %d: %q", columns, i, got, panel, stripSGR(row))
							}
						}
					}
				}
			}
		}
	}
}

// At 80 columns the switch-back hint is one line (FEN-1201 v3).
func TestCloudConsentHintOneLineAt80(t *testing.T) {
	c := consentTestCopy("Keeps running while your Mac sleeps or is offline", true, colorNone)
	c.path[2] = "Codex"
	lines := wrapConsentPath(c.pathLabel, c.path, " › ", 78-2-4)
	if len(lines) != 1 {
		t.Fatalf("hint wrapped: %q", lines)
	}
}

func TestCloudConsentNoColorKeepsBadgeAndPointer(t *testing.T) {
	rows := renderCloudConsent(consentTestCopy("Keeps running", true, colorNone), 80, 0, true)
	text := strings.Join(rows, "\n")
	if strings.Contains(text, "\033[") {
		t.Fatal("NO_COLOR panel has escape sequences")
	}
	if !strings.Contains(text, "[Runta Cloud]") || !strings.Contains(text, "› Continue") {
		t.Fatalf("NO_COLOR panel lost badge or pointer:\n%s", text)
	}
}

func TestCloudConsentWithoutLocalCLIOffersOnlyContinue(t *testing.T) {
	rows := renderCloudConsent(consentTestCopy("Keeps running", true, colorNone), 80, 0, false)
	if strings.Contains(strings.Join(rows, "\n"), "Switch back to This Mac") {
		t.Fatal("switch back offered without a local CLI")
	}
}

func TestWrapConsentKeepsSpaceBeforeWideText(t *testing.T) {
	lines := wrapConsent("Mac \u7761\u7720\u6216\u65ad\u7f51\u65f6\uff0c\u5b83\u4e5f\u4f1a\u7ee7\u7eed\u8fd0\u884c", 72)
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "Mac \u7761") {
		t.Fatalf("wrap = %q", lines)
	}
	for _, line := range wrapConsent("Keeps running while your Mac sleeps or is offline", 20) {
		if textWidth(line) > 20 {
			t.Fatalf("line %q exceeds 20 columns", line)
		}
	}
}

func TestCloudConsentRecordedPerAgent(t *testing.T) {
	home := t.TempDir()
	if cloudConsentAccepted(home, "codex") {
		t.Fatal("accepted before any consent")
	}
	if err := recordCloudConsent(home, "codex"); err != nil {
		t.Fatal(err)
	}
	if !cloudConsentAccepted(home, "codex") || cloudConsentAccepted(home, "claude") {
		t.Fatal("consent must be recorded per agent")
	}
	if err := recordCloudConsent(home, "claude"); err != nil {
		t.Fatal(err)
	}
	if !cloudConsentAccepted(home, "codex") || !cloudConsentAccepted(home, "claude") {
		t.Fatal("recording one agent dropped another")
	}
}

func TestCloudConsentPlainPrompt(t *testing.T) {
	for input, want := range map[string]cloudConsentChoice{"\n": consentContinue, "1\n": consentContinue, "2\n": consentSwitchBack, "q\n": consentCancel, "": consentCancel, "x\n2\n": consentSwitchBack} {
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		output, sink, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		go io.Copy(io.Discard, output)
		writer.WriteString(input)
		writer.Close()
		if got := plainCloudConsent(reader, sink, consentTestCopy("Keeps running", false, colorNone), true); got != want {
			t.Fatalf("input %q = %v, want %v", input, got, want)
		}
		reader.Close()
		sink.Close()
	}
}

// A wide terminal keeps the switch-back hint on one line even when a long
// agent name makes it wider than the 78-column panel (FEN-1201, 12-08 10:44).
func TestCloudConsentHintOneLineInWideTerminal(t *testing.T) {
	c := consentTestCopy("Keeps running while your Mac sleeps or is offline", true, colorTrue)
	for _, columns := range []int{84, 100, 200} {
		rows := 0
		for _, row := range renderCloudConsent(c, columns, 0, true) {
			if strings.Contains(stripSGR(row), "Menu bar") || strings.Contains(stripSGR(row), "Run in cloud \u2502") {
				rows++
			}
		}
		if rows != 1 {
			t.Fatalf("columns %d: hint spans %d rows", columns, rows)
		}
	}
	if panel, _ := consentPanelWidth(c, " \u203a ", 200); panel > 90 {
		t.Fatalf("panel %d grew past what the hint needs", panel)
	}
}

// A self-hosted cloud computer is named by its host in the badge; a narrow
// panel drops the host first, then the badge (FEN-1279).
func TestCloudConsentSelfHostedBadge(t *testing.T) {
	c := consentTestCopy("Keeps running", true, colorNone)
	c.badge, c.badgeHost = "Self-hosted", "build.example.com"
	top := func(columns int) string { return renderCloudConsent(c, columns, 0, true)[1] }
	if got := top(80); !strings.Contains(got, "[Self-hosted · build.example.com]") {
		t.Fatalf("wide panel lost the host: %q", got)
	}
	if got := top(40); !strings.Contains(got, "[Self-hosted]") || strings.Contains(got, "example") {
		t.Fatalf("narrow panel should keep only the badge: %q", got)
	}
	c.unicode = false
	if got := top(80); !strings.Contains(got, "[Self-hosted - build.example.com]") {
		t.Fatalf("ASCII panel: %q", got)
	}
}

// The hint leads to the menu bar's Run in cloud switch (FEN-1258), in every
// language, and no longer mentions Run location.
func TestCloudConsentHintNamesRunInCloudSwitch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("NO_COLOR", "1")
	for locale, want := range map[string]string{"en-US": "turn off Run in cloud", "zh-CN": "\u5173\u95ed\u4e91\u7aef\u8fd0\u884c"} {
		if err := os.MkdirAll(home+"/.config/fennec", 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(home+"/.config/fennec/settings.json", []byte(`{"language":"`+locale+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		c := loadCloudConsentCopy(home, "codex", true)
		if got := c.path[len(c.path)-1]; got != want {
			t.Fatalf("%s: hint ends with %q, want %q", locale, got, want)
		}
		if c.badge != "Runta Cloud" || c.badgeHost != "" {
			t.Fatalf("%s: badge %q host %q", locale, c.badge, c.badgeHost)
		}
	}
}
