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

func TestMainHeadDoesNotExposeLegacyFailure(t *testing.T) {
	for _, body := range []string{
		"The owner agent could not answer: context canceled",
		"The owner agent could not answer: private diagnostic",
	} {
		channel := MainChannel{Next: 3, Messages: []MainMessage{
			{ID: 1, Author: "person", Body: "Keep this request"},
			{ID: 2, Author: "owner", Agent: true, Body: body},
		}}
		head := channel.Head()
		if body == "The owner agent could not answer: context canceled" {
			if head.Preview != "Keep this request" || head.Agent != 0 || head.Notice != "" {
				t.Fatalf("canceled head: %+v", head)
			}
		} else if head.Preview != MainFailedText || head.Notice != "reply_failed" {
			t.Fatalf("failure head: %+v", head)
		}
	}
}
