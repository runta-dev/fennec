package agentinput

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDetectPastedAndQueued(t *testing.T) {
	pasted := Detect("Working...\n→ [Pasted text #1 +35 lines]\n")
	if !pasted.Pending || pasted.Kind != KindPasted || pasted.Preview != "[Pasted text #1 +35 lines]" {
		t.Fatalf("pasted: %+v", pasted)
	}
	if strings.Contains(pasted.Preview, "secret") {
		t.Fatal("preview leaked draft text")
	}

	queued := Detect("┌─ follow-ups ─────────────┐\n│ ○ fix it                 │\n│ enter send now │\n└──────────────────────────┘\n→ \n")
	if !queued.Pending || queued.Kind != KindQueued || !queued.Enter || !strings.HasPrefix(queued.Preview, "┌─ follow-ups ─") {
		t.Fatalf("queued: %+v", queued)
	}

	clean := Detect("→ \nPlan done.\n")
	if clean.Pending || clean.Kind != "" || clean.Preview != "" {
		t.Fatalf("clean: %+v", clean)
	}
}

func TestDetectPrefersPastedOverQueuedAndClipsPreview(t *testing.T) {
	both := Detect("┌─ follow-ups ─\n→ [Pasted text #1 +99 lines]\n")
	if both.Kind != KindPasted {
		t.Fatalf("want pasted when both visible, got %+v", both)
	}
	long := "[Pasted text #1 +" + strings.Repeat("9", 100) + " lines]"
	got := Detect("→ " + long + "\n")
	if utf8.RuneCountInString(got.Preview) > previewLimit || strings.Contains(got.Preview, "draft-body") {
		t.Fatalf("preview too long or leaked: %q", got.Preview)
	}
}

// While Cursor works its input box is empty: a placeholder on screen is a
// queued follow-up or a submitted message in the transcript.
func TestDetectBusyCursorPlaceholderIsNotADraft(t *testing.T) {
	queued := Detect("┌─ follow-ups ─\n│ ○ [Pasted text #1 +36 lines] │\n│ enter steer │\n└─┘\n→ Add a follow-up   ctrl+c to stop\n")
	if !queued.Busy || queued.Placeholder || queued.Kind != KindQueued {
		t.Fatalf("queued while busy: %+v", queued)
	}
	transcript := Detect("  [Pasted text #1 +36 lines]\n⬡ Reading files\n→ Add a follow-up   ctrl+c to stop\n")
	if !transcript.Busy || transcript.Pending {
		t.Fatalf("transcript while busy: %+v", transcript)
	}
}

func TestDetectEnterHintAndFreshScreen(t *testing.T) {
	interrupt := Detect("┌─ follow-ups ─\nenter interrupt and send\n")
	if !interrupt.Queued || interrupt.Enter {
		t.Fatalf("interrupt hint should not allow Enter: %+v", interrupt)
	}
	fresh := Detect("Plan, search, build anything\n→ \n")
	if !fresh.Fresh || fresh.Pending {
		t.Fatalf("fresh: %+v", fresh)
	}
}

// Real Cursor captures: an idle session shows a delivered paste in its
// transcript under the placeholder; only the input row holds a draft.
func TestDetectIdleCursorTranscriptPlaceholderIsNotADraft(t *testing.T) {
	for name, screen := range map[string]string{
		"bubble": "  retyping it, and piped it to queue reply without printing it.\n\n\n  [Pasted text #4 +21 lines]\n\n\n" +
			"  $ cd /root/work && sha256sum x.patch exit 1 \u2022 167ms\n    \u2026 9 output lines hidden \u00b7 ctrl+o to expand\n\n" +
			"  The body is in the order you asked for:\n  \u2022 PATCH_SHA256\n\n  \u2192 Add a follow-up\n\n\n  Auto Balance \u00b7 13.2%\n  ~/.fen/8300d284\n",
		"bubble with trailing text": "  [Pasted text #1 +87 lines]The task prompt is still sitting unsubmitted in your input box.\n\n  Done.\n\n  \u2192 Add a follow-up\n\n  Auto Balance\n",
	} {
		got := Detect(screen)
		if got.Pending || got.Placeholder || got.Kind != "" || got.Preview != "" || got.Busy {
			t.Fatalf("%s: %+v", name, got)
		}
	}
}

func TestDetectIdleCursorDraftOnTheInputRow(t *testing.T) {
	for name, test := range map[string]struct{ screen, preview string }{
		"two placeholders":     {"  Cursor Agent\n  v2026.12.02-5c6ebdc\n\n\n\n  \u2192 [Pasted text #1 +46 lines][Pasted text #2 +14 lines]\n\n\n  Auto Balance\n  ~/.fen/dcae4874\n", "[Pasted text #1 +46 lines]"},
		"typed text after":     {"\u2192 [Pasted text #1 +40 lines][Pasted text #2 +22 lines]question_id and ...\n", "[Pasted text #1 +40 lines]"},
		"transcript and draft": {"  [Pasted text #4 +21 lines]\n\n  Done.\n\n  \u2192 [Pasted text #5 +9 lines]\n\n  Auto Balance\n", "[Pasted text #5 +9 lines]"},
	} {
		got := Detect(test.screen)
		if !got.Pending || !got.Placeholder || got.Kind != KindPasted || got.Preview != test.preview {
			t.Fatalf("%s: %+v", name, got)
		}
	}
}

// Without a "\u2192 " row (Claude Code, Codex composers) the whole screen counts.
func TestDetectPlaceholderWithoutInputRowKeepsWholeScreen(t *testing.T) {
	got := Detect("> [Pasted text #1 +35 lines]\n")
	if !got.Pending || got.Kind != KindPasted || got.Preview != "[Pasted text #1 +35 lines]" {
		t.Fatalf("no arrow row: %+v", got)
	}
}
