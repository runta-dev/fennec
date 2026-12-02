package owner

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

func TestCompletionContextUsesBoardTimeRatherThanWakeOrUpdate(t *testing.T) {
	store, project := setup(t)
	if _, err := store.SetTimeZone("Asia/Singapore"); err != nil {
		t.Fatal(err)
	}
	done := time.Date(2026, 12, 2, 15, 48, 36, 0, time.UTC)
	now := done.Add(-time.Minute)
	store.Now = func() time.Time { return now }
	request, err := store.CreateRequest(project.ID, "me", "Hello", "Run hello")
	if err != nil {
		t.Fatal(err)
	}
	now = done
	if _, err := store.Stop(project.ID, request.Number, "me", board.StopDone); err != nil {
		t.Fatal(err)
	}
	now = done.Add(6 * time.Minute)
	if _, err := store.Reply(project.ID, request.Number, "me", "", "Later note"); err != nil {
		t.Fatal(err)
	}
	runner := Runner{Store: store, clock: func() time.Time { return now }}
	tools := Tools{Store: store, Project: project.ID}
	want := "Done at: 2026-12-02 23:48:36 (UTC+8)"
	check := func(name, text string) {
		t.Helper()
		if !strings.Contains(text, want) {
			t.Fatalf("%s missing completion:\n%s", name, text)
		}
	}
	check("compact board", runner.describeBoard(project.ID))
	check("full board", runner.describeFullBoard(project.ID))
	check("metrics alignment wake", runner.alignBody(project.ID, now, nil, board.AgendaBook{}, 0, 0, time.Time{}))
	check("weekly report", runner.weekSection(project.ID, now))
	for _, name := range []string{"thread_read", "thread_list", "thread_search"} {
		input := fmt.Sprintf(`{"ref":"%s-%d"}`, project.Key, request.Number)
		if name != "thread_read" {
			input = `{"query":"Hello"}`
		}
		text, err := tools.Lookup(name, json.RawMessage(input))
		if err != nil {
			t.Fatal(err)
		}
		check(name, text)
	}
	_, lines := runner.agendaChanges(project.ID, done.Add(-time.Second), now)
	if !strings.Contains(strings.Join(lines, "\n"), "2026-12-02 23:48:36 (UTC+8)") {
		t.Fatalf("agenda change: %v", lines)
	}
	_, lines = runner.agendaChanges(project.ID, done.Add(time.Second), now)
	for _, line := range lines {
		if strings.Contains(line, project.Key+"-1 done") {
			t.Fatalf("later edit counted as a new completion: %v", lines)
		}
	}
	var event strings.Builder
	writeEvent(&event, board.MainMessage{At: now, Event: &board.MainEvent{Ref: project.Key + "-1", Status: board.Resolved, DoneAt: &done}}, board.Zone("Asia/Singapore"))
	check("delayed event", event.String())
	if strings.Contains(event.String(), "since 2026-12-02 23:54") {
		t.Fatal(event.String())
	}
	if !strings.Contains(runner.systemPrompt(project.ID), completionGuide) {
		t.Fatal("cards and reports lack completion source guidance")
	}
}

func TestCompletionContextUnknownAndTimeZones(t *testing.T) {
	done := time.Date(2026, 12, 2, 15, 48, 36, 0, time.UTC)
	for zone, want := range map[string]string{
		"Asia/Kolkata":     "2026-12-02 21:18:36 (UTC+5:30)",
		"America/New_York": "2026-12-02 10:48:36 (UTC-5)",
	} {
		if got := completionText(done, board.Zone(zone)); !strings.Contains(got, want) {
			t.Fatal(got)
		}
	}
	var event strings.Builder
	writeEvent(&event, board.MainMessage{At: done.Add(time.Hour), Event: &board.MainEvent{Status: board.Resolved}}, time.UTC)
	if !strings.Contains(event.String(), "Done at: unavailable") {
		t.Fatal(event.String())
	}
}
