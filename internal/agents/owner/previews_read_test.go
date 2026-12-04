package owner

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/board"
)

// TestReplyPreviewsReachTheOwner (FEN-873): a worker's thread reply with a
// previews array shows those previews, session included, wherever the owner
// agent reads the thread: thread_read full and latest, the thread mirror and
// the review event's last message. Each is the JSON post / thread ask take.
func TestReplyPreviewsReachTheOwner(t *testing.T) {
	s, p := setup(t)
	s.RunID = board.RunIDs("calm-fox", "quiet-elk")
	r, err := s.CreateRequest(p.ID, "jordanlee", "Settings screenshot", "Attach the new settings screen.")
	if err != nil {
		t.Fatal(err)
	}
	if n, err := s.NoteMainEvents(p.ID); err != nil || n != 0 {
		t.Fatalf("first note = %d, %v", n, err)
	}
	ref := board.PreviewReference{Session: "calm-fox", Ref: "pv_" + strings.Repeat("ab", 16), Title: "Settings, dark"}
	reply, _ := json.Marshal(map[string]any{"body": "Done in abc123; screenshot attached.", "previews": []board.PreviewReference{ref}})
	if _, err := s.Complete(p.ID, r.Number, "calm-fox", "claude", string(reply), board.Resolved); err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal([]board.PreviewReference{ref})

	tools := Tools{Store: s, Author: "jordanlee", Project: p.ID}
	threadRef := fmt.Sprintf("NR-%d", r.Number)
	for _, view := range []string{"full", "latest"} {
		out, err := tools.Lookup("thread_read", json.RawMessage(fmt.Sprintf(`{"ref":%q,"view":%q}`, threadRef, view)))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "Done in abc123") || !strings.Contains(out, string(want)) {
			t.Fatalf("thread_read view=%s lacks the previews %s:\n%s", view, want, out)
		}
	}

	if err := s.MirrorThreads(p.ID); err != nil {
		t.Fatal(err)
	}
	mirror, err := os.ReadFile(filepath.Join(s.ThreadsPath(p.ID), threadRef+".md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mirror), "previews: `"+string(want)+"`") {
		t.Fatalf("mirror lacks the previews:\n%s", mirror)
	}

	if n, err := s.NoteMainEvents(p.ID); err != nil || n != 1 {
		t.Fatalf("note = %d, %v", n, err)
	}
	c, _ := s.Main(p.ID)
	pending := c.MainPending()
	if len(pending) != 1 || pending[0].Event == nil {
		t.Fatalf("pending = %+v", pending)
	}
	var event strings.Builder
	writeEvent(&event, pending[0], board.Zone("Asia/Singapore"))
	if !strings.Contains(event.String(), "Done in abc123") || !strings.Contains(event.String(), string(want)) {
		t.Fatalf("event lacks the previews:\n%s", event.String())
	}
	// Clients draw only the headline; they read previews from the thread.
	if h := c.Headlines(); h.Messages[len(h.Messages)-1].Event.Previews != nil {
		t.Fatal("headline kept the previews")
	}

	// A reply without previews adds no previews line.
	plain, _ := s.CreateRequest(p.ID, "jordanlee", "Plain", "Nothing attached.")
	if _, err := s.Complete(p.ID, plain.Number, "quiet-elk", "claude", "Nothing to show.", board.Resolved); err != nil {
		t.Fatal(err)
	}
	out, _ := tools.Lookup("thread_read", json.RawMessage(fmt.Sprintf(`{"ref":"NR-%d"}`, plain.Number)))
	if !strings.Contains(out, "Nothing to show.") || strings.Contains(out, "[previews") {
		t.Fatalf("previews line without previews:\n%s", out)
	}
}
