package cli

import (
	"io"
	"os"
	"strings"
	"testing"
)

func consentTestCopy(body string, unicode bool, color consentColor) cloudConsentCopy {
	return cloudConsentCopy{
		badge:      "Cloud computer",
		title:      "Codex CLI will run on your cloud computer",
		body:       body,
		proceed:    "Continue",
		switchBack: "Switch back to This Mac",
		pathLabel:  "Switch back anytime: ",
		path:       []string{"Menu bar", "Agents", "Codex CLI", "Run location", "This Mac"},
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
				for _, body := range []string{"Keeps running while your Mac sleeps or is offline", "Mac 睡眠或断网时，它也会继续运行"} {
					rows := renderCloudConsent(consentTestCopy(body, unicode, color), columns, 1, true)
					panel := min(78, columns-1)
					for i, row := range rows {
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
	if !strings.Contains(text, "[Cloud computer]") || !strings.Contains(text, "› Continue") {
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
	lines := wrapConsent("Mac 睡眠或断网时，它也会继续运行", 72)
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "Mac 睡") {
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
