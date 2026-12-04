package owner

import (
	"encoding/json"
	"fennec/internal/board"
	"fennec/internal/ingestion"
	"strings"
	"testing"
	"time"
)

// FEN-469: the owner agent's prompts and tools give times in the person's
// time zone, with its offset, and tell it to write times for them in it.
func TestOwnerPromptsUseThePersonsTimeZone(t *testing.T) {
	s, p := setup(t)
	at := time.Date(2026, 12, 1, 12, 34, 0, 0, time.UTC)
	r := Runner{Store: s, clock: func() time.Time { return at }}

	// No zone reported yet: UTC, and no time-zone guidance.
	if sys := r.systemPrompt(p.ID); strings.Contains(sys, "time zone is") {
		t.Fatalf("guide without a zone:\n%s", sys)
	}
	if _, err := s.SetTimeZone("Asia/Singapore"); err != nil {
		t.Fatal(err)
	}
	sys := r.systemPrompt(p.ID)
	if !strings.Contains(sys, "the person's time zone is Asia/Singapore (UTC+8)") || !strings.Contains(sys, "never in UTC") ||
		!strings.Contains(sys, `"[YYYY-MM-DD HH:MM (UTC+8)] author:"`) {
		t.Fatalf("system prompt:\n%s", sys)
	}

	m, _ := s.PostMain(p.ID, "jordanlee", "hi", false)
	first := r.firstPrompt(p.ID, []board.MainMessage{m})
	local := m.At.In(board.Zone("Asia/Singapore")).Format("2006-01-02 15:04") + " (UTC+8)] jordanlee #"
	if !strings.Contains(first, "["+local) || strings.Contains(first, " UTC]") {
		t.Fatalf("first prompt:\n%s", first)
	}
	c, _ := s.Main(p.ID)
	o := &ownerSession{board: r.boardContext(p.ID), seen: m.ID}
	m2, _ := s.PostMain(p.ID, "jordanlee", "next", false)
	if next := r.nextPrompt(p.ID, o, c, []board.MainMessage{m2}, o.board); !strings.HasPrefix(next, "# Next turn (2026-12-01 20:34 (UTC+8))") {
		t.Fatalf("next prompt:\n%s", next)
	}

	// A thread event's time.
	var b strings.Builder
	writeEvent(&b, board.MainMessage{At: at, System: true, Event: &board.MainEvent{Ref: "NR-1", Title: "x", Status: "review"}}, board.Zone("Asia/Singapore"))
	if !strings.Contains(b.String(), "(noticed 2026-12-01 20:34 (UTC+8))") {
		t.Fatalf("event:\n%s", b.String())
	}

	// Trigger status and the thread tools.
	b.Reset()
	writeStatus(&b, ingestion.Status{Name: "ci", Title: "CI", Health: "ok", Last: &ingestion.Heartbeat{At: at, OK: true}}, 0, board.Zone("Asia/Singapore"))
	if !strings.Contains(b.String(), "Last run 20:34 (UTC+8): ok") {
		t.Fatalf("status:\n%s", b.String())
	}
	tools := Tools{Store: s, Project: p.ID}
	if _, err := s.CreateRequest(p.ID, "jordanlee", "Fix", "do it"); err != nil {
		t.Fatal(err)
	}
	out, err := tools.Lookup("thread_list", json.RawMessage(`{}`))
	if err != nil || !strings.Contains(out, "(UTC+8)") || strings.Contains(out, " UTC") {
		t.Fatalf("thread_list = %q, %v", out, err)
	}
}

func TestParseWhenReadsADayInTheZone(t *testing.T) {
	sg := board.Zone("Asia/Singapore")
	since, _ := parseWhen("2026-12-01", false, sg)
	until, _ := parseWhen("2026-12-01", true, sg)
	if want := time.Date(2026, 11, 30, 16, 0, 0, 0, time.UTC); !since.Equal(want) {
		t.Fatalf("since = %s", since.UTC())
	}
	if want := time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC); !until.Equal(want) {
		t.Fatalf("until = %s", until.UTC())
	}
}
