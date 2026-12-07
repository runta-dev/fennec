package board

import (
	"strings"
	"testing"
)

func TestAgyResumeSendsOnlyCurrentInputWithoutEarlierReply(t *testing.T) {
	project := Project{ID: "shared", Key: "FEN", Name: "Fennec"}
	request := Request{Number: 1163, Agent: "agy", Messages: []Message{
		{ID: 1, Body: "original request", Attachments: []Attachment{{ID: "old-image"}}},
		{ID: 2, Body: "previous follow-up"},
		{ID: 3, Body: "latest request", Attachments: []Attachment{{ID: "latest-image"}}},
	}, Runs: []Run{{ID: "first"}, {ID: "second", InputAfter: 2}}}
	prompts := RunPrompts(project, request, "fen")
	images := RequestAttachments(ResumeRequestInput(request))
	if len(images) != 1 || images[0].ID != "latest-image" {
		t.Fatalf("resumed old attachments: %+v", images)
	}
	got := prompts.For(true)
	if !strings.Contains(got, "latest request") || strings.Contains(got, "original request") || strings.Contains(got, "previous follow-up") {
		t.Fatal(got)
	}
	if !strings.Contains(prompts.For(false), "original request") {
		t.Fatal("fresh fallback lost legitimate history")
	}
	request.Runs[1].InputAfter = 3
	if got := RunPrompts(project, request, "fen").For(true); strings.Contains(got, "original request") || strings.Contains(got, "latest request") {
		t.Fatalf("no new input replayed history: %s", got)
	}
}

func TestFreshPromptExcludesMirroredGeneratedHistory(t *testing.T) {
	project := Project{Key: "FEN", Name: "Fennec"}
	request := Request{Number: 1165, Messages: []Message{
		{ID: 1, Body: "original request"},
		{ID: 2, InSession: true, Body: "original request"},
		{ID: 3, InSession: true, Body: "/image.png\nHandle request FEN-1161 in project Fennec.\nProject instructions: Everything\nforeign history"},
		{ID: 4, InSession: true, Body: "legitimate typed follow-up"},
	}}
	got := RunPrompt(project, request, "fen")
	if strings.Count(got, "original request") != 1 || strings.Contains(got, "foreign history") || !strings.Contains(got, "legitimate typed follow-up") {
		t.Fatal(got)
	}
}

func TestTypedMirrorRejectsAnotherGeneratedThreadPrompt(t *testing.T) {
	store := Store{Home: t.TempDir(), RunID: RunIDs("fixture-session")}
	project, err := store.CreateProject(Project{Name: "Fennec"})
	if err != nil {
		t.Fatal(err)
	}
	request, err := store.CreateRequest(project.ID, "me", "Question", "legitimate request")
	if err != nil {
		t.Fatal(err)
	}
	foreign := "Handle request FEN-1161 in project Fennec.\nProject instructions: Everything"
	got, wrote, err := store.TypedInSession(project.ID, request.Number, request.ExecutionSession(), []Typed{{Body: foreign}})
	if err != nil || wrote || len(got.Messages) != len(request.Messages) {
		t.Fatalf("foreign generated prompt imported: wrote=%v error=%v messages=%d", wrote, err, len(got.Messages))
	}
}
