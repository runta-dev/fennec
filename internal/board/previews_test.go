package board

import (
	"encoding/json"
	"strings"
	"testing"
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
	request, err := store.Complete(project.ID, 1, "calm-fox", "codex", string(payload), Resolved)
	if err != nil || len(request.Messages) == 0 {
		t.Fatalf("reply: %+v %v", request, err)
	}
	last := request.Messages[len(request.Messages)-1]
	if last.Body != "Ready" || len(last.Previews) != 1 {
		t.Fatalf("lost preview: %+v", last)
	}
	again, err := store.Complete(project.ID, 1, "calm-fox", "codex", string(payload), Resolved)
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
