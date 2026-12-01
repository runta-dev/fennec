package board

import "testing"

func TestLegacyMainNoticesAreOnlyProjected(t *testing.T) {
	canceled := "The owner agent could not answer: context canceled"
	legacy := MainMessage{ID: 1, Agent: true, Author: "owner", Body: canceled}
	user := legacy
	user.Agent = false
	model := legacy
	model.Model = "example/model"
	quoted := legacy
	quoted.Body = "Reported error: " + canceled
	attachment := legacy
	attachment.Attachments = []Attachment{{}}
	failed := legacy
	failed.Body = "The owner agent could not answer: secret internal failure"
	channel := MainChannel{Messages: []MainMessage{legacy, user, model, quoted, attachment, failed}}
	visible := channel.Visible()
	if len(visible.Messages) != 5 {
		t.Fatalf("visible: %+v", visible.Messages)
	}
	for index, original := range channel.Messages[1:5] {
		if visible.Messages[index].Body != original.Body {
			t.Fatalf("changed normal content: %+v", original)
		}
	}
	if got := visible.Messages[4]; got.Notice != "reply_failed" || got.Body != MainFailedText {
		t.Fatalf("failed notice: %+v", got)
	}
	if channel.Messages[0].Body != canceled || channel.Messages[5].Body != failed.Body {
		t.Fatal("projection changed stored records")
	}
}
