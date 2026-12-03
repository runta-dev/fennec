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
