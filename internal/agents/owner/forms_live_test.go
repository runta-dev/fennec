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
