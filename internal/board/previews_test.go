package board

import (
	"bytes"
	"encoding/json"
	"image"
	"image/gif"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/preview"
)

func TestImagePreviewsProjectIntoExistingImageAttachments(t *testing.T) {
	var animated bytes.Buffer
	if err := gif.Encode(&animated, image.NewRGBA(image.Rect(0, 0, 16, 12)), nil); err != nil {
		t.Fatal(err)
	}
	for _, example := range []struct {
		name string
		data []byte
	}{
		{"PNG without extension", attachmentFixture(t)},
		{"GIF without extension", animated.Bytes()},
	} {
		t.Run(example.name, func(t *testing.T) {
			store := testStore(t)
			workspace := filepath.Join(store.Home, ".fen", "calm-fox")
			if err := os.MkdirAll(workspace, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(workspace, "screenshot")
			if err := os.WriteFile(path, example.data, 0600); err != nil {
				t.Fatal(err)
			}
			metadata, err := (preview.Store{Home: store.Home}).Register("calm-fox", path, "Before: full filename")
			if err != nil {
				t.Fatal(err)
			}
			ref := PreviewReference{Session: "calm-fox", Ref: metadata.Ref, Title: metadata.Title}
			body := "Report [Screenshot](fennec-preview://" + ref.Session + "/" + ref.Ref + ")"
			request := Request{Messages: []Message{{Body: body, Previews: []PreviewReference{ref}}}}
			shown := store.RequestForUI(request)
			attachment := shown.Messages[0].Attachments[0]
			if !attachment.IsImage() || attachment.Width == 0 || attachment.Thumbnail == "" || attachment.Name != metadata.Title || !store.HasAttachment(attachment) {
				t.Fatalf("image preview not normalized: %+v", attachment)
			}
			if _, err := store.AttachmentURL(attachment.ID); err != nil {
				t.Fatalf("image cannot open: %v", err)
			}
			if len(request.Messages[0].Attachments) != 0 || request.Messages[0].Body != body {
				t.Fatal("read changed the stored message")
			}
			mobile := requestForMobile(shown)
			if len(mobile.Messages[0].Attachments) != 1 {
				t.Fatal("mobile projection duplicated image preview")
			}
			channel := MainChannel{Messages: []MainMessage{{ID: 1, Body: body, Previews: []PreviewReference{ref}}}}
			bare := store.mainPreviews(channel)
			if len(bare.Messages[0].Attachments) != 1 || bare.Messages[0].Attachments[0].Thumbnail != "" || bare.Messages[0].Attachments[0].ID != attachment.ID {
				t.Fatal("bare channel lost image identity or included thumbnail bytes")
			}
			again := store.MainForUI(bare)
			if len(again.Messages[0].Attachments) != 1 || again.Messages[0].Attachments[0].Thumbnail == "" {
				t.Fatal("repeated projection lost or duplicated image preview")
			}
			project, err := store.CreateProject(Project{Name: "Image previews"})
			if err != nil {
				t.Fatal(err)
			}
			posted, err := store.PostMainReply(project.ID, MainReply{Text: "Report", Previews: []PreviewReference{ref}})
			if err != nil {
				t.Fatal(err)
			}
			thumbnails, err := store.MainThumbnails(project.ID, []int{posted.ID})
			if err != nil || thumbnails[attachment.ID] == "" {
				t.Fatalf("lazy thumbnail route lost preview image: %v", err)
			}
			if _, err := store.MainAttachment(project.ID, attachment.ID); err != nil {
				t.Fatalf("channel image cannot be forwarded: %v", err)
			}
		})
	}
}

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
	cloud := store.RequestForUI(req)
	file := cloud.Messages[len(cloud.Messages)-1].Attachments[0]
	if file.IsImage() || file.Preview == nil || file.Width != 0 || file.Thumbnail != "" {
		t.Fatalf("document preview no longer uses a file card: %+v", file)
	}
	// Simulate local replica reading a replicated request (no local preview store).
	local := Store{Home: t.TempDir(), Role: "local"}
	shown := local.RequestForUI(req)
	att := shown.Messages[len(shown.Messages)-1].Attachments[0]
	if att.Size != int64(len(content)) || att.Name != "Production billing.toml" || !strings.HasPrefix(att.MediaType, "text/plain") {
		t.Fatalf("unexpected local replica attachment: %+v", att)
	}
}
