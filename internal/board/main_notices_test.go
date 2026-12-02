package board

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestReplyFailuresHiddenAcrossChannelReadRoutes(t *testing.T) {
	store := testStore(t)
	store.PostMain("project", "person", "Keep this request", false)
	store.PostMainReply("project", MainReply{Text: MainFailedText, Notice: "reply_failed"})
	store.PostMainReply("project", MainReply{Text: MainRetryText, Notice: "reply_retrying"})
	store.PostMain("project", "owner", "The owner agent could not answer: internal diagnostic", true)
	for _, path := range []string{"", "/after/0", "/last/200", "/bare", "/bare/after/0", "/bare/last/200"} {
		response := httptest.NewRecorder()
		store.Handler().ServeHTTP(response, httptest.NewRequest("GET", "http://board.fennec/v1/projects/project/main"+path, nil))
		var channel MainChannel
		if err := json.Unmarshal(response.Body.Bytes(), &channel); err != nil || response.Code != 200 || len(channel.Messages) != 1 || channel.Messages[0].Body != "Keep this request" {
			t.Fatalf("route %s: %d %s (%v)", path, response.Code, response.Body, err)
		}
	}
	stored, _ := store.Main("project")
	if len(stored.Messages) != 4 {
		t.Fatal("read projection deleted historical records")
	}
}

func TestTypedReplyNoticesAreHiddenWithoutChangingUserContent(t *testing.T) {
	for _, notice := range []string{"reply_failed", "reply_retrying"} {
		generated := MainMessage{ID: 2, Author: "owner", Agent: true, Body: "internal failure", Notice: notice}
		if _, visible := visibleMainMessage(generated); visible {
			t.Fatalf("generated notice visible: %+v", generated)
		}
		generated.Agent = false
		if _, visible := visibleMainMessage(generated); !visible {
			t.Fatal("user content hidden")
		}
	}
}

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
	if len(visible.Messages) != 4 {
		t.Fatalf("visible: %+v", visible.Messages)
	}
	for index, original := range channel.Messages[1:5] {
		if visible.Messages[index].Body != original.Body {
			t.Fatalf("changed normal content: %+v", original)
		}
	}
	if channel.Messages[0].Body != canceled || channel.Messages[5].Body != failed.Body {
		t.Fatal("projection changed stored records")
	}
}

func TestMainHeadDoesNotExposeLegacyFailure(t *testing.T) {
	for _, body := range []string{
		"The owner agent could not answer: context canceled",
		"The owner agent could not answer: private diagnostic",
		MainFailedText,
		MainRetryText,
	} {
		channel := MainChannel{Next: 3, Messages: []MainMessage{
			{ID: 1, Author: "person", Body: "Keep this request"},
			{ID: 2, Author: "owner", Agent: true, Body: body},
		}}
		head := channel.Head()
		if head.Preview != "Keep this request" || head.Agent != 0 || head.Notice != "" {
			t.Fatalf("failure head: %+v", head)
		}
	}
}
