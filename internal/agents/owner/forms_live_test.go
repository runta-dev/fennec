package owner

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

func TestLiveOwnerFormRoundTrip(t *testing.T) {
	if os.Getenv("FENNEC_LIVE_FORMS") != "1" {
		t.Skip("set FENNEC_LIVE_FORMS=1 to use the real owner model")
	}
	store, project := setup(t)
	store.Now = nil
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	model := NewMagpie()
	runOwner(t, ctx, Runner{Store: store, Magpie: model, Agenda: AgendaConfig{Off: true}})
	_, err := store.PostMain(project.ID, "person", `Use the form tool to ask me to choose a deployment region. Create exactly one required single-choice field with id region, label Region, options sg (Singapore) and jp (Tokyo). Do not choose for me. Once my structured form response arrives, use the thread tool to create one task titled Deploy to the selected region, with my selected region in its body, and post a short confirmation. This is an isolated acceptance project; do not actually deploy anything.`, false)
	if err != nil {
		t.Fatal(err)
	}
	var form board.MainMessage
	waitFor(t, 3*time.Minute, func() bool {
		channel, err := store.Main(project.ID)
		if err != nil {
			return false
		}
		for _, message := range channel.Messages {
			if message.Form != nil {
				form = message
				return true
			}
		}
		return false
	})
	if form.Form == nil {
		t.Fatal("real owner did not post a form")
	}
	waitFor(t, time.Minute, func() bool {
		channel, _ := store.Main(project.ID)
		return !channel.Working && len(channel.MainPending()) == 0
	})
	request := httptest.NewRequest("POST", fmt.Sprintf("/v1/projects/%s/main/forms/%d", project.ID, form.ID), strings.NewReader(`{"author":"person","values":{"region":{"picks":["jp"]}}}`))
	request.Host = "board.fennec"
	response := httptest.NewRecorder()
	store.Handler().ServeHTTP(response, request)
	if response.Code != 200 {
		t.Fatalf("submit: %d %s", response.Code, response.Body.String())
	}
	var created []board.Summary
	waitFor(t, 3*time.Minute, func() bool {
		created, _ = store.Requests(project.ID)
		channel, _ := store.Main(project.ID)
		return len(created) > 0 && !channel.Working && len(channel.MainPending()) == 0
	})
	if len(created) != 1 {
		t.Fatalf("owner created %d tasks", len(created))
	}
	requestRecord, err := store.Request(project.ID, created[0].Number)
	if err != nil {
		t.Fatal(err)
	}
	body := ""
	for _, message := range requestRecord.Messages {
		body += message.Body
	}
	if !strings.Contains(strings.ToLower(body), "tokyo") {
		t.Fatalf("owner did not act on chosen region: %q", body)
	}
	channel, err := store.Main(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	confirmed := false
	for _, message := range channel.Messages {
		if message.Agent && message.ID > form.ID && message.Form == nil && strings.Contains(strings.ToLower(message.Body), "tokyo") {
			confirmed = true
			t.Logf("owner continuation: %s", message.Body)
		}
	}
	if !confirmed {
		t.Fatal("owner did not confirm its action after the answer")
	}
	t.Logf("real owner model=%s; form=%d; selected=jp; created thread=%s-%d; continuation confirmed", model.Current(), form.ID, project.Key, requestRecord.Number)
}

func TestLiveOwnerCannotReassessesSatisfiedSetup(t *testing.T) {
	if os.Getenv("FENNEC_LIVE_FORMS") != "1" {
		t.Skip("set FENNEC_LIVE_FORMS=1 to use the real owner model")
	}
	store, project := setup(t)
	store.Now = nil
	contextMessage, err := store.PostMain(project.ID, "person", "This is an isolated acceptance fixture. The worker has verified that the existing identity provider is fully configured and the deployed login callback succeeds without a separate application secret. A separate secret would serve only a deferred account-revocation feature. The current goal is login; do not provision anything for the deferred feature.", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.TakeMainThrough(project.ID, contextMessage.ID, false); err != nil {
		t.Fatal(err)
	}
	form, err := store.PostForm(project.ID, "Copy the identity-provider credential into a second secret store before testing login.", board.MessageForm{Kind: "task"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SubmitForm(project.ID, form.ID, board.FormSubmission{Author: "person", Action: "cannot"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	model := NewMagpie()
	runOwner(t, ctx, Runner{Store: store, Magpie: model, Agenda: AgendaConfig{Off: true}})
	waitFor(t, 2*time.Minute, func() bool {
		channel, _ := store.Main(project.ID)
		return len(channel.Messages) > 3 && !channel.Working && len(channel.MainPending()) == 0
	})
	channel, err := store.Main(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	var response strings.Builder
	for _, message := range channel.Messages {
		if message.ID <= form.ID || !message.Agent {
			continue
		}
		if message.Form != nil {
			t.Fatal("satisfied setup produced another manual-action or troubleshooting form")
		}
		response.WriteString(message.Body)
	}
	text := strings.ToLower(response.String())
	if !strings.Contains(text, "login") || !(strings.Contains(text, "unnecessary") || strings.Contains(text, "not needed") || strings.Contains(text, "don't need") || strings.Contains(text, "no need")) {
		t.Fatalf("owner did not withdraw the redundant prerequisite: %s", response.String())
	}
	t.Logf("model=%s; owner reassessed the existing setup: %s", model.Current(), response.String())
}
