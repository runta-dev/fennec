package board

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/preview"
)

func TestPreviewReferencesSurviveFormsPostsAndReplies(t *testing.T) {
	store := testStore(t)
	store.RunID = RunIDs("calm-fox")
	project, err := store.CreateProject(Project{Name: "Previews", Workers: []Worker{{Agent: "codex", On: true}}})
	if err != nil {
		t.Fatal(err)
	}
	ref := PreviewReference{Session: "amber-cedar", Ref: "pv_" + strings.Repeat("b", 32), Title: "Report"}
	message, err := store.PostForm(project.ID, "Review [Report](fennec-preview://"+ref.Session+"/"+ref.Ref+")", MessageForm{Kind: "task"})
	if err != nil || message.Body != "Review" || len(message.Form.Previews) != 1 {
		t.Fatalf("form: %+v %v", message, err)
	}
	message, err = store.PostMainReply(project.ID, MainReply{Text: "Ready", Previews: []PreviewReference{ref}})
	if err != nil || len(message.Previews) != 1 {
		t.Fatalf("post: %+v %v", message, err)
	}
	if _, err = store.CreateRequest(project.ID, "me", "Check report", ""); err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(map[string]any{"body": "Ready", "previews": []PreviewReference{ref}})
	request, err := store.CompleteWithKey(project.ID, 1, "calm-fox", "codex", string(payload), Resolved, "reply-1")
	if err != nil || len(request.Messages) == 0 {
		t.Fatalf("reply: %+v %v", request, err)
	}
	last := request.Messages[len(request.Messages)-1]
	if last.Body != "Ready" || len(last.Previews) != 1 {
		t.Fatalf("lost preview: %+v", last)
	}
	again, err := store.CompleteWithKey(project.ID, 1, "calm-fox", "codex", string(payload), Resolved, "reply-1")
	if err != nil || len(again.Messages) != len(request.Messages) {
		t.Fatalf("duplicate reply: %+v %v", again, err)
	}
}

func TestPreviewProjectionPreservesStorageAndDeduplicates(t *testing.T) {
	ref := PreviewReference{Session: "amber-cedar", Ref: "pv_" + strings.Repeat("a", 32), Title: "Report"}
	body := "Ready [Report](fennec-preview://" + ref.Session + "/" + ref.Ref + ")"
	channel := MainChannel{Messages: []MainMessage{{Body: body, Previews: []PreviewReference{ref}, Form: &MessageForm{Previews: []PreviewReference{ref}}}}}
	shown := channel.withPreviewAttachments()
	if len(shown.Messages[0].Attachments) != 1 || shown.Messages[0].Attachments[0].Preview == nil || shown.Messages[0].Body != "Ready" {
		t.Fatalf("unexpected projection: %+v", shown.Messages[0])
	}
	if channel.Messages[0].Body != body || channel.Messages[0].Attachments != nil {
		t.Fatal("mutated stored message")
	}
	request := requestForMobile(Request{Messages: []Message{{Body: body, Previews: []PreviewReference{ref}}}})
	if len(request.Messages[0].Attachments) != 1 || strings.Contains(request.Messages[0].Body, "://") {
		t.Fatalf("mobile: %+v", request.Messages[0])
	}
}

func TestPreviewMetadataEnrichmentPreservesTitleAndSize(t *testing.T) {
	store := testStore(t)
	store.RunID = RunIDs("calm-fox")
	project, err := store.CreateProject(Project{Name: "Billing", Workers: []Worker{{Agent: "codex", On: true}}})
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(store.Home, ".fen", "calm-fox")
	if err := os.MkdirAll(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	content := "[metronome.plans]\nstarter = 3000\n"
	tomlPath := filepath.Join(workspace, "production-billing.toml")
	if err := os.WriteFile(tomlPath, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	meta, err := (preview.Store{Home: store.Home}).Register("calm-fox", tomlPath, "Production billing.toml")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Kind != "document" || meta.Size != int64(len(content)) {
		t.Fatalf("unexpected registered metadata: %+v", meta)
	}
	if _, err := store.CreateRequest(project.ID, "me", "Check billing", ""); err != nil {
		t.Fatal(err)
	}
	ref := PreviewReference{Session: "calm-fox", Ref: meta.Ref, Title: "Production billing.toml"}
	payload, _ := json.Marshal(map[string]any{"body": "Attached", "previews": []PreviewReference{ref}})
	req, err := store.Complete(project.ID, 1, "calm-fox", "codex", string(payload), Resolved)
	if err != nil {
		t.Fatal(err)
	}
	saved := req.Messages[len(req.Messages)-1].Previews[0]
	if saved.Size != int64(len(content)) || saved.Name != "production-billing.toml" || saved.MIME == "" {
		t.Fatalf("expected enriched stored preview reference, got %+v", saved)
	}
	// Simulate local replica reading a replicated request (no local preview store).
	local := Store{Home: t.TempDir(), Role: "local"}
	shown := local.RequestForUI(req)
	att := shown.Messages[len(shown.Messages)-1].Attachments[0]
	if att.Size != int64(len(content)) || att.Name != "Production billing.toml" || !strings.HasPrefix(att.MediaType, "text/plain") {
		t.Fatalf("unexpected local replica attachment: %+v", att)
	}
}
